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

package gwctl

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// MCPProxyIssuerController defines HTTP handlers for the token issuers an MCP proxy accepts.
type MCPProxyIssuerController interface {
	ListMCPProxyIssuers(w http.ResponseWriter, r *http.Request)
	CreateMCPProxyIssuer(w http.ResponseWriter, r *http.Request)
	GetMCPProxyIssuer(w http.ResponseWriter, r *http.Request)
	UpdateMCPProxyIssuer(w http.ResponseWriter, r *http.Request)
	DeleteMCPProxyIssuer(w http.ResponseWriter, r *http.Request)
}

type mcpProxyIssuerController struct {
	svc gwsvc.MCPProxyIssuerService
}

// NewMCPProxyIssuerController creates the MCP proxy issuer controller.
func NewMCPProxyIssuerController(svc gwsvc.MCPProxyIssuerService) MCPProxyIssuerController {
	return &mcpProxyIssuerController{svc: svc}
}

// writeIssuerError maps a service error to its response. Messages never carry issuer URLs or claim values.
func writeIssuerError(w http.ResponseWriter, r *http.Request, op string, err error) {
	log := logger.GetLogger(r.Context())
	proxyID := r.PathValue(gwutil.PathParamProxyId)
	switch {
	case errors.Is(err, gwerr.ErrMCPProxyIssuerNotApplied):
		// The change is stored; only the gateway re-emission failed. The wrapped error stays in the log.
		log.Error(op+": saved, but the gateway has not applied it", "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponseWithReason(w, http.StatusInternalServerError,
			"The change was saved, but the gateway has not applied it yet",
			"Redeploy the MCP proxy to apply it; do not repeat the request.", gwerr.ErrCodeMCPProxyIssuerNotApplied)
	case errors.Is(err, gwerr.ErrMCPProxyIssuerSaved):
		// The change is stored and applied; only the response could not be built. The wrapped error stays in the log.
		log.Error(op+": saved, but the response could not be built", "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponseWithReason(w, http.StatusInternalServerError,
			"The change was saved, but its details could not be returned",
			"Read the issuer to see it; do not repeat the request.", gwerr.ErrCodeMCPProxyIssuerSaved)
	case errors.Is(err, httpx.ErrInvalidInput):
		log.Debug(op+": invalid request", "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, gwerr.ErrMCPProxyProjectOwned):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "MCP proxy belongs to a project", err.Error(), gwerr.ErrCodeProjectOwned)
	case writeArtifactGuardError(w, err):
	case errors.Is(err, gwerr.ErrMCPProxyNotFound), errors.Is(err, gwerr.ErrMCPProxyIssuerNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "MCP proxy or issuer not found")
	case errors.Is(err, httpx.ErrConflict):
		log.Warn(op+": conflict", "proxyID", proxyID)
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	default:
		log.Error(op+": failed", "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to "+op)
	}
}

// decodeIssuerDocument reads the request body as a T and converts it into the service input.
func decodeIssuerDocument[T any](w http.ResponseWriter, r *http.Request, op string, convert func(T) (gwmodels.MCPProxyIssuerInput, error)) (T, gwmodels.MCPProxyIssuerInput, bool) {
	var doc T
	if err := json.NewDecoder(io.LimitReader(r.Body, maxDocumentBytes)).Decode(&doc); err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return doc, gwmodels.MCPProxyIssuerInput{}, false
	}
	in, err := convert(doc)
	if err != nil {
		writeDocumentError(w, r.Context(), op, modkit.OrgID(r.Context()), err)
		return doc, in, false
	}
	return doc, in, true
}

// ListMCPProxyIssuers handles GET /api/v1/mcp-proxies/{proxyId}/issuers.
func (c *mcpProxyIssuerController) ListMCPProxyIssuers(w http.ResponseWriter, r *http.Request) {
	views, err := c.svc.List(r.Context(), modkit.OrgID(r.Context()), r.PathValue(gwutil.PathParamProxyId))
	if err != nil {
		writeIssuerError(w, r, "list MCP proxy issuers", err)
		return
	}
	configured, err := c.svc.ExternalAuthConfigured(r.Context(), modkit.OrgID(r.Context()), r.PathValue(gwutil.PathParamProxyId))
	if err != nil {
		writeIssuerError(w, r, "read MCP proxy authorization mode", err)
		return
	}
	response := gwconv.MCPProxyIssuerList(views)
	response.ExternalAuthConfigured = &configured
	httpx.WriteSuccessResponse(w, http.StatusOK, response)
}

// GetMCPProxyIssuer handles GET /api/v1/mcp-proxies/{proxyId}/issuers/{issuerId}.
func (c *mcpProxyIssuerController) GetMCPProxyIssuer(w http.ResponseWriter, r *http.Request) {
	view, err := c.svc.Get(r.Context(), modkit.OrgID(r.Context()), r.PathValue(gwutil.PathParamProxyId), r.PathValue(gwutil.PathParamIssuerId))
	if err != nil {
		writeIssuerError(w, r, "get MCP proxy issuer", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.MCPProxyIssuerDocument(*view))
}

// CreateMCPProxyIssuer handles POST /api/v1/mcp-proxies/{proxyId}/issuers.
func (c *mcpProxyIssuerController) CreateMCPProxyIssuer(w http.ResponseWriter, r *http.Request) {
	_, in, ok := decodeIssuerDocument(w, r, "CreateMCPProxyIssuer", gwconv.MCPProxyIssuerCreateFromDocument)
	if !ok {
		return
	}
	view, err := c.svc.Create(r.Context(), modkit.OrgID(r.Context()), r.PathValue(gwutil.PathParamProxyId), in)
	if err != nil {
		writeIssuerError(w, r, "create MCP proxy issuer", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, gwconv.MCPProxyIssuerDocument(*view))
}

// UpdateMCPProxyIssuer handles PUT /api/v1/mcp-proxies/{proxyId}/issuers/{issuerId}.
func (c *mcpProxyIssuerController) UpdateMCPProxyIssuer(w http.ResponseWriter, r *http.Request) {
	issuerID := r.PathValue(gwutil.PathParamIssuerId)
	doc, in, ok := decodeIssuerDocument(w, r, "UpdateMCPProxyIssuer", gwconv.MCPProxyIssuerFromDocument)
	if !ok {
		return
	}
	if doc.Metadata.Name != issuerID {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "metadata.name does not match the issuer id in the path")
		return
	}
	view, err := c.svc.UpdateIfMatch(r.Context(), modkit.OrgID(r.Context()), r.PathValue(gwutil.PathParamProxyId), issuerID, in, strings.Trim(r.Header.Get("If-Match"), "\""))
	if err != nil {
		writeIssuerError(w, r, "update MCP proxy issuer", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.MCPProxyIssuerDocument(*view))
}

// DeleteMCPProxyIssuer handles DELETE /api/v1/mcp-proxies/{proxyId}/issuers/{issuerId}.
func (c *mcpProxyIssuerController) DeleteMCPProxyIssuer(w http.ResponseWriter, r *http.Request) {
	issuerID := r.PathValue(gwutil.PathParamIssuerId)
	if err := c.svc.DeleteIfMatch(r.Context(), modkit.OrgID(r.Context()), r.PathValue(gwutil.PathParamProxyId), issuerID, strings.Trim(r.Header.Get("If-Match"), "\"")); err != nil {
		writeIssuerError(w, r, "delete MCP proxy issuer", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
