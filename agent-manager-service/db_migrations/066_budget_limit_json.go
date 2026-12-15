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

// A budget's limit is one JSON column, limit_config ("limit" is a reserved word): the spec.limit of
// the Budget kind, with blockAt and splitBy only when set. A budget that exists keeps its limit.
var migration066 = migration{
	ID: 66,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`ALTER TABLE budgets ADD COLUMN IF NOT EXISTS limit_config JSONB;
 UPDATE budgets SET limit_config = jsonb_strip_nulls(jsonb_build_object(
   'amount', limit_amount, 'period', limit_period, 'action', limit_action, 'blockAt', limit_block_at,
   'splitBy', CASE WHEN split_by_type IS NOT NULL
     THEN jsonb_build_object('type', split_by_type, 'expression', split_by_expression) END));
 ALTER TABLE budgets ALTER COLUMN limit_config SET NOT NULL;
 ALTER TABLE budgets DROP COLUMN limit_amount, DROP COLUMN limit_period, DROP COLUMN limit_action,
   DROP COLUMN limit_block_at, DROP COLUMN split_by_type, DROP COLUMN split_by_expression;
 `).Error
	},
}
