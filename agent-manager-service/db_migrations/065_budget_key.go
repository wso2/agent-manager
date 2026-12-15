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

// A budget has a key, which gateways count its spend under: the name and 8 random characters, made
// when the budget is created, so a budget made again under a deleted one's name starts at zero. A
// budget that exists before this migration (a development database only; cost management is new)
// gets its name as key, as the gateways have counted it until now. Every budget has one, and no
// two of an organization share one.
var migration065 = migration{
	ID: 65,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`ALTER TABLE budgets ADD COLUMN IF NOT EXISTS budget_key VARCHAR(64);
 UPDATE budgets SET budget_key = name WHERE budget_key IS NULL;
 ALTER TABLE budgets ALTER COLUMN budget_key SET NOT NULL;
 CREATE UNIQUE INDEX IF NOT EXISTS uq_budgets_ou_budget_key ON budgets (ou_id, budget_key);
 `).Error
	},
}
