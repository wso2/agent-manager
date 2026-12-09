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
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// LLMProviderTemplateController serves /llm-provider-templates.
type LLMProviderTemplateController interface {
	ListLLMProviderTemplates(w http.ResponseWriter, r *http.Request)
	GetLLMProviderTemplate(w http.ResponseWriter, r *http.Request)
	CreateLLMProviderTemplate(w http.ResponseWriter, r *http.Request)
	UpdateLLMProviderTemplate(w http.ResponseWriter, r *http.Request)
	DeleteLLMProviderTemplate(w http.ResponseWriter, r *http.Request)
}

type llmProviderTemplateController struct {
	templates services.LLMProviderTemplateService
}

// NewLLMProviderTemplateController returns the template controller.
func NewLLMProviderTemplateController(templates services.LLMProviderTemplateService) LLMProviderTemplateController {
	return &llmProviderTemplateController{templates: templates}
}

// writeTemplateError answers a template service error.
func writeTemplateError(w http.ResponseWriter, err error, fallbackMsg string) {
	switch {
	case errors.Is(err, utils.ErrLLMProviderTemplateNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound,
			"LLM provider template not found", err.Error(), utils.ErrCodeTemplateNotFound)
	case errors.Is(err, utils.ErrLLMProviderTemplateExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"LLM provider template already exists", err.Error(), utils.ErrCodeTemplateAlreadyExists)
	case errors.Is(err, utils.ErrLLMProviderTemplateReadOnly):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Built-in LLM provider templates cannot be changed or deleted", err.Error(), utils.ErrCodeTemplateReadOnly)
	default:
		HandleCommonErrors(w, err, fallbackMsg)
	}
}

func (c *llmProviderTemplateController) ListLLMProviderTemplates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := r.URL.Query()
	limit, offset := utils.DefaultLimit, utils.DefaultOffset
	var err error
	if v := query.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < utils.MinLimit || limit > utils.MaxLimit {
			httpx.WriteErrorResponse(w, http.StatusBadRequest,
				fmt.Sprintf("Invalid limit parameter: must be between %d and %d", utils.MinLimit, utils.MaxLimit))
			return
		}
	}
	if v := query.Get("offset"); v != "" {
		if offset, err = strconv.Atoi(v); err != nil || offset < utils.MinOffset {
			httpx.WriteErrorResponse(w, http.StatusBadRequest,
				fmt.Sprintf("Invalid offset parameter: must be %d or greater", utils.MinOffset))
			return
		}
	}

	templates, total, err := c.templates.List(ctx, middleware.OUIDFromRequest(r), int32(limit), int32(offset))
	if err != nil {
		logger.GetLogger(ctx).Error("ListLLMProviderTemplates: failed to list templates", "error", err)
		writeTemplateError(w, err, "Failed to list LLM provider templates")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderTemplateList(templates, int32(limit), int32(offset), total))
}

func (c *llmProviderTemplateController) GetLLMProviderTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := c.templates.Get(ctx, middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamTemplateID))
	if err != nil {
		logger.GetLogger(ctx).Error("GetLLMProviderTemplate: failed to get template", "error", err)
		writeTemplateError(w, err, "Failed to get LLM provider template")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderTemplateDocument(t))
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
	httpx.WriteSuccessResponse(w, http.StatusCreated, llmProviderTemplateDocument(t))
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
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderTemplateDocument(t))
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
