//go:build integration

// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package dbmigrations

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMigration063QueuesTheConnectionsOfScansInFlight(t *testing.T) {
	g := scratchDatabase(t)
	require.NoError(t, migrateTo(g, 62))

	a, b, c := uuid.NewString(), uuid.NewString(), uuid.NewString()
	lease := time.Now().UTC().Add(3 * time.Minute).Truncate(time.Microsecond)
	scan := func(status string, conns, results string, attempts int, claimedUntil *time.Time) uuid.UUID {
		t.Helper()
		// Each in an org of its own: an org has one queued or running scan.
		id := uuid.New()
		exec(t, g, `INSERT INTO shadow_scans (id, ou_id, status, connection_ids, results, attempts, claimed_until, started_at)
			VALUES (?, ?, ?, ?::jsonb, ?::jsonb, ?, ?, CASE WHEN ?::text = 'running' THEN NOW() END)`,
			id, "org-063-"+id.String(), status, conns, results, attempts, claimedUntil, status)
		return id
	}
	conns := `["` + a + `", "` + b + `", "` + c + `"]`
	queued := scan("queued", conns, `[]`, 0, nil)
	// a finished, b was running, c had not started.
	running := scan("running", conns, `[{"connectionId": "`+a+`", "outcome": "ok", "findingsCount": 2},
		{"connectionId": "`+b+`", "outcome": "running"}, {"connectionId": "`+c+`", "outcome": "queued"}]`, 2, &lease)
	// Every connection finished, but its worker stopped before recording it.
	unrecorded := scan("running", `["`+a+`"]`, `[{"connectionId": "`+a+`", "outcome": "ok", "findingsCount": 1}]`, 1, &lease)
	empty := scan("queued", `[]`, `[]`, 0, nil)
	finished := scan("succeeded", conns, `[]`, 1, nil)
	pending := scan("pending", `["`+a+`"]`, `[]`, 0, nil)

	require.NoError(t, migrateTo(g, 63))

	type task struct {
		ConnectionID string     `gorm:"column:connection_id"`
		Status       string     `gorm:"column:status"`
		Attempts     int        `gorm:"column:attempts"`
		Releases     int        `gorm:"column:releases"`
		ClaimedUntil *time.Time `gorm:"column:claimed_until"`
	}
	tasksOf := func(scanID uuid.UUID) map[string]task {
		t.Helper()
		var rows []task
		require.NoError(t, g.Raw(`SELECT connection_id, status, attempts, releases, claimed_until FROM shadow_scan_tasks WHERE scan_id = ?`,
			scanID).Scan(&rows).Error)
		out := map[string]task{}
		for _, r := range rows {
			out[r.ConnectionID] = r
		}
		return out
	}
	q := tasksOf(queued)
	require.Len(t, q, 3, "a queued scan's connections are queued")
	for _, id := range []string{a, b, c} {
		assert.Equal(t, task{ConnectionID: id, Status: "queued"}, q[id], "no attempts and no releases")
	}
	r := tasksOf(running)
	require.Len(t, r, 2, "a running scan's finished connection is not run again")
	for _, id := range []string{b, c} {
		assert.Equal(t, "running", r[id].Status, "taken over when the scan's lease runs out")
		assert.Equal(t, 2, r[id].Attempts, "the scan's attempts carry over")
		assert.Zero(t, r[id].Releases, "a migrated task has no releases")
		require.NotNil(t, r[id].ClaimedUntil)
		assert.True(t, r[id].ClaimedUntil.Equal(lease))
	}
	u := tasksOf(unrecorded)
	require.Len(t, u, 1, "a scan its worker did not record runs again")
	for _, tk := range u {
		assert.Zero(t, tk.Releases, "a migrated task has no releases")
	}
	var results string
	require.NoError(t, g.Raw(`SELECT results::text FROM shadow_scans WHERE id = ?`, unrecorded).Scan(&results).Error)
	assert.Equal(t, "[]", results)
	assert.Empty(t, tasksOf(finished))
	assert.Empty(t, tasksOf(pending))
	assert.Empty(t, tasksOf(empty))
	var status string
	require.NoError(t, g.Raw(`SELECT status FROM shadow_scans WHERE id = ?`, empty).Scan(&status).Error)
	assert.Equal(t, "failed", status, "a scan with nothing to run fails")

	require.Error(t, g.Exec(`INSERT INTO shadow_scan_tasks (scan_id, ou_id, connection_id) VALUES (?, 'org-063', ?)`,
		queued, a).Error, "one task per connection of a scan")
	require.Error(t, g.Exec(`INSERT INTO shadow_scan_tasks (scan_id, ou_id, connection_id, status) VALUES (?, 'org-063', 'x', 'lost')`,
		queued).Error, "an unknown status is refused")
	exec(t, g, `DELETE FROM shadow_scans WHERE id = ?`, queued)
	assert.Empty(t, tasksOf(queued), "tasks go with their scan")

	require.NoError(t, migration063.Migrate(g), "running the migration again must succeed")
	assert.Len(t, tasksOf(running), 2, "and adds nothing")
}
