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

// Removing an onboarded agent from the unmanaged agents list is gone, so no
// agent stays out of the list: clear shadow_findings.hidden_at and hidden_by.
// The columns stay for now, because a running older version still reads and
// writes them during a rolling update. They are dropped in a later release,
// once no running version uses them.
var migration061 = migration{
	ID: 61,
	Migrate: func(db *gorm.DB) error {
		return runSQL(db, `UPDATE shadow_findings SET hidden_at = NULL, hidden_by = ''
			WHERE hidden_at IS NOT NULL OR hidden_by <> ''`)
	},
}
