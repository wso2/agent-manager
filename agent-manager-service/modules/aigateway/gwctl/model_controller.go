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
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// ModelController serves Models, model endpoints and Model API keys as documents.
type ModelController interface {
	ListModels(w http.ResponseWriter, r *http.Request)
	CreateModel(w http.ResponseWriter, r *http.Request)
	GetModel(w http.ResponseWriter, r *http.Request)
	UpdateModel(w http.ResponseWriter, r *http.Request)
	ListModelConsumers(w http.ResponseWriter, r *http.Request)
	DeleteModel(w http.ResponseWriter, r *http.Request)
	ListModelEndpointAPIKeys(w http.ResponseWriter, r *http.Request)
	CreateModelEndpointAPIKey(w http.ResponseWriter, r *http.Request)
	RotateModelEndpointAPIKey(w http.ResponseWriter, r *http.Request)
	RevokeModelEndpointAPIKey(w http.ResponseWriter, r *http.Request)

	ListModelEndpoints(w http.ResponseWriter, r *http.Request)
	CreateModelEndpoint(w http.ResponseWriter, r *http.Request)
	GetModelEndpoint(w http.ResponseWriter, r *http.Request)
	UpdateModelEndpoint(w http.ResponseWriter, r *http.Request)
	DeleteModelEndpoint(w http.ResponseWriter, r *http.Request)
}

type modelController struct {
	models      *gwsvc.ModelService
	deployments *gwsvc.ModelDeploymentService
	keys        *gwsvc.ModelEndpointAPIKeyService
	perms       *gwsvc.Permissions
}

// NewModelController creates the Model controller.
func NewModelController(
	models *gwsvc.ModelService, deployments *gwsvc.ModelDeploymentService, keys *gwsvc.ModelEndpointAPIKeyService,
	perms *gwsvc.Permissions,
) ModelController {
	return &modelController{models: models, deployments: deployments, keys: keys, perms: perms}
}

// canDeploy refuses a create or update that places the artifact on gateways when the caller lacks model:deploy.
// Placement rides on the document (spec.gateways), so no route can declare the permission.
func (c *modelController) canDeploy(w http.ResponseWriter, r *http.Request) bool {
	if c.perms == nil || c.perms.Can(r.Context(), strings.TrimPrefix(gwperm.ModelDeploy, gwperm.Namespace+":")) {
		return true
	}
	modkit.AuditDetail(r.Context(), "reason", "missing-deploy-scope")
	httpx.WriteErrorResponseWithReason(w, http.StatusForbidden,
		"Placing it on gateways (spec.gateways) needs the "+gwperm.Scope(gwperm.ModelDeploy)+" permission", "", "FORBIDDEN")
	return false
}

// boundAgentsErrorBody is the 409 a change that would break bound agents gets: the usual error body, plus the
// bindings in additionalData.affectedBindings, so a client can list them and repeat the change with force=true.
type boundAgentsErrorBody struct {
	Message        string `json:"message"`
	Code           string `json:"code"`
	AdditionalData struct {
		AffectedBindings []gwerr.BoundAgentUse `json:"affectedBindings"`
	} `json:"additionalData"`
}

func writeBoundAgentsError(w http.ResponseWriter, code string, err *gwerr.BoundAgentsError) {
	body := boundAgentsErrorBody{Message: err.Error(), Code: code}
	body.AdditionalData.AffectedBindings = err.Uses
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(body)
}

// endpointModelsErrorBody is the 409 for an endpoint change, delete or undeploy refused because of its Models:
// additionalData.models names each, with why for MODEL_ENDPOINT_UNSERVABLE. Neither code can be forced.
type endpointModelsErrorBody struct {
	Message        string `json:"message"`
	Code           string `json:"code"`
	AdditionalData struct {
		Models []gwerr.EndpointModel `json:"models"`
	} `json:"additionalData"`
}

func writeEndpointModelsError(w http.ResponseWriter, code string, err *gwerr.EndpointModelsError) {
	body := endpointModelsErrorBody{Message: err.Error(), Code: code}
	body.AdditionalData.Models = err.Models
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(body)
}

// forceRequested reports whether the caller asked, with ?force=true, to apply a change that breaks bound agents.
func forceRequested(r *http.Request) bool {
	force, _ := strconv.ParseBool(r.URL.Query().Get("force"))
	return force
}

// affectedWarnings renders the agent bindings a forced change broke, for status.warnings, and records them in the
// audit record.
func affectedWarnings(ctx context.Context, uses []gwerr.BoundAgentUse) []string {
	if len(uses) == 0 {
		return nil
	}
	names := make([]string, 0, len(uses))
	for _, u := range uses {
		names = append(names, u.AgentName+"/"+u.ConfigurationName)
	}
	modkit.AuditDetail(ctx, "forced", true)
	modkit.AuditDetail(ctx, "affectedBindings", names)
	return []string{"Changed with force: agent model configurations " + strings.Join(names, ", ") +
		" were bound to what changed; their operators must update the agents' URL, model name or request format"}
}

// writeModelError maps a Model service error to its status. Messages of caller errors are the error's own text,
// which names the field or the blocker.
func writeModelError(w http.ResponseWriter, r *http.Request, op string, err error) {
	// An import is the gateway's: 403 ARTIFACT_READ_ONLY for a placement change, 409 ARTIFACT_DEPLOYED for a delete
	// while a gateway runs it.
	if writeArtifactGuardError(w, err) {
		return
	}
	var endpointModels *gwerr.EndpointModelsError
	if errors.As(err, &endpointModels) {
		code := "MODEL_ENDPOINT_IN_USE"
		if errors.Is(err, gwerr.ErrModelEndpointUnservable) {
			code = "MODEL_ENDPOINT_UNSERVABLE"
		}
		writeEndpointModelsError(w, code, endpointModels)
		return
	}
	var bound *gwerr.BoundAgentsError
	if errors.As(err, &bound) {
		code := "MODEL_IN_USE"
		if errors.Is(err, gwerr.ErrModelEndpointInUse) {
			code = "MODEL_ENDPOINT_IN_USE"
		}
		writeBoundAgentsError(w, code, bound)
		return
	}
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
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "MODEL_NAME_TAKEN")
	case errors.Is(err, gwerr.ErrModelInUse):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "MODEL_IN_USE")
	case errors.Is(err, gwerr.ErrModelKeyAgentManaged):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "AGENT_MANAGED_KEY")
	case errors.Is(err, gwerr.ErrEndpointKeyUncheckable):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "ENDPOINT_KEY_UNCHECKABLE")
	case errors.Is(err, gwerr.ErrModelNotOnGateway):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "PREREQUISITE_NOT_DEPLOYED")
	case errors.Is(err, gwerr.ErrModelProviderRouteClosed):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "PROVIDER_ROUTE_CLOSED")
	case errors.Is(err, gwerr.ErrModelEndpointExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "MODEL_ENDPOINT_EXISTS")
	case errors.Is(err, gwerr.ErrModelEndpointReserved):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, err.Error(), "", "RESERVED_ENDPOINT")
	case errors.Is(err, gwerr.ErrModelEndpointInUse):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "MODEL_ENDPOINT_IN_USE")
	case errors.Is(err, gwerr.ErrContextInUse):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "CONTEXT_IN_USE")
	case errors.Is(err, gwerr.ErrDeploymentNotActive):
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, httpx.ErrConflict):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, err.Error(), "", "GATEWAY_PLACEMENT")
	default:
		logger.GetLogger(r.Context()).Error(op+": failed", "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to "+op)
	}
}

func decode[T any](w http.ResponseWriter, r *http.Request, into *T) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, maxDocumentBytes)).Decode(into); err != nil {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Invalid request body: "+err.Error(), "", httpx.ErrCodeValidation)
		return false
	}
	return true
}

func readDocument(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return nil, false
	}
	return body, true
}

func writeModelDocumentError(w http.ResponseWriter, r *http.Request, op string, err error) {
	if errors.Is(err, gwconv.ErrDocument) {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, err.Error(), "", httpx.ErrCodeValidation)
		return
	}
	writeModelError(w, r, op, err)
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

func pagination(limit, offset int, total int64) gwspec.Pagination {
	lim, off, tot := int32(limit), int32(offset), int32(total)
	return gwspec.Pagination{Limit: &lim, Offset: &off, Total: &tot}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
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

// modelID resolves the {modelId} path value, a Model's name or UUID.
func (c *modelController) modelID(w http.ResponseWriter, r *http.Request, op string) (uuid.UUID, bool) {
	id, err := c.models.ResolveModel(r.Context(), modkit.OrgID(r.Context()), r.PathValue("modelId"))
	if err != nil {
		writeModelError(w, r, op, err)
		return uuid.Nil, false
	}
	return id, true
}

// --- Models --------------------------------------------------------------------------------------------------------

func (c *modelController) ListModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	limit, offset := pageParams(r)
	q := r.URL.Query()
	var filter gwmodels.ModelListFilter
	if p := q.Get("provider"); p != "" {
		id, err := c.models.ProviderID(ctx, ouID, p)
		if err != nil {
			writeModelError(w, r, "list models", err)
			return
		}
		filter.ProviderID = &id
	}
	filter.Endpoint = q.Get("endpoint")
	if d := q.Get("deployed"); d != "" {
		deployed, err := strconv.ParseBool(d)
		if err != nil {
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "deployed must be true or false", "", httpx.ErrCodeValidation)
			return
		}
		filter.Deployed = &deployed
	}
	var gateway *string
	if g := q.Get("gateway"); g != "" {
		gateway = &g
	}
	views, total, err := c.models.ListModels(ctx, ouID, filter, gateway, limit, offset)
	if err != nil {
		writeModelError(w, r, "list models", err)
		return
	}
	docs := make([]gwspec.ModelDocument, 0, len(views))
	for _, v := range views {
		docs = append(docs, modelDocument(v))
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwspec.ModelListResponse{
		Count: int32(len(docs)), List: docs, Pagination: pagination(limit, offset, total),
	})
}

// resolveGatewayHandles turns the handles in spec.gateways into gateway UUIDs before anything else reads them, so
// the placement checks and the services compare UUIDs. A refusal writes the 400.
func (c *modelController) resolveGatewayHandles(w http.ResponseWriter, r *http.Request, op string, handles []string) ([]string, bool) {
	if handles == nil {
		return nil, true // absent: the placement is left alone
	}
	ctx := r.Context()
	resolved, err := c.deployments.ResolveGatewayHandles(modkit.OrgID(ctx), handles)
	if err == nil {
		return resolved, true
	}
	if errors.Is(err, httpx.ErrInvalidInput) {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	logger.GetLogger(ctx).Error(op+": failed to resolve spec.gateways", "error", err)
	httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to resolve the gateways")
	return nil, false
}

// CreateModel creates a Model and, when spec.gateways names any, places it there. The placement is checked first,
// as on an update: when no requested gateway can take the Model, nothing is created and the call fails. A gateway
// that still fails during the deploy is reported in status.warnings.
func (c *modelController) CreateModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	body, ok := readDocument(w, r)
	if !ok {
		return
	}
	doc, _, err := decodeModelDocument(body)
	if err != nil {
		writeModelDocumentError(w, r, "create model", err)
		return
	}
	if len(doc.Spec.Gateways) > 0 && !c.canDeploy(w, r) {
		return
	}
	if doc.Spec.Gateways, ok = c.resolveGatewayHandles(w, r, "create model", doc.Spec.Gateways); !ok {
		return
	}
	// A placement that would be refused creates nothing: check it before saving, as an update does.
	if len(doc.Spec.Gateways) > 0 {
		if err := c.checkPlacement(r, ouID, doc); err != nil {
			writeModelError(w, r, "create model", err)
			return
		}
	}
	v, err := c.models.CreateModel(ctx, ouID, callerSubject(ctx), modelInputFromDocument(doc))
	if err != nil {
		writeModelError(w, r, "create model", err)
		return
	}
	var warnings []string
	if len(doc.Spec.Gateways) > 0 {
		results, err := c.deployments.PlaceModel(ctx, ouID, v.Model.UUID, doc.Spec.Gateways)
		warnings = append(warnings, placementWarnings(results)...)
		if err != nil && len(warnings) == 0 {
			warnings = []string{"not deployed: " + err.Error()}
		}
		if v, err = c.models.GetModel(ctx, ouID, v.Model.UUID); err != nil {
			writeModelError(w, r, "create model", err)
			return
		}
	}
	out := modelDocument(v)
	if len(warnings) > 0 {
		out.Status.Warnings = warnings
	}
	modkit.AuditResource(ctx, "model", v.Model.UUID.String(), v.Model.Configuration.Handle)
	httpx.WriteSuccessResponse(w, http.StatusCreated, out)
}

func (c *modelController) GetModel(w http.ResponseWriter, r *http.Request) {
	id, ok := c.modelID(w, r, "get model")
	if !ok {
		return
	}
	v, err := c.models.GetModel(r.Context(), modkit.OrgID(r.Context()), id)
	if err != nil {
		writeModelError(w, r, "get model", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelDocument(v))
}

// UpdateModel replaces a Model's spec. A declared spec.gateways places it on exactly those gateways; the call
// fails when none of them could be reached, and reports the others in status.warnings.
func (c *modelController) UpdateModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	id, ok := c.modelID(w, r, "update model")
	if !ok {
		return
	}
	body, ok := readDocument(w, r)
	if !ok {
		return
	}
	doc, d, err := decodeModelDocument(body)
	if err != nil {
		writeModelDocumentError(w, r, "update model", err)
		return
	}
	if d.gatewaysDeclared && !c.canDeploy(w, r) {
		return
	}
	if doc.Spec.Gateways, ok = c.resolveGatewayHandles(w, r, "update model", doc.Spec.Gateways); !ok {
		return
	}
	current, err := c.models.GetModel(ctx, ouID, id)
	if err != nil {
		writeModelError(w, r, "update model", err)
		return
	}
	if doc.Metadata.Name != current.Model.Configuration.Handle {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "metadata.name does not match the Model in the path", "", httpx.ErrCodeValidation)
		return
	}
	// An import's placement is the gateway's: a list that moves it is refused before anything is saved, and one
	// that echoes it changes nothing.
	if current.Model.Imported() && d.gatewaysDeclared {
		if _, err := c.deployments.PlaceModel(ctx, ouID, id, doc.Spec.Gateways); err != nil {
			writeModelError(w, r, "update model", err)
			return
		}
		d.gatewaysDeclared = false
	}
	// A placement that would be refused saves nothing: check it against the new spec first, including that it
	// doesn't take the Model off a gateway agents are bound to it on.
	if d.gatewaysDeclared {
		if err := c.deployments.CheckModelRemoval(ctx, ouID, id, doc.Spec.Gateways); err != nil {
			writeModelError(w, r, "update model", err)
			return
		}
	}
	if d.gatewaysDeclared && len(doc.Spec.Gateways) > 0 {
		if err := c.checkPlacement(r, ouID, doc); err != nil {
			writeModelError(w, r, "update model", err)
			return
		}
	}
	in := modelInputFromDocument(doc)
	in.Force = forceRequested(r)
	v, err := c.models.UpdateModel(ctx, ouID, id, in)
	if err != nil {
		writeModelError(w, r, "update model", err)
		return
	}
	warnings := affectedWarnings(ctx, v.Affected)
	if d.gatewaysDeclared {
		gateways := doc.Spec.Gateways
		if gateways == nil {
			gateways = []string{}
		}
		results, err := c.deployments.PlaceModel(ctx, ouID, id, gateways)
		if err != nil {
			writeModelError(w, r, "update model", err)
			return
		}
		warnings = append(warnings, placementWarnings(results)...)
		if v, err = c.models.GetModel(ctx, ouID, id); err != nil {
			writeModelError(w, r, "update model", err)
			return
		}
	}
	out := modelDocument(v)
	if len(warnings) > 0 {
		out.Status.Warnings = warnings
	}
	modkit.AuditResource(ctx, "model", id.String(), v.Model.Configuration.Handle)
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// checkPlacement checks a Model document's spec.gateways against its own endpoints and targets.
func (c *modelController) checkPlacement(r *http.Request, ouID string, doc gwspec.ModelDocument) error {
	providers := make([]uuid.UUID, 0, len(doc.Spec.Targets))
	seen := map[uuid.UUID]bool{}
	for _, t := range doc.Spec.Targets {
		id, err := c.models.ProviderID(r.Context(), ouID, t.Provider)
		if err != nil {
			return err
		}
		if !seen[id] {
			seen[id] = true
			providers = append(providers, id)
		}
	}
	endpoints := doc.Spec.Endpoints
	if len(endpoints) == 0 {
		endpoints = []string{gwmodels.DefaultModelEndpointHandle}
	}
	return c.deployments.CheckModelPlacement(r.Context(), ouID, endpoints, providers, doc.Spec.Gateways)
}

func (c *modelController) DeleteModel(w http.ResponseWriter, r *http.Request) {
	id, ok := c.modelID(w, r, "delete model")
	if !ok {
		return
	}
	if err := c.models.DeleteModel(r.Context(), modkit.OrgID(r.Context()), id); err != nil {
		writeModelError(w, r, "delete model", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Model API keys ------------------------------------------------------------------------------------------------

// ListModelConsumers handles GET /models/{modelId}/consumers: the agent model configurations bound to the Model.
func (c *modelController) ListModelConsumers(w http.ResponseWriter, r *http.Request) {
	id, ok := c.modelID(w, r, "list model consumers")
	if !ok {
		return
	}
	consumers, err := c.models.ListModelConsumers(r.Context(), modkit.OrgID(r.Context()), id)
	if err != nil {
		writeModelError(w, r, "list model consumers", err)
		return
	}
	items := make([]gwspec.ModelConsumerItem, 0, len(consumers))
	for _, m := range consumers {
		item := gwspec.ModelConsumerItem{
			ConsumerType: "agent", ConsumerName: m.AgentName, ProjectName: m.ProjectName,
			ConfigurationName: m.ConfigurationName, EndpointName: m.Endpoint,
		}
		if m.APIKeyName != "" {
			item.ApiKeyName = strPtr(m.APIKeyName)
		}
		items = append(items, item)
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwspec.ModelConsumerListResponse{Consumers: items, Total: int32(len(items))})
}

func (c *modelController) ListModelEndpointAPIKeys(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("endpointId")
	resp, err := c.keys.ListAPIKeys(r.Context(), modkit.OrgID(r.Context()), id)
	if err != nil {
		writeModelError(w, r, "list model endpoint API keys", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *modelController) CreateModelEndpointAPIKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("endpointId")
	var req gwspec.CreateLLMAPIKeyRequest
	if !decode(w, r, &req) {
		return
	}
	if deref(req.Name) == "" && deref(req.DisplayName) == "" {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "At least one of 'name' or 'displayName' must be provided", "", httpx.ErrCodeValidation)
		return
	}
	resp, err := c.keys.CreateUserAPIKey(r.Context(), modkit.OrgID(r.Context()), id, &gwmodels.CreateAPIKeyRequest{
		Name: deref(req.Name), DisplayName: deref(req.DisplayName), ExpiresAt: req.ExpiresAt,
	})
	if err != nil {
		writeModelError(w, r, "create model endpoint API key", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, resp)
}

func (c *modelController) RotateModelEndpointAPIKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("endpointId")
	var req gwspec.RotateLLMAPIKeyRequest
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	resp, err := c.keys.RotateUserAPIKey(r.Context(), modkit.OrgID(r.Context()), id, r.PathValue("keyName"),
		&gwmodels.RotateAPIKeyRequest{DisplayName: req.DisplayName, ExpiresAt: req.ExpiresAt})
	if err != nil {
		writeModelError(w, r, "rotate model endpoint API key", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *modelController) RevokeModelEndpointAPIKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("endpointId")
	if err := c.keys.RevokeUserAPIKey(r.Context(), modkit.OrgID(r.Context()), id, r.PathValue("keyName")); err != nil {
		writeModelError(w, r, "revoke model endpoint API key", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Model endpoints -----------------------------------------------------------------------------------------------

// refuseReserved answers 403 for a write to the reserved `openai` endpoint, which each gateway provisions.
func refuseReserved(w http.ResponseWriter, r *http.Request) bool {
	if r.PathValue("endpointId") != gwmodels.DefaultModelEndpointHandle {
		return false
	}
	httpx.WriteErrorResponseWithReason(w, http.StatusForbidden,
		"The openai model endpoint is provisioned by each gateway and is read-only here", "", "RESERVED_ENDPOINT")
	return true
}

func (c *modelController) ListModelEndpoints(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit, offset := pageParams(r)
	views, total, err := c.models.ListModelEndpoints(ctx, modkit.OrgID(ctx), nil, limit, offset)
	if err != nil {
		writeModelError(w, r, "list model endpoints", err)
		return
	}
	docs := make([]gwspec.ModelEndpointDocument, 0, len(views))
	for _, v := range views {
		docs = append(docs, modelEndpointDocument(v))
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwspec.ModelEndpointListResponse{
		Count: int32(len(docs)), List: docs, Pagination: pagination(limit, offset, total),
	})
}

func (c *modelController) CreateModelEndpoint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	body, ok := readDocument(w, r)
	if !ok {
		return
	}
	doc, _, err := decodeModelEndpointDocument(body)
	if err != nil {
		writeModelDocumentError(w, r, "create model endpoint", err)
		return
	}
	if len(doc.Spec.Gateways) > 0 && !c.canDeploy(w, r) {
		return
	}
	if doc.Spec.Gateways, ok = c.resolveGatewayHandles(w, r, "create model endpoint", doc.Spec.Gateways); !ok {
		return
	}
	v, err := c.models.CreateModelEndpoint(ctx, ouID, callerSubject(ctx), endpointInputFromDocument(doc))
	if err != nil {
		writeModelError(w, r, "create model endpoint", err)
		return
	}
	var warnings []string
	if len(doc.Spec.Gateways) > 0 {
		handle := v.Endpoint.Configuration.Handle
		results, err := c.deployments.PlaceModelEndpoint(ctx, ouID, handle, doc.Spec.Gateways)
		warnings = append(warnings, placementWarnings(results)...)
		if err != nil && len(warnings) == 0 {
			warnings = []string{"not deployed: " + err.Error()}
		}
		if v, err = c.models.GetModelEndpoint(ctx, ouID, handle); err != nil {
			writeModelError(w, r, "create model endpoint", err)
			return
		}
	}
	out := modelEndpointDocument(v)
	if len(warnings) > 0 {
		out.Status.Warnings = warnings
	}
	modkit.AuditResource(ctx, "model-endpoint", v.Endpoint.UUID.String(), v.Endpoint.Configuration.Handle)
	httpx.WriteSuccessResponse(w, http.StatusCreated, out)
}

func (c *modelController) GetModelEndpoint(w http.ResponseWriter, r *http.Request) {
	v, err := c.models.GetModelEndpoint(r.Context(), modkit.OrgID(r.Context()), r.PathValue("endpointId"))
	if err != nil {
		writeModelError(w, r, "get model endpoint", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelEndpointDocument(v))
}

func (c *modelController) UpdateModelEndpoint(w http.ResponseWriter, r *http.Request) {
	if refuseReserved(w, r) {
		return
	}
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	ref := r.PathValue("endpointId")
	body, ok := readDocument(w, r)
	if !ok {
		return
	}
	doc, d, err := decodeModelEndpointDocument(body)
	if err != nil {
		writeModelDocumentError(w, r, "update model endpoint", err)
		return
	}
	if d.gatewaysDeclared && !c.canDeploy(w, r) {
		return
	}
	if doc.Spec.Gateways, ok = c.resolveGatewayHandles(w, r, "update model endpoint", doc.Spec.Gateways); !ok {
		return
	}
	current, err := c.models.GetModelEndpoint(ctx, ouID, ref)
	if err != nil {
		writeModelError(w, r, "update model endpoint", err)
		return
	}
	if doc.Metadata.Name != current.Endpoint.Configuration.Handle {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "metadata.name does not match the model endpoint in the path", "", httpx.ErrCodeValidation)
		return
	}
	// A placement that would be refused saves nothing: a gateway of an environment the endpoint is placed in can't
	// be swapped for another in the same request.
	if d.gatewaysDeclared && !current.Endpoint.Imported() {
		if err := c.deployments.CheckModelEndpointPlacement(ctx, ouID, current.Endpoint.UUID, doc.Spec.Gateways); err != nil {
			writeModelError(w, r, "update model endpoint", err)
			return
		}
	}
	in := endpointInputFromDocument(doc)
	in.Force = forceRequested(r)
	v, err := c.models.UpdateModelEndpoint(ctx, ouID, ref, in)
	if err != nil {
		writeModelError(w, r, "update model endpoint", err)
		return
	}
	warnings := affectedWarnings(ctx, v.Affected)
	if d.gatewaysDeclared {
		gateways := doc.Spec.Gateways
		if gateways == nil {
			gateways = []string{}
		}
		results, err := c.deployments.PlaceModelEndpoint(ctx, ouID, ref, gateways)
		if err != nil {
			writeModelError(w, r, "update model endpoint", err)
			return
		}
		warnings = append(warnings, placementWarnings(results)...)
		if v, err = c.models.GetModelEndpoint(ctx, ouID, ref); err != nil {
			writeModelError(w, r, "update model endpoint", err)
			return
		}
	}
	out := modelEndpointDocument(v)
	if len(warnings) > 0 {
		out.Status.Warnings = warnings
	}
	modkit.AuditResource(ctx, "model-endpoint", v.Endpoint.UUID.String(), v.Endpoint.Configuration.Handle)
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

func (c *modelController) DeleteModelEndpoint(w http.ResponseWriter, r *http.Request) {
	if refuseReserved(w, r) {
		return
	}
	if err := c.models.DeleteModelEndpoint(r.Context(), modkit.OrgID(r.Context()), r.PathValue("endpointId")); err != nil {
		writeModelError(w, r, "delete model endpoint", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
