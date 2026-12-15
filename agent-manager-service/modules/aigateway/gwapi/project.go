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

package gwapi

import (
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// inDefaultEnvironment records the default environment on a route that acts on it without naming it in the path, so
// its audit records keep naming the environment the identity directory belongs to.
func inDefaultEnvironment(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		modkit.AuditEnvironment(r.Context(), gwmodels.DefaultEnvironmentName)
		next(w, r)
	}
}

// inProject guards an agent route: the agent's project comes from the project query parameter, and a request without one is refused.
// Agent routes act on the default environment, so their audit records name it.
func inProject(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if gwutil.Project(r) == "" {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "project query parameter is required")
			return
		}
		modkit.AuditEnvironment(r.Context(), gwmodels.DefaultEnvironmentName)
		next(w, r)
	}
}
