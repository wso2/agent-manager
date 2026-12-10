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
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// botScope is org acme's agent bot in project shop.
var botScope = store.Scope{
	OrgID: "acme-id", ProjectID: "shop-id", AgentID: "bot-id",
}

// serve runs h for target with s as the request's scope.
func serve(h http.HandlerFunc, s store.Scope, target string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	w := httptest.NewRecorder()
	h(w, r.WithContext(context.WithValue(r.Context(), scopeKey{}, s)))
	return w
}

const testWindow = "startTime=2026-11-01T00:00:00Z&endTime=2026-11-02T00:00:00Z"

func TestListTracesRequests(t *testing.T) {
	h := handlers{traces: memory.New(), log: slog.New(slog.DiscardHandler)}
	for _, tc := range []struct {
		name, query string
		want        int
	}{
		{"window alone", testWindow, http.StatusOK},
		{"no window", "", http.StatusBadRequest},
		{"filter", "model=gpt-4o&" + testWindow, http.StatusOK},
		{"cursor the store didn't issue", "cursor=x&" + testWindow, http.StatusBadRequest},
		{"malformed filter", "model=%zz&" + testWindow, http.StatusBadRequest},
	} {
		if got := serve(h.listTraces, botScope, "/?"+tc.query).Code; got != tc.want {
			t.Errorf("%s: listTraces = %d, want %d", tc.name, got, tc.want)
		}
		if got := serve(h.exportTraces, botScope, "/?"+tc.query).Code; got != tc.want {
			t.Errorf("%s: exportTraces = %d, want %d", tc.name, got, tc.want)
		}
	}
	if got := serve(h.listSpans, botScope, "/?model=%zz&"+testWindow).Code; got != http.StatusBadRequest {
		t.Errorf("malformed query: listSpans = %d, want 400", got)
	}
}

func TestListTracesPage(t *testing.T) {
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for i := range 3 {
		traces.Add(botScope, store.Trace{TraceID: fmt.Sprint(i), StartTime: at.Add(time.Duration(i) * time.Second)})
	}
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}
	w := serve(h.listTraces, botScope, "/?limit=2&"+testWindow)
	if w.Code != http.StatusOK {
		t.Fatalf("listTraces = %d %s, want 200", w.Code, w.Body.String())
	}
	var got TraceListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Traces) != 2 || got.Traces[0].TraceID != "2" {
		t.Fatalf("listed %+v, want the 2 newest", got.Traces)
	}
	if got.Pagination.NextCursor == "" || got.Pagination.Total == nil || *got.Pagination.Total != 3 {
		t.Fatalf("pagination = %+v, want a cursor and total 3", got.Pagination)
	}

	w = serve(h.listTraces, botScope, "/?limit=2&cursor="+url.QueryEscape(got.Pagination.NextCursor)+"&"+testWindow)
	var next TraceListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &next); err != nil || w.Code != http.StatusOK {
		t.Fatalf("second page = %d %s", w.Code, w.Body.String())
	}
	if len(next.Traces) != 1 || next.Traces[0].TraceID != "0" {
		t.Fatalf("second page listed %+v, want the oldest", next.Traces)
	}
	if got, want := rawPagination(t, w.Body.Bytes()), `{"limit":2,"total":3}`; got != want {
		t.Errorf("last page pagination = %s, want %s: no cursor", got, want)
	}
}

// A cursor pages on with the filters it was issued for; with other filters,
// or from another org, it is a 400.
func TestListTracesCursorFilters(t *testing.T) {
	traces := memory.New()
	otherOrg := botScope
	otherOrg.OrgID = "globex-id"
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, sc := range []store.Scope{botScope, otherOrg} {
		for i := range 3 {
			start := at.Add(time.Duration(i) * time.Second)
			traces.Add(sc, store.Trace{TraceID: fmt.Sprint(i), StartTime: start},
				store.SpanDetails{SpanID: "r", SpanName: "invoke_agent bot", StartTime: start},
				store.SpanDetails{
					SpanID: "t", ParentSpanID: "r", SpanName: "execute_tool search", StartTime: start,
					Status: &store.SpanStatus{Code: "Error"},
				})
		}
	}
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}
	cursorOf := func(s store.Scope) string {
		w := serve(h.listTraces, s, "/?limit=2&toolError=true&"+testWindow)
		var page TraceListResponse
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || page.Pagination.NextCursor == "" {
			t.Fatalf("first page = %d %s, want a cursor", w.Code, w.Body.String())
		}
		return url.QueryEscape(page.Pagination.NextCursor)
	}
	ours := cursorOf(botScope)
	for _, tc := range []struct {
		name, query string
		code        int
		msg         string
	}{
		{"same filters", "toolError=true&cursor=" + ours, http.StatusOK, ""},
		{"other filters", "toolError=true&tool=search&cursor=" + ours, http.StatusBadRequest, "this cursor was issued for other filters"},
		{"no filters", "cursor=" + ours, http.StatusBadRequest, "this cursor was issued for other filters"},
		{"another org's", "toolError=true&cursor=" + cursorOf(otherOrg), http.StatusBadRequest, "invalid cursor"},
	} {
		w := serve(h.listTraces, botScope, "/?limit=2&"+tc.query+"&"+testWindow)
		var body ErrorResponse
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != tc.code || body.Message != tc.msg {
			t.Errorf("%s: listTraces = %d %q, want %d %q", tc.name, w.Code, body.Message, tc.code, tc.msg)
		}
	}
}

// The observer's filter checks answer 400 with its messages, on the list and the export.
func TestTraceFilterErrors(t *testing.T) {
	h := handlers{traces: memory.New(), log: slog.New(slog.DiscardHandler)}
	long := url.QueryEscape(strings.Repeat("é", maxFilterValueLen+1))
	for _, tc := range []struct{ query, msg string }{
		{"status=failed", "status must be 'error' or 'ok'"},
		{"status=ERROR", "status must be 'error' or 'ok'"},
		{"minDurationMs=1.5", "minDurationMs must be a non-negative integer"},
		{"minTokens=-1", "minTokens must be a non-negative integer"},
		{"minSpanCount=lots", "minSpanCount must be a non-negative integer"},
		{"model=" + long, "model must be at most 256 characters"},
		{"conversationId=" + long, "conversationId must be at most 256 characters"},
		{"tool=" + long, "tool must be at most 256 characters"},
		{"mcpServer=" + long, "mcpServer must be at most 256 characters"},
		{"toolError=TRUE", "toolError must be 'true' or 'false'"},
		{"toolError=1", "toolError must be 'true' or 'false'"},
		{"missing=model", `invalid missing value "model": must be 'conversationId'`},
		{"missing=conversationId&conversationId=c1", "conversationId and missing=conversationId can't be combined"},
		{"minScore=2", "minScore must be a number from 0 to 1"},
		{"minScore=abc", "minScore must be a number from 0 to 1"},
		{"maxScore=NaN", "maxScore must be a number from 0 to 1"},
		{"minScore=0.8&maxScore=0.2", "minScore must not be above maxScore"},
		{"scoreLevel=other", "scoreLevel must be 'trace' or 'span'"},
		{"evaluator=" + long, "evaluator must be at most 256 characters"},
	} {
		for name, route := range map[string]http.HandlerFunc{"list": h.listTraces, "export": h.exportTraces} {
			w := serve(route, botScope, "/?"+testWindow+"&"+tc.query)
			var body ErrorResponse
			_ = json.Unmarshal(w.Body.Bytes(), &body)
			if w.Code != http.StatusBadRequest || body.Message != tc.msg {
				t.Errorf("%s %s = %d %q, want 400 %q", name, tc.query, w.Code, body.Message, tc.msg)
			}
		}
	}
}

func TestTraceFilterValues(t *testing.T) {
	at256 := strings.Repeat("é", maxFilterValueLen)
	for _, tc := range []struct {
		query string
		want  store.TraceFilters
	}{
		{"", store.TraceFilters{}},
		{"status=ok&toolError=false", store.TraceFilters{Status: "ok"}},
		{"minTokens=0", store.TraceFilters{MinTokens: ptr(int64(0))}},
		{"minDurationMs=5000&minSpanCount=20", store.TraceFilters{MinDurationMs: ptr(int64(5000)), MinSpanCount: ptr(int64(20))}},
		{"model=" + at256, store.TraceFilters{Model: at256}},
		{"conversationId=c1", store.TraceFilters{ConversationID: "c1"}},
		{"tool=search&toolError=true&mcpServer=github", store.TraceFilters{Tool: "search", ToolError: true, MCPServer: "github"}},
		{"missing=%20conversationId,&missing=conversationId", store.TraceFilters{MissingConversationID: true}},
		{"minScore=0&maxScore=1", store.TraceFilters{MinScore: ptr(0.0), MaxScore: ptr(1.0)}},
		{"evaluator=x'%20OR%201=1--&scoreLevel=span", store.TraceFilters{Evaluator: "x' OR 1=1--", ScoreLevel: "span"}},
	} {
		query, _ := url.ParseQuery(tc.query)
		got, err := parseTraceFilters(query)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseTraceFilters(%q) = %+v, %v; want %+v", tc.query, got, err, tc.want)
		}
	}
}

func ptr[T any](v T) *T { return &v }

// queryStore records the query it is asked and answers with page.
type queryStore struct {
	store.TraceStore
	page *store.TracePage
	got  store.TraceQuery
}

func (s *queryStore) QueryTraces(_ context.Context, _ store.Scope, q store.TraceQuery) (*store.TracePage, error) {
	s.got = q
	return s.page, nil
}

func TestListTracesPassesFiltersAndCursor(t *testing.T) {
	traces := &queryStore{page: &store.TracePage{}}
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}
	serve(h.listTraces, botScope, "/?status=error&tool=search&cursor=c1&"+testWindow)
	want := store.TraceFilters{Status: "error", Tool: "search"}
	if traces.got.Filters != want || traces.got.Cursor != "c1" {
		t.Errorf("store got %+v, want filters %+v and cursor c1", traces.got, want)
	}
	if got := serve(h.exportTraces, botScope, "/?cursor=c1&"+testWindow).Code; got != http.StatusBadRequest {
		t.Errorf("export with a cursor = %d, want 400", got)
	}
}

// The export takes no cursor, so its pagination offers none.
func TestExportTracesOffersNoCursor(t *testing.T) {
	traces := &queryStore{page: &store.TracePage{NextCursor: "c2"}}
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}
	w := serve(h.exportTraces, botScope, "/?limit=5&"+testWindow)
	if got, want := rawPagination(t, w.Body.Bytes()), `{"limit":5}`; got != want {
		t.Errorf("export pagination = %s, want %s", got, want)
	}
}

// rawPagination is a response body's pagination as sent.
func rawPagination(t *testing.T, body []byte) string {
	t.Helper()
	var raw struct{ Pagination json.RawMessage }
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	return string(raw.Pagination)
}

func TestExportTraces(t *testing.T) {
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	spans := make([]store.SpanDetails, maxExportSpans+1)
	for i := range spans {
		spans[i] = store.SpanDetails{SpanID: fmt.Sprint(i), StartTime: at, Attributes: map[string]any{"i": i}}
	}
	traces.Add(botScope, store.Trace{TraceID: "big", StartTime: at}, spans...)
	late := store.SpanDetails{SpanID: "late", StartTime: at.Add(24 * time.Hour)}
	traces.Add(botScope, store.Trace{TraceID: "small", StartTime: at.Add(time.Second)}, spans[0], late)
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}

	w := serve(h.exportTraces, botScope, "/?"+testWindow)
	if w.Code != http.StatusOK {
		t.Fatalf("exportTraces = %d %s, want 200", w.Code, w.Body.String())
	}
	if n := traces.Queries(); n != 2 {
		t.Errorf("export ran %d store queries, want 2: the list and one for every trace's spans", n)
	}
	var got TraceExportResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Traces) != 2 || got.Pagination.Total == nil || *got.Pagination.Total != 2 || got.Traces[0].TraceID != "small" {
		t.Fatalf("exported %+v, want small then big", got)
	}
	if n := len(got.Traces[1].Spans); n != maxExportSpans {
		t.Errorf("big trace has %d spans, want the cap %d", n, maxExportSpans)
	}
	if p, want := rawPagination(t, w.Body.Bytes()), `{"limit":100,"total":2}`; p != want {
		t.Errorf("pagination = %s, want %s: no cursor", p, want)
	}
	if !got.SpansTruncated {
		t.Error("spansTruncated = false, want true")
	}
	if n := len(got.Traces[0].Spans); n != 2 {
		t.Errorf("small trace has %d spans, want 2, the one after the window included", n)
	}
	if got.Traces[0].Spans[0].Attributes["i"] != float64(0) {
		t.Errorf("exported span attributes = %v, want i=0", got.Traces[0].Spans[0].Attributes)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}

// overviewKeys are the overview fields a trace sends only when it has them.
var overviewKeys = []string{"status", "tokenUsage", "conversationId", "input", "output"}

// rawTraces is each listed or exported trace's overview fields, as sent.
func rawTraces(t *testing.T, body []byte) map[string]map[string]string {
	t.Helper()
	var raw struct{ Traces []map[string]json.RawMessage }
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]string{}
	for _, tr := range raw.Traces {
		var id string
		if err := json.Unmarshal(tr["traceId"], &id); err != nil {
			t.Fatal(err)
		}
		fields := map[string]string{}
		for _, k := range overviewKeys {
			if v, ok := tr[k]; ok {
				fields[k] = string(v)
			}
		}
		out[id] = fields
	}
	return out
}

// The list and the export send each trace's status, tokens, conversation,
// input and output, and leave out what a trace doesn't have.
func TestTraceOverviewJSON(t *testing.T) {
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	traces.Add(botScope, store.Trace{TraceID: "full", StartTime: at, SpanCount: 2},
		store.SpanDetails{
			SpanID: "r", SpanName: "invoke_agent bot", StartTime: at, Status: &store.SpanStatus{Code: "Error"},
			Attributes: map[string]any{"gen_ai.conversation.id": "conv-1", "traceloop.entity.input": "hi", "traceloop.entity.output": "hello"},
		},
		store.SpanDetails{
			SpanID: "c", ParentSpanID: "r", SpanName: "chat gpt-4o", StartTime: at,
			Attributes: map[string]any{"gen_ai.usage.input_tokens": 10, "gen_ai.usage.output_tokens": 5},
		})
	traces.Add(botScope, store.Trace{TraceID: "bare", StartTime: at.Add(time.Second), SpanCount: 1},
		store.SpanDetails{SpanID: "r", SpanName: "invoke_agent bot", StartTime: at.Add(time.Second)})
	traces.Add(botScope, store.Trace{TraceID: "no-spans", StartTime: at.Add(2 * time.Second)})
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}

	want := map[string]map[string]string{
		"full": {
			"status": `{"errorCount":1}`, "tokenUsage": `{"inputTokens":10,"outputTokens":5,"totalTokens":15}`,
			"conversationId": `"conv-1"`, "input": `"hi"`, "output": `"hello"`,
		},
		"bare":     {"status": `{"errorCount":0}`},
		"no-spans": {},
	}
	for name, route := range map[string]http.HandlerFunc{"list": h.listTraces, "export": h.exportTraces} {
		w := serve(route, botScope, "/?"+testWindow)
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s, want 200", name, w.Code, w.Body.String())
		}
		if got := rawTraces(t, w.Body.Bytes()); !reflect.DeepEqual(got, want) {
			t.Errorf("%s sent %v, want %v", name, got, want)
		}
	}
}

// The list and the export send each trace's models, tools, failed tools and
// MCP servers, as empty lists when it has none.
func TestTraceNamesJSON(t *testing.T) {
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	traces.Add(botScope, store.Trace{TraceID: "named", StartTime: at, SpanCount: 4},
		store.SpanDetails{SpanID: "r", SpanName: "invoke_agent bot", StartTime: at},
		store.SpanDetails{
			SpanID: "c", ParentSpanID: "r", SpanName: "chat gpt-4o", StartTime: at,
			Attributes: map[string]any{"gen_ai.response.model": "gpt-4o"},
		},
		store.SpanDetails{SpanID: "t", ParentSpanID: "r", SpanName: "execute_tool search", StartTime: at, Status: &store.SpanStatus{Code: "Error"}},
		store.SpanDetails{
			SpanID: "m", ParentSpanID: "r", SpanName: "initialize.mcp", StartTime: at,
			Attributes: map[string]any{"traceloop.entity.output": `{"serverInfo":{"name":"github"}}`},
		})
	traces.Add(botScope, store.Trace{TraceID: "bare", StartTime: at.Add(time.Second), SpanCount: 1},
		store.SpanDetails{SpanID: "r", SpanName: "invoke_agent bot", StartTime: at.Add(time.Second)})
	traces.Add(botScope, store.Trace{TraceID: "no-spans", StartTime: at.Add(2 * time.Second)})
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}

	none := map[string]string{"models": "[]", "tools": "[]", "failedTools": "[]", "mcpServers": "[]"}
	want := map[string]map[string]string{
		"named":    {"models": `["gpt-4o"]`, "tools": `["search"]`, "failedTools": `["search"]`, "mcpServers": `["github"]`},
		"bare":     none,
		"no-spans": none,
	}
	for name, target := range map[string]struct {
		route http.HandlerFunc
		query string
	}{
		"list":   {h.listTraces, testWindow},
		"export": {h.exportTraces, testWindow},
	} {
		w := serve(target.route, botScope, "/?"+target.query)
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s, want 200", name, w.Code, w.Body.String())
		}
		var raw struct{ Traces []map[string]json.RawMessage }
		if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
			t.Fatal(err)
		}
		got := map[string]map[string]string{}
		for _, tr := range raw.Traces {
			var id string
			_ = json.Unmarshal(tr["traceId"], &id)
			got[id] = map[string]string{}
			for k := range none {
				got[id][k] = string(tr[k])
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s sent %v, want %v", name, got, want)
		}
	}
}

func TestUnencodableSpanIsA500(t *testing.T) {
	traces := memory.New()
	traces.Add(botScope, store.Trace{TraceID: "t"},
		store.SpanDetails{SpanID: "s", Attributes: map[string]any{"score": math.NaN()}})
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.SetPathValue("traceId", "t")
	r.SetPathValue("spanId", "s")
	w := httptest.NewRecorder()
	h.getSpan(w, r.WithContext(context.WithValue(r.Context(), scopeKey{}, botScope)))
	if w.Code != http.StatusInternalServerError || !json.Valid(w.Body.Bytes()) {
		t.Errorf("getSpan of an unencodable span = %d %q, want a JSON 500", w.Code, w.Body.String())
	}
}

// A span's shown kind ignores white space around its name.
func TestSpanKindTrimsWhiteSpace(t *testing.T) {
	for name, want := range map[string]string{
		"openai.chat\n":    store.KindLLM,
		"\tinvoke_agent x": store.KindAgent,
		" chat gpt-4o ":    store.KindLLM,
	} {
		if got := toSpan("t", store.SpanDetails{SpanName: name}).AmpAttributes.Kind; got != want {
			t.Errorf("kind of %q = %q, want %q", name, got, want)
		}
		if got := overview(store.Trace{RootSpanName: name}).RootSpanKind; got != want {
			t.Errorf("root kind of %q = %q, want %q", name, got, want)
		}
	}
}

// Only the gateway intake's mark makes a span's source "gateway".
func TestSpanSource(t *testing.T) {
	for mark, want := range map[string]string{
		"gateway":  "gateway",
		"":         "agent",
		"agent":    "agent",
		"Gateway":  "agent",
		"gateway ": "agent",
	} {
		if got := spanSource(mark); got != want {
			t.Errorf("spanSource(%q) = %q, want %q", mark, got, want)
		}
	}
}

// The span list, a span and the export each give a span's source.
func TestSpanReadsGiveSource(t *testing.T) {
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	traces.Add(botScope, store.Trace{TraceID: "t", StartTime: at},
		store.SpanDetails{SpanID: "r", SpanName: "invoke_agent bot", StartTime: at},
		store.SpanDetails{
			SpanID: "gw", ParentSpanID: "r", SpanName: "external_processing.process", StartTime: at.Add(time.Second),
			Attributes: map[string]any{store.AttrSpanSource: "gateway", "route_name": "llm-proxy"},
		})
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}
	want := map[string]string{"r": "agent", "gw": "gateway"}

	r := httptest.NewRequest(http.MethodGet, "/?"+testWindow, nil)
	r.SetPathValue("traceId", "t")
	w := httptest.NewRecorder()
	h.listSpans(w, r.WithContext(context.WithValue(r.Context(), scopeKey{}, botScope)))
	var list SpanListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Spans) != 2 {
		t.Fatalf("listSpans = %d %s, want both spans", w.Code, w.Body.String())
	}
	for _, sp := range list.Spans {
		if sp.Source != want[sp.SpanID] {
			t.Errorf("listSpans: span %s source = %q, want %q", sp.SpanID, sp.Source, want[sp.SpanID])
		}
	}

	for id, src := range want {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.SetPathValue("traceId", "t")
		r.SetPathValue("spanId", id)
		w := httptest.NewRecorder()
		h.getSpan(w, r.WithContext(context.WithValue(r.Context(), scopeKey{}, botScope)))
		var sp Span
		if err := json.Unmarshal(w.Body.Bytes(), &sp); err != nil || sp.Source != src {
			t.Errorf("getSpan(%s) = %d %s, want source %q", id, w.Code, w.Body.String(), src)
		}
	}

	w = serve(h.exportTraces, botScope, "/?"+testWindow)
	var export TraceExportResponse
	if err := json.Unmarshal(w.Body.Bytes(), &export); err != nil || len(export.Traces) != 1 || len(export.Traces[0].Spans) != 2 {
		t.Fatalf("exportTraces = %d %s, want one trace of 2 spans", w.Code, w.Body.String())
	}
	for _, sp := range export.Traces[0].Spans {
		if sp.Source != want[sp.SpanID] {
			t.Errorf("export: span %s source = %q, want %q", sp.SpanID, sp.Source, want[sp.SpanID])
		}
	}
}

// A span whose status is unset but whose attributes say it failed is listed as
// an error, as its details report it.
func TestListSpansMarksAttributeFailures(t *testing.T) {
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	traces.Add(botScope, store.Trace{TraceID: "t", StartTime: at},
		store.SpanDetails{SpanID: "root", SpanName: "POST /chat", StartTime: at},
		store.SpanDetails{
			SpanID: "tool", ParentSpanID: "root", SpanName: "execute_tool search", StartTime: at.Add(time.Millisecond),
			Attributes: map[string]any{store.AttrToolStatus: "failed"},
		},
	)
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}
	req := httptest.NewRequest(http.MethodGet, "/?"+testWindow, nil)
	req.SetPathValue("traceId", "t")
	w := httptest.NewRecorder()
	h.listSpans(w, req.WithContext(context.WithValue(req.Context(), scopeKey{}, botScope)))
	var resp struct {
		Spans []struct {
			SpanID string
			Error  bool
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); w.Code != http.StatusOK || err != nil || len(resp.Spans) != 2 {
		t.Fatalf("listSpans = %d %s", w.Code, w.Body.String())
	}
	for _, sp := range resp.Spans {
		if want := sp.SpanID == "tool"; sp.Error != want {
			t.Errorf("span %s error = %v, want %v", sp.SpanID, sp.Error, want)
		}
	}
}

func TestListSpansSendsEachSpansTokens(t *testing.T) {
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	traces.Add(botScope, store.Trace{TraceID: "t", StartTime: at},
		store.SpanDetails{SpanID: "root", SpanName: "POST /chat", StartTime: at},
		store.SpanDetails{
			SpanID: "llm", ParentSpanID: "root", SpanName: "ChatOpenAI.chat", StartTime: at.Add(time.Millisecond),
			Attributes: map[string]any{"gen_ai.usage.input_tokens": 300, "gen_ai.usage.output_tokens": 180},
		},
	)
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}
	req := httptest.NewRequest(http.MethodGet, "/?"+testWindow, nil)
	req.SetPathValue("traceId", "t")
	w := httptest.NewRecorder()
	h.listSpans(w, req.WithContext(context.WithValue(req.Context(), scopeKey{}, botScope)))
	var resp struct {
		Spans []struct {
			SpanID     string
			TokenUsage json.RawMessage
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); w.Code != http.StatusOK || err != nil || len(resp.Spans) != 2 {
		t.Fatalf("listSpans = %d %s", w.Code, w.Body.String())
	}
	want := map[string]string{"root": "", "llm": `{"inputTokens":300,"outputTokens":180,"totalTokens":480}`}
	for _, sp := range resp.Spans {
		if got := string(sp.TokenUsage); got != want[sp.SpanID] {
			t.Errorf("span %s tokenUsage = %s, want %q", sp.SpanID, got, want[sp.SpanID])
		}
	}
}
