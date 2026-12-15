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

// Model prices are an organization's catalog of what each model costs per million tokens,
// as its gateways pushed it.
var migration063 = migration{
	ID: 63,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`CREATE TABLE IF NOT EXISTS model_prices (
 ou_id TEXT NOT NULL,
 model VARCHAR(255) NOT NULL,
 provider VARCHAR(64),
 input_per_million VARCHAR(32),
 output_per_million VARCHAR(32),
 cached_input_per_million VARCHAR(32),
 updated_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY (ou_id, model));
 CREATE INDEX IF NOT EXISTS idx_model_prices_ou_provider ON model_prices(ou_id, provider);
 `).Error
	},
}
