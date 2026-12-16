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

func TestMigration063TrimsAgentsNoLongerLive(t *testing.T) {
	g := scratchDatabase(t)
	require.NoError(t, migrateTo(g, 62))

	count := func(q string, args ...any) int64 {
		t.Helper()
		var n int64
		require.NoError(t, g.Raw(q, args...).Scan(&n).Error, q)
		return n
	}

	conn, scan := uuid.New(), uuid.New()
	exec(t, g, `INSERT INTO shadow_connections (id, ou_id, name, provider) VALUES (?, 'org-063', 'OpenAI', 'openai')`, conn)
	exec(t, g, `INSERT INTO shadow_scans (id, ou_id, status) VALUES (?, 'org-063', 'succeeded')`, scan)
	// live is still listed; listed is gone and on a scan's page; linked is gone
	// and onboarded; orphan is gone, not onboarded and on no scan's page.
	live, listed, linked, orphan := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	finding := `INSERT INTO shadow_findings (id, ou_id, connection_id, provider, kind, external_id, display_name,
		scope, state, owner_hint, attributes, related, provider_created_at, present, linked_project, linked_agent)
		VALUES (?, 'org-063', ?, 'openai', 'platform_agent', ?, 'Bot', 'proj_1', 'active',
			'{"name": "Ann"}', '{"model": "gpt-4.1"}', '[{"findingId": "x", "relation": "same_name"}]', NOW(), ?, '', ?)`
	exec(t, g, finding, live, conn, "live", true, "")
	exec(t, g, finding, listed, conn, "listed", false, "")
	exec(t, g, finding, linked, conn, "linked", false, "support-agent")
	exec(t, g, finding, orphan, conn, "orphan", false, "")
	// A gone code agent AI review confirmed keeps that mark.
	reviewed := uuid.New()
	exec(t, g, `INSERT INTO shadow_findings (id, ou_id, connection_id, provider, kind, external_id, display_name,
		scope, attributes, present) VALUES (?, 'org-063', ?, 'github', 'code_agent', 'repo:agent.py:A', 'A', 'repo',
		'{"reviewedBy": "ai_review", "framework": "langgraph"}', FALSE)`, reviewed, conn)
	exec(t, g, `INSERT INTO shadow_scan_findings (ou_id, scan_id, finding_id) VALUES ('org-063', ?, ?)`, scan, reviewed)
	for _, id := range []uuid.UUID{live, listed, linked, orphan} {
		exec(t, g, `INSERT INTO shadow_finding_signals (ou_id, finding_id, code, source)
			VALUES ('org-063', ?, 'openai.agent_object', 'GET /v1/agents')`, id)
	}
	for _, id := range []uuid.UUID{live, listed} {
		exec(t, g, `INSERT INTO shadow_scan_findings (ou_id, scan_id, finding_id) VALUES ('org-063', ?, ?)`, scan, id)
	}

	require.NoError(t, migrateTo(g, 63))

	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = 'public'
		AND table_name = 'shadow_findings' AND column_name = 'deleted_at'
		AND data_type = 'timestamp with time zone' AND is_nullable = 'YES' AND column_default IS NULL`))
	assert.Zero(t, count(`SELECT COUNT(*) FROM shadow_findings WHERE id = ?`, orphan), "an agent nothing shows is removed")

	// The live agent is untouched.
	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM shadow_findings WHERE id = ? AND state = 'active'
		AND owner_hint <> '{}'::jsonb AND attributes <> '{}'::jsonb AND related <> '[]'::jsonb
		AND provider_created_at IS NOT NULL AND deleted_at IS NULL`, live))
	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM shadow_finding_signals WHERE finding_id = ?`, live))

	// The gone agents keep their name, scope and onboarding link only.
	for _, id := range []uuid.UUID{listed, linked} {
		assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM shadow_findings WHERE id = ? AND display_name = 'Bot'
			AND scope = 'proj_1' AND state = '' AND owner_hint = '{}'::jsonb AND attributes = '{}'::jsonb
			AND related = '[]'::jsonb AND provider_created_at IS NULL AND NOT present AND deleted_at IS NULL`, id))
		assert.Zero(t, count(`SELECT COUNT(*) FROM shadow_finding_signals WHERE finding_id = ?`, id), "no evidence")
	}
	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM shadow_findings WHERE id = ? AND linked_agent = 'support-agent'`, linked))
	assert.EqualValues(t, 3, count(`SELECT COUNT(*) FROM shadow_scan_findings WHERE scan_id = ?`, scan))
	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM shadow_findings WHERE id = ?
		AND attributes = '{"reviewedBy": "ai_review"}'::jsonb`, reviewed), "only reviewedBy is kept")

	// A deleted agent is never present.
	require.Error(t, g.Exec(`UPDATE shadow_findings SET deleted_at = NOW() WHERE id = ?`, live).Error)
	exec(t, g, `UPDATE shadow_findings SET deleted_at = NOW() WHERE id = ?`, listed)

	require.NoError(t, migration063.Migrate(g), "running the migration again must succeed")
	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM shadow_findings WHERE id = ? AND deleted_at IS NOT NULL`, listed))
}
