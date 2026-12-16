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
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"github.com/wso2/agent-manager/agent-manager-service/utils/oidc"
	"github.com/wso2/agent-manager/agent-manager-service/utils/ssrf"
)

// Ported from the API Portal's key manager registration (src/services/keyManagerService.js). An
// key manager is an OAuth2 authorization server that issues tokens for an organization's
// applications. Its type is the identity server product, and the platform registers OAuth2
// applications on it over Dynamic Client Registration with that type's driver; a provision one only
// records client IDs created there.

// reservedKeyManagerHandles are owned by static sibling routes under /key-managers/, so no
// key manager may hold them: POST /key-managers/discover would never reach it.
var reservedKeyManagerHandles = []string{"discover"}

const (
	keyManagerMaxName        = 255
	keyManagerMaxDescription = 1024
	keyManagerMaxURL         = 2048
	keyManagerMaxSecret      = 4096
	keyManagerMaxScheme      = 64
	// keyManagerMaxListItems bounds the request's lists (scopes, grant types) before they are
	// deduplicated, so their size cannot make that work grow without limit.
	keyManagerMaxListItems = 50

	keyManagerDiscoveryFailed = "The discovery document could not be read from that URL. Check the address, or enter the endpoints by hand."

	keyManagerTypeImmutable = "A key manager's type cannot be changed after it is created: applications " +
		"already created for it exist at the original identity server, and a different driver cannot manage them. " +
		"Register a new key manager instead."

	// driverCacheTTL bounds how long a built driver, and the provisioning token its requester holds,
	// is reused. The cache key carries the key manager's revision, so an edit is seen at once.
	driverCacheTTL = 10 * time.Minute
)

// KeyManagerService manages an organization's key managers.
type KeyManagerService interface {
	// List returns a page of the organization's key managers.
	List(ctx context.Context, ouID string, page repositories.Page) (*spec.KeyManagerListResponse, error)
	// Get returns the key manager with the given handle.
	Get(ctx context.Context, ouID, handle string) (*spec.KeyManager, error)
	// Create registers a key manager under handle.
	Create(ctx context.Context, ouID, handle string, req *spec.KeyManagerRequest) (*spec.KeyManager, error)
	// Update replaces the key manager's spec. Except on a provision one, provisioning left out keeps
	// its stored value, and a provisioning secret left out keeps the stored one while the authentication
	// method is unchanged. The type is fixed at creation.
	Update(ctx context.Context, ouID, handle string, req *spec.KeyManagerRequest) (*spec.KeyManager, error)
	// Delete removes the key manager and its stored credential.
	Delete(ctx context.Context, ouID, handle string) error
	// Configurations lists the key manager types the platform registers applications on, for the
	// settings.
	Configurations() []spec.KeyManagerConfiguration
	// Discover reads the token, authorization and registration endpoints from a discovery document.
	// Nothing is stored.
	Discover(ctx context.Context, rawURL string) (*spec.KeyManagerDiscoveryResponse, error)
	// Driver builds the driver for the key manager with the given handle, authenticated with its
	// provisioning credential. Drivers are reused across requests while the key manager is
	// unchanged, so the provisioning token they hold is too.
	Driver(ctx context.Context, ouID, handle string) (*models.KeyManager, keymanager.KeyManager, error)
}

// KeyProperties are the properties an OAuth2 key on km takes: its driver's, with the grants narrowed
// to the ones the key manager allows.
func KeyProperties(km *models.KeyManager, drv keymanager.KeyManager) []keymanager.Property {
	return keymanager.NarrowGrantTypes(drv.Properties(), km.Config.SupportedGrantTypes)
}

type keyManagerService struct {
	repo repositories.KeyManagerRepository
	// allowPrivate skips the public-address checks on endpoints and discovery, for an identity server
	// inside the platform's network.
	allowPrivate bool
	// allowHTTP accepts plain http endpoints (local development only).
	allowHTTP bool
	logger    *slog.Logger
	drivers   driverCache
}

// keyManagerDiscoveryTimeout bounds discovery as a whole: reading the document and resolving
// the hosts of the endpoints it lists.
const keyManagerDiscoveryTimeout = 10 * time.Second

// withCorrelation is l with the request's correlation id, so a log line can be matched to the request
// and its audit record.
func withCorrelation(ctx context.Context, l *slog.Logger) *slog.Logger {
	return l.With("correlationId", utils.GetCorrelationId(ctx))
}

// driverCache keeps built drivers by organization, handle, row and revision.
type driverCache struct {
	mu      sync.Mutex
	entries map[string]cachedDriver
}

type cachedDriver struct {
	drv     keymanager.KeyManager
	expires time.Time
}

func driverCacheKey(km *models.KeyManager) string {
	// The row too: one deleted and recreated with the same handle could otherwise match the old
	// row's revision.
	return km.OUID + "/" + km.Handle + "@" + km.ID.String() + "/" + km.UpdatedAt.UTC().Format(time.RFC3339Nano)
}

func (c *driverCache) get(key string) (keymanager.KeyManager, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || time.Now().After(entry.expires) {
		delete(c.entries, key)
		return nil, false
	}
	return entry.drv, true
}

// put caches drv and returns it, unless another request cached a driver for the same revision first:
// that one is returned instead, so concurrent misses share one driver and the provisioning token it
// holds.
func (c *driverCache) put(key string, drv keymanager.KeyManager) keymanager.KeyManager {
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
		return existing.drv
	}
	c.entries[key] = cachedDriver{drv: drv, expires: now.Add(driverCacheTTL)}
	return drv
}

// forget drops every cached driver of one key manager, whatever its revision.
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

// NewKeyManagerService constructs a KeyManagerService.
func NewKeyManagerService(repo repositories.KeyManagerRepository, cfg config.Config, logger *slog.Logger) KeyManagerService {
	return &keyManagerService{
		repo: repo, allowPrivate: cfg.KeyManagerAllowPrivateEndpoints, allowHTTP: cfg.KeyManagerAllowHTTPEndpoints, logger: logger,
	}
}

// refusal is a request refused because of a key manager's or an OAuth2 key's current state rather
// than its shape. Error is the message shown to the caller; errors.Is matches the classification.
type refusal struct {
	sentinel error
	message  string
}

func (e *refusal) Error() string { return e.message }
func (e *refusal) Unwrap() error { return e.sentinel }

func refuseKeyManagerChange(message string) error {
	return &refusal{sentinel: utils.ErrKeyManagerImmutable, message: message}
}

func (s *keyManagerService) List(ctx context.Context, ouID string, page repositories.Page) (*spec.KeyManagerListResponse, error) {
	kms, total, err := s.repo.List(ctx, ouID, page)
	if err != nil {
		return nil, fmt.Errorf("failed to list key managers: %w", err)
	}
	list := make([]spec.KeyManager, 0, len(kms))
	for i := range kms {
		list = append(list, keyManagerResponse(&kms[i]))
	}
	return &spec.KeyManagerListResponse{
		Count: int32(len(list)), List: list, Pagination: pagination(page, total), //nolint:gosec // bounded by the org's rows
	}, nil
}

// pagination describes page of a collection of total items.
func pagination(page repositories.Page, total int64) *spec.Pagination {
	limit, offset, all := int32(page.Limit), int32(page.Offset), int32(min(total, 1<<31-1)) //nolint:gosec // clamped
	p := &spec.Pagination{Offset: &offset, Total: &all}
	if page.Limit > 0 {
		p.Limit = &limit
	}
	return p
}

func (s *keyManagerService) Get(ctx context.Context, ouID, handle string) (*spec.KeyManager, error) {
	km, err := s.repo.GetByHandle(ctx, ouID, strings.TrimSpace(handle))
	if err != nil {
		return nil, err
	}
	doc := keyManagerResponse(km)
	return &doc, nil
}

func (s *keyManagerService) Create(ctx context.Context, ouID, handle string, req *spec.KeyManagerRequest) (*spec.KeyManager, error) {
	if req == nil {
		return nil, utils.NewInvalidInputError("The spec is required.", "")
	}
	handle, err := resourceName(handle, "key manager", reservedKeyManagerHandles...)
	if err != nil {
		return nil, err
	}
	km := &models.KeyManager{OUID: ouID, Handle: handle, Type: strings.TrimSpace(req.Type)}
	switch {
	case km.Type == models.KeyManagerTypeProvision:
		if err := refuseProvisionFields(req); err != nil {
			return nil, err
		}
	case slices.Contains(registeringTypes(), km.Type):
		if req.Provisioning == nil {
			return nil, utils.NewInvalidInputError(fmt.Sprintf("A key manager of type %s needs provisioning: the "+
				"registration endpoint and the credential the platform registers applications with.", km.Type), "")
		}
	default:
		return nil, utils.NewInvalidInputError(fmt.Sprintf("The type field must be one of: %s.",
			strings.Join(append(registeringTypes(), models.KeyManagerTypeProvision), ", ")), "")
	}
	if err := s.applyCommon(ctx, km, req); err != nil {
		return nil, err
	}
	secretChanged := false
	// Validated before anything is written, so a rejected provisioning block leaves no half-made
	// key manager behind.
	if req.Provisioning != nil {
		if secretChanged, err = s.applyProvisioning(ctx, km, req.Provisioning, false); err != nil {
			return nil, err
		}
	}
	actor := utils.StrAsStrPointerIfNotEmpty(audit.BuildEvent(ctx, audit.ActionKeyManagerCreate).ActorID)
	km.CreatedBy, km.UpdatedBy = actor, actor

	attempt, err := audit.Begin(ctx, audit.ActionKeyManagerCreate, keyManagerAuditOptions(km, secretChanged)...)
	if err != nil {
		return nil, err
	}
	err = s.repo.Create(ctx, km)
	attempt.Complete(ctx, err)
	if err != nil {
		return nil, err
	}
	withCorrelation(ctx, s.logger).Info("Key manager registered", "ouID", ouID, "keyManager", km.Handle, "type", km.Type)
	doc := keyManagerResponse(km)
	return &doc, nil
}

func (s *keyManagerService) Update(ctx context.Context, ouID, handle string, req *spec.KeyManagerRequest) (*spec.KeyManager, error) {
	if req == nil {
		return nil, utils.NewInvalidInputError("The spec is required.", "")
	}
	km, err := s.repo.GetByHandle(ctx, ouID, strings.TrimSpace(handle))
	if err != nil {
		return nil, err
	}

	// The type is fixed: clients created through one driver exist at that identity server, and another
	// driver could not manage them.
	if strings.TrimSpace(req.Type) != km.Type {
		return nil, refuseKeyManagerChange(keyManagerTypeImmutable)
	}
	if !km.RegistersClients() {
		if err := refuseProvisionFields(req); err != nil {
			return nil, err
		}
	}
	stored := km.Config
	if err := s.applyCommon(ctx, km, req); err != nil {
		return nil, err
	}
	secretChanged := false
	if req.Provisioning != nil {
		if secretChanged, err = s.applyProvisioning(ctx, km, req.Provisioning, true); err != nil {
			return nil, err
		}
	}
	if km.RegistersClients() && !secretChanged {
		if err := keptCredentialStaysPut(stored, km.Config); err != nil {
			return nil, err
		}
	}
	km.UpdatedBy = utils.StrAsStrPointerIfNotEmpty(audit.BuildEvent(ctx, audit.ActionKeyManagerUpdate).ActorID)

	attempt, err := audit.Begin(ctx, audit.ActionKeyManagerUpdate, keyManagerAuditOptions(km, secretChanged)...)
	if err != nil {
		return nil, err
	}
	err = s.repo.Update(ctx, km)
	attempt.Complete(ctx, err)
	if err != nil {
		return nil, err
	}
	s.drivers.forget(ouID, km.Handle)
	withCorrelation(ctx, s.logger).Info("Key manager updated", "ouID", ouID, "keyManager", km.Handle)
	doc := keyManagerResponse(km)
	return &doc, nil
}

// keptCredentialStaysPut refuses an update that keeps the stored provisioning credential while moving
// the endpoint it is sent to onto another server. The credential was entered for the server it was
// sent to; a new one needs it entered again, which an edit that leaves the secret blank does not do.
func keptCredentialStaysPut(stored, updated models.KeyManagerConfig) error {
	secret := credentialField(updated.AuthMethod)
	for _, d := range credentialDestinations(updated) {
		from := d.endpoint(stored)
		if from == "" || keymanager.SameOrigin(d.endpoint(updated), from) {
			continue
		}
		return utils.NewInvalidInputError(fmt.Sprintf("The %s is on another server now, and the stored credential is "+
			"only sent to the server it was entered for. Enter %s again to use it there.", d.field, secret), "")
	}
	return nil
}

// credentialDestination is an endpoint a provisioning credential, or a token minted with it, is sent
// to, and the field naming it.
type credentialDestination struct {
	field    string
	endpoint func(models.KeyManagerConfig) string
}

var (
	tokenDestination        = credentialDestination{"tokenEndpoint", func(c models.KeyManagerConfig) string { return c.TokenEndpoint }}
	registrationDestination = credentialDestination{"provisioning.registrationEndpoint", func(c models.KeyManagerConfig) string {
		return c.RegistrationEndpoint
	}}
)

// credentialDestinations are where cfg's provisioning credential goes: a client secret to the token
// endpoint, and the token minted with it to the registration endpoint; a password or an API key to
// the registration endpoint.
func credentialDestinations(cfg models.KeyManagerConfig) []credentialDestination {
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

// refuseProvisionFields refuses what only a key manager the platform registers applications on has.
func refuseProvisionFields(req *spec.KeyManagerRequest) error {
	if req.Provisioning != nil {
		return utils.NewInvalidInputError("A provision key manager has no provisioning: its applications are "+
			"created in the identity server. Leave it out.", "")
	}
	return nil
}

// applyCommon validates and sets what every key manager has: its name, description, endpoints,
// and the issuer and JWKS URI that identify its tokens. Only an endpoint that changed is checked, so a key manager
// saved under a looser policy can still be edited.
func (s *keyManagerService) applyCommon(ctx context.Context, km *models.KeyManager, req *spec.KeyManagerRequest) error {
	var err error
	if km.DisplayName, err = keyManagerDisplayName(req.DisplayName); err != nil {
		return err
	}
	description := trimmed(req.Description)
	if utf8.RuneCountInString(description) > keyManagerMaxDescription {
		return utils.NewInvalidInputError(fmt.Sprintf("The description field must be at most %d characters.", keyManagerMaxDescription), "")
	}
	km.Description = utils.StrAsStrPointerIfNotEmpty(description)
	if endpoint := strings.TrimSpace(req.TokenEndpoint); endpoint == "" || endpoint != km.Config.TokenEndpoint {
		if km.Config.TokenEndpoint, err = s.dialableURL(ctx, endpoint, "tokenEndpoint"); err != nil {
			return err
		}
	}
	authorization := trimmed(req.AuthorizationEndpoint)
	if authorization != "" && authorization != km.Config.AuthorizationEndpoint {
		if authorization, err = s.browserURL(authorization, "authorizationEndpoint"); err != nil {
			return err
		}
	}
	km.Config.AuthorizationEndpoint = authorization
	issuer := trimmed(req.Issuer)
	if utf8.RuneCountInString(issuer) > keyManagerMaxURL {
		return utils.NewInvalidInputError(fmt.Sprintf("The issuer field must be at most %d characters.", keyManagerMaxURL), "")
	}
	km.Config.Issuer = issuer
	jwks := trimmed(req.JwksUri)
	if jwks != "" && jwks != km.Config.JWKSURI {
		if jwks, err = s.browserURL(jwks, "jwksUri"); err != nil {
			return err
		}
	}
	km.Config.JWKSURI = jwks
	// Only with a JWKS URI, the fetch it is about.
	km.Config.JWKSSkipTLSVerify = jwks != "" && req.JwksSkipTlsVerify != nil && *req.JwksSkipTlsVerify
	return nil
}

func (s *keyManagerService) Delete(ctx context.Context, ouID, handle string) error {
	km, err := s.repo.GetByHandle(ctx, ouID, strings.TrimSpace(handle))
	if err != nil {
		return err
	}
	attempt, err := audit.Begin(ctx, audit.ActionKeyManagerDelete, keyManagerAuditOptions(km, false)...)
	if err != nil {
		return err
	}
	err = s.repo.Delete(ctx, ouID, km.ID)
	attempt.Complete(ctx, err)
	if err != nil {
		return err
	}
	s.drivers.forget(ouID, km.Handle)
	withCorrelation(ctx, s.logger).Info("Key manager deleted", "ouID", ouID, "keyManager", km.Handle)
	return nil
}

func (s *keyManagerService) Configurations() []spec.KeyManagerConfiguration {
	list := []spec.KeyManagerConfiguration{}
	for _, o := range keymanager.TypeOptions() {
		if o.KeyCreation != keymanager.KeyCreationRegister {
			continue
		}
		configuration := spec.KeyManagerConfiguration{Type: o.Type, DisplayName: o.Label, GrantTypes: []spec.KeyManagerKeyPropertyOption{}}
		for _, p := range o.Properties {
			if p.Name != keymanager.PropertyGrantTypes {
				continue
			}
			for _, opt := range p.Options {
				configuration.GrantTypes = append(configuration.GrantTypes, spec.KeyManagerKeyPropertyOption{Value: opt.Value, Label: opt.Label})
			}
		}
		list = append(list, configuration)
	}
	return list
}

func (s *keyManagerService) Discover(ctx context.Context, rawURL string) (*spec.KeyManagerDiscoveryResponse, error) {
	var opts []oidc.Option
	if !s.allowHTTP {
		opts = append(opts, oidc.RequireHTTPS())
	}
	// One deadline covers the document and the checks of the endpoints in it, which resolve their hosts.
	ctx, cancel := context.WithTimeout(ctx, keyManagerDiscoveryTimeout)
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
		withCorrelation(ctx, s.logger).Warn("Key manager discovery failed", "error", err)
		return nil, utils.NewInvalidInputError(discoveryFailure(err), "")
	}
	return &spec.KeyManagerDiscoveryResponse{
		TokenEndpoint:         utils.StrAsStrPointerIfNotEmpty(usable.TokenEndpoint),
		AuthorizationEndpoint: utils.StrAsStrPointerIfNotEmpty(usable.AuthorizationEndpoint),
		RegistrationEndpoint:  utils.StrAsStrPointerIfNotEmpty(usable.RegistrationEndpoint),
		Issuer:                utils.StrAsStrPointerIfNotEmpty(usable.Issuer),
		JwksUri:               utils.StrAsStrPointerIfNotEmpty(usable.JWKSURI),
	}, nil
}

// usableEndpoints keeps the endpoints of doc that a key manager may be saved with, checked
// as Create checks them, so discovery never fills in an endpoint that saving would then refuse.
func (s *keyManagerService) usableEndpoints(ctx context.Context, doc *oidc.Document) oidc.Document {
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
	if utf8.RuneCountInString(doc.Issuer) <= keyManagerMaxURL {
		usable.Issuer = doc.Issuer
	}
	return usable
}

// errDiscoveryNoEndpoints is a discovery document that names neither endpoint a key manager needs.
var errDiscoveryNoEndpoints = errors.New("the discovery document names no token, authorization or registration endpoint")

// errDiscoveryNoUsableEndpoints is a discovery document whose endpoints the platform may not use, such
// as a key manager behind a proxy that still lists its internal http addresses.
var errDiscoveryNoUsableEndpoints = errors.New("its endpoints are not https URLs on public addresses, which the platform requires")

// discoveryFailure is what to tell the caller about a failed discovery. utils/oidc words each failure
// for a client after utils.ErrInvalidURL, keeping the network's own errors out, so that part is
// passed on; anything else is described only generally.
func discoveryFailure(err error) string {
	cause := ""
	switch {
	case errors.Is(err, errDiscoveryNoEndpoints), errors.Is(err, errDiscoveryNoUsableEndpoints):
		cause = err.Error()
	case errors.Is(err, utils.ErrInvalidURL):
		cause = strings.TrimPrefix(err.Error(), utils.ErrInvalidURL.Error()+": ")
	}
	if cause == "" || strings.Contains(cause, "://") {
		return keyManagerDiscoveryFailed
	}
	return strings.Replace(keyManagerDiscoveryFailed, "that URL.", "that URL: "+cause+".", 1)
}

func (s *keyManagerService) Driver(ctx context.Context, ouID, handle string) (*models.KeyManager, keymanager.KeyManager, error) {
	km, err := s.repo.GetWithSecret(ctx, ouID, strings.TrimSpace(handle))
	if err != nil {
		return nil, nil, err
	}
	cacheKey := driverCacheKey(km)
	if drv, ok := s.drivers.get(cacheKey); ok {
		return km, drv, nil
	}
	// Requests are time-bounded by the driver, and never follow a redirect.
	client := keymanager.NewClient(s.allowPrivate, s.allowHTTP)
	request := keymanager.Anonymous(client)
	if km.RegistersClients() {
		secret := km.Credential
		cfg := km.Config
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
			return nil, nil, fmt.Errorf("key manager %q has an unusable provisioning credential: %w", km.Handle, err)
		}
	}
	drv, ok := keymanager.New(km.Type, keymanager.Config{
		TokenEndpoint: km.Config.TokenEndpoint, RegistrationEndpoint: km.Config.RegistrationEndpoint,
		Secrets: []string{km.Credential},
	}, request)
	if !ok {
		return nil, nil, fmt.Errorf("key manager %q is of type %q, which this build does not provide", km.Handle, km.Type)
	}
	return km, s.drivers.put(cacheKey, drv), nil
}

// applyProvisioning validates p and writes it onto km. On update, a secret left out keeps the stored
// one while the method is unchanged. It reports whether a new secret was supplied.
func (s *keyManagerService) applyProvisioning(ctx context.Context, km *models.KeyManager, p *spec.KeyManagerProvisioning, isUpdate bool) (bool, error) {
	registration := strings.TrimSpace(p.RegistrationEndpoint)
	if registration == "" || registration != km.Config.RegistrationEndpoint {
		var err error
		if registration, err = s.dialableURL(ctx, registration, "provisioning.registrationEndpoint"); err != nil {
			return false, err
		}
	}
	grants, err := supportedGrantTypes(km.Type, p.SupportedGrantTypes)
	if err != nil {
		return false, err
	}

	method := p.Auth.Method
	// The stored secret is kept only for the same identity: a new client ID or username needs its own,
	// or the platform would act as another identity with a secret entered for the previous one.
	stored := isUpdate && km.Config.AuthMethod == method && km.HasCredential()
	held := stored
	cfg := models.KeyManagerConfig{
		TokenEndpoint: km.Config.TokenEndpoint, AuthorizationEndpoint: km.Config.AuthorizationEndpoint,
		Issuer: km.Config.Issuer, JWKSURI: km.Config.JWKSURI, JWKSSkipTLSVerify: km.Config.JWKSSkipTLSVerify,
		RegistrationEndpoint: registration, AuthMethod: method, SupportedGrantTypes: grants,
	}
	var secret string
	var missing []string
	switch method {
	case keymanager.AuthClientCredentials:
		cfg.ClientID = trimmed(p.Auth.ClientId)
		held = stored && cfg.ClientID == km.Config.ClientID
		if len(p.Auth.Scopes) > keyManagerMaxListItems {
			return false, utils.NewInvalidInputError(fmt.Sprintf("The auth.scopes field can list at most %d scopes.", keyManagerMaxListItems), "")
		}
		cfg.Scopes = uniqueTrimmed(p.Auth.Scopes)
		cfg.Resource = trimmed(p.Auth.Resource)
		if cfg.ClientID == "" {
			missing = append(missing, "auth.clientId")
		}
		secret = utils.StrPointerAsStr(p.Auth.ClientSecret, "")
		if secret == "" && stored && !held && cfg.ClientID != "" {
			return false, utils.NewInvalidInputError("auth.clientSecret is required when auth.clientId changes: the stored "+
				"secret belongs to the previous client.", "")
		}
		if secret == "" && !held {
			missing = append(missing, "auth.clientSecret")
		}
	case keymanager.AuthBasic:
		cfg.Username = trimmed(p.Auth.Username)
		held = stored && cfg.Username == km.Config.Username
		if cfg.Username == "" {
			missing = append(missing, "auth.username")
		}
		// HTTP Basic splits at the first colon, so the server would read the rest as the password.
		if strings.Contains(cfg.Username, ":") {
			return false, utils.NewInvalidInputError("auth.username cannot contain a colon: HTTP Basic authentication reads it as the end of the username.", "")
		}
		secret = utils.StrPointerAsStr(p.Auth.Password, "")
		if secret == "" && stored && !held && cfg.Username != "" {
			return false, utils.NewInvalidInputError("auth.password is required when auth.username changes: the stored "+
				"password belongs to the previous user.", "")
		}
		if secret == "" && !held {
			missing = append(missing, "auth.password")
		}
	case keymanager.AuthAPIKey:
		cfg.HeaderName = trimmed(p.Auth.HeaderName)
		cfg.Scheme = trimmed(p.Auth.Scheme)
		if cfg.HeaderName != "" {
			if err := keymanager.ValidateAPIKeyHeader(cfg.HeaderName); err != nil {
				return false, utils.NewInvalidInputError("auth.headerName: "+err.Error(), "")
			}
		}
		if err := keymanager.ValidateAPIKeyScheme(cfg.Scheme); err != nil {
			return false, utils.NewInvalidInputError("auth.scheme: "+err.Error()+".", "")
		}
		secret = utils.StrPointerAsStr(p.Auth.ApiKey, "")
		if secret == "" && !held {
			missing = append(missing, "auth.apiKey")
		}
		// Checked now, as the header value it is sent in: it would otherwise only fail on first use.
		if _, err := keymanager.APIKeyHeaderValue(cfg.Scheme, secret); secret != "" && err != nil {
			return false, utils.NewInvalidInputError("auth.apiKey: "+err.Error()+".", "")
		}
	default:
		return false, utils.NewInvalidInputError(fmt.Sprintf("auth.method must be one of: %s, %s, %s.",
			keymanager.AuthClientCredentials, keymanager.AuthBasic, keymanager.AuthAPIKey), "")
	}
	if len(missing) > 0 {
		return false, utils.NewInvalidInputError(fmt.Sprintf("Missing required field(s) for auth.method %q: %s.",
			method, strings.Join(missing, ", ")), "")
	}
	for _, f := range []struct {
		name, value string
		max         int
	}{
		{"auth.clientId", cfg.ClientID, keyManagerMaxName},
		{"auth.username", cfg.Username, keyManagerMaxName},
		{"auth.headerName", cfg.HeaderName, keyManagerMaxName},
		{"auth.scheme", cfg.Scheme, keyManagerMaxScheme},
		{"auth.resource", cfg.Resource, keyManagerMaxURL},
	} {
		if utf8.RuneCountInString(f.value) > f.max {
			return false, utils.NewInvalidInputError(fmt.Sprintf("The %s field must be at most %d characters.", f.name, f.max), "")
		}
	}
	if utf8.RuneCountInString(secret) > keyManagerMaxSecret {
		return false, utils.NewInvalidInputError(fmt.Sprintf("The provisioning credential must be at most %d characters.", keyManagerMaxSecret), "")
	}

	km.Credential = secret
	km.Config = cfg
	return secret != "", nil
}

// supportedGrantTypes checks requested against the grants the type's driver offers. Empty allows
// every grant it offers.
func supportedGrantTypes(typ string, requested []string) ([]string, error) {
	if len(requested) > keyManagerMaxListItems {
		return nil, utils.NewInvalidInputError(fmt.Sprintf("The provisioning.supportedGrantTypes field can list at most %d grant types.", keyManagerMaxListItems), "")
	}
	grants := uniqueTrimmed(requested)
	if len(grants) == 0 {
		return nil, nil
	}
	drv, _ := keymanager.New(typ, keymanager.Config{}, nil)
	var offered []string
	if drv != nil {
		for _, p := range drv.Properties() {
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
		return nil, utils.NewInvalidInputError(fmt.Sprintf("provisioning.supportedGrantTypes names grants the %s type "+
			"does not offer: %s. It offers: %s.", typ, strings.Join(unknown, ", "), strings.Join(offered, ", ")), "")
	}
	return grants, nil
}

// dialableURL trims raw and checks it is an https URL on a public address: http is accepted when http
// endpoints are allowed, and any address when private endpoints are allowed.
func (s *keyManagerService) dialableURL(ctx context.Context, raw, field string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", utils.NewInvalidInputError(fmt.Sprintf("The %s field is required.", field), "")
	}
	if utf8.RuneCountInString(v) > keyManagerMaxURL {
		return "", utils.NewInvalidInputError(fmt.Sprintf("The %s field must be at most %d characters.", field, keyManagerMaxURL), "")
	}
	parsed, err := ssrf.ValidateURLShape(v)
	switch {
	case err != nil:
		problem := err.Error()
		if urlErr := (*url.Error)(nil); errors.As(err, &urlErr) {
			problem = "it is not an absolute URL"
		}
		return "", utils.NewInvalidInputError(fmt.Sprintf("The %s field is not a usable URL: %s.", field, problem), "")
	case parsed.Scheme != "https" && !s.allowHTTP:
		return "", utils.NewInvalidInputError(fmt.Sprintf("The %s field must be an https URL.", field), "")
	case hasEndpointExtras(parsed, v):
		return "", endpointExtrasRefused(field)
	case !s.allowPrivate:
		if err := ssrf.ValidateURL(ctx, v); err != nil {
			// The cause can name internal DNS, so it is logged rather than returned.
			withCorrelation(ctx, s.logger).Warn("Key manager endpoint refused", "field", field, "error", err)
			return "", utils.NewInvalidInputError(fmt.Sprintf("The %s field must be on a public address that resolves.", field), "")
		}
	}
	return v, nil
}

// browserURL checks raw is an absolute http(s) URL, https unless http endpoints are allowed. Used
// for an endpoint shown to developers that the platform never calls, so its address is not resolved.
func (s *keyManagerService) browserURL(raw, field string) (string, error) {
	if utf8.RuneCountInString(raw) > keyManagerMaxURL {
		return "", utils.NewInvalidInputError(fmt.Sprintf("The %s field must be at most %d characters.", field, keyManagerMaxURL), "")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", utils.NewInvalidInputError(fmt.Sprintf("The %s field must be an absolute http(s) URL.", field), "")
	}
	if parsed.Scheme != "https" && !s.allowHTTP {
		return "", utils.NewInvalidInputError(fmt.Sprintf("The %s field must be an https URL.", field), "")
	}
	if hasEndpointExtras(parsed, raw) {
		return "", endpointExtrasRefused(field)
	}
	return raw, nil
}

// hasEndpointExtras reports whether an endpoint URL carries user information, a query string or a
// fragment. Endpoints are stored as entered and shown to every member who may read the key manager,
// so a credential or token placed in one would be disclosed; no endpoint the platform uses needs them.
// raw is checked for "#" too, since url.ParseRequestURI leaves a fragment in the path.
func hasEndpointExtras(parsed *url.URL, raw string) bool {
	return parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" ||
		strings.Contains(raw, "#")
}

func endpointExtrasRefused(field string) error {
	return utils.NewInvalidInputError(fmt.Sprintf("The %s field must not carry user information, a query string "+
		"or a fragment.", field), "")
}

func keyManagerDisplayName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > keyManagerMaxName {
		return "", utils.NewInvalidInputError("The displayName field is required and must be at most 255 characters.", "")
	}
	return name, nil
}

// handlePattern is the form of a key manager's or an OAuth2 key's handle, its name.
var handlePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,255}$`)

// resourceName checks a request's name: the handle of a resource of kind noun, which may not be one
// of reserved.
func resourceName(raw, noun string, reserved ...string) (string, error) {
	handle := strings.TrimSpace(raw)
	if !handlePattern.MatchString(handle) {
		return "", utils.NewInvalidInputError("name is required and may contain only letters, numbers, underscores "+
			"and hyphens, up to 255 characters.", "")
	}
	if slices.Contains(reserved, handle) {
		return "", utils.NewInvalidInputError(fmt.Sprintf("The name %q is reserved. Choose another name for the %s.", handle, noun),
			"")
	}
	return handle, nil
}

// registeringTypes are the key manager types the platform registers applications on: the drivers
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

// keyManagerResponse renders a key manager for the API. Secrets are never rendered:
// credentialStored says whether one is held.
func keyManagerResponse(km *models.KeyManager) spec.KeyManager {
	cfg := km.Config
	out := spec.KeyManager{
		Name:                  km.Handle,
		DisplayName:           km.DisplayName,
		Description:           km.Description,
		Type:                  km.Type,
		TokenEndpoint:         cfg.TokenEndpoint,
		AuthorizationEndpoint: utils.StrAsStrPointerIfNotEmpty(cfg.AuthorizationEndpoint),
		Issuer:                utils.StrAsStrPointerIfNotEmpty(cfg.Issuer),
		JwksUri:               utils.StrAsStrPointerIfNotEmpty(cfg.JWKSURI),
		KeyProperties:         []spec.KeyManagerKeyProperty{},
		CreatedBy:             km.CreatedBy,
		CreatedAt:             km.CreatedAt,
		UpdatedAt:             km.UpdatedAt,
	}
	if cfg.JWKSURI != "" {
		out.JwksSkipTlsVerify = &cfg.JWKSSkipTLSVerify
	}
	if drv, ok := keymanager.New(km.Type, keymanager.Config{}, nil); ok {
		out.KeyProperties = toKeyProperties(KeyProperties(km, drv))
	}
	if !km.RegistersClients() {
		return out
	}
	out.CredentialStored = km.HasCredential() || km.Credential != ""
	out.Provisioning = &spec.KeyManagerProvisioning{
		RegistrationEndpoint: cfg.RegistrationEndpoint,
		SupportedGrantTypes:  cfg.SupportedGrantTypes,
		Auth: spec.KeyManagerProvisioningAuth{
			Method:     cfg.AuthMethod,
			ClientId:   utils.StrAsStrPointerIfNotEmpty(cfg.ClientID),
			Scopes:     cfg.Scopes,
			Resource:   utils.StrAsStrPointerIfNotEmpty(cfg.Resource),
			Username:   utils.StrAsStrPointerIfNotEmpty(cfg.Username),
			HeaderName: utils.StrAsStrPointerIfNotEmpty(cfg.HeaderName),
			Scheme:     utils.StrAsStrPointerIfNotEmpty(cfg.Scheme),
		},
	}
	return out
}

// keyManagerAuditOptions describes a key manager for its audit record: where the provisioning credential
// is sent and whether it changed, never the credential.
func keyManagerAuditOptions(km *models.KeyManager, secretChanged bool) []audit.Option {
	opts := []audit.Option{
		audit.Org(km.OUID),
		audit.ResourceNamed(audit.ResourceKeyManager, km.Handle, km.DisplayName),
		audit.Detail("keyManagerHandle", km.Handle),
		audit.Detail("displayName", km.DisplayName),
		audit.Detail("type", km.Type),
		audit.Detail("tokenEndpoint", km.Config.TokenEndpoint),
		audit.Detail("secretChanged", secretChanged),
	}
	if km.Config.AuthMethod != "" {
		opts = append(opts, audit.Detail("authMethod", km.Config.AuthMethod))
	}
	// The identity the platform acts as at the identity server; neither is a secret.
	if km.Config.ClientID != "" {
		opts = append(opts, audit.Detail("provisioningClientId", km.Config.ClientID))
	}
	if km.Config.Username != "" {
		opts = append(opts, audit.Detail("provisioningUsername", km.Config.Username))
	}
	if km.Config.RegistrationEndpoint != "" {
		opts = append(opts, audit.Detail("registrationEndpoint", km.Config.RegistrationEndpoint))
	}
	// The issuer and JWKS URI that identify the key manager's tokens to whoever verifies them.
	if km.Config.Issuer != "" {
		opts = append(opts, audit.Detail("issuer", km.Config.Issuer))
	}
	if km.Config.JWKSURI != "" {
		opts = append(opts, audit.Detail("jwksUri", km.Config.JWKSURI),
			audit.Detail("jwksSkipTlsVerify", km.Config.JWKSSkipTLSVerify))
	}
	return opts
}

func toKeyProperties(properties []keymanager.Property) []spec.KeyManagerKeyProperty {
	out := make([]spec.KeyManagerKeyProperty, 0, len(properties))
	for _, p := range properties {
		prop := spec.KeyManagerKeyProperty{
			Name: p.Name, Label: p.Label, Type: p.Type, Description: utils.StrAsStrPointerIfNotEmpty(p.Description), Required: p.Required,
			Default: p.Default,
		}
		for _, o := range p.Options {
			prop.Options = append(prop.Options, spec.KeyManagerKeyPropertyOption{Value: o.Value, Label: o.Label})
		}
		if p.RequiredWhen != nil {
			prop.RequiredWhen = &spec.KeyManagerKeyPropertyCondition{Property: p.RequiredWhen.Property, AnyOf: p.RequiredWhen.AnyOf}
		}
		out = append(out, prop)
	}
	return out
}

func trimmed(s *string) string { return strings.TrimSpace(utils.StrPointerAsStr(s, "")) }
