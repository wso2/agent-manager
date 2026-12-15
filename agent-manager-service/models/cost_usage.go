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

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Keys of CostUsage.Dimensions. They are the names of the REST groupBy and filter types.
const (
	CostDimProject     = "project"
	CostDimAgent       = "agent"
	CostDimAPIKey      = "apiKey"
	CostDimEnvironment = "environment"
	CostDimUser        = "user"
	CostDimLLMProvider = "llmProvider"
	CostDimModel       = "model"
)

// CostDimensions are the values of a cost row, by key (the CostDim* names). A dimension that is
// unknown has no key; llmProvider is always there. It is stored as one JSON object, e.g.
// {"project":"api-platform","agent":"support-agent","llmProvider":"openai-provider","model":"gpt-4.1"}.
type CostDimensions map[string]string

// Value stores the dimensions as a JSON object, {} when there are none.
func (d CostDimensions) Value() (driver.Value, error) {
	if d == nil {
		return "{}", nil
	}
	b, err := json.Marshal(map[string]string(d))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan reads the dimensions from a JSON object.
func (d *CostDimensions) Scan(src any) error {
	var b []byte
	switch v := src.(type) {
	case nil:
		*d = CostDimensions{}
		return nil
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return fmt.Errorf("cost dimensions: unsupported type %T", src)
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("cost dimensions: %w", err)
	}
	*d = m
	return nil
}

// GormDataType makes the column jsonb.
func (CostDimensions) GormDataType() string { return "jsonb" }

// CostUsage is the total one source counted for one combination of dimensions (project, agent, API
// key, user, LLM provider, model) in one month; what the combination cost is the sum over its
// sources. A source is a counter store of a gateway: a Redis hash, or a controller's memory. The
// values are the names gateways report. CostKey identifies the combination, as the gateway names
// it. Cost is a canonical decimal string in USD.
type CostUsage struct {
	OUID                     string         `gorm:"column:ou_id;primaryKey"`
	Month                    time.Time      `gorm:"column:month;primaryKey"`
	CostKey                  uuid.UUID      `gorm:"column:cost_key;primaryKey"`
	Source                   string         `gorm:"column:source;primaryKey"`
	Dimensions               CostDimensions `gorm:"column:dimensions;type:jsonb;not null"`
	Cost                     string         `gorm:"column:cost;not null"`
	MissingPriceRequests     int64          `gorm:"column:missing_price_requests;not null"`
	UsageUnavailableRequests int64          `gorm:"column:usage_unavailable_requests;not null"`
	UpdatedAt                time.Time      `gorm:"column:updated_at;not null"`
}

// TableName returns the table name for the CostUsage model.
func (CostUsage) TableName() string { return "cost_usages" }
