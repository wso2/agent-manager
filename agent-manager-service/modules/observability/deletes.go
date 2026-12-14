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
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// The queues of deletes observability-query runs: agents' spans and scores, and monitors' scores.
const (
	spanDeletesTable  = "mod_observability_span_deletes"
	scoreDeletesTable = "mod_observability_score_deletes"
)

// deleteLease is how long a leased delete is the leaseholder's; after it,
// the delete can be leased again.
const deleteLease = 2 * time.Minute

// leaseOrder is the order deletes are leased and run in: least tried first,
// then oldest.
const leaseOrder = "attempts, created_at, id"

// scoreDeleteDelay holds a monitor's score delete until no run lease of it can be live: past runLease, a write in flight and clock drift.
const scoreDeleteDelay = 5 * time.Minute

// maxInternalBody caps a body on the module's internal routes.
const maxInternalBody = 4 << 10

// spanDelete is a queued delete of one agent's spans.
type spanDelete struct {
	ID           string     `gorm:"column:id;primaryKey"`
	OrgID        string     `gorm:"column:org_id"`
	AgentID      string     `gorm:"column:agent_id"`
	Attempts     int        `gorm:"column:attempts"`
	ClaimedBy    *string    `gorm:"column:claimed_by"`
	ClaimedUntil *time.Time `gorm:"column:claimed_until"`
	CreatedAt    time.Time  `gorm:"column:created_at"`
}

func (spanDelete) TableName() string { return spanDeletesTable }

// scoreDelete is a queued delete of one monitor's scores.
type scoreDelete struct {
	ID           string     `gorm:"column:id;primaryKey"`
	OrgID        string     `gorm:"column:org_id"`
	AgentID      string     `gorm:"column:agent_id"`
	MonitorID    string     `gorm:"column:monitor_id"`
	DueAt        time.Time  `gorm:"column:due_at"`
	Attempts     int        `gorm:"column:attempts"`
	ClaimedBy    *string    `gorm:"column:claimed_by"`
	ClaimedUntil *time.Time `gorm:"column:claimed_until"`
	CreatedAt    time.Time  `gorm:"column:created_at"`
}

func (scoreDelete) TableName() string { return scoreDeletesTable }

// queueScoreDelete queues in tx the delete of a deleted monitor's scores, due after scoreDeleteDelay; a queued one is kept.
func queueScoreDelete(tx *gorm.DB, m monitorRow) error {
	now := dbx.Now()
	_, err := dbx.InsertIfAbsent(tx, &scoreDelete{
		ID: uuid.NewString(), OrgID: m.OrgID, AgentID: m.AgentID, MonitorID: m.ID, DueAt: now.Add(scoreDeleteDelay), CreatedAt: now,
	})
	return err
}

// deletes queues agent and monitor deletes and leases them to observability-query; amp never calls the data plane.
type deletes struct {
	db  func() *gorm.DB
	log *slog.Logger
}

// agentDeleted deletes the agent's monitors and queues their score deletes and its span delete; a redelivery is harmless, a bad event is dropped.
func (d deletes) agentDeleted(ctx context.Context, e modkit.Event) error {
	var agent struct {
		ID    string `json:"id"`
		OrgID string `json:"orgId"`
	}
	if err := json.Unmarshal(e.Data, &agent); err != nil {
		d.log.Error("observability: unreadable agent.deleted event", "event", e.ID, "error", err)
		return nil
	}
	org := e.OrgID
	if org == "" {
		org = agent.OrgID
	}
	if !isUUID(org) || !isUUID(agent.ID) {
		d.log.Error("observability: agent.deleted event names no org or agent UUID", "event", e.ID)
		return nil
	}
	err := d.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var monitors []monitorRow
		if err := tx.Select("id, org_id, agent_id").Where("org_id = ? AND agent_id = ?", org, agent.ID).Find(&monitors).Error; err != nil {
			return err
		}
		for _, m := range monitors {
			if err := queueScoreDelete(tx, m); err != nil {
				return err
			}
		}
		return tx.Where("org_id = ? AND agent_id = ?", org, agent.ID).Delete(&monitorRow{}).Error
	})
	if err != nil {
		return err
	}
	_, err = dbx.InsertIfAbsent(d.db().WithContext(ctx), &spanDelete{
		ID: uuid.NewString(), OrgID: org, AgentID: agent.ID, CreatedAt: dbx.Now(),
	})
	return err
}

// isUUID reports whether s is a UUID in the 36-character form the core writes.
func isUUID(s string) bool { return len(s) == 36 && uuid.Validate(s) == nil }

// fromQueryService reports whether the caller is observability-query's
// heartbeat token. A token minted with IssueToken names no workload.
func fromQueryService(r *http.Request) bool {
	wl, ok := modkit.WorkloadFrom(r.Context())
	return ok && wl.Name == QueryWorkload
}

// lease serves POST /internal/deletes/lease: up to max free deletes, span deletes first, least tried then oldest first in each queue.
func (d deletes) lease(w http.ResponseWriter, r *http.Request) {
	if !fromQueryService(r) {
		writeError(w, http.StatusForbidden, "only observability-query leases deletes")
		return
	}
	var req obsproto.LeaseRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInternalBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a JSON body with max is required")
		return
	}
	limit := min(max(req.Max, 1), obsproto.MaxLease)
	ctx, now := r.Context(), dbx.Now()
	db := d.db().WithContext(ctx)
	resp := obsproto.LeaseResponse{Tasks: []obsproto.DeleteTask{}}
	var spans []spanDelete
	token, err := claimDeletes(ctx, db, spanDeletesTable, now, func(q *gorm.DB) *gorm.DB { return q }, limit, &spans)
	if err != nil {
		d.fail(w, r, "leasing span deletes", err)
		return
	}
	for _, row := range spans {
		resp.Tasks = append(resp.Tasks, leasedTask(obsproto.DeleteTask{
			ID: row.ID, Kind: obsproto.DeleteKindAgent, OrgID: row.OrgID, AgentID: row.AgentID, LeaseID: token, Attempt: row.Attempts,
		}, row.ClaimedUntil))
	}
	if left := limit - len(resp.Tasks); left > 0 {
		var scores []scoreDelete
		due := func(q *gorm.DB) *gorm.DB { return q.Where("due_at <= ?", now) }
		token, err := claimDeletes(ctx, db, scoreDeletesTable, now, due, left, &scores)
		if err != nil {
			d.fail(w, r, "leasing score deletes", err)
			return
		}
		for _, row := range scores {
			resp.Tasks = append(resp.Tasks, leasedTask(obsproto.DeleteTask{
				ID: row.ID, Kind: obsproto.DeleteKindMonitor, OrgID: row.OrgID, AgentID: row.AgentID, MonitorID: row.MonitorID,
				LeaseID: token, Attempt: row.Attempts,
			}, row.ClaimedUntil))
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// claimDeletes leases up to limit of table's free deletes that due keeps, counts the attempt and reads them into rows.
func claimDeletes(ctx context.Context, db *gorm.DB, table string, now time.Time, due func(*gorm.DB) *gorm.DB, limit int, rows any) (string, error) {
	claimed, err := dbx.ClaimRows(ctx, db, dbx.Claim{
		Table: table, Key: []string{"id"}, Limit: limit, Now: now, Lease: deleteLease,
		Due: func(q *gorm.DB) *gorm.DB { return due(q).Order(leaseOrder) },
	})
	if err != nil || len(claimed.Keys) == 0 {
		return "", err
	}
	if err := db.Table(table).Where("claimed_by = ?", claimed.Token).
		UpdateColumn("attempts", gorm.Expr("attempts + 1")).Error; err != nil {
		return "", err
	}
	return claimed.Token, db.Where("claimed_by = ?", claimed.Token).Order(leaseOrder).Find(rows).Error
}

// leasedTask is task with the end of its lease.
func leasedTask(task obsproto.DeleteTask, until *time.Time) obsproto.DeleteTask {
	if until != nil {
		task.LeaseExpires = until.UTC()
	}
	return task
}

// done serves POST /internal/deletes/done: it removes the delete the caller's lease still holds, else answers 409.
func (d deletes) done(w http.ResponseWriter, r *http.Request) {
	if !fromQueryService(r) {
		writeError(w, http.StatusForbidden, "only observability-query completes deletes")
		return
	}
	var req obsproto.DoneRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInternalBody)).Decode(&req); err != nil || !isUUID(req.ID) || req.LeaseID == "" {
		writeError(w, http.StatusBadRequest, "a JSON body with a delete's id and its leaseId is required")
		return
	}
	ctx := r.Context()
	var msg string
	var attrs []any
	err := d.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		span, err := finishDelete[spanDelete](tx, req)
		if err == nil {
			msg, attrs = "observability: a deleted agent's spans and scores were deleted", []any{"org", span.OrgID, "agent", span.AgentID}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		score, err := finishDelete[scoreDelete](tx, req)
		if err == nil {
			msg, attrs = "observability: a deleted monitor's scores were deleted", []any{"org", score.OrgID, "agent", score.AgentID, "monitor", score.MonitorID}
		}
		return err
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeError(w, http.StatusConflict, "the delete is not held under that lease")
	case err != nil:
		d.fail(w, r, "completing a delete", err)
	default:
		d.log.InfoContext(ctx, msg, attrs...)
		w.WriteHeader(http.StatusNoContent)
	}
}

// finishDelete removes and returns the delete req's lease holds; gorm.ErrRecordNotFound if none.
func finishDelete[T spanDelete | scoreDelete](tx *gorm.DB, req obsproto.DoneRequest) (*T, error) {
	var row T
	if err := tx.Where("id = ? AND claimed_by = ?", req.ID, req.LeaseID).Take(&row).Error; err != nil {
		return nil, err
	}
	res := tx.Where("id = ? AND claimed_by = ?", req.ID, req.LeaseID).Delete(new(T))
	if res.Error == nil && res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &row, res.Error
}

// fail answers a database failure with 500, logging what failed.
func (d deletes) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	d.log.ErrorContext(r.Context(), "observability: "+what+" failed", "error", err)
	writeError(w, http.StatusInternalServerError, what+" failed")
}
