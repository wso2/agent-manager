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

func registerMCPProxyScopeRoutes(rr Router, ctrl gwctl.MCPProxyScopeController) {
	registerMCPProxyScopeDocumentRoutes(rr, ctrl)
	rr.HandleFuncWithValidationAndAuthz("GET /agent-identities/scopes", gwperm.AgentIdentityRead, ctrl.ListAgentIdentityScopes)
}

// registerMCPProxyScopeDocumentRoutes mounts the scope documents. It stands apart from the
// env-filtered aggregate above so a route test can mount the scopes alone.
func registerMCPProxyScopeDocumentRoutes(rr Router, ctrl gwctl.MCPProxyScopeController) {
	rr.HandleFuncWithValidationAndAuthz("GET /mcp-proxies/{proxyId}/scopes", gwperm.ScopeRead, ctrl.ListMCPProxyScopes)
	rr.HandleFuncWithValidationAndAuthz("POST /mcp-proxies/{proxyId}/scopes", gwperm.ScopeCreate,
		rr.Track("amp.connections.manage-mcp-scope", actionDims("created-mcp-scope"), ctrl.CreateMCPProxyScope))
	rr.HandleFuncWithValidationAndAuthz("PUT /mcp-proxies/{proxyId}/scopes/{scopeAction}", gwperm.ScopeUpdate,
		rr.Track("amp.connections.manage-mcp-scope", actionDims("updated-mcp-scope"), ctrl.UpdateMCPProxyScope))
	rr.HandleFuncWithValidationAndAuthz("DELETE /mcp-proxies/{proxyId}/scopes/{scopeAction}", gwperm.ScopeDelete,
		rr.Track("amp.connections.manage-mcp-scope", actionDims("deleted-mcp-scope"), ctrl.DeleteMCPProxyScope))
}

func registerMCPProxyIssuerRoutes(rr Router, ctrl gwctl.MCPProxyIssuerController) {
	rr.HandleFuncWithValidationAndAuthz("GET /mcp-proxies/{proxyId}/issuers", gwperm.MCPProxyRead, ctrl.ListMCPProxyIssuers)
	rr.HandleFuncWithValidationAndAuthz("POST /mcp-proxies/{proxyId}/issuers", gwperm.MCPProxyUpdate, ctrl.CreateMCPProxyIssuer)
	rr.HandleFuncWithValidationAndAuthz("GET /mcp-proxies/{proxyId}/issuers/{issuerId}", gwperm.MCPProxyRead, ctrl.GetMCPProxyIssuer)
	rr.HandleFuncWithValidationAndAuthz("PUT /mcp-proxies/{proxyId}/issuers/{issuerId}", gwperm.MCPProxyUpdate, ctrl.UpdateMCPProxyIssuer)
	rr.HandleFuncWithValidationAndAuthz("DELETE /mcp-proxies/{proxyId}/issuers/{issuerId}", gwperm.MCPProxyUpdate, ctrl.DeleteMCPProxyIssuer)
}
