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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// runRoutes serve a monitor's runs from the plane's own database, to the user tokens of its organization.
type runRoutes struct {
	db  *gorm.DB
	log *slog.Logger
}

// runRoute is a run route with the permission its token needs.
type runRoute struct {
	method, pattern string
	needs           permission
	handler         http.HandlerFunc
}

// readMonitors is the permission the run routes need.
var readMonitors = permission{obsproto.UserMonitorReadScope, "read monitors"}

// routes are the run routes, as the OpenAPI document describes them.
func (h runRoutes) routes() []runRoute {
	return []runRoute{
		{http.MethodGet, "/monitors/{monitorId}/runs", readMonitors, h.list},
		{http.MethodGet, "/monitors/{monitorId}/runs/{runId}", readMonitors, h.get},
	}
}

// RunResponse is a run, with its totals for each evaluator.
type RunResponse struct {
	ID           string                      `json:"id"`
	MonitorName  string                      `json:"monitorName,omitempty"`
	Evaluators   []obsproto.MonitorEvaluator `json:"evaluators"`
	TraceStart   time.Time                   `json:"traceStart"`
	TraceEnd     time.Time                   `json:"traceEnd"`
	StartedAt    *time.Time                  `json:"startedAt,omitempty"`
	CompletedAt  *time.Time                  `json:"completedAt,omitempty"`
	Status       string                      `json:"status"`
	ErrorMessage *string                     `json:"errorMessage,omitempty"`
	Scores       []ScoreSummary              `json:"scores,omitempty"`
}

// ScoreSummary is a run's totals for one evaluator, by the name it has in the monitor. aggregations always holds
// "mean": a number from 0 to 1, or null when nothing was scored.
type ScoreSummary struct {
	EvaluatorName string         `json:"evaluatorName"`
	Level         string         `json:"level"`
	Count         int            `json:"count"`
	SkippedCount  int            `json:"skippedCount"`
	FailedCount   int            `json:"failedCount"`
	Aggregations  map[string]any `json:"aggregations"`
}

// RunListResponse is a page of a monitor's runs, newest first.
type RunListResponse struct {
	Count      int           `json:"count"`
	List       []RunResponse `json:"list"`
	Pagination Pagination    `json:"pagination"`
}

// response is the run's response, with totals when it has them, each evaluator shown by its display name in labels.
func (row runRow) response(monitorName string, labels map[string]string, totals []runTotalRow) RunResponse {
	out := RunResponse{
		ID: row.ID, MonitorName: monitorName, Evaluators: row.Evaluators, TraceStart: row.TraceStart.UTC(), TraceEnd: row.TraceEnd.UTC(),
		StartedAt: row.StartedAt, CompletedAt: row.CompletedAt, Status: row.State, ErrorMessage: row.Error,
	}
	if out.Evaluators == nil {
		out.Evaluators = []obsproto.MonitorEvaluator{}
	}
	for _, t := range byEvaluator(totals) {
		mean := any(nil)
		if t.Mean != nil {
			mean = *t.Mean
		}
		out.Scores = append(out.Scores, ScoreSummary{
			EvaluatorName: labelOf(labels, t.Name), Level: t.Level, Count: t.Total, SkippedCount: t.Skipped, FailedCount: t.Failed,
			Aggregations: map[string]any{"mean": mean},
		})
	}
	return out
}

// mayReadTotals reports whether the request's token may read runs' totals: their means are scores.
func mayReadTotals(ctx context.Context) bool {
	g, _ := ctx.Value(grantKey{}).(tokenGrant)
	return g.has(readTraces.scope) && g.has(readScores.scope)
}

// totalsOf is the totals of an organization's runs, by run.
func totalsOf(db *gorm.DB, orgID string, runIDs []string) (map[string][]runTotalRow, error) {
	return runTotals(db.Where("org_id = ?", orgID), runIDs)
}

// runTotals is the totals of runs, by run.
func runTotals(db *gorm.DB, runIDs []string) (map[string][]runTotalRow, error) {
	out := map[string][]runTotalRow{}
	if len(runIDs) == 0 {
		return out, nil
	}
	var rows []runTotalRow
	if err := db.Where("run_id IN ?", runIDs).Order("run_id, name, span_label, hour").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.RunID] = append(out[row.RunID], row)
	}
	return out, nil
}

// monitor is the monitor the path names, in the token's organization and the project and agent the request names;
// false means it answered 404 or 500.
func (h runRoutes) monitor(w http.ResponseWriter, r *http.Request) (monitorCopy, bool) {
	mon, ok, err := monitorIn(r.Context(), h.db, scopeFrom(r.Context()), r.PathValue("monitorId"))
	if err != nil {
		h.fail(w, r, "reading the monitor", err)
		return monitorCopy{}, false
	}
	if !ok {
		writeError(w, http.StatusNotFound, "monitor not found")
	}
	return mon, ok
}

// page reads limit and offset: limit 20 unless given, at most 100.
func page(r *http.Request) (limit, offset int, ok bool) {
	limit, offset = 20, 0
	q := r.URL.Query()
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			return 0, 0, false
		}
		limit = min(n, 100)
	}
	if s := q.Get("offset"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return 0, 0, false
		}
		offset = n
	}
	return limit, offset, true
}

// list serves GET /monitors/{monitorId}/runs: the monitor's runs, newest first, with their totals.
func (h runRoutes) list(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := page(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "limit must be a positive number and offset zero or more")
		return
	}
	mon, ok := h.monitor(w, r)
	if !ok {
		return
	}
	db := h.db.WithContext(r.Context())
	q := db.Model(&runRow{}).Where("org_id = ? AND monitor_id = ?", mon.OrgID, mon.ID)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		h.fail(w, r, "listing runs", err)
		return
	}
	var rows []runRow
	if err := q.Order("created_at DESC, id").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		h.fail(w, r, "listing runs", err)
		return
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	totals := map[string][]runTotalRow{}
	if mayReadTotals(r.Context()) {
		var err error
		if totals, err = totalsOf(db, mon.OrgID, ids); err != nil {
			h.fail(w, r, "listing runs", err)
			return
		}
	}
	resp := RunListResponse{List: make([]RunResponse, 0, len(rows)), Pagination: Pagination{Limit: limit, Total: int(total)}}
	for _, row := range rows {
		resp.List = append(resp.List, row.response(mon.Name, mon.labels(), totals[row.ID]))
	}
	resp.Count = len(resp.List)
	writeJSON(w, http.StatusOK, resp)
}

// get serves GET /monitors/{monitorId}/runs/{runId}: one run of the monitor, with its totals.
func (h runRoutes) get(w http.ResponseWriter, r *http.Request) {
	mon, ok := h.monitor(w, r)
	if !ok {
		return
	}
	id := r.PathValue("runId")
	db := h.db.WithContext(r.Context())
	var rows []runRow
	if uuid.Validate(id) == nil {
		if err := db.Where("org_id = ? AND monitor_id = ? AND id = ?", mon.OrgID, mon.ID, id).Find(&rows).Error; err != nil {
			h.fail(w, r, "reading the run", err)
			return
		}
	}
	if len(rows) == 0 {
		writeError(w, http.StatusNotFound, "run not found")
		return
	}
	totals := map[string][]runTotalRow{}
	if mayReadTotals(r.Context()) {
		var err error
		if totals, err = totalsOf(db, mon.OrgID, []string{id}); err != nil {
			h.fail(w, r, "reading the run", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, rows[0].response(mon.Name, mon.labels(), totals[id]))
}

// Why a rerun is skipped.
var (
	errRunNotFound = errors.New("run not found")
	errWindowTaken = errors.New("a later run covers this run's window")
	errRerunMade   = errors.New("the rerun was made before")
)

// Reruns handles run.rerun: a new pending run over the named run's window with its evaluators. A message that names
// no run, a monitor or run the plane doesn't have, a monitor with maxWaitingRuns runs waiting, and a run that failed
// without starting once a later run over another window covers part of its window, since that time would count twice,
// are confirmed with a warning; a database error has the message tried again.
func Reruns(db *gorm.DB, log *slog.Logger) Handler {
	return func(ctx context.Context, msg obsproto.Message) error {
		var rr obsproto.RunRerun
		if err := json.Unmarshal(msg.Body, &rr); err != nil {
			log.WarnContext(ctx, "observability-controller: dropped an unreadable run.rerun message", "message", msg.ID, "error", err)
			return nil
		}
		if !isUUID(rr.OrgID) || !isUUID(rr.MonitorID) || !isUUID(rr.RunID) {
			log.WarnContext(ctx, "observability-controller: dropped a run.rerun message that names no organization, monitor and run", "message", msg.ID)
			return nil
		}
		// The message's ID is the new run's, so a message sent again after a restart makes no second run.
		id := msg.ID
		if !isUUID(id) {
			id = uuid.NewString()
		}
		var run runRow
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// Locked for addPendingRun.
			if err := lockMonitor(tx, rr.OrgID, rr.MonitorID); err != nil {
				return err
			}
			var made int64
			if err := tx.Model(&runRow{}).Where("id = ?", id).Count(&made).Error; err != nil {
				return err
			}
			if made > 0 {
				return errRerunMade
			}
			var orig runRow
			err := tx.Where("org_id = ? AND monitor_id = ? AND id = ?", rr.OrgID, rr.MonitorID, rr.RunID).Take(&orig).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errRunNotFound
			}
			if err != nil {
				return err
			}
			if orig.State == runFailed && orig.StartedAt == nil {
				var later int64
				err := tx.Model(&runRow{}).Where("org_id = ? AND monitor_id = ? AND created_at > ?", rr.OrgID, rr.MonitorID, orig.CreatedAt).
					Where("trace_start < ? AND trace_end > ?", orig.TraceEnd, orig.TraceStart).
					Where("NOT (trace_start = ? AND trace_end = ?)", orig.TraceStart, orig.TraceEnd).
					Where("NOT (state = ? AND started_at IS NULL)", runFailed).
					Count(&later).Error
				if err != nil {
					return err
				}
				if later > 0 {
					return errWindowTaken
				}
			}
			run = runRow{
				ID: id, OrgID: rr.OrgID, MonitorID: rr.MonitorID, TraceStart: orig.TraceStart, TraceEnd: orig.TraceEnd,
				Evaluators: orig.Evaluators, CreatedAt: dbx.Now(),
			}
			return addPendingRun(tx, run)
		})
		skipped := func(why string) error {
			log.WarnContext(ctx, "observability-controller: a rerun was skipped: "+why, "org", rr.OrgID, "monitor", rr.MonitorID, "run", rr.RunID)
			return nil
		}
		switch {
		case errors.Is(err, errRerunMade):
			log.InfoContext(ctx, "observability-controller: a run asked for again was made before", "org", rr.OrgID, "monitor", rr.MonitorID, "run", id)
			return nil
		case errors.Is(err, gorm.ErrRecordNotFound):
			return skipped("the plane has no such monitor")
		case errors.Is(err, errRunNotFound):
			return skipped("the monitor has no such run")
		case errors.Is(err, errTooManyWaiting):
			return skipped(fmt.Sprintf("the monitor already has %d runs waiting", maxWaitingRuns))
		case errors.Is(err, errWindowTaken):
			return skipped("the run never started and a later run covers its window, so its time would count twice")
		case err != nil:
			return fmt.Errorf("rerunning run %s of monitor %s: %w", rr.RunID, rr.MonitorID, err)
		}
		log.InfoContext(ctx, "observability-controller: a run was asked for again", "org", rr.OrgID, "monitor", rr.MonitorID, "run", run.ID, "rerunOf", rr.RunID)
		return nil
	}
}

// fail answers a failure the caller can't fix with 500, logging it.
func (h runRoutes) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	h.log.ErrorContext(r.Context(), "observability-controller: "+what+" failed", "error", err)
	writeError(w, http.StatusInternalServerError, what+" failed")
}
