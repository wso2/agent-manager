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

package tools

import (
	"context"
	"strings"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// testMCPServerID is the handle of the MCP server the mock knows.
const testMCPServerID = "weather"

// testMCPServerURL is a public MCP server URL that carries no credential.
const testMCPServerURL = "https://docs.example.com/mcp"

// Returns the test specs for the LLM provider and MCP server tools.
// New tools added to llm_providers.go or mcp_servers.go must have a spec here — registration_test.go fails the
// build otherwise.
func providerAndServerToolSpecs() []toolTestSpec {
	return []toolTestSpec{
		{
			name:                "list_llm_providers",
			toolset:             "llm_provider",
			permissions:         []rbac.Permission{rbac.LLMProviderRead},
			action:              audit.ActionLLMProviderRead,
			descriptionKeywords: []string{"list", "llm provider"},
			descriptionMinLen:   20,
			optionalParams:      []string{"limit", "offset"},
			testArgs:            map[string]any{"limit": 5, "offset": 1},
			expectedMethod:      "ListLLMProviders",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != int32(5) || args[2] != int32(1) {
					t.Errorf("got %v, want [%q 5 1]", args, testOrgName)
				}
			},
		},
		{
			name:                "get_llm_provider",
			toolset:             "llm_provider",
			permissions:         []rbac.Permission{rbac.LLMProviderRead},
			action:              audit.ActionLLMProviderRead,
			descriptionKeywords: []string{"llm provider"},
			descriptionMinLen:   20,
			requiredParams:      []string{"provider_id"},
			testArgs:            map[string]any{"provider_id": testProviderID},
			expectedMethod:      "GetLLMProvider",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProviderID {
					t.Errorf("got %v, want [%q %q]", args, testOrgName, testProviderID)
				}
			},
		},
		{
			name:                "list_mcp_servers",
			toolset:             "mcp_server",
			permissions:         []rbac.Permission{rbac.MCPServerRead},
			action:              audit.ActionMCPServerRead,
			descriptionKeywords: []string{"list", "mcp server"},
			descriptionMinLen:   20,
			optionalParams:      []string{"limit", "offset"},
			testArgs:            map[string]any{},
			expectedMethod:      "ListMCPServers",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName {
					t.Errorf("ouID: got %v, want %q", args[0], testOrgName)
				}
			},
		},
		{
			name:                "get_mcp_server",
			toolset:             "mcp_server",
			permissions:         []rbac.Permission{rbac.MCPServerRead},
			action:              audit.ActionMCPServerRead,
			descriptionKeywords: []string{"mcp server"},
			descriptionMinLen:   20,
			requiredParams:      []string{"server_id"},
			testArgs:            map[string]any{"server_id": testMCPServerID},
			expectedMethod:      "GetMCPServer",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testMCPServerID {
					t.Errorf("got %v, want [%q %q]", args, testOrgName, testMCPServerID)
				}
			},
		},
		{
			name:                "fetch_mcp_server_info",
			toolset:             "mcp_server",
			permissions:         []rbac.Permission{rbac.MCPServerCreate},
			action:              audit.Action("mcp_server:fetch_server_info"),
			descriptionKeywords: []string{"mcp server", "tools"},
			descriptionMinLen:   20,
			requiredParams:      []string{"url"},
			testArgs:            map[string]any{"url": testMCPServerURL},
			expectedMethod:      "FetchMCPServerInfo",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testMCPServerURL {
					t.Errorf("got %v, want [%q %q]", args, testOrgName, testMCPServerURL)
				}
			},
		},
		{
			name:                "create_mcp_server",
			toolset:             "mcp_server",
			permissions:         []rbac.Permission{rbac.MCPServerCreate},
			action:              audit.ActionMCPServerCreate,
			descriptionKeywords: []string{"add", "mcp server", "credential"},
			descriptionMinLen:   20,
			requiredParams:      []string{"server_id", "display_name", "url"},
			optionalParams:      []string{"description", "project_name"},
			testArgs: map[string]any{
				"server_id": "docs", "display_name": "Docs", "url": testMCPServerURL, "project_name": testProjectName,
			},
			expectedMethod: "CreateMCPServer",
			validateCall: func(t *testing.T, args []interface{}) {
				in, ok := args[1].(repositories.MCPServerInput)
				if !ok {
					t.Fatalf("args[1] is %T", args[1])
				}
				if args[0] != testOrgName || in.Handle != "docs" || in.Project != testProjectName || in.Upstream.URL != testMCPServerURL {
					t.Errorf("got %v %+v", args[0], in)
				}
				if in.Upstream.Auth != nil {
					t.Errorf("a credential reached the service: %+v", in.Upstream.Auth)
				}
				// What the server reported it offers is stored with it.
				if !strings.Contains(string(in.Tools), `"search"`) || len(in.SpecVersions) != 1 {
					t.Errorf("probe results not stored: tools %s, versions %v", in.Tools, in.SpecVersions)
				}
			},
		},
		{
			name:                "update_mcp_server",
			toolset:             "mcp_server",
			permissions:         []rbac.Permission{rbac.MCPServerUpdate},
			action:              audit.ActionMCPServerUpdate,
			descriptionKeywords: []string{"mcp server", "credential"},
			descriptionMinLen:   20,
			requiredParams:      []string{"server_id"},
			optionalParams:      []string{"display_name", "description", "url"},
			testArgs:            map[string]any{"server_id": testMCPServerID, "description": "Forecasts"},
			expectedMethod:      "UpdateMCPServer",
			validateCall: func(t *testing.T, args []interface{}) {
				in, ok := args[1].(repositories.MCPServerInput)
				if !ok {
					t.Fatalf("args[1] is %T", args[1])
				}
				if in.Handle != testMCPServerID || in.Description != "Forecasts" || in.DisplayName != "Weather" {
					t.Errorf("got %+v", in)
				}
			},
		},
		{
			name:                "delete_mcp_server",
			toolset:             "mcp_server",
			permissions:         []rbac.Permission{rbac.MCPServerDelete},
			action:              audit.Action("mcp_server:delete"),
			descriptionKeywords: []string{"delete", "mcp server"},
			descriptionMinLen:   20,
			requiredParams:      []string{"server_id"},
			testArgs:            map[string]any{"server_id": testMCPServerID},
			expectedMethod:      "DeleteMCPServer",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testMCPServerID {
					t.Errorf("got %v, want [%q %q]", args, testOrgName, testMCPServerID)
				}
			},
		},
	}
}

// callTool calls a tool on a server with every toolset and returns its text.
func callTool(t *testing.T, name string, args map[string]any) (string, bool) {
	t.Helper()
	session, _ := setupTestServer(t)
	res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s: empty result", name)
	}
	return res.Content[0].(*gomcp.TextContent).Text, res.IsError
}

// The provider and server tools never return a credential: only whether one is set, and the URL with what could
// carry one taken out.
func TestProviderAndServerToolsReturnNoCredential(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		want []string
	}{
		{"list_llm_providers", map[string]any{}, []string{`"id":"test-provider"`, `"template":"openai"`}},
		{
			"get_llm_provider",
			map[string]any{"provider_id": testProviderID},
			[]string{`"upstream_url":"https://api.openai.com/v1"`, `"upstream_auth_configured":true`, `"gpt-4o"`},
		},
		{"list_mcp_servers", map[string]any{}, []string{`"id":"weather"`, `"tool_count":1`}},
		{
			"get_mcp_server",
			map[string]any{"server_id": testMCPServerID},
			[]string{`"upstream_url":"https://mcp.example.com/mcp"`, `"upstream_auth_configured":true`, `"forecast"`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, isErr := callTool(t, tc.name, tc.args)
			if isErr {
				t.Fatalf("tool failed: %s", text)
			}
			for _, w := range tc.want {
				if !strings.Contains(text, w) {
					t.Errorf("result lacks %s: %s", w, text)
				}
			}
			if strings.Contains(text, "sk-must-never") || strings.Contains(text, "api_key=") || strings.Contains(text, "secret") {
				t.Errorf("result discloses a credential: %s", text)
			}
		})
	}
}

// An unknown provider or server is reported with the tool that lists the valid ones.
func TestProviderAndServerToolsNameTheListTool(t *testing.T) {
	text, isErr := callTool(t, "get_llm_provider", map[string]any{"provider_id": "missing"})
	if !isErr || !strings.Contains(text, "list_llm_providers") {
		t.Errorf("get_llm_provider of an unknown provider: %s", text)
	}
	text, isErr = callTool(t, "get_mcp_server", map[string]any{"server_id": "missing"})
	if !isErr || !strings.Contains(text, "list_mcp_servers") {
		t.Errorf("get_mcp_server of an unknown server: %s", text)
	}
}
