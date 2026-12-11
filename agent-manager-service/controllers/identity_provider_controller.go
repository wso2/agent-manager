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
	"math"
	"net/http"
	"strconv"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// IdentityProviderController defines HTTP handlers for an organization's identity providers.
type IdentityProviderController interface {
	ListIdentityProviders(w http.ResponseWriter, r *http.Request)
	CreateIdentityProvider(w http.ResponseWriter, r *http.Request)
	GetIdentityProvider(w http.ResponseWriter, r *http.Request)
	UpdateIdentityProvider(w http.ResponseWriter, r *http.Request)
	DeleteIdentityProvider(w http.ResponseWriter, r *http.Request)
	DiscoverIdentityProviderEndpoints(w http.ResponseWriter, r *http.Request)
}

type identityProviderController struct {
	svc services.IdentityProviderService
}

// NewIdentityProviderController creates an identity provider controller.
func NewIdentityProviderController(svc services.IdentityProviderService) IdentityProviderController {
	return &identityProviderController{svc: svc}
}

// ListIdentityProviders handles GET /identity-providers.
func (c *identityProviderController) ListIdentityProviders(w http.ResponseWriter, r *http.Request) {
	page, ok := readPage(w, r)
	if !ok {
		return
	}
	resp, err := c.svc.List(r.Context(), middleware.OUIDFromRequest(r), page)
	if err != nil {
		writeIdentityProviderError(w, r, err, "Failed to list identity providers")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// CreateIdentityProvider handles POST /identity-providers.
func (c *identityProviderController) CreateIdentityProvider(w http.ResponseWriter, r *http.Request) {
	doc, ok := decodeIdentityProviderDocument(w, r, "")
	if !ok {
		return
	}
	resp, err := c.svc.Create(r.Context(), middleware.OUIDFromRequest(r), doc.Metadata.Name, &doc.Spec)
	if err != nil {
		writeIdentityProviderError(w, r, err, "Failed to register the identity provider")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, resp)
}

// GetIdentityProvider handles GET /identity-providers/{identityProviderName}.
func (c *identityProviderController) GetIdentityProvider(w http.ResponseWriter, r *http.Request) {
	resp, err := c.svc.Get(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamIdentityProviderName))
	if err != nil {
		writeIdentityProviderError(w, r, err, "Failed to get the identity provider")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// UpdateIdentityProvider handles PUT /identity-providers/{identityProviderName}.
func (c *identityProviderController) UpdateIdentityProvider(w http.ResponseWriter, r *http.Request) {
	handle := r.PathValue(utils.PathParamIdentityProviderName)
	doc, ok := decodeIdentityProviderDocument(w, r, handle)
	if !ok {
		return
	}
	resp, err := c.svc.Update(r.Context(), middleware.OUIDFromRequest(r), handle, &doc.Spec)
	if err != nil {
		writeIdentityProviderError(w, r, err, "Failed to update the identity provider")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// DeleteIdentityProvider handles DELETE /identity-providers/{identityProviderName}.
func (c *identityProviderController) DeleteIdentityProvider(w http.ResponseWriter, r *http.Request) {
	if err := c.svc.Delete(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamIdentityProviderName)); err != nil {
		writeIdentityProviderError(w, r, err, "Failed to delete the identity provider")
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
			httpx.WriteErrorResponse(w, http.StatusBadRequest, fmt.Sprintf("Invalid %s parameter: must be between %d and %d.", p.name, p.min, p.max))
			return page, false
		}
		*p.into = n
	}
	return page, true
}

// DiscoverIdentityProviderEndpoints handles POST /identity-providers/discover.
func (c *identityProviderController) DiscoverIdentityProviderEndpoints(w http.ResponseWriter, r *http.Request) {
	var body apiv1.IdentityProviderDiscoveryRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	resp, err := c.svc.Discover(r.Context(), body.Url)
	if err != nil {
		writeIdentityProviderError(w, r, err, "Failed to read the discovery document")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// decodeIdentityProviderDocument reads a posted IdentityProvider document (see readDocument).
func decodeIdentityProviderDocument(w http.ResponseWriter, r *http.Request, pathName string) (*apiv1.IdentityProviderDocument, bool) {
	var doc apiv1.IdentityProviderDocument
	ok := readDocument(w, r, &doc, func() (string, string, string) { return doc.ApiVersion, doc.Kind, doc.Metadata.Name },
		utils.KindIdentityProvider, "identity provider", pathName)
	return &doc, ok
}

func writeIdentityProviderError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	switch {
	case errors.Is(err, utils.ErrIdentityProviderNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Identity provider not found")
	case errors.Is(err, utils.ErrOrganizationNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Organization not found")
	case errors.Is(err, utils.ErrIdentityProviderHasOAuth2Keys):
		httpx.WriteErrorResponse(w, http.StatusConflict, "OAuth2 keys still use this identity provider. Delete them first.")
	case errors.Is(err, utils.ErrIdentityProviderRegistrationInUse):
		httpx.WriteErrorResponse(w, http.StatusConflict, "OAuth2 keys on this identity provider are reached through its "+
			"registration endpoint, so it cannot change while they exist. Delete them first, or add another identity provider.")
	case errors.Is(err, utils.ErrIdentityProviderHandleTaken):
		httpx.WriteErrorResponse(w, http.StatusConflict, "An identity provider with that name already exists in this organization.")
	case errors.Is(err, utils.ErrIdentityProviderImmutable):
		// The service's message says what is fixed and what to do instead.
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, httpx.ErrConflict):
		httpx.WriteErrorResponse(w, http.StatusConflict, "The identity provider changed while you were editing it. Reload it and try again.")
	case httpx.IsValidationError(err) != nil:
		logger.GetLogger(r.Context()).Warn(fallback, "error", err)
		httpx.WriteValidationErrorResponse(w, err)
	case errors.Is(err, audit.ErrRecorderUnavailable):
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		httpx.WriteErrorResponse(w, http.StatusServiceUnavailable, "Audit trail unavailable; the change was not applied")
	default:
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, fallback)
	}
}
