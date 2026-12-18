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
	"errors"
	"strings"
	"testing"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// callToolOn calls a tool on session and returns its text and whether it failed.
func callToolOn(t *testing.T, session *gomcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s: empty result", name)
	}
	return res.Content[0].(*gomcp.TextContent).Text, res.IsError
}

// callToolWithMock calls a tool on a server over mock.
func callToolWithMock(t *testing.T, mock *MockToolsetHandler, name string, args map[string]any) (string, bool) {
	t.Helper()
	return callToolOn(t, setupTestServerWithMock(t, mock), name, args)
}

// lastCall is the arguments of the last call to method, or nil.
func lastCall(mock *MockToolsetHandler, method string) []interface{} {
	calls := mock.calls[method]
	if len(calls) == 0 {
		return nil
	}
	args, _ := calls[len(calls)-1].([]interface{})
	return args
}

// The tools that read only say so, and the ones that delete say they are destructive.
func TestToolAnnotations(t *testing.T) {
	session, _ := setupTestServer(t)
	res, err := session.ListTools(context.Background(), &gomcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	byName := map[string]*gomcp.Tool{}
	for _, tool := range res.Tools {
		byName[tool.Name] = tool
	}
	for _, name := range []string{"get_project", "get_agent", "fetch_mcp_server_info", "list_subscription_plans", "get_subscription_plan"} {
		if a := byName[name].Annotations; a == nil || !a.ReadOnlyHint {
			t.Errorf("%s is not marked read-only", name)
		}
	}
	for _, name := range []string{"delete_project", "delete_agent", "delete_mcp_server"} {
		if a := byName[name].Annotations; a == nil || a.DestructiveHint == nil || !*a.DestructiveHint || a.ReadOnlyHint {
			t.Errorf("%s is not marked destructive", name)
		}
	}
	for _, name := range []string{"update_project", "update_agent", "create_mcp_server", "update_mcp_server"} {
		if a := byName[name].Annotations; a == nil || a.DestructiveHint == nil || *a.DestructiveHint {
			t.Errorf("%s is not marked a non-destructive write", name)
		}
	}
}

// Neither a credential field nor a header can be passed to the MCP server tools: the schema refuses them.
func TestMCPServerToolsRefuseCredentialFields(t *testing.T) {
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"fetch_mcp_server_info", map[string]any{"url": testMCPServerURL, "auth": map[string]any{"value": testSecret}}},
		{"create_mcp_server", map[string]any{"server_id": "docs", "display_name": "Docs", "url": testMCPServerURL, "headers": map[string]any{"Authorization": testSecret}}},
		{"update_mcp_server", map[string]any{"server_id": testMCPServerID, "api_key": testSecret}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			mock := NewMockToolsetHandler()
			session := setupTestServerWithMock(t, mock)
			res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
			if err == nil && !res.IsError {
				t.Fatalf("%s accepted a credential field", tc.tool)
			}
			if len(mock.calls["CreateMCPServer"])+len(mock.calls["UpdateMCPServer"])+len(mock.calls["FetchMCPServerInfo"]) != 0 {
				t.Errorf("the service was called: %v", mock.calls)
			}
		})
	}
}

// A URL that carries a credential is refused before anything is probed or stored.
func TestMCPServerToolsRefuseCredentialURLs(t *testing.T) {
	for _, url := range []string{
		"https://user:pass@docs.example.com/mcp",
		"https://docs.example.com/mcp?api_key=abc",
		"https://docs.example.com/mcp#token",
	} {
		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{"fetch_mcp_server_info", map[string]any{"url": url}},
			{"create_mcp_server", map[string]any{"server_id": "docs", "display_name": "Docs", "url": url}},
			{"update_mcp_server", map[string]any{"server_id": testMCPServerID, "url": url}},
		} {
			mock := NewMockToolsetHandler()
			text, isErr := callToolWithMock(t, mock, tc.tool, tc.args)
			if !isErr || !strings.Contains(text, "credentials") {
				t.Errorf("%s with %s: %s", tc.tool, url, text)
			}
			if len(mock.calls["FetchMCPServerInfo"]) != 0 {
				t.Errorf("%s probed %s", tc.tool, url)
			}
		}
	}
	// A query parameter that names no credential is fine.
	text, isErr := callTool(t, "fetch_mcp_server_info", map[string]any{"url": testMCPServerURL + "?region=eu"})
	if isErr {
		t.Errorf("a plain query parameter was refused: %s", text)
	}
}

func TestFetchMCPServerInfoResult(t *testing.T) {
	text, isErr := callTool(t, "fetch_mcp_server_info", map[string]any{"url": testMCPServerURL})
	if isErr {
		t.Fatalf("fetch_mcp_server_info: %s", text)
	}
	for _, want := range []string{`"server_name":"docs-server"`, `"server_version":"1.2.0"`, `"search"`, `"summarize"`, `"docs://index"`, `"2025-06-18"`} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %s: %s", want, text)
		}
	}
}

// Probe failures tell the model what to do next; a server needing a credential is sent to the console.
func TestMCPServerProbeErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{utils.ErrMCPServerUnauthorized, "console"},
		{utils.ErrMCPServerUnreachable, "unreachable"},
		{ssrf.ErrInvalidURL, "publicly reachable"},
		{utils.ErrTooManyMCPServerProbes, "Try again"},
	} {
		for _, tc2 := range []struct {
			tool string
			args map[string]any
		}{
			{"fetch_mcp_server_info", map[string]any{"url": testMCPServerURL}},
			{"create_mcp_server", map[string]any{"server_id": "docs", "display_name": "Docs", "url": testMCPServerURL}},
		} {
			mock := NewMockToolsetHandler()
			mock.errs["FetchMCPServerInfo"] = tc.err
			text, isErr := callToolWithMock(t, mock, tc2.tool, tc2.args)
			if !isErr || !strings.Contains(text, tc.want) {
				t.Errorf("%s on %v: %s", tc2.tool, tc.err, text)
			}
			if len(mock.calls["CreateMCPServer"]) != 0 {
				t.Errorf("%s stored a server whose probe failed", tc2.tool)
			}
		}
	}
}

func TestCreateMCPServerValidation(t *testing.T) {
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"server_id": " ", "display_name": "Docs", "url": testMCPServerURL}, "server_id is required"},
		{map[string]any{"server_id": "Docs_1", "display_name": "Docs", "url": testMCPServerURL}, "lowercase"},
		{map[string]any{"server_id": "docs", "display_name": " ", "url": testMCPServerURL}, "display_name is required"},
		{map[string]any{"server_id": "docs", "display_name": "Docs", "url": " "}, "url is required"},
	} {
		text, isErr := callTool(t, "create_mcp_server", tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("create_mcp_server %v: %s", tc.args, text)
		}
	}
	mock := NewMockToolsetHandler()
	mock.errs["CreateMCPServer"] = utils.ErrMCPServerExists
	text, isErr := callToolWithMock(t, mock, "create_mcp_server", map[string]any{"server_id": "docs", "display_name": "Docs", "url": testMCPServerURL})
	if !isErr || !strings.Contains(text, "get_mcp_server") {
		t.Errorf("taken id: %s", text)
	}
}

// An update keeps the stored credential: the auth block goes back as stored, without a value, and only the
// requested fields change.
func TestUpdateMCPServerKeepsTheCredential(t *testing.T) {
	mock := NewMockToolsetHandler()
	stored := testMCPServer()
	text, isErr := callToolWithMock(t, mock, "update_mcp_server", map[string]any{"server_id": testMCPServerID, "display_name": "Weather 2"})
	if isErr {
		t.Fatalf("update_mcp_server: %s", text)
	}
	in := lastCall(mock, "UpdateMCPServer")[1].(repositories.MCPServerInput)
	if in.DisplayName != "Weather 2" || in.Upstream.URL != stored.Upstream.URL || string(in.Tools) != string(stored.Tools) {
		t.Errorf("fields other than the display name changed: %+v", in)
	}
	a := in.Upstream.Auth
	if a == nil || a.Type != "api-key" || a.Header != "Authorization" || a.SecretID == nil || a.Value != nil {
		t.Errorf("stored credential not kept: %+v", a)
	}
	if len(mock.calls["FetchMCPServerInfo"]) != 0 {
		t.Error("an update that kept the URL probed the server")
	}
	if strings.Contains(text, "sk-must-never") {
		t.Errorf("result discloses a credential: %s", text)
	}
}

// The stored credential would follow a new URL, so the URL of a server holding one is not changed here.
func TestUpdateMCPServerRefusesToMoveACredential(t *testing.T) {
	mock := NewMockToolsetHandler()
	text, isErr := callToolWithMock(t, mock, "update_mcp_server", map[string]any{"server_id": testMCPServerID, "url": testMCPServerURL})
	if !isErr || !strings.Contains(text, "console") {
		t.Errorf("moved a credentialed server: %s", text)
	}
	if len(mock.calls["UpdateMCPServer"])+len(mock.calls["FetchMCPServerInfo"]) != 0 {
		t.Errorf("the service was called: %v", mock.calls)
	}
}

// A server without a credential can move: the new URL is probed and what it offers replaces the stored lists.
func TestUpdateMCPServerNewURLRefreshes(t *testing.T) {
	mock := NewMockToolsetHandler()
	open := testMCPServer()
	open.Upstream = models.MCPServerUpstream{URL: "https://old.example.com/mcp"}
	open.ProjectName = testProjectName
	mock.mcpServer = open
	text, isErr := callToolWithMock(t, mock, "update_mcp_server", map[string]any{"server_id": testMCPServerID, "url": testMCPServerURL})
	if isErr {
		t.Fatalf("update_mcp_server: %s", text)
	}
	if got := lastCall(mock, "FetchMCPServerInfo"); got == nil || got[1] != testMCPServerURL {
		t.Fatalf("the new URL was not probed: %v", got)
	}
	in := lastCall(mock, "UpdateMCPServer")[1].(repositories.MCPServerInput)
	if in.Upstream.URL != testMCPServerURL || in.Upstream.Auth != nil || in.Project != testProjectName {
		t.Errorf("got %+v", in)
	}
	if !strings.Contains(string(in.Tools), `"search"`) || strings.Contains(string(in.Tools), "forecast") || len(in.ServerInfo) == 0 {
		t.Errorf("tools not refreshed: %s", in.Tools)
	}
	// The same URL again is no move: nothing is probed.
	mock = NewMockToolsetHandler()
	if text, isErr := callToolWithMock(t, mock, "update_mcp_server", map[string]any{"server_id": testMCPServerID, "url": testMCPServer().Upstream.URL}); isErr && !strings.Contains(text, "credentials") {
		t.Errorf("unexpected failure: %s", text)
	}
}

// A probe whose tools list got no answer says so, instead of passing for a server with no tools, and the current URL
// can be given again to ask once more. A server with a stored credential is not asked: the probe sends none.
func TestMCPServerToolsListNotAnswered(t *testing.T) {
	unanswered := testMCPServerInfo()
	unanswered.Tools, unanswered.Listed.Tools = nil, false
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"fetch_mcp_server_info", map[string]any{"url": testMCPServerURL}},
		{"create_mcp_server", map[string]any{"server_id": "docs", "display_name": "Docs", "url": testMCPServerURL}},
	} {
		mock := NewMockToolsetHandler()
		mock.mcpServerInfo = unanswered
		text, isErr := callToolWithMock(t, mock, tc.tool, tc.args)
		if isErr || !strings.Contains(text, "did not answer its tools list") {
			t.Errorf("%s: %s", tc.tool, text)
		}
	}
	if text, _ := callTool(t, "fetch_mcp_server_info", map[string]any{"url": testMCPServerURL}); !strings.Contains(text, `"tools_listed":true`) || strings.Contains(text, "did not answer") {
		t.Errorf("an answered list: %s", text)
	}

	open := testMCPServer()
	open.Upstream = models.MCPServerUpstream{URL: testMCPServerURL}
	mock := NewMockToolsetHandler()
	mock.mcpServer = open
	if text, isErr := callToolWithMock(t, mock, "update_mcp_server", map[string]any{"server_id": testMCPServerID, "url": testMCPServerURL}); isErr {
		t.Fatalf("update_mcp_server: %s", text)
	}
	if got := lastCall(mock, "FetchMCPServerInfo"); got == nil || got[1] != testMCPServerURL {
		t.Errorf("the current URL was not asked again: %v", got)
	}

	mock = NewMockToolsetHandler()
	withCredential := testMCPServer()
	withCredential.Upstream.URL = testMCPServerURL
	mock.mcpServer = withCredential
	if text, isErr := callToolWithMock(t, mock, "update_mcp_server", map[string]any{"server_id": testMCPServerID, "url": testMCPServerURL}); isErr {
		t.Fatalf("update_mcp_server: %s", text)
	}
	if len(mock.calls["FetchMCPServerInfo"]) != 0 {
		t.Error("a server with a stored credential was probed without it")
	}
}

// An update is built from what was read, so it carries that revision, and a change since is refused for a retry.
func TestUpdatesCarryTheRevisionRead(t *testing.T) {
	stamp := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	server := testMCPServer()
	server.UpdatedAt = stamp
	mock := NewMockToolsetHandler()
	mock.mcpServer = server
	if text, isErr := callToolWithMock(t, mock, "update_mcp_server", map[string]any{"server_id": testMCPServerID, "display_name": "x"}); isErr {
		t.Fatalf("update_mcp_server: %s", text)
	}
	if in := lastCall(mock, "UpdateMCPServer")[1].(repositories.MCPServerInput); !in.ExpectedUpdatedAt.Equal(stamp) {
		t.Errorf("update_mcp_server sent revision %v, want %v", in.ExpectedUpdatedAt, stamp)
	}

	provider := testLLMProvider()
	provider.UpdatedAt = stamp
	mock = NewMockToolsetHandler()
	mock.llmProvider = provider
	if text, isErr := callToolWithMock(t, mock, "update_llm_provider", map[string]any{"provider_id": testProviderID, "description": "x"}); isErr {
		t.Fatalf("update_llm_provider: %s", text)
	}
	if in := lastCall(mock, "UpdateLLMProvider")[1].(repositories.LLMProviderInput); !in.ExpectedUpdatedAt.Equal(stamp) {
		t.Errorf("update_llm_provider sent revision %v, want %v", in.ExpectedUpdatedAt, stamp)
	}

	mock = NewMockToolsetHandler()
	mock.errs["UpdateLLMProvider"] = utils.ErrStaleUpdate
	if text, isErr := callToolWithMock(t, mock, "update_llm_provider", map[string]any{"provider_id": testProviderID, "description": "x"}); !isErr || !strings.Contains(text, "Call the tool again") {
		t.Errorf("stale update: %s", text)
	}
}

// A URL that does not parse is refused without quoting it, so a credential in it reaches no result or record.
func TestMCPServerToolsRefuseMalformedURLsUnquoted(t *testing.T) {
	const malformed = "https://user:hunter2@docs.example.com/%zz"
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"fetch_mcp_server_info", map[string]any{"url": malformed}},
		{"create_mcp_server", map[string]any{"server_id": "docs", "display_name": "Docs", "url": malformed}},
		{"update_mcp_server", map[string]any{"server_id": testMCPServerID, "url": malformed}},
	} {
		mock := NewMockToolsetHandler()
		text, isErr := callToolWithMock(t, mock, tc.tool, tc.args)
		if !isErr || strings.Contains(text, "hunter2") || !strings.Contains(text, "http(s) URL") {
			t.Errorf("%s: %s", tc.tool, text)
		}
		if len(mock.calls["FetchMCPServerInfo"]) != 0 {
			t.Errorf("%s probed a malformed URL", tc.tool)
		}
	}
}

func TestUpdateMCPServerValidationAndErrors(t *testing.T) {
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"server_id": " "}, "list_mcp_servers"},
		{map[string]any{"server_id": testMCPServerID}, "give display_name"},
		{map[string]any{"server_id": testMCPServerID, "display_name": " "}, "cannot be empty"},
		{map[string]any{"server_id": "missing", "display_name": "x"}, "list_mcp_servers"},
	} {
		text, isErr := callTool(t, "update_mcp_server", tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("update_mcp_server %v: %s", tc.args, text)
		}
	}
	mock := NewMockToolsetHandler()
	mock.errs["UpdateMCPServer"] = utils.ErrManagedFieldLocked
	text, isErr := callToolWithMock(t, mock, "update_mcp_server", map[string]any{"server_id": testMCPServerID, "display_name": "x"})
	if !isErr || !strings.Contains(text, "module manages") {
		t.Errorf("managed server: %s", text)
	}
}

func TestDeleteMCPServer(t *testing.T) {
	text, isErr := callTool(t, "delete_mcp_server", map[string]any{"server_id": testMCPServerID})
	if isErr || !strings.Contains(text, `"deleted":true`) {
		t.Errorf("delete_mcp_server: %s", text)
	}
	mock := NewMockToolsetHandler()
	mock.errs["DeleteMCPServer"] = utils.ErrMCPServerNotFound
	text, isErr = callToolWithMock(t, mock, "delete_mcp_server", map[string]any{"server_id": "gone"})
	if !isErr || !strings.Contains(text, "list_mcp_servers") {
		t.Errorf("unknown server: %s", text)
	}
	text, isErr = callTool(t, "delete_mcp_server", map[string]any{"server_id": ""})
	if !isErr || !strings.Contains(text, "server_id is required") {
		t.Errorf("blank server id: %s", text)
	}
}

// get_agent returns what a model uses about an agent and nothing that could be a secret.
func TestGetAgentReturnsNoSecret(t *testing.T) {
	mock := NewMockToolsetHandler()
	on := true
	mock.agent = &models.AgentResponse{
		Name: testAgentName, DisplayName: "Support", ProjectName: testProjectName, Status: "Running",
		CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Provisioning: models.Provisioning{Type: string(utils.InternalAgent), Repository: models.Repository{
			Url: "https://user:sk-must-never-be-returned@github.com/acme/agent.git", Branch: "main", AppPath: "/svc",
			SecretRef: "git-secret-ref-must-never-be-returned",
		}},
		Type:      models.AgentType{Type: "agent-api", Language: "python"},
		Labels:    map[string]string{"team": "support"},
		CreatedBy: &models.AgentCreatedBy{ID: "sub-123", Display: "alice"},
		Identity:  &models.AgentIdentity{Source: "trusted-idp", Issuer: "https://idp.example.com"},
		Configurations: &models.Configurations{
			EnableAutoInstrumentation: &on,
			Env:                       []models.EnvVars{{Key: "OPENAI_API_KEY", Value: "sk-must-never-be-returned", IsSensitive: true}},
		},
	}
	text, isErr := callToolWithMock(t, mock, "get_agent", map[string]any{"project_name": testProjectName, "agent_name": testAgentName})
	if isErr {
		t.Fatalf("get_agent: %s", text)
	}
	for _, want := range []string{
		`"status":"Running"`, `"type":"internal"`, `"url":"https://github.com/acme/agent.git"`, `"branch":"main"`,
		`"language":"python"`, `"team":"support"`, `"created_by":"alice"`, `"identity_source":"trusted-idp"`, `"auto_instrumentation":true`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %s: %s", want, text)
		}
	}
	for _, leak := range []string{"sk-must-never", "secret-ref", "OPENAI_API_KEY", "sub-123"} {
		if strings.Contains(text, leak) {
			t.Errorf("result discloses %s: %s", leak, text)
		}
	}
}

func TestAgentLifecycleToolErrors(t *testing.T) {
	for _, tc := range []struct {
		tool   string
		args   map[string]any
		method string
		err    error
		want   string
	}{
		{"get_agent", map[string]any{"project_name": testProjectName, "agent_name": "x"}, "GetAgent", utils.ErrAgentNotFound, "list_agents"},
		{"get_agent", map[string]any{"project_name": " ", "agent_name": "x"}, "", nil, "list_projects"},
		{"get_agent", map[string]any{"project_name": testProjectName, "agent_name": " "}, "", nil, "agent_name is required"},
		{"update_agent", map[string]any{"project_name": testProjectName, "agent_name": "x"}, "", nil, "give display_name"},
		{"update_agent", map[string]any{"project_name": testProjectName, "agent_name": "x", "display_name": " "}, "", nil, "display name"},
		{"update_agent", map[string]any{"project_name": testProjectName, "agent_name": "x", "labels": map[string]any{"-bad-": "v"}}, "", nil, "abel"},
		{"update_agent", map[string]any{"project_name": "gone", "agent_name": "x", "description": "d"}, "GetAgent", utils.ErrProjectNotFound, "list_projects"},
		{"update_agent", map[string]any{"project_name": testProjectName, "agent_name": "x", "description": "d"}, "UpdateAgentBasicInfo", utils.ErrAgentNotFound, "list_agents"},
		{"delete_agent", map[string]any{"project_name": testProjectName, "agent_name": "x"}, "DeleteAgent", utils.ErrProjectNotFound, "list_projects"},
		{"delete_agent", map[string]any{"project_name": testProjectName, "agent_name": ""}, "", nil, "agent_name is required"},
	} {
		mock := NewMockToolsetHandler()
		if tc.method != "" {
			mock.errs[tc.method] = tc.err
		}
		text, isErr := callToolWithMock(t, mock, tc.tool, tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%s %v: got %s, want it to mention %q", tc.tool, tc.args, text, tc.want)
		}
	}
}

// update_agent keeps what it is not asked to change, and nil labels keep the stored set.
func TestUpdateAgentKeepsUnrequestedFields(t *testing.T) {
	mock := NewMockToolsetHandler()
	mock.agent = &models.AgentResponse{Name: testAgentName, DisplayName: "Stored", Description: "stored description"}
	text, isErr := callToolWithMock(t, mock, "update_agent", map[string]any{
		"project_name": testProjectName, "agent_name": testAgentName, "description": "",
	})
	if isErr {
		t.Fatalf("update_agent: %s", text)
	}
	req := lastCall(mock, "UpdateAgentBasicInfo")[3].(*apiv1.UpdateAgentBasicInfoRequest)
	if req.DisplayName != "Stored" || req.Description != "" || req.Labels != nil {
		t.Errorf("got %+v", req)
	}
	if !strings.Contains(text, `"display_name":"Stored"`) {
		t.Errorf("result: %s", text)
	}
}

func TestProjectLifecycleTools(t *testing.T) {
	text, isErr := callTool(t, "get_project", map[string]any{"project_name": testProjectName})
	if isErr || !strings.Contains(text, `"displayName":"Stored Project"`) {
		t.Errorf("get_project: %s", text)
	}
	text, isErr = callTool(t, "update_project", map[string]any{"project_name": testProjectName, "display_name": "Renamed"})
	if isErr || !strings.Contains(text, `"displayName":"Renamed"`) {
		t.Errorf("update_project: %s", text)
	}
	text, isErr = callTool(t, "delete_project", map[string]any{"project_name": testProjectName})
	if isErr || !strings.Contains(text, `"deleted":true`) {
		t.Errorf("delete_project: %s", text)
	}
}

// update_project sends no description when it is not asked to change one.
func TestUpdateProjectKeepsTheDescription(t *testing.T) {
	mock := NewMockToolsetHandler()
	if text, isErr := callToolWithMock(t, mock, "update_project", map[string]any{"project_name": testProjectName, "display_name": "Renamed"}); isErr {
		t.Fatalf("update_project: %s", text)
	}
	req := lastCall(mock, "UpdateProject")[2].(apiv1.UpdateProjectRequest)
	if req.DisplayName != "Renamed" || req.Description != nil {
		t.Errorf("got %+v", req)
	}
}

func TestProjectLifecycleToolErrors(t *testing.T) {
	for _, tc := range []struct {
		tool   string
		args   map[string]any
		method string
		err    error
		want   string
	}{
		{"get_project", map[string]any{"project_name": ""}, "", nil, "list_projects"},
		{"get_project", map[string]any{"project_name": "gone"}, "GetProject", utils.ErrProjectNotFound, "list_projects"},
		{"update_project", map[string]any{"project_name": testProjectName}, "", nil, "give display_name"},
		{"update_project", map[string]any{"project_name": testProjectName, "display_name": " "}, "", nil, "display name"},
		{"update_project", map[string]any{"project_name": "gone", "display_name": "x"}, "GetProject", utils.ErrProjectNotFound, "list_projects"},
		{"update_project", map[string]any{"project_name": testProjectName, "display_name": "x"}, "UpdateProject", errors.New("boom"), "failed on the server"},
		{"update_project", map[string]any{"project_name": testProjectName, "display_name": "x"}, "UpdateProject", httpx.NewInvalidInputError("Invalid display name", "too long"), "too long"},
		{"delete_project", map[string]any{"project_name": testProjectName}, "DeleteProject", utils.ErrProjectHasAssociatedAgents, "delete_agent"},
		{"delete_project", map[string]any{"project_name": " "}, "", nil, "list_projects"},
	} {
		mock := NewMockToolsetHandler()
		if tc.method != "" {
			mock.errs[tc.method] = tc.err
		}
		text, isErr := callToolWithMock(t, mock, tc.tool, tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%s %v: got %s, want it to mention %q", tc.tool, tc.args, text, tc.want)
		}
	}
}

// create_mcp_server trims the description and creates an organization-level server when no project is given.
func TestCreateMCPServerResult(t *testing.T) {
	mock := NewMockToolsetHandler()
	text, isErr := callToolWithMock(t, mock, "create_mcp_server", map[string]any{
		"server_id": "docs", "display_name": "Docs", "url": testMCPServerURL, "description": "  Product docs  ",
	})
	if isErr || !strings.Contains(text, `"id":"docs"`) || !strings.Contains(text, `"tool_count":1`) {
		t.Fatalf("create_mcp_server: %s", text)
	}
	in := lastCall(mock, "CreateMCPServer")[1].(repositories.MCPServerInput)
	if in.Description != "Product docs" || in.Project != "" {
		t.Errorf("got %+v", in)
	}
}
