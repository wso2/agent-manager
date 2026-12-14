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
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// ScoreBackend is a score store and what deletes from it, as one backend's logins hold them.
type ScoreBackend struct {
	Scores  store.ScoreStore
	Cleaner store.Cleaner
}

// NewScoreStore returns a backend that holds no scores.
type NewScoreStore func(t *testing.T) ScoreBackend

// RunScores runs the score suite against the backend newStore builds.
func RunScores(t *testing.T, newStore NewScoreStore) {
	t.Run("WriteThenRead", func(t *testing.T) { testScoresWriteThenRead(t, newStore) })
	t.Run("WritingAgainReplaces", func(t *testing.T) { testScoresReplace(t, newStore) })
	t.Run("RewriteOnAnotherDayReplaces", func(t *testing.T) { testScoresRewriteOnAnotherDay(t, newStore) })
	t.Run("OrgsWithCollidingIDsAreIsolated", func(t *testing.T) { testScoresOrgIsolation(t, newStore) })
	t.Run("EmptyOrgIsRejected", func(t *testing.T) { testScoresEmptyOrg(t, newStore) })
	t.Run("SkippedIsNotZero", func(t *testing.T) { testScoresSkipped(t, newStore) })
	t.Run("HandWorkedTotals", func(t *testing.T) { testScoresHandWorked(t, newStore) })
	t.Run("BucketEdges", func(t *testing.T) { testScoresBucketEdges(t, newStore) })
	t.Run("DeleteAgentAndMonitor", func(t *testing.T) { testScoresDelete(t, newStore) })
	t.Run("RunPages", func(t *testing.T) { testScoresRunPages(t, newStore) })
	t.Run("BadScoresAreRefused", func(t *testing.T) { testScoresRefused(t, newStore) })
	t.Run("TextIsData", func(t *testing.T) { testScoresTextIsData(t, newStore) })
}

// scoreScope is an agent's Scope with the same IDs in every org, so only the org tells two apart.
func scoreScope(org string) store.Scope {
	return store.Scope{OrgID: org, ProjectID: "project-1", AgentID: "agent-1"}
}

// monday is 2026-11-02, a Monday, in UTC.
var monday = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)

func val(v float64) *float64 { return &v }

// traceScore is a trace-level score of v, or skipped when v is nil.
func traceScore(monitor, run, evaluator, trace string, at time.Time, v *float64) store.Score {
	sc := store.Score{
		MonitorID: monitor, RunID: run, Evaluator: evaluator, Level: store.LevelTrace,
		TraceID: trace, Value: v, TraceStart: at,
	}
	if v == nil {
		sc.SkipReason = "nothing to judge"
	} else {
		sc.Explanation = fmt.Sprintf("%s gave %s %v", evaluator, trace, *v)
	}
	return sc
}

// spanScore is a score of v at level for one span with label.
func spanScore(monitor, run, evaluator, level, trace, span, label string, at time.Time, v *float64) store.Score {
	sc := traceScore(monitor, run, evaluator, trace, at, v)
	sc.Level, sc.SpanID, sc.SpanLabel = level, span, label
	return sc
}

// write stores scores under s, or fails the test.
func write(t *testing.T, b ScoreBackend, s store.Scope, scores ...store.Score) {
	t.Helper()
	if err := b.Scores.WriteScores(context.Background(), s, scores); err != nil {
		t.Fatalf("WriteScores: %v", err)
	}
}

// sameScores fails unless got holds want in order, each with a write time want leaves out.
func sameScores(t *testing.T, what string, got, want []store.Score) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d scores %s, want %d %s", what, len(got), describe(got), len(want), describe(want))
	}
	for i := range got {
		g, w := got[i], want[i]
		if g.CreatedAt.IsZero() {
			t.Errorf("%s: score %d has no write time", what, i)
		}
		g.CreatedAt, w.CreatedAt = time.Time{}, time.Time{}
		if !g.TraceStart.Equal(w.TraceStart) {
			t.Errorf("%s: score %d starts at %s, want %s", what, i, g.TraceStart, w.TraceStart)
		}
		g.TraceStart, w.TraceStart = time.Time{}, time.Time{}
		gv, wv := g.Value, w.Value
		g.Value, w.Value = nil, nil
		if g != w || (gv == nil) != (wv == nil) || (gv != nil && *gv != *wv) {
			t.Errorf("%s: score %d = %s, want %s", what, i, describe([]store.Score{got[i]}), describe([]store.Score{want[i]}))
		}
	}
}

// describe is scores in a form a test failure can show.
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

func traceScores(t *testing.T, b ScoreBackend, s store.Scope, traceIDs ...string) []store.Score {
	t.Helper()
	got, err := b.Scores.TraceScores(context.Background(), s, traceIDs)
	if err != nil {
		t.Fatalf("TraceScores: %v", err)
	}
	return got
}

// runScores lists all of a monitor run's scores in one page.
func runScores(t *testing.T, b ScoreBackend, s store.Scope, monitorID, runID string) []store.Score {
	t.Helper()
	page, err := b.Scores.RunScores(context.Background(), s, monitorID, runID, store.ScorePageQuery{})
	if err != nil {
		t.Fatalf("RunScores: %v", err)
	}
	if page.NextCursor != "" {
		t.Errorf("RunScores with no limit has a next page")
	}
	return page.Scores
}

// testScoresWriteThenRead: a trace's and a run's scores read back as written, with an org-only Scope as with the agent's.
func testScoresWriteThenRead(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	sc := scoreScope("org-a")
	at := monday.Add(10 * time.Hour)
	q1 := traceScore("m1", "r1", "Quality", "t1", at, val(0.75))
	q2 := traceScore("m1", "r1", "Quality", "t2", at.Add(time.Minute), nil)
	tool := spanScore("m1", "r1", "Tool use", store.LevelAgent, "t1", "s2", "planner", at, val(1))
	tone := spanScore("m1", "r1", "Tone", store.LevelLLM, "t1", "s1", "openai/gpt-4o", at.Add(123*time.Nanosecond), val(0))
	other := traceScore("m2", "r9", "Accuracy", "t1", at, val(0.5))
	write(t, b, sc, tool, q2, q1, tone, other)

	want := []store.Score{q1, tone, tool, other, q2}
	sameScores(t, "TraceScores", traceScores(t, b, sc, "t1", "t2", "missing"), want)
	sameScores(t, "TraceScores, org only", traceScores(t, b, store.Scope{OrgID: "org-a"}, "t1", "t2"), want)
	sameScores(t, "TraceScores of t2", traceScores(t, b, sc, "t2"), []store.Score{q2})
	sameScores(t, "TraceScores of none", traceScores(t, b, sc), nil)
	sameScores(t, "RunScores", runScores(t, b, sc, "m1", "r1"), []store.Score{q1, q2, tone, tool})
	sameScores(t, "RunScores of another agent", runScores(t, b, store.Scope{OrgID: "org-a", AgentID: "agent-2"}, "m1", "r1"), nil)
	sameScores(t, "TraceScores of another project", traceScores(t, b, store.Scope{OrgID: "org-a", ProjectID: "project-2"}, "t1"), nil)
}

// testScoresReplace: rewriting a score's key replaces it in every read, in one write or across writes; another span or monitor is another score.
func testScoresReplace(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	ctx := context.Background()
	sc := scoreScope("org-a")
	at := monday.Add(10 * time.Hour)
	write(t, b, sc, traceScore("m1", "r1", "Quality", "t1", at, val(0.2)),
		spanScore("m1", "r1", "Tool use", store.LevelAgent, "t1", "s1", "planner", at, val(0.1)))
	write(t, b, sc, traceScore("m1", "r2", "Quality", "t1", at, val(0.4)))
	newest := traceScore("m1", "r3", "Quality", "t1", at, val(0.8))
	newest.Explanation = "the newest"
	moved := sc
	moved.ProjectID = "project-2"
	write(t, b, moved, traceScore("m1", "r3", "Quality", "t1", at, val(0.6)), newest)
	span2 := spanScore("m1", "r3", "Tool use", store.LevelAgent, "t1", "s2", "planner", at, val(1))
	otherMonitor := traceScore("m2", "r4", "Quality", "t1", at, val(0))
	write(t, b, sc, span2, otherMonitor)

	span1 := spanScore("m1", "r1", "Tool use", store.LevelAgent, "t1", "s1", "planner", at, val(0.1))
	want := []store.Score{newest, span1, span2, otherMonitor}
	sameScores(t, "TraceScores", traceScores(t, b, store.Scope{OrgID: "org-a"}, "t1"), want)
	sameScores(t, "TraceScores, the project of the newest", traceScores(t, b, moved, "t1"), []store.Score{newest})
	sameScores(t, "RunScores of a replaced run", runScores(t, b, sc, "m1", "r2"), nil)
	sameScores(t, "RunScores of the first run", runScores(t, b, store.Scope{OrgID: "org-a"}, "m1", "r1"), []store.Score{span1})
	sameScores(t, "RunScores of the newest run", runScores(t, b, store.Scope{OrgID: "org-a"}, "m1", "r3"), []store.Score{newest, span2})

	sum, err := b.Scores.MonitorSummary(ctx, store.Scope{OrgID: "org-a"}, store.MonitorScoreQuery{MonitorID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum) != 2 || sum[0].Evaluator != "Quality" || sum[0].Count != 1 || !near(sum[0].Mean, 0.8) {
		t.Errorf("MonitorSummary = %s, want Quality counted once at 0.8", describeSummary(sum))
	}

	// A skipped score replaces a value, and a value a skipped score.
	skipped := traceScore("m1", "r5", "Quality", "t1", at, nil)
	write(t, b, store.Scope{OrgID: "org-a", ProjectID: "project-1", AgentID: "agent-1"}, skipped)
	sameScores(t, "TraceScores after a skip", traceScores(t, b, sc, "t1")[:1], []store.Score{skipped})
	sum, err = b.Scores.MonitorSummary(ctx, sc, store.MonitorScoreQuery{MonitorID: "m1", Evaluators: []string{"Quality"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum) != 1 || sum[0].Count != 1 || sum[0].Skipped != 1 || sum[0].Mean != nil {
		t.Errorf("MonitorSummary after a skip = %s, want one skipped score and no mean", describeSummary(sum))
	}
	again := traceScore("m1", "r6", "Quality", "t1", at, val(0.3))
	write(t, b, sc, again)
	sameScores(t, "TraceScores after a skip and a value", traceScores(t, b, sc, "t1")[:1], []store.Score{again})
}

// testScoresRewriteOnAnotherDay: a score written again with its trace start a day later is still one score.
func testScoresRewriteOnAnotherDay(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	ctx := context.Background()
	sc := scoreScope("org-a")
	before, after := monday.Add(23*time.Hour), monday.Add(25*time.Hour)
	write(t, b, sc, traceScore("m1", "r1", "Quality", "t1", before, val(0.2)))
	newest := traceScore("m1", "r1", "Quality", "t1", after, val(0.9))
	write(t, b, sc, newest)
	sameScores(t, "TraceScores", traceScores(t, b, sc, "t1"), []store.Score{newest})
	sameScores(t, "RunScores", runScores(t, b, sc, "m1", "r1"), []store.Score{newest})
	both := store.MonitorScoreQuery{MonitorID: "m1", StartTime: before.Add(-time.Hour), EndTime: after.Add(time.Hour)}
	sum, err := b.Scores.MonitorSummary(ctx, sc, both)
	if err != nil {
		t.Fatal(err)
	}
	sameSummary(t, "MonitorSummary over both days", sum, []store.EvaluatorSummary{{Evaluator: "Quality", Level: store.LevelTrace, Count: 1, Mean: val(0.9)}})
}

// testScoresOrgIsolation: two orgs with the same IDs each read only their own scores; an org with none reads nothing.
func testScoresOrgIsolation(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	ctx := context.Background()
	at := monday.Add(10 * time.Hour)
	value := map[string]float64{"org-a": 0.25, "org-b": 0.75}
	for org, v := range value {
		write(t, b, scoreScope(org),
			traceScore("m1", "r1", "Quality", "t1", at, val(v)),
			spanScore("m1", "r1", "Tool use", store.LevelAgent, "t1", "s1", "planner "+org, at, val(v)))
	}
	q := store.MonitorScoreQuery{MonitorID: "m1"}
	for _, org := range []string{"org-a", "org-b", "org-c"} {
		v, has := value[org]
		for _, sc := range []store.Scope{scoreScope(org), {OrgID: org}, {OrgID: org, AgentID: "agent-1"}} {
			check := func(what string, n int, ok bool) {
				t.Helper()
				if !has && n != 0 || has && (n == 0 || !ok) {
					t.Errorf("%s %+v: %s read %d rows, or another org's", org, sc, what, n)
				}
			}
			scores := traceScores(t, b, sc, "t1")
			check("TraceScores", len(scores), len(scores) == 2 && *scores[0].Value == v && scores[1].SpanLabel == "planner "+org)
			run := runScores(t, b, sc, "m1", "r1")
			check("RunScores", len(run), len(run) == 2 && *run[0].Value == v)
			sum, err := b.Scores.MonitorSummary(ctx, sc, q)
			if err != nil {
				t.Fatal(err)
			}
			check("MonitorSummary", len(sum), len(sum) == 2 && near(sum[0].Mean, v) && sum[0].Count == 1)
			series, err := b.Scores.MonitorSeries(ctx, sc, q, store.GranularityDay, 0)
			if err != nil {
				t.Fatal(err)
			}
			check("MonitorSeries", len(series), len(series) == 2 && near(series[0].Mean, v) && series[0].Count == 1)
			labels, err := b.Scores.MonitorBreakdown(ctx, sc, q)
			if err != nil {
				t.Fatal(err)
			}
			check("MonitorBreakdown", len(labels), len(labels) == 1 && labels[0].Label == "planner "+org && near(labels[0].Mean, v))
		}
	}
}

// testScoresEmptyOrg: every read and write with no org is refused.
func testScoresEmptyOrg(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	ctx := context.Background()
	at := monday.Add(10 * time.Hour)
	write(t, b, scoreScope("org-a"), traceScore("m1", "r1", "Quality", "t1", at, val(1)))
	for _, sc := range []store.Scope{{}, {OrgID: " ", ProjectID: "project-1", AgentID: "agent-1"}} {
		q := store.MonitorScoreQuery{MonitorID: "m1"}
		errs := map[string]error{"WriteScores": b.Scores.WriteScores(ctx, sc, []store.Score{traceScore("m1", "r1", "Quality", "t1", at, val(1))})}
		_, errs["TraceScores"] = b.Scores.TraceScores(ctx, sc, []string{"t1"})
		_, errs["RunScores"] = b.Scores.RunScores(ctx, sc, "m1", "r1", store.ScorePageQuery{})
		_, errs["MonitorSummary"] = b.Scores.MonitorSummary(ctx, sc, q)
		_, errs["MonitorSeries"] = b.Scores.MonitorSeries(ctx, sc, q, store.GranularityTrace, 0)
		_, errs["MonitorBreakdown"] = b.Scores.MonitorBreakdown(ctx, sc, q)
		errs["DeleteAgent"] = b.Cleaner.DeleteAgent(ctx, sc.OrgID, "agent-1")
		errs["DeleteMonitor"] = b.Cleaner.DeleteMonitor(ctx, sc.OrgID, "agent-1", "m1")
		for what, err := range errs {
			if !errors.Is(err, store.ErrMissingOrg) {
				t.Errorf("%s with org %q = %v, want ErrMissingOrg", what, sc.OrgID, err)
			}
		}
	}
	if got := traceScores(t, b, scoreScope("org-a"), "t1"); len(got) != 1 {
		t.Errorf("after the refused deletes org-a has %d scores, want 1", len(got))
	}
}

// testScoresSkipped: a skipped score is stored with its reason and counted as skipped, never as zero.
func testScoresSkipped(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	ctx := context.Background()
	sc := scoreScope("org-a")
	at := monday.Add(10 * time.Hour)
	skipped := traceScore("m1", "r1", "Quality", "t2", at, nil)
	skipped.SkipReason = "the trace has no output"
	write(t, b, sc,
		traceScore("m1", "r1", "Quality", "t1", at, val(1)),
		skipped,
		traceScore("m1", "r1", "Quality", "t3", at, val(0.5)),
		traceScore("m1", "r1", "Safety", "t1", at, nil),
		traceScore("m1", "r1", "Safety", "t2", at, nil))
	got := traceScores(t, b, sc, "t2")
	sameScores(t, "TraceScores", got[:1], []store.Score{skipped})
	if got[0].Value != nil || got[0].SkipReason != "the trace has no output" {
		t.Errorf("skipped score = %s, want no value and its reason", describe(got[:1]))
	}
	sum, err := b.Scores.MonitorSummary(ctx, sc, store.MonitorScoreQuery{MonitorID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum) != 2 || sum[0].Count != 3 || sum[0].Skipped != 1 || !near(sum[0].Mean, 0.75) ||
		sum[1].Count != 2 || sum[1].Skipped != 2 || sum[1].Mean != nil {
		t.Errorf("MonitorSummary = %s; want Quality 3 with 1 skipped at 0.75, Safety 2 skipped with no mean", describeSummary(sum))
	}
}

// The hand-worked set's window for monitor m1 of org-a's agent: Monday 10:00 to Wednesday 09:00, both included.
var (
	hwFrom = monday.Add(10 * time.Hour)
	hwTo   = monday.Add(2*24*time.Hour + 9*time.Hour)
	hwT2   = hwFrom.Add(30 * time.Second)
	hwT3   = hwFrom.Add(90 * time.Minute)
)

func handWorkedScores() []store.Score {
	return []store.Score{
		traceScore("m1", "r1", "Quality", "t1", hwFrom, val(0.8)),
		spanScore("m1", "r1", "Tool use", store.LevelAgent, "t1", "s1", "planner", hwFrom, val(1)),
		spanScore("m1", "r1", "Tool use", store.LevelAgent, "t1", "s2", "booker", hwFrom, val(0.5)),
		spanScore("m1", "r1", "Tone", store.LevelLLM, "t1", "s5", "", hwFrom, val(0.9)),
		traceScore("m1", "r1", "Quality", "t2", hwT2, val(0.4)),
		spanScore("m1", "r1", "Tool use", store.LevelAgent, "t2", "s3", "planner", hwT2, nil),
		traceScore("m1", "r1", "Quality", "t3", hwT3, nil),
		spanScore("m1", "r1", "Tool use", store.LevelAgent, "t3", "s4", "booker", hwT3, val(0)),
		traceScore("m1", "r2", "Quality", "t4", hwTo, val(1)),
		// Outside the window, by a nanosecond either way.
		traceScore("m1", "r2", "Quality", "t0", hwFrom.Add(-time.Nanosecond), val(0)),
		traceScore("m1", "r2", "Quality", "t5", hwTo.Add(time.Nanosecond), val(0)),
		// Another monitor's.
		traceScore("m2", "r3", "Quality", "t1", hwFrom, val(0.1)),
	}
}

// testScoresHandWorked: the summary, series and breakdown of a small set match totals worked out by hand.
func testScoresHandWorked(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	ctx := context.Background()
	sc := scoreScope("org-a")
	write(t, b, sc, handWorkedScores()...)
	write(t, b, scoreScope("org-b"), handWorkedScores()...)
	q := store.MonitorScoreQuery{MonitorID: "m1", StartTime: hwFrom, EndTime: hwTo}

	sum, err := b.Scores.MonitorSummary(ctx, sc, q)
	if err != nil {
		t.Fatal(err)
	}
	sameSummary(t, "MonitorSummary", sum, []store.EvaluatorSummary{
		{Evaluator: "Quality", Level: store.LevelTrace, Count: 4, Skipped: 1, Mean: val(2.2 / 3)},
		{Evaluator: "Tone", Level: store.LevelLLM, Count: 1, Skipped: 0, Mean: val(0.9)},
		{Evaluator: "Tool use", Level: store.LevelAgent, Count: 4, Skipped: 1, Mean: val(0.5)},
	})
	only := q
	only.Evaluators = []string{"Tool use", "Tone"}
	sum, err = b.Scores.MonitorSummary(ctx, sc, only)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum) != 2 || sum[0].Evaluator != "Tone" || sum[1].Evaluator != "Tool use" {
		t.Errorf("MonitorSummary of two evaluators = %s", describeSummary(sum))
	}
	only = q
	only.Level = store.LevelTrace
	sum, err = b.Scores.MonitorSummary(ctx, sc, only)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum) != 1 || sum[0].Evaluator != "Quality" {
		t.Errorf("MonitorSummary of trace scores = %s", describeSummary(sum))
	}

	wed := hwTo.Truncate(time.Hour)
	for _, tc := range []struct {
		g     store.Granularity
		limit int
		want  []store.SeriesPoint
	}{
		{store.GranularityTrace, 0, []store.SeriesPoint{
			{Evaluator: "Quality", Time: hwFrom, TraceID: "t1", Count: 1, Mean: val(0.8)},
			{Evaluator: "Quality", Time: hwT2, TraceID: "t2", Count: 1, Mean: val(0.4)},
			{Evaluator: "Quality", Time: hwT3, TraceID: "t3", Count: 1, Skipped: 1},
			{Evaluator: "Quality", Time: hwTo, TraceID: "t4", Count: 1, Mean: val(1)},
			{Evaluator: "Tone", Time: hwFrom, TraceID: "t1", Count: 1, Mean: val(0.9)},
			{Evaluator: "Tool use", Time: hwFrom, TraceID: "t1", Count: 2, Mean: val(0.75)},
			{Evaluator: "Tool use", Time: hwT2, TraceID: "t2", Count: 1, Skipped: 1},
			{Evaluator: "Tool use", Time: hwT3, TraceID: "t3", Count: 1, Mean: val(0)},
		}},
		{store.GranularityTrace, 3, []store.SeriesPoint{
			{Evaluator: "Quality", Time: hwFrom, TraceID: "t1", Count: 1, Mean: val(0.8)},
			{Evaluator: "Quality", Time: hwT2, TraceID: "t2", Count: 1, Mean: val(0.4)},
			{Evaluator: "Quality", Time: hwT3, TraceID: "t3", Count: 1, Skipped: 1},
		}},
		{store.GranularityMinute, 0, []store.SeriesPoint{
			{Evaluator: "Quality", Time: hwFrom, Count: 2, Mean: val(0.6)},
			{Evaluator: "Quality", Time: hwT3, Count: 1, Skipped: 1},
			{Evaluator: "Quality", Time: hwTo.Truncate(time.Minute), Count: 1, Mean: val(1)},
			{Evaluator: "Tone", Time: hwFrom, Count: 1, Mean: val(0.9)},
			{Evaluator: "Tool use", Time: hwFrom, Count: 2, Skipped: 1, Mean: val(0.75)},
			{Evaluator: "Tool use", Time: hwT3, Count: 1, Mean: val(0)},
		}},
		{store.GranularityHour, 0, []store.SeriesPoint{
			{Evaluator: "Quality", Time: hwFrom, Count: 2, Mean: val(0.6)},
			{Evaluator: "Quality", Time: hwFrom.Add(time.Hour), Count: 1, Skipped: 1},
			{Evaluator: "Quality", Time: wed, Count: 1, Mean: val(1)},
			{Evaluator: "Tone", Time: hwFrom, Count: 1, Mean: val(0.9)},
			{Evaluator: "Tool use", Time: hwFrom, Count: 2, Skipped: 1, Mean: val(0.75)},
			{Evaluator: "Tool use", Time: hwFrom.Add(time.Hour), Count: 1, Mean: val(0)},
		}},
		{store.GranularityDay, 0, []store.SeriesPoint{
			{Evaluator: "Quality", Time: monday, Count: 3, Skipped: 1, Mean: val(0.6)},
			{Evaluator: "Quality", Time: monday.AddDate(0, 0, 2), Count: 1, Mean: val(1)},
			{Evaluator: "Tone", Time: monday, Count: 1, Mean: val(0.9)},
			{Evaluator: "Tool use", Time: monday, Count: 3, Skipped: 1, Mean: val(0.375)},
		}},
		{store.GranularityWeek, 0, []store.SeriesPoint{
			{Evaluator: "Quality", Time: monday, Count: 4, Skipped: 1, Mean: val(2.2 / 3)},
			{Evaluator: "Tone", Time: monday, Count: 1, Mean: val(0.9)},
			{Evaluator: "Tool use", Time: monday, Count: 3, Skipped: 1, Mean: val(0.375)},
		}},
	} {
		got, err := b.Scores.MonitorSeries(ctx, sc, q, tc.g, tc.limit)
		if err != nil {
			t.Fatalf("MonitorSeries by %s: %v", tc.g, err)
		}
		sameSeries(t, fmt.Sprintf("MonitorSeries by %s, limit %d", tc.g, tc.limit), got, tc.want)
	}

	labels, err := b.Scores.MonitorBreakdown(ctx, sc, q)
	if err != nil {
		t.Fatal(err)
	}
	sameLabels(t, "MonitorBreakdown", labels, []store.LabelSummary{
		{Label: "", Evaluator: "Tone", Count: 1, Mean: val(0.9)},
		{Label: "booker", Evaluator: "Tool use", Count: 2, Mean: val(0.25)},
		{Label: "planner", Evaluator: "Tool use", Count: 2, Skipped: 1, Mean: val(1)},
	})
	only = q
	only.Level = store.LevelAgent
	labels, err = b.Scores.MonitorBreakdown(ctx, sc, only)
	if err != nil {
		t.Fatal(err)
	}
	if len(labels) != 2 || labels[0].Label != "booker" || labels[1].Label != "planner" {
		t.Errorf("MonitorBreakdown of agent scores = %+v, want booker and planner", labels)
	}

	// The window is open where it is zero, and empty where no trace can start.
	sum, err = b.Scores.MonitorSummary(ctx, sc, store.MonitorScoreQuery{MonitorID: "m1", EndTime: hwFrom})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum) != 3 || sum[0].Evaluator != "Quality" || sum[0].Count != 2 || !near(sum[0].Mean, 0.4) {
		t.Errorf("MonitorSummary up to the window = %s, want Quality t0 and t1", describeSummary(sum))
	}
	far := time.Date(2400, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, q := range []store.MonitorScoreQuery{{MonitorID: "m1", StartTime: far}, {MonitorID: "m1", StartTime: hwTo, EndTime: hwFrom}} {
		sum, err = b.Scores.MonitorSummary(ctx, sc, q)
		if err != nil || len(sum) != 0 {
			t.Errorf("MonitorSummary from %s to %s = %s, %v; want none", q.StartTime, q.EndTime, describeSummary(sum), err)
		}
	}
	if _, err := b.Scores.MonitorSummary(ctx, sc, store.MonitorScoreQuery{}); !errors.Is(err, store.ErrInvalidScoreQuery) {
		t.Errorf("MonitorSummary with no monitor = %v, want ErrInvalidScoreQuery", err)
	}
	if _, err := b.Scores.MonitorSeries(ctx, sc, q, "year", 0); !errors.Is(err, store.ErrInvalidScoreQuery) {
		t.Errorf("MonitorSeries by year = %v, want ErrInvalidScoreQuery", err)
	}
}

// testScoresBucketEdges: buckets are in UTC, hold their start but not their end, and weeks start on Monday.
func testScoresBucketEdges(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	sc := scoreScope("org-a")
	lastSunday := monday.Add(-time.Nanosecond)
	write(t, b, sc,
		traceScore("m1", "r1", "Quality", "sunday", lastSunday, val(0.2)),
		traceScore("m1", "r1", "Quality", "monday", monday, val(0.4)),
		traceScore("m1", "r1", "Quality", "monday-noon", monday.Add(12*time.Hour), val(0.6)))
	for g, want := range map[store.Granularity][]store.SeriesPoint{
		store.GranularityWeek: {
			{Evaluator: "Quality", Time: monday.AddDate(0, 0, -7), Count: 1, Mean: val(0.2)},
			{Evaluator: "Quality", Time: monday, Count: 2, Mean: val(0.5)},
		},
		store.GranularityDay: {
			{Evaluator: "Quality", Time: monday.AddDate(0, 0, -1), Count: 1, Mean: val(0.2)},
			{Evaluator: "Quality", Time: monday, Count: 2, Mean: val(0.5)},
		},
		store.GranularityHour: {
			{Evaluator: "Quality", Time: monday.Add(-time.Hour), Count: 1, Mean: val(0.2)},
			{Evaluator: "Quality", Time: monday, Count: 1, Mean: val(0.4)},
			{Evaluator: "Quality", Time: monday.Add(12 * time.Hour), Count: 1, Mean: val(0.6)},
		},
	} {
		got, err := b.Scores.MonitorSeries(context.Background(), sc, store.MonitorScoreQuery{MonitorID: "m1"}, g, 0)
		if err != nil {
			t.Fatalf("MonitorSeries by %s: %v", g, err)
		}
		sameSeries(t, "MonitorSeries by "+string(g), got, want)
	}
}

// testScoresDelete: deleting a monitor's scores, then an agent's, removes only those; a repeated delete succeeds.
func testScoresDelete(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	ctx := context.Background()
	at := monday.Add(10 * time.Hour)
	a1, b1 := scoreScope("org-a"), scoreScope("org-b")
	a2 := a1
	a2.AgentID = "agent-2"
	for _, sc := range []store.Scope{a1, b1} {
		write(t, b, sc, traceScore("m1", "r1", "Quality", "t1", at, val(1)), traceScore("m2", "r2", "Quality", "t1", at, val(0)))
	}
	write(t, b, a2, traceScore("m1", "r3", "Quality", "t2", at, val(0.5)))

	for range 2 {
		if err := b.Cleaner.DeleteMonitor(ctx, "org-a", "agent-1", "m1"); err != nil {
			t.Fatalf("DeleteMonitor: %v", err)
		}
	}
	monitors := func(sc store.Scope, traceID string) []string {
		var out []string
		for _, s := range traceScores(t, b, sc, traceID) {
			out = append(out, s.MonitorID)
		}
		return out
	}
	if got := monitors(a1, "t1"); len(got) != 1 || got[0] != "m2" {
		t.Errorf("org-a agent-1 after deleting m1 has monitors %v, want m2", got)
	}
	if got := monitors(b1, "t1"); len(got) != 2 {
		t.Errorf("org-b after org-a's monitor delete has monitors %v, want m1 and m2", got)
	}
	if got := monitors(a2, "t2"); len(got) != 1 {
		t.Errorf("org-a agent-2, whose monitor has the same ID, has monitors %v, want m1", got)
	}

	for range 2 {
		if err := b.Cleaner.DeleteAgent(ctx, "org-a", "agent-1"); err != nil {
			t.Fatalf("DeleteAgent: %v", err)
		}
	}
	if got := monitors(a1, "t1"); len(got) != 0 {
		t.Errorf("org-a agent-1 after deleting it has monitors %v, want none", got)
	}
	if got := monitors(b1, "t1"); len(got) != 2 {
		t.Errorf("org-b's agent-1 after org-a's agent delete has monitors %v, want m1 and m2", got)
	}
	if got := monitors(a2, "t2"); len(got) != 1 {
		t.Errorf("org-a agent-2 after agent-1's delete has monitors %v, want m1", got)
	}
}

// testScoresRunPages: a run's scores page in order, those written between pages included, and every page but the
// last is full though another monitor's scores carry the same run ID; a cursor is only a position.
func testScoresRunPages(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	ctx := context.Background()
	sc := scoreScope("org-a")
	at := monday.Add(10 * time.Hour)
	write(t, b, sc,
		traceScore("m1", "r1", "B", "t2", at, val(0.2)),
		traceScore("m1", "r1", "A", "t1", at, val(0.1)),
		spanScore("m1", "r1", "B", store.LevelAgent, "t1", "s2", "x", at, val(0.4)),
		spanScore("m1", "r1", "B", store.LevelAgent, "t1", "s1", "x", at, val(0.3)),
		traceScore("m1", "r1", "C", "t1", at, nil),
		traceScore("m1", "r2", "A", "t9", at, val(1)),
		traceScore("m2", "r1", "A", "t5", at, val(0.9)),
		traceScore("m2", "r1", "B", "t1", at, val(0.9)),
		traceScore("m2", "r1", "B", "t3", at, val(0.9)))
	want := []string{"A/t1/", "B/t1/s1", "B/t1/s2", "B/t2/", "C/t1/", "C/t2/"}
	var got []string
	cursor := ""
	for page := 0; ; page++ {
		p, err := b.Scores.RunScores(ctx, sc, "m1", "r1", store.ScorePageQuery{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		for _, s := range p.Scores {
			got = append(got, s.Evaluator+"/"+s.TraceID+"/"+s.SpanID)
		}
		if p.NextCursor != "" && len(p.Scores) != 2 {
			t.Errorf("page %d has %d scores and a next page, want 2", page, len(p.Scores))
		}
		if page == 0 {
			// Written between pages: one before the cursor, one after.
			write(t, b, sc, traceScore("m1", "r1", "A", "t0", at, val(0.5)), traceScore("m1", "r1", "C", "t2", at, val(0.6)))
			// The cursor with another organization or run still reads only that one.
			for _, other := range []struct {
				sc  store.Scope
				run string
			}{{scoreScope("org-b"), "r1"}, {sc, "r2"}} {
				if q, err := b.Scores.RunScores(ctx, other.sc, "m1", other.run, store.ScorePageQuery{Limit: 2, Cursor: p.NextCursor}); err != nil || len(q.Scores) != 0 {
					t.Errorf("the cursor for %+v run %s = %+v, %v; want no scores", other.sc, other.run, q, err)
				}
			}
		}
		if p.NextCursor == "" {
			break
		}
		if page > len(want) {
			t.Fatal("paging does not end")
		}
		cursor = p.NextCursor
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("pages = %v, want %v", got, want)
	}
	if other := runScores(t, b, sc, "m2", "r1"); len(other) != 3 || other[0].MonitorID != "m2" {
		t.Errorf("the other monitor's run = %d scores, want its 3", len(other))
	}
	for _, bad := range []string{"garbage", "!!", "e30", strings.Repeat("e30", 400)} {
		if _, err := b.Scores.RunScores(ctx, sc, "m1", "r1", store.ScorePageQuery{Limit: 2, Cursor: bad}); !errors.Is(err, store.ErrInvalidCursor) {
			t.Errorf("cursor %.20q = %v, want ErrInvalidCursor", bad, err)
		}
	}
}

// testScoresRefused: a write with any bad score stores none of the batch.
func testScoresRefused(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	ctx := context.Background()
	sc := scoreScope("org-a")
	at := monday.Add(10 * time.Hour)
	good := traceScore("m1", "r1", "Quality", "t1", at, val(1))
	bad := map[string]func(*store.Score){
		"no monitor":              func(s *store.Score) { s.MonitorID = "" },
		"no run":                  func(s *store.Score) { s.RunID = "" },
		"no evaluator":            func(s *store.Score) { s.Evaluator = "" },
		"no trace":                func(s *store.Score) { s.TraceID = "" },
		"no trace start":          func(s *store.Score) { s.TraceStart = time.Time{} },
		"a trace start too late":  func(s *store.Score) { s.TraceStart = time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC) },
		"a trace start in 2106":   func(s *store.Score) { s.TraceStart = time.Date(2106, 1, 1, 0, 0, 0, 0, time.UTC) },
		"before 1970":             func(s *store.Score) { s.TraceStart = time.Date(1969, 12, 31, 23, 59, 59, 0, time.UTC) },
		"an unknown level":        func(s *store.Score) { s.Level = "session" },
		"a span on a trace score": func(s *store.Score) { s.SpanID = "s1" },
		"no span on a span score": func(s *store.Score) { s.Level = store.LevelAgent },
		"a value and a skip":      func(s *store.Score) { s.SkipReason = "why" },
		"neither":                 func(s *store.Score) { s.Value = nil },
		"above 1":                 func(s *store.Score) { s.Value = val(1.5) },
		"below 0":                 func(s *store.Score) { s.Value = val(-0.1) },
		"NaN":                     func(s *store.Score) { s.Value = val(math.NaN()) },
		"text not UTF-8":          func(s *store.Score) { s.Explanation = "bad \xff byte" },
	}
	for name, change := range bad {
		s := good
		change(&s)
		if err := b.Scores.WriteScores(ctx, sc, []store.Score{good, s}); !errors.Is(err, store.ErrInvalidScore) {
			t.Errorf("%s: WriteScores = %v, want ErrInvalidScore", name, err)
		}
	}
	for name, s := range map[string]store.Scope{"no project": {OrgID: "org-a", AgentID: "agent-1"}, "no agent": {OrgID: "org-a", ProjectID: "project-1"}} {
		if err := b.Scores.WriteScores(ctx, s, []store.Score{good}); !errors.Is(err, store.ErrInvalidScore) {
			t.Errorf("%s: WriteScores = %v, want ErrInvalidScore", name, err)
		}
	}
	if got := traceScores(t, b, store.Scope{OrgID: "org-a"}, "t1"); len(got) != 0 {
		t.Errorf("after the refused writes: %s, want none", describe(got))
	}
	write(t, b, sc)
}

// testScoresTextIsData: IDs and names with quotes, SQL, escapes and other scripts are stored and read back as they are.
func testScoresTextIsData(t *testing.T, newStore NewScoreStore) {
	b := newStore(t)
	ctx := context.Background()
	sc := scoreScope("org-a")
	at := monday.Add(10 * time.Hour)
	odd := []string{`it's`, `x' OR '1'='1`, `'); DROP TABLE amp_scores; --`, `back\slash`, "tab\there", "line\nbreak", `{evaluator:String}`, "日本語 ✓"}
	var all []store.Score
	for i, text := range odd {
		s := spanScore(text, text, text, store.LevelAgent, text, text, text, at.Add(time.Duration(i)), val(float64(i)/10))
		s.Explanation = text + " <script>alert(1)</script>"
		write(t, b, sc, s)
		sameScores(t, fmt.Sprintf("TraceScores of %q", text), traceScores(t, b, sc, text), []store.Score{s})
		sameScores(t, fmt.Sprintf("RunScores of %q", text), runScores(t, b, sc, text, text), []store.Score{s})
		sum, err := b.Scores.MonitorSummary(ctx, sc, store.MonitorScoreQuery{MonitorID: text, Evaluators: []string{text}, Level: store.LevelAgent})
		if err != nil || len(sum) != 1 || sum[0].Evaluator != text || sum[0].Count != 1 {
			t.Errorf("MonitorSummary of %q = %s, %v; want its one score", text, describeSummary(sum), err)
		}
		all = append(all, s)
	}
	if got := traceScores(t, b, store.Scope{OrgID: "org-a"}, odd...); len(got) != len(all) {
		t.Errorf("TraceScores of every odd trace = %d scores, want %d", len(got), len(all))
	}
	if got := traceScores(t, b, store.Scope{OrgID: `org-a' OR '1'='1`}, odd...); len(got) != 0 {
		t.Errorf("TraceScores in an org named with SQL = %s, want none", describe(got))
	}
}

// near reports whether got is want, within rounding.
func near(got *float64, want float64) bool {
	return got != nil && math.Abs(*got-want) < 1e-9
}

// sameMean reports whether two means are both nil or near each other.
func sameMean(got, want *float64) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return near(got, *want)
}

func meanText(m *float64) string {
	if m == nil {
		return "none"
	}
	return fmt.Sprint(*m)
}

func describeSummary(sum []store.EvaluatorSummary) string {
	out := ""
	for _, s := range sum {
		out += fmt.Sprintf("{%s %s count %d skipped %d mean %s} ", s.Evaluator, s.Level, s.Count, s.Skipped, meanText(s.Mean))
	}
	return "[" + out + "]"
}

func sameSummary(t *testing.T, what string, got, want []store.EvaluatorSummary) {
	t.Helper()
	ok := len(got) == len(want)
	for i := 0; ok && i < len(got); i++ {
		g, w := got[i], want[i]
		ok = g.Evaluator == w.Evaluator && g.Level == w.Level && g.Count == w.Count && g.Skipped == w.Skipped && sameMean(g.Mean, w.Mean)
	}
	if !ok {
		t.Errorf("%s = %s, want %s", what, describeSummary(got), describeSummary(want))
	}
}

func sameSeries(t *testing.T, what string, got, want []store.SeriesPoint) {
	t.Helper()
	text := func(ps []store.SeriesPoint) string {
		out := ""
		for _, p := range ps {
			out += fmt.Sprintf("{%s %s %q count %d skipped %d mean %s} ", p.Evaluator, p.Time.Format(time.RFC3339Nano), p.TraceID, p.Count, p.Skipped, meanText(p.Mean))
		}
		return "[" + out + "]"
	}
	ok := len(got) == len(want)
	for i := 0; ok && i < len(got); i++ {
		g, w := got[i], want[i]
		ok = g.Evaluator == w.Evaluator && g.Time.Equal(w.Time) && g.TraceID == w.TraceID &&
			g.Count == w.Count && g.Skipped == w.Skipped && sameMean(g.Mean, w.Mean)
	}
	if !ok {
		t.Errorf("%s =\n  %s\nwant\n  %s", what, text(got), text(want))
	}
}

func sameLabels(t *testing.T, what string, got, want []store.LabelSummary) {
	t.Helper()
	ok := len(got) == len(want)
	for i := 0; ok && i < len(got); i++ {
		g, w := got[i], want[i]
		ok = g.Label == w.Label && g.Evaluator == w.Evaluator && g.Count == w.Count && g.Skipped == w.Skipped && sameMean(g.Mean, w.Mean)
	}
	if !ok {
		t.Errorf("%s = %+v, want %+v", what, got, want)
	}
}
