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

// migration067 removes the Azure DevOps platform. Its connections are
// deleted; their agents, evidence and per-scan links go with them (ON DELETE
// CASCADE). Scan history is kept: a scan lists the connections it covered by
// ID and name, not by reference.
var migration067 = migration{
	ID: 67,
	Migrate: func(db *gorm.DB) error {
		return db.Transaction(func(tx *gorm.DB) error {
			return runSQL(tx, `DELETE FROM shadow_connections WHERE provider = 'azure_devops'`)
		})
	},
}
