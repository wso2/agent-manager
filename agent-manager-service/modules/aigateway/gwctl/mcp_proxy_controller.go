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
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// MCPProxyController defines handlers for MCP proxy operations.
type MCPProxyController interface {
	CreateMCPProxy(w http.ResponseWriter, r *http.Request)
	ListMCPProxies(w http.ResponseWriter, r *http.Request)
	ListAvailableMCPPolicies(w http.ResponseWriter, r *http.Request)
	GetMCPProxy(w http.ResponseWriter, r *http.Request)
	UpdateMCPProxy(w http.ResponseWriter, r *http.Request)
	DeleteMCPProxy(w http.ResponseWriter, r *http.Request)
}

type mcpProxyController struct {
	mcpProxyService    *gwsvc.MCPProxyService
	agentConfigService gwsvc.AgentConfigurationService
	ocClient           modkit.CoreAPI
}

// NewMCPProxyController creates a new MCP proxy controller.
//
// agentConfigService is orchestrated here rather than from inside MCPProxyService because
// the agent configuration service already depends on the MCP proxy service; calling back
// the other way would close a dependency cycle.
func NewMCPProxyController(
	mcpProxyService *gwsvc.MCPProxyService,
	agentConfigService gwsvc.AgentConfigurationService,
	ocClient modkit.CoreAPI,
) MCPProxyController {
	return &mcpProxyController{
		mcpProxyService:    mcpProxyService,
		agentConfigService: agentConfigService,
		ocClient:           ocClient,
	}
}

// CreateMCPProxy handles POST /api/v1/mcp-proxies.
func (c *mcpProxyController) CreateMCPProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(r.Context())

	log.Info("CreateMCPProxy: starting", "ouID", ouID)

	body, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes))
	if err != nil {
		log.Error("CreateMCPProxy: failed to read the body", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	// No runtime schema validation, so the converter checks apiVersion, kind and metadata.
	in, req, err := gwconv.MCPProxyFromDocument(body)
	if err != nil {
		writeDocumentError(w, ctx, "CreateMCPProxy", ouID, err)
		return
	}
	// A project proxy's project is only in the body, so name it for the audit record and the event.
	if project := modkit.ProjectOf(in.Metadata.Annotations); project != "" {
		modkit.AuditProject(ctx, project)
		modkit.EventProject(ctx, project)
	}

	resp, err := c.mcpProxyService.Create(ctx, ouID, gwsvc.CallerSubject(ctx), req)
	if err != nil {
		switch {
		case errors.Is(err, gwerr.ErrContextInUse):
			log.Warn("CreateMCPProxy: context in use on the gateway", "ouID", ouID, "error", err)
			httpx.WriteErrorResponseWithReason(w, http.StatusConflict, gwerr.ErrContextInUse.Error(), err.Error(),
				gwerr.ErrCodeContextInUse)
		case errors.Is(err, httpx.ErrInvalidInput), errors.Is(err, ssrf.ErrInvalidURL):
			log.Error("CreateMCPProxy: invalid request", "ouID", ouID, "error", err)
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Bad request", err.Error(), httpx.ErrCodeBadRequest)
		case errors.Is(err, gwerr.ErrProjectNotFound):
			log.Warn("CreateMCPProxy: project not found", "ouID", ouID, "id", req.ID)
			httpx.WriteErrorResponseWithReason(w, http.StatusNotFound, "Project not found", err.Error(), gwerr.ErrCodeProjectNotFound)
		case errors.Is(err, gwerr.ErrMCPProbeBusy):
			log.Warn("CreateMCPProxy: too many MCP server reads", "ouID", ouID, "id", req.ID)
			httpx.WriteErrorResponse(w, http.StatusTooManyRequests, gwerr.ErrMCPProbeBusy.Error())
		case errors.Is(err, gwerr.ErrMCPProxyExists):
			log.Error("CreateMCPProxy: MCP proxy already exists", "ouID", ouID, "id", req.ID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
		case errors.Is(err, gwerr.ErrArtifactExists):
			log.Error("CreateMCPProxy: handle already in use by another artifact", "ouID", ouID, "id", req.ID)
			httpx.WriteErrorResponse(w, http.StatusConflict, fmt.Sprintf("Handle %q is already in use", req.ID))
		case errors.Is(err, gwerr.ErrMCPEnvAlreadyBound):
			log.Error("CreateMCPProxy: environment already bound to another endpoint", "ouID", ouID, "id", req.ID)
			httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
		default:
			log.Error("CreateMCPProxy: failed", "ouID", ouID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to create MCP proxy")
		}
		return
	}

	doc, err := gwconv.MCPProxyDocument(resp)
	if err != nil {
		log.Error("CreateMCPProxy: failed to render the document", "ouID", ouID, "id", req.ID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to render the MCP proxy")
		return
	}

	log.Info("CreateMCPProxy: completed", "ouID", ouID, "id", req.ID)
	httpx.WriteSuccessResponse(w, http.StatusCreated, doc)
}

// ListMCPProxies handles GET /api/v1/mcp-proxies.
func (c *mcpProxyController) ListMCPProxies(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(r.Context())
	limit := getMCPProxyIntQueryParam(r, "limit", gwutil.DefaultLimit)
	offset := getMCPProxyIntQueryParam(r, "offset", gwutil.DefaultOffset)

	if limit < gwutil.MinLimit || limit > gwutil.MaxLimit {
		limit = gwutil.DefaultLimit
	}
	if offset < gwutil.MinOffset {
		offset = gwutil.DefaultOffset
	}

	// ?project=<name> adds that project's proxies to the org-level ones (the agent Tools
	// picker); ?allProjects=true adds every project's. Without either the list is the
	// org-level proxies only.
	allProjects, err := strconv.ParseBool(r.URL.Query().Get("allProjects"))
	if r.URL.Query().Get("allProjects") == "" {
		allProjects, err = false, nil
	}
	if err != nil {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Bad request", "allProjects must be true or false", httpx.ErrCodeBadRequest)
		return
	}
	var projectUUID *string
	if projName := r.URL.Query().Get("project"); projName != "" {
		if allProjects {
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Bad request",
				"give project or allProjects, not both", httpx.ErrCodeBadRequest)
			return
		}
		project, err := gwsvc.LookupProject(ctx, c.ocClient, ouID, projName)
		if err != nil && !errors.Is(err, gwerr.ErrProjectNotFound) {
			log.Error("ListMCPProxies: failed to resolve project", "ouID", ouID, "project", projName, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to resolve project")
			return
		}
		if err != nil || project == nil {
			httpx.WriteErrorResponseWithReason(w, http.StatusNotFound, "Project not found", "", gwerr.ErrCodeProjectNotFound)
			return
		}
		projectUUID = &project.ID
	}

	log.Info("ListMCPProxies: starting", "ouID", ouID, "limit", limit, "offset", offset)

	resp, err := c.mcpProxyService.List(ctx, ouID, projectUUID, allProjects, limit, offset)
	if err != nil {
		log.Error("ListMCPProxies: failed", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to list MCP proxies")
		return
	}

	out, err := gwconv.MCPProxyList(resp)
	if err != nil {
		log.Error("ListMCPProxies: failed to render the documents", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to render MCP proxies")
		return
	}

	log.Info("ListMCPProxies: completed", "ouID", ouID, "count", resp.Count)
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// ListAvailableMCPPolicies handles GET /api/v1/mcp-proxies/policies.
func (c *mcpProxyController) ListAvailableMCPPolicies(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(r.Context())
	proxyID := r.URL.Query().Get("proxyId")
	endpointID := r.URL.Query().Get("endpointId")
	environmentUUID := r.URL.Query().Get("environmentUuid")

	log.Debug("ListAvailableMCPPolicies: starting", "ouID", ouID, "proxyID", proxyID, "endpointID", endpointID,
		"environmentUUID", environmentUUID)

	resp, err := c.mcpProxyService.ListAvailableMCPPolicies(ctx, ouID, proxyID, endpointID, environmentUUID)
	if err != nil {
		if errors.Is(err, gwerr.ErrMCPProxyNotFound) {
			log.Warn("ListAvailableMCPPolicies: MCP proxy not found", "ouID", ouID, "proxyID", proxyID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "MCP proxy not found")
			return
		}
		if errors.Is(err, httpx.ErrInvalidInput) {
			log.Debug("ListAvailableMCPPolicies: invalid request", "ouID", ouID, "proxyID", proxyID, "error", err)
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Bad request", err.Error(), httpx.ErrCodeBadRequest)
			return
		}
		log.Error("ListAvailableMCPPolicies: failed", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to list available MCP policies")
		return
	}

	log.Debug("ListAvailableMCPPolicies: completed", "ouID", ouID, "count", resp.Count)
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// GetMCPProxy handles GET /api/v1/mcp-proxies/{proxyId}.
func (c *mcpProxyController) GetMCPProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(r.Context())
	proxyID := r.PathValue(gwutil.PathParamProxyId)

	log.Info("GetMCPProxy: starting", "ouID", ouID, "proxyID", proxyID)

	resp, err := c.mcpProxyService.Get(ctx, ouID, proxyID)
	if err != nil {
		switch {
		case errors.Is(err, gwerr.ErrMCPProxyNotFound):
			log.Warn("GetMCPProxy: MCP proxy not found", "ouID", ouID, "proxyID", proxyID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "MCP proxy not found")
		case errors.Is(err, httpx.ErrInvalidInput):
			log.Error("GetMCPProxy: invalid request", "ouID", ouID, "proxyID", proxyID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid MCP proxy id")
		default:
			log.Error("GetMCPProxy: failed", "ouID", ouID, "proxyID", proxyID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to get MCP proxy")
		}
		return
	}

	doc, err := gwconv.MCPProxyDocument(resp)
	if err != nil {
		log.Error("GetMCPProxy: failed to render the document", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to render the MCP proxy")
		return
	}

	log.Info("GetMCPProxy: completed", "ouID", ouID, "proxyID", proxyID)
	httpx.WriteSuccessResponse(w, http.StatusOK, doc)
}

// UpdateMCPProxy handles PUT /api/v1/mcp-proxies/{proxyId}; omitted spec fields keep their stored value.
func (c *mcpProxyController) UpdateMCPProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(r.Context())
	proxyID := r.PathValue(gwutil.PathParamProxyId)

	log.Info("UpdateMCPProxy: starting", "ouID", ouID, "proxyID", proxyID)

	body, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes))
	if err != nil {
		log.Error("UpdateMCPProxy: failed to read the body", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	doc, req, err := gwconv.MCPProxyFromDocument(body)
	if err != nil {
		writeDocumentError(w, ctx, "UpdateMCPProxy", ouID, err)
		return
	}
	// The document must name the proxy it updates; this route addresses a proxy by handle.
	if doc.Metadata.Name != proxyID {
		log.Warn("UpdateMCPProxy: metadata.name does not match the proxy", "ouID", ouID,
			"proxyID", proxyID, "metadataName", doc.Metadata.Name)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "metadata.name does not match the MCP proxy in the path")
		return
	}
	if project := modkit.ProjectOf(doc.Metadata.Annotations); project != "" {
		modkit.AuditProject(ctx, project)
		modkit.EventProject(ctx, project)
	}

	resp, err := c.mcpProxyService.Update(ctx, ouID, proxyID, req)
	if err != nil {
		writeMCPProxyUpdateError(w, log, ouID, proxyID, err)
		return
	}

	// The org-level MCP proxy is deployed directly to the gateway; agents reference it via a
	// DB mapping and read its endpoint at their own deploy time, so an update to an endpoint
	// an agent is already bound to requires no changes to that agent.
	//
	// Binding an endpoint to a NEW environment does, though: agents already promoted into
	// that environment were left with their MCP env vars injected but empty, because no
	// binding could be created for them at the time. Reconcile them now. Best-effort; a
	// failure leaves the proxy updated and is retried on the next update.
	//
	// This covers the proxy-side trigger only. Deployability also flips on gateway topology
	// — mapping the first egress gateway to an environment resolves the same dead state for
	// every proxy already bound there — and GatewayController.AssignGatewayToEnvironment
	// reconciles that case itself. Promotion self-heals per agent either way.
	//
	// Runs in the background, for the same reasons as the gateway-assignment trigger (see
	// reconcileMCPBindingsInBackground): binding many agents mints a key and injects
	// variables per agent, which can outlast the HTTP write timeout and would then report a
	// committed update as a failure. A caller reading agents straight back may briefly see
	// them still unbound.
	reconcileMCPBindingsInBackground(ctx, log, "UpdateMCPProxy",
		func(reconcileCtx context.Context) error {
			return c.agentConfigService.ReconcileMCPBindingsForProxy(reconcileCtx, ouID, proxyID)
		},
		"ouID", ouID, "proxyID", proxyID)

	out, err := gwconv.MCPProxyDocument(resp)
	if err != nil {
		log.Error("UpdateMCPProxy: failed to render the document", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to render the MCP proxy")
		return
	}

	log.Info("UpdateMCPProxy: completed", "ouID", ouID, "proxyID", proxyID)
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// DeleteMCPProxy handles DELETE /api/v1/mcp-proxies/{proxyId}.
func (c *mcpProxyController) DeleteMCPProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(r.Context())
	proxyID := r.PathValue(gwutil.PathParamProxyId)

	log.Info("DeleteMCPProxy: starting", "ouID", ouID, "proxyID", proxyID)

	if err := c.mcpProxyService.Delete(ctx, ouID, proxyID); err != nil {
		switch {
		case errors.Is(err, gwerr.ErrMCPProxyNotFound):
			log.Warn("DeleteMCPProxy: MCP proxy not found", "ouID", ouID, "proxyID", proxyID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "MCP proxy not found")
		case writeArtifactGuardError(w, err):
		case errors.Is(err, gwerr.ErrMCPProxyHasMappings):
			log.Warn("DeleteMCPProxy: MCP proxy has mappings", "ouID", ouID, "proxyID", proxyID)
			httpx.WriteErrorResponse(w, http.StatusConflict, gwerr.ErrMCPProxyHasMappings.Error())
		case errors.Is(err, gwerr.ErrMCPProxyServerOwned):
			log.Warn("DeleteMCPProxy: MCP proxy belongs to an MCP server", "ouID", ouID, "proxyID", proxyID)
			httpx.WriteErrorResponseWithReason(w, http.StatusConflict, gwerr.ErrMCPProxyServerOwned.Error(), err.Error(),
				gwerr.ErrCodeMCPServerOwned)
		case errors.Is(err, gwerr.ErrMCPProxySourceAgentExists):
			log.Warn("DeleteMCPProxy: MCP proxy exposes an existing agent", "ouID", ouID, "proxyID", proxyID)
			httpx.WriteErrorResponse(w, http.StatusConflict, gwerr.ErrMCPProxySourceAgentExists.Error())
		case errors.Is(err, httpx.ErrInvalidInput):
			log.Error("DeleteMCPProxy: invalid request", "ouID", ouID, "proxyID", proxyID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid MCP proxy id")
		default:
			log.Error("DeleteMCPProxy: failed", "ouID", ouID, "proxyID", proxyID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to delete MCP proxy")
		}
		return
	}

	log.Info("DeleteMCPProxy: completed", "ouID", ouID, "proxyID", proxyID)
	httpx.WriteSuccessResponse(w, http.StatusNoContent, struct{}{})
}

func getMCPProxyIntQueryParam(r *http.Request, key string, defaultValue int) int {
	value := r.URL.Query().Get(key)
	if value == "" {
		return defaultValue
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return defaultValue
	}
	return parsed
}

// writeMCPProxyUpdateError writes the response for a failed MCP proxy update.
func writeMCPProxyUpdateError(w http.ResponseWriter, log *slog.Logger, ouID, proxyID string, err error) {
	switch {
	case errors.Is(err, gwerr.ErrContextInUse):
		log.Warn("UpdateMCPProxy: context in use on the gateway", "ouID", ouID, "error", err)
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, gwerr.ErrContextInUse.Error(), err.Error(),
			gwerr.ErrCodeContextInUse)
	case errors.Is(err, gwerr.ErrMCPProxyNotFound):
		log.Warn("UpdateMCPProxy: MCP proxy not found", "ouID", ouID, "proxyID", proxyID)
		httpx.WriteErrorResponse(w, http.StatusNotFound, "MCP proxy not found")
	case writeArtifactGuardError(w, err):
	case errors.Is(err, gwerr.ErrMCPProxyProjectOwned):
		log.Warn("UpdateMCPProxy: project-owned MCP proxy", "ouID", ouID, "proxyID", proxyID)
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "MCP proxy belongs to a project",
			err.Error(), gwerr.ErrCodeProjectOwned)
	case errors.Is(err, gwerr.ErrMCPProbeBusy):
		log.Warn("UpdateMCPProxy: too many MCP server reads", "ouID", ouID, "proxyID", proxyID)
		httpx.WriteErrorResponse(w, http.StatusTooManyRequests, gwerr.ErrMCPProbeBusy.Error())
	case errors.Is(err, httpx.ErrInvalidInput), errors.Is(err, ssrf.ErrInvalidURL):
		log.Error("UpdateMCPProxy: invalid request", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Bad request", err.Error(), httpx.ErrCodeBadRequest)
	case errors.Is(err, gwerr.ErrArtifactExists):
		log.Error("UpdateMCPProxy: handle already in use by another artifact", "ouID", ouID, "proxyID", proxyID)
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, gwerr.ErrMCPEnvAlreadyBound):
		log.Error("UpdateMCPProxy: environment already bound to another endpoint", "ouID", ouID, "proxyID", proxyID)
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, httpx.ErrConflict):
		// Another update changed the proxy while this one was being checked: reload and save again.
		log.Warn("UpdateMCPProxy: conflicting update", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "Conflict", err.Error(), httpx.ErrCodeConflict)
	default:
		log.Error("UpdateMCPProxy: failed", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to update MCP proxy")
	}
}
