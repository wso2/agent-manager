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
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

const (
	// defaultScoreLimit and maxScoreLimit are a run's score page sizes.
	defaultScoreLimit = 100
	maxScoreLimit     = 1000
	// rawSeriesPoints is the most trace points a series shows before it groups traces by time.
	rawSeriesPoints = 50
	// maxSeriesPoints caps a series' points over all its evaluators.
	maxSeriesPoints = 10_000
	// maxEvaluatorFilters caps the evaluator names a score query takes, each at most maxEvaluatorName characters.
	maxEvaluatorFilters = 50
	maxEvaluatorName    = 128
)

// A series' granularities: one point per trace, read from score spans, or per hour, day or week, read from run totals.
const (
	granularityTrace = "trace"
	granularityHour  = "hour"
	granularityDay   = "day"
	granularityWeek  = "week"
)

// ScoreValue is one evaluator's result: a score from 0 to 1 with its explanation, or a skip reason.
type ScoreValue struct {
	EvaluatorName string   `json:"evaluatorName"`
	Level         string   `json:"level"`
	Score         *float64 `json:"score,omitempty"`
	Explanation   string   `json:"explanation,omitempty"`
	SkipReason    string   `json:"skipReason,omitempty"`
	RunID         string   `json:"runId"`
	CreatedAt     string   `json:"createdAt"`
}

// TraceScoresResponse is a trace's scores, by monitor.
type TraceScoresResponse struct {
	TraceID  string               `json:"traceId"`
	Monitors []TraceMonitorScores `json:"monitors"`
}

// TraceMonitorScores is one monitor's scores of a trace: the trace's own, then each span's.
type TraceMonitorScores struct {
	MonitorID  string        `json:"monitorId"`
	Evaluators []ScoreValue  `json:"evaluators"`
	Spans      []SpanScoring `json:"spans"`
}

// SpanScoring is one span's scores.
type SpanScoring struct {
	SpanID     string       `json:"spanId"`
	SpanLabel  string       `json:"spanLabel,omitempty"`
	Evaluators []ScoreValue `json:"evaluators"`
}

// TraceScoreSummary is a trace's scores in the trace list: each evaluator's over the trace and its spans.
type TraceScoreSummary struct {
	// Mean is the mean of every score not skipped; null when none was scored.
	Mean         *float64          `json:"mean"`
	Count        int               `json:"count"`
	SkippedCount int               `json:"skippedCount"`
	Evaluators   []TraceEvaluation `json:"evaluators"`
}

// TraceEvaluation is one monitor's evaluator over a trace and its spans.
type TraceEvaluation struct {
	MonitorID     string   `json:"monitorId"`
	EvaluatorName string   `json:"evaluatorName"`
	Level         string   `json:"level"`
	Mean          *float64 `json:"mean"`
	Count         int      `json:"count"`
	SkippedCount  int      `json:"skippedCount"`
}

// RunScoresResponse is a page of one run's scores, by evaluator, trace and span.
type RunScoresResponse struct {
	MonitorID  string          `json:"monitorId"`
	RunID      string          `json:"runId"`
	Scores     []RunScore      `json:"scores"`
	Pagination ScorePagination `json:"pagination"`
}

// RunScore is one score of a run.
type RunScore struct {
	ScoreValue
	TraceID        string `json:"traceId"`
	SpanID         string `json:"spanId,omitempty"`
	SpanLabel      string `json:"spanLabel,omitempty"`
	TraceStartTime string `json:"traceStartTime"`
}

// ScorePagination is a score page's size and where the list goes on.
type ScorePagination struct {
	Limit      int    `json:"limit"`
	NextCursor string `json:"nextCursor,omitempty"`
}

// TimeRange is the window of trace starts a monitor's scores are read for.
type TimeRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// MonitorScoresResponse is each evaluator's totals over a monitor's runs in a window.
type MonitorScoresResponse struct {
	MonitorID  string             `json:"monitorId"`
	TimeRange  TimeRange          `json:"timeRange"`
	Evaluators []EvaluatorSummary `json:"evaluators"`
}

// EvaluatorSummary is one evaluator's totals at one level; skippedCount counts the scores skipped or failed, and
// aggregations holds the mean, null when nothing was scored.
type EvaluatorSummary struct {
	EvaluatorName string         `json:"evaluatorName"`
	Level         string         `json:"level"`
	Count         int            `json:"count"`
	SkippedCount  int            `json:"skippedCount"`
	Aggregations  map[string]any `json:"aggregations"`
}

// TimeSeriesResponse is each evaluator's scores over time; Truncated says points past maxSeriesPoints were left out.
type TimeSeriesResponse struct {
	MonitorID   string            `json:"monitorId"`
	Granularity string            `json:"granularity"`
	TimeRange   TimeRange         `json:"timeRange"`
	Evaluators  []EvaluatorSeries `json:"evaluators"`
	Truncated   bool              `json:"truncated,omitempty"`
}

// EvaluatorSeries is one evaluator's points.
type EvaluatorSeries struct {
	EvaluatorName string        `json:"evaluatorName"`
	Points        []SeriesPoint `json:"points"`
}

// SeriesPoint is the scores of a trace, or of the traces that start in an hour, a day or a week.
type SeriesPoint struct {
	Timestamp    string         `json:"timestamp"`
	TraceID      string         `json:"traceId,omitempty"`
	Count        int            `json:"count"`
	SkippedCount int            `json:"skippedCount"`
	Aggregations map[string]any `json:"aggregations"`
}

// BreakdownResponse is a monitor's span scores by span label: an agent's name or a model.
type BreakdownResponse struct {
	MonitorID string       `json:"monitorId"`
	Level     string       `json:"level"`
	TimeRange TimeRange    `json:"timeRange"`
	Groups    []LabelGroup `json:"groups"`
}

// LabelGroup is one span label's evaluators; a span with no label is under "".
type LabelGroup struct {
	Label      string           `json:"label"`
	Evaluators []LabelEvaluator `json:"evaluators"`
}

// LabelEvaluator is one evaluator's totals under a label.
type LabelEvaluator struct {
	EvaluatorName string   `json:"evaluatorName"`
	Mean          *float64 `json:"mean"`
	Count         int      `json:"count"`
	SkippedCount  int      `json:"skippedCount"`
}

// mayReadScores refuses a request whose token may not read scores with 403, and one to a server that reads none with 501.
func (h handlers) mayReadScores(r *http.Request) error {
	if !mayReadScores(r.Context()) {
		return &statusError{status: http.StatusForbidden, msg: "the permission to " + readScores.allows + " is required"}
	}
	if h.scores == nil || h.db == nil {
		return &statusError{status: http.StatusNotImplemented, msg: "this trace store reads no scores"}
	}
	return nil
}

// wantsScores reads includeScores: true asks for scores, which needs the permission to read them.
func (h handlers) wantsScores(r *http.Request) (bool, error) {
	switch r.URL.Query().Get("includeScores") {
	case "", "false":
		return false, nil
	case "true":
		return true, h.mayReadScores(r)
	}
	return false, badRequest("includeScores must be 'true' or 'false'")
}

// monitorIn is the monitor with id that the plane's copy holds for sc's organization, project and agent; false for none.
func monitorIn(ctx context.Context, db *gorm.DB, sc store.Scope, id string) (monitorCopy, bool, error) {
	// An ID that is no UUID names no monitor; asking the database would fail on its ID columns.
	if !isUUID(id) || !isUUID(sc.OrgID) || !isUUID(sc.ProjectID) || !isUUID(sc.AgentID) {
		return monitorCopy{}, false, nil
	}
	var rows []monitorCopy
	err := db.WithContext(ctx).Where("org_id = ? AND id = ? AND project_id = ? AND agent_id = ?", sc.OrgID, id, sc.ProjectID, sc.AgentID).
		Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return monitorCopy{}, false, err
	}
	return rows[0], true, nil
}

// monitorIDs are the monitors the plane's copy holds for the request's organization, project and agent: only their
// scores are read, so a deleted monitor's are never shown.
func (h handlers) monitorIDs(r *http.Request) ([]string, error) {
	sc := scopeFrom(r.Context())
	if !isUUID(sc.OrgID) || !isUUID(sc.ProjectID) || !isUUID(sc.AgentID) {
		return nil, nil
	}
	var ids []string
	err := h.db.WithContext(r.Context()).Model(&monitorCopy{}).
		Where("org_id = ? AND project_id = ? AND agent_id = ?", sc.OrgID, sc.ProjectID, sc.AgentID).Order("id").Pluck("id", &ids).Error
	return ids, err
}

// monitor is the monitor the path names, among those of the request's organization, project and agent.
func (h handlers) monitor(r *http.Request) (monitorCopy, error) {
	mon, ok, err := monitorIn(r.Context(), h.db, scopeFrom(r.Context()), r.PathValue("monitorId"))
	if err == nil && !ok {
		err = notFound("monitor")
	}
	return mon, err
}

// traceScores serves GET /traces/{traceId}/scores; startTime and endTime, when given, are the window the trace was listed in.
func (h handlers) traceScores(w http.ResponseWriter, r *http.Request) {
	if err := h.mayReadScores(r); err != nil {
		h.fail(w, r, err)
		return
	}
	query := r.URL.Query()
	var from, to time.Time
	for name, dst := range map[string]*time.Time{"startTime": &from, "endTime": &to} {
		if s := query.Get(name); s != "" {
			at, err := time.Parse(time.RFC3339, s)
			if err != nil {
				h.fail(w, r, badRequest("invalid %s: %v", name, err))
				return
			}
			*dst = at
		}
	}
	resp, err := h.scoresOfTrace(r, r.PathValue("traceId"), from, to)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.ok(w, r, resp)
}

// storedScores are the scores of traceIDs, listed in the window from from to to, that the monitors that exist gave.
func (h handlers) storedScores(r *http.Request, traceIDs []string, from, to time.Time) ([]store.Score, error) {
	monitors, err := h.monitorIDs(r)
	if err != nil {
		return nil, err
	}
	return h.scores.TraceScores(r.Context(), scopeFrom(r.Context()), store.TraceScoreQuery{
		TraceIDs: traceIDs, MonitorIDs: monitors, StartTime: from, EndTime: to,
	})
}

// scoresOfTrace is one trace's scores in the request's scope, by monitor.
func (h handlers) scoresOfTrace(r *http.Request, traceID string, from, to time.Time) (*TraceScoresResponse, error) {
	rows, err := h.storedScores(r, []string{traceID}, from, to)
	if err != nil {
		return nil, err
	}
	resp := &TraceScoresResponse{TraceID: traceID, Monitors: []TraceMonitorScores{}}
	monitors := map[string]int{}
	spans := map[[2]string]int{}
	for _, sc := range rows {
		i, ok := monitors[sc.MonitorID]
		if !ok {
			i = len(resp.Monitors)
			monitors[sc.MonitorID] = i
			resp.Monitors = append(resp.Monitors, TraceMonitorScores{MonitorID: sc.MonitorID, Evaluators: []ScoreValue{}, Spans: []SpanScoring{}})
		}
		m := &resp.Monitors[i]
		if sc.SpanID == "" {
			m.Evaluators = append(m.Evaluators, scoreValue(sc))
			continue
		}
		key := [2]string{sc.MonitorID, sc.SpanID}
		j, ok := spans[key]
		if !ok {
			j = len(m.Spans)
			spans[key] = j
			m.Spans = append(m.Spans, SpanScoring{SpanID: sc.SpanID, SpanLabel: sc.SpanLabel, Evaluators: []ScoreValue{}})
		}
		m.Spans[j].Evaluators = append(m.Spans[j].Evaluators, scoreValue(sc))
	}
	return resp, nil
}

// scoreValue is a stored score as the routes show it.
func scoreValue(sc store.Score) ScoreValue {
	return ScoreValue{
		EvaluatorName: sc.Evaluator, Level: sc.Level, Score: sc.Value, Explanation: sc.Explanation,
		SkipReason: sc.SkipReason, RunID: sc.RunID, CreatedAt: formatTime(sc.ScoredAt),
	}
}

// traceSummaries are the listed traces' scores, each evaluator's over a trace and its spans.
func (h handlers) traceSummaries(r *http.Request, traceIDs []string, win window) (map[string]*TraceScoreSummary, error) {
	rows, err := h.storedScores(r, traceIDs, win.start, win.end)
	if err != nil {
		return nil, err
	}
	type total struct {
		sum            float64
		count, skipped int
	}
	out := make(map[string]*TraceScoreSummary, len(traceIDs))
	for _, id := range traceIDs {
		out[id] = &TraceScoreSummary{Evaluators: []TraceEvaluation{}}
	}
	sums := map[string]*total{}
	evals := map[[3]string]*total{}
	for _, sc := range rows {
		s, ok := out[sc.TraceID]
		if !ok {
			continue
		}
		key := [3]string{sc.TraceID, sc.MonitorID, sc.Evaluator}
		e, ok := evals[key]
		if !ok {
			e = &total{}
			evals[key] = e
			s.Evaluators = append(s.Evaluators, TraceEvaluation{MonitorID: sc.MonitorID, EvaluatorName: sc.Evaluator, Level: sc.Level})
		}
		t := sums[sc.TraceID]
		if t == nil {
			t = &total{}
			sums[sc.TraceID] = t
		}
		for _, x := range []*total{e, t} {
			x.count++
			if sc.Value == nil {
				x.skipped++
			} else {
				x.sum += *sc.Value
			}
		}
	}
	for id, s := range out {
		for i := range s.Evaluators {
			ev := &s.Evaluators[i]
			e := evals[[3]string{id, ev.MonitorID, ev.EvaluatorName}]
			ev.Count, ev.SkippedCount, ev.Mean = e.count, e.skipped, mean(e.sum, e.count-e.skipped)
		}
		if t := sums[id]; t != nil {
			s.Count, s.SkippedCount, s.Mean = t.count, t.skipped, mean(t.sum, t.count-t.skipped)
		}
	}
	return out, nil
}

// mean is sum over n, kept from 0 to 1, or nil when n is 0.
func mean(sum float64, n int) *float64 {
	if n <= 0 {
		return nil
	}
	m := min(max(sum/float64(n), 0), 1)
	return &m
}

// runScores serves GET /monitors/{monitorId}/runs/{runId}/scores: a page of the scores the run gave that no later
// run replaced.
func (h handlers) runScores(w http.ResponseWriter, r *http.Request) {
	if err := h.mayReadScores(r); err != nil {
		h.fail(w, r, err)
		return
	}
	query := r.URL.Query()
	limit := defaultScoreLimit
	if s := query.Get("limit"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v <= 0 {
			h.fail(w, r, badRequest("limit must be a positive integer"))
			return
		}
		limit = min(v, maxScoreLimit)
	}
	mon, err := h.monitor(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	runID := r.PathValue("runId")
	var runs []runRow
	if isUUID(runID) {
		if err := h.db.WithContext(r.Context()).Where("org_id = ? AND monitor_id = ? AND id = ?", mon.OrgID, mon.ID, runID).Find(&runs).Error; err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if len(runs) == 0 {
		h.fail(w, r, notFound("run"))
		return
	}
	sc := scopeFrom(r.Context())
	page, err := h.scores.RunScores(r.Context(), sc, store.RunScoreQuery{
		MonitorID: mon.ID, RunID: runID, StartTime: runs[0].TraceStart, EndTime: runs[0].TraceEnd, Limit: limit, Cursor: query.Get("cursor"),
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	starts := h.traceStarts(r.Context(), sc, page.Scores, runs[0].TraceStart, runs[0].TraceEnd)
	resp := RunScoresResponse{MonitorID: mon.ID, RunID: runID, Scores: []RunScore{}, Pagination: ScorePagination{Limit: limit, NextCursor: page.NextCursor}}
	for _, s := range page.Scores {
		start, ok := starts[s.TraceID]
		if !ok {
			start = s.At
		}
		resp.Scores = append(resp.Scores, RunScore{
			ScoreValue: scoreValue(s), TraceID: s.TraceID, SpanID: s.SpanID, SpanLabel: s.SpanLabel, TraceStartTime: formatTime(start),
		})
	}
	h.ok(w, r, resp)
}

// traceStarts is when each scored trace's first span starts, read as a list over the window reads its spans; a
// trace that can't be read is left out.
func (h handlers) traceStarts(ctx context.Context, sc store.Scope, scores []store.Score, from, to time.Time) map[string]time.Time {
	var ids []string
	seen := map[string]bool{}
	for _, s := range scores {
		if !seen[s.TraceID] {
			seen[s.TraceID] = true
			ids = append(ids, s.TraceID)
		}
	}
	starts := map[string]time.Time{}
	for batch := range slices.Chunk(ids, exportBatch) {
		pages, err := h.traces.QuerySpansByTrace(ctx, sc, batch, store.SpanQuery{StartTime: from, EndTime: to, Limit: 1, SortOrder: "asc"})
		if err != nil {
			h.log.WarnContext(ctx, "observability-query: the starts of scored traces could not be read",
				"org", sc.OrgID, "agent", sc.AgentID, "traces", len(batch), "error", err)
			continue
		}
		for id, page := range pages {
			if len(page.Spans) > 0 {
				starts[id] = page.Spans[0].StartTime
			}
		}
	}
	return starts
}

// monitorScoreQuery is a monitor's score query: the monitor, the required window, and the evaluator and level filters.
type monitorScoreQuery struct {
	mon        monitorCopy
	from, to   time.Time
	evaluators []string
	level      string
	values     url.Values
}

// timeRange is the query's window as the responses show it.
func (q monitorScoreQuery) timeRange() TimeRange {
	return TimeRange{Start: formatTime(q.from), End: formatTime(q.to)}
}

// keeps reports whether the query's filters keep an evaluator's scores of level.
func (q monitorScoreQuery) keeps(evaluator, level string) bool {
	return (q.level == "" || q.level == level) && (len(q.evaluators) == 0 || slices.Contains(q.evaluators, evaluator))
}

// monitorQuery reads a monitor's score query; the monitor must exist.
func (h handlers) monitorQuery(r *http.Request) (monitorScoreQuery, error) {
	q := monitorScoreQuery{values: r.URL.Query()}
	if err := h.mayReadScores(r); err != nil {
		return q, err
	}
	var err error
	if q.from, err = parseTime(q.values.Get("startTime")); err != nil {
		return q, badRequest("invalid startTime: %v", err)
	}
	if q.to, err = parseTime(q.values.Get("endTime")); err != nil {
		return q, badRequest("invalid endTime: %v", err)
	}
	if q.to.Before(q.from) {
		return q, badRequest("endTime must not be before startTime")
	}
	for _, list := range q.values["evaluator"] {
		for name := range strings.SplitSeq(list, ",") {
			if name = strings.TrimSpace(name); name != "" {
				q.evaluators = append(q.evaluators, name)
			}
		}
	}
	if len(q.evaluators) > maxEvaluatorFilters {
		return q, badRequest("at most %d evaluators", maxEvaluatorFilters)
	}
	for _, name := range q.evaluators {
		if utf8.RuneCountInString(name) > maxEvaluatorName {
			return q, badRequest("an evaluator name is at most %d characters", maxEvaluatorName)
		}
	}
	switch q.level = q.values.Get("level"); q.level {
	case "", store.LevelTrace, store.LevelAgent, store.LevelLLM:
	default:
		return q, badRequest("level must be 'trace', 'agent' or 'llm'")
	}
	q.mon, err = h.monitor(r)
	return q, err
}

// hourTotal is a monitor's totals for one evaluator, span label and hour of trace starts, over the runs that count.
type hourTotal struct {
	DisplayName string    `gorm:"column:display_name"`
	Level       string    `gorm:"column:level"`
	SpanLabel   string    `gorm:"column:span_label"`
	Hour        time.Time `gorm:"column:hour"`
	Total       int64     `gorm:"column:total"`
	Skipped     int64     `gorm:"column:skipped"`
	Failed      int64     `gorm:"column:failed"`
	// Weighted is the sum of the rows' means, in millionths, each times the scores it is the mean of.
	Weighted int64 `gorm:"column:weighted"`
}

// sum is some totals added up.
type sum struct{ total, unscored, weighted int64 }

func (s *sum) add(t hourTotal) {
	s.total, s.unscored, s.weighted = s.total+t.Total, s.unscored+t.Skipped+t.Failed, s.weighted+t.Weighted
}

// mean is the mean of the scores added up, or nil when nothing was scored.
func (s sum) mean() *float64 {
	return mean(float64(s.weighted)/1e6, int(s.total-s.unscored))
}

// totals are the query's monitor's run totals for the hours from the window's first to its end, by hour, evaluator
// and span label. For runs over the same window only the newest that succeeded counts, so a rerun replaces the run
// it repeats; for a past monitor only its newest that succeeded, as its window may have changed.
func (h handlers) totals(ctx context.Context, q monitorScoreQuery) ([]hourTotal, error) {
	newer := "SELECT 1 FROM " + runsTable + " n WHERE n.org_id = r.org_id AND n.monitor_id = r.monitor_id AND n.state = r.state"
	if q.mon.Kind != monitorPast {
		newer += " AND n.trace_start = r.trace_start AND n.trace_end = r.trace_end"
	}
	newer += " AND (n.created_at > r.created_at OR (n.created_at = r.created_at AND n.id > r.id))"
	var rows []hourTotal
	err := h.db.WithContext(ctx).Table(runTotalsTable+" t").
		Select("t.display_name, t.level, t.span_label, t.hour, SUM(t.total) AS total, SUM(t.skipped) AS skipped, SUM(t.failed) AS failed,"+
			" SUM(CASE WHEN t.mean_ppm IS NULL THEN 0 ELSE CAST(t.mean_ppm AS BIGINT) * (t.total - t.skipped - t.failed) END) AS weighted").
		Joins("JOIN "+runsTable+" r ON r.id = t.run_id").
		Where("r.org_id = ? AND r.monitor_id = ? AND r.state = ?", q.mon.OrgID, q.mon.ID, runSuccess).
		Where("t.hour >= ? AND t.hour <= ?", q.from.UTC().Truncate(time.Hour), q.to.UTC()).
		Where("NOT EXISTS (" + newer + ")").
		Group("t.display_name, t.level, t.span_label, t.hour").
		Order("t.hour, t.display_name, t.span_label").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(rows, func(t hourTotal) bool { return !q.keeps(t.DisplayName, t.Level) }), nil
}

// aggregations is a mean as the score routes show it.
func aggregations(m *float64) map[string]any {
	if m == nil {
		return map[string]any{"mean": nil}
	}
	return map[string]any{"mean": *m}
}

// monitorSummary serves GET /monitors/{monitorId}/scores: each evaluator's totals in the window, from run totals.
func (h handlers) monitorSummary(w http.ResponseWriter, r *http.Request) {
	q, err := h.monitorQuery(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	rows, err := h.totals(r.Context(), q)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	type key struct{ evaluator, level string }
	sums := map[key]*sum{}
	var keys []key
	for _, t := range rows {
		k := key{t.DisplayName, t.Level}
		if sums[k] == nil {
			sums[k] = &sum{}
			keys = append(keys, k)
		}
		sums[k].add(t)
	}
	slices.SortFunc(keys, func(a, b key) int {
		return cmp.Or(strings.Compare(a.evaluator, b.evaluator), strings.Compare(a.level, b.level))
	})
	resp := MonitorScoresResponse{MonitorID: q.mon.ID, TimeRange: q.timeRange(), Evaluators: make([]EvaluatorSummary, 0, len(keys))}
	for _, k := range keys {
		s := sums[k]
		resp.Evaluators = append(resp.Evaluators, EvaluatorSummary{
			EvaluatorName: k.evaluator, Level: k.level, Count: int(s.total), SkippedCount: int(s.unscored), Aggregations: aggregations(s.mean()),
		})
	}
	h.ok(w, r, resp)
}

// seriesGranularity is the bucket for a window with more scored traces than rawSeriesPoints.
func seriesGranularity(d time.Duration) string {
	switch {
	case d <= 7*24*time.Hour:
		return granularityHour
	case d <= 28*24*time.Hour:
		return granularityDay
	}
	return granularityWeek
}

// bucketStart is the start, in UTC, of the day or week hour falls in, or hour itself; weeks start on Monday.
func bucketStart(granularity string, hour time.Time) time.Time {
	hour = hour.UTC()
	day := time.Date(hour.Year(), hour.Month(), hour.Day(), 0, 0, 0, 0, time.UTC)
	switch granularity {
	case granularityDay:
		return day
	case granularityWeek:
		return day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	}
	return hour
}

// seriesPoint is one point of an evaluator's series.
type seriesPoint struct {
	evaluator string
	point     SeriesPoint
}

// tracePoints are the query's monitor's scores per trace and evaluator, from score spans; at most limit points.
func (h handlers) tracePoints(ctx context.Context, sc store.Scope, q monitorScoreQuery, limit int) ([]seriesPoint, error) {
	points, err := h.scores.TraceSeries(ctx, sc, store.MonitorScoreQuery{
		MonitorID: q.mon.ID, StartTime: q.from, EndTime: q.to, Evaluators: q.evaluators, Level: q.level,
	}, limit)
	if err != nil {
		return nil, err
	}
	out := make([]seriesPoint, len(points))
	for i, p := range points {
		out[i] = seriesPoint{p.Evaluator, SeriesPoint{
			Timestamp: formatTime(p.At), TraceID: p.TraceID, Count: p.Count, SkippedCount: p.Skipped,
			Aggregations: aggregations(mean(p.Sum, p.Count-p.Skipped)),
		}}
	}
	return out, nil
}

// bucketPoints are the query's monitor's scores per evaluator and hour, day or week, from run totals.
func (h handlers) bucketPoints(ctx context.Context, q monitorScoreQuery, granularity string) ([]seriesPoint, error) {
	rows, err := h.totals(ctx, q)
	if err != nil {
		return nil, err
	}
	type key struct {
		at        time.Time
		evaluator string
	}
	sums := map[key]*sum{}
	var keys []key
	for _, t := range rows {
		k := key{bucketStart(granularity, t.Hour), t.DisplayName}
		if sums[k] == nil {
			sums[k] = &sum{}
			keys = append(keys, k)
		}
		sums[k].add(t)
	}
	slices.SortFunc(keys, func(a, b key) int { return cmp.Or(a.at.Compare(b.at), strings.Compare(a.evaluator, b.evaluator)) })
	out := make([]seriesPoint, len(keys))
	for i, k := range keys {
		s := sums[k]
		out[i] = seriesPoint{k.evaluator, SeriesPoint{
			Timestamp: formatTime(k.at), Count: int(s.total), SkippedCount: int(s.unscored), Aggregations: aggregations(s.mean()),
		}}
	}
	return out, nil
}

// monitorSeries serves GET /monitors/{monitorId}/scores/timeseries: each evaluator's scores by trace while the
// window has few scored traces, else by hour, day or week, or at the granularity asked for.
func (h handlers) monitorSeries(w http.ResponseWriter, r *http.Request) {
	q, err := h.monitorQuery(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ctx, sc := r.Context(), scopeFrom(r.Context())
	var points []seriesPoint
	granularity := q.values.Get("granularity")
	switch granularity {
	case "":
		// Score spans expire with their traces, and run totals don't: a window with no score span left is shown by time.
		granularity = granularityTrace
		if points, err = h.tracePoints(ctx, sc, q, rawSeriesPoints+1); err == nil && (len(points) == 0 || len(points) > rawSeriesPoints) {
			granularity = seriesGranularity(q.to.Sub(q.from))
			points, err = h.bucketPoints(ctx, q, granularity)
		}
	case granularityTrace:
		points, err = h.tracePoints(ctx, sc, q, maxSeriesPoints+1)
	case granularityHour, granularityDay, granularityWeek:
		points, err = h.bucketPoints(ctx, q, granularity)
	default:
		err = badRequest("granularity must be 'trace', 'hour', 'day' or 'week'")
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	resp := TimeSeriesResponse{MonitorID: q.mon.ID, Granularity: granularity, TimeRange: q.timeRange(), Evaluators: []EvaluatorSeries{}}
	if len(points) > maxSeriesPoints {
		points, resp.Truncated = points[:maxSeriesPoints], true
	}
	index := map[string]int{}
	series := func(name string) *EvaluatorSeries {
		i, ok := index[name]
		if !ok {
			i = len(resp.Evaluators)
			index[name] = i
			resp.Evaluators = append(resp.Evaluators, EvaluatorSeries{EvaluatorName: name, Points: []SeriesPoint{}})
		}
		return &resp.Evaluators[i]
	}
	for _, name := range q.evaluators {
		series(name)
	}
	for _, p := range points {
		s := series(p.evaluator)
		s.Points = append(s.Points, p.point)
	}
	h.ok(w, r, resp)
}

// monitorBreakdown serves GET /monitors/{monitorId}/scores/breakdown: span scores of one level by span label, from run totals.
func (h handlers) monitorBreakdown(w http.ResponseWriter, r *http.Request) {
	q, err := h.monitorQuery(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if q.level != store.LevelAgent && q.level != store.LevelLLM {
		h.fail(w, r, badRequest("level must be 'agent' or 'llm'"))
		return
	}
	rows, err := h.totals(r.Context(), q)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	type key struct{ label, evaluator string }
	sums := map[key]*sum{}
	var keys []key
	for _, t := range rows {
		k := key{t.SpanLabel, t.DisplayName}
		if sums[k] == nil {
			sums[k] = &sum{}
			keys = append(keys, k)
		}
		sums[k].add(t)
	}
	slices.SortFunc(keys, func(a, b key) int {
		return cmp.Or(strings.Compare(a.label, b.label), strings.Compare(a.evaluator, b.evaluator))
	})
	resp := BreakdownResponse{MonitorID: q.mon.ID, Level: q.level, TimeRange: q.timeRange(), Groups: []LabelGroup{}}
	for _, k := range keys {
		if n := len(resp.Groups); n == 0 || resp.Groups[n-1].Label != k.label {
			resp.Groups = append(resp.Groups, LabelGroup{Label: k.label, Evaluators: []LabelEvaluator{}})
		}
		s := sums[k]
		g := &resp.Groups[len(resp.Groups)-1]
		g.Evaluators = append(g.Evaluators, LabelEvaluator{EvaluatorName: k.evaluator, Mean: s.mean(), Count: int(s.total), SkippedCount: int(s.unscored)})
	}
	h.ok(w, r, resp)
}
