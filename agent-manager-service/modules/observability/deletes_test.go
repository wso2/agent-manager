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

// queueDB is a SQLite database with the module's tables.
func queueDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=busy_timeout(5000)&_txlock=immediate&_time_format=sqlite"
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
	d := deletes{hub: h.hub, log: h.log}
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
