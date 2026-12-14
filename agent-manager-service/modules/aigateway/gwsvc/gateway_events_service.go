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

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/websocket"
)

// GatewayEventsService handles broadcasting events to connected gateways.
// It publishes events to the EventHub so that any service instance holding
// the gateway's WebSocket connection will deliver the event.
type GatewayEventsService struct {
	hub eventhub.EventHub
}

// NewGatewayEventsService creates a new gateway events service
func NewGatewayEventsService(hub eventhub.EventHub) *GatewayEventsService {
	return &GatewayEventsService{hub: hub}
}

func (s *GatewayEventsService) broadcastEvent(gatewayID string, eventType string, action string, entityID string, payload interface{}) error {
	return s.publish(gatewayID, eventType, action, entityID, payload, func(evt eventhub.Event) error {
		return s.hub.PublishEvent(context.Background(), gatewayID, evt)
	})
}

// publishTx writes the event in tx: it is sent once tx commits.
func (s *GatewayEventsService) publishTx(ctx context.Context, tx *gorm.DB, gatewayID string, eventType string, action string, entityID string, payload interface{}) error {
	return s.publish(gatewayID, eventType, action, entityID, payload, func(evt eventhub.Event) error {
		return s.hub.PublishEventTx(ctx, tx, gatewayID, evt)
	})
}

// publish builds the event the one way gateway events are built (eventhub.NewGatewayEvent) and writes it.
func (s *GatewayEventsService) publish(gatewayID string, eventType string, action string, entityID string, payload interface{}, write func(eventhub.Event) error) error {
	evt := eventhub.NewGatewayEvent(eventType, action, entityID, payload)
	evt.GatewayID = gatewayID
	if err := evt.Err(); err != nil {
		return err
	}
	if err := write(evt); err != nil {
		slog.Error("Failed to publish event to EventHub", "gatewayID", gatewayID, "type", eventType, "error", err)
		return fmt.Errorf("failed to publish %s event: %w", eventType, err)
	}
	slog.Debug("Event published to EventHub", "gatewayID", gatewayID, "type", eventType)
	return nil
}

// BroadcastGatewayTokenRevoked tells the replica holding the gateway's
// WebSocket to close it if it authenticated with the revoked token.
func (s *GatewayEventsService) BroadcastGatewayTokenRevoked(gatewayID, tokenPrefix string) error {
	return s.broadcastEvent(gatewayID, websocket.TokenRevokedEvent, "revoke", tokenPrefix, map[string]string{})
}

// PublishTracingChanged tells the amp-api holding the gateway's WebSocket to
// send it where its spans go again, with a new key; in tx when it isn't nil.
// The event carries no key.
func (s *GatewayEventsService) PublishTracingChanged(ctx context.Context, tx *gorm.DB, gatewayID string) error {
	write := func(evt eventhub.Event) error { return s.hub.PublishEvent(ctx, gatewayID, evt) }
	if tx != nil {
		write = func(evt eventhub.Event) error { return s.hub.PublishEventTx(ctx, tx, gatewayID, evt) }
	}
	// Its own entity ID: catch-up keeps only the newest of these, and no other event.
	return s.publish(gatewayID, websocket.TracingChangedEvent, "UPDATE", "tracing:"+gatewayID, map[string]string{}, write)
}

// PlaneChangedHandler sends each gateway of an organization that connected or
// disconnected its own observability plane where its spans go again, through
// publish, PublishTracingChanged, so the replica holding its connection sends
// the new address with a new key. With publish nil, no gateway is sent
// where its spans go, so none is sent anything.
func PlaneChangedHandler(gateways interface {
	GetByOrganizationID(ctx context.Context, ouID string) ([]*gwmodels.Gateway, error)
}, publish func(ctx context.Context, tx *gorm.DB, gatewayID string) error,
) func(context.Context, modkit.Event, spankeyv1.PlaneChange) error {
	return func(ctx context.Context, _ modkit.Event, c spankeyv1.PlaneChange) error {
		if publish == nil {
			return nil
		}
		list, err := gateways.GetByOrganizationID(ctx, c.OrgID)
		if err != nil {
			return fmt.Errorf("listing the gateways of organization %s: %w", c.OrgID, err)
		}
		var errs []error
		for _, gw := range list {
			if gw != nil {
				errs = append(errs, publish(ctx, nil, gw.UUID.String()))
			}
		}
		slog.InfoContext(ctx, "Sending the organization's gateways where their spans go, after its observability plane changed",
			"orgId", c.OrgID, "gateways", len(list))
		return errors.Join(errs...)
	}
}

// API key events use a unique ID per event — they are not deduplicated on replay
// because the gateway bulk-syncs API keys on reconnect via the catalog endpoint.
func (s *GatewayEventsService) BroadcastAPIKeyCreatedEvent(gatewayID string, event *gwmodels.APIKeyCreatedEvent) error {
	return s.broadcastEvent(gatewayID, "apikey.created", "PROVISION", event.UUID, event)
}

// PublishAPIKeyCreatedTx writes the event in the caller's transaction, so it is delivered only if that commits.
func (s *GatewayEventsService) PublishAPIKeyCreatedTx(ctx context.Context, tx *gorm.DB, gatewayID string, e *gwmodels.APIKeyCreatedEvent) error {
	return s.publish(gatewayID, "apikey.created", "PROVISION", e.UUID, e, func(evt eventhub.Event) error {
		return s.hub.PublishEventTx(ctx, tx, gatewayID, evt)
	})
}

func (s *GatewayEventsService) BroadcastAPIKeyRevokedEvent(gatewayID string, event *gwmodels.APIKeyRevokedEvent) error {
	return s.broadcastEvent(gatewayID, "apikey.revoked", "REVOKE", uuid.New().String(), event)
}

func (s *GatewayEventsService) BroadcastAPIKeyUpdatedEvent(gatewayID string, event *gwmodels.APIKeyUpdatedEvent) error {
	return s.broadcastEvent(gatewayID, "apikey.updated", "UPDATE", uuid.New().String(), event)
}

func (s *GatewayEventsService) BroadcastApplicationUpdatedEvent(gatewayID string, event *gwmodels.ApplicationUpdatedEvent) error {
	return s.broadcastEvent(gatewayID, "application.updated", "UPDATE", event.ApplicationUUID, event)
}

// Budget events are keyed by the budget's ID, so a reconnecting gateway is replayed only
// the latest state of each budget.
func (s *GatewayEventsService) BroadcastBudgetCreatedEvent(gatewayID string, event *gwmodels.BudgetGatewayPayload) error {
	return s.broadcastEvent(gatewayID, BudgetEventCreated, "CREATE", event.BudgetID, event)
}

func (s *GatewayEventsService) BroadcastBudgetUpdatedEvent(gatewayID string, event *gwmodels.BudgetGatewayPayload) error {
	return s.broadcastEvent(gatewayID, BudgetEventUpdated, "UPDATE", event.BudgetID, event)
}

func (s *GatewayEventsService) BroadcastBudgetDeletedEvent(gatewayID string, event *gwmodels.BudgetDeletedPayload) error {
	return s.broadcastEvent(gatewayID, BudgetEventDeleted, "DELETE", event.BudgetID, event)
}
