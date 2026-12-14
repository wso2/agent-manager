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
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// ScoresTable is the score table, next to the span table.
const ScoresTable = "amp_scores"

// scoresFinal reads the score table with replaced rows merged away; every score read uses it.
const scoresFinal = ScoresTable + " FINAL"

var (
	_ store.ScoreStore = (*Store)(nil)
	_ store.Cleaner    = (*Store)(nil)
)

// scoreRecord is a score as WriteScores inserts it; created_at is the server's.
type scoreRecord struct {
	OrgID       string   `json:"org_id"`
	ProjectID   string   `json:"project_id"`
	AgentID     string   `json:"agent_id"`
	MonitorID   string   `json:"monitor_id"`
	RunID       string   `json:"run_id"`
	Evaluator   string   `json:"evaluator"`
	Level       string   `json:"level"`
	TraceID     string   `json:"trace_id"`
	SpanID      string   `json:"span_id"`
	Score       *float64 `json:"score"`
	Explanation string   `json:"explanation"`
	SkipReason  string   `json:"skip_reason"`
	SpanLabel   string   `json:"span_label"`
	TraceStart  string   `json:"trace_start"`
}

const scoreInsert = "INSERT INTO " + ScoresTable + ` (org_id, project_id, agent_id, monitor_id, run_id, evaluator, level,
  trace_id, span_id, score, explanation, skip_reason, span_label, trace_start) FORMAT JSONEachRow
`

// WriteScores inserts scores under the Scope in one statement, only the last of each key.
func (s *Store) WriteScores(ctx context.Context, sc store.Scope, scores []store.Score) error {
	if err := store.CheckScores(sc, scores); err != nil {
		return err
	}
	if len(scores) == 0 {
		return nil
	}
	last := make(map[store.ScoreKey]int, len(scores))
	for i, x := range scores {
		last[store.KeyOf(sc, x)] = i
	}
	var b strings.Builder
	b.WriteString(scoreInsert)
	for i, x := range scores {
		if last[store.KeyOf(sc, x)] != i {
			continue
		}
		line, err := json.Marshal(scoreRecord{
			OrgID: sc.OrgID, ProjectID: sc.ProjectID, AgentID: sc.AgentID,
			MonitorID: x.MonitorID, RunID: x.RunID, Evaluator: x.Evaluator, Level: x.Level,
			TraceID: x.TraceID, SpanID: x.SpanID, Score: x.Value,
			Explanation: x.Explanation, SkipReason: x.SkipReason, SpanLabel: x.SpanLabel,
			TraceStart: x.TraceStart.UTC().Format("2006-01-02 15:04:05.000000000"),
		})
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return s.c.exec(ctx, b.String(), nil)
}

// DeleteMonitor deletes a monitor's scores; deleting what is gone succeeds, so a retry is safe.
func (s *Store) DeleteMonitor(ctx context.Context, orgID, agentID, monitorID string) error {
	if err := store.CheckDelete(orgID, agentID, monitorID); err != nil {
		return err
	}
	return s.c.exec(ctx, "DELETE FROM "+ScoresTable+" WHERE org_id = {org:String} AND agent_id = {agent:String} AND monitor_id = {monitor:String}",
		map[string]string{"org": strParam(orgID), "agent": strParam(agentID), "monitor": strParam(monitorID)})
}

// scoreColumns are a score's columns as scoreRow reads them.
const scoreColumns = `monitor_id, run_id, evaluator, level, trace_id, span_id, score, explanation, skip_reason, span_label,
  toUnixTimestamp64Nano(trace_start) AS trace_start_ns, toUnixTimestamp64Nano(created_at) AS created_ns`

// scoreRow is one score as scoreColumns select it.
type scoreRow struct {
	MonitorID    string   `json:"monitor_id"`
	RunID        string   `json:"run_id"`
	Evaluator    string   `json:"evaluator"`
	Level        string   `json:"level"`
	TraceID      string   `json:"trace_id"`
	SpanID       string   `json:"span_id"`
	Score        *float64 `json:"score"`
	Explanation  string   `json:"explanation"`
	SkipReason   string   `json:"skip_reason"`
	SpanLabel    string   `json:"span_label"`
	TraceStartNs int64    `json:"trace_start_ns"`
	CreatedNs    int64    `json:"created_ns"`
}

// readScores runs sql and appends each score it selects to out.
func (s *Store) readScores(ctx context.Context, sql string, params map[string]string, out *[]store.Score) error {
	return s.c.query(ctx, sql, params, func(line []byte) error {
		var r scoreRow
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		*out = append(*out, store.Score{
			MonitorID: r.MonitorID, RunID: r.RunID, Evaluator: r.Evaluator, Level: r.Level,
			TraceID: r.TraceID, SpanID: r.SpanID, Value: r.Score,
			Explanation: r.Explanation, SkipReason: r.SkipReason, SpanLabel: r.SpanLabel,
			TraceStart: time.Unix(0, r.TraceStartNs).UTC(), CreatedAt: time.Unix(0, r.CreatedNs).UTC(),
		})
		return nil
	})
}

// TraceScores lists the Scope's scores of the given traces.
func (s *Store) TraceScores(ctx context.Context, sc store.Scope, traceIDs []string) ([]store.Score, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	out := []store.Score{}
	if len(traceIDs) == 0 {
		return out, nil
	}
	params := map[string]string{"traces": arrayParam(traceIDs)}
	sql := "SELECT " + scoreColumns + " FROM " + scoresFinal +
		" WHERE " + scopeFilter(sc, params) + " AND trace_id IN {traces:Array(String)}" +
		" ORDER BY trace_id, monitor_id, evaluator, span_id"
	if err := s.readScores(ctx, sql, params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// RunScores lists one monitor run's scores in the Scope, a page at a time after the cursor's position.
func (s *Store) RunScores(ctx context.Context, sc store.Scope, monitorID, runID string, q store.ScorePageQuery) (*store.ScorePage, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	params := map[string]string{"monitor": strParam(monitorID), "run": strParam(runID)}
	where := scopeFilter(sc, params) + " AND monitor_id = {monitor:String} AND run_id = {run:String}"
	if q.Cursor != "" {
		k, err := store.DecodeScoreCursor(q.Cursor)
		if err != nil {
			return nil, err
		}
		params["after_e"], params["after_t"], params["after_s"] = strParam(k.Evaluator), strParam(k.TraceID), strParam(k.SpanID)
		where += " AND (evaluator, trace_id, span_id) > ({after_e:String}, {after_t:String}, {after_s:String})"
	}
	sql := "SELECT " + scoreColumns + " FROM " + scoresFinal + " WHERE " + where +
		" ORDER BY evaluator, trace_id, span_id" + limitClause(nextLimit(q.Limit), params)
	page := &store.ScorePage{Scores: []store.Score{}}
	if err := s.readScores(ctx, sql, params, &page.Scores); err != nil {
		return nil, err
	}
	if q.Limit > 0 && len(page.Scores) > q.Limit {
		page.Scores = page.Scores[:q.Limit]
		last := page.Scores[q.Limit-1]
		page.NextCursor = store.EncodeScoreCursor(store.ScoreCursorKey{Evaluator: last.Evaluator, TraceID: last.TraceID, SpanID: last.SpanID})
	}
	return page, nil
}

// monitorFilter is the WHERE clause for q's scores in the Scope; empty when no trace start can be in the window.
func monitorFilter(sc store.Scope, q store.MonitorScoreQuery, params map[string]string) (where string, empty bool) {
	params["monitor"] = strParam(q.MonitorID)
	where = scopeFilter(sc, params) + " AND monitor_id = {monitor:String}"
	window, empty := timeFilter("trace_start", q.StartTime, q.EndTime, "from", "to", params)
	if empty {
		return "", true
	}
	where += window
	if len(q.Evaluators) > 0 {
		params["evaluators"] = arrayParam(q.Evaluators)
		where += " AND evaluator IN {evaluators:Array(String)}"
	}
	if q.Level != "" {
		params["level"] = strParam(q.Level)
		where += " AND level = {level:String}"
	}
	return where, false
}

// groupRow is the totals of one group of scores.
type groupRow struct {
	Evaluator string   `json:"evaluator"`
	Level     string   `json:"level"`
	Label     string   `json:"span_label"`
	TraceID   string   `json:"trace_id"`
	AtNs      int64    `json:"at_ns"`
	Count     int      `json:"n"`
	Skipped   int      `json:"skipped"`
	Mean      *float64 `json:"mean"`
}

// readGroups runs sql and hands each group it selects to add.
func (s *Store) readGroups(ctx context.Context, sql string, params map[string]string, add func(groupRow)) error {
	return s.c.query(ctx, sql, params, func(line []byte) error {
		var r groupRow
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		add(r)
		return nil
	})
}

// groupTotals counts a group's scores and skipped ones and averages the rest; avg skips NULLs.
const groupTotals = "count() AS n, countIf(score IS NULL) AS skipped, avg(score) AS mean"

// MonitorSummary totals each evaluator's scores of one monitor, by evaluator and level.
func (s *Store) MonitorSummary(ctx context.Context, sc store.Scope, q store.MonitorScoreQuery) ([]store.EvaluatorSummary, error) {
	if err := q.Check(sc); err != nil {
		return nil, err
	}
	out := []store.EvaluatorSummary{}
	params := map[string]string{}
	where, empty := monitorFilter(sc, q, params)
	if empty {
		return out, nil
	}
	sql := "SELECT evaluator, level, " + groupTotals + " FROM " + scoresFinal + " WHERE " + where +
		" GROUP BY evaluator, level ORDER BY evaluator, level"
	err := s.readGroups(ctx, sql, params, func(r groupRow) {
		out = append(out, store.EvaluatorSummary{Evaluator: r.Evaluator, Level: r.Level, Count: r.Count, Skipped: r.Skipped, Mean: r.Mean})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// bucketStart is each bucket's start of a trace start in UTC seconds; weeks start on Monday.
var bucketStart = map[store.Granularity]string{
	store.GranularityMinute: "toStartOfMinute(start)",
	store.GranularityHour:   "toStartOfHour(start)",
	store.GranularityDay:    "toStartOfDay(start)",
	store.GranularityWeek:   "toDateTime(toMonday(start), 'UTC')",
}

// MonitorSeries is each evaluator's scores of one monitor by trace, or by time bucket of trace means.
func (s *Store) MonitorSeries(ctx context.Context, sc store.Scope, q store.MonitorScoreQuery, g store.Granularity, limit int) ([]store.SeriesPoint, error) {
	if err := q.Check(sc); err != nil {
		return nil, err
	}
	if err := g.Check(); err != nil {
		return nil, err
	}
	out := []store.SeriesPoint{}
	params := map[string]string{}
	where, empty := monitorFilter(sc, q, params)
	if empty {
		return out, nil
	}
	var sql string
	if g == store.GranularityTrace {
		sql = "SELECT evaluator, trace_id, toUnixTimestamp64Nano(min(trace_start)) AS at_ns, " + groupTotals +
			" FROM " + scoresFinal + " WHERE " + where +
			" GROUP BY evaluator, trace_id ORDER BY evaluator, at_ns, trace_id"
	} else {
		sql = `SELECT evaluator, toInt64(toUnixTimestamp(` + bucketStart[g] + `)) * 1000000000 AS at_ns,
  count() AS n, countIf(trace_mean IS NULL) AS skipped, avg(trace_mean) AS mean
FROM (
  SELECT evaluator, trace_id, min(trace_start) AS start, avg(score) AS trace_mean
  FROM ` + scoresFinal + ` WHERE ` + where + `
  GROUP BY evaluator, trace_id
)
GROUP BY evaluator, at_ns ORDER BY evaluator, at_ns`
	}
	sql += limitClause(limit, params)
	err := s.readGroups(ctx, sql, params, func(r groupRow) {
		out = append(out, store.SeriesPoint{
			Evaluator: r.Evaluator, Time: time.Unix(0, r.AtNs).UTC(), TraceID: r.TraceID,
			Count: r.Count, Skipped: r.Skipped, Mean: r.Mean,
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// MonitorBreakdown totals one monitor's span scores by span label and evaluator.
func (s *Store) MonitorBreakdown(ctx context.Context, sc store.Scope, q store.MonitorScoreQuery) ([]store.LabelSummary, error) {
	if err := q.Check(sc); err != nil {
		return nil, err
	}
	out := []store.LabelSummary{}
	params := map[string]string{}
	where, empty := monitorFilter(sc, q, params)
	if empty {
		return out, nil
	}
	sql := "SELECT span_label, evaluator, " + groupTotals + " FROM " + scoresFinal + " WHERE " + where +
		" AND span_id != '' GROUP BY span_label, evaluator ORDER BY span_label, evaluator"
	err := s.readGroups(ctx, sql, params, func(r groupRow) {
		out = append(out, store.LabelSummary{Label: r.Label, Evaluator: r.Evaluator, Count: r.Count, Skipped: r.Skipped, Mean: r.Mean})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// scoreTTL is the score table's retention TTL for days, on the trace start as the span table's is on its spans'.
func scoreTTL(days int) string {
	return "toDateTime(trace_start) + toIntervalDay(" + strconv.Itoa(days) + ")"
}
