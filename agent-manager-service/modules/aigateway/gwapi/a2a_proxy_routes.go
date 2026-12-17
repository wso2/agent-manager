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

const a2aProxyItem = "/a2a-proxies/{proxyName}"

// registerA2AProxyRoutes gates writes like the deploy-settings save and the card-source routes: the resource's own
// permission, and the environment tier the proxy lands in.
func registerA2AProxyRoutes(rr Router, ctrl gwctl.A2AProxyController) {
	// The create names its project in the body, so only the default environment is recorded here.
	rr.HandleFuncWithValidationAndAllAuthz("POST /a2a-proxies", inDefaultEnvironment(ctrl.CreateA2AProxy),
		gwperm.A2AProxyCreate, gwperm.DeployNonProduction)
	rr.HandleFuncWithValidationAndAuthz("GET /a2a-proxies", gwperm.A2AProxyRead, inProject(ctrl.ListA2AProxies))
	rr.HandleFuncWithValidationAndAuthz("GET "+a2aProxyItem, gwperm.A2AProxyRead, inProject(ctrl.GetA2AProxy))
	rr.HandleFuncWithValidationAndAllAuthz("PUT "+a2aProxyItem, inProject(ctrl.UpdateA2AProxy),
		gwperm.A2AProxyUpdate, gwperm.DeployNonProduction)
	rr.HandleFuncWithValidationAndAllAuthz("DELETE "+a2aProxyItem, inProject(ctrl.DeleteA2AProxy),
		gwperm.A2AProxyDelete, gwperm.DeployNonProduction)
	rr.HandleFuncWithValidationAndAllAuthz("POST "+a2aProxyItem+"/refresh", inProject(ctrl.RefreshA2AProxy),
		gwperm.A2AProxyUpdate, gwperm.DeployNonProduction)
}
