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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// maxDeployRequestBytes bounds a deploy or undeploy request body, which names one gateway.
const maxDeployRequestBytes = 16 << 10

// decodeDeployRequest decodes a deploy or undeploy body strictly: an unknown field is refused, as the spec's
// additionalProperties: false says.
func decodeDeployRequest(r *http.Request, into any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxDeployRequestBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("%w: invalid request body: %w", httpx.ErrInvalidInput, err)
	}
	return nil
}

// gatewayOf is the gateway handle of a GatewayDeployRequest body; an empty one is refused.
func gatewayOf(r *http.Request) (string, error) {
	var req gwspec.GatewayDeployRequest
	if err := decodeDeployRequest(r, &req); err != nil {
		return "", err
	}
	if strings.TrimSpace(req.Gateway) == "" {
		return "", fmt.Errorf("%w: gateway is required", httpx.ErrInvalidInput)
	}
	return req.Gateway, nil
}

// writeDeploySummary writes the gateway's entry: 201 when the deploy added the gateway, 200 otherwise.
func writeDeploySummary(w http.ResponseWriter, summary *gwmodels.DeploymentSummary, endpoint string, placed bool) {
	status := http.StatusOK
	if placed {
		status = http.StatusCreated
	}
	httpx.WriteSuccessResponse(w, status, gwconv.DeploymentSummary(*summary, endpoint))
}

// writeGatewayDeployError maps a deploy or undeploy failure to its response. The more specific refusals are checked
// before ErrGatewayDeployFailed, which wraps them when the gateway refused the change.
func writeGatewayDeployError(w http.ResponseWriter, log *slog.Logger, op, notFound string, err error) {
	conflict := func(sentinel error, code string) {
		log.Warn(op+": refused", "error", err)
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, sentinel.Error(), err.Error(), code)
	}
	switch {
	case errors.Is(err, gwerr.ErrLLMProviderNotFound), errors.Is(err, gwerr.ErrLLMProxyNotFound),
		errors.Is(err, gwerr.ErrMCPProxyNotFound):
		log.Warn(op+": not found", "error", err)
		httpx.WriteErrorResponse(w, http.StatusNotFound, notFound)
	case errors.Is(err, httpx.ErrInvalidInput), errors.Is(err, ssrf.ErrInvalidURL):
		log.Warn(op+": invalid request", "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, gwerr.ErrContextInUse):
		conflict(gwerr.ErrContextInUse, gwerr.ErrCodeContextInUse)
	case errors.Is(err, gwerr.ErrNotPlaced):
		conflict(gwerr.ErrNotPlaced, gwerr.ErrCodeNotPlaced)
	case errors.Is(err, gwerr.ErrProviderInUse):
		conflict(gwerr.ErrProviderInUse, gwerr.ErrCodeProviderInUse)
	case errors.Is(err, gwerr.ErrProviderNotDeployed):
		conflict(gwerr.ErrProviderNotDeployed, gwerr.ErrCodeProviderNotDeployed)
	case errors.Is(err, gwerr.ErrMCPProxyProjectOwned):
		conflict(gwerr.ErrMCPProxyProjectOwned, gwerr.ErrCodeProjectOwned)
	case errors.Is(err, gwerr.ErrLLMProxyManagedByAMS):
		log.Warn(op+": proxy is managed by an agent or monitor", "error", err)
		httpx.WriteErrorResponse(w, http.StatusConflict, gwerr.ErrLLMProxyManagedByAMS.Error())
	case errors.Is(err, gwerr.ErrGatewayDeployFailed):
		log.Error(op+": the gateway could not be sent the change", "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadGateway, err.Error())
	default:
		log.Error(op+": failed", "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to change the deployment")
	}
}

// auditProvider names the provider on the request's audit record.
func auditProvider(ctx context.Context, provider *gwmodels.LLMProvider) {
	handle := ""
	if provider.Artifact != nil {
		handle = provider.Artifact.Handle
	}
	modkit.AuditResource(ctx, "llm-provider", provider.UUID.String(), handle)
}

// providerEventData names the provider in the deployed or undeployed event the route emits, next to the gateway the
// response names; the fields match the events a PUT raises.
func providerEventData(ctx context.Context, provider *gwmodels.LLMProvider) {
	modkit.EventData(ctx, "providerId", provider.UUID.String())
	if provider.Artifact != nil {
		modkit.EventData(ctx, "provider", provider.Artifact.Handle)
	}
}

// DeployLLMProvider handles POST /llm-providers/{providerId}/deploy.
func (c *llmDeploymentController) DeployLLMProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	providerID := r.PathValue(gwutil.PathParamProviderId)
	log := logger.GetLogger(ctx).With("ouID", ouID, "providerID", providerID)
	const op = "DeployLLMProvider"

	gateway, err := gatewayOf(r)
	if err != nil {
		writeGatewayDeployError(w, log, op, "LLM provider not found", err)
		return
	}
	summary, provider, placed, err := c.deploymentService.DeployToGateway(ctx, providerID, ouID, gateway)
	if provider != nil {
		auditProvider(ctx, provider)
	}
	if err != nil {
		writeGatewayDeployError(w, log, op, "LLM provider not found", err)
		return
	}
	providerEventData(ctx, provider)
	writeDeploySummary(w, summary, "", placed)
}

// UndeployLLMProvider handles POST /llm-providers/{providerId}/undeploy.
func (c *llmDeploymentController) UndeployLLMProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	providerID := r.PathValue(gwutil.PathParamProviderId)
	log := logger.GetLogger(ctx).With("ouID", ouID, "providerID", providerID)
	const op = "UndeployLLMProvider"

	gateway, err := gatewayOf(r)
	if err != nil {
		writeGatewayDeployError(w, log, op, "LLM provider not found", err)
		return
	}
	summary, provider, err := c.deploymentService.UndeployFromGatewayHandle(ctx, providerID, ouID, gateway, c.dependents)
	if provider != nil {
		auditProvider(ctx, provider)
	}
	if err != nil {
		writeGatewayDeployError(w, log, op, "LLM provider not found", err)
		return
	}
	providerEventData(ctx, provider)
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.DeploymentSummary(*summary, ""))
}

// DeployLLMProxy handles POST /llm-proxies/{proxyId}/deploy.
func (c *llmProxyDeploymentController) DeployLLMProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	proxyID := r.PathValue(gwutil.PathParamProxyId)
	log := logger.GetLogger(ctx).With("ouID", ouID, "proxyID", proxyID)
	const op = "DeployLLMProxy"

	gateway, err := gatewayOf(r)
	if err != nil {
		writeGatewayDeployError(w, log, op, "LLM proxy not found", err)
		return
	}
	summary, proxy, placed, err := c.deploymentService.DeployToGateway(ctx, proxyID, ouID, gateway)
	if proxy != nil {
		modkit.AuditResource(ctx, proxyAuditResource, proxy.UUID.String(), proxy.Handle)
	}
	if err != nil {
		writeGatewayDeployError(w, log, op, "LLM proxy not found", err)
		return
	}
	writeDeploySummary(w, summary, "", placed)
}

// UndeployLLMProxy handles POST /llm-proxies/{proxyId}/undeploy.
func (c *llmProxyDeploymentController) UndeployLLMProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	proxyID := r.PathValue(gwutil.PathParamProxyId)
	log := logger.GetLogger(ctx).With("ouID", ouID, "proxyID", proxyID)
	const op = "UndeployLLMProxy"

	gateway, err := gatewayOf(r)
	if err != nil {
		writeGatewayDeployError(w, log, op, "LLM proxy not found", err)
		return
	}
	summary, proxy, err := c.deploymentService.UndeployFromGatewayHandle(ctx, proxyID, ouID, gateway)
	if proxy != nil {
		modkit.AuditResource(ctx, proxyAuditResource, proxy.UUID.String(), proxy.Handle)
	}
	if err != nil {
		writeGatewayDeployError(w, log, op, "LLM proxy not found", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.DeploymentSummary(*summary, ""))
}

// mcpAuditResource is the kind an MCP proxy is recorded as on an audit record.
const mcpAuditResource = "mcp-proxy"

// canDeployMCP reports whether the caller holds ai_gateway:mcp_server:deploy.
func (c *mcpProxyController) canDeployMCP(ctx context.Context) bool {
	return c.permissions != nil && c.permissions.Can(ctx, strings.TrimPrefix(gwperm.MCPServerDeploy, gwperm.Namespace+":"))
}

// requireMCPDeploy refuses a create or update that changes where an endpoint is deployed without
// ai_gateway:mcp_server:deploy; the route's own permission covers only the write.
func (c *mcpProxyController) requireMCPDeploy(w http.ResponseWriter, ctx context.Context, changes bool) bool {
	if !changes || c.canDeployMCP(ctx) {
		return true
	}
	modkit.AuditDetail(ctx, "reason", "missing-deploy-scope")
	modkit.AuditDetail(ctx, "missingScope", gwperm.Scope(gwperm.MCPServerDeploy))
	httpx.WriteErrorResponse(w, http.StatusForbidden,
		gwperm.Scope(gwperm.MCPServerDeploy)+" is required to change spec.endpoints[].gateways")
	return false
}

// mcpPlacementChanges reports whether the requested endpoints would deploy or undeploy anything, given the endpoints
// as they are placed now (nil for a create). An endpoint that omits its gateways changes nothing: an existing one keeps
// its placement and a new one is saved undeployed. An existing endpoint left out of the request is removed, which
// undeploys it.
func mcpPlacementChanges(placed, requested []gwmodels.MCPProxyEndpointDTO) bool {
	placedBy := make(map[string][]string, len(placed))
	for _, endpoint := range placed {
		placedBy[strings.TrimSpace(endpoint.ID)] = endpoint.Gateways
	}
	kept := make(map[string]bool, len(requested))
	for _, endpoint := range requested {
		id := strings.TrimSpace(endpoint.ID)
		kept[id] = true
		if endpoint.Gateways != nil && !sameHandles(endpoint.Gateways, placedBy[id]) {
			return true
		}
	}
	for id, gateways := range placedBy {
		if !kept[id] && len(gateways) > 0 {
			return true
		}
	}
	return false
}

// sameHandles reports whether two gateway handle lists name the same gateways, in any order.
func sameHandles(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[string]int, len(a))
	for _, h := range a {
		set[strings.TrimSpace(h)]++
	}
	for _, h := range b {
		h = strings.TrimSpace(h)
		if set[h] == 0 {
			return false
		}
		set[h]--
	}
	return true
}

// mcpDeployRequestOf is the endpoint and gateway handle of an McpProxyDeployRequest body. The gateway is required; the
// endpoint may be left out for a proxy with one endpoint.
func mcpDeployRequestOf(r *http.Request) (endpoint, gateway string, err error) {
	var req gwspec.McpProxyDeployRequest
	if err := decodeDeployRequest(r, &req); err != nil {
		return "", "", err
	}
	if strings.TrimSpace(req.Gateway) == "" {
		return "", "", fmt.Errorf("%w: gateway is required", httpx.ErrInvalidInput)
	}
	return req.GetEndpoint(), req.Gateway, nil
}

// DeployMCPProxy handles POST /mcp-proxies/{proxyId}/deploy.
func (c *mcpProxyController) DeployMCPProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	proxyID := r.PathValue(gwutil.PathParamProxyId)
	log := logger.GetLogger(ctx).With("ouID", ouID, "proxyID", proxyID)
	const op = "DeployMCPProxy"

	endpoint, gateway, err := mcpDeployRequestOf(r)
	if err != nil {
		writeGatewayDeployError(w, log, op, "MCP proxy not found", err)
		return
	}
	summary, proxy, deployed, placed, err := c.mcpProxyService.DeployEndpointToGateway(ctx, ouID, proxyID, endpoint, gateway)
	if proxy != nil {
		modkit.AuditResource(ctx, mcpAuditResource, proxy.ID, proxy.Name)
	}
	if err != nil {
		writeGatewayDeployError(w, log, op, "MCP proxy not found", err)
		return
	}
	if placed {
		// Agents already promoted into the gateway's environment were left with empty MCP variables; bind them now,
		// as an update that adds the gateway does.
		reconcileMCPBindingsInBackground(ctx, log, op,
			func(reconcileCtx context.Context) error {
				return c.agentConfigService.ReconcileMCPBindingsForProxy(reconcileCtx, ouID, proxy.ID)
			},
			"ouID", ouID, "proxyID", proxy.ID)
	}
	writeDeploySummary(w, summary, deployed, placed)
}

// UndeployMCPProxy handles POST /mcp-proxies/{proxyId}/undeploy.
func (c *mcpProxyController) UndeployMCPProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	proxyID := r.PathValue(gwutil.PathParamProxyId)
	log := logger.GetLogger(ctx).With("ouID", ouID, "proxyID", proxyID)
	const op = "UndeployMCPProxy"

	gateway, err := gatewayOf(r)
	if err != nil {
		writeGatewayDeployError(w, log, op, "MCP proxy not found", err)
		return
	}
	summary, proxy, endpoint, err := c.mcpProxyService.UndeployFromGateway(ctx, ouID, proxyID, gateway)
	if proxy != nil {
		modkit.AuditResource(ctx, mcpAuditResource, proxy.ID, proxy.Name)
	}
	if err != nil {
		writeGatewayDeployError(w, log, op, "MCP proxy not found", err)
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.DeploymentSummary(*summary, endpoint))
}
