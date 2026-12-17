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

package services

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// SubscriptionPlanService serves the subscription plans API. The plan rules live with their SQL in
// repositories.SubscriptionPlanRepository, which the core's read API for modules (rt.Core()) shares, so a plan
// made here and one a module copies in from a developer portal follow the same rules.
type SubscriptionPlanService interface {
	List(ctx context.Context, orgID string, opts models.SubscriptionPlanListOptions) ([]*models.SubscriptionPlan, int, error)
	Get(ctx context.Context, orgID, handle string) (*models.SubscriptionPlan, error)
	Usage(ctx context.Context, p *models.SubscriptionPlan) (models.SubscriptionPlanUsage, error)
	Create(ctx context.Context, orgID, actor string, p *models.SubscriptionPlan) (*models.SubscriptionPlan, error)
	Update(ctx context.Context, orgID, handle, actor string, u *models.SubscriptionPlanUpdate) (*models.SubscriptionPlan, error)
	Deprecate(ctx context.Context, orgID, handle, actor string) (*models.SubscriptionPlan, error)
	Delete(ctx context.Context, orgID, handle, actor string) (*models.SubscriptionPlan, error)
	EnsureOrg(ctx context.Context, orgID string) error
}

// NewSubscriptionPlanService returns the plans API's service over the plan repository.
func NewSubscriptionPlanService(plans repositories.SubscriptionPlanRepository) SubscriptionPlanService {
	return plans
}
