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

package api

import (
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/controllers"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/growthanalytics"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// registerKeyManagerRoutes registers an organization's key manager routes. The static discover
// route takes precedence over {keyManagerName}, which is why that handle is reserved.
func registerKeyManagerRoutes(rr *middleware.RouteRegistrar, ctrl controllers.KeyManagerController) {
	const base = "/orgs/{orgName}/key-managers"
	rr.HandleFuncWithValidationAndAuthz("GET "+base, rbac.KeyManagerRead, ctrl.ListKeyManagers)
	rr.HandleFuncWithValidationAndAuthz("POST "+base, rbac.KeyManagerCreate,
		growthanalytics.Track("amp.security-access.key-manager", actionDims("registered-key-manager"), ctrl.CreateKeyManager))
	// Discovery fills the form for either a new or an existing key manager, so either grant may use it.
	// Rate-limited, and named after the controller method it wraps so growth analytics can trace it.
	limited := struct{ DiscoverKeyManagerEndpoints http.HandlerFunc }{limitIdentityServerCalls(ctrl.DiscoverKeyManagerEndpoints)}
	rr.HandleFuncWithValidationAndAnyAuthz("POST "+base+"/discover",
		growthanalytics.Track("amp.security-access.key-manager", actionDims("discovered-key-manager-endpoints"),
			limited.DiscoverKeyManagerEndpoints),
		rbac.KeyManagerCreate, rbac.KeyManagerUpdate)
	rr.HandleFuncWithValidationAndAuthz("GET "+base+"/{keyManagerName}", rbac.KeyManagerRead, ctrl.GetKeyManager)
	rr.HandleFuncWithValidationAndAuthz("PUT "+base+"/{keyManagerName}", rbac.KeyManagerUpdate,
		growthanalytics.Track("amp.security-access.key-manager", actionDims("updated-key-manager"), ctrl.UpdateKeyManager))
	rr.HandleFuncWithValidationAndAuthz("DELETE "+base+"/{keyManagerName}", rbac.KeyManagerDelete,
		growthanalytics.Track("amp.security-access.key-manager", actionDims("deleted-key-manager"), ctrl.DeleteKeyManager))
}
