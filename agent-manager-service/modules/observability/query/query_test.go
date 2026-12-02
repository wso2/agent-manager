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
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// console is the origin the tests allow.
const console = "http://localhost:3000"

// testServer holds two organizations whose project and agent share their
// names and IDs, and a second agent in the first: one trace each.
func testServer(t *testing.T) (*Server, querytest.Signer, *bytes.Buffer) {
	t.Helper()
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, tr := range []struct {
		org, agent, trace string
	}{{"acme", "bot", "acme-bot"}, {"acme", "pal", "acme-pal"}, {"other", "bot", "other-bot"}} {
		s := store.Scope{
			OrgID: tr.org + "-id", ProjectID: "shop-id", AgentID: tr.agent + "-id",
			Names: store.Names{Org: tr.org, Project: "shop", Agent: tr.agent},
		}
		traces.Add(s, store.Trace{TraceID: tr.trace, StartTime: at}, store.SpanDetails{SpanID: tr.trace + "-span", StartTime: at})
	}
	var logs bytes.Buffer
	srv := NewServer(traces, keys, []string{console}, slog.New(slog.NewJSONHandler(&logs, nil)))
	srv.now = func() time.Time { return testNow }
	return srv, core, &logs
}

// get sends a GET with token, if any, and headers.
func get(srv *Server, target, token string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	return w
}

// listed is the trace IDs a list response holds.
func listed(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d %s, want 200", w.Code, w.Body.String())
	}
	var resp TraceListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, tr := range resp.Traces {
		ids = append(ids, tr.TraceID)
	}
	return ids
}

func TestReadsNeedAValidReadToken(t *testing.T) {
	srv, core, _ := testServer(t)
	valid := core.Sign(t, readToken("acme", "shop", "bot"))
	for name, w := range map[string]*httptest.ResponseRecorder{
		"no token":           get(srv, "/traces?"+testWindow, ""),
		"basic auth":         get(srv, "/traces?"+testWindow, "", "Authorization", "Basic YTpi"),
		"token in the query": get(srv, "/traces?access_token="+valid+"&"+testWindow, ""),
		"token in a cookie":  get(srv, "/traces?"+testWindow, "", "Cookie", "token="+valid),
		"a heartbeat token":  get(srv, "/traces?"+testWindow, core.Sign(t, querytest.Heartbeat("acme", testNow))),
		"spans, no token":    get(srv, "/traces/acme-bot/spans?"+testWindow, ""),
		"a span, no token":   get(srv, "/traces/acme-bot/spans/acme-bot-span", ""),
	} {
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("WWW-Authenticate"), "invalid_token") {
			t.Errorf("%s: %d, %q; want 401 with a bearer challenge", name, w.Code, w.Header().Get("WWW-Authenticate"))
		}
	}
	if w := get(srv, "/traces?"+testWindow, valid); w.Code != http.StatusOK {
		t.Errorf("a valid token: %d %s", w.Code, w.Body.String())
	}
}

// TestATokenReadsOnlyItsOrganizationAndAgent: the two organizations' agents
// share names and IDs, yet each token reads only its own organization's
// agent, by list, spans or span.
func TestATokenReadsOnlyItsOrganizationAndAgent(t *testing.T) {
	srv, core, _ := testServer(t)
	acmeBot := core.Sign(t, readToken("acme", "shop", "bot"))
	otherBot := core.Sign(t, readToken("other", "shop", "bot"))
	acmePal := core.Sign(t, readToken("acme", "shop", "pal"))
	for token, want := range map[string]string{acmeBot: "acme-bot", otherBot: "other-bot", acmePal: "acme-pal"} {
		if got := listed(t, get(srv, "/traces?"+testWindow, token)); !slices.Equal(got, []string{want}) {
			t.Errorf("listed %v, want only %s", got, want)
		}
	}
	for name, w := range map[string]*httptest.ResponseRecorder{
		"org A's token, org B's span":     get(srv, "/traces/other-bot/spans/other-bot-span", acmeBot),
		"agent A's token, agent B's span": get(srv, "/traces/acme-pal/spans/acme-pal-span", acmeBot),
	} {
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", name, w.Code)
		}
	}
	var spans SpanListResponse
	w := get(srv, "/traces/other-bot/spans?"+testWindow, acmeBot)
	if err := json.Unmarshal(w.Body.Bytes(), &spans); err != nil || w.Code != http.StatusOK || len(spans.Spans) != 0 {
		t.Errorf("org A's token listing org B's spans: %d %s, want none", w.Code, w.Body.String())
	}
	if w := get(srv, "/traces/acme-bot/spans/acme-bot-span", acmeBot); w.Code != http.StatusOK {
		t.Errorf("its own span: %d %s", w.Code, w.Body.String())
	}
}

func TestScopeParametersMustMatchTheTokens(t *testing.T) {
	srv, core, _ := testServer(t)
	token := core.Sign(t, readToken("acme", "shop", "bot"))
	withEnv := readToken("acme", "shop", "bot")
	withEnv.Extra[obsproto.ClaimEnvironmentID], withEnv.Extra[obsproto.ClaimEnvironment] = "dev-id", "dev"
	envToken := core.Sign(t, withEnv)
	for _, tc := range []struct {
		target, token string
		want          int
	}{
		{"/traces?organization=acme&project=shop&agent=bot&" + testWindow, token, http.StatusOK},
		{"/traces?organization=other&" + testWindow, token, http.StatusForbidden},
		{"/traces?project=mall&" + testWindow, token, http.StatusForbidden},
		{"/traces?agent=pal&" + testWindow, token, http.StatusForbidden},
		{"/traces?project=&" + testWindow, token, http.StatusForbidden},
		{"/traces?environment=dev&" + testWindow, token, http.StatusForbidden},
		{"/traces?environment=dev&" + testWindow, envToken, http.StatusOK},
		{"/traces?environment=prod&" + testWindow, envToken, http.StatusForbidden},
		{"/traces/export?agent=pal&" + testWindow, token, http.StatusForbidden},
		{"/traces/acme-bot/spans?agent=pal&" + testWindow, token, http.StatusForbidden},
		{"/traces/acme-bot/spans/acme-bot-span?project=mall", token, http.StatusForbidden},
	} {
		if w := get(srv, tc.target, tc.token); w.Code != tc.want {
			t.Errorf("%s = %d %s, want %d", tc.target, w.Code, w.Body.String(), tc.want)
		}
	}
}

func TestCORSAllowsOnlyTheConsole(t *testing.T) {
	srv, core, _ := testServer(t)
	token := core.Sign(t, readToken("acme", "shop", "bot"))
	w := get(srv, "/traces?"+testWindow, token, "Origin", console)
	if w.Header().Get("Access-Control-Allow-Origin") != console || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("console origin: %v", w.Header())
	}
	if !slices.Contains(w.Header().Values("Vary"), "Origin") {
		t.Errorf("Vary = %v, want Origin", w.Header().Values("Vary"))
	}
	if w := get(srv, "/traces?"+testWindow, token, "Origin", "https://evil.example"); w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("another origin got %q", w.Header().Get("Access-Control-Allow-Origin"))
	}
	preflight := func(origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodOptions, "/traces", nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("Access-Control-Request-Method", "GET")
		r.Header.Set("Access-Control-Request-Headers", "authorization,content-type")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w
	}
	w = preflight(console)
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Headers") != "Authorization, Content-Type" ||
		w.Header().Get("Access-Control-Allow-Methods") != "GET" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("console preflight: %d %v", w.Code, w.Header())
	}
	if w := preflight("https://evil.example"); w.Code != http.StatusForbidden || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("another origin's preflight: %d %v, want 403 with no CORS headers", w.Code, w.Header())
	}
}

func TestHealthzNeedsNoTokenAndIsNotLogged(t *testing.T) {
	srv, _, logs := testServer(t)
	if w := get(srv, "/healthz", ""); w.Code != http.StatusOK || w.Body.String() != "ok\n" {
		t.Errorf("/healthz = %d %q", w.Code, w.Body.String())
	}
	if logs.Len() != 0 {
		t.Errorf("/healthz was logged: %s", logs.String())
	}
}

// TestAccessLogHoldsNoTokenOrQuery: one line per request, with the route
// pattern and the token's organization and agent, never the token, its
// reader, a header or the query string.
func TestAccessLogHoldsNoTokenOrQuery(t *testing.T) {
	srv, core, logs := testServer(t)
	c := readToken("acme", "shop", "bot")
	c.Subject = obsproto.UserSubject("jane@example.com")
	token := core.Sign(t, c)
	get(srv, "/traces/acme-bot/spans?agent=bot&"+testWindow, token, "Origin", console)
	get(srv, "/traces?access_token="+token, "")
	out := logs.String()
	for _, leak := range []string{token, "jane@example.com", "startTime", "access_token", "Bearer", console} {
		if strings.Contains(out, leak) {
			t.Errorf("the access log holds %q:\n%s", leak, out)
		}
	}
	var line map[string]any
	if err := json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &line); err != nil {
		t.Fatal(err)
	}
	if line["route"] != "GET /traces/{traceId}/spans" || line["org"] != "acme-id" || line["agent"] != "bot-id" || line["status"] != float64(200) {
		t.Errorf("access log line = %v", line)
	}
}

// TestACursorPagesOnlyItsOwnScope: a cursor pages the list it came from; one
// from another organization's or agent's list, or not a cursor at all, is a 400.
func TestACursorPagesOnlyItsOwnScope(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, sc := range []struct{ org, agent string }{{"acme", "bot"}, {"acme", "pal"}, {"other", "bot"}} {
		s := store.Scope{
			OrgID: sc.org + "-id", ProjectID: "shop-id", AgentID: sc.agent + "-id",
			Names: store.Names{Org: sc.org, Project: "shop", Agent: sc.agent},
		}
		for i := range 2 {
			id := sc.org + "-" + sc.agent + "-" + strconv.Itoa(i)
			traces.Add(s, store.Trace{TraceID: id, StartTime: at.Add(time.Duration(i) * time.Second)})
		}
	}
	srv := NewServer(traces, keys, nil, slog.New(slog.DiscardHandler))
	srv.now = func() time.Time { return testNow }
	tokens := map[string]string{}
	for _, name := range []string{"acme/bot", "acme/pal", "other/bot"} {
		org, agent, _ := strings.Cut(name, "/")
		tokens[name] = core.Sign(t, readToken(org, "shop", agent))
	}
	cursorOf := func(token string) string {
		w := get(srv, "/traces?limit=1&"+testWindow, token)
		var resp TraceListResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Pagination.NextCursor == "" {
			t.Fatalf("first page = %d %s, want a cursor", w.Code, w.Body.String())
		}
		return resp.Pagination.NextCursor
	}
	acme := cursorOf(tokens["acme/bot"])
	if got := listed(t, get(srv, "/traces?limit=1&cursor="+url.QueryEscape(acme)+"&"+testWindow, tokens["acme/bot"])); !slices.Equal(got, []string{"acme-bot-0"}) {
		t.Errorf("own cursor listed %v, want acme-bot-0", got)
	}
	for name, c := range map[string]struct{ cursor, token string }{
		"org A's cursor, org B's token":     {acme, tokens["other/bot"]},
		"org B's cursor, org A's token":     {cursorOf(tokens["other/bot"]), tokens["acme/bot"]},
		"agent A's cursor, agent B's token": {acme, tokens["acme/pal"]},
		"not a cursor":                      {"not-a-cursor", tokens["acme/bot"]},
	} {
		w := get(srv, "/traces?limit=1&cursor="+url.QueryEscape(c.cursor)+"&"+testWindow, c.token)
		var body ErrorResponse
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != http.StatusBadRequest || body.Message != "invalid cursor" {
			t.Errorf("%s: %d %q, want 400 invalid cursor", name, w.Code, body.Message)
		}
	}
}

func TestCheckOrigins(t *testing.T) {
	if err := CheckOrigins([]string{"http://localhost:3000", "https://console.example.com"}); err != nil {
		t.Errorf("valid origins: %v", err)
	}
	for _, o := range []string{"*", "localhost:3000", "http://localhost:3000/", "http://a@localhost", "https://x.example/path", "ftp://x.example"} {
		if err := CheckOrigins([]string{o}); err == nil {
			t.Errorf("%q: accepted", o)
		}
	}
}

// traceFilterParams are the filters parseTraceFilters reads.
var traceFilterParams = []string{
	"status", "minDurationMs", "minTokens", "minSpanCount", "model",
	"conversationId", "tool", "toolError", "mcpServer", "missing",
}

// TestOpenAPIDescribesTheRoutes: the document has exactly the served routes,
// each a GET that takes the scope parameters; the list and export take the
// filters, and only the list a cursor.
func TestOpenAPIDescribesTheRoutes(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Ref  string `yaml:"$ref"`
				Name string `yaml:"name"`
			} `yaml:"parameters"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(OpenAPI(), &doc); err != nil {
		t.Fatal(err)
	}
	var documented []string
	for path, ops := range doc.Paths {
		documented = append(documented, path)
		for method, op := range ops {
			if method != "get" {
				t.Errorf("%s %s: only GET is served", method, path)
			}
			var refs []string
			for _, p := range op.Parameters {
				refs = append(refs, p.Ref)
				if p.Name == "cursor" && path != "/traces" {
					t.Errorf("GET %s documents a cursor it refuses", path)
				}
			}
			want := []string{"organization", "project", "agent", "environment"}
			if path == "/traces" || path == "/traces/export" {
				want = append(want, traceFilterParams...)
			}
			for _, p := range want {
				if !slices.Contains(refs, "#/components/parameters/"+p) {
					t.Errorf("GET %s doesn't document %s", path, p)
				}
			}
		}
	}
	served := slices.Collect(maps.Keys(handlers{}.routes()))
	slices.Sort(documented)
	slices.Sort(served)
	if !slices.Equal(documented, served) {
		t.Errorf("documented %v, served %v", documented, served)
	}
}
