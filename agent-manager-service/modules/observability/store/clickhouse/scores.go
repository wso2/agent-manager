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

package clickhouse

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

var _ store.ScoreReader = (*Store)(nil)

// onlyScores keeps the score spans the collector labelled: a span an agent sent in the score scope has no label.
const onlyScores = "ScopeName = '" + store.ScoreScope + "' AND ResourceAttributes['" + store.ScoreLabel + "'] = '" + store.ScoreLabelValue + "'"

// scoredSpan is the span a score span scores: none for a trace's own score, else its parent.
var scoredSpan = "if(" + attr(store.AttrScoreLevel) + " = " + lit(store.LevelTrace) + ", '', ParentSpanId)"

// newestScores selects the newest score of each trace, monitor, evaluator and scored span among the Scope's score
// spans that where also selects; of two scored together, the one with the larger span ID.
func newestScores(sc store.Scope, where string, params map[string]string) string {
	return `SELECT trace_id, monitor_id, evaluator, span_id, scored_at,
  tupleElement(newest, 1) AS run_id, tupleElement(newest, 2) AS level, tupleElement(newest, 3) AS value,
  tupleElement(newest, 4) AS explanation, tupleElement(newest, 5) AS skip_reason, tupleElement(newest, 6) AS span_label,
  tupleElement(newest, 7) AS at_ns
FROM (
SELECT
  TraceId AS trace_id,
  ` + attr(store.AttrScoreMonitor) + ` AS monitor_id,
  ` + attr(store.AttrScoreEvaluator) + ` AS evaluator,
  ` + scoredSpan + ` AS span_id,
  max(` + attr(store.AttrScoredAt) + `) AS scored_at,
  argMax((` + attr(store.AttrScoreRun) + `, ` + attr(store.AttrScoreLevel) + `, ` + attr(store.AttrScoreValue) + `, ` +
		attr(store.AttrScoreExplanation) + `, ` + attr(store.AttrScoreSkipReason) + `, ` + attr(store.AttrScoreSpanLabel) +
		`, toUnixTimestamp64Nano(Timestamp)), (` + attr(store.AttrScoredAt) + `, SpanId)) AS newest
FROM ` + Table + `
WHERE ` + scopeIDs(sc, params) + ` AND ` + onlyScores + where + `
GROUP BY trace_id, monitor_id, evaluator, span_id
)`
}

// ofMonitors narrows score spans to those of monitorIDs, bound as score_monitors.
func ofMonitors(monitorIDs []string, params map[string]string) string {
	params["score_monitors"] = arrayParam(monitorIDs)
	return " AND " + attr(store.AttrScoreMonitor) + " IN {score_monitors:Array(String)}"
}

// scoreFilter narrows a trace list to the traces with a score of monitorIDs that meets f's score filter and that no
// later score replaced; spread bounds the score spans as it bounds the list's spans.
func scoreFilter(sc store.Scope, f store.TraceFilters, monitorIDs []string, spread string, params map[string]string) string {
	inner := spread + ofMonitors(monitorIDs, params)
	if f.Evaluator != "" {
		params["score_evaluator"] = strParam(f.Evaluator)
		inner += " AND " + attr(store.AttrScoreEvaluator) + " = {score_evaluator:String}"
	}
	where := "value != ''"
	if f.ScoreLevel == store.ScoreLevelSpan {
		where += " AND level != " + lit(store.LevelTrace)
	} else {
		where += " AND level = " + lit(store.LevelTrace)
	}
	if f.MinScore != nil {
		params["min_score"] = strconv.FormatFloat(*f.MinScore, 'g', -1, 64)
		where += " AND toFloat64OrZero(value) >= {min_score:Float64}"
	}
	if f.MaxScore != nil {
		params["max_score"] = strconv.FormatFloat(*f.MaxScore, 'g', -1, 64)
		where += " AND toFloat64OrZero(value) <= {max_score:Float64}"
	}
	return " AND TraceId IN (SELECT trace_id FROM (" + newestScores(sc, inner, params) + ") WHERE " + where + ")"
}

// scoreRow is one score as newestScores selects it.
type scoreRow struct {
	TraceID     string `json:"trace_id"`
	MonitorID   string `json:"monitor_id"`
	Evaluator   string `json:"evaluator"`
	SpanID      string `json:"span_id"`
	ScoredAt    string `json:"scored_at"`
	RunID       string `json:"run_id"`
	Level       string `json:"level"`
	Value       string `json:"value"`
	Explanation string `json:"explanation"`
	SkipReason  string `json:"skip_reason"`
	SpanLabel   string `json:"span_label"`
	AtNs        int64  `json:"at_ns"`
}

// score is the row as a score; false for one no run could have sent.
func (r scoreRow) score() (store.Score, bool) {
	sc := store.Score{
		MonitorID: r.MonitorID, RunID: r.RunID, Evaluator: r.Evaluator, Level: r.Level, TraceID: r.TraceID, SpanID: r.SpanID,
		Explanation: r.Explanation, SkipReason: r.SkipReason, SpanLabel: r.SpanLabel, At: time.Unix(0, r.AtNs).UTC(),
	}
	at, err := time.Parse(store.ScoredAtLayout, r.ScoredAt)
	if err != nil || (r.Level != store.LevelTrace && r.Level != store.LevelAgent && r.Level != store.LevelLLM) ||
		r.MonitorID == "" || r.RunID == "" || r.Evaluator == "" {
		return store.Score{}, false
	}
	sc.ScoredAt = at
	if r.Value != "" {
		v, err := strconv.ParseFloat(r.Value, 64)
		if err != nil {
			return store.Score{}, false
		}
		sc.Value = &v
	}
	return sc, true
}

// scores runs a query of newestScores rows.
func (s *Store) scores(ctx context.Context, sql string, params map[string]string) ([]store.Score, error) {
	out := []store.Score{}
	err := s.c.query(ctx, sql, params, func(line []byte) error {
		var r scoreRow
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		if sc, ok := r.score(); ok {
			out = append(out, sc)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// TraceScores lists the scores of q's traces in the Scope, read within store.TraceBounds of q's window.
func (s *Store) TraceScores(ctx context.Context, sc store.Scope, q store.TraceScoreQuery) ([]store.Score, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	if len(q.TraceIDs) == 0 || len(q.MonitorIDs) == 0 {
		return []store.Score{}, nil
	}
	params := map[string]string{"traces": arrayParam(q.TraceIDs)}
	window, empty := spanWindow(q.StartTime, q.EndTime, params)
	if empty {
		return []store.Score{}, nil
	}
	where := window + " AND TraceId IN {traces:Array(String)}" + ofMonitors(q.MonitorIDs, params)
	return s.scores(ctx, newestScores(sc, where, params)+" ORDER BY trace_id, monitor_id, evaluator, span_id", params)
}

// RunScores pages the scores of q's run that no later run of its monitor replaced, read within store.TraceBounds of
// the run's window.
func (s *Store) RunScores(ctx context.Context, sc store.Scope, q store.RunScoreQuery) (*store.ScorePage, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	params := map[string]string{"run": strParam(q.RunID)}
	window, empty := spanWindow(q.StartTime, q.EndTime, params)
	if empty {
		return &store.ScorePage{Scores: []store.Score{}}, nil
	}
	where := "run_id = {run:String}"
	if q.Cursor != "" {
		k, err := store.DecodeScoreCursor(q.Cursor)
		if err != nil {
			return nil, err
		}
		params["after_evaluator"], params["after_trace"], params["after_span"] = strParam(k.Evaluator), strParam(k.TraceID), strParam(k.SpanID)
		where += " AND (evaluator, trace_id, span_id) > ({after_evaluator:String}, {after_trace:String}, {after_span:String})"
	}
	sql := newestScores(sc, window+ofMonitors([]string{q.MonitorID}, params), params) +
		" WHERE " + where + " ORDER BY evaluator, trace_id, span_id" + limitClause(nextLimit(q.Limit), params)
	scores, err := s.scores(ctx, sql, params)
	if err != nil {
		return nil, err
	}
	// The rows are past the cursor already.
	q.Cursor = ""
	return store.RunScoresPage(scores, q)
}

// TraceSeries totals q's monitor's scores per trace and evaluator, for the Scope's traces whose root span starts in
// the window; their score spans are read within store.TraceBounds of it.
func (s *Store) TraceSeries(ctx context.Context, sc store.Scope, q store.MonitorScoreQuery, limit int) ([]store.TracePoint, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	params := map[string]string{}
	window, empty := windowFilter(q.StartTime, q.EndTime, params)
	if empty {
		return []store.TracePoint{}, nil
	}
	// Widening a window that is not empty never empties it.
	traceFrom, traceTo := store.TraceBounds(q.StartTime, q.EndTime)
	spread, _ := timeFilter(traceFrom, traceTo, "trace_from", "trace_to", params)
	inner := spread + ofMonitors([]string{q.MonitorID}, params) + " AND TraceId IN (SELECT TraceId FROM " + Table +
		" WHERE " + scopeFilter(sc, params) + " AND ParentSpanId = ''" + window + ")"
	if len(q.Evaluators) > 0 {
		params["score_evaluators"] = arrayParam(q.Evaluators)
		inner += " AND " + attr(store.AttrScoreEvaluator) + " IN {score_evaluators:Array(String)}"
	}
	level := ""
	if q.Level != "" {
		params["score_level"] = strParam(q.Level)
		level = " WHERE level = {score_level:String}"
	}
	sql := `SELECT evaluator, trace_id, min(at_ns) AS first_ns, count() AS scores, countIf(value = '') AS skipped,
  sumIf(toFloat64OrZero(value), value != '') AS total
FROM (` + newestScores(sc, inner, params) + `)` + level + `
GROUP BY evaluator, trace_id
ORDER BY first_ns, trace_id, evaluator` + limitClause(limit, params)
	out := []store.TracePoint{}
	err := s.c.query(ctx, sql, params, func(line []byte) error {
		var r struct {
			Evaluator string  `json:"evaluator"`
			TraceID   string  `json:"trace_id"`
			FirstNs   int64   `json:"first_ns"`
			Scores    int     `json:"scores"`
			Skipped   int     `json:"skipped"`
			Total     float64 `json:"total"`
		}
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		out = append(out, store.TracePoint{
			Evaluator: r.Evaluator, TraceID: r.TraceID, At: time.Unix(0, r.FirstNs).UTC(), Count: r.Scores, Skipped: r.Skipped, Sum: r.Total,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
