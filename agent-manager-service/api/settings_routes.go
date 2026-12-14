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

// registerSettingsRoutes registers the platform's settings route: static configuration the console
// builds its forms from, such as the identity provider types. It holds nothing about the
// organization's resources, so every member may read it (org:read); a section that needs more
// belongs on its own route, with its own permission.
func registerSettingsRoutes(rr *middleware.RouteRegistrar, ctrl controllers.SettingsController) {
	rr.HandleFuncWithValidationAndAuthz("GET /settings", rbac.OrgRead, ctrl.GetSettings)
}
