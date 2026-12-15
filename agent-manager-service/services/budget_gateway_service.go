// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"errors"
	"fmt"
	"log/slog"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/orgctx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// OrgHandleLookup maps an organization ID to its handle, the value of the organization annotation of
// a budget a gateway gets.
type OrgHandleLookup func(ctx context.Context, ouID string) (string, error)

// budgetEventBroadcaster sends budget events to one gateway; *GatewayEventsService is its
// implementation.
type budgetEventBroadcaster interface {
	BroadcastBudgetCreatedEvent(gatewayID string, p *models.BudgetGatewayPayload) error
	BroadcastBudgetUpdatedEvent(gatewayID string, p *models.BudgetGatewayPayload) error
	BroadcastBudgetDeletedEvent(gatewayID string, p *models.BudgetDeletedPayload) error
}

// BudgetGatewayService gives gateways the control-plane budgets they enforce: on connect (the
// list GET /budgets answers) and as budget events when one changes.
type BudgetGatewayService interface {
	BudgetGatewayNotifier
	// ForGateway returns the control-plane budgets the gateway enforces, as a gateway gets them.
	// A gateway that is not an egress gateway enforces none. It returns utils.ErrGatewayNotFound
	// when the organization has no such gateway.
	ForGateway(ctx context.Context, ouID, gatewayID string) ([]models.BudgetGatewayPayload, error)
}

type budgetGatewayService struct {
	budgetRepo  repositories.BudgetRepository
	gatewayRepo repositories.GatewayRepository
	events      budgetEventBroadcaster
	orgHandle   OrgHandleLookup
}

// NewBudgetGatewayService creates a BudgetGatewayService that sends events through events.
func NewBudgetGatewayService(
	budgetRepo repositories.BudgetRepository,
	gatewayRepo repositories.GatewayRepository,
	events *GatewayEventsService,
	orgHandle OrgHandleLookup,
) BudgetGatewayService {
	return newBudgetGatewayService(budgetRepo, gatewayRepo, events, orgHandle)
}

func newBudgetGatewayService(
	budgetRepo repositories.BudgetRepository,
	gatewayRepo repositories.GatewayRepository,
	events budgetEventBroadcaster,
	orgHandle OrgHandleLookup,
) *budgetGatewayService {
	return &budgetGatewayService{budgetRepo: budgetRepo, gatewayRepo: gatewayRepo, events: events, orgHandle: orgHandle}
}

// budgetGatewayPayload is the budget as a gateway gets it: the gateway's Budget kind, which has
// nothing the control plane alone uses (display name, description, warnings, labels), with the
// organization's handle and the budget's stored key as its annotations. The key is never made here: a gateway counts the
// budget's spend under the one stored when the budget was created.
func budgetGatewayPayload(b *models.Budget, orgHandle string) models.BudgetGatewayPayload {
	cfg := b.Configuration
	spec := models.GatewayBudgetSpec{
		BudgetKey: b.Key, Status: cfg.Status, Limit: cfg.Limit, Filters: cfg.Filters, Exemptions: cfg.Exemptions,
	}
	if spec.Filters == nil {
		spec.Filters = []models.BudgetFilter{}
	}
	if spec.Exemptions == nil {
		spec.Exemptions = []models.BudgetExemption{}
	}
	meta := models.BudgetKindMetadata{
		Name: b.Name,
	}
	if orgHandle != "" {
		meta.Annotations = map[string]string{models.GatewayBudgetOrgAnnotation: orgHandle}
	}
	return models.BudgetGatewayPayload{
		BudgetID:  b.ID.String(),
		UpdatedAt: b.UpdatedAt.UTC(),
		Budget: models.GatewayBudget{
			APIVersion: models.GatewayBudgetAPIVersion, Kind: models.BudgetKindName, Metadata: meta, Spec: spec,
		},
	}
}

// handleOf is the handle of an organization: the caller's own when the request is the
// organization's, else the one looked up.
func (s *budgetGatewayService) handleOf(ctx context.Context, ouID string) (string, error) {
	if org, ok := orgctx.GetResolvedOrg(ctx); ok && org.OUID == ouID && org.OuHandle != "" {
		return org.OuHandle, nil
	}
	handle, err := s.orgHandle(ctx, ouID)
	if err != nil {
		return "", fmt.Errorf("failed to look up the handle of organization %s: %w", ouID, err)
	}
	return handle, nil
}

func (s *budgetGatewayService) BudgetSaved(ctx context.Context, b *models.Budget, created bool) {
	handle, err := s.handleOf(ctx, b.OUID)
	if err != nil {
		slog.Error("Failed to build a budget event; gateways get the budget when they next connect",
			"budget", utils.SanitizeForLog(b.Name), "error", err)
		return
	}
	payload := budgetGatewayPayload(b, handle)
	eventType, send := BudgetEventUpdated, s.events.BroadcastBudgetUpdatedEvent
	if created {
		eventType, send = BudgetEventCreated, s.events.BroadcastBudgetCreatedEvent
	}
	s.send(ctx, b, eventType, func(gatewayID string) error { return send(gatewayID, &payload) })
}

func (s *budgetGatewayService) BudgetDeleted(ctx context.Context, b *models.Budget) {
	payload := models.BudgetDeletedPayload{BudgetID: b.ID.String()}
	s.send(ctx, b, BudgetEventDeleted, func(gatewayID string) error {
		return s.events.BroadcastBudgetDeletedEvent(gatewayID, &payload)
	})
}

// send hands a budget's event to every egress gateway of its organization. A failure is logged and
// not retried: a gateway that misses an event reads the budgets when it connects.
func (s *budgetGatewayService) send(ctx context.Context, b *models.Budget, eventType string, send func(gatewayID string) error) {
	gateways, err := s.gatewayRepo.GetByOrganizationID(ctx, b.OUID)
	if err != nil {
		slog.Error("Failed to list the gateways for a budget event; they get the budget when they next connect",
			"budget", utils.SanitizeForLog(b.Name), "event", eventType, "error", err)
		return
	}
	for _, g := range gateways {
		if !g.IsEgressCapable() {
			continue
		}
		if err := send(g.UUID.String()); err != nil {
			slog.Error("Failed to send a budget event to a gateway; it gets the budget when it next connects",
				"budget", utils.SanitizeForLog(b.Name), "gatewayID", g.UUID, "event", eventType, "error", err)
		}
	}
}

func (s *budgetGatewayService) ForGateway(ctx context.Context, ouID, gatewayID string) ([]models.BudgetGatewayPayload, error) {
	gateway, err := s.gatewayRepo.GetByUUID(gatewayID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrGatewayNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load gateway %s: %w", gatewayID, err)
	}
	// The organization comes from the gateway's own token; a gateway of another one is not found.
	if gateway.OUID != ouID {
		return nil, utils.ErrGatewayNotFound
	}
	out := []models.BudgetGatewayPayload{}
	if !gateway.IsEgressCapable() {
		return out, nil
	}
	budgets, err := s.budgetRepo.List(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list budgets: %w", err)
	}
	handle, err := s.handleOf(ctx, ouID)
	if err != nil {
		return nil, err
	}
	for i := range budgets {
		out = append(out, budgetGatewayPayload(&budgets[i], handle))
	}
	return out, nil
}
