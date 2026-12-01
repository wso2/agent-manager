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

// RegisterLLMProxyAPIKeyRoutes registers API key routes for LLM proxies
func RegisterLLMProxyAPIKeyRoutes(rr Router, ctrl gwctl.LLMProxyAPIKeyController) {
	rr.HandleFuncWithValidationAndAuthz("GET /llm-proxies/{proxyId}/api-keys", gwperm.LLMProxyAPIKeyManage, inProject(ctrl.ListAPIKeys))
	rr.HandleFuncWithValidationAndAuthz("POST /llm-proxies/{proxyId}/api-keys", gwperm.LLMProxyAPIKeyManage, inProject(ctrl.CreateAPIKey))
	rr.HandleFuncWithValidationAndAuthz("DELETE /llm-proxies/{proxyId}/api-keys/{keyName}", gwperm.LLMProxyAPIKeyManage, inProject(ctrl.RevokeAPIKey))
	rr.HandleFuncWithValidationAndAuthz("PUT /llm-proxies/{proxyId}/api-keys/{keyName}", gwperm.LLMProxyAPIKeyManage, inProject(ctrl.RotateAPIKey))
}
