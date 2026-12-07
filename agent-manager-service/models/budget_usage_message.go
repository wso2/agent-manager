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

// GatewayMessageBudgetUsage is the type of the websocket message in which a gateway reports its
// running spend totals.
const GatewayMessageBudgetUsage = "budget.usage"

// BudgetUsageMessage is the payload of a budget.usage message: totals, not increments. Every
// gateway sharing a spend tracker reports the same totals, and a gateway sends all of them again
// when it connects. Cost is not part of it: it has its own message (cost.report).
type BudgetUsageMessage struct {
	Usages []ReportedBudgetUsage `json:"usages"`
}

// ReportedBudgetUsage is one budget limit's total in one period, as a gateway reports it. Spent is
// a decimal string in USD; PeriodStart a date, YYYY-MM-DD.
type ReportedBudgetUsage struct {
	Budget           string            `json:"budget"`
	PeriodStart      string            `json:"periodStart"`
	UsageUUID        string            `json:"usageUuid"`
	Usage            map[string]string `json:"usage"`
	Spent            string            `json:"spent"`
	UnpricedRequests int64             `json:"unpricedRequests"`
}

// ReportedCostUsage is the running total for one combination of values in one month, as a gateway
// reports it. Month is a date, YYYY-MM-DD; Cost a canonical decimal string in USD.
type ReportedCostUsage struct {
	Month                    string `json:"month"`
	CostKey                  string `json:"costKey"`
	Project                  string `json:"project"`
	Agent                    string `json:"agent"`
	APIKey                   string `json:"apiKey"`
	Environment              string `json:"environment"`
	User                     string `json:"user"`
	LLMProvider              string `json:"llmProvider"`
	Model                    string `json:"model"`
	Cost                     string `json:"cost"`
	MissingPriceRequests     int64  `json:"missingPriceRequests"`
	UsageUnavailableRequests int64  `json:"usageUnavailableRequests"`
}
