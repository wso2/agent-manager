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

package services

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// refusingQueueBus is a bus whose delivery queue refuses every job.
type refusingQueueBus struct{ *queueBus }

func (refusingQueueBus) Enqueue(context.Context, string, string, []byte) error {
	return errors.New("queue unavailable")
}

const directEventType = "ai-gateway.budget.threshold_crossed"

func (f *dispatcherFixture) directEvent(destinations ...string) events.Event {
	e := events.New("budget:b1:2026-11-01:a1:80.00", directEventType, events.ScopeOrg, "ou-1", "", "", f.dispatcher.now())
	e.Destinations = destinations
	return e
}

// A destination ID that is not an ID is dropped; the others of the event still get it.
func TestEventDispatcher_DirectEventSkipsAnInvalidDestinationID(t *testing.T) {
	f := newDispatcherFixture(t)
	named := f.destination(models.DestinationAvailableAll)

	msg := publish(t, f.directEvent("not-an-id", named.ID.String()))
	f.dispatcher.handleEvent(context.Background(), msg)

	assert.Equal(t, "ack", msg.outcome)
	assert.Len(t, f.bus.enqueued, 1)
}

// Whatever fails while the event is being fanned out to its destinations is tried again.
func TestEventDispatcher_DirectEventIsTriedAgainWhenAStepFails(t *testing.T) {
	ctx := context.Background()
	t.Run("the destinations cannot be loaded", func(t *testing.T) {
		f := newDispatcherFixture(t)
		named := f.destination(models.DestinationAvailableAll)
		f.repo.DestinationsByIDFunc = func(context.Context, string, []uuid.UUID) ([]models.EventDestination, error) {
			return nil, errors.New("database unavailable")
		}
		msg := publish(t, f.directEvent(named.ID.String()))
		f.dispatcher.handleEvent(ctx, msg)
		assert.Equal(t, "retry", msg.outcome)
		assert.Empty(t, f.bus.enqueued)
	})
	t.Run("the delivery cannot be recorded", func(t *testing.T) {
		f := newDispatcherFixture(t)
		named := f.destination(models.DestinationAvailableAll)
		f.repo.RecordQueuedDeliveryFunc = func(context.Context, *models.EventDelivery) error {
			return errors.New("database unavailable")
		}
		msg := publish(t, f.directEvent(named.ID.String()))
		f.dispatcher.handleEvent(ctx, msg)
		assert.Equal(t, "retry", msg.outcome)
		assert.Empty(t, f.bus.enqueued)
	})
	t.Run("the delivery cannot be queued", func(t *testing.T) {
		f := newDispatcherFixture(t)
		named := f.destination(models.DestinationAvailableAll)
		f.dispatcher.bus = refusingQueueBus{f.bus}
		msg := publish(t, f.directEvent(named.ID.String()))
		f.dispatcher.handleEvent(ctx, msg)
		assert.Equal(t, "retry", msg.outcome)
		assert.Empty(t, f.bus.enqueued)
	})
}

// An event that cannot be encoded is dropped, not retried for ever, and queues nothing.
func TestEventDispatcher_DirectEventThatCannotBeEncodedIsDropped(t *testing.T) {
	f := newDispatcherFixture(t)
	named := f.destination(models.DestinationAvailableAll)
	e := f.directEvent(named.ID.String())
	e.Data = map[string]any{"unencodable": make(chan int)}
	msg := &answeredMessage{attempt: 1}

	f.dispatcher.handleDirect(context.Background(), msg, e, f.dispatcher.logger)

	assert.Equal(t, "drop", msg.outcome)
	assert.Empty(t, f.bus.enqueued)
	assert.Empty(t, f.deliveries)
}

// A job that cannot be encoded leaves no pending row and is not retried.
func TestEventDispatcher_QueueDeliveryOfAnUnencodableEventLeavesNothing(t *testing.T) {
	f := newDispatcherFixture(t)
	named := f.destination(models.DestinationAvailableAll)
	msg := &answeredMessage{attempt: 1}

	retry := f.dispatcher.queueDelivery(context.Background(), msg, f.directEvent(), f.dispatcher.logger,
		&named, nil, []byte("{not json"), true)

	assert.False(t, retry)
	assert.Empty(t, msg.outcome)
	assert.Empty(t, f.deliveries)
	assert.Empty(t, f.bus.enqueued)
}

// When the subscriptions of a delivery cannot be read, the delivery is tried again later.
func TestEventDispatcher_DeliveryIsTriedAgainWhenItsSubscriptionsCannotBeRead(t *testing.T) {
	ctx := context.Background()
	f := newDispatcherFixture(t)
	dest := f.destination(models.DestinationAvailableAll)
	f.subscription("org", "", "", dest.ID, events.AllEvents)
	evt := matcherEvent(moduleAgentEvent, events.ScopeAgent, "payments", "refund-agent", "production")
	f.dispatcher.handleEvent(ctx, publish(t, evt))
	body := f.bus.enqueued[evt.ID+":"+dest.ID.String()]
	require.NotNil(t, body, "the subscription fanned the event out")

	f.repo.SubscriptionsByIDFunc = func(context.Context, string, []uuid.UUID) ([]models.EventSubscription, error) {
		return nil, errors.New("database unavailable")
	}
	delivery := &answeredMessage{data: body, attempt: 1}
	f.dispatcher.handleDelivery(ctx, delivery)

	assert.Equal(t, "retry", delivery.outcome)
	assert.Zero(t, f.driver.sends())
}

// What is queued for a named channel carries the event's numbers as they were written, and
// not the list of destinations.
func TestEventDispatcher_DirectEventKeepsItsNumbers(t *testing.T) {
	f := newDispatcherFixture(t)
	named := f.destination(models.DestinationAvailableAll)
	e := f.directEvent(named.ID.String())
	e.Data = map[string]any{"count": json.Number("9007199254740993")}

	msg := publish(t, e)
	f.dispatcher.handleEvent(context.Background(), msg)

	require.Len(t, f.bus.enqueued, 1)
	for _, body := range f.bus.enqueued {
		assert.Contains(t, string(body), "9007199254740993")
		assert.NotContains(t, string(body), "destinations")
	}
}
