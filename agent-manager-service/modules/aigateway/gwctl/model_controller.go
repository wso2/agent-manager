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
	"io"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// Path parameters of the Model and model endpoint routes.
const (
	pathParamModelID    = "modelId"
	pathParamEndpointID = "endpointId"
)

// ModelController serves the gateway configs of the core's Models and model endpoints.
type ModelController interface {
	GetModelGatewayConfig(w http.ResponseWriter, r *http.Request)
	UpdateModelGatewayConfig(w http.ResponseWriter, r *http.Request)
	GetModelEndpointGatewayConfig(w http.ResponseWriter, r *http.Request)
	UpdateModelEndpointGatewayConfig(w http.ResponseWriter, r *http.Request)
	ListModelEndpointAPIKeys(w http.ResponseWriter, r *http.Request)
	CreateModelEndpointAPIKey(w http.ResponseWriter, r *http.Request)
	RotateModelEndpointAPIKey(w http.ResponseWriter, r *http.Request)
	RevokeModelEndpointAPIKey(w http.ResponseWriter, r *http.Request)
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// ListModelConsumers(w http.ResponseWriter, r *http.Request)
}

type modelController struct {
	svc         *gwsvc.ModelGatewayService
	keys        *gwsvc.ModelEndpointAPIKeyService
	gatewayRepo gwrepo.GatewayRepository
	permissions *gwsvc.Permissions
}

// NewModelController creates the Model gateway config controller.
func NewModelController(
	svc *gwsvc.ModelGatewayService, keys *gwsvc.ModelEndpointAPIKeyService, gatewayRepo gwrepo.GatewayRepository,
	permissions *gwsvc.Permissions,
) ModelController {
	return &modelController{svc: svc, keys: keys, gatewayRepo: gatewayRepo, permissions: permissions}
}

// writeModelGatewayError answers a Model or model endpoint gateway config error.
func writeModelGatewayError(w http.ResponseWriter, ctx context.Context, op string, err error) {
	var models *gwerr.EndpointModelsError
	var bound *gwerr.BoundAgentsError
	var missing *gwerr.PrerequisiteError
	switch {
	case writeArtifactGuardError(w, err):
	case errors.As(err, &models):
		code := "MODEL_ENDPOINT_IN_USE"
		if errors.Is(err, gwerr.ErrModelEndpointUnservable) {
			code = "MODEL_ENDPOINT_UNSERVABLE"
		}
		httpx.WriteErrorResponseWithData(w, http.StatusConflict, err.Error(), "", code, map[string]any{"models": models.Models})
	case errors.As(err, &bound):
		code := "MODEL_IN_USE"
		if errors.Is(err, gwerr.ErrModelEndpointInUse) {
			code = "MODEL_ENDPOINT_IN_USE"
		}
		httpx.WriteErrorResponseWithData(w, http.StatusConflict, err.Error(), "", code, map[string]any{"affectedBindings": bound.Uses})
	case errors.Is(err, gwerr.ErrModelNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound, "Model not found", err.Error(), "MODEL_NOT_FOUND")
	case errors.Is(err, gwerr.ErrModelEndpointNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound, "Model endpoint not found", err.Error(), "MODEL_ENDPOINT_NOT_FOUND")
	case errors.Is(err, gwerr.ErrModelEndpointReserved):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "The built-in model endpoint is provisioned by each gateway", err.Error(), "MODEL_ENDPOINT_BUILT_IN")
	case errors.Is(err, gwerr.ErrModelEndpointNotImported):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "The built-in model endpoint is not on a gateway yet", err.Error(), "MODEL_ENDPOINT_NOT_IMPORTED")
	case errors.Is(err, gwerr.ErrAPIKeyNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound, "API key not found", err.Error(), "API_KEY_NOT_FOUND")
	case errors.Is(err, gwerr.ErrModelKeyAgentManaged):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "AGENT_MANAGED_KEY")
	case errors.Is(err, gwerr.ErrEndpointKeyUncheckable):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "ENDPOINT_KEY_UNCHECKABLE")
	case errors.Is(err, gwerr.ErrGatewayNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, err.Error(), "", httpx.ErrCodeValidation)
	case errors.Is(err, httpx.ErrInvalidInput), errors.Is(err, httpx.ErrBadRequest):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, err.Error(), "", httpx.ErrCodeValidation)
	case errors.As(err, &missing):
		httpx.WriteErrorResponseWithData(w, http.StatusConflict, err.Error(), "", "PREREQUISITE_NOT_DEPLOYED", missing.Data())
	case errors.Is(err, gwerr.ErrModelNotOnGateway):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "PREREQUISITE_NOT_DEPLOYED")
	case errors.Is(err, gwerr.ErrModelProviderRouteClosed):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "PROVIDER_ROUTE_CLOSED")
	case errors.Is(err, gwerr.ErrContextInUse):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "CONTEXT_IN_USE")
	case errors.Is(err, httpx.ErrConflict):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "GATEWAY_PLACEMENT")
	default:
		logger.GetLogger(ctx).Error(op+": failed", "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to read or save the gateway settings")
	}
}

// gateways resolves a PUT's gateway handles and checks the caller may change the placement. A nil result with ok
// leaves the placement alone.
func (c *modelController) gateways(w http.ResponseWriter, ctx context.Context, op string, handles, placed []string) (*[]string, bool) {
	if handles == nil {
		return nil, true
	}
	ouID := modkit.OrgID(ctx)
	resolved, err := gwsvc.ResolveGatewayHandles(c.gatewayRepo, ouID, handles)
	if err != nil {
		writeModelGatewayError(w, ctx, op, err)
		return nil, false
	}
	placedIDs, err := gwsvc.ResolveGatewayHandles(c.gatewayRepo, ouID, placed)
	if err != nil {
		writeModelGatewayError(w, ctx, op, err)
		return nil, false
	}
	// Only a list that differs from the placement needs the deploy permission. A caller without it that echoes the
	// placement back changes no placement: its list is dropped, so a placement that moves before the save is not
	// put back by a caller who could not have moved it.
	if !c.permissions.Can(ctx, "model_gateway:deploy") {
		if !sameGateways(resolved, placedIDs) {
			modkit.AuditDetail(ctx, "reason", "missing-deploy-scope")
			modkit.AuditDetail(ctx, "missingScope", gwperm.Scope(gwperm.ModelGatewayDeploy))
			httpx.WriteErrorResponse(w, http.StatusForbidden, gwperm.Scope(gwperm.ModelGatewayDeploy)+" is required to change gateways")
			return nil, false
		}
		return nil, true
	}
	return &resolved, true
}

func decodeBody(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, maxDocumentBytes)).Decode(into); err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return false
	}
	return true
}

func toGatewayPolicies(in []apiv1.GatewayPolicy) []gwmodels.GatewayPolicy {
	if len(in) == 0 {
		return nil
	}
	out := make([]gwmodels.GatewayPolicy, 0, len(in))
	for _, p := range in {
		out = append(out, gwmodels.GatewayPolicy{Name: p.Name, Version: p.Version, Params: p.Params, ExecutionCondition: p.ExecutionCondition})
	}
	return out
}

func fromGatewayPolicies(in []gwmodels.GatewayPolicy) []apiv1.GatewayPolicy {
	out := make([]apiv1.GatewayPolicy, 0, len(in))
	for _, p := range in {
		out = append(out, apiv1.GatewayPolicy{Name: p.Name, Version: p.Version, Params: p.Params, ExecutionCondition: p.ExecutionCondition})
	}
	return out
}

func deploymentSummaries(in []gwmodels.DeploymentSummary) []apiv1.DeploymentSummary {
	out := make([]apiv1.DeploymentSummary, 0, len(in))
	for _, d := range in {
		s := apiv1.DeploymentSummary{GatewayId: d.GatewayID.String(), GatewayName: d.GatewayName, Status: string(d.Status), DeployedAt: d.DeployedAt}
		if d.VHost != "" {
			v := d.VHost
			s.Vhost = &v
		}
		if d.Reason != "" {
			r := d.Reason
			s.Reason = &r
		}
		out = append(out, s)
	}
	return out
}

// placementWarnings names the gateways a PUT failed to deploy to or remove from.
func placementWarnings(c *modelController, outcome *gwsvc.PlacementOutcome) []string {
	var out []string
	if outcome == nil {
		return out
	}
	for _, r := range outcome.Results {
		if r.Err == nil {
			continue
		}
		name := r.GatewayID
		if g, err := c.gatewayRepo.GetByUUID(r.GatewayID); err == nil && g != nil {
			name = g.Name
		}
		verb := "deploy to"
		if r.Removed {
			verb = "remove from"
		}
		out = append(out, "failed to "+verb+" gateway "+name+": "+r.Err.Error())
	}
	return out
}

func modelGatewayConfig(v *gwsvc.ModelGatewayView, warnings []string) apiv1.ModelGatewayConfig {
	out := apiv1.ModelGatewayConfig{Gateways: v.Gateways, Deployments: deploymentSummaries(v.Deployments), Warnings: warnings}
	if g := v.Model.Gateway; g != nil {
		out.Policies, out.FaultPolicies = fromGatewayPolicies(g.Policies), fromGatewayPolicies(g.FaultPolicies)
	}
	return out
}

// GetModelGatewayConfig handles GET /api/v2/models/{modelId}/gateway-config.
func (c *modelController) GetModelGatewayConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, err := c.svc.GetModelGateway(ctx, modkit.OrgID(ctx), r.PathValue(pathParamModelID))
	if err != nil {
		writeModelGatewayError(w, ctx, "GetModelGatewayConfig", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelGatewayConfig(v, nil))
}

// UpdateModelGatewayConfig handles PUT /api/v2/models/{modelId}/gateway-config. The body replaces the policies;
// gateways, when given, is the placement, and when omitted the gateways the Model is on are redeployed.
func (c *modelController) UpdateModelGatewayConfig(w http.ResponseWriter, r *http.Request) {
	const op = "UpdateModelGatewayConfig"
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	handle := r.PathValue(pathParamModelID)
	var body apiv1.ModelGatewayConfig
	if !decodeBody(w, r, &body) {
		return
	}
	existing, err := c.svc.GetModelGateway(ctx, ouID, handle)
	if err != nil {
		writeModelGatewayError(w, ctx, op, err)
		return
	}
	modkit.AuditResource(ctx, "model", existing.Model.UUID.String(), handle)
	gateways, ok := c.gateways(w, ctx, op, body.Gateways, existing.Gateways)
	if !ok {
		return
	}
	cfg := gwmodels.ModelGateway{Policies: toGatewayPolicies(body.Policies), FaultPolicies: toGatewayPolicies(body.FaultPolicies)}
	v, outcome, err := c.svc.SaveModelGateway(ctx, ouID, handle, modkit.PrincipalFrom(ctx).User, cfg, gateways)
	if err != nil {
		writeModelGatewayError(w, ctx, op, err)
		return
	}
	auditPlacement(ctx, v.Gateways, outcome)
	httpx.WriteSuccessResponse(w, http.StatusOK, modelGatewayConfig(v, placementWarnings(c, outcome)))
}

func modelEndpointGatewayConfig(v *gwsvc.ModelEndpointGatewayView, warnings []string) apiv1.ModelEndpointGatewayConfig {
	out := apiv1.ModelEndpointGatewayConfig{
		Gateways: v.Gateways, Deployments: deploymentSummaries(v.Deployments), Warnings: warnings,
		BaseUrls: make([]apiv1.ModelEndpointBaseUrl, 0, len(v.BaseURLs)),
	}
	for _, b := range v.BaseURLs {
		name := b.GatewayName
		out.BaseUrls = append(out.BaseUrls, apiv1.ModelEndpointBaseUrl{GatewayId: b.GatewayID, GatewayName: &name, Url: b.URL + b.Context})
	}
	g := v.Endpoint.Gateway
	if g == nil {
		return out
	}
	enabled := g.Security.Enabled
	out.Security = &apiv1.ModelEndpointSecurity{Enabled: &enabled}
	out.Policies = fromGatewayPolicies(g.Policies)
	out.Transformers = make([]apiv1.ModelEndpointTransformer, 0, len(g.Transformers))
	for _, t := range g.Transformers {
		provider := t.ProviderID
		if provider != nil {
			if handle, ok := v.ProviderHandles[*provider]; ok {
				provider = &handle
			}
		}
		out.Transformers = append(out.Transformers, apiv1.ModelEndpointTransformer{
			Provider: provider, Template: t.Template, Type: t.Type, Version: t.Version, Params: t.Params,
		})
	}
	return out
}

// GetModelEndpointGatewayConfig handles GET /api/v2/model-endpoints/{endpointId}/gateway-config.
func (c *modelController) GetModelEndpointGatewayConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, err := c.svc.GetEndpointGateway(ctx, modkit.OrgID(ctx), r.PathValue(pathParamEndpointID))
	if err != nil {
		writeModelGatewayError(w, ctx, "GetModelEndpointGatewayConfig", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelEndpointGatewayConfig(v, nil))
}

// UpdateModelEndpointGatewayConfig handles PUT /api/v2/model-endpoints/{endpointId}/gateway-config. The body replaces
// the security, transformers and policies; gateways works as on a Model.
func (c *modelController) UpdateModelEndpointGatewayConfig(w http.ResponseWriter, r *http.Request) {
	const op = "UpdateModelEndpointGatewayConfig"
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	handle := r.PathValue(pathParamEndpointID)
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	var body apiv1.ModelEndpointGatewayConfig
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil || json.Unmarshal(raw, &fields) != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	existing, err := c.svc.GetEndpointGateway(ctx, ouID, handle)
	if err != nil {
		writeModelGatewayError(w, ctx, op, err)
		return
	}
	modkit.AuditResource(ctx, "model-endpoint", existing.Endpoint.UUID.String(), handle)
	gateways, ok := c.gateways(w, ctx, op, body.Gateways, existing.Gateways)
	if !ok {
		return
	}
	_, transformersSet := fields["transformers"]
	in := gwsvc.EndpointGatewayInput{Policies: toGatewayPolicies(body.Policies), TransformersSet: transformersSet}
	if body.Security != nil {
		in.SecurityEnabled = body.Security.Enabled
	}
	for _, t := range body.Transformers {
		in.Transformers = append(in.Transformers, gwmodels.ModelEndpointTransformer{
			ProviderID: t.Provider, Template: t.Template, Type: t.Type, Version: t.Version, Params: t.Params,
		})
	}
	v, outcome, err := c.svc.SaveEndpointGateway(ctx, ouID, handle, modkit.PrincipalFrom(ctx).User, in, gateways)
	if err != nil {
		writeModelGatewayError(w, ctx, op, err)
		return
	}
	auditPlacement(ctx, v.Gateways, outcome)
	if before, after := existing.Endpoint.Gateway, v.Endpoint.Gateway; after != nil &&
		(before == nil || before.Security.Enabled != after.Security.Enabled) {
		modkit.AuditDetail(ctx, "apiKeyCheck", after.Security.Enabled)
		modkit.AuditDetail(ctx, "apiKeyCheckChanged", true)
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelEndpointGatewayConfig(v, placementWarnings(c, outcome)))
}

// auditPlacement records a placement change on the request's audit record: the gateways the artifact is on now,
// and the ones it was put on or taken off. A save that moved nothing records nothing.
func auditPlacement(ctx context.Context, now []string, outcome *gwsvc.PlacementOutcome) {
	if outcome == nil {
		return
	}
	var placed, removed []string
	for _, r := range outcome.Results {
		switch {
		case r.Placed && r.Err == nil:
			placed = append(placed, r.GatewayID)
		case r.Removed && r.Err == nil:
			removed = append(removed, r.GatewayID)
		}
	}
	if len(placed) == 0 && len(removed) == 0 {
		return
	}
	modkit.AuditDetail(ctx, "gateways", now)
	modkit.AuditDetail(ctx, "placedGateways", placed)
	modkit.AuditDetail(ctx, "removedGateways", removed)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ListModelEndpointAPIKeys handles GET /api/v2/model-endpoints/{endpointId}/api-keys.
func (c *modelController) ListModelEndpointAPIKeys(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	resp, err := c.keys.ListAPIKeys(ctx, modkit.OrgID(ctx), r.PathValue(pathParamEndpointID))
	if err != nil {
		writeModelGatewayError(w, ctx, "ListModelEndpointAPIKeys", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// CreateModelEndpointAPIKey handles POST /api/v2/model-endpoints/{endpointId}/api-keys.
func (c *modelController) CreateModelEndpointAPIKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req apiv1.CreateLLMAPIKeyRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if deref(req.Name) == "" && deref(req.DisplayName) == "" {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "At least one of 'name' or 'displayName' must be provided", "", httpx.ErrCodeValidation)
		return
	}
	resp, err := c.keys.CreateUserAPIKey(ctx, modkit.OrgID(ctx), r.PathValue(pathParamEndpointID), &gwmodels.CreateAPIKeyRequest{
		Name: deref(req.Name), DisplayName: deref(req.DisplayName), ExpiresAt: req.ExpiresAt,
	})
	if err != nil {
		writeModelGatewayError(w, ctx, "CreateModelEndpointAPIKey", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, resp)
}

// RotateModelEndpointAPIKey handles PUT /api/v2/model-endpoints/{endpointId}/api-keys/{keyName}.
func (c *modelController) RotateModelEndpointAPIKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req apiv1.RotateLLMAPIKeyRequest
	if r.ContentLength != 0 && !decodeBody(w, r, &req) {
		return
	}
	resp, err := c.keys.RotateUserAPIKey(ctx, modkit.OrgID(ctx), r.PathValue(pathParamEndpointID), r.PathValue("keyName"),
		&gwmodels.RotateAPIKeyRequest{DisplayName: req.DisplayName, ExpiresAt: req.ExpiresAt})
	if err != nil {
		writeModelGatewayError(w, ctx, "RotateModelEndpointAPIKey", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// RevokeModelEndpointAPIKey handles DELETE /api/v2/model-endpoints/{endpointId}/api-keys/{keyName}.
func (c *modelController) RevokeModelEndpointAPIKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := c.keys.RevokeUserAPIKey(ctx, modkit.OrgID(ctx), r.PathValue(pathParamEndpointID), r.PathValue("keyName")); err != nil {
		writeModelGatewayError(w, ctx, "RevokeModelEndpointAPIKey", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
// // ListModelConsumers handles GET /api/v2/models/{modelId}/consumers: the agent model configurations bound to it.
// func (c *modelController) ListModelConsumers(w http.ResponseWriter, r *http.Request) {
// 	ctx := r.Context()
// 	consumers, err := c.svc.ListModelConsumers(ctx, modkit.OrgID(ctx), r.PathValue(pathParamModelID))
// 	if err != nil {
// 		writeModelGatewayError(w, ctx, "ListModelConsumers", err)
// 		return
// 	}
// 	items := make([]apiv1.ModelConsumerItem, 0, len(consumers))
// 	for _, m := range consumers {
// 		item := apiv1.ModelConsumerItem{
// 			ConsumerType: "agent", ConsumerName: m.AgentName, ProjectName: m.ProjectName,
// 			ConfigurationName: m.ConfigurationName, EndpointName: m.Endpoint,
// 		}
// 		if m.APIKeyName != "" {
// 			name := m.APIKeyName
// 			item.ApiKeyName = &name
// 		}
// 		items = append(items, item)
// 	}
// 	httpx.WriteSuccessResponse(w, http.StatusOK, apiv1.ModelConsumerListResponse{Consumers: items, Total: int32(len(items))})
// }
