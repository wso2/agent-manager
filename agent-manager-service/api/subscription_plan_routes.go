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

package api

import (
	"github.com/wso2/agent-manager/agent-manager-service/controllers"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// registerSubscriptionPlanRoutes registers the subscription plan routes. DELETE deletes a plan nothing uses, and
// POST /subscription-plans/deprecate (the plan's id in the body) deprecates one; both under subscription_plan:delete.
func registerSubscriptionPlanRoutes(rr *middleware.RouteRegistrar, ctrl controllers.SubscriptionPlanController) {
	rr.HandleFuncWithValidationAndAuthz("GET /subscription-plans", rbac.SubscriptionPlanRead, ctrl.ListSubscriptionPlans)
	rr.HandleFuncWithValidationAndAuthz("POST /subscription-plans", rbac.SubscriptionPlanCreate, ctrl.CreateSubscriptionPlan)
	rr.HandleFuncWithValidationAndAuthz("GET /subscription-plans/{subscriptionPlanId}", rbac.SubscriptionPlanRead, ctrl.GetSubscriptionPlan)
	rr.HandleFuncWithValidationAndAuthz("PUT /subscription-plans/{subscriptionPlanId}", rbac.SubscriptionPlanUpdate, ctrl.UpdateSubscriptionPlan)
	rr.HandleFuncWithValidationAndAuthz("DELETE /subscription-plans/{subscriptionPlanId}", rbac.SubscriptionPlanDelete, ctrl.DeleteSubscriptionPlan)
	rr.HandleFuncWithValidationAndAuthz("POST /subscription-plans/deprecate", rbac.SubscriptionPlanDelete, ctrl.DeprecateSubscriptionPlan)
}
