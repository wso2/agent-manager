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

// A budget records where it was created: the control plane, or a gateway through its own API. Every
// budget is the control plane's today; the column is for when gateways send theirs up.
var migration066 = migration{
	ID: 66,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`ALTER TABLE budgets ADD COLUMN IF NOT EXISTS origin VARCHAR(16) NOT NULL DEFAULT 'control_plane'
 CONSTRAINT ck_budgets_origin CHECK (origin IN ('control_plane', 'gateway_api'));
 `).Error
	},
}
