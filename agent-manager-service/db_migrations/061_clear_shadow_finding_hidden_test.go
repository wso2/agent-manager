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

func TestMigration061ClearsShadowFindingHidden(t *testing.T) {
	g := scratchDatabase(t)
	require.NoError(t, migrateTo(g, 60))

	count := func(q string, args ...any) int64 {
		t.Helper()
		var n int64
		require.NoError(t, g.Raw(q, args...).Scan(&n).Error, q)
		return n
	}

	conn := uuid.New()
	exec(t, g, `INSERT INTO shadow_connections (id, ou_id, name, provider) VALUES (?, 'org-061', 'OpenAI', 'openai')`, conn)
	// An onboarded agent removed from the list, and one still listed.
	hidden, listed := uuid.New(), uuid.New()
	exec(t, g, `INSERT INTO shadow_findings (id, ou_id, connection_id, provider, kind, external_id,
			linked_project, linked_agent, onboarded_at, onboarded_by, hidden_at, hidden_by)
		VALUES (?, 'org-061', ?, 'openai', 'assistant', 'asst_hidden', 'default', 'support-bot', NOW(), 'user-1', NOW(), 'user-1')`,
		hidden, conn)
	exec(t, g, `INSERT INTO shadow_findings (id, ou_id, connection_id, provider, kind, external_id)
		VALUES (?, 'org-061', ?, 'openai', 'assistant', 'asst_listed')`, listed, conn)

	require.NoError(t, migrateTo(g, 61))

	assert.Zero(t, count(`SELECT COUNT(*) FROM shadow_findings WHERE hidden_at IS NOT NULL OR hidden_by <> ''`),
		"no agent stays out of the list")
	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM shadow_findings WHERE id = ? AND linked_project = 'default'
		AND linked_agent = 'support-bot' AND onboarded_at IS NOT NULL AND onboarded_by = 'user-1'`, hidden),
		"the agent and its onboarding link are kept")
	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM shadow_findings WHERE id = ?`, listed))
	assert.EqualValues(t, 2, count(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = 'public'
		AND table_name = 'shadow_findings' AND column_name IN ('hidden_at', 'hidden_by')`),
		"the columns stay until a later release drops them")

	// A row written without the columns, as this version writes them, still works.
	exec(t, g, `INSERT INTO shadow_findings (ou_id, connection_id, provider, kind, external_id)
		VALUES ('org-061', ?, 'openai', 'assistant', 'asst_new')`, conn)

	require.NoError(t, migration061.Migrate(g), "running the migration again must succeed")
}
