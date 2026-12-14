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
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

const (
	// defaultScoreLimit and maxScoreLimit are a run's score page sizes.
	defaultScoreLimit = 100
	maxScoreLimit     = 1000
	// rawSeriesPoints is the most trace points a series shows before it groups traces by time, as on main.
	rawSeriesPoints = 50
	// maxSeriesPoints caps a series' points over all its evaluators.
	maxSeriesPoints = 10_000
	// maxEvaluatorFilters caps the evaluator names a score query takes, each at most maxEvaluatorName characters.
	maxEvaluatorFilters = 50
	maxEvaluatorName    = 128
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

// MonitorScoresResponse is each evaluator's totals over a monitor's scores in a window.
type MonitorScoresResponse struct {
	MonitorID  string             `json:"monitorId"`
	TimeRange  TimeRange          `json:"timeRange"`
	Evaluators []EvaluatorSummary `json:"evaluators"`
}

// EvaluatorSummary is one evaluator's totals at one level; aggregations holds its mean, null when nothing was scored.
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

// SeriesPoint is a trace's scores, or a time bucket's traces: count and skippedCount then count traces.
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

// scoreStore is the store's scores, or a 501 when it keeps none.
func (h handlers) scoreStore() (store.ScoreStore, error) {
	if h.scores == nil {
		return nil, &statusError{status: http.StatusNotImplemented, msg: "this trace store keeps no scores"}
	}
	return h.scores, nil
}

// traceScores serves GET /traces/{traceId}/scores.
func (h handlers) traceScores(w http.ResponseWriter, r *http.Request) {
	resp, err := h.scoresOfTrace(r, r.PathValue("traceId"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.ok(w, r, resp)
}

// scoresOfTrace is one trace's scores in the request's scope, by monitor.
func (h handlers) scoresOfTrace(r *http.Request, traceID string) (*TraceScoresResponse, error) {
	scores, err := h.scoreStore()
	if err != nil {
		return nil, err
	}
	rows, err := scores.TraceScores(r.Context(), scopeFrom(r.Context()), []string{traceID})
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
		SkipReason: sc.SkipReason, RunID: sc.RunID, CreatedAt: formatTime(sc.CreatedAt),
	}
}

// traceSummaries are the listed traces' scores, each evaluator's over a trace and its spans.
func (h handlers) traceSummaries(r *http.Request, traceIDs []string) (map[string]*TraceScoreSummary, error) {
	scores, err := h.scoreStore()
	if err != nil {
		return nil, err
	}
	rows, err := scores.TraceScores(r.Context(), scopeFrom(r.Context()), traceIDs)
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

// mean is sum over n, or nil when n is 0.
func mean(sum float64, n int) *float64 {
	if n == 0 {
		return nil
	}
	m := sum / float64(n)
	return &m
}

// wantsScores reads includeScores: true asks for each trace's scores, which needs the permission to read them.
func wantsScores(r *http.Request, query url.Values) (bool, error) {
	switch query.Get("includeScores") {
	case "", "false":
		return false, nil
	case "true":
		if !mayReadScores(r.Context()) {
			return false, &statusError{status: http.StatusForbidden, msg: errNoScorePermission}
		}
		return true, nil
	}
	return false, badRequest("includeScores must be 'true' or 'false'")
}

// runScores serves GET /monitors/{monitorId}/runs/{runId}/scores: a page of the run's scores.
func (h handlers) runScores(w http.ResponseWriter, r *http.Request) {
	monitorID, runID := r.PathValue("monitorId"), r.PathValue("runId")
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		h.fail(w, r, badRequest("invalid query: %v", err))
		return
	}
	limit := defaultScoreLimit
	if s := query.Get("limit"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v <= 0 {
			h.fail(w, r, badRequest("limit must be a positive integer"))
			return
		}
		limit = min(v, maxScoreLimit)
	}
	if !idPattern.MatchString(monitorID) || !idPattern.MatchString(runID) {
		h.fail(w, r, notFound("run"))
		return
	}
	scores, err := h.scoreStore()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	page, err := scores.RunScores(r.Context(), scopeFrom(r.Context()), monitorID, runID, store.ScorePageQuery{Limit: limit, Cursor: query.Get("cursor")})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	resp := RunScoresResponse{MonitorID: monitorID, RunID: runID, Scores: []RunScore{}, Pagination: ScorePagination{Limit: limit, NextCursor: page.NextCursor}}
	for _, sc := range page.Scores {
		resp.Scores = append(resp.Scores, RunScore{
			ScoreValue: scoreValue(sc), TraceID: sc.TraceID, SpanID: sc.SpanID, SpanLabel: sc.SpanLabel,
			TraceStartTime: formatTime(sc.TraceStart),
		})
	}
	h.ok(w, r, resp)
}

// monitorQuery reads a monitor's score query: its ID, the required window, and the evaluator and level filters.
func monitorQuery(r *http.Request) (store.MonitorScoreQuery, TimeRange, url.Values, error) {
	var q store.MonitorScoreQuery
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return q, TimeRange{}, nil, badRequest("invalid query: %v", err)
	}
	if q.MonitorID = r.PathValue("monitorId"); !idPattern.MatchString(q.MonitorID) {
		return q, TimeRange{}, nil, notFound("monitor")
	}
	if q.StartTime, err = parseTime(query.Get("startTime")); err != nil {
		return q, TimeRange{}, nil, badRequest("invalid startTime: %v", err)
	}
	if q.EndTime, err = parseTime(query.Get("endTime")); err != nil {
		return q, TimeRange{}, nil, badRequest("invalid endTime: %v", err)
	}
	if q.EndTime.Before(q.StartTime) {
		return q, TimeRange{}, nil, badRequest("endTime must not be before startTime")
	}
	for _, list := range query["evaluator"] {
		for name := range strings.SplitSeq(list, ",") {
			if name = strings.TrimSpace(name); name != "" {
				q.Evaluators = append(q.Evaluators, name)
			}
		}
	}
	if len(q.Evaluators) > maxEvaluatorFilters {
		return q, TimeRange{}, nil, badRequest("at most %d evaluators", maxEvaluatorFilters)
	}
	for _, name := range q.Evaluators {
		if utf8.RuneCountInString(name) > maxEvaluatorName {
			return q, TimeRange{}, nil, badRequest("an evaluator name is at most %d characters", maxEvaluatorName)
		}
	}
	switch q.Level = query.Get("level"); q.Level {
	case "", store.LevelTrace, store.LevelAgent, store.LevelLLM:
	default:
		return q, TimeRange{}, nil, badRequest("level must be 'trace', 'agent' or 'llm'")
	}
	return q, TimeRange{Start: formatTime(q.StartTime), End: formatTime(q.EndTime)}, query, nil
}

// aggregations is a mean as main's score routes show it.
func aggregations(m *float64) map[string]any {
	if m == nil {
		return map[string]any{"mean": nil}
	}
	return map[string]any{"mean": *m}
}

// monitorSummary serves GET /monitors/{monitorId}/scores: each evaluator's totals in the window.
func (h handlers) monitorSummary(w http.ResponseWriter, r *http.Request) {
	q, window, _, err := monitorQuery(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	scores, err := h.scoreStore()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	sums, err := scores.MonitorSummary(r.Context(), scopeFrom(r.Context()), q)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	resp := MonitorScoresResponse{MonitorID: q.MonitorID, TimeRange: window, Evaluators: make([]EvaluatorSummary, 0, len(sums))}
	for _, s := range sums {
		resp.Evaluators = append(resp.Evaluators, EvaluatorSummary{
			EvaluatorName: s.Evaluator, Level: s.Level, Count: s.Count, SkippedCount: s.Skipped, Aggregations: aggregations(s.Mean),
		})
	}
	h.ok(w, r, resp)
}

// seriesGranularity is the bucket for a window with more traces than rawSeriesPoints, as main picks it.
func seriesGranularity(d time.Duration) store.Granularity {
	switch {
	case d <= 3*time.Hour:
		return store.GranularityMinute
	case d <= 7*24*time.Hour:
		return store.GranularityHour
	case d <= 28*24*time.Hour:
		return store.GranularityDay
	}
	return store.GranularityWeek
}

// monitorSeries serves GET /monitors/{monitorId}/scores/timeseries: each
// evaluator's scores by trace while there are few, else by time bucket, or
// at the granularity asked for.
func (h handlers) monitorSeries(w http.ResponseWriter, r *http.Request) {
	q, window, query, err := monitorQuery(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	g := store.Granularity(query.Get("granularity"))
	if g != "" && g.Check() != nil {
		h.fail(w, r, badRequest("granularity must be 'trace', 'minute', 'hour', 'day' or 'week'"))
		return
	}
	scores, err := h.scoreStore()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ctx, sc := r.Context(), scopeFrom(r.Context())
	var points []store.SeriesPoint
	if g == "" {
		if points, err = scores.MonitorSeries(ctx, sc, q, store.GranularityTrace, rawSeriesPoints+1); err == nil {
			g = store.GranularityTrace
			if len(points) > rawSeriesPoints {
				g = seriesGranularity(q.EndTime.Sub(q.StartTime))
				points, err = scores.MonitorSeries(ctx, sc, q, g, maxSeriesPoints+1)
			}
		}
	} else {
		points, err = scores.MonitorSeries(ctx, sc, q, g, maxSeriesPoints+1)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	resp := TimeSeriesResponse{MonitorID: q.MonitorID, Granularity: string(g), TimeRange: window, Evaluators: []EvaluatorSeries{}}
	if len(points) > maxSeriesPoints {
		points, resp.Truncated = points[:maxSeriesPoints], true
	}
	index := map[string]int{}
	for _, name := range q.Evaluators {
		if _, ok := index[name]; !ok {
			index[name] = len(resp.Evaluators)
			resp.Evaluators = append(resp.Evaluators, EvaluatorSeries{EvaluatorName: name, Points: []SeriesPoint{}})
		}
	}
	for _, p := range points {
		i, ok := index[p.Evaluator]
		if !ok {
			i = len(resp.Evaluators)
			index[p.Evaluator] = i
			resp.Evaluators = append(resp.Evaluators, EvaluatorSeries{EvaluatorName: p.Evaluator, Points: []SeriesPoint{}})
		}
		resp.Evaluators[i].Points = append(resp.Evaluators[i].Points, SeriesPoint{
			Timestamp: formatTime(p.Time), TraceID: p.TraceID, Count: p.Count, SkippedCount: p.Skipped, Aggregations: aggregations(p.Mean),
		})
	}
	h.ok(w, r, resp)
}

// monitorBreakdown serves GET /monitors/{monitorId}/scores/breakdown: span scores of one level by span label.
func (h handlers) monitorBreakdown(w http.ResponseWriter, r *http.Request) {
	q, window, _, err := monitorQuery(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if q.Level != store.LevelAgent && q.Level != store.LevelLLM {
		h.fail(w, r, badRequest("level must be 'agent' or 'llm'"))
		return
	}
	scores, err := h.scoreStore()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	labels, err := scores.MonitorBreakdown(r.Context(), scopeFrom(r.Context()), q)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	resp := BreakdownResponse{MonitorID: q.MonitorID, Level: q.Level, TimeRange: window, Groups: []LabelGroup{}}
	index := map[string]int{}
	for _, l := range labels {
		i, ok := index[l.Label]
		if !ok {
			i = len(resp.Groups)
			index[l.Label] = i
			resp.Groups = append(resp.Groups, LabelGroup{Label: l.Label, Evaluators: []LabelEvaluator{}})
		}
		resp.Groups[i].Evaluators = append(resp.Groups[i].Evaluators, LabelEvaluator{
			EvaluatorName: l.Evaluator, Mean: l.Mean, Count: l.Count, SkippedCount: l.Skipped,
		})
	}
	h.ok(w, r, resp)
}
