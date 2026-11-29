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

package gwctl

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// ModelController serves Models, model endpoints, their deployments and Model API keys.
type ModelController interface {
	ListModels(w http.ResponseWriter, r *http.Request)
	CreateModel(w http.ResponseWriter, r *http.Request)
	GetModel(w http.ResponseWriter, r *http.Request)
	UpdateModel(w http.ResponseWriter, r *http.Request)
	DeleteModel(w http.ResponseWriter, r *http.Request)
	DeployModel(w http.ResponseWriter, r *http.Request)
	ListModelDeployments(w http.ResponseWriter, r *http.Request)
	UndeployModel(w http.ResponseWriter, r *http.Request)
	ListModelAPIKeys(w http.ResponseWriter, r *http.Request)
	CreateModelAPIKey(w http.ResponseWriter, r *http.Request)
	RotateModelAPIKey(w http.ResponseWriter, r *http.Request)
	RevokeModelAPIKey(w http.ResponseWriter, r *http.Request)

	ListModelEndpoints(w http.ResponseWriter, r *http.Request)
	CreateModelEndpoint(w http.ResponseWriter, r *http.Request)
	GetModelEndpoint(w http.ResponseWriter, r *http.Request)
	UpdateModelEndpoint(w http.ResponseWriter, r *http.Request)
	DeleteModelEndpoint(w http.ResponseWriter, r *http.Request)
	DeployModelEndpoint(w http.ResponseWriter, r *http.Request)
	ListModelEndpointDeployments(w http.ResponseWriter, r *http.Request)
	UndeployModelEndpoint(w http.ResponseWriter, r *http.Request)
}

type modelController struct {
	models      *gwsvc.ModelService
	deployments *gwsvc.ModelDeploymentService
	keys        *gwsvc.ModelAPIKeyService
}

// NewModelController creates the Model controller.
func NewModelController(
	models *gwsvc.ModelService, deployments *gwsvc.ModelDeploymentService, keys *gwsvc.ModelAPIKeyService,
) ModelController {
	return &modelController{models: models, deployments: deployments, keys: keys}
}

// writeModelError maps a Model service error to its status. Messages of caller errors are the error's own text,
// which names the field or the blocker.
func writeModelError(w http.ResponseWriter, r *http.Request, op string, err error) {
	switch {
	case errors.Is(err, httpx.ErrInvalidInput), errors.Is(err, httpx.ErrBadRequest),
		errors.Is(err, gwerr.ErrInvalidDeploymentStatus), errors.Is(err, gwerr.ErrGatewayIDMismatch):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, err.Error(), "", httpx.ErrCodeValidation)
	case errors.Is(err, gwerr.ErrModelNotFound), errors.Is(err, gwerr.ErrModelEndpointNotFound),
		errors.Is(err, gwerr.ErrDeploymentNotFound), errors.Is(err, gwerr.ErrGatewayNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, err.Error())
	case errors.Is(err, gwerr.ErrModelExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "MODEL_EXISTS")
	case errors.Is(err, gwerr.ErrModelNameInUse):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "MODEL_NAME_IN_USE")
	case errors.Is(err, gwerr.ErrModelInUse):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "MODEL_IN_USE")
	case errors.Is(err, gwerr.ErrModelKeyUncheckable):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "MODEL_KEY_UNCHECKABLE")
	case errors.Is(err, gwerr.ErrModelNotOnGateway):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "MODEL_PREREQUISITE_MISSING")
	case errors.Is(err, gwerr.ErrModelProviderRouteClosed):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "PROVIDER_ROUTE_CLOSED")
	case errors.Is(err, gwerr.ErrModelEndpointExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "ENDPOINT_EXISTS")
	case errors.Is(err, gwerr.ErrModelEndpointReserved):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "RESERVED_ENDPOINT")
	case errors.Is(err, gwerr.ErrModelEndpointInUse):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "ENDPOINT_IN_USE")
	case errors.Is(err, gwerr.ErrContextInUse):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "CONTEXT_IN_USE")
	case errors.Is(err, gwerr.ErrDeploymentNotActive):
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, httpx.ErrConflict):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "GATEWAY_SELECTION")
	default:
		logger.GetLogger(r.Context()).Error(op+": failed", "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to "+op)
	}
}

func decode[T any](w http.ResponseWriter, r *http.Request, into *T) bool {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Invalid request body: "+err.Error(), "", httpx.ErrCodeValidation)
		return false
	}
	return true
}

func pageParams(r *http.Request) (int, int) {
	limit := getIntQueryParam(r, "limit", 20)
	offset := getIntQueryParam(r, "offset", 0)
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func optionalQuery(r *http.Request, key string) *string {
	if v := r.URL.Query().Get(key); v != "" {
		return &v
	}
	return nil
}

func modelIDParam(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("modelId"))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusNotFound, gwerr.ErrModelNotFound.Error())
		return uuid.Nil, false
	}
	return id, true
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func routingFromSpec(r *gwspec.ModelRouting) *gwmodels.ModelRouting {
	if r == nil {
		return nil
	}
	return &gwmodels.ModelRouting{
		Policy: gwmodels.ModelRoutingPolicy{Name: r.Policy.Name, Version: r.Policy.Version}, Params: r.Params,
	}
}

func policiesFromSpec(in []gwspec.GatewayPolicy) []gwmodels.GatewayPolicy {
	out := make([]gwmodels.GatewayPolicy, 0, len(in))
	for _, p := range in {
		out = append(out, gwmodels.GatewayPolicy{Name: p.Name, Version: p.Version, Params: p.Params, ExecutionCondition: p.ExecutionCondition})
	}
	return out
}

func policiesToSpec(in []gwmodels.GatewayPolicy) []gwspec.GatewayPolicy {
	out := make([]gwspec.GatewayPolicy, 0, len(in))
	for _, p := range in {
		out = append(out, gwspec.GatewayPolicy{Name: p.Name, Version: p.Version, Params: p.Params, ExecutionCondition: p.ExecutionCondition})
	}
	return out
}

func modelInput(id, name string, description *string, version, modelName string, endpoints []string,
	targets []gwspec.ModelTarget, routing *gwspec.ModelRouting, policies, faultPolicies []gwspec.GatewayPolicy,
) *gwsvc.ModelInput {
	in := &gwsvc.ModelInput{
		Handle: id, Name: name, Description: deref(description), Version: version, ModelName: modelName,
		Endpoints: endpoints, Routing: routingFromSpec(routing),
		Policies: policiesFromSpec(policies), FaultPolicies: policiesFromSpec(faultPolicies),
	}
	for _, t := range targets {
		in.Targets = append(in.Targets, gwsvc.ModelTargetInput{ProviderID: t.ProviderId, Name: t.Name, Alias: deref(t.Alias)})
	}
	return in
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func modelResponse(v *gwsvc.ModelView) gwspec.ModelResponse {
	m := v.Model
	resp := gwspec.ModelResponse{
		Uuid: m.UUID.String(), Id: m.Configuration.Handle, Name: m.Configuration.Name,
		Description: strPtr(m.Description), Version: m.Configuration.Version, ModelName: m.ModelName,
		Endpoints: m.Configuration.Endpoints, Policies: policiesToSpec(m.Configuration.Policies),
		FaultPolicies: policiesToSpec(m.Configuration.FaultPolicies), Status: v.Status, Gateways: v.Gateways,
		CreatedBy: strPtr(m.CreatedBy), CreatedAt: m.CreatedAt(), UpdatedAt: m.UpdatedAt(),
		Targets: []gwspec.ModelTargetResponse{},
	}
	if r := m.Configuration.Routing; r != nil {
		resp.Routing = &gwspec.ModelRouting{Policy: gwspec.ModelRoutingPolicy{Name: r.Policy.Name, Version: r.Policy.Version}, Params: r.Params}
	}
	for _, t := range m.Targets {
		p := v.Providers[t.ProviderID]
		resp.Targets = append(resp.Targets, gwspec.ModelTargetResponse{
			ProviderId: t.ProviderID.String(), Name: t.UpstreamName, Alias: t.Alias,
			ProviderHandle: strPtr(p.Handle), ProviderName: strPtr(p.Name), ProviderExposure: strPtr(p.Exposure),
		})
	}
	return resp
}

func modelListItem(v *gwsvc.ModelView) gwspec.ModelListItem {
	m := v.Model
	created, updated := m.CreatedAt(), m.UpdatedAt()
	item := gwspec.ModelListItem{
		Uuid: m.UUID.String(), Id: m.Configuration.Handle, Name: m.Configuration.Name, ModelName: m.ModelName,
		Endpoints: m.Configuration.Endpoints, Status: v.Status, Gateways: v.Gateways,
		CreatedAt: &created, UpdatedAt: &updated,
	}
	if m.Configuration.Routing != nil {
		item.Routing = &m.Configuration.Routing.Policy.Name
	}
	seen := map[uuid.UUID]bool{}
	for _, t := range m.Targets {
		if seen[t.ProviderID] {
			continue
		}
		seen[t.ProviderID] = true
		p := v.Providers[t.ProviderID]
		id := p.UUID.String()
		item.Providers = append(item.Providers, gwspec.ModelListItemProvidersInner{Uuid: &id, Id: strPtr(p.Handle), Name: strPtr(p.Name)})
	}
	return item
}

func (c *modelController) ListModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	limit, offset := pageParams(r)
	var filter gwmodels.ModelListFilter
	if p := r.URL.Query().Get("providerId"); p != "" {
		id, err := uuid.Parse(p)
		if err != nil {
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "providerId must be a UUID", "", httpx.ErrCodeValidation)
			return
		}
		filter.ProviderID = &id
	}
	filter.Endpoint = r.URL.Query().Get("endpointId")
	var env *uuid.UUID
	if e := r.URL.Query().Get("environmentId"); e != "" {
		id, err := uuid.Parse(e)
		if err != nil {
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "environmentId must be a UUID", "", httpx.ErrCodeValidation)
			return
		}
		env = &id
	}
	views, total, err := c.models.ListModels(ctx, ouID, filter, env, limit, offset)
	if err != nil {
		writeModelError(w, r, "list models", err)
		return
	}
	items := make([]gwspec.ModelListItem, 0, len(views))
	for _, v := range views {
		items = append(items, modelListItem(v))
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwspec.ModelListResponse{
		Models: items, Total: int32(total), Limit: int32(limit), Offset: int32(offset),
	})
}

func (c *modelController) CreateModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req gwspec.CreateModelRequest
	if !decode(w, r, &req) {
		return
	}
	in := modelInput(req.Id, req.Name, req.Description, req.Version, req.ModelName, req.Endpoints, req.Targets,
		req.Routing, req.Policies, req.FaultPolicies)
	v, err := c.models.CreateModel(ctx, modkit.OrgID(ctx), "system", in)
	if err != nil {
		writeModelError(w, r, "create model", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, modelResponse(v))
}

func (c *modelController) GetModel(w http.ResponseWriter, r *http.Request) {
	id, ok := modelIDParam(w, r)
	if !ok {
		return
	}
	v, err := c.models.GetModel(r.Context(), modkit.OrgID(r.Context()), id)
	if err != nil {
		writeModelError(w, r, "get model", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelResponse(v))
}

func (c *modelController) UpdateModel(w http.ResponseWriter, r *http.Request) {
	id, ok := modelIDParam(w, r)
	if !ok {
		return
	}
	var req gwspec.UpdateModelRequest
	if !decode(w, r, &req) {
		return
	}
	in := modelInput(req.Id, req.Name, req.Description, req.Version, req.ModelName, req.Endpoints, req.Targets,
		req.Routing, req.Policies, req.FaultPolicies)
	v, err := c.models.UpdateModel(r.Context(), modkit.OrgID(r.Context()), id, in)
	if err != nil {
		writeModelError(w, r, "update model", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelResponse(v))
}

func (c *modelController) DeleteModel(w http.ResponseWriter, r *http.Request) {
	id, ok := modelIDParam(w, r)
	if !ok {
		return
	}
	if err := c.models.DeleteModel(r.Context(), modkit.OrgID(r.Context()), id); err != nil {
		writeModelError(w, r, "delete model", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *modelController) DeployModel(w http.ResponseWriter, r *http.Request) {
	id, ok := modelIDParam(w, r)
	if !ok {
		return
	}
	var req gwspec.ModelDeployRequest
	if !decode(w, r, &req) {
		return
	}
	d, err := c.deployments.DeployModel(r.Context(), modkit.OrgID(r.Context()), id, req.EnvironmentId, req.GatewayId)
	if err != nil {
		writeModelError(w, r, "deploy model", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, gwconv.ConvertModelToSpecLLMDeploymentResponse(d))
}

func (c *modelController) ListModelDeployments(w http.ResponseWriter, r *http.Request) {
	id, ok := modelIDParam(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	if _, err := c.deployments.ModelID(ctx, ouID, id); err != nil {
		writeModelError(w, r, "list model deployments", err)
		return
	}
	c.listDeployments(w, r, ouID, id)
}

func (c *modelController) listDeployments(w http.ResponseWriter, r *http.Request, ouID string, id uuid.UUID) {
	ds, err := c.deployments.ListDeployments(r.Context(), ouID, id,
		optionalQuery(r, "environmentId"), optionalQuery(r, "gatewayId"), optionalQuery(r, "status"))
	if err != nil {
		writeModelError(w, r, "list deployments", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.ConvertModelToSpecLLMDeploymentResponses(ds))
}

func (c *modelController) UndeployModel(w http.ResponseWriter, r *http.Request) {
	id, ok := modelIDParam(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	d, err := c.deployments.UndeployModel(r.Context(), modkit.OrgID(r.Context()), id, q.Get("deploymentId"), q.Get("gatewayId"))
	if err != nil {
		writeModelError(w, r, "undeploy model", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.ConvertModelToSpecLLMDeploymentResponse(d))
}

func (c *modelController) ListModelAPIKeys(w http.ResponseWriter, r *http.Request) {
	id, ok := modelIDParam(w, r)
	if !ok {
		return
	}
	resp, err := c.keys.ListAPIKeys(r.Context(), modkit.OrgID(r.Context()), id)
	if err != nil {
		writeModelError(w, r, "list model API keys", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *modelController) CreateModelAPIKey(w http.ResponseWriter, r *http.Request) {
	id, ok := modelIDParam(w, r)
	if !ok {
		return
	}
	var req gwspec.CreateLLMAPIKeyRequest
	if !decode(w, r, &req) {
		return
	}
	if deref(req.Name) == "" && deref(req.DisplayName) == "" {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "At least one of 'name' or 'displayName' must be provided", "", httpx.ErrCodeValidation)
		return
	}
	resp, err := c.keys.CreateAPIKey(r.Context(), modkit.OrgID(r.Context()), id, &gwmodels.CreateAPIKeyRequest{
		Name: deref(req.Name), DisplayName: deref(req.DisplayName), ExpiresAt: req.ExpiresAt,
	})
	if err != nil {
		writeModelError(w, r, "create model API key", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, resp)
}

func (c *modelController) RotateModelAPIKey(w http.ResponseWriter, r *http.Request) {
	id, ok := modelIDParam(w, r)
	if !ok {
		return
	}
	var req gwspec.RotateLLMAPIKeyRequest
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	resp, err := c.keys.RotateAPIKey(r.Context(), modkit.OrgID(r.Context()), id, r.PathValue("keyName"),
		&gwmodels.RotateAPIKeyRequest{DisplayName: req.DisplayName, ExpiresAt: req.ExpiresAt})
	if err != nil {
		writeModelError(w, r, "rotate model API key", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *modelController) RevokeModelAPIKey(w http.ResponseWriter, r *http.Request) {
	id, ok := modelIDParam(w, r)
	if !ok {
		return
	}
	if err := c.keys.RevokeAPIKey(r.Context(), modkit.OrgID(r.Context()), id, r.PathValue("keyName")); err != nil {
		writeModelError(w, r, "revoke model API key", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Model endpoints ---------------------------------------------------------------------------------------------

func endpointInput(id, name string, description *string, version, context string, vhost, format *string,
	security *gwspec.ModelEndpointSecurity, transformers []gwspec.ModelEndpointTransformer, policies []gwspec.GatewayPolicy,
) *gwsvc.ModelEndpointInput {
	in := &gwsvc.ModelEndpointInput{
		Handle: id, Name: name, Description: deref(description), Version: version, Context: context, VHost: vhost,
		InboundFormat: deref(format), Policies: policiesFromSpec(policies), TransformersSet: transformers != nil,
	}
	if security != nil {
		in.SecurityEnabled = security.Enabled
	}
	for _, t := range transformers {
		in.Transformers = append(in.Transformers, gwmodels.ModelEndpointTransformer{
			ProviderID: t.ProviderId, Template: t.Template, Type: t.Type, Version: t.Version, Params: t.Params,
		})
	}
	return in
}

func endpointResponse(v *gwsvc.ModelEndpointView) gwspec.ModelEndpointResponse {
	resp := gwspec.ModelEndpointResponse{Status: strPtr(v.Status)}
	for _, b := range v.BaseURLs {
		resp.BaseUrls = append(resp.BaseUrls, gwspec.ModelEndpointBaseUrl{
			GatewayId: b.GatewayID, GatewayName: strPtr(b.GatewayName), EnvironmentIds: b.EnvironmentIDs, Url: b.URL,
		})
	}
	sort.Slice(resp.BaseUrls, func(i, j int) bool { return resp.BaseUrls[i].Url < resp.BaseUrls[j].Url })
	if v.Endpoint == nil {
		enabled := true
		resp.Id = gwmodels.DefaultModelEndpointHandle
		resp.Name = gwmodels.DefaultModelEndpointName
		resp.Context = gwmodels.DefaultModelEndpointContext
		resp.InboundFormat = gwmodels.ModelInboundOpenAI
		resp.Security = &gwspec.ModelEndpointSecurity{Enabled: &enabled}
		resp.Reserved = true
		return resp
	}
	e := v.Endpoint
	c := e.Configuration
	enabled := c.Security.Enabled
	id := e.UUID.String()
	resp.Uuid = &id
	resp.Id, resp.Name, resp.Context, resp.InboundFormat = c.Handle, c.Name, c.Context, c.InboundFormat
	resp.Version, resp.Vhost, resp.Description = strPtr(c.Version), c.VHost, strPtr(e.Description)
	resp.Security = &gwspec.ModelEndpointSecurity{Enabled: &enabled}
	resp.Policies = policiesToSpec(c.Policies)
	for _, t := range c.Transformers {
		resp.Transformers = append(resp.Transformers, gwspec.ModelEndpointTransformer{
			ProviderId: t.ProviderID, Template: t.Template, Type: t.Type, Version: t.Version, Params: t.Params,
		})
	}
	if e.Artifact != nil {
		resp.CreatedAt, resp.UpdatedAt = &e.Artifact.CreatedAt, &e.Artifact.UpdatedAt
	}
	return resp
}

func (c *modelController) ListModelEndpoints(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit, offset := pageParams(r)
	var env *uuid.UUID
	if e := r.URL.Query().Get("environmentId"); e != "" {
		id, err := uuid.Parse(e)
		if err != nil {
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "environmentId must be a UUID", "", httpx.ErrCodeValidation)
			return
		}
		env = &id
	}
	views, total, err := c.models.ListModelEndpoints(ctx, modkit.OrgID(ctx), env, limit, offset)
	if err != nil {
		writeModelError(w, r, "list model endpoints", err)
		return
	}
	out := make([]gwspec.ModelEndpointResponse, 0, len(views))
	for _, v := range views {
		out = append(out, endpointResponse(v))
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwspec.ModelEndpointListResponse{
		Endpoints: out, Total: int32(total), Limit: int32(limit), Offset: int32(offset),
	})
}

func (c *modelController) CreateModelEndpoint(w http.ResponseWriter, r *http.Request) {
	var req gwspec.CreateModelEndpointRequest
	if !decode(w, r, &req) {
		return
	}
	in := endpointInput(req.Id, req.Name, req.Description, req.Version, req.Context, req.Vhost, req.InboundFormat,
		req.Security, req.Transformers, req.Policies)
	v, err := c.models.CreateModelEndpoint(r.Context(), modkit.OrgID(r.Context()), "system", in)
	if err != nil {
		writeModelError(w, r, "create model endpoint", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, endpointResponse(v))
}

func (c *modelController) GetModelEndpoint(w http.ResponseWriter, r *http.Request) {
	v, err := c.models.GetModelEndpoint(r.Context(), modkit.OrgID(r.Context()), r.PathValue("endpointId"))
	if err != nil {
		writeModelError(w, r, "get model endpoint", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, endpointResponse(v))
}

func (c *modelController) UpdateModelEndpoint(w http.ResponseWriter, r *http.Request) {
	var req gwspec.UpdateModelEndpointRequest
	if !decode(w, r, &req) {
		return
	}
	in := endpointInput(req.Id, req.Name, req.Description, req.Version, req.Context, req.Vhost, req.InboundFormat,
		req.Security, req.Transformers, req.Policies)
	v, err := c.models.UpdateModelEndpoint(r.Context(), modkit.OrgID(r.Context()), r.PathValue("endpointId"), in)
	if err != nil {
		writeModelError(w, r, "update model endpoint", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, endpointResponse(v))
}

func (c *modelController) DeleteModelEndpoint(w http.ResponseWriter, r *http.Request) {
	if err := c.models.DeleteModelEndpoint(r.Context(), modkit.OrgID(r.Context()), r.PathValue("endpointId")); err != nil {
		writeModelError(w, r, "delete model endpoint", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *modelController) DeployModelEndpoint(w http.ResponseWriter, r *http.Request) {
	var req gwspec.ModelDeployRequest
	if !decode(w, r, &req) {
		return
	}
	d, err := c.deployments.DeployModelEndpoint(r.Context(), modkit.OrgID(r.Context()), r.PathValue("endpointId"), req.EnvironmentId, req.GatewayId)
	if err != nil {
		writeModelError(w, r, "deploy model endpoint", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, gwconv.ConvertModelToSpecLLMDeploymentResponse(d))
}

func (c *modelController) ListModelEndpointDeployments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	id, err := c.deployments.EndpointID(ctx, ouID, r.PathValue("endpointId"))
	if err != nil {
		writeModelError(w, r, "list model endpoint deployments", err)
		return
	}
	c.listDeployments(w, r, ouID, id)
}

func (c *modelController) UndeployModelEndpoint(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d, err := c.deployments.UndeployModelEndpoint(r.Context(), modkit.OrgID(r.Context()), r.PathValue("endpointId"), q.Get("deploymentId"), q.Get("gatewayId"))
	if err != nil {
		writeModelError(w, r, "undeploy model endpoint", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.ConvertModelToSpecLLMDeploymentResponse(d))
}
