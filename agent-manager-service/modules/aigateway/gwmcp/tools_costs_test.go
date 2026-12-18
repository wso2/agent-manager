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

package gwmcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

const testBudgetName = "team-budget"

func testBudget(name string) apiv1.Budget {
	return apiv1.Budget{
		ApiVersion: "ai-control-plane.choreolabs.com/v1", Kind: "Budget",
		Metadata: apiv1.BudgetMetadata{Name: name},
		Spec:     apiv1.BudgetSpec{Limit: apiv1.BudgetLimit{Amount: "100.00", Period: "monthly", Action: "block"}},
	}
}

const testBudgetJSON = `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"Budget","metadata":{"name":"team-budget"},` +
	`"spec":{"limit":{"amount":"100.00","period":"monthly","action":"block"}},"status":{"createdBy":"someone"}}`

func (m *MockToolsetHandler) Costs(_ context.Context, ouID, groupBy string, filters []string) (*apiv1.CostReport, error) {
	m.recordCall("Costs", ouID, groupBy, filters)
	return &apiv1.CostReport{CostByGroup: []apiv1.CostByGroup{{Cost: "12.50"}}}, nil
}

func (m *MockToolsetHandler) ListBudgets(
	_ context.Context, ouID string, filters, labels []string, search, status string, limit, offset int32,
) (*apiv1.BudgetListResponse, error) {
	m.recordCall("ListBudgets", ouID, filters, labels, search, status, limit, offset)
	return &apiv1.BudgetListResponse{Budgets: []apiv1.Budget{testBudget(testBudgetName)}, Total: 1, Limit: 20}, nil
}

func (m *MockToolsetHandler) GetBudget(_ context.Context, ouID, name string) (*apiv1.Budget, error) {
	m.recordCall("GetBudget", ouID, name)
	if name != testBudgetName {
		return nil, &gwsvc.BudgetError{Code: gwerr.ErrCodeBudgetNotFound, Message: "Budget not found"}
	}
	b := testBudget(name)
	return &b, nil
}

func (m *MockToolsetHandler) BudgetUsage(_ context.Context, ouID, name string, limit, offset int32) (*apiv1.BudgetUsageListResponse, error) {
	m.recordCall("BudgetUsage", ouID, name, limit, offset)
	return &apiv1.BudgetUsageListResponse{Usages: []apiv1.BudgetUsageEntry{{Spent: "3.00"}}, Total: 1}, nil
}

func (m *MockToolsetHandler) CreateBudget(_ context.Context, ouID string, budget apiv1.Budget) (*apiv1.Budget, error) {
	m.recordCall("CreateBudget", ouID, budget)
	if budget.Spec.Limit.Amount == "0" {
		return nil, &gwsvc.BudgetError{Code: "VALIDATION", Message: "Amount must be above zero", Field: "spec.limit.amount"}
	}
	return &budget, nil
}

func (m *MockToolsetHandler) UpdateBudget(_ context.Context, ouID, name string, budget apiv1.Budget) (*apiv1.Budget, error) {
	m.recordCall("UpdateBudget", ouID, name, budget)
	return &budget, nil
}

func (m *MockToolsetHandler) DeleteBudget(_ context.Context, ouID, name string) error {
	m.recordCall("DeleteBudget", ouID, name)
	return nil
}

func (m *MockToolsetHandler) ModelPrices(_ context.Context, ouID string, q gwsvc.PricingQuery) (*apiv1.ModelPriceList, error) {
	m.recordCall("ModelPrices", ouID, q)
	return &apiv1.ModelPriceList{Models: []apiv1.ModelPrice{{Model: "gpt-4o"}}, Total: 1}, nil
}

// Returns the test specs for tools registered by registerCostTools.
func costToolSpecs() []toolTestSpec {
	return []toolTestSpec{
		{
			name: "get_costs", toolset: "cost", permissions: []rbac.Permission{gwperm.CostRead},
			descriptionKeywords: []string{"spend", "usd"}, descriptionMinLen: 40, optionalParams: []string{"group_by", "filters"},
			testArgs:       map[string]any{"group_by": "agent", "filters": []any{"project:finance"}},
			expectedMethod: "Costs",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != "agent" || strings.Join(args[2].([]string), ",") != "project:finance" {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "list_budgets", toolset: "cost", permissions: []rbac.Permission{gwperm.CostRead},
			descriptionKeywords: []string{"budget"}, descriptionMinLen: 40,
			optionalParams: []string{"filters", "labels", "search", "status", "limit", "offset"},
			testArgs:       map[string]any{"status": "active", "limit": 5},
			expectedMethod: "ListBudgets",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[4] != "active" || args[5] != int32(5) || args[6] != int32(0) {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "get_budget", toolset: "cost", permissions: []rbac.Permission{gwperm.CostRead},
			descriptionKeywords: []string{"budget"}, descriptionMinLen: 40, requiredParams: []string{"name"},
			testArgs: map[string]any{"name": testBudgetName}, expectedMethod: "GetBudget",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[1] != testBudgetName {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "get_budget_usage", toolset: "cost", permissions: []rbac.Permission{gwperm.CostRead},
			descriptionKeywords: []string{"spend"}, descriptionMinLen: 40, requiredParams: []string{"name"},
			optionalParams: []string{"limit", "offset"},
			testArgs:       map[string]any{"name": testBudgetName}, expectedMethod: "BudgetUsage",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[1] != testBudgetName || args[2] != int32(0) {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "create_budget", toolset: "cost", permissions: []rbac.Permission{gwperm.BudgetCreate},
			descriptionKeywords: []string{"budget"}, descriptionMinLen: 40, requiredParams: []string{"budget"},
			testArgs:       map[string]any{"budget": rawJSON(testBudgetJSON)},
			expectedMethod: "CreateBudget",
			validateCall: func(t *testing.T, args []interface{}) {
				b := args[1].(apiv1.Budget)
				// The server-set status is dropped, as the REST create drops it.
				if b.Metadata.Name != testBudgetName || b.Spec.Limit.Amount != "100.00" || b.Status != nil {
					t.Errorf("budget: got %+v", b)
				}
			},
		},
		{
			name: "update_budget", toolset: "cost", permissions: []rbac.Permission{gwperm.BudgetUpdate},
			descriptionKeywords: []string{"budget", "whole document"}, descriptionMinLen: 40, requiredParams: []string{"name", "budget"},
			testArgs:       map[string]any{"name": testBudgetName, "budget": rawJSON(testBudgetJSON)},
			expectedMethod: "UpdateBudget",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[1] != testBudgetName || args[2].(apiv1.Budget).Status != nil {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "delete_budget", toolset: "cost", permissions: []rbac.Permission{gwperm.BudgetDelete},
			descriptionKeywords: []string{"cannot be undone"}, descriptionMinLen: 40, requiredParams: []string{"name"},
			testArgs: map[string]any{"name": testBudgetName}, expectedMethod: "DeleteBudget",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[1] != testBudgetName {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "list_model_prices", toolset: "cost", permissions: []rbac.Permission{gwperm.CostRead},
			descriptionKeywords: []string{"price"}, descriptionMinLen: 40,
			optionalParams: []string{"search", "provider", "sort", "limit", "offset"},
			testArgs:       map[string]any{"provider": "openai", "sort": "model", "limit": 10},
			expectedMethod: "ModelPrices",
			validateCall: func(t *testing.T, args []interface{}) {
				q := args[1].(gwsvc.PricingQuery)
				if q.Provider != "openai" || q.Sort != "model" || q.Limit != 10 {
					t.Errorf("query: got %+v", q)
				}
			},
		},
	}
}

// rawJSON is a tool argument given as a JSON object.
func rawJSON(s string) map[string]any {
	var v map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		panic(err)
	}
	return v
}

func TestCostToolsAuditActions(t *testing.T) {
	session, _ := setupTestServer(t)
	for name, want := range map[string]string{
		"create_budget": "budget:create", "update_budget": "budget:update", "delete_budget": "budget:delete",
	} {
		if got := session.tools[name].opts.AuditAction; got != want {
			t.Errorf("%s: audit action %q, want %q", name, got, want)
		}
	}
}

// The cost tools follow the cost routes: with cost management off there are none.
func TestCostToolsAbsentWhenCostManagementIsOff(t *testing.T) {
	mock := NewMockToolsetHandler()
	s := setupTestServerWithToolsets(t, &Tools{Gateways: mock})
	for _, name := range []string{"get_costs", "list_budgets", "create_budget", "list_model_prices"} {
		if _, ok := s.tools[name]; ok {
			t.Errorf("%s registered without the cost toolset", name)
		}
	}
}

func TestCostToolsValidateAndMapErrors(t *testing.T) {
	s, mock := setupTestServer(t)
	unknownField := rawJSON(testBudgetJSON)
	unknownField["extra"] = true
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"create_budget", map[string]any{"budget": unknownField}, "budget is invalid"},
		{"create_budget", map[string]any{}, "budget is required"},
		{"update_budget", map[string]any{"name": " ", "budget": rawJSON(testBudgetJSON)}, "name is required"},
		{"get_budget", map[string]any{"name": "nope"}, "budget not found. Call list_budgets"},
		{"list_budgets", map[string]any{"limit": 0}, "limit must be at least 1"},
		{"list_budgets", map[string]any{"labels": []any{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}}, "labels: at most"},
		{"list_model_prices", map[string]any{"sort": "price"}, "sort must be model or provider"},
		{"list_model_prices", map[string]any{"limit": 201}, "limit must be between 1 and 200"},
	} {
		if msg := mustFail(t, s, tc.tool, tc.args); !strings.Contains(msg, tc.want) {
			t.Errorf("%s: got %q, want it to contain %q", tc.tool, msg, tc.want)
		}
	}
	if len(mock.calls["CreateBudget"])+len(mock.calls["UpdateBudget"])+len(mock.calls["ModelPrices"]) != 0 {
		t.Errorf("a refused call reached the service: %v", mock.calls)
	}
	zero := rawJSON(testBudgetJSON)
	zero["spec"].(map[string]any)["limit"].(map[string]any)["amount"] = "0"
	if msg := mustFail(t, s, "create_budget", map[string]any{"budget": zero}); !strings.Contains(msg, "(field spec.limit.amount)") {
		t.Errorf("a budget refusal does not name its field: %q", msg)
	}
}
