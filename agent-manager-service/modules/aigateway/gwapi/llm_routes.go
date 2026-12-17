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

// RegisterLLMRoutes registers all LLM-related routes
func RegisterLLMRoutes(rr Router, ctrl gwctl.LLMController) {
	registerLLMProviderGatewayRoutes(rr, ctrl)
	registerLLMProxyRoutes(rr, ctrl)
}

// registerLLMProviderGatewayRoutes mounts the gateway's parts of the core's LLM provider templates and providers.
func registerLLMProviderGatewayRoutes(rr Router, ctrl gwctl.LLMController) {
	rr.HandleFuncWithValidationAndAuthz("GET /llm-provider-templates/{templateId}/gateway-config", gwperm.LLMProviderGatewayRead,
		ctrl.GetLLMProviderTemplateGatewayConfig)
	rr.HandleFuncWithValidationAndAuthz("PUT /llm-provider-templates/{templateId}/gateway-config", gwperm.LLMProviderGatewayUpdate,
		ctrl.UpdateLLMProviderTemplateGatewayConfig)

	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers/{providerId}/gateway-config", gwperm.LLMProviderGatewayRead,
		ctrl.GetLLMProviderGatewayConfig)
	rr.HandleFuncWithValidationAndAuthz("PUT /llm-providers/{providerId}/gateway-config", gwperm.LLMProviderGatewayUpdate,
		rr.Track("amp.connections.create-llm-provider", actionDims("updated-llm-provider"), ctrl.UpdateLLMProviderGatewayConfig))
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers/policies", gwperm.LLMProviderGatewayRead, ctrl.ListAvailableLLMPolicies)
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers/models-only/handles", gwperm.LLMProviderGatewayRead,
		ctrl.ListModelsOnlyLLMProviders)
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers/{providerId}/consumers", gwperm.LLMProviderGatewayRead, ctrl.ListLLMProviderConsumers)
}

// registerLLMProxyRoutes mounts the proxy documents; a create takes its project from the metadata project-id annotation, the rest from ?project=.
func registerLLMProxyRoutes(rr Router, ctrl gwctl.LLMController) {
	rr.HandleFuncWithValidationAndAuthz("POST /llm-proxies", gwperm.LLMProxyCreate, ctrl.CreateLLMProxy)
	rr.HandleFuncWithValidationAndAuthz("GET /llm-proxies", gwperm.LLMProxyRead, inProject(ctrl.ListLLMProxies))
	rr.HandleFuncWithValidationAndAuthz("GET /llm-proxies/{proxyId}", gwperm.LLMProxyRead, inProject(ctrl.GetLLMProxy))
	rr.HandleFuncWithValidationAndAuthz("PUT /llm-proxies/{proxyId}", gwperm.LLMProxyUpdate, inProject(ctrl.UpdateLLMProxy))
	rr.HandleFuncWithValidationAndAuthz("DELETE /llm-proxies/{proxyId}", gwperm.LLMProxyDelete, inProject(ctrl.DeleteLLMProxy))
}
