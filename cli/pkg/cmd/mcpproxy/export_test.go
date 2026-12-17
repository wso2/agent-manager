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

package mcpproxy

import (
	"strings"
	"testing"
)

func scope(name string, tools ...string) map[string]any {
	ts := make([]any, len(tools))
	for i, t := range tools {
		ts[i] = t
	}
	return map[string]any{
		"apiVersion": v1, "kind": "McpProxyScope",
		"metadata": map[string]any{"name": name, "uid": "22222222-2222-2222-2222-222222222222", "creationTimestamp": "2026-01-02T03:04:05Z"},
		"spec":     map[string]any{"scope": "github-mcp:" + name, "tools": ts},
	}
}

func proxyRoutes() map[string]stubResp {
	return map[string]stubResp{
		"GET /mcp-proxies/github-mcp": {200, map[string]any{
			"apiVersion": v1, "kind": "McpProxy",
			"metadata": map[string]any{"name": "github-mcp", "uid": "11111111-1111-1111-1111-111111111111", "creationTimestamp": "2026-01-02T03:04:05Z"},
			"spec": map[string]any{"displayName": "GitHub MCP", "version": "v1", "gateways": []any{"blue"},
				"upstream": map[string]any{"url": "https://mcp.github.example"}},
			"status": map[string]any{"gateways": []any{map[string]any{"gatewayName": "blue", "status": "DEPLOYED"}}},
		}},
		"GET /mcp-proxies/github-mcp/scopes": {200, map[string]any{
			"count": 2, "list": []any{scope("write", "push"), scope("read", "search")}}},
	}
}

func TestExportCmd_PrintsProxyThenScopesAsOneStream(t *testing.T) {
	out, errOut, err := exportRun(t, serve(t, proxyRoutes()), "github-mcp")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(out, "---\n")
	if len(parts) != 3 {
		t.Fatalf("documents = %d:\n%s", len(parts), out)
	}
	if !strings.HasPrefix(parts[0], "apiVersion: "+v1+"\nkind: McpProxy\n") ||
		!strings.Contains(parts[1], "kind: McpProxyScope") || !strings.Contains(parts[1], "name: read") ||
		!strings.Contains(parts[2], "name: write") {
		t.Errorf("stdout = %q", out)
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want empty (no secrets)", errOut)
	}
}

func TestExportCmd_RoundTripsThroughApply(t *testing.T) {
	client := serve(t, proxyRoutes())
	out, _, err := exportRun(t, client, "github-mcp")
	if err != nil {
		t.Fatal(err)
	}
	planUnchanged(t, client, out, nil)
}

func TestExportCmd_ServerProxyPointsAtTheServer(t *testing.T) {
	routes := proxyRoutes()
	p := routes["GET /mcp-proxies/github-mcp"].body.(map[string]any)
	spec := p["spec"].(map[string]any)
	delete(spec, "upstream")
	spec["mcpServer"] = "github-server"
	_, errOut, err := exportRun(t, serve(t, routes), "github-mcp")
	if err == nil || !strings.Contains(errOut, "amctl mcp-server export github-server") {
		t.Errorf("err = %v, stderr = %q", err, errOut)
	}
}

func TestExportCmd_NotFoundNamesProxy(t *testing.T) {
	routes := map[string]stubResp{"GET /mcp-proxies/ghost": {404, map[string]any{"code": "X", "message": "x"}}}
	_, errOut, err := exportRun(t, serve(t, routes), "ghost")
	if err == nil || !strings.Contains(errOut, `MCP proxy "ghost" not found`) {
		t.Errorf("err = %v, stderr = %q", err, errOut)
	}
}
