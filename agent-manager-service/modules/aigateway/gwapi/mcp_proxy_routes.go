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

// RegisterMCPProxyRoutes mounts the MCP proxy documents.
func RegisterMCPProxyRoutes(rr Router, ctrl gwctl.MCPProxyController) {
	rr.HandleFuncWithValidationAndAuthz("POST /mcp-proxies/fetch-server-info", gwperm.MCPServerConnect,
		rr.Track("amp.connections.create-mcp-proxy", actionDims("probed-mcp-server"), ctrl.FetchServerInfo))
	rr.HandleFuncWithValidationAndAuthz("GET /mcp-proxies/policies", gwperm.MCPServerRead, ctrl.ListAvailableMCPPolicies)
	rr.HandleFuncWithValidationAndAuthz("POST /mcp-proxies", gwperm.MCPServerCreate,
		rr.Track("amp.connections.create-mcp-proxy", actionDims("created-mcp-proxy"), ctrl.CreateMCPProxy))
	rr.HandleFuncWithValidationAndAuthz("GET /mcp-proxies", gwperm.MCPServerRead, ctrl.ListMCPProxies)
	rr.HandleFuncWithValidationAndAuthz("GET /mcp-proxies/{proxyId}", gwperm.MCPServerRead, ctrl.GetMCPProxy)
	rr.HandleFuncWithValidationAndAuthz("PUT /mcp-proxies/{proxyId}", gwperm.MCPServerUpdate,
		rr.Track("amp.connections.create-mcp-proxy", actionDims("updated-mcp-proxy"), ctrl.UpdateMCPProxy))
	rr.HandleFuncWithValidationAndAuthz("POST /mcp-proxies/{proxyId}/deploy", gwperm.MCPServerDeploy,
		rr.Track("amp.connections.create-mcp-proxy", actionDims("deployed-mcp-proxy"), ctrl.DeployMCPProxy))
	rr.HandleFuncWithValidationAndAuthz("POST /mcp-proxies/{proxyId}/undeploy", gwperm.MCPServerDeploy,
		rr.Track("amp.connections.create-mcp-proxy", actionDims("undeployed-mcp-proxy"), ctrl.UndeployMCPProxy))
	rr.HandleFuncWithValidationAndAuthz("DELETE /mcp-proxies/{proxyId}", gwperm.MCPServerDelete,
		rr.Track("amp.connections.create-mcp-proxy", actionDims("deleted-mcp-proxy"), ctrl.DeleteMCPProxy))
}
