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

// RegisterModelRoutes registers the Model and model endpoint routes.
func RegisterModelRoutes(rr Router, ctrl gwctl.ModelController) {
	rr.HandleFuncWithValidationAndAuthz("GET /orgs/{orgName}/models", gwperm.ModelRead, ctrl.ListModels)
	rr.HandleFuncWithValidationAndAuthz("POST /orgs/{orgName}/models", gwperm.ModelCreate, ctrl.CreateModel)
	rr.HandleFuncWithValidationAndAuthz("GET /orgs/{orgName}/models/{modelId}", gwperm.ModelRead, ctrl.GetModel)
	rr.HandleFuncWithValidationAndAuthz("PUT /orgs/{orgName}/models/{modelId}", gwperm.ModelUpdate, ctrl.UpdateModel)
	rr.HandleFuncWithValidationAndAuthz("DELETE /orgs/{orgName}/models/{modelId}", gwperm.ModelDelete, ctrl.DeleteModel)

	rr.HandleFuncWithValidationAndAuthz("POST /orgs/{orgName}/models/{modelId}/deployments", gwperm.ModelDeploy, ctrl.DeployModel)
	rr.HandleFuncWithValidationAndAuthz("GET /orgs/{orgName}/models/{modelId}/deployments", gwperm.ModelRead, ctrl.ListModelDeployments)
	rr.HandleFuncWithValidationAndAuthz("POST /orgs/{orgName}/models/{modelId}/deployments/undeploy", gwperm.ModelDeploy, ctrl.UndeployModel)

	rr.HandleFuncWithValidationAndAuthz("GET /orgs/{orgName}/models/{modelId}/api-keys", gwperm.ModelRead, ctrl.ListModelAPIKeys)
	rr.HandleFuncWithValidationAndAuthz("POST /orgs/{orgName}/models/{modelId}/api-keys", gwperm.ModelAPIKeyManage, ctrl.CreateModelAPIKey)
	rr.HandleFuncWithValidationAndAuthz("PUT /orgs/{orgName}/models/{modelId}/api-keys/{keyName}", gwperm.ModelAPIKeyManage, ctrl.RotateModelAPIKey)
	rr.HandleFuncWithValidationAndAuthz("DELETE /orgs/{orgName}/models/{modelId}/api-keys/{keyName}", gwperm.ModelAPIKeyManage, ctrl.RevokeModelAPIKey)

	// Model endpoints live in the Models section and share its permissions.
	rr.HandleFuncWithValidationAndAuthz("GET /orgs/{orgName}/model-endpoints", gwperm.ModelRead, ctrl.ListModelEndpoints)
	rr.HandleFuncWithValidationAndAuthz("POST /orgs/{orgName}/model-endpoints", gwperm.ModelCreate, ctrl.CreateModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("GET /orgs/{orgName}/model-endpoints/{endpointId}", gwperm.ModelRead, ctrl.GetModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("PUT /orgs/{orgName}/model-endpoints/{endpointId}", gwperm.ModelUpdate, ctrl.UpdateModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("DELETE /orgs/{orgName}/model-endpoints/{endpointId}", gwperm.ModelDelete, ctrl.DeleteModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("POST /orgs/{orgName}/model-endpoints/{endpointId}/deployments", gwperm.ModelDeploy, ctrl.DeployModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("GET /orgs/{orgName}/model-endpoints/{endpointId}/deployments", gwperm.ModelRead, ctrl.ListModelEndpointDeployments)
	rr.HandleFuncWithValidationAndAuthz("POST /orgs/{orgName}/model-endpoints/{endpointId}/deployments/undeploy", gwperm.ModelDeploy, ctrl.UndeployModelEndpoint)
}
