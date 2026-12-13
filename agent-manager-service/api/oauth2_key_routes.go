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

package api

import (
	"github.com/wso2/agent-manager/agent-manager-service/controllers"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// registerOAuth2KeyRoutes registers an organization's OAuth2 key routes.
func registerOAuth2KeyRoutes(rr *middleware.RouteRegistrar, ctrl controllers.OAuth2KeyController) {
	const base = "/oauth2-keys"
	rr.HandleFuncWithValidationAndAuthz("GET "+base, rbac.OAuth2KeyRead, ctrl.ListOAuth2Keys)
	rr.HandleFuncWithValidationAndAuthz("POST "+base, rbac.OAuth2KeyCreate, ctrl.CreateOAuth2Key)
	rr.HandleFuncWithValidationAndAuthz("GET "+base+"/{keyName}", rbac.OAuth2KeyRead, ctrl.GetOAuth2Key)
	rr.HandleFuncWithValidationAndAuthz("PUT "+base+"/{keyName}", rbac.OAuth2KeyUpdate, ctrl.UpdateOAuth2Key)
	rr.HandleFuncWithValidationAndAuthz("DELETE "+base+"/{keyName}", rbac.OAuth2KeyDelete, ctrl.DeleteOAuth2Key)
	// Gated by read, as the identity provider would take the same consumer secret directly.
	rr.HandleFuncWithValidationAndAuthz("POST "+base+"/{keyName}/token", rbac.OAuth2KeyRead, ctrl.GenerateOAuth2KeyToken)
}
