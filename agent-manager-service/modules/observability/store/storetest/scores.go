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
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// ScoreBackend is one backend's stores as its logins hold them: Traces and Reads read, Writes saves scores and
// Deletes deletes them. In memory all four are one store.
type ScoreBackend struct {
	Traces  store.TraceStore
	Reads   store.ScoreStore
	Writes  store.ScoreStore
	Deletes store.ScoreStore
}

// NewScoreBackend returns a backend holding exactly seeds and no score.
type NewScoreBackend func(t *testing.T, seeds []Seed) ScoreBackend

// RunScores runs the score suite against the backend newBackend builds.
func RunScores(t *testing.T, newBackend NewScoreBackend) {
	t.Run("ScoresReadBackAsWritten", func(t *testing.T) { testScoresReadBack(t, newBackend) })
	t.Run("TheNewerRunWins", func(t *testing.T) { testNewerRunWins(t, newBackend) })
	t.Run("RunsThatSawOtherTraceStartsKeepOneScore", func(t *testing.T) { testOtherTraceStarts(t, newBackend) })
	t.Run("ABatchSavedTwiceIsCountedOnce", func(t *testing.T) { testSavedTwice(t, newBackend) })
	t.Run("TwoMonitorsOnASpan", func(t *testing.T) { testTwoMonitors(t, newBackend) })
	t.Run("OnlyTheListedMonitorsScoresAreRead", func(t *testing.T) { testListedMonitors(t, newBackend) })
	t.Run("AnotherScopeReadsNoScore", func(t *testing.T) { testAnotherScope(t, newBackend) })
	t.Run("ScoreFilter", func(t *testing.T) { testScoreFilter(t, newBackend) })
	t.Run("ScoreFilterPagesAreFull", func(t *testing.T) { testScoreFilterPaging(t, newBackend) })
	t.Run("ChartPoints", func(t *testing.T) { testChartPoints(t, newBackend) })
	t.Run("DeleteAgentScores", func(t *testing.T) { testDeleteAgentScores(t, newBackend) })
	t.Run("BadScoresAreRefused", func(t *testing.T) { testScoresRefused(t, newBackend) })
	t.Run("TextIsData", func(t *testing.T) { testScoreTextIsData(t, newBackend) })
}

// scoreAt is when the score suite's traces start: ten o'clock on the window's day.
var scoreAt = windowStart.Add(10 * time.Hour)

// The runs of the score suite: run1 made before run2.
var (
	run1At = scoreAt.Add(time.Hour)
	run2At = scoreAt.Add(2 * time.Hour)
)

func val(v float64) *float64 { return &v }

// traceScore is a trace's own score of v from run, or a skip when v is nil.
func traceScore(monitor, run string, runAt time.Time, evaluator, trace string, start time.Time, v *float64) store.Score {
	sc := store.Score{
		MonitorID: monitor, RunID: run, RunCreatedAt: runAt, Evaluator: evaluator, Level: store.LevelTrace,
		TraceID: trace, Value: v, TraceStart: start, ScoredAt: runAt.Add(time.Minute),
	}
	if v == nil {
		sc.SkipReason = "nothing to judge"
	} else {
		sc.Explanation = fmt.Sprintf("%s gave %s %v", evaluator, trace, *v)
	}
	return sc
}

// spanScore is an LLM span's score of v from run, labelled with its model.
func spanScore(monitor, run string, runAt time.Time, evaluator, trace, span string, start time.Time, v *float64) store.Score {
	sc := traceScore(monitor, run, runAt, evaluator, trace, start, v)
	sc.Level, sc.SpanID, sc.SpanLabel = store.LevelLLM, span, "gpt-4o"
	return sc
}

// write saves scores under s as the backend's writer, or fails the test.
func write(t *testing.T, b ScoreBackend, s store.Scope, scores ...store.Score) {
	t.Helper()
	if err := b.Writes.WriteScores(context.Background(), s, scores); err != nil {
		t.Fatalf("WriteScores: %v", err)
	}
}

// sameScores fails unless got holds want in order.
func sameScores(t *testing.T, what string, got, want []store.Score) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d scores %s, want %d %s", what, len(got), describe(got), len(want), describe(want))
	}
	for i := range got {
		g, w := got[i], want[i]
		for _, at := range [][2]time.Time{{g.TraceStart, w.TraceStart}, {g.RunCreatedAt, w.RunCreatedAt}, {g.ScoredAt, w.ScoredAt}} {
			if !at[0].Equal(at[1]) {
				t.Errorf("%s: score %d has time %s, want %s", what, i, at[0], at[1])
			}
		}
		g.TraceStart, g.RunCreatedAt, g.ScoredAt, w.TraceStart, w.RunCreatedAt, w.ScoredAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}
		gv, wv := g.Value, w.Value
		g.Value, w.Value = nil, nil
		if g != w || (gv == nil) != (wv == nil) || (gv != nil && *gv != *wv) {
			t.Errorf("%s: score %d = %s, want %s", what, i, describe(got[i:i+1]), describe(want[i:i+1]))
		}
	}
}

// describe is scores as a test failure shows them.
func describe(scores []store.Score) string {
	out := "["
	for _, s := range scores {
		v := "skipped"
		if s.Value != nil {
			v = fmt.Sprint(*s.Value)
		}
		out += fmt.Sprintf("{%s %s %s %s %q %q %s %q %q %q %s} ", s.MonitorID, s.RunID, s.Evaluator, s.Level, s.TraceID, s.SpanID, v,
			s.Explanation, s.SkipReason, s.SpanLabel, s.TraceStart.Format(time.RFC3339Nano))
	}
	return out + "]"
}

// traceScores reads traceIDs' scores of monitors with no window.
func traceScores(t *testing.T, b ScoreBackend, s store.Scope, monitors []string, traceIDs ...string) []store.Score {
	t.Helper()
	got, err := b.Reads.TraceScores(context.Background(), s, monitors, traceIDs, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("TraceScores: %v", err)
	}
	return got
}

// runScores reads all of a run's scores in one page.
func runScores(t *testing.T, b ScoreBackend, s store.Scope, monitor, run string) []store.Score {
	t.Helper()
	got, err := b.Reads.RunScores(context.Background(), s, monitor, run, nil, 1000)
	if err != nil {
		t.Fatalf("RunScores: %v", err)
	}
	return got
}

// totals reads traceIDs' totals of monitors with no window.
func totals(t *testing.T, b ScoreBackend, s store.Scope, monitors []string, traceIDs ...string) []store.ScoreTotal {
	t.Helper()
	got, err := b.Reads.TraceTotals(context.Background(), s, monitors, traceIDs, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("TraceTotals: %v", err)
	}
	return got
}

// points reads a monitor's chart points over the score suite's day.
func points(t *testing.T, b ScoreBackend, s store.Scope, monitor string, byMinute bool) []store.ScorePoint {
	t.Helper()
	got, err := b.Reads.ScorePoints(context.Background(), s, store.PointQuery{
		MonitorID: monitor, From: windowStart, To: windowEnd, ByMinute: byMinute, Limit: 1000,
	})
	if err != nil {
		t.Fatalf("ScorePoints: %v", err)
	}
	return got
}

// filtered lists the traces of the window that f keeps, in one page.
func filtered(t *testing.T, b ScoreBackend, s store.Scope, f store.TraceFilters) []string {
	t.Helper()
	page, err := b.Traces.QueryTraces(context.Background(), s, store.TraceQuery{
		StartTime: windowStart, EndTime: windowEnd, Limit: 1000, SortOrder: "asc", Filters: f,
	})
	if err != nil {
		t.Fatalf("QueryTraces: %v", err)
	}
	return ids(page)
}

// scoreSeeds are one-span traces of sc named by ids, a minute apart from scoreAt.
func scoreSeeds(sc store.Scope, ids ...string) []Seed {
	out := make([]Seed, len(ids))
	for i, id := range ids {
		out[i] = traceSeed(sc, id, scoreAt.Add(time.Duration(i)*time.Minute), spanSpec{id: "llm", name: "chat gpt-4o", dur: time.Second})
	}
	return out
}

// testScoresReadBack: a trace's scores and a run's read back as written, by trace, monitor, evaluator and span, and
// by evaluator, trace and span; a run's list goes on after a position.
func testScoresReadBack(t *testing.T, newBackend NewScoreBackend) {
	b := newBackend(t, nil)
	sc := scopeFor("org-a")
	q1 := traceScore("m1", "r1", run1At, "Quality", "t1", scoreAt, val(0.75))
	q2 := traceScore("m1", "r1", run1At, "Quality", "t2", scoreAt.Add(time.Minute), nil)
	short := spanScore("m1", "r1", run1At, "Short", "t1", "s2", scoreAt.Add(123*time.Nanosecond), val(1))
	tone := spanScore("m1", "r1", run1At, "Short", "t1", "s1", scoreAt, val(0))
	write(t, b, sc, short, q2, q1, tone)
	m := []string{"m1"}

	sameScores(t, "TraceScores", traceScores(t, b, sc, m, "t1", "t2", "missing"), []store.Score{q1, tone, short, q2})
	sameScores(t, "TraceScores of t2", traceScores(t, b, sc, m, "t2"), []store.Score{q2})
	sameScores(t, "TraceScores of none", traceScores(t, b, sc, m), nil)
	sameScores(t, "RunScores", runScores(t, b, sc, "m1", "r1"), []store.Score{q1, q2, tone, short})
	page, err := b.Reads.RunScores(context.Background(), sc, "m1", "r1", &store.ScorePosition{Evaluator: "Quality", TraceID: "t2"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sameScores(t, "RunScores after a position", page, []store.Score{tone})
	window, err := b.Reads.TraceScores(context.Background(), sc, m, []string{"t1", "t2"}, scoreAt.Add(time.Second), scoreAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	sameScores(t, "TraceScores of traces that started in a window", window, []store.Score{q2})
}

// testNewerRunWins: a span scored by two runs of one monitor reads as one score, the later run's, also when the
// older run's batch is saved last; the older run lists none of it, and every read counts it once.
func testNewerRunWins(t *testing.T, newBackend NewScoreBackend) {
	sc := scopeFor("org-a")
	b := newBackend(t, scoreSeeds(sc, "t1"))
	older := spanScore("m1", "r1", run1At, "Short", "t1", "t1/llm", scoreAt, val(0.2))
	newer := spanScore("m1", "r2", run2At, "Short", "t1", "t1/llm", scoreAt, val(0.8))
	newer.Explanation = "the rerun"
	write(t, b, sc, newer)
	write(t, b, sc, older)
	m := []string{"m1"}

	sameScores(t, "TraceScores", traceScores(t, b, sc, m, "t1"), []store.Score{newer})
	sameScores(t, "RunScores of the older run", runScores(t, b, sc, "m1", "r1"), nil)
	sameScores(t, "RunScores of the newer run", runScores(t, b, sc, "m1", "r2"), []store.Score{newer})
	if got := totals(t, b, sc, m, "t1"); len(got) != 1 || got[0].Count != 1 || !near(got[0].Sum, 0.8) {
		t.Errorf("TraceTotals = %+v, want one score of 0.8", got)
	}
	if got := points(t, b, sc, "m1", false); len(got) != 1 || got[0].Count != 1 || !near(got[0].Sum, 0.8) {
		t.Errorf("ScorePoints = %+v, want one point of one score of 0.8", got)
	}
	keep := func(min, max float64) store.TraceFilters {
		return store.TraceFilters{Score: &store.ScoreFilter{Level: store.ScoreLevelSpan, Min: val(min), Max: val(max), Monitors: m}}
	}
	if got := filtered(t, b, sc, keep(0, 0.5)); len(got) != 0 {
		t.Errorf("a filter the replaced score meets kept %v", got)
	}
	if got := filtered(t, b, sc, keep(0.5, 1)); !slices.Equal(got, []string{"t1"}) {
		t.Errorf("a filter the newer score meets kept %v, want [t1]", got)
	}
}

// testOtherTraceStarts: two runs that saw a trace start a little apart, on one day or across midnight, keep one
// score, the later run's.
func testOtherTraceStarts(t *testing.T, newBackend NewScoreBackend) {
	sc := scopeFor("org-a")
	midnight := windowStart.Add(24 * time.Hour)
	for name, starts := range map[string][2]time.Time{
		"on one day":        {scoreAt.Add(30 * time.Second), scoreAt},
		"across midnight":   {midnight.Add(20 * time.Second), midnight.Add(-20 * time.Second)},
		"later, not sooner": {scoreAt, scoreAt.Add(40 * time.Second)},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBackend(t, nil)
			newer := spanScore("m1", "r2", run2At, "Short", "t1", "s1", starts[1], val(0.9))
			write(t, b, sc, spanScore("m1", "r1", run1At, "Short", "t1", "s1", starts[0], val(0.1)))
			write(t, b, sc, newer)
			sameScores(t, "TraceScores", traceScores(t, b, sc, []string{"m1"}, "t1"), []store.Score{newer})
			sameScores(t, "RunScores of the older run", runScores(t, b, sc, "m1", "r1"), nil)
			got, err := b.Reads.ScorePoints(context.Background(), sc, store.PointQuery{
				MonitorID: "m1", From: starts[0].Add(-time.Hour), To: starts[0].Add(time.Hour), Limit: 10,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].Count != 1 || !near(got[0].Sum, 0.9) {
				t.Errorf("ScorePoints = %+v, want one point of the newer score", got)
			}
		})
	}
}

// testSavedTwice: saving a batch again adds no score and doubles no total.
func testSavedTwice(t *testing.T, newBackend NewScoreBackend) {
	b := newBackend(t, nil)
	sc := scopeFor("org-a")
	batch := []store.Score{
		traceScore("m1", "r1", run1At, "Quality", "t1", scoreAt, val(0.5)),
		spanScore("m1", "r1", run1At, "Short", "t1", "s1", scoreAt, val(1)),
		traceScore("m1", "r1", run1At, "Quality", "t2", scoreAt, nil),
	}
	write(t, b, sc, batch...)
	write(t, b, sc, batch...)
	if got := traceScores(t, b, sc, []string{"m1"}, "t1", "t2"); len(got) != 3 {
		t.Errorf("TraceScores = %s, want the batch's 3", describe(got))
	}
	if got := runScores(t, b, sc, "m1", "r1"); len(got) != 3 {
		t.Errorf("RunScores = %s, want the batch's 3", describe(got))
	}
	want := []store.ScoreTotal{
		{TraceID: "t1", MonitorID: "m1", Evaluator: "Quality", Level: store.LevelTrace, Count: 1, Sum: 0.5},
		{TraceID: "t1", MonitorID: "m1", Evaluator: "Short", Level: store.LevelLLM, Count: 1, Sum: 1},
		{TraceID: "t2", MonitorID: "m1", Evaluator: "Quality", Level: store.LevelTrace, Count: 1, Skipped: 1},
	}
	if got := totals(t, b, sc, []string{"m1"}, "t1", "t2"); !slices.EqualFunc(got, want, sameTotal) {
		t.Errorf("TraceTotals = %+v, want %+v", got, want)
	}
	minutes := points(t, b, sc, "m1", true)
	if len(minutes) != 2 || minutes[0].Count != 2 || minutes[0].Skipped != 1 || minutes[1].Count != 1 {
		t.Errorf("minute points = %+v, want Quality's 2 scores and Short's 1", minutes)
	}
}

// testTwoMonitors: two monitors' scores of one span both show; a skipped score has no value and a reason.
func testTwoMonitors(t *testing.T, newBackend NewScoreBackend) {
	b := newBackend(t, nil)
	sc := scopeFor("org-a")
	first := spanScore("m1", "r1", run1At, "Short", "t1", "s1", scoreAt, val(0.4))
	second := spanScore("m2", "r2", run1At, "Short", "t1", "s1", scoreAt, nil)
	second.SkipReason = "the span has no output"
	write(t, b, sc, first, second)
	got := traceScores(t, b, sc, []string{"m1", "m2"}, "t1")
	sameScores(t, "TraceScores", got, []store.Score{first, second})
	if got[1].Value != nil || got[1].SkipReason != "the span has no output" || got[1].Explanation != "" {
		t.Errorf("the skipped score = %s, want no value and its reason", describe(got[1:]))
	}
}

// testListedMonitors: a monitor left out of the list, as a deleted one is, has none of its scores read: not in a
// trace's scores, its totals, a run's scores, the chart or the score filter.
func testListedMonitors(t *testing.T, newBackend NewScoreBackend) {
	sc := scopeFor("org-a")
	b := newBackend(t, scoreSeeds(sc, "t1"))
	write(t, b, sc, traceScore("gone", "r1", run1At, "Quality", "t1", scoreAt, val(0.5)), traceScore("kept", "r2", run1At, "Quality", "t1", scoreAt, val(0.9)))
	kept := []string{"kept"}
	if got := traceScores(t, b, sc, kept, "t1"); len(got) != 1 || got[0].MonitorID != "kept" {
		t.Errorf("TraceScores = %s, want only the kept monitor's", describe(got))
	}
	if got := totals(t, b, sc, kept, "t1"); len(got) != 1 || got[0].MonitorID != "kept" {
		t.Errorf("TraceTotals = %+v, want only the kept monitor's", got)
	}
	if got := traceScores(t, b, sc, nil, "t1"); len(got) != 0 {
		t.Errorf("TraceScores of no monitor = %s, want none", describe(got))
	}
	f := store.TraceFilters{Score: &store.ScoreFilter{Max: val(0.6), Monitors: kept}}
	if got := filtered(t, b, sc, f); len(got) != 0 {
		t.Errorf("the score filter kept %v on a monitor that is not listed", got)
	}
	f.Score.Monitors = nil
	if got := filtered(t, b, sc, f); len(got) != 0 {
		t.Errorf("the score filter with no monitor kept %v", got)
	}
}

// testAnotherScope: another organization's or another agent's Scope reads no score, even with the right monitor,
// run and trace IDs.
func testAnotherScope(t *testing.T, newBackend NewScoreBackend) {
	sc := scopeFor("org-a")
	b := newBackend(t, scoreSeeds(sc, "t1"))
	write(t, b, sc, spanScore("m1", "r1", run1At, "Short", "t1", "t1/llm", scoreAt, val(0.5)))
	otherOrg, otherAgent := scopeFor("org-b"), sc
	otherAgent.AgentID = "agent-2"
	for name, s := range map[string]store.Scope{"the agent's own": sc, "another organization's": otherOrg, "another agent's": otherAgent} {
		want := 0
		if s == sc {
			want = 1
		}
		m := []string{"m1"}
		count := map[string]int{
			"TraceScores": len(traceScores(t, b, s, m, "t1")),
			"TraceTotals": len(totals(t, b, s, m, "t1")),
			"RunScores":   len(runScores(t, b, s, "m1", "r1")),
			"ScorePoints": len(points(t, b, s, "m1", false)),
		}
		count["the score filter"] = len(filtered(t, b, s, store.TraceFilters{Score: &store.ScoreFilter{Level: store.ScoreLevelSpan, Monitors: m}}))
		for read, n := range count {
			if n != want {
				t.Errorf("%s: %s read %d, want %d", name, read, n, want)
			}
		}
	}
	for _, s := range []store.Scope{{}, {OrgID: " ", ProjectID: "project-1", AgentID: "agent-1"}} {
		_, err := b.Reads.TraceScores(context.Background(), s, []string{"m1"}, []string{"t1"}, time.Time{}, time.Time{})
		if !errors.Is(err, store.ErrMissingOrg) {
			t.Errorf("TraceScores with no organization = %v, want ErrMissingOrg", err)
		}
	}
}

// filterSeeds are the score filter's traces: each one's own Quality score and its LLM span's Short score.
func filterSeeds(sc store.Scope) ([]Seed, []store.Score) {
	values := []struct {
		id             string
		quality, short *float64
	}{
		{"a", val(0.1), val(0.9)},
		{"b", val(0.5), val(0.2)},
		{"c", val(0.9), nil},
		{"d", nil, val(0.5)},
		{"e", val(0.3), val(0.3)},
	}
	var seeds []Seed
	var scores []store.Score
	for i, v := range values {
		start := scoreAt.Add(time.Duration(i) * time.Minute)
		seed := traceSeed(sc, v.id, start, spanSpec{id: "root", name: "invoke_agent bot", dur: time.Second},
			spanSpec{id: "llm", parent: "root", name: "chat gpt-4o", dur: time.Second})
		if v.id == "e" {
			seed.Spans[0].Status = &store.SpanStatus{Code: "Error"}
		}
		seeds = append(seeds, seed)
		scores = append(scores, traceScore("m1", "r1", run1At, "Quality", v.id, start, v.quality),
			spanScore("m1", "r1", run1At, "Short", v.id, v.id+"/llm", start, v.short))
	}
	return seeds, scores
}

// testScoreFilter: the score filter keeps the traces with a score at least or at most a bound, of one evaluator, at
// the trace's level or a span's, together with another filter, in either order; a skipped score never matches.
func testScoreFilter(t *testing.T, newBackend NewScoreBackend) {
	sc := scopeFor("org-a")
	seeds, scores := filterSeeds(sc)
	b := newBackend(t, seeds)
	write(t, b, sc, scores...)
	m := []string{"m1"}
	for _, tc := range []struct {
		name string
		f    store.ScoreFilter
		more store.TraceFilters
		want []string
	}{
		{"any trace score", store.ScoreFilter{}, store.TraceFilters{}, []string{"a", "b", "c", "e"}},
		{"at least", store.ScoreFilter{Min: val(0.5)}, store.TraceFilters{}, []string{"b", "c"}},
		{"at most", store.ScoreFilter{Max: val(0.3)}, store.TraceFilters{}, []string{"a", "e"}},
		{"between", store.ScoreFilter{Min: val(0.3), Max: val(0.5)}, store.TraceFilters{}, []string{"b", "e"}},
		{"one evaluator", store.ScoreFilter{Evaluator: "Quality", Min: val(0.9)}, store.TraceFilters{}, []string{"c"}},
		{"another trace level evaluator", store.ScoreFilter{Evaluator: "Short"}, store.TraceFilters{}, nil},
		{"span level", store.ScoreFilter{Level: store.ScoreLevelSpan}, store.TraceFilters{}, []string{"a", "b", "d", "e"}},
		{"span level at most", store.ScoreFilter{Level: store.ScoreLevelSpan, Max: val(0.3)}, store.TraceFilters{}, []string{"b", "e"}},
		{"span level evaluator", store.ScoreFilter{Level: store.ScoreLevelSpan, Evaluator: "Short", Min: val(0.9)}, store.TraceFilters{}, []string{"a"}},
		{"with another filter", store.ScoreFilter{Max: val(0.3)}, store.TraceFilters{Status: "error"}, []string{"e"}},
		{"with another filter that keeps none", store.ScoreFilter{Min: val(0.9)}, store.TraceFilters{Status: "error"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.f
			f.Monitors = m
			filters := tc.more
			filters.Score = &f
			for _, order := range []string{"asc", "desc"} {
				page, err := b.Traces.QueryTraces(context.Background(), sc, store.TraceQuery{
					StartTime: windowStart, EndTime: windowEnd, Limit: 100, SortOrder: order, Filters: filters,
				})
				if err != nil {
					t.Fatalf("QueryTraces: %v", err)
				}
				want := slices.Clone(tc.want)
				if order == "desc" {
					slices.Reverse(want)
				}
				if got := ids(page); !slices.Equal(got, want) {
					t.Errorf("%s: traces = %v, want %v", order, got, want)
				}
				if n := deref(page.Total); n != len(want) {
					t.Errorf("%s: total = %v, want %d", order, n, len(want))
				}
			}
		})
	}
}

// testScoreFilterPaging: a score-filtered list pages as any list does: every page but the last is full, and every
// matching trace is listed once, in the order of the unfiltered list.
func testScoreFilterPaging(t *testing.T, newBackend NewScoreBackend) {
	sc := scopeFor("org-a")
	const n = 41
	seeds := pagingTraces(sc, n)
	var scores []store.Score
	var want []string
	for i, sd := range seeds {
		v := 0.9
		if i%3 != 0 {
			v = 0.1
			want = append(want, sd.Trace.TraceID)
		}
		scores = append(scores, traceScore("m1", "r1", run1At, "Quality", sd.Trace.TraceID, sd.Trace.StartTime, val(v)))
	}
	b := newBackend(t, seeds)
	write(t, b, sc, scores...)
	for _, order := range []string{"asc", "desc"} {
		all := pageAll(t, b.Traces, sc, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 100, SortOrder: order})
		unfiltered := ids(all[0])
		filters := store.TraceFilters{Score: &store.ScoreFilter{Max: val(0.5), Monitors: []string{"m1"}}}
		pages := pageAll(t, b.Traces, sc, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 4, SortOrder: order, Filters: filters})
		var got []string
		for i, p := range pages {
			if i < len(pages)-1 && len(p.Traces) != 4 {
				t.Errorf("%s: page %d holds %d traces, want 4", order, i+1, len(p.Traces))
			}
			got = append(got, ids(p)...)
		}
		inOrder := slices.DeleteFunc(slices.Clone(unfiltered), func(id string) bool { return !slices.Contains(want, id) })
		if !slices.Equal(got, inOrder) {
			t.Errorf("%s: pages list %v, want %v", order, got, inOrder)
		}
	}
}

// testChartPoints: a point per trace holds that trace's scores of one evaluator, and a point per minute the traces
// that started in it, each mean the hand count's; the evaluator and level filters and the limit apply.
func testChartPoints(t *testing.T, newBackend NewScoreBackend) {
	b := newBackend(t, nil)
	sc := scopeFor("org-a")
	// Three traces in one minute and one in the next; a trace's LLM spans are scored too.
	at := func(minute, second int) time.Time {
		return scoreAt.Add(time.Duration(minute)*time.Minute + time.Duration(second)*time.Second)
	}
	write(t, b, sc,
		traceScore("m1", "r1", run1At, "Quality", "t1", at(0, 5), val(1)),
		traceScore("m1", "r1", run1At, "Quality", "t2", at(0, 20), val(0.5)),
		traceScore("m1", "r1", run1At, "Quality", "t3", at(0, 40), nil),
		traceScore("m1", "r1", run1At, "Quality", "t4", at(1, 10), val(0.25)),
		spanScore("m1", "r1", run1At, "Short", "t1", "s1", at(0, 5), val(0)),
		spanScore("m1", "r1", run1At, "Short", "t1", "s2", at(0, 5), val(1)),
		traceScore("m2", "r2", run1At, "Quality", "t1", at(0, 5), val(0)))
	same := func(what string, got, want []store.ScorePoint) {
		t.Helper()
		if !slices.EqualFunc(got, want, func(a, b store.ScorePoint) bool {
			return a.Evaluator == b.Evaluator && a.TraceID == b.TraceID && a.At.Equal(b.At) && a.Count == b.Count &&
				a.Skipped == b.Skipped && near(a.Sum, b.Sum)
		}) {
			t.Errorf("%s = %+v, want %+v", what, got, want)
		}
	}
	point := func(evaluator, trace string, at time.Time, count, skipped int, sum float64) store.ScorePoint {
		return store.ScorePoint{Evaluator: evaluator, TraceID: trace, At: at, Count: count, Skipped: skipped, Sum: sum}
	}
	same("points per trace", points(t, b, sc, "m1", false), []store.ScorePoint{
		point("Quality", "t1", at(0, 5), 1, 0, 1), point("Short", "t1", at(0, 5), 2, 0, 1),
		point("Quality", "t2", at(0, 20), 1, 0, 0.5), point("Quality", "t3", at(0, 40), 1, 1, 0), point("Quality", "t4", at(1, 10), 1, 0, 0.25),
	})
	same("points per minute", points(t, b, sc, "m1", true), []store.ScorePoint{
		point("Quality", "", at(0, 0), 3, 1, 1.5), point("Short", "", at(0, 0), 2, 0, 1), point("Quality", "", at(1, 0), 1, 0, 0.25),
	})
	filtered, err := b.Reads.ScorePoints(context.Background(), sc, store.PointQuery{
		MonitorID: "m1", From: at(0, 10), To: at(1, 59), Evaluators: []string{"Quality"}, Level: store.LevelTrace, Limit: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	same("points in a window, of one evaluator and level, at most 2", filtered, []store.ScorePoint{
		point("Quality", "t2", at(0, 20), 1, 0, 0.5), point("Quality", "t3", at(0, 40), 1, 1, 0),
	})
}

// testDeleteAgentScores: deleting an agent's scores keeps other agents' and other organizations'; deleting them again
// succeeds, and a delete with no organization is refused.
func testDeleteAgentScores(t *testing.T, newBackend NewScoreBackend) {
	b := newBackend(t, nil)
	gone, sameOrg, otherOrg := scopeFor("org-a"), scopeFor("org-a"), scopeFor("org-b")
	sameOrg.AgentID = "agent-2"
	for _, s := range []store.Scope{gone, sameOrg, otherOrg} {
		write(t, b, s, traceScore("m1", "r1", run1At, "Quality", "t1", scoreAt, val(0.5)))
	}
	for range 2 {
		if err := b.Deletes.DeleteAgentScores(context.Background(), gone.OrgID, gone.AgentID); err != nil {
			t.Fatalf("DeleteAgentScores: %v", err)
		}
		for s, want := range map[store.Scope]int{gone: 0, sameOrg: 1, otherOrg: 1} {
			if got := traceScores(t, b, s, []string{"m1"}, "t1"); len(got) != want {
				t.Errorf("%+v has %d scores after the delete, want %d", s, len(got), want)
			}
		}
	}
	if err := b.Deletes.DeleteAgentScores(context.Background(), "", gone.AgentID); !errors.Is(err, store.ErrMissingOrg) {
		t.Errorf("DeleteAgentScores with no organization = %v, want ErrMissingOrg", err)
	}
}

// testScoresRefused: a write with no full Scope, or with a score no store keeps, is refused whole.
func testScoresRefused(t *testing.T, newBackend NewScoreBackend) {
	b := newBackend(t, nil)
	sc := scopeFor("org-a")
	good := traceScore("m1", "r1", run1At, "Quality", "t1", scoreAt, val(0.5))
	bad := map[string]store.Score{}
	for name, change := range map[string]func(*store.Score){
		"a value above 1":         func(s *store.Score) { s.Value = val(1.5) },
		"a value below 0":         func(s *store.Score) { s.Value = val(-0.1) },
		"not a number":            func(s *store.Score) { s.Value = val(math.NaN()) },
		"no value and no skip":    func(s *store.Score) { s.Value = nil },
		"a value and a skip":      func(s *store.Score) { s.SkipReason = "skipped" },
		"no run":                  func(s *store.Score) { s.RunID = "" },
		"no run time":             func(s *store.Score) { s.RunCreatedAt = time.Time{} },
		"a trace score of a span": func(s *store.Score) { s.SpanID = "s1" },
		"an unknown level":        func(s *store.Score) { s.Level = "team" },
		"text that is not UTF-8":  func(s *store.Score) { s.Explanation = "\xff" },
		"no trace start":          func(s *store.Score) { s.TraceStart = time.Time{} },
	} {
		s := good
		change(&s)
		bad[name] = s
	}
	for name, s := range bad {
		if err := b.Writes.WriteScores(context.Background(), sc, []store.Score{good, s}); !errors.Is(err, store.ErrInvalidScore) {
			t.Errorf("%s: WriteScores = %v, want ErrInvalidScore", name, err)
		}
	}
	for _, s := range []store.Scope{{}, {OrgID: "org-a"}, {OrgID: "org-a", ProjectID: "project-1"}} {
		if err := b.Writes.WriteScores(context.Background(), s, []store.Score{good}); err == nil {
			t.Errorf("WriteScores with Scope %+v succeeded", s)
		}
	}
	if got := traceScores(t, b, sc, []string{"m1"}, "t1"); len(got) != 0 {
		t.Errorf("a refused write saved %s", describe(got))
	}
}

// testScoreTextIsData: text with quotes, new lines, SQL and long runs reads back as written.
func testScoreTextIsData(t *testing.T, newBackend NewScoreBackend) {
	b := newBackend(t, nil)
	sc := scopeFor("org-a")
	s := spanScore("m1", "r1", run1At, `it's "fine"`, "t1", "s1", scoreAt, val(0.5))
	s.Explanation = "line one\nline two\t'); DROP TABLE amp_scores; --" + strings.Repeat("é", 5000)
	s.SpanLabel = `model\with\backslashes`
	write(t, b, sc, s)
	sameScores(t, "TraceScores", traceScores(t, b, sc, []string{"m1"}, "t1"), []store.Score{s})
}

// near reports whether got is want, within rounding.
func near(got, want float64) bool { return math.Abs(got-want) < 1e-9 }

// sameTotal compares two totals, their sums within rounding.
func sameTotal(a, b store.ScoreTotal) bool {
	sum := near(a.Sum, b.Sum)
	a.Sum, b.Sum = 0, 0
	return a == b && sum
}
