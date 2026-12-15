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

package aihub

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/subplanv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// Gateway sync, as the gateways expect it from any control plane, through planSource (the
// "subscription.plans/v1" capability). Plans are subscribed to in the developer portal, so a plan reaches the
// gateways with its subscriptions: the AI Gateway pushes each subscription change, after its plan, once it is
// committed (it subscribes to subplanv1.SubscriptionChanged), and a gateway that connects
// pulls the subscriptions and the plans they are on.

// gatewayUnits are the throttle units a gateway takes for its single limit.
var gatewayUnits = map[string]bool{"MINUTE": true, "HOUR": true, "DAY": true, "MONTH": true}

// planSource lists an organization's plans, which the core keeps, and the subscriptions to them for its gateways.
type planSource struct {
	plans         corePlans
	subscriptions *subscriptionService
}

// GetPlan reads one plan by its ID, for the push of a subscription's plan before the subscription.
func (s planSource) GetPlan(ctx context.Context, orgID, planID string) (subplanv1.Plan, bool, error) {
	p, err := s.plans.getByID(ctx, orgID, planID)
	if errors.Is(err, errPlanNotFound) {
		return subplanv1.Plan{}, false, nil
	}
	if err != nil {
		return subplanv1.Plan{}, false, err
	}
	return gatewayPlan(p.ID, p.Handle, p.DisplayName, p.Status, planConditions(p), p), true, nil
}

// ListSubscriptions lists the subscriptions to an artifact, with their keys, for gateways.
func (s planSource) ListSubscriptions(ctx context.Context, orgID, kind, handle string) ([]subplanv1.Subscription, error) {
	return s.subscriptions.list(ctx, orgID, kind, handle)
}

// SubscribedPlanIDs lists the plans a subscription to one of the artifacts is on, without their keys.
func (s planSource) SubscribedPlanIDs(ctx context.Context, orgID, kind string, handles []string) ([]string, error) {
	return s.subscriptions.planIDs(ctx, orgID, kind, handles)
}

// GetSubscription reads one subscription, with its key.
func (s planSource) GetSubscription(ctx context.Context, orgID, id string) (subplanv1.Subscription, bool, error) {
	return s.subscriptions.get(ctx, orgID, id)
}

// ListPlans lists every plan of the organization, deprecated ones included.
func (s planSource) ListPlans(ctx context.Context, orgID string) ([]subplanv1.Plan, error) {
	plans, err := s.plans.list(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]subplanv1.Plan, 0, len(plans))
	for i := range plans {
		p := &plans[i]
		out = append(out, gatewayPlan(p.ID, p.Handle, p.DisplayName, p.Status, planConditions(p), p))
	}
	return out, nil
}

// gatewayPlan is a plan as gateways see it. full carries the dates when the caller has the stored plan.
func gatewayPlan(id, handle, name, status string, conditions []subscriptionplan.Condition, full *modkit.SubscriptionPlan) subplanv1.Plan {
	out := subplanv1.Plan{ID: id, Handle: handle, Name: name, Status: status, StopOnQuotaReach: true}
	for _, c := range conditions {
		out.Conditions = append(out.Conditions, subplanv1.Condition{ID: c.ID, Type: c.Type, Params: c.Params})
	}
	if count, unit, stop, ok := throttleLimit(conditions); ok {
		out.ThrottleLimitCount, out.ThrottleLimitUnit, out.StopOnQuotaReach = &count, unit, stop
	}
	if full != nil {
		out.ExpiryTime, out.CreatedAt, out.UpdatedAt = full.ExpiryTime, full.CreatedAt, full.UpdatedAt
		out.Deprecated = full.DeprecatedAt != nil
	}
	return out
}

// throttleLimit is the single limit of a gateway that reads only that: the first window of the request-count
// condition that lasts one unit the gateway knows. stop is false when the condition lets requests through.
func throttleLimit(conditions []subscriptionplan.Condition) (count int, unit string, stop bool, ok bool) {
	for _, c := range conditions {
		if c.Type != subscriptionplan.ConditionTypeRequestCount {
			continue
		}
		var params subscriptionplan.Limits
		if err := json.Unmarshal(c.Params, &params); err != nil {
			return 0, "", false, false
		}
		for _, w := range params.Limits {
			u := strings.ToUpper(w.TimeUnit)
			if (w.TimeAmount == 0 || w.TimeAmount == 1) && gatewayUnits[u] && w.Count > 0 {
				return w.Count, u, params.OnExceed != subscriptionplan.OnExceedAllow, true
			}
		}
		return 0, "", false, false
	}
	return 0, "", false, false
}
