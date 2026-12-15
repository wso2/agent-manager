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

package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// GatewayInternalController defines interface for gateway internal API HTTP handlers
type GatewayInternalController interface {
	GetLLMProvider(w http.ResponseWriter, r *http.Request)
	GetLLMProxy(w http.ResponseWriter, r *http.Request)
	GetMCPProxy(w http.ResponseWriter, r *http.Request)
	GetAgent(w http.ResponseWriter, r *http.Request)
	GetAPI(w http.ResponseWriter, r *http.Request)
	GetLLMProviderAPIKeys(w http.ResponseWriter, r *http.Request)
	GetLLMProxyAPIKeys(w http.ResponseWriter, r *http.Request)
	GetAPIKeys(w http.ResponseWriter, r *http.Request)
	GetSubscriptionPlans(w http.ResponseWriter, r *http.Request)
	GetDeployments(w http.ResponseWriter, r *http.Request)
	FetchDeploymentBatch(w http.ResponseWriter, r *http.Request)
	CheckArtifactsExist(w http.ResponseWriter, r *http.Request)
	GetApplications(w http.ResponseWriter, r *http.Request)
	PushGatewayManifest(w http.ResponseWriter, r *http.Request)
	GetBudgets(w http.ResponseWriter, r *http.Request)
	PushPricing(w http.ResponseWriter, r *http.Request)
}

type gatewayInternalController struct {
	gatewayService         *services.PlatformGatewayService
	gatewayInternalService *services.GatewayInternalAPIService
	apiKeyRepo             repositories.APIKeyRepository
	aiApplicationRepo      repositories.AIApplicationRepository
	budgetGateways         services.BudgetGatewayService
	pricing                services.PricingService
}

// NewGatewayInternalController creates a new gateway internal controller
func NewGatewayInternalController(
	gatewayService *services.PlatformGatewayService,
	gatewayInternalService *services.GatewayInternalAPIService,
	apiKeyRepo repositories.APIKeyRepository,
	aiApplicationRepo repositories.AIApplicationRepository,
	budgetGateways services.BudgetGatewayService,
	pricing services.PricingService,
) GatewayInternalController {
	return &gatewayInternalController{
		gatewayService:         gatewayService,
		gatewayInternalService: gatewayInternalService,
		apiKeyRepo:             apiKeyRepo,
		aiApplicationRepo:      aiApplicationRepo,
		budgetGateways:         budgetGateways,
		pricing:                pricing,
	}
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
		if errors.Is(err, utils.ErrDeploymentNotActive) {
			http.Error(w, "No active deployment found for this LLM provider on this gateway", http.StatusNotFound)
			return
		}
		if errors.Is(err, utils.ErrLLMProviderNotFound) {
			http.Error(w, "LLM provider not found", http.StatusNotFound)
			return
		}
		log.Error("Failed to get LLM provider", "error", err)
		http.Error(w, "Failed to get LLM provider", http.StatusInternalServerError)
		return
	}

	// Create ZIP file from LLM provider YAML file
	zipData, err := utils.CreateLLMProviderYamlZip(provider)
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
		if errors.Is(err, utils.ErrDeploymentNotActive) {
			http.Error(w, "No active deployment found for this LLM proxy on this gateway", http.StatusNotFound)
			return
		}
		if errors.Is(err, utils.ErrLLMProxyNotFound) {
			http.Error(w, "LLM proxy not found", http.StatusNotFound)
			return
		}
		log.Error("Failed to get LLM proxy", "error", err)
		http.Error(w, "Failed to get LLM proxy", http.StatusInternalServerError)
		return
	}

	// Create ZIP file from LLM proxy YAML file
	zipData, err := utils.CreateLLMProxyYamlZip(proxy)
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
		if errors.Is(err, utils.ErrMCPProxyNotFound) {
			http.Error(w, "MCP proxy not found", http.StatusNotFound)
			return
		}
		log.Error("Failed to get MCP proxy", "error", err)
		http.Error(w, "Failed to get MCP proxy", http.StatusInternalServerError)
		return
	}

	zipData, err := utils.CreateMCPProxyYamlZip(proxy)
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
		if errors.Is(err, utils.ErrAgentArtifactNotFound) {
			http.Error(w, "No active deployment found for this agent on this gateway", http.StatusNotFound)
			return
		}
		log.Error("Failed to get agent", "error", err)
		http.Error(w, "Failed to get agent", http.StatusInternalServerError)
		return
	}

	zipData, err := utils.CreateAgentYamlZip(agent)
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
		if errors.Is(err, utils.ErrAPINotFound) {
			http.Error(w, "No active deployment found for this API on this gateway", http.StatusNotFound)
			return
		}
		log.Error("Failed to get API", "error", err)
		http.Error(w, "Failed to get API", http.StatusInternalServerError)
		return
	}

	zipData, err := utils.CreateAPIYamlZip(api)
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
	c.getAPIKeysByKinds(w, r, models.KindLLMProvider)
}

// GetLLMProxyAPIKeys handles GET /api/internal/v1/llm-proxies/api-keys
func (c *gatewayInternalController) GetLLMProxyAPIKeys(w http.ResponseWriter, r *http.Request) {
	c.getAPIKeysByKinds(w, r, models.KindLLMProxy, models.KindMCPProxy, models.KindMCPMapping)
}

// GetAPIKeys handles GET /api/internal/v1/apis/api-keys
func (c *gatewayInternalController) GetAPIKeys(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}
	c.getAgentAPIKeys(w, r, identity)
}

// getAgentAPIKeys serves the keys of both agent artifact kinds. Agent API keys are environment-scoped: only keys
// for environments assigned to this gateway are returned, so the gateway controller doesn't try to load API
// configurations that belong to a different environment's data plane.
func (c *gatewayInternalController) getAgentAPIKeys(w http.ResponseWriter, r *http.Request, identity gatewayIdentity) {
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
	keys, err := c.apiKeyRepo.ListByArtifactKindAndEnvs(identity.OUID, models.AgentArtifactKinds, envUUIDs)
	if err != nil {
		log.Error("Failed to list API keys", "kinds", models.AgentArtifactKinds, "error", err)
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

	keys := make([]models.StoredAPIKey, 0)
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

func writeAPIKeys(w http.ResponseWriter, keys []models.StoredAPIKey) {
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

	utils.WriteSuccessResponse(w, http.StatusOK, result)
}

// GetSubscriptionPlans handles GET /api/internal/v1/subscription-plans
// Returns subscription plans for the authenticated gateway's organization.
// Currently returns an empty list as subscription-based rate limiting is not used.
func (c *gatewayInternalController) GetSubscriptionPlans(w http.ResponseWriter, r *http.Request) {
	if _, ok := c.authenticateGateway(w, r, "internal-read"); !ok {
		return
	}

	utils.WriteSuccessResponse(w, http.StatusOK, []struct{}{})
}

// gatewayApplicationResponse is the bulk-sync response format for AI applications.
// Mappings lists the API key UUIDs bound to the application so the gateway can
// rebuild application→API-key bindings on reconnect without a separate request.
type gatewayApplicationResponse struct {
	ApplicationID   string                            `json:"applicationId"`
	ApplicationUUID string                            `json:"applicationUuid"`
	ApplicationName string                            `json:"applicationName"`
	ApplicationType string                            `json:"applicationType"`
	Mappings        []models.ApplicationAPIKeyMapping `json:"mappings"`
	CreatedAt       time.Time                         `json:"createdAt"`
	UpdatedAt       time.Time                         `json:"updatedAt"`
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
		mappings := make([]models.ApplicationAPIKeyMapping, 0, len(keys))
		for _, k := range keys {
			mappings = append(mappings, models.ApplicationAPIKeyMapping{APIKeyUUID: k.UUID.String()})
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

	utils.WriteSuccessResponse(w, http.StatusOK, result)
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
	audit.Record(
		r.Context(), audit.ActionGatewayPushManifest,
		audit.Org(identity.OUID),
		audit.Resource(audit.ResourceGateway, gatewayID),
		audit.SurfaceOpt(audit.SurfaceInternal),
		audit.Actor(audit.ActorGateway, gatewayID, ""),
		audit.AuthMethod("api-key"),
		audit.Detail("policyCount", len(manifest)),
		audit.Result(err),
	)
	if err != nil {
		if errors.Is(err, utils.ErrGatewayNotFound) {
			http.Error(w, "Gateway not found", http.StatusNotFound)
			return
		}
		log.Error("Failed to store gateway manifest", "gatewayId", gatewayID, "error", err)
		http.Error(w, "Failed to store gateway manifest", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// GetBudgets handles GET /api/internal/v1/budgets: the control-plane budgets the authenticated
// gateway enforces, in the form budget events carry. A gateway reads them when it connects, keeps
// the copies with the newer updatedAt and drops the control-plane budgets not listed. A gateway
// that is not an egress gateway gets an empty list.
func (c *gatewayInternalController) GetBudgets(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticateGateway(w, r, "internal-read")
	if !ok {
		return
	}
	c.getBudgets(w, r, identity)
}

func (c *gatewayInternalController) getBudgets(w http.ResponseWriter, r *http.Request, identity gatewayIdentity) {
	budgets, err := c.budgetGateways.ForGateway(r.Context(), identity.OUID, identity.ID)
	if err != nil {
		if errors.Is(err, utils.ErrGatewayNotFound) {
			http.Error(w, "Gateway not found", http.StatusNotFound)
			return
		}
		logger.GetLogger(r.Context()).Error("Failed to list budgets for gateway", "gatewayId", identity.ID, "error", err)
		http.Error(w, "Failed to list budgets", http.StatusInternalServerError)
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, budgets)
}

// PushPricing handles POST /api/internal/v1/gateways/{gatewayId}/pricing. A gateway sends its model
// price file after it connects; its organization's catalog takes it: new models are added and
// changed prices replace the stored ones, so the last push wins.
func (c *gatewayInternalController) PushPricing(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticateGatewayPush(w, r, "push-pricing")
	if !ok {
		return
	}
	c.pushPricing(w, r, identity)
}

func (c *gatewayInternalController) pushPricing(w http.ResponseWriter, r *http.Request, identity gatewayIdentity) {
	log := logger.GetLogger(r.Context())
	record := func(saved services.PricingSaved, err error) {
		audit.Record(
			r.Context(), audit.ActionGatewayPushPricing,
			audit.Org(identity.OUID),
			audit.Resource(audit.ResourceGateway, identity.ID),
			audit.SurfaceOpt(audit.SurfaceInternal),
			audit.Actor(audit.ActorGateway, identity.ID, ""),
			audit.AuthMethod("api-key"),
			audit.Detail("modelCount", saved.Sent),
			audit.Detail("addedCount", saved.Added),
			audit.Detail("updatedCount", saved.Updated),
			audit.Result(err),
		)
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, services.PricingMaxBodyBytes))
	if err != nil {
		// A refused push is recorded too.
		record(services.PricingSaved{}, err)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Gateway pricing is too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "Invalid gateway pricing", http.StatusBadRequest)
		}
		log.Warn("Refused gateway pricing", "gatewayId", identity.ID)
		return
	}

	saved, err := c.pricing.Save(r.Context(), identity.OUID, body)
	record(saved, err)
	if err != nil {
		if errors.Is(err, utils.ErrInvalidPricing) {
			log.Warn("Refused gateway pricing", "gatewayId", identity.ID, "reason", err.Error())
			utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, err.Error(), "", utils.ErrCodeInvalidPricing)
			return
		}
		log.Error("Failed to store gateway pricing", "gatewayId", identity.ID, "error", err)
		http.Error(w, "Failed to store gateway pricing", http.StatusInternalServerError)
		return
	}
	log.Info("Stored gateway pricing", "gatewayId", identity.ID, "models", saved.Sent, "skipped", saved.Skipped,
		"added", saved.Added, "updated", saved.Updated)
	w.WriteHeader(http.StatusNoContent)
}

// authenticateGatewayPush authenticates a gateway's push to /gateways/{gatewayId}/..., which must be
// for the gateway the key belongs to. A valid key used for another gateway is recorded apart from an
// invalid one: it is a stronger signal.
func (c *gatewayInternalController) authenticateGatewayPush(
	w http.ResponseWriter, r *http.Request, operation string,
) (gatewayIdentity, bool) {
	gatewayID := r.PathValue("gatewayId")
	if gatewayID == "" {
		http.Error(w, "Gateway ID is required", http.StatusBadRequest)
		return gatewayIdentity{}, false
	}
	identity, ok := c.authenticateGateway(w, r, operation)
	if !ok {
		return gatewayIdentity{}, false
	}
	if identity.ID != gatewayID {
		logger.GetLogger(r.Context()).Warn("Gateway token does not match gateway",
			"operation", operation, "gatewayId", utils.SanitizeForLog(gatewayID), "tokenGatewayId", identity.ID)
		recordGatewayAuthFailure(r, "gateway-id-mismatch", identity.ID)
		http.Error(w, "Gateway token does not match gateway ID", http.StatusForbidden)
		return gatewayIdentity{}, false
	}
	return identity, true
}
