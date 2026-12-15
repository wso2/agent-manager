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

// migration062 lets a source code scan take its results in parts (up to
// eight, each within one publish's limits). The first part received records
// on the scan how many parts there are, the run they come from and the
// SHA-256 of their coverage; each part received is a row of
// shadow_scan_parts, deleted with its scan. Older scans keep NULLs and have
// no parts.
var migration062 = migration{
	ID: 62,
	Migrate: func(db *gorm.DB) error {
		return db.Transaction(func(tx *gorm.DB) error {
			return runSQL(tx,
				`ALTER TABLE shadow_scans
					ADD COLUMN IF NOT EXISTS parts_total INTEGER,
					ADD COLUMN IF NOT EXISTS results_id TEXT,
					ADD COLUMN IF NOT EXISTS coverage_sha256 BYTEA`,
				`CREATE TABLE IF NOT EXISTS shadow_scan_parts (
					ou_id          TEXT NOT NULL,
					scan_id        UUID NOT NULL REFERENCES shadow_scans(id) ON DELETE CASCADE,
					part           INTEGER NOT NULL,
					body_sha256    BYTEA NOT NULL,
					findings_count INTEGER NOT NULL DEFAULT 0,
					received_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
					PRIMARY KEY (scan_id, part)
				)`,
			)
		})
	},
}
