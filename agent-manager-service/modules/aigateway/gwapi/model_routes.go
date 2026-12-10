// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

// RegisterModelRoutes registers the Model and model endpoint routes. They serve documents; the organization comes
// from the token. Placement is spec.gateways on create and update, so there are no deployment routes.
func RegisterModelRoutes(rr Router, ctrl gwctl.ModelController) {
	rr.HandleFuncWithValidationAndAuthz("GET /models", gwperm.ModelRead, ctrl.ListModels)
	rr.HandleFuncWithValidationAndAuthz("POST /models", gwperm.ModelCreate, ctrl.CreateModel)
	rr.HandleFuncWithValidationAndAuthz("GET /models/{modelId}", gwperm.ModelRead, ctrl.GetModel)
	rr.HandleFuncWithValidationAndAuthz("PUT /models/{modelId}", gwperm.ModelUpdate, ctrl.UpdateModel)
	rr.HandleFuncWithValidationAndAuthz("DELETE /models/{modelId}", gwperm.ModelDelete, ctrl.DeleteModel)

	rr.HandleFuncWithValidationAndAuthz("GET /models/{modelId}/consumers", gwperm.ModelRead, ctrl.ListModelConsumers)

	// Model endpoints live in the Models section and share its permissions.
	rr.HandleFuncWithValidationAndAuthz("GET /model-endpoints", gwperm.ModelRead, ctrl.ListModelEndpoints)
	rr.HandleFuncWithValidationAndAuthz("POST /model-endpoints", gwperm.ModelCreate, ctrl.CreateModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("GET /model-endpoints/{endpointId}", gwperm.ModelRead, ctrl.GetModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("PUT /model-endpoints/{endpointId}", gwperm.ModelUpdate, ctrl.UpdateModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("DELETE /model-endpoints/{endpointId}", gwperm.ModelDelete, ctrl.DeleteModelEndpoint)

	// Clients authenticate at the endpoint they call, so API keys belong to endpoints, not Models.
	rr.HandleFuncWithValidationAndAuthz("GET /model-endpoints/{endpointId}/api-keys", gwperm.ModelAPIKeyManage, ctrl.ListModelEndpointAPIKeys)
	rr.HandleFuncWithValidationAndAuthz("POST /model-endpoints/{endpointId}/api-keys", gwperm.ModelAPIKeyManage, ctrl.CreateModelEndpointAPIKey)
	rr.HandleFuncWithValidationAndAuthz("PUT /model-endpoints/{endpointId}/api-keys/{keyName}", gwperm.ModelAPIKeyManage, ctrl.RotateModelEndpointAPIKey)
	rr.HandleFuncWithValidationAndAuthz("DELETE /model-endpoints/{endpointId}/api-keys/{keyName}", gwperm.ModelAPIKeyManage, ctrl.RevokeModelEndpointAPIKey)
}
