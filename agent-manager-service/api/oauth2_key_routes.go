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

// registerOAuth2KeyRoutes registers an organization's OAuth2 key routes. Every route but the list calls
// the key's identity server, so those are rate-limited per user (see limitIdentityServerCalls).
func registerOAuth2KeyRoutes(rr *middleware.RouteRegistrar, ctrl controllers.OAuth2KeyController) {
	const base = "/orgs/{orgName}/oauth2-keys"
	// Rate-limited, and named after the controller methods they wrap so growth analytics can trace them.
	limited := struct {
		CreateOAuth2Key, UpdateOAuth2Key, DeleteOAuth2Key, GenerateOAuth2KeyToken http.HandlerFunc
	}{
		limitIdentityServerCalls(ctrl.CreateOAuth2Key), limitIdentityServerCalls(ctrl.UpdateOAuth2Key),
		limitIdentityServerCalls(ctrl.DeleteOAuth2Key), limitIdentityServerCalls(ctrl.GenerateOAuth2KeyToken),
	}
	rr.HandleFuncWithValidationAndAuthz("GET "+base, rbac.OAuth2KeyRead, ctrl.ListOAuth2Keys)
	rr.HandleFuncWithValidationAndAuthz("POST "+base, rbac.OAuth2KeyCreate,
		growthanalytics.Track("amp.security-access.oauth2-key", actionDims("created-oauth2-key"), limited.CreateOAuth2Key))
	rr.HandleFuncWithValidationAndAuthz("GET "+base+"/{keyName}", rbac.OAuth2KeyRead, limitIdentityServerCalls(ctrl.GetOAuth2Key))
	rr.HandleFuncWithValidationAndAuthz("PUT "+base+"/{keyName}", rbac.OAuth2KeyUpdate,
		growthanalytics.Track("amp.security-access.oauth2-key", actionDims("updated-oauth2-key"), limited.UpdateOAuth2Key))
	rr.HandleFuncWithValidationAndAuthz("DELETE "+base+"/{keyName}", rbac.OAuth2KeyDelete,
		growthanalytics.Track("amp.security-access.oauth2-key", actionDims("deleted-oauth2-key"), limited.DeleteOAuth2Key))
	rr.HandleFuncWithValidationAndAuthz("POST "+base+"/{keyName}/token", rbac.OAuth2KeyTokenManage,
		growthanalytics.Track("amp.security-access.oauth2-key.token", actionDims("generated-oauth2-key-token"),
			limited.GenerateOAuth2KeyToken))
}
