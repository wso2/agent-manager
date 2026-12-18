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

func RegisterGatewayRoutes(rr Router, ctrl gwctl.GatewayController, gatewayKeys gwctl.GatewayKeyController) {
	rr.HandleFuncWithValidationAndAuthz("POST /gateways", gwperm.Create,
		rr.Track("amp.deployment-ops.register-gateway", actionDims("registered-gateway"), ctrl.RegisterGateway))
	rr.HandleFuncWithValidationAndAuthz("GET /gateways", gwperm.Read, ctrl.ListGateways)
	rr.HandleFuncWithValidationAndAuthz("GET /gateways/{gatewayID}", gwperm.Read, ctrl.GetGateway)
	rr.HandleFuncWithValidationAndAuthz("PUT /gateways/{gatewayID}", gwperm.Update,
		rr.Track("amp.deployment-ops.register-gateway", actionDims("updated-gateway"), ctrl.UpdateGateway))
	rr.HandleFuncWithValidationAndAuthz("DELETE /gateways/{gatewayID}", gwperm.Delete,
		gatewayKeys.CancelDeletedAfter(rr.Track("amp.deployment-ops.register-gateway", actionDims("deleted-gateway"), ctrl.DeleteGateway)))
	rr.HandleFuncWithValidationAndAuthz("GET /gateways/{gatewayID}/health", gwperm.Read, ctrl.CheckGatewayHealth)
	rr.HandleFuncWithValidationAndAuthz("GET /gateways/{gatewayID}/tokens", gwperm.TokenManage, ctrl.ListGatewayTokens)
	rr.HandleFuncWithValidationAndAuthz("POST /gateways/{gatewayID}/tokens", gwperm.TokenManage,
		rr.Track("amp.deployment-ops.register-gateway.token", actionDims("rotated-gateway-token"), ctrl.RotateGatewayToken))
	rr.HandleFuncWithValidationAndAuthz("DELETE /gateways/{gatewayID}/tokens/{tokenID}", gwperm.TokenManage,
		rr.Track("amp.deployment-ops.register-gateway.token", actionDims("revoked-gateway-token"), ctrl.RevokeGatewayToken))
	rr.HandleFuncWithValidationAndAuthz("GET /gateways/status", gwperm.Read, ctrl.GetGatewayStatus)

	// Gateway keys, the pass a gateway sends its spans with
	rr.HandleFuncWithValidationAndAuthz("GET /gateways/{gatewayID}/gateway-keys", gwperm.TokenManage, gatewayKeys.ListGatewayKeys)
	rr.HandleFuncWithValidationAndAuthz("POST /gateways/{gatewayID}/gateway-keys", gwperm.TokenManage, gatewayKeys.MakeGatewayKey)
	rr.HandleFuncWithValidationAndAuthz("DELETE /gateways/{gatewayID}/gateway-keys/{keyID}", gwperm.TokenManage, gatewayKeys.CancelGatewayKey)
}
