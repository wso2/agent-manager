//go:build integration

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

package gwctl_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// Shared fixtures for the agent-facing routes: an external agent, a gateway
// serving both roles in the default environment, and the providers and MCP
// proxies the agent's configurations bind to.

const (
	agProject = "ag-proj"
	agAgent   = "ag-agent"
	// agPublicURL is a public address the URL checks accept without a DNS lookup.
	agPublicURL = "https://1.1.1.1/mcp"
)

// agAgentPath is path under the test agent's routes, in its project.
func agAgentPath(path string) string { return agentPathIn(agProject, agAgent, path) }

// agentPathIn is path under agent's routes with the project in the query.
func agentPathIn(project, agent, path string) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return "/agents/" + agent + path + sep + "project=" + project
}

// agProxyPath is path under the test agent's A2A proxy, in its project.
func agProxyPath(path string) string { return a2aProxyPathIn(agProject, agAgent, path) }

// a2aProxyPathIn is path under agent's A2A proxy with the project in the query.
func a2aProxyPathIn(project, agent, path string) string {
	return "/a2a-proxies/" + agent + path + "?project=" + project
}

// a2aProxyDoc is the A2aProxy document for agent; auth is spec.upstream.auth, nil for none.
func a2aProxyDoc(project, agent string, auth map[string]any) map[string]any {
	spec := map[string]any{"agent": agent}
	if auth != nil {
		spec["upstream"] = map[string]any{"auth": auth}
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "A2aProxy",
		"metadata": map[string]any{
			"name":        agent,
			"annotations": map[string]any{"ai-control-plane.choreolabs.com/project-id": project},
		},
		"spec": spec,
	}
}

// agProxyDoc is the test agent's A2aProxy document.
func agProxyDoc(auth map[string]any) map[string]any { return a2aProxyDoc(agProject, agAgent, auth) }

// agSetup serves the gateway for a fresh organization with the test agent and
// one gateway in the default environment, and returns the gateway.
func agSetup(t *testing.T) (*routeAPI, *gwmodels.Gateway) {
	t.Helper()
	a := newRouteAPI(t)
	a.agent(agProject, agAgent)
	return a, gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleBoth)
}

// agCreateProvider creates a catalog LLM provider deployed to gateway.
func agCreateProvider(t *testing.T, a *routeAPI, handle string, gateway *gwmodels.Gateway) string {
	t.Helper()
	doc := map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "LlmProvider",
		"metadata":   map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "Provider " + handle, "version": "v1.0", "context": "/" + handle,
			"template": "openai", "inCatalog": true, "gateways": []string{gateway.Name},
			"upstream": map[string]any{"main": map[string]any{
				"url":  "https://api.openai.com/v1",
				"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "Bearer sk-test"},
			}},
		},
	}
	return *seedProvider(t, a, doc).Metadata.Uid
}

// agCreateServer registers the core MCP server with the handle, on agPublicURL, listing tools.
func agCreateServer(t *testing.T, a *routeAPI, handle string, tools ...string) {
	t.Helper()
	listed := make([]any, 0, len(tools))
	for _, tl := range tools {
		listed = append(listed, map[string]any{"name": tl})
	}
	expect(t, a.do(http.MethodPost, "/mcp-servers", map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "McpServer",
		"metadata":   map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "Server " + handle, "upstream": map[string]any{"url": agPublicURL}, "tools": listed,
		},
	}), http.StatusCreated)
}

// agMCPProxyBody is an MCP proxy document fronting the MCP server with its handle, with one endpoint placed on
// gateways.
func agMCPProxyBody(handle string, gateways ...string) map[string]any {
	// No gateway named is a declared empty list, which undeploys; leaving the key out would keep the placement.
	if gateways == nil {
		gateways = []string{}
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "McpProxy",
		"metadata":   map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "MCP " + handle, "version": "v1.0", "context": "/" + handle,
			"description": "proxy " + handle, "mcpServer": handle,
			"gateways": gateways,
		},
	}
}

// agCreateMCPProxy registers an MCP server and creates the org-level MCP proxy fronting it, both with the handle,
// placed on the default environment's gateway.
func agCreateMCPProxy(t *testing.T, a *routeAPI, handle string) {
	t.Helper()
	agCreateServer(t, a, handle)
	expect(t, a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody(handle, agGatewayIn(t, a, a.defaultEnv().String()))), http.StatusCreated)
}

// agGatewayIn is the one gateway mapped to env.
func agGatewayIn(t *testing.T, a *routeAPI, env string) string {
	t.Helper()
	var handles []string
	require.NoError(t, a.db.Raw(`SELECT g.name FROM mod_ai_gateway_gateway_environments ge
		JOIN mod_ai_gateway_gateways g ON g.id = ge.gateway_id
		WHERE ge.org_id = ? AND ge.environment_id = ?`,
		a.org, env).Scan(&handles).Error)
	require.Len(t, handles, 1, "environment %s should have exactly one gateway", env)
	return handles[0]
}

// agReason is the technical reason of an error response.
func agReason(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Reason string `json:"reason"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), "body: %s", rec.Body.String())
	return body.Reason
}

// agDeleteServerAndProxy deletes the MCP server and then its proxy, as the mcp_server.deleted handler does.
func agDeleteServerAndProxy(t *testing.T, a *routeAPI, handle string) {
	t.Helper()
	server := expect(t, a.do(http.MethodGet, "/mcp-servers/"+handle, nil), http.StatusOK)
	serverID := server["metadata"].(map[string]any)["uid"].(string)
	rec := a.do(http.MethodDelete, "/mcp-servers/"+handle, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	require.NoError(t, aigateway.Current().MCPProxyService.DeleteServerProxies(context.Background(), a.org, serverID))
}
