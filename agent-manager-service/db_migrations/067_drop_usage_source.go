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

// A limit's spend is one total per period, and a combination's cost one total per month: gateways of
// an organization share their counters, so there is nothing to tell apart or add up. Rows that
// differed only by source become the one with the highest total.
var migration067 = migration{
	ID: 67,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`DELETE FROM budget_usages a USING budget_usages b
 WHERE a.budget_id = b.budget_id AND a.budget_usage_id = b.budget_usage_id AND a.period_start = b.period_start
 AND (a.spent::numeric, a.source) < (b.spent::numeric, b.source);
 ALTER TABLE budget_usages DROP CONSTRAINT IF EXISTS budget_usages_pkey;
 ALTER TABLE budget_usages DROP COLUMN source;
 ALTER TABLE budget_usages ADD PRIMARY KEY (budget_id, budget_usage_id, period_start);
 DELETE FROM cost_usages a USING cost_usages b
 WHERE a.ou_id = b.ou_id AND a.month = b.month AND a.cost_key = b.cost_key
 AND (a.cost::numeric, a.source) < (b.cost::numeric, b.source);
 ALTER TABLE cost_usages DROP CONSTRAINT IF EXISTS cost_usages_pkey;
 ALTER TABLE cost_usages DROP COLUMN source;
 ALTER TABLE cost_usages ADD PRIMARY KEY (ou_id, month, cost_key);
 `).Error
	},
}
