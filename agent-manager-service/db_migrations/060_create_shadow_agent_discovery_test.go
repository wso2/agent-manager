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

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMigration060CreatesShadowAgentDiscovery(t *testing.T) {
	g := scratchDatabase(t)
	require.NoError(t, migrateTo(g, 59))
	require.NoError(t, migrateTo(g, 60))

	count := func(q string, args ...any) int64 {
		t.Helper()
		var n int64
		require.NoError(t, g.Raw(q, args...).Scan(&n).Error, q)
		return n
	}
	assert.EqualValues(t, 5, count(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public'
		AND table_name IN ('shadow_connections', 'shadow_scans', 'shadow_findings',
			'shadow_finding_signals', 'shadow_scan_findings')`))
	// Deleting a scan clears the references to it through these indexes.
	assert.EqualValues(t, 2, count(`SELECT COUNT(*) FROM pg_indexes WHERE schemaname = 'public'
		AND indexname IN ('idx_shadow_findings_last_scan', 'idx_shadow_finding_signals_scan')`))

	// Every column of each table, as name|data type|nullable|default, so
	// the schema cannot drift from what the repositories expect unnoticed.
	const ts, now, empty, obj = "timestamp with time zone", "now()", "''::text", "'{}'::jsonb"
	col := func(name, typ, nullable, def string) string { return name + "|" + typ + "|" + nullable + "|" + def }
	id := col("id", "uuid", "NO", "gen_random_uuid()")
	created, updated := col("created_at", ts, "NO", now), col("updated_at", ts, "NO", now)
	wantColumns := map[string][]string{
		"shadow_connections": {
			id, col("ou_id", "text", "NO", ""), col("name", "text", "NO", ""),
			col("provider", "text", "NO", ""), col("config", "jsonb", "NO", obj),
			col("secret_encrypted", "bytea", "YES", ""), col("secret_hints", "jsonb", "NO", obj),
			col("last_tested_at", ts, "YES", ""), col("last_test_result", "jsonb", "YES", ""),
			col("created_by", "text", "NO", empty), created, updated, col("last_upload_at", ts, "YES", ""),
		},
		"shadow_scans": {
			id, col("ou_id", "text", "NO", ""), col("status", "text", "NO", ""),
			col("connection_ids", "jsonb", "NO", "'[]'::jsonb"), col("results", "jsonb", "NO", "'[]'::jsonb"),
			col("findings_count", "integer", "NO", "0"), col("requested_by", "text", "NO", empty),
			col("claimed_until", ts, "YES", ""), col("attempts", "integer", "NO", "0"),
			col("started_at", ts, "YES", ""), col("finished_at", ts, "YES", ""), created, updated,
			col("options", "jsonb", "NO", obj), col("scan_token_sha256", "bytea", "YES", ""),
			col("publish_body_sha256", "bytea", "YES", ""), col("parts_total", "integer", "YES", ""),
			col("results_id", "text", "YES", ""), col("coverage_sha256", "bytea", "YES", ""),
			col("parts", "jsonb", "NO", "'[]'::jsonb"),
		},
		"shadow_findings": {
			id, col("ou_id", "text", "NO", ""), col("connection_id", "uuid", "NO", ""),
			col("provider", "text", "NO", ""), col("kind", "text", "NO", ""), col("external_id", "text", "NO", ""),
			col("display_name", "text", "NO", empty), col("scope", "text", "NO", empty),
			col("state", "text", "NO", empty), col("owner_hint", "jsonb", "NO", obj),
			col("attributes", "jsonb", "NO", obj), col("related", "jsonb", "NO", "'[]'::jsonb"),
			col("provider_created_at", ts, "YES", ""), col("first_seen_at", ts, "NO", now),
			col("last_seen_at", ts, "NO", now), col("last_scan_id", "uuid", "YES", ""), created, updated,
			col("present", "boolean", "NO", "true"), col("linked_project", "text", "NO", empty),
			col("linked_agent", "text", "NO", empty), col("onboarded_at", ts, "YES", ""),
			col("onboarded_by", "text", "NO", empty), col("deleted_at", ts, "YES", ""),
		},
		"shadow_finding_signals": {
			id, col("ou_id", "text", "NO", ""), col("finding_id", "uuid", "NO", ""),
			col("code", "text", "NO", ""), col("source", "text", "NO", ""), col("observed", "jsonb", "NO", obj),
			col("scan_id", "uuid", "YES", ""), col("detected_at", ts, "NO", now),
		},
		"shadow_scan_findings": {
			col("ou_id", "text", "NO", ""), col("scan_id", "uuid", "NO", ""),
			col("finding_id", "uuid", "NO", ""),
		},
		"shadow_scan_tasks": {
			id, col("scan_id", "uuid", "NO", ""), col("ou_id", "text", "NO", ""),
			col("connection_id", "text", "NO", ""), col("status", "text", "NO", "'queued'::text"),
			col("attempts", "integer", "NO", "0"), col("releases", "integer", "NO", "0"),
			col("claimed_until", ts, "YES", ""), col("created_at", ts, "NO", now),
			col("started_at", ts, "YES", ""), col("finished_at", ts, "YES", ""),
		},
	}
	for table, want := range wantColumns {
		var got []string
		require.NoError(t, g.Raw(`SELECT column_name || '|' || data_type || '|' || is_nullable || '|' || COALESCE(column_default, '')
			FROM information_schema.columns WHERE table_schema = 'public' AND table_name = ?`, table).Scan(&got).Error)
		assert.ElementsMatch(t, want, got, table)
	}

	// A source code host stores no secret.
	conn := uuid.New()
	exec(t, g, `INSERT INTO shadow_connections (id, ou_id, name, provider, secret_encrypted) VALUES (?, 'org-060', 'GitHub', 'github', NULL)`, conn)

	scan := `INSERT INTO shadow_scans (id, ou_id, status) VALUES (?, ?, ?)`
	pending := uuid.New()
	exec(t, g, scan, pending, "org-060", "pending")
	require.Error(t, g.Exec(scan, uuid.New(), "org-060", "replaced").Error, "only the known statuses are allowed")

	// A pending scan keeps the SHA-256 of its scan token, never the token.
	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = 'public'
		AND table_name = 'shadow_scans' AND column_name = 'scan_token_sha256' AND data_type = 'bytea'
		AND is_nullable = 'YES'`))
	assert.Zero(t, count(`SELECT COUNT(*) FROM shadow_scans WHERE id = ? AND scan_token_sha256 IS NOT NULL`, pending),
		"a scan created without a token has no hash")
	exec(t, g, `UPDATE shadow_scans SET scan_token_sha256 = sha256('scan-token'::bytea) WHERE id = ?`, pending)
	assert.EqualValues(t, 32, count(`SELECT octet_length(scan_token_sha256) FROM shadow_scans WHERE id = ?`, pending))
	// One token hash binds one scan; scans without a token may share NULL.
	withHash := `INSERT INTO shadow_scans (id, ou_id, status, scan_token_sha256) VALUES (?, 'org-060', 'pending', sha256(?::bytea))`
	require.Error(t, g.Exec(withHash, uuid.New(), "scan-token").Error, "a token hash already bound to a scan is refused")
	exec(t, g, withHash, uuid.New(), "other-scan-token")
	exec(t, g, scan, uuid.New(), "org-060", "pending")
	exec(t, g, scan, uuid.New(), "org-060", "pending")

	// At most one queued or running scan per org; pending scans do not count.
	exec(t, g, scan, uuid.New(), "org-060", "queued")
	require.Error(t, g.Exec(scan, uuid.New(), "org-060", "running").Error, "a second active scan is refused")
	exec(t, g, scan, uuid.New(), "org-060", "pending")
	exec(t, g, scan, uuid.New(), "org-other", "running")

	finding := uuid.New()
	exec(t, g, `INSERT INTO shadow_findings (id, ou_id, connection_id, provider, kind, external_id)
		VALUES (?, 'org-060', ?, 'github', 'code_agent', 'repo:agent.py:A')`, finding, conn)
	exec(t, g, `INSERT INTO shadow_finding_signals (ou_id, finding_id, code, source)
		VALUES ('org-060', ?, 'github.d1_agent_dependency', 'agent.py')`, finding)
	exec(t, g, `INSERT INTO shadow_scan_findings (ou_id, scan_id, finding_id) VALUES ('org-060', ?, ?)`, pending, finding)

	// A deleted agent is never present.
	require.Error(t, g.Exec(`UPDATE shadow_findings SET deleted_at = NOW() WHERE id = ?`, finding).Error)
	exec(t, g, `UPDATE shadow_findings SET present = FALSE, deleted_at = NOW() WHERE id = ?`, finding)

	// A scan starts with no parts received.
	assert.EqualValues(t, 0, count(`SELECT jsonb_array_length(parts) FROM shadow_scans WHERE id = ?`, pending))
	// One task per connection of a scan, in a known status, and tasks go with their scan.
	task := uuid.New()
	exec(t, g, `INSERT INTO shadow_scans (id, ou_id, status, connection_ids) VALUES (?, 'org-060-tasks', 'queued', ?::jsonb)`,
		task, `["`+conn.String()+`"]`)
	exec(t, g, `INSERT INTO shadow_scan_tasks (scan_id, ou_id, connection_id) VALUES (?, 'org-060-tasks', ?)`, task, conn.String())
	require.Error(t, g.Exec(`INSERT INTO shadow_scan_tasks (scan_id, ou_id, connection_id) VALUES (?, 'org-060-tasks', ?)`,
		task, conn.String()).Error, "one task per connection of a scan")
	require.Error(t, g.Exec(`INSERT INTO shadow_scan_tasks (scan_id, ou_id, connection_id, status) VALUES (?, 'org-060-tasks', 'x', 'lost')`,
		task).Error, "an unknown status is refused")
	exec(t, g, `DELETE FROM shadow_scans WHERE id = ?`, task)
	assert.Zero(t, count(`SELECT COUNT(*) FROM shadow_scan_tasks WHERE scan_id = ?`, task), "tasks go with their scan")

	exec(t, g, `DELETE FROM shadow_connections WHERE id = ?`, conn)
	assert.Zero(t, count(`SELECT COUNT(*) FROM shadow_findings WHERE id = ?`, finding), "a connection's agents go with it")
	assert.Zero(t, count(`SELECT COUNT(*) FROM shadow_finding_signals WHERE finding_id = ?`, finding), "and their evidence")
	assert.Zero(t, count(`SELECT COUNT(*) FROM shadow_scan_findings WHERE finding_id = ?`, finding), "and their scan links")
	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM shadow_scans WHERE id = ?`, pending), "scan history is kept")

	require.NoError(t, migration060.Migrate(g), "running the migration again must succeed")
}
