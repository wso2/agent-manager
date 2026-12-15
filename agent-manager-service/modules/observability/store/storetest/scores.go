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

package storetest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// scoreSpec is one score of a test trace: of its span, or of the trace itself when span is empty.
type scoreSpec struct {
	monitor, run, evaluator, level, span string
	// value is the score; nil skips with skip as the reason.
	value *float64
	skip  string
	label string
	// after is how long after scoresAt the score was made.
	after time.Duration
	// unlabelled leaves out the collector's label, as for a span an agent sent in the score scope.
	unlabelled bool
}

// scoresAt is when the test runs scored, long after the traces.
var scoresAt = windowStart.Add(48 * time.Hour)

func f64(v float64) *float64 { return &v }

// scoreSeed is score spans for tr, a seed made by traceSeed, as the collector stores them once a run sent them.
func scoreSeed(tr Seed, specs ...scoreSpec) Seed {
	sd := Seed{Scope: tr.Scope, Trace: store.Trace{TraceID: tr.Trace.TraceID}}
	for i, sp := range specs {
		parent := tr.Spans[0]
		if sp.span != "" {
			at := slices.IndexFunc(tr.Spans, func(d store.SpanDetails) bool { return d.SpanID == tr.Trace.TraceID+"/"+sp.span })
			parent = tr.Spans[at]
		}
		sc := store.ScoreSpan{
			Score: store.Score{
				MonitorID: sp.monitor, RunID: sp.run, Evaluator: sp.evaluator, Level: sp.level, TraceID: tr.Trace.TraceID,
				Value: sp.value, SkipReason: sp.skip, SpanLabel: sp.label, At: parent.StartTime, ScoredAt: scoresAt.Add(sp.after),
			},
			ID: fmt.Sprintf("%s/score-%s-%s-%d", tr.Trace.TraceID, sp.monitor, sp.run, i), ParentSpanID: parent.SpanID,
		}
		if sp.value != nil {
			sc.Explanation = "because " + sp.evaluator
		}
		d := sc.Details()
		if sp.unlabelled {
			d.ResourceAttributes = nil
		}
		sd.Spans = append(sd.Spans, d)
	}
	return sd
}

// scoreReader is s as a score reader, or the test is skipped.
func scoreReader(t *testing.T, s store.TraceStore) store.ScoreReader {
	t.Helper()
	r, ok := s.(store.ScoreReader)
	if !ok {
		t.Skip("the store reads no scores")
	}
	return r
}

// traceMethods are the TraceStore and NewestSpanReader methods traceReads calls.
var traceMethods = []string{"GetSpanDetails", "NewestSpan", "QuerySpansByTrace", "QueryTraceSpans", "QueryTraces"}

// testEveryTraceQueryIsChecked fails when a trace store gains a method traceReads doesn't call, so no new query is
// left out of the check that score spans change nothing.
func testEveryTraceQueryIsChecked(t *testing.T) {
	var got []string
	for _, typ := range []reflect.Type{reflect.TypeFor[store.TraceStore](), reflect.TypeFor[store.NewestSpanReader]()} {
		for i := range typ.NumMethod() {
			got = append(got, typ.Method(i).Name)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, traceMethods) {
		t.Errorf("trace store methods = %v, traceReads calls %v: call the new one in traceReads and list it in traceMethods", got, traceMethods)
	}
}

// skipFilters are the trace filters whose answers score spans must not change.
var skipFilters = []store.TraceFilters{
	{},
	{Status: "error"},
	{Status: "ok"},
	{MinDurationMs: i64(2_000)},
	{MinSpanCount: i64(1)},
	{MinSpanCount: i64(2)},
	{MinSpanCount: i64(3)},
	{MinSpanCount: i64(4)},
	{MinSpanCount: i64(5)},
	{MinTokens: i64(0)},
	{MinTokens: i64(500)},
	{Model: "gpt"},
	{ConversationID: "conv-1"},
	{MissingConversationID: true},
	{Tool: "search"},
	{ToolError: true},
	{MCPServer: "docs"},
}

// traceReads is what every trace query answers for sc about the traces of seeds.
func traceReads(t *testing.T, s store.TraceStore, sc store.Scope, seeds []Seed) map[string]any {
	t.Helper()
	ctx := context.Background()
	out := map[string]any{}
	keep := func(name string, v any, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out[name] = v
	}
	for i, f := range skipFilters {
		for _, order := range []string{"asc", "desc"} {
			page, err := s.QueryTraces(ctx, sc, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 100, SortOrder: order, Filters: f})
			keep(fmt.Sprintf("QueryTraces %d %s", i, order), page, err)
		}
	}
	var ids []string
	for _, sd := range seeds {
		id := sd.Trace.TraceID
		ids = append(ids, id)
		q := store.SpanQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 100, SortOrder: "asc", IncludeAttributes: true}
		page, err := s.QueryTraceSpans(ctx, sc, id, q)
		keep("QueryTraceSpans "+id, page, err)
		for _, d := range sd.Spans {
			details, err := s.GetSpanDetails(ctx, sc, id, d.SpanID)
			keep("GetSpanDetails "+d.SpanID, details, err)
		}
	}
	pages, err := s.QuerySpansByTrace(ctx, sc, ids, store.SpanQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 2, SortOrder: "desc"})
	keep("QuerySpansByTrace", pages, err)
	if r, ok := s.(store.NewestSpanReader); ok {
		newest, err := r.NewestSpan(ctx, windowStart, windowEnd.Add(72*time.Hour))
		keep("NewestSpan", newest, err)
	}
	return out
}

// testTraceQueriesSkipScoreSpans reads the same traces from a store without scores and from one where every span and
// every trace was scored, twice, and where an agent sent a span in the score scope: every trace query answers the
// same, span counts, span trees, inputs and outputs and the minimum-spans filter included, and no score span is read
// as a span.
func testTraceQueriesSkipScoreSpans(t *testing.T, newStore NewStore) {
	sc := scopeFor("org-a")
	seeds, _ := overviewTraces(sc)
	seeds = append(seeds, filterTraces(sc, "f-")...)
	scored := slices.Clone(seeds)
	var scoreIDs [][2]string
	for _, tr := range seeds {
		specs := []scoreSpec{
			{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.5)},
			{monitor: "mon-1", run: "run-2", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.9), after: time.Hour},
			{monitor: "mon-1", run: "run-1", evaluator: "Faked", level: store.LevelTrace, value: f64(1), unlabelled: true},
		}
		for _, d := range tr.Spans {
			id := d.SpanID[len(tr.Trace.TraceID)+1:]
			specs = append(specs, scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: id, skip: "no output"})
		}
		sd := scoreSeed(tr, specs...)
		for _, d := range sd.Spans {
			scoreIDs = append(scoreIDs, [2]string{tr.Trace.TraceID, d.SpanID})
		}
		scored = append(scored, sd)
	}
	want := traceReads(t, newStore(t, seeds), sc, seeds)
	s := newStore(t, scored)
	got := traceReads(t, s, sc, seeds)
	for name, w := range want {
		if !reflect.DeepEqual(got[name], w) {
			t.Errorf("%s changed once the traces were scored:\n got %s\nwant %s", name, dump(got[name]), dump(w))
		}
	}
	for _, id := range scoreIDs {
		if _, err := s.GetSpanDetails(context.Background(), sc, id[0], id[1]); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("GetSpanDetails of score span %s = %v, want ErrNotFound", id[1], err)
		}
	}
}

// dump prints v with what its pointers point at.
func dump(v any) string {
	switch p := v.(type) {
	case *store.TracePage:
		total := "nil"
		if p.Total != nil {
			total = fmt.Sprint(*p.Total)
		}
		out := fmt.Sprintf("total %s, next %q:", total, p.NextCursor)
		for _, tr := range p.Traces {
			out += fmt.Sprintf(" {%s spans=%d status=%v tokens=%v in=%q out=%q %v %v}", tr.TraceID, tr.SpanCount, deref2(tr.Status), deref2(tr.Tokens), tr.Input, tr.Output, tr.StartTime, tr.EndTime)
		}
		return out
	case *store.SpanPage:
		return fmt.Sprintf("%+v", *p)
	case map[string]*store.SpanPage:
		out := ""
		for id, page := range p {
			out += fmt.Sprintf(" %s: %+v", id, *page)
		}
		return out
	case *store.SpanDetails:
		return fmt.Sprintf("%+v", *p)
	}
	return fmt.Sprintf("%+v", v)
}

// deref2 is what p points at, or nil.
func deref2[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

// scoreKey names a score in a test's expectations.
func scoreKey(sc store.Score) string {
	v := "skipped:" + sc.SkipReason
	if sc.Value != nil {
		v = fmt.Sprint(*sc.Value)
	}
	return fmt.Sprintf("%s %s %s %s %s %s=%s", sc.TraceID, sc.MonitorID, sc.RunID, sc.Evaluator, sc.Level, sc.SpanID, v)
}

func scoreKeys(scores []store.Score) []string {
	out := make([]string, len(scores))
	for i, sc := range scores {
		out[i] = scoreKey(sc)
	}
	return out
}

// scoredTraces are two traces of sc: "a" starts an hour into the window and "b" two hours in.
func scoredTraces(sc store.Scope) (a, b Seed) {
	mk := func(id string, start time.Time) Seed {
		return traceSeed(sc, id, start,
			spanSpec{id: "r", name: "invoke_agent bot", dur: 3 * time.Second},
			spanSpec{id: "c1", parent: "r", name: "chat gpt-4o", at: time.Second, dur: time.Second, attrs: usage(10, 5)},
			spanSpec{id: "c2", parent: "r", name: "chat gpt-4o", at: 2 * time.Second, dur: time.Second, attrs: usage(10, 5)})
	}
	return mk("a", windowStart.Add(time.Hour)), mk("b", windowStart.Add(2*time.Hour))
}

// testTraceScores reads a trace's scores: of a span scored twice the newer score, both monitors' scores of one span,
// a skipped score with its reason, and none of a monitor not asked for, of a span an agent sent in the score scope,
// of another organization or of another agent.
func testTraceScores(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	sc := scopeFor("org-a")
	a, b := scoredTraces(sc)
	other := scopeFor("org-b")
	oa, _ := scoredTraces(other)
	sibling := store.Scope{OrgID: sc.OrgID, ProjectID: sc.ProjectID, AgentID: "agent-2"}
	sa := traceSeed(sibling, "s", windowStart.Add(time.Hour), spanSpec{id: "r", name: "invoke_agent pal", dur: time.Second})
	s := newStore(t, []Seed{
		a, b, oa, sa,
		scoreSeed(a,
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.2)},
			scoreSpec{monitor: "mon-1", run: "run-2", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.8), after: time.Hour},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: "c1", value: f64(1), label: "gpt-4o"},
			scoreSpec{monitor: "mon-1", run: "run-2", evaluator: "Safe", level: store.LevelLLM, span: "c1", skip: "no output", label: "gpt-4o", after: time.Hour},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: "c2", value: f64(0.5), label: "gpt-4o"},
			scoreSpec{monitor: "mon-2", run: "run-9", evaluator: "Safe", level: store.LevelLLM, span: "c1", value: f64(0.25), label: "gpt-4o"},
			scoreSpec{monitor: "mon-gone", run: "run-7", evaluator: "Helpful", level: store.LevelTrace, value: f64(0)},
			scoreSpec{monitor: "mon-1", run: "run-3", evaluator: "Helpful", level: store.LevelTrace, value: f64(1), after: 2 * time.Hour, unlabelled: true},
		),
		scoreSeed(b, scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.6)}),
		scoreSeed(oa, scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.1)}),
		scoreSeed(sa, scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.3)}),
	})
	r := scoreReader(t, s)
	monitors := []string{"mon-1", "mon-2"}
	q := store.TraceScoreQuery{TraceIDs: []string{"a", "b", "s"}, MonitorIDs: monitors, StartTime: windowStart, EndTime: windowEnd}
	got, err := r.TraceScores(ctx, sc, q)
	if err != nil {
		t.Fatalf("TraceScores: %v", err)
	}
	want := []string{
		"a mon-1 run-2 Helpful trace =0.8",
		"a mon-1 run-2 Safe llm a/c1=skipped:no output",
		"a mon-1 run-1 Safe llm a/c2=0.5",
		"a mon-2 run-9 Safe llm a/c1=0.25",
		"b mon-1 run-1 Helpful trace =0.6",
	}
	if !slices.Equal(scoreKeys(got), want) {
		t.Fatalf("TraceScores =\n%v, want\n%v", scoreKeys(got), want)
	}
	first := got[0]
	if first.Explanation != "because Helpful" || !first.At.Equal(a.Trace.StartTime) || !first.ScoredAt.Equal(scoresAt.Add(time.Hour)) {
		t.Errorf("the trace's score = %+v, want its explanation, the trace's start and when it was scored", first)
	}
	if got[2].SpanLabel != "gpt-4o" || !got[2].At.Equal(a.Trace.StartTime.Add(2*time.Second)) {
		t.Errorf("a span's score = %+v, want its label and the span's start", got[2])
	}

	for name, tc := range map[string]struct {
		sc   store.Scope
		q    store.TraceScoreQuery
		want []string
	}{
		"no monitor":                        {sc, store.TraceScoreQuery{TraceIDs: []string{"a"}}, nil},
		"a monitor that is gone, asked for": {sc, store.TraceScoreQuery{TraceIDs: []string{"a"}, MonitorIDs: []string{"mon-gone"}}, []string{"a mon-gone run-7 Helpful trace =0"}},
		"no trace":                          {sc, store.TraceScoreQuery{MonitorIDs: monitors}, nil},
		"another organization":              {other, store.TraceScoreQuery{TraceIDs: []string{"a", "b"}, MonitorIDs: monitors}, []string{"a mon-1 run-1 Helpful trace =0.1"}},
		"another agent":                     {sibling, store.TraceScoreQuery{TraceIDs: []string{"a", "s"}, MonitorIDs: monitors}, []string{"s mon-1 run-1 Helpful trace =0.3"}},
		"a window before the traces":        {sc, store.TraceScoreQuery{TraceIDs: []string{"a"}, MonitorIDs: monitors, StartTime: windowStart.Add(-72 * time.Hour), EndTime: windowStart.Add(-48 * time.Hour)}, nil},
	} {
		got, err := r.TraceScores(ctx, tc.sc, tc.q)
		if err != nil || !slices.Equal(scoreKeys(got), tc.want) && (len(got) > 0 || len(tc.want) > 0) {
			t.Errorf("%s: TraceScores = %v, %v; want %v", name, scoreKeys(got), err, tc.want)
		}
	}
	if _, err := r.TraceScores(ctx, store.Scope{}, q); !errors.Is(err, store.ErrMissingOrg) {
		t.Errorf("TraceScores with no organization = %v, want ErrMissingOrg", err)
	}
}

// testScoreFilter lists the traces with a score that meets the bounds: a replaced score and a skipped one never
// match, the level picks the trace's own scores or its spans', and only the given monitors' scores count.
func testScoreFilter(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	sc := scopeFor("org-a")
	a, b := scoredTraces(sc)
	c := traceSeed(sc, "c", windowStart.Add(3*time.Hour), spanSpec{id: "r", name: "invoke_agent bot", dur: time.Second})
	other := scopeFor("org-b")
	oa, _ := scoredTraces(other)
	s := newStore(t, []Seed{
		a, b, c, oa,
		scoreSeed(a,
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.9)},
			scoreSpec{monitor: "mon-1", run: "run-2", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.2), after: time.Hour},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: "c1", value: f64(1)},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: "c2", skip: "no output"},
		),
		scoreSeed(b,
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.7)},
			scoreSpec{monitor: "mon-2", run: "run-9", evaluator: "Brief", level: store.LevelTrace, value: f64(0.1)},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Faked", level: store.LevelTrace, value: f64(0.05), unlabelled: true},
		),
		scoreSeed(c, scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, skip: "no output"}),
		scoreSeed(oa, scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.95)}),
	})
	scoreReader(t, s)
	both := []string{"mon-1", "mon-2"}
	for _, tc := range []struct {
		name     string
		f        store.TraceFilters
		monitors []string
		want     []string
	}{
		{"at least, by the newest score", store.TraceFilters{MinScore: f64(0.5)}, both, []string{"b"}},
		{"at most", store.TraceFilters{MaxScore: f64(0.5)}, both, []string{"a", "b"}},
		{"at most, one monitor", store.TraceFilters{MaxScore: f64(0.15)}, []string{"mon-1"}, nil},
		{"at most, the other monitor", store.TraceFilters{MaxScore: f64(0.15)}, both, []string{"b"}},
		{"a range at its edges", store.TraceFilters{MinScore: f64(0.2), MaxScore: f64(0.7)}, both, []string{"a", "b"}},
		{"an evaluator alone keeps the traces it scored", store.TraceFilters{Evaluator: "Helpful"}, both, []string{"a", "b"}},
		{"an evaluator with a bound", store.TraceFilters{Evaluator: "Brief", MaxScore: f64(0.5)}, both, []string{"b"}},
		{"an unknown evaluator", store.TraceFilters{Evaluator: "Nobody"}, both, nil},
		{"span scores", store.TraceFilters{ScoreLevel: store.ScoreLevelSpan}, both, []string{"a"}},
		{"span scores with a bound", store.TraceFilters{ScoreLevel: store.ScoreLevelSpan, MaxScore: f64(0.9)}, both, nil},
		{"trace scores, named", store.TraceFilters{ScoreLevel: store.ScoreLevelTrace, MinScore: f64(0.7)}, both, []string{"b"}},
		{"with another filter", store.TraceFilters{MinScore: f64(0.1), MinSpanCount: i64(3)}, both, []string{"a", "b"}},
		{"with another filter that keeps none", store.TraceFilters{MinScore: f64(0.1), MinSpanCount: i64(4)}, both, nil},
		{"no monitor", store.TraceFilters{MinScore: f64(0)}, nil, nil},
	} {
		page, err := s.QueryTraces(ctx, sc, store.TraceQuery{
			StartTime: windowStart, EndTime: windowEnd, Limit: 10, SortOrder: "asc", Filters: tc.f, ScoreMonitors: tc.monitors,
		})
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if got := ids(page); !slices.Equal(got, tc.want) && (len(got) > 0 || len(tc.want) > 0) || page.Total == nil || *page.Total != len(tc.want) {
			t.Errorf("%s: traces = %v, total %v; want %v", tc.name, got, deref(page.Total), tc.want)
		}
	}
	// The score filter is part of what a cursor is issued for.
	first, err := s.QueryTraces(ctx, sc, store.TraceQuery{
		StartTime: windowStart, EndTime: windowEnd, Limit: 1, SortOrder: "asc", Filters: store.TraceFilters{MaxScore: f64(0.9)}, ScoreMonitors: both,
	})
	if err != nil || first.NextCursor == "" {
		t.Fatalf("first page = %+v, %v; want a cursor", first, err)
	}
	next, err := s.QueryTraces(ctx, sc, store.TraceQuery{
		StartTime: windowStart, EndTime: windowEnd, Limit: 1, SortOrder: "asc", Filters: store.TraceFilters{MaxScore: f64(0.9)}, ScoreMonitors: both, Cursor: first.NextCursor,
	})
	if err != nil || !slices.Equal(ids(next), []string{"b"}) {
		t.Errorf("second page = %v, %v; want b", ids(next), err)
	}
	_, err = s.QueryTraces(ctx, sc, store.TraceQuery{
		StartTime: windowStart, EndTime: windowEnd, Limit: 1, SortOrder: "asc", Filters: store.TraceFilters{MaxScore: f64(0.8)}, ScoreMonitors: both, Cursor: first.NextCursor,
	})
	if !errors.Is(err, store.ErrCursorFilters) {
		t.Errorf("a cursor with another score bound = %v, want ErrCursorFilters", err)
	}
}

// testRunScores pages one run's scores by evaluator, trace and span: a score a later run replaced is not listed,
// and no other monitor's, run's or agent's score is.
func testRunScores(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	sc := scopeFor("org-a")
	a, b := scoredTraces(sc)
	s := newStore(t, []Seed{
		a, b,
		scoreSeed(a,
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.2)},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: "c1", value: f64(1)},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: "c2", skip: "no output"},
			scoreSpec{monitor: "mon-1", run: "run-2", evaluator: "Safe", level: store.LevelLLM, span: "c2", value: f64(0.4), after: time.Hour},
			scoreSpec{monitor: "mon-2", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.9)},
		),
		scoreSeed(b,
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.6)},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: "c1", value: f64(0.5)},
		),
	})
	r := scoreReader(t, s)
	q := store.RunScoreQuery{MonitorID: "mon-1", RunID: "run-1", StartTime: windowStart, EndTime: windowEnd, Limit: 3}
	page, err := r.RunScores(ctx, sc, q)
	if err != nil {
		t.Fatalf("RunScores: %v", err)
	}
	want := []string{
		"a mon-1 run-1 Helpful trace =0.2", "b mon-1 run-1 Helpful trace =0.6", "a mon-1 run-1 Safe llm a/c1=1", "b mon-1 run-1 Safe llm b/c1=0.5",
	}
	if !slices.Equal(scoreKeys(page.Scores), want[:3]) || page.NextCursor == "" {
		t.Fatalf("first page = %v, cursor %q; want %v and a cursor", scoreKeys(page.Scores), page.NextCursor, want[:3])
	}
	q.Cursor = page.NextCursor
	if page, err = r.RunScores(ctx, sc, q); err != nil || !slices.Equal(scoreKeys(page.Scores), want[3:]) || page.NextCursor != "" {
		t.Errorf("second page = %+v, %v; want %v and no cursor", page, err, want[3:])
	}
	q.Cursor = "not a cursor"
	if _, err := r.RunScores(ctx, sc, q); !errors.Is(err, store.ErrInvalidCursor) {
		t.Errorf("RunScores with a bad cursor = %v, want ErrInvalidCursor", err)
	}
	second, err := r.RunScores(ctx, sc, store.RunScoreQuery{MonitorID: "mon-1", RunID: "run-2", StartTime: windowStart, EndTime: windowEnd})
	if err != nil || !slices.Equal(scoreKeys(second.Scores), []string{"a mon-1 run-2 Safe llm a/c2=0.4"}) {
		t.Errorf("the later run's scores = %+v, %v; want the one it gave", second, err)
	}
	for name, q := range map[string]store.RunScoreQuery{
		"another monitor's run of the same ID": {MonitorID: "mon-3", RunID: "run-1", StartTime: windowStart, EndTime: windowEnd},
		"an unknown run":                       {MonitorID: "mon-1", RunID: "run-0", StartTime: windowStart, EndTime: windowEnd},
	} {
		if page, err := r.RunScores(ctx, sc, q); err != nil || len(page.Scores) != 0 {
			t.Errorf("%s: RunScores = %+v, %v; want none", name, page, err)
		}
	}
	if page, err := r.RunScores(ctx, scopeFor("org-b"), store.RunScoreQuery{MonitorID: "mon-1", RunID: "run-1"}); err != nil || len(page.Scores) != 0 {
		t.Errorf("another organization: RunScores = %+v, %v; want none", page, err)
	}
}

// testTraceSeries totals a monitor's scores per trace and evaluator, oldest trace first, for the traces that start
// in the window, by the newest score of each span.
func testTraceSeries(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	sc := scopeFor("org-a")
	a, b := scoredTraces(sc)
	s := newStore(t, []Seed{
		a, b,
		scoreSeed(a,
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.2)},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: "c1", value: f64(1)},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: "c2", value: f64(0)},
			scoreSpec{monitor: "mon-1", run: "run-2", evaluator: "Safe", level: store.LevelLLM, span: "c2", value: f64(0.5), after: time.Hour},
			scoreSpec{monitor: "mon-2", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, value: f64(0.9)},
		),
		scoreSeed(b,
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Helpful", level: store.LevelTrace, skip: "no output"},
			scoreSpec{monitor: "mon-1", run: "run-1", evaluator: "Safe", level: store.LevelLLM, span: "c1", value: f64(0.5)},
		),
	})
	r := scoreReader(t, s)
	show := func(points []store.TracePoint) []string {
		out := make([]string, len(points))
		for i, p := range points {
			out[i] = fmt.Sprintf("%s %s %s count=%d skipped=%d sum=%g", p.TraceID, p.Evaluator, p.At.Sub(windowStart), p.Count, p.Skipped, p.Sum)
		}
		return out
	}
	all := []string{
		"a Helpful 1h0m0s count=1 skipped=0 sum=0.2", "a Safe 1h0m1s count=2 skipped=0 sum=1.5",
		"b Helpful 2h0m0s count=1 skipped=1 sum=0", "b Safe 2h0m1s count=1 skipped=0 sum=0.5",
	}
	for _, tc := range []struct {
		name  string
		q     store.MonitorScoreQuery
		limit int
		want  []string
	}{
		{"all", store.MonitorScoreQuery{MonitorID: "mon-1", StartTime: windowStart, EndTime: windowEnd}, 0, all},
		{"limited", store.MonitorScoreQuery{MonitorID: "mon-1", StartTime: windowStart, EndTime: windowEnd}, 3, all[:3]},
		{"one evaluator", store.MonitorScoreQuery{MonitorID: "mon-1", StartTime: windowStart, EndTime: windowEnd, Evaluators: []string{"Safe"}}, 0, []string{all[1], all[3]}},
		{"one level", store.MonitorScoreQuery{MonitorID: "mon-1", StartTime: windowStart, EndTime: windowEnd, Level: store.LevelTrace}, 0, []string{all[0], all[2]}},
		{"traces that start in the window", store.MonitorScoreQuery{MonitorID: "mon-1", StartTime: windowStart.Add(90 * time.Minute), EndTime: windowEnd}, 0, all[2:]},
		{"a window that ends before a span scored in it starts", store.MonitorScoreQuery{MonitorID: "mon-1", StartTime: windowStart, EndTime: windowStart.Add(time.Hour)}, 0, all[:2]},
		{"another monitor", store.MonitorScoreQuery{MonitorID: "mon-2", StartTime: windowStart, EndTime: windowEnd}, 0, []string{"a Helpful 1h0m0s count=1 skipped=0 sum=0.9"}},
		{"an unknown monitor", store.MonitorScoreQuery{MonitorID: "mon-0", StartTime: windowStart, EndTime: windowEnd}, 0, nil},
	} {
		got, err := r.TraceSeries(ctx, sc, tc.q, tc.limit)
		if err != nil || !slices.Equal(show(got), tc.want) && (len(got) > 0 || len(tc.want) > 0) {
			t.Errorf("%s: TraceSeries = %v, %v; want %v", tc.name, show(got), err, tc.want)
		}
	}
	if got, err := r.TraceSeries(ctx, scopeFor("org-b"), store.MonitorScoreQuery{MonitorID: "mon-1"}, 0); err != nil || len(got) != 0 {
		t.Errorf("another organization: TraceSeries = %v, %v; want none", got, err)
	}
}
