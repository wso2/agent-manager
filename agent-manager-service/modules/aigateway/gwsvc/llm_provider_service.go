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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// DeploymentResult captures the outcome of deploying to a single gateway.
type DeploymentResult = gwmodels.GatewayDeploymentResult

// CreateAndDeployResponse contains the created provider and deployment results
type CreateAndDeployResponse struct {
	Provider    *gwmodels.LLMProvider `json:"provider"`
	Deployments []DeploymentResult    `json:"deployments"`
}

// UpdateAndSyncResponse contains the updated provider and sync results
type UpdateAndSyncResponse struct {
	Provider      *gwmodels.LLMProvider `json:"provider"`
	Deployments   []DeploymentResult    `json:"deployments"`   // Results for new gateway deployments
	Undeployments []DeploymentResult    `json:"undeployments"` // Results for removed gateway undeployments
}

// LLMProviderService handles LLM provider business logic
type LLMProviderService struct {
	db               *gorm.DB
	providerRepo     gwrepo.LLMProviderRepository
	templateRepo     gwrepo.LLMProviderTemplateRepository
	templateStore    *LLMTemplateStore
	proxyRepo        gwrepo.LLMProxyRepository
	artifactRepo     gwrepo.ArtifactRepository
	gatewayRepo      gwrepo.GatewayRepository
	deploymentRepo   gwrepo.DeploymentRepository
	agentMappingRepo gwrepo.EnvAgentModelMappingRepository
	apiKeyService    *LLMProviderAPIKeyService
	imports          *GatewayImports

	// proxySyncLocks serialises dependent-proxy syncs per provider. Zero value is
	// usable, so it needs no wiring in the constructor.
	proxySyncLocks sync.Map
}

// lockProviderSync serialises syncs for one provider and returns the release func.
// Without it two overlapping edits race: the slower goroutine can read valid state,
// then write it after the faster one, leaving a proxy unsecured while its provider
// requires a key. Process-local — multiple replicas would need the same guarantee
// in the database.
func (s *LLMProviderService) lockProviderSync(providerUUID string) func() {
	v, _ := s.proxySyncLocks.LoadOrStore(providerUUID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// NewLLMProviderService creates a new LLM provider service
func NewLLMProviderService(
	db *gorm.DB,
	providerRepo gwrepo.LLMProviderRepository,
	templateRepo gwrepo.LLMProviderTemplateRepository,
	templateStore *LLMTemplateStore,
	proxyRepo gwrepo.LLMProxyRepository,
	artifactRepo gwrepo.ArtifactRepository,
	gatewayRepo gwrepo.GatewayRepository,
	deploymentRepo gwrepo.DeploymentRepository,
	agentMappingRepo gwrepo.EnvAgentModelMappingRepository,
	apiKeyService *LLMProviderAPIKeyService,
	imports *GatewayImports,
) *LLMProviderService {
	return &LLMProviderService{
		db:               db,
		providerRepo:     providerRepo,
		templateRepo:     templateRepo,
		templateStore:    templateStore,
		proxyRepo:        proxyRepo,
		artifactRepo:     artifactRepo,
		gatewayRepo:      gatewayRepo,
		deploymentRepo:   deploymentRepo,
		agentMappingRepo: agentMappingRepo,
		apiKeyService:    apiKeyService,
		imports:          imports,
	}
}

// providerVersionPattern mirrors the spec's `version` pattern. The endpoint used to
// accept anything, so a client sending "v1" persisted a version its own generated
// types declare as invalid.
var providerVersionPattern = regexp.MustCompile(`^v\d+\.\d+$`)

func validateProviderVersion(version string) error {
	if !providerVersionPattern.MatchString(version) {
		return fmt.Errorf("%w: version must match %s, e.g. v1.0", httpx.ErrInvalidInput, providerVersionPattern)
	}
	return nil
}

// providerDeployFailure aborts a CreateAndDeploy whose every gateway deployment failed, rolling back the provider.
type providerDeployFailure struct{ message string }

func (e *providerDeployFailure) Error() string { return e.message }

// summarizeDeploymentFailures joins the per-gateway errors so the caller learns why
// the deployments failed instead of only that they did.
func summarizeDeploymentFailures(results []DeploymentResult) string {
	reasons := make([]string, 0, len(results))
	for _, result := range results {
		if !result.Success {
			reasons = append(reasons, fmt.Sprintf("%s: %s", result.GatewayID, result.Error))
		}
	}
	return strings.Join(reasons, "; ")
}

// resolveTemplate returns the built-in or org-owned template behind handle.
func (s *LLMProviderService) resolveTemplate(handle, ouID string) (*gwmodels.LLMProviderTemplate, error) {
	return resolveLLMTemplate(s.templateStore, s.templateRepo, handle, ouID)
}

// resolveLLMTemplate returns the built-in template behind handle, else the organization's own, read through repo.
func resolveLLMTemplate(
	store *LLMTemplateStore, repo gwrepo.LLMProviderTemplateRepository, handle, ouID string,
) (*gwmodels.LLMProviderTemplate, error) {
	if builtin := store.Get(handle); builtin != nil {
		return builtin, nil
	}

	userTemplate, err := repo.GetByHandle(handle, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProviderTemplateNotFound
		}
		return nil, fmt.Errorf("failed to validate template: %w", err)
	}
	if userTemplate == nil {
		return nil, gwerr.ErrLLMProviderTemplateNotFound
	}
	return userTemplate, nil
}

// applyTemplateUpstreamDefaults fills the upstream URL and auth scheme from the
// template's metadata wherever the caller left them unset. Every client documents
// these as inherited from the template, but no layer applied them: a provider
// created without an explicit --upstream-url deployed a proxy whose upstream URL was
// empty and was silently dropped from the gateway config.
//
// Caller-supplied values always win, and this must run before the credential is
// encrypted so the template's value prefix lands inside the ciphertext.
func applyTemplateUpstreamDefaults(provider *gwmodels.LLMProvider, template *gwmodels.LLMProviderTemplate) {
	meta := template.Metadata
	hasInheritableDefaults := meta != nil && (meta.EndpointURL != "" || meta.Auth != nil)
	if !hasInheritableDefaults {
		return
	}

	if provider.Configuration.Upstream == nil {
		provider.Configuration.Upstream = &gwmodels.UpstreamConfig{}
	}
	if provider.Configuration.Upstream.Main == nil {
		provider.Configuration.Upstream.Main = &gwmodels.UpstreamEndpoint{}
	}
	main := provider.Configuration.Upstream.Main

	if main.URL == "" {
		main.URL = meta.EndpointURL
	}
	if meta.Auth != nil {
		main.Auth = applyTemplateAuthDefaults(main.Auth, meta.Auth)
	}
}

// applyTemplateAuthDefaults fills in the auth type, header and value prefix the
// template declares. An endpoint that has a URL but no auth block still gets the
// template's scheme, so `--upstream-url` without a credential no longer produces a
// provider that cannot authenticate.
func applyTemplateAuthDefaults(auth *gwmodels.UpstreamAuth, templateAuth *gwmodels.LLMProviderTemplateAuth) *gwmodels.UpstreamAuth {
	if auth == nil {
		auth = &gwmodels.UpstreamAuth{}
	}
	// Copied rather than aliased: for a built-in handle templateAuth points into the
	// process-wide template store, so handing out &templateAuth.Type would let a write
	// through the provider corrupt the template for every organization.
	if gwutil.StrPointerAsStr(auth.Type, "") == "" && templateAuth.Type != "" {
		authType := templateAuth.Type
		auth.Type = &authType
	}
	if gwutil.StrPointerAsStr(auth.Header, "") == "" && templateAuth.Header != "" {
		header := templateAuth.Header
		auth.Header = &header
	}
	if templateAuth.ValuePrefix != "" && auth.Value != nil &&
		!strings.HasPrefix(*auth.Value, templateAuth.ValuePrefix) {
		prefixed := templateAuth.ValuePrefix + *auth.Value
		auth.Value = &prefixed
	}
	return auth
}

// resolveProvider looks up a provider by UUID or handle.
func (s *LLMProviderService) resolveProvider(identifier, ouID string) (*gwmodels.LLMProvider, error) {
	if _, err := uuid.Parse(identifier); err == nil {
		return s.providerRepo.GetByUUID(identifier, ouID)
	}
	return s.providerRepo.GetByHandle(identifier, ouID)
}

// validateProxyAPIKeyLocation adapts gwmodels.SecurityConfig.ValidateAPIKeyLocation — the
// single definition of which locations the gateway can enforce — to the ErrInvalidInput
// convention this package's callers expect, so a rejected location surfaces as a 400
// rather than a 500.
func validateProxyAPIKeyLocation(provider *gwmodels.LLMProvider) error {
	if provider == nil {
		return nil
	}
	if err := provider.Configuration.Security.ValidateAPIKeyLocation(); err != nil {
		return fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
	}
	return nil
}

// applyDefaultProxyAPIKeyHeader defaults a blank ingress API key name to the same
// value providerProxyAPIKeySecurity would resolve, so the provider's stored security
// config (and therefore the console's security tab, deployment YAML, and provisioned
// proxies) all agree on one name up front instead of each resolving a blank value
// separately. Only the name defaults; the location is left as the caller set it, having
// already been held to header-only by validateProxyAPIKeyLocation.
func applyDefaultProxyAPIKeyHeader(provider *gwmodels.LLMProvider) {
	sec := provider.Configuration.Security
	if !isAPIKeyAuthEnabled(sec) {
		return
	}
	if strings.TrimSpace(sec.APIKey.Key) == "" {
		name, _ := providerProxyAPIKeySecurity(provider)
		sec.APIKey.Key = name
	}
}

// Create creates a new LLM provider
func (s *LLMProviderService) Create(ctx context.Context, ouID, createdBy string, provider *gwmodels.LLMProvider) (*gwmodels.LLMProvider, error) {
	if err := s.prepareProvider(ouID, createdBy, provider); err != nil {
		return nil, err
	}
	return s.insertProvider(ouID, provider, func(*gorm.DB) error { return nil })
}

// prepareProvider validates a new provider, fills its defaults from its template and encrypts its upstream key.
func (s *LLMProviderService) prepareProvider(ouID, createdBy string, provider *gwmodels.LLMProvider) error {
	slog.Info("LLMProviderService.Create: starting", "ouID", ouID, "createdBy", createdBy)

	if provider == nil {
		slog.Error("LLMProviderService.Create: provider is nil", "ouID", ouID)
		return httpx.ErrInvalidInput
	}

	// Extract handle, name, and version from configuration
	// Note: handle is not in Configuration, so we use name as handle
	name := provider.Configuration.Name
	version := provider.Configuration.Version

	// Use name as handle (artifact identifier)
	handle := provider.Configuration.Handle

	slog.Info("LLMProviderService.Create: extracted configuration", "ouID", ouID, "handle", handle, "name", name, "version", version)

	if handle == "" || name == "" || version == "" {
		slog.Error("LLMProviderService.Create: missing required fields", "ouID", ouID, "handle", handle, "name", name, "version", version)
		return httpx.ErrInvalidInput
	}

	// Fail fast if a provider with this handle already exists, before storing its credential.
	if _, err := s.providerRepo.GetByHandle(handle, ouID); err == nil {
		slog.Warn("LLMProviderService.Create: provider already exists", "ouID", ouID, "handle", handle)
		return gwerr.ErrLLMProviderExists
	}

	// Validate template exists
	template := provider.Configuration.Template
	if template == "" {
		slog.Error("LLMProviderService.Create: template not specified", "ouID", ouID, "handle", handle)
		return httpx.ErrInvalidInput
	}

	if err := validateProxyAPIKeyLocation(provider); err != nil {
		slog.Warn("LLMProviderService.Create: unsupported api key location", "ouID", ouID, "handle", handle, "error", err)
		return err
	}

	// Set default values
	provider.CreatedBy = createdBy
	if provider.Configuration.Context == nil {
		defaultContext := "/"
		provider.Configuration.Context = &defaultContext
	}
	applyDefaultProxyAPIKeyHeader(provider)

	slog.Info("LLMProviderService.Create: set default values", "ouID", ouID, "handle", handle, "context", *provider.Configuration.Context)

	// Serialize model providers to ModelList
	if len(provider.ModelProviders) > 0 {
		slog.Info("LLMProviderService.Create: serializing model providers", "ouID", ouID, "handle", handle, "count", len(provider.ModelProviders))
		modelListBytes, err := json.Marshal(provider.ModelProviders)
		if err != nil {
			slog.Error("LLMProviderService.Create: failed to serialize model providers", "ouID", ouID, "handle", handle, "error", err)
			return fmt.Errorf("failed to serialize model providers: %w", err)
		}
		provider.ModelList = string(modelListBytes)
	}

	// Resolve the template (built-in or org-owned) rather than merely checking that
	// it exists: the upstream endpoint and auth scheme every client documents as
	// "inherited from the template" live in its metadata.
	slog.Info("LLMProviderService.Create: resolving template", "ouID", ouID, "handle", handle, "template", template)
	resolvedTemplate, err := s.resolveTemplate(template, ouID)
	if err != nil {
		slog.Warn("LLMProviderService.Create: template unusable", "ouID", ouID, "handle", handle, "template", template, "error", err)
		return err
	}

	// Set template handle in provider
	provider.TemplateHandle = template

	applyTemplateUpstreamDefaults(provider, resolvedTemplate)

	if err := validateProviderVersion(version); err != nil {
		slog.Warn("LLMProviderService.Create: invalid version", "ouID", ouID, "handle", handle, "version", version)
		return err
	}

	// Validate mutual exclusivity of Auth.Value and Auth.SecretRef
	if provider.Configuration.Upstream != nil &&
		provider.Configuration.Upstream.Main != nil &&
		provider.Configuration.Upstream.Main.Auth != nil {
		if err := provider.Configuration.Upstream.Main.Auth.Validate(); err != nil {
			return err
		}
	}

	if err := provider.Configuration.Resilience.Validate(); err != nil {
		return fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
	}

	return nil
}

// insertProvider stores a prepared provider and runs then in the same transaction, then reads it back.
func (s *LLMProviderService) insertProvider(ouID string, provider *gwmodels.LLMProvider, then func(tx *gorm.DB) error) (*gwmodels.LLMProvider, error) {
	handle := provider.Configuration.Handle
	slog.Info("LLMProviderService.Create: creating provider in database", "ouID", ouID, "handle", handle)
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Create provider - uniqueness enforced by DB constraint
		if err := s.providerRepo.Create(tx, provider, handle, provider.Configuration.Name, provider.Configuration.Version, ouID); err != nil {
			return err
		}
		return then(tx)
	})
	if err != nil {
		if dberr.IsDuplicateKey(err) {
			slog.Warn("LLMProviderService.Create: provider already exists (unique constraint)", "ouID", ouID, "handle", handle)
			return nil, gwerr.ErrLLMProviderExists
		}
		var deployFailure *providerDeployFailure
		if errors.Is(err, gwerr.ErrLLMProviderTemplateNotFound) || errors.As(err, &deployFailure) {
			return nil, err
		}
		slog.Error("LLMProviderService.Create: failed to create provider", "ouID", ouID, "handle", handle, "error", err)
		return nil, fmt.Errorf("failed to create provider: %w", err)
	}

	slog.Info("LLMProviderService.Create: provider created, fetching details", "ouID", ouID, "handle", handle, "uuid", provider.UUID)

	// Fetch created provider by UUID
	created, err := s.providerRepo.GetByUUID(provider.UUID.String(), ouID)
	if err != nil {
		slog.Error("LLMProviderService.Create: failed to fetch created provider", "ouID", ouID, "uuid", provider.UUID, "error", err)
		return nil, fmt.Errorf("failed to fetch created provider: %w", err)
	}

	// Parse model providers from ModelList
	if created.ModelList != "" {
		slog.Info("LLMProviderService.Create: parsing model providers from ModelList", "ouID", ouID, "handle", handle)
		if err := json.Unmarshal([]byte(created.ModelList), &created.ModelProviders); err != nil {
			slog.Error("LLMProviderService.Create: failed to parse model providers", "ouID", ouID, "handle", handle, "error", err)
			return nil, fmt.Errorf("failed to parse model providers: %w", err)
		}
	}

	slog.Info("LLMProviderService.Create: completed successfully", "ouID", ouID, "handle", handle, "providerUUID", created.UUID)
	return created, nil
}

// List lists all LLM providers for an organization
func (s *LLMProviderService) List(ouID string, limit, offset int) ([]*gwmodels.LLMProvider, int, error) {
	slog.Info("LLMProviderService.List: starting", "ouID", ouID, "limit", limit, "offset", offset)

	providers, err := s.providerRepo.List(ouID, limit, offset)
	if err != nil {
		slog.Error("LLMProviderService.List: failed to list providers", "ouID", ouID, "error", err)
		return nil, 0, fmt.Errorf("failed to list providers: %w", err)
	}

	slog.Info("LLMProviderService.List: providers retrieved from repository", "ouID", ouID, "count", len(providers))

	// Parse model providers for each provider
	for i, p := range providers {
		if p.ModelList != "" {
			if err := json.Unmarshal([]byte(p.ModelList), &p.ModelProviders); err != nil {
				slog.Error("LLMProviderService.List: failed to parse model providers", "ouID", ouID, "providerIndex", i, "providerUUID", p.UUID, "error", err)
				return nil, 0, fmt.Errorf("failed to parse model providers: %w", err)
			}
		}
	}

	ids := make([]uuid.UUID, len(providers))
	for i, p := range providers {
		ids[i] = p.UUID
	}
	origins, err := s.imports.Origins(context.Background(), ouID, ids)
	if err != nil {
		slog.Error("LLMProviderService.List: failed to read the origins", "ouID", ouID, "error", err)
		return nil, 0, fmt.Errorf("failed to read where providers were created: %w", err)
	}
	for _, p := range providers {
		o := origins[p.UUID]
		p.Origin, p.SourceGatewayID, p.SourceGatewayName = o.Origin, o.SourceGatewayID, o.SourceGatewayName
	}

	totalCount, err := s.providerRepo.Count(ouID)
	if err != nil {
		slog.Error("LLMProviderService.List: failed to count providers", "ouID", ouID, "error", err)
		return nil, 0, fmt.Errorf("failed to count providers: %w", err)
	}

	slog.Info("LLMProviderService.List: completed successfully", "ouID", ouID, "count", len(providers), "total", totalCount)
	return providers, totalCount, nil
}

// FillOrigin sets where provider was created, unless a read already did.
func (s *LLMProviderService) FillOrigin(ctx context.Context, ouID string, provider *gwmodels.LLMProvider) error {
	if provider.Origin != "" {
		return nil
	}
	origins, err := s.imports.Origins(ctx, ouID, []uuid.UUID{provider.UUID})
	if err != nil {
		return fmt.Errorf("failed to read where the provider was created: %w", err)
	}
	o := origins[provider.UUID]
	provider.Origin, provider.SourceGatewayID, provider.SourceGatewayName = o.Origin, o.SourceGatewayID, o.SourceGatewayName
	return nil
}

// ListAvailableLLMPolicies returns full guardrail policy definitions reported by active
// gateways in the organization, so the console can list and configure them directly
// without depending on the external policy hub. When providerID is non-empty, the result
// is scoped to the gateways that provider is currently deployed to, instead of every
// active gateway in the org.
func (s *LLMProviderService) ListAvailableLLMPolicies(ctx context.Context, ouID, providerID string) (*gwmodels.LLMPolicyAvailabilityResponse, error) {
	var available map[string]llmPolicyManifestItem
	var err error
	if providerID != "" {
		provider, resolveErr := s.resolveProvider(providerID, ouID)
		if resolveErr != nil {
			if errors.Is(resolveErr, gorm.ErrRecordNotFound) {
				return nil, gwerr.ErrLLMProviderNotFound
			}
			return nil, fmt.Errorf("failed to resolve provider: %w", resolveErr)
		}
		if provider == nil {
			return nil, gwerr.ErrLLMProviderNotFound
		}
		available, err = intersectDeployedGatewayLLMPolicies(ctx, s.gatewayRepo, s.deploymentRepo, provider.UUID, ouID)
	} else {
		available, err = intersectActiveGatewayLLMPolicies(s.gatewayRepo, ouID)
	}
	if err != nil {
		return nil, err
	}

	sorted := sortedLLMPolicyManifestItems(available)
	items := make([]gwmodels.LLMPolicyDefinition, 0, len(sorted))
	for _, item := range sorted {
		items = append(items, gwmodels.LLMPolicyDefinition{
			Name:             item.Name,
			Version:          item.Version,
			DisplayName:      item.DisplayName,
			Description:      item.Description,
			Parameters:       item.Parameters,
			SystemParameters: item.SystemParameters,
		})
	}

	return &gwmodels.LLMPolicyAvailabilityResponse{
		Count: int32(len(items)),
		List:  items,
	}, nil
}

// Get retrieves an LLM provider by ID
func (s *LLMProviderService) Get(providerID, ouID string) (*gwmodels.LLMProvider, error) {
	slog.Info("LLMProviderService.Get: starting", "ouID", ouID, "providerID", providerID)

	if providerID == "" {
		slog.Error("LLMProviderService.Get: providerID is empty", "ouID", ouID)
		return nil, httpx.ErrInvalidInput
	}

	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("LLMProviderService.Get: provider not found", "ouID", ouID, "providerID", providerID)
			return nil, gwerr.ErrLLMProviderNotFound
		}
		slog.Error("LLMProviderService.Get: failed to get provider", "ouID", ouID, "providerID", providerID, "error", err)
		return nil, fmt.Errorf("failed to get provider: %w", err)
	}
	if provider == nil {
		slog.Warn("LLMProviderService.Get: provider not found", "ouID", ouID, "providerID", providerID)
		return nil, gwerr.ErrLLMProviderNotFound
	}

	// Parse model providers from ModelList
	if provider.ModelList != "" {
		slog.Info("LLMProviderService.Get: parsing model providers", "ouID", ouID, "providerID", providerID, "providerUUID", provider.UUID)
		if err := json.Unmarshal([]byte(provider.ModelList), &provider.ModelProviders); err != nil {
			slog.Error("LLMProviderService.Get: failed to parse model providers", "ouID", ouID, "providerID", providerID, "error", err)
			return nil, fmt.Errorf("failed to parse model providers: %w", err)
		}
	}

	origins, err := s.imports.Origins(context.Background(), ouID, []uuid.UUID{provider.UUID})
	if err != nil {
		slog.Error("LLMProviderService.Get: failed to read the origin", "ouID", ouID, "providerID", providerID, "error", err)
		return nil, fmt.Errorf("failed to read where the provider was created: %w", err)
	}
	o := origins[provider.UUID]
	provider.Origin, provider.SourceGatewayID, provider.SourceGatewayName = o.Origin, o.SourceGatewayID, o.SourceGatewayName

	slog.Info("LLMProviderService.Get: completed successfully", "ouID", ouID, "providerID", providerID, "providerUUID", provider.UUID)
	return provider, nil
}

// Update updates an existing LLM provider
func (s *LLMProviderService) Update(ctx context.Context, providerID, ouID string, updates *gwmodels.LLMProvider) (*gwmodels.LLMProvider, error) {
	return s.update(ctx, providerID, ouID, updates, nil)
}

// gatewaySync is the gateway set UpdateAndSync places a provider on. update sets keep when a gateway created the
// provider and the set is the one it is placed on now, so nothing is to be deployed or undeployed.
type gatewaySync struct {
	gatewayIDs []string
	keep       bool
}

// update is Update, and with sync the update UpdateAndSync makes before placing the provider.
func (s *LLMProviderService) update(
	ctx context.Context, providerID, ouID string, updates *gwmodels.LLMProvider, sync *gatewaySync,
) (*gwmodels.LLMProvider, error) {
	slog.Info("LLMProviderService.Update: starting", "ouID", ouID, "providerID", providerID)

	if providerID == "" || updates == nil {
		slog.Error("LLMProviderService.Update: invalid input", "ouID", ouID, "providerID", providerID, "updatesIsNil", updates == nil)
		return nil, httpx.ErrInvalidInput
	}
	// An empty version keeps the stored one; a new one must have the form create requires.
	if v := updates.Configuration.Version; v != "" {
		if err := validateProviderVersion(v); err != nil {
			slog.Warn("LLMProviderService.Update: invalid version", "ouID", ouID, "providerID", providerID, "version", v)
			return nil, err
		}
	}

	// Validate template exists (check both built-in and user templates)
	template := updates.Configuration.Template
	if template != "" {
		slog.Info("LLMProviderService.Update: validating template", "ouID", ouID, "providerID", providerID, "template", template)
		templateExists := s.templateStore.Exists(template)
		if !templateExists {
			// Check user templates in database
			userTemplateExists, err := s.templateRepo.Exists(template, ouID)
			if err != nil {
				slog.Error("LLMProviderService.Update: failed to validate user template", "ouID", ouID, "providerID", providerID, "template", template, "error", err)
				return nil, fmt.Errorf("failed to validate template: %w", err)
			}
			if !userTemplateExists {
				slog.Warn("LLMProviderService.Update: template not found", "ouID", ouID, "providerID", providerID, "template", template)
				return nil, gwerr.ErrLLMProviderTemplateNotFound
			}
		}
		// Set template handle in updates
		updates.TemplateHandle = template
	}

	// Serialize model providers to ModelList
	if len(updates.ModelProviders) > 0 {
		slog.Info("LLMProviderService.Update: serializing model providers", "ouID", ouID, "providerID", providerID, "count", len(updates.ModelProviders))
		modelListBytes, err := json.Marshal(updates.ModelProviders)
		if err != nil {
			slog.Error("LLMProviderService.Update: failed to serialize model providers", "ouID", ouID, "providerID", providerID, "error", err)
			return nil, fmt.Errorf("failed to serialize model providers: %w", err)
		}
		updates.ModelList = string(modelListBytes)
	}

	// Validate mutual exclusivity of Auth.Value and Auth.SecretRef
	if updates.Configuration.Upstream != nil &&
		updates.Configuration.Upstream.Main != nil &&
		updates.Configuration.Upstream.Main.Auth != nil {
		if err := updates.Configuration.Upstream.Main.Auth.Validate(); err != nil {
			return nil, err
		}
	}
	if err := updates.Configuration.Resilience.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
	}

	// Snapshot whether API key auth was enabled before this update, so we can revoke
	// user-managed keys below if the user is turning it off. The read must succeed: a
	// swallowed error here would leave the snapshot at false and silently skip revocation,
	// so surface it to the caller instead of proceeding with a stale snapshot.
	existing, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("LLMProviderService.Update: provider not found", "ouID", ouID, "providerID", providerID)
			return nil, gwerr.ErrLLMProviderNotFound
		}
		slog.Error("LLMProviderService.Update: failed to read provider before update", "ouID", ouID, "providerID", providerID, "error", err)
		return nil, fmt.Errorf("failed to read provider before update: %w", err)
	}
	if existing == nil {
		slog.Warn("LLMProviderService.Update: provider not found", "ouID", ouID, "providerID", providerID)
		return nil, gwerr.ErrLLMProviderNotFound
	}
	apiKeyAuthWasEnabled := isAPIKeyAuthEnabled(existing.Configuration.Security)
	// The caller may name the provider by handle; the row is keyed by UUID.
	providerID = existing.UUID.String()

	// Only vet the location when the update touches security — a legacy row stored with
	// an unsupported one would otherwise be uneditable.
	if ProviderAuthHeadersChanged(existing, updates) {
		if err := validateProxyAPIKeyLocation(updates); err != nil {
			slog.Warn("LLMProviderService.Update: unsupported api key location", "ouID", ouID, "providerID", providerID, "error", err)
			return nil, err
		}
	}
	applyDefaultProxyAPIKeyHeader(updates)
	keep, err := s.refuseRuntimeChange(ctx, ouID, existing, updates, sync)
	if err != nil {
		return nil, err
	}
	if sync != nil {
		sync.keep = keep
	}

	// Update provider
	slog.Info("LLMProviderService.Update: updating provider in database", "ouID", ouID, "providerID", providerID)
	if err := s.providerRepo.Update(ctx, updates, providerID, ouID); err != nil {
		// Renaming updates the artifact in the same transaction. Only its
		// name/version constraint is a caller conflict; other DB failures remain errors.
		if dberr.IsDuplicateKey(err) {
			slog.Warn("LLMProviderService.Update: provider name and version already exist", "ouID", ouID, "providerID", providerID)
			return nil, gwerr.ErrLLMProviderExists
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("LLMProviderService.Update: provider not found", "ouID", ouID, "providerID", providerID)
			return nil, gwerr.ErrLLMProviderNotFound
		}
		slog.Error("LLMProviderService.Update: failed to update provider", "ouID", ouID, "providerID", providerID, "error", err)
		return nil, fmt.Errorf("failed to update provider: %w", err)
	}

	// Fetch updated provider
	slog.Info("LLMProviderService.Update: fetching updated provider", "ouID", ouID, "providerID", providerID)
	updated, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		slog.Error("LLMProviderService.Update: failed to fetch updated provider", "ouID", ouID, "providerID", providerID, "error", err)
		return nil, fmt.Errorf("failed to fetch updated provider: %w", err)
	}
	if updated == nil {
		slog.Warn("LLMProviderService.Update: updated provider not found", "ouID", ouID, "providerID", providerID)
		return nil, gwerr.ErrLLMProviderNotFound
	}

	// Parse model providers from ModelList
	if updated.ModelList != "" {
		slog.Info("LLMProviderService.Update: parsing model providers", "ouID", ouID, "providerID", providerID)
		if err := json.Unmarshal([]byte(updated.ModelList), &updated.ModelProviders); err != nil {
			slog.Error("LLMProviderService.Update: failed to parse model providers", "ouID", ouID, "providerID", providerID, "error", err)
			return nil, fmt.Errorf("failed to parse model providers: %w", err)
		}
	}

	// If API key authentication was just turned off, revoke all user-managed API keys for
	// this provider. Best-effort: log and continue so a revoke failure doesn't fail the update.
	if apiKeyAuthWasEnabled && !isAPIKeyAuthEnabled(updated.Configuration.Security) && s.apiKeyService != nil {
		if err := s.apiKeyService.RevokeAllUserManagedKeys(ctx, ouID, providerID); err != nil {
			slog.Warn("LLMProviderService.Update: failed to revoke user-managed API keys after disabling API key security",
				"ouID", ouID, "providerID", providerID, "error", err)
		}
	}

	slog.Info("LLMProviderService.Update: completed successfully", "ouID", ouID, "providerID", providerID, "providerUUID", updated.UUID)
	return updated, nil
}

// Delete deletes an LLM provider after undeploying from all gateways
func (s *LLMProviderService) Delete(ctx context.Context, providerID, ouID string, deploymentService *LLMProviderDeploymentService) error {
	slog.Info("LLMProviderService.Delete: starting", "ouID", ouID, "providerID", providerID)

	if providerID == "" {
		slog.Error("LLMProviderService.Delete: providerID is empty", "ouID", ouID)
		return httpx.ErrInvalidInput
	}

	// Verify provider exists
	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("LLMProviderService.Delete: provider not found", "ouID", ouID, "providerID", providerID)
			return gwerr.ErrLLMProviderNotFound
		}
		slog.Error("LLMProviderService.Delete: failed to get provider", "ouID", ouID, "providerID", providerID, "error", err)
		return fmt.Errorf("failed to get provider: %w", err)
	}
	if provider == nil {
		slog.Warn("LLMProviderService.Delete: provider not found", "ouID", ouID, "providerID", providerID)
		return gwerr.ErrLLMProviderNotFound
	}
	imported, err := s.imports.Imported(ctx, ouID, provider.UUID)
	if err != nil {
		return err
	}
	if imported {
		return s.forget(ctx, provider, ouID)
	}

	// Get all deployed gateways for this provider. providerID may be a handle, so
	// use the UUID resolved above rather than re-parsing the raw identifier.
	providerUUID := provider.UUID

	// Atomically claim the provider for deletion before any gateway I/O or the
	// associated-proxies check. This single UPDATE is the sole source of truth for
	// "a delete is in flight": LLMProxyService.Create locks and rechecks this same
	// status inside its own insert transaction, so a proxy created concurrently
	// either lands before this claim (caught by HasAssociatedProxies just below) or
	// is rejected by Create once the claim is visible — there is no gap where a
	// proxy can slip in unseen by both sides.
	marked, err := s.providerRepo.MarkDeleting(providerUUID)
	if err != nil {
		slog.Error("LLMProviderService.Delete: failed to mark provider deleting", "ouID", ouID, "providerID", providerID, "error", err)
		return fmt.Errorf("failed to mark provider deleting: %w", err)
	}
	if !marked {
		slog.Warn("LLMProviderService.Delete: provider already has a delete in progress", "ouID", ouID, "providerID", providerID)
		return gwerr.ErrLLMProviderDeleteInProgress
	}
	// Cleared on any early return so a failed/aborted delete leaves the provider
	// usable again; deleteCommitted suppresses this once providerRepo.Delete below
	// removes the row (clearing a nonexistent row is a harmless no-op, but skipping
	// it avoids a pointless query on the common success path).
	deleteCommitted := false
	defer func() {
		if !deleteCommitted {
			if clearErr := s.providerRepo.ClearDeleting(providerUUID); clearErr != nil {
				slog.Error("LLMProviderService.Delete: failed to clear deleting flag after aborted delete", "ouID", ouID, "providerID", providerID, "error", clearErr)
			}
		}
	}()

	// Reject before touching any gateway: undeploying is not transactional with the
	// DB delete, so a rejected delete must not leave the provider undeployed. Runs
	// after the claim above so a proxy inserted just before the claim is still seen.
	hasProxies, err := s.providerRepo.HasAssociatedProxies(ctx, providerUUID)
	if err != nil {
		slog.Error("LLMProviderService.Delete: failed to check associated proxies", "ouID", ouID, "providerID", providerID, "error", err)
		return fmt.Errorf("failed to check associated proxies: %w", err)
	}
	if hasProxies {
		slog.Warn("LLMProviderService.Delete: provider has associated proxies", "ouID", ouID, "providerID", providerID)
		return gwerr.ErrLLMProviderHasProxies
	}

	deployedGatewayIDs, err := deploymentService.deploymentRepo.PlacedGateways(ctx, ouID, providerUUID)
	if err != nil {
		slog.Error("LLMProviderService.Delete: failed to get deployed gateways", "ouID", ouID, "providerID", providerID, "error", err)
		return fmt.Errorf("failed to get deployed gateways: %w", err)
	}

	slog.Info("LLMProviderService.Delete: found deployed gateways", "ouID", ouID, "providerID", providerID, "gatewayCount", len(deployedGatewayIDs))

	// Undeploy from all gateways before deleting. Once any undeployment succeeds,
	// the workflow must finish with a context independent of request cancellation;
	// otherwise the provider can remain in the database after its gateway state has
	// already changed.
	successfulUndeployments := 0
	if len(deployedGatewayIDs) > 0 {
		undeploymentErrors := []string{}

		for _, gatewayID := range deployedGatewayIDs {
			slog.Info("LLMProviderService.Delete: undeploying from gateway", "ouID", ouID, "providerID", providerID, "gatewayID", gatewayID)
			if err := deploymentService.UndeployFromGateway(ctx, provider, ouID, gatewayID); err != nil {
				slog.Error("LLMProviderService.Delete: failed to undeploy from gateway", "ouID", ouID, "providerID", providerID, "gatewayID", gatewayID, "error", err)
				undeploymentErrors = append(undeploymentErrors, fmt.Sprintf("gateway %s: %v", gatewayID, err))
				continue
			}
			slog.Info("LLMProviderService.Delete: undeployed from gateway successfully", "ouID", ouID, "providerID", providerID, "gatewayID", gatewayID)
			successfulUndeployments++
		}

		slog.Info("LLMProviderService.Delete: undeployment results", "ouID", ouID, "providerID", providerID, "successfulUndeployments", successfulUndeployments, "totalGateways", len(deployedGatewayIDs), "errorCount", len(undeploymentErrors))

		// If all undeployments failed, return error. Wrapped in a sentinel so the
		// controller can report an actionable 409 instead of flattening a
		// caller-fixable condition into an opaque 500.
		if len(undeploymentErrors) > 0 && successfulUndeployments == 0 {
			slog.Error("LLMProviderService.Delete: all undeployments failed", "ouID", ouID, "providerID", providerID, "errors", undeploymentErrors)
			return fmt.Errorf("%w: %d of %d gateways: %s", gwerr.ErrLLMProviderUndeployFailed,
				len(undeploymentErrors), len(deployedGatewayIDs), strings.Join(undeploymentErrors, "; "))
		}

		// If some undeployments failed, log warning but continue with deletion
		if len(undeploymentErrors) > 0 {
			slog.Warn("LLMProviderService.Delete: some undeployments failed, continuing with deletion", "ouID", ouID, "providerID", providerID, "errors", undeploymentErrors)
		}
	}

	deleteCtx := ctx
	deleteCancel := func() {}
	if successfulUndeployments > 0 {
		deleteCtx, deleteCancel = context.WithTimeout(context.WithoutCancel(ctx), gatewayDeletionTimeout)
	}
	defer deleteCancel()

	// The delete event drops the config the undeploy above kept on the gateway, with its keys and policies. It is
	// written in the deleting transaction, built before the provider's status rows cascade away.
	slog.Info("LLMProviderService.Delete: deleting provider from database", "ouID", ouID, "providerID", providerID)
	ref := providerPlacement(provider, ouID, uuid.Nil).ArtifactRef
	err = deploymentService.tx(deleteCtx, func(tx *gorm.DB) error {
		events, err := deploymentService.core.PrepareDelete(deleteCtx, tx, ref)
		if err != nil {
			return err
		}
		if err := s.providerRepo.DeleteTx(deleteCtx, tx, provider.UUID.String(), ouID); err != nil {
			return err
		}
		return events.Publish(deleteCtx, tx)
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("LLMProviderService.Delete: provider not found", "ouID", ouID, "providerID", providerID)
			return gwerr.ErrLLMProviderNotFound
		}
		slog.Error("LLMProviderService.Delete: failed to delete provider", "ouID", ouID, "providerID", providerID, "error", err)
		return fmt.Errorf("failed to delete provider: %w", err)
	}
	deleteCommitted = true

	slog.Info("LLMProviderService.Delete: completed successfully", "ouID", ouID, "providerID", providerID)
	return nil
}

// forget deletes a provider a gateway created once the gateway no longer runs it, sending nothing: the gateway owns
// its runtime. A provider a proxy still uses stays, as with any delete.
func (s *LLMProviderService) forget(ctx context.Context, provider *gwmodels.LLMProvider, ouID string) error {
	err := s.imports.Forget(ctx, ouID, provider.UUID, nil, func(tx *gorm.DB) error {
		repo := s.providerRepo.WithTx(tx)
		hasProxies, err := repo.HasAssociatedProxies(ctx, provider.UUID)
		if err != nil {
			return fmt.Errorf("failed to check associated proxies: %w", err)
		}
		if hasProxies {
			return gwerr.ErrLLMProviderHasProxies
		}
		return repo.DeleteTx(ctx, tx, provider.UUID.String(), ouID)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return gwerr.ErrLLMProviderNotFound
	}
	return err
}

// refuseRuntimeChange refuses an update to a provider a gateway created that changes its runtime or, with sync, names
// other gateways than those it is placed on. keep reports an imported provider whose sync is to place nothing.
func (s *LLMProviderService) refuseRuntimeChange(
	ctx context.Context, ouID string, existing, updates *gwmodels.LLMProvider, sync *gatewaySync,
) (keep bool, err error) {
	// The OpenAPI definition lists the resources the gateway serves, so it counts as runtime.
	changed := updates.TemplateHandle != existing.TemplateHandle ||
		updates.OpenAPISpec != existing.OpenAPISpec ||
		!reflect.DeepEqual(updates.Configuration, existing.Configuration)
	if !changed && sync == nil {
		return false, nil
	}
	refusal := s.imports.RefuseIfImported(ctx, ouID, existing.UUID)
	if refusal == nil || changed || !errors.Is(refusal, gwerr.ErrManagedByGateway) {
		return false, refusal
	}
	placed, err := s.deploymentRepo.PlacedGateways(ctx, ouID, existing.UUID)
	if err != nil {
		return false, fmt.Errorf("failed to list the gateways the provider is placed on: %w", err)
	}
	if !sameGateways(placed, sync.gatewayIDs) {
		return false, refusal
	}
	return true, nil
}

// sameGateways reports whether requested names exactly the placed gateways. An id that is not a UUID never matches.
func sameGateways(placed, requested []string) bool {
	want := make(map[uuid.UUID]bool, len(placed))
	for _, id := range placed {
		gateway, err := uuid.Parse(id)
		if err != nil {
			return false
		}
		want[gateway] = true
	}
	got := make(map[uuid.UUID]bool, len(requested))
	for _, id := range requested {
		gateway, err := uuid.Parse(id)
		if err != nil || !want[gateway] {
			return false
		}
		got[gateway] = true
	}
	return len(got) == len(want)
}

// ErrAllGatewayDeploymentsFailed is returned by UpdateAndSync when every gateway deployment it attempted failed. The
// provider update is already saved by then: gateways it was deployed to keep serving the previous configuration.
var ErrAllGatewayDeploymentsFailed = errors.New("all gateway deployments failed")

// UpdateAndSync updates an LLM provider and syncs its gateway deployments
func (s *LLMProviderService) UpdateAndSync(ctx context.Context, providerID, ouID string, updates *gwmodels.LLMProvider, gatewayIDs []string, deploymentService *LLMProviderDeploymentService) (*UpdateAndSyncResponse, error) {
	slog.Info("LLMProviderService.UpdateAndSync: starting", "providerID", providerID, "ouID", ouID, "gatewayCount", len(gatewayIDs))
	gatewayIDs = uniqueGatewayIDs(gatewayIDs)

	// First, update the provider; an imported one is refused before anything is saved unless it keeps its placement.
	sync := &gatewaySync{gatewayIDs: gatewayIDs}
	updated, err := s.update(ctx, providerID, ouID, updates, sync)
	if err != nil {
		slog.Error("LLMProviderService.UpdateAndSync: failed to update provider", "providerID", providerID, "ouID", ouID, "error", err)
		return nil, err
	}
	// The provider's own gateway placed it, and the update keeps that placement.
	if sync.keep {
		return &UpdateAndSyncResponse{Provider: updated, Deployments: []DeploymentResult{}, Undeployments: []DeploymentResult{}}, nil
	}

	slog.Info("LLMProviderService.UpdateAndSync: provider updated successfully", "providerID", providerID, "providerUUID", updated.UUID)

	// The caller may name the provider by handle.
	providerUUID := updated.UUID
	providerID = providerUUID.String()

	// Convert gateway IDs to UUIDs and track invalid ones
	gatewayUUIDs := make([]uuid.UUID, 0, len(gatewayIDs))
	invalidGatewayResults := []DeploymentResult{}
	for _, gatewayID := range gatewayIDs {
		gatewayUUID, err := uuid.Parse(gatewayID)
		if err != nil {
			slog.Error("LLMProviderService.UpdateAndSync: invalid gateway UUID", "ouID", ouID, "gatewayID", gatewayID, "error", err)
			invalidGatewayResults = append(invalidGatewayResults, DeploymentResult{
				GatewayID: gatewayID,
				Success:   false,
				Error:     fmt.Sprintf("invalid gateway UUID: %v", err),
			})
			continue
		}
		gatewayUUIDs = append(gatewayUUIDs, gatewayUUID)
	}

	// Return error if ALL gateway IDs are invalid
	if len(gatewayIDs) > 0 && len(gatewayUUIDs) == 0 {
		slog.Error("LLMProviderService.UpdateAndSync: all gateway UUIDs are invalid", "providerID", providerID, "totalRequested", len(gatewayIDs))
		return nil, fmt.Errorf("all %d gateway IDs are invalid", len(gatewayIDs))
	}

	currentGateways, err := deploymentService.deploymentRepo.PlacedGateways(ctx, ouID, providerUUID)
	if err != nil {
		slog.Error("LLMProviderService.UpdateAndSync: failed to get deployed gateways", "providerID", providerID, "error", err)
		return nil, err
	}

	slog.Info("LLMProviderService.UpdateAndSync: current deployed gateways retrieved", "providerID", providerID, "newCount", len(gatewayUUIDs), "oldCount", len(currentGateways))

	// Determine which gateways to add and which to remove
	currentGatewayMap := make(map[string]bool)
	for _, gwID := range currentGateways {
		currentGatewayMap[gwID] = true
	}

	// Validate egress placement for every requested gateway before the deploy/undeploy loops
	// run below. placementAccumulator starts as the provider's current deployments and grows
	// with each newly-validated gateway, so two new gateways sharing an environment in the
	// same request are also caught, not just clashes against pre-existing deployments.
	//
	// This must hard-fail on the first placement error rather than skip-and-continue: the
	// deploy/undeploy loops below compute removals from newGatewayMap, so silently dropping
	// an invalid gateway from the desired set would shrink it and undeploy every
	// currently-working gateway that isn't also named in this request. Naming an invalid
	// gateway is caller error and must leave existing deployments untouched.
	placementAccumulator := append([]string{}, currentGateways...)
	for _, gatewayUUID := range gatewayUUIDs {
		gatewayID := gatewayUUID.String()
		if currentGatewayMap[gatewayID] {
			// Already deployed here: idempotent, DeployLLMProvider re-validates anyway.
			continue
		}
		gateway, err := s.gatewayRepo.GetByUUID(gatewayID)
		if err != nil {
			// Gateway-not-found is left to the deploy call below, unchanged from before this
			// task: it already performs its own GetByUUID and records a deployment failure.
			// Skip placement validation for it here; there's nothing to validate.
			slog.Warn("LLMProviderService.UpdateAndSync: could not resolve gateway for placement check, deferring to deploy step", "providerID", providerID, "gatewayID", gatewayID, "error", err)
			continue
		}
		if gateway == nil || gateway.OUID != ouID {
			// Foreign-org gateway: never inspect or echo it here; the deploy step below
			// enforces org ownership and records the per-gateway failure.
			slog.Warn("LLMProviderService.UpdateAndSync: gateway not found in organization, deferring to deploy step", "providerID", providerID, "gatewayID", gatewayID)
			continue
		}
		if err := validateEgressPlacement(s.gatewayRepo, gateway, placementAccumulator); err != nil {
			slog.Error("LLMProviderService.UpdateAndSync: gateway failed egress placement check", "providerID", providerID, "gatewayID", gatewayID, "error", err)
			return nil, fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
		}
		placementAccumulator = append(placementAccumulator, gatewayID)
	}

	newGatewayMap := make(map[string]bool)
	for _, gw := range gatewayUUIDs {
		newGatewayMap[gw.String()] = true
	}

	// Deploy to newly added gateways and track results
	deploymentResults := make([]DeploymentResult, 0)
	deploymentResults = append(deploymentResults, invalidGatewayResults...)
	successfulDeployments := 0
	attemptedDeployments := 0

	for _, gatewayUUID := range gatewayUUIDs {
		gatewayID := gatewayUUID.String()
		if !currentGatewayMap[gatewayUUID.String()] {
			attemptedDeployments++
			slog.Info("LLMProviderService.UpdateAndSync: deploying to new gateway", "providerID", providerID, "gatewayID", gatewayID)

			deployReq := &gwmodels.DeployAPIRequest{GatewayID: gatewayID}

			if _, err := deploymentService.DeployLLMProvider(providerID, deployReq, ouID); err != nil {
				slog.Error("LLMProviderService.UpdateAndSync: failed to deploy to new gateway", "providerID", providerID, "gatewayID", gatewayID, "error", err)
				deploymentResults = append(deploymentResults, DeploymentResult{
					GatewayID: gatewayID,
					Success:   false,
					Error:     err.Error(),
				})
			} else {
				slog.Info("LLMProviderService.UpdateAndSync: deployed to new gateway successfully", "providerID", providerID, "gatewayID", gatewayID)
				successfulDeployments++
				deploymentResults = append(deploymentResults, DeploymentResult{
					GatewayID: gatewayID,
					Success:   true,
					Placed:    true,
				})
			}
		} else {
			attemptedDeployments++
			slog.Info("LLMProviderService.UpdateAndSync: updating the current deployment", "providerID", providerID, "gatewayID", gatewayID)
			deployReq := &gwmodels.DeployAPIRequest{GatewayID: gatewayID}

			if _, err := deploymentService.DeployLLMProvider(providerID, deployReq, ouID); err != nil {
				slog.Error("LLMProviderService.UpdateAndSync: failed to update deployment in gateway", "providerID", providerID, "gatewayID", gatewayID, "error", err)
				deploymentResults = append(deploymentResults, DeploymentResult{
					GatewayID: gatewayID,
					Success:   false,
					Error:     err.Error(),
				})
			} else {
				slog.Info("LLMProviderService.UpdateAndSync: deployed to new gateway successfully", "providerID", providerID, "gatewayID", gatewayID)
				successfulDeployments++
				deploymentResults = append(deploymentResults, DeploymentResult{
					GatewayID: gatewayID,
					Success:   true,
				})
			}
		}
	}

	// Fail if ALL new deployments failed
	if attemptedDeployments > 0 && successfulDeployments == 0 {
		slog.Error("LLMProviderService.UpdateAndSync: all new deployments failed", "providerID", providerID, "attempted", attemptedDeployments)
		return nil, fmt.Errorf("%w: all %d new gateway deployments failed", ErrAllGatewayDeploymentsFailed, attemptedDeployments)
	}

	// Undeploy from removed gateways and track results
	undeploymentResults := make([]DeploymentResult, 0)
	attemptedUndeployments := 0
	successfulUndeployments := 0

	for _, gatewayID := range currentGateways {
		if !newGatewayMap[gatewayID] {
			attemptedUndeployments++
			slog.Info("LLMProviderService.UpdateAndSync: undeploying from removed gateway", "providerID", providerID, "gatewayID", gatewayID)

			if err := deploymentService.UndeployFromGateway(ctx, updated, ouID, gatewayID); err != nil {
				slog.Error("LLMProviderService.UpdateAndSync: failed to undeploy from removed gateway", "providerID", providerID, "gatewayID", gatewayID, "error", err)
				undeploymentResults = append(undeploymentResults, DeploymentResult{
					GatewayID: gatewayID,
					Success:   false,
					Error:     err.Error(),
				})
				continue
			}
			slog.Info("LLMProviderService.UpdateAndSync: undeployed from removed gateway successfully", "providerID", providerID, "gatewayID", gatewayID)
			successfulUndeployments++
			undeploymentResults = append(undeploymentResults, DeploymentResult{
				GatewayID: gatewayID,
				Success:   true,
			})
		}
	}

	slog.Info("LLMProviderService.UpdateAndSync: completed",
		"providerID", providerID,
		"newGatewayCount", len(gatewayUUIDs),
		"previousGatewayCount", len(currentGateways),
		"successfulDeployments", successfulDeployments,
		"attemptedDeployments", attemptedDeployments,
		"successfulUndeployments", successfulUndeployments,
		"attemptedUndeployments", attemptedUndeployments)

	return &UpdateAndSyncResponse{
		Provider:      updated,
		Deployments:   deploymentResults,
		Undeployments: undeploymentResults,
	}, nil
}

// proxyAuthSyncPageSize bounds each page of dependent proxies the sync walks.
const proxyAuthSyncPageSize = 100

// providerUpstreamAPIKeyHeader is the name the provider itself carries its api-key
// credential under, blank when it names no api-key security at all. A provider that
// enables api-key auth without naming a key is deployed with the same default
// providerProxyAPIKeySecurity resolves (see llm_deployment_service), so the upstream hop
// has to resolve it the same way: leaving it blank would forward the credential under no
// name at all, to a gateway that is checking for the default.
func providerUpstreamAPIKeyHeader(provider *gwmodels.LLMProvider) string {
	if provider == nil {
		return ""
	}
	sec := provider.Configuration.Security
	if sec == nil || sec.APIKey == nil {
		return ""
	}
	// An unnamed key on a provider that never turned api-key auth on names nothing to
	// forward, and must not be rewritten to a default the provider never asked for.
	if strings.TrimSpace(sec.APIKey.Key) == "" && !isAPIKeyAuthEnabled(sec) {
		return ""
	}
	name, _ := providerProxyAPIKeySecurity(provider)
	return name
}

// providerUpstreamAPIKeyAuth resolves the header a freshly provisioned proxy must forward
// the provider's credential under, refusing a location gwmodels.UpstreamAuth cannot express
// — it can only name a header, so such a proxy would send the key where the provider's
// gateway never looks and every call through it would fail to authenticate. Failing
// provisioning surfaces that limit instead of shipping a broken proxy.
//
// It shares one rule with the provider write path, so a location refused at save is
// refused here too, on the legacy rows that were stored before that rule existed.
func providerUpstreamAPIKeyAuth(provider *gwmodels.LLMProvider) (string, error) {
	if err := validateProxyAPIKeyLocation(provider); err != nil {
		return "", fmt.Errorf("provider %q: %w", provider.Configuration.Handle, err)
	}
	return providerUpstreamAPIKeyHeader(provider), nil
}

// ProviderAuthHeadersChanged reports whether an update actually changed a header (or
// its location) a dependent proxy would need to match, so a caller can skip triggering
// a sync for an edit that left provider security untouched — every other field update
// should not redeploy the fleet. A nil provider on either side is treated as changed,
// since there is nothing to compare against.
func ProviderAuthHeadersChanged(existing, updated *gwmodels.LLMProvider) bool {
	if existing == nil || updated == nil {
		return true
	}
	if existing.Configuration.Security.RequiresAPIKey() != updated.Configuration.Security.RequiresAPIKey() {
		return true
	}
	existingName, existingIn := providerProxyAPIKeySecurity(existing)
	updatedName, updatedIn := providerProxyAPIKeySecurity(updated)
	return existingName != updatedName || existingIn != updatedIn ||
		providerUpstreamAPIKeyHeader(existing) != providerUpstreamAPIKeyHeader(updated)
}

// SyncDependentProxyAuthHeaders rewrites the API-key header on every proxy provisioned in
// front of the given provider, so the header name an admin configures on the provider is
// the one their agents authenticate with. Two headers move together: the one agents send
// to the proxy, and the one the proxy forwards to the provider — leaving either behind
// breaks that hop.
//
// A proxy already carrying both names is skipped, so a provider edit that leaves security
// alone redeploys nothing. It is best-effort: a proxy that fails is logged and the rest
// continue, since stopping partway strands more of the fleet than finishing does. The
// returned error covers only a failure to enumerate dependents.
func (s *LLMProviderService) SyncDependentProxyAuthHeaders(
	ctx context.Context,
	provider *gwmodels.LLMProvider,
	ouID string,
	proxyService *LLMProxyService,
	proxyDeploymentService *LLMProxyDeploymentService,
) error {
	if provider == nil || proxyService == nil || proxyDeploymentService == nil {
		return httpx.ErrInvalidInput
	}

	// Serialise before reading: the re-read below only helps if no other sync for this
	// provider can interleave its writes with ours. Holding the lock across the whole
	// walk means the sync that runs last both reads and writes last, so the proxies end
	// up matching whichever edit committed last.
	defer s.lockProviderSync(provider.UUID.String())()

	// Re-read rather than trust the caller's snapshot: this runs detached in its own
	// goroutine, so a second edit can commit and start its own sync before this one runs.
	current, err := s.providerRepo.GetByUUID(provider.UUID.String(), ouID)
	if err != nil {
		return fmt.Errorf("failed to refetch provider %s before syncing dependent proxies: %w", provider.UUID.String(), err)
	}
	provider = current

	ingressName, ingressIn := providerProxyAPIKeySecurity(provider)
	ingressRequired := provider.Configuration.Security.RequiresAPIKey()
	upstreamHeader := providerUpstreamAPIKeyHeader(provider)

	providerUUID := provider.UUID.String()
	synced, failed := 0, 0

	for offset := 0; ; offset += proxyAuthSyncPageSize {
		proxies, err := s.proxyRepo.ListByProvider(ouID, providerUUID, proxyAuthSyncPageSize, offset)
		if err != nil {
			return fmt.Errorf("failed to list proxies for provider %s: %w", providerUUID, err)
		}

		for _, proxy := range proxies {
			changed, syncErr := s.syncProxyAuthHeader(
				ctx, proxy, ouID, provider, upstreamHeader, proxyService, proxyDeploymentService,
			)
			switch {
			case syncErr != nil:
				failed++
				slog.Error("LLMProviderService.SyncDependentProxyAuthHeaders: proxy sync failed",
					"providerUUID", providerUUID, "proxyHandle", proxy.Handle, "error", syncErr)
			case changed:
				synced++
			}
		}

		if len(proxies) < proxyAuthSyncPageSize {
			break
		}
	}

	slog.Info("LLMProviderService.SyncDependentProxyAuthHeaders: finished",
		"providerUUID", providerUUID, "ingressName", ingressName, "ingressIn", ingressIn,
		"ingressRequiresAPIKey", ingressRequired,
		"syncedCount", synced, "failedCount", failed)
	return nil
}

// proxyAuthHeadersStale reports which of a proxy's two hops differ from what its provider
// now implies, so an edit that leaves security alone redeploys nothing.
func proxyAuthHeadersStale(proxy *gwmodels.LLMProxy, ingress *gwmodels.SecurityConfig, upstreamHeader string) (bool, bool) {
	return proxyIngressStale(proxy, ingress),
		proxyUpstreamAuthAction(proxy, upstreamHeader) != upstreamAuthUnchanged
}

// proxyIngressStale compares the requirement first, then name and location. Requirement
// has to come first: a disabled config resolves to the same default name as an enabled
// one, so comparing names alone couldn't see auth being turned off.
func proxyIngressStale(proxy *gwmodels.LLMProxy, ingress *gwmodels.SecurityConfig) bool {
	// A gateway with no recorded deployment of the stored config has nothing queued to
	// replay, so it stays on the previous auth policy until another sync redeploys it.
	// The stored config already matches the target, hence this cannot be inferred from
	// the comparison below.
	if len(proxy.Configuration.AuthRolloutPendingGateways) > 0 {
		return true
	}
	current := proxy.Configuration.Security
	if current.RequiresAPIKey() != ingress.RequiresAPIKey() {
		return true
	}
	if !ingress.RequiresAPIKey() {
		return false
	}
	currentName, currentIn := current.APIKeyNameAndLocation(gwmodels.DefaultLLMProxyAPIKeyHeader)
	targetName, targetIn := ingress.APIKeyNameAndLocation(gwmodels.DefaultLLMProxyAPIKeyHeader)
	return currentName != targetName || currentIn != targetIn
}

// upstreamAuthAction is what the proxy's upstream hop needs to match its provider.
type upstreamAuthAction int

const (
	// upstreamAuthUnchanged: the hop already matches.
	upstreamAuthUnchanged upstreamAuthAction = iota
	// upstreamAuthRename: a credential is present but forwarded under the wrong name.
	upstreamAuthRename
	// upstreamAuthProvision: the provider requires a credential the proxy does not
	// carry at all, so one has to be minted before the hop can authenticate.
	upstreamAuthProvision
	// upstreamAuthClear: the provider no longer requires a credential, so the proxy
	// must stop forwarding one.
	upstreamAuthClear
)

// proxyUpstreamAuthAction decides what the upstream hop needs. Renaming alone isn't
// enough: a proxy provisioned while its provider was unsecured has no UpstreamAuth at
// all, so enabling auth later left it calling the provider anonymously.
func proxyUpstreamAuthAction(proxy *gwmodels.LLMProxy, upstreamHeader string) upstreamAuthAction {
	upstream := proxy.Configuration.UpstreamAuth
	hasCredential := upstream != nil && (upstream.SecretRef != nil || upstream.Value != nil)

	if upstreamHeader == "" {
		if upstream != nil && upstream.Header != nil && strings.TrimSpace(*upstream.Header) != "" {
			return upstreamAuthClear
		}
		return upstreamAuthUnchanged
	}
	if !hasCredential {
		return upstreamAuthProvision
	}
	if upstream.Header == nil || *upstream.Header != upstreamHeader {
		return upstreamAuthRename
	}
	return upstreamAuthUnchanged
}

// nextProxyUpstreamAuth builds the upstream auth block. A rename reuses the stored
// credential; a provision mints a fresh one. Clearing is the caller's business. Nothing
// is written here, so a failure leaves the proxy as it was.
func (s *LLMProviderService) nextProxyUpstreamAuth(
	ctx context.Context,
	proxy *gwmodels.LLMProxy,
	ouID string,
	provider *gwmodels.LLMProvider,
	upstreamHeader string,
	action upstreamAuthAction,
) (*gwmodels.UpstreamAuth, error) {
	switch action {
	case upstreamAuthRename:
		renamed := *proxy.Configuration.UpstreamAuth
		renamed.Header = gwutil.StrAsStrPointer(upstreamHeader)
		return &renamed, nil

	case upstreamAuthProvision:
		if s.apiKeyService == nil {
			return nil, fmt.Errorf(
				"proxy %s needs an upstream credential for provider %s but no api key service is configured",
				proxy.Handle, provider.Configuration.Handle,
			)
		}
		keyName := proxy.Configuration.Name
		apiKey, err := s.apiKeyService.CreateAPIKey(ctx, ouID, provider.UUID.String(), &gwmodels.CreateAPIKeyRequest{
			Name:        keyName,
			DisplayName: keyName,
			Purpose:     gwmodels.APIKeyPurposeConsoleManaged,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to mint upstream api key for proxy %s: %w", proxy.Handle, err)
		}
		// The proxy's repository stores the key when the proxy is saved.
		return &gwmodels.UpstreamAuth{
			Type:   gwutil.StrAsStrPointer(gwmodels.AuthTypeAPIKey),
			Header: gwutil.StrAsStrPointer(upstreamHeader),
			Value:  &apiKey.APIKey,
		}, nil
	}
	return nil, fmt.Errorf(
		"proxy %s: upstream auth action %d does not build a credential", proxy.Handle, action,
	)
}

// syncProxyAuthHeader brings one proxy's ingress and upstream auth in line with its
// provider's and redeploys it, reporting whether anything actually changed. The ingress
// target is rebuilt per proxy so each carries its own block rather than sharing one.
func (s *LLMProviderService) syncProxyAuthHeader(
	ctx context.Context,
	proxy *gwmodels.LLMProxy,
	ouID string,
	provider *gwmodels.LLMProvider,
	upstreamHeader string,
	proxyService *LLMProxyService,
	proxyDeploymentService *LLMProxyDeploymentService,
) (bool, error) {
	ingress := newProxyIngressSecurity(provider)
	ingressStale := proxyIngressStale(proxy, ingress)
	upstreamAction := proxyUpstreamAuthAction(proxy, upstreamHeader)
	if !ingressStale && upstreamAction == upstreamAuthUnchanged {
		return false, nil
	}
	// An imported proxy runs its gateway's own auth settings, so the sync leaves it alone.
	if imported, err := s.imports.Imported(ctx, ouID, proxy.UUID); err != nil || imported {
		return false, err
	}

	// Store moves first, since a redeploy regenerates gateway config from it. The prior
	// ingress block is kept only to undo the in-memory change if building the upstream
	// credential fails. The whole security block is swapped, not its fields — a proxy
	// changing requirement may have no api-key block.
	var priorSecurity *gwmodels.SecurityConfig
	if ingressStale {
		priorSecurity = proxy.Configuration.Security
		proxy.Configuration.Security = ingress
	}
	// A key minted below has no owner until the proxy row referencing it is stored, so a
	// failed save has to hand it back. Once saved it stays: gateways render with it.
	mintedKeyName := ""
	revokeMintedKey := func() {
		if mintedKeyName == "" || s.apiKeyService == nil {
			return
		}
		if err := s.apiKeyService.RevokeAPIKey(ctx, ouID, provider.UUID.String(), mintedKeyName); err != nil {
			slog.Error("syncProxyAuthHeader: failed to revoke orphaned upstream key",
				"proxyHandle", proxy.Handle, "keyName", mintedKeyName, "error", err)
		}
	}

	if upstreamAction != upstreamAuthUnchanged {
		if upstreamAction == upstreamAuthClear {
			// The provider asks for no credential, so the proxy must stop sending one.
			// The key itself is left minted: revoking it belongs with the proxy's own
			// lifecycle, and a revoke failure here would strand the proxy mid-sync.
			proxy.Configuration.UpstreamAuth = nil
		} else {
			next, err := s.nextProxyUpstreamAuth(ctx, proxy, ouID, provider, upstreamHeader, upstreamAction)
			if err != nil {
				// Nothing has been written yet, so the proxy is untouched. Put the
				// ingress block back in memory so a caller reusing this struct isn't
				// left with a half-applied config.
				if ingressStale {
					proxy.Configuration.Security = priorSecurity
				}
				return false, err
			}
			if upstreamAction == upstreamAuthProvision {
				mintedKeyName = proxy.Configuration.Name
			}
			proxy.Configuration.UpstreamAuth = next
		}
	}

	// Pending gateways were the old per-gateway rollout's bookkeeping; the render queue holds that now.
	if len(proxy.Configuration.AuthRolloutPendingGateways) > 0 {
		proxy.Configuration.AuthRolloutPendingGateways = []string{}
	}
	if _, err := proxyService.Update(proxy.Handle, ouID, proxy); err != nil {
		revokeMintedKey()
		return false, fmt.Errorf("failed to update proxy %s: %w", proxy.Handle, err)
	}

	// The stored headers are the source of truth once saved: every gateway the proxy is placed on re-renders from
	// them, and a gateway that fails keeps its previous config and is retried by the worker, so nothing is rolled
	// back. Only a failure to queue leaves no redeploy owed.
	if err := proxyDeploymentService.RedeployEverywhere(ctx, proxy, ouID, "the provider's API key settings changed"); err != nil {
		if errors.Is(err, reconcile.ErrQueueFailed) {
			return false, fmt.Errorf("proxy %s saved but its redeploy was not queued: %w", proxy.Handle, err)
		}
		return false, fmt.Errorf("proxy %s saved but gateway update failed (the failure is recorded on each affected gateway): %w", proxy.Handle, err)
	}
	return true, nil
}

// uniqueGatewayIDs canonicalizes valid UUIDs and drops repeats, so each gateway is placed at most once.
func uniqueGatewayIDs(ids []string) []string {
	if ids == nil {
		return nil
	}
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if u, err := uuid.Parse(id); err == nil {
			id = u.String()
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// CreateAndDeploy creates an LLM provider and deploys it to the specified gateways
func (s *LLMProviderService) CreateAndDeploy(ctx context.Context, ouID, createdBy string, provider *gwmodels.LLMProvider, gatewayIDs []string, deploymentService *LLMProviderDeploymentService) (*CreateAndDeployResponse, error) {
	slog.Info("LLMProviderService.CreateAndDeploy: starting", "ouID", ouID, "createdBy", createdBy, "gatewayCount", len(gatewayIDs))
	gatewayIDs = uniqueGatewayIDs(gatewayIDs)

	// Validate gateway UUIDs
	deploymentResults := make([]DeploymentResult, 0, len(gatewayIDs))
	validGatewayIDs := make([]string, 0, len(gatewayIDs))

	for _, gatewayID := range gatewayIDs {
		_, err := uuid.Parse(gatewayID)
		if err != nil {
			slog.Error("LLMProviderService.CreateAndDeploy: invalid gateway UUID", "ouID", ouID, "gatewayID", gatewayID, "error", err)
			deploymentResults = append(deploymentResults, DeploymentResult{
				GatewayID: gatewayID,
				Success:   false,
				Error:     fmt.Sprintf("invalid gateway UUID: %v", err),
			})
			continue
		}

		gateway, err := s.gatewayRepo.GetByUUID(gatewayID)
		if err != nil {
			slog.Error("LLMProviderService.CreateAndDeploy: no gateway found for provided gateway", "ouID", ouID, "gatewayID", gatewayID, "error", err)
			deploymentResults = append(deploymentResults, DeploymentResult{
				GatewayID: gatewayID,
				Success:   false,
				Error:     fmt.Sprintf("Gateway not found: %v", err),
			})
			continue
		}
		if gateway == nil || gateway.OUID != ouID {
			// Foreign-org gateway: treat as not found without inspecting or echoing it.
			slog.Error("LLMProviderService.CreateAndDeploy: gateway not found in organization", "ouID", ouID, "gatewayID", gatewayID)
			deploymentResults = append(deploymentResults, DeploymentResult{
				GatewayID: gatewayID,
				Success:   false,
				Error:     "Gateway not found",
			})
			continue
		}

		// existingDeployments is validGatewayIDs-so-far: the provider doesn't exist yet, so the
		// only clash to catch here is two gateways in this same request sharing an environment.
		//
		// Unlike malformed UUIDs / gateway-not-found above, a placement failure is a hard
		// error, not a per-gateway skip: naming an invalid gateway is caller error, and
		// nothing has been written yet (no provider, no deployment), so there is no partial
		// state to leave behind by failing the whole request now.
		if err := validateEgressPlacement(s.gatewayRepo, gateway, validGatewayIDs); err != nil {
			slog.Error("LLMProviderService.CreateAndDeploy: gateway failed egress placement check", "ouID", ouID, "gatewayID", gatewayID, "error", err)
			return nil, fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
		}

		validGatewayIDs = append(validGatewayIDs, gatewayID)
	}

	// Return error if ALL gateway IDs are invalid
	if len(gatewayIDs) > 0 && len(validGatewayIDs) == 0 {
		slog.Error("LLMProviderService.CreateAndDeploy: all gateway UUIDs are invalid", "ouID", ouID, "totalRequested", len(gatewayIDs))
		return nil, fmt.Errorf("all %d gateway IDs are invalid", len(gatewayIDs))
	}

	if err := s.prepareProvider(ouID, createdBy, provider); err != nil {
		slog.Error("LLMProviderService.CreateAndDeploy: failed to create provider", "ouID", ouID, "error", err)
		return nil, err
	}

	// The provider and its deployments commit together: if no gateway takes it, nothing is left behind. Gateways
	// are deployed in id order, the order their event locks must be taken in.
	slices.Sort(validGatewayIDs)
	successfulDeployments := 0
	created, err := s.insertProvider(ouID, provider, func(tx *gorm.DB) error {
		for _, gatewayID := range validGatewayIDs {
			placement := providerPlacement(provider, ouID, uuid.MustParse(gatewayID))
			err := tx.Transaction(func(tx *gorm.DB) error {
				_, err := deploymentService.core.Deploy(ctx, tx, placement)
				return err
			})
			if err != nil {
				slog.Error("LLMProviderService.CreateAndDeploy: failed to deploy to gateway", "ouID", ouID, "providerUUID", provider.UUID, "gatewayID", gatewayID, "error", err)
				deploymentResults = append(deploymentResults, DeploymentResult{GatewayID: gatewayID, Success: false, Error: err.Error()})
				continue
			}
			successfulDeployments++
			deploymentResults = append(deploymentResults, DeploymentResult{GatewayID: gatewayID, Success: true, Placed: true})
		}
		if len(validGatewayIDs) > 0 && successfulDeployments == 0 {
			return &providerDeployFailure{message: fmt.Sprintf("all %d gateway deployments failed: %s",
				len(validGatewayIDs), summarizeDeploymentFailures(deploymentResults))}
		}
		return nil
	})
	if err != nil {
		slog.Error("LLMProviderService.CreateAndDeploy: failed to create provider", "ouID", ouID, "error", err)
		return nil, err
	}

	slog.Info("LLMProviderService.CreateAndDeploy: completed", "ouID", ouID, "providerUUID", created.UUID, "successfulDeployments", successfulDeployments, "totalAttempted", len(validGatewayIDs))

	return &CreateAndDeployResponse{
		Provider:    created,
		Deployments: deploymentResults,
	}, nil
}

// GetProviderGatewayMapping is the gateways the provider is placed on, whatever their status: a client that edits
// the list and sends it back to UpdateAndSync must not drop a gateway whose deploy is still DEPLOYING.
func (s *LLMProviderService) GetProviderGatewayMapping(ctx context.Context, providerId uuid.UUID, ouID string, deploymentService *LLMProviderDeploymentService) ([]string, error) {
	gws, err := deploymentService.deploymentRepo.PlacedGateways(ctx, ouID, providerId)
	if err != nil {
		slog.Error("error while fetching deployed gateways for provider", "providerID", providerId.String(), "error", err)
		return nil, err
	}
	return gws, nil
}

// UpdateCatalogStatus updates the catalog visibility status of an LLM provider
func (s *LLMProviderService) UpdateCatalogStatus(providerID, ouID string, inCatalog bool) (*gwmodels.LLMProvider, error) {
	slog.Info("LLMProviderService.UpdateCatalogStatus: starting", "providerID", providerID, "ouID", ouID, "inCatalog", inCatalog)

	// Validate UUIDs
	_, err := uuid.Parse(providerID)
	if err != nil {
		slog.Error("LLMProviderService.UpdateCatalogStatus: invalid provider UUID", "providerID", providerID, "error", err)
		return nil, httpx.ErrInvalidInput
	}

	// Start transaction
	tx := s.db.Begin()
	if tx.Error != nil {
		slog.Error("LLMProviderService.UpdateCatalogStatus: failed to begin transaction", "error", tx.Error)
		return nil, tx.Error
	}

	// Ensure transaction is rolled back on panic or error
	committed := false
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
			slog.Error("LLMProviderService.UpdateCatalogStatus: panic recovered, rolling back", "panic", r)
			panic(r) // Re-panic after rollback
		}
		if !committed {
			tx.Rollback()
		}
	}()

	// Verify provider exists and belongs to org (within transaction)
	// Note: We use the non-transactional repo here since GetByUUID doesn't support tx parameter
	// This is acceptable as the critical update happens within the transaction
	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Error("LLMProviderService.UpdateCatalogStatus: provider not found", "providerID", providerID, "ouID", ouID)
			return nil, gwerr.ErrLLMProviderNotFound
		}
		slog.Error("LLMProviderService.UpdateCatalogStatus: failed to get provider", "providerID", providerID, "error", err)
		return nil, err
	}
	if provider == nil {
		slog.Warn("LLMProviderService.UpdateCatalogStatus: provider not found", "providerID", providerID, "ouID", ouID)
		return nil, gwerr.ErrLLMProviderNotFound
	}

	// Update artifact catalog status within transaction
	err = s.artifactRepo.UpdateCatalogStatus(tx, providerID, ouID, inCatalog)
	if err != nil {
		slog.Error("LLMProviderService.UpdateCatalogStatus: failed to update artifact catalog status", "providerID", providerID, "error", err)
		return nil, err
	}

	// Commit transaction
	if err := tx.Commit().Error; err != nil {
		slog.Error("LLMProviderService.UpdateCatalogStatus: failed to commit transaction", "error", err)
		return nil, err
	}
	committed = true

	// Update InCatalog field to reflect the committed change
	provider.InCatalog = inCatalog
	if provider.Artifact != nil {
		provider.Artifact.InCatalog = inCatalog
	}

	slog.Info("LLMProviderService.UpdateCatalogStatus: completed successfully", "providerID", providerID, "inCatalog", inCatalog)
	return provider, nil
}

// LLMProviderConsumer describes a single agent that uses a proxy under this provider.
type LLMProviderConsumer struct {
	ProxyID      string
	ProxyName    string
	ProjectName  string
	ConsumerType string // always "agent"
	ConsumerName string
}

// ListConsumers returns all agents consuming any proxy under the given provider.
func (s *LLMProviderService) ListConsumers(ctx context.Context, providerID, ouID string) ([]LLMProviderConsumer, error) {
	if providerID == "" || ouID == "" {
		return nil, httpx.ErrInvalidInput
	}

	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProviderNotFound
		}
		return nil, fmt.Errorf("resolveProvider: %w", err)
	}

	// Fetch all proxies for this provider (no pagination — consumers is a small set)
	proxies, err := s.proxyRepo.ListByProvider(ouID, provider.UUID.String(), 1000, 0)
	if err != nil {
		return nil, fmt.Errorf("ListByProvider: %w", err)
	}
	if len(proxies) == 0 {
		return nil, nil
	}

	proxyUUIDs := make([]uuid.UUID, len(proxies))
	for i, p := range proxies {
		proxyUUIDs[i] = p.UUID
	}

	agentConsumers, err := s.agentMappingRepo.ListAgentConsumersByProxyUUIDs(ctx, proxyUUIDs)
	if err != nil {
		return nil, fmt.Errorf("ListAgentConsumersByProxyUUIDs: %w", err)
	}

	consumers := make([]LLMProviderConsumer, 0, len(agentConsumers))
	for _, ac := range agentConsumers {
		consumers = append(consumers, LLMProviderConsumer{
			ProxyID:      ac.ProxyHandle,
			ProxyName:    ac.ProxyName,
			ProjectName:  ac.ProjectName,
			ConsumerType: "agent",
			ConsumerName: ac.AgentID,
		})
	}
	return consumers, nil
}
