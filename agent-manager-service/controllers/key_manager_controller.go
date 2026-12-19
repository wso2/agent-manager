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
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// KeyManagerController defines HTTP handlers for an organization's key managers.
type KeyManagerController interface {
	ListKeyManagers(w http.ResponseWriter, r *http.Request)
	CreateKeyManager(w http.ResponseWriter, r *http.Request)
	GetKeyManager(w http.ResponseWriter, r *http.Request)
	UpdateKeyManager(w http.ResponseWriter, r *http.Request)
	DeleteKeyManager(w http.ResponseWriter, r *http.Request)
	DiscoverKeyManagerEndpoints(w http.ResponseWriter, r *http.Request)
}

type keyManagerController struct {
	svc services.KeyManagerService
}

// NewKeyManagerController creates a key manager controller.
func NewKeyManagerController(svc services.KeyManagerService) KeyManagerController {
	return &keyManagerController{svc: svc}
}

// ListKeyManagers handles GET /key-managers.
func (c *keyManagerController) ListKeyManagers(w http.ResponseWriter, r *http.Request) {
	page, ok := readPage(w, r)
	if !ok {
		return
	}
	resp, err := c.svc.List(r.Context(), middleware.OUIDFromRequest(r), page)
	if err != nil {
		writeKeyManagerError(w, r, err, "Failed to list key managers")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// CreateKeyManager handles POST /key-managers.
func (c *keyManagerController) CreateKeyManager(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeKeyManagerRequest(w, r, "")
	if !ok {
		return
	}
	resp, err := c.svc.Create(r.Context(), middleware.OUIDFromRequest(r), req.Name, req)
	if err != nil {
		writeKeyManagerError(w, r, err, "Failed to register the key manager")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusCreated, resp)
}

// GetKeyManager handles GET /key-managers/{keyManagerName}.
func (c *keyManagerController) GetKeyManager(w http.ResponseWriter, r *http.Request) {
	resp, err := c.svc.Get(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamKeyManagerName))
	if err != nil {
		writeKeyManagerError(w, r, err, "Failed to get the key manager")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// UpdateKeyManager handles PUT /key-managers/{keyManagerName}.
func (c *keyManagerController) UpdateKeyManager(w http.ResponseWriter, r *http.Request) {
	handle := r.PathValue(utils.PathParamKeyManagerName)
	req, ok := decodeKeyManagerRequest(w, r, handle)
	if !ok {
		return
	}
	resp, err := c.svc.Update(r.Context(), middleware.OUIDFromRequest(r), handle, req)
	if err != nil {
		writeKeyManagerError(w, r, err, "Failed to update the key manager")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// DeleteKeyManager handles DELETE /key-managers/{keyManagerName}.
func (c *keyManagerController) DeleteKeyManager(w http.ResponseWriter, r *http.Request) {
	if err := c.svc.Delete(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamKeyManagerName)); err != nil {
		writeKeyManagerError(w, r, err, "Failed to delete the key manager")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// readPage reads the optional limit and offset query parameters of a list. A limit left out lists
// every item. It writes the 400 itself and reports false on a bad value.
func readPage(w http.ResponseWriter, r *http.Request) (repositories.Page, bool) {
	var page repositories.Page
	for _, p := range []struct {
		name     string
		min, max int
		into     *int
	}{{"limit", utils.MinLimit, utils.MaxLimit, &page.Limit}, {"offset", utils.MinOffset, math.MaxInt32, &page.Offset}} {
		raw := r.URL.Query().Get(p.name)
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < p.min || n > p.max {
			utils.WriteErrorResponse(w, http.StatusBadRequest, fmt.Sprintf("Invalid %s parameter: must be between %d and %d.", p.name, p.min, p.max))
			return page, false
		}
		*p.into = n
	}
	return page, true
}

// DiscoverKeyManagerEndpoints handles POST /key-managers/discover.
func (c *keyManagerController) DiscoverKeyManagerEndpoints(w http.ResponseWriter, r *http.Request) {
	var body spec.KeyManagerDiscoveryRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	resp, err := c.svc.Discover(r.Context(), body.Url)
	if err != nil {
		writeKeyManagerError(w, r, err, "Failed to read the discovery document")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// decodeKeyManagerRequest reads a posted key manager (see decodeNamedRequest).
func decodeKeyManagerRequest(w http.ResponseWriter, r *http.Request, pathName string) (*spec.KeyManagerRequest, bool) {
	var req spec.KeyManagerRequest
	ok := decodeNamedRequest(w, r, &req, func() string { return req.Name }, "key manager", pathName)
	return &req, ok
}

func writeKeyManagerError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	switch {
	case errors.Is(err, utils.ErrKeyManagerNotFound):
		utils.WriteErrorResponse(w, http.StatusNotFound, "Key manager not found")
	case errors.Is(err, utils.ErrOrganizationNotFound):
		utils.WriteErrorResponse(w, http.StatusNotFound, "Organization not found")
	case errors.Is(err, utils.ErrKeyManagerHasOAuth2Keys):
		utils.WriteErrorResponse(w, http.StatusConflict, "OAuth2 keys still use this key manager. Delete them first.")
	case errors.Is(err, utils.ErrKeyManagerRegistrationInUse):
		utils.WriteErrorResponse(w, http.StatusConflict, "OAuth2 keys on this key manager are reached through its "+
			"registration endpoint, so it cannot change while they exist. Delete them first, or add another key manager.")
	case errors.Is(err, utils.ErrKeyManagerTokenEndpointInUse):
		utils.WriteErrorResponse(w, http.StatusConflict, "OAuth2 keys on this key manager send their consumer secrets "+
			"to its token endpoint, so it cannot change while they exist. Delete them first, or add another key manager.")
	case errors.Is(err, utils.ErrKeyManagerHandleTaken):
		utils.WriteErrorResponse(w, http.StatusConflict, "A key manager with that name already exists in this organization.")
	case errors.Is(err, utils.ErrKeyManagerImmutable):
		// The service's message says what is fixed and what to do instead.
		utils.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, utils.ErrConflict):
		utils.WriteErrorResponse(w, http.StatusConflict, "The key manager changed while you were editing it. Reload it and try again.")
	case utils.IsValidationError(err) != nil:
		logger.GetLogger(r.Context()).Warn(fallback, "error", err)
		utils.WriteValidationErrorResponse(w, err)
	case errors.Is(err, audit.ErrRecorderUnavailable):
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		utils.WriteErrorResponse(w, http.StatusServiceUnavailable, "Audit trail unavailable; the change was not applied")
	default:
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		utils.WriteErrorResponse(w, http.StatusInternalServerError, fallback)
	}
}
