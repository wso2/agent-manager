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
	"time"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwutil"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
)

// AgentConfigurationService interface defines agent configuration business logic
type AgentConfigurationService interface {
	Create(ctx context.Context, ouID, projectName, agentID string,
		req gwmodels.CreateAgentModelConfigRequest, createdBy string) (*gwmodels.AgentModelConfigResponse, error)
	ValidateProvidersInCatalog(ctx context.Context, ouID string, providerHandles []string) error
	// ProviderEnvironments returns, in org order, the environments where the agent can use the LLM
	// provider: those where the provider is placed on a gateway this kind of agent may use. It is the
	// check Create makes per environment, so a create mapped to these environments passes it.
	ProviderEnvironments(ctx context.Context, ouID, projectName, agentID, providerHandle string) ([]string, error)
	Get(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) (*gwmodels.AgentModelConfigResponse, error)
	GetMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) (*gwmodels.AgentModelConfigResponse, error)
	List(ctx context.Context, ouID, projectName, agentName string, limit, offset int) (*gwmodels.AgentModelConfigListResponse, error)
	ListByType(ctx context.Context, ouID, projectName, agentName string, typeID uint, limit, offset int) (*gwmodels.AgentModelConfigListResponse, error)
	ListMCP(ctx context.Context, ouID, projectName, agentName string, limit, offset int) (*gwmodels.AgentModelConfigListResponse, error)
	Update(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string,
		req gwmodels.UpdateAgentModelConfigRequest) (*gwmodels.AgentModelConfigResponse, error)
	UpdateMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string,
		req gwmodels.UpdateAgentModelConfigRequest) (*gwmodels.AgentModelConfigResponse, error)
	Delete(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) error
	DeleteMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) error
	// ListIDsForAgent lists the ids of the agent's configurations by the agent's id, so a deleted agent's teardown
	// finds them.
	ListIDsForAgent(ctx context.Context, ouID string, agentID uuid.UUID) ([]uuid.UUID, error)
	// DeleteForAgentDeletion removes all external proxy resources for a single LLM config of the agent during
	// agent deletion. It skips OC Component/Workload/ReleaseBinding env-var patching because the
	// component itself is being torn down. isExternalAgent
	// must be resolved once by the caller to avoid a GetComponent call per config.
	DeleteForAgentDeletion(ctx context.Context, configUUID uuid.UUID, ouID string, agentID uuid.UUID, isExternalAgent bool) error

	// ReconcileMCPBindingsForProxy binds agents to this MCP proxy in environments that
	// have become deployable since their connection was configured — an agent promoted
	// into an environment before the proxy had an endpoint there has its MCP env vars
	// injected but empty, and nothing else ever revisits that binding. Called after an
	// MCP proxy update, whose endpoint changes are what make an environment deployable.
	ReconcileMCPBindingsForProxy(ctx context.Context, ouID, proxyHandle string) error

	// ReconcileMCPBindingsForEnvironment reconciles every MCP proxy with an endpoint bound
	// to this environment. Deployability also flips on gateway topology — mapping the first
	// egress gateway to an environment makes every proxy bound there deployable — and that
	// path has no proxy update to hang a reconcile off.
	ReconcileMCPBindingsForEnvironment(ctx context.Context, ouID string, envUUID uuid.UUID) error

	// MCP config API keys — the per-config, per-environment API key an external
	// agent uses to call its MCP server through the gateway. Keyed by the env
	// mapping artifact (not the shared source MCP proxy). Only one key is managed
	// per mapping from the console.
	ListMCPConfigAPIKeys(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string) (*gwmodels.ListAPIKeysResponse, error)
	CreateMCPConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string, req *gwmodels.CreateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error)
	RotateMCPConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string, req *gwmodels.RotateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error)
	RevokeMCPConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string) error

	// LLM config API keys — the per-config, per-environment API key an external
	// agent uses to call its LLM provider through the gateway. Resolved from the
	// config + environment to the backing LLM proxy server-side (the frontend
	// does not need to know the proxy handle).
	ListLLMConfigAPIKeys(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string) (*gwmodels.ListAPIKeysResponse, error)
	CreateLLMConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string, req *gwmodels.CreateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error)
	RotateLLMConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string, req *gwmodels.RotateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error)
	RevokeLLMConfigAPIKey(ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string) error
}

type EnvConfigTemplate struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	IsSecret bool   `json:"isSecret"`
	Value    string `json:"value"`
}

type agentConfigurationService struct {
	db                        *gorm.DB
	agentConfigRepo           gwrepo.AgentConfigurationRepository
	envMappingRepo            gwrepo.EnvAgentModelMappingRepository
	envMCPMappingRepo         gwrepo.EnvAgentMCPMappingRepository
	envVariableRepo           gwrepo.AgentEnvConfigVariableRepository
	llmProviderRepo           gwrepo.LLMProviderRepository
	mcpProxyRepo              gwrepo.MCPProxyRepository
	mcpIssuerRepo             gwrepo.MCPProxyIssuerRepository
	gatewayRepo               gwrepo.GatewayRepository
	llmProxyService           *LLMProxyService
	mcpProxyService           *MCPProxyService
	llmProxyDeploymentService *LLMProxyDeploymentService
	llmProxyAPIKeyService     *LLMProxyAPIKeyService
	apiKeyBroadcaster         *apiKeyBroadcaster
	llmProviderAPIKeyService  *LLMProviderAPIKeyService
	aiApplicationService      *AIApplicationService
	ocClient                  modkit.CoreAPI
	logger                    *slog.Logger
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// // models, modelKeys and modelDeployments serve type `model` configurations; set by SetModelBinding.
	// models           *gwrepo.ModelRepo
	// modelKeys        *ModelEndpointAPIKeyService
	// modelDeployments *ModelDeploymentService
}

// pendingAppBinding captures the arguments for a deferred AIApplication
// EnsureAndBind call. Binding is deferred until every environment in a
// create/update request has otherwise succeeded — see flushPendingAppBindings —
// so a later environment's failure never needs to restore a gateway-side
// key binding that an earlier, now-rolled-back environment already changed.
type pendingAppBinding struct {
	ouID, projectName, agentID, envName string
	appHandle, appName, apiKeyUUID      string
}

// flushPendingAppBindings executes deferred EnsureAndBind calls once every
// environment in the request has otherwise succeeded. If a bind fails partway
// through, the AI applications newly created by the binds that already
// succeeded are appended to rollbackResources so the caller's rollback also
// tears them down alongside everything else created by this request.
func (s *agentConfigurationService) flushPendingAppBindings(
	ctx context.Context, pending []pendingAppBinding, rollbackResources *[]rollbackResource,
) error {
	for _, p := range pending {
		_, created, err := s.aiApplicationService.EnsureAndBind(
			ctx, p.ouID, p.projectName, p.agentID, p.envName, p.appHandle, p.appName, p.apiKeyUUID,
		)
		if err != nil {
			return fmt.Errorf("failed to bind API key for environment %s: %w", p.envName, err)
		}
		if created {
			*rollbackResources = append(*rollbackResources, rollbackResource{
				createdNewApp:  true,
				appAgentID:     p.agentID,
				appProjectName: p.projectName,
				appEnvName:     p.envName,
			})
		}
	}
	return nil
}

const proxyNamePrefixMaxLen = 10

// envCredentialData tracks proxy credentials for external agents
type envCredentialData struct {
	apiKey   string
	proxyURL string
}

// NewAgentConfigurationService creates a new agent configuration service
func NewAgentConfigurationService(
	db *gorm.DB,
	agentConfigRepo gwrepo.AgentConfigurationRepository,
	envMappingRepo gwrepo.EnvAgentModelMappingRepository,
	envMCPMappingRepo gwrepo.EnvAgentMCPMappingRepository,
	envVariableRepo gwrepo.AgentEnvConfigVariableRepository,
	llmProviderRepo gwrepo.LLMProviderRepository,
	mcpProxyRepo gwrepo.MCPProxyRepository,
	mcpIssuerRepo gwrepo.MCPProxyIssuerRepository,
	gatewayRepo gwrepo.GatewayRepository,
	llmProxyService *LLMProxyService,
	mcpProxyService *MCPProxyService,
	llmProxyDeploymentService *LLMProxyDeploymentService,
	llmProxyAPIKeyService *LLMProxyAPIKeyService,
	gatewayService *GatewayEventsService,
	apiKeyRepo gwrepo.APIKeyRepository,
	ocClient modkit.CoreAPI,
	llmProviderAPIKeyService *LLMProviderAPIKeyService,
	aiApplicationService *AIApplicationService,
	logger *slog.Logger,
) AgentConfigurationService {
	svc := &agentConfigurationService{
		db:                        db,
		agentConfigRepo:           agentConfigRepo,
		envMappingRepo:            envMappingRepo,
		envMCPMappingRepo:         envMCPMappingRepo,
		envVariableRepo:           envVariableRepo,
		llmProviderRepo:           llmProviderRepo,
		mcpProxyRepo:              mcpProxyRepo,
		mcpIssuerRepo:             mcpIssuerRepo,
		gatewayRepo:               gatewayRepo,
		llmProxyService:           llmProxyService,
		mcpProxyService:           mcpProxyService,
		llmProxyDeploymentService: llmProxyDeploymentService,
		llmProxyAPIKeyService:     llmProxyAPIKeyService,
		apiKeyBroadcaster: &apiKeyBroadcaster{
			gatewayRepo:    gatewayRepo,
			gatewayService: gatewayService,
			apiKeyRepo:     apiKeyRepo,
		},
		aiApplicationService:     aiApplicationService,
		ocClient:                 ocClient,
		llmProviderAPIKeyService: llmProviderAPIKeyService,
		logger:                   logger,
	}
	// Register the deletion reconciler now that this service exists; MCPProxyService is
	// constructed first and calls back into here when a proxy is deleted to strip the
	// proxy's injected env vars from dependent agents.
	return svc
}

// ValidateProvidersInCatalog verifies each handle resolves to an existing provider
// that is in catalog. Returns ErrLLMProviderNotFound (missing) or ErrInvalidInput
// (empty handle / not in catalog). Handles are deduped.
func (s *agentConfigurationService) ValidateProvidersInCatalog(
	ctx context.Context, ouID string, providerHandles []string,
) error {
	seen := make(map[string]struct{}, len(providerHandles))
	for _, handle := range providerHandles {
		if handle == "" {
			return fmt.Errorf("%w: provider name is required", httpx.ErrInvalidInput)
		}
		if _, dup := seen[handle]; dup {
			continue
		}
		seen[handle] = struct{}{}

		provider, err := s.llmProviderRepo.GetByHandle(ctx, handle, ouID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("provider %s not found: %w", handle, gwerr.ErrLLMProviderNotFound)
			}
			return fmt.Errorf("failed to validate provider %s: %w", handle, err)
		}
		if !provider.InCatalog {
			return fmt.Errorf("%w: provider %s must be in catalog", httpx.ErrInvalidInput, handle)
		}
	}
	return nil
}

// Create creates a new agent model configuration
func (s *agentConfigurationService) Create(ctx context.Context, ouID, projectName, agentID string,
	req gwmodels.CreateAgentModelConfigRequest, createdBy string,
) (*gwmodels.AgentModelConfigResponse, error) {
	// Validate agent exists and determine type
	agent, err := LookupAgent(ctx, s.ocClient, ouID, projectName, agentID)
	if err != nil {
		// Check if it's a 404 error (agent not found) vs other errors
		if errors.Is(err, gwerr.ErrAgentNotFound) {
			return nil, gwerr.ErrAgentNotFound
		}
		// For other errors (unauthorized, internal, etc), return as-is
		return nil, fmt.Errorf("failed to validate agent: %w", err)
	}

	policy := placementPolicyFor(agent)

	if !isExternalProvisioned(agent) {
		return nil, fmt.Errorf("%w: configurations of hosted agents", httpx.ErrNotImplemented)
	}

	switch req.Type {
	case gwmodels.AgentConfigTypeMCP:
		return s.createMCPConfig(ctx, ouID, projectName, agentID, req, createdBy, policy)
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// case gwmodels.AgentConfigTypeModel:
	// 	return s.createModelConfig(ctx, ouID, projectName, agentID, req)
	default:
		return s.createLLMConfig(ctx, ouID, projectName, agentID, req, createdBy, policy)
	}
}

// Get retrieves a configuration by UUID with project and agent scoping validation
func (s *agentConfigurationService) Get(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) (*gwmodels.AgentModelConfigResponse, error) {
	config, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrAgentConfigNotFound
		}
		return nil, fmt.Errorf("failed to get configuration: %w", err)
	}

	// Validate project and agent scoping
	if config.ProjectName != projectName || config.AgentID != agentName {
		return nil, gwerr.ErrAgentConfigNotFound
	}

	// Check if agent is external
	agent, err := LookupAgent(ctx, s.ocClient, ouID, projectName, agentName)
	if err != nil {
		// If we can't determine agent type, assume internal (safer default)
		s.logger.Warn("Failed to get agent type, assuming internal", "error", err)
		return s.buildConfigResponse(ctx, config, platformAgentPolicy)
	}
	policy := placementPolicyFor(agent)

	return s.buildConfigResponse(ctx, config, policy)
}

// GetMCP retrieves an MCP proxy mapping by UUID with project and agent scoping validation.
func (s *agentConfigurationService) GetMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) (*gwmodels.AgentModelConfigResponse, error) {
	config, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrAgentConfigNotFound
		}
		return nil, fmt.Errorf("failed to get MCP configuration: %w", err)
	}
	if config.ProjectName != projectName || config.AgentID != agentName || config.TypeID != gwmodels.AgentConfigTypeIDMCP {
		return nil, gwerr.ErrAgentConfigNotFound
	}

	agent, err := LookupAgent(ctx, s.ocClient, ouID, projectName, agentName)
	if err != nil {
		s.logger.Warn("Failed to get agent type, assuming internal", "error", err)
		return s.buildConfigResponse(ctx, config, platformAgentPolicy)
	}
	policy := placementPolicyFor(agent)
	return s.buildConfigResponse(ctx, config, policy)
}

// List lists all configurations for an organization, project, and agent
func (s *agentConfigurationService) List(ctx context.Context, ouID, projectName, agentName string, limit, offset int) (*gwmodels.AgentModelConfigListResponse, error) {
	configs, err := s.agentConfigRepo.ListByAgent(ctx, ouID, projectName, agentName, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("failed to list configurations: %w", err)
	}

	count, err := s.agentConfigRepo.CountByAgent(ctx, ouID, projectName, agentName)
	if err != nil {
		return nil, fmt.Errorf("failed to count configurations: %w", err)
	}

	items := make([]gwmodels.AgentModelConfigListItem, len(configs))
	for i, cfg := range configs {
		items[i] = gwmodels.AgentModelConfigListItem{
			UUID:        cfg.UUID.String(),
			Name:        cfg.Name,
			Description: cfg.Description,
			AgentID:     cfg.AgentID,
			Type:        gwmodels.AgentConfigTypeFromID(cfg.TypeID),
			ProjectName: cfg.ProjectName,
			CreatedAt:   cfg.CreatedAt,
		}
	}

	return &gwmodels.AgentModelConfigListResponse{
		Configs: items,
		Pagination: gwmodels.PaginationInfo{
			Count:  int(count),
			Offset: offset,
			Limit:  limit,
		},
	}, nil
}

// ListByType lists configurations for an organization, project, agent, and config type.
func (s *agentConfigurationService) ListByType(
	ctx context.Context, ouID, projectName, agentName string, typeID uint, limit, offset int,
) (*gwmodels.AgentModelConfigListResponse, error) {
	configs, err := s.agentConfigRepo.ListByAgentAndType(ctx, ouID, projectName, agentName, typeID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("failed to list configurations by type: %w", err)
	}

	count, err := s.agentConfigRepo.CountByAgentAndType(ctx, ouID, projectName, agentName, typeID)
	if err != nil {
		return nil, fmt.Errorf("failed to count configurations by type: %w", err)
	}

	items := make([]gwmodels.AgentModelConfigListItem, len(configs))
	for i, cfg := range configs {
		items[i] = gwmodels.AgentModelConfigListItem{
			UUID:        cfg.UUID.String(),
			Name:        cfg.Name,
			Description: cfg.Description,
			AgentID:     cfg.AgentID,
			Type:        gwmodels.AgentConfigTypeFromID(cfg.TypeID),
			ProjectName: cfg.ProjectName,
			CreatedAt:   cfg.CreatedAt,
		}
	}

	return &gwmodels.AgentModelConfigListResponse{
		Configs: items,
		Pagination: gwmodels.PaginationInfo{
			Count:  int(count),
			Offset: offset,
			Limit:  limit,
		},
	}, nil
}

// ListMCP lists all MCP proxy mappings for an organization, project, and agent.
func (s *agentConfigurationService) ListMCP(ctx context.Context, ouID, projectName, agentName string, limit, offset int) (*gwmodels.AgentModelConfigListResponse, error) {
	return s.ListByType(ctx, ouID, projectName, agentName, gwmodels.AgentConfigTypeIDMCP, limit, offset)
}

// UpdateMCP updates an existing MCP proxy mapping with project and agent scoping validation.
func (s *agentConfigurationService) UpdateMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string,
	req gwmodels.UpdateAgentModelConfigRequest,
) (*gwmodels.AgentModelConfigResponse, error) {
	config, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrAgentConfigNotFound
		}
		return nil, fmt.Errorf("failed to get MCP configuration: %w", err)
	}
	if config.ProjectName != projectName || config.AgentID != agentName || config.TypeID != gwmodels.AgentConfigTypeIDMCP {
		return nil, gwerr.ErrAgentConfigNotFound
	}
	if err := checkExpectedAgentConfigRevision(ctx, config); err != nil {
		return nil, err
	}

	agent, err := LookupAgent(ctx, s.ocClient, ouID, projectName, agentName)
	if err != nil {
		return nil, fmt.Errorf("failed to validate agent: %w", err)
	}
	if !isExternalProvisioned(agent) {
		return nil, fmt.Errorf("%w: configurations of hosted agents", httpx.ErrNotImplemented)
	}

	return s.updateMCPConfig(ctx, config, ouID, projectName, agentName, req)
}

// updateNameAndVariables applies the parts of an update every configuration type shares: the name and description
// (phase 1) and the environment variable names (phase 1b).
func (s *agentConfigurationService) updateNameAndVariables(ctx context.Context, existingConfig *gwmodels.AgentConfiguration,
	req gwmodels.UpdateAgentModelConfigRequest,
) error {
	// Phase 1 — Short TX: update name/description only.
	if req.Name != "" {
		existingConfig.Name = req.Name
	}
	if req.Description != "" {
		existingConfig.Description = req.Description
	}
	if req.Name != "" || req.Description != "" {
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			return s.agentConfigRepo.Update(ctx, tx, existingConfig)
		}); err != nil {
			return fmt.Errorf("failed to update configuration: %w", err)
		}
	}

	// Phase 1b — Update env var names if provided (global rename across all environments).
	// Read, validate, and write happen inside a single transaction with a row-level lock to
	// prevent concurrent rename requests from bypassing uniqueness checks.
	if len(req.EnvironmentVariables) > 0 {
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			// Lock the rows so concurrent renames on the same config are serialised.
			vars, err := s.envVariableRepo.ListByConfigForUpdate(ctx, tx, existingConfig.UUID)
			if err != nil {
				return fmt.Errorf("failed to load existing variable names: %w", err)
			}
			// Build key→name map from locked rows (first-occurrence wins per key).
			persistedVarNames := make(map[string]string)
			for _, v := range vars {
				if _, already := persistedVarNames[v.VariableKey]; !already {
					persistedVarNames[v.VariableKey] = v.VariableName
				}
			}
			// Merge requested renames over persisted names.
			mergedOverrides := make([]gwmodels.EnvironmentVariableConfig, 0, len(persistedVarNames))
			for key, name := range persistedVarNames {
				mergedOverrides = append(mergedOverrides, gwmodels.EnvironmentVariableConfig{Key: key, Name: name})
			}
			for _, ev := range req.EnvironmentVariables {
				found := false
				for i, mo := range mergedOverrides {
					if mo.Key == ev.Key {
						mergedOverrides[i].Name = ev.Name
						found = true
						break
					}
				}
				if !found {
					mergedOverrides = append(mergedOverrides, ev)
				}
			}
			// Validate using the merged result (catches uniqueness and format errors against locked names).
			var validateErr error
			if existingConfig.TypeID == gwmodels.AgentConfigTypeIDMCP {
				_, validateErr = s.buildMCPMappingEnvironmentVariables(existingConfig.Name, mergedOverrides)
			} else {
				_, validateErr = s.buildEnvironmentVariables(existingConfig.Name, mergedOverrides)
			}
			if validateErr != nil {
				return errors.Join(httpx.ErrInvalidInput, validateErr)
			}
			keyNameMap := make(map[string]string, len(req.EnvironmentVariables))
			for _, ev := range req.EnvironmentVariables {
				keyNameMap[ev.Key] = ev.Name
			}
			return s.envVariableRepo.UpdateVariableNames(ctx, tx, existingConfig.UUID, keyNameMap)
		}); err != nil {
			return fmt.Errorf("failed to update environment variable names: %w", err)
		}
	}

	return nil
}

// Update updates an existing configuration with project and agent scoping validation.
// External network calls (proxy create/update/deploy, API key generation) are performed outside
// transactions. Only pure DB writes use short, focused transactions.
//
// NOTE: Partial failure across multiple environments is an accepted limitation (see SAGA.md).
// On failure in env N, envs 1..N-1 may already be updated. Retry is possible but not idempotent.
func (s *agentConfigurationService) Update(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string,
	req gwmodels.UpdateAgentModelConfigRequest,
) (*gwmodels.AgentModelConfigResponse, error) {
	// Get existing configuration with all mappings
	existingConfig, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrAgentConfigNotFound
		}
		return nil, fmt.Errorf("failed to get configuration: %w", err)
	}

	// Validate project and agent scoping
	if existingConfig.ProjectName != projectName || existingConfig.AgentID != agentName {
		return nil, gwerr.ErrAgentConfigNotFound
	}
	if err := checkExpectedAgentConfigRevision(ctx, existingConfig); err != nil {
		return nil, err
	}

	agent, err := LookupAgent(ctx, s.ocClient, ouID, projectName, agentName)
	if err != nil {
		return nil, fmt.Errorf("failed to validate agent: %w", err)
	}
	if !isExternalProvisioned(agent) {
		return nil, fmt.Errorf("%w: configurations of hosted agents", httpx.ErrNotImplemented)
	}
	// Fail-closed: a GetComponent error above returns rather than defaulting to internal, which could corrupt CRs.
	policy := placementPolicyFor(agent)

	if existingConfig.TypeID == gwmodels.AgentConfigTypeIDMCP {
		return s.updateMCPConfig(ctx, existingConfig, ouID, projectName, agentName, req)
	}
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// if existingConfig.TypeID == gwmodels.AgentConfigTypeIDModel {
	// 	return s.updateModelConfig(ctx, existingConfig, ouID, projectName, agentName, req)
	// }
	// // An LLM provider configuration can't become a Model one: they are backed by different resources.
	// for envName, m := range req.EnvMappings {
	// 	if m.ModelID != "" {
	// 		return nil, fmt.Errorf("%w: environment %s: this configuration binds an LLM provider; to bind a Model, delete it and create a new configuration with spec.model", httpx.ErrInvalidInput, envName)
	// 	}
	// }

	// Load environments once; used to key existingEnvMap by name and to validate request envs.
	allEnvs, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]*modkit.Environment, len(allEnvs))
	uuidToEnvName := make(map[string]string, len(allEnvs))
	for _, e := range allEnvs {
		envMap[e.Name] = e
		uuidToEnvName[e.ID] = e.Name
	}

	// Build map of existing environment mappings for comparison, keyed by environment name.
	// The request uses env names, so we must match by name (not UUID).
	existingEnvMap := make(map[string]*gwmodels.EnvAgentModelMapping, len(existingConfig.EnvMappings))
	for i := range existingConfig.EnvMappings {
		envUUID := existingConfig.EnvMappings[i].EnvironmentUUID.String()
		name := uuidToEnvName[envUUID]
		if name == "" {
			name = envUUID // fall back to UUID if env was deleted
		}
		existingEnvMap[name] = &existingConfig.EnvMappings[i]
	}

	// Validate all providers exist and are in catalog (if envMappings provided)
	if req.EnvMappings != nil {
		for envName, envMapping := range req.EnvMappings {
			if err := envMapping.Configuration.Resilience.Validate(); err != nil {
				return nil, fmt.Errorf("%w: environment %s: %w", httpx.ErrInvalidInput, envName, err)
			}
			provider, err := s.llmProviderRepo.GetByHandle(ctx, envMapping.ProviderName, ouID)
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					s.logger.Warn("Provider not found", "env", envName, "error", err)
					return nil, fmt.Errorf("provider for environment %s not found: %w", envName, gwerr.ErrLLMProviderNotFound)
				}
				return nil, fmt.Errorf("failed to validate provider for environment %s: %w", envName, err)
			}
			if !provider.InCatalog {
				return nil, fmt.Errorf("%w: provider %s must be in catalog for environment %s", httpx.ErrInvalidInput, envMapping.ProviderName, envName)
			}
			if envMapping.Routing != nil {
				if err := validateRoutingRequest(envMapping.Routing); err != nil {
					return nil, fmt.Errorf("environment %s: %w", envName, err)
				}
				if err := s.ValidateProvidersInCatalog(ctx, ouID, routingProviderHandles(envMapping.ProviderName, envMapping.Routing)); err != nil {
					return nil, err
				}
			}
		}
	}

	if err := s.requireProviderPlacements(ctx, ouID, req.EnvMappings, envMap, existingEnvMap, policy); err != nil {
		return nil, err
	}

	if err := s.updateNameAndVariables(ctx, existingConfig, req); err != nil {
		return nil, err
	}

	// If no envMappings provided, return the updated config immediately.
	if req.EnvMappings == nil {
		s.recordConfigUpdate(ctx, configUUID, ouID, projectName, agentName, existingConfig, req)
		return s.Get(ctx, configUUID, ouID, projectName, agentName)
	}

	// Load existing variable names so new/replaced envs get consistent names.
	existingVarNames, err := s.loadExistingVarNames(ctx, configUUID)
	if err != nil {
		return nil, err
	}

	// First env for internal-agent env var injection.
	firstEnvName := ""

	// Track resources for rollback and old proxies to clean up post-success.
	var rollbackResources []rollbackResource
	var proxiesToDelete []string
	// replacedUUID is the id of each proxy in proxiesToDelete, whose provider keys are retired with it.
	replacedUUID := map[string]uuid.UUID{}

	// AI application bindings are deferred until every environment below
	// succeeds — see flushPendingAppBindings.
	var pendingAppBindings []pendingAppBinding

	// Phase 2/3 — Loop over requested environments, calling scenario helpers.
	// NOTE: map iteration order is non-deterministic; partial failures leave a random subset processed.
	for envName, envMapping := range req.EnvMappings {
		select {
		case <-ctx.Done():
			// Use a fresh context for cleanup so cancelled ctx doesn't prevent rollback (CRIT-2).
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			s.rollbackProxies(cleanupCtx, rollbackResources, ouID)
			return nil, fmt.Errorf("operation cancelled: %w", ctx.Err())
		default:
		}

		env, exists := envMap[envName]
		if !exists {
			s.rollbackProxies(ctx, rollbackResources, ouID)
			return nil, fmt.Errorf("%w: %s", gwerr.ErrEnvironmentNotFound, envName)
		}

		envUUID, err := uuid.Parse(env.ID)
		if err != nil {
			s.rollbackProxies(ctx, rollbackResources, ouID)
			return nil, fmt.Errorf("invalid environment id %q: %w", envName, err)
		}

		existingMapping, hasExisting := existingEnvMap[envName]

		if hasExisting {
			var newProviderUUID string
			if existingMapping.LLMProxy != nil {
				newProvider, err := s.llmProviderRepo.GetByHandle(ctx, envMapping.ProviderName, ouID)
				if err == nil {
					newProviderUUID = newProvider.UUID.String()
				}
			}
			providerChanged := existingMapping.LLMProxy != nil &&
				existingMapping.LLMProxy.Configuration.Provider != newProviderUUID

			if providerChanged {
				// Scenario A: provider changed — create new proxy, update mapping, schedule old proxy for cleanup.
				// The change repoints existingMapping at the new proxy, so read the old one's id first.
				oldUUID := existingMapping.LLMProxy.UUID
				oldHandle, rbRes, pendingBind, err := s.processEnvProviderChange(
					ctx, configUUID, existingConfig, env, envUUID, envName, envMapping, existingMapping, ouID, existingVarNames, policy, firstEnvName,
				)
				if err != nil {
					// rbRes may already hold resources created before the failure (e.g. a
					// proxy row from a partially-successful Create) — include it so they don't
					// leak as orphans that deterministically collide with the next retry.
					s.rollbackProxies(ctx, append(rollbackResources, rbRes), ouID)
					return nil, err
				}
				rollbackResources = append(rollbackResources, rbRes)
				pendingAppBindings = append(pendingAppBindings, pendingBind)
				if oldHandle != "" {
					proxiesToDelete = append(proxiesToDelete, oldHandle)
					replacedUUID[oldHandle] = oldUUID
				}
			} else {
				// Scenario B: same provider — update proxy config and redeploy. No DB TX needed.
				rbRes, err := s.processEnvProxyUpdate(
					ctx, existingConfig, env, envUUID, envName, envMapping, existingMapping, ouID, policy,
				)
				if err != nil {
					s.rollbackProxies(ctx, append(rollbackResources, rbRes), ouID)
					return nil, err
				}
				if rbRes.providerAPIKeyID != "" {
					rollbackResources = append(rollbackResources, rbRes)
				}
			}
			delete(existingEnvMap, envName)
		} else {
			// Scenario C: new environment — create proxy and mapping.
			rbRes, pendingBind, err := s.processNewEnv(
				ctx, configUUID, existingConfig, env, envUUID, envName, envMapping, ouID, existingVarNames, policy, firstEnvName,
			)
			if err != nil {
				s.rollbackProxies(ctx, append(rollbackResources, rbRes), ouID)
				return nil, err
			}
			rollbackResources = append(rollbackResources, rbRes)
			pendingAppBindings = append(pendingAppBindings, pendingBind)
		}
	}

	// Phase 3b — Bind AI applications now that every environment above has
	// otherwise succeeded; a bind failure here still rolls back everything
	// created above, before Phase 4 touches anything else.
	if err := s.flushPendingAppBindings(ctx, pendingAppBindings, &rollbackResources); err != nil {
		s.rollbackProxies(ctx, rollbackResources, ouID)
		return nil, err
	}

	// Phase 4 — Remove environments not in the request (Scenario D).
	// survivingEnvCount is the number of environments that will remain after all
	// removals — used to decide whether to clear the Component CR.
	survivingEnvCount := len(req.EnvMappings)
	for _, mapping := range existingEnvMap {
		if mapping.LLMProxy != nil {
			proxiesToDelete = append(proxiesToDelete, mapping.LLMProxy.Handle)
			replacedUUID[mapping.LLMProxy.Handle] = mapping.LLMProxy.UUID
		}
		removedEnvName := uuidToEnvName[mapping.EnvironmentUUID.String()]
		isLastEnv := survivingEnvCount == 0
		if err := s.processEnvRemoval(ctx, configUUID, mapping.EnvironmentUUID.String(), mapping, existingConfig.Name, removedEnvName, ouID, projectName, agentName, policy, existingVarNames, isLastEnv); err != nil {
			// HIGH-6: Phase 2-3 DB changes are already committed. Log enough information for manual reconciliation.
			s.logger.Error(
				"Partial update failure — manual reconciliation required",
				"configUUID", configUUID,
				"action", "manual_cleanup_required",
				"failedAtEnv", mapping.EnvironmentUUID.String(),
				"error", err,
			)
			s.rollbackProxies(ctx, rollbackResources, ouID)
			return nil, err
		}
	}

	// Phase 5 — Post-success proxy cleanup (outside any transaction, best effort).
	cleanupErrors := 0
	for _, proxyHandle := range proxiesToDelete {
		s.logger.Info("Cleaning up replaced proxy", "proxyHandle", proxyHandle)
		// Its retirement was recorded when the mapping let it go: what fails now, a later save retries.
		cleanupErrors += len(s.retireProxy(ctx, ouID, proxyHandle, replacedUUID[proxyHandle]))
	}

	if cleanupErrors > 0 {
		s.logger.Warn(
			"Cleanup completed with errors",
			"totalProxies", len(proxiesToDelete),
			"errors", cleanupErrors,
		)
	}

	s.recordConfigUpdate(ctx, configUUID, ouID, projectName, agentName, existingConfig, req)

	// Return updated configuration
	return s.Get(ctx, configUUID, ouID, projectName, agentName)
}

// recordConfigUpdate records a completed configuration update. It is called on
// every successful return from Update, not only the one that rewrites the
// environment mappings: a rename or a description change is still a change
// somebody has to be able to attribute.
//
// The resource name comes from existingConfig rather than from the request,
// because req.Name is empty on any update that is not a rename — recording it
// directly produced records that named no configuration at all.
func (s *agentConfigurationService) recordConfigUpdate(ctx context.Context, configUUID uuid.UUID,
	ouID, projectName, agentName string, existingConfig *gwmodels.AgentConfiguration,
	req gwmodels.UpdateAgentModelConfigRequest,
) {
	configName := req.Name
	if configName == "" && existingConfig != nil {
		configName = existingConfig.Name
	}

	updatedFields := []string{}
	if req.Name != "" {
		updatedFields = append(updatedFields, "name")
	}
	if req.Description != "" {
		updatedFields = append(updatedFields, "description")
	}
	if req.EnvMappings != nil {
		updatedFields = append(updatedFields, "envMappings")
	}
	if req.EnvironmentVariables != nil {
		updatedFields = append(updatedFields, "environmentVariables")
	}

	modkit.AuditResource(ctx, "agent-config", configUUID.String(), configName)
	modkit.AuditDetail(ctx, "agentName", agentName)
	modkit.AuditDetail(ctx, "configName", configName)
	modkit.AuditDetail(ctx, "updatedFields", updatedFields)
	s.logger.Info(
		"Agent configuration updated successfully",
		"configUUID", configUUID,
		"ouID", ouID,
		"updatedFields", updatedFields,
	)
}

// DeleteMCP deletes an MCP proxy mapping and all associated resources.
func (s *agentConfigurationService) DeleteMCP(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) error {
	config, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwerr.ErrAgentConfigNotFound
		}
		return fmt.Errorf("failed to get MCP configuration: %w", err)
	}
	if config.ProjectName != projectName || config.AgentID != agentName || config.TypeID != gwmodels.AgentConfigTypeIDMCP {
		return gwerr.ErrAgentConfigNotFound
	}
	return s.deleteMCPConfig(ctx, config, ouID, projectName, agentName)
}

// Delete deletes a configuration and all associated resources with project and agent scoping validation
func (s *agentConfigurationService) Delete(ctx context.Context, configUUID uuid.UUID, ouID, projectName, agentName string) error {
	// Get configuration and mappings
	existingConfig, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwerr.ErrAgentConfigNotFound
		}
		return fmt.Errorf("failed to get configuration: %w", err)
	}

	// Validate project and agent scoping
	if existingConfig.ProjectName != projectName || existingConfig.AgentID != agentName {
		return gwerr.ErrAgentConfigNotFound
	}

	switch existingConfig.TypeID {
	case gwmodels.AgentConfigTypeIDMCP:
		return s.deleteMCPConfig(ctx, existingConfig, ouID, projectName, agentName)
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// case gwmodels.AgentConfigTypeIDModel:
	// 	return s.deleteModelConfig(ctx, existingConfig, ouID)
	default:
		return s.deleteLLMConfig(ctx, existingConfig, ouID, projectName, agentName)
	}
}

// ListIDsForAgent lists the ids of the agent's configurations, oldest first.
func (s *agentConfigurationService) ListIDsForAgent(ctx context.Context, ouID string, agentID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := s.db.WithContext(ctx).Model(&gwmodels.AgentConfiguration{}).
		Where("org_id = ? AND agent_id = ?", ouID, agentID).Order("created_at, id").Pluck("id", &ids).Error
	return ids, err
}

// DeleteForAgentDeletion cleans up all external proxy resources for a single LLM config as part
// of agent deletion. Compared to Delete, it skips:
//   - GetComponent (caller resolves isExternalAgent once for all configs)
//   - Component/Workload/ReleaseBinding env-var patching (component is being deleted)
//
// Steps retained: revoke API keys → undeploy proxy deployments → delete proxy record → delete DB record.
// Best-effort: individual step failures are logged but do not abort the overall agent deletion.
func (s *agentConfigurationService) DeleteForAgentDeletion(ctx context.Context, configUUID uuid.UUID, ouID string, agentID uuid.UUID, isExternalAgent bool) error {
	existingConfig, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwerr.ErrAgentConfigNotFound
		}
		return fmt.Errorf("failed to get configuration: %w", err)
	}

	if existingConfig.AgentUUID != agentID {
		return gwerr.ErrAgentConfigNotFound
	}

	if existingConfig.TypeID == gwmodels.AgentConfigTypeIDMCP {
		return s.deleteMCPConfigForAgentDeletion(ctx, existingConfig, ouID)
	}
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// if existingConfig.TypeID == gwmodels.AgentConfigTypeIDModel {
	// 	return s.deleteModelConfig(ctx, existingConfig, ouID)
	// }

	s.logger.Info("Deleting agent configuration for agent deletion", "configUUID", existingConfig.UUID, "name", existingConfig.Name)

	mappings, err := s.envMappingRepo.ListByConfig(ctx, configUUID)
	if err != nil {
		return fmt.Errorf("failed to list environment mappings: %w", err)
	}

	environments, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		return fmt.Errorf("failed to list environments: %w", err)
	}
	envIDNameMap := make(map[string]string, len(environments))
	for _, env := range environments {
		envIDNameMap[env.ID] = env.Name
	}

	var cleanupErrs []string
	for _, mapping := range mappings {
		if mapping.LLMProxy == nil {
			continue
		}
		_, ok := envIDNameMap[mapping.EnvironmentUUID.String()]
		if !ok {
			s.logger.Warn("environment not available, skipping mapping", "environmentUUID", mapping.EnvironmentUUID)
			continue
		}

		proxyHandle := mapping.LLMProxy.Handle
		proxyKeyName := fmt.Sprintf("%s-key", strings.TrimSuffix(proxyHandle, "-proxy"))
		providerKeyName := proxyHandle

		// Step 1: Revoke proxy API key. ErrLLMProxyNotFound means already gone — idempotent.
		if err := s.llmProxyAPIKeyService.RevokeAPIKey(ctx, ouID, proxyHandle, proxyKeyName); err != nil {
			if !errors.Is(err, gwerr.ErrLLMProxyNotFound) {
				s.logger.Warn("Failed to revoke proxy API key during agent deletion",
					"proxyHandle", proxyHandle, "keyName", proxyKeyName, "error", err)
				cleanupErrs = append(cleanupErrs, fmt.Sprintf("revoke proxy key %s: %v", proxyKeyName, err))
			}
		}

		additionalErrs := s.releaseDroppedProviders(ctx, ouID, providerKeyName, mapping.LLMProxy.UUID)
		additionalErrs = append(additionalErrs,
			s.revokeAdditionalProviderKeys(ctx, ouID, providerKeyName, mapping.LLMProxy.Configuration.AdditionalProviders)...)
		for _, err := range additionalErrs {
			cleanupErrs = append(cleanupErrs, err.Error())
		}

		// Step 2: Revoke provider API key (only if provider auth was configured).
		// ErrLLMProviderNotFound means already gone — idempotent.
		if mapping.LLMProxy.Configuration.UpstreamAuth != nil {
			providerUUID := mapping.LLMProxy.ProviderUUID.String()
			if err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, providerUUID, providerKeyName); err != nil {
				if !errors.Is(err, gwerr.ErrLLMProviderNotFound) {
					s.logger.Warn("Failed to revoke provider API key during agent deletion",
						"providerUUID", providerUUID, "keyName", providerKeyName, "error", err)
					cleanupErrs = append(cleanupErrs, fmt.Sprintf("revoke provider key %s: %v", providerKeyName, err))
				}
			}
		}

		// The proxy and its mapping name the keys a retry must revoke, so they stay while any of them remains.
		if len(additionalErrs) > 0 {
			continue
		}

		// Step 3: Undeploy proxy deployments.
		if err := s.llmProxyDeploymentService.UndeployEverywhere(ctx, proxyHandle, ouID); err != nil &&
			!errors.Is(err, gwerr.ErrLLMProxyNotFound) {
			s.logger.Warn("Failed to undeploy proxy during agent deletion",
				"proxyHandle", proxyHandle, "error", err)
			cleanupErrs = append(cleanupErrs, fmt.Sprintf("undeploy proxy %s: %v", proxyHandle, err))
		}

		// Step 4: Delete proxy record.
		if err := s.llmProxyService.Delete(ctx, proxyHandle, ouID, s.llmProxyDeploymentService); err != nil {
			if !errors.Is(err, gwerr.ErrLLMProxyNotFound) {
				s.logger.Warn("Failed to delete proxy record during agent deletion",
					"proxyHandle", proxyHandle, "error", err)
				cleanupErrs = append(cleanupErrs, fmt.Sprintf("delete proxy %s: %v", proxyHandle, err))
			}
		}
	}

	// Step 5: Delete DB record only when all external resources were cleaned up successfully.
	// If any step above failed, return an error so the DB row is preserved and the caller
	// (revokeAgentConfigurations) can report it — the row will be retried on the next
	// agent deletion attempt via the idempotent delete path.
	if len(cleanupErrs) > 0 {
		return fmt.Errorf("external cleanup incomplete for config %s, DB record preserved for retry: %s",
			configUUID, strings.Join(cleanupErrs, "; "))
	}

	if err := s.db.Transaction(func(tx *gorm.DB) error {
		return s.agentConfigRepo.Delete(ctx, tx, configUUID, ouID)
	}); err != nil {
		return fmt.Errorf("failed to delete configuration from DB: %w", err)
	}

	s.logger.Info("Agent configuration deleted for agent deletion",
		"configUUID", configUUID, "configName", existingConfig.Name, "ouID", ouID)

	return nil
}

// Helper methods

// buildConfigResponse builds the full configuration response
func (s *agentConfigurationService) buildConfigResponse(ctx context.Context, config *gwmodels.AgentConfiguration, policy placementPolicy) (*gwmodels.AgentModelConfigResponse, error) {
	// Taken before the response is built, of the configuration as stored, as Update takes it.
	revision := agentConfigRevision(config)
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// if config.TypeID == gwmodels.AgentConfigTypeIDModel && s.models != nil {
	// 	return s.buildModelConfigResponse(ctx, config)
	// }
	// Get environment names
	envs, err := ListEnvironments(ctx, s.ocClient, config.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]string)
	for _, env := range envs {
		envMap[env.ID] = env.Name
	}

	s.logger.Info("Building config response", "configUUID", config.UUID, "envCount", len(envs))

	// Build environment model config map
	envModelConfig := make(map[string]gwmodels.EnvModelConfigResponse)
	for _, mapping := range config.EnvMappings {
		envName := envMap[mapping.EnvironmentUUID.String()]
		// Fall back to UUID if environment was deleted
		if envName == "" {
			envName = mapping.EnvironmentUUID.String()
		}

		var proxyInfo *gwmodels.LLMProxyInfo = nil
		if mapping.LLMProxy != nil {
			providerUUID := mapping.LLMProxy.ProviderUUID.String()
			authName, authIn := llmProxyAPIKeySecurity(mapping.LLMProxy)
			proxyInfo = &gwmodels.LLMProxyInfo{
				ProxyUUID:      gwutil.StrAsStrPointer(mapping.LLMProxy.UUID.String()),
				ProxyName:      gwutil.StrAsStrPointer(mapping.LLMProxy.Handle),
				ProviderUUID:   gwutil.StrAsStrPointer(providerUUID),
				AuthHeaderName: gwutil.StrAsStrPointer(authName),
				AuthIn:         gwutil.StrAsStrPointer(authIn),
				Policies:       mapping.PolicyConfiguration,
				Resilience:     mapping.LLMProxy.Configuration.Resilience,
			}
			if provider, err := s.llmProviderRepo.GetByUUID(ctx, providerUUID, config.OUID); err == nil {
				if provider.Artifact != nil {
					proxyInfo.ProviderName = gwutil.StrAsStrPointer(provider.Artifact.Handle)
				}
				proxyInfo.ProviderPolicies = provider.Configuration.Policies
			}
			if proxyInfo.ProviderName != nil {
				proxyInfo.Routing = routingResponse(*proxyInfo.ProviderName, providerUUID, mapping.LLMProxy.Configuration)
			}

			// Add proxy URL for external agents (subsequent GET calls)
			if policy.external() {
				gateway, err := s.llmProxyGateway(ctx, policy, mapping.LLMProxy.Handle, config.OUID, mapping.EnvironmentUUID)
				if err == nil {
					url := buildPublicProxyURL(gateway, mapping.LLMProxy.Configuration.Context)
					proxyInfo.URL = &url
				}
			}
		}

		envModelConfig[envName] = gwmodels.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}
	for _, mapping := range config.EnvMCPMappings {
		envName := envMap[mapping.EnvironmentUUID.String()]
		if envName == "" {
			envName = mapping.EnvironmentUUID.String()
		}
		var proxyInfo *gwmodels.LLMProxyInfo
		if mapping.MCPProxy != nil {
			proxyName := ""
			if mapping.MCPProxy.Artifact != nil {
				proxyName = mapping.MCPProxy.Artifact.Handle
			}
			if proxyName == "" {
				proxyName = mapping.MCPProxy.Configuration.Name
			}
			proxyInfo = &gwmodels.LLMProxyInfo{
				ProxyUUID:      gwutil.StrAsStrPointer(mapping.ArtifactUUID.String()),
				ProviderName:   gwutil.StrAsStrPointer(proxyName),
				AuthHeaderName: gwutil.StrAsStrPointer(mcpProxyAPIKeyHeaderName(mapping.MCPProxy, mapping.EnvironmentUUID.String())),
			}
			sharedArtifactUUID := s.resolveMCPMappingAPIID(ctx, &mapping, config.OUID)
			if gateway, err := s.mcpArtifactGateway(ctx, policy, mapping.MCPProxy, sharedArtifactUUID, config.OUID, mapping.EnvironmentUUID); err == nil && sharedArtifactUUID != uuid.Nil {
				deployedProxy := buildAgentMCPConfigProxy(config, &mapping, mapping.MCPProxy, envName, config.OUID,
					mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName))
				// User-facing invoke URL in the config response: externally-reachable vhost.
				url := buildMCPProxyURL(gateway, deployedProxy.Configuration)
				proxyInfo.URL = &url
			}
		}
		envModelConfig[envName] = gwmodels.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}

	// Variable rows are stored per-environment but names are config-level — collapse to one entry per key.
	envVars := s.dedupeEnvVariablesByKey(config.UUID, config.EnvVariables)

	return &gwmodels.AgentModelConfigResponse{
		UUID:                 config.UUID.String(),
		Name:                 config.Name,
		Description:          config.Description,
		AgentID:              config.AgentID,
		Type:                 gwmodels.AgentConfigTypeFromID(config.TypeID),
		ProjectName:          config.ProjectName,
		EnvModelConfig:       envModelConfig,
		EnvironmentVariables: envVars,
		CreatedAt:            config.CreatedAt,
		UpdatedAt:            config.UpdatedAt,
		Revision:             revision,
	}, nil
}

// envCredentialKeys returns the keys (environment UUIDs) of the credential map, for safe logging.
func envCredentialKeys(m map[string]envCredentialData) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// buildExternalAgentConfigResponse builds response with one-time credentials for external agents
func (s *agentConfigurationService) buildExternalAgentConfigResponse(
	ctx context.Context,
	config *gwmodels.AgentConfiguration,
	envCredentials map[string]envCredentialData,
) (*gwmodels.AgentModelConfigResponse, error) {
	// Reload configuration with relationships (EnvMappings, LLMProxy, etc.)
	reloadedConfig, err := s.agentConfigRepo.GetByUUID(ctx, config.UUID, config.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to reload configuration: %w", err)
	}
	revision := agentConfigRevision(reloadedConfig)

	s.logger.Info(
		"Building external agent config response",
		"configUUID", config.UUID,
		"envMappingCount", len(reloadedConfig.EnvMappings),
		"envMCPMappingCount", len(reloadedConfig.EnvMCPMappings),
		"envCredentialCount", len(envCredentials),
	)

	// Get environment names
	envs, err := ListEnvironments(ctx, s.ocClient, config.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]string)
	for _, env := range envs {
		envMap[env.ID] = env.Name
	}

	// Build environment model config map WITH credentials
	envModelConfig := make(map[string]gwmodels.EnvModelConfigResponse)
	for _, mapping := range reloadedConfig.EnvMappings {
		envUUID := mapping.EnvironmentUUID.String()
		envName := envMap[envUUID]
		if envName == "" {
			envName = envUUID
		}

		var proxyInfo *gwmodels.LLMProxyInfo
		if mapping.LLMProxy != nil {
			providerUUID := mapping.LLMProxy.ProviderUUID.String()
			authName, authIn := llmProxyAPIKeySecurity(mapping.LLMProxy)
			proxyInfo = &gwmodels.LLMProxyInfo{
				ProxyUUID:      gwutil.StrAsStrPointer(mapping.LLMProxy.UUID.String()),
				ProxyName:      gwutil.StrAsStrPointer(mapping.LLMProxy.Handle),
				ProviderUUID:   gwutil.StrAsStrPointer(providerUUID),
				AuthHeaderName: gwutil.StrAsStrPointer(authName),
				AuthIn:         gwutil.StrAsStrPointer(authIn),
				Policies:       mapping.PolicyConfiguration,
				Resilience:     mapping.LLMProxy.Configuration.Resilience,
			}
			if provider, err := s.llmProviderRepo.GetByUUID(ctx, providerUUID, config.OUID); err == nil {
				if provider.Artifact != nil {
					proxyInfo.ProviderName = gwutil.StrAsStrPointer(provider.Artifact.Handle)
				}
				proxyInfo.ProviderPolicies = provider.Configuration.Policies
			}
			if proxyInfo.ProviderName != nil {
				proxyInfo.Routing = routingResponse(*proxyInfo.ProviderName, providerUUID, mapping.LLMProxy.Configuration)
			}

			// Add credentials for external agents
			if creds, ok := envCredentials[envUUID]; ok {
				proxyInfo.URL = &creds.proxyURL
				proxyInfo.APIKey = &creds.apiKey
				s.logger.Info(
					"Added credentials for external agent",
					"envUUID", envUUID,
					"hasProxyURL", creds.proxyURL != "",
					"hasAPIKey", creds.apiKey != "",
				)
			} else {
				s.logger.Warn(
					"No credentials found for environment",
					"envUUID", envUUID,
					"availableEnvUUIDs", envCredentialKeys(envCredentials),
				)
			}
		}

		envModelConfig[envName] = gwmodels.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}
	for _, mapping := range reloadedConfig.EnvMCPMappings {
		envUUID := mapping.EnvironmentUUID.String()
		envName := envMap[envUUID]
		if envName == "" {
			envName = envUUID
		}

		var proxyInfo *gwmodels.LLMProxyInfo
		if mapping.MCPProxy != nil {
			proxyName := ""
			if mapping.MCPProxy.Artifact != nil {
				proxyName = mapping.MCPProxy.Artifact.Handle
			}
			if proxyName == "" {
				proxyName = mapping.MCPProxy.Configuration.Name
			}
			proxyInfo = &gwmodels.LLMProxyInfo{
				ProxyUUID:      gwutil.StrAsStrPointer(mapping.ArtifactUUID.String()),
				ProviderName:   gwutil.StrAsStrPointer(proxyName),
				AuthHeaderName: gwutil.StrAsStrPointer(mcpProxyAPIKeyHeaderName(mapping.MCPProxy, mapping.EnvironmentUUID.String())),
			}
			sharedArtifactUUID := s.resolveMCPMappingAPIID(ctx, &mapping, config.OUID)
			var gateway *gwmodels.Gateway
			var gwErr error
			if sharedArtifactUUID != uuid.Nil {
				gateway, gwErr = s.mcpArtifactGateway(ctx, externalAgentPolicy, mapping.MCPProxy, sharedArtifactUUID, config.OUID, mapping.EnvironmentUUID)
			} else {
				gwErr = errNoGatewayForEnvironment
			}
			if creds, ok := envCredentials[envUUID]; ok {
				proxyInfo.URL = &creds.proxyURL
				if creds.apiKey != "" {
					proxyInfo.APIKey = &creds.apiKey
				}
				s.logger.Info(
					"Added MCP credentials for external agent",
					"envUUID", envUUID,
					"hasProxyURL", creds.proxyURL != "",
					"hasAPIKey", creds.apiKey != "",
				)
			} else if gwErr == nil {
				deployedProxy := buildAgentMCPConfigProxy(reloadedConfig, &mapping, mapping.MCPProxy, envName, config.OUID,
					mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName))
				// External agent's invoke URL: externally-reachable vhost.
				url := buildMCPProxyURL(gateway, deployedProxy.Configuration)
				proxyInfo.URL = &url
			} else {
				s.logger.Warn(
					"No MCP credentials found for environment",
					"envUUID", envUUID,
					"availableEnvUUIDs", envCredentialKeys(envCredentials),
				)
			}
		}

		envModelConfig[envName] = gwmodels.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}

	// Variable rows are stored per-environment but names are config-level — collapse to one entry per key.
	envVars := s.dedupeEnvVariablesByKey(reloadedConfig.UUID, reloadedConfig.EnvVariables)

	return &gwmodels.AgentModelConfigResponse{
		UUID:                 reloadedConfig.UUID.String(),
		Name:                 reloadedConfig.Name,
		Description:          reloadedConfig.Description,
		AgentID:              reloadedConfig.AgentID,
		Type:                 gwmodels.AgentConfigTypeFromID(reloadedConfig.TypeID),
		ProjectName:          reloadedConfig.ProjectName,
		EnvModelConfig:       envModelConfig,
		EnvironmentVariables: envVars,
		CreatedAt:            reloadedConfig.CreatedAt,
		UpdatedAt:            reloadedConfig.UpdatedAt,
		Revision:             revision,
	}, nil
}
