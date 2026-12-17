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
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwctl"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
)

const agentCardBase = "/agents/{agentName}/agent-card"

// registerA2AAgentCardRoutes gates writes like the deploy-settings save; on a proxied agent the service also needs the proxy permission.
func registerA2AAgentCardRoutes(rr Router, ctrl gwctl.A2AAgentCardController) {
	rr.HandleFuncWithValidationAndAuthz("GET "+agentCardBase, gwperm.AgentRead, inProject(ctrl.GetAgentCard))
	rr.HandleFuncWithValidationAndAllAuthz("POST "+agentCardBase+"/refresh", inProject(ctrl.RefreshAgentCard),
		gwperm.AgentUpdate, gwperm.DeployNonProduction)
	rr.HandleFuncWithValidationAndAllAuthz("PUT "+agentCardBase+"/source", inProject(ctrl.SetAgentCardSource),
		gwperm.AgentUpdate, gwperm.DeployNonProduction)
	rr.HandleFuncWithValidationAndAllAuthz("DELETE "+agentCardBase+"/source", inProject(ctrl.DeleteAgentCardSource),
		gwperm.AgentUpdate, gwperm.DeployNonProduction)
}
