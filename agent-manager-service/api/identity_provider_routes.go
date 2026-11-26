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

// registerIdentityProviderRoutes registers an organization's identity provider routes. The static discover
// route takes precedence over {identityProviderName}, which is why that handle is reserved.
func registerIdentityProviderRoutes(rr *middleware.RouteRegistrar, ctrl controllers.IdentityProviderController) {
	const base = "/identity-providers"
	rr.HandleFuncWithValidationAndAuthz("GET "+base, rbac.IdentityProviderRead, ctrl.ListIdentityProviders)
	rr.HandleFuncWithValidationAndAuthz("POST "+base, rbac.IdentityProviderCreate, ctrl.CreateIdentityProvider)
	// Discovery fills the form for either a new or an existing identity provider, so either grant may use it.
	rr.HandleFuncWithValidationAndAnyAuthz("POST "+base+"/discover", ctrl.DiscoverIdentityProviderEndpoints,
		rbac.IdentityProviderCreate, rbac.IdentityProviderUpdate)
	rr.HandleFuncWithValidationAndAuthz("GET "+base+"/{identityProviderName}", rbac.IdentityProviderRead, ctrl.GetIdentityProvider)
	rr.HandleFuncWithValidationAndAuthz("PUT "+base+"/{identityProviderName}", rbac.IdentityProviderUpdate, ctrl.UpdateIdentityProvider)
	rr.HandleFuncWithValidationAndAuthz("DELETE "+base+"/{identityProviderName}", rbac.IdentityProviderDelete, ctrl.DeleteIdentityProvider)
}
