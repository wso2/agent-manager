// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package api

import (
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/controllers"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/growthanalytics"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// registerShadowAgentRoutes registers Shadow Agent Discovery. It is an org
// admin feature: connections hold platform credentials, and the agents they
// find are the org's unmanaged agents.
func registerShadowAgentRoutes(rr *middleware.RouteRegistrar, controller controllers.ShadowAgentController) {
	base := "/orgs/{orgName}/shadow-agents"
	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/providers"), rbac.ShadowAgentRead, controller.ListProviders)
	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/summary"), rbac.ShadowAgentRead, controller.GetSummary)
	// A Bring your own inventory file template: the same permission as the
	// provider catalog that describes the format.
	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/inventory/template"), rbac.ShadowAgentRead, controller.GetInventoryTemplate)

	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/connections"), rbac.ShadowAgentRead, controller.ListConnections)
	rr.HandleFuncWithValidationAndAuthz(route("POST", base+"/connections"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.manage-shadow-source", actionDims("created-shadow-source"), controller.CreateConnection))
	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/connections/{connectionId}"), rbac.ShadowAgentRead, controller.GetConnection)
	rr.HandleFuncWithValidationAndAuthz(route("PUT", base+"/connections/{connectionId}"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.manage-shadow-source", actionDims("updated-shadow-source"), controller.UpdateConnection))
	rr.HandleFuncWithValidationAndAuthz(route("DELETE", base+"/connections/{connectionId}"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.manage-shadow-source", actionDims("deleted-shadow-source"), controller.DeleteConnection))
	// Tests a connection form before it is saved; nothing is stored.
	rr.HandleFuncWithValidationAndAuthz(route("POST", base+"/connections/test"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.manage-shadow-source", actionDims("tested-unsaved-shadow-source"), controller.TestConnectionDraft))
	rr.HandleFuncWithValidationAndAuthz(route("POST", base+"/connections/{connectionId}/test"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.manage-shadow-source", actionDims("tested-shadow-source"), controller.TestConnection))
	rr.HandleFuncWithValidationAndAuthz(route("POST", base+"/connections/{connectionId}/runner-scans"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.run-shadow-scan", actionDims("generated-shadow-scan-command"), controller.CreateRunnerScan))
	// A Bring your own inventory file, uploaded by a signed-in user: the same
	// permission as uploading a source code scan's results file.
	rr.HandleFuncWithValidationAndAuthz(route("POST", base+"/connections/{connectionId}/inventory"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.run-shadow-scan", actionDims("uploaded-shadow-inventory"), controller.UploadInventory))

	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/scans"), rbac.ShadowAgentRead, controller.ListScans)
	rr.HandleFuncWithValidationAndAuthz(route("POST", base+"/scans"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.run-shadow-scan", actionDims("started-shadow-scan"), controller.CreateScan))
	rr.HandleFuncWithValidationAndAuthz(route("DELETE", base+"/scans"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.run-shadow-scan", actionDims("cleared-shadow-scans"), controller.ClearScans))
	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/scans/{scanId}"), rbac.ShadowAgentRead, controller.GetScan)
	rr.HandleFuncWithValidationAndAuthz(route("DELETE", base+"/scans/{scanId}"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.run-shadow-scan", actionDims("deleted-shadow-scan"), controller.DeleteScan))
	// A source code scan's results file, uploaded by a signed-in user: the
	// same permission as creating the scan command.
	rr.HandleFuncWithValidationAndAuthz(route("POST", base+"/scans/{scanId}/results"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.run-shadow-scan", actionDims("uploaded-shadow-scan-results"), controller.UploadScanResults))
	rr.HandleFuncWithValidationAndAuthz(route("POST", base+"/scans/{scanId}/cancel"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.run-shadow-scan", actionDims("cancelled-shadow-scan"), controller.CancelScan))

	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/findings"), rbac.ShadowAgentRead, controller.ListFindings)
	rr.HandleFuncWithValidationAndAuthz(route("DELETE", base+"/findings"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.manage-shadow-agent", actionDims("deleted-all-shadow-agents"), controller.DeleteFindings))
	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/findings/{findingId}"), rbac.ShadowAgentRead, controller.GetFinding)
	rr.HandleFuncWithValidationAndAuthz(route("POST", base+"/findings/{findingId}/onboarding"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.manage-shadow-agent", actionDims("onboarded-shadow-agent"), controller.OnboardFinding))
	rr.HandleFuncWithValidationAndAuthz(route("DELETE", base+"/findings/{findingId}"), rbac.ShadowAgentManage, growthanalytics.Track("amp.discovery.manage-shadow-agent", actionDims("deleted-shadow-agent"), controller.DeleteFinding))

	// POST /shadow-agent-publisher/scans/{scanId}/results - a source code scan
	// command publishes what it found, with its scan token. The token names
	// its organization (ouId) but no handle, so the route is not org-scoped
	// and the org comes from the token. The permission check admits any
	// token holding the publish scope; ShadowPublisherAuthMiddleware then
	// admits only a scan token (the scan client AMP_SHADOW_RUNNER_CLIENT_ID,
	// that scope alone), so an Admin's user token, and a token of this
	// service's own client, is refused although it holds the permission.
	publish := jwtassertion.ShadowPublisherAuthMiddleware()(http.HandlerFunc(controller.PublishScanResults))
	rr.HandleFuncWithValidationAndAuthz(route("POST", "/shadow-agent-publisher/scans/{scanId}/results"),
		rbac.ShadowAgentPublish, publish.ServeHTTP)
	// POST /shadow-agent-publisher/scans/{scanId}/result-parts - the same
	// publish, for one part of results split into parts, with the same token
	// rules. It requires the part fields: a server without this route
	// answers 404 instead of finishing the scan from its first part.
	publishPart := jwtassertion.ShadowPublisherAuthMiddleware()(http.HandlerFunc(controller.PublishScanResultParts))
	rr.HandleFuncWithValidationAndAuthz(route("POST", "/shadow-agent-publisher/scans/{scanId}/result-parts"),
		rbac.ShadowAgentPublish, publishPart.ServeHTTP)
}
