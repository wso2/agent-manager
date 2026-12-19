// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"math"
	"net"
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
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Ported from the API Portal's OAuth2 keys (src/services/oauth2KeyService.js). An OAuth2 key is an
// OAuth2 client on one of the organization's key managers, registered there over DCR or, on a
// provision key manager, created there by hand and recorded here. The consumer secret is returned once
// and never stored, so a token request carries it. The RFC 7592 registration access token is
// stored, encrypted, because later reads and deletes of the client authenticate with it.

const (
	oauth2KeyMaxSecret    = 4096
	oauth2KeyMaxResources = 20
	// oauth2KeyRollbackTimeout bounds deleting a client that was registered but could not be recorded.
	oauth2KeyRollbackTimeout = 30 * time.Second

	oauth2KeyKeyManagerImmutable = "A key stays on the key manager it was created on. Create a new key on the " +
		"other key manager instead."
	oauth2KeyClientImmutable = "A recorded client's consumer key cannot be changed. Add a new key for the other client instead."
	// oauth2KeyPublicStaysPublic: the secret a key manager issues to a client made confidential
	// would be shown nowhere, since an update never returns one.
	oauth2KeyClientTypeUnknown = "The key manager did not say whether this client is public, so the update is refused: it could " +
		"turn a public client confidential. Try again."
	oauth2KeyPublicStaysPublic = "A public client cannot be made confidential here: the secret the key manager would " +
		"issue for it is shown only when a client is created. Register a new OAuth2 client instead."
)

// OAuth2KeyService manages an organization's OAuth2 keys.
type OAuth2KeyService interface {
	// List returns a page of the organization's OAuth2 keys, without their properties. A
	// non-empty keyManager keeps only the keys on that key manager.
	List(ctx context.Context, ouID, keyManager string, page repositories.Page) (*spec.OAuth2KeyListResponse, error)
	// Get returns the key with the given handle, its properties read back from the key manager.
	Get(ctx context.Context, ouID, handle string) (*spec.OAuth2Key, error)
	// Create registers or records a client on a key manager under handle. The response carries the
	// consumer secret.
	Create(ctx context.Context, ouID, handle string, req *spec.OAuth2KeyRequest) (*spec.OAuth2Key, error)
	// Update replaces the client's properties at the key manager and writes back its name. The
	// response never carries a consumer secret.
	Update(ctx context.Context, ouID, handle string, req *spec.OAuth2KeyRequest) (*spec.OAuth2Key, error)
	// Delete deletes the client at the key manager, then the key. keepClient deletes only the key,
	// leaving the client at the key manager: the way out when the key manager cannot confirm
	// a delete, or can no longer be reached.
	Delete(ctx context.Context, ouID, handle string, keepClient bool) error
	// GenerateToken requests an access token with the key's consumer key and the supplied consumer secret.
	GenerateToken(ctx context.Context, ouID, handle string, req *spec.OAuth2KeyTokenRequest) (*spec.OAuth2KeyTokenResponse, error)
}

type oauth2KeyService struct {
	repo        repositories.OAuth2KeyRepository
	keyManagers KeyManagerService
	maxPerOrg   int64
	// allowHTTP accepts plain http client URLs (callbacks and the like), as for key manager endpoints:
	// local development only.
	allowHTTP bool
	logger    *slog.Logger
}

// NewOAuth2KeyService constructs an OAuth2KeyService. An organization may have at most
// cfg.OAuth2KeyMaxPerOrg keys.
func NewOAuth2KeyService(repo repositories.OAuth2KeyRepository, keyManagers KeyManagerService, cfg config.Config, logger *slog.Logger) OAuth2KeyService {
	return &oauth2KeyService{
		repo: repo, keyManagers: keyManagers, maxPerOrg: int64(cfg.OAuth2KeyMaxPerOrg),
		allowHTTP: cfg.KeyManagerAllowHTTPEndpoints, logger: logger,
	}
}

func (s *oauth2KeyService) List(ctx context.Context, ouID, keyManager string, page repositories.Page) (*spec.OAuth2KeyListResponse, error) {
	keys, total, err := s.repo.List(ctx, ouID, strings.TrimSpace(keyManager), page)
	if err != nil {
		return nil, fmt.Errorf("failed to list OAuth2 keys: %w", err)
	}
	list := make([]spec.OAuth2Key, 0, len(keys))
	for i := range keys {
		list = append(list, oauth2KeyResponse(&keys[i], nil))
	}
	return &spec.OAuth2KeyListResponse{
		Count: int32(len(list)), List: list, Pagination: pagination(page, total), //nolint:gosec // bounded by the org's rows
	}, nil
}

func (s *oauth2KeyService) Get(ctx context.Context, ouID, handle string) (*spec.OAuth2Key, error) {
	key, km, drv, err := s.load(ctx, ouID, handle)
	if err != nil {
		return nil, err
	}
	// A driver with no read reports no properties rather than failing: the key is still there.
	properties := map[string]any{}
	read, err := s.withRegistration(ctx, key, func(r *keymanager.Registration) (*keymanager.Key, error) {
		return drv.GetKey(ctx, key.ConsumerKey, r)
	})
	switch {
	case err == nil:
		properties = declaredProperties(drv.Properties(), read.Properties)
	case !hasReason(err, keymanager.ReasonUnsupportedOperation):
		return nil, err
	}
	// A client made in the identity server is known here only by what was recorded: its name is the
	// key's, so the edit page opens with it.
	if !km.RegistersClients() {
		properties["client_name"] = key.DisplayName
	}
	doc := oauth2KeyResponse(key, properties)
	doc.TokenEndpoint = utils.StrAsStrPointerIfNotEmpty(km.Config.TokenEndpoint)
	return &doc, nil
}

func (s *oauth2KeyService) Create(ctx context.Context, ouID, handle string, req *spec.OAuth2KeyRequest) (*spec.OAuth2Key, error) {
	if req == nil || strings.TrimSpace(req.KeyManager) == "" {
		return nil, utils.NewInvalidInputError("The keyManager field is required.", "")
	}
	handle, err := resourceName(handle, "OAuth2 key")
	if err != nil {
		return nil, err
	}
	// Checked before the client exists at the key manager, so a taken name registers nothing there.
	if _, err := s.repo.Get(ctx, ouID, handle); err == nil {
		return nil, utils.ErrOAuth2KeyHandleTaken
	} else if !errors.Is(err, utils.ErrOAuth2KeyNotFound) {
		return nil, err
	}
	// Checked before the client exists at the key manager too, so a full organization registers nothing
	// there; the repository checks again as it records the key.
	if count, err := s.repo.Count(ctx, ouID); err != nil {
		return nil, err
	} else if count >= s.maxPerOrg {
		return nil, fmt.Errorf("%w (%d)", utils.ErrOAuth2KeyLimitReached, s.maxPerOrg)
	}
	km, drv, err := s.keyManagers.Driver(ctx, ouID, req.KeyManager)
	if err != nil {
		return nil, err
	}
	if err := validateKeyProperties(KeyProperties(km, drv), req.Properties, s.allowHTTP); err != nil {
		return nil, err
	}
	req.Properties = withoutEmptyProperties(req.Properties)
	name, err := clientName(req.Properties)
	if err != nil {
		return nil, err
	}
	// The consumer_key column holds 255 characters; a longer one would fail only as it is written.
	if consumerKey, _ := req.Properties["consumerKey"].(string); utf8.RuneCountInString(strings.TrimSpace(consumerKey)) > keyManagerMaxName {
		return nil, utils.NewInvalidInputError("The consumerKey property must be at most 255 characters.", "")
	}

	key := &models.OAuth2Key{
		ID: uuid.Must(uuid.NewV7()), OUID: ouID, Handle: handle, KeyManagerID: km.ID, DisplayName: name,
		KeyManagerHandle: km.Handle, KeyManagerName: km.DisplayName, RegisteredAt: km.Config.RegistrationEndpoint,
		TokenEndpointAt: km.Config.TokenEndpoint,
		CreatedBy:       utils.StrAsStrPointerIfNotEmpty(audit.BuildEvent(ctx, audit.ActionOAuth2KeyCreate).ActorID),
	}
	// Recorded before the client exists at the key manager: a client the platform issued must not
	// exist without a record of who asked for it.
	attempt, err := audit.Begin(ctx, audit.ActionOAuth2KeyCreate, oauth2KeyAuditOptions(key)...)
	if err != nil {
		return nil, err
	}
	issued, rollback, err := s.register(ctx, drv, key, req.Properties)
	outcome := []audit.Option{audit.Detail("consumerKey", key.ConsumerKey)}
	if rollback != "" {
		outcome = append(outcome, audit.Detail("rollback", rollback))
	}
	attempt.Complete(ctx, err, outcome...)
	if err != nil {
		return nil, err
	}
	withCorrelation(ctx, s.logger).Info("OAuth2 key created", "ouID", ouID, "key", key.Handle, "keyManager", km.Handle)
	doc := oauth2KeyResponse(key, issued.Properties)
	doc.ConsumerSecret = utils.StrAsStrPointerIfNotEmpty(issued.ConsumerSecret)
	if issued.ConsumerSecret != "" && issued.ConsumerSecretExpiresAt > 0 {
		expires := time.Unix(issued.ConsumerSecretExpiresAt, 0).UTC()
		doc.ConsumerSecretExpiresAt = &expires
	}
	doc.TokenEndpoint = utils.StrAsStrPointerIfNotEmpty(km.Config.TokenEndpoint)
	return &doc, nil
}

// Rollback outcomes, recorded on the create's outcome record when the new client could not be saved.
const (
	// rollbackDeleted: the client was deleted at the key manager again.
	rollbackDeleted = "deleted"
	// rollbackFailed: the delete failed, so the client is orphaned at the key manager.
	rollbackFailed = "failed"
	// rollbackSkipped: the client id is already recorded for another key, so it is that key's client
	// and is not deleted.
	rollbackSkipped = "skipped"
)

// register creates the client at the key manager and records it. A client that cannot be recorded is
// deleted again: nothing here could reach it to revoke it later. The rollback outcome is returned for
// the create's audit record, empty when nothing was rolled back.
func (s *oauth2KeyService) register(ctx context.Context, drv keymanager.KeyManager, key *models.OAuth2Key, properties map[string]any) (*keymanager.Key, string, error) {
	issued, err := drv.CreateKey(ctx, properties)
	if err != nil {
		return nil, "", err
	}
	if issued.ConsumerKey == "" {
		return nil, "", &keymanager.CallError{
			Reason: keymanager.ReasonUpstreamError, Message: "Its registration response has no client_id.",
			Detail: drv.Type() + ": registration returned no client_id",
		}
	}
	key.ConsumerKey, key.Config.RegistrationClientURI = issued.ConsumerKey, issued.Registration.ClientURI
	key.RegistrationToken = issued.Registration.AccessToken
	if err = s.repo.Create(ctx, key); err == nil {
		return issued, "", nil
	}
	// A key manager that answers a registration with an existing client (an idempotent one) hands back
	// a client another key already records: deleting it would break that key.
	if errors.Is(err, utils.ErrOAuth2KeyClientTaken) {
		withCorrelation(ctx, s.logger).Warn("OAuth2 client already recorded for another key; not rolled back",
			"ouID", key.OUID, "keyManager", key.KeyManagerHandle, "consumerKey", issued.ConsumerKey)
		return nil, rollbackSkipped, err
	}
	// On a context of its own: the caller may be gone, which is no reason to leave the client behind.
	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oauth2KeyRollbackTimeout)
	defer cancel()
	if rollbackErr := drv.DeleteKey(rollbackCtx, issued.ConsumerKey, &issued.Registration); rollbackErr != nil {
		withCorrelation(ctx, s.logger).Error("Orphaned OAuth2 client: registered at the key manager, not recorded, and not rolled back. Delete it at the key manager.",
			"ouID", key.OUID, "keyManager", key.KeyManagerHandle, "consumerKey", issued.ConsumerKey, "error", rollbackErr)
		return nil, rollbackFailed, err
	}
	return nil, rollbackDeleted, err
}

func (s *oauth2KeyService) Update(ctx context.Context, ouID, handle string, req *spec.OAuth2KeyRequest) (*spec.OAuth2Key, error) {
	if req == nil {
		return nil, utils.NewInvalidInputError("The spec is required.", "")
	}
	key, km, drv, err := s.load(ctx, ouID, handle)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.KeyManager) != key.KeyManagerHandle {
		return nil, &refusal{sentinel: utils.ErrOAuth2KeyImmutable, message: oauth2KeyKeyManagerImmutable}
	}
	// The same contract as create: an update can set what a create can, so it is checked the same way.
	if err := validateKeyProperties(KeyProperties(km, drv), req.Properties, s.allowHTTP); err != nil {
		return nil, err
	}
	req.Properties = withoutEmptyProperties(req.Properties)
	name, err := clientName(req.Properties)
	if err != nil {
		return nil, err
	}
	provision := !km.RegistersClients()
	if consumerKey, _ := req.Properties["consumerKey"].(string); provision && strings.TrimSpace(consumerKey) != key.ConsumerKey {
		return nil, &refusal{sentinel: utils.ErrOAuth2KeyImmutable, message: oauth2KeyClientImmutable}
	}

	key.UpdatedBy = utils.StrAsStrPointerIfNotEmpty(audit.BuildEvent(ctx, audit.ActionOAuth2KeyUpdate).ActorID)
	// The intent comes before any call to the key manager: the preflight read can already rotate
	// the stored registration token.
	attempt, err := audit.Begin(ctx, audit.ActionOAuth2KeyUpdate,
		append(oauth2KeyAuditOptions(key), audit.Detail("consumerKey", key.ConsumerKey))...)
	if err != nil {
		return nil, err
	}
	// The key manager first: it holds the client's properties, so a failed call leaves nothing
	// changed here either. A provision key manager's client is not the platform's to
	// change: only the name recorded here is.
	updated := &keymanager.Key{Properties: req.Properties}
	if !provision {
		err = s.refusePublicMadeConfidential(ctx, key, drv, req.Properties)
		if err == nil {
			updated, err = s.withRegistration(ctx, key, func(r *keymanager.Registration) (*keymanager.Key, error) {
				return drv.UpdateKey(ctx, key.ConsumerKey, req.Properties, r)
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
	withCorrelation(ctx, s.logger).Info("OAuth2 key updated", "ouID", ouID, "key", key.Handle, "keyManager", key.KeyManagerHandle)
	// No consumer secret, although RFC 7592 servers echo the client's secret in every update response:
	// the secret was shown once, at creation, and an update must not hand it to whoever may edit the
	// key. None of the supported identity servers issues a new secret on an update.
	doc := oauth2KeyResponse(key, declaredProperties(drv.Properties(), updated.Properties))
	doc.TokenEndpoint = utils.StrAsStrPointerIfNotEmpty(km.Config.TokenEndpoint)
	return &doc, nil
}

// clientName is a key's client_name property, the name it is listed under.
func clientName(properties map[string]any) (string, error) {
	name, _ := properties["client_name"].(string)
	if name = strings.TrimSpace(name); utf8.RuneCountInString(name) > keyManagerMaxName {
		return "", utils.NewInvalidInputError("The client_name property must be at most 255 characters.", "")
	}
	return name, nil
}

func (s *oauth2KeyService) Delete(ctx context.Context, ouID, handle string, keepClient bool) error {
	// Keeping the client is the way out when the key manager can't be used, so it needs neither
	// the driver nor the stored registration token, which may not even open.
	var key *models.OAuth2Key
	var drv keymanager.KeyManager
	var err error
	if keepClient {
		key, err = s.repo.Get(ctx, ouID, strings.TrimSpace(handle))
	} else {
		key, _, drv, err = s.load(ctx, ouID, handle)
	}
	if err != nil {
		return err
	}
	// The client stays at the key manager when asked to, and always for a key manager whose clients are
	// made at the identity server (provision): its driver never deletes one, so the record says so.
	clientKept := keepClient || drv.KeyCreation() == keymanager.KeyCreationProvide
	attempt, err := audit.Begin(ctx, audit.ActionOAuth2KeyDelete,
		append(oauth2KeyAuditOptions(key), audit.Detail("consumerKey", key.ConsumerKey), audit.Detail("clientKept", clientKept))...)
	if err != nil {
		return err
	}
	// The client first: dropping the key before the key manager confirms would leave a live client
	// nothing here can reach. One already gone is the state asked for. Asked to keep the client, the
	// caller has accepted that it stays live; a provision key manager's client was never the platform's
	// to delete.
	if clientKept {
		withCorrelation(ctx, s.logger).Warn("Deleting the OAuth2 key only; its client stays at the key manager", "ouID", ouID, "key", key.Handle)
	} else {
		_, err = s.withRegistration(ctx, key, func(r *keymanager.Registration) (*keymanager.Key, error) {
			return nil, drv.DeleteKey(ctx, key.ConsumerKey, r)
		})
	}
	if hasReason(err, keymanager.ReasonClientNotFound) {
		withCorrelation(ctx, s.logger).Warn("OAuth2 client already absent at the key manager; deleting the key only", "ouID", ouID, "key", key.Handle)
		err = nil
	}
	deletion := deletionOutcome(clientKept, err)
	if err == nil {
		err = s.repo.Delete(ctx, ouID, key.ID)
	}
	attempt.Complete(ctx, err, audit.Detail("deletion", deletion))
	if err != nil {
		return err
	}
	withCorrelation(ctx, s.logger).Info("OAuth2 key deleted", "ouID", ouID, "key", key.Handle, "deletion", deletion)
	return nil
}

// The outcomes of deleting a key's client, for the audit record: only confirmed and detached remove the
// key.
const (
	deletionConfirmed   = "confirmed"
	deletionDetached    = "detached"
	deletionPending     = "pending"
	deletionUnconfirmed = "unconfirmed"
)

// deletionOutcome is what deleting a key's client came to, given whether the client was kept on purpose
// and the key manager's answer (nil once confirmed, a client already gone included).
func deletionOutcome(clientKept bool, err error) string {
	switch {
	case clientKept:
		return deletionDetached
	case err == nil:
		return deletionConfirmed
	case hasReason(err, keymanager.ReasonDeletePending):
		return deletionPending
	default:
		return deletionUnconfirmed
	}
}

func (s *oauth2KeyService) GenerateToken(ctx context.Context, ouID, handle string, req *spec.OAuth2KeyTokenRequest) (*spec.OAuth2KeyTokenResponse, error) {
	if req == nil || req.ConsumerSecret == "" || utf8.RuneCountInString(req.ConsumerSecret) > oauth2KeyMaxSecret {
		return nil, utils.NewInvalidInputError("The consumerSecret field is required, and at most 4096 characters.", "")
	}
	if req.ValidityPeriod != nil && *req.ValidityPeriod < 1 {
		return nil, utils.NewInvalidInputError("The validityPeriod field must be at least 1 second.", "")
	}
	resources, err := resourceIndicators(req.Resources)
	if err != nil {
		return nil, err
	}
	key, _, drv, err := s.load(ctx, ouID, handle)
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
	token, err := s.requestToken(ctx, key, drv, req.ConsumerSecret, opts)
	attempt.Complete(ctx, err)
	if err != nil {
		return nil, err
	}
	withCorrelation(ctx, s.logger).Info("OAuth2 key token issued", "ouID", ouID, "key", key.Handle, "keyManager", key.KeyManagerHandle)
	// A key manager that leaves scope out granted exactly those requested (RFC 6749 §5.1).
	granted := strings.Fields(token.Scope)
	if !token.ScopeReported {
		granted = opts.Scopes
	}
	return &spec.OAuth2KeyTokenResponse{
		AccessToken: token.AccessToken, TokenType: token.TokenType,
		ExpiresIn: int32(min(token.ExpiresIn, 1<<31-1)), //nolint:gosec // clamped to int32
		Scopes:    append([]string{}, granted...), ScopesReported: token.ScopeReported,
	}, nil
}

// requestToken reads the client back for how it authenticates, then asks its key manager for a
// token with the client credentials grant.
func (s *oauth2KeyService) requestToken(ctx context.Context, key *models.OAuth2Key, drv keymanager.KeyManager, secret string, opts keymanager.TokenOptions) (*keymanager.Token, error) {
	// Where the secret goes is the client's own registration; sent the wrong way it earns a bare 401,
	// indistinguishable from a wrong secret. A driver that cannot read a client, a read the identity
	// provider refuses, or a client whose registration says nothing, falls back to client_secret_basic,
	// which is what a server assumes when a registration does not say. Any other failure is reported
	// as it is: a token request would only fail behind it with a less telling error.
	meta := map[string]any{}
	read, err := s.withRegistration(ctx, key, func(r *keymanager.Registration) (*keymanager.Key, error) {
		return drv.GetKey(ctx, key.ConsumerKey, r)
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

	token, err := drv.RequestToken(ctx, key.ConsumerKey, secret, opts)
	if err != nil && opts.AuthMethod == "" && hasReason(err, keymanager.ReasonTokenRequestRejected) {
		// The client's method is unknown (a client made at the key manager, or one that could not be read
		// back), and some take the secret only in the body. Tried once that way, as golang.org/x/oauth2
		// does when it auto-detects; a wrong secret fails both ways and keeps the first answer, while a
		// retry that could not get an answer at all says so.
		opts.AuthMethod = "client_secret_post"
		retried, retryErr := drv.RequestToken(ctx, key.ConsumerKey, secret, opts)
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
		return nil, utils.NewInvalidInputError(fmt.Sprintf("At most %d resources may be requested.", oauth2KeyMaxResources), "")
	}
	for _, r := range resources {
		// url.Parse accepts a space or a raw "é" and escapes it only when re-serialized, which this does
		// not do: the value is passed on as written, so it must already be URI syntax.
		if u, err := url.Parse(r); err != nil || u.Scheme == "" || u.Fragment != "" || strings.Contains(r, "#") ||
			!uriSyntax(r) || len(r) > keyManagerMaxURL {
			return nil, utils.NewInvalidInputError(fmt.Sprintf("The resource %q must be an absolute URI with no fragment.", r), "")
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

// load reads a key with its stored registration token, and builds its key manager's driver.
func (s *oauth2KeyService) load(ctx context.Context, ouID, handle string) (*models.OAuth2Key, *models.KeyManager, keymanager.KeyManager, error) {
	key, err := s.repo.GetWithSecret(ctx, ouID, strings.TrimSpace(handle))
	if err != nil {
		return nil, nil, nil, err
	}
	km, drv, err := s.keyManagers.Driver(ctx, ouID, key.KeyManagerHandle)
	if err != nil {
		return nil, nil, nil, err
	}
	return key, km, drv, nil
}

// registrationRetries bounds how often withRegistration retries a call whose registration token was
// refused.
const registrationRetries = 3

// withRegistration runs an RFC 7592 call on the key's client with its stored registration, and
// keeps that registration current. RFC 7592 lets a key manager issue a new access token on any call
// (Keycloak does on every update and refuses the old one at once), so a new one is stored. A stored
// token the key manager no longer accepts is dropped, and the call retried with whatever is
// stored then: a newer token, or none, which means the platform's provisioning credential.
func (s *oauth2KeyService) withRegistration(ctx context.Context, key *models.OAuth2Key, call func(*keymanager.Registration) (*keymanager.Key, error)) (*keymanager.Key, error) {
	result, _, err := s.withRegistrationChange(ctx, key, call)
	return result, err
}

// registrationChange is what a call did to a key's stored registration token: nothing, rotated it
// (stored a new one the key manager issued) or cleared it (dropped one it refused).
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
		if s.saveRegistration(ctx, key, result.Registration.AccessToken, reg.AccessToken) {
			change = registrationRotated
		}
	}
	// RFC 7592 lets the key manager rotate the registration token on any call (a read, an update, a
	// delete, or the read before a token request), and one it rejects is dropped. The call is recorded
	// by its own route; what it changed in storage is recorded here, whichever call it was.
	if change != registrationUnchanged {
		audit.RecordAncillary(ctx, audit.ActionOAuth2KeyRotateRegistrationToken,
			append(oauth2KeyAuditOptions(key), audit.Detail("consumerKey", key.ConsumerKey), audit.Detail("change", string(change)))...)
	}
	return result, change, err
}

// saveRegistration stores a new registration token in place of replaced, the one the call used, and
// reports whether it was stored. A request running alongside may have stored or removed a token
// since; then this one is not stored, since the key manager may have issued it before that one.
// Best effort: the call it follows has succeeded, and a stale token is recovered from next time.
func (s *oauth2KeyService) saveRegistration(ctx context.Context, key *models.OAuth2Key, token, replaced string) bool {
	key.RegistrationToken = token
	stored, err := s.repo.SetRegistration(ctx, key, replaced)
	if err != nil {
		withCorrelation(ctx, s.logger).Error("Failed to store the OAuth2 key's registration token", "key", key.Handle, "error", err)
		return false
	}
	if !stored {
		withCorrelation(ctx, s.logger).Info("Not storing the OAuth2 key's new registration token: another request changed the stored one", "key", key.Handle)
	}
	return stored
}

// validateKeyProperties checks submitted against the properties the driver declares: none undeclared,
// every required one present (requiredWhen included), each of its declared type, and a choice among
// a property's options. A key manager rejecting what got through says so in its own words, but only
// after a round trip, and some accept a malformed member silently. URLs must be https unless allowHTTP.
func validateKeyProperties(declared []keymanager.Property, submitted map[string]any, allowHTTP bool) error {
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
		return utils.NewInvalidInputError("This key manager does not accept the properties: "+strings.Join(unknown, ", ")+".", "")
	case len(missing) > 0:
		return utils.NewInvalidInputError("Missing required properties: "+strings.Join(missing, ", ")+".", "")
	}
	for _, p := range declared {
		if when := p.RequiredWhen; when != nil && isEmptyProperty(submitted[p.Name]) && requiredNow(p, submitted) {
			return utils.NewInvalidInputError(fmt.Sprintf("%s is required when %s includes %s.", p.Name, when.Property,
				strings.Join(when.AnyOf, " or ")), "")
		}
	}
	for name, value := range submitted {
		p := byName[name]
		if isEmptyProperty(value) {
			continue
		}
		if problem := propertyTypeProblem(p.Type, value, allowHTTP); problem != "" {
			return utils.NewInvalidInputError(fmt.Sprintf("The %s property must be %s.", name, problem), "")
		}
		if problem := numberBoundsProblem(p, value); problem != "" {
			return utils.NewInvalidInputError(fmt.Sprintf("The %s property must be %s.", name, problem), "")
		}
		if strings.HasSuffix(name, "_uris") {
			for _, v := range stringList(value) {
				if !clientURI(v, allowHTTP) {
					return utils.NewInvalidInputError(fmt.Sprintf("Each %s entry must be an absolute URI with no fragment or "+
						"user information, using %s or a native app's own scheme: %q is not.", name, redirectSchemes(allowHTTP), v), "")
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
				return utils.NewInvalidInputError(fmt.Sprintf("%q does not accept %q. Permitted here: %s.", name, v,
					strings.Join(permitted, ", ")), "")
			}
		}
	}
	return nil
}

// clientURI reports whether v can be one of a client's URIs (callback URLs and the like): an absolute
// URI with no fragment (RFC 7591). A web URL must be https and have a host; plain http only when
// allowHTTP, as for key manager endpoints, since an authorization code or token sent to it travels in
// the clear (RFC 9700 §2.1). Another scheme is accepted, as the private-use schemes of native apps are
// (com.example.app:/oauth2redirect, RFC 8252), except those that run code or read local data where a
// URI is opened.
func clientURI(v string, allowHTTP bool) bool {
	u, err := url.Parse(v)
	if err != nil || u.Scheme == "" || strings.Contains(v, "#") || u.User != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u.Host != ""
	case "http":
		// A native app's loopback redirect (RFC 8252 §7.3) never leaves the device, so it needs no
		// setting that would also allow plain http everywhere else.
		return u.Host != "" && (allowHTTP || isLoopbackHost(u.Hostname()))
	case "javascript", "data", "vbscript", "file":
		return false
	}
	return u.Opaque != "" || u.Host != "" || u.Path != ""
}

// isLoopbackHost reports whether host is the loopback interface: an IP literal in 127.0.0.0/8 or
// ::1, or localhost, which RFC 8252 §8.3 allows though it prefers the literal.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// numberBoundsProblem says what a number property's value should have been, or "" when it is within
// bounds: a whole number of at least 1 (every number property is a lifetime in seconds), and at most
// the property's Max when it has one.
func numberBoundsProblem(p keymanager.Property, value any) string {
	n, ok := value.(float64)
	if p.Type != keymanager.PropertyTypeNumber || !ok {
		return ""
	}
	switch {
	case n < 1 || n != math.Trunc(n):
		return "a whole number of at least 1"
	case p.Max > 0 && n > p.Max:
		return fmt.Sprintf("at most %d", int64(p.Max))
	}
	return ""
}

// redirectSchemes names the web URL schemes a client's redirect URI may use.
func redirectSchemes(allowHTTP bool) string {
	if allowHTTP {
		return "http(s)"
	}
	return "https, http on a loopback address,"
}

// webSchemes names the web URL schemes a client URL may use.
func webSchemes(allowHTTP bool) string {
	if allowHTTP {
		return "http(s)"
	}
	return "https"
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
// that already. A JSON number decodes as float64. A URL must be https unless allowHTTP.
func propertyTypeProblem(typ string, value any, allowHTTP bool) string {
	switch typ {
	case keymanager.PropertyTypeString, keymanager.PropertyTypeSelect:
		if _, ok := value.(string); !ok {
			return "a string"
		}
	case keymanager.PropertyTypeURI:
		s, _ := value.(string)
		if u, err := url.Parse(s); err != nil || u.Host == "" || (u.Scheme != "https" && (u.Scheme != "http" || !allowHTTP)) {
			return "an absolute " + webSchemes(allowHTTP) + " URL"
		} else if u.User != nil || strings.Contains(s, "#") {
			return "an absolute " + webSchemes(allowHTTP) + " URL with no user information or fragment"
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

// declaredProperties keeps the members of a client read back from the key manager that its type
// declares: the API's properties are those, and a key manager answers with many more of its own.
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
// as left out, so they are left out of what reaches the key manager too.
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

// upstreamStatus is the status the key manager answered a failed call with, or 0.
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
		return nil, utils.NewInvalidInputError(fmt.Sprintf("At most %d scopes may be requested.", oauth2KeyMaxScopes), "")
	}
	scopes := uniqueTrimmed(raw)
	for _, sc := range scopes {
		if strings.ContainsFunc(sc, unicode.IsSpace) || utf8.RuneCountInString(sc) > keyManagerMaxName {
			return nil, utils.NewInvalidInputError(fmt.Sprintf("The scope %q must be one word of at most 255 characters.", sc), "")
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
// The client is read whenever the update could change that: when it makes the client confidential, and
// when it leaves both settings out, which a driver that replaces the client's metadata would reset to
// the server's default. A public client keeps its setting when the update leaves it out. A client that
// cannot be read is refused rather than let through, since nothing then says it was not public.
func (s *oauth2KeyService) refusePublicMadeConfidential(ctx context.Context, key *models.OAuth2Key, drv keymanager.KeyManager, properties map[string]any) error {
	_, setsMethod := properties["token_endpoint_auth_method"]
	_, setsPublic := properties["ext_public_client"]
	states := setsMethod || setsPublic
	if states && isPublicClient(properties) {
		return nil
	}
	current, err := s.withRegistration(ctx, key, func(r *keymanager.Registration) (*keymanager.Key, error) {
		return drv.GetKey(ctx, key.ConsumerKey, r)
	})
	if err != nil {
		return err
	}
	if current == nil {
		return &refusal{sentinel: utils.ErrOAuth2KeyImmutable, message: oauth2KeyClientTypeUnknown}
	}
	if !isPublicClient(current.Properties) {
		return nil
	}
	if states {
		return &refusal{sentinel: utils.ErrOAuth2KeyImmutable, message: oauth2KeyPublicStaysPublic}
	}
	for _, member := range []string{"token_endpoint_auth_method", "ext_public_client"} {
		if v, ok := current.Properties[member]; ok {
			properties[member] = v
		}
	}
	return nil
}

// oauth2KeyResponse renders an OAuth2 key for the API, with properties when they were read from the
// key manager. The consumer secret and token endpoint are the caller's to add.
func oauth2KeyResponse(key *models.OAuth2Key, properties map[string]any) spec.OAuth2Key {
	return spec.OAuth2Key{
		Name:                  key.Handle,
		KeyManager:            key.KeyManagerHandle,
		Properties:            properties,
		CreatedBy:             key.CreatedBy,
		DisplayName:           key.DisplayName,
		KeyManagerDisplayName: key.KeyManagerName,
		ConsumerKey:           key.ConsumerKey,
		CreatedAt:             key.CreatedAt,
		UpdatedAt:             key.UpdatedAt,
	}
}

// oauth2KeyAuditOptions describes an OAuth2 key for its audit record, never a secret or token.
func oauth2KeyAuditOptions(key *models.OAuth2Key) []audit.Option {
	return []audit.Option{
		audit.Org(key.OUID),
		audit.ResourceNamed(audit.ResourceOAuth2Key, key.Handle, key.DisplayName),
		audit.Detail("keyHandle", key.Handle),
		audit.Detail("displayName", key.DisplayName),
		audit.Detail("keyManagerHandle", key.KeyManagerHandle),
	}
}
