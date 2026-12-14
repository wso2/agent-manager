// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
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

package gwmodels

import (
	"time"

	"github.com/google/uuid"
)

// BudgetUsageNoSource is the source stored for a total a gateway reported without one: a key
// column cannot hold an empty string on every database.
const BudgetUsageNoSource = "-"

// BudgetUsage is one budget usage's spend in one period, as one source reported it: the highest
// total of a counter of a gateway's store, for a store that lost its data is a new source. The
// usage's spend is the sum over its sources; each period keeps its own rows. Source is
// BudgetUsageNoSource for a gateway that reports none. Spent is a decimal string in USD.
type BudgetUsage struct {
	BudgetID         uuid.UUID         `gorm:"column:budget_id;primaryKey"`
	BudgetUsageID    uuid.UUID         `gorm:"column:budget_usage_id;primaryKey"`
	OUID             string            `gorm:"column:org_id"`
	Usage            map[string]string `gorm:"column:budget_usage;serializer:json"`
	PeriodStart      time.Time         `gorm:"column:period_start;primaryKey"`
	Source           string            `gorm:"column:source;primaryKey"`
	Spent            string            `gorm:"column:spent"`
	UnpricedRequests int64             `gorm:"column:unpriced_requests"`
	UpdatedAt        time.Time         `gorm:"column:updated_at"`
}

func (BudgetUsage) TableName() string { return "mod_ai_gateway_budget_usage" }
