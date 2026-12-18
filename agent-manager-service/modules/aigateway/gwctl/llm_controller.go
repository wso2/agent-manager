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
	"io"
	"math"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// LLMController defines interface for LLM provider HTTP handlers
type LLMController interface {
	// The gateway settings of the core's templates
	GetLLMProviderTemplateGatewayConfig(w http.ResponseWriter, r *http.Request)
	UpdateLLMProviderTemplateGatewayConfig(w http.ResponseWriter, r *http.Request)

	// The gateway settings and placement of the core's providers
	GetLLMProviderGatewayConfig(w http.ResponseWriter, r *http.Request)
	UpdateLLMProviderGatewayConfig(w http.ResponseWriter, r *http.Request)

	// The gateway policies a provider can use
	ListAvailableLLMPolicies(w http.ResponseWriter, r *http.Request)
	ListModelsOnlyLLMProviders(w http.ResponseWriter, r *http.Request)

	// Proxy handlers
	CreateLLMProxy(w http.ResponseWriter, r *http.Request)
	ListLLMProxies(w http.ResponseWriter, r *http.Request)
	GetLLMProxy(w http.ResponseWriter, r *http.Request)
	UpdateLLMProxy(w http.ResponseWriter, r *http.Request)
	DeleteLLMProxy(w http.ResponseWriter, r *http.Request)

	// Consumer handlers
	ListLLMProviderConsumers(w http.ResponseWriter, r *http.Request)
}

type llmController struct {
	templateConfigs   *gwsvc.LLMProviderTemplateConfigService
	providerService   *gwsvc.LLMProviderService
	proxyService      *gwsvc.LLMProxyService
	deploymentService *gwsvc.LLMProviderDeploymentService
	// proxyDeploymentService is needed so a proxy deleted through the public API
	// also has its config reclaimed from the gateways still holding it.
	proxyDeploymentService *gwsvc.LLMProxyDeploymentService
	artifactRepo           gwrepo.ArtifactRepository
	ocClient               modkit.CoreAPI
	permissions            *gwsvc.Permissions
}

// NewLLMController creates a new LLM controller
func NewLLMController(
	templateConfigs *gwsvc.LLMProviderTemplateConfigService,
	providerService *gwsvc.LLMProviderService,
	proxyService *gwsvc.LLMProxyService,
	deploymentService *gwsvc.LLMProviderDeploymentService,
	proxyDeploymentService *gwsvc.LLMProxyDeploymentService,
	artifactRepo gwrepo.ArtifactRepository,
	ocClient modkit.CoreAPI,
	permissions *gwsvc.Permissions,
) LLMController {
	return &llmController{
		templateConfigs:        templateConfigs,
		providerService:        providerService,
		proxyService:           proxyService,
		deploymentService:      deploymentService,
		proxyDeploymentService: proxyDeploymentService,
		artifactRepo:           artifactRepo,
		ocClient:               ocClient,
		permissions:            permissions,
	}
}

// canDeploy reports whether the caller holds the deploy permission.
func (c *llmController) canDeploy(ctx context.Context, perm string) bool {
	return c.permissions.Can(ctx, strings.TrimPrefix(perm, gwperm.Namespace+":"))
}

// requireDeployForPlacement refuses a request that changes placement without the deploy permission; the
// route's own permission only covers the write, so a request that leaves spec.gateways alone needs no more.
func (c *llmController) requireDeployForPlacement(w http.ResponseWriter, ctx context.Context, perm string, changes bool) bool {
	if !changes || c.canDeploy(ctx, perm) {
		return true
	}
	modkit.AuditDetail(ctx, "reason", "missing-deploy-scope")
	modkit.AuditDetail(ctx, "missingScope", gwperm.Scope(perm))
	httpx.WriteErrorResponse(w, http.StatusForbidden, gwperm.Scope(perm)+" is required to change spec.gateways")
	return false
}

// resolveGatewayHandles turns the handles in spec.gateways into gateway UUIDs before anything else reads them, so the
// permission check, the placement validation and the services all compare UUIDs. A refusal writes the 400.
func (c *llmController) resolveGatewayHandles(
	w http.ResponseWriter, ctx context.Context, op, ouID string, handles []string,
) ([]string, bool) {
	if handles == nil {
		return nil, true // absent: the placement is left alone
	}
	resolved, err := c.providerService.ResolveGatewayHandles(ouID, handles)
	if err == nil {
		return resolved, true
	}
	if errors.Is(err, httpx.ErrInvalidInput) {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	logger.GetLogger(ctx).Error(op+": failed to resolve spec.gateways", "ouID", ouID, "error", err)
	httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to resolve the gateways")
	return nil, false
}

// sameGateways reports whether the requested gateway ids are exactly the gateways already placed on.
func sameGateways(requested []string, placed []string) bool {
	want := make(map[string]bool, len(requested))
	for _, id := range requested {
		want[strings.ToLower(id)] = true
	}
	have := make(map[string]bool, len(placed))
	for _, id := range placed {
		have[strings.ToLower(id)] = true
	}
	if len(want) != len(have) {
		return false
	}
	for id := range want {
		if !have[id] {
			return false
		}
	}
	return true
}

// resolveProjectUUID resolves project name to UUID using the platform repository
func (c *llmController) resolveProjectUUID(ctx context.Context, ouID, projectName string) (string, error) {
	project, err := gwsvc.LookupProject(ctx, c.ocClient, ouID, projectName)
	if err != nil {
		// Check if it's specifically a not-found error
		if errors.Is(err, gwerr.ErrProjectNotFound) {
			return "", gwerr.ErrProjectNotFound
		}
		// Return other errors (network, RPC, backend failures) as-is
		return "", fmt.Errorf("GetProject: %w", err)
	}
	if project == nil {
		return "", gwerr.ErrProjectNotFound
	}
	return project.ID, nil
}

// ---- Template Gateway Settings Handlers ----

// writeTemplateConfigError answers a template settings service error.
func writeTemplateConfigError(w http.ResponseWriter, r *http.Request, op string, err error) {
	switch {
	case errors.Is(err, gwerr.ErrLLMProviderTemplateNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM provider template not found")
	case writeArtifactGuardError(w, err):
	case errors.Is(err, gwerr.ErrSystemTemplateImmutable):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "Built-in LLM provider templates' gateway settings cannot be changed",
			err.Error(), gwerr.ErrCodeTemplateReadOnly)
	default:
		logger.GetLogger(r.Context()).Error(op+": failed", "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to read or store the LLM provider template's gateway settings")
	}
}

// GetLLMProviderTemplateGatewayConfig handles GET /api/v2/llm-provider-templates/{templateId}/gateway-config.
func (c *llmController) GetLLMProviderTemplateGatewayConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg, err := c.templateConfigs.Get(ctx, modkit.OrgID(ctx), r.PathValue(gwutil.PathParamTemplateId))
	if err != nil {
		writeTemplateConfigError(w, r, "GetLLMProviderTemplateGatewayConfig", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.LLMProviderTemplateGatewayConfig(cfg))
}

// UpdateLLMProviderTemplateGatewayConfig handles PUT /api/v2/llm-provider-templates/{templateId}/gateway-config.
func (c *llmController) UpdateLLMProviderTemplateGatewayConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body apiv2.LlmProviderTemplateGatewayConfig
	if err := json.NewDecoder(io.LimitReader(r.Body, maxDocumentBytes)).Decode(&body); err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	cfg, err := c.templateConfigs.Put(ctx, modkit.OrgID(ctx), r.PathValue(gwutil.PathParamTemplateId), gwconv.TokenExtractionFromSpec(body))
	if err != nil {
		writeTemplateConfigError(w, r, "UpdateLLMProviderTemplateGatewayConfig", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.LLMProviderTemplateGatewayConfig(cfg))
}

// ---- Provider Handlers ----

// writeGatewayConfigError answers a failed read or save of a provider's gateway settings.
func writeGatewayConfigError(w http.ResponseWriter, ctx context.Context, op, ouID, providerID string, err error) {
	log := logger.GetLogger(ctx)
	switch {
	case errors.Is(err, gwerr.ErrLLMProviderNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM provider not found")
	case writeArtifactGuardError(w, err):
	case writeProviderModelRuleError(w, err):
	case errors.Is(err, httpx.ErrInvalidInput):
		log.Warn(op+": invalid input", "ouID", ouID, "providerID", providerID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, gwerr.ErrContextInUse):
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, gwerr.ErrLLMProviderExists):
		httpx.WriteErrorResponse(w, http.StatusConflict, "Another gateway artifact of an LLM provider already uses this handle")
	default:
		log.Error(op+": failed", "ouID", ouID, "providerID", providerID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to read or save the LLM provider's gateway settings")
	}
}

// placedGatewayHandles is the handles of the gateways the provider is placed on.
func (c *llmController) placedGatewayHandles(ctx context.Context, ouID string, provider *gwmodels.LLMProvider) ([]string, error) {
	placement, err := c.providerService.ProviderPlacement(ctx, ouID, []uuid.UUID{provider.UUID})
	if err != nil {
		return nil, err
	}
	handles := make([]string, 0, len(placement[provider.UUID]))
	for _, p := range placement[provider.UUID] {
		handles = append(handles, p.GatewayName)
	}
	return handles, nil
}

// GetLLMProviderGatewayConfig handles GET /api/v2/llm-providers/{providerId}/gateway-config.
func (c *llmController) GetLLMProviderGatewayConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	providerID := r.PathValue(gwutil.PathParamProviderId)
	provider, err := c.providerService.Get(ctx, providerID, ouID)
	if err != nil {
		writeGatewayConfigError(w, ctx, "GetLLMProviderGatewayConfig", ouID, providerID, err)
		return
	}
	gateways, err := c.placedGatewayHandles(ctx, ouID, provider)
	if err != nil {
		writeGatewayConfigError(w, ctx, "GetLLMProviderGatewayConfig", ouID, providerID, err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.LLMProviderGatewayConfig(provider, gateways))
}

// UpdateLLMProviderGatewayConfig handles PUT /api/v2/llm-providers/{providerId}/gateway-config. The body replaces
// the settings: an omitted or null one is cleared to its default. gateways, when given, is the placement; when
// omitted the gateways the provider is placed on are redeployed with the new settings.
func (c *llmController) UpdateLLMProviderGatewayConfig(w http.ResponseWriter, r *http.Request) {
	const op = "UpdateLLMProviderGatewayConfig"
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(ctx)
	providerID := r.PathValue(gwutil.PathParamProviderId)

	var body apiv2.LlmProviderGatewayConfig
	if err := json.NewDecoder(io.LimitReader(r.Body, maxDocumentBytes)).Decode(&body); err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	existing, err := c.providerService.Get(ctx, providerID, ouID)
	if err != nil {
		writeGatewayConfigError(w, ctx, op, ouID, providerID, err)
		return
	}
	modkit.AuditResource(ctx, "llm-provider", existing.UUID.String(), existing.Configuration.Handle)
	// Before any placement read: a detach the guard learns of drops the import's placement.
	if err := c.providerService.RequireEditableLoaded(ctx, ouID, existing); err != nil {
		writeGatewayConfigError(w, ctx, op, ouID, providerID, err)
		return
	}

	requested, ok := c.resolveGatewayHandles(w, ctx, op, ouID, body.Gateways)
	if !ok {
		return
	}
	placed, err := c.providerService.GetProviderGatewayMapping(ctx, existing.UUID, ouID, c.deploymentService)
	if err != nil {
		writeGatewayConfigError(w, ctx, op, ouID, providerID, err)
		return
	}
	// Only a list that differs from the placement needs the deploy permission, so a save that echoes the current
	// gateways back does not.
	if body.Gateways != nil && !c.requireDeployForPlacement(w, ctx, gwperm.LLMProviderGatewayDeploy, !sameGateways(requested, placed)) {
		return
	}
	gateways := placed
	if body.Gateways != nil {
		gateways = requested
	}

	updates := *existing
	updates.CreatedBy = modkit.PrincipalFrom(ctx).User
	gwconv.ApplyLLMProviderGatewayConfig(&updates, body)
	resp, err := c.providerService.UpdateAndSync(ctx, existing.UUID.String(), ouID, &updates, gateways, c.deploymentService)
	if err != nil {
		writeGatewayConfigError(w, ctx, op, ouID, providerID, err)
		return
	}
	updated := resp.Provider
	emitPlacementEvents(ctx, updated, resp.Deployments, resp.Undeployments)
	warnings := gwconv.PlacementWarnings(resp.Deployments, resp.Undeployments)

	// Each dependent proxy holds its own copy of the provider's api-key header, so a security change has to reach
	// them or agents keep authenticating with the old name. Detached and best-effort: the save has succeeded.
	if gwsvc.ProviderAuthHeadersChanged(existing, updated) {
		syncCtx := context.WithoutCancel(ctx)
		syncProvider := *updated
		go func() {
			if err := c.providerService.SyncDependentProxyAuthHeaders(
				syncCtx, &syncProvider, ouID, c.proxyService, c.proxyDeploymentService,
			); err != nil {
				log.Error(op+": failed to sync dependent proxy auth headers", "ouID", ouID, "providerID", providerID, "error", err)
			}
		}()
	}

	// An absent inCatalog is the default every provider starts with: in the catalog.
	inCatalog := body.InCatalog == nil || *body.InCatalog
	if updated.InCatalog != inCatalog {
		if _, err := c.providerService.UpdateCatalogStatus(ctx, updated.UUID.String(), ouID, inCatalog); err != nil {
			log.Error(op+": failed to set the catalog status", "ouID", ouID, "providerID", providerID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError,
				"The LLM provider's gateway settings were saved, but setting its catalog status failed; retry the update")
			return
		}
		modkit.AuditDetail(ctx, "inCatalog", inCatalog)
		updated.InCatalog = inCatalog
	}

	handles, err := c.placedGatewayHandles(ctx, ouID, updated)
	if err != nil {
		writeGatewayConfigError(w, ctx, op, ouID, providerID, err)
		return
	}
	out := gwconv.LLMProviderGatewayConfig(updated, handles)
	out.Warnings = warnings
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// emitPlacementEvents raises a deployed event for each gateway the provider was newly placed on, and an undeployed
// event for each gateway it was taken off, next to the route's own record.
func emitPlacementEvents(ctx context.Context, provider *gwmodels.LLMProvider, deployed, undeployed []gwsvc.DeploymentResult) {
	data := func(gatewayID string) map[string]any {
		return map[string]any{"providerId": provider.UUID.String(), "gatewayId": gatewayID, "provider": provider.Configuration.Handle}
	}
	for _, r := range deployed {
		if r.Success && r.Placed {
			modkit.EmitAlso(ctx, gwaudit.LLMProviderDeployed, data(r.GatewayID))
		}
	}
	for _, r := range undeployed {
		if r.Success {
			modkit.EmitAlso(ctx, gwaudit.LLMProviderUndeployed, data(r.GatewayID))
		}
	}
}

// ListAvailableLLMPolicies handles GET /api/v2/llm-providers/policies.
func (c *llmController) ListAvailableLLMPolicies(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(r.Context())
	providerID := r.URL.Query().Get("providerId")

	log.Debug("ListAvailableLLMPolicies: starting", "ouID", ouID, "providerID", providerID)

	var resp *gwmodels.PolicyCatalogResponse
	var err error
	switch r.URL.Query().Get("for") {
	case "":
		resp, err = c.providerService.ListAvailableLLMPolicies(ctx, ouID, providerID)
	case "model":
		if providerID != "" {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "providerId can't be combined with for=model")
			return
		}
		resp, err = c.providerService.ListAvailableModelPolicies(ctx, ouID)
	case "routing":
		if providerID != "" {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "providerId can't be combined with for=routing")
			return
		}
		resp, err = c.providerService.ListAvailableRoutingPolicies(ctx, ouID)
	default:
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "for must be model or routing")
		return
	}
	if err != nil {
		if errors.Is(err, gwerr.ErrLLMProviderNotFound) {
			log.Warn("ListAvailableLLMPolicies: provider not found", "ouID", ouID, "providerID", providerID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM provider not found")
			return
		}
		log.Error("ListAvailableLLMPolicies: failed", "ouID", ouID, "providerID", providerID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to list available LLM policies")
		return
	}

	log.Debug("ListAvailableLLMPolicies: completed", "ouID", ouID, "count", resp.Count)
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// ListModelsOnlyLLMProviders handles GET /llm-providers/models-only/handles: the handles of the providers with no
// route of their own, so a list can mark them without reading each provider's gateway config.
func (c *llmController) ListModelsOnlyLLMProviders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	handles, err := c.providerService.ListModelsOnlyProviderHandles(ctx, modkit.OrgID(ctx))
	if err != nil {
		logger.GetLogger(ctx).Error("ListModelsOnlyLLMProviders: failed", "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to list the Models-only LLM providers")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, apiv2.LLMProviderModelsOnlyResponse{Handles: handles})
}

const (
	defaultListLimit = 20
	maxListLimit     = 100

	// maxDocumentBytes caps a posted document; generous because spec.openapi can be a whole spec.
	maxDocumentBytes = 8 << 20
)

// writeDocumentError maps a refused document to 400 and anything else to 500.
func writeDocumentError(w http.ResponseWriter, ctx context.Context, op, ouID string, err error) {
	log := logger.GetLogger(ctx)
	if errors.Is(err, gwconv.ErrMalformedBody) {
		log.Error(op+": failed to decode the document", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if errors.Is(err, gwconv.ErrDocument) {
		log.Warn(op+": the document was refused", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
		return
	}
	log.Error(op+": failed to read the document", "ouID", ouID, "error", err)
	httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to read the document")
}

// listBounds reads limit and offset, clamped to what the spec declares.
func listBounds(r *http.Request) (limit, offset int) {
	limit = getIntQueryParam(r, "limit", defaultListLimit)
	offset = getIntQueryParam(r, "offset", 0)
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	// Kept within int32, which the response's pagination carries.
	offset = min(max(offset, 0), math.MaxInt32)
	return limit, offset
}

// ListLLMProviderConsumers handles GET /api/v2/llm-providers/{providerId}/consumers.
func (c *llmController) ListLLMProviderConsumers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(r.Context())
	providerID := r.PathValue(gwutil.PathParamProviderId)

	consumers, err := c.providerService.ListConsumers(ctx, providerID, ouID)
	if err != nil {
		switch {
		case errors.Is(err, gwerr.ErrLLMProviderNotFound):
			httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM provider not found")
			return
		case errors.Is(err, httpx.ErrInvalidInput):
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid provider id")
			return
		default:
			log.Error("ListLLMProviderConsumers: failed to list consumers", "ouID", ouID, "providerID", providerID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to list provider consumers")
			return
		}
	}

	items := make([]apiv2.LLMProviderConsumerItem, len(consumers))
	for i, c := range consumers {
		items[i] = apiv2.LLMProviderConsumerItem{
			ProxyId:      c.ProxyID,
			ProxyName:    c.ProxyName,
			ProjectName:  c.ProjectName,
			ConsumerType: c.ConsumerType,
			ConsumerName: c.ConsumerName,
		}
	}

	resp := apiv2.LLMProviderConsumerListResponse{
		Consumers: items,
		Total:     int32(len(items)),
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// writeProviderModelRuleError writes the response for a provider rule the Model feature adds, and reports whether
// err was one.
func writeProviderModelRuleError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, gwerr.ErrModelEndpointReserved):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest,
			"The context /openai/v1 is reserved for the default model endpoint", "", "RESERVED_CONTEXT")
	case errors.Is(err, gwerr.ErrLLMProviderUsedByModels):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "LLM_PROVIDER_USED_BY_MODELS")
	case errors.Is(err, gwerr.ErrLLMProviderExposureInUse):
		// LLM proxies use the provider's route, so it can't become Models only yet.
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "PROVIDER_ROUTE_IN_USE")
	case errors.Is(err, gwerr.ErrLLMProviderModelsOnly):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "PROVIDER_MODELS_ONLY")
	default:
		return false
	}
	return true
}
