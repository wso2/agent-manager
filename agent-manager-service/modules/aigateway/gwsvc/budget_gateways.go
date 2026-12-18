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

package gwsvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"gorm.io/gorm"
)

// Gateway events that carry control-plane budgets.
const (
	BudgetEventCreated = "budget.created"
	BudgetEventUpdated = "budget.updated"
	BudgetEventDeleted = "budget.deleted"
)

// BudgetGatewaySender sends budgets to the gateways that enforce them.
type BudgetGatewaySender interface {
	// SendBudget sends a created or updated budget.
	SendBudget(ctx context.Context, b *gwmodels.Budget, created bool)
	// SendBudgetDeleted tells the gateways a budget was deleted.
	SendBudgetDeleted(ctx context.Context, b *gwmodels.Budget)
}

// BudgetGateways sends a budget to the gateways that enforce it: every egress gateway of
// its organization.
type BudgetGateways struct {
	events      *GatewayEventsService
	gatewayRepo gwrepo.GatewayRepository
	budgetRepo  gwrepo.BudgetRepository
}

// NewBudgetGateways creates a BudgetGateways.
func NewBudgetGateways(
	events *GatewayEventsService,
	gatewayRepo gwrepo.GatewayRepository,
	budgetRepo gwrepo.BudgetRepository,
) *BudgetGateways {
	return &BudgetGateways{events: events, gatewayRepo: gatewayRepo, budgetRepo: budgetRepo}
}

// gatewayPayload is the budget as gateways get it.
func gatewayPayload(b *gwmodels.Budget) gwmodels.BudgetGatewayPayload {
	return gwmodels.BudgetGatewayPayload{
		BudgetID: b.ID.String(), UpdatedAt: b.UpdatedAt.UTC(), Budget: BuildGatewayBudget(b.Name, b.Key, b.OrgName, b.Configuration),
	}
}

// SendBudget sends a created or updated budget to the gateways it covers. A failure is
// logged: the gateway gets the budget when it next connects (GET /budgets).
func (g *BudgetGateways) SendBudget(ctx context.Context, b *gwmodels.Budget, created bool) {
	if b.Origin == gwmodels.BudgetOriginGateway {
		return // gateway-made budgets are never sent to gateways
	}
	payload := gatewayPayload(b)
	if created {
		g.send(ctx, b, BudgetEventCreated, func(gatewayID string) error {
			return g.events.BroadcastBudgetCreatedEvent(gatewayID, &payload)
		})
		return
	}
	g.send(ctx, b, BudgetEventUpdated, func(gatewayID string) error {
		return g.events.BroadcastBudgetUpdatedEvent(gatewayID, &payload)
	})
}

// SendBudgetDeleted tells the gateways a budget covered that it was deleted.
func (g *BudgetGateways) SendBudgetDeleted(ctx context.Context, b *gwmodels.Budget) {
	if b.Origin == gwmodels.BudgetOriginGateway {
		return // gateway-made budgets are never sent to gateways
	}
	payload := gwmodels.BudgetDeletedPayload{BudgetID: b.ID.String()}
	g.send(ctx, b, BudgetEventDeleted, func(gatewayID string) error {
		return g.events.BroadcastBudgetDeletedEvent(gatewayID, &payload)
	})
}

func (g *BudgetGateways) send(ctx context.Context, b *gwmodels.Budget, eventType string, broadcast func(gatewayID string) error) {
	gateways, err := g.targets(ctx, b.OrgID)
	if err != nil {
		slog.Error("Failed to find the gateways for a budget; they get it when they next connect",
			"budget", b.Name, "event", eventType, "error", err)
		return
	}
	for _, gatewayID := range gateways {
		if err := broadcast(gatewayID); err != nil {
			slog.Error("Failed to send a budget to a gateway; it gets it when it next connects",
				"budget", b.Name, "gatewayID", gatewayID, "event", eventType, "error", err)
		}
	}
}

// targets returns the IDs of the organization's egress gateways.
func (g *BudgetGateways) targets(ctx context.Context, ouID string) ([]string, error) {
	gateways, err := g.gatewayRepo.ListWithFiltersCtx(ctx, gwrepo.GatewayFilterOptions{
		OrganizationID: ouID, FunctionalityTypeIn: gwmodels.EgressGatewayRoles,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list gateways: %w", err)
	}
	out := make([]string, 0, len(gateways))
	for _, gw := range gateways {
		out = append(out, gw.UUID.String())
	}
	return out, nil
}

// ForGatewayID is ForGateway for the gateway with that ID in the organization.
func (g *BudgetGateways) ForGatewayID(ctx context.Context, ouID, gatewayID string) ([]gwmodels.BudgetGatewayPayload, error) {
	gateway, err := g.gatewayRepo.GetByUUID(gatewayID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrGatewayNotFound // deleted since it authenticated
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load gateway %s: %w", gatewayID, err)
	}
	if gateway == nil || gateway.OUID != ouID {
		return nil, gwerr.ErrGatewayNotFound
	}
	return g.ForGateway(ctx, ouID, gateway)
}

// ForGateway returns the budgets a gateway enforces, as the gateway gets them: what
// GET /api/internal/v1/budgets answers when it connects.
func (g *BudgetGateways) ForGateway(ctx context.Context, ouID string, gateway *gwmodels.Gateway) ([]gwmodels.BudgetGatewayPayload, error) {
	out := []gwmodels.BudgetGatewayPayload{}
	if !slices.Contains(gwmodels.EgressGatewayRoles, gateway.GatewayFunctionalityType) {
		return out, nil
	}
	budgets, err := g.budgetRepo.List(ctx, ouID)
	if err != nil {
		return nil, err
	}
	for i := range budgets {
		if budgets[i].Origin == gwmodels.BudgetOriginGateway {
			continue // gateway-made budgets never go to gateways
		}
		out = append(out, gatewayPayload(&budgets[i]))
	}
	return out, nil
}
