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

// BudgetGatewayPayload is a budget as a gateway gets it: in budget.created and budget.updated
// events and from GET /api/internal/v1/budgets. A gateway ignores one whose UpdatedAt is older
// than its stored copy. Display name, description and warnings are not part of it.
type BudgetGatewayPayload struct {
	BudgetID  string        `json:"budgetId"`
	UpdatedAt time.Time     `json:"updatedAt"`
	Budget    GatewayBudget `json:"budget"`
}

// BudgetDeletedPayload is the payload of budget.deleted.
type BudgetDeletedPayload struct {
	BudgetID string `json:"budgetId"`
}
