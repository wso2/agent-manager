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
	"github.com/wso2/agent-manager/agent-manager-service/middleware/growthanalytics"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// registerLLMProviderTemplateRoutes registers the LLM provider template routes.
func registerLLMProviderTemplateRoutes(rr *middleware.RouteRegistrar, ctrl controllers.LLMProviderTemplateController) {
	rr.HandleFuncWithValidationAndAuthz("GET /llm-provider-templates", rbac.LLMProviderTemplateRead, ctrl.ListLLMProviderTemplates)
	rr.HandleFuncWithValidationAndAuthz("POST /llm-provider-templates", rbac.LLMProviderTemplateCreate,
		growthanalytics.Track("amp.connections.create-llm-provider.template", actionDims("created-provider-template"), ctrl.CreateLLMProviderTemplate))
	rr.HandleFuncWithValidationAndAuthz("GET /llm-provider-templates/{templateId}", rbac.LLMProviderTemplateRead, ctrl.GetLLMProviderTemplate)
	rr.HandleFuncWithValidationAndAuthz("PUT /llm-provider-templates/{templateId}", rbac.LLMProviderTemplateUpdate,
		growthanalytics.Track("amp.connections.create-llm-provider.template", actionDims("updated-provider-template"), ctrl.UpdateLLMProviderTemplate))
	rr.HandleFuncWithValidationAndAuthz("DELETE /llm-provider-templates/{templateId}", rbac.LLMProviderTemplateDelete,
		growthanalytics.Track("amp.connections.create-llm-provider.template", actionDims("deleted-provider-template"), ctrl.DeleteLLMProviderTemplate))
	// Releasing and then deleting is what deleting allows, so release takes the delete permission.
	rr.HandleFuncWithValidationAndAuthz("POST /llm-provider-templates/{templateId}/release", rbac.LLMProviderTemplateDelete, ctrl.ReleaseLLMProviderTemplate)
}
