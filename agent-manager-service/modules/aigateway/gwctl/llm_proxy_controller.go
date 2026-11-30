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

package gwctl

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// proxyAuditResource names an LLM proxy in the audit record.
const proxyAuditResource = "llm-proxy"

// projectOf resolves a project handle to its UUID; on failure it writes the response and returns false.
func (c *llmController) projectOf(w http.ResponseWriter, ctx context.Context, op, ouID, project string) (string, bool) {
	log := logger.GetLogger(ctx)
	projectUUID, err := c.resolveProjectUUID(ctx, ouID, project)
	if err == nil {
		return projectUUID, true
	}
	if errors.Is(err, gwerr.ErrProjectNotFound) {
		log.Warn(op+": project not found", "ouID", ouID, "project", project)
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Project not found")
		return "", false
	}
	log.Error(op+": failed to resolve the project", "ouID", ouID, "project", project, "error", err)
	httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Internal server error")
	return "", false
}

// proxyInProject loads a proxy and treats one in another project as missing; on failure it writes the response.
func (c *llmController) proxyInProject(
	w http.ResponseWriter, ctx context.Context, op, ouID, proxyID, projectUUID string,
) (*gwmodels.LLMProxy, bool) {
	log := logger.GetLogger(ctx)
	proxy, err := c.proxyService.Get(proxyID, ouID)
	if err == nil && proxy.ProjectUUID.String() != projectUUID {
		err = gwerr.ErrLLMProxyNotFound
	}
	if err == nil {
		return proxy, true
	}
	switch {
	case errors.Is(err, gwerr.ErrLLMProxyNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM proxy not found")
	case errors.Is(err, httpx.ErrInvalidInput):
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid proxy id")
	default:
		log.Error(op+": failed to get the proxy", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to get LLM proxy")
	}
	return nil, false
}

// providerHandle names a provider by its handle, falling back to the UUID when the provider is gone.
func (c *llmController) providerHandle(ouID string, providerUUID uuid.UUID, cache map[uuid.UUID]string) string {
	if handle, ok := cache[providerUUID]; ok {
		return handle
	}
	handle := providerUUID.String()
	if provider, err := c.providerService.Get(providerUUID.String(), ouID); err == nil && provider.Artifact != nil {
		handle = provider.Artifact.Handle
	}
	cache[providerUUID] = handle
	return handle
}

// renderLLMProxy builds the proxy's document with the gateways it is placed on; on failure it writes a 500.
func (c *llmController) renderLLMProxy(
	w http.ResponseWriter, ctx context.Context, op, ouID, project string, proxy *gwmodels.LLMProxy,
) (gwspec.LlmProxyDocument, bool) {
	log := logger.GetLogger(ctx)
	placement, err := c.providerService.ProviderPlacement(ctx, ouID, []uuid.UUID{proxy.UUID})
	if err != nil {
		log.Error(op+": failed to read the placement", "ouID", ouID, "proxyID", proxy.UUID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Error fetching deployed gateways")
		return gwspec.LlmProxyDocument{}, false
	}
	handle := c.providerHandle(ouID, proxy.ProviderUUID, map[uuid.UUID]string{})
	doc, err := gwconv.LLMProxyDocument(proxy, project, handle, placement[proxy.UUID])
	if err != nil {
		log.Error(op+": failed to render the document", "ouID", ouID, "proxyID", proxy.UUID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to render LLM proxy")
		return gwspec.LlmProxyDocument{}, false
	}
	return doc, true
}

// resolveProxyProvider turns spec.provider into the provider's UUID; on failure it writes the response.
func (c *llmController) resolveProxyProvider(
	w http.ResponseWriter, ctx context.Context, op, ouID, handle string,
) (string, bool) {
	provider, err := c.providerService.Get(handle, ouID)
	if err == nil {
		return provider.UUID.String(), true
	}
	if errors.Is(err, gwerr.ErrLLMProviderNotFound) || errors.Is(err, httpx.ErrInvalidInput) {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Referenced provider not found")
		return "", false
	}
	logger.GetLogger(ctx).Error(op+": failed to resolve the provider", "ouID", ouID, "provider", handle, "error", err)
	httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to resolve the referenced provider")
	return "", false
}

// syncProxyPlacement applies spec.gateways and logs each gateway that could not be reached; a refusal writes the response.
func (c *llmController) syncProxyPlacement(
	w http.ResponseWriter, ctx context.Context, op, ouID, proxyID string, gateways []string,
) bool {
	log := logger.GetLogger(ctx)
	deployed, undeployed, err := c.proxyDeploymentService.SyncPlacement(ctx, proxyID, ouID, gateways)
	if err != nil {
		if errors.Is(err, httpx.ErrInvalidInput) {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
			return false
		}
		log.Error(op+": failed to place the proxy", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to place LLM proxy on its gateways")
		return false
	}
	for _, r := range append(deployed, undeployed...) {
		if !r.Success {
			log.Warn(op+": placement failed for gateway", "ouID", ouID, "gatewayID", r.GatewayID, "error", r.Error)
		}
	}
	return true
}

// CreateLLMProxy handles POST /m/ai-gateway/llm-proxies; the project comes from metadata.project.
func (c *llmController) CreateLLMProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(ctx)

	body, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes))
	if err != nil {
		log.Error("CreateLLMProxy: failed to read the body", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	doc, req, err := gwconv.LLMProxyFromDocument(body)
	if err != nil {
		writeDocumentError(w, ctx, "CreateLLMProxy", ouID, err)
		return
	}

	projectUUID, ok := c.projectOf(w, ctx, "CreateLLMProxy", ouID, doc.Metadata.Project)
	if !ok {
		return
	}
	providerUUID, ok := c.resolveProxyProvider(w, ctx, "CreateLLMProxy", ouID, doc.Spec.Provider)
	if !ok {
		return
	}
	req.ProviderUuid = providerUUID
	req.Configuration.Provider = &providerUUID

	proxy, err := gwconv.ConvertSpecToModelLLMProxy(&req, projectUUID)
	if err != nil {
		log.Error("CreateLLMProxy: failed to convert the document", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid UUID in request")
		return
	}

	created, err := c.proxyService.Create(ctx, ouID, "system", proxy)
	if err != nil {
		switch {
		case errors.Is(err, gwerr.ErrLLMProxyExists):
			httpx.WriteErrorResponse(w, http.StatusConflict, "LLM proxy already exists")
		case errors.Is(err, gwerr.ErrLLMProviderNotFound):
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Referenced provider not found")
		case errors.Is(err, gwerr.ErrLLMProviderBeingDeleted):
			httpx.WriteErrorResponse(w, http.StatusConflict, gwerr.ErrLLMProviderBeingDeleted.Error())
		case errors.Is(err, gwerr.ErrProjectNotFound):
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Project not found")
		case errors.Is(err, httpx.ErrInvalidInput):
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid input")
		default:
			log.Error("CreateLLMProxy: failed to create proxy", "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to create LLM proxy")
		}
		return
	}
	modkit.AuditResource(ctx, proxyAuditResource, created.UUID.String(), created.Handle)

	// spec.gateways places the proxy as part of the create.
	if len(doc.Spec.Gateways) > 0 &&
		!c.syncProxyPlacement(w, ctx, "CreateLLMProxy", ouID, created.Handle, doc.Spec.Gateways) {
		return
	}

	out, ok := c.renderLLMProxy(w, ctx, "CreateLLMProxy", ouID, doc.Metadata.Project, created)
	if !ok {
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, out)
}

// ListLLMProxies handles GET /m/ai-gateway/llm-proxies?project=.
func (c *llmController) ListLLMProxies(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(ctx)
	project := gwutil.Project(r)

	projectUUID, ok := c.projectOf(w, ctx, "ListLLMProxies", ouID, project)
	if !ok {
		return
	}
	limit, offset := listBounds(r)

	proxies, total, err := c.proxyService.List(ouID, &projectUUID, limit, offset)
	if err != nil {
		log.Error("ListLLMProxies: failed to list proxies", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to list LLM proxies")
		return
	}

	ids := make([]uuid.UUID, 0, len(proxies))
	for _, p := range proxies {
		ids = append(ids, p.UUID)
	}
	placement, err := c.providerService.ProviderPlacement(ctx, ouID, ids)
	if err != nil {
		log.Error("ListLLMProxies: failed to read the placement", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Error fetching deployed gateways")
		return
	}
	handles := make(map[uuid.UUID]string)
	for _, p := range proxies {
		c.providerHandle(ouID, p.ProviderUUID, handles)
	}

	resp, err := gwconv.LLMProxyList(proxies, project, handles, placement, limit, offset, total)
	if err != nil {
		log.Error("ListLLMProxies: failed to render the documents", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to render LLM proxies")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// GetLLMProxy handles GET /m/ai-gateway/llm-proxies/{proxyId}?project=.
func (c *llmController) GetLLMProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	project := gwutil.Project(r)
	proxyID := r.PathValue(gwutil.PathParamProxyId)

	projectUUID, ok := c.projectOf(w, ctx, "GetLLMProxy", ouID, project)
	if !ok {
		return
	}
	proxy, ok := c.proxyInProject(w, ctx, "GetLLMProxy", ouID, proxyID, projectUUID)
	if !ok {
		return
	}
	out, ok := c.renderLLMProxy(w, ctx, "GetLLMProxy", ouID, project, proxy)
	if !ok {
		return
	}
	modkit.AuditResource(ctx, proxyAuditResource, proxy.UUID.String(), proxy.Handle)
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// UpdateLLMProxy handles PUT /m/ai-gateway/llm-proxies/{proxyId}?project=; the spec replaces the stored one.
func (c *llmController) UpdateLLMProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(ctx)
	project := gwutil.Project(r)
	proxyID := r.PathValue(gwutil.PathParamProxyId)

	body, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes))
	if err != nil {
		log.Error("UpdateLLMProxy: failed to read the body", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	doc, req, err := gwconv.LLMProxyUpdateFromDocument(body)
	if err != nil {
		writeDocumentError(w, ctx, "UpdateLLMProxy", ouID, err)
		return
	}
	if doc.Metadata.Project != project {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "metadata.project does not match the project query parameter")
		return
	}

	projectUUID, ok := c.projectOf(w, ctx, "UpdateLLMProxy", ouID, project)
	if !ok {
		return
	}
	existing, ok := c.proxyInProject(w, ctx, "UpdateLLMProxy", ouID, proxyID, projectUUID)
	if !ok {
		return
	}
	// The document must name the proxy it updates; the path may be its handle or UUID.
	if doc.Metadata.Name != existing.Handle {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "metadata.name does not match the LLM proxy in the path")
		return
	}
	modkit.AuditResource(ctx, proxyAuditResource, existing.UUID.String(), existing.Handle)

	if err := c.proxyDeploymentService.RequireUserManaged(ctx, existing.Handle, ouID); err != nil {
		writeUserManagedProxyError(w, log, "UpdateLLMProxy", proxyID, err)
		return
	}
	providerUUID, ok := c.resolveProxyProvider(w, ctx, "UpdateLLMProxy", ouID, doc.Spec.Provider)
	if !ok {
		return
	}
	req.ProviderUuid = providerUUID
	req.Configuration.Provider = &providerUUID
	// An absent context keeps the stored one rather than clearing the proxy's route.
	if req.Configuration.Context == nil {
		req.Configuration.Context = existing.Configuration.Context
	}

	proxy, err := gwconv.ConvertSpecToModelLLMProxy(&req, projectUUID)
	if err != nil {
		log.Error("UpdateLLMProxy: failed to convert the document", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid UUID in request")
		return
	}

	updated, err := c.proxyService.Update(existing.Handle, ouID, proxy)
	if err != nil {
		switch {
		case errors.Is(err, gwerr.ErrLLMProxyNotFound):
			httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM proxy not found")
		case errors.Is(err, gwerr.ErrLLMProviderNotFound):
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Referenced provider not found")
		case errors.Is(err, httpx.ErrInvalidInput):
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid input")
		default:
			log.Error("UpdateLLMProxy: failed to update proxy", "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to update LLM proxy")
		}
		return
	}

	// An absent spec.gateways leaves the placement alone; a declared list is the new placement.
	if doc.Spec.Gateways != nil &&
		!c.syncProxyPlacement(w, ctx, "UpdateLLMProxy", ouID, updated.Handle, doc.Spec.Gateways) {
		return
	}

	out, ok := c.renderLLMProxy(w, ctx, "UpdateLLMProxy", ouID, project, updated)
	if !ok {
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// DeleteLLMProxy handles DELETE /m/ai-gateway/llm-proxies/{proxyId}?project=.
func (c *llmController) DeleteLLMProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(ctx)
	project := gwutil.Project(r)
	proxyID := r.PathValue(gwutil.PathParamProxyId)

	projectUUID, ok := c.projectOf(w, ctx, "DeleteLLMProxy", ouID, project)
	if !ok {
		return
	}
	proxy, ok := c.proxyInProject(w, ctx, "DeleteLLMProxy", ouID, proxyID, projectUUID)
	if !ok {
		return
	}
	modkit.AuditResource(ctx, proxyAuditResource, proxy.UUID.String(), proxy.Handle)

	if err := c.proxyDeploymentService.RequireUserManaged(ctx, proxy.Handle, ouID); err != nil {
		writeUserManagedProxyError(w, log, "DeleteLLMProxy", proxyID, err)
		return
	}
	if err := c.proxyService.DeleteInProject(ctx, proxy.Handle, ouID, projectUUID, c.proxyDeploymentService); err != nil {
		switch {
		case errors.Is(err, gwerr.ErrLLMProxyNotFound):
			httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM proxy not found")
		case errors.Is(err, httpx.ErrInvalidInput):
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid proxy id")
		default:
			log.Error("DeleteLLMProxy: failed to delete proxy", "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to delete LLM proxy")
		}
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusNoContent, struct{}{})
}
