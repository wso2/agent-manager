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
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// actionSubscriptionPlanRead is the read action of the subscription plan routes. Reads are not recorded; it is
// declared so the tools name what they do, as the core's other read actions are.
const actionSubscriptionPlanRead = audit.Action(rbac.SubscriptionPlanRead)

type listSubscriptionPlansInput struct {
	Search string `json:"search,omitempty"`
	Status string `json:"status,omitempty"`
	Limit  *int   `json:"limit,omitempty"`
	Offset *int   `json:"offset,omitempty"`
}

type getSubscriptionPlanInput struct {
	PlanID string `json:"plan_id"`
}

// subscriptionPlanItem carries the plan's id, its handle.
type subscriptionPlanItem struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Deprecated bool       `json:"deprecated,omitempty"`
	ExpiryTime *time.Time `json:"expiry_time,omitempty"`
}

type listSubscriptionPlansOutput struct {
	Total int                    `json:"total"`
	Plans []subscriptionPlanItem `json:"plans"`
}

type subscriptionPlanCondition struct {
	Type   string          `json:"type"`
	Params json.RawMessage `json:"params,omitempty"`
}

type getSubscriptionPlanOutput struct {
	subscriptionPlanItem
	Description  string                      `json:"description,omitempty"`
	Origin       string                      `json:"origin,omitempty"`
	Conditions   []subscriptionPlanCondition `json:"conditions"`
	CreatedAt    time.Time                   `json:"created_at"`
	UpdatedAt    time.Time                   `json:"updated_at"`
	DeprecatedAt *time.Time                  `json:"deprecated_at,omitempty"`
	// Usage is how many MCP proxies offer the plan and how many subscriptions use it.
	MCPProxies    int `json:"mcp_proxies"`
	Subscriptions int `json:"subscriptions"`
}

func (t *Toolsets) registerSubscriptionPlanTools(server *gomcp.Server, reg *toolRegistry) {
	addTool(reg, server, &gomcp.Tool{
		Name: "list_subscription_plans",
		Description: "List the subscription plans of your organization. A subscription plan sets the request or token " +
			"limits a subscriber to an MCP proxy gets. Use a plan's `id` as the `plan_id` of get_subscription_plan.",
		Annotations: readOnlyTool(),
		InputSchema: createSchema(map[string]any{
			"search": stringProperty("Optional. Only plans whose name or id contains this text (case-insensitive)."),
			"status": stringProperty(fmt.Sprintf("Optional. Only plans with this status: %s or %s.", subscriptionplan.StatusActive, subscriptionplan.StatusInactive)),
			"limit":  intProperty(fmt.Sprintf("Optional. Max plans to return (default %d, min %d, max %d).", utils.DefaultLimit, utils.MinLimit, utils.MaxLimit)),
			"offset": intProperty(fmt.Sprintf("Optional. Pagination offset (default %d, min %d).", utils.DefaultOffset, utils.MinOffset)),
		}, nil),
	}, actionSubscriptionPlanRead, listSubscriptionPlans(t.SubscriptionPlanToolset), rbac.SubscriptionPlanRead)

	addTool(reg, server, &gomcp.Tool{
		Name: "get_subscription_plan",
		Description: "Get one subscription plan's details: its status, expiry, conditions (the limits it sets), " +
			"and how many MCP proxies offer it and subscriptions use it.",
		Annotations: readOnlyTool(),
		InputSchema: createSchema(map[string]any{
			"plan_id": stringProperty("Required. Subscription plan id from list_subscription_plans."),
		}, []string{"plan_id"}),
	}, actionSubscriptionPlanRead, getSubscriptionPlan(t.SubscriptionPlanToolset), rbac.SubscriptionPlanRead)
}

func toSubscriptionPlanItem(p *models.SubscriptionPlan) subscriptionPlanItem {
	return subscriptionPlanItem{ID: p.Handle, Name: p.Name, Status: p.Status, Deprecated: p.Deprecated(), ExpiryTime: p.ExpiryTime}
}

func listSubscriptionPlans(handler SubscriptionPlanToolsetHandler) func(context.Context, *gomcp.CallToolRequest, listSubscriptionPlansInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input listSubscriptionPlansInput) (*gomcp.CallToolResult, any, error) {
		limit, offset, err := resolvePagination(input.Limit, input.Offset)
		if err != nil {
			return nil, nil, err
		}
		status := strings.ToUpper(strings.TrimSpace(input.Status))
		if status != "" && status != subscriptionplan.StatusActive && status != subscriptionplan.StatusInactive {
			return nil, nil, fmt.Errorf("status must be %s or %s", subscriptionplan.StatusActive, subscriptionplan.StatusInactive)
		}
		opts := models.SubscriptionPlanListOptions{Limit: limit, Offset: offset, Search: strings.TrimSpace(input.Search), Status: status}
		plans, total, err := handler.ListSubscriptionPlans(ctx, resolveOUID(ctx), opts)
		if err != nil {
			return nil, nil, wrapToolError("list_subscription_plans", err)
		}
		items := make([]subscriptionPlanItem, 0, len(plans))
		for _, p := range plans {
			if p != nil {
				items = append(items, toSubscriptionPlanItem(p))
			}
		}
		return handleToolResult(listSubscriptionPlansOutput{Total: total, Plans: items}, nil)
	}
}

func getSubscriptionPlan(handler SubscriptionPlanToolsetHandler) func(context.Context, *gomcp.CallToolRequest, getSubscriptionPlanInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input getSubscriptionPlanInput) (*gomcp.CallToolResult, any, error) {
		planID := strings.TrimSpace(input.PlanID)
		if planID == "" {
			return nil, nil, fmt.Errorf("plan_id is required. Call list_subscription_plans to see valid plans")
		}
		p, usage, err := handler.GetSubscriptionPlan(ctx, resolveOUID(ctx), planID)
		if err != nil {
			return nil, nil, wrapToolError("get_subscription_plan", err)
		}
		if p == nil {
			return nil, nil, fmt.Errorf("get_subscription_plan: subscription plan service returned an empty response")
		}
		out := getSubscriptionPlanOutput{
			subscriptionPlanItem: toSubscriptionPlanItem(p), Description: p.Description, Origin: p.Origin,
			Conditions: make([]subscriptionPlanCondition, 0, len(p.Conditions)),
			CreatedAt:  p.CreatedAt, UpdatedAt: p.UpdatedAt, DeprecatedAt: p.DeprecatedAt,
		}
		for _, c := range p.Conditions {
			out.Conditions = append(out.Conditions, subscriptionPlanCondition{Type: c.Type, Params: c.Params})
		}
		if usage != nil {
			out.MCPProxies, out.Subscriptions = usage.MCPProxies, usage.Subscriptions
		}
		return handleToolResult(out, nil)
	}
}
