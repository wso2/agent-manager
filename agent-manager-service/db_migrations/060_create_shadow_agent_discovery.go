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

// migration060 creates the Shadow Agent Discovery schema: the platform
// connections an org scans, the scans themselves, the agents they found
// (findings), each agent's evidence (signals), and which agents each scan saw.
//
// Data retention (see docs/shadow-agent-discovery.md): no table holds a
// provider secret in plain text, a prompt, a completion or a tool payload.
// secret_encrypted is NULL for platforms that store no credential (source
// code repositories, which are scanned on the customer's machine, and
// uploaded inventories).
var migration060 = migration{
	ID: 60,
	Migrate: func(db *gorm.DB) error {
		return db.Transaction(func(tx *gorm.DB) error {
			return runSQL(tx, `
			CREATE TABLE IF NOT EXISTS shadow_connections (
				id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
				ou_id            TEXT NOT NULL,
				name             TEXT NOT NULL,
				provider         TEXT NOT NULL,
				config           JSONB NOT NULL DEFAULT '{}',
				secret_encrypted BYTEA,
				secret_hints     JSONB NOT NULL DEFAULT '{}',
				last_tested_at   TIMESTAMPTZ,
				last_test_result JSONB,
				created_by       TEXT NOT NULL DEFAULT '',
				created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				last_upload_at   TIMESTAMPTZ
			)`,
				`CREATE UNIQUE INDEX IF NOT EXISTS idx_shadow_connections_name
				ON shadow_connections (ou_id, lower(name))`,
				// A pending scan is a source code scan waiting for its scan
				// command to publish results: the worker never claims it and it
				// is not the org's active scan. options holds the choices made
				// for it (AI review, LLM judge). publish_body_sha256 is the hash
				// of the scan command's publish that finished it, so a repeat of
				// that publish gets its saved outcome. A source code scan can
				// take its results in parts (up to eight, each within one
				// publish's limits): the first part received records how many
				// parts there are, the run they come from and the SHA-256 of
				// their coverage, and parts lists each part received (its
				// number, the SHA-256 of its body and how many agents it saved).
				`CREATE TABLE IF NOT EXISTS shadow_scans (
				id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
				ou_id          TEXT NOT NULL,
				status         TEXT NOT NULL,
				connection_ids JSONB NOT NULL DEFAULT '[]',
				results        JSONB NOT NULL DEFAULT '[]',
				findings_count INTEGER NOT NULL DEFAULT 0,
				requested_by   TEXT NOT NULL DEFAULT '',
				claimed_until  TIMESTAMPTZ,
				attempts       INTEGER NOT NULL DEFAULT 0,
				started_at     TIMESTAMPTZ,
				finished_at    TIMESTAMPTZ,
				created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				options        JSONB NOT NULL DEFAULT '{}',
				scan_token_sha256 BYTEA,
				publish_body_sha256 BYTEA,
				parts_total    INTEGER,
				results_id     TEXT,
				coverage_sha256 BYTEA,
				parts          JSONB NOT NULL DEFAULT '[]',
				CONSTRAINT shadow_scans_status_check
					CHECK (status IN ('pending', 'queued', 'running', 'succeeded', 'partial', 'failed'))
			)`,
				`CREATE INDEX IF NOT EXISTS idx_shadow_scans_org_created
				ON shadow_scans (ou_id, created_at DESC)`,
				`CREATE INDEX IF NOT EXISTS idx_shadow_scans_due
				ON shadow_scans (status, claimed_until)`,
				// At most one queued or running scan per org, enforced by the
				// database rather than a read-then-write check.
				`CREATE UNIQUE INDEX IF NOT EXISTS idx_shadow_scans_one_active
				ON shadow_scans (ou_id) WHERE status IN ('queued', 'running')`,
				// Finds the pending scans to expire.
				`CREATE INDEX IF NOT EXISTS idx_shadow_scans_pending
				ON shadow_scans (created_at) WHERE status = 'pending'`,
				// A scan token is bound to one scan: a token reused for a second
				// scan fails to save instead of binding both.
				`CREATE UNIQUE INDEX IF NOT EXISTS idx_shadow_scans_token_sha256
				ON shadow_scans (scan_token_sha256) WHERE scan_token_sha256 IS NOT NULL`,
				// present is false once a complete listing of the connection no
				// longer returns the agent. linked_* and onboarded_* record the
				// external agent it was onboarded as. deleted_at is set when an
				// admin deletes an agent that a scan still lists; a deleted agent
				// is never present, so a read of present agents leaves it out.
				`CREATE TABLE IF NOT EXISTS shadow_findings (
				id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
				ou_id               TEXT NOT NULL,
				connection_id       UUID NOT NULL REFERENCES shadow_connections(id) ON DELETE CASCADE,
				provider            TEXT NOT NULL,
				kind                TEXT NOT NULL,
				external_id         TEXT NOT NULL,
				display_name        TEXT NOT NULL DEFAULT '',
				scope               TEXT NOT NULL DEFAULT '',
				state               TEXT NOT NULL DEFAULT '',
				owner_hint          JSONB NOT NULL DEFAULT '{}',
				attributes          JSONB NOT NULL DEFAULT '{}',
				related             JSONB NOT NULL DEFAULT '[]',
				provider_created_at TIMESTAMPTZ,
				first_seen_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				last_seen_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				last_scan_id        UUID,
				created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				present             BOOLEAN NOT NULL DEFAULT TRUE,
				linked_project      TEXT NOT NULL DEFAULT '',
				linked_agent        TEXT NOT NULL DEFAULT '',
				onboarded_at        TIMESTAMPTZ,
				onboarded_by        TEXT NOT NULL DEFAULT '',
				deleted_at          TIMESTAMPTZ,
				UNIQUE (ou_id, connection_id, kind, external_id),
				CONSTRAINT shadow_findings_deleted_not_present CHECK (deleted_at IS NULL OR NOT present)
			)`,
				`CREATE INDEX IF NOT EXISTS idx_shadow_findings_agent
				ON shadow_findings (ou_id, provider, kind, external_id)`,
				// Deleting a scan clears last_scan_id, and a signal's scan_id,
				// where they point at it.
				`CREATE INDEX IF NOT EXISTS idx_shadow_findings_last_scan
				ON shadow_findings (last_scan_id) WHERE last_scan_id IS NOT NULL`,
				`CREATE TABLE IF NOT EXISTS shadow_finding_signals (
				id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
				ou_id       TEXT NOT NULL,
				finding_id  UUID NOT NULL REFERENCES shadow_findings(id) ON DELETE CASCADE,
				code        TEXT NOT NULL,
				source      TEXT NOT NULL,
				observed    JSONB NOT NULL DEFAULT '{}',
				scan_id     UUID,
				detected_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				UNIQUE (finding_id, code, source)
			)`,
				`CREATE INDEX IF NOT EXISTS idx_shadow_finding_signals_scan
				ON shadow_finding_signals (scan_id) WHERE scan_id IS NOT NULL`,
				// Which findings each scan saw: a finding is merged across scans
				// and otherwise keeps only its latest scan.
				`CREATE TABLE IF NOT EXISTS shadow_scan_findings (
				ou_id      TEXT NOT NULL,
				scan_id    UUID NOT NULL REFERENCES shadow_scans(id) ON DELETE CASCADE,
				finding_id UUID NOT NULL REFERENCES shadow_findings(id) ON DELETE CASCADE,
				PRIMARY KEY (scan_id, finding_id)
			)`,
				`CREATE INDEX IF NOT EXISTS idx_shadow_scan_findings_finding
				ON shadow_scan_findings (finding_id)`,
				// A cloud scan runs as one task per connection, so scan workers
				// claim connections, not whole scans, and share their slots
				// fairly between organizations. A task is queued, running (under
				// a lease) or done, and goes with its scan. Its releases count
				// the claims a stopping worker gave back, which are not counted
				// as attempts.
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
			)
		})
	},
}
