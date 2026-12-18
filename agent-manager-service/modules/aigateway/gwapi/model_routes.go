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

// RegisterModelRoutes mounts the gateway's parts of the core's Models and model endpoints: their gateway settings and
// placement, the keys clients call an endpoint with, and the agents bound to a Model.
func RegisterModelRoutes(rr Router, ctrl gwctl.ModelController) {
	rr.HandleFuncWithValidationAndAuthz("GET /models/{modelId}/gateway-config", gwperm.ModelGatewayRead, ctrl.GetModelGatewayConfig)
	rr.HandleFuncWithValidationAndAuthz("PUT /models/{modelId}/gateway-config", gwperm.ModelGatewayUpdate, ctrl.UpdateModelGatewayConfig)
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// rr.HandleFuncWithValidationAndAuthz("GET /models/{modelId}/consumers", gwperm.ModelGatewayRead, ctrl.ListModelConsumers)

	rr.HandleFuncWithValidationAndAuthz("GET /model-endpoints/{endpointId}/gateway-config", gwperm.ModelGatewayRead,
		ctrl.GetModelEndpointGatewayConfig)
	rr.HandleFuncWithValidationAndAuthz("PUT /model-endpoints/{endpointId}/gateway-config", gwperm.ModelGatewayUpdate,
		ctrl.UpdateModelEndpointGatewayConfig)

	rr.HandleFuncWithValidationAndAuthz("GET /model-endpoints/{endpointId}/api-keys", gwperm.ModelGatewayAPIKeyManage,
		ctrl.ListModelEndpointAPIKeys)
	rr.HandleFuncWithValidationAndAuthz("POST /model-endpoints/{endpointId}/api-keys", gwperm.ModelGatewayAPIKeyManage,
		ctrl.CreateModelEndpointAPIKey)
	rr.HandleFuncWithValidationAndAuthz("PUT /model-endpoints/{endpointId}/api-keys/{keyName}", gwperm.ModelGatewayAPIKeyManage,
		ctrl.RotateModelEndpointAPIKey)
	rr.HandleFuncWithValidationAndAuthz("DELETE /model-endpoints/{endpointId}/api-keys/{keyName}", gwperm.ModelGatewayAPIKeyManage,
		ctrl.RevokeModelEndpointAPIKey)
}
