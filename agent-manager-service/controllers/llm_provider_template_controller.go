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
	"io"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// LLMProviderTemplateController serves /llm-provider-templates.
type LLMProviderTemplateController interface {
	ReleaseLLMProviderTemplate(w http.ResponseWriter, r *http.Request)
	ListLLMProviderTemplates(w http.ResponseWriter, r *http.Request)
	GetLLMProviderTemplate(w http.ResponseWriter, r *http.Request)
	CreateLLMProviderTemplate(w http.ResponseWriter, r *http.Request)
	UpdateLLMProviderTemplate(w http.ResponseWriter, r *http.Request)
	DeleteLLMProviderTemplate(w http.ResponseWriter, r *http.Request)
}

type llmProviderTemplateController struct {
	templates services.LLMProviderTemplateService
	managed   services.ManagedLookup
	releaser  services.ManagedReleaser
}

// NewLLMProviderTemplateController returns the template controller.
func NewLLMProviderTemplateController(templates services.LLMProviderTemplateService, managed services.ManagedLookup, releaser services.ManagedReleaser) LLMProviderTemplateController {
	return &llmProviderTemplateController{templates: templates, managed: managed, releaser: releaser}
}

// writeTemplateError answers a template service error.
func writeTemplateError(w http.ResponseWriter, err error, fallbackMsg string) {
	switch {
	case writeManagedError(w, err):
	case errors.Is(err, utils.ErrLLMProviderTemplateNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound,
			"LLM provider template not found", err.Error(), utils.ErrCodeTemplateNotFound)
	case errors.Is(err, utils.ErrLLMProviderTemplateExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"LLM provider template already exists", err.Error(), utils.ErrCodeTemplateAlreadyExists)
	case errors.Is(err, utils.ErrLLMProviderTemplateInUse):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"LLM provider template is in use", err.Error(), utils.ErrCodeTemplateInUse)
	case errors.Is(err, utils.ErrLLMProviderTemplateReadOnly):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Built-in LLM provider templates cannot be changed or deleted", err.Error(), utils.ErrCodeTemplateReadOnly)
	default:
		HandleCommonErrors(w, err, fallbackMsg)
	}
}

func (c *llmProviderTemplateController) ListLLMProviderTemplates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit, offset, ok := listParams(w, r)
	if !ok {
		return
	}

	templates, total, err := c.templates.List(ctx, middleware.OUIDFromRequest(r), int32(limit), int32(offset))
	if err != nil {
		logger.GetLogger(ctx).Error("ListLLMProviderTemplates: failed to list templates", "error", err)
		writeTemplateError(w, err, "Failed to list LLM provider templates")
		return
	}
	ids := make([]string, 0, len(templates))
	for _, x := range templates {
		ids = append(ids, x.UUID)
	}
	managed, err := managedStatuses(ctx, c.managed, models.ManagedKindLLMProviderTemplate, ids...)
	if err != nil {
		HandleCommonErrors(w, err, "Failed to read the managed status")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderTemplateList(templates, managed, int32(limit), int32(offset), total))
}

func (c *llmProviderTemplateController) GetLLMProviderTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := c.templates.Get(ctx, middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamTemplateID))
	if err != nil {
		logger.GetLogger(ctx).Error("GetLLMProviderTemplate: failed to get template", "error", err)
		writeTemplateError(w, err, "Failed to get LLM provider template")
		return
	}
	managed, err := managedStatuses(ctx, c.managed, models.ManagedKindLLMProviderTemplate, t.UUID)
	if err != nil {
		HandleCommonErrors(w, err, "Failed to read the managed status")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderTemplateDocument(t, managed))
}

func (c *llmProviderTemplateController) CreateLLMProviderTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	body, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	in, err := llmProviderTemplateFromDocument(body)
	if err != nil {
		log.Debug("CreateLLMProviderTemplate: invalid document", "error", err)
		writeDocumentError(w, err)
		return
	}
	t, err := c.templates.Create(ctx, middleware.OUIDFromRequest(r), in)
	if err != nil {
		log.Error("CreateLLMProviderTemplate: failed to create template", "error", err)
		writeTemplateError(w, err, "Failed to create LLM provider template")
		return
	}
	managed := writtenStatuses(ctx, c.managed, models.ManagedKindLLMProviderTemplate, t.UUID)
	httpx.WriteSuccessResponse(w, http.StatusCreated, llmProviderTemplateDocument(t, managed))
}

func (c *llmProviderTemplateController) UpdateLLMProviderTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	handle := r.PathValue(utils.PathParamTemplateID)
	body, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	in, err := llmProviderTemplateFromDocument(body)
	if err != nil {
		log.Debug("UpdateLLMProviderTemplate: invalid document", "error", err)
		writeDocumentError(w, err)
		return
	}
	if in.Handle != handle {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "metadata.name does not match the LLM provider template in the path")
		return
	}
	t, err := c.templates.Update(ctx, middleware.OUIDFromRequest(r), in)
	if err != nil {
		log.Error("UpdateLLMProviderTemplate: failed to update template", "error", err)
		writeTemplateError(w, err, "Failed to update LLM provider template")
		return
	}
	managed := writtenStatuses(ctx, c.managed, models.ManagedKindLLMProviderTemplate, t.UUID)
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderTemplateDocument(t, managed))
}

func (c *llmProviderTemplateController) DeleteLLMProviderTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := c.templates.Delete(ctx, middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamTemplateID)); err != nil {
		logger.GetLogger(ctx).Error("DeleteLLMProviderTemplate: failed to delete template", "error", err)
		writeTemplateError(w, err, "Failed to delete LLM provider template")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusNoContent, "")
}

// ReleaseLLMProviderTemplate ends a module's management of the LLM provider template; it stays, as one users may change or delete.
func (c *llmProviderTemplateController) ReleaseLLMProviderTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID, handle := middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamTemplateID)
	// Read before releasing, so nothing that can fail runs after the release commits. Released, the row is no
	// longer managed.
	t, err := c.templates.Get(ctx, ouID, handle)
	if err != nil {
		writeTemplateError(w, err, "Failed to read the LLM provider template")
		return
	}
	if err := c.releaser.AdminRelease(ctx, ouID, models.ManagedKindLLMProviderTemplate, handle); err != nil {
		writeTemplateError(w, err, "Failed to release the LLM provider template")
		return
	}
	managed := map[string]*models.ManagedStatus{}
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderTemplateDocument(t, managed))
}
