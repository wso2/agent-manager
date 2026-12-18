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
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

// gatewayListMaxLimit is the REST list's largest page.
const gatewayListMaxLimit = 1000

type listGatewaysInput struct {
	Type    string `json:"type,omitempty"`
	Status  string `json:"status,omitempty"`
	Hosting string `json:"hosting,omitempty"`
	Limit   *int   `json:"limit,omitempty"`
	Offset  *int   `json:"offset,omitempty"`
}

type gatewayRefInput struct {
	GatewayID string `json:"gateway_id"`
}

type gatewayStatusInput struct {
	GatewayID string `json:"gateway_id,omitempty"`
}

// gatewayItem is a gateway without its token or its properties.
type gatewayItem struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	DisplayName string    `json:"display_name"`
	Description string    `json:"description,omitempty"`
	Type        string    `json:"type"`
	Hosting     string    `json:"hosting"`
	Vhost       string    `json:"vhost,omitempty"`
	RuntimeURL  string    `json:"runtime_url,omitempty"`
	IsActive    bool      `json:"is_active"`
	IsCritical  bool      `json:"is_critical"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type listGatewaysOutput struct {
	Gateways []gatewayItem `json:"gateways"`
	Count    int           `json:"count"`
	Total    int           `json:"total"`
	Limit    int           `json:"limit"`
	Offset   int           `json:"offset"`
}

type gatewayHealthOutput struct {
	GatewayID string    `json:"gateway_id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checked_at"`
}

type gatewayStatusItem struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsActive   bool   `json:"is_active"`
	IsCritical bool   `json:"is_critical"`
}

type gatewayStatusOutput struct {
	Gateways []gatewayStatusItem `json:"gateways"`
	Count    int                 `json:"count"`
}

func gatewayRefSchema() map[string]any {
	return createSchema(map[string]any{
		"gateway_id": stringProperty("Required. Gateway `name` (its handle) or `id` from list_gateways."),
	}, []string{"gateway_id"})
}

// registerGatewayTools registers the gateway reads, which REST serves under ai_gateway:read without a record.
// Gateway tokens are never read.
func (t *Tools) registerGatewayTools(reg Registrar) {
	addTool(reg, toolDef{
		Name: "list_gateways",
		Description: "List your organization's AI gateways, managed and self-hosted: name (the handle the deploy tools take), type, hosting, " +
			"virtual host, and whether each is active. Gateway tokens are never returned.",
		InputSchema: createSchema(map[string]any{
			"type":    stringProperty("Optional. Gateway type: INGRESS, EGRESS or BOTH."),
			"status":  stringProperty("Optional. ACTIVE for connected gateways only, INACTIVE for the others."),
			"hosting": stringProperty("Optional. MANAGED or SELF_HOSTED."),
			"limit":   intProperty(fmt.Sprintf("Optional. Page size, 1 to %d. Default 100.", gatewayListMaxLimit)),
			"offset":  intProperty("Optional. Number of gateways to skip. Default 0."),
		}, nil),
	}, "", listGateways(t), gwperm.Read)

	addTool(reg, toolDef{
		Name:        "get_gateway",
		Description: "Get one AI gateway by name or id: type, hosting, virtual host, runtime URL and whether it is active. Its token is never returned.",
		InputSchema: gatewayRefSchema(),
	}, "", getGateway(t), gwperm.Read)

	addTool(reg, toolDef{
		Name:        "get_gateway_health",
		Description: "Check whether an AI gateway is healthy: healthy while it is connected to the platform, unhealthy otherwise.",
		InputSchema: gatewayRefSchema(),
	}, "", getGatewayHealth(t), gwperm.Read)

	addTool(reg, toolDef{
		Name:        "get_gateway_status",
		Description: "Get the connection status of your organization's AI gateways, or of one gateway: whether each is active and whether it is critical.",
		InputSchema: createSchema(map[string]any{
			"gateway_id": stringProperty("Optional. Gateway `id` from list_gateways. Omit for every gateway."),
		}, nil),
	}, "", getGatewayStatus(t), gwperm.Read)
}

func listGateways(t *Tools) func(context.Context, listGatewaysInput) (any, error) {
	return func(ctx context.Context, in listGatewaysInput) (any, error) {
		const toolName = "list_gateways"
		filters := &gwsvc.GatewayListFilters{}
		if typ := strings.ToUpper(strings.TrimSpace(in.Type)); typ != "" {
			switch typ {
			case "INGRESS", "EGRESS", "BOTH":
			default:
				return nil, errors.New("type must be INGRESS, EGRESS or BOTH")
			}
			filters.FunctionalityType = &typ
		}
		switch status := strings.ToUpper(strings.TrimSpace(in.Status)); status {
		case "":
		case "ACTIVE", "INACTIVE":
			active := status == "ACTIVE"
			filters.Status = &active
		default:
			return nil, errors.New("status must be ACTIVE or INACTIVE")
		}
		switch hosting := strings.ToUpper(strings.TrimSpace(in.Hosting)); hosting {
		case "":
		case "MANAGED":
			filters.Hosting = gwmodels.GatewayHostingManaged
		case "SELF_HOSTED":
			filters.Hosting = gwmodels.GatewayHostingSelfHosted
		default:
			return nil, errors.New("hosting must be MANAGED or SELF_HOSTED")
		}
		limit, offset, err := pageOf(in.Limit, in.Offset, 100, gatewayListMaxLimit)
		if err != nil {
			return nil, err
		}
		page, err := t.Gateways.ListGateways(ctx, modkit.OrgID(ctx), filters, limit, offset)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		if page == nil {
			return nil, fmt.Errorf("%s: gateway service returned an empty response", toolName)
		}
		out := listGatewaysOutput{Gateways: make([]gatewayItem, 0, len(page.List)), Total: page.Pagination.Total, Limit: limit, Offset: offset}
		for i := range page.List {
			out.Gateways = append(out.Gateways, toGatewayItem(&page.List[i]))
		}
		out.Count = len(out.Gateways)
		return out, nil
	}
}

func readGateway(ctx context.Context, t *Tools, toolName, gatewayID string) (*gwsvc.GatewayResponse, error) {
	gatewayID = strings.TrimSpace(gatewayID)
	if gatewayID == "" {
		return nil, errors.New("gateway_id is required. Call list_gateways to see valid gateways")
	}
	gw, err := t.Gateways.GetGateway(ctx, modkit.OrgID(ctx), gatewayID)
	if err != nil {
		return nil, wrapToolError(toolName, err)
	}
	if gw == nil {
		return nil, fmt.Errorf("%s: gateway service returned an empty response", toolName)
	}
	return gw, nil
}

func getGateway(t *Tools) func(context.Context, gatewayRefInput) (any, error) {
	return func(ctx context.Context, in gatewayRefInput) (any, error) {
		gw, err := readGateway(ctx, t, "get_gateway", in.GatewayID)
		if err != nil {
			return nil, err
		}
		return toGatewayItem(gw), nil
	}
}

// getGatewayHealth reports health as the REST health check does: from whether the gateway is active.
func getGatewayHealth(t *Tools) func(context.Context, gatewayRefInput) (any, error) {
	return func(ctx context.Context, in gatewayRefInput) (any, error) {
		gw, err := readGateway(ctx, t, "get_gateway_health", in.GatewayID)
		if err != nil {
			return nil, err
		}
		status := "healthy"
		if !gw.IsActive {
			status = "unhealthy"
		}
		return gatewayHealthOutput{GatewayID: gw.ID, Name: gw.Name, Status: status, CheckedAt: gw.UpdatedAt}, nil
	}
}

func getGatewayStatus(t *Tools) func(context.Context, gatewayStatusInput) (any, error) {
	return func(ctx context.Context, in gatewayStatusInput) (any, error) {
		const toolName = "get_gateway_status"
		var gatewayID *string
		if id := strings.TrimSpace(in.GatewayID); id != "" {
			gatewayID = &id
		}
		resp, err := t.Gateways.GetGatewayStatus(ctx, modkit.OrgID(ctx), gatewayID)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		if resp == nil {
			return nil, fmt.Errorf("%s: gateway service returned an empty response", toolName)
		}
		out := gatewayStatusOutput{Gateways: make([]gatewayStatusItem, 0, len(resp.List))}
		for _, s := range resp.List {
			out.Gateways = append(out.Gateways, gatewayStatusItem{ID: s.ID, Name: s.Name, IsActive: s.IsActive, IsCritical: s.IsCritical})
		}
		out.Count = len(out.Gateways)
		return out, nil
	}
}

func toGatewayItem(gw *gwsvc.GatewayResponse) gatewayItem {
	return gatewayItem{
		ID: gw.ID, Name: gw.Name, DisplayName: gw.DisplayName, Description: gw.Description,
		Type: strings.ToUpper(gw.FunctionalityType), Hosting: gw.Hosting, Vhost: gw.Vhost, RuntimeURL: gw.RuntimeURL,
		IsActive: gw.IsActive, IsCritical: gw.IsCritical, CreatedAt: gw.CreatedAt, UpdatedAt: gw.UpdatedAt,
	}
}

// pageOf reads an optional limit and offset, defaulting the limit and refusing values out of range.
func pageOf(limitIn, offsetIn *int, defaultLimit, maxLimit int) (int, int, error) {
	limit, offset := defaultLimit, 0
	if limitIn != nil {
		limit = *limitIn
	}
	if offsetIn != nil {
		offset = *offsetIn
	}
	if limit < 1 || limit > maxLimit {
		return 0, 0, fmt.Errorf("limit must be between 1 and %d", maxLimit)
	}
	if offset < 0 {
		return 0, 0, errors.New("offset must not be negative")
	}
	return limit, offset, nil
}
