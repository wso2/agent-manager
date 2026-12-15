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

package repositories

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// defaultPlan is one of the subscription plans a new organization starts with: a limit per minute on tool calls
// or on tokens, or none (an unlimited plan). They are named by what they limit, as MCP proxies enforce tool-call
// limits and LLM traffic token limits.
type defaultPlan struct {
	handle, name, description string
	conditionType             string // subscriptionplan.ConditionTypeToolCallCount or ...TokenCount; "" for none
	perMinute                 int
}

// DefaultSubscriptionPlans are the seven plans every new organization gets: tool-call and token limits in the ratio
// of the API Portal's default request plans (Bronze 1, Silver 2, Gold 5), and one unlimited plan.
var DefaultSubscriptionPlans = []defaultPlan{
	{"tool-calls-bronze", "Tool Calls Bronze", "Allows 100 tool calls per minute.", subscriptionplan.ConditionTypeToolCallCount, 100},
	{"tool-calls-silver", "Tool Calls Silver", "Allows 200 tool calls per minute.", subscriptionplan.ConditionTypeToolCallCount, 200},
	{"tool-calls-gold", "Tool Calls Gold", "Allows 500 tool calls per minute.", subscriptionplan.ConditionTypeToolCallCount, 500},
	{"tokens-bronze", "Tokens Bronze", "Allows 10000 tokens per minute.", subscriptionplan.ConditionTypeTokenCount, 10000},
	{"tokens-silver", "Tokens Silver", "Allows 20000 tokens per minute.", subscriptionplan.ConditionTypeTokenCount, 20000},
	{"tokens-gold", "Tokens Gold", "Allows 50000 tokens per minute.", subscriptionplan.ConditionTypeTokenCount, 50000},
	{"tool-calls-and-tokens-unlimited", "Unlimited", "Allows unlimited tool calls and tokens.", "", 0},
}

// plan is the default plan as a stored plan made here, active, with no creator.
func (d defaultPlan) plan() (*models.SubscriptionPlan, error) {
	p := &models.SubscriptionPlan{
		Handle: d.handle, Name: d.name, Description: d.description,
		Status: subscriptionplan.StatusActive, Conditions: []subscriptionplan.Condition{},
	}
	if d.conditionType == "" {
		return p, nil
	}
	params, err := json.Marshal(subscriptionplan.Limits{
		Limits:   []subscriptionplan.Window{{Count: d.perMinute, TimeAmount: 1, TimeUnit: "MINUTE"}},
		OnExceed: subscriptionplan.OnExceedReject,
	})
	if err != nil {
		return nil, err
	}
	p.Conditions = []subscriptionplan.Condition{{Type: d.conditionType, Params: params}}
	return p, nil
}

// createDefaultSubscriptionPlans creates the default plans of a new organization in tx, the transaction that creates
// the organization. Existing organizations never get them. It runs in a savepoint: plans that can't be created are
// logged and the organization is created without them, as an organization comes into being on any request.
func createDefaultSubscriptionPlans(ctx context.Context, tx *gorm.DB, orgID string) {
	err := tx.Transaction(func(sp *gorm.DB) error {
		plans := NewSubscriptionPlanRepo(sp)
		for _, d := range DefaultSubscriptionPlans {
			p, err := d.plan()
			if err != nil {
				return err
			}
			if _, err := plans.Create(ctx, orgID, "", p); err != nil {
				return fmt.Errorf("create default plan %s: %w", d.handle, err)
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "creating a new organization's default subscription plans failed; created without them",
			"orgId", orgID, "error", err)
	}
}
