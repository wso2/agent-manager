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

package query

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// publicURL and signInServer are the MCP settings the tests serve with.
const (
	publicURL    = "https://obs.example.com"
	signInServer = "https://idp.example.com"
)

// mcpTestServer is the test server with its MCP tools, whose names a fake
// amp-api finds, served over HTTP.
func mcpTestServer(t *testing.T, authorizationServer string) (*Server, string, querytest.Signer, *fakeLookups, *bytes.Buffer) {
	t.Helper()
	srv, core, logs := testServer(t)
	amp := newFakeLookups()
	srv.ServeMCP(amp.names, publicURL, authorizationServer)
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	return srv, hs.URL, core, amp, logs
}

// mcpUser is a token of a user of org who may read traces, projects and agents.
func mcpUser(t *testing.T, s querytest.Signer, org string) string {
	t.Helper()
	return s.Sign(t, with(querytest.User(org, testNow), "scope", projectRead+" "+agentRead+" amp:observability:trace:read"))
}

// bearerToken adds a bearer token to each request.
type bearerToken string

func (b bearerToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

// callTool calls a tool at base/mcp with token, as an MCP client does.
func callTool(t *testing.T, base, token, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: base + mcpPath, HTTPClient: &http.Client{Transport: bearerToken(token)}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = session.Close() }()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

// toolText is a tool result's first text.
func toolText(res *mcp.CallToolResult) string {
	if len(res.Content) == 0 {
		return ""
	}
	text, _ := res.Content[0].(*mcp.TextContent)
	if text == nil {
		return ""
	}
	return text.Text
}

// postMCP posts an MCP initialize to srv with headers.
func postMCP(srv *Server, headers ...string) *httptest.ResponseRecorder {
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	r := httptest.NewRequest(http.MethodPost, mcpPath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	return w
}

// toolWindow is the tests' window as tool inputs.
var toolWindow = map[string]any{"start_time": "2026-11-01T00:00:00Z", "end_time": "2026-11-02T00:00:00Z"}

// args are the agent's names and window with more.
func args(more map[string]any) map[string]any {
	a := map[string]any{"project_name": "shop", "agent_name": "bot"}
	for k, v := range toolWindow {
		a[k] = v
	}
	for k, v := range more {
		a[k] = v
	}
	return a
}

// TestMCPToolsAreTheirRoutes: each tool answers what its trace route
// answers for the same request, with the untrusted-content notice.
func TestMCPToolsAreTheirRoutes(t *testing.T) {
	srv, base, core, _, _ := mcpTestServer(t, "")
	token := mcpUser(t, core, "acme")
	for _, c := range []struct {
		tool   string
		args   map[string]any
		target string
	}{
		{"list_traces", args(nil), apiPrefix + "/traces?" + bot + "&" + testWindow},
		{
			"list_traces", args(map[string]any{"status": "ok", "missing": []string{"conversation_id"}, "limit": 5, "min_span_count": 1}),
			apiPrefix + "/traces?" + bot + "&" + testWindow + "&status=ok&missing=conversationId&limit=5&minSpanCount=1",
		},
		{"get_traces", args(nil), apiPrefix + "/traces/export?" + bot + "&" + testWindow},
		{"get_trace_details", args(map[string]any{"trace_id": "acme-bot"}), apiPrefix + "/traces/acme-bot/spans?" + bot + "&" + testWindow + "&limit=1000"},
		{
			"get_span_details",
			map[string]any{"project_name": "shop", "agent_name": "bot", "trace_id": "acme-bot", "span_id": "acme-bot-span"},
			apiPrefix + "/traces/acme-bot/spans/acme-bot-span?" + bot,
		},
	} {
		rest := get(srv, c.target, token)
		if rest.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", c.target, rest.Code, rest.Body.String())
		}
		var want any
		if err := json.Unmarshal(rest.Body.Bytes(), &want); err != nil {
			t.Fatal(err)
		}
		res := callTool(t, base, token, c.tool, c.args)
		if res.IsError {
			t.Fatalf("%s: tool error %s", c.tool, toolText(res))
		}
		var got any
		if err := json.Unmarshal([]byte(toolText(res)), &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %s, want %s's %s", c.tool, toolText(res), c.target, rest.Body.String())
		}
		if res.StructuredContent != nil {
			t.Errorf("%s sends its result twice", c.tool)
		}
		if notice, _ := res.Content[len(res.Content)-1].(*mcp.TextContent); notice == nil || notice.Text != untrustedNotice {
			t.Errorf("%s: the last content is not the untrusted-content notice", c.tool)
		}
	}
}

// TestMCPNeedsAUserToken: /mcp refuses no token, an agent's or a
// heartbeat's, and a user's who may not read traces, as the trace routes do,
// pointing at the metadata only when there is a sign-in server to name.
func TestMCPNeedsAUserToken(t *testing.T) {
	srv, _, core, amp, _ := mcpTestServer(t, signInServer)
	metadata := `resource_metadata="` + publicURL + metadataPath + `"`
	for name, token := range map[string]string{
		"no token":  "",
		"agent key": core.Sign(t, querytest.AgentKey("acme", "shop", "bot", testNow)),
		"heartbeat": core.Sign(t, querytest.Heartbeat("acme", testNow)),
	} {
		w := postMCP(srv, "Authorization", "Bearer "+token)
		if got := w.Header().Get("WWW-Authenticate"); w.Code != http.StatusUnauthorized || !strings.Contains(got, "invalid_token") || !strings.Contains(got, metadata) {
			t.Errorf("%s = %d %q, want 401 pointing at the metadata", name, w.Code, got)
		}
	}
	// A token that may read monitors but not traces is refused too.
	for _, scope := range []string{"amp:agent:read", obsproto.UserMonitorReadScope} {
		w := postMCP(srv, "Authorization", "Bearer "+core.Sign(t, with(querytest.User("acme", testNow), "scope", scope)))
		if got := w.Header().Get("WWW-Authenticate"); w.Code != http.StatusForbidden || !strings.Contains(got, "insufficient_scope") {
			t.Errorf("%s only = %d %q, want 403", scope, w.Code, got)
		}
	}
	if amp.lookups() != 0 {
		t.Errorf("%d names lookups for refused requests, want none", amp.lookups())
	}

	plain, _, _, _, _ := mcpTestServer(t, "")
	if got := postMCP(plain).Header().Get("WWW-Authenticate"); strings.Contains(got, "resource_metadata") {
		t.Errorf("without a sign-in server the 401 says %q, want no metadata", got)
	}
}

// TestMCPReadsOnlyTheTokensOrganization: the names are looked up in the
// token's organization, and another organization's trace is not returned.
func TestMCPReadsOnlyTheTokensOrganization(t *testing.T) {
	_, base, core, amp, _ := mcpTestServer(t, "")
	token := mcpUser(t, core, "other")

	res := callTool(t, base, token, "list_traces", args(nil))
	var list TraceListResponse
	if err := json.Unmarshal([]byte(toolText(res)), &list); err != nil || len(list.Traces) != 1 || list.Traces[0].TraceID != "other-bot" {
		t.Errorf("list_traces = %s, want only other-bot", toolText(res))
	}
	for _, ask := range amp.asked {
		if ask.OrgID != "other-id" {
			t.Errorf("a lookup asked in %q, want the token's organization", ask.OrgID)
		}
	}
	res = callTool(t, base, token, "get_span_details",
		map[string]any{"project_name": "shop", "agent_name": "bot", "trace_id": "acme-bot", "span_id": "acme-bot-span"})
	if !res.IsError || !strings.Contains(toolText(res), "not found") {
		t.Errorf("another organization's span = %v %s, want not found", res.IsError, toolText(res))
	}
}

// TestMCPUnknownNamesAreAToolError: names the organization doesn't have
// give a tool error that names them.
func TestMCPUnknownNamesAreAToolError(t *testing.T) {
	_, base, core, _, _ := mcpTestServer(t, "")
	res := callTool(t, base, mcpUser(t, core, "acme"), "list_traces", map[string]any{"project_name": "shop", "agent_name": "nobody"})
	if !res.IsError || !strings.Contains(toolText(res), `no agent "nobody" in a project "shop"`) {
		t.Errorf("unknown agent = %v %s, want a tool error naming it", res.IsError, toolText(res))
	}
}

// TestMCPNamesNeedProjectAndAgentRead: a token that may read traces but not
// projects and agents gets a tool error, and no name is looked up.
func TestMCPNamesNeedProjectAndAgentRead(t *testing.T) {
	_, base, core, amp, _ := mcpTestServer(t, "")
	res := callTool(t, base, userToken(t, core, "acme"), "list_traces", args(nil))
	if !res.IsError || !strings.Contains(toolText(res), "project:read and agent:read") {
		t.Errorf("without project:read = %v %s, want a tool error naming the permissions", res.IsError, toolText(res))
	}
	if amp.lookups() != 0 {
		t.Errorf("%d names lookups, want none", amp.lookups())
	}
}

// TestMCPCapsTheRequestBody: an initialize padded past the cap is refused,
// and the same just under it is served.
func TestMCPCapsTheRequestBody(t *testing.T) {
	srv, _, core, _, _ := mcpTestServer(t, "")
	token := mcpUser(t, core, "acme")
	post := func(pad int) int {
		body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},` +
			`"clientInfo":{"name":"` + strings.Repeat("x", pad) + `","version":"1"}}}`
		r := httptest.NewRequest(http.MethodPost, mcpPath, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w.Code
	}
	if code := post(maxMCPBody - 1024); code != http.StatusOK {
		t.Errorf("a body under the cap = %d, want 200", code)
	}
	if code := post(maxMCPBody); code < http.StatusBadRequest {
		t.Errorf("a body over the cap = %d, want it refused", code)
	}
}

// TestMCPIsRefusedWhileTheModuleIsOff: /mcp answers 503 while the module is off.
func TestMCPIsRefusedWhileTheModuleIsOff(t *testing.T) {
	signer := querytest.NewSigner(t, "k1")
	module := newFakeModule()
	srv := NewServer(memory.New(), fileLogin(loadKeys(t, signer)), nil, slog.New(slog.DiscardHandler)).
		RefuseWhileOff(module).ServeMCP(newFakeLookups().names, publicURL, "")
	srv.now = func() time.Time { return testNow }
	token := "Bearer " + userToken(t, signer, "acme")

	module.turn(true)
	if w := postMCP(srv, "Authorization", token); w.Code != http.StatusServiceUnavailable {
		t.Errorf("while off = %d %s, want 503", w.Code, w.Body.String())
	}
	module.turn(false)
	if w := postMCP(srv, "Authorization", token); w.Code != http.StatusOK {
		t.Errorf("while on = %d %s, want 200", w.Code, w.Body.String())
	}
}

// TestMCPMetadata: the protected-resource metadata names the resource and
// the sign-in server, and is served only when there is one.
func TestMCPMetadata(t *testing.T) {
	srv, _, _, _, _ := mcpTestServer(t, signInServer)
	w := get(srv, metadataPath, "")
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil {
		t.Fatalf("metadata = %d %s", w.Code, w.Body.String())
	}
	want := map[string]any{
		"resource": publicURL + mcpPath, "authorization_servers": []any{signInServer},
		"bearer_methods_supported": []any{"header"}, "scopes_supported": []any{"amp:observability:trace:read", "amp:project:read", "amp:agent:read"},
	}
	for k, v := range want {
		if !reflect.DeepEqual(got[k], v) {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	plain, _, _, _, _ := mcpTestServer(t, "")
	if w := get(plain, metadataPath, ""); w.Code != http.StatusNotFound {
		t.Errorf("metadata without a sign-in server = %d, want 404", w.Code)
	}
}

// TestMCPToolCallsAreLogged: a tool call's read writes the access log line
// a read does, with its organization and agent.
func TestMCPToolCallsAreLogged(t *testing.T) {
	_, base, core, _, logs := mcpTestServer(t, "")
	callTool(t, base, mcpUser(t, core, "acme"), "list_traces", args(nil))
	var read, post bool
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var e map[string]any
		if json.Unmarshal([]byte(line), &e) != nil || e["msg"] != "observability-query: request" {
			continue
		}
		read = read || e["route"] == "GET "+apiPrefix+"/traces" && e["org"] == "acme-id" && e["agent"] == "bot-id" && e["status"] == float64(200)
		post = post || e["route"] == mcpPath && e["org"] == "acme-id"
	}
	if !read || !post {
		t.Errorf("logged the read %v and the MCP request %v, want both:\n%s", read, post, logs.String())
	}
	if strings.Contains(logs.String(), "Bearer") {
		t.Error("the log holds a token")
	}
}

// TestGetTraceDetailsSaysWhichWindowItReads: its description tells a client
// to pass the window the trace was listed in.
func TestGetTraceDetailsSaysWhichWindowItReads(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	tools{}.register(server)
	clientEnd, serverEnd := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, serverEnd, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientEnd, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "get_trace_details" {
			if !strings.Contains(tool.Description, "pass the window the trace was listed in") {
				t.Errorf("get_trace_details says nothing of its window: %q", tool.Description)
			}
			return
		}
	}
	t.Error("no get_trace_details tool")
}

// TestMCPWindowDefaults: end_time defaults to now and start_time to 24
// hours before end_time.
func TestMCPWindowDefaults(t *testing.T) {
	for _, c := range []struct {
		in         windowInput
		start, end string
	}{
		{windowInput{}, "2026-11-01T12:00:00Z", "2026-11-02T12:00:00Z"},
		{windowInput{EndTime: "2026-10-10T00:00:00Z"}, "2026-10-09T00:00:00Z", "2026-10-10T00:00:00Z"},
		{windowInput{StartTime: "2026-10-01T00:00:00Z"}, "2026-10-01T00:00:00Z", "2026-11-02T12:00:00Z"},
	} {
		q := url.Values{}
		if err := c.in.window(q, testNow); err != nil || q.Get("startTime") != c.start || q.Get("endTime") != c.end {
			t.Errorf("window %+v = %v %v, want %s to %s", c.in, q, err, c.start, c.end)
		}
	}
	if err := (windowInput{EndTime: "yesterday"}).window(url.Values{}, testNow); err == nil {
		t.Error("a bad end_time with no start_time is accepted")
	}
}

// TestMCPListPagesKeepTheirWindow: list_traces with no window gives a next
// cursor that keeps the first page's window, even as time moves on.
func TestMCPListPagesKeepTheirWindow(t *testing.T) {
	srv, core, _ := testServer(t)
	var later atomic.Bool
	srv.now = func() time.Time {
		if later.Load() {
			return testNow.Add(time.Hour)
		}
		return testNow
	}
	scope := store.Scope{OrgID: "acme-id", ProjectID: "shop-id", AgentID: "bot-id"}
	for id, at := range map[string]time.Time{"acme-bot-new": testNow.Add(-time.Hour), "acme-bot-edge": testNow.Add(30*time.Minute - defaultWindow)} {
		srv.traces.(*memory.Store).Add(scope, store.Trace{TraceID: id, StartTime: at}, store.SpanDetails{SpanID: id + "-span", StartTime: at})
	}
	srv.ServeMCP(newFakeLookups().names, publicURL, "")
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	token := mcpUser(t, core, "acme")
	page := func(more map[string]any) TraceListResponse {
		a := map[string]any{"project_name": "shop", "agent_name": "bot", "limit": 1}
		maps.Copy(a, more)
		res := callTool(t, hs.URL, token, "list_traces", a)
		var list TraceListResponse
		if res.IsError || json.Unmarshal([]byte(toolText(res)), &list) != nil {
			t.Fatalf("list_traces %v = %s", more, toolText(res))
		}
		return list
	}

	first := page(nil)
	if len(first.Traces) != 1 || first.Traces[0].TraceID != "acme-bot-new" || !strings.HasPrefix(first.Pagination.NextCursor, windowCursorTag) {
		t.Fatalf("first page = %+v, want acme-bot-new and a cursor that keeps the window", first)
	}
	later.Store(true)
	second := page(map[string]any{"cursor": first.Pagination.NextCursor})
	if len(second.Traces) != 1 || second.Traces[0].TraceID != "acme-bot-edge" {
		t.Errorf("second page an hour on = %+v, want acme-bot-edge from the first page's window", second.Traces)
	}
}
