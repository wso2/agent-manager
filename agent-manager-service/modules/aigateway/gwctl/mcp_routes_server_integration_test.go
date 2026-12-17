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
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// coreMCPServerDoc is a core MCP server document on url, authenticated with an api-key header, offering tools.
func coreMCPServerDoc(handle, url string, tools ...string) map[string]any {
	listed := make([]any, 0, len(tools))
	for _, tl := range tools {
		listed = append(listed, map[string]any{"name": tl})
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "McpServer",
		"metadata":   map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "Server " + handle,
			"upstream": map[string]any{
				"url":  url,
				"auth": map[string]any{"type": "api-key", "header": "X-Upstream-Key", "value": "upstream-secret"},
			},
			"mcpSpecVersions": []string{"2025-11-25"},
			"tools":           listed,
		},
	}
}

// pulledMCPProxy is the parts of a pulled MCP proxy deployment the tests read.
type pulledMCPProxy struct {
	Spec struct {
		Context  string `yaml:"context"`
		Upstream struct {
			URL string `yaml:"url"`
		} `yaml:"upstream"`
		SpecVersions []string `yaml:"specVersions"`
		Policies     []struct {
			Name   string         `yaml:"name"`
			Params map[string]any `yaml:"params"`
		} `yaml:"policies"`
	} `yaml:"spec"`
}

// upstreamHeaders are the request headers the pulled deployment's set-headers policy sets, by name.
func (p pulledMCPProxy) upstreamHeaders() map[string]string {
	out := map[string]string{}
	for _, policy := range p.Spec.Policies {
		if policy.Name != "set-headers" {
			continue
		}
		request, _ := policy.Params["request"].(map[string]any)
		headers, _ := request["headers"].([]any)
		for _, h := range headers {
			header, _ := h.(map[string]any)
			name, _ := header["name"].(string)
			value, _ := header["value"].(string)
			out[name] = value
		}
	}
	return out
}

// mcpProxyArtifact is the one gateway artifact of the proxy with handle.
func (a *intAPI) mcpProxyArtifact(handle string) string {
	a.t.Helper()
	var ids []string
	require.NoError(a.t, a.db.Raw(`SELECT b.artifact_id FROM mod_ai_gateway_mcp_proxy_endpoint_environments b
		JOIN mod_ai_gateway_artifacts p ON p.id = b.mcp_proxy_id
		WHERE p.org_id = ? AND p.kind = 'McpProxy' AND p.handle = ?`, a.org, handle).Scan(&ids).Error)
	require.Len(a.t, ids, 1)
	return ids[0]
}

// pullMCP is the MCP proxy artifact's deployment this gateway pulls.
func (a *intAPI) pullMCP(artifact string) pulledMCPProxy {
	a.t.Helper()
	content := intZipEntry(a.t, a.call(http.MethodGet, "/mcp-proxies/"+artifact, nil), "mcp-proxy-"+artifact+".yaml")
	var out pulledMCPProxy
	require.NoError(a.t, yaml.Unmarshal([]byte(content), &out), content)
	return out
}

// deploymentsOf counts the artifact's deployment history.
func (a *intAPI) deploymentsOf(artifact string) int {
	a.t.Helper()
	var n int64
	require.NoError(a.t, a.db.Raw(`SELECT COUNT(*) FROM mod_ai_gateway_artifact_deployments WHERE artifact_id = ?`, artifact).
		Scan(&n).Error)
	return int(n)
}

// mcpFrontingProxyDoc is the document of server's proxy, named after it, placed on gateways.
func mcpFrontingProxyDoc(server string, gateways ...string) map[string]any {
	handle := server
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "McpProxy",
		"metadata":   map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "MCP " + handle, "version": "v1.0", "context": "/" + handle, "mcpServer": server,
			"gateways": gateways,
		},
	}
}

// An MCP proxy takes its upstream from the core MCP server it fronts: the gateway pulls the server's URL, spec
// versions and credential, and the proxy's document names the server and carries no upstream of its own.
func TestMCPProxyTakesItsServersUpstream(t *testing.T) {
	a := newINTAPI(t)
	server := unique("srv")
	proxy := server // a server's proxy is named after it
	expect(t, a.do(http.MethodPost, "/mcp-servers", coreMCPServerDoc(server, "https://1.1.1.1/mcp", "forecast")), http.StatusCreated)
	created := expectInto[apiv1.McpProxyDocument](t, a.do(http.MethodPost, "/mcp-proxies",
		mcpFrontingProxyDoc(server, a.gateway.Name)), http.StatusCreated)
	require.NotNil(t, created.Spec.McpServer)
	assert.Equal(t, server, *created.Spec.McpServer)

	pulled := a.pullMCP(a.mcpProxyArtifact(proxy))
	assert.Equal(t, "https://1.1.1.1/mcp", pulled.Spec.Upstream.URL)
	assert.Equal(t, []string{"2025-11-25"}, pulled.Spec.SpecVersions)
	assert.Equal(t, "upstream-secret", a.pullSecret(pulled.upstreamHeaders()["X-Upstream-Key"], a.token))

	// The server it fronts must exist.
	rec := a.do(http.MethodPost, "/mcp-proxies", mcpFrontingProxyDoc(unique("ghost"), a.gateway.Name))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "MCP server")
}

// A change to an MCP server redeploys every proxy on it, wherever it is placed, as a new deployment; its next pull
// has the new upstream.
func TestServerUpdateRedeploysItsProxies(t *testing.T) {
	a := newINTAPI(t)
	server := unique("srv")
	proxy := server // a server's proxy is named after it
	doc := coreMCPServerDoc(server, "https://1.1.1.1/mcp", "forecast")
	expect(t, a.do(http.MethodPost, "/mcp-servers", doc), http.StatusCreated)
	expect(t, a.do(http.MethodPost, "/mcp-proxies", mcpFrontingProxyDoc(server, a.gateway.Name)), http.StatusCreated)
	artifact := a.mcpProxyArtifact(proxy)
	before := a.deploymentsOf(artifact)
	require.Positive(t, before)

	upstream := doc["spec"].(map[string]any)["upstream"].(map[string]any)
	upstream["url"] = "https://1.0.0.1/mcp"
	upstream["auth"].(map[string]any)["value"] = "***REDACTED***"
	expect(t, a.do(http.MethodPut, "/mcp-servers/"+server, doc), http.StatusOK)

	require.Eventually(t, func() bool { return a.deploymentsOf(artifact) == before+1 },
		15*time.Second, 100*time.Millisecond, "the server change redeploys the proxy")
	pulled := a.pullMCP(artifact)
	assert.Equal(t, "https://1.0.0.1/mcp", pulled.Spec.Upstream.URL)
	assert.Equal(t, "upstream-secret", a.pullSecret(pulled.upstreamHeaders()["X-Upstream-Key"], a.token))
}

// A scope may name only the tools of the server the proxy fronts.
func TestScopeToolsComeFromTheServer(t *testing.T) {
	a := newINTAPI(t)
	server := unique("srv")
	proxy := server // a server's proxy is named after it
	expect(t, a.do(http.MethodPost, "/mcp-servers", coreMCPServerDoc(server, "https://1.1.1.1/mcp", "get_forecast")),
		http.StatusCreated)
	expect(t, a.do(http.MethodPost, "/mcp-proxies", mcpFrontingProxyDoc(server, a.gateway.Name)), http.StatusCreated)
	scopes := "/mcp-proxies/" + proxy + "/scopes"

	rec := a.do(http.MethodPost, scopes, agScopeDoc("write", map[string]any{"tools": []string{"drop_db"}}))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), `tool "drop_db" is not among`)
	expect(t, a.do(http.MethodPost, scopes, agScopeDoc("read", map[string]any{"tools": []string{"get_forecast"}})),
		http.StatusCreated)
}
