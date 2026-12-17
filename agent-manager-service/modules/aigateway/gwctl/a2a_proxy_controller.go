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
	"errors"
	"io"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// A2AProxyController serves A2A proxies: external agents of a project routed through the gateway.
type A2AProxyController interface {
	CreateA2AProxy(w http.ResponseWriter, r *http.Request)
	ListA2AProxies(w http.ResponseWriter, r *http.Request)
	GetA2AProxy(w http.ResponseWriter, r *http.Request)
	UpdateA2AProxy(w http.ResponseWriter, r *http.Request)
	DeleteA2AProxy(w http.ResponseWriter, r *http.Request)
	RefreshA2AProxy(w http.ResponseWriter, r *http.Request)
}

type a2aProxyController struct {
	proxyService gwsvc.A2AProxyService
}

// NewA2AProxyController creates an A2AProxyController.
func NewA2AProxyController(proxyService gwsvc.A2AProxyService) A2AProxyController {
	return &a2aProxyController{proxyService: proxyService}
}

// a2aProxyPath is the organization, project and proxy a /a2a-proxies/{proxyName} request names; the proxy's
// name is its agent's.
func a2aProxyPath(r *http.Request) (ouID, projName, agentName string) {
	return modkit.OrgID(r.Context()), gwutil.Project(r), r.PathValue(gwutil.PathParamProxyName)
}

func (c *a2aProxyController) CreateA2AProxy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	doc, auth, ok := readA2AProxyDocument(w, r, "CreateA2AProxy")
	if !ok {
		return
	}
	project, agentName := modkit.ProjectOf(doc.Metadata.Annotations), doc.Spec.Agent
	// The project is only in the body, so name it for the audit record and the event.
	modkit.AuditProject(ctx, project)
	modkit.EventProject(ctx, project)
	err := c.proxyService.SetA2AProxy(ctx, ouID, project, agentName, gwmodels.DefaultEnvironmentName, gwsvc.A2AProxyCreate, auth)
	if err != nil {
		writeA2AProxyError(w, r, err, "Failed to create the A2A proxy")
		return
	}
	c.writeSavedProxy(w, r, ouID, project, doc, http.StatusCreated)
}

func (c *a2aProxyController) ListA2AProxies(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID, project := modkit.OrgID(ctx), gwutil.Project(r)
	limit, offset := listBounds(r)
	proxies, total, err := c.proxyService.ListA2AProxies(ctx, ouID, project, gwmodels.DefaultEnvironmentName, limit, offset)
	if err != nil {
		writeA2AProxyError(w, r, err, "Failed to list the A2A proxies")
		return
	}
	list := make([]apiv1.A2aProxyDocument, 0, len(proxies))
	for _, p := range proxies {
		list = append(list, gwconv.A2AProxyDocument(project, p))
	}
	limit32, offset32, total32 := int32(limit), int32(offset), int32(total) //nolint:gosec // bounded by listBounds and the page
	httpx.WriteSuccessResponse(w, http.StatusOK, apiv1.A2AProxyListResponse{
		Count:      int32(len(list)), //nolint:gosec // at most maxListLimit
		List:       list,
		Pagination: apiv1.Pagination{Limit: &limit32, Offset: &offset32, Total: &total32},
	})
}

func (c *a2aProxyController) GetA2AProxy(w http.ResponseWriter, r *http.Request) {
	ouID, project, agentName := a2aProxyPath(r)
	c.writeProxy(w, r, ouID, project, agentName, http.StatusOK)
}

func (c *a2aProxyController) UpdateA2AProxy(w http.ResponseWriter, r *http.Request) {
	ouID, project, agentName := a2aProxyPath(r)
	doc, auth, ok := readA2AProxyDocument(w, r, "UpdateA2AProxy")
	if !ok {
		return
	}
	if modkit.ProjectOf(doc.Metadata.Annotations) != project {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "metadata annotation project does not match the project query parameter")
		return
	}
	if doc.Metadata.Name != agentName {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "metadata.name does not match the A2A proxy in the path")
		return
	}
	err := c.proxyService.SetA2AProxy(r.Context(), ouID, project, agentName, gwmodels.DefaultEnvironmentName, gwsvc.A2AProxyUpdate, auth)
	if err != nil {
		writeA2AProxyError(w, r, err, "Failed to update the A2A proxy")
		return
	}
	c.writeSavedProxy(w, r, ouID, project, doc, http.StatusOK)
}

func (c *a2aProxyController) DeleteA2AProxy(w http.ResponseWriter, r *http.Request) {
	ouID, project, agentName := a2aProxyPath(r)
	if err := c.proxyService.DeleteA2AProxy(r.Context(), ouID, project, agentName, gwmodels.DefaultEnvironmentName); err != nil {
		writeA2AProxyError(w, r, err, "Failed to delete the A2A proxy")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *a2aProxyController) RefreshA2AProxy(w http.ResponseWriter, r *http.Request) {
	ouID, project, agentName := a2aProxyPath(r)
	if err := c.proxyService.RefreshA2AProxy(r.Context(), ouID, project, agentName, gwmodels.DefaultEnvironmentName); err != nil {
		writeA2AProxyError(w, r, err, "Failed to refresh the A2A proxy")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// writeProxy answers with the proxy as it now stands.
func (c *a2aProxyController) writeProxy(w http.ResponseWriter, r *http.Request, ouID, project, agentName string, code int) {
	status, err := c.proxyService.GetA2AProxy(r.Context(), ouID, project, agentName, gwmodels.DefaultEnvironmentName)
	if err != nil {
		writeA2AProxyError(w, r, err, "Failed to get the A2A proxy")
		return
	}
	httpx.WriteSuccessResponse(w, code, gwconv.A2AProxyDocument(project, *status))
}

// writeSavedProxy answers a write with the proxy as it now stands. The write is saved, so a failed re-read
// answers with the saved document, without status, rather than an error a retry would turn into a 409.
func (c *a2aProxyController) writeSavedProxy(w http.ResponseWriter, r *http.Request, ouID, project string,
	doc apiv1.A2aProxyDocument, code int,
) {
	status, err := c.proxyService.GetA2AProxy(r.Context(), ouID, project, doc.Spec.Agent, gwmodels.DefaultEnvironmentName)
	if err == nil {
		httpx.WriteSuccessResponse(w, code, gwconv.A2AProxyDocument(project, *status))
		return
	}
	logger.GetLogger(r.Context()).Warn("A2A proxy saved, but reading it back failed", "agent", doc.Spec.Agent, "error", err)
	httpx.WriteSuccessResponse(w, code, gwconv.SavedA2AProxyDocument(project, doc))
}

// readA2AProxyDocument reads and checks the body of a create or update; false means the response is written.
func readA2AProxyDocument(w http.ResponseWriter, r *http.Request, op string) (apiv1.A2aProxyDocument, *gwmodels.A2AProxyAuthUpdate, bool) {
	ctx := r.Context()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return apiv1.A2aProxyDocument{}, nil, false
	}
	doc, auth, err := gwconv.A2AProxyFromDocument(body)
	if err != nil {
		writeDocumentError(w, ctx, op, modkit.OrgID(ctx), err)
		return doc, nil, false
	}
	return doc, auth, true
}

// writeA2AProxyError maps the proxy sentinels, then defers to handleCommonErrors (which owns the
// 503 for an audit refusal, shared with the card-source routes).
func writeA2AProxyError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	logger.GetLogger(r.Context()).Warn("A2A proxy request failed", "path", r.URL.Path, "error", err)
	switch {
	case errors.Is(err, gwerr.ErrEnvironmentNotProxied):
		httpx.WriteErrorResponse(w, http.StatusNotFound, err.Error())
	case errors.Is(err, gwerr.ErrA2AProxyNeedsCardSource), errors.Is(err, gwerr.ErrA2AProxyExists):
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, gwerr.ErrAgentNotA2A),
		errors.Is(err, gwerr.ErrA2AProxyAgentNotExternal),
		errors.Is(err, gwerr.ErrInvalidUpstreamAuth),
		errors.Is(err, gwerr.ErrA2AProxyUpstreamAuthNeedsHTTPS),
		errors.Is(err, gwerr.ErrA2ACardURLNotProxyable):
		httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
	default:
		handleCommonErrors(w, err, fallback)
	}
}
