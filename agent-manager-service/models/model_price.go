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

package models

import "time"

// ModelPrice is one model's price in an organization's catalog, as a gateway of that
// organization listed it in its price file, sanitized. The last push of a model wins. Prices
// are exact decimal strings in USD per 1 million tokens; a field the file lacked is nil.
type ModelPrice struct {
	OUID                  string    `gorm:"column:ou_id;primaryKey"`
	Model                 string    `gorm:"column:model;primaryKey"`
	Provider              *string   `gorm:"column:provider"`
	InputPerMillion       *string   `gorm:"column:input_per_million"`
	OutputPerMillion      *string   `gorm:"column:output_per_million"`
	CachedInputPerMillion *string   `gorm:"column:cached_input_per_million"`
	UpdatedAt             time.Time `gorm:"column:updated_at;not null"`
}

// TableName returns the table name for the ModelPrice model.
func (ModelPrice) TableName() string { return "model_prices" }
