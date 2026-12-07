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

package gwrepo

import (
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// budgetRow is a row of the budgets table: a column for each field of the Budget kind. The
// lists are JSON columns, which are read whole and never queried. What is not set is NULL; a
// budget with warnings has a list in both thresholds and channels, which may be empty.
type budgetRow struct {
	ID                uuid.UUID                  `gorm:"column:id;primaryKey"`
	OrgID             string                     `gorm:"column:org_id"`
	Name              string                     `gorm:"column:name"`
	BudgetKey         string                     `gorm:"column:budget_key"`
	Origin            string                     `gorm:"column:origin"`
	DisplayName       string                     `gorm:"column:display_name"`
	Description       *string                    `gorm:"column:description"`
	Status            string                     `gorm:"column:status"`
	LimitAmount       string                     `gorm:"column:limit_amount"`
	LimitPeriod       string                     `gorm:"column:limit_period"`
	LimitAction       string                     `gorm:"column:limit_action"`
	LimitBlockAt      *int32                     `gorm:"column:limit_block_at"`
	SplitByType       *string                    `gorm:"column:split_by_type"`
	SplitByExpression *string                    `gorm:"column:split_by_expression"`
	Filters           []gwmodels.BudgetFilter    `gorm:"column:filters;serializer:json"`
	Exemptions        []gwmodels.BudgetExemption `gorm:"column:exemptions;serializer:json"`
	Thresholds        []int32                    `gorm:"column:thresholds;serializer:json"`
	Channels          []string                   `gorm:"column:channels;serializer:json"`
	Labels            []string                   `gorm:"column:labels;serializer:json"`
	CreatedBy         string                     `gorm:"column:created_by"`
	CreatedAt         time.Time                  `gorm:"column:created_at"`
	UpdatedAt         time.Time                  `gorm:"column:updated_at"`
}

// TableName maps budgetRow to its table.
func (budgetRow) TableName() string { return "mod_ai_gateway_budgets" }

// budgetConfigColumns are the columns a budget update replaces: every field of the kind.
var budgetConfigColumns = []string{
	"display_name", "description", "status", "limit_amount", "limit_period", "limit_action",
	"limit_block_at", "split_by_type", "split_by_expression", "filters", "exemptions",
	"thresholds", "channels", "labels", "updated_at",
}

// nonNil is s, or an empty list when it is nil: a column that is not null holds [].
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func newBudgetRow(b *gwmodels.Budget) budgetRow {
	c := &b.Configuration
	r := budgetRow{
		ID: b.ID, OrgID: b.OrgID, Name: b.Name, BudgetKey: b.Key, Origin: string(b.Origin),
		DisplayName: c.DisplayName, Description: c.Description, Status: c.Status,
		LimitAmount: c.Limit.Amount, LimitPeriod: c.Limit.Period, LimitAction: c.Limit.Action,
		LimitBlockAt: c.Limit.BlockAt, SplitByType: nil, SplitByExpression: nil,
		Filters: nonNil(c.Filters), Exemptions: nonNil(c.Exemptions), Thresholds: nil, Channels: nil,
		Labels: nonNil(c.Labels), CreatedBy: b.CreatedBy, CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt,
	}
	// An empty description is not set: Oracle stores '' as NULL.
	if r.Description != nil && *r.Description == "" {
		r.Description = nil
	}
	if c.Limit.SplitBy != nil {
		r.SplitByType, r.SplitByExpression = &c.Limit.SplitBy.Type, c.Limit.SplitBy.Expression
	}
	if c.Warnings != nil {
		r.Thresholds, r.Channels = nonNil(c.Warnings.Thresholds), nonNil(c.Warnings.Channels)
	}
	return r
}

// budget is the row as the budget it stores; the organization's handle is not in it.
func (r *budgetRow) budget() gwmodels.Budget {
	c := gwmodels.BudgetConfig{
		DisplayName: r.DisplayName, Description: r.Description, Status: r.Status,
		Limit: gwmodels.BudgetLimit{
			Amount: r.LimitAmount, Period: r.LimitPeriod, Action: r.LimitAction, BlockAt: r.LimitBlockAt, SplitBy: nil,
		},
		Filters: r.Filters, Exemptions: r.Exemptions, Warnings: nil, Labels: nil,
	}
	if len(r.Labels) > 0 {
		c.Labels = r.Labels
	}
	if r.SplitByType != nil {
		c.Limit.SplitBy = &gwmodels.BudgetSplit{Type: *r.SplitByType, Expression: r.SplitByExpression}
	}
	if r.Thresholds != nil || r.Channels != nil {
		c.Warnings = &gwmodels.BudgetWarnings{Thresholds: nonNil(r.Thresholds), Channels: nonNil(r.Channels)}
	}
	return gwmodels.Budget{
		ID: r.ID, OrgID: r.OrgID, Name: r.Name, Key: r.BudgetKey, Origin: gwmodels.BudgetOrigin(r.Origin), Configuration: c,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, OrgName: "",
	}
}

func budgetsFromRows(rows []budgetRow) []gwmodels.Budget {
	out := make([]gwmodels.Budget, len(rows))
	for i := range rows {
		out[i] = rows[i].budget()
	}
	return out
}
