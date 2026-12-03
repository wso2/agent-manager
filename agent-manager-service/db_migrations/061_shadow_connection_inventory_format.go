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

// migration061 records the file format of a Bring your own inventory source:
// json, csv or xlsx. The first file saved for the source sets it, and later
// files must be in the same format. NULL for other platforms, and for a source
// with no file saved yet or whose files were saved before this column, which
// still takes any format.
var migration061 = migration{
	ID: 61,
	Migrate: func(db *gorm.DB) error {
		return db.Transaction(func(tx *gorm.DB) error {
			return runSQL(tx, `ALTER TABLE shadow_connections ADD COLUMN IF NOT EXISTS inventory_format TEXT`)
		})
	},
}
