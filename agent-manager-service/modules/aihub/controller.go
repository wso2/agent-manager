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
	"io"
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

// maxDraftRequestBytes bounds a draft's details, as Platform API's 10 MiB.
const maxDraftRequestBytes = 10 << 20

// Controller serves the API portal registry.
type Controller interface {
	ListAPIPortals(w http.ResponseWriter, r *http.Request)
	CreateAPIPortal(w http.ResponseWriter, r *http.Request)
	GetAPIPortal(w http.ResponseWriter, r *http.Request)
	UpdateAPIPortal(w http.ResponseWriter, r *http.Request)
	DeleteAPIPortal(w http.ResponseWriter, r *http.Request)
}

type controller struct {
	portals RegistryService
}

// NewController creates the API portal registry's Controller.
func NewController(portals RegistryService) Controller {
	return &controller{portals: portals}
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
	q := r.URL.Query()
	if err := checkText(q.Get("query")); err != nil {
		writeAPIPortalError(w, r, err, "")
		return
	}
	list, total, err := c.portals.List(r.Context(), modkit.OrgID(r.Context()), PortalListQuery{
		Search:    q.Get("query"),
		SortBy:    strings.TrimSpace(q.Get("sortBy")),
		SortOrder: strings.TrimSpace(q.Get("sortOrder")),
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		writeAPIPortalError(w, r, err, "Failed to list API portals")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, toAPIPortalList(list, total, limit, offset))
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

// decodeAPIPortalBody decodes a portal route's JSON body, answering 413 or 400 itself when it cannot.
func decodeAPIPortalBody(w http.ResponseWriter, r *http.Request, out any) bool {
	return decodeBounded(w, r, out, maxAPIPortalRequestBytes)
}

// decodeBounded reads a JSON body of at most limit bytes: 413 when larger, as on
// Platform API, and 400 when it is not one JSON document.
func decodeBounded(w http.ResponseWriter, r *http.Request, out any, limit int64) bool {
	// Read whole, then parsed, as the plan and webhook secret bodies are: anything after
	// the document but whitespace makes it invalid.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		httpx.WriteErrorResponse(w, http.StatusRequestEntityTooLarge, "Request body is too large")
		return false
	}
	if err != nil || json.Unmarshal(body, out) != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return false
	}
	return true
}

// writeAPIPortalError maps the portal and publishing errors to HTTP. Every
// message comes from this service's own errors; the portal's free text never
// QueryParamAction is the change-status routes' query parameter naming what to do with a listing.
const QueryParamAction = "action"

// What a change-status route does with a listing.
const (
	StatusActionPublish   = "PUBLISH"
	StatusActionUnpublish = "UNPUBLISH"
	StatusActionDeprecate = "DEPRECATE"
)

// statusAction reads a change-status route's action and names it on the route's audit record and
// webhook event; it answers 400 when the action is missing or unknown.
func statusAction(w http.ResponseWriter, r *http.Request) (string, bool) {
	action := r.URL.Query().Get(QueryParamAction)
	switch action {
	case StatusActionPublish, StatusActionUnpublish, StatusActionDeprecate:
		modkit.AuditDetail(r.Context(), "action", action)
		modkit.EventData(r.Context(), "action", action)
		return action, true
	}
	httpx.WriteErrorResponse(w, http.StatusBadRequest, "action query parameter must be PUBLISH, UNPUBLISH or DEPRECATE")
	return "", false
}

// reaches the caller.
func writeAPIPortalError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	if errors.Is(err, ErrCatalogUnavailable) || errors.Is(err, ErrAgentCatalogUnavailable) {
		writeModuleDisabled(w, catalogModule)
		return
	}
	type mapping struct {
		target error
		status int
		code   string
	}
	for _, m := range []mapping{
		{ErrPortalNotFound, http.StatusNotFound, CodePortalNotFound},
		{ErrMCPProxyNotFound, http.StatusNotFound, CodeMCPProxyNotFound},
		{ErrAgentNotFound, http.StatusNotFound, CodeAgentNotFound},
		{ErrAgentsNotEnabled, http.StatusConflict, CodeAgentsNotEnabled},
		{ErrNotPublished, http.StatusNotFound, CodeNotPublished},
		{ErrDraftNotFound, http.StatusNotFound, CodeDraftNotFound},
		{ErrPortalHandleTaken, http.StatusConflict, CodePortalHandleTaken},
		{ErrPortalURLTaken, http.StatusConflict, CodePortalURLTaken},
		{ErrPortalRejected, http.StatusConflict, CodePortalRejected},
		{ErrDraftChanged, http.StatusConflict, CodeDraftChanged},
		{ErrListingChanged, http.StatusPreconditionFailed, CodeListingChanged},
		{errPlanDeprecated, http.StatusConflict, codePlanDeprecated},
		{ErrStateConflict, http.StatusConflict, CodeStateConflict},
		{ErrContentNotFound, http.StatusNotFound, CodeContentNotFound},
		{ErrContentTooLarge, http.StatusRequestEntityTooLarge, CodeContentTooLarge},
		{ErrContentInvalid, http.StatusBadRequest, CodeContentInvalid},
		{httpx.ErrConflict, http.StatusConflict, httpx.ErrCodeConflict},
		{ErrDefinitionTooLarge, http.StatusRequestEntityTooLarge, CodeDefinitionTooLarge},
		{ErrDefinitionInvalid, http.StatusBadRequest, CodeDefinitionInvalid},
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

// catalogModule is the module that describes MCP proxies and agents (mcp.catalog/v1, agent.catalog/v1).
const catalogModule = "ai-gateway"

// writeModuleDisabled answers as the core does for an operation whose module is off
// (501 module_disabled), naming the module this one needs: without it the feature is
// not available in this deployment.
func writeModuleDisabled(w http.ResponseWriter, module string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotImplemented)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":    "module_disabled",
		"module":  module,
		"message": "The " + module + " module is not on in this deployment.",
	})
}
