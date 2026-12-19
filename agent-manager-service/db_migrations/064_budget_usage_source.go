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

// A budget usage keeps the highest total each source reported, as a cost usage does: a source is
// a counter of a gateway's store, and a limit's spend is the sum over its sources. Rows made
// before have the source "-", which a gateway that reports none continues to use (an empty
// string cannot be part of a key on every database).
var migration064 = migration{
	ID: 64,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`ALTER TABLE budget_usages ADD COLUMN IF NOT EXISTS source VARCHAR(64) NOT NULL DEFAULT '-';
 ALTER TABLE budget_usages DROP CONSTRAINT IF EXISTS budget_usages_pkey;
 ALTER TABLE budget_usages ADD PRIMARY KEY (budget_id, budget_usage_id, period_start, source);
 `).Error
	},
}
