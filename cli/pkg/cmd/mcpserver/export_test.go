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

package mcpserver

import (
	"strings"
	"testing"
)

func serverRoutes() map[string]stubResp {
	return map[string]stubResp{"GET /mcp-servers/github-server": {200, map[string]any{
		"apiVersion": v1, "kind": "McpServer",
		"metadata": map[string]any{"name": "github-server", "uid": "11111111-1111-1111-1111-111111111111", "creationTimestamp": "2026-01-02T03:04:05Z"},
		"spec": map[string]any{"displayName": "GitHub",
			"upstream": map[string]any{"url": "https://mcp.github.example",
				"auth": map[string]any{"type": "bearer", "header": "Authorization", "value": "***REDACTED***"}},
			"tools": []any{map[string]any{"name": "search"}}},
		"status": map[string]any{"createdBy": "admin"},
	}}, "GET /mcp-proxies/github-server": {404, map[string]any{"code": "MCP_PROXY_NOT_FOUND", "message": "x"}}}
}

func TestExportCmd_PrintsDocumentAndListsPlaceholders(t *testing.T) {
	out, errOut, err := exportRun(t, serve(t, serverRoutes()), "github-server")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "apiVersion: "+v1+"\nkind: McpServer\nmetadata:\n  name: github-server\nspec:\n") {
		t.Errorf("stdout = %q", out)
	}
	if strings.Contains(out, "REDACTED") || !strings.Contains(out, "${env:CHOREO_AM_GITHUB_SERVER_TOKEN}") {
		t.Errorf("secret not a placeholder:\n%s", out)
	}
	if errOut != "Set these before apply:\n  CHOREO_AM_GITHUB_SERVER_TOKEN\n" {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestExportCmd_RoundTripsThroughApply(t *testing.T) {
	client := serve(t, serverRoutes())
	out, _, err := exportRun(t, client, "github-server")
	if err != nil {
		t.Fatal(err)
	}
	planUnchanged(t, client, out, map[string]string{"CHOREO_AM_GITHUB_SERVER_TOKEN": "tok"})
}

func TestExportCmd_NotFoundNamesServer(t *testing.T) {
	routes := map[string]stubResp{"GET /mcp-servers/ghost": {404, map[string]any{"code": "MCP_SERVER_NOT_FOUND", "message": "x"}}}
	_, errOut, err := exportRun(t, serve(t, routes), "ghost")
	if err == nil || !strings.Contains(errOut, `MCP server "ghost" not found`) {
		t.Errorf("err = %v, stderr = %q", err, errOut)
	}
}
