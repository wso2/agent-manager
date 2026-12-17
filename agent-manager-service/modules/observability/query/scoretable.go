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
	"maps"
	"math"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// scoresTable holds every score of a monitor run, one row per organization, monitor, evaluator, trace and scored span.
const scoresTable = "mod_observability_scores"

// Score levels: what one score is for.
const (
	levelTrace = "trace"
	levelAgent = "agent"
	levelLLM   = "llm"
)

// scoreInsertBatch is how many score rows one insert holds.
const scoreInsertBatch = 200

// scoreRow is one score: a monitor's evaluator's newest result for a trace, or for one span of it.
type scoreRow struct {
	OrgID     string `gorm:"column:org_id;primaryKey"`
	MonitorID string `gorm:"column:monitor_id;primaryKey"`
	// Evaluator is the evaluator's display name in the monitor.
	Evaluator string `gorm:"column:evaluator;primaryKey"`
	TraceID   string `gorm:"column:trace_id;primaryKey"`
	// SpanID is the scored span; empty for the trace's own score.
	SpanID    string `gorm:"column:span_id;primaryKey"`
	ProjectID string `gorm:"column:project_id"`
	AgentID   string `gorm:"column:agent_id"`
	RunID     string `gorm:"column:run_id"`
	// Level is levelTrace, levelAgent or levelLLM.
	Level string `gorm:"column:level"`
	// ScorePPM is the score in millionths; nil when the evaluator skipped or failed, and SkipReason says why.
	ScorePPM    *int   `gorm:"column:score_ppm"`
	Explanation string `gorm:"column:explanation"`
	SkipReason  string `gorm:"column:skip_reason"`
	// SpanLabel names a span score's agent or model.
	SpanLabel string `gorm:"column:span_label"`
	// TraceStart is when the trace started, and TraceMinute the same cut to the minute.
	TraceStart  time.Time `gorm:"column:trace_start"`
	TraceMinute time.Time `gorm:"column:trace_minute"`
	ScoredAt    time.Time `gorm:"column:scored_at"`
}

func (scoreRow) TableName() string { return scoresTable }

// value is the row's score from 0 to 1, or nil when it has none.
func (r scoreRow) value() *float64 {
	if r.ScorePPM == nil {
		return nil
	}
	v := float64(*r.ScorePPM) / 1e6
	return &v
}

// toPPM is a fraction from 0 to 1 in millionths.
func toPPM(v float64) int { return int(math.Round(v * 1e6)) }

// scoreTime is t as every row keeps it: UTC, to the microsecond, which both databases hold exactly.
func scoreTime(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// saveScores saves a batch's scores, each key once, in one transaction. A row replaces the stored one of its key only
// when it was scored later, so saving a batch again leaves the same rows. Every row of a trace keeps the earliest
// start any run saw for it, so the trace has one place in the score filter's order.
func saveScores(ctx context.Context, db *gorm.DB, rows []scoreRow) error {
	if len(rows) == 0 {
		return nil
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := oneStartPerTrace(tx, rows); err != nil {
			return err
		}
		stored, err := storedScoredAt(tx, rows)
		if err != nil {
			return err
		}
		var fresh []scoreRow
		for i := range rows {
			r := &rows[i]
			at, ok := stored[keyOf(*r)]
			if !ok {
				fresh = append(fresh, *r)
				continue
			}
			if !at.Before(r.ScoredAt) {
				continue
			}
			err := tx.Model(&scoreRow{}).
				Where("org_id = ? AND monitor_id = ? AND evaluator = ? AND trace_id = ? AND span_id = ? AND scored_at < ?",
					r.OrgID, r.MonitorID, r.Evaluator, r.TraceID, r.SpanID, r.ScoredAt).
				Select("project_id", "agent_id", "run_id", "level", "score_ppm", "explanation", "skip_reason", "span_label",
					"trace_start", "trace_minute", "scored_at").
				Updates(r).Error
			if err != nil {
				return err
			}
		}
		return tx.CreateInBatches(fresh, scoreInsertBatch).Error
	})
}

// scoreKey is a score row's key.
type scoreKey struct{ monitor, evaluator, trace, span string }

func keyOf(r scoreRow) scoreKey { return scoreKey{r.MonitorID, r.Evaluator, r.TraceID, r.SpanID} }

// storedScoredAt is when each stored row of rows' organization, monitors and traces was scored, by key.
func storedScoredAt(tx *gorm.DB, rows []scoreRow) (map[scoreKey]time.Time, error) {
	monitors, traces := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		monitors[r.MonitorID], traces[r.TraceID] = true, true
	}
	out := map[scoreKey]time.Time{}
	for _, chunk := range dbx.Chunks(slices.Collect(maps.Keys(traces))) {
		var stored []scoreRow
		if err := tx.Model(&scoreRow{}).Select("monitor_id", "evaluator", "trace_id", "span_id", "scored_at").
			Where("org_id = ? AND monitor_id IN ? AND trace_id IN ?", rows[0].OrgID, slices.Collect(maps.Keys(monitors)), chunk).
			Find(&stored).Error; err != nil {
			return nil, err
		}
		for _, r := range stored {
			out[keyOf(r)] = r.ScoredAt
		}
	}
	return out, nil
}

// oneStartPerTrace gives rows, and the stored rows of their traces, the earliest start either has for each trace.
func oneStartPerTrace(tx *gorm.DB, rows []scoreRow) error {
	starts := map[string]time.Time{}
	for _, r := range rows {
		r.TraceStart = scoreTime(r.TraceStart)
		if s, ok := starts[r.TraceID]; !ok || r.TraceStart.Before(s) {
			starts[r.TraceID] = r.TraceStart
		}
	}
	ids := make([]string, 0, len(starts))
	for id := range starts {
		ids = append(ids, id)
	}
	for _, chunk := range dbx.Chunks(ids) {
		var stored []struct {
			TraceID    string    `gorm:"column:trace_id"`
			TraceStart time.Time `gorm:"column:trace_start"`
		}
		if err := tx.Model(&scoreRow{}).Distinct("trace_id", "trace_start").
			Where("org_id = ? AND trace_id IN ?", rows[0].OrgID, chunk).Find(&stored).Error; err != nil {
			return err
		}
		for _, s := range stored {
			if s.TraceStart.Before(starts[s.TraceID]) {
				starts[s.TraceID] = s.TraceStart.UTC()
			}
		}
	}
	for id, start := range starts {
		res := tx.Model(&scoreRow{}).Where("org_id = ? AND trace_id = ? AND trace_start > ?", rows[0].OrgID, id, start).
			Updates(map[string]any{"trace_start": start, "trace_minute": start.Truncate(time.Minute)})
		if res.Error != nil {
			return res.Error
		}
	}
	for i := range rows {
		rows[i].TraceStart = starts[rows[i].TraceID]
		rows[i].TraceMinute = rows[i].TraceStart.Truncate(time.Minute)
		rows[i].ScoredAt = scoreTime(rows[i].ScoredAt)
	}
	return nil
}

// scopedScores narrows the score table to sc and the monitors that exist; false when no row can match.
func scopedScores(db *gorm.DB, sc store.Scope, monitorIDs []string) (*gorm.DB, bool) {
	if len(monitorIDs) == 0 || !isUUID(sc.OrgID) || !isUUID(sc.ProjectID) || !isUUID(sc.AgentID) {
		return nil, false
	}
	return db.Model(&scoreRow{}).Where("org_id = ? AND project_id = ? AND agent_id = ? AND monitor_id IN ?",
		sc.OrgID, sc.ProjectID, sc.AgentID, monitorIDs), true
}

// startsWithin narrows q to traces that started from from to to, both included; a zero bound is open.
func startsWithin(q *gorm.DB, from, to time.Time) *gorm.DB {
	if !from.IsZero() {
		q = q.Where("trace_start >= ?", scoreTime(from))
	}
	if !to.IsZero() {
		q = q.Where("trace_start <= ?", scoreTime(to))
	}
	return q
}

// traceScoreRows are the scores of traceIDs that started from from to to, by trace, monitor, evaluator and span.
func traceScoreRows(ctx context.Context, db *gorm.DB, sc store.Scope, monitorIDs, traceIDs []string, from, to time.Time) ([]scoreRow, error) {
	out := []scoreRow{}
	for _, chunk := range dbx.Chunks(traceIDs) {
		q, ok := scopedScores(db.WithContext(ctx), sc, monitorIDs)
		if !ok {
			return out, nil
		}
		var rows []scoreRow
		if err := startsWithin(q.Where("trace_id IN ?", chunk), from, to).
			Order("trace_id, monitor_id, evaluator, span_id").Find(&rows).Error; err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// traceTotal is one monitor's evaluator's scores of one trace and its spans, added up in the score table.
type traceTotal struct {
	TraceID   string `gorm:"column:trace_id"`
	MonitorID string `gorm:"column:monitor_id"`
	Evaluator string `gorm:"column:evaluator"`
	Level     string `gorm:"column:level"`
	Total     int64  `gorm:"column:total"`
	Skipped   int64  `gorm:"column:skipped"`
	SumPPM    int64  `gorm:"column:sum_ppm"`
}

// traceTotalRows are each monitor's evaluator's totals for traceIDs that started from from to to, by trace, monitor
// and evaluator.
func traceTotalRows(ctx context.Context, db *gorm.DB, sc store.Scope, monitorIDs, traceIDs []string, from, to time.Time) ([]traceTotal, error) {
	out := []traceTotal{}
	for _, chunk := range dbx.Chunks(traceIDs) {
		q, ok := scopedScores(db.WithContext(ctx), sc, monitorIDs)
		if !ok {
			return out, nil
		}
		var rows []traceTotal
		if err := startsWithin(q.Where("trace_id IN ?", chunk), from, to).
			Select("trace_id, monitor_id, evaluator, level, " + pointTotals).Group("trace_id, monitor_id, evaluator, level").
			Order("trace_id, monitor_id, evaluator").Scan(&rows).Error; err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// runScoreRows are up to limit of the run's scores after the cursor key, by evaluator, trace and span: the run's rows
// no later run replaced.
func runScoreRows(ctx context.Context, db *gorm.DB, sc store.Scope, monitorID, runID string, after *scoreCursorKey, limit int) ([]scoreRow, error) {
	q, ok := scopedScores(db.WithContext(ctx), sc, []string{monitorID})
	if !ok {
		return []scoreRow{}, nil
	}
	q = q.Where("run_id = ?", runID)
	if after != nil {
		q = dbx.After(q, []string{"evaluator", "trace_id", "span_id"}, []any{after.Evaluator, after.TraceID, after.SpanID})
	}
	rows := []scoreRow{}
	err := q.Order("evaluator, trace_id, span_id").Limit(limit).Find(&rows).Error
	return rows, err
}

// listPos is a trace's place in a score-filtered list: its start, then its ID.
type listPos struct {
	TraceStart time.Time `gorm:"column:trace_start"`
	TraceID    string    `gorm:"column:trace_id"`
}

// matchingTraces are up to limit traces after the place after (nil: from the first), in the list's order, that
// started from from to to and have a score f keeps.
func matchingTraces(ctx context.Context, db *gorm.DB, sc store.Scope, monitorIDs []string, f scoreFilter,
	from, to time.Time, order string, after *listPos, limit int,
) ([]listPos, error) {
	q, ok := scopedScores(db.WithContext(ctx), sc, monitorIDs)
	if !ok {
		return nil, nil
	}
	q = startsWithin(q.Where("score_ppm IS NOT NULL"), from, to)
	if f.level == scoreLevelSpan {
		q = q.Where("level <> ?", levelTrace)
	} else {
		q = q.Where("level = ?", levelTrace)
	}
	if f.evaluator != "" {
		q = q.Where("evaluator = ?", f.evaluator)
	}
	if f.min != nil {
		q = q.Where("score_ppm >= ?", toPPM(*f.min))
	}
	if f.max != nil {
		q = q.Where("score_ppm <= ?", toPPM(*f.max))
	}
	dir, cmp := "DESC", "<"
	if order == "asc" {
		dir, cmp = "ASC", ">"
	}
	if after != nil {
		start := scoreTime(after.TraceStart)
		q = q.Where("(trace_start "+cmp+" ? OR (trace_start = ? AND trace_id "+cmp+" ?))", start, start, after.TraceID)
	}
	var out []listPos
	err := q.Distinct("trace_start", "trace_id").Order("trace_start " + dir + ", trace_id " + dir).Limit(limit).Find(&out).Error
	return out, err
}

// pointRow is one point of a monitor's chart read from the score table: an evaluator's scores of one trace, or of
// the traces that started in one minute.
type pointRow struct {
	Evaluator string    `gorm:"column:evaluator"`
	TraceID   string    `gorm:"column:trace_id"`
	At        time.Time `gorm:"column:at"`
	Total     int64     `gorm:"column:total"`
	Skipped   int64     `gorm:"column:skipped"`
	SumPPM    int64     `gorm:"column:sum_ppm"`
}

// pointTotals are a chart point's counts: every score, those with no value, and the sum of the values in millionths.
const pointTotals = "COUNT(*) AS total, SUM(CASE WHEN score_ppm IS NULL THEN 1 ELSE 0 END) AS skipped, SUM(COALESCE(score_ppm, 0)) AS sum_ppm"

// monitorScores are the rows of q's monitor in sc whose traces started in q's window, kept by q's filters.
func monitorScores(ctx context.Context, db *gorm.DB, sc store.Scope, q monitorScoreQuery) (*gorm.DB, bool) {
	rows, ok := scopedScores(db.WithContext(ctx), sc, []string{q.mon.ID})
	if !ok {
		return nil, false
	}
	rows = startsWithin(rows, q.from, q.to)
	if len(q.evaluators) > 0 {
		rows = rows.Where("evaluator IN ?", q.evaluators)
	}
	if q.level != "" {
		rows = rows.Where("level = ?", q.level)
	}
	return rows, true
}

// tracePointRows are q's monitor's scores per evaluator and trace, oldest trace first; at most limit points.
func tracePointRows(ctx context.Context, db *gorm.DB, sc store.Scope, q monitorScoreQuery, limit int) ([]pointRow, error) {
	rows, ok := monitorScores(ctx, db, sc, q)
	if !ok {
		return nil, nil
	}
	var out []pointRow
	// Every row of a trace has the same start.
	err := rows.Select("evaluator, trace_id, trace_start AS at, " + pointTotals).
		Group("evaluator, trace_id, trace_start").Order("trace_start, trace_id, evaluator").Limit(limit).Scan(&out).Error
	return out, err
}

// minutePointRows are q's monitor's scores per evaluator and minute of trace starts; at most limit points.
func minutePointRows(ctx context.Context, db *gorm.DB, sc store.Scope, q monitorScoreQuery, limit int) ([]pointRow, error) {
	rows, ok := monitorScores(ctx, db, sc, q)
	if !ok {
		return nil, nil
	}
	var out []pointRow
	err := rows.Select("evaluator, trace_minute AS at, " + pointTotals).
		Group("trace_minute, evaluator").Order("trace_minute, evaluator").Limit(limit).Scan(&out).Error
	return out, err
}

// expireScores deletes the rows whose trace started before cutoff, and returns how many it deleted.
func expireScores(ctx context.Context, db *gorm.DB, cutoff time.Time) (int64, error) {
	res := db.WithContext(ctx).Where("trace_start < ?", scoreTime(cutoff)).Delete(&scoreRow{})
	return res.RowsAffected, res.Error
}

// deleteAgentScores deletes every row of the agent's traces; deleting them again deletes nothing.
func deleteAgentScores(ctx context.Context, db *gorm.DB, orgID, agentID string) error {
	if !isUUID(orgID) || !isUUID(agentID) {
		return nil
	}
	return db.WithContext(ctx).Where("org_id = ? AND agent_id = ?", orgID, agentID).Delete(&scoreRow{}).Error
}
