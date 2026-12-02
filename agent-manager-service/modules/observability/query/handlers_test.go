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
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// botScope is org acme's agent bot in project shop.
var botScope = store.Scope{
	OrgID: "acme-id", ProjectID: "shop-id", AgentID: "bot-id",
	Names: store.Names{Org: "acme", Project: "shop", Agent: "bot"},
}

// serve runs h for target with s as the token's scope.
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
		{"names from the token", testWindow, http.StatusOK},
		{"no window", "", http.StatusBadRequest},
		{"unsupported filter", "model=gpt-4o&" + testWindow, http.StatusBadRequest},
		{"cursor", "cursor=x&" + testWindow, http.StatusBadRequest},
		{"malformed unsupported filter", "model=%zz&" + testWindow, http.StatusBadRequest},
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
	if got, want := rawPagination(t, w.Body.Bytes()), `{"limit":2,"total":3}`; got != want {
		t.Errorf("pagination = %s, want %s: no cursor, not truncated", got, want)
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
		t.Errorf("pagination = %s, want %s: no cursor, not truncated", p, want)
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
