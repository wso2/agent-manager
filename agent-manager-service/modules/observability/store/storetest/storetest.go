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

// Package storetest is the test suite every store.TraceStore backend must pass.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// Seed is one trace and its spans, stored under Scope.
type Seed struct {
	Scope store.Scope
	Trace store.Trace
	Spans []store.SpanDetails
}

// NewStore returns a backend holding exactly seeds.
type NewStore func(t *testing.T, seeds []Seed) store.TraceStore

// Run runs the suite against the backend newStore builds.
func Run(t *testing.T, newStore NewStore) {
	t.Run("OrgsWithCollidingIDsAreIsolated", func(t *testing.T) { testOrgIsolation(t, newStore) })
	t.Run("EmptyOrgIsRejected", func(t *testing.T) { testEmptyOrgRejected(t, newStore) })
	t.Run("ScopeIDsFilter", func(t *testing.T) { testScopeIDsFilter(t, newStore) })
	t.Run("ListAndSpansAgreeOnATrace", func(t *testing.T) { testListAndSpansAgree(t, newStore) })
	t.Run("SpansByTrace", func(t *testing.T) { testSpansByTrace(t, newStore) })
	t.Run("SpanTokens", func(t *testing.T) { testSpanTokens(t, newStore) })
	t.Run("SpanFailed", func(t *testing.T) { testSpanFailed(t, newStore) })
	t.Run("SpanSource", func(t *testing.T) { testSpanSource(t, newStore) })
	t.Run("GatewaySpansJoinByTraceID", func(t *testing.T) { testGatewaySpansJoin(t, newStore) })
	t.Run("TokenTotalsSkipGatewaySpans", func(t *testing.T) { testTokensSkipGatewaySpans(t, newStore) })
	t.Run("NewestSpan", func(t *testing.T) { testNewestSpan(t, newStore) })
	t.Run("Filters", func(t *testing.T) { testFilters(t, newStore) })
	t.Run("Overview", func(t *testing.T) { testOverview(t, newStore) })
	t.Run("PagingListsEveryTraceOnce", func(t *testing.T) { testPaging(t, newStore) })
	t.Run("RareFilterFillsTheFirstPage", func(t *testing.T) { testRareFilter(t, newStore) })
	t.Run("InvalidCursor", func(t *testing.T) { testInvalidCursor(t, newStore) })
	t.Run("CursorIsBoundToItsFilters", func(t *testing.T) { testCursorFilters(t, newStore) })
	t.Run("EveryTraceQueryIsChecked", testEveryTraceQueryIsChecked)
	t.Run("TraceQueriesSkipScoreSpans", func(t *testing.T) { testTraceQueriesSkipScoreSpans(t, newStore) })
	t.Run("TraceScores", func(t *testing.T) { testTraceScores(t, newStore) })
	t.Run("ScoreFilter", func(t *testing.T) { testScoreFilter(t, newStore) })
	t.Run("RunScores", func(t *testing.T) { testRunScores(t, newStore) })
	t.Run("TraceSeries", func(t *testing.T) { testTraceSeries(t, newStore) })
}

// testNewestSpan: a store with a newest-span method finds the newest span of
// any organization within the given times, bounds included, and zero outside them.
func testNewestSpan(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	at := windowStart.Add(time.Hour)
	newest := at.Add(2 * time.Hour)
	s := newStore(t, []Seed{
		{Scope: scopeFor("org-a"), Trace: store.Trace{TraceID: "older", StartTime: at}, Spans: []store.SpanDetails{span("old", "", at)}},
		{Scope: scopeFor("org-b"), Trace: store.Trace{TraceID: "newer", StartTime: at.Add(time.Hour)}, Spans: []store.SpanDetails{
			span("root", "", at.Add(time.Hour)), span("child", "root", newest),
		}},
	})
	r, ok := s.(store.NewestSpanReader)
	if !ok {
		t.Skip("the store has no newest-span method")
	}
	for _, tc := range []struct{ from, to, want time.Time }{
		{windowStart, windowEnd, newest},
		{newest, newest, newest},
		{windowStart, newest.Add(-time.Nanosecond), at.Add(time.Hour)},
		{newest.Add(time.Nanosecond), windowEnd, time.Time{}},
		{windowStart, at.Add(-time.Nanosecond), time.Time{}},
	} {
		got, err := r.NewestSpan(ctx, tc.from, tc.to)
		if err != nil || !got.Equal(tc.want) {
			t.Errorf("NewestSpan(%s, %s) = %s, %v; want %s", tc.from, tc.to, got, err, tc.want)
		}
	}
}

// span is a span of the given name starting at at.
func span(id, parent string, at time.Time) store.SpanDetails {
	return store.SpanDetails{SpanID: id, SpanName: id, ParentSpanID: parent, StartTime: at, EndTime: at.Add(time.Second), DurationNs: time.Second.Nanoseconds()}
}

// testListAndSpansAgree lists a trace that starts just before the window ends
// and runs past it: its span list, by itself or with others, holds exactly
// the spans the trace list counts.
func testListAndSpansAgree(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	sc := scopeFor("org-a")
	root := windowEnd.Add(-time.Minute)
	s := newStore(t, []Seed{{
		Scope: sc,
		Trace: store.Trace{TraceID: "late", RootSpanID: "root", StartTime: root},
		Spans: []store.SpanDetails{
			span("root", "", root),
			span("after-window", "root", windowEnd.Add(time.Hour)),
			span("past-spread", "root", windowEnd.Add(store.TraceSpread+time.Hour)),
		},
	}})

	page, err := s.QueryTraces(ctx, sc, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10})
	if err != nil {
		t.Fatalf("QueryTraces: %v", err)
	}
	if len(page.Traces) != 1 {
		t.Fatalf("QueryTraces = %+v, want the late trace", page)
	}
	q := store.SpanQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10, SortOrder: "asc"}
	spans, err := s.QueryTraceSpans(ctx, sc, "late", q)
	if err != nil {
		t.Fatalf("QueryTraceSpans: %v", err)
	}
	if got := spanIDs(spans); len(got) != page.Traces[0].SpanCount || len(got) != 2 || got[0] != "root" || got[1] != "after-window" {
		t.Errorf("QueryTraceSpans = %v, list counts %d; want root and after-window", got, page.Traces[0].SpanCount)
	}
	byTrace, err := s.QuerySpansByTrace(ctx, sc, []string{"late"}, q)
	if err != nil {
		t.Fatalf("QuerySpansByTrace: %v", err)
	}
	if got := spanIDs(byTrace["late"]); len(got) != 2 || got[0] != "root" || got[1] != "after-window" {
		t.Errorf("QuerySpansByTrace = %v, want root and after-window", got)
	}

	// A window that ends later counts, and lists, the third span too.
	laterEnd := windowEnd.Add(2 * time.Hour)
	page, err = s.QueryTraces(ctx, sc, store.TraceQuery{StartTime: windowStart, EndTime: laterEnd, Limit: 10})
	if err != nil {
		t.Fatalf("QueryTraces, later window: %v", err)
	}
	spans, err = s.QueryTraceSpans(ctx, sc, "late", store.SpanQuery{StartTime: windowStart, EndTime: laterEnd, Limit: 10})
	if err != nil {
		t.Fatalf("QueryTraceSpans, later window: %v", err)
	}
	if len(page.Traces) != 1 || page.Traces[0].SpanCount != 3 || len(spans.Spans) != 3 {
		t.Errorf("later window: list counts %+v, span list has %d; want 3 in both", page.Traces, len(spans.Spans))
	}
}

// testSpanTokens lists each span's own token usage, none for a span that reports none,
// and a negative count as 0.
func testSpanTokens(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	sc := scopeFor("org-a")
	start := windowEnd.Add(-time.Minute)
	seed := traceSeed(sc, "tok", start,
		spanSpec{id: "root", name: "POST /chat", dur: time.Second},
		spanSpec{id: "llm", parent: "root", name: "ChatOpenAI.chat", at: time.Millisecond, dur: time.Millisecond, attrs: usage(300, 180)},
		spanSpec{id: "neg", parent: "root", name: "openai.chat", at: 2 * time.Millisecond, dur: time.Millisecond, attrs: usage(40, -5)},
	)
	s := newStore(t, []Seed{seed})
	q := store.SpanQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10, SortOrder: "asc"}
	spans, err := s.QueryTraceSpans(ctx, sc, "tok", q)
	if err != nil {
		t.Fatalf("QueryTraceSpans: %v", err)
	}
	byTrace, err := s.QuerySpansByTrace(ctx, sc, []string{"tok"}, q)
	if err != nil {
		t.Fatalf("QuerySpansByTrace: %v", err)
	}
	want := &store.TokenUsage{InputTokens: 300, OutputTokens: 180, TotalTokens: 480}
	for name, page := range map[string]*store.SpanPage{"QueryTraceSpans": spans, "QuerySpansByTrace": byTrace["tok"]} {
		if page == nil || len(page.Spans) != 3 {
			t.Fatalf("%s = %+v, want 3 spans", name, page)
		}
		if got := page.Spans[0].Tokens; got != nil {
			t.Errorf("%s root tokens = %+v, want nil", name, got)
		}
		if got := page.Spans[1].Tokens; got == nil || *got != *want {
			t.Errorf("%s llm tokens = %+v, want %+v", name, got, want)
		}
		// A negative count reads as 0, so it never lowers the total.
		negWant := store.TokenUsage{InputTokens: 40, OutputTokens: 0, TotalTokens: 40}
		if got := page.Spans[2].Tokens; got == nil || *got != negWant {
			t.Errorf("%s negative-count tokens = %+v, want %+v", name, got, negWant)
		}
	}
	// The trace list counts the same span the same way: 480 + 40, not 480 + 35.
	traces, err := s.QueryTraces(ctx, sc, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10})
	if err != nil {
		t.Fatalf("QueryTraces: %v", err)
	}
	totalWant := store.TokenUsage{InputTokens: 340, OutputTokens: 180, TotalTokens: 520}
	if len(traces.Traces) != 1 || traces.Traces[0].Tokens == nil || *traces.Traces[0].Tokens != totalWant {
		t.Errorf("trace tokens = %+v, want one trace with %+v", traces.Traces, totalWant)
	}
}

// testSpanFailed marks a span list entry failed by the rules its details use:
// an error status code, or, with the status unset, an error type, a failed
// tool status or an HTTP status of 400 or more.
func testSpanFailed(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	sc := scopeFor("org-a")
	start := windowEnd.Add(-time.Minute)
	seed := traceSeed(sc, "fail", start,
		spanSpec{id: "root", name: "POST /chat", dur: time.Second},
		spanSpec{id: "code", parent: "root", name: "a", at: 1 * time.Millisecond, dur: time.Millisecond, status: "Error"},
		spanSpec{
			id: "type", parent: "root", name: "b", at: 2 * time.Millisecond, dur: time.Millisecond,
			attrs: map[string]any{store.AttrErrorType: "TimeoutError"},
		},
		spanSpec{
			id: "tool", parent: "root", name: "execute_tool search", at: 3 * time.Millisecond, dur: time.Millisecond,
			attrs: map[string]any{store.AttrToolStatus: "failed"},
		},
		spanSpec{
			id: "http", parent: "root", name: "c", at: 4 * time.Millisecond, dur: time.Millisecond,
			attrs: map[string]any{store.AttrHTTPStatus: "503"},
		},
		spanSpec{
			id: "ok", parent: "root", name: "d", at: 5 * time.Millisecond, dur: time.Millisecond,
			attrs: map[string]any{store.AttrHTTPStatus: "200"},
		},
	)
	s := newStore(t, []Seed{seed})
	q := store.SpanQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10, SortOrder: "asc"}
	spans, err := s.QueryTraceSpans(ctx, sc, "fail", q)
	if err != nil {
		t.Fatalf("QueryTraceSpans: %v", err)
	}
	byTrace, err := s.QuerySpansByTrace(ctx, sc, []string{"fail"}, q)
	if err != nil {
		t.Fatalf("QuerySpansByTrace: %v", err)
	}
	want := map[string]bool{
		"fail/root": false, "fail/code": true, "fail/type": true, "fail/tool": true, "fail/http": true, "fail/ok": false,
	}
	for name, page := range map[string]*store.SpanPage{"QueryTraceSpans": spans, "QuerySpansByTrace": byTrace["fail"]} {
		if page == nil || len(page.Spans) != len(want) {
			t.Fatalf("%s = %+v, want %d spans", name, page, len(want))
		}
		for _, sp := range page.Spans {
			if sp.Failed != want[sp.SpanID] {
				t.Errorf("%s span %s failed = %v, want %v", name, sp.SpanID, sp.Failed, want[sp.SpanID])
			}
		}
	}
}

// testSpansByTrace reads several traces' spans at once: at most the limit of
// each, with each trace's total, none of another org's, and none for a trace
// that is not there.
func testSpansByTrace(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	orgA, orgB := scopeFor("org-a"), scopeFor("org-b")
	at := windowStart.Add(time.Hour)
	quoted := `trace-'q\`
	s := newStore(t, []Seed{
		{
			Scope: orgA, Trace: store.Trace{TraceID: "trace-1", StartTime: at},
			Spans: []store.SpanDetails{span("1a", "", at), span("1b", "1a", at.Add(time.Second))},
		},
		{Scope: orgA, Trace: store.Trace{TraceID: quoted, StartTime: at}, Spans: []store.SpanDetails{span("qa", "", at)}},
		{Scope: orgB, Trace: store.Trace{TraceID: "trace-2", StartTime: at}, Spans: []store.SpanDetails{span("2a", "", at)}},
	})

	pages, err := s.QuerySpansByTrace(ctx, orgA, []string{"trace-1", quoted, "trace-2", "missing"},
		store.SpanQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 1, SortOrder: "asc"})
	if err != nil {
		t.Fatalf("QuerySpansByTrace: %v", err)
	}
	if len(pages) != 2 || pages["trace-1"] == nil || pages[quoted] == nil {
		t.Fatalf("QuerySpansByTrace = %v, want only org-a's trace-1 and %s", pages, quoted)
	}
	if got := spanIDs(pages["trace-1"]); len(got) != 1 || got[0] != "1a" || pages["trace-1"].Total != 2 {
		t.Errorf("trace-1 = %v of %d, want the first of 2", got, pages["trace-1"].Total)
	}
	if got := spanIDs(pages[quoted]); len(got) != 1 || got[0] != "qa" {
		t.Errorf("%s = %v, want qa", quoted, got)
	}
	noOrg := orgA
	noOrg.OrgID = ""
	if _, err := s.QuerySpansByTrace(ctx, noOrg, []string{"trace-1"}, store.SpanQuery{}); !errors.Is(err, store.ErrMissingOrg) {
		t.Errorf("QuerySpansByTrace with no org = %v, want ErrMissingOrg", err)
	}
}

// gatewaySeed is gateway spans of traceID as the gateway intake stores them:
// under the organization alone.
func gatewaySeed(orgID, traceID string, spans ...store.SpanDetails) Seed {
	return Seed{
		Scope: store.Scope{OrgID: orgID},
		Trace: store.Trace{TraceID: traceID},
		Spans: spans,
	}
}

// gatewaySpan is a gateway span, marked as the gateway intake marks it.
func gatewaySpan(id, parent string, at time.Time) store.SpanDetails {
	d := span(id, parent, at)
	d.SpanName = "external_processing.process"
	d.Attributes = map[string]any{store.AttrSpanSource: store.SourceGateway, "route_name": "llm-proxy"}
	return d
}

// testGatewaySpansJoin reads a trace with the organization's gateway spans
// of the same trace ID: those whose parent is in the trace, directly or
// through another kept gateway span, and none of another organization's, none
// outside the window, and none whose parent is not in the trace.
func testGatewaySpansJoin(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	orgA, orgB := scopeFor("org-a"), scopeFor("org-b")
	at := windowStart.Add(time.Hour)
	agentSpans := func() []store.SpanDetails {
		return []store.SpanDetails{span("root", "", at), span("llm", "root", at.Add(time.Second))}
	}
	s := newStore(t, []Seed{
		{Scope: orgA, Trace: store.Trace{TraceID: "trace-1", StartTime: at}, Spans: agentSpans()},
		gatewaySeed("org-a", "trace-1",
			gatewaySpan("gw-1", "llm", at.Add(2*time.Second)),
			gatewaySpan("gw-2", "gw-1", at.Add(3*time.Second)),
			gatewaySpan("stray", "z9", at.Add(4*time.Second)),
			gatewaySpan("stray-child", "stray", at.Add(5*time.Second)),
			gatewaySpan("late", "llm", windowEnd.Add(store.TraceSpread+time.Hour)),
		),
		{Scope: orgB, Trace: store.Trace{TraceID: "trace-1", StartTime: at}, Spans: agentSpans()},
		gatewaySeed("org-b", "trace-1", gatewaySpan("gw-b", "llm", at.Add(2*time.Second))),
	})

	q := store.SpanQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10, SortOrder: "asc"}
	for _, tc := range []struct {
		sc   store.Scope
		want []string
	}{
		{orgA, []string{"root", "llm", "gw-1", "gw-2"}},
		{orgB, []string{"root", "llm", "gw-b"}},
	} {
		org := tc.sc.OrgID
		page, err := s.QueryTraceSpans(ctx, tc.sc, "trace-1", q)
		if err != nil {
			t.Fatalf("%s: QueryTraceSpans: %v", org, err)
		}
		if got := spanIDs(page); !slices.Equal(got, tc.want) || page.Total != len(tc.want) {
			t.Errorf("%s: QueryTraceSpans = %v of %d, want %v", org, got, page.Total, tc.want)
		}
		pages, err := s.QuerySpansByTrace(ctx, tc.sc, []string{"trace-1"}, q)
		if err != nil {
			t.Fatalf("%s: QuerySpansByTrace: %v", org, err)
		}
		if got := spanIDs(pages["trace-1"]); !slices.Equal(got, tc.want) || pages["trace-1"].Total != len(tc.want) {
			t.Errorf("%s: QuerySpansByTrace = %v, want %v", org, got, tc.want)
		}
	}

	for id, want := range map[string]bool{"gw-1": true, "gw-2": true, "stray": false, "stray-child": false, "gw-b": false} {
		d, err := s.GetSpanDetails(ctx, orgA, "trace-1", id)
		switch {
		case want && err != nil:
			t.Errorf("GetSpanDetails(%s): %v", id, err)
		case want && d.Source != store.SourceGateway:
			t.Errorf("GetSpanDetails(%s).Source = %q, want %q", id, d.Source, store.SourceGateway)
		case !want && !errors.Is(err, store.ErrNotFound):
			t.Errorf("GetSpanDetails(%s) = %+v, %v; want ErrNotFound", id, d, err)
		}
	}

	// The trace list counts only the agent's spans.
	list, err := s.QueryTraces(ctx, orgA, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10})
	if err != nil {
		t.Fatalf("QueryTraces: %v", err)
	}
	if len(list.Traces) != 1 || list.Traces[0].SpanCount != 2 {
		t.Errorf("QueryTraces = %+v, want trace-1 with its 2 agent spans", list.Traces)
	}
}

// testTokensSkipGatewaySpans: a gateway span that reports usage, beside the
// agent's own LLM span, adds nothing to the trace's tokens.
func testTokensSkipGatewaySpans(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	sc := scopeFor("org-a")
	at := windowStart.Add(time.Hour)
	usage := func(d store.SpanDetails, in, out int) store.SpanDetails {
		if d.Attributes == nil {
			d.Attributes = map[string]any{}
		}
		d.Attributes["gen_ai.usage.input_tokens"] = in
		d.Attributes["gen_ai.usage.output_tokens"] = out
		return d
	}
	llm := usage(span("chat gpt-4o", "root", at.Add(time.Second)), 10, 5)
	gw := gatewaySpan("gw", "root", at.Add(2*time.Second))
	gw.SpanName = "chat gpt-4o"
	s := newStore(t, []Seed{
		{Scope: sc, Trace: store.Trace{TraceID: "trace-1", RootSpanID: "root", StartTime: at}, Spans: []store.SpanDetails{span("root", "", at), llm}},
		gatewaySeed("org-a", "trace-1", usage(gw, 100, 50)),
	})

	page, err := s.QueryTraces(ctx, sc, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10})
	if err != nil {
		t.Fatalf("QueryTraces: %v", err)
	}
	if len(page.Traces) != 1 || page.Traces[0].Tokens == nil || *page.Traces[0].Tokens != (store.TokenUsage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15}) {
		t.Fatalf("QueryTraces = %+v, want trace-1 with the agent's 15 tokens", page.Traces)
	}
	minTokens := int64(16)
	page, err = s.QueryTraces(ctx, sc, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10, Filters: store.TraceFilters{MinTokens: &minTokens}})
	if err != nil {
		t.Fatalf("QueryTraces with minTokens: %v", err)
	}
	if len(page.Traces) != 0 {
		t.Errorf("QueryTraces with minTokens 16 = %+v, want none", page.Traces)
	}
}

// testSpanSource reads a gateway's span's store.AttrSpanSource as its Source
// from every span read, with or without its attributes; an agent's span has none.
func testSpanSource(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	sc := scopeFor("org-a")
	at := windowStart.Add(time.Hour)
	s := newStore(t, []Seed{
		{Scope: sc, Trace: store.Trace{TraceID: "trace-1", StartTime: at}, Spans: []store.SpanDetails{span("root", "", at)}},
		gatewaySeed("org-a", "trace-1", gatewaySpan("gw", "root", at.Add(time.Second))),
	})
	want := map[string]string{"root": "", "gw": "gateway"}
	check := func(read string, spans []store.Span) {
		t.Helper()
		if len(spans) != len(want) {
			t.Fatalf("%s = %d spans, want %d", read, len(spans), len(want))
		}
		for _, sp := range spans {
			if sp.Source != want[sp.SpanID] {
				t.Errorf("%s: span %s Source = %q, want %q", read, sp.SpanID, sp.Source, want[sp.SpanID])
			}
		}
	}

	q := store.SpanQuery{StartTime: windowStart, EndTime: windowEnd, SortOrder: "asc"}
	for _, attrs := range []bool{false, true} {
		q.IncludeAttributes = attrs
		page, err := s.QueryTraceSpans(ctx, sc, "trace-1", q)
		if err != nil {
			t.Fatalf("QueryTraceSpans: %v", err)
		}
		check(fmt.Sprintf("QueryTraceSpans with attributes %t", attrs), page.Spans)
		pages, err := s.QuerySpansByTrace(ctx, sc, []string{"trace-1"}, q)
		if err != nil || pages["trace-1"] == nil {
			t.Fatalf("QuerySpansByTrace = %v, %v; want trace-1", pages, err)
		}
		check(fmt.Sprintf("QuerySpansByTrace with attributes %t", attrs), pages["trace-1"].Spans)
	}
	for id, src := range want {
		d, err := s.GetSpanDetails(ctx, sc, "trace-1", id)
		if err != nil {
			t.Fatalf("GetSpanDetails(%s): %v", id, err)
		}
		if d.Source != src {
			t.Errorf("GetSpanDetails(%s).Source = %q, want %q", id, d.Source, src)
		}
	}
}

func spanIDs(p *store.SpanPage) []string {
	if p == nil {
		return nil
	}
	out := make([]string, 0, len(p.Spans))
	for _, sp := range p.Spans {
		out = append(out, sp.SpanID)
	}
	return out
}

var (
	windowStart = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	windowEnd   = windowStart.Add(24 * time.Hour)
)

// scopeFor returns a Scope whose project and agent IDs are the same for every
// org, so only the org tells two scopes apart.
func scopeFor(orgID string) store.Scope {
	return store.Scope{
		OrgID:     orgID,
		ProjectID: "project-1",
		AgentID:   "agent-1",
	}
}

// seedFor returns one trace of one span, named after the scope's org.
func seedFor(sc store.Scope, traceID, spanID string) Seed {
	start := windowStart.Add(time.Hour)
	end := start.Add(time.Second)
	name := "invoke_agent " + sc.OrgID
	return Seed{
		Scope: sc,
		Trace: store.Trace{
			TraceID: traceID, TraceName: name, SpanCount: 1,
			RootSpanID: spanID, RootSpanName: name,
			StartTime: start, EndTime: end, DurationNs: end.Sub(start).Nanoseconds(),
		},
		Spans: []store.SpanDetails{{
			SpanID: spanID, SpanName: name,
			StartTime: start, EndTime: end, DurationNs: end.Sub(start).Nanoseconds(),
			Attributes: map[string]any{"org": sc.OrgID},
		}},
	}
}

// testOrgIsolation stores the same trace and span IDs in two orgs; each org
// must read only its own payload.
func testOrgIsolation(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	orgA := scopeFor("org-a")
	orgB := scopeFor("org-b")
	s := newStore(t, []Seed{
		seedFor(orgA, "trace-1", "span-1"),
		seedFor(orgB, "trace-1", "span-1"),
	})

	for _, sc := range []store.Scope{orgA, orgB} {
		org, want := sc.OrgID, "invoke_agent "+sc.OrgID

		page, err := s.QueryTraces(ctx, sc, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10, SortOrder: "desc"})
		if err != nil {
			t.Fatalf("%s: QueryTraces: %v", org, err)
		}
		if len(page.Traces) != 1 || page.Total == nil || *page.Total != 1 || page.Traces[0].RootSpanName != want {
			t.Errorf("%s: QueryTraces = %+v, want only its own trace with total 1", org, page)
		}

		spans, err := s.QueryTraceSpans(ctx, sc, "trace-1", store.SpanQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10})
		if err != nil {
			t.Fatalf("%s: QueryTraceSpans: %v", org, err)
		}
		if len(spans.Spans) != 1 || spans.Spans[0].SpanName != want {
			t.Errorf("%s: QueryTraceSpans = %+v, want only its own span", org, spans)
		}

		d, err := s.GetSpanDetails(ctx, sc, "trace-1", "span-1")
		if err != nil {
			t.Fatalf("%s: GetSpanDetails: %v", org, err)
		}
		if d.SpanName != want || d.Attributes["org"] != sc.OrgID {
			t.Errorf("%s: GetSpanDetails = %s %v, want its own span", org, d.SpanName, d.Attributes)
		}
	}
}

// testScopeIDsFilter queries by agent ID alone; another agent's trace must
// not match.
func testScopeIDsFilter(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	agent1 := scopeFor("org-a")
	agent2 := agent1
	agent2.AgentID = "agent-2"
	s := newStore(t, []Seed{
		seedFor(agent1, "trace-1", "span-1"),
		seedFor(agent2, "trace-2", "span-2"),
	})

	byID := store.Scope{OrgID: "org-a", ProjectID: "project-1", AgentID: "agent-2"}
	page, err := s.QueryTraces(ctx, byID, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10})
	if err != nil {
		t.Fatalf("QueryTraces: %v", err)
	}
	if len(page.Traces) != 1 || page.Traces[0].TraceID != "trace-2" {
		t.Errorf("QueryTraces by agent ID = %+v, want only trace-2", page)
	}
}

func testEmptyOrgRejected(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	orgA := scopeFor("org-a")
	s := newStore(t, []Seed{seedFor(orgA, "trace-a", "span-a")})

	noOrg := orgA
	noOrg.OrgID = ""

	if page, err := s.QueryTraces(ctx, noOrg, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10}); !errors.Is(err, store.ErrMissingOrg) {
		t.Errorf("QueryTraces with no org = %+v, %v; want ErrMissingOrg", page, err)
	}
	if page, err := s.QueryTraceSpans(ctx, noOrg, "trace-a", store.SpanQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 10}); !errors.Is(err, store.ErrMissingOrg) {
		t.Errorf("QueryTraceSpans with no org = %+v, %v; want ErrMissingOrg", page, err)
	}
	if d, err := s.GetSpanDetails(ctx, noOrg, "trace-a", "span-a"); !errors.Is(err, store.ErrMissingOrg) {
		t.Errorf("GetSpanDetails with no org = %+v, %v; want ErrMissingOrg", d, err)
	}
}
