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
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// queueDB is a SQLite database with the module's tables, foreign keys on as amp has them.
func queueDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate&_time_format=sqlite"
	db, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	files, err := fs.Glob(migrations, "migrations/sqlite/*.sql")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, f := range files {
		sql, err := fs.ReadFile(migrations, f)
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(sql)).Error)
	}
	return db
}

// IDs as the core writes them.
const (
	orgA   = "0a000000-0000-4000-8000-000000000000"
	orgB   = "0b000000-0000-4000-8000-000000000000"
	orgC   = "0c000000-0000-4000-8000-000000000000"
	agent1 = "a1000000-0000-4000-8000-000000000000"
	agent2 = "a2000000-0000-4000-8000-000000000000"
	agent3 = "a3000000-0000-4000-8000-000000000000"
)

func agentDeletedEvent(org, data string) modkit.Event {
	return modkit.Event{ID: "e1", Type: modkit.EventAgentDeleted, OrgID: org, Data: json.RawMessage(data)}
}

func TestAgentDeletedQueuesOneDeletePerAgent(t *testing.T) {
	db := queueDB(t)
	d := deletes{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	ctx := context.Background()
	for range 2 {
		require.NoError(t, d.agentDeleted(ctx, agentDeletedEvent(orgA, `{"id":"`+agent1+`"}`)), "a redelivery")
	}
	// The same agent ID in another organization is another delete; the
	// event's organization wins over its data's.
	require.NoError(t, d.agentDeleted(ctx, agentDeletedEvent(orgB, `{"id":"`+agent1+`","orgId":"`+orgA+`"}`)))
	require.NoError(t, d.agentDeleted(ctx, agentDeletedEvent("", `{"id":"`+agent2+`","orgId":"`+orgC+`"}`)))
	// Events it can never act on are dropped, not retried: on PostgreSQL a
	// non-UUID ID would fail the insert on every redelivery.
	for _, e := range []modkit.Event{
		agentDeletedEvent(orgA, `{}`),
		agentDeletedEvent(orgA, `not json`),
		agentDeletedEvent("default", `{"id":"`+agent3+`"}`),
		agentDeletedEvent(orgA, `{"id":"agent-3"}`),
		agentDeletedEvent(orgA, `{"id":"`+strings.ReplaceAll(agent3, "-", "")+`"}`),
	} {
		require.NoError(t, d.agentDeleted(ctx, e), string(e.Data))
	}

	var rows []spanDelete
	require.NoError(t, db.Order("org_id, agent_id").Find(&rows).Error)
	var got []string
	for _, r := range rows {
		got = append(got, r.OrgID+"/"+r.AgentID)
		assert.Zero(t, r.Attempts)
		assert.Nil(t, r.ClaimedBy)
	}
	assert.Equal(t, []string{orgA + "/" + agent1, orgB + "/" + agent1, orgC + "/" + agent2}, got)
}

// call runs h as a caller with workload wl (none when wl is empty).
func call(h http.HandlerFunc, wl string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(b))
	if wl != "-" {
		r = r.WithContext(modkit.WithWorkload(r.Context(), modkit.Workload{Module: Name, Name: wl, Scopes: []string{obsproto.ScopeTracesDelete}}))
	}
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

func leased(t *testing.T, w *httptest.ResponseRecorder) []obsproto.DeleteTask {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp obsproto.LeaseResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp.Tasks
}

// TestLeaseAndDone: only observability-query leases; a lease holds a task
// until it runs out, after which the task is leased again with its attempt
// counted; done removes a task only under its current lease.
func TestLeaseAndDone(t *testing.T) {
	db := queueDB(t)
	d := deletes{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	ctx := context.Background()
	for _, agent := range []string{agent1, agent2, agent3} {
		require.NoError(t, d.agentDeleted(ctx, agentDeletedEvent(orgA, `{"id":"`+agent+`"}`)))
	}

	for name, wl := range map[string]string{"a token from IssueToken": "", "another workload": "other-workload", "no workload": "-"} {
		assert.Equal(t, http.StatusForbidden, call(d.lease, wl, obsproto.LeaseRequest{Max: 1}).Code, name)
		assert.Equal(t, http.StatusForbidden, call(d.done, wl, obsproto.DoneRequest{ID: "x", LeaseID: "y"}).Code, name)
	}
	assert.Equal(t, http.StatusBadRequest, call(d.lease, QueryWorkload, "max").Code)
	assert.Equal(t, http.StatusBadRequest, call(d.done, QueryWorkload, obsproto.DoneRequest{ID: "x"}).Code)
	assert.Equal(t, http.StatusBadRequest, call(d.done, QueryWorkload, obsproto.DoneRequest{ID: "x", LeaseID: "y"}).Code, "an id that is no UUID")

	first := leased(t, call(d.lease, QueryWorkload, obsproto.LeaseRequest{Max: 2}))
	require.Len(t, first, 2)
	for _, task := range first {
		assert.Equal(t, obsproto.DeleteKindAgent, task.Kind)
		assert.Equal(t, orgA, task.OrgID)
		assert.Equal(t, 1, task.Attempt)
		assert.NotEmpty(t, task.LeaseID)
		assert.WithinDuration(t, time.Now().Add(deleteLease), task.LeaseExpires, 5*time.Second)
	}
	rest := leased(t, call(d.lease, QueryWorkload, obsproto.LeaseRequest{Max: 100}))
	require.Len(t, rest, 1, "held tasks are not leased again; max is capped, not refused")
	assert.Empty(t, leased(t, call(d.lease, QueryWorkload, obsproto.LeaseRequest{Max: 0})))

	// The first lease runs out: its tasks are leased again, attempt 2.
	require.NoError(t, db.Table(spanDeletesTable).Where("claimed_by = ?", first[0].LeaseID).
		Update("claimed_until", time.Now().UTC().Add(-time.Second)).Error)
	again := leased(t, call(d.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
	require.Len(t, again, 2)
	assert.Equal(t, 2, again[0].Attempt)
	assert.NotEqual(t, first[0].LeaseID, again[0].LeaseID)

	stale := obsproto.DoneRequest{ID: first[0].ID, LeaseID: first[0].LeaseID}
	assert.Equal(t, http.StatusConflict, call(d.done, QueryWorkload, stale).Code, "done under a lease that was taken again")
	for _, task := range again {
		assert.Equal(t, http.StatusNoContent, call(d.done, QueryWorkload, obsproto.DoneRequest{ID: task.ID, LeaseID: task.LeaseID}).Code)
	}
	assert.Equal(t, http.StatusConflict, call(d.done, QueryWorkload, obsproto.DoneRequest{ID: again[0].ID, LeaseID: again[0].LeaseID}).Code, "done twice")
	var left int64
	require.NoError(t, db.Table(spanDeletesTable).Count(&left).Error)
	assert.Equal(t, int64(1), left, "only the task still leased is left")
}

// TestLeaseTakesTheLeastTriedFirst: a delete whose lease ran out goes behind
// the deletes not yet tried, so deletes that keep failing never hold back the
// rest of the queue.
func TestLeaseTakesTheLeastTriedFirst(t *testing.T) {
	db := queueDB(t)
	d := deletes{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	ctx := context.Background()
	for _, agent := range []string{agent1, agent2, agent3} {
		require.NoError(t, d.agentDeleted(ctx, agentDeletedEvent(orgA, `{"id":"`+agent+`"}`)))
	}
	seen := map[string]bool{}
	for range 3 {
		got := leased(t, call(d.lease, QueryWorkload, obsproto.LeaseRequest{Max: 1}))
		require.Len(t, got, 1)
		assert.Equal(t, 1, got[0].Attempt, "a delete not yet tried comes before one tried")
		seen[got[0].AgentID] = true
		// Its lease runs out without a done.
		require.NoError(t, db.Table(spanDeletesTable).Where("claimed_by = ?", got[0].LeaseID).
			Update("claimed_until", time.Now().UTC().Add(-time.Second)).Error)
	}
	assert.Len(t, seen, 3, "each delete is leased once before any is leased twice")
}

// TestAgentDeletedDeletesItsMonitors: a deleted agent's monitors go, with their runs; other agents' stay.
func TestAgentDeletedDeletesItsMonitors(t *testing.T) {
	w := newEvalWorld(t)
	var a, b MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &a))
	require.Equal(t, http.StatusCreated, w.call(t, orgB, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &b))
	run := addRun(t, w.db, orgA, a.ID, "success", dbx.Now(), nil)

	d := deletes{db: func() *gorm.DB { return w.db }, log: slog.New(slog.DiscardHandler)}
	data, err := json.Marshal(map[string]string{"id": agent1, "orgId": orgA})
	require.NoError(t, err)
	require.NoError(t, d.agentDeleted(context.Background(), modkit.Event{ID: "e1", Type: modkit.EventAgentDeleted, OrgID: orgA, Data: data}))

	var n int64
	require.NoError(t, w.db.Table(monitorsTable).Where("id = ?", a.ID).Count(&n).Error)
	assert.Zero(t, n)
	require.NoError(t, w.db.Table(monitorEvaluatorsTable).Where("monitor_id = ?", a.ID).Count(&n).Error)
	assert.Zero(t, n)
	require.NoError(t, w.db.Table(runsTable).Where("id = ?", run).Count(&n).Error)
	assert.Zero(t, n)
	require.NoError(t, w.db.Table(monitorsTable).Where("id = ?", b.ID).Count(&n).Error)
	assert.Equal(t, int64(1), n, "orgB's agent keeps its monitor")
	var queued []scoreDelete
	require.NoError(t, w.db.Find(&queued).Error)
	require.Len(t, queued, 1, "only orgA's deleted monitor's scores are queued")
	assert.Equal(t, a.ID, queued[0].MonitorID)
	assert.Equal(t, orgA, queued[0].OrgID)
	assert.WithinDuration(t, time.Now().Add(scoreDeleteDelay), queued[0].DueAt, 5*time.Second, "held back like a monitor delete's")
}

// TestMonitorDeleteQueuesItsScoreDelete: a monitor delete queues its score delete, leased once due and removed by done; other orgs' stay.
func TestMonitorDeleteQueuesItsScoreDelete(t *testing.T) {
	w := newEvalWorld(t)
	var a, b MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &a))
	require.Equal(t, http.StatusCreated, w.call(t, orgB, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &b))
	var agentID string
	require.NoError(t, w.db.Table(monitorsTable).Where("id = ?", a.ID).Pluck("agent_id", &agentID).Error)

	require.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, monitorURL("quality", ""), nil, nil))
	var rows []scoreDelete
	require.NoError(t, w.db.Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.Equal(t, orgA, rows[0].OrgID)
	assert.Equal(t, agentID, rows[0].AgentID)
	assert.Equal(t, a.ID, rows[0].MonitorID)
	assert.Zero(t, rows[0].Attempts)
	assert.WithinDuration(t, time.Now().Add(scoreDeleteDelay), rows[0].DueAt, 5*time.Second)
	assert.Greater(t, scoreDeleteDelay, runLease+time.Minute, "past the last run lease and a write in flight")

	d := deletes{db: func() *gorm.DB { return w.db }, log: slog.New(slog.DiscardHandler)}
	assert.Empty(t, leased(t, call(d.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10})), "a score delete is not leased before it is due")
	makeDue(t, w.db)
	tasks := leased(t, call(d.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
	require.Len(t, tasks, 1)
	assert.Equal(t, obsproto.DeleteTask{
		ID: rows[0].ID, Kind: obsproto.DeleteKindMonitor, OrgID: orgA, AgentID: agentID, MonitorID: a.ID,
		LeaseID: tasks[0].LeaseID, Attempt: 1, LeaseExpires: tasks[0].LeaseExpires,
	}, tasks[0])
	assert.Empty(t, leased(t, call(d.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10})), "a held score delete is not leased again")

	stale := obsproto.DoneRequest{ID: tasks[0].ID, LeaseID: "another-lease"}
	assert.Equal(t, http.StatusConflict, call(d.done, QueryWorkload, stale).Code)
	done := obsproto.DoneRequest{ID: tasks[0].ID, LeaseID: tasks[0].LeaseID}
	assert.Equal(t, http.StatusNoContent, call(d.done, QueryWorkload, done).Code)
	assert.Equal(t, http.StatusConflict, call(d.done, QueryWorkload, done).Code, "done twice")
	var n int64
	require.NoError(t, w.db.Table(scoreDeletesTable).Count(&n).Error)
	assert.Zero(t, n)
	require.NoError(t, w.db.Table(monitorsTable).Where("id = ?", b.ID).Count(&n).Error)
	assert.Equal(t, int64(1), n, "orgB keeps its monitor")
}

// makeDue makes every queued score delete due now.
func makeDue(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Table(scoreDeletesTable).Where("1 = 1").Update("due_at", time.Now().UTC().Add(-time.Second)).Error)
}

// TestLeaseFillsWithScoreDeletes: a lease takes span deletes first, then due score deletes, each under its own lease.
func TestLeaseFillsWithScoreDeletes(t *testing.T) {
	eachDB(t, leaseFillsWithScoreDeletes)
}

func leaseFillsWithScoreDeletes(t *testing.T, db *gorm.DB) {
	d := deletes{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	ctx := context.Background()
	for _, agent := range []string{agent1, agent2} {
		require.NoError(t, d.agentDeleted(ctx, agentDeletedEvent(orgA, `{"id":"`+agent+`"}`)))
	}
	monitors := []string{
		"d1000000-0000-4000-8000-000000000000", "d2000000-0000-4000-8000-000000000000", "d3000000-0000-4000-8000-000000000000",
	}
	for _, m := range monitors {
		require.NoError(t, queueScoreDelete(db, monitorRow{ID: m, OrgID: orgB, AgentID: agent3}))
	}
	require.NoError(t, queueScoreDelete(db, monitorRow{ID: monitors[0], OrgID: orgB, AgentID: agent3}), "a queued score delete is kept")
	makeDue(t, db)
	notDue := "d4000000-0000-4000-8000-000000000000"
	require.NoError(t, queueScoreDelete(db, monitorRow{ID: notDue, OrgID: orgB, AgentID: agent3}))

	first := leased(t, call(d.lease, QueryWorkload, obsproto.LeaseRequest{Max: 3}))
	require.Len(t, first, 3)
	for _, task := range first[:2] {
		assert.Equal(t, obsproto.DeleteKindAgent, task.Kind)
		assert.Empty(t, task.MonitorID)
	}
	assert.Equal(t, obsproto.DeleteKindMonitor, first[2].Kind)
	assert.Equal(t, orgB, first[2].OrgID)
	assert.Equal(t, agent3, first[2].AgentID)
	assert.NotEmpty(t, first[2].MonitorID)
	assert.NotEqual(t, first[0].LeaseID, first[2].LeaseID)

	rest := leased(t, call(d.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
	require.Len(t, rest, 2)
	got := []string{first[2].MonitorID, rest[0].MonitorID, rest[1].MonitorID}
	assert.ElementsMatch(t, monitors, got, "each monitor's score delete is leased once")
	for _, task := range append(first, rest...) {
		assert.Equal(t, http.StatusNoContent, call(d.done, QueryWorkload, obsproto.DoneRequest{ID: task.ID, LeaseID: task.LeaseID}).Code)
	}
	var n int64
	require.NoError(t, db.Table(spanDeletesTable).Count(&n).Error)
	assert.Zero(t, n)
	var left []string
	require.NoError(t, db.Table(scoreDeletesTable).Pluck("monitor_id", &left).Error)
	assert.Equal(t, []string{notDue}, left, "the score delete not yet due waits")
}
