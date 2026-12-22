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

// Monitor alerts can wait for several breaches in a row and repeat while a
// breach continues. The defaults keep existing alerts as they were: alert on
// the first breach and send no reminders.
var migration061 = migration{
	ID: 61,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`ALTER TABLE monitor_alerts
 ADD COLUMN IF NOT EXISTS consecutive_breaches INTEGER NOT NULL DEFAULT 1,
 ADD COLUMN IF NOT EXISTS reminder_interval_minutes INTEGER NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS breach_state JSONB NOT NULL DEFAULT '{}';
 `).Error
	},
}
