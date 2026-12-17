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
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// MCPServerController serves /mcp-servers.
type MCPServerController interface {
	DetachMCPServer(w http.ResponseWriter, r *http.Request)
	ListMCPServers(w http.ResponseWriter, r *http.Request)
	GetMCPServer(w http.ResponseWriter, r *http.Request)
	CreateMCPServer(w http.ResponseWriter, r *http.Request)
	UpdateMCPServer(w http.ResponseWriter, r *http.Request)
	DeleteMCPServer(w http.ResponseWriter, r *http.Request)
	FetchMCPServerInfo(w http.ResponseWriter, r *http.Request)
}

type mcpServerController struct {
	servers  services.MCPServerService
	managed  services.ManagedLookup
	detacher services.ManagedDetacher
}

// NewMCPServerController returns the MCP server controller.
func NewMCPServerController(servers services.MCPServerService, managed services.ManagedLookup, detacher services.ManagedDetacher) MCPServerController {
	return &mcpServerController{servers: servers, managed: managed, detacher: detacher}
}

// writeMCPServerError answers an MCP server service error.
func writeMCPServerError(w http.ResponseWriter, err error, fallbackMsg string) {
	switch {
	case writeManagedError(w, err):
	case errors.Is(err, utils.ErrMCPServerNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound,
			"MCP server not found", err.Error(), utils.ErrCodeMCPServerNotFound)
	case errors.Is(err, utils.ErrMCPServerExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"MCP server already exists", err.Error(), utils.ErrCodeMCPServerAlreadyExists)
	case errors.Is(err, utils.ErrProjectNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound, "Project not found", err.Error(), utils.ErrCodeProjectNotFound)
	case errors.Is(err, utils.ErrMCPServerProjectFixed):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Bad request", err.Error(), httpx.ErrCodeBadRequest)
	default:
		HandleCommonErrors(w, err, fallbackMsg)
	}
}

func (c *mcpServerController) ListMCPServers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit, offset, ok := listParams(w, r)
	if !ok {
		return
	}
	filter, ok := mcpServerListFilter(w, r)
	if !ok {
		return
	}
	servers, total, err := c.servers.List(ctx, middleware.OUIDFromRequest(r), filter, int32(limit), int32(offset))
	if err != nil {
		logger.GetLogger(ctx).Error("ListMCPServers: failed to list MCP servers", "error", err)
		writeMCPServerError(w, err, "Failed to list MCP servers")
		return
	}
	ids := make([]string, 0, len(servers))
	for _, x := range servers {
		ids = append(ids, x.UUID)
	}
	managed, err := managedStatuses(ctx, c.managed, models.ManagedKindMCPServer, ids...)
	if err != nil {
		HandleCommonErrors(w, err, "Failed to read the managed status")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, mcpServerListDocument(servers, managed, int32(limit), int32(offset), total))
}

func (c *mcpServerController) GetMCPServer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, err := c.servers.Get(ctx, middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamMCPServerID))
	if err != nil {
		logger.GetLogger(ctx).Error("GetMCPServer: failed to get MCP server", "error", err)
		writeMCPServerError(w, err, "Failed to get MCP server")
		return
	}
	managed, err := managedStatuses(ctx, c.managed, models.ManagedKindMCPServer, s.UUID)
	if err != nil {
		HandleCommonErrors(w, err, "Failed to read the managed status")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, mcpServerDocument(s, managed))
}

func (c *mcpServerController) CreateMCPServer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	body, err := io.ReadAll(io.LimitReader(r.Body, maxMCPServerDocumentBytes))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	in, err := mcpServerFromDocument(body)
	if err != nil {
		log.Debug("CreateMCPServer: invalid document", "error", err)
		writeDocumentError(w, err)
		return
	}
	s, err := c.servers.Create(ctx, middleware.OUIDFromRequest(r), in)
	if err != nil {
		log.Error("CreateMCPServer: failed to create MCP server", "error", err)
		writeMCPServerError(w, err, "Failed to create MCP server")
		return
	}
	managed := writtenStatuses(ctx, c.managed, models.ManagedKindMCPServer, s.UUID)
	httpx.WriteSuccessResponse(w, http.StatusCreated, mcpServerDocument(s, managed))
}

func (c *mcpServerController) UpdateMCPServer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	handle := r.PathValue(utils.PathParamMCPServerID)
	body, err := io.ReadAll(io.LimitReader(r.Body, maxMCPServerDocumentBytes))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	in, err := mcpServerFromDocument(body)
	if err != nil {
		log.Debug("UpdateMCPServer: invalid document", "error", err)
		writeDocumentError(w, err)
		return
	}
	if in.Handle != handle {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "metadata.name does not match the MCP server in the path")
		return
	}
	s, err := c.servers.Update(ctx, middleware.OUIDFromRequest(r), in)
	if err != nil {
		log.Error("UpdateMCPServer: failed to update MCP server", "error", err)
		writeMCPServerError(w, err, "Failed to update MCP server")
		return
	}
	managed := writtenStatuses(ctx, c.managed, models.ManagedKindMCPServer, s.UUID)
	httpx.WriteSuccessResponse(w, http.StatusOK, mcpServerDocument(s, managed))
}

func (c *mcpServerController) DeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := c.servers.Delete(ctx, middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamMCPServerID)); err != nil {
		logger.GetLogger(ctx).Error("DeleteMCPServer: failed to delete MCP server", "error", err)
		writeMCPServerError(w, err, "Failed to delete MCP server")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusNoContent, "")
}

func (c *mcpServerController) FetchMCPServerInfo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	var req apiv1.FetchMCPServerInfoRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxMCPServerDocumentBytes)).Decode(&req); err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	info, err := c.servers.FetchServerInfo(ctx, middleware.OUIDFromRequest(r), req.Url, mcpServerAuthFromDocument(req.Auth))
	if err != nil {
		// The console aborts a superseded probe. Whatever error that surfaced as, nobody is waiting for the
		// response, so it is not a failure to log.
		if errors.Is(ctx.Err(), context.Canceled) {
			log.Debug("FetchMCPServerInfo: the client cancelled the probe")
			return
		}
		switch {
		case errors.Is(err, httpx.ErrInvalidInput), errors.Is(err, ssrf.ErrInvalidURL):
			log.Debug("FetchMCPServerInfo: invalid request", "error", err)
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Bad request", err.Error(), httpx.ErrCodeBadRequest)
		case errors.Is(err, utils.ErrMCPServerUnreachable):
			log.Warn("FetchMCPServerInfo: MCP server URL is unreachable", "error", err)
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "MCP server URL is unreachable", err.Error(), httpx.ErrCodeBadRequest)
		case errors.Is(err, utils.ErrTooManyMCPServerProbes):
			log.Warn("FetchMCPServerInfo: concurrency limit reached")
			httpx.WriteErrorResponse(w, http.StatusTooManyRequests, "Too many MCP server probes in progress. Please try again shortly")
		case errors.Is(err, utils.ErrMCPServerUnauthorized):
			log.Warn("FetchMCPServerInfo: MCP server returned unauthorized", "error", err)
			httpx.WriteErrorResponseWithReason(w, http.StatusUnauthorized,
				"MCP server returned 401 Unauthorized. Check the provided credentials.", err.Error(), httpx.ErrCodeUnauthorized)
		default:
			log.Error("FetchMCPServerInfo: failed", "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to fetch MCP server info")
		}
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, mcpServerInfoDocument(info))
}

// DetachMCPServer ends a module's management of the MCP server; it stays, as one users may change or delete.
func (c *mcpServerController) DetachMCPServer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID, handle := middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamMCPServerID)
	// Read before detaching, so nothing that can fail runs after the detach commits. Detached, the row is no
	// longer managed.
	s, err := c.servers.Get(ctx, ouID, handle)
	if err != nil {
		writeMCPServerError(w, err, "Failed to read the MCP server")
		return
	}
	if err := c.detacher.AdminDetach(ctx, ouID, models.ManagedKindMCPServer, handle); err != nil {
		writeMCPServerError(w, err, "Failed to detach the MCP server")
		return
	}
	managed := map[string]*models.ManagedStatus{}
	httpx.WriteSuccessResponse(w, http.StatusOK, mcpServerDocument(s, managed))
}

// mcpServerListFilter reads ?project= and ?allProjects=: no parameter lists organization-level servers, project adds
// that project's, allProjects adds every project's. Giving both is refused.
func mcpServerListFilter(w http.ResponseWriter, r *http.Request) (repositories.MCPServerListFilter, bool) {
	q := r.URL.Query()
	f := repositories.MCPServerListFilter{Project: strings.TrimSpace(q.Get("project"))}
	if raw := q.Get("allProjects"); raw != "" {
		all, err := strconv.ParseBool(raw)
		if err != nil {
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Bad request", "allProjects must be true or false", httpx.ErrCodeBadRequest)
			return f, false
		}
		f.AllProjects = all
	}
	if f.AllProjects && f.Project != "" {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Bad request", "give project or allProjects, not both", httpx.ErrCodeBadRequest)
		return f, false
	}
	return f, true
}
