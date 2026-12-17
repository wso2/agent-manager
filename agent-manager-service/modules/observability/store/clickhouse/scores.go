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
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// ScoresTable is the score table, beside the span table.
const ScoresTable = "amp_scores"

// scoresFinal reads the score table with replaced rows merged away; every score read uses it.
const scoresFinal = ScoresTable + " FINAL"

var _ store.ScoreStore = (*Store)(nil)

// The time formats the score table's columns are written in.
const (
	nanoFormat  = "2006-01-02 15:04:05.000000000"
	microFormat = "2006-01-02 15:04:05.000000"
)

// scoreRecord is a score as WriteScores inserts it.
type scoreRecord struct {
	OrgID        string   `json:"org_id"`
	ProjectID    string   `json:"project_id"`
	AgentID      string   `json:"agent_id"`
	MonitorID    string   `json:"monitor_id"`
	RunID        string   `json:"run_id"`
	RunCreatedAt string   `json:"run_created_at"`
	Evaluator    string   `json:"evaluator"`
	Level        string   `json:"level"`
	TraceID      string   `json:"trace_id"`
	SpanID       string   `json:"span_id"`
	Score        *float64 `json:"score"`
	Explanation  string   `json:"explanation"`
	SkipReason   string   `json:"skip_reason"`
	SpanLabel    string   `json:"span_label"`
	TraceStart   string   `json:"trace_start"`
	ScoredAt     string   `json:"scored_at"`
}

const scoreInsert = "INSERT INTO " + ScoresTable + ` (org_id, project_id, agent_id, monitor_id, run_id, run_created_at, evaluator,
  level, trace_id, span_id, score, explanation, skip_reason, span_label, trace_start, scored_at) FORMAT JSONEachRow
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
			MonitorID: x.MonitorID, RunID: x.RunID, RunCreatedAt: x.RunCreatedAt.UTC().Format(microFormat),
			Evaluator: x.Evaluator, Level: x.Level, TraceID: x.TraceID, SpanID: x.SpanID, Score: x.Value,
			Explanation: x.Explanation, SkipReason: x.SkipReason, SpanLabel: x.SpanLabel,
			TraceStart: x.TraceStart.UTC().Format(nanoFormat), ScoredAt: x.ScoredAt.UTC().Format(microFormat),
		})
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return withoutRows(s.c.exec(ctx, b.String(), nil))
}

// errorName is the name ClickHouse gives an error, such as ACCESS_DENIED.
var errorName = regexp.MustCompile(`\(([A-Z][A-Z0-9_]+)\)`)

// withoutRows is an insert's error with its error name only, as ClickHouse may quote the rows it refused.
func withoutRows(err error) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	name := "unnamed"
	if m := errorName.FindAllStringSubmatch(e.Message, -1); len(m) > 0 {
		name = m[len(m)-1][1]
	}
	return &Error{Status: e.Status, Message: "the score insert was refused (" + name + ")"}
}

// scoreColumns are a score's columns as scoreRow reads them.
const scoreColumns = `monitor_id, run_id, toUnixTimestamp64Micro(run_created_at) AS run_us, evaluator, level, trace_id, span_id,
  score, explanation, skip_reason, span_label, toUnixTimestamp64Nano(trace_start) AS trace_start_ns,
  toUnixTimestamp64Micro(scored_at) AS scored_us`

// scoreRow is one score as scoreColumns select it.
type scoreRow struct {
	MonitorID    string   `json:"monitor_id"`
	RunID        string   `json:"run_id"`
	RunUs        int64    `json:"run_us"`
	Evaluator    string   `json:"evaluator"`
	Level        string   `json:"level"`
	TraceID      string   `json:"trace_id"`
	SpanID       string   `json:"span_id"`
	Score        *float64 `json:"score"`
	Explanation  string   `json:"explanation"`
	SkipReason   string   `json:"skip_reason"`
	SpanLabel    string   `json:"span_label"`
	TraceStartNs int64    `json:"trace_start_ns"`
	ScoredUs     int64    `json:"scored_us"`
}

// readScores runs sql and appends each score it selects to out.
func (s *Store) readScores(ctx context.Context, sql string, params map[string]string, out *[]store.Score) error {
	return s.c.query(ctx, sql, params, func(line []byte) error {
		var r scoreRow
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		*out = append(*out, store.Score{
			MonitorID: r.MonitorID, RunID: r.RunID, RunCreatedAt: time.UnixMicro(r.RunUs).UTC(),
			Evaluator: r.Evaluator, Level: r.Level, TraceID: r.TraceID, SpanID: r.SpanID, Value: r.Score,
			Explanation: r.Explanation, SkipReason: r.SkipReason, SpanLabel: r.SpanLabel,
			TraceStart: time.Unix(0, r.TraceStartNs).UTC(), ScoredAt: time.UnixMicro(r.ScoredUs).UTC(),
		})
		return nil
	})
}

// scoreScope is the WHERE clause for the Scope's scores of monitorIDs, of traces that started from from to to; empty
// reports that no score can match.
func scoreScope(sc store.Scope, monitorIDs []string, from, to time.Time, params map[string]string) (where string, empty bool) {
	window, empty := timeFilter("trace_start", from, to, "from", "to", params)
	if empty || len(monitorIDs) == 0 {
		return "", true
	}
	params["monitors"] = arrayParam(monitorIDs)
	return scopeFilter(sc, params) + " AND monitor_id IN {monitors:Array(String)}" + window, false
}

// TraceScores are the Scope's scores of monitorIDs for traceIDs that started from from to to.
func (s *Store) TraceScores(ctx context.Context, sc store.Scope, monitorIDs, traceIDs []string, from, to time.Time) ([]store.Score, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	out := []store.Score{}
	params := map[string]string{"traces": arrayParam(traceIDs)}
	where, empty := scoreScope(sc, monitorIDs, from, to, params)
	if empty || len(traceIDs) == 0 {
		return out, nil
	}
	sql := "SELECT " + scoreColumns + " FROM " + scoresFinal + " WHERE " + where + " AND trace_id IN {traces:Array(String)}" +
		" ORDER BY trace_id, monitor_id, evaluator, span_id"
	if err := s.readScores(ctx, sql, params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// groupTotals count a group's scores and those with no value, and add up the values.
const groupTotals = "count() AS n, countIf(score IS NULL) AS skipped, sum(ifNull(score, 0)) AS total"

// groupRow is the totals of one group of scores.
type groupRow struct {
	TraceID   string  `json:"trace_id"`
	MonitorID string  `json:"monitor_id"`
	Evaluator string  `json:"evaluator"`
	Level     string  `json:"level"`
	AtNs      int64   `json:"at_ns"`
	Count     int     `json:"n"`
	Skipped   int     `json:"skipped"`
	Total     float64 `json:"total"`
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

// TraceTotals are each monitor's evaluator's totals over each of traceIDs and its spans.
func (s *Store) TraceTotals(ctx context.Context, sc store.Scope, monitorIDs, traceIDs []string, from, to time.Time) ([]store.ScoreTotal, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	out := []store.ScoreTotal{}
	params := map[string]string{"traces": arrayParam(traceIDs)}
	where, empty := scoreScope(sc, monitorIDs, from, to, params)
	if empty || len(traceIDs) == 0 {
		return out, nil
	}
	sql := "SELECT trace_id, monitor_id, evaluator, level, " + groupTotals + " FROM " + scoresFinal +
		" WHERE " + where + " AND trace_id IN {traces:Array(String)}" +
		" GROUP BY trace_id, monitor_id, evaluator, level ORDER BY trace_id, monitor_id, evaluator"
	err := s.readGroups(ctx, sql, params, func(r groupRow) {
		out = append(out, store.ScoreTotal{
			TraceID: r.TraceID, MonitorID: r.MonitorID, Evaluator: r.Evaluator, Level: r.Level, Count: r.Count, Skipped: r.Skipped, Sum: r.Total,
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RunScores are up to limit of the run's scores in the Scope after after, the rows no later run replaced.
func (s *Store) RunScores(ctx context.Context, sc store.Scope, monitorID, runID string, after *store.ScorePosition, limit int) ([]store.Score, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	out := []store.Score{}
	params := map[string]string{"run": strParam(runID)}
	where, _ := scoreScope(sc, []string{monitorID}, time.Time{}, time.Time{}, params)
	where += " AND run_id = {run:String}"
	if after != nil {
		params["after_e"], params["after_t"], params["after_s"] = strParam(after.Evaluator), strParam(after.TraceID), strParam(after.SpanID)
		where += " AND (evaluator, trace_id, span_id) > ({after_e:String}, {after_t:String}, {after_s:String})"
	}
	sql := "SELECT " + scoreColumns + " FROM " + scoresFinal + " WHERE " + where +
		" ORDER BY evaluator, trace_id, span_id" + limitClause(limit, params)
	if err := s.readScores(ctx, sql, params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ScorePoints are a monitor's chart points by evaluator: each trace's scores, or each minute's traces', oldest first.
func (s *Store) ScorePoints(ctx context.Context, sc store.Scope, q store.PointQuery) ([]store.ScorePoint, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	out := []store.ScorePoint{}
	params := map[string]string{}
	where, empty := scoreScope(sc, []string{q.MonitorID}, q.From, q.To, params)
	if empty {
		return out, nil
	}
	if len(q.Evaluators) > 0 {
		params["evaluators"] = arrayParam(q.Evaluators)
		where += " AND evaluator IN {evaluators:Array(String)}"
	}
	if q.Level != "" {
		params["level"] = strParam(q.Level)
		where += " AND level = {level:String}"
	}
	// A trace's rows may hold starts runs saw a little apart: its point is at the earliest.
	perTrace := "SELECT evaluator, trace_id, min(trace_start) AS start, count() AS trace_n, countIf(score IS NULL) AS trace_skipped," +
		" sum(ifNull(score, 0)) AS trace_total FROM " + scoresFinal + " WHERE " + where + " GROUP BY evaluator, trace_id"
	sql := "SELECT evaluator, trace_id, toUnixTimestamp64Nano(start) AS at_ns, trace_n AS n, trace_skipped AS skipped," +
		" trace_total AS total FROM (" + perTrace + ") ORDER BY start, trace_id, evaluator"
	if q.ByMinute {
		sql = "SELECT evaluator, toInt64(toUnixTimestamp(toStartOfMinute(start))) * 1000000000 AS at_ns," +
			" sum(trace_n) AS n, sum(trace_skipped) AS skipped, sum(trace_total) AS total FROM (" + perTrace + ")" +
			" GROUP BY evaluator, at_ns ORDER BY at_ns, evaluator"
	}
	err := s.readGroups(ctx, sql+limitClause(q.Limit, params), params, func(r groupRow) {
		out = append(out, store.ScorePoint{
			Evaluator: r.Evaluator, TraceID: r.TraceID, At: time.Unix(0, r.AtNs).UTC(), Count: r.Count, Skipped: r.Skipped, Sum: r.Total,
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteAgentScores deletes an agent's scores in an organization; deleting what is gone succeeds, so a retry is safe.
func (s *Store) DeleteAgentScores(ctx context.Context, orgID, agentID string) error {
	if strings.TrimSpace(orgID) == "" {
		return store.ErrMissingOrg
	}
	if strings.TrimSpace(agentID) == "" {
		return ErrMissingAgent
	}
	return s.c.exec(ctx, "DELETE FROM "+ScoresTable+" WHERE org_id = {org:String} AND agent_id = {agent:String}",
		map[string]string{"org": strParam(orgID), "agent": strParam(agentID)})
}

// scoreFilter narrows a trace list to the traces with a score f keeps: the newest of its key, not skipped, of a
// monitor in f's list and of a trace that started from from to to. scope is the list's scope over the score table's
// columns of the same names; params gets the values.
func scoreFilter(f *store.ScoreFilter, scope string, from, to time.Time, params map[string]string) string {
	if f == nil {
		return ""
	}
	params["score_monitors"] = arrayParam(f.Monitors)
	// The list's window is not empty, so neither is this one.
	window, _ := timeFilter("trace_start", from, to, "score_from", "score_to", params)
	where := scope + " AND monitor_id IN {score_monitors:Array(String)}" + window + " AND score IS NOT NULL"
	if f.Level == store.ScoreLevelSpan {
		where += " AND level != " + lit(store.LevelTrace)
	} else {
		where += " AND level = " + lit(store.LevelTrace)
	}
	if f.Evaluator != "" {
		params["score_evaluator"] = strParam(f.Evaluator)
		where += " AND evaluator = {score_evaluator:String}"
	}
	if f.Min != nil {
		params["min_score"] = strconv.FormatFloat(*f.Min, 'g', -1, 64)
		where += " AND score >= {min_score:Float64}"
	}
	if f.Max != nil {
		params["max_score"] = strconv.FormatFloat(*f.Max, 'g', -1, 64)
		where += " AND score <= {max_score:Float64}"
	}
	return " AND (project_id, agent_id, TraceId) IN (SELECT project_id, agent_id, trace_id FROM " + scoresFinal + " WHERE " + where + ")"
}
