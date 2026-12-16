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
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// mcpPublicationBase is where an MCP proxy's listing on one portal lives. The
// organization is the caller's, from the access token, as on the AI Gateway's
// document routes.
const mcpPublicationBase = "/api-portals/{portalHandle}/mcp-proxies/{proxyId}"

// agentPublicationBase is where an agent's listing on one portal lives; the agent's project is the
// project query parameter, as on the core's agent routes.
const agentPublicationBase = "/api-portals/{portalHandle}/agents/{agentName}"

// routeOptions are the options of routes that do more than need their
// permission. Registering, changing and removing a portal sets the shared key
// the portal trusts, so those routes are audited fail-closed; routes whose
// permission gates several operations name their action.
var routeOptions = map[string][]modkit.RouteOption{
	// These carry an Agent Card (the agent's own, or the listing's copy), which the core lets
	// only agent readers see; so do the draft save, publish and deprecate answers, below.
	"GET /agents/{agentName}/publications":                    {modkit.AlsoRequires(coreAgentRead)},
	"GET " + agentPublicationBase + "/draft":                  {modkit.AlsoRequires(coreAgentRead)},
	"GET " + agentPublicationBase + "/draft/definition":       {modkit.AlsoRequires(coreAgentRead)},
	"GET " + agentPublicationBase + "/publication":            {modkit.AlsoRequires(coreAgentRead)},
	"GET " + agentPublicationBase + "/publication/definition": {modkit.AlsoRequires(coreAgentRead)},
	"POST /api-portals":                                       {modkit.AuditFailClosed()},
	"PUT /api-portals/{portalHandle}":                         {modkit.AuditFailClosed()},
	"DELETE /api-portals/{portalHandle}":                      {modkit.AuditFailClosed()},
	// The portal page checks the connection on every view: one record per caller every 15
	// minutes is enough.
	"POST /api-portals/{portalHandle}/check-connection":      {modkit.Audit(ActionCheckPortal), modkit.AuditCoalesce(15 * time.Minute)},
	"PUT " + mcpPublicationBase + "/draft":                   {modkit.Audit(ActionSaveDraft)},
	"PUT " + mcpPublicationBase + "/draft/definition":        {modkit.Audit(ActionReplaceDefinition)},
	"PUT " + mcpPublicationBase + "/draft/synced-definition": {modkit.Audit(ActionReplaceDefinition)},
	"POST " + mcpPublicationBase + "/publish":                {modkit.Audit(ActionPublish)},
	"POST " + mcpPublicationBase + "/unpublish":              {modkit.Audit(ActionUnpublish)},
	"POST " + mcpPublicationBase + "/deprecate":              {modkit.Audit(ActionDeprecate)},
	"PUT " + mcpPublicationBase + "/draft/thumbnail":         {modkit.Audit(ActionSaveThumbnail)},
	"DELETE " + mcpPublicationBase + "/draft/thumbnail":      {modkit.Audit(ActionDeleteThumbnail)},
	"PUT " + mcpPublicationBase + "/draft/landing-page":      {modkit.Audit(ActionSaveLandingPage)},
	"DELETE " + mcpPublicationBase + "/draft/landing-page":   {modkit.Audit(ActionDeleteLandingPage)},
	"PUT " + agentPublicationBase + "/draft":                 {modkit.Audit(ActionSaveDraft), modkit.AlsoRequires(coreAgentRead)},
	"PUT " + agentPublicationBase + "/draft/definition":      {modkit.Audit(ActionReplaceDefinition)},
	"POST " + agentPublicationBase + "/publish":              {modkit.Audit(ActionPublish), modkit.AlsoRequires(coreAgentRead)},
	"POST " + agentPublicationBase + "/unpublish":            {modkit.Audit(ActionUnpublish)},
	"POST " + agentPublicationBase + "/deprecate":            {modkit.Audit(ActionDeprecate), modkit.AlsoRequires(coreAgentRead)},
	"PUT " + agentPublicationBase + "/draft/thumbnail":       {modkit.Audit(ActionSaveThumbnail)},
	"DELETE " + agentPublicationBase + "/draft/thumbnail":    {modkit.Audit(ActionDeleteThumbnail)},
	"PUT " + agentPublicationBase + "/draft/landing-page":    {modkit.Audit(ActionSaveLandingPage)},
	"DELETE " + agentPublicationBase + "/draft/landing-page": {modkit.Audit(ActionDeleteLandingPage)},
}

// RegisterRoutes mounts the API portal registry, under /api/v1.
func RegisterRoutes(rr Router, c Controller) {
	rr.HandleFuncWithValidationAndAuthz("GET /api-portals", portalperm.APIPortalRead, c.ListAPIPortals)
	rr.HandleFuncWithValidationAndAuthz("POST /api-portals", portalperm.APIPortalCreate, c.CreateAPIPortal)
	rr.HandleFuncWithValidationAndAuthz("GET /api-portals/{portalHandle}", portalperm.APIPortalRead, c.GetAPIPortal)
	rr.HandleFuncWithValidationAndAuthz("PUT /api-portals/{portalHandle}", portalperm.APIPortalUpdate, c.UpdateAPIPortal)
	rr.HandleFuncWithValidationAndAuthz("DELETE /api-portals/{portalHandle}", portalperm.APIPortalDelete, c.DeleteAPIPortal)
	rr.HandleFuncWithValidationAndAuthz("POST /api-portals/{portalHandle}/check-connection", portalperm.APIPortalRead,
		c.CheckAPIPortalConnection)
}

// RegisterMCPRoutes mounts the publishing of organization MCP proxies to API
// portals, below /api/v1.
func RegisterMCPRoutes(rr Router, c MCPController) {
	rr.HandleFuncWithValidationAndAuthz("GET "+mcpPublicationBase+"/draft", portalperm.PublicationDraftRead, c.GetMCPProxyDraft)
	rr.HandleFuncWithValidationAndAuthz("PUT "+mcpPublicationBase+"/draft", portalperm.PublicationDraftUpdate, c.SaveMCPProxyDraft)
	rr.HandleFuncWithValidationAndAuthz("GET "+mcpPublicationBase+"/draft/definition", portalperm.PublicationDraftRead,
		c.GetMCPProxyDraftDefinition)
	rr.HandleFuncWithValidationAndAuthz("PUT "+mcpPublicationBase+"/draft/definition", portalperm.PublicationDraftUpdate,
		c.ReplaceMCPProxyDraftDefinition)
	rr.HandleFuncWithValidationAndAuthz("GET "+mcpPublicationBase+"/draft/synced-definition", portalperm.PublicationDraftRead,
		c.GetMCPProxyDraftSyncedDefinition)
	rr.HandleFuncWithValidationAndAuthz("PUT "+mcpPublicationBase+"/draft/synced-definition", portalperm.PublicationDraftUpdate,
		c.ReplaceMCPProxyDraftSyncedDefinition)
	rr.HandleFuncWithValidationAndAuthz("GET "+mcpPublicationBase+"/draft/thumbnail", portalperm.PublicationDraftRead,
		c.GetMCPProxyDraftThumbnail)
	rr.HandleFuncWithValidationAndAuthz("PUT "+mcpPublicationBase+"/draft/thumbnail", portalperm.PublicationDraftUpdate,
		c.SaveMCPProxyDraftThumbnail)
	rr.HandleFuncWithValidationAndAuthz("DELETE "+mcpPublicationBase+"/draft/thumbnail", portalperm.PublicationDraftUpdate,
		c.DeleteMCPProxyDraftThumbnail)
	rr.HandleFuncWithValidationAndAuthz("GET "+mcpPublicationBase+"/draft/landing-page", portalperm.PublicationDraftRead,
		c.GetMCPProxyDraftLandingPage)
	rr.HandleFuncWithValidationAndAuthz("PUT "+mcpPublicationBase+"/draft/landing-page", portalperm.PublicationDraftUpdate,
		c.SaveMCPProxyDraftLandingPage)
	rr.HandleFuncWithValidationAndAuthz("DELETE "+mcpPublicationBase+"/draft/landing-page", portalperm.PublicationDraftUpdate,
		c.DeleteMCPProxyDraftLandingPage)
	rr.HandleFuncWithValidationAndAuthz("GET "+mcpPublicationBase+"/publication", portalperm.PublicationRead,
		c.GetMCPProxyPublication)
	rr.HandleFuncWithValidationAndAuthz("GET "+mcpPublicationBase+"/publication/definition", portalperm.PublicationRead,
		c.GetMCPProxyPublicationDefinition)
	rr.HandleFuncWithValidationAndAuthz("GET "+mcpPublicationBase+"/publication/synced-definition", portalperm.PublicationRead,
		c.GetMCPProxyPublicationSyncedDefinition)
	rr.HandleFuncWithValidationAndAuthz("GET "+mcpPublicationBase+"/publication/thumbnail", portalperm.PublicationRead,
		c.GetMCPProxyPublicationThumbnail)
	rr.HandleFuncWithValidationAndAuthz("GET "+mcpPublicationBase+"/publication/landing-page", portalperm.PublicationRead,
		c.GetMCPProxyPublicationLandingPage)
	rr.HandleFuncWithValidationAndAuthz("POST "+mcpPublicationBase+"/publish", portalperm.PublicationMCPProxyPublish, c.PublishMCPProxy)
	rr.HandleFuncWithValidationAndAuthz("POST "+mcpPublicationBase+"/deprecate", portalperm.PublicationMCPProxyPublish, c.DeprecateMCPProxy)
	rr.HandleFuncWithValidationAndAuthz("POST "+mcpPublicationBase+"/unpublish", portalperm.PublicationMCPProxyPublish, c.UnpublishMCPProxy)
	rr.HandleFuncWithValidationAndAuthz("GET /mcp-proxies/{proxyId}/publications", portalperm.PublicationRead,
		c.ListMCPProxyPublications)
}

// RegisterAgentRoutes mounts the publishing of A2A agents to API portals, below /api/v1.
func RegisterAgentRoutes(rr Router, c AgentController) {
	rr.HandleFuncWithValidationAndAuthz("GET "+agentPublicationBase+"/draft", portalperm.PublicationDraftRead, c.GetAgentDraft)
	rr.HandleFuncWithValidationAndAuthz("PUT "+agentPublicationBase+"/draft", portalperm.PublicationDraftUpdate, c.SaveAgentDraft)
	rr.HandleFuncWithValidationAndAuthz("GET "+agentPublicationBase+"/draft/definition", portalperm.PublicationDraftRead,
		c.GetAgentDraftDefinition)
	rr.HandleFuncWithValidationAndAuthz("PUT "+agentPublicationBase+"/draft/definition", portalperm.PublicationDraftUpdate,
		c.ReplaceAgentDraftDefinition)
	rr.HandleFuncWithValidationAndAuthz("GET "+agentPublicationBase+"/draft/thumbnail", portalperm.PublicationDraftRead,
		c.GetAgentDraftThumbnail)
	rr.HandleFuncWithValidationAndAuthz("PUT "+agentPublicationBase+"/draft/thumbnail", portalperm.PublicationDraftUpdate,
		c.SaveAgentDraftThumbnail)
	rr.HandleFuncWithValidationAndAuthz("DELETE "+agentPublicationBase+"/draft/thumbnail", portalperm.PublicationDraftUpdate,
		c.DeleteAgentDraftThumbnail)
	rr.HandleFuncWithValidationAndAuthz("GET "+agentPublicationBase+"/draft/landing-page", portalperm.PublicationDraftRead,
		c.GetAgentDraftLandingPage)
	rr.HandleFuncWithValidationAndAuthz("PUT "+agentPublicationBase+"/draft/landing-page", portalperm.PublicationDraftUpdate,
		c.SaveAgentDraftLandingPage)
	rr.HandleFuncWithValidationAndAuthz("DELETE "+agentPublicationBase+"/draft/landing-page", portalperm.PublicationDraftUpdate,
		c.DeleteAgentDraftLandingPage)
	rr.HandleFuncWithValidationAndAuthz("GET "+agentPublicationBase+"/publication", portalperm.PublicationRead,
		c.GetAgentPublication)
	rr.HandleFuncWithValidationAndAuthz("GET "+agentPublicationBase+"/publication/definition", portalperm.PublicationRead,
		c.GetAgentPublicationDefinition)
	rr.HandleFuncWithValidationAndAuthz("GET "+agentPublicationBase+"/publication/thumbnail", portalperm.PublicationRead,
		c.GetAgentPublicationThumbnail)
	rr.HandleFuncWithValidationAndAuthz("GET "+agentPublicationBase+"/publication/landing-page", portalperm.PublicationRead,
		c.GetAgentPublicationLandingPage)
	rr.HandleFuncWithValidationAndAuthz("POST "+agentPublicationBase+"/publish", portalperm.PublicationAgentPublish, c.PublishAgent)
	rr.HandleFuncWithValidationAndAuthz("POST "+agentPublicationBase+"/deprecate", portalperm.PublicationAgentPublish, c.DeprecateAgent)
	rr.HandleFuncWithValidationAndAuthz("POST "+agentPublicationBase+"/unpublish", portalperm.PublicationAgentPublish, c.UnpublishAgent)
	rr.HandleFuncWithValidationAndAuthz("GET /agents/{agentName}/publications", portalperm.PublicationRead,
		c.ListAgentPublications)
}

// coreAgentRead is the core's permission to read agents.
const coreAgentRead = "agent:read"

// Router registers the module's routes.
type Router interface {
	HandleFuncWithValidationAndAuthz(pattern string, perm string, h http.HandlerFunc)
}

// NewModuleRouter mounts routes on the module runtime with rt.Handle.
func NewModuleRouter(rt modkit.Runtime) Router { return moduleRouter{rt} }

type moduleRouter struct{ rt modkit.Runtime }

func (m moduleRouter) HandleFuncWithValidationAndAuthz(pattern string, perm string, h http.HandlerFunc) {
	method, path, _ := strings.Cut(pattern, " ")
	if method != http.MethodGet {
		h = m.ensureOrg(h)
	}
	m.rt.Handle(method, path, portalperm.Short(perm), h, routeOptions[pattern]...)
}

// ensureOrg creates the caller's organization in the core, with its default
// environment, before a write route stores the organization's first rows, as
// the core's own write routes do.
func (m moduleRouter) ensureOrg(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := m.rt.Core().EnsureOrg(r.Context(), modkit.OrgID(r.Context())); err != nil {
			slog.ErrorContext(r.Context(), "failed to ensure the organization", "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to resolve the organization")
			return
		}
		h(w, r)
	}
}
