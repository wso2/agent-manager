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

// spanDeletesTable queues the span deletes observability-query runs.
const spanDeletesTable = "mod_observability_span_deletes"

// deleteLease is how long a leased delete is the leaseholder's; after it,
// the delete can be leased again.
const deleteLease = 2 * time.Minute

// leaseOrder is the order deletes are leased and run in: least tried first,
// then oldest.
const leaseOrder = "attempts, created_at, id"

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

// deletes queues a deleted agent's span delete and leases it to
// observability-query, which deletes the spans and marks it done. amp never
// calls the data plane: the query service comes for the work.
type deletes struct {
	db  func() *gorm.DB
	log *slog.Logger
}

// agentDeleted handles agent.deleted by queuing the agent's span delete, and
// deleting any monitor the delete hook left. The core records the event in
// the delete's transaction and redelivers it until this succeeds; a
// redelivery keeps the queued row. The organization comes
// from the event, and from its data only when the event names none. An event
// this can never queue, unreadable or without UUIDs, is logged and dropped.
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
	db := d.db().WithContext(ctx)
	// Again here: the core goes on with the agent's delete when the delete hook fails.
	if err := deleteMonitorsOf(db, org, agent.ID); err != nil {
		return err
	}
	_, err := dbx.InsertIfAbsent(db, &spanDelete{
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

// lease serves POST /internal/deletes/lease: up to the asked number of
// queued deletes no live lease holds, each under a new lease. The least
// tried come first, then the oldest, so deletes that keep failing never hold
// back the rest of the queue.
func (d deletes) lease(w http.ResponseWriter, r *http.Request) {
	if !fromQueryService(r) {
		writeError(w, http.StatusForbidden, "only observability-query leases span deletes")
		return
	}
	var req obsproto.LeaseRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInternalBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a JSON body with max is required")
		return
	}
	limit := min(max(req.Max, 1), obsproto.MaxLease)
	ctx := r.Context()
	db := d.db().WithContext(ctx)
	claimed, err := dbx.ClaimRows(ctx, db, dbx.Claim{
		Table: spanDeletesTable, Key: []string{"id"}, Limit: limit, Now: dbx.Now(), Lease: deleteLease,
		Due: func(q *gorm.DB) *gorm.DB { return q.Order(leaseOrder) },
	})
	if err != nil {
		d.fail(w, r, "leasing span deletes", err)
		return
	}
	resp := obsproto.LeaseResponse{Tasks: []obsproto.DeleteTask{}}
	if len(claimed.Keys) > 0 {
		if err := db.Table(spanDeletesTable).Where("claimed_by = ?", claimed.Token).
			UpdateColumn("attempts", gorm.Expr("attempts + 1")).Error; err != nil {
			d.fail(w, r, "counting span delete attempts", err)
			return
		}
		var rows []spanDelete
		if err := db.Where("claimed_by = ?", claimed.Token).Order(leaseOrder).Find(&rows).Error; err != nil {
			d.fail(w, r, "reading leased span deletes", err)
			return
		}
		for _, row := range rows {
			task := obsproto.DeleteTask{ID: row.ID, OrgID: row.OrgID, AgentID: row.AgentID, LeaseID: claimed.Token, Attempt: row.Attempts}
			if row.ClaimedUntil != nil {
				task.LeaseExpires = row.ClaimedUntil.UTC()
			}
			resp.Tasks = append(resp.Tasks, task)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// done serves POST /internal/deletes/done: the delete is removed from the
// queue if the caller's lease still holds it; otherwise 409, and whoever
// holds it now repeats the delete.
func (d deletes) done(w http.ResponseWriter, r *http.Request) {
	if !fromQueryService(r) {
		writeError(w, http.StatusForbidden, "only observability-query completes span deletes")
		return
	}
	var req obsproto.DoneRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInternalBody)).Decode(&req); err != nil || !isUUID(req.ID) || req.LeaseID == "" {
		writeError(w, http.StatusBadRequest, "a JSON body with a span delete's id and its leaseId is required")
		return
	}
	ctx := r.Context()
	var row spanDelete
	err := d.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ? AND claimed_by = ?", req.ID, req.LeaseID).Take(&row).Error; err != nil {
			return err
		}
		res := tx.Where("id = ? AND claimed_by = ?", req.ID, req.LeaseID).Delete(&spanDelete{})
		if res.Error == nil && res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return res.Error
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeError(w, http.StatusConflict, "the span delete is not held under that lease")
	case err != nil:
		d.fail(w, r, "completing a span delete", err)
	default:
		d.log.InfoContext(ctx, "observability: a deleted agent's spans were deleted", "org", row.OrgID, "agent", row.AgentID)
		w.WriteHeader(http.StatusNoContent)
	}
}

// fail answers a database failure with 500, logging what failed.
func (d deletes) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	d.log.ErrorContext(r.Context(), "observability: "+what+" failed", "error", err)
	writeError(w, http.StatusInternalServerError, what+" failed")
}
