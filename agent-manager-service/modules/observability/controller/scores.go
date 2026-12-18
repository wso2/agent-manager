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
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"maps"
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
	// minuteWindow is the longest window whose points are per minute when no granularity is asked for.
	minuteWindow = 3 * time.Hour
	// maxScoreCursorLen is longer than any cursor encodeScoreCursor makes.
	maxScoreCursorLen = 1024
)

// A series' granularities: one point per trace or per minute, read from the score store, or per hour, day or week,
// read from run totals.
const (
	granularityTrace  = "trace"
	granularityMinute = "minute"
	granularityHour   = "hour"
	granularityDay    = "day"
	granularityWeek   = "week"
)

// Score levels: what one score is for.
const (
	levelTrace = store.LevelTrace
	levelAgent = store.LevelAgent
	levelLLM   = store.LevelLLM
)

// scoreCursorKey is the last score of a run's score page, sorted by evaluator, trace and span.
type scoreCursorKey struct {
	Evaluator string `json:"e"`
	TraceID   string `json:"t"`
	SpanID    string `json:"s"`
}

// encodeScoreCursor is the place of sc, a page's last score, as an opaque cursor; the read filters by Scope and run,
// so it is only a position.
func encodeScoreCursor(sc store.Score) string {
	b, _ := json.Marshal(scoreCursorKey{Evaluator: sc.Evaluator, TraceID: sc.TraceID, SpanID: sc.SpanID})
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeScoreCursor reads a cursor encodeScoreCursor made; any other is store.ErrInvalidCursor.
func decodeScoreCursor(raw string) (*store.ScorePosition, error) {
	var k scoreCursorKey
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if len(raw) > maxScoreCursorLen || err != nil || json.Unmarshal(b, &k) != nil || k.TraceID == "" {
		return nil, store.ErrInvalidCursor
	}
	return &store.ScorePosition{Evaluator: k.Evaluator, TraceID: k.TraceID, SpanID: k.SpanID}, nil
}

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
	Count      int             `json:"count"`
	List       []RunScore      `json:"list"`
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
	if h.db == nil || h.scores == nil {
		return &statusError{status: http.StatusNotImplemented, msg: "this server keeps no scores"}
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
	ids, _, err := h.scopeMonitors(r)
	return ids, err
}

// scopeMonitors are monitorIDs, with each monitor's evaluators' display names by their names.
func (h handlers) scopeMonitors(r *http.Request) ([]string, map[string]map[string]string, error) {
	sc := scopeFrom(r.Context())
	if !isUUID(sc.OrgID) || !isUUID(sc.ProjectID) || !isUUID(sc.AgentID) {
		return nil, nil, nil
	}
	var rows []monitorCopy
	err := h.db.WithContext(r.Context()).Select("id", "evaluators").
		Where("org_id = ? AND project_id = ? AND agent_id = ?", sc.OrgID, sc.ProjectID, sc.AgentID).Order("id").Find(&rows).Error
	if err != nil {
		return nil, nil, err
	}
	ids, labels := make([]string, len(rows)), make(map[string]map[string]string, len(rows))
	for i, m := range rows {
		ids[i], labels[m.ID] = m.ID, m.labels()
	}
	return ids, labels, nil
}

// evaluatorNamed is the name of the evaluator filter names, by its name or its display name in one of the monitors.
func evaluatorNamed(labels map[string]map[string]string, filter string) string {
	ids := slices.Sorted(maps.Keys(labels))
	for _, id := range ids {
		if _, ok := labels[id][filter]; ok {
			return filter
		}
	}
	for _, id := range ids {
		if name := nameOf(labels[id], filter); name != filter {
			return name
		}
	}
	return filter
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

// storedScores are the scores the monitors that exist gave traceIDs, listed in the window from from to to: their
// traces started from a minute before it to a day after it, as their spans are read.
func (h handlers) storedScores(r *http.Request, traceIDs []string, from, to time.Time) ([]store.Score, map[string]map[string]string, error) {
	monitors, labels, err := h.scopeMonitors(r)
	if err != nil {
		return nil, nil, err
	}
	from, to = store.TraceBounds(from, to)
	rows, err := h.scores.TraceScores(r.Context(), scopeFrom(r.Context()), monitors, traceIDs, from, to)
	return rows, labels, err
}

// scoresOfTrace is one trace's scores in the request's scope, by monitor.
func (h handlers) scoresOfTrace(r *http.Request, traceID string, from, to time.Time) (*TraceScoresResponse, error) {
	rows, labels, err := h.storedScores(r, []string{traceID}, from, to)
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
			m.Evaluators = append(m.Evaluators, scoreValue(sc, labels[sc.MonitorID]))
			continue
		}
		key := [2]string{sc.MonitorID, sc.SpanID}
		j, ok := spans[key]
		if !ok {
			j = len(m.Spans)
			spans[key] = j
			m.Spans = append(m.Spans, SpanScoring{SpanID: sc.SpanID, SpanLabel: sc.SpanLabel, Evaluators: []ScoreValue{}})
		}
		m.Spans[j].Evaluators = append(m.Spans[j].Evaluators, scoreValue(sc, labels[sc.MonitorID]))
	}
	return resp, nil
}

// scoreValue is a stored score as the routes show it, its evaluator by its display name in labels.
func scoreValue(sc store.Score, labels map[string]string) ScoreValue {
	return ScoreValue{
		EvaluatorName: labelOf(labels, sc.Evaluator), Level: sc.Level, Score: sc.Value, Explanation: sc.Explanation,
		SkipReason: sc.SkipReason, RunID: sc.RunID, CreatedAt: formatTime(sc.ScoredAt),
	}
}

// traceSummaries are the listed traces' scores, each evaluator's over a trace and its spans.
func (h handlers) traceSummaries(r *http.Request, traceIDs []string, win window) (map[string]*TraceScoreSummary, error) {
	monitors, labels, err := h.scopeMonitors(r)
	if err != nil {
		return nil, err
	}
	from, to := store.TraceBounds(win.start, win.end)
	rows, err := h.scores.TraceTotals(r.Context(), scopeFrom(r.Context()), monitors, traceIDs, from, to)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*TraceScoreSummary, len(traceIDs))
	for _, id := range traceIDs {
		out[id] = &TraceScoreSummary{Evaluators: []TraceEvaluation{}}
	}
	sums := map[string]*store.ScoreTotal{}
	for _, t := range rows {
		s, ok := out[t.TraceID]
		if !ok {
			continue
		}
		s.Evaluators = append(s.Evaluators, TraceEvaluation{
			MonitorID: t.MonitorID, EvaluatorName: labelOf(labels[t.MonitorID], t.Evaluator), Level: t.Level, Count: t.Count, SkippedCount: t.Skipped,
			Mean: mean(t.Sum, t.Count-t.Skipped),
		})
		all := sums[t.TraceID]
		if all == nil {
			all = &store.ScoreTotal{}
			sums[t.TraceID] = all
		}
		all.Count, all.Skipped, all.Sum = all.Count+t.Count, all.Skipped+t.Skipped, all.Sum+t.Sum
	}
	for id, all := range sums {
		s := out[id]
		s.Count, s.SkippedCount, s.Mean = all.Count, all.Skipped, mean(all.Sum, all.Count-all.Skipped)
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
	var after *store.ScorePosition
	if raw := query.Get("cursor"); raw != "" {
		if after, err = decodeScoreCursor(raw); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	rows, err := h.scores.RunScores(r.Context(), scopeFrom(r.Context()), mon.ID, runID, after, limit+1)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	resp := RunScoresResponse{MonitorID: mon.ID, RunID: runID, List: []RunScore{}, Pagination: ScorePagination{Limit: limit}}
	if len(rows) > limit {
		rows = rows[:limit]
		resp.Pagination.NextCursor = encodeScoreCursor(rows[limit-1])
	}
	for _, s := range rows {
		resp.List = append(resp.List, RunScore{
			ScoreValue: scoreValue(s, mon.labels()), TraceID: s.TraceID, SpanID: s.SpanID, SpanLabel: s.SpanLabel, TraceStartTime: formatTime(s.TraceStart),
		})
	}
	resp.Count = len(resp.List)
	h.ok(w, r, resp)
}

// monitorScoreQuery is a monitor's score query: the monitor, the required window, and the evaluator and level filters.
type monitorScoreQuery struct {
	mon        monitorCopy
	labels     map[string]string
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
	case "", levelTrace, levelAgent, levelLLM:
	default:
		return q, badRequest("level must be 'trace', 'agent' or 'llm'")
	}
	if q.mon, err = h.monitor(r); err != nil {
		return q, err
	}
	q.labels = q.mon.labels()
	for i, name := range q.evaluators {
		q.evaluators[i] = nameOf(q.labels, name)
	}
	return q, nil
}

// labels are the monitor's evaluators' display names, by their names.
func (m monitorCopy) labels() map[string]string {
	out := make(map[string]string, len(m.Evaluators))
	for _, ev := range m.Evaluators {
		out[ev.Name] = ev.DisplayName
	}
	return out
}

// labelOf is the display name of the evaluator named name, or name for one the monitor no longer has.
func labelOf(labels map[string]string, name string) string {
	if label, ok := labels[name]; ok && label != "" {
		return label
	}
	return name
}

// nameOf is the name of the evaluator a filter names, by its name or its display name.
func nameOf(labels map[string]string, filter string) string {
	if _, ok := labels[filter]; ok {
		return filter
	}
	for name, label := range labels {
		if label == filter {
			return name
		}
	}
	return filter
}

// hourTotal is a monitor's totals for one evaluator, span label and hour of trace starts, over the runs that count.
type hourTotal struct {
	Name      string    `gorm:"column:name"`
	Level     string    `gorm:"column:level"`
	SpanLabel string    `gorm:"column:span_label"`
	Hour      time.Time `gorm:"column:hour"`
	Total     int64     `gorm:"column:total"`
	Skipped   int64     `gorm:"column:skipped"`
	Failed    int64     `gorm:"column:failed"`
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
		Select("t.name, t.level, t.span_label, t.hour, SUM(t.total) AS total, SUM(t.skipped) AS skipped, SUM(t.failed) AS failed,"+
			" SUM(CASE WHEN t.mean_ppm IS NULL THEN 0 ELSE CAST(t.mean_ppm AS BIGINT) * (t.total - t.skipped - t.failed) END) AS weighted").
		Joins("JOIN "+runsTable+" r ON r.id = t.run_id").
		Where("r.org_id = ? AND r.monitor_id = ? AND r.state = ?", q.mon.OrgID, q.mon.ID, runSuccess).
		Where("t.hour >= ? AND t.hour <= ?", q.from.UTC().Truncate(time.Hour), q.to.UTC()).
		Where("NOT EXISTS (" + newer + ")").
		Group("t.name, t.level, t.span_label, t.hour").
		Order("t.hour, t.name, t.span_label").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(rows, func(t hourTotal) bool { return !q.keeps(t.Name, t.Level) }), nil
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
		k := key{t.Name, t.Level}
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
			EvaluatorName: labelOf(q.labels, k.evaluator), Level: k.level, Count: int(s.total), SkippedCount: int(s.unscored),
			Aggregations: aggregations(s.mean()),
		})
	}
	h.ok(w, r, resp)
}

// seriesGranularity is the bucket for a window with more scored traces than rawSeriesPoints.
func seriesGranularity(d time.Duration) string {
	switch {
	case d <= minuteWindow:
		return granularityMinute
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

// tracePoints are the query's monitor's scores per trace and evaluator, from the score store; at most limit points.
func (h handlers) tracePoints(ctx context.Context, sc store.Scope, q monitorScoreQuery, limit int) ([]seriesPoint, error) {
	return h.storePoints(ctx, sc, q, false, limit)
}

// minutePoints are the query's monitor's scores per evaluator and minute, from the score store; at most limit points.
func (h handlers) minutePoints(ctx context.Context, sc store.Scope, q monitorScoreQuery, limit int) ([]seriesPoint, error) {
	return h.storePoints(ctx, sc, q, true, limit)
}

// storePoints are the query's monitor's chart points from the score store, as the route shows them.
func (h handlers) storePoints(ctx context.Context, sc store.Scope, q monitorScoreQuery, byMinute bool, limit int) ([]seriesPoint, error) {
	rows, err := h.scores.ScorePoints(ctx, sc, store.PointQuery{
		MonitorID: q.mon.ID, From: q.from, To: q.to, Evaluators: q.evaluators, Level: q.level, ByMinute: byMinute, Limit: limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]seriesPoint, len(rows))
	for i, p := range rows {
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
		k := key{bucketStart(granularity, t.Hour), t.Name}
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

// timePoints are the query's monitor's scores per evaluator and minute, from the score store, or per hour, day or
// week, from run totals.
func (h handlers) timePoints(ctx context.Context, sc store.Scope, q monitorScoreQuery, granularity string) ([]seriesPoint, error) {
	if granularity == granularityMinute {
		return h.minutePoints(ctx, sc, q, maxSeriesPoints+1)
	}
	return h.bucketPoints(ctx, q, granularity)
}

// monitorSeries serves GET /monitors/{monitorId}/scores/timeseries: each evaluator's scores by trace while the
// window has few scored traces, else by minute up to 3 hours, by hour, day or week beyond, or at the granularity
// asked for.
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
		granularity = granularityTrace
		if points, err = h.tracePoints(ctx, sc, q, rawSeriesPoints+1); err == nil && (len(points) == 0 || len(points) > rawSeriesPoints) {
			granularity = seriesGranularity(q.to.Sub(q.from))
			// Scores expire with their traces, and run totals don't: a window with no score left is shown from the totals.
			if granularity == granularityMinute && len(points) == 0 {
				granularity = granularityHour
			}
			points, err = h.timePoints(ctx, sc, q, granularity)
		}
	case granularityTrace:
		points, err = h.tracePoints(ctx, sc, q, maxSeriesPoints+1)
	case granularityMinute, granularityHour, granularityDay, granularityWeek:
		points, err = h.timePoints(ctx, sc, q, granularity)
	default:
		err = badRequest("granularity must be 'trace', 'minute', 'hour', 'day' or 'week'")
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
			resp.Evaluators = append(resp.Evaluators, EvaluatorSeries{EvaluatorName: labelOf(q.labels, name), Points: []SeriesPoint{}})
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
	if q.level != levelAgent && q.level != levelLLM {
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
		k := key{t.SpanLabel, t.Name}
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
		g.Evaluators = append(g.Evaluators, LabelEvaluator{EvaluatorName: labelOf(q.labels, k.evaluator), Mean: s.mean(), Count: int(s.total), SkippedCount: int(s.unscored)})
	}
	h.ok(w, r, resp)
}
