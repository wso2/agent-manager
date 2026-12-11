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

package aihub

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// PathParamPortalHandle is the path parameter that names an API portal.
const PathParamPortalHandle = "portalHandle"

// maxAPIPortalRequestBytes bounds the JSON bodies of the portal routes.
const maxAPIPortalRequestBytes = 64 << 10

// Controller serves the API portal registry.
type Controller interface {
	ListAPIPortals(w http.ResponseWriter, r *http.Request)
	CreateAPIPortal(w http.ResponseWriter, r *http.Request)
	GetAPIPortal(w http.ResponseWriter, r *http.Request)
	UpdateAPIPortal(w http.ResponseWriter, r *http.Request)
	DeleteAPIPortal(w http.ResponseWriter, r *http.Request)
	CheckAPIPortalConnection(w http.ResponseWriter, r *http.Request)
}

type controller struct {
	portals    RegistryService
	connection ConnectionService
}

// NewController creates the API portal registry's Controller.
func NewController(portals RegistryService, connection ConnectionService) Controller {
	return &controller{portals: portals, connection: connection}
}

func (c *controller) ListAPIPortals(w http.ResponseWriter, r *http.Request) {
	limit := intQueryParam(r, "limit", defaultListLimit)
	if limit < 1 || limit > maxListLimit {
		limit = defaultListLimit
	}
	offset := intQueryParam(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	// The response reports the offset as a 32-bit integer.
	if offset > math.MaxInt32 {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "offset is too large")
		return
	}
	list, err := c.portals.List(r.Context(), modkit.OrgID(r.Context()))
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to list API portals")
		return
	}
	list = matchPortals(list, r.URL.Query().Get("query"))
	httpx.WriteSuccessResponse(w, http.StatusOK, toAPIPortalList(list, limit, offset))
}

// matchPortals keeps the portals whose name, handle or URL contains the search, case-insensitively.
// An organization has at most maxPortalsPerOrg portals, so they are filtered here rather than in
// the query.
func matchPortals(list []Portal, search string) []Portal {
	s := strings.ToLower(strings.TrimSpace(search))
	if s == "" {
		return list
	}
	matched := make([]Portal, 0, len(list))
	for i := range list {
		p := &list[i]
		if strings.Contains(strings.ToLower(p.DisplayName), s) || strings.Contains(strings.ToLower(p.Handle), s) ||
			strings.Contains(strings.ToLower(p.URL), s) {
			matched = append(matched, list[i])
		}
	}
	return matched
}

// intQueryParam reads an integer query parameter; a missing or malformed one
// gives def, as the AI Gateway's lists do.
func intQueryParam(r *http.Request, name string, def int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return def
	}
	return v
}

func (c *controller) CreateAPIPortal(w http.ResponseWriter, r *http.Request) {
	var doc apiv1.ApiPortalDocument
	if !decodeAPIPortalBody(w, r, &doc) {
		return
	}
	in, err := portalInputFromDocument(doc)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to register API portal")
		return
	}
	p, err := c.portals.Create(r.Context(), modkit.OrgID(r.Context()), in)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to register API portal")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, toAPIPortalDocument(p))
}

func (c *controller) GetAPIPortal(w http.ResponseWriter, r *http.Request) {
	p, err := c.portals.Get(r.Context(), modkit.OrgID(r.Context()), r.PathValue(PathParamPortalHandle))
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to get API portal")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toAPIPortalDocument(p))
}

func (c *controller) UpdateAPIPortal(w http.ResponseWriter, r *http.Request) {
	var doc apiv1.ApiPortalDocument
	if !decodeAPIPortalBody(w, r, &doc) {
		return
	}
	handle := r.PathValue(PathParamPortalHandle)
	in, err := portalUpdateFromDocument(doc, handle)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to update API portal")
		return
	}
	p, err := c.portals.Update(r.Context(), modkit.OrgID(r.Context()), handle, in)
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to update API portal")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toAPIPortalDocument(p))
}

func (c *controller) DeleteAPIPortal(w http.ResponseWriter, r *http.Request) {
	if err := c.portals.Delete(r.Context(), modkit.OrgID(r.Context()), r.PathValue(PathParamPortalHandle)); err != nil {
		writeAPIPortalError(w, r, err, "Failed to remove API portal")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *controller) CheckAPIPortalConnection(w http.ResponseWriter, r *http.Request) {
	check, err := c.connection.CheckPortal(r.Context(), modkit.OrgID(r.Context()), r.PathValue(PathParamPortalHandle))
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to check the API portal connection")
		return
	}
	resp := apiv1.APIPortalConnectionCheckResponse{Ok: check.OK, Message: check.Message}
	if check.Failure != "" {
		failure := check.Failure
		resp.Failure = &failure
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// decodeAPIPortalBody decodes a bounded JSON body, answering 400 itself when it cannot.
func decodeAPIPortalBody(w http.ResponseWriter, r *http.Request, out any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAPIPortalRequestBytes))
	if err := dec.Decode(out); err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return false
	}
	return true
}

// writeAPIPortalError maps the portal errors to HTTP. Every
// message comes from this service's own errors; the portal's free text never
// reaches the caller.
func writeAPIPortalError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	type mapping struct {
		target error
		status int
		code   string
	}
	for _, m := range []mapping{
		{ErrPortalNotFound, http.StatusNotFound, CodePortalNotFound},
		{ErrPortalHandleTaken, http.StatusConflict, CodePortalHandleTaken},
		{ErrPortalURLTaken, http.StatusConflict, CodePortalURLTaken},
		{ErrPortalNotActive, http.StatusConflict, CodePortalNotActive},
		{httpx.ErrConflict, http.StatusConflict, httpx.ErrCodeConflict},
		{httpx.ErrInvalidInput, http.StatusBadRequest, httpx.ErrCodeInvalidInput},
		{ErrPortalUnavailable, http.StatusServiceUnavailable, CodePortalUnavailable},
	} {
		if errors.Is(err, m.target) {
			httpx.WriteErrorResponseWithReason(w, m.status, err.Error(), "", m.code)
			return
		}
	}
	logger.GetLogger(r.Context()).Error(fallback, "error", err)
	httpx.WriteErrorResponse(w, http.StatusInternalServerError, fallback)
}
