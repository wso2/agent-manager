// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

// Event destinations keep the ID of each project they are made available to,
// and the secret a rotation replaced until it expires. event_destination_tests
// records recent test sends, to limit them across replicas. It has no foreign
// key: deleting a destination must not reset its organization's limit.
var migration062 = migration{
	ID: 62,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`
		ALTER TABLE event_destinations
			ADD COLUMN IF NOT EXISTS project_ids JSONB NOT NULL DEFAULT '{}',
			ADD COLUMN IF NOT EXISTS previous_secret_encrypted BYTEA,
			ADD COLUMN IF NOT EXISTS previous_secret_expires_at TIMESTAMPTZ;

		CREATE TABLE IF NOT EXISTS event_destination_tests (
			id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			ou_id          TEXT NOT NULL,
			destination_id UUID NOT NULL,
			started_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			finished_at    TIMESTAMPTZ
		);
		CREATE INDEX IF NOT EXISTS idx_event_destination_tests_org
			ON event_destination_tests (ou_id);
		CREATE INDEX IF NOT EXISTS idx_event_destination_tests_started
			ON event_destination_tests (started_at);
		`).Error
	},
}
