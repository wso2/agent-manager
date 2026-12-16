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
	"io/fs"
	"log/slog"
	"net/http"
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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// queueDB is a SQLite database with the module's tables, foreign keys on as amp has them.
func queueDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate&_time_format=sqlite"
	db, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	migrate(t, db)
	return db
}

// migrate runs the module's SQLite migrations on db.
func migrate(t *testing.T, db *gorm.DB) {
	t.Helper()
	files, err := fs.Glob(migrations, "migrations/sqlite/*.sql")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, f := range files {
		sql, err := fs.ReadFile(migrations, f)
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(sql)).Error)
	}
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

// TestAgentDeletedQueuesOneMessagePerAgent: each deleted agent is one agent.deleted message for its plane, however often the event comes.
func TestAgentDeletedQueuesOneMessagePerAgent(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	h := startHub(t, db, core, nil)
	d := deletes{db: func() *gorm.DB { return db }, copy: settingsCopy{db: func() *gorm.DB { return db }, hub: h.hub}, log: h.log}
	ctx := context.Background()
	for range 2 {
		require.NoError(t, d.agentDeleted(ctx, agentDeletedEvent(orgA, `{"id":"`+agent1+`"}`)), "a redelivery")
	}
	// The same agent ID in another organization is another message; the event's organization wins over its data's.
	require.NoError(t, d.agentDeleted(ctx, agentDeletedEvent(orgB, `{"id":"`+agent1+`","orgId":"`+orgA+`"}`)))
	require.NoError(t, d.agentDeleted(ctx, agentDeletedEvent("", `{"id":"`+agent2+`","orgId":"`+orgC+`"}`)))
	// Events it can never act on are dropped, not retried.
	for _, e := range []modkit.Event{
		agentDeletedEvent(orgA, `{}`),
		agentDeletedEvent(orgA, `not json`),
		agentDeletedEvent("default", `{"id":"`+agent3+`"}`),
		agentDeletedEvent(orgA, `{"id":"agent-3"}`),
		agentDeletedEvent(orgA, `{"id":"`+strings.ReplaceAll(agent3, "-", "")+`"}`),
	} {
		require.NoError(t, d.agentDeleted(ctx, e), string(e.Data))
	}

	var rows []planeMessage
	require.NoError(t, db.Order("seq").Find(&rows).Error)
	var got []obsproto.AgentDeleted
	for _, r := range rows {
		assert.Equal(t, obsproto.SharedPlane, r.PlaneID)
		assert.Equal(t, obsproto.KindAgentDeleted, r.Kind)
		assert.Nil(t, r.ExpiresAt, "a delete waits for its plane however long it is away")
		assert.True(t, isUUID(r.ID))
		var body obsproto.AgentDeleted
		require.NoError(t, json.Unmarshal([]byte(r.Body), &body))
		got = append(got, body)
	}
	assert.Equal(t, []obsproto.AgentDeleted{{OrgID: orgA, AgentID: agent1}, {OrgID: orgB, AgentID: agent1}, {OrgID: orgC, AgentID: agent2}}, got)

	// The plane connects after the agents were deleted and is told of each, in order.
	p := h.connect(t, core.newCredential(QueryWorkload, ""), "q-0", true)
	p.fullCopy()
	for _, r := range rows {
		msg := p.next()
		assert.Equal(t, r.ID, msg.ID)
		p.confirm(msg.ID)
	}
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 0 }, 5*time.Second, 10*time.Millisecond)
}

// hookCapture records the delete hooks the module registers.
type hookCapture struct {
	modkit.Hooks
	hooks map[string]modkit.HookFunc
}

func (c hookCapture) OnDelete(resource string, phase modkit.Phase, h modkit.HookFunc) {
	c.hooks[resource+"/"+string(phase)] = h
}

// TestAgentDeleteHookDeletesItsMonitors: the agent's Finalize hook deletes its monitors, with their evaluators; other agents' stay.
func TestAgentDeleteHookDeletesItsMonitors(t *testing.T) {
	w := newEvalWorld(t)
	var b MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), nil))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("speed", eval("latency_performance", "Latency", nil)), nil))
	require.Equal(t, http.StatusCreated, w.call(t, orgB, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &b))

	c := hookCapture{hooks: map[string]modkit.HookFunc{}}
	module{}.DeleteHooks(c)
	require.Len(t, c.hooks, 1)
	hook := c.hooks[modkit.ResourceAgent+"/"+string(modkit.Finalize)]
	require.NotNil(t, hook, "a Finalize hook on agents")
	require.NoError(t, w.db.Transaction(func(tx *gorm.DB) error {
		return hook(context.Background(), modkit.HookRequest{Resource: modkit.ResourceAgent, Action: modkit.ActionDelete, OrgID: orgA, ID: agent1, Tx: tx})
	}))

	var n int64
	require.NoError(t, w.db.Table(monitorsTable).Where("org_id = ?", orgA).Count(&n).Error)
	assert.Zero(t, n, "both of the agent's monitors are gone")
	require.NoError(t, w.db.Table(monitorEvaluatorsTable).Where("org_id = ?", orgA).Count(&n).Error)
	assert.Zero(t, n)
	require.NoError(t, w.db.Table(monitorsTable).Where("id = ?", b.ID).Count(&n).Error)
	assert.Equal(t, int64(1), n, "orgB's agent keeps its monitor")
	require.NoError(t, w.db.Table(monitorEvaluatorsTable).Where("monitor_id = ?", b.ID).Count(&n).Error)
	assert.Equal(t, int64(1), n)
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, admin, http.MethodGet, monitorURL("quality", ""), nil, nil))
}

// TestAgentDeletedDeletesMonitorsTheHookLeft: agent.deleted deletes the monitors a failed delete hook left, tells the plane of each, and of the agent once.
func TestAgentDeletedDeletesMonitorsTheHookLeft(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), nil))
	require.Equal(t, http.StatusCreated, w.call(t, orgB, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), nil))

	d := deletes{db: w.rt.DB, copy: w.copy, log: slog.New(slog.DiscardHandler)}
	for range 2 {
		require.NoError(t, d.agentDeleted(context.Background(), agentDeletedEvent(orgA, `{"id":"`+agent1+`"}`)), "a redelivery")
	}
	count := func(table, org string) int64 {
		var n int64
		require.NoError(t, w.db.Table(table).Where("org_id = ?", org).Count(&n).Error)
		return n
	}
	assert.Zero(t, count(monitorsTable, orgA))
	assert.Zero(t, count(monitorEvaluatorsTable, orgA))
	assert.Equal(t, int64(1), count(monitorsTable, orgB), "orgB's agent keeps its monitor")
	var n int64
	require.NoError(t, w.db.Model(&planeMessage{}).Where("id = ?", agentDeletedID(orgA, agent1)).Count(&n).Error)
	assert.Equal(t, int64(1), n, "the plane is told of the deleted agent, once")
	// The two creates, then the deleted monitor's change before the agent's own message.
	var kinds []string
	require.NoError(t, w.db.Model(&planeMessage{}).Order("seq").Pluck("kind", &kinds).Error)
	changed := obsproto.KindSettingChanged
	assert.Equal(t, []string{changed, changed, changed, obsproto.KindAgentDeleted}, kinds)
}
