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

package tools

import (
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// Returns the test specs for the subscription plan tools.
// New tools added to subscription_plans.go must have a spec here — registration_test.go fails the build otherwise.
func subscriptionPlanToolSpecs() []toolTestSpec {
	return []toolTestSpec{
		{
			name:                "list_subscription_plans",
			toolset:             "subscription_plan",
			permissions:         []rbac.Permission{rbac.SubscriptionPlanRead},
			action:              audit.Action("subscription_plan:read"),
			descriptionKeywords: []string{"list", "subscription plan"},
			descriptionMinLen:   20,
			optionalParams:      []string{"search", "status", "limit", "offset"},
			testArgs:            map[string]any{"search": " gol ", "status": "active", "limit": 5, "offset": 2},
			expectedMethod:      "ListSubscriptionPlans",
			validateCall: func(t *testing.T, args []interface{}) {
				opts, ok := args[1].(models.SubscriptionPlanListOptions)
				if !ok {
					t.Fatalf("args[1] is %T", args[1])
				}
				want := models.SubscriptionPlanListOptions{Limit: 5, Offset: 2, Search: "gol", Status: "ACTIVE"}
				if args[0] != testOrgName || opts != want {
					t.Errorf("got %v %+v, want %q %+v", args[0], opts, testOrgName, want)
				}
			},
		},
		{
			name:                "get_subscription_plan",
			toolset:             "subscription_plan",
			permissions:         []rbac.Permission{rbac.SubscriptionPlanRead},
			action:              audit.Action("subscription_plan:read"),
			descriptionKeywords: []string{"subscription plan", "conditions"},
			descriptionMinLen:   20,
			requiredParams:      []string{"plan_id"},
			testArgs:            map[string]any{"plan_id": testPlanID},
			expectedMethod:      "GetSubscriptionPlan",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testPlanID {
					t.Errorf("got %v, want [%q %q]", args, testOrgName, testPlanID)
				}
			},
		},
	}
}

func TestSubscriptionPlanToolsResults(t *testing.T) {
	text, isErr := callTool(t, "list_subscription_plans", map[string]any{})
	if isErr || !strings.Contains(text, `"id":"gold"`) || !strings.Contains(text, `"total":1`) {
		t.Errorf("list_subscription_plans: %s", text)
	}
	text, isErr = callTool(t, "get_subscription_plan", map[string]any{"plan_id": testPlanID})
	if isErr {
		t.Fatalf("get_subscription_plan: %s", text)
	}
	for _, want := range []string{`"mcp_proxies":2`, `"subscriptions":5`, `"type":"request-count"`, `"status":"ACTIVE"`} {
		if !strings.Contains(text, want) {
			t.Errorf("get_subscription_plan lacks %s: %s", want, text)
		}
	}
}

func TestSubscriptionPlanToolsErrors(t *testing.T) {
	text, isErr := callTool(t, "get_subscription_plan", map[string]any{"plan_id": "missing"})
	if !isErr || !strings.Contains(text, "list_subscription_plans") {
		t.Errorf("unknown plan: %s", text)
	}
	text, isErr = callTool(t, "get_subscription_plan", map[string]any{"plan_id": "  "})
	if !isErr || !strings.Contains(text, "plan_id is required") {
		t.Errorf("blank plan id: %s", text)
	}
	text, isErr = callTool(t, "list_subscription_plans", map[string]any{"status": "RETIRED"})
	if !isErr {
		t.Errorf("an unknown status was accepted: %s", text)
	}
	text, isErr = callTool(t, "list_subscription_plans", map[string]any{"limit": 0})
	if !isErr || !strings.Contains(text, "limit") {
		t.Errorf("limit 0: %s", text)
	}
}

// The subscription plan tools are left out when no subscription plan service is wired.
func TestSubscriptionPlanToolsNeedTheirToolset(t *testing.T) {
	toolsets := allToolsets(NewMockToolsetHandler())
	toolsets.SubscriptionPlanToolset = nil
	session := setupTestServerWithToolsets(t, toolsets)
	text, isErr := callToolOn(t, session, "list_subscription_plans", map[string]any{})
	if !isErr {
		t.Errorf("list_subscription_plans ran without a toolset: %s", text)
	}
}
