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

// registerMCPServerRoutes registers the MCP server routes. Fetching a server's info is the first step of
// registering it, so it needs mcp_server:create.
func registerMCPServerRoutes(rr *middleware.RouteRegistrar, ctrl controllers.MCPServerController) {
	rr.HandleFuncWithValidationAndAuthz("GET /mcp-servers", rbac.MCPServerRead, ctrl.ListMCPServers)
	rr.HandleFuncWithValidationAndAuthz("POST /mcp-servers", rbac.MCPServerCreate, ctrl.CreateMCPServer)
	rr.HandleFuncWithValidationAndAuthz("POST /mcp-servers/fetch-server-info", rbac.MCPServerCreate, ctrl.FetchMCPServerInfo)
	rr.HandleFuncWithValidationAndAuthz("GET /mcp-servers/{mcpServerId}", rbac.MCPServerRead, ctrl.GetMCPServer)
	rr.HandleFuncWithValidationAndAuthz("PUT /mcp-servers/{mcpServerId}", rbac.MCPServerUpdate, ctrl.UpdateMCPServer)
	rr.HandleFuncWithValidationAndAuthz("DELETE /mcp-servers/{mcpServerId}", rbac.MCPServerDelete, ctrl.DeleteMCPServer)
	// Releasing and then deleting is what deleting allows, so release takes the delete permission.
	rr.HandleFuncWithValidationAndAuthz("POST /mcp-servers/{mcpServerId}/release", rbac.MCPServerDelete, ctrl.ReleaseMCPServer)
}
