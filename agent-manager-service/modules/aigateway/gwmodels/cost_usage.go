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

// Keys of CostUsage.Dimensions: the REST groupBy and filter names. A future dimension
// is added by extending this set (ingest, the groupBy and filter whitelist, the REST
// enum and the console list); the column is JSON, so a new key needs no schema change.
const (
	CostDimProject     = "project"
	CostDimAgent       = "agent"
	CostDimAPIKey      = "apiKey"
	CostDimUser        = "user"
	CostDimLLMProvider = "llmProvider"
	CostDimModel       = "model"
)

// CostDimensionKeys are the known keys of CostUsage.Dimensions, in a fixed order.
var CostDimensionKeys = []string{CostDimProject, CostDimAgent, CostDimAPIKey, CostDimUser, CostDimLLMProvider, CostDimModel}

// MaxCostDimensions is the most keys a Dimensions object may have.
const MaxCostDimensions = 16

// CostUsage is the running total one source counted for one combination of dimensions
// (project, agent, API key, user, LLM provider and model) in one month, as gateways report
// it (AI cost stats). Dimensions holds the names gateways report under the Cost* keys; a
// key is absent when the value is unknown, and llmProvider is always present. Cost is a
// decimal string in USD. A reported total only raises the row; what a combination cost is
// the sum over its sources.
type CostUsage struct {
	OUID                     string            `gorm:"column:org_id;primaryKey"`
	Month                    time.Time         `gorm:"column:month;primaryKey"`
	CostKey                  uuid.UUID         `gorm:"column:cost_key;primaryKey"`
	Source                   string            `gorm:"column:source;primaryKey"`
	Dimensions               map[string]string `gorm:"column:dimensions;serializer:json"`
	Cost                     string            `gorm:"column:cost"`
	MissingPriceRequests     int64             `gorm:"column:missing_price_requests"`
	UsageUnavailableRequests int64             `gorm:"column:usage_unavailable_requests"`
	UpdatedAt                time.Time         `gorm:"column:updated_at"`
}

// TableName names the table.
func (CostUsage) TableName() string { return "mod_ai_gateway_cost_usage" }
