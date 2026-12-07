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

package repositories

import (
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// budgetRow is a row of the budgets table: a column for each field of the Budget kind. The limit
// and the lists are jsonb columns. A budget without warnings has NULL thresholds and channels; one with
// warnings has a list in both, which may be empty.
type budgetRow struct {
	ID          uuid.UUID                `gorm:"column:id;primaryKey"`
	OUID        string                   `gorm:"column:ou_id;not null"`
	Name        string                   `gorm:"column:name;not null"`
	BudgetKey   string                   `gorm:"column:budget_key;not null"`
	Origin      string                   `gorm:"column:origin;not null"`
	DisplayName string                   `gorm:"column:display_name;not null"`
	Description *string                  `gorm:"column:description"`
	Status      string                   `gorm:"column:status;not null"`
	LimitConfig models.BudgetLimit       `gorm:"column:limit_config;type:jsonb;serializer:json;not null"`
	Filters     []models.BudgetFilter    `gorm:"column:filters;type:jsonb;serializer:json;not null"`
	Exemptions  []models.BudgetExemption `gorm:"column:exemptions;type:jsonb;serializer:json;not null"`
	Thresholds  []int32                  `gorm:"column:thresholds;type:jsonb;serializer:json"`
	Channels    []string                 `gorm:"column:channels;type:jsonb;serializer:json"`
	Labels      []string                 `gorm:"column:labels;type:jsonb;serializer:json;not null"`
	CreatedBy   string                   `gorm:"column:created_by"`
	CreatedAt   time.Time                `gorm:"column:created_at;not null"`
	UpdatedAt   time.Time                `gorm:"column:updated_at;not null"`
}

// TableName returns the table name for the budgetRow model.
func (budgetRow) TableName() string { return "budgets" }

// budgetConfigColumns are the columns a budget update replaces: every field of the kind. The key is
// not one of them: it is written when the budget is created and never changes.
var budgetConfigColumns = []string{
	"display_name", "description", "status", "limit_config", "filters", "exemptions",
	"thresholds", "channels", "labels", "updated_at",
}

// nonNil is s, or an empty list when it is nil: a not null jsonb column holds [], never null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func newBudgetRow(b *models.Budget) budgetRow {
	c := &b.Configuration
	r := budgetRow{
		ID: b.ID, OUID: b.OUID, Name: b.Name, BudgetKey: b.Key, Origin: string(b.Origin),
		DisplayName: c.DisplayName, Description: c.Description, Status: c.Status,
		LimitConfig: c.Limit,
		Filters:     nonNil(c.Filters), Exemptions: nonNil(c.Exemptions), Labels: nonNil(c.Labels),
		CreatedBy: b.CreatedBy, CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt,
	}
	if c.Warnings != nil {
		r.Thresholds, r.Channels = nonNil(c.Warnings.Thresholds), nonNil(c.Warnings.Channels)
	}
	return r
}

func (r *budgetRow) budget() models.Budget {
	c := models.BudgetConfig{
		DisplayName: r.DisplayName, Description: r.Description, Status: r.Status,
		Limit:   r.LimitConfig,
		Filters: r.Filters, Exemptions: r.Exemptions, Labels: r.Labels,
	}
	if r.Thresholds != nil || r.Channels != nil {
		c.Warnings = &models.BudgetWarnings{Thresholds: nonNil(r.Thresholds), Channels: nonNil(r.Channels)}
	}
	return models.Budget{
		ID: r.ID, OUID: r.OUID, Name: r.Name, Key: r.BudgetKey, Origin: models.BudgetOrigin(r.Origin), Configuration: c,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func budgetsFromRows(rows []budgetRow) []models.Budget {
	out := make([]models.Budget, len(rows))
	for i := range rows {
		out[i] = rows[i].budget()
	}
	return out
}
