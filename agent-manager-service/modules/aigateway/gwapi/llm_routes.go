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
	// LLM Provider Templates
	rr.HandleFuncWithValidationAndAuthz("POST /llm-provider-templates", gwperm.LLMProviderTemplateCreate,
		rr.Track("amp.connections.create-llm-provider.template", actionDims("created-provider-template"), ctrl.CreateLLMProviderTemplate))
	rr.HandleFuncWithValidationAndAuthz("GET /llm-provider-templates", gwperm.LLMProviderTemplateRead, ctrl.ListLLMProviderTemplates)
	rr.HandleFuncWithValidationAndAuthz("GET /llm-provider-templates/{templateId}", gwperm.LLMProviderTemplateRead, ctrl.GetLLMProviderTemplate)
	rr.HandleFuncWithValidationAndAuthz("PUT /llm-provider-templates/{templateId}", gwperm.LLMProviderTemplateUpdate,
		rr.Track("amp.connections.create-llm-provider.template", actionDims("updated-provider-template"), ctrl.UpdateLLMProviderTemplate))
	rr.HandleFuncWithValidationAndAuthz("DELETE /llm-provider-templates/{templateId}", gwperm.LLMProviderTemplateDelete,
		rr.Track("amp.connections.create-llm-provider.template", actionDims("deleted-provider-template"), ctrl.DeleteLLMProviderTemplate))

	registerLLMProviderRoutes(rr, ctrl)
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers/policies", gwperm.LLMProviderRead, ctrl.ListAvailableLLMPolicies)
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers/{providerId}/consumers", gwperm.LLMProviderRead, ctrl.ListLLMProviderConsumers)

	registerLLMProxyRoutes(rr, ctrl)
}

// registerLLMProviderRoutes mounts the provider documents. Catalog membership is spec.inCatalog on the PUT.
func registerLLMProviderRoutes(rr Router, ctrl gwctl.LLMController) {
	rr.HandleFuncWithValidationAndAuthz("POST /llm-providers", gwperm.LLMProviderCreate,
		rr.Track("amp.connections.create-llm-provider", actionDims("created-llm-provider"), ctrl.CreateLLMProvider))
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers", gwperm.LLMProviderRead, ctrl.ListLLMProviders)
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers/{providerId}", gwperm.LLMProviderRead, ctrl.GetLLMProvider)
	rr.HandleFuncWithValidationAndAuthz("PUT /llm-providers/{providerId}", gwperm.LLMProviderUpdate,
		rr.Track("amp.connections.create-llm-provider", actionDims("updated-llm-provider"), ctrl.UpdateLLMProvider))
	rr.HandleFuncWithValidationAndAuthz("DELETE /llm-providers/{providerId}", gwperm.LLMProviderDelete,
		rr.Track("amp.connections.create-llm-provider", actionDims("deleted-llm-provider"), ctrl.DeleteLLMProvider))
}

// registerLLMProxyRoutes mounts the proxy documents; a create takes its project from the metadata project-id annotation, the rest from ?project=.
func registerLLMProxyRoutes(rr Router, ctrl gwctl.LLMController) {
	rr.HandleFuncWithValidationAndAuthz("POST /llm-proxies", gwperm.LLMProxyCreate, ctrl.CreateLLMProxy)
	rr.HandleFuncWithValidationAndAuthz("GET /llm-proxies", gwperm.LLMProxyRead, inProject(ctrl.ListLLMProxies))
	rr.HandleFuncWithValidationAndAuthz("GET /llm-proxies/{proxyId}", gwperm.LLMProxyRead, inProject(ctrl.GetLLMProxy))
	rr.HandleFuncWithValidationAndAuthz("PUT /llm-proxies/{proxyId}", gwperm.LLMProxyUpdate, inProject(ctrl.UpdateLLMProxy))
	rr.HandleFuncWithValidationAndAuthz("DELETE /llm-proxies/{proxyId}", gwperm.LLMProxyDelete, inProject(ctrl.DeleteLLMProxy))
}
