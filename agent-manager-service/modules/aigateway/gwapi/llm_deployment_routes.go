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

// RegisterLLMDeploymentRoutes registers all LLM deployment-related routes
func RegisterLLMDeploymentRoutes(rr Router, ctrl gwctl.LLMDeploymentController) {
	rr.HandleFuncWithValidationAndAuthz("POST /llm-providers/{providerId}/deployments/restore", gwperm.LLMProviderDeploy,
		rr.Track("amp.connections.deploy-llm-provider", actionDims("restored-llm-provider-deployment"), ctrl.RestoreLLMProviderDeployment))
	rr.HandleFuncWithValidationAndAuthz("POST /llm-providers/{providerId}/deploy", gwperm.LLMProviderDeploy,
		rr.Track("amp.connections.deploy-llm-provider", actionDims("deployed-llm-provider"), ctrl.DeployLLMProvider))
	rr.HandleFuncWithValidationAndAuthz("POST /llm-providers/{providerId}/undeploy", gwperm.LLMProviderDeploy,
		rr.Track("amp.connections.deploy-llm-provider", actionDims("undeployed-llm-provider"), ctrl.UndeployLLMProvider))
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers/{providerId}/deployments", gwperm.LLMProviderRead, ctrl.GetLLMProviderDeployments)
}
