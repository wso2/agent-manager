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

package gwsvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/logsafe"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"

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

// WithImportGuard makes the service refuse runtime changes to a provider that a gateway created.
func (s *LLMProviderService) WithImportGuard(g *ImportGuard) *LLMProviderService {
	s.guard = g
	return s
}

// RequireEditable refuses an imported provider. It runs before any transaction opens, as the guard may clean up in
// its own. An unknown provider is left for the caller's own lookup to report.
func (s *LLMProviderService) RequireEditable(ctx context.Context, providerID, ouID string) error {
	if s.guard == nil {
		return nil
	}
	provider, err := lookupLLMProvider(ctx, s.providerRepo, providerID, ouID)
	if errors.Is(err, gwerr.ErrLLMProviderNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.guard.RequireEditable(ctx, ouID, provider.UUID)
}

// RequireEditableLoaded is RequireEditable for a provider the caller already loaded. Call it before reading the
// provider's placements, as a detach the guard learns of drops the import's placement.
func (s *LLMProviderService) RequireEditableLoaded(ctx context.Context, ouID string, provider *gwmodels.LLMProvider) error {
	if s.guard == nil || provider == nil {
		return nil
	}
	return s.guard.RequireEditable(ctx, ouID, provider.UUID)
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
	proxyRepo        gwrepo.LLMProxyRepository
	artifactRepo     gwrepo.ArtifactRepository
	gatewayRepo      gwrepo.GatewayRepository
	deploymentRepo   gwrepo.DeploymentRepository
	agentMappingRepo gwrepo.EnvAgentModelMappingRepository
	apiKeyService    *LLMProviderAPIKeyService
	guard            *ImportGuard
	// policyHub supplies the public policy catalog merged into the guardrail listing; nil disables it.
	policyHub PolicyHubClient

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
	proxyRepo gwrepo.LLMProxyRepository,
	artifactRepo gwrepo.ArtifactRepository,
	gatewayRepo gwrepo.GatewayRepository,
	deploymentRepo gwrepo.DeploymentRepository,
	agentMappingRepo gwrepo.EnvAgentModelMappingRepository,
	apiKeyService *LLMProviderAPIKeyService,
	policyHub PolicyHubClient,
) *LLMProviderService {
	return &LLMProviderService{
		db:               db,
		providerRepo:     providerRepo,
		proxyRepo:        proxyRepo,
		artifactRepo:     artifactRepo,
		gatewayRepo:      gatewayRepo,
		deploymentRepo:   deploymentRepo,
		agentMappingRepo: agentMappingRepo,
		apiKeyService:    apiKeyService,
		policyHub:        policyHub,
	}
}

// resolveProvider looks up a provider by UUID or handle.
func (s *LLMProviderService) resolveProvider(ctx context.Context, identifier, ouID string) (*gwmodels.LLMProvider, error) {
	if _, err := uuid.Parse(identifier); err == nil {
		return s.providerRepo.GetByUUID(ctx, identifier, ouID)
	}
	return s.providerRepo.GetByHandle(ctx, identifier, ouID)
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

// List lists all LLM providers for an organization
func (s *LLMProviderService) List(ctx context.Context, ouID string, limit, offset int) ([]*gwmodels.LLMProvider, int, error) {
	slog.Info("LLMProviderService.List: starting", "ouID", ouID, "limit", limit, "offset", offset)

	providers, totalCount, err := s.providerRepo.List(ctx, ouID, limit, offset)
	if err != nil {
		slog.Error("LLMProviderService.List: failed to list providers", "ouID", ouID, "error", err)
		return nil, 0, fmt.Errorf("failed to list providers: %w", err)
	}

	slog.Info("LLMProviderService.List: completed successfully", "ouID", ouID, "count", len(providers), "total", totalCount)
	return providers, totalCount, nil
}

// ListAvailableLLMPolicies returns the guardrail policy catalog: policies installed on the gateways the provider is
// checked against, merged with the public policy hub, leaving out the gateway policies that are not guardrails. When
// providerID is set and the provider is placed on gateways, those gateways are used (deployed scope), even when they
// report no guardrails: a guardrail only another gateway has would be saved and then fail to deploy. A provider placed
// on none, or no provider, gets the org's active managed gateways (org_managed scope), since it can be deployed to any.
func (s *LLMProviderService) ListAvailableLLMPolicies(ctx context.Context, ouID, providerID string) (*gwmodels.PolicyCatalogResponse, error) {
	var artifactUUIDs []uuid.UUID
	if providerID != "" {
		provider, err := s.policyProvider(ctx, providerID, ouID)
		if err != nil {
			return nil, err
		}
		artifactUUIDs = []uuid.UUID{provider.UUID}
	}
	return buildCatalogResponse(ctx, gwmodels.PolicyCatalogKindLLM, s.gatewayRepo, s.deploymentRepo, s.policyHub, ouID, artifactUUIDs)
}

// ListAvailableModelPolicies is the policy catalog of Models: the guardrails and Model rate limits on the
// organization's active managed gateways, merged with the policy hub.
func (s *LLMProviderService) ListAvailableModelPolicies(ctx context.Context, ouID string) (*gwmodels.PolicyCatalogResponse, error) {
	return buildCatalogResponse(ctx, gwmodels.PolicyCatalogKindModel, s.gatewayRepo, s.deploymentRepo, s.policyHub, ouID, nil)
}

// ListAvailableRoutingPolicies is the routing policy catalog of Models: the policies filed under Routing on the
// organization's active managed gateways, merged with the policy hub.
func (s *LLMProviderService) ListAvailableRoutingPolicies(ctx context.Context, ouID string) (*gwmodels.PolicyCatalogResponse, error) {
	return buildCatalogResponse(ctx, gwmodels.PolicyCatalogKindRouting, s.gatewayRepo, s.deploymentRepo, s.policyHub, ouID, nil)
}

// policyProvider resolves the provider a policy catalog is scoped to.
func (s *LLMProviderService) policyProvider(ctx context.Context, providerID, ouID string) (*gwmodels.LLMProvider, error) {
	provider, err := s.resolveProvider(ctx, providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProviderNotFound
		}
		return nil, fmt.Errorf("failed to resolve provider: %w", err)
	}
	if provider == nil {
		return nil, gwerr.ErrLLMProviderNotFound
	}
	return provider, nil
}

// Get retrieves an LLM provider by ID
func (s *LLMProviderService) Get(ctx context.Context, providerID, ouID string) (*gwmodels.LLMProvider, error) {
	slog.Info("LLMProviderService.Get: starting", "ouID", logsafe.SanitizeForLog(ouID), "providerID", logsafe.SanitizeForLog(providerID))

	if providerID == "" {
		slog.Error("LLMProviderService.Get: providerID is empty", "ouID", logsafe.SanitizeForLog(ouID))
		return nil, httpx.ErrInvalidInput
	}

	provider, err := s.resolveProvider(ctx, providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("LLMProviderService.Get: provider not found", "ouID", logsafe.SanitizeForLog(ouID), "providerID", logsafe.SanitizeForLog(providerID))
			return nil, gwerr.ErrLLMProviderNotFound
		}
		slog.Error("LLMProviderService.Get: failed to get provider", "ouID", logsafe.SanitizeForLog(ouID), "providerID", logsafe.SanitizeForLog(providerID), "error", err)
		return nil, fmt.Errorf("failed to get provider: %w", err)
	}
	if provider == nil {
		slog.Warn("LLMProviderService.Get: provider not found", "ouID", logsafe.SanitizeForLog(ouID), "providerID", logsafe.SanitizeForLog(providerID))
		return nil, gwerr.ErrLLMProviderNotFound
	}

	slog.Info("LLMProviderService.Get: completed successfully", "ouID", logsafe.SanitizeForLog(ouID), "providerID", logsafe.SanitizeForLog(providerID), "providerUUID", provider.UUID)
	return provider, nil
}

// ListModelsOnlyProviderHandles lists the handles of the organization's Models-only LLM providers, in handle
// order. Every other provider has its own route.
func (s *LLMProviderService) ListModelsOnlyProviderHandles(ctx context.Context, ouID string) ([]string, error) {
	return gwrepo.ModelsOnlyProviderHandles(ctx, s.db, ouID)
}

// SaveGatewayConfig saves the gateway config of updates (the core's provider, named by id or handle, with the
// gateway settings to keep) without touching its placement. Turning API key security off revokes the provider's
// user-managed keys.
func (s *LLMProviderService) SaveGatewayConfig(ctx context.Context, providerID, ouID string, updates *gwmodels.LLMProvider) (*gwmodels.LLMProvider, error) {
	if providerID == "" || updates == nil {
		return nil, httpx.ErrInvalidInput
	}
	if err := updates.Configuration.Resilience.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
	}

	// Snapshot whether API key auth was enabled before this update, so we can revoke
	// user-managed keys below if the user is turning it off. The read must succeed: a
	// swallowed error here would leave the snapshot at false and silently skip revocation,
	// so surface it to the caller instead of proceeding with a stale snapshot.
	existing, err := s.resolveProvider(ctx, providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProviderNotFound
		}
		return nil, fmt.Errorf("failed to read provider before update: %w", err)
	}
	if err := validateProviderExposure(updates.Configuration); err != nil {
		return nil, err
	}
	if err := s.checkExposureChange(ctx, existing, updates.Configuration); err != nil {
		return nil, err
	}
	apiKeyAuthWasEnabled := existing.HasGatewayConfig() && isAPIKeyAuthEnabled(existing.Configuration.Security)
	providerID = existing.UUID.String()

	// Only vet the location when the update touches security — a legacy row stored with
	// an unsupported one would otherwise be uneditable.
	if !existing.HasGatewayConfig() || ProviderAuthHeadersChanged(existing, updates) {
		if err := validateProxyAPIKeyLocation(updates); err != nil {
			return nil, err
		}
	}

	// The core's parts of the provider are read, never written.
	saved := *existing
	if !existing.HasGatewayConfig() {
		saved.CreatedBy = updates.CreatedBy
	}
	saved.Configuration.Context = updates.Configuration.Context
	if saved.Configuration.Context == nil {
		defaultContext := "/"
		saved.Configuration.Context = &defaultContext
	}
	saved.Configuration.VHost = updates.Configuration.VHost
	saved.Configuration.Resilience = updates.Configuration.Resilience
	saved.Configuration.AccessControl = updates.Configuration.AccessControl
	saved.Configuration.RateLimiting = updates.Configuration.RateLimiting
	saved.Configuration.Policies = updates.Configuration.Policies
	saved.Configuration.Security = updates.Configuration.Security
	saved.Configuration.Exposure = updates.Configuration.Exposure
	applyDefaultProxyAPIKeyHeader(&saved)
	saved.ExpectedGatewayConfigUpdatedAt = expectedProviderRevision(ctx)

	if err := s.providerRepo.SaveGatewayConfig(ctx, &saved); err != nil {
		if dberr.IsDuplicateKey(err) {
			return nil, gwerr.ErrLLMProviderExists
		}
		if errors.Is(err, gwmodels.ErrGatewayConfigChanged) {
			return nil, ErrProviderConfigChanged
		}
		return nil, fmt.Errorf("failed to save the provider's gateway config: %w", err)
	}

	updated, err := s.resolveProvider(ctx, providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProviderNotFound
		}
		return nil, fmt.Errorf("failed to read the saved provider: %w", err)
	}

	// If API key authentication was just turned off, revoke all user-managed API keys for
	// this provider. Best-effort: log and continue so a revoke failure doesn't fail the update.
	if apiKeyAuthWasEnabled && !isAPIKeyAuthEnabled(updated.Configuration.Security) && s.apiKeyService != nil {
		if err := s.apiKeyService.RevokeAllUserManagedKeys(ctx, ouID, providerID); err != nil {
			slog.Warn("LLMProviderService.SaveGatewayConfig: failed to revoke user-managed API keys after disabling API key security",
				"ouID", logsafe.SanitizeForLog(ouID), "providerID", logsafe.SanitizeForLog(providerID), "error", err)
		}
	}
	return updated, nil
}

// refuseModelGatewayRemovals refuses a placement that drops a gateway where a Model targeting the provider is
// deployed. It reads the placement itself, so it runs before the update saves anything.
func (s *LLMProviderService) refuseModelGatewayRemovals(
	ctx context.Context, providerID, ouID string, gatewayIDs []string, deploymentService *LLMProviderDeploymentService,
) error {
	existing, err := s.resolveProvider(ctx, providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwerr.ErrLLMProviderNotFound
		}
		return fmt.Errorf("failed to read provider before update: %w", err)
	}
	current, err := deploymentService.deploymentRepo.PlacedGateways(ctx, ouID, existing.UUID)
	if err != nil {
		return err
	}
	kept := make(map[string]bool, len(gatewayIDs))
	for _, id := range gatewayIDs {
		if u, err := uuid.Parse(id); err == nil {
			kept[u.String()] = true
		}
	}
	for _, gatewayID := range current {
		if kept[gatewayID] {
			continue
		}
		if err := deploymentService.modelsOnGateway(ctx, ouID, existing.UUID, gatewayID); err != nil {
			return err
		}
	}
	return nil
}

// ErrAllGatewayDeploymentsFailed is returned by UpdateAndSync when every gateway deployment it attempted failed. The
// provider update is already saved by then: gateways it was deployed to keep serving the previous configuration.
var ErrAllGatewayDeploymentsFailed = errors.New("all gateway deployments failed")

// UpdateAndSync updates an LLM provider and syncs its gateway deployments
func (s *LLMProviderService) UpdateAndSync(ctx context.Context, providerID, ouID string, updates *gwmodels.LLMProvider, gatewayIDs []string, deploymentService *LLMProviderDeploymentService) (*UpdateAndSyncResponse, error) {
	slog.Info("LLMProviderService.UpdateAndSync: starting", "providerID", logsafe.SanitizeForLog(providerID), "ouID", logsafe.SanitizeForLog(ouID), "gatewayCount", len(gatewayIDs))
	if err := s.RequireEditable(ctx, providerID, ouID); err != nil {
		return nil, err
	}
	gatewayIDs = uniqueGatewayIDs(gatewayIDs)

	// A caller that authorized the change against a placement it read refuses before saving if it no longer holds.
	if updates != nil && updates.UUID != uuid.Nil {
		if err := requireExpectedPlacement(ctx, deploymentService, ouID, updates.UUID); err != nil {
			return nil, err
		}
	}
	// A gateway being dropped must not still run a Model that targets this provider, whatever the provider's
	// exposure: a Models-only provider stays where its Models are. Refused before anything is saved or revoked.
	if updates != nil && deploymentService != nil {
		if err := s.refuseModelGatewayRemovals(ctx, providerID, ouID, gatewayIDs, deploymentService); err != nil {
			return nil, err
		}
	}

	// First, save the gateway config
	updated, err := s.SaveGatewayConfig(ctx, providerID, ouID, updates)
	if err != nil {
		slog.Error("LLMProviderService.UpdateAndSync: failed to update provider", "providerID", logsafe.SanitizeForLog(providerID), "ouID", logsafe.SanitizeForLog(ouID), "error", err)
		return nil, err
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
			slog.Error("LLMProviderService.UpdateAndSync: invalid gateway UUID", "ouID", logsafe.SanitizeForLog(ouID), "gatewayID", logsafe.SanitizeForLog(gatewayID), "error", err)
			invalidGatewayResults = append(invalidGatewayResults, DeploymentResult{
				GatewayID: gatewayID,
				Success:   false,
				Error:     fmt.Sprintf("invalid gateway UUID: %v", err),
				Placed:    false,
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
	// The gateways undeployed below are those placed now, not those the caller authorized against: refuse when they
	// differ, so no gateway is taken off that the caller's check did not see.
	if err := checkExpectedPlacement(ctx, currentGateways); err != nil {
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

			if _, err := deploymentService.DeployLLMProvider(ctx, providerID, deployReq, ouID); err != nil {
				logger.GetLogger(ctx).Error("LLMProviderService.UpdateAndSync: failed to deploy to new gateway", "ouID", ouID, "providerID", providerID, "gatewayID", gatewayID, "error", err)
				deploymentResults = append(deploymentResults, DeploymentResult{
					GatewayID: gatewayID,
					Success:   false,
					Error:     placementDeployFailed,
					Placed:    false,
				})
			} else {
				slog.Info("LLMProviderService.UpdateAndSync: deployed to new gateway successfully", "providerID", providerID, "gatewayID", gatewayID)
				successfulDeployments++
				deploymentResults = append(deploymentResults, DeploymentResult{
					GatewayID: gatewayID,
					Success:   true,
					Placed:    true,
					Error:     "",
				})
			}
		} else {
			attemptedDeployments++
			slog.Info("LLMProviderService.UpdateAndSync: updating the current deployment", "providerID", providerID, "gatewayID", gatewayID)
			deployReq := &gwmodels.DeployAPIRequest{GatewayID: gatewayID}

			if _, err := deploymentService.DeployLLMProvider(ctx, providerID, deployReq, ouID); errors.Is(err, ErrPlacementChanged) {
				// Taken off the gateway since the caller's check: the rest of the request was built on that placement.
				return nil, err
			} else if err != nil {
				logger.GetLogger(ctx).Error("LLMProviderService.UpdateAndSync: failed to update deployment in gateway", "ouID", ouID, "providerID", providerID, "gatewayID", gatewayID, "error", err)
				deploymentResults = append(deploymentResults, DeploymentResult{
					GatewayID: gatewayID,
					Success:   false,
					Error:     placementDeployFailed,
					Placed:    false,
				})
			} else {
				slog.Info("LLMProviderService.UpdateAndSync: deployed to new gateway successfully", "providerID", providerID, "gatewayID", gatewayID)
				successfulDeployments++
				deploymentResults = append(deploymentResults, DeploymentResult{
					GatewayID: gatewayID,
					Success:   true,
					Error:     "",
					Placed:    false,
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
				logger.GetLogger(ctx).Error("LLMProviderService.UpdateAndSync: failed to undeploy from removed gateway", "ouID", ouID, "providerID", providerID, "gatewayID", gatewayID, "error", err)
				undeploymentResults = append(undeploymentResults, DeploymentResult{
					GatewayID: gatewayID,
					Success:   false,
					Error:     placementUndeployFailed,
					Placed:    false,
				})
				continue
			}
			slog.Info("LLMProviderService.UpdateAndSync: undeployed from removed gateway successfully", "providerID", providerID, "gatewayID", gatewayID)
			successfulUndeployments++
			undeploymentResults = append(undeploymentResults, DeploymentResult{
				GatewayID: gatewayID,
				Success:   true,
				Error:     "",
				Placed:    false,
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
	current, err := s.providerRepo.GetByUUID(ctx, provider.UUID.String(), ouID)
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
		marks, err := proxyService.ImportMarks(ctx, ouID, proxies...)
		if err != nil {
			return fmt.Errorf("failed to read the import marks of the proxies for provider %s: %w", providerUUID, err)
		}

		for _, proxy := range proxies {
			// An imported proxy's headers are its gateway's; a key minted for it would have no owner.
			if _, imported := marks[proxy.UUID]; imported {
				continue
			}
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
	if _, err := proxyService.Update(ctx, proxy.Handle, ouID, proxy); err != nil {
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

// The reasons reported to callers in status.warnings. The underlying error is logged where it happens and never
// sent back, because a backend error can name hosts, tables or paths.
const (
	placementDeployFailed   = "deployment failed"
	placementUndeployFailed = "removal failed"

	// placementRemovalSkipped is reported for a gateway a proxy update meant to leave when a deploy in the same request
	// failed: the proxy stays on it.
	placementRemovalSkipped = "removal skipped because a deployment failed; the proxy is still placed there"
)

// ErrPlacementChanged is UpdateAndSync's refusal when the provider's placement is not the one ExpectPlacement gave.
var ErrPlacementChanged = fmt.Errorf("%w: the gateways the provider is placed on changed while the change was checked; "+
	"read the placement again and retry", httpx.ErrConflict)

type expectedPlacementKey struct{}

// ErrProviderConfigChanged is SaveGatewayConfig's refusal when the provider's gateway config is not the one
// ExpectProviderRevision gave.
var ErrProviderConfigChanged = fmt.Errorf("%w: the provider's configuration changed since it was read; read it again and retry",
	httpx.ErrConflict)

type expectedProviderRevisionKey struct{}

// ExpectProviderRevision makes SaveGatewayConfig, and so UpdateAndSync, refuse with ErrProviderConfigChanged unless the
// stored gateway config was last saved at updatedAt, the provider's GatewayConfigUpdatedAt as the caller read it. A
// caller that saves back a provider it read uses it, so a change saved in between is not overwritten. The check is
// made under a lock on the config row, in the save's transaction. Without it the save takes the config as it finds
// it, as REST does.
func ExpectProviderRevision(ctx context.Context, updatedAt time.Time) context.Context {
	return context.WithValue(ctx, expectedProviderRevisionKey{}, updatedAt)
}

func expectedProviderRevision(ctx context.Context) *time.Time {
	if t, ok := ctx.Value(expectedProviderRevisionKey{}).(time.Time); ok {
		return &t
	}
	return nil
}

// ExpectPlacement makes UpdateAndSync refuse with ErrPlacementChanged unless the provider is placed on exactly these
// gateways, as GetProviderGatewayMapping read them when the caller authorized its change. Without it UpdateAndSync
// takes the placement as it finds it, as REST does.
func ExpectPlacement(ctx context.Context, placed []string) context.Context {
	set := make(map[string]bool, len(placed))
	for _, g := range placed {
		set[strings.ToLower(g)] = true
	}
	return context.WithValue(ctx, expectedPlacementKey{}, set)
}

// expectsPlacementOn reports whether the caller's ExpectPlacement names the gateway.
func expectsPlacementOn(ctx context.Context, gatewayID string) bool {
	want, ok := ctx.Value(expectedPlacementKey{}).(map[string]bool)
	return ok && want[strings.ToLower(gatewayID)]
}

func checkExpectedPlacement(ctx context.Context, current []string) error {
	want, ok := ctx.Value(expectedPlacementKey{}).(map[string]bool)
	if !ok {
		return nil
	}
	got := make(map[string]bool, len(current))
	for _, g := range current {
		g = strings.ToLower(g)
		if !want[g] {
			return ErrPlacementChanged
		}
		got[g] = true
	}
	if len(got) != len(want) {
		return ErrPlacementChanged
	}
	return nil
}

func requireExpectedPlacement(ctx context.Context, deploymentService *LLMProviderDeploymentService, ouID string, providerUUID uuid.UUID) error {
	if _, ok := ctx.Value(expectedPlacementKey{}).(map[string]bool); !ok || deploymentService == nil {
		return nil
	}
	current, err := deploymentService.deploymentRepo.PlacedGateways(ctx, ouID, providerUUID)
	if err != nil {
		return err
	}
	return checkExpectedPlacement(ctx, current)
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
func (s *LLMProviderService) UpdateCatalogStatus(ctx context.Context, providerID, ouID string, inCatalog bool) (*gwmodels.LLMProvider, error) {
	slog.Info("LLMProviderService.UpdateCatalogStatus: starting", "providerID", logsafe.SanitizeForLog(providerID), "ouID", logsafe.SanitizeForLog(ouID), "inCatalog", inCatalog)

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
	provider, err := s.resolveProvider(ctx, providerID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Error("LLMProviderService.UpdateCatalogStatus: provider not found", "providerID", logsafe.SanitizeForLog(providerID), "ouID", logsafe.SanitizeForLog(ouID))
			return nil, gwerr.ErrLLMProviderNotFound
		}
		slog.Error("LLMProviderService.UpdateCatalogStatus: failed to get provider", "providerID", providerID, "error", err)
		return nil, err
	}
	if provider == nil {
		slog.Warn("LLMProviderService.UpdateCatalogStatus: provider not found", "providerID", logsafe.SanitizeForLog(providerID), "ouID", logsafe.SanitizeForLog(ouID))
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

	provider, err := s.resolveProvider(ctx, providerID, ouID)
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
