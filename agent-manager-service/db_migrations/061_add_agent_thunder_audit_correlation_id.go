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

// migration061 adds audit_correlation_id: the correlation ID of the request that
// created the binding. Retries of the binding's provisioning, and the identity
// injection that restarts the agent, run later from the reconciler and carry this
// ID, so their audit records group with the agent create that started them.
var migration061 = migration{
	ID: 61,
	Migrate: func(db *gorm.DB) error {
		sql := `
			ALTER TABLE agent_thunder_clients
				ADD COLUMN IF NOT EXISTS audit_correlation_id TEXT NOT NULL DEFAULT '';
		`
		return db.Transaction(func(tx *gorm.DB) error {
			return runSQL(tx, sql)
		})
	},
}
