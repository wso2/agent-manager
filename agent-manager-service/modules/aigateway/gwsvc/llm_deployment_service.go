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
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const (
	maxDeploymentsPerAPI  = 20
	apiVersionLLMProvider = "gateway.api-platform.wso2.com/v1"
	kindLLMProvider       = "LlmProvider"

	// Policy names and versions
	tokenBasedRateLimitPolicyName = "token-based-ratelimit"
	advancedRateLimitPolicyName   = "advanced-ratelimit"
	costBasedRateLimitPolicyName  = "llm-cost-based-ratelimit"
	llmCostPolicyName             = "llm-cost"
	apiKeyAuthPolicyName          = "api-key-auth"
	rateLimitPolicyVersion        = "v1"
	apiKeyAuthPolicyVersion       = "v1"
)

// LLMProviderDeploymentService handles LLM deployment business logic
type LLMProviderDeploymentService struct {
	tx                   TxRunner
	deploymentRepo       gwrepo.DeploymentRepository
	providerRepo         gwrepo.LLMProviderRepository
	templateRepo         gwrepo.LLMProviderTemplateRepository
	gatewayRepo          gwrepo.GatewayRepository
	gatewayEventsService *GatewayEventsService
	core                 *reconcile.Core
	// modelRepo, when set, refuses undeploying a provider from a gateway where a Model using it is deployed.
	modelRepo gwrepo.ModelRepository
}

// SetModelRepo lets undeploys check the Models that use a provider.
func (s *LLMProviderDeploymentService) SetModelRepo(repo gwrepo.ModelRepository) { s.modelRepo = repo }

// modelsOnGateway refuses an undeploy that would leave a Model deployed on the gateway without its provider.
func (s *LLMProviderDeploymentService) modelsOnGateway(ctx context.Context, ouID string, providerID uuid.UUID, gatewayID string) error {
	if s.modelRepo == nil {
		return nil
	}
	models, _, err := s.modelRepo.ListModels(ctx, ouID, gwmodels.ModelListFilter{ProviderID: &providerID}, 10000, 0)
	if err != nil {
		return err
	}
	var on []string
	for _, m := range models {
		gateways, err := s.deploymentRepo.PlacedGateways(ctx, ouID, m.UUID)
		if err != nil {
			return fmt.Errorf("failed to list the model's gateways: %w", err)
		}
		for _, g := range gateways {
			if g == gatewayID {
				on = append(on, m.Configuration.Handle)
				break
			}
		}
	}
	if len(on) > 0 {
		return fmt.Errorf("%w: %s are deployed on this gateway", gwerr.ErrLLMProviderUsedByModels, strings.Join(on, ", "))
	}
	return nil
}

// NewLLMProviderDeploymentService creates a new LLM deployment service
func NewLLMProviderDeploymentService(
	tx TxRunner,
	deploymentRepo gwrepo.DeploymentRepository,
	providerRepo gwrepo.LLMProviderRepository,
	templateRepo gwrepo.LLMProviderTemplateRepository,
	gatewayRepo gwrepo.GatewayRepository,
	gatewayEventsService *GatewayEventsService,
	core *reconcile.Core,
) *LLMProviderDeploymentService {
	return &LLMProviderDeploymentService{
		core:                 core,
		tx:                   tx,
		deploymentRepo:       deploymentRepo,
		providerRepo:         providerRepo,
		templateRepo:         templateRepo,
		gatewayRepo:          gatewayRepo,
		gatewayEventsService: gatewayEventsService,
	}
}

// LLMProviderDeploymentYAML represents the deployment YAML
type LLMProviderDeploymentYAML struct {
	ApiVersion string                    `yaml:"apiVersion" json:"apiVersion"`
	Kind       string                    `yaml:"kind" json:"kind"`
	Metadata   DeploymentMetadata        `yaml:"metadata" json:"metadata"`
	Spec       LLMProviderDeploymentSpec `yaml:"spec" json:"spec"`
}

// LLMProviderDeploymentSpec represents the spec section
type LLMProviderDeploymentSpec struct {
	DisplayName   string                          `yaml:"displayName" json:"displayName"`
	Version       string                          `yaml:"version" json:"version"`
	Context       string                          `yaml:"context,omitempty" json:"context,omitempty"`
	VHost         string                          `yaml:"vhost,omitempty" json:"vhost,omitempty"`
	Template      string                          `yaml:"template" json:"template"`
	Upstream      GatewayUpstream                 `yaml:"upstream" json:"upstream"`
	Resilience    *gwmodels.Resilience            `yaml:"resilience,omitempty" json:"resilience,omitempty"`
	AccessControl *gwmodels.LLMAccessControl      `yaml:"accessControl,omitempty" json:"accessControl,omitempty"`
	RateLimiting  *gwmodels.LLMRateLimitingConfig `yaml:"rateLimiting,omitempty" json:"rateLimiting,omitempty"`
	Policies      []gwmodels.LLMPolicy            `yaml:"policies,omitempty" json:"policies,omitempty"`
	Security      *gwmodels.SecurityConfig        `yaml:"security,omitempty" json:"security,omitempty"`
	// Exposure none publishes no route: the provider is reachable only through Models.
	Exposure string `yaml:"exposure,omitempty" json:"exposure,omitempty"`
}

// GatewayUpstream represents the flat upstream structure expected by the gateway
type GatewayUpstream struct {
	URL  string                 `yaml:"url,omitempty" json:"url,omitempty"`
	Ref  string                 `yaml:"ref,omitempty" json:"ref,omitempty"`
	Auth *gwmodels.UpstreamAuth `yaml:"auth,omitempty" json:"auth,omitempty"`
	// APIVersion is the provider API version Models send (Azure OpenAI's api-version).
	APIVersion string `yaml:"apiVersion,omitempty" json:"apiVersion,omitempty"`
}

// resolveProvider looks up a provider by UUID or handle.
func (s *LLMProviderDeploymentService) resolveProvider(identifier, ouID string) (*gwmodels.LLMProvider, error) {
	if _, err := uuid.Parse(identifier); err == nil {
		return s.providerRepo.GetByUUID(identifier, ouID)
	}
	return s.providerRepo.GetByHandle(identifier, ouID)
}

// DeployLLMProvider deploys the provider's current configuration to a gateway. The deployment is named by the
// kind; a client's name and metadata are ignored.
func (s *LLMProviderDeploymentService) DeployLLMProvider(providerID string, req *gwmodels.DeployAPIRequest, ouID string) (*gwmodels.Deployment, error) {
	slog.Info("LLMProviderDeploymentService.DeployLLMProvider: starting", "providerID", providerID, "ouID", ouID,
		"base", req.Base, "gatewayID", req.GatewayID)

	if err := validateDeployBase(req.Base); err != nil {
		return nil, err
	}
	if req.GatewayID == "" {
		slog.Error("LLMProviderDeploymentService.DeployLLMProvider: gateway ID is required", "providerID", providerID)
		return nil, gwerr.ErrDeploymentGatewayIDRequired
	}

	gatewayUUID, err := uuid.Parse(req.GatewayID)
	if err != nil {
		slog.Error("LLMProviderDeploymentService.DeployLLMProvider: invalid gateway UUID", "providerID", providerID, "gatewayID", req.GatewayID, "error", err)
		return nil, fmt.Errorf("invalid gateway UUID: %w", err)
	}

	gateway, err := s.gatewayRepo.GetByUUID(req.GatewayID)
	if err != nil {
		slog.Error("LLMProviderDeploymentService.DeployLLMProvider: failed to get gateway", "providerID", providerID, "gatewayID", req.GatewayID, "error", err)
		return nil, fmt.Errorf("failed to get gateway: %w", err)
	}
	if gateway == nil || gateway.OUID != ouID {
		slog.Warn("LLMProviderDeploymentService.DeployLLMProvider: gateway not found or org mismatch", "providerID", providerID, "gatewayID", req.GatewayID, "ouID", ouID)
		return nil, gwerr.ErrGatewayNotFound
	}

	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		slog.Error("LLMProviderDeploymentService.DeployLLMProvider: failed to get provider", "providerID", providerID, "ouID", ouID, "error", err)
		return nil, fmt.Errorf("failed to get provider: %w", err)
	}
	if provider == nil {
		slog.Warn("LLMProviderDeploymentService.DeployLLMProvider: provider not found", "providerID", providerID, "ouID", ouID)
		return nil, gwerr.ErrLLMProviderNotFound
	}

	ctx := context.Background()
	existing, err := s.deploymentRepo.PlacedGateways(ctx, ouID, provider.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the gateways the provider is placed on: %w", err)
	}
	if err := validateEgressPlacement(s.gatewayRepo, gateway, existing); err != nil {
		return nil, fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
	}

	var applied *reconcile.Applied
	err = s.tx(ctx, func(tx *gorm.DB) error {
		applied, err = s.core.Deploy(ctx, tx, providerPlacement(provider, ouID, gatewayUUID))
		return err
	})
	if err != nil {
		slog.Error("LLMProviderDeploymentService.DeployLLMProvider: failed to deploy", "providerID", providerID, "error", err)
		return nil, fmt.Errorf("failed to create deployment: %w", err)
	}

	slog.Info("LLMProviderDeploymentService.DeployLLMProvider: deployment started", "providerID", providerID, "deploymentID", applied.DeploymentID)
	return applied.Deployment, nil
}

// validateDeployBase accepts only a deploy of the current configuration. Redeploying an earlier deployment is a
// restore.
func validateDeployBase(base string) error {
	if base == "" || base == "current" {
		return nil
	}
	return gwerr.ErrDeploymentBaseNotCurrent
}

// providerPlacement is the provider's artifact on the gateway.
func providerPlacement(provider *gwmodels.LLMProvider, ouID string, gatewayUUID uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{
			OUID: ouID, ArtifactUUID: provider.UUID, Kind: gwmodels.KindLLMProvider, Handle: provider.Configuration.Handle,
		},
		GatewayUUID: gatewayUUID,
	}
}

// providerDeploymentEvent tells the gateway to pull the provider's deployment. Events carry the provider's UUID,
// which is what the gateway stores it under.
func providerDeploymentEvent(p gwmodels.Placement, deploymentID string, performedAt time.Time) *gwmodels.LLMProviderDeploymentEvent {
	return &gwmodels.LLMProviderDeploymentEvent{
		ProviderID:     p.ArtifactUUID.String(),
		DeploymentID:   deploymentID,
		PerformedAt:    performedAt,
		GatewayID:      p.GatewayUUID.String(),
		OrganizationID: p.OUID,
		Status:         string(gwmodels.DeploymentStatusDeployed),
	}
}

// UndeployLLMProviderDeployment undeploys a deployment
func (s *LLMProviderDeploymentService) UndeployLLMProviderDeployment(providerID, deploymentID, gatewayID, ouID string) (*gwmodels.Deployment, error) {
	slog.Info("LLMProviderDeploymentService.UndeployLLMProviderDeployment: starting", "providerID", providerID,
		"deploymentID", deploymentID, "gatewayID", gatewayID, "ouID", ouID)

	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		slog.Error("LLMProviderDeploymentService.UndeployLLMProviderDeployment: failed to get provider", "providerID", providerID, "error", err)
		return nil, fmt.Errorf("failed to get provider: %w", err)
	}
	if provider == nil {
		slog.Warn("LLMProviderDeploymentService.UndeployLLMProviderDeployment: provider not found", "providerID", providerID)
		return nil, gwerr.ErrLLMProviderNotFound
	}

	deployment, err := s.deploymentRepo.GetWithState(deploymentID, provider.UUID.String(), ouID)
	if err != nil {
		slog.Error("LLMProviderDeploymentService.UndeployLLMProviderDeployment: failed to get deployment", "providerID", providerID, "deploymentID", deploymentID, "error", err)
		return nil, fmt.Errorf("failed to get deployment: %w", err)
	}
	if deployment == nil {
		slog.Warn("LLMProviderDeploymentService.UndeployLLMProviderDeployment: deployment not found", "providerID", providerID, "deploymentID", deploymentID)
		return nil, gwerr.ErrDeploymentNotFound
	}
	if deployment.GatewayUUID.String() != gatewayID {
		slog.Error("LLMProviderDeploymentService.UndeployLLMProviderDeployment: gateway ID mismatch", "providerID", providerID,
			"deploymentID", deploymentID, "expectedGatewayID", gatewayID, "actualGatewayID", deployment.GatewayUUID.String())
		return nil, gwerr.ErrGatewayIDMismatch
	}
	if deployment.Status == nil || *deployment.Status == gwmodels.DeploymentStatusArchived {
		slog.Warn("LLMProviderDeploymentService.UndeployLLMProviderDeployment: deployment not current", "providerID", providerID,
			"deploymentID", deploymentID, "status", deployment.Status)
		return nil, gwerr.ErrDeploymentNotActive
	}

	ctx := context.Background()
	if err := s.modelsOnGateway(ctx, ouID, provider.UUID, deployment.GatewayUUID.String()); err != nil {
		return nil, err
	}
	placement := providerPlacement(provider, ouID, deployment.GatewayUUID)
	row, err := undeployAndRead(ctx, s.tx, s.core, s.deploymentRepo, placement)
	if errors.Is(err, gwerr.ErrDeploymentNotActive) {
		slog.Warn("LLMProviderDeploymentService.UndeployLLMProviderDeployment: deployment not active", "providerID", providerID,
			"deploymentID", deploymentID, "status", deployment.Status)
		return nil, err
	}
	if err != nil {
		slog.Error("LLMProviderDeploymentService.UndeployLLMProviderDeployment: failed to undeploy", "providerID", providerID, "deploymentID", deploymentID, "error", err)
		return nil, fmt.Errorf("failed to undeploy: %w", err)
	}

	deployment.SetStatusRow(row)
	deployment.UpdatedAt = &row.PerformedAt
	slog.Info("LLMProviderDeploymentService.UndeployLLMProviderDeployment: undeploy started", "providerID", providerID, "deploymentID", deploymentID)
	return deployment, nil
}

// UndeployFromGateway undeploys the provider from a gateway it is placed on, whatever the placement's status.
func (s *LLMProviderDeploymentService) UndeployFromGateway(ctx context.Context, provider *gwmodels.LLMProvider, ouID, gatewayID string) error {
	gatewayUUID, err := uuid.Parse(gatewayID)
	if err != nil {
		return fmt.Errorf("invalid gateway UUID %q: %w", gatewayID, err)
	}
	return s.tx(ctx, func(tx *gorm.DB) error {
		return s.core.Undeploy(ctx, tx, providerPlacement(provider, ouID, gatewayUUID))
	})
}

// undeployAndRead undeploys the placement and reads back its row in the same transaction.
func undeployAndRead(
	ctx context.Context, runTx TxRunner, core *reconcile.Core, repo gwrepo.DeploymentRepository, p gwmodels.Placement,
) (*gwmodels.DeploymentStatusRecord, error) {
	var row *gwmodels.DeploymentStatusRecord
	err := runTx(ctx, func(tx *gorm.DB) error {
		if err := core.Undeploy(ctx, tx, p); err != nil {
			return err
		}
		var err error
		row, err = repo.WithTx(tx).GetStatusRecord(ctx, p)
		return err
	})
	return row, err
}

// restoreAndRead restores the deployment on the placement and reads back its row in the same transaction.
func restoreAndRead(
	ctx context.Context, runTx TxRunner, core *reconcile.Core, repo gwrepo.DeploymentRepository, p gwmodels.Placement,
	deploymentID uuid.UUID,
) (*gwmodels.DeploymentStatusRecord, error) {
	var row *gwmodels.DeploymentStatusRecord
	err := runTx(ctx, func(tx *gorm.DB) error {
		if err := core.Restore(ctx, tx, p, deploymentID); err != nil {
			return err
		}
		var err error
		row, err = repo.WithTx(tx).GetStatusRecord(ctx, p)
		return err
	})
	return row, err
}

// RestoreLLMProviderDeployment restores a previous deployment
func (s *LLMProviderDeploymentService) RestoreLLMProviderDeployment(providerID, deploymentID, gatewayID, ouID string) (*gwmodels.Deployment, error) {
	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to get provider: %w", err)
	}
	if provider == nil {
		return nil, gwerr.ErrLLMProviderNotFound
	}

	deployment, err := s.restorableDeployment(deploymentID, provider.UUID.String(), ouID)
	if err != nil {
		return nil, err
	}
	if deployment.GatewayUUID.String() != gatewayID {
		return nil, gwerr.ErrGatewayIDMismatch
	}

	ctx := context.Background()
	placement := providerPlacement(provider, ouID, deployment.GatewayUUID)
	current, err := s.deploymentRepo.GetStatusRecord(ctx, placement)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment status: %w", err)
	}
	if restoresItself(current, deployment.DeploymentID) {
		return nil, gwerr.ErrDeploymentAlreadyDeployed
	}

	row, err := restoreAndRead(ctx, s.tx, s.core, s.deploymentRepo, placement, deployment.DeploymentID)
	if err != nil {
		return nil, fmt.Errorf("failed to restore deployment: %w", err)
	}

	deployment.SetStatusRow(row)
	deployment.UpdatedAt = &row.PerformedAt
	return deployment, nil
}

// restoresItself reports whether restoring deploymentID would redo what the gateway is already deploying or serving:
// the row points at it, DEPLOYING or DEPLOYED, with no redeploy owed (as api-platform refuses). A restore over any
// other status, or one that cancels an owed redeploy, goes ahead.
func restoresItself(current *gwmodels.DeploymentStatusRecord, deploymentID uuid.UUID) bool {
	if current == nil || current.DeploymentID == nil || *current.DeploymentID != deploymentID || current.NextAttemptAt != nil {
		return false
	}
	return current.Status == gwmodels.DeploymentStatusDeployed || current.Status == gwmodels.DeploymentStatusDeploying
}

// restorableDeployment is the artifact's deployment deploymentID; ErrDeploymentNotFound when the id isn't one.
func (s *LLMProviderDeploymentService) restorableDeployment(deploymentID, artifactUUID, ouID string) (*gwmodels.Deployment, error) {
	return getRestorableDeployment(s.deploymentRepo, deploymentID, artifactUUID, ouID)
}

func getRestorableDeployment(repo gwrepo.DeploymentRepository, deploymentID, artifactUUID, ouID string) (*gwmodels.Deployment, error) {
	if _, err := uuid.Parse(deploymentID); err != nil {
		return nil, gwerr.ErrDeploymentNotFound
	}
	deployment, err := repo.GetWithContent(deploymentID, artifactUUID, ouID)
	if errors.Is(err, gwerr.ErrDeploymentNotFound) || (err == nil && deployment == nil) {
		return nil, gwerr.ErrDeploymentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment: %w", err)
	}
	return deployment, nil
}

// GetLLMProviderDeployments retrieves all deployments for a provider
func (s *LLMProviderDeploymentService) GetLLMProviderDeployments(providerID, ouID string, gatewayID *string, status *string) ([]*gwmodels.Deployment, error) {
	// Get provider
	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to get provider: %w", err)
	}
	if provider == nil {
		return nil, gwerr.ErrLLMProviderNotFound
	}

	if status != nil && !gwmodels.IsDeploymentStatusFilter(*status) {
		return nil, gwerr.ErrInvalidDeploymentStatus
	}

	// Get deployments
	deployments, err := s.deploymentRepo.GetDeploymentsWithState(provider.UUID.String(), ouID, gatewayID, status, maxDeploymentsPerAPI)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployments: %w", err)
	}

	return deployments, nil
}

// GetLLMProviderDeployment retrieves a specific deployment
func (s *LLMProviderDeploymentService) GetLLMProviderDeployment(providerID, deploymentID, ouID string) (*gwmodels.Deployment, error) {
	// Get provider
	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to get provider: %w", err)
	}
	if provider == nil {
		return nil, gwerr.ErrLLMProviderNotFound
	}

	// Get deployment
	deployment, err := s.deploymentRepo.GetWithState(deploymentID, provider.UUID.String(), ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment: %w", err)
	}
	if deployment == nil {
		return nil, gwerr.ErrDeploymentNotFound
	}

	return deployment, nil
}

// DeleteLLMProviderDeployment deletes a deployment
func (s *LLMProviderDeploymentService) DeleteLLMProviderDeployment(providerID, deploymentID, ouID string) error {
	// Get provider
	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		return fmt.Errorf("failed to get provider: %w", err)
	}
	if provider == nil {
		return gwerr.ErrLLMProviderNotFound
	}

	// Get deployment
	deployment, err := s.deploymentRepo.GetWithState(deploymentID, provider.UUID.String(), ouID)
	if err != nil {
		return fmt.Errorf("failed to get deployment: %w", err)
	}
	if deployment == nil {
		return gwerr.ErrDeploymentNotFound
	}
	// The gateway is to serve the current deployment, or may still hold it; deleting it would drop its status row
	// and orphan it there.
	if deployment.Current() {
		return gwerr.ErrDeploymentIsDeployed
	}

	// Delete deployment
	if err := s.deploymentRepo.Delete(deploymentID, provider.UUID.String(), ouID); err != nil {
		return fmt.Errorf("failed to delete deployment: %w", err)
	}

	return nil
}

// generateLLMProviderDeploymentYAML generates deployment YAML for an LLM provider
func (s *LLMProviderDeploymentService) generateLLMProviderDeploymentYAML(provider *gwmodels.LLMProvider, _ string) (string, error) {
	return renderLLMProvider(provider)
}

// renderLLMProvider is the provider's gateway configuration.
func renderLLMProvider(provider *gwmodels.LLMProvider) (string, error) {
	if provider == nil {
		return "", errors.New("provider is required")
	}

	// Validate template handle exists
	if provider.TemplateHandle == "" {
		return "", gwerr.ErrLLMProviderTemplateNotFound
	}

	// Enhanced upstream validation (check both Upstream and Main are non-nil)
	if provider.Configuration.Upstream == nil || provider.Configuration.Upstream.Main == nil {
		return "", fmt.Errorf("upstream.main configuration is required: %w", httpx.ErrInvalidInput)
	}

	main := provider.Configuration.Upstream.Main
	// Validate that either URL or Ref is provided
	if main.URL == "" && main.Ref == "" {
		return "", fmt.Errorf("upstream.main must have either url or ref: %w", httpx.ErrInvalidInput)
	}

	// Template handle is already stored in provider.TemplateHandle
	// No need to fetch the template itself - handle is sufficient for gateway config
	templateHandle := provider.TemplateHandle

	// Set default context if not provided
	contextValue := "/"
	if provider.Configuration.Context != nil && *provider.Configuration.Context != "" {
		contextValue = *provider.Configuration.Context
	}

	vhostValue := ""
	if provider.Configuration.VHost != nil {
		vhostValue = *provider.Configuration.VHost
	}

	// Transform upstream from nested (main/sandbox) to flat structure expected by gateway.
	gatewayUpstream := GatewayUpstream{
		URL:        main.URL,
		Ref:        main.Ref,
		Auth:       main.Auth,
		APIVersion: main.APIVersion,
	}

	// Ensure access control has a valid mode with default
	// Create a local copy to avoid mutating the provider's configuration
	var accessControl *gwmodels.LLMAccessControl
	if provider.Configuration.AccessControl == nil {
		// Set default to deny_all if not provided
		accessControl = &gwmodels.LLMAccessControl{
			Mode: "deny_all",
		}
	} else {
		// Create a copy of the access control config
		accessControlCopy := *provider.Configuration.AccessControl
		if accessControlCopy.Mode != "allow_all" && accessControlCopy.Mode != "deny_all" {
			// Fix invalid mode to default
			accessControlCopy.Mode = "deny_all"
		}
		accessControl = &accessControlCopy
	}

	// Transform policies: security, rate limiting, and user-defined policies into unified policy array
	policies := make([]gwmodels.LLMPolicy, 0)

	// Step 1: Transform security config to API key auth policy
	security := provider.Configuration.Security
	if security != nil && isBoolTrue(security.Enabled) {
		if security.APIKey != nil && isBoolTrue(security.APIKey.Enabled) {
			key := strings.TrimSpace(security.APIKey.Key)
			if key == "" {
				// Falls back to the same default a provisioned proxy would use for this
				// provider (see providerProxyAPIKeySecurity), so a provider created without
				// an explicit key still deploys instead of failing here.
				key, _ = providerProxyAPIKeySecurity(provider)
			}

			in := strings.ToLower(strings.TrimSpace(security.APIKey.In))
			if in != "header" && in != "query" {
				return "", fmt.Errorf("invalid api key security configuration: in must be 'header' or 'query', got %q", security.APIKey.In)
			}

			addOrAppendPolicyPath(&policies, apiKeyAuthPolicyName, apiKeyAuthPolicyVersion, gwmodels.LLMPolicyPath{
				Path:    "/*",
				Methods: []string{"*"},
				Params: map[string]interface{}{
					"key": key,
					"in":  in,
				},
			})
		}
	}

	// Step 2: Transform rate limit config to policies
	rateLimit := provider.Configuration.RateLimiting
	// costPaths accumulates the specific paths where llm-cost-based-ratelimit is applied,
	// so llm-cost can be scoped to the same paths rather than applied globally.
	var costPaths []gwmodels.LLMPolicyPath
	if rateLimit != nil {
		// Step 2.1: Provider level rate limit
		providerLevel := rateLimit.ProviderLevel
		if providerLevel != nil {
			// Priority to global rate limit configuration if both global and resource-wise are present
			if providerLevel.Global != nil {
				// Step 2.1.1: Handle global rate limiting
				if providerLevel.Global.Token != nil && providerLevel.Global.Token.Enabled {
					tokenLimit := providerLevel.Global.Token
					duration, err := formatRateLimitDuration(tokenLimit.Reset.Duration, tokenLimit.Reset.Unit)
					if err != nil {
						return "", fmt.Errorf("invalid token reset window: %w", err)
					}
					policies = append(policies, gwmodels.LLMPolicy{
						Name:    tokenBasedRateLimitPolicyName,
						Version: rateLimitPolicyVersion,
						Paths: []gwmodels.LLMPolicyPath{
							{
								Path:    "/*",
								Methods: []string{"*"},
								Params: map[string]interface{}{
									"totalTokenLimits": []map[string]interface{}{
										{
											"count":    tokenLimit.Count,
											"duration": duration,
										},
									},
								},
							},
						},
					})
				}

				if providerLevel.Global.Request != nil && providerLevel.Global.Request.Enabled {
					requestLimit := providerLevel.Global.Request
					duration, err := formatRateLimitDuration(requestLimit.Reset.Duration, requestLimit.Reset.Unit)
					if err != nil {
						return "", fmt.Errorf("invalid request reset window: %w", err)
					}
					policies = append(policies, gwmodels.LLMPolicy{
						Name:    advancedRateLimitPolicyName,
						Version: rateLimitPolicyVersion,
						Paths: []gwmodels.LLMPolicyPath{
							{
								Path:    "/*",
								Methods: []string{"*"},
								Params: map[string]interface{}{
									"quotas": []map[string]interface{}{
										{
											"name": "request-limit",
											"limits": []map[string]interface{}{
												{
													"limit":    requestLimit.Count,
													"duration": duration,
												},
											},
										},
									},
								},
							},
						},
					})
				}

				if providerLevel.Global.Cost != nil && providerLevel.Global.Cost.Enabled {
					costLimit := providerLevel.Global.Cost
					duration, err := formatRateLimitDuration(costLimit.Reset.Duration, costLimit.Reset.Unit)
					if err != nil {
						return "", fmt.Errorf("invalid cost reset window: %w", err)
					}
					costPath := gwmodels.LLMPolicyPath{
						Path:    "/*",
						Methods: []string{"*"},
					}
					policies = append(policies, gwmodels.LLMPolicy{
						Name:    costBasedRateLimitPolicyName,
						Version: rateLimitPolicyVersion,
						Paths: []gwmodels.LLMPolicyPath{
							{
								Path:    costPath.Path,
								Methods: costPath.Methods,
								Params: map[string]interface{}{
									"budgetLimits": []map[string]interface{}{
										{
											"amount":   costLimit.Amount,
											"duration": duration,
										},
									},
								},
							},
						},
					})
					costPaths = append(costPaths, costPath)
				}
			} else if providerLevel.ResourceWise != nil {
				// Step 2.1.2: Handle resource-wise rate limiting.
				// Resource-specific paths must appear before the catch-all "/*" so that the
				// gateway evaluates specific rules first and falls back to the default last.
				defaultLimit := &providerLevel.ResourceWise.Default

				// Step 2.1.2.1: Resource-specific rate limits (specific paths first)
				for _, r := range providerLevel.ResourceWise.Resources {
					resMethod, resPath := parseResourceKey(r.Resource)
					resMethods := []string{resMethod}

					if r.Limit.Token != nil && r.Limit.Token.Enabled {
						tokenLimit := r.Limit.Token
						duration, err := formatRateLimitDuration(tokenLimit.Reset.Duration, tokenLimit.Reset.Unit)
						if err != nil {
							return "", fmt.Errorf("invalid token reset window for resource %s: %w", r.Resource, err)
						}
						addOrAppendPolicyPath(&policies, tokenBasedRateLimitPolicyName, rateLimitPolicyVersion, gwmodels.LLMPolicyPath{
							Path:    resPath,
							Methods: resMethods,
							Params: map[string]interface{}{
								"totalTokenLimits": []map[string]interface{}{
									{
										"count":    tokenLimit.Count,
										"duration": duration,
									},
								},
							},
						})
					}

					if r.Limit.Request != nil && r.Limit.Request.Enabled {
						requestLimit := r.Limit.Request
						duration, err := formatRateLimitDuration(requestLimit.Reset.Duration, requestLimit.Reset.Unit)
						if err != nil {
							return "", fmt.Errorf("invalid request reset window for resource %s: %w", r.Resource, err)
						}
						addOrAppendPolicyPath(&policies, advancedRateLimitPolicyName, rateLimitPolicyVersion, gwmodels.LLMPolicyPath{
							Path:    resPath,
							Methods: resMethods,
							Params: map[string]interface{}{
								"quotas": []map[string]interface{}{
									{
										"name": "request-limit",
										"limits": []map[string]interface{}{
											{
												"limit":    requestLimit.Count,
												"duration": duration,
											},
										},
									},
								},
							},
						})
					}

					if r.Limit.Cost != nil && r.Limit.Cost.Enabled {
						costLimit := r.Limit.Cost
						duration, err := formatRateLimitDuration(costLimit.Reset.Duration, costLimit.Reset.Unit)
						if err != nil {
							return "", fmt.Errorf("invalid cost reset window for resource %s: %w", r.Resource, err)
						}
						costPath := gwmodels.LLMPolicyPath{Path: resPath, Methods: resMethods}
						addOrAppendPolicyPath(&policies, costBasedRateLimitPolicyName, rateLimitPolicyVersion, gwmodels.LLMPolicyPath{
							Path:    resPath,
							Methods: resMethods,
							Params: map[string]interface{}{
								"budgetLimits": []map[string]interface{}{
									{
										"amount":   costLimit.Amount,
										"duration": duration,
									},
								},
							},
						})
						costPaths = append(costPaths, costPath)
					}
				}

				// Step 2.1.2.2: Default catch-all "/*" appended last so specific paths
				// are evaluated before the fallback.
				if defaultLimit.Token != nil && defaultLimit.Token.Enabled {
					tokenLimit := defaultLimit.Token
					duration, err := formatRateLimitDuration(tokenLimit.Reset.Duration, tokenLimit.Reset.Unit)
					if err != nil {
						return "", fmt.Errorf("invalid token reset window: %w", err)
					}
					addOrAppendPolicyPath(&policies, tokenBasedRateLimitPolicyName, rateLimitPolicyVersion, gwmodels.LLMPolicyPath{
						Path:    "/*",
						Methods: []string{"*"},
						Params: map[string]interface{}{
							"totalTokenLimits": []map[string]interface{}{
								{
									"count":    tokenLimit.Count,
									"duration": duration,
								},
							},
						},
					})
				}

				if defaultLimit.Request != nil && defaultLimit.Request.Enabled {
					requestLimit := defaultLimit.Request
					duration, err := formatRateLimitDuration(requestLimit.Reset.Duration, requestLimit.Reset.Unit)
					if err != nil {
						return "", fmt.Errorf("invalid request reset window: %w", err)
					}
					addOrAppendPolicyPath(&policies, advancedRateLimitPolicyName, rateLimitPolicyVersion, gwmodels.LLMPolicyPath{
						Path:    "/*",
						Methods: []string{"*"},
						Params: map[string]interface{}{
							"quotas": []map[string]interface{}{
								{
									"name": "request-limit",
									"limits": []map[string]interface{}{
										{
											"limit":    requestLimit.Count,
											"duration": duration,
										},
									},
								},
							},
						},
					})
				}

				if defaultLimit.Cost != nil && defaultLimit.Cost.Enabled {
					costLimit := defaultLimit.Cost
					duration, err := formatRateLimitDuration(costLimit.Reset.Duration, costLimit.Reset.Unit)
					if err != nil {
						return "", fmt.Errorf("invalid cost reset window: %w", err)
					}
					costPath := gwmodels.LLMPolicyPath{Path: "/*", Methods: []string{"*"}}
					addOrAppendPolicyPath(&policies, costBasedRateLimitPolicyName, rateLimitPolicyVersion, gwmodels.LLMPolicyPath{
						Path:    "/*",
						Methods: []string{"*"},
						Params: map[string]interface{}{
							"budgetLimits": []map[string]interface{}{
								{
									"amount":   costLimit.Amount,
									"duration": duration,
								},
							},
						},
					})
					costPaths = append(costPaths, costPath)
				}
			}
		}

		// Step 2.2: Consumer level rate limit (per-application, keyed by x-wso2-application-id)
		consumerLevel := rateLimit.ConsumerLevel
		if consumerLevel != nil && consumerLevel.Global != nil {
			if consumerLevel.Global.Token != nil && consumerLevel.Global.Token.Enabled {
				tokenLimit := consumerLevel.Global.Token
				duration, err := formatRateLimitDuration(tokenLimit.Reset.Duration, tokenLimit.Reset.Unit)
				if err != nil {
					return "", fmt.Errorf("invalid consumer token reset window: %w", err)
				}
				policies = append(policies, gwmodels.LLMPolicy{
					Name:    tokenBasedRateLimitPolicyName,
					Version: rateLimitPolicyVersion,
					Paths: []gwmodels.LLMPolicyPath{
						{
							Path:    "/*",
							Methods: []string{"*"},
							Params: map[string]interface{}{
								"consumerBased": true,
								"totalTokenLimits": []map[string]interface{}{
									{
										"count":    tokenLimit.Count,
										"duration": duration,
									},
								},
							},
						},
					},
				})
			}

			if consumerLevel.Global.Request != nil && consumerLevel.Global.Request.Enabled {
				requestLimit := consumerLevel.Global.Request
				duration, err := formatRateLimitDuration(requestLimit.Reset.Duration, requestLimit.Reset.Unit)
				if err != nil {
					return "", fmt.Errorf("invalid consumer request reset window: %w", err)
				}
				policies = append(policies, gwmodels.LLMPolicy{
					Name:    advancedRateLimitPolicyName,
					Version: rateLimitPolicyVersion,
					Paths: []gwmodels.LLMPolicyPath{
						{
							Path:    "/*",
							Methods: []string{"*"},
							Params: map[string]interface{}{
								"consumerBased": true,
								"quotas": []map[string]interface{}{
									{
										"name": "consumer-request-limit",
										"limits": []map[string]interface{}{
											{
												"limit":    requestLimit.Count,
												"duration": duration,
											},
										},
									},
								},
							},
						},
					},
				})
			}

			if consumerLevel.Global.Cost != nil && consumerLevel.Global.Cost.Enabled {
				costLimit := consumerLevel.Global.Cost
				duration, err := formatRateLimitDuration(costLimit.Reset.Duration, costLimit.Reset.Unit)
				if err != nil {
					return "", fmt.Errorf("invalid consumer cost reset window: %w", err)
				}
				costPath := gwmodels.LLMPolicyPath{
					Path:    "/*",
					Methods: []string{"*"},
				}
				policies = append(policies, gwmodels.LLMPolicy{
					Name:    costBasedRateLimitPolicyName,
					Version: rateLimitPolicyVersion,
					Paths: []gwmodels.LLMPolicyPath{
						{
							Path:    costPath.Path,
							Methods: costPath.Methods,
							Params: map[string]interface{}{
								"consumerBased": true,
								"budgetLimits": []map[string]interface{}{
									{
										"amount":   costLimit.Amount,
										"duration": duration,
									},
								},
							},
						},
					},
				})
				costPaths = append(costPaths, costPath)
			}
		}
	}

	// llm-cost must run before llm-cost-based-ratelimit in the response phase.
	// Response-phase policies execute in reverse list order, so llm-cost is appended
	// after llm-cost-based-ratelimit to guarantee it fires first at response time.
	// llm-cost is scoped to the same paths as llm-cost-based-ratelimit, not globally.
	if len(costPaths) > 0 {
		seen := make(map[string]bool, len(costPaths))
		var llmCostPaths []gwmodels.LLMPolicyPath
		for _, cp := range costPaths {
			key := cp.Path + "|" + strings.Join(cp.Methods, ",")
			if !seen[key] {
				seen[key] = true
				llmCostPaths = append(llmCostPaths, gwmodels.LLMPolicyPath{Path: cp.Path, Methods: cp.Methods})
			}
		}
		policies = append(policies, gwmodels.LLMPolicy{
			Name:    llmCostPolicyName,
			Version: rateLimitPolicyVersion,
			Paths:   llmCostPaths,
		})
	}

	// Step 3: Append user-defined policies with version normalization
	for _, p := range provider.Configuration.Policies {
		policies = append(policies, gwmodels.LLMPolicy{
			Name:    p.Name,
			Version: normalizePolicyVersionToMajor(p.Version),
			Paths:   p.Paths,
		})
	}

	// Build deployment YAML with transformed policies
	deploymentYAML := LLMProviderDeploymentYAML{
		ApiVersion: apiVersionLLMProvider,
		Kind:       kindLLMProvider,
		Metadata: DeploymentMetadata{
			Name: provider.Artifact.Handle,
		},
		Spec: LLMProviderDeploymentSpec{
			DisplayName:   provider.Configuration.Name,
			Version:       provider.Configuration.Version,
			Context:       contextValue,
			VHost:         vhostValue,
			Template:      templateHandle,
			Upstream:      gatewayUpstream,
			Resilience:    provider.Configuration.Resilience,
			AccessControl: accessControl,
			Policies:      policies,
		},
	}
	// A Models-only provider has no route: the gateway refuses a context, vhost, access control or policies on it.
	if provider.Configuration.ExposureOrDefault() == gwmodels.LLMProviderExposureNone {
		deploymentYAML.Spec.Exposure = gwmodels.LLMProviderExposureNone
		deploymentYAML.Spec.Context = ""
		deploymentYAML.Spec.VHost = ""
		deploymentYAML.Spec.AccessControl = nil
		deploymentYAML.Spec.Policies = nil
	}

	// Marshal to YAML
	yamlBytes, err := yaml.Marshal(deploymentYAML)
	if err != nil {
		return "", fmt.Errorf("failed to marshal to YAML: %w", err)
	}

	return string(yamlBytes), nil
}

// parseResourceKey splits a resource key of the form "METHOD-/path" back into its
// constituent method and path. The key is produced by the frontend as "<method>-<path>".
// If the key does not contain "-", the whole string is treated as the path with method "*".
func parseResourceKey(key string) (method, path string) {
	idx := strings.Index(key, "-")
	if idx < 0 {
		return "*", key
	}
	return key[:idx], key[idx+1:]
}

// formatRateLimitDuration converts rate limit duration and unit to a Go duration string
// accepted by gateway policies (ns|us|ms|s|m|h). Day/week/month are converted to hours
// since the Go time package has no native support for calendar units.
func formatRateLimitDuration(duration int, unit string) (string, error) {
	if duration <= 0 {
		return "", fmt.Errorf("duration must be positive, got %d", duration)
	}

	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "minute":
		return fmt.Sprintf("%dm", duration), nil
	case "hour":
		return fmt.Sprintf("%dh", duration), nil
	case "day":
		return fmt.Sprintf("%dh", duration*24), nil
	case "week":
		return fmt.Sprintf("%dh", duration*24*7), nil
	case "month":
		return fmt.Sprintf("%dh", duration*24*30), nil
	default:
		return "", fmt.Errorf("unsupported reset unit %q: must be minute, hour, day, week, or month", unit)
	}
}

// normalizePolicyVersionToMajor normalizes policy version to major version format (e.g., "0.1.0" -> "v0")
func normalizePolicyVersionToMajor(version string) string {
	trimmedVersion := strings.TrimSpace(version)
	if trimmedVersion == "" {
		return trimmedVersion
	}

	versionWithoutPrefix := trimmedVersion
	if strings.HasPrefix(strings.ToLower(versionWithoutPrefix), "v") {
		versionWithoutPrefix = versionWithoutPrefix[1:]
	}
	if versionWithoutPrefix == "" {
		return trimmedVersion
	}

	majorVersion := versionWithoutPrefix
	if idx := strings.Index(majorVersion, "."); idx >= 0 {
		majorVersion = majorVersion[:idx]
	}
	if idx := strings.Index(majorVersion, "-"); idx >= 0 {
		majorVersion = majorVersion[:idx]
	}
	majorVersion = strings.TrimSpace(majorVersion)
	if majorVersion == "" {
		return trimmedVersion
	}

	if _, err := strconv.Atoi(majorVersion); err != nil {
		return trimmedVersion
	}

	return "v" + majorVersion
}

// addOrAppendPolicyPath adds a new policy or appends a path to an existing policy
func addOrAppendPolicyPath(policies *[]gwmodels.LLMPolicy, name, version string, path gwmodels.LLMPolicyPath) {
	for i := range *policies {
		if (*policies)[i].Name == name && (*policies)[i].Version == version {
			// Check for duplicate paths by comparing full path structure (Path, Methods, Params)
			for _, existingPath := range (*policies)[i].Paths {
				if pathsAreEqual(existingPath, path) {
					// Keep first occurrence and avoid duplicates
					return
				}
			}
			(*policies)[i].Paths = append((*policies)[i].Paths, path)
			return
		}
	}

	*policies = append(*policies, gwmodels.LLMPolicy{
		Name:    name,
		Version: version,
		Paths:   []gwmodels.LLMPolicyPath{path},
	})
}

// pathsAreEqual compares two policy paths for equality by checking Path, Methods, and Params
func pathsAreEqual(a, b gwmodels.LLMPolicyPath) bool {
	// Compare path strings
	if a.Path != b.Path {
		return false
	}

	// Compare methods arrays - use deduplicated sets to avoid false positives with duplicates
	// Build sets from both method arrays
	aMethodsSet := make(map[string]bool)
	for _, m := range a.Methods {
		aMethodsSet[m] = true
	}
	bMethodsSet := make(map[string]bool)
	for _, m := range b.Methods {
		bMethodsSet[m] = true
	}

	// Compare set sizes first
	if len(aMethodsSet) != len(bMethodsSet) {
		return false
	}

	// Ensure all methods in a are in b
	for m := range aMethodsSet {
		if !bMethodsSet[m] {
			return false
		}
	}

	// Compare params maps (shallow comparison of keys and values)
	if len(a.Params) != len(b.Params) {
		return false
	}
	if len(a.Params) == 0 && len(b.Params) == 0 {
		return true
	}
	// For simplicity, do a string-based comparison of the maps
	// This works for most cases but may have edge cases with complex nested structures
	for k, v := range a.Params {
		bv, exists := b.Params[k]
		if !exists {
			return false
		}
		// Simple value comparison - works for primitives and will catch most differences
		if fmt.Sprintf("%v", v) != fmt.Sprintf("%v", bv) {
			return false
		}
	}

	return true
}

// isBoolTrue checks if a boolean pointer is non-nil and true
func isBoolTrue(v *bool) bool {
	return v != nil && *v
}
