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

// RegisterLLMProviderAPIKeyRoutes registers API key routes for LLM providers
func RegisterLLMProviderAPIKeyRoutes(rr Router, ctrl gwctl.LLMProviderAPIKeyController) {
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers/{providerId}/api-keys", gwperm.LLMProviderGatewayAPIKeyManage, ctrl.ListAPIKeys)
	rr.HandleFuncWithValidationAndAuthz("POST /llm-providers/{providerId}/api-keys", gwperm.LLMProviderGatewayAPIKeyManage,
		rr.Track("amp.connections.llm-provider-api-key", actionDims("issued-provider-api-key"), ctrl.CreateAPIKey))
	rr.HandleFuncWithValidationAndAuthz("DELETE /llm-providers/{providerId}/api-keys/{keyName}", gwperm.LLMProviderGatewayAPIKeyManage,
		rr.Track("amp.connections.llm-provider-api-key", actionDims("revoked-provider-api-key"), ctrl.RevokeAPIKey))
	rr.HandleFuncWithValidationAndAuthz("PUT /llm-providers/{providerId}/api-keys/{keyName}", gwperm.LLMProviderGatewayAPIKeyManage,
		rr.Track("amp.connections.llm-provider-api-key", actionDims("rotated-provider-api-key"), ctrl.RotateAPIKey))
}
