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

package gwctl

import (
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// DisabledCost stands in for the budget, cost and price controllers while COST_MANAGEMENT_ENABLED
// is false: every route answers 404.
type DisabledCost struct{}

func notEnabled(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteErrorResponse(w, http.StatusNotFound, "Cost management is not enabled")
}

func (DisabledCost) CreateBudget(w http.ResponseWriter, r *http.Request)   { notEnabled(w, r) }
func (DisabledCost) ImportBudgets(w http.ResponseWriter, r *http.Request)  { notEnabled(w, r) }
func (DisabledCost) ListBudgets(w http.ResponseWriter, r *http.Request)    { notEnabled(w, r) }
func (DisabledCost) GetBudget(w http.ResponseWriter, r *http.Request)      { notEnabled(w, r) }
func (DisabledCost) GetBudgetUsage(w http.ResponseWriter, r *http.Request) { notEnabled(w, r) }
func (DisabledCost) UpdateBudget(w http.ResponseWriter, r *http.Request)   { notEnabled(w, r) }
func (DisabledCost) DeleteBudget(w http.ResponseWriter, r *http.Request)   { notEnabled(w, r) }
func (DisabledCost) GetCosts(w http.ResponseWriter, r *http.Request)       { notEnabled(w, r) }
func (DisabledCost) GetPricing(w http.ResponseWriter, r *http.Request)     { notEnabled(w, r) }
