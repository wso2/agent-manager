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

func TestMigration062AddsShadowScanParts(t *testing.T) {
	g := scratchDatabase(t)
	require.NoError(t, migrateTo(g, 61))

	count := func(q string, args ...any) int64 {
		t.Helper()
		var n int64
		require.NoError(t, g.Raw(q, args...).Scan(&n).Error, q)
		return n
	}
	// A scan from before the migration keeps NULLs: it has no parts.
	old := uuid.New()
	exec(t, g, `INSERT INTO shadow_scans (id, ou_id, status) VALUES (?, 'org-062', 'pending')`, old)

	require.NoError(t, migrateTo(g, 62))

	assert.EqualValues(t, 3, count(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = 'public'
		AND table_name = 'shadow_scans' AND column_name IN ('parts_total', 'results_id', 'coverage_sha256')
		AND is_nullable = 'YES'`))
	assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM shadow_scans WHERE id = ? AND parts_total IS NULL
		AND results_id IS NULL AND coverage_sha256 IS NULL`, old))

	// A part is received once per scan and goes with its scan.
	scan := uuid.New()
	exec(t, g, `INSERT INTO shadow_scans (id, ou_id, status, parts_total, results_id, coverage_sha256)
		VALUES (?, 'org-062', 'pending', 2, 'run-1', sha256('c'::bytea))`, scan)
	part := `INSERT INTO shadow_scan_parts (ou_id, scan_id, part, body_sha256, findings_count) VALUES ('org-062', ?, ?, sha256('b'::bytea), 3)`
	exec(t, g, part, scan, 1)
	require.Error(t, g.Exec(part, scan, 1).Error, "a part already received is refused")
	exec(t, g, part, scan, 2)
	require.Error(t, g.Exec(part, uuid.New(), 1).Error, "a part of no scan is refused")
	exec(t, g, `DELETE FROM shadow_scans WHERE id = ?`, scan)
	assert.Zero(t, count(`SELECT COUNT(*) FROM shadow_scan_parts WHERE scan_id = ?`, scan), "parts go with their scan")

	require.NoError(t, migration062.Migrate(g), "running the migration again must succeed")
}
