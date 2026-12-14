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

package observability

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	runsTable      = "mod_observability_runs"
	runTotalsTable = "mod_observability_run_totals"
)

// A run's states: made and waiting, leased to observability-query, and how it ended.
const (
	runPending = "pending"
	runRunning = "running"
	runSuccess = "success"
	runFailed  = "failed"
)

// runRow is one run of a monitor over one window. evaluators is the monitor's evaluators when the run was made.
type runRow struct {
	ID           string             `gorm:"column:id;primaryKey"`
	OrgID        string             `gorm:"column:org_id"`
	MonitorID    string             `gorm:"column:monitor_id"`
	TraceStart   time.Time          `gorm:"column:trace_start"`
	TraceEnd     time.Time          `gorm:"column:trace_end"`
	Evaluators   []MonitorEvaluator `gorm:"column:evaluators;serializer:json"`
	State        string             `gorm:"column:state"`
	Attempts     int                `gorm:"column:attempts"`
	ClaimedBy    *string            `gorm:"column:claimed_by"`
	ClaimedUntil *time.Time         `gorm:"column:claimed_until"`
	StartedAt    *time.Time         `gorm:"column:started_at"`
	CompletedAt  *time.Time         `gorm:"column:completed_at"`
	Error        *string            `gorm:"column:error"`
	CreatedAt    time.Time          `gorm:"column:created_at"`
}

func (runRow) TableName() string { return runsTable }

// runTotalRow is a run's totals for one of its evaluators; mean_ppm is the mean score in millionths.
type runTotalRow struct {
	OrgID       string `gorm:"column:org_id"`
	RunID       string `gorm:"column:run_id;primaryKey"`
	DisplayName string `gorm:"column:display_name;primaryKey"`
	Identifier  string `gorm:"column:identifier"`
	Level       string `gorm:"column:level"`
	Total       int    `gorm:"column:total"`
	Skipped     int    `gorm:"column:skipped"`
	Failed      int    `gorm:"column:failed"`
	MeanPPM     *int   `gorm:"column:mean_ppm"`
}

func (runTotalRow) TableName() string { return runTotalsTable }

// RunResponse is a run in main's shape, with its totals for each evaluator.
type RunResponse struct {
	ID           string             `json:"id"`
	MonitorName  string             `json:"monitorName,omitempty"`
	Evaluators   []MonitorEvaluator `json:"evaluators"`
	TraceStart   time.Time          `json:"traceStart"`
	TraceEnd     time.Time          `json:"traceEnd"`
	StartedAt    *time.Time         `json:"startedAt,omitempty"`
	CompletedAt  *time.Time         `json:"completedAt,omitempty"`
	Status       string             `json:"status"`
	ErrorMessage *string            `json:"errorMessage,omitempty"`
	Scores       []ScoreSummary     `json:"scores,omitempty"`
}

// ScoreSummary is a run's totals for one evaluator, by the name it has in the monitor.
// aggregations always holds "mean": a number from 0 to 1, or null when nothing was scored.
type ScoreSummary struct {
	EvaluatorName string         `json:"evaluatorName"`
	Level         string         `json:"level"`
	Count         int            `json:"count"`
	SkippedCount  int            `json:"skippedCount"`
	FailedCount   int            `json:"failedCount"`
	Aggregations  map[string]any `json:"aggregations"`
}

// RunListResponse is a page of a monitor's runs, newest first, and whether an evaluation runner is connected to score them.
type RunListResponse struct {
	Runs  []RunResponse `json:"runs"`
	Total int           `json:"total"`
	// EvaluationRunner is RunnerConnected, RunnerUnreachable, RunnerNone or RunnerUnknown.
	EvaluationRunner string `json:"evaluationRunner"`
}

// response is the run's response, with totals when it has them.
func (row runRow) response(monitorName string, totals []runTotalRow) RunResponse {
	out := RunResponse{
		ID: row.ID, MonitorName: monitorName, Evaluators: nonNil(row.Evaluators), TraceStart: row.TraceStart,
		TraceEnd: row.TraceEnd, StartedAt: row.StartedAt, CompletedAt: row.CompletedAt, Status: row.State, ErrorMessage: row.Error,
	}
	for _, t := range totals {
		mean := any(nil)
		if t.MeanPPM != nil {
			mean = float64(*t.MeanPPM) / 1e6
		}
		out.Scores = append(out.Scores, ScoreSummary{
			EvaluatorName: t.DisplayName, Level: t.Level, Count: t.Total, SkippedCount: t.Skipped, FailedCount: t.Failed,
			Aggregations: map[string]any{"mean": mean},
		})
	}
	return out
}

// latestRuns is each monitor's newest run.
func latestRuns(db *gorm.DB, orgID string, monitorIDs []string) (map[string]runRow, error) {
	var rows []runRow
	err := db.Where("org_id = ? AND monitor_id IN ?", orgID, monitorIDs).
		Where("created_at = (SELECT MAX(r2.created_at) FROM " + runsTable + " r2 WHERE r2.monitor_id = " + runsTable + ".monitor_id)").
		Order("created_at, id").Find(&rows).Error
	out := map[string]runRow{}
	for _, row := range rows {
		out[row.MonitorID] = row
	}
	return out, err
}

// totalsOf is the totals of runs, by run.
func totalsOf(db *gorm.DB, orgID string, runIDs []string) (map[string][]runTotalRow, error) {
	out := map[string][]runTotalRow{}
	if len(runIDs) == 0 {
		return out, nil
	}
	var rows []runTotalRow
	if err := db.Where("org_id = ? AND run_id IN ?", orgID, runIDs).Order("run_id, display_name").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.RunID] = append(out[row.RunID], row)
	}
	return out, nil
}

// listRuns serves GET .../{monitorName}/runs?project=: the monitor's runs, newest first, with their totals.
func (e evaluation) listRuns(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := page(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "limit must be a positive number and offset zero or more")
		return
	}
	_, mon, ok := e.monitor(w, r)
	if !ok {
		return
	}
	db := e.db().WithContext(r.Context())
	q := db.Model(&runRow{}).Where("org_id = ? AND monitor_id = ?", mon.OrgID, mon.ID)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		e.fail(w, r, "listing runs", err)
		return
	}
	var rows []runRow
	if err := q.Order("created_at DESC, id").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		e.fail(w, r, "listing runs", err)
		return
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	totals, err := totalsOf(db, mon.OrgID, ids)
	if err != nil {
		e.fail(w, r, "listing runs", err)
		return
	}
	runner, err := runnerState(db, mon.OrgID, dbx.Now())
	if err != nil {
		e.fail(w, r, "listing runs", err)
		return
	}
	resp := RunListResponse{Runs: make([]RunResponse, 0, len(rows)), Total: int(total), EvaluationRunner: runner}
	for _, row := range rows {
		resp.Runs = append(resp.Runs, row.response(mon.Name, totals[row.ID]))
	}
	writeJSON(w, http.StatusOK, resp)
}

// getRun serves GET .../{monitorName}/runs/{runId}?project=: one run of the monitor, with its totals.
func (e evaluation) getRun(w http.ResponseWriter, r *http.Request) {
	_, mon, ok := e.monitor(w, r)
	if !ok {
		return
	}
	id := r.PathValue("runId")
	if !isUUID(id) {
		writeError(w, http.StatusNotFound, "run not found")
		return
	}
	db := e.db().WithContext(r.Context())
	var row runRow
	err := db.Where("org_id = ? AND monitor_id = ? AND id = ?", mon.OrgID, mon.ID, id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeError(w, http.StatusNotFound, "run not found")
		return
	}
	if err != nil {
		e.fail(w, r, "reading the run", err)
		return
	}
	totals, err := totalsOf(db, mon.OrgID, []string{row.ID})
	if err != nil {
		e.fail(w, r, "reading the run", err)
		return
	}
	writeJSON(w, http.StatusOK, row.response(mon.Name, totals[row.ID]))
}

// Why a rerun is refused.
var (
	errRunNotFound    = errors.New("run not found")
	errTooManyWaiting = errors.New("too many runs waiting")
)

// addPendingRun adds run as pending, unless its monitor already has maxWaitingRuns runs waiting.
// The caller has locked the monitor's row, so no other run is added between the count and the insert.
func addPendingRun(tx *gorm.DB, run runRow) error {
	var waiting int64
	if err := tx.Model(&runRow{}).Where("org_id = ? AND monitor_id = ? AND state = ?", run.OrgID, run.MonitorID, runPending).
		Count(&waiting).Error; err != nil {
		return err
	}
	if waiting >= maxWaitingRuns {
		return errTooManyWaiting
	}
	run.State = runPending
	return tx.Create(&run).Error
}

// rerunRun serves POST .../{monitorName}/runs/{runId}/rerun?project=: a new pending run over the same
// window with the same evaluators, as main does; 409 while the monitor has maxWaitingRuns runs waiting.
func (e evaluation) rerunRun(w http.ResponseWriter, r *http.Request) {
	t, mon, ok := e.monitor(w, r)
	if !ok {
		return
	}
	id := r.PathValue("runId")
	if !isUUID(id) {
		writeError(w, http.StatusNotFound, "run not found")
		return
	}
	var run runRow
	err := e.db().WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		// Locked for addPendingRun.
		if err := dbx.LockRow(tx, monitorsTable, "updated_at", "org_id = ? AND id = ?", mon.OrgID, mon.ID); err != nil {
			return err
		}
		var orig runRow
		err := tx.Where("org_id = ? AND monitor_id = ? AND id = ?", mon.OrgID, mon.ID, id).Take(&orig).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errRunNotFound
		}
		if err != nil {
			return err
		}
		run = runRow{
			ID: uuid.NewString(), OrgID: mon.OrgID, MonitorID: mon.ID, TraceStart: orig.TraceStart, TraceEnd: orig.TraceEnd,
			Evaluators: nonNil(orig.Evaluators), State: runPending, CreatedAt: dbx.Now(),
		}
		return addPendingRun(tx, run)
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, "monitor not found")
	case errors.Is(err, errRunNotFound):
		writeError(w, http.StatusNotFound, "run not found")
	case errors.Is(err, errTooManyWaiting):
		writeError(w, http.StatusConflict, fmt.Sprintf("the monitor already has %d runs waiting; rerun once one has started", maxWaitingRuns))
	case err != nil:
		e.fail(w, r, "rerunning the run", err)
	default:
		auditMonitor(r, t, mon, nil)
		modkit.AuditDetail(r.Context(), "runId", run.ID)
		modkit.AuditDetail(r.Context(), "rerunOf", id)
		writeJSON(w, http.StatusCreated, run.response(mon.Name, nil))
	}
}
