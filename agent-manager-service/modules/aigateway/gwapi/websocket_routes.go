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
)

// WebSocketConnectPath is where a gateway controller opens its WebSocket, relative to the internal routes' root.
const WebSocketConnectPath = "/ws/gateways/connect"

// RegisterWebSocketRoutes registers all WebSocket routes. They authenticate the
// gateway by its api-key or, as workload routes, by its workload token.
func RegisterWebSocketRoutes(rr InternalRouter, ctrl gwctl.WebSocketController) {
	rr.HandleFuncWithValidation("GET /ws/gateways/connect", ctrl.Connect)
}
