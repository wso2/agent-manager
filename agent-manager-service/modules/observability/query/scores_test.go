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
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// scored is a scoring harness with the user routes over its trace store and database.
type scored struct {
	*scoring
	srv  *Server
	core querytest.Signer
	// h10 is ten o'clock on the day the traces start.
	h10 time.Time
}

// newScored starts a scoring harness and the user routes over it.
func newScored(t *testing.T, db *gorm.DB) *scored {
	t.Helper()
	s := &scored{scoring: newScoring(t, db), core: querytest.NewSigner(t, "k1"), h10: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)}
	s.srv = NewServer(s.traces, fileLogin(loadKeys(t, s.core)), []string{console}, slog.New(slog.DiscardHandler)).ServeRuns(db, s.scores)
	s.srv.now = func() time.Time { return testNow }
	return s
}

// addTraces stores four traces of m's agent with five LLM spans: three traces in the 10 o'clock hour, one in the 11
// o'clock hour, and one in the 12 o'clock hour that has no LLM span.
func (s *scored) addTraces(m monitorCopy) {
	at := func(minute int, second time.Duration) time.Time {
		return s.h10.Add(time.Duration(minute)*time.Minute + second*time.Second)
	}
	s.addTrace(m, 0, at(5, 0), llmSpan(0, 1, at(5, 1), "gpt-4o", 1.0), llmSpan(0, 2, at(5, 2), "claude", 0.0))
	s.addTrace(m, 1, at(20, 0), llmSpan(1, 1, at(20, 1), "gpt-4o", 0.5))
	s.addTrace(m, 2, at(40, 0), llmSpan(2, 1, at(40, 1), "gpt-4o", nil))
	s.addTrace(m, 3, at(70, 0), llmSpan(3, 1, at(70, 1), "gpt-4o", 0.25))
	s.addTrace(m, 4, at(130, 0))
}

// run scores a new run of m over the traces' three hours, and returns it once it ended as done; change, if given,
// edits the rows the tests' runner answers with.
func (s *scored) run(t *testing.T, m monitorCopy, change func(row map[string]any)) string {
	t.Helper()
	return s.score(t, addRunOver(t, s.db, m, s.h10, s.h10.Add(3*time.Hour)), change)
}

// score answers a run's batches as the tests' runner, and returns the run once it ended as done.
func (s *scored) score(t *testing.T, runID string, change func(row map[string]any)) string {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); ; {
		require.True(t, time.Now().Before(end), "the run did not end")
		if run := runNow(t, s.db, runID); run.CompletedAt != nil {
			require.Equal(t, runSuccess, run.State, deref(run.Error))
			return runID
		}
		if j := s.ask(t, "runner-1", 0); j != nil {
			rows := scoreAll(j)
			for _, row := range rows {
				if change != nil {
					change(row)
				}
			}
			require.Equal(t, http.StatusOK, s.answer(t, j.ID, rows))
		}
	}
}

// reader is a token of m's organization that may read traces, monitors and scores.
func (s *scored) reader(t *testing.T, m monitorCopy) string {
	t.Helper()
	return tokenWith(t, s.core, m.OrgID, obsproto.UserTracesScope, obsproto.UserScoresScope, obsproto.UserMonitorReadScope)
}

// params are m's project and agent, the window of the traces' day and more, as a query string.
func (s *scored) params(m monitorCopy, more ...string) string {
	q := url.Values{"projectId": {m.ProjectID}, "agentId": {m.AgentID}}
	q.Set("startTime", s.h10.Add(-10*time.Hour).Format(time.RFC3339))
	q.Set("endTime", s.h10.Add(14*time.Hour).Format(time.RFC3339))
	for i := 0; i+1 < len(more); i += 2 {
		q.Set(more[i], more[i+1])
	}
	return "?" + q.Encode()
}

// read gets a score or trace route as T; it fails the test unless the answer is 200.
func read[T any](t *testing.T, s *scored, token, target string) T {
	t.Helper()
	return decode[T](t, send(s.srv, http.MethodGet, target, token), http.StatusOK)
}

// meanOf is an aggregations' mean, or -1 for null.
func meanOf(agg map[string]any) float64 {
	if v, ok := agg["mean"].(float64); ok {
		return v
	}
	return -1
}

// listedIDs are a trace list's trace IDs.
func listedIDs(l TraceListResponse) []string {
	ids := []string{}
	for _, tr := range l.Traces {
		ids = append(ids, tr.TraceID)
	}
	return ids
}

// TestScoresOfAScoredRunAreRead: once a run scored an agent's traces, a trace's scores show under the span each
// scores, the trace list shows each trace's scores and filters by them, the run lists its scores, and the monitor's
// summary, chart and breakdown show the run's totals: a point per hour for a run over several hours. The trace list,
// its span counts, the span tree and the minimum-spans filter answer as they did before the traces were scored.
func TestScoresOfAScoredRunAreRead(t *testing.T) { eachDB(t, scoresAreRead) }

func scoresAreRead(t *testing.T, db *gorm.DB) {
	s := newScored(t, db)
	m := monitorWith(t, db)
	s.addTraces(m)
	token := s.reader(t, m)
	traces := apiPrefix + "/traces" + s.params(m, "sortOrder", "asc")
	spansOf := func(n int) string { return apiPrefix + "/traces/" + traceID(n) + "/spans" + s.params(m) }
	before := map[string]string{}
	unscored := []string{traces, apiPrefix + "/traces" + s.params(m, "minSpanCount", "3"), apiPrefix + "/traces" + s.params(m, "minSpanCount", "4"), spansOf(0), spansOf(4)}
	for _, target := range unscored {
		w := send(s.srv, http.MethodGet, target, token)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		before[target] = w.Body.String()
	}
	require.Equal(t, []string{traceID(0)}, listedIDs(read[TraceListResponse](t, s, token, apiPrefix+"/traces"+s.params(m, "minSpanCount", "3"))))

	runID := s.run(t, m, nil)

	// Nothing a trace query answers changed: the scores are kept apart from the spans.
	require.Len(t, s.savedScores(t), 10)
	for _, target := range unscored {
		assert.Equal(t, before[target], send(s.srv, http.MethodGet, target, token).Body.String(), target)
	}

	// A trace's scores: its own, then each span's, under the monitor.
	got := read[TraceScoresResponse](t, s, token, apiPrefix+"/traces/"+traceID(0)+"/scores"+s.params(m))
	require.Len(t, got.Monitors, 1)
	mon := got.Monitors[0]
	assert.Equal(t, m.ID, mon.MonitorID)
	require.Len(t, mon.Evaluators, 1)
	assert.Equal(t, "Speed", mon.Evaluators[0].EvaluatorName)
	assert.Equal(t, levelTrace, mon.Evaluators[0].Level)
	assert.InDelta(t, 0.5, *mon.Evaluators[0].Score, 1e-9)
	assert.Equal(t, "half", mon.Evaluators[0].Explanation)
	assert.Equal(t, runID, mon.Evaluators[0].RunID)
	require.Len(t, mon.Spans, 2)
	assert.Equal(t, spanID(0, 1), mon.Spans[0].SpanID)
	assert.Equal(t, "gpt-4o", mon.Spans[0].SpanLabel)
	assert.InDelta(t, 1.0, *mon.Spans[0].Evaluators[0].Score, 1e-9)
	assert.Equal(t, spanID(0, 2), mon.Spans[1].SpanID)
	assert.Equal(t, "claude", mon.Spans[1].SpanLabel)
	assert.InDelta(t, 0.0, *mon.Spans[1].Evaluators[0].Score, 1e-9)
	// The same without a window, and with the span list.
	assert.Equal(t, got, read[TraceScoresResponse](t, s, token, apiPrefix+"/traces/"+traceID(0)+"/scores?projectId="+m.ProjectID+"&agentId="+m.AgentID))
	withSpans := read[SpanListResponse](t, s, token, apiPrefix+"/traces/"+traceID(0)+"/spans"+s.params(m, "includeScores", "true"))
	require.NotNil(t, withSpans.Scores)
	assert.Equal(t, got, *withSpans.Scores)
	assert.Len(t, withSpans.Spans, 3)
	// A skipped score has no value and a reason.
	skipped := read[TraceScoresResponse](t, s, token, apiPrefix+"/traces/"+traceID(2)+"/scores"+s.params(m)).Monitors[0].Spans[0].Evaluators[0]
	assert.Nil(t, skipped.Score)
	assert.Equal(t, "nothing to judge", skipped.SkipReason)

	// The trace list's score column.
	list := read[TraceListResponse](t, s, token, apiPrefix+"/traces"+s.params(m, "sortOrder", "asc", "includeScores", "true"))
	require.Len(t, list.Traces, 5)
	first := list.Traces[0].Scores
	require.NotNil(t, first)
	assert.Equal(t, 3, first.Count)
	assert.InDelta(t, 0.5, *first.Mean, 1e-9)
	require.Len(t, first.Evaluators, 2)
	third := list.Traces[2].Scores
	assert.Equal(t, 2, third.Count)
	assert.Equal(t, 1, third.SkippedCount)
	assert.InDelta(t, 0.5, *third.Mean, 1e-9)
	assert.Nil(t, read[TraceListResponse](t, s, token, traces).Traces[0].Scores, "the list shows scores nobody asked for")

	// The score filter: at least, at most, an evaluator, the trace's own scores or its spans'.
	for name, tc := range map[string]struct {
		filter []string
		want   []string
	}{
		"at least, of a span":         {[]string{"minScore", "0.9", "scoreLevel", "span"}, []string{traceID(0)}},
		"at most, of a span":          {[]string{"maxScore", "0.25", "scoreLevel", "span"}, []string{traceID(0), traceID(3)}},
		"a range, of a span":          {[]string{"minScore", "0.2", "maxScore", "0.6", "scoreLevel", "span"}, []string{traceID(1), traceID(3)}},
		"at least, of the trace":      {[]string{"minScore", "0.5"}, []string{traceID(0), traceID(1), traceID(2), traceID(3), traceID(4)}},
		"above every trace score":     {[]string{"minScore", "0.6"}, []string{}},
		"an evaluator":                {[]string{"evaluator", "Short", "scoreLevel", "span"}, []string{traceID(0), traceID(1), traceID(3)}},
		"an evaluator at its level":   {[]string{"evaluator", "Speed", "scoreLevel", "trace", "maxScore", "0.5"}, []string{traceID(0), traceID(1), traceID(2), traceID(3), traceID(4)}},
		"an evaluator at another":     {[]string{"evaluator", "Speed", "scoreLevel", "span"}, []string{}},
		"with the minimum-spans one":  {[]string{"minScore", "0.5", "minSpanCount", "3"}, []string{traceID(0)}},
		"an evaluator nobody has":     {[]string{"evaluator", "Nobody"}, []string{}},
		"a skipped score never does":  {[]string{"evaluator", "Short", "scoreLevel", "span", "minScore", "0", "maxScore", "0.2"}, []string{traceID(0)}},
		"the export takes it as well": {[]string{"minScore", "0.9", "scoreLevel", "span"}, []string{traceID(0)}},
	} {
		target := apiPrefix + "/traces" + s.params(m, append([]string{"sortOrder", "asc"}, tc.filter...)...)
		if name == "the export takes it as well" {
			export := read[TraceExportResponse](t, s, token, apiPrefix+"/traces/export"+s.params(m, append([]string{"sortOrder", "asc"}, tc.filter...)...))
			require.Len(t, export.Traces, 1, name)
			assert.Len(t, export.Traces[0].Spans, 3, "the export holds a span the trace does not have")
			continue
		}
		assert.Equal(t, tc.want, listedIDs(read[TraceListResponse](t, s, token, target)), name)
	}

	// The run's scores, by evaluator, trace and span, a page at a time.
	runScores := apiPrefix + "/monitors/" + m.ID + "/runs/" + runID + "/scores"
	page := read[RunScoresResponse](t, s, token, runScores+s.params(m, "limit", "6"))
	require.Len(t, page.Scores, 6)
	assert.Equal(t, m.ID, page.MonitorID)
	assert.Equal(t, runID, page.RunID)
	assert.Equal(t, 6, page.Pagination.Limit)
	require.NotEmpty(t, page.Pagination.NextCursor)
	assert.Equal(t, "Short", page.Scores[0].EvaluatorName)
	assert.Equal(t, traceID(0), page.Scores[0].TraceID)
	assert.Equal(t, spanID(0, 1), page.Scores[0].SpanID)
	assert.Equal(t, "gpt-4o", page.Scores[0].SpanLabel)
	assert.Equal(t, formatTime(s.h10.Add(5*time.Minute)), page.Scores[0].TraceStartTime, "a span's score shows its trace's start, not the span's")
	assert.Equal(t, "Speed", page.Scores[5].EvaluatorName)
	assert.Empty(t, page.Scores[5].SpanID)
	rest := read[RunScoresResponse](t, s, token, runScores+s.params(m, "limit", "6", "cursor", page.Pagination.NextCursor))
	require.Len(t, rest.Scores, 4)
	assert.Empty(t, rest.Pagination.NextCursor)
	assert.Equal(t, traceID(4), rest.Scores[3].TraceID)

	// The summary, from the run's totals: counted by hand from the traces.
	summary := read[MonitorScoresResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores"+s.params(m))
	require.Len(t, summary.Evaluators, 2)
	short, speedSum := summary.Evaluators[0], summary.Evaluators[1]
	assert.Equal(t, []any{"Short", levelLLM, 5, 1}, []any{short.EvaluatorName, short.Level, short.Count, short.SkippedCount})
	assert.InDelta(t, (1+0+0.5+0.25)/4, meanOf(short.Aggregations), 1e-6)
	assert.Equal(t, []any{"Speed", levelTrace, 5, 0}, []any{speedSum.EvaluatorName, speedSum.Level, speedSum.Count, speedSum.SkippedCount})
	assert.InDelta(t, 0.5, meanOf(speedSum.Aggregations), 1e-6)
	onlyTrace := read[MonitorScoresResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores"+s.params(m, "level", "trace"))
	require.Len(t, onlyTrace.Evaluators, 1)
	assert.Equal(t, "Speed", onlyTrace.Evaluators[0].EvaluatorName)

	// The chart: a point per hour of trace starts, for each evaluator.
	series := apiPrefix + "/monitors/" + m.ID + "/scores/timeseries"
	byHour := read[TimeSeriesResponse](t, s, token, series+s.params(m, "granularity", "hour"))
	assert.Equal(t, "hour", byHour.Granularity)
	require.Len(t, byHour.Evaluators, 2)
	points := func(resp TimeSeriesResponse, evaluator string) []string {
		var out []string
		for _, e := range resp.Evaluators {
			for _, p := range e.Points {
				if e.EvaluatorName == evaluator {
					out = append(out, fmt.Sprintf("%s %s count=%d skipped=%d mean=%.4f", p.Timestamp, p.TraceID, p.Count, p.SkippedCount, meanOf(p.Aggregations)))
				}
			}
		}
		return out
	}
	hour := func(n int) string { return formatTime(s.h10.Add(time.Duration(n) * time.Hour)) }
	assert.Equal(t, []string{
		hour(0) + "  count=3 skipped=0 mean=0.5000", hour(1) + "  count=1 skipped=0 mean=0.5000", hour(2) + "  count=1 skipped=0 mean=0.5000",
	}, points(byHour, "Speed"))
	assert.Equal(t, []string{hour(0) + "  count=4 skipped=1 mean=0.5000", hour(1) + "  count=1 skipped=0 mean=0.2500"}, points(byHour, "Short"))
	byDay := read[TimeSeriesResponse](t, s, token, series+s.params(m, "granularity", "day", "evaluator", "Speed"))
	assert.Equal(t, []string{formatTime(s.h10.Add(-10*time.Hour)) + "  count=5 skipped=0 mean=0.5000"}, points(byDay, "Speed"))
	require.Len(t, byDay.Evaluators, 1)
	byWeek := read[TimeSeriesResponse](t, s, token, series+s.params(m, "granularity", "week", "evaluator", "Short"))
	assert.Equal(t, []string{"2026-11-02T00:00:00Z  count=5 skipped=1 mean=0.4375"}, points(byWeek, "Short"))
	// With few scored traces and no granularity asked for, a point per trace at the trace's start, from the score store.
	byTrace := read[TimeSeriesResponse](t, s, token, series+s.params(m))
	assert.Equal(t, "trace", byTrace.Granularity)
	assert.Len(t, points(byTrace, "Speed"), 5)
	assert.Equal(t, formatTime(s.h10.Add(5*time.Minute))+" "+traceID(0)+" count=1 skipped=0 mean=0.5000", points(byTrace, "Speed")[0])
	assert.Equal(t, formatTime(s.h10.Add(5*time.Minute))+" "+traceID(0)+" count=2 skipped=0 mean=0.5000", points(byTrace, "Short")[0])
	assert.Equal(t, formatTime(s.h10.Add(40*time.Minute))+" "+traceID(2)+" count=1 skipped=1 mean=-1.0000", points(byTrace, "Short")[2])

	// The breakdown: the LLM spans' scores by model.
	breakdown := read[BreakdownResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores/breakdown"+s.params(m, "level", "llm"))
	require.Len(t, breakdown.Groups, 2)
	assert.Equal(t, "claude", breakdown.Groups[0].Label)
	assert.Equal(t, LabelEvaluator{EvaluatorName: "Short", Mean: f64p(0), Count: 1}, breakdown.Groups[0].Evaluators[0])
	assert.Equal(t, "gpt-4o", breakdown.Groups[1].Label)
	gpt := breakdown.Groups[1].Evaluators[0]
	assert.Equal(t, []any{"Short", 4, 1}, []any{gpt.EvaluatorName, gpt.Count, gpt.SkippedCount})
	assert.InDelta(t, (1+0.5+0.25)/3, *gpt.Mean, 1e-6)
	assert.Empty(t, read[BreakdownResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores/breakdown"+s.params(m, "level", "agent")).Groups)
}

func f64p(v float64) *float64 { return &v }

// TestChartOfAPastMonitorHasAPointPerHour: the one run the scheduler makes for a past monitor over several hours
// shows in the chart as a point per hour of trace starts.
func TestChartOfAPastMonitorHasAPointPerHour(t *testing.T) { eachDB(t, pastMonitorChart) }

func pastMonitorChart(t *testing.T, db *gorm.DB) {
	s := newScored(t, db)
	m := monitorWith(t, db)
	start, end, due := s.h10, s.h10.Add(3*time.Hour), dbx.Now().Add(-time.Second)
	m.Kind, m.IntervalMinutes, m.TraceStart, m.TraceEnd, m.NextRunAt = monitorPast, nil, &start, &end, &due
	require.NoError(t, db.Save(&m).Error)
	s.addTraces(m)

	require.NoError(t, newTestScheduler(db, "q-0", &testClock{t: dbx.Now()}).Tick(context.Background()))
	runs := runsOf(t, db, m.ID)
	require.Len(t, runs, 1)
	assert.Equal(t, []time.Time{start, end}, []time.Time{runs[0].TraceStart.UTC(), runs[0].TraceEnd.UTC()})
	s.score(t, runs[0].ID, nil)

	got := read[TimeSeriesResponse](t, s, s.reader(t, m), apiPrefix+"/monitors/"+m.ID+"/scores/timeseries"+s.params(m, "granularity", "hour", "evaluator", "Speed"))
	require.Len(t, got.Evaluators, 1)
	var points []string
	for _, p := range got.Evaluators[0].Points {
		points = append(points, fmt.Sprintf("%s count=%d", p.Timestamp, p.Count))
	}
	hour := func(n int) string { return formatTime(start.Add(time.Duration(n) * time.Hour)) }
	assert.Equal(t, []string{hour(0) + " count=3", hour(1) + " count=1", hour(2) + " count=1"}, points)
}

// TestOnlyAPastMonitorsNewestRunCounts: a past monitor's window was changed after its first run, so its two runs
// cover windows that overlap without being equal; the summary, the chart and the breakdown count the newest alone,
// so no hour counts twice.
func TestOnlyAPastMonitorsNewestRunCounts(t *testing.T) { eachDB(t, pastMonitorNewestRun) }

func pastMonitorNewestRun(t *testing.T, db *gorm.DB) {
	s := newScored(t, db)
	m := monitorWith(t, db)
	start, end := s.h10, s.h10.Add(3*time.Hour)
	m.Kind, m.IntervalMinutes, m.TraceStart, m.TraceEnd, m.NextRunAt = monitorPast, nil, &start, &end, nil
	require.NoError(t, db.Save(&m).Error)
	s.addTraces(m)
	// The first window was the traces' first two hours; then it was changed to all three.
	s.score(t, addRunOver(t, db, m, start, start.Add(2*time.Hour)), nil)
	s.run(t, m, nil)
	token := s.reader(t, m)

	summary := read[MonitorScoresResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores"+s.params(m))
	require.Len(t, summary.Evaluators, 2)
	for _, e := range summary.Evaluators {
		assert.Equal(t, 5, e.Count, "%s counted an hour twice", e.EvaluatorName)
	}
	chart := read[TimeSeriesResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores/timeseries"+s.params(m, "granularity", "hour", "evaluator", "Speed"))
	require.Len(t, chart.Evaluators, 1)
	var counts []int
	for _, p := range chart.Evaluators[0].Points {
		counts = append(counts, p.Count)
	}
	assert.Equal(t, []int{3, 1, 1}, counts)
	breakdown := read[BreakdownResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores/breakdown"+s.params(m, "level", "llm"))
	require.Len(t, breakdown.Groups, 2)
	assert.Equal(t, 4, breakdown.Groups[1].Evaluators[0].Count)
}

// TestARerunReplacesTheFirstRunInEveryScoreRead: a rerun scores the same spans again. Reads of single scores show
// the newer score, the first run lists none of the scores the rerun replaced, and the summary, the chart and the
// breakdown count the rerun alone, so no number doubles. A newer run over the same window that failed changes nothing.
func TestARerunReplacesTheFirstRunInEveryScoreRead(t *testing.T) { eachDB(t, rerunReplaces) }

func rerunReplaces(t *testing.T, db *gorm.DB) {
	s := newScored(t, db)
	m := monitorWith(t, db)
	s.addTraces(m)
	token := s.reader(t, m)
	first := s.run(t, m, nil)
	// The rerun's judge is kinder: every trace gets 1, and every span the runner scores 0.75.
	second := s.run(t, m, func(row map[string]any) {
		if _, ok := row["score"]; ok {
			row["score"] = 0.75
			if row["level"] == levelTrace {
				row["score"] = 1.0
			}
		}
	})
	// A third run over the window fails with some totals of its own.
	failed := runRow{
		ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: s.h10, TraceEnd: s.h10.Add(3 * time.Hour), Evaluators: m.Evaluators,
		State: runFailed, CreatedAt: dbx.Now().Add(time.Minute),
	}
	require.NoError(t, db.Create(&failed).Error)
	zero := 0
	require.NoError(t, db.Create(&runTotalRow{
		OrgID: m.OrgID, RunID: failed.ID, DisplayName: "Speed", Hour: s.h10, Identifier: "latency_performance", Level: levelTrace, Total: 40, MeanPPM: &zero,
	}).Error)

	trace := read[TraceScoresResponse](t, s, token, apiPrefix+"/traces/"+traceID(0)+"/scores"+s.params(m)).Monitors[0]
	require.Len(t, trace.Evaluators, 1, "the same trace scored twice shows two scores")
	assert.InDelta(t, 1.0, *trace.Evaluators[0].Score, 1e-9)
	assert.Equal(t, second, trace.Evaluators[0].RunID)
	require.Len(t, trace.Spans, 2)
	assert.InDelta(t, 0.75, *trace.Spans[0].Evaluators[0].Score, 1e-9)
	assert.Equal(t, []string{}, listedIDs(read[TraceListResponse](t, s, token, apiPrefix+"/traces"+s.params(m, "maxScore", "0.5"))), "a replaced score still passes the filter")

	scores := func(runID string) []RunScore {
		return read[RunScoresResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/runs/"+runID+"/scores"+s.params(m)).Scores
	}
	assert.Empty(t, scores(first), "the first run lists scores the rerun replaced")
	assert.Len(t, scores(second), 10)

	summary := read[MonitorScoresResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores"+s.params(m))
	require.Len(t, summary.Evaluators, 2)
	assert.Equal(t, 5, summary.Evaluators[0].Count, "Short's scores doubled")
	assert.InDelta(t, 0.75, meanOf(summary.Evaluators[0].Aggregations), 1e-6)
	assert.Equal(t, 5, summary.Evaluators[1].Count, "Speed's scores doubled")
	assert.InDelta(t, 1.0, meanOf(summary.Evaluators[1].Aggregations), 1e-6)
	byHour := read[TimeSeriesResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores/timeseries"+s.params(m, "granularity", "hour", "evaluator", "Speed"))
	require.Len(t, byHour.Evaluators, 1)
	require.Len(t, byHour.Evaluators[0].Points, 3)
	assert.Equal(t, 3, byHour.Evaluators[0].Points[0].Count)
	assert.InDelta(t, 1.0, meanOf(byHour.Evaluators[0].Points[0].Aggregations), 1e-6)
	byTrace := read[TimeSeriesResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores/timeseries"+s.params(m, "granularity", "trace", "evaluator", "Speed"))
	require.Len(t, byTrace.Evaluators[0].Points, 5)
	assert.Equal(t, 1, byTrace.Evaluators[0].Points[0].Count)
	assert.InDelta(t, 1.0, meanOf(byTrace.Evaluators[0].Points[0].Aggregations), 1e-6)
	breakdown := read[BreakdownResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores/breakdown"+s.params(m, "level", "llm"))
	require.Len(t, breakdown.Groups, 2)
	assert.Equal(t, 4, breakdown.Groups[1].Evaluators[0].Count)
	assert.InDelta(t, 0.75, *breakdown.Groups[1].Evaluators[0].Mean, 1e-6)

	// A run over another window adds to the sums.
	next := runRow{
		ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: s.h10.Add(3 * time.Hour), TraceEnd: s.h10.Add(4 * time.Hour),
		Evaluators: m.Evaluators, State: runSuccess, CreatedAt: dbx.Now().Add(2 * time.Minute),
	}
	require.NoError(t, db.Create(&next).Error)
	half := 500_000
	require.NoError(t, db.Create(&runTotalRow{
		OrgID: m.OrgID, RunID: next.ID, DisplayName: "Speed", Hour: s.h10.Add(3 * time.Hour), Identifier: "latency_performance", Level: levelTrace,
		Total: 5, Skipped: 1, Failed: 2, MeanPPM: &half,
	}).Error)
	summary = read[MonitorScoresResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores"+s.params(m, "evaluator", "Speed"))
	require.Len(t, summary.Evaluators, 1)
	assert.Equal(t, 10, summary.Evaluators[0].Count)
	assert.Equal(t, 3, summary.Evaluators[0].SkippedCount, "skipped and failed scores are the ones not scored")
	assert.InDelta(t, (5*1.0+2*0.5)/7, meanOf(summary.Evaluators[0].Aggregations), 1e-6)
	// A window that ends before that hour leaves it out.
	q := url.Values{"projectId": {m.ProjectID}, "agentId": {m.AgentID}, "evaluator": {"Speed"}}
	q.Set("startTime", s.h10.Add(30*time.Minute).Format(time.RFC3339))
	q.Set("endTime", s.h10.Add(2*time.Hour+59*time.Minute).Format(time.RFC3339))
	summary = read[MonitorScoresResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores?"+q.Encode())
	assert.Equal(t, 5, summary.Evaluators[0].Count, "a window counts the whole hours it touches")
}

// TestARerunThatGivesNothingForATraceReplacesItsScore: when the rerun's runner sends nothing back for a trace's
// evaluator, the trace's score read shows the rerun's error row, and a score filter the first score matched no longer
// keeps the trace.
func TestARerunThatGivesNothingForATraceReplacesItsScore(t *testing.T) { eachDB(t, rerunGivesNothing) }

func rerunGivesNothing(t *testing.T, db *gorm.DB) {
	s := newScored(t, db)
	m := monitorWith(t, db)
	s.addTraces(m)
	token := s.reader(t, m)
	filter := apiPrefix + "/traces" + s.params(m, "sortOrder", "asc", "evaluator", "Speed", "minScore", "0.5")
	s.run(t, m, nil)
	require.Contains(t, listedIDs(read[TraceListResponse](t, s, token, filter)), traceID(0))

	// The rerun's runner answers for an evaluator the run doesn't have instead of Speed on the first trace.
	second := s.run(t, m, func(row map[string]any) {
		if row["traceId"] == traceID(0) && row["level"] == levelTrace {
			row["evaluator"] = "Nobody"
		}
	})
	trace := read[TraceScoresResponse](t, s, token, apiPrefix+"/traces/"+traceID(0)+"/scores"+s.params(m)).Monitors[0]
	require.Len(t, trace.Evaluators, 1)
	assert.Equal(t, second, trace.Evaluators[0].RunID)
	assert.Nil(t, trace.Evaluators[0].Score, "the first run's score still shows")
	assert.Equal(t, "error: the runner sent no answer", trace.Evaluators[0].SkipReason)
	assert.NotContains(t, listedIDs(read[TraceListResponse](t, s, token, filter)), traceID(0), "the replaced score still passes the filter")
}

// sibling adds a second monitor of m's agent, with m's evaluators.
func sibling(t *testing.T, db *gorm.DB, m monitorCopy) monitorCopy {
	t.Helper()
	other := addMonitor(t, db, m.OrgID, monitorFuture, at(dbx.Now().Add(time.Hour)), dbx.Now())
	other.ProjectID, other.AgentID, other.Evaluators = m.ProjectID, m.AgentID, m.Evaluators
	require.NoError(t, db.Save(&other).Error)
	return other
}

// TestTwoMonitorsScoresShowAndADeletedMonitorsDoNot: two monitors of one agent score the same spans, and a trace
// shows both monitors' scores. Once one monitor is deleted from the plane's copy, no read shows a score it gave: not
// the trace's scores, the list's score column or the score filter, and its own routes answer 404.
func TestTwoMonitorsScoresShowAndADeletedMonitorsDoNot(t *testing.T) {
	db := planeDB(t)
	s := newScored(t, db)
	m := monitorWith(t, db)
	s.addTraces(m)
	other := sibling(t, db, m)
	token := s.reader(t, m)
	s.run(t, m, nil)
	otherRun := s.run(t, other, func(row map[string]any) {
		if _, ok := row["score"]; ok {
			row["score"] = 0.125
		}
	})

	scores := apiPrefix + "/traces/" + traceID(0) + "/scores" + s.params(m)
	both := read[TraceScoresResponse](t, s, token, scores)
	require.Len(t, both.Monitors, 2)
	bySpan := map[string]float64{}
	for _, mon := range both.Monitors {
		require.Len(t, mon.Spans, 2)
		bySpan[mon.MonitorID] = *mon.Spans[0].Evaluators[0].Score
	}
	assert.Equal(t, map[string]float64{m.ID: 1, other.ID: 0.125}, bySpan, "one span scored by two monitors shows both scores")
	low := apiPrefix + "/traces" + s.params(m, "maxScore", "0.2")
	assert.Len(t, read[TraceListResponse](t, s, token, low).Traces, 5)
	column := apiPrefix + "/traces" + s.params(m, "sortOrder", "asc", "includeScores", "true")
	assert.Equal(t, 6, read[TraceListResponse](t, s, token, column).Traces[0].Scores.Count)

	require.NoError(t, db.Delete(&monitorCopy{}, "id = ?", other.ID).Error)
	left := read[TraceScoresResponse](t, s, token, scores)
	require.Len(t, left.Monitors, 1)
	assert.Equal(t, m.ID, left.Monitors[0].MonitorID)
	assert.Empty(t, read[TraceListResponse](t, s, token, low).Traces, "the deleted monitor's scores still pass the filter")
	assert.Equal(t, 3, read[TraceListResponse](t, s, token, column).Traces[0].Scores.Count)
	gone := apiPrefix + "/monitors/" + other.ID
	for _, target := range []string{
		gone + "/runs/" + otherRun + "/scores" + s.params(m), gone + "/scores" + s.params(m), gone + "/scores/timeseries" + s.params(m),
		gone + "/scores/breakdown" + s.params(m, "level", "llm"),
	} {
		assert.Equal(t, http.StatusNotFound, send(s.srv, http.MethodGet, target, token).Code, target)
	}
}

// scoreTargets are a request to every route and parameter that shows scores, for m and one of its runs.
func (s *scored) scoreTargets(m monitorCopy, runID string) map[string]string {
	mon := apiPrefix + "/monitors/" + m.ID
	return map[string]string{
		"trace scores":  apiPrefix + "/traces/" + traceID(0) + "/scores" + s.params(m),
		"run scores":    mon + "/runs/" + runID + "/scores" + s.params(m),
		"summary":       mon + "/scores" + s.params(m),
		"chart":         mon + "/scores/timeseries" + s.params(m),
		"chart by hour": mon + "/scores/timeseries" + s.params(m, "granularity", "hour"),
		"chart by min":  mon + "/scores/timeseries" + s.params(m, "granularity", "minute"),
		"breakdown":     mon + "/scores/breakdown" + s.params(m, "level", "llm"),
		"list column":   apiPrefix + "/traces" + s.params(m, "includeScores", "true"),
		"span list":     apiPrefix + "/traces/" + traceID(0) + "/spans" + s.params(m, "includeScores", "true"),
		"at least":      apiPrefix + "/traces" + s.params(m, "minScore", "0.5"),
		"at most":       apiPrefix + "/traces" + s.params(m, "maxScore", "0.5"),
		"evaluator":     apiPrefix + "/traces" + s.params(m, "evaluator", "Speed"),
		"score level":   apiPrefix + "/traces" + s.params(m, "scoreLevel", "span"),
		"export filter": apiPrefix + "/traces/export" + s.params(m, "evaluator", "Speed"),
	}
}

// TestScoreReadsNeedThePermission: every route and parameter that shows a score, or says which traces have one,
// refuses no token, an agent key and a heartbeat token with 401, and with 403 a user who may read traces but not
// scores, or scores but not traces; a user who may read both is answered. Another organization's user reads nothing
// of this one's.
func TestScoreReadsNeedThePermission(t *testing.T) {
	db := planeDB(t)
	s := newScored(t, db)
	m := monitorWith(t, db)
	s.addTraces(m)
	runID := s.run(t, m, nil)
	tracesOnly := tokenWith(t, s.core, m.OrgID, obsproto.UserTracesScope, obsproto.UserMonitorReadScope)
	scoresOnly := tokenWith(t, s.core, m.OrgID, obsproto.UserScoresScope, obsproto.UserMonitorReadScope)
	stranger := tokenWith(t, s.core, uuid.NewString(), obsproto.UserTracesScope, obsproto.UserScoresScope, obsproto.UserMonitorReadScope)
	for name, target := range s.scoreTargets(m, runID) {
		for who, token := range map[string]string{
			"no token":          "",
			"an agent key":      s.core.Sign(t, querytest.AgentKey("acme", "shop", "bot", testNow)),
			"a heartbeat token": s.core.Sign(t, querytest.Heartbeat("acme", testNow)),
		} {
			assert.Equal(t, http.StatusUnauthorized, send(s.srv, http.MethodGet, target, token).Code, "%s, %s", name, who)
		}
		for who, token := range map[string]string{"a user who may read traces only": tracesOnly, "a user who may read scores only": scoresOnly} {
			w := send(s.srv, http.MethodGet, target, token)
			assert.Equal(t, http.StatusForbidden, w.Code, "%s, %s: %s", name, who, w.Body.String())
			assert.Contains(t, w.Header().Get("WWW-Authenticate"), "insufficient_scope", "%s, %s", name, who)
			assert.NotContains(t, w.Body.String(), "half", "%s, %s: the answer holds an explanation", name, who)
		}
		assert.Equal(t, http.StatusOK, send(s.srv, http.MethodGet, target, s.reader(t, m)).Code, name)
		// Another organization's user: no such monitor, and no score of this organization's traces.
		w := send(s.srv, http.MethodGet, target, stranger)
		if strings.HasPrefix(target, apiPrefix+"/monitors/") {
			assert.Equal(t, http.StatusNotFound, w.Code, "%s, another organization", name)
		} else {
			assert.NotContains(t, w.Body.String(), "evaluatorName", "%s, another organization", name)
			assert.NotContains(t, w.Body.String(), spanID(0, 0), "%s, another organization", name)
		}
	}
	// A user who may read traces only still reads them, with no score in the answer.
	for _, target := range []string{apiPrefix + "/traces" + s.params(m), apiPrefix + "/traces" + s.params(m, "includeScores", "false"), apiPrefix + "/traces/" + traceID(0) + "/spans" + s.params(m)} {
		w := send(s.srv, http.MethodGet, target, tracesOnly)
		require.Equal(t, http.StatusOK, w.Code, target)
		assert.NotContains(t, w.Body.String(), "scores", target)
	}
}

// TestScoreReadsRefuseWhatTheyCannotAnswer: a bad parameter is a 400, an unknown monitor or run a 404, and a server
// without the plane's database serves no score route and refuses to show scores.
func TestScoreReadsRefuseWhatTheyCannotAnswer(t *testing.T) {
	db := planeDB(t)
	s := newScored(t, db)
	m := monitorWith(t, db)
	s.addTraces(m)
	runID := s.run(t, m, nil)
	token := s.reader(t, m)
	mon := apiPrefix + "/monitors/" + m.ID
	ids := "?projectId=" + m.ProjectID + "&agentId=" + m.AgentID
	for target, want := range map[string]int{
		mon + "/scores/timeseries" + s.params(m, "granularity", "year"):                        http.StatusBadRequest,
		mon + "/scores/breakdown" + s.params(m):                                                http.StatusBadRequest,
		mon + "/scores/breakdown" + s.params(m, "level", "trace"):                              http.StatusBadRequest,
		mon + "/scores" + s.params(m, "level", "span"):                                         http.StatusBadRequest,
		mon + "/scores" + ids:                                                                  http.StatusBadRequest,
		mon + "/scores" + ids + "&startTime=2026-11-03T00:00:00Z&endTime=2026-11-02T00:00:00Z": http.StatusBadRequest,
		mon + "/scores" + s.params(m, "evaluator", strings.Repeat("e", 129)):                   http.StatusBadRequest,
		mon + "/runs/" + runID + "/scores" + s.params(m, "limit", "0"):                         http.StatusBadRequest,
		mon + "/runs/" + runID + "/scores" + s.params(m, "cursor", "nonsense"):                 http.StatusBadRequest,
		mon + "/runs/" + uuid.NewString() + "/scores" + s.params(m):                            http.StatusNotFound,
		mon + "/runs/first/scores" + s.params(m):                                               http.StatusNotFound,
		apiPrefix + "/monitors/" + uuid.NewString() + "/scores" + s.params(m):                  http.StatusNotFound,
		apiPrefix + "/monitors/mine/scores/timeseries" + s.params(m):                           http.StatusNotFound,
		apiPrefix + "/traces/" + traceID(0) + "/scores" + ids + "&startTime=yesterday":         http.StatusBadRequest,
		apiPrefix + "/traces" + s.params(m, "includeScores", "maybe"):                          http.StatusBadRequest,
		apiPrefix + "/traces" + s.params(m, "minScore", "2"):                                   http.StatusBadRequest,
		apiPrefix + "/traces" + s.params(m, "maxScore", "NaN"):                                 http.StatusBadRequest,
		apiPrefix + "/traces" + s.params(m, "minScore", "0.6", "maxScore", "0.5"):              http.StatusBadRequest,
		apiPrefix + "/traces" + s.params(m, "scoreLevel", "llm"):                               http.StatusBadRequest,
		apiPrefix + "/traces" + s.params(m, "evaluator", strings.Repeat("e", 257)):             http.StatusBadRequest,
	} {
		w := send(s.srv, http.MethodGet, target, token)
		assert.Equal(t, want, w.Code, "%s: %s", target, w.Body.String())
	}
	// A project that is not the monitor's names no monitor of its own.
	elsewhere := m
	elsewhere.ProjectID = uuid.NewString()
	assert.Equal(t, http.StatusNotFound, send(s.srv, http.MethodGet, mon+"/scores"+s.params(elsewhere), token).Code)

	noDB := NewServer(s.traces, fileLogin(loadKeys(t, s.core)), []string{console}, slog.New(slog.DiscardHandler))
	noDB.now = func() time.Time { return testNow }
	assert.Equal(t, http.StatusNotFound, send(noDB, http.MethodGet, mon+"/scores"+s.params(m), token).Code)
	assert.Equal(t, http.StatusNotFound, send(noDB, http.MethodGet, apiPrefix+"/traces/"+traceID(0)+"/scores"+s.params(m), token).Code)
	assert.Equal(t, http.StatusNotImplemented, send(noDB, http.MethodGet, apiPrefix+"/traces"+s.params(m, "includeScores", "true"), token).Code)
	assert.Equal(t, http.StatusNotImplemented, send(noDB, http.MethodGet, apiPrefix+"/traces"+s.params(m, "minScore", "0.5"), token).Code)
}

// speedScores are trace scores of m's Speed for count traces numbered from n, of one run: the k-th trace starts step
// after the one before it, from from, and value gives its score, or nil for a skipped one.
func speedScores(m monitorCopy, n, count int, from time.Time, step time.Duration, value func(k int) *float64) []store.Score {
	runID, now := uuid.NewString(), dbx.Now()
	rows := make([]store.Score, count)
	for k := range rows {
		rows[k] = store.Score{
			MonitorID: m.ID, RunID: runID, RunCreatedAt: now, Evaluator: "Speed", Level: levelTrace,
			TraceID: traceID(n + k), TraceStart: from.Add(time.Duration(k) * step), ScoredAt: now, Value: value(k),
		}
		if rows[k].Value == nil {
			rows[k].SkipReason = "nothing to judge"
		}
	}
	return rows
}

// save writes scores of m's agent to the score store.
func (s *scored) save(t *testing.T, m monitorCopy, scores []store.Score) {
	t.Helper()
	require.NoError(t, s.scores.WriteScores(context.Background(), store.Scope{OrgID: m.OrgID, ProjectID: m.ProjectID, AgentID: m.AgentID}, scores))
}

// pointsOf are an evaluator's chart points as text: the time, the trace, the counts and the mean.
func pointsOf(resp TimeSeriesResponse, evaluator string) []string {
	out := []string{}
	for _, e := range resp.Evaluators {
		if e.EvaluatorName != evaluator {
			continue
		}
		for _, p := range e.Points {
			out = append(out, fmt.Sprintf("%s %s count=%d skipped=%d mean=%.4f", p.Timestamp, p.TraceID, p.Count, p.SkippedCount, meanOf(p.Aggregations)))
		}
	}
	return out
}

// TestChartShowsMinutePointsForShortWindows: a window of 3 hours or less with more scored traces than the chart
// shows one by one has a point per minute of trace starts, read from the score store and counted by hand; the same
// points come when minute is asked for, and a window of several hours shows hour points.
func TestChartShowsMinutePointsForShortWindows(t *testing.T) { eachDB(t, minutePoints) }

func minutePoints(t *testing.T, db *gorm.DB) {
	s := newScored(t, db)
	m := monitorWith(t, db)
	token := s.reader(t, m)
	// 60 traces, 20 a minute from 10:00; each minute's scores are a tenth more than the minute before, and every tenth
	// trace is skipped.
	rows := speedScores(m, 0, 3*20, s.h10, 3*time.Second, func(k int) *float64 {
		if k%10 == 0 {
			return nil
		}
		return f64p(0.1 * float64(k/20+1))
	})
	s.save(t, m, rows)
	series := apiPrefix + "/monitors/" + m.ID + "/scores/timeseries"
	short := url.Values{"projectId": {m.ProjectID}, "agentId": {m.AgentID}, "evaluator": {"Speed"}}
	short.Set("startTime", s.h10.Add(-time.Hour).Format(time.RFC3339))
	short.Set("endTime", s.h10.Add(2*time.Hour).Format(time.RFC3339))

	minute := func(n int) string { return formatTime(s.h10.Add(time.Duration(n) * time.Minute)) }
	want := []string{
		minute(0) + "  count=20 skipped=2 mean=0.1000", minute(1) + "  count=20 skipped=2 mean=0.2000", minute(2) + "  count=20 skipped=2 mean=0.3000",
	}
	got := read[TimeSeriesResponse](t, s, token, series+"?"+short.Encode())
	assert.Equal(t, "minute", got.Granularity)
	assert.Equal(t, want, pointsOf(got, "Speed"))
	asked := read[TimeSeriesResponse](t, s, token, series+s.params(m, "granularity", "minute", "evaluator", "Speed"))
	assert.Equal(t, "minute", asked.Granularity)
	assert.Equal(t, want, pointsOf(asked, "Speed"))
	// Over several hours the points are by hour, from run totals, which no run made here.
	long := read[TimeSeriesResponse](t, s, token, series+s.params(m, "evaluator", "Speed"))
	assert.Equal(t, "hour", long.Granularity)
	assert.Empty(t, pointsOf(long, "Speed"))
	// Few scored traces in a short window: a point per trace.
	short.Set("endTime", s.h10.Add(15*time.Second).Format(time.RFC3339))
	few := read[TimeSeriesResponse](t, s, token, series+"?"+short.Encode())
	assert.Equal(t, "trace", few.Granularity)
	assert.Equal(t, []string{
		formatTime(s.h10) + " " + traceID(0) + " count=1 skipped=1 mean=-1.0000",
		formatTime(s.h10.Add(3*time.Second)) + " " + traceID(1) + " count=1 skipped=0 mean=0.1000",
		formatTime(s.h10.Add(6*time.Second)) + " " + traceID(2) + " count=1 skipped=0 mean=0.1000",
		formatTime(s.h10.Add(9*time.Second)) + " " + traceID(3) + " count=1 skipped=0 mean=0.1000",
		formatTime(s.h10.Add(12*time.Second)) + " " + traceID(4) + " count=1 skipped=0 mean=0.1000",
		formatTime(s.h10.Add(15*time.Second)) + " " + traceID(5) + " count=1 skipped=0 mean=0.1000",
	}, pointsOf(few, "Speed"))
}

// TestChartFallsBackToRunTotals: with many scored traces over several hours, a chart with no granularity asked for
// shows the run totals by hour; once the window's scores are gone, as they go when their traces expire, it shows the
// same, for a short window as well.
func TestChartFallsBackToRunTotals(t *testing.T) {
	db := planeDB(t)
	s := newScored(t, db)
	m := monitorWith(t, db)
	s.addTraces(m)
	s.run(t, m, nil)
	token := s.reader(t, m)
	series := apiPrefix + "/monitors/" + m.ID + "/scores/timeseries" + s.params(m)
	require.Equal(t, "trace", read[TimeSeriesResponse](t, s, token, series).Granularity)

	// More scored traces than a chart shows one by one: the points are by hour, from the totals.
	s.save(t, m, speedScores(m, 10, rawSeriesPoints, s.h10, time.Second, func(int) *float64 { return f64p(0.5) }))
	many := read[TimeSeriesResponse](t, s, token, series)
	assert.Equal(t, "hour", many.Granularity)
	require.Len(t, many.Evaluators, 2)
	assert.Len(t, many.Evaluators[1].Points, 3)

	require.NoError(t, s.scores.DeleteAgentScores(context.Background(), m.OrgID, m.AgentID))
	require.Empty(t, s.savedScores(t))
	gone := read[TimeSeriesResponse](t, s, token, series)
	assert.Equal(t, "hour", gone.Granularity)
	require.Len(t, gone.Evaluators, 2)
	assert.Len(t, gone.Evaluators[1].Points, 3)
	q := url.Values{"projectId": {m.ProjectID}, "agentId": {m.AgentID}, "evaluator": {"Speed"}}
	q.Set("startTime", s.h10.Format(time.RFC3339))
	q.Set("endTime", s.h10.Add(3*time.Hour).Format(time.RFC3339))
	short := read[TimeSeriesResponse](t, s, token, apiPrefix+"/monitors/"+m.ID+"/scores/timeseries?"+q.Encode())
	assert.Equal(t, "hour", short.Granularity)
	assert.Len(t, pointsOf(short, "Speed"), 3)
}

// pages lists every page of target from the first, and returns the traces in order and the size of each page that
// had a next cursor.
func (s *scored) pages(t *testing.T, token, target string) ([]string, []int) {
	t.Helper()
	ids, sizes := []string{}, []int{}
	for cursor := ""; ; {
		require.Less(t, len(sizes), 200, "the pages did not end")
		page := read[TraceListResponse](t, s, token, target+"&cursor="+url.QueryEscape(cursor))
		ids = append(ids, listedIDs(page)...)
		if cursor = page.Pagination.NextCursor; cursor == "" {
			return ids, sizes
		}
		sizes = append(sizes, len(page.Traces))
	}
}

// TestScoreFilterPagesAreFull: a score-filtered list is an ordinary trace list: every page but the last is full, and
// across the pages every matching trace is listed once, in the order of the same list with no score filter, both
// ways and with another filter.
func TestScoreFilterPagesAreFull(t *testing.T) { eachDB(t, filterPagesAreFull) }

func filterPagesAreFull(t *testing.T, db *gorm.DB) {
	s := newScored(t, db)
	m := monitorWith(t, db)
	token := s.reader(t, m)
	// Only the first three and the last 50 traces have two spans, and every odd one scores 0.5.
	count := 150
	odd := map[string]bool{}
	rows := speedScores(m, 0, count, s.h10, time.Second, func(k int) *float64 { return f64p(float64(k%2) / 2) })
	for k, r := range rows {
		odd[r.TraceID] = k%2 == 1
		if k < 3 || k >= count-50 {
			s.addTrace(m, k, r.TraceStart, llmSpan(k, 1, r.TraceStart.Add(time.Millisecond), "gpt-4o", nil))
		} else {
			s.addTrace(m, k, r.TraceStart)
		}
	}
	s.save(t, m, rows)

	full := func(sizes []int, limit int) {
		t.Helper()
		for _, n := range sizes {
			assert.Equal(t, limit, n, "a page that goes on is short")
		}
	}
	for _, order := range []string{"asc", "desc"} {
		unfiltered, _ := s.pages(t, token, apiPrefix+"/traces"+s.params(m, "sortOrder", order, "minSpanCount", "2", "limit", "10"))
		require.Len(t, unfiltered, 53)
		listed, sizes := s.pages(t, token, apiPrefix+"/traces"+s.params(m, "sortOrder", order, "minSpanCount", "2", "limit", "10", "minScore", "0"))
		assert.Equal(t, unfiltered, listed, order)
		full(sizes, 10)

		all, _ := s.pages(t, token, apiPrefix+"/traces"+s.params(m, "sortOrder", order, "limit", "1000"))
		require.Len(t, all, count)
		half := []string{}
		for _, id := range all {
			if odd[id] {
				half = append(half, id)
			}
		}
		listed, sizes = s.pages(t, token, apiPrefix+"/traces"+s.params(m, "sortOrder", order, "limit", "7", "minScore", "0.5"))
		assert.Equal(t, half, listed, order)
		full(sizes, 7)
	}
}

// TestASpanThatLooksLikeAScoreIsAnOrdinarySpan: a span an agent sends with an evaluation result's name and
// attributes is counted and listed like any other, and no read shows it as a score.
func TestASpanThatLooksLikeAScoreIsAnOrdinarySpan(t *testing.T) {
	db := planeDB(t)
	s := newScored(t, db)
	m := monitorWith(t, db)
	token := s.reader(t, m)
	s.addTrace(m, 0, s.h10, store.SpanDetails{
		SpanID: spanID(0, 1), ParentSpanID: spanID(0, 0), SpanName: "gen_ai.evaluation.result", StartTime: s.h10.Add(time.Second),
		EndTime: s.h10.Add(time.Second), Attributes: map[string]any{"gen_ai.evaluation.name": "Speed", "gen_ai.evaluation.score.value": 0.9},
	})

	list := read[TraceListResponse](t, s, token, apiPrefix+"/traces"+s.params(m, "includeScores", "true"))
	require.Len(t, list.Traces, 1)
	assert.Equal(t, 2, list.Traces[0].SpanCount)
	assert.Zero(t, list.Traces[0].Scores.Count, "the span was counted as a score")
	spans := read[SpanListResponse](t, s, token, apiPrefix+"/traces/"+traceID(0)+"/spans"+s.params(m, "includeScores", "true"))
	assert.Len(t, spans.Spans, 2)
	assert.Empty(t, read[TraceScoresResponse](t, s, token, apiPrefix+"/traces/"+traceID(0)+"/scores"+s.params(m)).Monitors)
	assert.Empty(t, read[TraceListResponse](t, s, token, apiPrefix+"/traces"+s.params(m, "minScore", "0.5")).Traces)
}
