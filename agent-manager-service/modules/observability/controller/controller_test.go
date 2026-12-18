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

package controller

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller/controllertest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// console is the origin the tests allow.
const console = "http://localhost:3000"

// testServer holds two organizations whose project and agent share their
// IDs, and a second agent in the first: one trace each.
func testServer(t *testing.T) (*Server, controllertest.Signer, *bytes.Buffer) {
	t.Helper()
	core := controllertest.NewSigner(t, "k1")
	keys := loadKeys(t, core)
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, tr := range []struct {
		org, agent, trace string
	}{{"acme", "bot", "acme-bot"}, {"acme", "pal", "acme-pal"}, {"other", "bot", "other-bot"}} {
		s := store.Scope{OrgID: tr.org + "-id", ProjectID: "shop-id", AgentID: tr.agent + "-id"}
		traces.Add(s, store.Trace{TraceID: tr.trace, StartTime: at}, store.SpanDetails{SpanID: tr.trace + "-span", StartTime: at})
	}
	var logs bytes.Buffer
	srv := NewServer(traces, fileLogin(keys), []string{console}, slog.New(slog.NewJSONHandler(&logs, nil)))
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
	for _, tr := range resp.List {
		ids = append(ids, tr.TraceID)
	}
	return ids
}

// bot and pal name the two agents of the project shop.
const (
	bot = "projectId=shop-id&agentId=bot-id"
	pal = "projectId=shop-id&agentId=pal-id"
)

// routes are a request to each trace route, for agent's trace in org.
func routes(org, agent string) map[string]string {
	ids := "projectId=shop-id&agentId=" + agent + "-id"
	return map[string]string{
		"list":   apiPrefix + "/traces?" + ids + "&" + testWindow,
		"export": apiPrefix + "/traces/export?" + ids + "&" + testWindow,
		"spans":  apiPrefix + "/traces/" + org + "-" + agent + "/spans?" + ids + "&" + testWindow,
		"span":   apiPrefix + "/traces/" + org + "-" + agent + "/spans/" + org + "-" + agent + "-span?" + ids,
	}
}

// TestReadsNeedAUserToken: every route refuses a request with no user token,
// with an agent's or heartbeat's token, or with a user's who may not read
// traces, and answers one who may.
func TestReadsNeedAUserToken(t *testing.T) {
	srv, core, _ := testServer(t)
	valid := userToken(t, core, "acme")
	for route, target := range routes("acme", "bot") {
		for name, w := range map[string]*httptest.ResponseRecorder{
			"no token":           get(srv, target, ""),
			"basic auth":         get(srv, target, "", "Authorization", "Basic YTpi"),
			"token in the query": get(srv, target+"&access_token="+valid, ""),
			"token in a cookie":  get(srv, target, "", "Cookie", "token="+valid),
			"an agent key":       get(srv, target, core.Sign(t, controllertest.AgentKey("acme", "shop", "bot", testNow))),
			"a heartbeat token":  get(srv, target, core.Sign(t, controllertest.Heartbeat("acme", testNow))),
			"an expired token":   get(srv, target, core.Sign(t, controllertest.User("acme", testNow.Add(-9*time.Hour)))),
		} {
			if w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("WWW-Authenticate"), "invalid_token") {
				t.Errorf("%s, %s: %d, %q; want 401 with a bearer challenge", route, name, w.Code, w.Header().Get("WWW-Authenticate"))
			}
		}
		// A token that may read monitors but not traces is refused too.
		for _, scope := range []string{"amp:agent:read", obsproto.UserMonitorReadScope} {
			w := get(srv, target, core.Sign(t, with(controllertest.User("acme", testNow), "scope", scope)))
			if w.Code != http.StatusForbidden || !strings.Contains(w.Header().Get("WWW-Authenticate"), "insufficient_scope") {
				t.Errorf("%s, %s only: %d, %q; want 403", route, scope, w.Code, w.Header().Get("WWW-Authenticate"))
			}
		}
		if w := get(srv, target, valid); w.Code != http.StatusOK {
			t.Errorf("%s, a valid token: %d %s", route, w.Code, w.Body.String())
		}
	}
}

// TestReadsWaitForTheFirstKeys: with no keys to check tokens with, a read is
// a 503, not a 401.
func TestReadsWaitForTheFirstKeys(t *testing.T) {
	srv, core, _ := testServer(t)
	srv.users.Keys = NewKeys()
	if w := get(srv, apiPrefix+"/traces?"+bot+"&"+testWindow, userToken(t, core, "acme")); w.Code != http.StatusServiceUnavailable {
		t.Errorf("a read before any keys: %d, want 503", w.Code)
	}
	if w := get(srv, apiPrefix+"/traces?"+bot+"&"+testWindow, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("no token before any keys: %d, want 401", w.Code)
	}
}

// TestATokenReadsOnlyItsOrganization: the two organizations' projects and
// agents share their IDs, yet a user reads only their own organization's
// traces, whatever the request says.
func TestATokenReadsOnlyItsOrganization(t *testing.T) {
	srv, core, _ := testServer(t)
	acme, other := userToken(t, core, "acme"), userToken(t, core, "other")
	for _, tc := range []struct{ token, query, want string }{
		{acme, bot, "acme-bot"},
		{acme, pal, "acme-pal"},
		{other, bot, "other-bot"},
		{acme, bot + "&organization=other&orgId=other-id&ouId=other-id", "acme-bot"},
	} {
		if got := listed(t, get(srv, apiPrefix+"/traces?"+tc.query+"&"+testWindow, tc.token)); !slices.Equal(got, []string{tc.want}) {
			t.Errorf("%s listed %v, want only %s", tc.query, got, tc.want)
		}
	}
	for _, query := range []string{pal, "projectId=mall-id&agentId=bot-id", "projectId=shop-id&agentId=nobody"} {
		if got := listed(t, get(srv, apiPrefix+"/traces?"+query+"&"+testWindow, other)); len(got) != 0 {
			t.Errorf("%s listed %v, want none", query, got)
		}
	}
	for name, w := range map[string]*httptest.ResponseRecorder{
		"another organization's span": get(srv, routes("other", "bot")["span"], acme),
		"another agent's span":        get(srv, apiPrefix+"/traces/acme-pal/spans/acme-pal-span?"+bot, acme),
	} {
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", name, w.Code)
		}
	}
	var spans SpanListResponse
	w := get(srv, routes("other", "bot")["spans"], acme)
	if err := json.Unmarshal(w.Body.Bytes(), &spans); err != nil || w.Code != http.StatusOK || len(spans.List) != 0 {
		t.Errorf("another organization's spans: %d %s, want none", w.Code, w.Body.String())
	}
	if w := get(srv, apiPrefix+"/traces/export?"+bot+"&"+testWindow, acme); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "other-bot") {
		t.Errorf("export: %d %s, want only acme's", w.Code, w.Body.String())
	}
}

// TestReadsNeedAProjectAndAgent: a request that doesn't name one project and
// agent by ID is a 400, so no query reads a whole organization.
func TestReadsNeedAProjectAndAgent(t *testing.T) {
	srv, core, _ := testServer(t)
	token := userToken(t, core, "acme")
	for _, ids := range []string{
		"", "projectId=shop-id", "agentId=bot-id", "projectId=&agentId=bot-id", "projectId=shop-id&agentId=",
		"project=shop&agent=bot", "projectId=shop-id&agentId=%20", "projectId=shop-id&agentId=" + strings.Repeat("a", 65),
		"projectId=shop-id&agentId=bot%0Aid",
	} {
		for _, path := range []string{apiPrefix + "/traces", apiPrefix + "/traces/export", apiPrefix + "/traces/acme-bot/spans", apiPrefix + "/traces/acme-bot/spans/acme-bot-span"} {
			if w := get(srv, path+"?"+ids+"&"+testWindow, token); w.Code != http.StatusBadRequest {
				t.Errorf("%s?%s = %d %s, want 400", path, ids, w.Code, w.Body.String())
			}
		}
	}
}

func TestCORSAllowsOnlyTheConsole(t *testing.T) {
	srv, core, _ := testServer(t)
	token, target := userToken(t, core, "acme"), apiPrefix+"/traces?"+bot+"&"+testWindow
	w := get(srv, target, token, "Origin", console)
	if w.Header().Get("Access-Control-Allow-Origin") != console || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("console origin: %v", w.Header())
	}
	if !slices.Contains(w.Header().Values("Vary"), "Origin") {
		t.Errorf("Vary = %v, want Origin", w.Header().Values("Vary"))
	}
	if w := get(srv, target, token, "Origin", "https://evil.example"); w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("another origin got %q", w.Header().Get("Access-Control-Allow-Origin"))
	}
	preflight := func(origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodOptions, apiPrefix+"/traces", nil)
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
// pattern and the request's organization and agent, never the token, its
// user, a header or the query string.
func TestAccessLogHoldsNoTokenOrQuery(t *testing.T) {
	srv, core, logs := testServer(t)
	token := userToken(t, core, "acme")
	refused := core.Sign(t, with(controllertest.User("acme", testNow), "scope", ""))
	get(srv, apiPrefix+"/traces/acme-bot/spans?"+bot+"&"+testWindow, token, "Origin", console)
	get(srv, apiPrefix+"/traces?access_token="+token, "")
	get(srv, apiPrefix+"/traces?projectId=shop-id&agentId="+token, token)
	get(srv, apiPrefix+"/traces?"+bot, refused)
	out := logs.String()
	for _, leak := range []string{token, refused, "jane@acme", "startTime", "access_token", "Bearer", console} {
		if strings.Contains(out, leak) {
			t.Errorf("the access log holds %q:\n%s", leak, out)
		}
	}
	var line map[string]any
	if err := json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &line); err != nil {
		t.Fatal(err)
	}
	if line["route"] != "GET "+apiPrefix+"/traces/{traceId}/spans" || line["org"] != "acme-id" || line["agent"] != "bot-id" || line["status"] != float64(200) {
		t.Errorf("access log line = %v", line)
	}
}

// TestACursorPagesOnlyItsOwnScope: a cursor pages the list it came from; one
// from another organization's or agent's list, or not a cursor at all, is a 400.
func TestACursorPagesOnlyItsOwnScope(t *testing.T) {
	core := controllertest.NewSigner(t, "k1")
	keys := loadKeys(t, core)
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, sc := range []struct{ org, agent string }{{"acme", "bot"}, {"acme", "pal"}, {"other", "bot"}} {
		s := store.Scope{OrgID: sc.org + "-id", ProjectID: "shop-id", AgentID: sc.agent + "-id"}
		for i := range 2 {
			id := sc.org + "-" + sc.agent + "-" + strconv.Itoa(i)
			traces.Add(s, store.Trace{TraceID: id, StartTime: at.Add(time.Duration(i) * time.Second)})
		}
	}
	srv := NewServer(traces, fileLogin(keys), nil, slog.New(slog.DiscardHandler))
	srv.now = func() time.Time { return testNow }
	acme, other := userToken(t, core, "acme"), userToken(t, core, "other")
	page := func(token, ids, cursor string) *httptest.ResponseRecorder {
		return get(srv, apiPrefix+"/traces?limit=1&"+ids+"&cursor="+url.QueryEscape(cursor)+"&"+testWindow, token)
	}
	cursorOf := func(token, ids string) string {
		w := page(token, ids, "")
		var resp TraceListResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Pagination.NextCursor == "" {
			t.Fatalf("first page = %d %s, want a cursor", w.Code, w.Body.String())
		}
		return resp.Pagination.NextCursor
	}
	acmeBot := cursorOf(acme, bot)
	if got := listed(t, page(acme, bot, acmeBot)); !slices.Equal(got, []string{"acme-bot-0"}) {
		t.Errorf("own cursor listed %v, want acme-bot-0", got)
	}
	for name, w := range map[string]*httptest.ResponseRecorder{
		"org A's cursor, org B's token": page(other, bot, acmeBot),
		"org B's cursor, org A's token": page(acme, bot, cursorOf(other, bot)),
		"one agent's cursor, another's": page(acme, pal, acmeBot),
		"not a cursor":                  page(acme, bot, "not-a-cursor"),
	} {
		var body httpx.ErrorResponse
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
	"minScore", "maxScore", "scoreEvaluator", "scoreLevel",
}

// TestOpenAPIDescribesTheRoutes: the document has exactly the served routes,
// each with the method it is served with and taking the project and agent; the
// trace list and export take the filters, the score filters included, and only
// TestReadRoutesAnswerOnlyUnderTheAPIPrefix: each trace, score and run route is served under /api/v1, and its path
// with no prefix answers 404.
func TestReadRoutesAnswerOnlyUnderTheAPIPrefix(t *testing.T) {
	s := newScored(t, planeDB(t))
	var patterns []string
	for pattern := range (handlers{db: &gorm.DB{}, scores: memory.New()}).routes() {
		patterns = append(patterns, pattern)
	}
	for _, route := range (runRoutes{}).routes() {
		patterns = append(patterns, route.pattern)
	}
	ids := strings.NewReplacer("{traceId}", "t", "{spanId}", "s", "{monitorId}", "m", "{runId}", "r")
	for _, pattern := range patterns {
		path := ids.Replace(pattern)
		if w := send(s.srv, http.MethodGet, path, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, w.Code)
		}
		if w := send(s.srv, http.MethodGet, apiPrefix+path, ""); w.Code != http.StatusUnauthorized {
			t.Errorf("%s%s with no token = %d, want 401", apiPrefix, path, w.Code)
		}
	}
}

// the trace list and a run's scores a cursor.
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
		for method, op := range ops {
			documented = append(documented, strings.ToUpper(method)+" "+path)
			var refs []string
			for _, p := range op.Parameters {
				refs = append(refs, p.Ref)
				if p.Name == "cursor" && path != "/traces" && path != "/monitors/{monitorId}/runs/{runId}/scores" {
					t.Errorf("%s %s documents a cursor it refuses", method, path)
				}
			}
			want := []string{"projectId", "agentId"}
			if path == "/traces" || path == "/traces/export" {
				want = append(want, traceFilterParams...)
			}
			for _, p := range want {
				if !slices.Contains(refs, "#/components/parameters/"+p) {
					t.Errorf("%s %s doesn't document %s", method, path, p)
				}
			}
		}
	}
	var served []string
	for pattern := range (handlers{db: &gorm.DB{}, scores: memory.New()}).routes() {
		served = append(served, "GET "+pattern)
	}
	for _, route := range (runRoutes{}).routes() {
		served = append(served, route.method+" "+route.pattern)
	}
	slices.Sort(documented)
	slices.Sort(served)
	if !slices.Equal(documented, served) {
		t.Errorf("documented %v, served %v", documented, served)
	}
}
