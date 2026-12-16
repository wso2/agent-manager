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

// migration063 adds the deleted state of a Shadow Agent Discovery agent and
// trims the agents that are no longer live (see
// docs/shadow-agent-discovery.md):
//   - deleted_at is set when an admin deletes an agent that a scan still
//     lists. A deleted agent is never present, which a check enforces, so a
//     read of present agents leaves deleted ones out.
//   - An agent that is not present keeps only its identity, name, scope,
//     sightings and onboarding link, and a code agent its reviewedBy
//     attribute: its other reported data and its evidence are removed.
//   - An agent that is not present, not onboarded and listed by no scan is
//     shown nowhere, so it is removed.
//
// Migrations here only go forward. To undo this one by hand, drop the check
// and the column (ALTER TABLE shadow_findings DROP CONSTRAINT IF EXISTS
// shadow_findings_deleted_not_present, DROP COLUMN IF EXISTS deleted_at).
// The removed data and agents cannot be brought back.
var migration063 = migration{
	ID: 63,
	Migrate: func(db *gorm.DB) error {
		return db.Transaction(func(tx *gorm.DB) error {
			return runSQL(tx,
				`DELETE FROM shadow_finding_signals s USING shadow_findings f
				WHERE s.finding_id = f.id AND NOT f.present`,
				`UPDATE shadow_findings SET state = '', owner_hint = '{}'::jsonb,
					attributes = jsonb_strip_nulls(jsonb_build_object('reviewedBy', attributes->'reviewedBy')),
					related = '[]'::jsonb, provider_created_at = NULL, updated_at = NOW()
				WHERE NOT present AND (state <> '' OR owner_hint <> '{}'::jsonb
					OR attributes <> jsonb_strip_nulls(jsonb_build_object('reviewedBy', attributes->'reviewedBy'))
					OR related <> '[]'::jsonb OR provider_created_at IS NOT NULL)`,
				`DELETE FROM shadow_findings f
				WHERE NOT f.present AND f.linked_agent = ''
					AND NOT EXISTS (SELECT 1 FROM shadow_scan_findings sf WHERE sf.finding_id = f.id)`,
				// The table changes come last, so the rows above are trimmed
				// without holding the table's exclusive lock.
				`ALTER TABLE shadow_findings ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ`,
				`ALTER TABLE shadow_findings DROP CONSTRAINT IF EXISTS shadow_findings_deleted_not_present,
				ADD CONSTRAINT shadow_findings_deleted_not_present CHECK (deleted_at IS NULL OR NOT present)`,
			)
		})
	},
}
