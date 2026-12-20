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

package gwctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwutil"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modkit/contracts/subplanv1"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
	"github.com/wso2/agent-manager/acp/pkg/logger"
)

// GatewayInternalController defines interface for gateway internal API HTTP handlers
type GatewayInternalController interface {
	GetLLMProvider(w http.ResponseWriter, r *http.Request)
	GetLLMProviderTemplate(w http.ResponseWriter, r *http.Request)
	GetLLMProxy(w http.ResponseWriter, r *http.Request)
	GetMCPProxy(w http.ResponseWriter, r *http.Request)
	GetAgent(w http.ResponseWriter, r *http.Request)
	GetModel(w http.ResponseWriter, r *http.Request)
	GetModelEndpoint(w http.ResponseWriter, r *http.Request)
	GetAPI(w http.ResponseWriter, r *http.Request)
	GetLLMProviderAPIKeys(w http.ResponseWriter, r *http.Request)
	GetModelEndpointAPIKeys(w http.ResponseWriter, r *http.Request)
	GetLLMProxyAPIKeys(w http.ResponseWriter, r *http.Request)
	GetAPIKeys(w http.ResponseWriter, r *http.Request)
	GetAgentAPIKeys(w http.ResponseWriter, r *http.Request)
	GetSubscriptionPlans(w http.ResponseWriter, r *http.Request)
	GetAPISubscriptions(w http.ResponseWriter, r *http.Request)
	GetDeployments(w http.ResponseWriter, r *http.Request)
	FetchDeploymentBatch(w http.ResponseWriter, r *http.Request)
	CheckArtifactsExist(w http.ResponseWriter, r *http.Request)
	GetApplications(w http.ResponseWriter, r *http.Request)
	PushGatewayManifest(w http.ResponseWriter, r *http.Request)
	PushPricing(w http.ResponseWriter, r *http.Request)
	GetBudgets(w http.ResponseWriter, r *http.Request)
	ImportGatewayArtifacts(w http.ResponseWriter, r *http.Request)
	GetSecrets(w http.ResponseWriter, r *http.Request)
	GetSecretValue(w http.ResponseWriter, r *http.Request)
}

type gatewayInternalController struct {
	gatewayService         *gwsvc.PlatformGatewayService
	gatewayInternalService *gwsvc.GatewayInternalAPIService
	apiKeyRepo             gwrepo.APIKeyRepository
	aiApplicationRepo      gwrepo.AIApplicationRepository
	budgetGateways         *gwsvc.BudgetGateways
	pricingService         gwsvc.PricingService
	plans                  *gwsvc.SubscriptionPlans
	subscriptionArtifacts  gwsvc.SubscriptionArtifacts
	importService          *gwsvc.ArtifactImportService
	templateConfigs        *gwsvc.LLMProviderTemplateConfigService
}

// NewGatewayInternalController creates a new gateway internal controller
func NewGatewayInternalController(
	gatewayService *gwsvc.PlatformGatewayService,
	gatewayInternalService *gwsvc.GatewayInternalAPIService,
	apiKeyRepo gwrepo.APIKeyRepository,
	aiApplicationRepo gwrepo.AIApplicationRepository,
	budgetGateways *gwsvc.BudgetGateways,
	pricingService gwsvc.PricingService,
	plans *gwsvc.SubscriptionPlans,
	subscriptionArtifacts gwsvc.SubscriptionArtifacts,
	importService *gwsvc.ArtifactImportService,
	templateConfigs *gwsvc.LLMProviderTemplateConfigService,
) GatewayInternalController {
	return &gatewayInternalController{
		gatewayService:         gatewayService,
		gatewayInternalService: gatewayInternalService,
		apiKeyRepo:             apiKeyRepo,
		aiApplicationRepo:      aiApplicationRepo,
		budgetGateways:         budgetGateways,
		pricingService:         pricingService,
		plans:                  plans,
		subscriptionArtifacts:  subscriptionArtifacts,
		importService:          importService,
		templateConfigs:        templateConfigs,
	}
}

// GetLLMProviderTemplate handles GET /api/internal/v1/llm-provider-templates/{templateHandle}. A gateway fetches it
// on an llmprovidertemplate.created or .updated event (sent when the template or its gateway settings change, and
// before each deploy of a provider on it) and on its full sync. It answers with a ZIP holding one entry,
// llm-provider-template-{handle}.yaml: the organization's own template as an LlmProviderTemplate. The organization
// is the authenticated gateway's; built-in and unknown handles are 404.
func (c *gatewayInternalController) GetLLMProviderTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}
	handle := r.PathValue("templateHandle")
	if handle == "" {
		http.Error(w, "Template handle is required", http.StatusBadRequest)
		return
	}

	manifest, err := c.templateConfigs.Manifest(ctx, identity.OUID, handle)
	if err != nil {
		if errors.Is(err, gwerr.ErrLLMProviderTemplateNotFound) {
			http.Error(w, "LLM provider template not found", http.StatusNotFound)
			return
		}
		log.Error("Failed to get LLM provider template", "templateHandle", handle, "error", err)
		http.Error(w, "Failed to get LLM provider template", http.StatusInternalServerError)
		return
	}
	zipData, err := gwutil.CreateLLMProviderTemplateYamlZip(map[string]string{handle: manifest})
	if err != nil {
		log.Error("Failed to create ZIP file for LLM provider template", "templateHandle", handle, "error", err)
		http.Error(w, "Failed to create LLM provider template package", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"llm-provider-template-%s.zip\"", handle))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipData)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(zipData); err != nil {
		log.Error("Failed to write ZIP response", "templateHandle", handle, "error", err)
	}
}

// GetBudgets handles GET /api/internal/v1/budgets: the control-plane budgets the
// authenticated gateway enforces, in the form budget events carry. The
// gateway calls it on connect, saves newer budgets and drops the control-plane budgets
// not listed.
func (c *gatewayInternalController) GetBudgets(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}
	budgets, err := c.budgetGateways.ForGatewayID(r.Context(), identity.OUID, identity.ID)
	if err != nil {
		if errors.Is(err, gwerr.ErrGatewayNotFound) {
			http.Error(w, "Gateway not found", http.StatusNotFound)
			return
		}
		log.Error("Failed to list budgets for gateway", "gatewayId", identity.ID, "error", err)
		http.Error(w, "Failed to list budgets", http.StatusInternalServerError)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, budgets)
}

// GetLLMProvider handles GET /api/internal/v1/llm-providers/:providerId
func (c *gatewayInternalController) GetLLMProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}

	ouID := identity.OUID
	gatewayID := identity.ID
	providerID := r.PathValue("providerId")
	if providerID == "" {
		http.Error(w, "Provider ID is required", http.StatusBadRequest)
		return
	}

	provider, err := c.gatewayInternalService.GetActiveLLMProviderDeploymentByGateway(ctx, providerID, ouID, gatewayID)
	if err != nil {
		if errors.Is(err, gwerr.ErrDeploymentNotActive) {
			http.Error(w, "No active deployment found for this LLM provider on this gateway", http.StatusNotFound)
			return
		}
		if errors.Is(err, gwerr.ErrLLMProviderNotFound) {
			http.Error(w, "LLM provider not found", http.StatusNotFound)
			return
		}
		log.Error("Failed to get LLM provider", "error", err)
		http.Error(w, "Failed to get LLM provider", http.StatusInternalServerError)
		return
	}

	// Create ZIP file from LLM provider YAML file
	zipData, err := gwutil.CreateLLMProviderYamlZip(provider)
	if err != nil {
		log.Error("Failed to create ZIP file for LLM provider", "providerID", providerID, "error", err)
		http.Error(w, "Failed to create LLM provider package", http.StatusInternalServerError)
		return
	}

	// Set headers for ZIP file download
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"llm-provider-%s.zip\"", providerID))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipData)))

	// Return ZIP file
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(zipData); err != nil {
		log.Error("Failed to write ZIP response", "providerID", providerID, "error", err)
	}
}

// GetLLMProxy handles GET /api/internal/v1/llm-proxies/:proxyId
func (c *gatewayInternalController) GetLLMProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}

	ouID := identity.OUID
	gatewayID := identity.ID
	proxyID := r.PathValue("proxyId")
	if proxyID == "" {
		http.Error(w, "Proxy ID is required", http.StatusBadRequest)
		return
	}

	proxy, err := c.gatewayInternalService.GetActiveLLMProxyDeploymentByGateway(ctx, proxyID, ouID, gatewayID)
	if err != nil {
		if errors.Is(err, gwerr.ErrDeploymentNotActive) {
			http.Error(w, "No active deployment found for this LLM proxy on this gateway", http.StatusNotFound)
			return
		}
		if errors.Is(err, gwerr.ErrLLMProxyNotFound) {
			http.Error(w, "LLM proxy not found", http.StatusNotFound)
			return
		}
		log.Error("Failed to get LLM proxy", "error", err)
		http.Error(w, "Failed to get LLM proxy", http.StatusInternalServerError)
		return
	}

	// Create ZIP file from LLM proxy YAML file
	zipData, err := gwutil.CreateLLMProxyYamlZip(proxy)
	if err != nil {
		log.Error("Failed to create ZIP file for LLM proxy", "proxyID", proxyID, "error", err)
		http.Error(w, "Failed to create LLM proxy package", http.StatusInternalServerError)
		return
	}

	// Set headers for ZIP file download
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"llm-proxy-%s.zip\"", proxyID))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipData)))

	// Return ZIP file
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(zipData); err != nil {
		log.Error("Failed to write ZIP response", "proxyID", proxyID, "error", err)
	}
}

// GetMCPProxy handles GET /api/internal/v1/mcp-proxies/:proxyId
func (c *gatewayInternalController) GetMCPProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}

	ouID := identity.OUID
	gatewayID := identity.ID
	proxyID := r.PathValue("proxyId")
	if proxyID == "" {
		http.Error(w, "Proxy ID is required", http.StatusBadRequest)
		return
	}
	if _, err := uuid.Parse(proxyID); err != nil {
		http.Error(w, "MCP proxy ID must be an artifact UUID", http.StatusBadRequest)
		return
	}

	proxy, err := c.gatewayInternalService.GetActiveMCPProxyDeploymentByGateway(ctx, proxyID, ouID, gatewayID)
	if err != nil {
		if errors.Is(err, gwerr.ErrMCPProxyNotFound) {
			http.Error(w, "MCP proxy not found", http.StatusNotFound)
			return
		}
		log.Error("Failed to get MCP proxy", "error", err)
		http.Error(w, "Failed to get MCP proxy", http.StatusInternalServerError)
		return
	}

	zipData, err := gwutil.CreateMCPProxyYamlZip(proxy)
	if err != nil {
		log.Error("Failed to create ZIP file for MCP proxy", "proxyID", proxyID, "error", err)
		http.Error(w, "Failed to create MCP proxy package", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"mcp-proxy-%s.zip\"", proxyID))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipData)))

	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(zipData); err != nil {
		log.Error("Failed to write ZIP response", "proxyID", proxyID, "error", err)
	}
}

// GetAgent handles GET /api/internal/v1/agents/:agentId
//
// The gateway calls this after an agent.deployed event, so the response must be
// a ZIP containing the Agent YAML — see CreateAgentYamlZip.
func (c *gatewayInternalController) GetAgent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}

	ouID := identity.OUID
	gatewayID := identity.ID
	agentID := r.PathValue("agentId")
	if agentID == "" {
		http.Error(w, "Agent ID is required", http.StatusBadRequest)
		return
	}
	if _, err := uuid.Parse(agentID); err != nil {
		http.Error(w, "Agent ID must be an artifact UUID", http.StatusBadRequest)
		return
	}

	agent, err := c.gatewayInternalService.GetActiveAgentDeploymentByGateway(ctx, agentID, ouID, gatewayID)
	if err != nil {
		if errors.Is(err, gwerr.ErrAgentArtifactNotFound) {
			http.Error(w, "No active deployment found for this agent on this gateway", http.StatusNotFound)
			return
		}
		log.Error("Failed to get agent", "error", err)
		http.Error(w, "Failed to get agent", http.StatusInternalServerError)
		return
	}

	zipData, err := gwutil.CreateAgentYamlZip(agent)
	if err != nil {
		log.Error("Failed to create ZIP file for agent", "agentID", agentID, "error", err)
		http.Error(w, "Failed to create agent package", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"agent-%s.zip\"", agentID))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipData)))

	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(zipData); err != nil {
		log.Error("Failed to write ZIP response", "agentID", agentID, "error", err)
	}
}

// GetAPI handles GET /api/internal/v1/apis/:apiId
//
// The gateway calls this after an api.deployed event for a REST agent, so the response must be a ZIP containing
// the RestApi YAML — see CreateAPIYamlZip.
func (c *gatewayInternalController) GetAPI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}

	apiID := r.PathValue("apiId")
	if apiID == "" {
		http.Error(w, "API ID is required", http.StatusBadRequest)
		return
	}
	if _, err := uuid.Parse(apiID); err != nil {
		http.Error(w, "API ID must be an artifact UUID", http.StatusBadRequest)
		return
	}

	api, err := c.gatewayInternalService.GetActiveRestAPIDeploymentByGateway(ctx, apiID, identity.OUID, identity.ID)
	if err != nil {
		if errors.Is(err, gwerr.ErrAPINotFound) {
			http.Error(w, "No active deployment found for this API on this gateway", http.StatusNotFound)
			return
		}
		log.Error("Failed to get API", "error", err)
		http.Error(w, "Failed to get API", http.StatusInternalServerError)
		return
	}

	zipData, err := gwutil.CreateAPIYamlZip(api)
	if err != nil {
		log.Error("Failed to create ZIP file for API", "apiID", apiID, "error", err)
		http.Error(w, "Failed to create API package", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"api-%s.zip\"", apiID))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipData)))

	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(zipData); err != nil {
		log.Error("Failed to write ZIP response", "apiID", apiID, "error", err)
	}
}

// GetLLMProviderAPIKeys handles GET /api/internal/v1/llm-providers/api-keys
func (c *gatewayInternalController) GetLLMProviderAPIKeys(w http.ResponseWriter, r *http.Request) {
	c.getAPIKeysByKinds(w, r, gwmodels.KindLLMProvider)
}

// GetModelEndpointAPIKeys handles GET /api/internal/v1/model-endpoints/api-keys: every model endpoint key of the
// gateway's organization, the built-in endpoint's included once a gateway has pushed it.
func (c *gatewayInternalController) GetModelEndpointAPIKeys(w http.ResponseWriter, r *http.Request) {
	c.getAPIKeysByKinds(w, r, gwmodels.KindModelEndpoint)
}

// GetModel handles GET /api/internal/v1/models/{modelId}: the gateway fetches the Model after a model.deployed
// event, as a ZIP holding its YAML.
func (c *gatewayInternalController) GetModel(w http.ResponseWriter, r *http.Request) {
	c.serveModelKind(w, r, "model", r.PathValue("modelId"), gwerr.ErrModelNotFound,
		c.gatewayInternalService.GetActiveModelDeploymentByGateway, gwutil.CreateModelYamlZip)
}

// GetModelEndpoint handles GET /api/internal/v1/model-endpoints/{endpointId}: the gateway fetches the endpoint after
// a modelendpoint.deployed event, as a ZIP holding its YAML.
func (c *gatewayInternalController) GetModelEndpoint(w http.ResponseWriter, r *http.Request) {
	c.serveModelKind(w, r, "model-endpoint", r.PathValue("endpointId"), gwerr.ErrModelEndpointNotFound,
		c.gatewayInternalService.GetActiveModelEndpointDeploymentByGateway, gwutil.CreateModelEndpointYamlZip)
}

// serveModelKind writes the artifact's deployment pulled on the calling gateway as a ZIP of its YAML.
func (c *gatewayInternalController) serveModelKind(
	w http.ResponseWriter, r *http.Request, noun, id string, notFound error,
	get func(ctx context.Context, id, ouID, gatewayID string) (map[string]string, error),
	zipOf func(map[string]string) ([]byte, error),
) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}
	if _, err := uuid.Parse(id); err != nil {
		http.Error(w, "The "+noun+" ID must be an artifact UUID", http.StatusBadRequest)
		return
	}
	content, err := get(ctx, id, identity.OUID, identity.ID)
	if err != nil {
		if errors.Is(err, notFound) {
			http.Error(w, "No active deployment found for this "+noun+" on this gateway", http.StatusNotFound)
			return
		}
		log.Error("Failed to get the "+noun+" deployment", "id", id, "error", err)
		http.Error(w, "Failed to get the "+noun, http.StatusInternalServerError)
		return
	}
	zipData, err := zipOf(content)
	if err != nil {
		log.Error("Failed to create the "+noun+" ZIP", "id", id, "error", err)
		http.Error(w, "Failed to create the "+noun+" package", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-%s.zip\"", noun, id))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipData)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(zipData); err != nil {
		log.Error("Failed to write the "+noun+" ZIP", "id", id, "error", err)
	}
}

// GetLLMProxyAPIKeys handles GET /api/internal/v1/llm-proxies/api-keys
func (c *gatewayInternalController) GetLLMProxyAPIKeys(w http.ResponseWriter, r *http.Request) {
	c.getAPIKeysByKinds(w, r, gwmodels.KindLLMProxy, gwmodels.KindMCPProxy, gwmodels.KindMCPMapping)
}

// GetAPIKeys handles GET /api/internal/v1/apis/api-keys: the keys of both agent artifact kinds, as gateways that
// sync every agent key from this one route expect.
func (c *gatewayInternalController) GetAPIKeys(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}
	c.getAgentAPIKeys(w, r, identity, gwmodels.AgentArtifactKinds)
}

// GetAgentAPIKeys handles GET /api/internal/v1/agents/api-keys: the A2A agents' keys, which the gateway syncs per
// kind on connect beside the RestApi keys of /apis/api-keys.
func (c *gatewayInternalController) GetAgentAPIKeys(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}
	c.getAgentAPIKeys(w, r, identity, []string{gwmodels.KindAgent})
}

// getAgentAPIKeys serves the keys of the given agent artifact kinds. Agent API keys are environment-scoped: only
// keys for environments assigned to this gateway are returned, so the gateway controller doesn't try to load API
// configurations that belong to a different environment's data plane.
func (c *gatewayInternalController) getAgentAPIKeys(
	w http.ResponseWriter, r *http.Request, identity gatewayIdentity, kinds []string,
) {
	log := logger.GetLogger(r.Context())

	mappings, err := c.gatewayService.GetGatewayEnvironmentMappings(identity.ID)
	if err != nil {
		log.Error("Failed to get gateway environment mappings", "gatewayID", identity.ID, "error", err)
		http.Error(w, "Failed to list API keys", http.StatusInternalServerError)
		return
	}
	envUUIDs := make([]string, 0, len(mappings))
	for _, m := range mappings {
		envUUIDs = append(envUUIDs, m.EnvironmentUUID.String())
	}
	keys, err := c.apiKeyRepo.ListByArtifactKindAndEnvs(identity.OUID, kinds, envUUIDs)
	if err != nil {
		log.Error("Failed to list API keys", "kinds", kinds, "error", err)
		http.Error(w, "Failed to list API keys", http.StatusInternalServerError)
		return
	}
	writeAPIKeys(w, keys)
}

// controlPlaneAPIKeyResponse matches the structure expected by the gateway controller's bulk-sync
type controlPlaneAPIKeyResponse struct {
	ETag         string            `json:"etag"`
	UUID         string            `json:"uuid"`
	Name         string            `json:"name"`
	MaskedAPIKey string            `json:"maskedApiKey"`
	APIKeyHashes map[string]string `json:"apiKeyHashes"`
	ArtifactUUID string            `json:"artifactUuid"`
	Status       string            `json:"status"`
	CreatedAt    string            `json:"createdAt"`
	UpdatedAt    string            `json:"updatedAt"`
	ExpiresAt    *string           `json:"expiresAt,omitempty"`
	Source       string            `json:"source"`
}

func (c *gatewayInternalController) getAPIKeysByKinds(w http.ResponseWriter, r *http.Request, kinds ...string) {
	log := logger.GetLogger(r.Context())

	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}

	keys := make([]gwmodels.StoredAPIKey, 0)
	for _, kind := range kinds {
		kindKeys, err := c.apiKeyRepo.ListByArtifactKind(identity.OUID, kind)
		if err != nil {
			log.Error("Failed to list API keys", "kind", kind, "error", err)
			http.Error(w, "Failed to list API keys", http.StatusInternalServerError)
			return
		}
		keys = append(keys, kindKeys...)
	}
	writeAPIKeys(w, keys)
}

func writeAPIKeys(w http.ResponseWriter, keys []gwmodels.StoredAPIKey) {
	result := make([]controlPlaneAPIKeyResponse, 0, len(keys))
	for _, k := range keys {
		resp := controlPlaneAPIKeyResponse{
			UUID:         k.UUID.String(),
			Name:         k.Name,
			MaskedAPIKey: k.MaskedAPIKey,
			APIKeyHashes: map[string]string{"sha256": k.APIKeyHash},
			ArtifactUUID: k.ArtifactUUID.String(),
			Status:       k.Status,
			CreatedAt:    k.CreatedAt.UTC().Format(time.RFC3339),
			UpdatedAt:    k.UpdatedAt.UTC().Format(time.RFC3339),
			Source:       "external",
		}
		if k.ExpiresAt != nil {
			exp := k.ExpiresAt.UTC().Format(time.RFC3339)
			resp.ExpiresAt = &exp
		}
		result = append(result, resp)
	}

	httpx.WriteSuccessResponse(w, http.StatusOK, result)
}

// gatewaySubscriptionPlan is a subscription plan as a gateway pulls it: the shape of the
// subscriptionPlan.* events, with its dates. The conditions are the plan; the single throttle limit is
// for gateways that read only that.
type gatewaySubscriptionPlan struct {
	ID                 string                `json:"id"`
	Handle             string                `json:"handle"`
	PlanName           string                `json:"planName"`
	BillingPlan        string                `json:"billingPlan,omitempty"`
	StopOnQuotaReach   bool                  `json:"stopOnQuotaReach"`
	ThrottleLimitCount *int                  `json:"throttleLimitCount,omitempty"`
	ThrottleLimitUnit  string                `json:"throttleLimitUnit,omitempty"`
	ExpiryTime         *time.Time            `json:"expiryTime,omitempty"`
	Status             string                `json:"status"`
	Conditions         []subplanv1.Condition `json:"conditions,omitempty"`
	CreatedAt          time.Time             `json:"createdAt"`
	UpdatedAt          time.Time             `json:"updatedAt"`
}

// GetSubscriptionPlans handles GET /api/internal/v1/subscription-plans: the subscription plans of the
// authenticated gateway's organization that a subscription to one of its deployed MCP proxies is on, which
// the gateway syncs when it connects (it removes the plans it has that are not listed). A plan reaches the
// gateways with its subscriptions only (gwsvc.SubscriptionChangeHandler). Plans come from the module that
// owns them ("subscription.plans/v1"); without it the list is empty.
func (c *gatewayInternalController) GetSubscriptionPlans(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}
	out := []gatewaySubscriptionPlan{}
	if source, ok := c.plans.Source(); ok {
		plans, err := source.ListPlans(r.Context(), identity.OUID)
		if err == nil {
			plans, err = gwsvc.SubscribedPlans(r.Context(), source, c.subscriptionArtifacts, identity.OUID, plans)
		}
		if err != nil {
			logger.GetLogger(r.Context()).Error("Failed to list subscription plans for a gateway",
				"orgId", identity.OUID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to get subscription plans")
			return
		}
		for _, p := range plans {
			out = append(out, gatewaySubscriptionPlan{
				ID: p.ID, Handle: p.Handle, PlanName: p.Name, BillingPlan: "free",
				StopOnQuotaReach: p.StopOnQuotaReach, ThrottleLimitCount: p.ThrottleLimitCount,
				ThrottleLimitUnit: p.ThrottleLimitUnit, ExpiryTime: p.ExpiryTime, Status: p.Status,
				Conditions: p.Conditions, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
			})
		}
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// GetAPISubscriptions handles GET /api/internal/v1/apis/{apiId}/subscriptions: the subscriptions to one artifact
// (an MCP proxy), with their keys, which the gateway syncs for each MCP proxy it holds when it connects (it
// removes the ones not listed). Subscriptions come from the module that owns plans ("subscription.plans/v1");
// without it, or for an artifact that takes no subscriptions, the list is empty.
func (c *gatewayInternalController) GetAPISubscriptions(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}
	log := logger.GetLogger(r.Context())
	apiID := r.PathValue("apiId")
	out := []gwsvc.GatewaySubscription{}
	kind, handle, found, err := c.subscriptionArtifacts.ProxyOf(r.Context(), identity.OUID, apiID)
	if err != nil {
		log.Error("Failed to find the MCP proxy of an artifact", "apiId", apiID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to get subscriptions")
		return
	}
	source, ok := c.plans.Source()
	if ok && found {
		subs, err := source.ListSubscriptions(r.Context(), identity.OUID, kind, handle)
		if err != nil {
			log.Error("Failed to list subscriptions for a gateway", "apiId", apiID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to get subscriptions")
			return
		}
		for _, s := range subs {
			out = append(out, gwsvc.ToGatewaySubscription(apiID, s))
		}
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// gatewayApplicationResponse is the bulk-sync response format for AI applications.
// Mappings lists the API key UUIDs bound to the application so the gateway can
// rebuild application→API-key bindings on reconnect without a separate request.
type gatewayApplicationResponse struct {
	ApplicationID   string                              `json:"applicationId"`
	ApplicationUUID string                              `json:"applicationUuid"`
	ApplicationName string                              `json:"applicationName"`
	ApplicationType string                              `json:"applicationType"`
	Mappings        []gwmodels.ApplicationAPIKeyMapping `json:"mappings"`
	CreatedAt       time.Time                           `json:"createdAt"`
	UpdatedAt       time.Time                           `json:"updatedAt"`
}

// GetApplications handles GET /api/internal/v1/applications
// Returns all AI application records for the authenticated gateway's organization so
// the gateway-controller can bulk-sync application-to-API-key bindings on reconnect.
func (c *gatewayInternalController) GetApplications(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}

	apps, err := c.aiApplicationRepo.ListByOrg(ctx, identity.OUID)
	if err != nil {
		log.Error("Failed to list AI applications", "error", err)
		http.Error(w, "Failed to list applications", http.StatusInternalServerError)
		return
	}

	result := make([]gatewayApplicationResponse, 0, len(apps))
	for _, app := range apps {
		keys, err := c.apiKeyRepo.ListByApplicationUUID(app.UUID.String())
		if err != nil {
			log.Error("Failed to list API keys for application", "applicationUUID", app.UUID, "error", err)
			http.Error(w, "Failed to list application key bindings", http.StatusInternalServerError)
			return
		}
		mappings := make([]gwmodels.ApplicationAPIKeyMapping, 0, len(keys))
		for _, k := range keys {
			mappings = append(mappings, gwmodels.ApplicationAPIKeyMapping{APIKeyUUID: k.UUID.String()})
		}
		result = append(result, gatewayApplicationResponse{
			ApplicationID:   app.Handle,
			ApplicationUUID: app.UUID.String(),
			ApplicationName: app.Name,
			ApplicationType: "ai-agent",
			Mappings:        mappings,
			CreatedAt:       app.CreatedAt,
			UpdatedAt:       app.UpdatedAt,
		})
	}

	httpx.WriteSuccessResponse(w, http.StatusOK, result)
}

// maxGatewayManifestBytes bounds a pushed policy manifest, which is cached until the gateway's next connect.
const maxGatewayManifestBytes = 8 << 20

// decodeGatewayManifest reads a pushed policy manifest, answering 413 for a body over maxGatewayManifestBytes and 400
// for one it can't read.
func decodeGatewayManifest(w http.ResponseWriter, r *http.Request) (map[string]interface{}, bool) {
	var manifest map[string]interface{}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxGatewayManifestBytes)).Decode(&manifest)
	if err == nil {
		return manifest, true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "Gateway manifest is too large", http.StatusRequestEntityTooLarge)
	} else {
		http.Error(w, "Invalid gateway manifest", http.StatusBadRequest)
	}
	return nil, false
}

// PushGatewayManifest handles POST /api/internal/v1/gateways/{gatewayId}/manifest
// Receives the gateway's installed policy manifest.
func (c *gatewayInternalController) PushGatewayManifest(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	gatewayID := r.PathValue("gatewayId")
	if gatewayID == "" {
		http.Error(w, "Gateway ID is required", http.StatusBadRequest)
		return
	}

	identity, ok := c.authenticateGateway(w, r, "push-manifest")
	if !ok {
		return
	}
	if identity.ID != gatewayID {
		// A gateway presenting a valid key for a different gateway. Recorded
		// separately from a bad key: it is a valid credential used out of
		// scope, which is a stronger signal than an invalid one.
		log.Warn("Gateway manifest token does not match gateway", "gatewayId", gatewayID, "tokenGatewayId", identity.ID)
		recordGatewayAuthFailure(r, "gateway-id-mismatch", identity.ID)
		http.Error(w, "Gateway token does not match gateway ID", http.StatusForbidden)
		return
	}

	manifest, ok := decodeGatewayManifest(w, r)
	if !ok {
		log.Warn("Refused gateway manifest", "gatewayId", gatewayID)
		return
	}

	// The only mutating route on the internal server: it replaces the policy
	// manifest the gateway reports as installed. Recorded after the fact — the
	// gateway is a machine client that retries, so refusing the push when the
	// trail is unavailable would leave the mirror stale for no gain.
	err := c.gatewayService.SaveGatewayPolicyManifest(r.Context(), gatewayID, manifest)
	modkit.AuditResource(r.Context(), gwaudit.ResourceGateway, gatewayID, "")
	modkit.AuditDetail(r.Context(), "policyCount", len(manifest))
	if err != nil {
		if errors.Is(err, gwerr.ErrGatewayNotFound) {
			http.Error(w, "Gateway not found", http.StatusNotFound)
			return
		}
		log.Error("Failed to store gateway manifest", "gatewayId", gatewayID, "error", err)
		http.Error(w, "Failed to store gateway manifest", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
