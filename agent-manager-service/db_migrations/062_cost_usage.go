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

// Cost usages hold what LLM traffic cost per organization, month, combination of dimensions and
// source (a gateway's counter store), as the highest running total each source reported. A
// combination's cost is the sum over its sources. The dimensions (project, agent, apiKey, user,
// llmProvider, model) are one JSON object, a key absent when unknown, so a new dimension needs no
// migration.
var migration062 = migration{
	ID: 62,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`CREATE TABLE IF NOT EXISTS cost_usages (
 ou_id TEXT NOT NULL,
 month TIMESTAMPTZ NOT NULL,
 cost_key UUID NOT NULL,
 source VARCHAR(64) NOT NULL,
 dimensions JSONB NOT NULL,
 cost VARCHAR(32) NOT NULL,
 missing_price_requests BIGINT NOT NULL,
 usage_unavailable_requests BIGINT NOT NULL,
 updated_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY (ou_id, month, cost_key, source));
 CREATE INDEX IF NOT EXISTS idx_cost_usages_month ON cost_usages(month);
 `).Error
	},
}
