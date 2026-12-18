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

package controllers

import (
	"errors"
	"net/http"

	// "strconv"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/modelv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// The path parameters of the Model and model endpoint routes.
const (
	pathParamModelID    = "modelId"
	pathParamEndpointID = "endpointId"
)

// ModelController serves /models and /model-endpoints.
type ModelController interface {
	ListModels(w http.ResponseWriter, r *http.Request)
	GetModel(w http.ResponseWriter, r *http.Request)
	CreateModel(w http.ResponseWriter, r *http.Request)
	UpdateModel(w http.ResponseWriter, r *http.Request)
	DeleteModel(w http.ResponseWriter, r *http.Request)
	ListModelEndpoints(w http.ResponseWriter, r *http.Request)
	GetModelEndpoint(w http.ResponseWriter, r *http.Request)
	CreateModelEndpoint(w http.ResponseWriter, r *http.Request)
	UpdateModelEndpoint(w http.ResponseWriter, r *http.Request)
	DeleteModelEndpoint(w http.ResponseWriter, r *http.Request)
	DetachModelEndpoint(w http.ResponseWriter, r *http.Request)
	DetachModel(w http.ResponseWriter, r *http.Request)
}

type modelController struct {
	svc      services.ModelService
	managed  services.ManagedLookup
	detacher services.ManagedDetacher
}

// NewModelController returns the Model controller.
func NewModelController(svc services.ModelService, managed services.ManagedLookup, detacher services.ManagedDetacher) ModelController {
	return &modelController{svc: svc, managed: managed, detacher: detacher}
}

// writeModelError answers a Model or model endpoint service error.
func writeModelError(w http.ResponseWriter, err error, fallbackMsg string) {
	var refusal *modelv1.Refusal
	var inUse *repositories.ModelEndpointInUseError
	switch {
	case writeManagedError(w, err):
	case errors.As(err, &refusal):
		httpx.WriteErrorResponseWithData(w, http.StatusConflict, refusal.Message, "", refusal.Code, refusal.Data)
	case errors.As(err, &inUse):
		models := make([]map[string]string, 0, len(inUse.Models))
		for _, m := range inUse.Models {
			models = append(models, map[string]string{"model": m})
		}
		httpx.WriteErrorResponseWithData(w, http.StatusConflict, err.Error(), "", utils.ErrCodeModelEndpointInUse,
			map[string]any{"models": models})
	case errors.Is(err, utils.ErrModelNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound, "Model not found", err.Error(), utils.ErrCodeModelNotFound)
	case errors.Is(err, utils.ErrModelExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "Model already exists", err.Error(), utils.ErrCodeModelAlreadyExists)
	case errors.Is(err, utils.ErrModelNameInUse):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "Another Model has this modelName", err.Error(), utils.ErrCodeModelNameInUse)
	case errors.Is(err, utils.ErrModelEndpointNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound, "Model endpoint not found", err.Error(), utils.ErrCodeModelEndpointNotFound)
	case errors.Is(err, utils.ErrModelEndpointExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "Model endpoint already exists", err.Error(),
			utils.ErrCodeModelEndpointAlreadyExists)
	case errors.Is(err, utils.ErrModelEndpointContextTaken):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "Another model endpoint has this context", err.Error(),
			utils.ErrCodeModelEndpointContextTaken)
	case errors.Is(err, utils.ErrModelEndpointBuiltIn):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "The built-in model endpoint is read-only", err.Error(),
			utils.ErrCodeModelEndpointBuiltIn)
	default:
		HandleCommonErrors(w, err, fallbackMsg)
	}
}

// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
// // forceRequested reads ?force=true: apply a change that only breaks what bound consumers call.
// func forceRequested(r *http.Request) bool {
// 	force, _ := strconv.ParseBool(r.URL.Query().Get("force"))
// 	return force
// }

func (c *modelController) ListModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit, offset, ok := listParams(w, r)
	if !ok {
		return
	}
	filter := repositories.ModelFilter{Provider: r.URL.Query().Get("provider"), Endpoint: r.URL.Query().Get("endpoint")}
	all, total, err := c.svc.ListModels(ctx, middleware.OUIDFromRequest(r), filter, int32(limit), int32(offset))
	if err != nil {
		logger.GetLogger(ctx).Error("ListModels: failed to list Models", "error", err)
		writeModelError(w, err, "Failed to list Models")
		return
	}
	ids := make([]string, 0, len(all))
	for _, m := range all {
		ids = append(ids, m.UUID)
	}
	managed, err := managedStatuses(ctx, c.managed, models.ManagedKindModel, ids...)
	if err != nil {
		HandleCommonErrors(w, err, "Failed to read the managed status")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelList(all, managed, int32(limit), int32(offset), total))
}

func (c *modelController) GetModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	m, err := c.svc.GetModel(ctx, middleware.OUIDFromRequest(r), r.PathValue(pathParamModelID))
	if err != nil {
		writeModelError(w, err, "Failed to get the Model")
		return
	}
	managed, err := managedStatuses(ctx, c.managed, models.ManagedKindModel, m.UUID)
	if err != nil {
		HandleCommonErrors(w, err, "Failed to read the managed status")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelDocument(m, managed))
}

func (c *modelController) CreateModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var doc apiv1.ModelDocument
	if !readDocument(w, r, &doc, func() (string, string, string) { return doc.ApiVersion, doc.Kind, doc.Metadata.Name },
		kindModel, "Model", "") {
		return
	}
	in := modelInput(&doc)
	m, err := c.svc.CreateModel(ctx, middleware.OUIDFromRequest(r), in)
	if err != nil {
		logger.GetLogger(ctx).Error("CreateModel: failed to create the Model", "error", err)
		writeModelError(w, err, "Failed to create the Model")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, modelDocument(m, writtenStatuses(ctx, c.managed, models.ManagedKindModel, m.UUID)))
}

func (c *modelController) UpdateModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var doc apiv1.ModelDocument
	if !readDocument(w, r, &doc, func() (string, string, string) { return doc.ApiVersion, doc.Kind, doc.Metadata.Name },
		kindModel, "Model", r.PathValue(pathParamModelID)) {
		return
	}
	in := modelInput(&doc)
	m, err := c.svc.UpdateModel(ctx, middleware.OUIDFromRequest(r), in, modelv1.Options{ /* [agent-model-binding] Force: forceRequested(r) */ })
	if err != nil {
		logger.GetLogger(ctx).Error("UpdateModel: failed to update the Model", "error", err)
		writeModelError(w, err, "Failed to update the Model")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelDocument(m, writtenStatuses(ctx, c.managed, models.ManagedKindModel, m.UUID)))
}

func (c *modelController) DeleteModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := c.svc.DeleteModel(ctx, middleware.OUIDFromRequest(r), r.PathValue(pathParamModelID)); err != nil {
		logger.GetLogger(ctx).Error("DeleteModel: failed to delete the Model", "error", err)
		writeModelError(w, err, "Failed to delete the Model")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusNoContent, "")
}

func (c *modelController) ListModelEndpoints(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit, offset, ok := listParams(w, r)
	if !ok {
		return
	}
	all, total, err := c.svc.ListModelEndpoints(ctx, middleware.OUIDFromRequest(r), int32(limit), int32(offset))
	if err != nil {
		logger.GetLogger(ctx).Error("ListModelEndpoints: failed to list model endpoints", "error", err)
		writeModelError(w, err, "Failed to list model endpoints")
		return
	}
	ids := make([]string, 0, len(all))
	for _, e := range all {
		ids = append(ids, e.UUID)
	}
	managed, err := managedStatuses(ctx, c.managed, models.ManagedKindModelEndpoint, ids...)
	if err != nil {
		HandleCommonErrors(w, err, "Failed to read the managed status")
		return
	}
	list := make([]apiv1.ModelEndpointDocument, 0, len(all))
	for _, e := range all {
		list = append(list, modelEndpointDocument(e, managed))
	}
	l, o := int32(limit), int32(offset)
	httpx.WriteSuccessResponse(w, http.StatusOK, apiv1.ModelEndpointListResponse{
		Count: int32(len(list)), List: list, Pagination: apiv1.Pagination{Limit: &l, Offset: &o, Total: &total},
	})
}

func (c *modelController) GetModelEndpoint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	e, err := c.svc.GetModelEndpoint(ctx, middleware.OUIDFromRequest(r), r.PathValue(pathParamEndpointID))
	if err != nil {
		writeModelError(w, err, "Failed to get the model endpoint")
		return
	}
	managed, err := managedStatuses(ctx, c.managed, models.ManagedKindModelEndpoint, e.UUID)
	if err != nil {
		HandleCommonErrors(w, err, "Failed to read the managed status")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelEndpointDocument(e, managed))
}

func (c *modelController) CreateModelEndpoint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var doc apiv1.ModelEndpointDocument
	if !readDocument(w, r, &doc, func() (string, string, string) { return doc.ApiVersion, doc.Kind, doc.Metadata.Name },
		kindModelEndpoint, "model endpoint", "") {
		return
	}
	in := modelEndpointInput(&doc)
	e, err := c.svc.CreateModelEndpoint(ctx, middleware.OUIDFromRequest(r), in)
	if err != nil {
		logger.GetLogger(ctx).Error("CreateModelEndpoint: failed to create the model endpoint", "error", err)
		writeModelError(w, err, "Failed to create the model endpoint")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, modelEndpointDocument(e, writtenStatuses(ctx, c.managed, models.ManagedKindModelEndpoint, e.UUID)))
}

func (c *modelController) UpdateModelEndpoint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var doc apiv1.ModelEndpointDocument
	if !readDocument(w, r, &doc, func() (string, string, string) { return doc.ApiVersion, doc.Kind, doc.Metadata.Name },
		kindModelEndpoint, "model endpoint", r.PathValue(pathParamEndpointID)) {
		return
	}
	in := modelEndpointInput(&doc)
	e, err := c.svc.UpdateModelEndpoint(ctx, middleware.OUIDFromRequest(r), in, modelv1.Options{ /* [agent-model-binding] Force: forceRequested(r) */ })
	if err != nil {
		logger.GetLogger(ctx).Error("UpdateModelEndpoint: failed to update the model endpoint", "error", err)
		writeModelError(w, err, "Failed to update the model endpoint")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelEndpointDocument(e, writtenStatuses(ctx, c.managed, models.ManagedKindModelEndpoint, e.UUID)))
}

func (c *modelController) DeleteModelEndpoint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := c.svc.DeleteModelEndpoint(ctx, middleware.OUIDFromRequest(r), r.PathValue(pathParamEndpointID)); err != nil {
		logger.GetLogger(ctx).Error("DeleteModelEndpoint: failed to delete the model endpoint", "error", err)
		writeModelError(w, err, "Failed to delete the model endpoint")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusNoContent, "")
}

func (c *modelController) DetachModelEndpoint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID, handle := middleware.OUIDFromRequest(r), r.PathValue(pathParamEndpointID)
	// Read before detaching, so nothing that can fail runs after the detach commits. Detached, the row is no
	// longer managed.
	e, err := c.svc.GetModelEndpoint(ctx, ouID, handle)
	if err != nil {
		writeModelError(w, err, "Failed to read the model endpoint")
		return
	}
	if err := c.detacher.AdminDetach(ctx, ouID, models.ManagedKindModelEndpoint, handle); err != nil {
		writeModelError(w, err, "Failed to detach the model endpoint")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelEndpointDocument(e, map[string]*models.ManagedStatus{}))
}

func (c *modelController) DetachModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID, handle := middleware.OUIDFromRequest(r), r.PathValue(pathParamModelID)
	// Read before detaching, so nothing that can fail runs after the detach commits.
	m, err := c.svc.GetModel(ctx, ouID, handle)
	if err != nil {
		writeModelError(w, err, "Failed to read the Model")
		return
	}
	if err := c.detacher.AdminDetach(ctx, ouID, models.ManagedKindModel, handle); err != nil {
		writeModelError(w, err, "Failed to detach the Model")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, modelDocument(m, map[string]*models.ManagedStatus{}))
}
