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
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"

	// Registers the built-in key manager drivers.
	_ "github.com/wso2/agent-manager/agent-manager-service/clients/keymanager/drivers"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/oidc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Ported from the API Portal's key manager registration (src/services/keyManagerService.js). An
// identity provider is an OAuth2 authorization server that issues tokens for an organization's
// applications. Its type is the identity server product, and the platform registers OAuth2
// applications on it over Dynamic Client Registration with that type's driver; a provision one only
// records client IDs created there.

// reservedIdentityProviderHandles are owned by static sibling routes under /identity-providers/, so no
// identity provider may hold them: POST /identity-providers/discover would never reach it.
var reservedIdentityProviderHandles = []string{"discover"}

const (
	identityProviderMaxName        = 255
	identityProviderMaxDescription = 1024
	identityProviderMaxURL         = 2048
	identityProviderMaxSecret      = 4096
	identityProviderMaxScheme      = 64
	// identityProviderMaxListItems bounds the request's lists (scopes, grant types) before they are
	// deduplicated, so their size cannot make that work grow without limit.
	identityProviderMaxListItems = 50

	identityProviderDiscoveryFailed = "The discovery document could not be read from that URL. Check the address, or enter the endpoints by hand."

	identityProviderTypeImmutable = "An identity provider's type cannot be changed after it is created: applications " +
		"already created for it exist at the original identity server, and a different driver cannot manage them. " +
		"Register a new identity provider instead."

	// driverCacheTTL bounds how long a built driver, and the provisioning token its requester holds,
	// is reused. The cache key carries the identity provider's revision, so an edit is seen at once.
	driverCacheTTL = 10 * time.Minute
)

// IdentityProviderService manages an organization's identity providers.
type IdentityProviderService interface {
	// List returns a page of the organization's identity providers as documents.
	List(ctx context.Context, ouID string, page repositories.Page) (*apiv1.IdentityProviderListResponse, error)
	// Get returns the identity provider with the given handle.
	Get(ctx context.Context, ouID, handle string) (*apiv1.IdentityProviderDocument, error)
	// Create registers an identity provider under handle.
	Create(ctx context.Context, ouID, handle string, req *apiv1.IdentityProviderSpec) (*apiv1.IdentityProviderDocument, error)
	// Update replaces the identity provider's spec. Except on a provision one, provisioning left out keeps
	// its stored value, and a provisioning secret left out keeps the stored one while the authentication
	// method is unchanged. The type is fixed at creation.
	Update(ctx context.Context, ouID, handle string, req *apiv1.IdentityProviderSpec) (*apiv1.IdentityProviderDocument, error)
	// Delete removes the identity provider and its stored credential.
	Delete(ctx context.Context, ouID, handle string) error
	// Configurations lists the identity provider types the platform registers applications on, for the
	// settings.
	Configurations() []apiv1.IdentityProviderConfiguration
	// Discover reads the token, authorization and registration endpoints from a discovery document.
	// Nothing is stored.
	Discover(ctx context.Context, rawURL string) (*apiv1.IdentityProviderDiscoveryResponse, error)
	// Driver builds the driver for the identity provider with the given handle, authenticated with its
	// provisioning credential. Drivers are reused across requests while the identity provider is
	// unchanged, so the provisioning token they hold is too.
	Driver(ctx context.Context, ouID, handle string) (*models.IdentityProvider, keymanager.KeyManager, error)
}

// KeyProperties are the properties an OAuth2 key on idp takes: its driver's, with the grants narrowed
// to the ones the identity provider allows.
func KeyProperties(idp *models.IdentityProvider, km keymanager.KeyManager) []keymanager.Property {
	return keymanager.NarrowGrantTypes(km.Properties(), idp.Config.SupportedGrantTypes)
}

type identityProviderService struct {
	repo repositories.IdentityProviderRepository
	// allowPrivate skips the public-address checks on endpoints and discovery, for an identity server
	// inside the platform's network.
	allowPrivate bool
	// allowHTTP accepts plain http endpoints (local development only).
	allowHTTP bool
	logger    *slog.Logger
	drivers   driverCache
	// platformIssuer is the platform's own identity server, whose tokens are not an agent's identity.
	platformIssuer string
}

// identityProviderDiscoveryTimeout bounds discovery as a whole: reading the document and resolving
// the hosts of the endpoints it lists.
const identityProviderDiscoveryTimeout = 10 * time.Second

// withCorrelation is l with the request's correlation id, so a log line can be matched to the request
// and its audit record.
func withCorrelation(ctx context.Context, l *slog.Logger) *slog.Logger {
	return l.With("correlationId", logger.GetCorrelationId(ctx))
}

// driverCache keeps built drivers by organization, handle, row and revision.
type driverCache struct {
	mu      sync.Mutex
	entries map[string]cachedDriver
}

type cachedDriver struct {
	km      keymanager.KeyManager
	expires time.Time
}

func driverCacheKey(idp *models.IdentityProvider) string {
	// The row too: one deleted and recreated with the same handle could otherwise match the old
	// row's revision.
	return idp.OUID + "/" + idp.Handle + "@" + idp.ID.String() + "/" + idp.UpdatedAt.UTC().Format(time.RFC3339Nano)
}

func (c *driverCache) get(key string) (keymanager.KeyManager, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || time.Now().After(entry.expires) {
		delete(c.entries, key)
		return nil, false
	}
	return entry.km, true
}

// put caches km and returns it, unless another request cached a driver for the same revision first:
// that one is returned instead, so concurrent misses share one driver and the provisioning token it
// holds.
func (c *driverCache) put(key string, km keymanager.KeyManager) keymanager.KeyManager {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]cachedDriver{}
	}
	now := time.Now()
	for k, e := range c.entries {
		if now.After(e.expires) {
			delete(c.entries, k)
		}
	}
	if existing, ok := c.entries[key]; ok {
		return existing.km
	}
	c.entries[key] = cachedDriver{km: km, expires: now.Add(driverCacheTTL)}
	return km
}

// forget drops every cached driver of one identity provider, whatever its revision.
func (c *driverCache) forget(ouID, handle string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	prefix := ouID + "/" + handle + "@"
	for k := range c.entries {
		if strings.HasPrefix(k, prefix) {
			delete(c.entries, k)
		}
	}
}

// NewIdentityProviderService constructs an IdentityProviderService.
func NewIdentityProviderService(repo repositories.IdentityProviderRepository, cfg config.Config, logger *slog.Logger) IdentityProviderService {
	return &identityProviderService{
		repo: repo, allowPrivate: cfg.IdentityProviderAllowPrivateEndpoints, allowHTTP: cfg.IdentityProviderAllowHTTPEndpoints, logger: logger,
		platformIssuer: strings.TrimRight(strings.TrimSpace(cfg.Thunder.BaseURL), "/"),
	}
}

// refusal is a request refused because of an identity provider's or an OAuth2 key's current state rather
// than its shape. Error is the message shown to the caller; errors.Is matches the classification.
type refusal struct {
	sentinel error
	message  string
}

func (e *refusal) Error() string { return e.message }
func (e *refusal) Unwrap() error { return e.sentinel }

func refuseIdentityProviderChange(message string) error {
	return &refusal{sentinel: utils.ErrIdentityProviderImmutable, message: message}
}

func (s *identityProviderService) List(ctx context.Context, ouID string, page repositories.Page) (*apiv1.IdentityProviderListResponse, error) {
	idps, total, err := s.repo.List(ctx, ouID, page)
	if err != nil {
		return nil, fmt.Errorf("failed to list identity providers: %w", err)
	}
	list := make([]apiv1.IdentityProviderDocument, 0, len(idps))
	for i := range idps {
		list = append(list, identityProviderDocument(&idps[i]))
	}
	return &apiv1.IdentityProviderListResponse{
		Count: int32(len(list)), List: list, Pagination: pagination(page, total), //nolint:gosec // bounded by the org's rows
	}, nil
}

// pagination describes page of a collection of total items.
func pagination(page repositories.Page, total int64) *apiv1.Pagination {
	limit, offset, all := int32(page.Limit), int32(page.Offset), int32(min(total, 1<<31-1)) //nolint:gosec // clamped
	p := &apiv1.Pagination{Offset: &offset, Total: &all}
	if page.Limit > 0 {
		p.Limit = &limit
	}
	return p
}

func (s *identityProviderService) Get(ctx context.Context, ouID, handle string) (*apiv1.IdentityProviderDocument, error) {
	idp, err := s.repo.GetByHandle(ctx, ouID, strings.TrimSpace(handle))
	if err != nil {
		return nil, err
	}
	doc := identityProviderDocument(idp)
	return &doc, nil
}

func (s *identityProviderService) Create(ctx context.Context, ouID, handle string, req *apiv1.IdentityProviderSpec) (*apiv1.IdentityProviderDocument, error) {
	if req == nil {
		return nil, httpx.NewInvalidInputError("The spec is required.", "")
	}
	handle, err := documentName(handle, "identity provider", reservedIdentityProviderHandles...)
	if err != nil {
		return nil, err
	}
	idp := &models.IdentityProvider{OUID: ouID, Handle: handle, Type: strings.TrimSpace(req.Type)}
	switch {
	case idp.Type == models.IdentityProviderTypeProvision:
		if err := refuseProvisionFields(req); err != nil {
			return nil, err
		}
	case slices.Contains(registeringTypes(), idp.Type):
		if req.Provisioning == nil {
			return nil, httpx.NewInvalidInputError(fmt.Sprintf("An identity provider of type %s needs provisioning: the "+
				"registration endpoint and the credential the platform registers applications with.", idp.Type), "")
		}
	default:
		return nil, httpx.NewInvalidInputError(fmt.Sprintf("The type field must be one of: %s.",
			strings.Join(append(registeringTypes(), models.IdentityProviderTypeProvision), ", ")), "")
	}
	if err := s.applyCommon(ctx, idp, req); err != nil {
		return nil, err
	}
	if err := s.requireSoleAgentIDProvider(ctx, ouID, idp); err != nil {
		return nil, err
	}
	secretChanged := false
	// Validated before anything is written, so a rejected provisioning block leaves no half-made
	// identity provider behind.
	if req.Provisioning != nil {
		if secretChanged, err = s.applyProvisioning(ctx, idp, req.Provisioning, false); err != nil {
			return nil, err
		}
	}
	actor := utils.StrAsStrPointerIfNotEmpty(audit.BuildEvent(ctx, audit.ActionIdentityProviderCreate).ActorID)
	idp.CreatedBy, idp.UpdatedBy = actor, actor

	attempt, err := audit.Begin(ctx, audit.ActionIdentityProviderCreate, identityProviderAuditOptions(idp, secretChanged)...)
	if err != nil {
		return nil, err
	}
	err = s.repo.Create(ctx, idp)
	attempt.Complete(ctx, err)
	if err != nil {
		return nil, err
	}
	withCorrelation(ctx, s.logger).Info("Identity provider registered", "ouID", ouID, "identityProvider", idp.Handle, "type", idp.Type)
	doc := identityProviderDocument(idp)
	return &doc, nil
}

func (s *identityProviderService) Update(ctx context.Context, ouID, handle string, req *apiv1.IdentityProviderSpec) (*apiv1.IdentityProviderDocument, error) {
	if req == nil {
		return nil, httpx.NewInvalidInputError("The spec is required.", "")
	}
	idp, err := s.repo.GetByHandle(ctx, ouID, strings.TrimSpace(handle))
	if err != nil {
		return nil, err
	}

	// The type is fixed: clients created through one driver exist at that identity server, and another
	// driver could not manage them.
	if strings.TrimSpace(req.Type) != idp.Type {
		return nil, refuseIdentityProviderChange(identityProviderTypeImmutable)
	}
	if !idp.RegistersClients() {
		if err := refuseProvisionFields(req); err != nil {
			return nil, err
		}
	}
	stored := idp.Config
	if err := s.applyCommon(ctx, idp, req); err != nil {
		return nil, err
	}
	if err := s.requireSoleAgentIDProvider(ctx, ouID, idp); err != nil {
		return nil, err
	}
	if err := s.keepAgentIDWhileInUse(ctx, ouID, stored, idp.Config); err != nil {
		return nil, err
	}
	secretChanged := false
	if req.Provisioning != nil {
		if secretChanged, err = s.applyProvisioning(ctx, idp, req.Provisioning, true); err != nil {
			return nil, err
		}
	}
	if idp.RegistersClients() && !secretChanged {
		if err := keptCredentialStaysPut(stored, idp.Config); err != nil {
			return nil, err
		}
	}
	idp.UpdatedBy = utils.StrAsStrPointerIfNotEmpty(audit.BuildEvent(ctx, audit.ActionIdentityProviderUpdate).ActorID)

	attempt, err := audit.Begin(ctx, audit.ActionIdentityProviderUpdate, identityProviderAuditOptions(idp, secretChanged)...)
	if err != nil {
		return nil, err
	}
	err = s.repo.Update(ctx, idp)
	attempt.Complete(ctx, err)
	if err != nil {
		return nil, err
	}
	s.drivers.forget(ouID, idp.Handle)
	withCorrelation(ctx, s.logger).Info("Identity provider updated", "ouID", ouID, "identityProvider", idp.Handle)
	doc := identityProviderDocument(idp)
	return &doc, nil
}

// keptCredentialStaysPut refuses an update that keeps the stored provisioning credential while moving
// the endpoint it is sent to onto another server. The credential was entered for the server it was
// sent to; a new one needs it entered again, which an edit that leaves the secret blank does not do.
func keptCredentialStaysPut(stored, updated models.IdentityProviderConfig) error {
	secret := credentialField(updated.AuthMethod)
	for _, d := range credentialDestinations(updated) {
		from := d.endpoint(stored)
		if from == "" || keymanager.SameOrigin(d.endpoint(updated), from) {
			continue
		}
		return httpx.NewInvalidInputError(fmt.Sprintf("The %s is on another server now, and the stored credential is "+
			"only sent to the server it was entered for. Enter %s again to use it there.", d.field, secret), "")
	}
	return nil
}

// credentialDestination is an endpoint a provisioning credential, or a token minted with it, is sent
// to, and the field naming it.
type credentialDestination struct {
	field    string
	endpoint func(models.IdentityProviderConfig) string
}

var (
	tokenDestination        = credentialDestination{"tokenEndpoint", func(c models.IdentityProviderConfig) string { return c.TokenEndpoint }}
	registrationDestination = credentialDestination{"provisioning.registrationEndpoint", func(c models.IdentityProviderConfig) string {
		return c.RegistrationEndpoint
	}}
)

// credentialDestinations are where cfg's provisioning credential goes: a client secret to the token
// endpoint, and the token minted with it to the registration endpoint; a password or an API key to
// the registration endpoint.
func credentialDestinations(cfg models.IdentityProviderConfig) []credentialDestination {
	switch cfg.AuthMethod {
	case keymanager.AuthClientCredentials:
		return []credentialDestination{tokenDestination, registrationDestination}
	case keymanager.AuthBasic, keymanager.AuthAPIKey:
		return []credentialDestination{registrationDestination}
	}
	return nil
}

// credentialField is the field that holds the provisioning credential of method.
func credentialField(method string) string {
	switch method {
	case keymanager.AuthClientCredentials:
		return "auth.clientSecret"
	case keymanager.AuthBasic:
		return "auth.password"
	case keymanager.AuthAPIKey:
		return "auth.apiKey"
	}
	return ""
}

// refuseProvisionFields refuses what only an identity provider the platform registers applications on has.
func refuseProvisionFields(req *apiv1.IdentityProviderSpec) error {
	if req.Provisioning != nil {
		return httpx.NewInvalidInputError("A provision identity provider has no provisioning: its applications are "+
			"created in the identity server. Leave it out.", "")
	}
	return nil
}

// applyCommon validates and sets what every identity provider has: its name, description, endpoints
// and how gateways trust its tokens. Only an endpoint that changed is checked, so an identity provider
// saved under a looser policy can still be edited.
func (s *identityProviderService) applyCommon(ctx context.Context, idp *models.IdentityProvider, req *apiv1.IdentityProviderSpec) error {
	var err error
	if idp.DisplayName, err = identityProviderDisplayName(req.DisplayName); err != nil {
		return err
	}
	description := trimmed(req.Description)
	if utf8.RuneCountInString(description) > identityProviderMaxDescription {
		return httpx.NewInvalidInputError(fmt.Sprintf("The description field must be at most %d characters.", identityProviderMaxDescription), "")
	}
	idp.Description = utils.StrAsStrPointerIfNotEmpty(description)
	if endpoint := strings.TrimSpace(req.TokenEndpoint); endpoint == "" || endpoint != idp.Config.TokenEndpoint {
		if idp.Config.TokenEndpoint, err = s.dialableURL(ctx, endpoint, "tokenEndpoint"); err != nil {
			return err
		}
	}
	authorization := trimmed(req.AuthorizationEndpoint)
	if authorization != "" && authorization != idp.Config.AuthorizationEndpoint {
		if authorization, err = s.browserURL(authorization, "authorizationEndpoint"); err != nil {
			return err
		}
	}
	idp.Config.AuthorizationEndpoint = authorization
	issuer := trimmed(req.Issuer)
	if utf8.RuneCountInString(issuer) > identityProviderMaxURL {
		return httpx.NewInvalidInputError(fmt.Sprintf("The issuer field must be at most %d characters.", identityProviderMaxURL), "")
	}
	idp.Config.Issuer = issuer
	if err = s.applyAgentID(idp, req.AgentId); err != nil {
		return err
	}
	jwks := trimmed(req.JwksUri)
	if jwks != "" && jwks != idp.Config.JWKSURI {
		if jwks, err = s.browserURL(jwks, "jwksUri"); err != nil {
			return err
		}
	}
	idp.Config.JWKSURI = jwks
	// Only with a JWKS URI, the fetch it is about.
	idp.Config.JWKSSkipTLSVerify = jwks != "" && req.JwksSkipTlsVerify != nil && *req.JwksSkipTlsVerify
	return nil
}

func (s *identityProviderService) Delete(ctx context.Context, ouID, handle string) error {
	idp, err := s.repo.GetByHandle(ctx, ouID, strings.TrimSpace(handle))
	if err != nil {
		return err
	}
	if err := s.keepAgentIDWhileInUse(ctx, ouID, idp.Config, models.IdentityProviderConfig{}); err != nil {
		return err
	}
	attempt, err := audit.Begin(ctx, audit.ActionIdentityProviderDelete, identityProviderAuditOptions(idp, false)...)
	if err != nil {
		return err
	}
	err = s.repo.Delete(ctx, ouID, idp.ID)
	attempt.Complete(ctx, err)
	if err != nil {
		return err
	}
	s.drivers.forget(ouID, idp.Handle)
	withCorrelation(ctx, s.logger).Info("Identity provider deleted", "ouID", ouID, "identityProvider", idp.Handle)
	return nil
}

func (s *identityProviderService) Configurations() []apiv1.IdentityProviderConfiguration {
	list := []apiv1.IdentityProviderConfiguration{}
	for _, o := range keymanager.TypeOptions() {
		if o.KeyCreation != keymanager.KeyCreationRegister {
			continue
		}
		configuration := apiv1.IdentityProviderConfiguration{Type: o.Type, DisplayName: o.Label, GrantTypes: []apiv1.IdentityProviderKeyPropertyOption{}}
		for _, p := range o.Properties {
			if p.Name != keymanager.PropertyGrantTypes {
				continue
			}
			for _, opt := range p.Options {
				configuration.GrantTypes = append(configuration.GrantTypes, apiv1.IdentityProviderKeyPropertyOption{Value: opt.Value, Label: opt.Label})
			}
		}
		list = append(list, configuration)
	}
	return list
}

func (s *identityProviderService) Discover(ctx context.Context, rawURL string) (*apiv1.IdentityProviderDiscoveryResponse, error) {
	var opts []oidc.Option
	if !s.allowHTTP {
		opts = append(opts, oidc.RequireHTTPS())
	}
	// One deadline covers the document and the checks of the endpoints in it, which resolve their hosts.
	ctx, cancel := context.WithTimeout(ctx, identityProviderDiscoveryTimeout)
	defer cancel()
	doc, err := oidc.Discover(ctx, rawURL, s.allowPrivate, opts...)
	var usable oidc.Document
	if err == nil {
		usable = s.usableEndpoints(ctx, doc)
		switch {
		case doc.TokenEndpoint == "" && doc.RegistrationEndpoint == "" && doc.AuthorizationEndpoint == "":
			err = errDiscoveryNoEndpoints
		case usable.TokenEndpoint == "" && usable.RegistrationEndpoint == "" && usable.AuthorizationEndpoint == "":
			err = errDiscoveryNoUsableEndpoints
		}
	}
	if err != nil {
		// Logged, not returned: the cause can describe the network the platform runs in.
		withCorrelation(ctx, s.logger).Warn("Identity provider discovery failed", "error", err)
		return nil, httpx.NewInvalidInputError(discoveryFailure(err), "")
	}
	return &apiv1.IdentityProviderDiscoveryResponse{
		TokenEndpoint:         utils.StrAsStrPointerIfNotEmpty(usable.TokenEndpoint),
		AuthorizationEndpoint: utils.StrAsStrPointerIfNotEmpty(usable.AuthorizationEndpoint),
		RegistrationEndpoint:  utils.StrAsStrPointerIfNotEmpty(usable.RegistrationEndpoint),
		Issuer:                utils.StrAsStrPointerIfNotEmpty(usable.Issuer),
		JwksUri:               utils.StrAsStrPointerIfNotEmpty(usable.JWKSURI),
	}, nil
}

// usableEndpoints keeps the endpoints of doc that an identity provider may be saved with, checked
// as Create checks them, so discovery never fills in an endpoint that saving would then refuse.
func (s *identityProviderService) usableEndpoints(ctx context.Context, doc *oidc.Document) oidc.Document {
	called := func(v, field string) string {
		if v == "" {
			return ""
		}
		if _, err := s.dialableURL(ctx, v, field); err != nil {
			return ""
		}
		return v
	}
	var usable oidc.Document
	usable.TokenEndpoint = called(doc.TokenEndpoint, "tokenEndpoint")
	usable.RegistrationEndpoint = called(doc.RegistrationEndpoint, "registrationEndpoint")
	if doc.AuthorizationEndpoint != "" {
		if _, err := s.browserURL(doc.AuthorizationEndpoint, "authorizationEndpoint"); err == nil {
			usable.AuthorizationEndpoint = doc.AuthorizationEndpoint
		}
	}
	if doc.JWKSURI != "" {
		if _, err := s.browserURL(doc.JWKSURI, "jwksUri"); err == nil {
			usable.JWKSURI = doc.JWKSURI
		}
	}
	if utf8.RuneCountInString(doc.Issuer) <= identityProviderMaxURL {
		usable.Issuer = doc.Issuer
	}
	return usable
}

// errDiscoveryNoEndpoints is a discovery document that names neither endpoint an identity provider needs.
var errDiscoveryNoEndpoints = errors.New("the discovery document names no token, authorization or registration endpoint")

// errDiscoveryNoUsableEndpoints is a discovery document whose endpoints the platform may not use, such
// as an identity provider behind a proxy that still lists its internal http addresses.
var errDiscoveryNoUsableEndpoints = errors.New("its endpoints are not https URLs on public addresses, which the platform requires")

// discoveryFailure is what to tell the caller about a failed discovery. pkg/oidc words each failure
// for a client after ssrf.ErrInvalidURL, keeping the network's own errors out, so that part is
// passed on; anything else is described only generally.
func discoveryFailure(err error) string {
	cause := ""
	switch {
	case errors.Is(err, errDiscoveryNoEndpoints), errors.Is(err, errDiscoveryNoUsableEndpoints):
		cause = err.Error()
	case errors.Is(err, ssrf.ErrInvalidURL):
		cause = strings.TrimPrefix(err.Error(), ssrf.ErrInvalidURL.Error()+": ")
	}
	if cause == "" || strings.Contains(cause, "://") {
		return identityProviderDiscoveryFailed
	}
	return strings.Replace(identityProviderDiscoveryFailed, "that URL.", "that URL: "+cause+".", 1)
}

func (s *identityProviderService) Driver(ctx context.Context, ouID, handle string) (*models.IdentityProvider, keymanager.KeyManager, error) {
	idp, err := s.repo.GetWithSecret(ctx, ouID, strings.TrimSpace(handle))
	if err != nil {
		return nil, nil, err
	}
	cacheKey := driverCacheKey(idp)
	if km, ok := s.drivers.get(cacheKey); ok {
		return idp, km, nil
	}
	// Requests are time-bounded by the driver, and never follow a redirect.
	client := keymanager.NewClient(s.allowPrivate, s.allowHTTP)
	request := keymanager.Anonymous(client)
	if idp.RegistersClients() {
		secret := idp.Credential
		cfg := idp.Config
		auth := keymanager.AuthConfig{
			Method: cfg.AuthMethod, ClientID: cfg.ClientID, Scopes: cfg.Scopes, Resource: cfg.Resource,
			Username: cfg.Username, HeaderName: cfg.HeaderName, Scheme: cfg.Scheme,
		}
		switch cfg.AuthMethod {
		case keymanager.AuthClientCredentials:
			auth.ClientSecret = secret
		case keymanager.AuthBasic:
			auth.Password = secret
		case keymanager.AuthAPIKey:
			auth.APIKey = secret
		}
		if request, err = keymanager.NewRequester(auth, cfg.TokenEndpoint, client); err != nil {
			return nil, nil, fmt.Errorf("identity provider %q has an unusable provisioning credential: %w", idp.Handle, err)
		}
	}
	km, ok := keymanager.New(idp.Type, keymanager.Config{
		TokenEndpoint: idp.Config.TokenEndpoint, RegistrationEndpoint: idp.Config.RegistrationEndpoint,
		Secrets: []string{idp.Credential},
	}, request)
	if !ok {
		return nil, nil, fmt.Errorf("identity provider %q is of type %q, which this build does not provide", idp.Handle, idp.Type)
	}
	return idp, s.drivers.put(cacheKey, km), nil
}

// applyProvisioning validates p and writes it onto idp. On update, a secret left out keeps the stored
// one while the method is unchanged. It reports whether a new secret was supplied.
func (s *identityProviderService) applyProvisioning(ctx context.Context, idp *models.IdentityProvider, p *apiv1.IdentityProviderProvisioning, isUpdate bool) (bool, error) {
	registration := strings.TrimSpace(p.RegistrationEndpoint)
	if registration == "" || registration != idp.Config.RegistrationEndpoint {
		var err error
		if registration, err = s.dialableURL(ctx, registration, "provisioning.registrationEndpoint"); err != nil {
			return false, err
		}
	}
	grants, err := supportedGrantTypes(idp.Type, p.SupportedGrantTypes)
	if err != nil {
		return false, err
	}

	method := p.Auth.Method
	held := isUpdate && idp.Config.AuthMethod == method && idp.CredentialRef != nil
	cfg := models.IdentityProviderConfig{
		TokenEndpoint: idp.Config.TokenEndpoint, AuthorizationEndpoint: idp.Config.AuthorizationEndpoint,
		Issuer: idp.Config.Issuer, JWKSURI: idp.Config.JWKSURI, JWKSSkipTLSVerify: idp.Config.JWKSSkipTLSVerify,
		// Carried over with the other settings applyCommon has already set: this config replaces the whole one.
		AgentID:              idp.Config.AgentID,
		RegistrationEndpoint: registration, AuthMethod: method, SupportedGrantTypes: grants,
	}
	var secret string
	var missing []string
	switch method {
	case keymanager.AuthClientCredentials:
		cfg.ClientID = trimmed(p.Auth.ClientId)
		if len(p.Auth.Scopes) > identityProviderMaxListItems {
			return false, httpx.NewInvalidInputError(fmt.Sprintf("The auth.scopes field can list at most %d scopes.", identityProviderMaxListItems), "")
		}
		cfg.Scopes = uniqueTrimmed(p.Auth.Scopes)
		cfg.Resource = trimmed(p.Auth.Resource)
		if cfg.ClientID == "" {
			missing = append(missing, "auth.clientId")
		}
		secret = utils.StrPointerAsStr(p.Auth.ClientSecret, "")
		if secret == "" && !held {
			missing = append(missing, "auth.clientSecret")
		}
	case keymanager.AuthBasic:
		cfg.Username = trimmed(p.Auth.Username)
		if cfg.Username == "" {
			missing = append(missing, "auth.username")
		}
		// HTTP Basic splits at the first colon, so the server would read the rest as the password.
		if strings.Contains(cfg.Username, ":") {
			return false, httpx.NewInvalidInputError("auth.username cannot contain a colon: HTTP Basic authentication reads it as the end of the username.", "")
		}
		secret = utils.StrPointerAsStr(p.Auth.Password, "")
		if secret == "" && !held {
			missing = append(missing, "auth.password")
		}
	case keymanager.AuthAPIKey:
		cfg.HeaderName = trimmed(p.Auth.HeaderName)
		cfg.Scheme = trimmed(p.Auth.Scheme)
		if cfg.HeaderName != "" {
			if err := keymanager.ValidateAPIKeyHeader(cfg.HeaderName); err != nil {
				return false, httpx.NewInvalidInputError("auth.headerName: "+err.Error(), "")
			}
		}
		if err := keymanager.ValidateAPIKeyScheme(cfg.Scheme); err != nil {
			return false, httpx.NewInvalidInputError("auth.scheme: "+err.Error()+".", "")
		}
		secret = utils.StrPointerAsStr(p.Auth.ApiKey, "")
		if secret == "" && !held {
			missing = append(missing, "auth.apiKey")
		}
		// Checked now, as the header value it is sent in: it would otherwise only fail on first use.
		if _, err := keymanager.APIKeyHeaderValue(cfg.Scheme, secret); secret != "" && err != nil {
			return false, httpx.NewInvalidInputError("auth.apiKey: "+err.Error()+".", "")
		}
	default:
		return false, httpx.NewInvalidInputError(fmt.Sprintf("auth.method must be one of: %s, %s, %s.",
			keymanager.AuthClientCredentials, keymanager.AuthBasic, keymanager.AuthAPIKey), "")
	}
	if len(missing) > 0 {
		return false, httpx.NewInvalidInputError(fmt.Sprintf("Missing required field(s) for auth.method %q: %s.",
			method, strings.Join(missing, ", ")), "")
	}
	for _, f := range []struct {
		name, value string
		max         int
	}{
		{"auth.clientId", cfg.ClientID, identityProviderMaxName},
		{"auth.username", cfg.Username, identityProviderMaxName},
		{"auth.headerName", cfg.HeaderName, identityProviderMaxName},
		{"auth.scheme", cfg.Scheme, identityProviderMaxScheme},
		{"auth.resource", cfg.Resource, identityProviderMaxURL},
	} {
		if utf8.RuneCountInString(f.value) > f.max {
			return false, httpx.NewInvalidInputError(fmt.Sprintf("The %s field must be at most %d characters.", f.name, f.max), "")
		}
	}
	if utf8.RuneCountInString(secret) > identityProviderMaxSecret {
		return false, httpx.NewInvalidInputError(fmt.Sprintf("The provisioning credential must be at most %d characters.", identityProviderMaxSecret), "")
	}

	idp.Credential = secret
	idp.Config = cfg
	return secret != "", nil
}

// supportedGrantTypes checks requested against the grants the type's driver offers. Empty allows
// every grant it offers.
func supportedGrantTypes(typ string, requested []string) ([]string, error) {
	if len(requested) > identityProviderMaxListItems {
		return nil, httpx.NewInvalidInputError(fmt.Sprintf("The provisioning.supportedGrantTypes field can list at most %d grant types.", identityProviderMaxListItems), "")
	}
	grants := uniqueTrimmed(requested)
	if len(grants) == 0 {
		return nil, nil
	}
	km, _ := keymanager.New(typ, keymanager.Config{}, nil)
	var offered []string
	if km != nil {
		for _, p := range km.Properties() {
			if p.Name == keymanager.PropertyGrantTypes {
				for _, o := range p.Options {
					offered = append(offered, o.Value)
				}
			}
		}
	}
	var unknown []string
	for _, g := range grants {
		if !slices.Contains(offered, g) {
			unknown = append(unknown, g)
		}
	}
	if len(unknown) > 0 {
		return nil, httpx.NewInvalidInputError(fmt.Sprintf("provisioning.supportedGrantTypes names grants the %s type "+
			"does not offer: %s. It offers: %s.", typ, strings.Join(unknown, ", "), strings.Join(offered, ", ")), "")
	}
	return grants, nil
}

// dialableURL trims raw and checks it is an https URL on a public address: http is accepted when http
// endpoints are allowed, and any address when private endpoints are allowed.
func (s *identityProviderService) dialableURL(ctx context.Context, raw, field string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", httpx.NewInvalidInputError(fmt.Sprintf("The %s field is required.", field), "")
	}
	if utf8.RuneCountInString(v) > identityProviderMaxURL {
		return "", httpx.NewInvalidInputError(fmt.Sprintf("The %s field must be at most %d characters.", field, identityProviderMaxURL), "")
	}
	parsed, err := ssrf.ValidateURLShape(v)
	switch {
	case err != nil:
		problem := err.Error()
		if urlErr := (*url.Error)(nil); errors.As(err, &urlErr) {
			problem = "it is not an absolute URL"
		}
		return "", httpx.NewInvalidInputError(fmt.Sprintf("The %s field is not a usable URL: %s.", field, problem), "")
	case parsed.Scheme != "https" && !s.allowHTTP:
		return "", httpx.NewInvalidInputError(fmt.Sprintf("The %s field must be an https URL.", field), "")
	case !s.allowPrivate:
		if err := ssrf.ValidateURL(ctx, v); err != nil {
			// The cause can name internal DNS, so it is logged rather than returned.
			withCorrelation(ctx, s.logger).Warn("Identity provider endpoint refused", "field", field, "error", err)
			return "", httpx.NewInvalidInputError(fmt.Sprintf("The %s field must be on a public address that resolves.", field), "")
		}
	}
	return v, nil
}

// browserURL checks raw is an absolute http(s) URL, https unless http endpoints are allowed. Used
// for an endpoint shown to developers that the platform never calls, so its address is not resolved.
func (s *identityProviderService) browserURL(raw, field string) (string, error) {
	if utf8.RuneCountInString(raw) > identityProviderMaxURL {
		return "", httpx.NewInvalidInputError(fmt.Sprintf("The %s field must be at most %d characters.", field, identityProviderMaxURL), "")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", httpx.NewInvalidInputError(fmt.Sprintf("The %s field must be an absolute http(s) URL.", field), "")
	}
	if parsed.Scheme != "https" && !s.allowHTTP {
		return "", httpx.NewInvalidInputError(fmt.Sprintf("The %s field must be an https URL.", field), "")
	}
	return raw, nil
}

func identityProviderDisplayName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > identityProviderMaxName {
		return "", httpx.NewInvalidInputError("The displayName field is required and must be at most 255 characters.", "")
	}
	return name, nil
}

// handlePattern is the form of an identity provider's or an OAuth2 key's handle, its metadata.name.
var handlePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,255}$`)

// documentName checks a document's metadata.name: the handle of a resource of kind noun, which may
// not be one of reserved.
func documentName(raw, noun string, reserved ...string) (string, error) {
	handle := strings.TrimSpace(raw)
	if !handlePattern.MatchString(handle) {
		return "", httpx.NewInvalidInputError("metadata.name is required and may contain only letters, numbers, underscores "+
			"and hyphens, up to 255 characters.", "")
	}
	if slices.Contains(reserved, handle) {
		return "", httpx.NewInvalidInputError(fmt.Sprintf("The name %q is reserved. Choose another name for the %s.", handle, noun),
			"")
	}
	return handle, nil
}

// registeringTypes are the identity provider types the platform registers applications on: the drivers
// that register them.
func registeringTypes() []string {
	var names []string
	for _, o := range keymanager.TypeOptions() {
		if o.KeyCreation == keymanager.KeyCreationRegister {
			names = append(names, o.Type)
		}
	}
	return names
}

// identityProviderDocument renders an identity provider as its document. Secrets are never rendered:
// status.credentialStored says whether one is held.
func identityProviderDocument(idp *models.IdentityProvider) apiv1.IdentityProviderDocument {
	uid, created, updated := idp.ID.String(), idp.CreatedAt, idp.UpdatedAt
	cfg := idp.Config
	doc := apiv1.IdentityProviderDocument{
		ApiVersion: utils.DocumentGroupVersion,
		Kind:       utils.KindIdentityProvider,
		Metadata: apiv1.DocumentMetadata{
			Name: idp.Handle, Uid: &uid, CreationTimestamp: &created,
		},
		Spec: apiv1.IdentityProviderSpec{
			DisplayName:           idp.DisplayName,
			Description:           idp.Description,
			Type:                  idp.Type,
			TokenEndpoint:         cfg.TokenEndpoint,
			AuthorizationEndpoint: utils.StrAsStrPointerIfNotEmpty(cfg.AuthorizationEndpoint),
			Issuer:                utils.StrAsStrPointerIfNotEmpty(cfg.Issuer),
			JwksUri:               utils.StrAsStrPointerIfNotEmpty(cfg.JWKSURI),
		},
		Status: &apiv1.IdentityProviderStatus{
			CreatedBy: idp.CreatedBy, UpdateTimestamp: &updated, KeyProperties: []apiv1.IdentityProviderKeyProperty{},
		},
	}
	if cfg.JWKSURI != "" {
		doc.Spec.JwksSkipTlsVerify = &cfg.JWKSSkipTLSVerify
	}
	if cfg.AgentID != nil {
		doc.Spec.AgentId = &apiv1.IdentityProviderAgentID{Enabled: cfg.AgentID.Enabled, Claims: cfg.AgentID.Claims}
	}
	if km, ok := keymanager.New(idp.Type, keymanager.Config{}, nil); ok {
		doc.Status.KeyProperties = toKeyProperties(KeyProperties(idp, km))
	}
	if !idp.RegistersClients() {
		return doc
	}
	doc.Status.CredentialStored = idp.CredentialRef != nil || idp.Credential != ""
	doc.Spec.Provisioning = &apiv1.IdentityProviderProvisioning{
		RegistrationEndpoint: cfg.RegistrationEndpoint,
		SupportedGrantTypes:  cfg.SupportedGrantTypes,
		Auth: apiv1.IdentityProviderProvisioningAuth{
			Method:     cfg.AuthMethod,
			ClientId:   utils.StrAsStrPointerIfNotEmpty(cfg.ClientID),
			Scopes:     cfg.Scopes,
			Resource:   utils.StrAsStrPointerIfNotEmpty(cfg.Resource),
			Username:   utils.StrAsStrPointerIfNotEmpty(cfg.Username),
			HeaderName: utils.StrAsStrPointerIfNotEmpty(cfg.HeaderName),
			Scheme:     utils.StrAsStrPointerIfNotEmpty(cfg.Scheme),
		},
	}
	return doc
}

// identityProviderAuditOptions describes an identity provider for its audit record: where the provisioning credential
// is sent and whether it changed, never the credential.
func identityProviderAuditOptions(idp *models.IdentityProvider, secretChanged bool) []audit.Option {
	opts := []audit.Option{
		audit.Org(idp.OUID),
		audit.ResourceNamed(audit.ResourceIdentityProvider, idp.Handle, idp.DisplayName),
		audit.Detail("identityProviderHandle", idp.Handle),
		audit.Detail("displayName", idp.DisplayName),
		audit.Detail("type", idp.Type),
		audit.Detail("tokenEndpoint", idp.Config.TokenEndpoint),
		audit.Detail("secretChanged", secretChanged),
	}
	if idp.Config.AuthMethod != "" {
		opts = append(opts, audit.Detail("authMethod", idp.Config.AuthMethod))
	}
	if idp.Config.RegistrationEndpoint != "" {
		opts = append(opts, audit.Detail("registrationEndpoint", idp.Config.RegistrationEndpoint))
	}
	// The trust inputs: which tokens a gateway trusting this identity provider accepts.
	if idp.Config.Issuer != "" {
		opts = append(opts, audit.Detail("issuer", idp.Config.Issuer))
	}
	if idp.Config.JWKSURI != "" {
		opts = append(opts, audit.Detail("jwksUri", idp.Config.JWKSURI),
			audit.Detail("jwksSkipTlsVerify", idp.Config.JWKSSkipTLSVerify))
	}
	// Whether agents take their identity from it, and by which claim names (never their values).
	if claims, ok := idp.Config.AgentIDClaims(); ok {
		opts = append(opts, audit.Detail("agentId", true), audit.Detail("agentIdClaims", claims))
	}
	return opts
}

func toKeyProperties(properties []keymanager.Property) []apiv1.IdentityProviderKeyProperty {
	out := make([]apiv1.IdentityProviderKeyProperty, 0, len(properties))
	for _, p := range properties {
		prop := apiv1.IdentityProviderKeyProperty{
			Name: p.Name, Label: p.Label, Type: p.Type, Description: utils.StrAsStrPointerIfNotEmpty(p.Description), Required: p.Required,
			Default: p.Default,
		}
		for _, o := range p.Options {
			prop.Options = append(prop.Options, apiv1.IdentityProviderKeyPropertyOption{Value: o.Value, Label: o.Label})
		}
		if p.RequiredWhen != nil {
			prop.RequiredWhen = &apiv1.IdentityProviderKeyPropertyCondition{Property: p.RequiredWhen.Property, AnyOf: p.RequiredWhen.AnyOf}
		}
		out = append(out, prop)
	}
	return out
}

func trimmed(s *string) string { return strings.TrimSpace(utils.StrPointerAsStr(s, "")) }

// applyAgentID validates the agentId block of a request against the issuer the identity provider is being
// saved with and sets what to store: nothing when it is not used for agent identity.
func (s *identityProviderService) applyAgentID(idp *models.IdentityProvider, req *apiv1.IdentityProviderAgentID) error {
	idp.Config.AgentID = nil
	if req == nil || !req.Enabled {
		if req != nil && len(req.Claims) > 0 {
			return httpx.NewInvalidInputError("The agentId claims apply only when agentId is enabled.", "")
		}
		return nil
	}
	issuer := idp.Config.Issuer
	if issuer == "" {
		return httpx.NewInvalidInputError("An identity provider needs an issuer to be used for agent identity: "+
			"agents are matched on the iss claim of their tokens.", "")
	}
	if s.platformIssuer != "" && strings.TrimRight(issuer, "/") == s.platformIssuer {
		return httpx.NewInvalidInputError("The platform's own identity server cannot be used for agent identity.", "")
	}
	names, err := agentIDClaimNames(req.Claims)
	if err != nil {
		return err
	}
	idp.Config.AgentID = &models.IdentityProviderAgentID{Enabled: true, Claims: names}
	return nil
}

// agentIDClaimNames checks the claim names agents of an identity provider are identified by, by the rules
// an agent identity's own claims follow, and returns them sorted.
func agentIDClaimNames(claims []string) ([]string, error) {
	if len(claims) == 0 || len(claims) > maxIdentityClaims {
		return nil, httpx.NewInvalidInputError(
			fmt.Sprintf("Add between 1 and %d claims that identify an agent.", maxIdentityClaims), "")
	}
	seen := make(map[string]bool, len(claims))
	for _, claim := range claims {
		switch {
		case !identityClaimPattern.MatchString(claim):
			return nil, httpx.NewInvalidInputError("Enter valid claim names: letters, digits and _ . : / -.", "")
		case forbiddenIdentityClaims[strings.ToLower(claim)]:
			return nil, httpx.NewInvalidInputError(
				fmt.Sprintf("The %s claim cannot identify an agent; use a claim such as oid or sub.", claim), "")
		case seen[claim]:
			return nil, httpx.NewInvalidInputError(fmt.Sprintf("The %s claim is listed more than once.", claim), "")
		}
		seen[claim] = true
	}
	names := slices.Clone(claims)
	slices.Sort(names)
	return names, nil
}

// keepAgentIDWhileInUse refuses to change or remove what agents were identified by while any agent has an
// identity from the issuer: their stored claims would no longer match the identity provider.
func (s *identityProviderService) keepAgentIDWhileInUse(ctx context.Context, ouID string, stored, updated models.IdentityProviderConfig) error {
	if _, enabled := stored.AgentIDClaims(); !enabled {
		return nil
	}
	if updatedClaims, ok := updated.AgentIDClaims(); ok && updated.Issuer == stored.Issuer &&
		slices.Equal(updatedClaims, stored.AgentID.Claims) {
		return nil
	}
	inUse, err := s.repo.IssuerInUse(ctx, ouID, stored.Issuer)
	if err != nil {
		return err
	}
	if inUse {
		return refuseIdentityProviderChange("Agents have an identity from this identity provider, so its issuer and " +
			"agent identity claims cannot change or be removed, and it cannot be deleted. Delete those agents first.")
	}
	return nil
}

// requireSoleAgentIDProvider refuses to enable agent identity on an identity provider while another of the
// organization's identity providers has it: agents are identified through one provider. The check reads the
// others before the write, so two providers enabled at the same moment could both pass; the agent identity
// check still holds each agent to a provider that is enabled.
func (s *identityProviderService) requireSoleAgentIDProvider(ctx context.Context, ouID string, idp *models.IdentityProvider) error {
	if _, enabled := idp.Config.AgentIDClaims(); !enabled {
		return nil
	}
	idps, _, err := s.repo.List(ctx, ouID, repositories.Page{})
	if err != nil {
		return err
	}
	for i := range idps {
		if _, other := idps[i].Config.AgentIDClaims(); other && idps[i].Handle != idp.Handle {
			return refuseIdentityProviderChange(fmt.Sprintf(
				"%s is already configured to use for AgentID. Only one identity provider can be used for AgentID.",
				idps[i].DisplayName))
		}
	}
	return nil
}
