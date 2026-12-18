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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// The limits of the REST pricing query.
const (
	pricingMaxSearch   = 255
	pricingMaxProvider = 64
	pricingMaxLimit    = 200
)

// The REST budget routes record these actions; reads go unrecorded under ai_gateway:cost:read.
var (
	budgetCreateAction = auditAction("budget:create")
	budgetUpdateAction = auditAction("budget:update")
	budgetDeleteAction = auditAction("budget:delete")
)

type getCostsInput struct {
	GroupBy string   `json:"group_by,omitempty"`
	Filters []string `json:"filters,omitempty"`
}

type listBudgetsInput struct {
	Filters []string `json:"filters,omitempty"`
	Labels  []string `json:"labels,omitempty"`
	Search  string   `json:"search,omitempty"`
	Status  string   `json:"status,omitempty"`
	Limit   *int     `json:"limit,omitempty"`
	Offset  *int     `json:"offset,omitempty"`
}

type budgetRefInput struct {
	Name string `json:"name"`
}

type budgetUsageInput struct {
	Name   string `json:"name"`
	Limit  *int   `json:"limit,omitempty"`
	Offset *int   `json:"offset,omitempty"`
}

type createBudgetInput struct {
	Budget json.RawMessage `json:"budget"`
}

type updateBudgetInput struct {
	Name   string          `json:"name"`
	Budget json.RawMessage `json:"budget"`
}

type listModelPricesInput struct {
	Search   string `json:"search,omitempty"`
	Provider string `json:"provider,omitempty"`
	Sort     string `json:"sort,omitempty"`
	Limit    *int   `json:"limit,omitempty"`
	Offset   *int   `json:"offset,omitempty"`
}

// budgetSummary is a budget in a list: what it limits and how far this period has got.
type budgetSummary struct {
	Name          string                     `json:"name"`
	DisplayName   string                     `json:"display_name,omitempty"`
	Status        string                     `json:"status,omitempty"`
	Labels        []string                   `json:"labels,omitempty"`
	Limit         apiv1.BudgetLimit          `json:"limit"`
	Filters       []apiv1.BudgetFilter       `json:"filters,omitempty"`
	CurrentPeriod *apiv1.BudgetCurrentPeriod `json:"current_period,omitempty"`
}

type listBudgetsOutput struct {
	Budgets []budgetSummary `json:"budgets"`
	Count   int             `json:"count"`
	Total   int32           `json:"total"`
	Limit   int32           `json:"limit"`
	Offset  int32           `json:"offset"`
}

type deleteBudgetOutput struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

func budgetDocumentProperty(verb string) map[string]any {
	return map[string]any{
		"type": "object",
		"description": "Required. The Budget document to " + verb + ", as the REST API takes it: " +
			`{"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "Budget", "metadata": {"name": ..., "labels": [...]}, ` +
			`"spec": {"displayName": ..., "description": ..., "status": "active"|"inactive", "limit": {"amount": "100.00", "period": "monthly", "action": "block"|"allow", "blockAt": 100, "splitBy": ...}, ` +
			`"filters": [{"type": "project"|"agent"|"apiKey"|"llmProvider"|"model"|"attribute", "id": ...}], "exemptions": [...], "warnings": {...}}}. ` +
			"Unknown fields are refused. get_budget returns a budget in this shape.",
	}
}

// registerCostTools registers the cost, budget and model price tools, served only while cost management is on.
func (t *Tools) registerCostTools(reg Registrar) {
	addTool(reg, toolDef{
		Name: "get_costs",
		Description: "Get your organization's LLM spend in USD for the last 3 months, per month, grouped by project, agent, LLM provider, organization, API key, user or model. " +
			"Requests with no known price are counted as unpriced.",
		InputSchema: createSchema(map[string]any{
			"group_by": stringProperty("Optional. What to group the spend by: project, agent, llmProvider, organization, apiKey, user or model."),
			"filters": arrayProperty("Optional. Filters of the form type:value, e.g. project:finance or model:gpt-4o; the same type repeated matches either value.",
				map[string]any{"type": "string"}),
		}, nil),
	}, "", getCosts(t), gwperm.CostRead)

	addTool(reg, toolDef{
		Name:        "list_budgets",
		Description: "List your organization's LLM spend budgets: limit, period, action, filters and this period's spend. Use `name` with get_budget and get_budget_usage.",
		InputSchema: createSchema(map[string]any{
			"filters": arrayProperty("Optional. Only budgets with these filters, as type:value (e.g. project:finance).", map[string]any{"type": "string"}),
			"labels":  arrayProperty(fmt.Sprintf("Optional. Only budgets with all these labels; at most %d.", gwsvc.MaxBudgetLabels), map[string]any{"type": "string"}),
			"search":  stringProperty("Optional. Text to match in the budget's name or display name."),
			"status":  stringProperty("Optional. active or inactive."),
			"limit":   intProperty("Optional. Page size, from 1. Defaults to the service's page size."),
			"offset":  intProperty("Optional. Number of budgets to skip. Default 0."),
		}, nil),
	}, "", listBudgets(t), gwperm.CostRead)

	addTool(reg, toolDef{
		Name:        "get_budget",
		Description: "Get one budget by `name` from list_budgets: the whole document, which create_budget and update_budget take, and this period's spend.",
		InputSchema: createSchema(map[string]any{"name": stringProperty("Required. Budget `name` from list_budgets.")}, []string{"name"}),
	}, "", getBudget(t), gwperm.CostRead)

	addTool(reg, toolDef{
		Name:        "get_budget_usage",
		Description: "Get a budget's spend this period per allocation (for a split budget, per project, agent, API key or user), highest first.",
		InputSchema: createSchema(map[string]any{
			"name":   stringProperty("Required. Budget `name` from list_budgets."),
			"limit":  intProperty("Optional. Page size, from 1. Defaults to the service's page size."),
			"offset": intProperty("Optional. Number of entries to skip. Default 0."),
		}, []string{"name"}),
	}, "", getBudgetUsage(t), gwperm.CostRead)

	addTool(reg, toolDef{
		Name:        "create_budget",
		Description: "Create an LLM spend budget for your organization. Call get_budget on an existing budget to see the document's shape.",
		InputSchema: createSchema(map[string]any{"budget": budgetDocumentProperty("create")}, []string{"budget"}),
	}, budgetCreateAction, createBudget(t), gwperm.BudgetCreate)

	addTool(reg, toolDef{
		Name: "update_budget",
		Description: "Replace a budget with a new document: get_budget, change what you need, and pass the whole document. The name, budget key and filters are fixed after creation. " +
			"Fields left out are cleared.",
		InputSchema: createSchema(map[string]any{
			"name":   stringProperty("Required. Budget `name` from list_budgets."),
			"budget": budgetDocumentProperty("store"),
		}, []string{"name", "budget"}),
	}, budgetUpdateAction, updateBudget(t), gwperm.BudgetUpdate)

	addTool(reg, toolDef{
		Name:        "delete_budget",
		Description: "Delete a budget: its limit is no longer enforced and its spend history is dropped. This cannot be undone.",
		InputSchema: createSchema(map[string]any{"name": stringProperty("Required. Budget `name` from list_budgets.")}, []string{"name"}),
		Destructive: true,
	}, budgetDeleteAction, deleteBudget(t), gwperm.BudgetDelete)

	addTool(reg, toolDef{
		Name:        "list_model_prices",
		Description: "List the model prices used to cost LLM requests, in USD per million input, output and cached input tokens.",
		InputSchema: createSchema(map[string]any{
			"search":   stringProperty(fmt.Sprintf("Optional. Text to match in the model name; at most %d characters.", pricingMaxSearch)),
			"provider": stringProperty(fmt.Sprintf("Optional. Only this model provider's prices, e.g. openai; at most %d characters.", pricingMaxProvider)),
			"sort":     stringProperty("Optional. model or provider."),
			"limit":    intProperty(fmt.Sprintf("Optional. Page size, 1 to %d.", pricingMaxLimit)),
			"offset":   intProperty("Optional. Number of models to skip. Default 0."),
		}, nil),
	}, "", listModelPrices(t), gwperm.CostRead)
}

func getCosts(t *Tools) func(context.Context, getCostsInput) (any, error) {
	return func(ctx context.Context, in getCostsInput) (any, error) {
		resp, err := t.Costs.Costs(ctx, modkit.OrgID(ctx), strings.TrimSpace(in.GroupBy), in.Filters)
		if err != nil {
			return nil, wrapToolError("get_costs", err)
		}
		return resp, nil
	}
}

// budgetPage reads an optional page as the REST budget routes do: 0 when absent, which is the service's default.
func budgetPage(limitIn, offsetIn *int) (int32, int32, error) {
	var limit, offset int32
	if limitIn != nil {
		if *limitIn < 1 || *limitIn > math.MaxInt32 {
			return 0, 0, errors.New("limit must be at least 1")
		}
		limit = int32(*limitIn)
	}
	if offsetIn != nil {
		if *offsetIn < 0 || *offsetIn > math.MaxInt32 {
			return 0, 0, errors.New("offset must not be negative")
		}
		offset = int32(*offsetIn)
	}
	return limit, offset, nil
}

func listBudgets(t *Tools) func(context.Context, listBudgetsInput) (any, error) {
	return func(ctx context.Context, in listBudgetsInput) (any, error) {
		const toolName = "list_budgets"
		limit, offset, err := budgetPage(in.Limit, in.Offset)
		if err != nil {
			return nil, err
		}
		// A budget has at most MaxBudgetLabels labels, so more can never match.
		if len(in.Labels) > gwsvc.MaxBudgetLabels {
			return nil, fmt.Errorf("labels: at most %d", gwsvc.MaxBudgetLabels)
		}
		resp, err := t.Costs.ListBudgets(ctx, modkit.OrgID(ctx), in.Filters, in.Labels, in.Search, in.Status, limit, offset)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		if resp == nil {
			return nil, fmt.Errorf("%s: budget service returned an empty response", toolName)
		}
		out := listBudgetsOutput{Budgets: make([]budgetSummary, 0, len(resp.Budgets)), Total: resp.Total, Limit: resp.Limit, Offset: resp.Offset}
		for _, b := range resp.Budgets {
			out.Budgets = append(out.Budgets, toBudgetSummary(b))
		}
		out.Count = len(out.Budgets)
		return out, nil
	}
}

func toBudgetSummary(b apiv1.Budget) budgetSummary {
	s := budgetSummary{
		Name: b.Metadata.Name, DisplayName: deref(b.Spec.DisplayName), Status: deref(b.Spec.Status),
		Labels: b.Metadata.Labels, Limit: b.Spec.Limit, Filters: b.Spec.Filters,
	}
	if b.Status != nil {
		s.CurrentPeriod = b.Status.CurrentPeriod
	}
	return s
}

func requireBudgetName(name string) (string, error) {
	if name = strings.TrimSpace(name); name == "" {
		return "", errors.New("name is required. Call list_budgets to see valid budgets")
	}
	return name, nil
}

func getBudget(t *Tools) func(context.Context, budgetRefInput) (any, error) {
	return func(ctx context.Context, in budgetRefInput) (any, error) {
		name, err := requireBudgetName(in.Name)
		if err != nil {
			return nil, err
		}
		resp, err := t.Costs.GetBudget(ctx, modkit.OrgID(ctx), name)
		if err != nil {
			return nil, wrapToolError("get_budget", err)
		}
		return resp, nil
	}
}

func getBudgetUsage(t *Tools) func(context.Context, budgetUsageInput) (any, error) {
	return func(ctx context.Context, in budgetUsageInput) (any, error) {
		name, err := requireBudgetName(in.Name)
		if err != nil {
			return nil, err
		}
		limit, offset, err := budgetPage(in.Limit, in.Offset)
		if err != nil {
			return nil, err
		}
		resp, err := t.Costs.BudgetUsage(ctx, modkit.OrgID(ctx), name, limit, offset)
		if err != nil {
			return nil, wrapToolError("get_budget_usage", err)
		}
		return resp, nil
	}
}

// decodeBudget reads a Budget document as the REST create and update do: unknown fields and anything after the
// document are refused, and the server-set status is dropped.
func decodeBudget(raw json.RawMessage) (apiv1.Budget, error) {
	var b apiv1.Budget
	if len(bytes.TrimSpace(raw)) == 0 || !utf8.Valid(raw) {
		return b, errors.New("budget is required: pass the Budget document as an object. Call get_budget to see its shape")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(&b)
	if err == nil {
		if _, end := dec.Token(); !errors.Is(end, io.EOF) {
			err = errors.New("content after the budget")
		}
	}
	if err != nil {
		return b, fmt.Errorf("budget is invalid: %w. Call get_budget to see the document's shape", err)
	}
	b.Status = nil
	return b, nil
}

func createBudget(t *Tools) func(context.Context, createBudgetInput) (any, error) {
	return func(ctx context.Context, in createBudgetInput) (any, error) {
		b, err := decodeBudget(in.Budget)
		if err != nil {
			return nil, err
		}
		resp, err := t.Costs.CreateBudget(ctx, modkit.OrgID(ctx), b)
		if err != nil {
			return nil, wrapToolError("create_budget", err)
		}
		return resp, nil
	}
}

func updateBudget(t *Tools) func(context.Context, updateBudgetInput) (any, error) {
	return func(ctx context.Context, in updateBudgetInput) (any, error) {
		name, err := requireBudgetName(in.Name)
		if err != nil {
			return nil, err
		}
		b, err := decodeBudget(in.Budget)
		if err != nil {
			return nil, err
		}
		resp, err := t.Costs.UpdateBudget(ctx, modkit.OrgID(ctx), name, b)
		if err != nil {
			return nil, wrapToolError("update_budget", err)
		}
		return resp, nil
	}
}

func deleteBudget(t *Tools) func(context.Context, budgetRefInput) (any, error) {
	return func(ctx context.Context, in budgetRefInput) (any, error) {
		name, err := requireBudgetName(in.Name)
		if err != nil {
			return nil, err
		}
		if err := t.Costs.DeleteBudget(ctx, modkit.OrgID(ctx), name); err != nil {
			return nil, wrapToolError("delete_budget", err)
		}
		return deleteBudgetOutput{Name: name, Deleted: true}, nil
	}
}

func listModelPrices(t *Tools) func(context.Context, listModelPricesInput) (any, error) {
	return func(ctx context.Context, in listModelPricesInput) (any, error) {
		q := gwsvc.PricingQuery{Search: in.Search, Provider: in.Provider}
		if utf8.RuneCountInString(q.Search) > pricingMaxSearch {
			return nil, fmt.Errorf("search: at most %d characters", pricingMaxSearch)
		}
		if utf8.RuneCountInString(q.Provider) > pricingMaxProvider {
			return nil, fmt.Errorf("provider: at most %d characters", pricingMaxProvider)
		}
		switch in.Sort {
		case "", "model", "provider":
			q.Sort = in.Sort
		default:
			return nil, errors.New("sort must be model or provider")
		}
		limit, offset, err := budgetPage(in.Limit, in.Offset)
		if err != nil {
			return nil, err
		}
		if limit > pricingMaxLimit {
			return nil, fmt.Errorf("limit must be between 1 and %d", pricingMaxLimit)
		}
		q.Limit, q.Offset = int(limit), int(offset)
		resp, err := t.Costs.ModelPrices(ctx, modkit.OrgID(ctx), q)
		if err != nil {
			return nil, wrapToolError("list_model_prices", err)
		}
		return resp, nil
	}
}
