// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Ported from the API Portal's OAuth2 keys (src/services/oauth2KeyService.js). An OAuth2 key is an
// OAuth2 client on one of the organization's identity providers, registered there over DCR or, on a
// provision identity provider, created there by hand and recorded here. The consumer secret is returned once
// and never stored, so a token request carries it. The RFC 7592 registration access token is
// stored, encrypted, because later reads and deletes of the client authenticate with it.

const (
	oauth2KeyMaxSecret    = 4096
	oauth2KeyMaxResources = 20
	// oauth2KeyRollbackTimeout bounds deleting a client that was registered but could not be recorded.
	oauth2KeyRollbackTimeout = 30 * time.Second

	oauth2KeyIdentityProviderImmutable = "A key stays on the identity provider it was created on. Create a new key on the " +
		"other identity provider instead."
	oauth2KeyClientImmutable = "A recorded client's consumer key cannot be changed. Add a new key for the other client instead."
	// oauth2KeyPublicStaysPublic: the secret an identity provider issues to a client made confidential
	// would be shown nowhere, since an update never returns one.
	oauth2KeyPublicStaysPublic = "A public client cannot be made confidential here: the secret the identity provider would " +
		"issue for it is shown only when a client is created. Register a new OAuth2 client instead."
)

// OAuth2KeyService manages an organization's OAuth2 keys.
type OAuth2KeyService interface {
	// List returns a page of the organization's OAuth2 keys as documents, without their properties. A
	// non-empty identityProvider keeps only the keys on that identity provider.
	List(ctx context.Context, ouID, identityProvider string, page repositories.Page) (*apiv1.OAuth2KeyListResponse, error)
	// Get returns the key with the given handle, its properties read back from the identity provider.
	Get(ctx context.Context, ouID, handle string) (*apiv1.OAuth2KeyDocument, error)
	// Create registers or records a client on an identity provider under handle. The response carries the
	// consumer secret.
	Create(ctx context.Context, ouID, handle string, req *apiv1.OAuth2KeySpec) (*apiv1.OAuth2KeyDocument, error)
	// Update replaces the client's properties at the identity provider and writes back its name. The
	// response never carries a consumer secret.
	Update(ctx context.Context, ouID, handle string, req *apiv1.OAuth2KeySpec) (*apiv1.OAuth2KeyDocument, error)
	// Delete deletes the client at the identity provider, then the key. keepClient deletes only the key,
	// leaving the client at the identity provider: the way out when the identity provider cannot confirm
	// a delete, or can no longer be reached.
	Delete(ctx context.Context, ouID, handle string, keepClient bool) error
	// GenerateToken requests an access token with the key's consumer key and the supplied consumer secret.
	GenerateToken(ctx context.Context, ouID, handle string, req *apiv1.OAuth2KeyTokenRequest) (*apiv1.OAuth2KeyTokenResponse, error)
}

type oauth2KeyService struct {
	repo              repositories.OAuth2KeyRepository
	identityProviders IdentityProviderService
	logger            *slog.Logger
}

// NewOAuth2KeyService constructs an OAuth2KeyService.
func NewOAuth2KeyService(repo repositories.OAuth2KeyRepository, identityProviders IdentityProviderService, logger *slog.Logger) OAuth2KeyService {
	return &oauth2KeyService{repo: repo, identityProviders: identityProviders, logger: logger}
}

func (s *oauth2KeyService) List(ctx context.Context, ouID, identityProvider string, page repositories.Page) (*apiv1.OAuth2KeyListResponse, error) {
	keys, total, err := s.repo.List(ctx, ouID, strings.TrimSpace(identityProvider), page)
	if err != nil {
		return nil, fmt.Errorf("failed to list OAuth2 keys: %w", err)
	}
	list := make([]apiv1.OAuth2KeyDocument, 0, len(keys))
	for i := range keys {
		list = append(list, oauth2KeyDocument(&keys[i], nil))
	}
	return &apiv1.OAuth2KeyListResponse{
		Count: int32(len(list)), List: list, Pagination: pagination(page, total), //nolint:gosec // bounded by the org's rows
	}, nil
}

func (s *oauth2KeyService) Get(ctx context.Context, ouID, handle string) (*apiv1.OAuth2KeyDocument, error) {
	key, idp, km, err := s.load(ctx, ouID, handle)
	if err != nil {
		return nil, err
	}
	// A driver with no read reports no properties rather than failing: the key is still there.
	properties := map[string]any{}
	read, change, err := s.withRegistrationChange(ctx, key, func(r *keymanager.Registration) (*keymanager.Key, error) {
		return km.GetKey(ctx, key.ConsumerKey, r)
	})
	// A read changes no credential of its own, but RFC 7592 lets the identity provider rotate the
	// registration token on it, and one it rejects is dropped. The read is recorded by its route;
	// what it changed in storage is recorded here.
	if change != registrationUnchanged {
		audit.RecordAncillary(ctx, audit.ActionOAuth2KeyRotateRegistrationToken,
			append(oauth2KeyAuditOptions(key), audit.Detail("consumerKey", key.ConsumerKey), audit.Detail("change", string(change)))...)
	}
	switch {
	case err == nil:
		properties = declaredProperties(km.Properties(), read.Properties)
	case !hasReason(err, keymanager.ReasonUnsupportedOperation):
		return nil, err
	}
	// A client made in the identity server is known here only by what was recorded: its name is the
	// key's, so the edit page opens with it.
	if !idp.RegistersClients() {
		properties["client_name"] = key.DisplayName
	}
	doc := oauth2KeyDocument(key, properties)
	doc.Status.TokenEndpoint = utils.StrAsStrPointerIfNotEmpty(idp.Config.TokenEndpoint)
	return &doc, nil
}

func (s *oauth2KeyService) Create(ctx context.Context, ouID, handle string, req *apiv1.OAuth2KeySpec) (*apiv1.OAuth2KeyDocument, error) {
	if req == nil || strings.TrimSpace(req.IdentityProvider) == "" {
		return nil, httpx.NewInvalidInputError("The spec.identityProvider field is required.", "")
	}
	handle, err := documentName(handle, "OAuth2 key")
	if err != nil {
		return nil, err
	}
	// Checked before the client exists at the identity provider, so a taken name registers nothing there.
	if _, err := s.repo.Get(ctx, ouID, handle); err == nil {
		return nil, utils.ErrOAuth2KeyHandleTaken
	} else if !errors.Is(err, utils.ErrOAuth2KeyNotFound) {
		return nil, err
	}
	idp, km, err := s.identityProviders.Driver(ctx, ouID, req.IdentityProvider)
	if err != nil {
		return nil, err
	}
	if err := validateKeyProperties(KeyProperties(idp, km), req.Properties); err != nil {
		return nil, err
	}
	req.Properties = withoutEmptyProperties(req.Properties)
	name, err := clientName(req.Properties)
	if err != nil {
		return nil, err
	}
	// The consumer_key column holds 255 characters; a longer one would fail only as it is written.
	if consumerKey, _ := req.Properties["consumerKey"].(string); utf8.RuneCountInString(strings.TrimSpace(consumerKey)) > identityProviderMaxName {
		return nil, httpx.NewInvalidInputError("The consumerKey property must be at most 255 characters.", "")
	}

	key := &models.OAuth2Key{
		ID: uuid.Must(uuid.NewV7()), OUID: ouID, Handle: handle, IdentityProviderID: idp.ID, DisplayName: name,
		IdentityProviderHandle: idp.Handle, IdentityProviderName: idp.DisplayName, RegisteredAt: idp.Config.RegistrationEndpoint,
		CreatedBy: utils.StrAsStrPointerIfNotEmpty(audit.BuildEvent(ctx, audit.ActionOAuth2KeyCreate).ActorID),
	}
	// Recorded before the client exists at the identity provider: a client the platform issued must not
	// exist without a record of who asked for it.
	attempt, err := audit.Begin(ctx, audit.ActionOAuth2KeyCreate, oauth2KeyAuditOptions(key)...)
	if err != nil {
		return nil, err
	}
	issued, err := s.register(ctx, km, key, req.Properties)
	attempt.Complete(ctx, err, audit.Detail("consumerKey", key.ConsumerKey))
	if err != nil {
		return nil, err
	}
	withCorrelation(ctx, s.logger).Info("OAuth2 key created", "ouID", ouID, "key", key.Handle, "identityProvider", idp.Handle)
	doc := oauth2KeyDocument(key, issued.Properties)
	doc.Status.ConsumerSecret = utils.StrAsStrPointerIfNotEmpty(issued.ConsumerSecret)
	if issued.ConsumerSecret != "" && issued.ConsumerSecretExpiresAt > 0 {
		expires := time.Unix(issued.ConsumerSecretExpiresAt, 0).UTC()
		doc.Status.ConsumerSecretExpiresAt = &expires
	}
	doc.Status.TokenEndpoint = utils.StrAsStrPointerIfNotEmpty(idp.Config.TokenEndpoint)
	return &doc, nil
}

// register creates the client at the identity provider and records it. A client that cannot be recorded is
// deleted again: nothing here could reach it to revoke it later.
func (s *oauth2KeyService) register(ctx context.Context, km keymanager.KeyManager, key *models.OAuth2Key, properties map[string]any) (*keymanager.Key, error) {
	issued, err := km.CreateKey(ctx, properties)
	if err != nil {
		return nil, err
	}
	if issued.ConsumerKey == "" {
		return nil, &keymanager.CallError{
			Reason: keymanager.ReasonUpstreamError, Message: "Its registration response has no client_id.",
			Detail: km.Type() + ": registration returned no client_id",
		}
	}
	key.ConsumerKey, key.Config.RegistrationClientURI = issued.ConsumerKey, issued.Registration.ClientURI
	key.RegistrationToken = issued.Registration.AccessToken
	if err = s.repo.Create(ctx, key); err != nil {
		// On a context of its own: the caller may be gone, which is no reason to leave the client behind.
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oauth2KeyRollbackTimeout)
		defer cancel()
		if rollbackErr := km.DeleteKey(rollbackCtx, issued.ConsumerKey, &issued.Registration); rollbackErr != nil {
			withCorrelation(ctx, s.logger).Error("Orphaned OAuth2 client: registered at the identity provider, not recorded, and not rolled back. Delete it at the identity provider.",
				"ouID", key.OUID, "identityProvider", key.IdentityProviderHandle, "consumerKey", issued.ConsumerKey, "error", rollbackErr)
		}
		return nil, err
	}
	return issued, nil
}

func (s *oauth2KeyService) Update(ctx context.Context, ouID, handle string, req *apiv1.OAuth2KeySpec) (*apiv1.OAuth2KeyDocument, error) {
	if req == nil {
		return nil, httpx.NewInvalidInputError("The spec is required.", "")
	}
	key, idp, km, err := s.load(ctx, ouID, handle)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.IdentityProvider) != key.IdentityProviderHandle {
		return nil, &refusal{sentinel: utils.ErrOAuth2KeyImmutable, message: oauth2KeyIdentityProviderImmutable}
	}
	// The same contract as create: an update can set what a create can, so it is checked the same way.
	if err := validateKeyProperties(KeyProperties(idp, km), req.Properties); err != nil {
		return nil, err
	}
	req.Properties = withoutEmptyProperties(req.Properties)
	name, err := clientName(req.Properties)
	if err != nil {
		return nil, err
	}
	provision := !idp.RegistersClients()
	if consumerKey, _ := req.Properties["consumerKey"].(string); provision && strings.TrimSpace(consumerKey) != key.ConsumerKey {
		return nil, &refusal{sentinel: utils.ErrOAuth2KeyImmutable, message: oauth2KeyClientImmutable}
	}

	key.UpdatedBy = utils.StrAsStrPointerIfNotEmpty(audit.BuildEvent(ctx, audit.ActionOAuth2KeyUpdate).ActorID)
	// The intent comes before any call to the identity provider: the preflight read can already rotate
	// the stored registration token.
	attempt, err := audit.Begin(ctx, audit.ActionOAuth2KeyUpdate,
		append(oauth2KeyAuditOptions(key), audit.Detail("consumerKey", key.ConsumerKey))...)
	if err != nil {
		return nil, err
	}
	// The identity provider first: it holds the client's properties, so a failed call leaves nothing
	// changed here either. A provision identity provider's client is not the platform's to
	// change: only the name recorded here is.
	updated := &keymanager.Key{Properties: req.Properties}
	if !provision {
		err = s.refusePublicMadeConfidential(ctx, key, km, req.Properties)
		if err == nil {
			updated, err = s.withRegistration(ctx, key, func(r *keymanager.Registration) (*keymanager.Key, error) {
				return km.UpdateKey(ctx, key.ConsumerKey, req.Properties, r)
			})
		}
	}
	if err == nil {
		key.DisplayName = name
		err = s.repo.Update(ctx, key)
	}
	// The intent names the key as it was; the outcome of a write that succeeded names it as it is now.
	var applied []audit.Option
	if err == nil {
		applied = append(applied, audit.Detail("appliedDisplayName", name))
	}
	attempt.Complete(ctx, err, applied...)
	if err != nil {
		return nil, err
	}
	withCorrelation(ctx, s.logger).Info("OAuth2 key updated", "ouID", ouID, "key", key.Handle, "identityProvider", key.IdentityProviderHandle)
	// No consumer secret, although RFC 7592 servers echo the client's secret in every update response:
	// the secret was shown once, at creation, and an update must not hand it to whoever may edit the
	// key. None of the supported identity servers issues a new secret on an update.
	doc := oauth2KeyDocument(key, declaredProperties(km.Properties(), updated.Properties))
	doc.Status.TokenEndpoint = utils.StrAsStrPointerIfNotEmpty(idp.Config.TokenEndpoint)
	return &doc, nil
}

// clientName is a key's client_name property, the name it is listed under.
func clientName(properties map[string]any) (string, error) {
	name, _ := properties["client_name"].(string)
	if name = strings.TrimSpace(name); utf8.RuneCountInString(name) > identityProviderMaxName {
		return "", httpx.NewInvalidInputError("The client_name property must be at most 255 characters.", "")
	}
	return name, nil
}

func (s *oauth2KeyService) Delete(ctx context.Context, ouID, handle string, keepClient bool) error {
	// Keeping the client is the way out when the identity provider can't be used, so it needs neither
	// the driver nor the stored registration token, which may not even open.
	var key *models.OAuth2Key
	var km keymanager.KeyManager
	var err error
	if keepClient {
		key, err = s.repo.Get(ctx, ouID, strings.TrimSpace(handle))
	} else {
		key, _, km, err = s.load(ctx, ouID, handle)
	}
	if err != nil {
		return err
	}
	attempt, err := audit.Begin(ctx, audit.ActionOAuth2KeyDelete,
		append(oauth2KeyAuditOptions(key), audit.Detail("consumerKey", key.ConsumerKey), audit.Detail("clientKept", keepClient))...)
	if err != nil {
		return err
	}
	// The client first: dropping the key before the identity provider confirms would leave a live client
	// nothing here can reach. One already gone is the state asked for. Asked to keep the client, the
	// caller has accepted that it stays live.
	if keepClient {
		withCorrelation(ctx, s.logger).Warn("Deleting the OAuth2 key only; its client stays at the identity provider", "ouID", ouID, "key", key.Handle)
	} else {
		_, err = s.withRegistration(ctx, key, func(r *keymanager.Registration) (*keymanager.Key, error) {
			return nil, km.DeleteKey(ctx, key.ConsumerKey, r)
		})
	}
	if hasReason(err, keymanager.ReasonClientNotFound) {
		withCorrelation(ctx, s.logger).Warn("OAuth2 client already absent at the identity provider; deleting the key only", "ouID", ouID, "key", key.Handle)
		err = nil
	}
	if err == nil {
		err = s.repo.Delete(ctx, ouID, key.ID)
	}
	attempt.Complete(ctx, err)
	if err != nil {
		return err
	}
	withCorrelation(ctx, s.logger).Info("OAuth2 key deleted", "ouID", ouID, "key", key.Handle)
	return nil
}

func (s *oauth2KeyService) GenerateToken(ctx context.Context, ouID, handle string, req *apiv1.OAuth2KeyTokenRequest) (*apiv1.OAuth2KeyTokenResponse, error) {
	if req == nil || req.ConsumerSecret == "" || utf8.RuneCountInString(req.ConsumerSecret) > oauth2KeyMaxSecret {
		return nil, httpx.NewInvalidInputError("The consumerSecret field is required, and at most 4096 characters.", "")
	}
	if req.ValidityPeriod != nil && *req.ValidityPeriod < 1 {
		return nil, httpx.NewInvalidInputError("The validityPeriod field must be at least 1 second.", "")
	}
	resources, err := resourceIndicators(req.Resources)
	if err != nil {
		return nil, err
	}
	key, _, km, err := s.load(ctx, ouID, handle)
	if err != nil {
		return nil, err
	}
	scopes, err := tokenScopes(req.Scopes)
	if err != nil {
		return nil, err
	}
	opts := keymanager.TokenOptions{Scopes: scopes, Resources: resources}
	if req.ValidityPeriod != nil {
		opts.ValidityPeriod = int(*req.ValidityPeriod)
	}

	// Recorded without the token: that one was issued is worth keeping, the token belongs in no log.
	// Recorded before the client is read back too: RFC 7592 lets that read rotate the stored
	// registration token, a change that must not happen unrecorded.
	attempt, err := audit.Begin(ctx, audit.ActionOAuth2KeyGenerateToken,
		append(oauth2KeyAuditOptions(key), audit.Detail("consumerKey", key.ConsumerKey), audit.Detail("scopes", opts.Scopes),
			audit.Detail("resources", opts.Resources))...)
	if err != nil {
		return nil, err
	}
	token, err := s.requestToken(ctx, key, km, req.ConsumerSecret, opts)
	attempt.Complete(ctx, err)
	if err != nil {
		return nil, err
	}
	withCorrelation(ctx, s.logger).Info("OAuth2 key token issued", "ouID", ouID, "key", key.Handle, "identityProvider", key.IdentityProviderHandle)
	return &apiv1.OAuth2KeyTokenResponse{
		AccessToken: token.AccessToken, TokenType: token.TokenType,
		ExpiresIn: int32(min(token.ExpiresIn, 1<<31-1)), //nolint:gosec // clamped to int32
		Scopes:    strings.Fields(token.Scope),
	}, nil
}

// requestToken reads the client back for how it authenticates, then asks its identity provider for a
// token with the client credentials grant.
func (s *oauth2KeyService) requestToken(ctx context.Context, key *models.OAuth2Key, km keymanager.KeyManager, secret string, opts keymanager.TokenOptions) (*keymanager.Token, error) {
	// Where the secret goes is the client's own registration; sent the wrong way it earns a bare 401,
	// indistinguishable from a wrong secret. A driver that cannot read a client, a read the identity
	// provider refuses, or a client whose registration says nothing, falls back to client_secret_basic,
	// which is what a server assumes when a registration does not say. Any other failure is reported
	// as it is: a token request would only fail behind it with a less telling error.
	meta := map[string]any{}
	read, err := s.withRegistration(ctx, key, func(r *keymanager.Registration) (*keymanager.Key, error) {
		return km.GetKey(ctx, key.ConsumerKey, r)
	})
	switch {
	case err == nil:
		meta = read.Properties
	case hasReason(err, keymanager.ReasonUnsupportedOperation, keymanager.ReasonProvisioningCredentialRejected,
		keymanager.ReasonRejected, keymanager.ReasonClientUnconfirmed):
		withCorrelation(ctx, s.logger).Debug("Could not read the OAuth2 client back before requesting a token", "key", key.Handle, "error", err)
	default:
		return nil, err
	}
	// A public client has no secret: no grant it adds would let it use this one, so that is said first.
	if method, _ := meta["token_endpoint_auth_method"].(string); method == "none" {
		return nil, &keymanager.CallError{
			Reason: keymanager.ReasonPublicClientNoCredentials,
			Detail: fmt.Sprintf("client %q is a public client", key.ConsumerKey),
		}
	}
	if grants := stringList(meta["grant_types"]); len(grants) > 0 && !slices.Contains(grants, keymanager.GrantTypeClientCredentials) {
		return nil, &refusal{sentinel: utils.ErrOAuth2KeyCannotGetToken, message: "This client is not registered for the client " +
			"credentials grant, so it cannot get a token here. It is registered for: " + strings.Join(grants, ", ") + "."}
	}
	opts.AuthMethod, _ = meta["token_endpoint_auth_method"].(string)

	token, err := km.RequestToken(ctx, key.ConsumerKey, secret, opts)
	if err != nil && opts.AuthMethod == "" && hasReason(err, keymanager.ReasonTokenRequestRejected) {
		// The client's method is unknown (a client made at the identity provider, or one that could not be read
		// back), and some take the secret only in the body. Tried once that way, as golang.org/x/oauth2
		// does when it auto-detects; a wrong secret fails both ways and keeps the first answer, while a
		// retry that could not get an answer at all says so.
		opts.AuthMethod = "client_secret_post"
		retried, retryErr := km.RequestToken(ctx, key.ConsumerKey, secret, opts)
		switch {
		case retryErr == nil:
			token, err = retried, nil
		case !hasReason(retryErr, keymanager.ReasonTokenRequestRejected):
			err = retryErr
		}
	}
	return token, err
}

// resourceIndicators checks RFC 8707 resource indicators: absolute URIs with no fragment (§2).
func resourceIndicators(raw []string) ([]string, error) {
	resources := uniqueTrimmed(raw)
	if len(resources) > oauth2KeyMaxResources {
		return nil, httpx.NewInvalidInputError(fmt.Sprintf("At most %d resources may be requested.", oauth2KeyMaxResources), "")
	}
	for _, r := range resources {
		// url.Parse accepts a space or a raw "é" and escapes it only when re-serialized, which this does
		// not do: the value is passed on as written, so it must already be URI syntax.
		if u, err := url.Parse(r); err != nil || u.Scheme == "" || u.Fragment != "" || strings.Contains(r, "#") ||
			!uriSyntax(r) || len(r) > identityProviderMaxURL {
			return nil, httpx.NewInvalidInputError(fmt.Sprintf("The resource %q must be an absolute URI with no fragment.", r), "")
		}
	}
	return resources, nil
}

// uriSyntax reports whether s holds only the characters RFC 3986 allows in a URI, with each "%"
// starting a percent-encoded octet.
func uriSyntax(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '%':
			if i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2]) {
				return false
			}
			i += 2
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', strings.IndexByte("-._~:/?#[]@!$&'()*+,;=", c) >= 0:
		default:
			return false
		}
	}
	return true
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// load reads a key with its stored registration token, and builds its identity provider's driver.
func (s *oauth2KeyService) load(ctx context.Context, ouID, handle string) (*models.OAuth2Key, *models.IdentityProvider, keymanager.KeyManager, error) {
	key, err := s.repo.GetWithSecret(ctx, ouID, strings.TrimSpace(handle))
	if err != nil {
		return nil, nil, nil, err
	}
	idp, km, err := s.identityProviders.Driver(ctx, ouID, key.IdentityProviderHandle)
	if err != nil {
		return nil, nil, nil, err
	}
	return key, idp, km, nil
}

// registrationRetries bounds how often withRegistration retries a call whose registration token was
// refused.
const registrationRetries = 3

// withRegistration runs an RFC 7592 call on the key's client with its stored registration, and
// keeps that registration current. RFC 7592 lets an identity provider issue a new access token on any call
// (Keycloak does on every update and refuses the old one at once), so a new one is stored. A stored
// token the identity provider no longer accepts is dropped, and the call retried with whatever is
// stored then: a newer token, or none, which means the platform's provisioning credential.
func (s *oauth2KeyService) withRegistration(ctx context.Context, key *models.OAuth2Key, call func(*keymanager.Registration) (*keymanager.Key, error)) (*keymanager.Key, error) {
	result, _, err := s.withRegistrationChange(ctx, key, call)
	return result, err
}

// registrationChange is what a call did to a key's stored registration token: nothing, rotated it
// (stored a new one the identity provider issued) or cleared it (dropped one it refused).
type registrationChange string

const (
	registrationUnchanged registrationChange = ""
	registrationRotated   registrationChange = "rotated"
	registrationCleared   registrationChange = "cleared"
)

// withRegistrationChange is withRegistration, also reporting what it changed in storage: only a
// write that committed counts, not a token another request stored, or a write that failed.
func (s *oauth2KeyService) withRegistrationChange(ctx context.Context, key *models.OAuth2Key, call func(*keymanager.Registration) (*keymanager.Key, error)) (*keymanager.Key, registrationChange, error) {
	change := registrationUnchanged
	reg := &keymanager.Registration{ClientURI: key.Config.RegistrationClientURI, AccessToken: key.RegistrationToken}
	result, err := call(reg)
	// Bounded: each retry can find yet another token, which a request alongside stored and another
	// then replaced.
	// Only a 401 says the token is no longer valid (RFC 6750 §3.1); a 403 is a policy refusing this
	// request, which a valid token gets too, and must not cost the key its token.
	for retry := 0; retry < registrationRetries && err != nil && reg.AccessToken != "" &&
		hasReason(err, keymanager.ReasonProvisioningCredentialRejected) && upstreamStatus(err) == http.StatusUnauthorized; retry++ {
		// Only the token that was refused is dropped: a request running alongside may have stored a newer
		// one since, and that is used instead.
		current, cleared, clearErr := s.repo.ClearRegistration(ctx, key, reg.AccessToken)
		if clearErr != nil {
			withCorrelation(ctx, s.logger).Error("Failed to clear the OAuth2 key's rejected registration token", "key", key.Handle, "error", clearErr)
		} else if cleared {
			change = registrationCleared
		}
		key.RegistrationToken = current
		if current == "" {
			withCorrelation(ctx, s.logger).Warn("Stored registration token rejected; retrying with the provisioning credential", "key", key.Handle)
		}
		reg = &keymanager.Registration{ClientURI: reg.ClientURI, AccessToken: current}
		result, err = call(reg)
	}
	if err == nil && result != nil && result.Registration.AccessToken != "" && result.Registration.AccessToken != reg.AccessToken {
		if uri := result.Registration.ClientURI; uri != "" {
			key.Config.RegistrationClientURI = uri
		}
		if s.saveRegistration(ctx, key, result.Registration.AccessToken) {
			change = registrationRotated
		}
	}
	return result, change, err
}

// saveRegistration stores a new registration token, or removes the stored one when token is empty,
// and reports whether it was stored. Best effort: the call it follows has succeeded, and a stale
// token is recovered from next time.
func (s *oauth2KeyService) saveRegistration(ctx context.Context, key *models.OAuth2Key, token string) bool {
	key.RegistrationToken = token
	if err := s.repo.SetRegistration(ctx, key); err != nil {
		withCorrelation(ctx, s.logger).Error("Failed to store the OAuth2 key's registration token", "key", key.Handle, "error", err)
		return false
	}
	return true
}

// validateKeyProperties checks submitted against the properties the driver declares: none undeclared,
// every required one present (requiredWhen included), each of its declared type, and a choice among
// a property's options. An identity provider rejecting what got through says so in its own words, but only
// after a round trip, and some accept a malformed member silently.
func validateKeyProperties(declared []keymanager.Property, submitted map[string]any) error {
	byName := make(map[string]keymanager.Property, len(declared))
	for _, p := range declared {
		byName[p.Name] = p
	}
	var unknown, missing []string
	for name := range submitted {
		if _, ok := byName[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	for _, p := range declared {
		if p.Required && isEmptyProperty(submitted[p.Name]) {
			missing = append(missing, p.Name)
		}
	}
	slices.Sort(unknown)
	switch {
	case len(unknown) > 0:
		return httpx.NewInvalidInputError("This identity provider does not accept the properties: "+strings.Join(unknown, ", ")+".", "")
	case len(missing) > 0:
		return httpx.NewInvalidInputError("Missing required properties: "+strings.Join(missing, ", ")+".", "")
	}
	for _, p := range declared {
		if when := p.RequiredWhen; when != nil && isEmptyProperty(submitted[p.Name]) && requiredNow(p, submitted) {
			return httpx.NewInvalidInputError(fmt.Sprintf("%s is required when %s includes %s.", p.Name, when.Property,
				strings.Join(when.AnyOf, " or ")), "")
		}
	}
	for name, value := range submitted {
		p := byName[name]
		if isEmptyProperty(value) {
			continue
		}
		if problem := propertyTypeProblem(p.Type, value); problem != "" {
			return httpx.NewInvalidInputError(fmt.Sprintf("The %s property must be %s.", name, problem), "")
		}
		if strings.HasSuffix(name, "_uris") {
			for _, v := range stringList(value) {
				if !clientURI(v) {
					return httpx.NewInvalidInputError(fmt.Sprintf("Each %s entry must be an absolute URI with no fragment: %q is not.", name, v), "")
				}
			}
		}
		if len(p.Options) == 0 {
			continue
		}
		values := stringList(value)
		if s, ok := value.(string); ok {
			values = []string{s}
		}
		for _, v := range values {
			if !slices.ContainsFunc(p.Options, func(o keymanager.Option) bool { return o.Value == v }) {
				permitted := make([]string, 0, len(p.Options))
				for _, o := range p.Options {
					permitted = append(permitted, o.Value)
				}
				return httpx.NewInvalidInputError(fmt.Sprintf("%q does not accept %q. Permitted here: %s.", name, v,
					strings.Join(permitted, ", ")), "")
			}
		}
	}
	return nil
}

// clientURI reports whether v can be one of a client's URIs (callback URLs and the like): an absolute
// URI with no fragment (RFC 7591). An http or https URL needs a host. Another scheme is accepted, as
// the private-use schemes of native apps are (com.example.app:/oauth2redirect, RFC 8252), except
// those that run code or read local data where a URI is opened.
func clientURI(v string) bool {
	u, err := url.Parse(v)
	if err != nil || u.Scheme == "" || strings.Contains(v, "#") {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	case "javascript", "data", "vbscript", "file":
		return false
	}
	return u.Opaque != "" || u.Host != "" || u.Path != ""
}

// requiredNow reports whether p's requiredWhen condition holds for submitted: the other property is,
// or for a list includes, one of the values.
func requiredNow(p keymanager.Property, submitted map[string]any) bool {
	if p.RequiredWhen == nil {
		return false
	}
	current := stringList(submitted[p.RequiredWhen.Property])
	if s, ok := submitted[p.RequiredWhen.Property].(string); ok {
		current = []string{s}
	}
	return slices.ContainsFunc(current, func(v string) bool { return slices.Contains(p.RequiredWhen.AnyOf, v) })
}

// propertyTypeProblem says what value should have been for a property of type typ, or "" when it is
// that already. A JSON number decodes as float64.
func propertyTypeProblem(typ string, value any) string {
	switch typ {
	case keymanager.PropertyTypeString, keymanager.PropertyTypeSelect:
		if _, ok := value.(string); !ok {
			return "a string"
		}
	case keymanager.PropertyTypeURI:
		s, _ := value.(string)
		if u, err := url.Parse(s); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "an absolute http(s) URL"
		}
	case keymanager.PropertyTypeNumber:
		if _, ok := value.(float64); !ok {
			return "a number"
		}
	case keymanager.PropertyTypeBoolean:
		if _, ok := value.(bool); !ok {
			return "true or false"
		}
	case keymanager.PropertyTypeStringList, keymanager.PropertyTypeMultiselect:
		items, ok := value.([]any)
		if ok && len(stringList(items)) == len(items) {
			return ""
		}
		return "a list of strings"
	}
	return ""
}

// declaredProperties keeps the members of a client read back from the identity provider that its type
// declares: the API's properties are those, and an identity provider answers with many more of its own.
func declaredProperties(declared []keymanager.Property, read map[string]any) map[string]any {
	out := make(map[string]any, len(declared))
	for _, p := range declared {
		if v, ok := read[p.Name]; ok {
			out[p.Name] = v
		}
	}
	return out
}

// withoutEmptyProperties is properties without the empty values validateKeyProperties lets through
// as left out, so they are left out of what reaches the identity provider too.
func withoutEmptyProperties(properties map[string]any) map[string]any {
	kept := make(map[string]any, len(properties))
	for name, value := range properties {
		if !isEmptyProperty(value) {
			kept[name] = value
		}
	}
	return kept
}

func isEmptyProperty(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(t) == ""
	case []any:
		return len(t) == 0
	}
	return false
}

// stringList reads a JSON array of strings; anything else is empty.
func stringList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// hasReason reports whether err is a key manager failure for one of reasons.
func hasReason(err error, reasons ...string) bool {
	var callErr *keymanager.CallError
	return errors.As(err, &callErr) && slices.Contains(reasons, callErr.Reason)
}

// upstreamStatus is the status the identity provider answered a failed call with, or 0.
func upstreamStatus(err error) int {
	var callErr *keymanager.CallError
	if errors.As(err, &callErr) {
		return callErr.UpstreamStatus
	}
	return 0
}

// oauth2KeyMaxScopes bounds the scopes a token request may ask for, as other lists are bounded.
const oauth2KeyMaxScopes = 50

// tokenScopes checks the scopes a token request asks for: at most 50, each one scope token (RFC 6749
// §3.3, so no spaces) of at most 255 characters, deduplicated.
func tokenScopes(raw []string) ([]string, error) {
	if len(raw) > oauth2KeyMaxScopes {
		return nil, httpx.NewInvalidInputError(fmt.Sprintf("At most %d scopes may be requested.", oauth2KeyMaxScopes), "")
	}
	scopes := uniqueTrimmed(raw)
	for _, sc := range scopes {
		if strings.ContainsFunc(sc, unicode.IsSpace) || utf8.RuneCountInString(sc) > identityProviderMaxName {
			return nil, httpx.NewInvalidInputError(fmt.Sprintf("The scope %q must be one word of at most 255 characters.", sc), "")
		}
	}
	return scopes, nil
}

// isPublicClient reports whether properties make a client public: no client authentication, or the
// WSO2 Identity Server and Asgardeo public client flag.
func isPublicClient(properties map[string]any) bool {
	method, _ := properties["token_endpoint_auth_method"].(string)
	public, _ := properties["ext_public_client"].(bool)
	return method == "none" || public
}

// refusePublicMadeConfidential refuses an update that turns a public client confidential: the identity
// provider then issues a secret, which an update never returns, leaving the key with no usable secret.
// The client is read only when the update would make it confidential; one that cannot be read is
// let through, as nothing says it was public.
func (s *oauth2KeyService) refusePublicMadeConfidential(ctx context.Context, key *models.OAuth2Key, km keymanager.KeyManager, properties map[string]any) error {
	_, setsMethod := properties["token_endpoint_auth_method"]
	_, setsPublic := properties["ext_public_client"]
	if (!setsMethod && !setsPublic) || isPublicClient(properties) {
		return nil
	}
	current, err := s.withRegistration(ctx, key, func(r *keymanager.Registration) (*keymanager.Key, error) {
		return km.GetKey(ctx, key.ConsumerKey, r)
	})
	// A client that cannot be read is let through: nothing says it was public, and the update itself
	// reports what is wrong with the client.
	if err == nil && current != nil && isPublicClient(current.Properties) {
		return &refusal{sentinel: utils.ErrOAuth2KeyImmutable, message: oauth2KeyPublicStaysPublic}
	}
	return nil
}

// oauth2KeyDocument renders an OAuth2 key as its document, with properties when they were read
// from the identity provider. The consumer secret and token endpoint are the caller's to add.
func oauth2KeyDocument(key *models.OAuth2Key, properties map[string]any) apiv1.OAuth2KeyDocument {
	uid, created, updated := key.ID.String(), key.CreatedAt, key.UpdatedAt
	return apiv1.OAuth2KeyDocument{
		ApiVersion: utils.DocumentGroupVersion,
		Kind:       utils.KindOAuth2Key,
		Metadata: apiv1.DocumentMetadata{
			Name: key.Handle, Uid: &uid, CreationTimestamp: &created,
		},
		Spec: apiv1.OAuth2KeySpec{IdentityProvider: key.IdentityProviderHandle, Properties: properties},
		Status: &apiv1.OAuth2KeyStatus{
			CreatedBy: key.CreatedBy, UpdateTimestamp: &updated,
			DisplayName: key.DisplayName, IdentityProviderDisplayName: key.IdentityProviderName, ConsumerKey: key.ConsumerKey,
		},
	}
}

// oauth2KeyAuditOptions describes an OAuth2 key for its audit record, never a secret or token.
func oauth2KeyAuditOptions(key *models.OAuth2Key) []audit.Option {
	return []audit.Option{
		audit.Org(key.OUID),
		audit.ResourceNamed(audit.ResourceOAuth2Key, key.Handle, key.DisplayName),
		audit.Detail("keyHandle", key.Handle),
		audit.Detail("displayName", key.DisplayName),
		audit.Detail("identityProviderHandle", key.IdentityProviderHandle),
	}
}
