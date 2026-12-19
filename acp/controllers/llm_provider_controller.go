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
	"math"
	"net/http"
	"strconv"

	"github.com/wso2/agent-manager/acp/middleware"
	"github.com/wso2/agent-manager/acp/models"
	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
	"github.com/wso2/agent-manager/acp/pkg/logger"
	"github.com/wso2/agent-manager/acp/repositories"
	"github.com/wso2/agent-manager/acp/services"
	"github.com/wso2/agent-manager/acp/utils"
)

// LLMProviderController serves /llm-providers.
type LLMProviderController interface {
	DetachLLMProvider(w http.ResponseWriter, r *http.Request)
	ListLLMProviders(w http.ResponseWriter, r *http.Request)
	GetLLMProvider(w http.ResponseWriter, r *http.Request)
	CreateLLMProvider(w http.ResponseWriter, r *http.Request)
	UpdateLLMProvider(w http.ResponseWriter, r *http.Request)
	DeleteLLMProvider(w http.ResponseWriter, r *http.Request)
}

type llmProviderController struct {
	providers services.LLMProviderService
	managed   services.ManagedLookup
	detacher  services.ManagedDetacher
}

// NewLLMProviderController returns the provider controller.
func NewLLMProviderController(providers services.LLMProviderService, managed services.ManagedLookup, detacher services.ManagedDetacher) LLMProviderController {
	return &llmProviderController{providers: providers, managed: managed, detacher: detacher}
}

// writeProviderError answers a provider service error.
func writeProviderError(w http.ResponseWriter, err error, fallbackMsg string) {
	switch {
	case writeManagedError(w, err):
	case errors.Is(err, utils.ErrLLMProviderNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound,
			"LLM provider not found", err.Error(), utils.ErrCodeLLMProviderNotFound)
	case errors.Is(err, utils.ErrLLMProviderExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"LLM provider already exists", err.Error(), utils.ErrCodeProviderAlreadyExists)
	case errors.Is(err, utils.ErrLLMProviderUsedByModels):
		var used *repositories.LLMProviderUsedByModelsError
		var data any
		if errors.As(err, &used) {
			models := make([]map[string]string, 0, len(used.Models))
			for _, m := range used.Models {
				models = append(models, map[string]string{"model": m})
			}
			data = map[string]any{"models": models} // the shape the endpoint 409s send
		}
		httpx.WriteErrorResponseWithData(w, http.StatusConflict, err.Error(), "", utils.ErrCodeLLMProviderUsedByModels, data)
	default:
		HandleCommonErrors(w, err, fallbackMsg)
	}
}

// listParams reads limit and offset, answering 400 for a bad one.
func listParams(w http.ResponseWriter, r *http.Request) (limit, offset int, ok bool) {
	query := r.URL.Query()
	limit, offset = utils.DefaultLimit, utils.DefaultOffset
	var err error
	if v := query.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < utils.MinLimit || limit > utils.MaxLimit {
			httpx.WriteErrorResponse(w, http.StatusBadRequest,
				fmt.Sprintf("Invalid limit parameter: must be between %d and %d", utils.MinLimit, utils.MaxLimit))
			return 0, 0, false
		}
	}
	if v := query.Get("offset"); v != "" {
		if offset, err = strconv.Atoi(v); err != nil || offset < utils.MinOffset || offset > math.MaxInt32 {
			httpx.WriteErrorResponse(w, http.StatusBadRequest,
				fmt.Sprintf("Invalid offset parameter: must be between %d and %d", utils.MinOffset, math.MaxInt32))
			return 0, 0, false
		}
	}
	return limit, offset, true
}

func (c *llmProviderController) ListLLMProviders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit, offset, ok := listParams(w, r)
	if !ok {
		return
	}
	providers, total, err := c.providers.List(ctx, middleware.OUIDFromRequest(r), int32(limit), int32(offset))
	if err != nil {
		logger.GetLogger(ctx).Error("ListLLMProviders: failed to list providers", "error", err)
		writeProviderError(w, err, "Failed to list LLM providers")
		return
	}
	ids := make([]string, 0, len(providers))
	for _, x := range providers {
		ids = append(ids, x.UUID)
	}
	managed, err := managedStatuses(ctx, c.managed, models.ManagedKindLLMProvider, ids...)
	if err != nil {
		HandleCommonErrors(w, err, "Failed to read the managed status")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderList(providers, managed, int32(limit), int32(offset), total))
}

func (c *llmProviderController) GetLLMProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := c.providers.Get(ctx, middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamProviderID))
	if err != nil {
		logger.GetLogger(ctx).Error("GetLLMProvider: failed to get provider", "error", err)
		writeProviderError(w, err, "Failed to get LLM provider")
		return
	}
	managed, err := managedStatuses(ctx, c.managed, models.ManagedKindLLMProvider, p.UUID)
	if err != nil {
		HandleCommonErrors(w, err, "Failed to read the managed status")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderDocument(p, true, managed))
}

func (c *llmProviderController) CreateLLMProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	body, err := io.ReadAll(io.LimitReader(r.Body, maxProviderDocumentBytes))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	in, err := llmProviderFromDocument(body)
	if err != nil {
		log.Debug("CreateLLMProvider: invalid document", "error", err)
		writeDocumentError(w, err)
		return
	}
	p, err := c.providers.Create(ctx, middleware.OUIDFromRequest(r), in)
	if err != nil {
		log.Error("CreateLLMProvider: failed to create provider", "error", err)
		writeProviderError(w, err, "Failed to create LLM provider")
		return
	}
	managed := writtenStatuses(ctx, c.managed, models.ManagedKindLLMProvider, p.UUID)
	httpx.WriteSuccessResponse(w, http.StatusCreated, llmProviderDocument(p, true, managed))
}

func (c *llmProviderController) UpdateLLMProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	handle := r.PathValue(utils.PathParamProviderID)
	body, err := io.ReadAll(io.LimitReader(r.Body, maxProviderDocumentBytes))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	in, err := llmProviderFromDocument(body)
	if err != nil {
		log.Debug("UpdateLLMProvider: invalid document", "error", err)
		writeDocumentError(w, err)
		return
	}
	if in.Handle != handle {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "metadata.name does not match the LLM provider in the path")
		return
	}
	p, err := c.providers.Update(ctx, middleware.OUIDFromRequest(r), in)
	if err != nil {
		log.Error("UpdateLLMProvider: failed to update provider", "error", err)
		writeProviderError(w, err, "Failed to update LLM provider")
		return
	}
	managed := writtenStatuses(ctx, c.managed, models.ManagedKindLLMProvider, p.UUID)
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderDocument(p, true, managed))
}

func (c *llmProviderController) DeleteLLMProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := c.providers.Delete(ctx, middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamProviderID)); err != nil {
		// A refused delete (in use, not found) is the caller's to resolve, not a server fault.
		var refused *modkit.Error
		if (errors.As(err, &refused) && refused.Status < http.StatusInternalServerError) ||
			errors.Is(err, utils.ErrLLMProviderUsedByModels) || errors.Is(err, utils.ErrLLMProviderNotFound) {
			logger.GetLogger(ctx).Warn("DeleteLLMProvider: delete refused", "error", err)
		} else {
			logger.GetLogger(ctx).Error("DeleteLLMProvider: failed to delete provider", "error", err)
		}
		writeProviderError(w, err, "Failed to delete LLM provider")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusNoContent, "")
}

// DetachLLMProvider ends a module's management of the LLM provider; it stays, as one users may change or delete.
func (c *llmProviderController) DetachLLMProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID, handle := middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamProviderID)
	// Read before detaching, so nothing that can fail runs after the detach commits. Detached, the row is no
	// longer managed.
	p, err := c.providers.Get(ctx, ouID, handle)
	if err != nil {
		writeProviderError(w, err, "Failed to read the LLM provider")
		return
	}
	if err := c.detacher.AdminDetach(ctx, ouID, models.ManagedKindLLMProvider, handle); err != nil {
		writeProviderError(w, err, "Failed to detach the LLM provider")
		return
	}
	managed := map[string]*models.ManagedStatus{}
	httpx.WriteSuccessResponse(w, http.StatusOK, llmProviderDocument(p, true, managed))
}
