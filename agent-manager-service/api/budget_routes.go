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

package api

import (
	"github.com/wso2/agent-manager/agent-manager-service/controllers"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/growthanalytics"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// registerBudgetRoutes registers the budget routes: costs:read reads budgets, costs:write creates,
// updates and imports them, and costs:delete deletes them.
func registerBudgetRoutes(rr *middleware.RouteRegistrar, controller controllers.BudgetController) {
	base := "/orgs/{orgName}/budgets"
	rr.HandleFuncWithValidationAndAuthz(route("GET", base), rbac.CostsRead, controller.ListBudgets)
	rr.HandleFuncWithValidationAndAuthz(route("POST", base), rbac.CostsWrite,
		growthanalytics.Track("amp.cost-management.manage-budget", actionDims("created-budget"), controller.CreateBudget))
	rr.HandleFuncWithValidationAndAuthz(route("POST", base+"/import"), rbac.CostsWrite,
		growthanalytics.Track("amp.cost-management.manage-budget", actionDims("imported-budgets"), controller.ImportBudgets))
	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/{budgetName}"), rbac.CostsRead, controller.GetBudget)
	rr.HandleFuncWithValidationAndAuthz(route("GET", base+"/{budgetName}/usage"), rbac.CostsRead, controller.GetBudgetUsage)
	rr.HandleFuncWithValidationAndAuthz(route("PUT", base+"/{budgetName}"), rbac.CostsWrite,
		growthanalytics.Track("amp.cost-management.manage-budget", actionDims("updated-budget"), controller.UpdateBudget))
	rr.HandleFuncWithValidationAndAuthz(route("DELETE", base+"/{budgetName}"), rbac.CostsDelete,
		growthanalytics.Track("amp.cost-management.manage-budget", actionDims("deleted-budget"), controller.DeleteBudget))
}
