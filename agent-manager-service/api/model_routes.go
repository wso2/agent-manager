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
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// registerModelRoutes registers the Model and model endpoint routes.
func registerModelRoutes(rr *middleware.RouteRegistrar, ctrl controllers.ModelController) {
	rr.HandleFuncWithValidationAndAuthz("GET /models", rbac.ModelRead, ctrl.ListModels)
	rr.HandleFuncWithValidationAndAuthz("POST /models", rbac.ModelCreate, ctrl.CreateModel)
	rr.HandleFuncWithValidationAndAuthz("GET /models/{modelId}", rbac.ModelRead, ctrl.GetModel)
	rr.HandleFuncWithValidationAndAuthz("PUT /models/{modelId}", rbac.ModelUpdate, ctrl.UpdateModel)
	rr.HandleFuncWithValidationAndAuthz("DELETE /models/{modelId}", rbac.ModelDelete, ctrl.DeleteModel)
	// Detaching and then deleting is what deleting allows, so detach takes the delete permission.
	rr.HandleFuncWithValidationAndAuthz("POST /models/{modelId}/detach", rbac.ModelDelete, ctrl.DetachModel)

	rr.HandleFuncWithValidationAndAuthz("GET /model-endpoints", rbac.ModelEndpointRead, ctrl.ListModelEndpoints)
	rr.HandleFuncWithValidationAndAuthz("POST /model-endpoints", rbac.ModelEndpointCreate, ctrl.CreateModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("GET /model-endpoints/{endpointId}", rbac.ModelEndpointRead, ctrl.GetModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("PUT /model-endpoints/{endpointId}", rbac.ModelEndpointUpdate, ctrl.UpdateModelEndpoint)
	rr.HandleFuncWithValidationAndAuthz("DELETE /model-endpoints/{endpointId}", rbac.ModelEndpointDelete, ctrl.DeleteModelEndpoint)
	// Detaching and then deleting is what deleting allows, so detach takes the delete permission.
	rr.HandleFuncWithValidationAndAuthz("POST /model-endpoints/{endpointId}/detach", rbac.ModelEndpointDelete, ctrl.DetachModelEndpoint)
}
