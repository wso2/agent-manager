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

package shadowaidiscovery

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/controllers"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/services"
	sa "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents/connectors/anthropic"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents/connectors/azure"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents/connectors/bedrock"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents/connectors/google"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents/connectors/openai"
)

// routeBase is where the module's routes live, below /api/v1.
const routeBase = "/shadow-ai-discovery"

// settingAllowPrivateEndpoints is the module setting that lets AI platform connections reach private, loopback or
// link-local addresses, and use plain http:// (main's SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS). Off by default, so an
// org admin cannot point a connection at this service's own network.
const settingAllowPrivateEndpoints = "allow_private_endpoints"

// allowPrivateEndpoints reads the allow_private_endpoints setting: false when it is not set.
func allowPrivateEndpoints(value string) (bool, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s: %q is not true or false", settingAllowPrivateEndpoints, v)
	}
	return b, nil
}

// newConnectors returns the connector of each AI platform a cloud scan lists (a source host has none: the scan
// command scans it on the customer's machine; nor does Bring your own inventory, whose agents come from uploaded
// files). They share one HTTP client that follows a redirect only to the same origin, so a stored credential never
// leaves the endpoint the org configured, and that reaches only public addresses unless allowPrivate is set.
func newConnectors(allowPrivate bool, log *slog.Logger) services.ShadowConnectors {
	httpClient := sa.NewPublicHTTPClient()
	if allowPrivate {
		httpClient = sa.NewHTTPClient(nil)
	}
	all := []sa.Connector{
		openai.New(httpClient, log),
		anthropic.New(httpClient, log),
		bedrock.New(httpClient, log),
		google.New(httpClient, log),
		azure.NewFoundry(httpClient, log),
	}
	out := make(services.ShadowConnectors, len(all))
	for _, c := range all {
		out[c.Provider()] = c
	}
	return out
}

// registerRoutes mounts the module's routes under /api/v1/shadow-ai-discovery. It is an org admin feature: a
// connection holds an AI platform's credential, and the agents it finds are the org's unmanaged agents.
//
// Each changing route records its own audit action (main's shadow agent actions). A route that adds, changes or
// deletes a connection changes its stored credential, and an inventory upload changes the organization's agents, so
// these refuse to run unless the audit trail can record them first, as on main. The changing routes report main's
// feature usage.
func registerRoutes(rt modkit.Runtime, c controllers.ShadowAgentController) {
	failClosed := modkit.AuditFailClosed()
	audit := modkit.Audit
	rr := tracker{rt: rt}

	rt.Handle(http.MethodGet, routeBase+"/providers", PermFindingRead, c.ListProviders)
	rt.Handle(http.MethodGet, routeBase+"/summary", PermFindingRead, c.GetSummary)

	rt.Handle(http.MethodGet, routeBase+"/connections", PermFindingRead, c.ListConnections)
	rt.Handle(http.MethodPost, routeBase+"/connections", PermFindingCreate,
		rr.Track("amp.discovery.manage-shadow-source", actionDims("created-shadow-source"), c.CreateConnection),
		audit(ActionConnectionCreate), failClosed)
	rt.Handle(http.MethodGet, routeBase+"/connections/{connectionId}", PermFindingRead, c.GetConnection)
	rt.Handle(http.MethodPut, routeBase+"/connections/{connectionId}", PermFindingUpdate,
		rr.Track("amp.discovery.manage-shadow-source", actionDims("updated-shadow-source"), c.UpdateConnection),
		audit(ActionConnectionUpdate), failClosed)
	rt.Handle(http.MethodDelete, routeBase+"/connections/{connectionId}", PermFindingDelete,
		rr.Track("amp.discovery.manage-shadow-source", actionDims("deleted-shadow-source"), c.DeleteConnection),
		audit(ActionConnectionDelete), failClosed)
	// A test sends the stored credential to the connection's endpoints, so it needs the permission to change the
	// connection, as on main.
	rt.Handle(http.MethodPost, routeBase+"/connections/{connectionId}/test", PermFindingUpdate,
		rr.Track("amp.discovery.manage-shadow-source", actionDims("tested-shadow-source"), c.TestConnection),
		audit(ActionConnectionTest))

	rt.Handle(http.MethodPost, routeBase+"/connections/{connectionId}/runner-scans", PermFindingCreate,
		rr.Track("amp.discovery.run-shadow-scan", actionDims("generated-shadow-scan-command"), c.CreateRunnerScan),
		audit(ActionScanCreate))
	rt.Handle(http.MethodGet, routeBase+"/inventory/template", PermFindingRead, c.GetInventoryTemplate)
	rt.Handle(http.MethodPost, routeBase+"/connections/{connectionId}/inventory", PermFindingUpdate,
		rr.Track("amp.discovery.run-shadow-scan", actionDims("uploaded-shadow-inventory"), c.UploadInventory),
		audit(ActionInventoryUpload), failClosed)

	rt.Handle(http.MethodGet, routeBase+"/scans", PermFindingRead, c.ListScans)
	rt.Handle(http.MethodPost, routeBase+"/scans", PermFindingCreate,
		rr.Track("amp.discovery.run-shadow-scan", actionDims("started-shadow-scan"), c.CreateScan),
		audit(ActionScanCreate))
	rt.Handle(http.MethodDelete, routeBase+"/scans", PermFindingDelete,
		rr.Track("amp.discovery.run-shadow-scan", actionDims("cleared-shadow-scans"), c.ClearScans),
		audit(ActionScanClear))
	rt.Handle(http.MethodGet, routeBase+"/scans/{scanId}", PermFindingRead, c.GetScan)
	rt.Handle(http.MethodDelete, routeBase+"/scans/{scanId}", PermFindingDelete,
		rr.Track("amp.discovery.run-shadow-scan", actionDims("deleted-shadow-scan"), c.DeleteScan),
		audit(ActionScanDelete))
	rt.Handle(http.MethodPost, routeBase+"/scans/{scanId}/results", PermFindingUpdate,
		rr.Track("amp.discovery.run-shadow-scan", actionDims("uploaded-shadow-scan-results"), c.UploadScanResults),
		audit(ActionScanResultsUpload), failClosed)
	rt.Handle(http.MethodPost, routeBase+"/scans/{scanId}/cancel", PermFindingUpdate,
		rr.Track("amp.discovery.run-shadow-scan", actionDims("cancelled-shadow-scan"), c.CancelScan),
		audit(ActionScanCancel))

	rt.Handle(http.MethodGet, routeBase+"/findings", PermFindingRead, c.ListFindings)
	rt.Handle(http.MethodDelete, routeBase+"/findings", PermFindingDelete,
		rr.Track("amp.discovery.manage-shadow-agent", actionDims("deleted-all-shadow-agents"), c.DeleteFindings),
		audit(ActionFindingClear))
	rt.Handle(http.MethodGet, routeBase+"/findings/{findingId}", PermFindingRead, c.GetFinding)
	rt.Handle(http.MethodDelete, routeBase+"/findings/{findingId}", PermFindingDelete,
		rr.Track("amp.discovery.manage-shadow-agent", actionDims("deleted-shadow-agent"), c.DeleteFinding),
		audit(ActionFindingDelete))
	rt.Handle(http.MethodPost, routeBase+"/findings/{findingId}/onboarding", PermFindingUpdate,
		rr.Track("amp.discovery.manage-shadow-agent", actionDims("onboarded-shadow-agent"), c.OnboardFinding),
		audit(ActionFindingOnboard))
}

// tracker reports a route's requests as feature usage, named by a feature of the usage taxonomy
// (middleware/growthanalytics/taxonomy.yaml), whose test reads these calls.
type tracker struct{ rt modkit.Runtime }

// Track reports each request h serves as usage of feature, with dimensions, once the response is written.
func (t tracker) Track(feature string, dimensions map[string]any, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t.rt.Track(r.Context(), feature, dimensions)
		h(w, r)
	}
}

// actionDims are the dimensions of a feature usage: the action taken.
func actionDims(action string) map[string]any {
	return map[string]any{"action": action}
}
