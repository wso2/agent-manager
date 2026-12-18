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
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// proxyPlacementFailedMessage tells the caller the proxy was saved, so a repeated PUT can finish the placement.
const proxyPlacementFailedMessage = "The LLM proxy was saved, but none of the requested gateways accepted it"

// proxyNotCreatedMessage tells the caller a create was undone, so the same request can be sent again.
const proxyNotCreatedMessage = "The LLM proxy was not created, because none of the requested gateways accepted it"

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

// providerHandle names a provider by its handle; only a provider that is gone falls back to its UUID.
func (c *llmController) providerHandle(ctx context.Context, ouID string, providerUUID uuid.UUID, cache map[uuid.UUID]string) (string, error) {
	if handle, ok := cache[providerUUID]; ok {
		return handle, nil
	}
	handle := providerUUID.String()
	provider, err := c.providerService.Get(ctx, providerUUID.String(), ouID)
	switch {
	case err == nil:
		handle = provider.Configuration.Handle
	case err != nil && !errors.Is(err, gwerr.ErrLLMProviderNotFound):
		return "", err
	}
	cache[providerUUID] = handle
	return handle, nil
}

// proxyDocument builds the proxy's document with the gateways it is placed on. The message is what a caller may be told
// when it fails.
func (c *llmController) proxyDocument(
	ctx context.Context, op, ouID, project string, proxy *gwmodels.LLMProxy,
) (apiv1.LlmProxyDocument, string, error) {
	log := logger.GetLogger(ctx)
	placement, err := c.providerService.ProviderPlacement(ctx, ouID, []uuid.UUID{proxy.UUID})
	if err != nil {
		log.Error(op+": failed to read the placement", "ouID", ouID, "proxyID", proxy.UUID, "error", err)
		return apiv1.LlmProxyDocument{}, "Error fetching deployed gateways", err
	}
	handle, err := c.providerHandle(ctx, ouID, proxy.ProviderUUID, map[uuid.UUID]string{})
	if err != nil {
		log.Error(op+": failed to read the provider", "ouID", ouID, "proxyID", proxy.UUID, "error", err)
		return apiv1.LlmProxyDocument{}, "Failed to render LLM proxy", err
	}
	marks, err := c.proxyService.ImportMarks(ctx, ouID, proxy)
	if err != nil {
		log.Error(op+": failed to read the import mark", "ouID", ouID, "proxyID", proxy.UUID, "error", err)
		return apiv1.LlmProxyDocument{}, "Failed to render LLM proxy", err
	}
	var managed *gwmodels.ImportedArtifact
	if mark, ok := marks[proxy.UUID]; ok {
		managed = &mark
	}
	doc, err := gwconv.LLMProxyDocument(proxy, project, handle, placement[proxy.UUID], managed)
	if err != nil {
		log.Error(op+": failed to render the document", "ouID", ouID, "proxyID", proxy.UUID, "error", err)
		return apiv1.LlmProxyDocument{}, "Failed to render LLM proxy", err
	}
	return doc, "", nil
}

// renderLLMProxy builds the proxy's document; on failure it writes a 500.
func (c *llmController) renderLLMProxy(
	w http.ResponseWriter, ctx context.Context, op, ouID, project string, proxy *gwmodels.LLMProxy,
) (apiv1.LlmProxyDocument, bool) {
	doc, message, err := c.proxyDocument(ctx, op, ouID, project, proxy)
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, message)
		return apiv1.LlmProxyDocument{}, false
	}
	return doc, true
}

// resolveProxyProvider turns spec.provider into the provider's UUID; on failure it writes the response.
func (c *llmController) resolveProxyProvider(
	w http.ResponseWriter, ctx context.Context, op, ouID, handle string,
) (string, bool) {
	provider, err := c.providerService.Get(ctx, handle, ouID)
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

// validateProxyPlacement refuses an unusable spec.gateways before anything is written; it writes the response on refusal.
func (c *llmController) validateProxyPlacement(
	w http.ResponseWriter, ctx context.Context, op, ouID, proxyHandle string, gateways []string,
) bool {
	_, err := c.proxyDeploymentService.ValidatePlacement(ctx, proxyHandle, ouID, gateways)
	if err == nil {
		return true
	}
	if errors.Is(err, httpx.ErrInvalidInput) {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
		return false
	}
	if errors.Is(err, gwerr.ErrLLMProxyNotFound) {
		httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM proxy not found")
		return false
	}
	logger.GetLogger(ctx).Error(op+": failed to validate the placement", "ouID", ouID, "error", err)
	httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to validate the gateways")
	return false
}

// syncProxyPlacement applies spec.gateways and returns a warning for each gateway it could not reach; a refusal
// writes the response. A create passes its project to have the new proxy deleted again when nothing was placed, so a
// failed POST leaves no resource behind and the corrected request is not a 409.
func (c *llmController) syncProxyPlacement(
	w http.ResponseWriter, ctx context.Context, op, ouID, proxyID, createdInProject string, gateways []string,
) ([]string, bool) {
	log := logger.GetLogger(ctx)
	deployed, undeployed, err := c.proxyDeploymentService.SyncPlacement(ctx, proxyID, ouID, gateways)
	if err != nil {
		c.discardCreatedProxy(ctx, op, ouID, proxyID, createdInProject)
		if writeArtifactGuardError(w, err) {
			return nil, false
		}
		if errors.Is(err, httpx.ErrInvalidInput) {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
			return nil, false
		}
		log.Error(op+": failed to place the proxy", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to place LLM proxy on its gateways")
		return nil, false
	}
	warnings := gwconv.PlacementWarnings(deployed, undeployed)
	for _, warning := range warnings {
		log.Warn(op+": placement incomplete", "ouID", ouID, "proxyID", proxyID, "warning", warning)
	}
	// Like a provider, a request whose every new gateway failed is an error; a partial failure is a warning.
	if gwconv.AllFailed(deployed) {
		message := proxyPlacementFailedMessage
		if createdInProject != "" && c.discardCreatedProxy(ctx, op, ouID, proxyID, createdInProject) {
			message = proxyNotCreatedMessage
		}
		httpx.WriteErrorResponse(w, http.StatusBadGateway, message+": "+strings.Join(warnings, "; "))
		return nil, false
	}
	return warnings, true
}

// discardCreatedProxy deletes a proxy whose create could not be completed; it reports whether the proxy is gone. It does
// nothing for an update.
func (c *llmController) discardCreatedProxy(ctx context.Context, op, ouID, proxyID, projectUUID string) bool {
	if projectUUID == "" {
		return false
	}
	// The cleanup outlives a request that was cancelled, or the proxy would stay and block the retry with a 409.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gwsvc.GatewayDeletionTimeout)
	defer cancel()
	if err := c.proxyService.DeleteInProject(cleanupCtx, proxyID, ouID, projectUUID, c.proxyDeploymentService); err != nil {
		logger.GetLogger(ctx).Error(op+": failed to discard the proxy of a failed create",
			"ouID", ouID, "proxyID", proxyID, "error", err)
		return false
	}
	return true
}

// redeployProxy re-renders the proxy on the gateways that keep it, so an update reaches them; a failure is a warning,
// because the update is saved and the gateways keep serving what they had.
func (c *llmController) redeployProxy(ctx context.Context, ouID string, proxy *gwmodels.LLMProxy) []string {
	if err := c.proxyDeploymentService.RedeployEverywhere(ctx, proxy, ouID, "LLM proxy updated"); err != nil {
		logger.GetLogger(ctx).Warn("UpdateLLMProxy: failed to redeploy", "ouID", ouID, "proxyID", proxy.UUID, "error", err)
		return []string{"could not re-render the proxy on its gateways"}
	}
	return nil
}

// CreateLLMProxy handles POST /api/v1/llm-proxies; the project comes from the metadata project-id annotation.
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
	var ok bool
	if doc.Spec.Gateways, ok = c.resolveGatewayHandles(w, ctx, "CreateLLMProxy", ouID, doc.Spec.Gateways); !ok {
		return
	}

	if !c.requireDeployForPlacement(w, ctx, gwperm.LLMProxyDeploy, len(doc.Spec.Gateways) > 0) {
		return
	}
	projectUUID, ok := c.projectOf(w, ctx, "CreateLLMProxy", ouID, modkit.ProjectOf(doc.Metadata.Annotations))
	if !ok {
		return
	}
	if len(doc.Spec.Gateways) > 0 && !c.validateProxyPlacement(w, ctx, "CreateLLMProxy", ouID, "", doc.Spec.Gateways) {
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

	created, err := c.proxyService.Create(ctx, ouID, gwsvc.CallerSubject(ctx), proxy)
	if err != nil {
		switch {
		case errors.Is(err, gwerr.ErrLLMProxyExists):
			httpx.WriteErrorResponse(w, http.StatusConflict, "LLM proxy already exists")
		case errors.Is(err, gwerr.ErrLLMProviderNotFound):
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Referenced provider not found")
		case errors.Is(err, gwerr.ErrProjectNotFound):
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Project not found")
		case writeProviderModelRuleError(w, err):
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
	var warnings []string
	if len(doc.Spec.Gateways) > 0 {
		if warnings, ok = c.syncProxyPlacement(w, ctx, "CreateLLMProxy", ouID, created.Handle, projectUUID, doc.Spec.Gateways); !ok {
			return
		}
	}

	// The proxy is saved by now, so a failure to read it back must not turn the create into an error: the caller
	// would retry and get a 409. The document is built from what was written, with a warning.
	out, _, err := c.proxyDocument(ctx, "CreateLLMProxy", ouID, modkit.ProjectOf(doc.Metadata.Annotations), created)
	if err != nil {
		out, err = gwconv.LLMProxyDocument(created, modkit.ProjectOf(doc.Metadata.Annotations), doc.Spec.Provider, nil, nil)
		if err != nil {
			log.Error("CreateLLMProxy: failed to render the created proxy", "ouID", ouID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to render LLM proxy")
			return
		}
		warnings = append(warnings, "the proxy was created, but its placement could not be read back")
	}
	out.Status = gwconv.WithWarnings(out.Status, warnings)
	httpx.WriteSuccessResponse(w, http.StatusCreated, out)
}

// ListLLMProxies handles GET /api/v1/llm-proxies?project=.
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
		if _, err := c.providerHandle(ctx, ouID, p.ProviderUUID, handles); err != nil {
			log.Error("ListLLMProxies: failed to read the provider", "ouID", ouID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to render LLM proxies")
			return
		}
	}

	marks, err := c.proxyService.ImportMarks(ctx, ouID, proxies...)
	if err != nil {
		log.Error("ListLLMProxies: failed to read the import marks", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to render LLM proxies")
		return
	}

	resp, err := gwconv.LLMProxyList(proxies, project, handles, placement, marks, limit, offset, total)
	if err != nil {
		log.Error("ListLLMProxies: failed to render the documents", "ouID", ouID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to render LLM proxies")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// GetLLMProxy handles GET /api/v1/llm-proxies/{proxyId}?project=.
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

// updateImportedProxy saves the description of a proxy a gateway created. The document may echo the gateway's
// placement and fields, but a change to any of them would change what the gateway runs, so it is refused.
func (c *llmController) updateImportedProxy(
	w http.ResponseWriter, ctx context.Context, ouID, project string, existing *gwmodels.LLMProxy,
	gateways []string, description *string, body []byte,
) {
	log := logger.GetLogger(ctx)
	current, message, err := c.proxyDocument(ctx, "UpdateLLMProxy", ouID, project, existing)
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, message)
		return
	}
	changed, err := gwconv.LLMProxySpecChanged(current, body)
	if err != nil {
		log.Error("UpdateLLMProxy: failed to compare the document", "ouID", ouID, "proxyID", existing.UUID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to update LLM proxy")
		return
	}
	if changed {
		writeArtifactGuardError(w, gwerr.ErrArtifactReadOnly)
		return
	}
	if gateways != nil {
		placed, err := c.proxyDeploymentService.PlacedGatewaysOfProxy(ctx, existing.Handle, ouID)
		if err != nil {
			log.Error("UpdateLLMProxy: failed to read the placement", "ouID", ouID, "proxyID", existing.UUID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to update LLM proxy")
			return
		}
		if !sameGateways(gateways, placed) {
			writeArtifactGuardError(w, gwerr.ErrArtifactReadOnly)
			return
		}
	}
	update := &gwmodels.LLMProxy{}
	if description != nil {
		update.Description = *description
	}
	// Tied to the proxy checked above, should another take its handle meanwhile.
	updated, err := c.proxyService.UpdateChecked(ctx, existing.UUID, existing.Handle, ouID, update)
	if err != nil {
		if writeArtifactGuardError(w, err) {
			return
		}
		if errors.Is(err, gwerr.ErrLLMProxyNotFound) {
			httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM proxy not found")
			return
		}
		log.Error("UpdateLLMProxy: failed to update proxy", "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to update LLM proxy")
		return
	}
	out, ok := c.renderLLMProxy(w, ctx, "UpdateLLMProxy", ouID, project, updated)
	if !ok {
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// UpdateLLMProxy handles PUT /api/v1/llm-proxies/{proxyId}?project=; the spec replaces the stored one.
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
	var ok bool
	if doc.Spec.Gateways, ok = c.resolveGatewayHandles(w, ctx, "UpdateLLMProxy", ouID, doc.Spec.Gateways); !ok {
		return
	}
	if modkit.ProjectOf(doc.Metadata.Annotations) != project {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "metadata annotation project does not match the project query parameter")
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

	// The guard comes before any placement read: it may drop a detached import's placement.
	imported, err := c.proxyService.Imported(ctx, ouID, existing.UUID)
	if err != nil {
		log.Error("UpdateLLMProxy: failed to check the proxy's origin", "ouID", ouID, "proxyID", proxyID, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to update LLM proxy")
		return
	}
	if imported {
		c.updateImportedProxy(w, ctx, ouID, project, existing, doc.Spec.Gateways, req.Description, body)
		return
	}

	if err := c.proxyDeploymentService.RequireUserManaged(ctx, existing.Handle, ouID); err != nil {
		writeUserManagedProxyError(w, log, "UpdateLLMProxy", proxyID, err)
		return
	}
	// Only a list that differs from the stored placement needs the deploy permission; a caller who may deploy needs
	// no comparison.
	if doc.Spec.Gateways != nil && !c.canDeploy(ctx, gwperm.LLMProxyDeploy) {
		placed, err := c.proxyDeploymentService.PlacedGatewaysOfProxy(ctx, existing.Handle, ouID)
		if err != nil {
			log.Error("UpdateLLMProxy: failed to read the placement", "ouID", ouID, "proxyID", proxyID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to update LLM proxy")
			return
		}
		if !c.requireDeployForPlacement(w, ctx, gwperm.LLMProxyDeploy, !sameGateways(doc.Spec.Gateways, placed)) {
			return
		}
	}
	if doc.Spec.Gateways != nil && !c.validateProxyPlacement(w, ctx, "UpdateLLMProxy", ouID, existing.Handle, doc.Spec.Gateways) {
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

	updated, err := c.proxyService.Update(ctx, existing.Handle, ouID, proxy)
	if err != nil {
		switch {
		case errors.Is(err, gwerr.ErrLLMProxyNotFound):
			httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM proxy not found")
		case errors.Is(err, gwerr.ErrLLMProviderNotFound):
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Referenced provider not found")
		case writeProviderModelRuleError(w, err):
		case errors.Is(err, httpx.ErrInvalidInput):
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid input")
		default:
			log.Error("UpdateLLMProxy: failed to update proxy", "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to update LLM proxy")
		}
		return
	}

	// The gateways that keep the proxy are re-rendered, since only a new deployment carries the edit to them. A list
	// that empties the placement has none to re-render.
	var warnings []string
	if doc.Spec.Gateways == nil || len(doc.Spec.Gateways) > 0 {
		warnings = c.redeployProxy(ctx, ouID, updated)
	}
	// An absent spec.gateways leaves the placement alone; a declared list is the new placement.
	if doc.Spec.Gateways != nil {
		placementWarnings, ok := c.syncProxyPlacement(w, ctx, "UpdateLLMProxy", ouID, updated.Handle, "", doc.Spec.Gateways)
		if !ok {
			return
		}
		warnings = append(warnings, placementWarnings...)
		// A list that empties the placement re-renders nothing, unless a removal failed: that gateway still serves the
		// proxy, so it must get the edit.
		if len(doc.Spec.Gateways) == 0 && len(placementWarnings) > 0 {
			warnings = append(warnings, c.redeployProxy(ctx, ouID, updated)...)
		}
	}

	out, ok := c.renderLLMProxy(w, ctx, "UpdateLLMProxy", ouID, project, updated)
	if !ok {
		return
	}
	out.Status = gwconv.WithWarnings(out.Status, warnings)
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// DeleteLLMProxy handles DELETE /api/v1/llm-proxies/{proxyId}?project=.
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
		case writeArtifactGuardError(w, err):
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
