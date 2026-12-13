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

// registerLLMProviderRoutes registers the LLM provider routes.
func registerLLMProviderRoutes(rr *middleware.RouteRegistrar, ctrl controllers.LLMProviderController) {
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers", rbac.LLMProviderRead, ctrl.ListLLMProviders)
	rr.HandleFuncWithValidationAndAuthz("POST /llm-providers", rbac.LLMProviderCreate,
		growthanalytics.Track("amp.connections.create-llm-provider", actionDims("created-llm-provider"), ctrl.CreateLLMProvider))
	rr.HandleFuncWithValidationAndAuthz("GET /llm-providers/{providerId}", rbac.LLMProviderRead, ctrl.GetLLMProvider)
	rr.HandleFuncWithValidationAndAuthz("PUT /llm-providers/{providerId}", rbac.LLMProviderUpdate,
		growthanalytics.Track("amp.connections.create-llm-provider", actionDims("updated-llm-provider"), ctrl.UpdateLLMProvider))
	rr.HandleFuncWithValidationAndAuthz("DELETE /llm-providers/{providerId}", rbac.LLMProviderDelete,
		growthanalytics.Track("amp.connections.create-llm-provider", actionDims("deleted-llm-provider"), ctrl.DeleteLLMProvider))
	// Releasing and then deleting is what deleting allows, so release takes the delete permission.
	rr.HandleFuncWithValidationAndAuthz("POST /llm-providers/{providerId}/release", rbac.LLMProviderDelete, ctrl.ReleaseLLMProvider)
}
