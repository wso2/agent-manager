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

import "gorm.io/gorm"

// migration063 splits each queued or running cloud scan into one task per
// connection, so scan workers claim connections, not whole scans, and share
// their slots fairly between organizations. A task is queued, running (under
// a lease, like a scan was) or done, and goes with its scan. Its releases
// count the claims a stopping worker gave back, which are not counted as
// attempts.
//
// Scans already queued or running get a task for each connection that has
// not finished: a queued scan's tasks are queued; a running scan's tasks are
// running under the scan's lease and attempts, so they are taken over when
// that lease runs out, as the whole scan was. A running scan whose
// connections had all finished, but whose worker stopped before recording
// it, runs again from the start, as a take-over did. A queued or running scan
// with no connection has nothing to run and fails; the API never creates one.
// A scan's tasks are a microsecond apart, in its connections' order.
//
// Replicas of the earlier version keep queueing and claiming whole scans
// until the rolling upgrade replaces them; the claim gives their scans tasks
// in the same way (see backfillShadowScanTasks in repositories).
var migration063 = migration{
	ID: 63,
	Migrate: func(db *gorm.DB) error {
		return db.Transaction(func(tx *gorm.DB) error {
			return runSQL(tx,
				`CREATE TABLE IF NOT EXISTS shadow_scan_tasks (
					id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
					scan_id       UUID NOT NULL REFERENCES shadow_scans(id) ON DELETE CASCADE,
					ou_id         TEXT NOT NULL,
					connection_id TEXT NOT NULL,
					status        TEXT NOT NULL DEFAULT 'queued',
					attempts      INTEGER NOT NULL DEFAULT 0,
					releases      INTEGER NOT NULL DEFAULT 0,
					claimed_until TIMESTAMPTZ,
					created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
					started_at    TIMESTAMPTZ,
					finished_at   TIMESTAMPTZ,
					CONSTRAINT shadow_scan_tasks_status_check CHECK (status IN ('queued', 'running', 'done'))
				)`,
				// One task per connection of a scan; also finds a scan's tasks.
				`CREATE UNIQUE INDEX IF NOT EXISTS idx_shadow_scan_tasks_scan_connection
					ON shadow_scan_tasks (scan_id, connection_id)`,
				// The claim: queued tasks, oldest first.
				`CREATE INDEX IF NOT EXISTS idx_shadow_scan_tasks_queued
					ON shadow_scan_tasks (created_at) WHERE status = 'queued'`,
				// The claim: running tasks by organization (the per-organization
				// count) and lease (a take-over).
				`CREATE INDEX IF NOT EXISTS idx_shadow_scan_tasks_running
					ON shadow_scan_tasks (ou_id, claimed_until) WHERE status = 'running'`,
				`UPDATE shadow_scans SET status = 'failed', finished_at = NOW(), claimed_until = NULL, updated_at = NOW()
					WHERE status IN ('queued', 'running') AND jsonb_array_length(connection_ids) = 0`,
				`UPDATE shadow_scans s SET results = '[]'::jsonb, updated_at = NOW()
					WHERE s.status IN ('queued', 'running')
					AND NOT EXISTS (SELECT 1 FROM shadow_scan_tasks t WHERE t.scan_id = s.id)
					AND NOT EXISTS (
						SELECT 1 FROM jsonb_array_elements_text(s.connection_ids) AS c(id)
						WHERE NOT EXISTS (
							SELECT 1 FROM jsonb_array_elements(s.results) AS r(v)
							WHERE r.v->>'connectionId' = c.id AND r.v->>'outcome' NOT IN ('queued', 'running')
						)
					)`,
				// A running scan's attempts carry over, so its tasks keep its give-up count.
				`INSERT INTO shadow_scan_tasks
					(scan_id, ou_id, connection_id, status, attempts, claimed_until, created_at, started_at)
				SELECT s.id, s.ou_id, c.id,
					CASE WHEN s.status = 'running' THEN 'running' ELSE 'queued' END,
					CASE WHEN s.status = 'running' THEN s.attempts ELSE 0 END,
					CASE WHEN s.status = 'running' THEN COALESCE(s.claimed_until, NOW()) END,
					s.created_at + (c.n - 1) * INTERVAL '1 microsecond',
					CASE WHEN s.status = 'running' THEN s.started_at END
				FROM shadow_scans s
				CROSS JOIN LATERAL jsonb_array_elements_text(s.connection_ids) WITH ORDINALITY AS c(id, n)
				WHERE s.status IN ('queued', 'running')
					AND NOT EXISTS (
						SELECT 1 FROM jsonb_array_elements(s.results) AS r(v)
						WHERE r.v->>'connectionId' = c.id AND r.v->>'outcome' NOT IN ('queued', 'running')
					)
				ON CONFLICT (scan_id, connection_id) DO NOTHING`,
			)
		})
	},
}
