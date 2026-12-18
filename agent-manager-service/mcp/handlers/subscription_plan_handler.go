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

package handlers

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// SubscriptionPlanHandler bridges the MCP subscription plan tools to the subscription plan service.
type SubscriptionPlanHandler struct {
	plans services.SubscriptionPlanService
}

func NewSubscriptionPlanHandler(plans services.SubscriptionPlanService) *SubscriptionPlanHandler {
	return &SubscriptionPlanHandler{plans: plans}
}

// ListSubscriptionPlans makes sure the organization exists first, as the REST route does.
func (h *SubscriptionPlanHandler) ListSubscriptionPlans(ctx context.Context, ouID string, opts models.SubscriptionPlanListOptions) ([]*models.SubscriptionPlan, int, error) {
	if err := h.plans.EnsureOrg(ctx, ouID); err != nil {
		return nil, 0, err
	}
	return h.plans.List(ctx, ouID, opts)
}

// GetSubscriptionPlan is the plan with its usage, as the REST route returns it.
func (h *SubscriptionPlanHandler) GetSubscriptionPlan(ctx context.Context, ouID, handle string) (*models.SubscriptionPlan, *models.SubscriptionPlanUsage, error) {
	if err := h.plans.EnsureOrg(ctx, ouID); err != nil {
		return nil, nil, err
	}
	p, err := h.plans.Get(ctx, ouID, handle)
	if err != nil {
		return nil, nil, err
	}
	usage, err := h.plans.Usage(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	return p, &usage, nil
}
