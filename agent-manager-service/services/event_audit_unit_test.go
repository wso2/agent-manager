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
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/services/eventdestinations"
)

// The end of each delivery is recorded once: the failure after the last
// attempt and the success. Retries in between and skipped deliveries send
// nothing out for good and are not recorded. The destination's error text
// and the event body never reach a record.
func TestEventDispatcher_RecordsTheEndOfEachDelivery(t *testing.T) {
	f := newDispatcherFixture(t)
	dest := f.destination(models.DestinationAvailableAll)
	f.subscription("agent", "payments", "refund-agent", dest.ID, "agent.deployed")
	rec := &shadowAuditRecorder{}
	ctx := audit.WithRecorder(context.Background(), rec)
	evt := matcherEvent("agent.deployed", events.ScopeAgent, "payments", "refund-agent", "")
	f.dispatcher.handleEvent(ctx, publish(t, evt))
	body := f.bus.enqueued[evt.ID+":"+dest.ID.String()]
	require.NotNil(t, body)

	const secretReply = "401 token=hook-secret-123 rejected"
	f.driver.result = eventdestinations.Result{StatusCode: http.StatusServiceUnavailable, Err: errors.New(secretReply), Retryable: true}
	f.dispatcher.handleDelivery(ctx, &answeredMessage{data: body, attempt: 1})
	assert.Empty(t, rec.events, "a retry is not the end of a delivery")

	f.driver.result = eventdestinations.Result{StatusCode: http.StatusUnauthorized, Err: errors.New(secretReply)}
	f.dispatcher.handleDelivery(ctx, &answeredMessage{data: body, attempt: 2})
	failed := rec.only(t, audit.ActionSystemEventDelivery)
	assert.Equal(t, audit.OutcomeFailure, failed.Outcome)
	assert.Equal(t, audit.ActorSystem, failed.ActorType)
	assert.Equal(t, "ou-1", failed.OUID)
	assert.Equal(t, "payments", failed.ProjectName)
	assert.Equal(t, "refund-agent", failed.Details["agentName"])
	assert.Equal(t, audit.ResourceEventDestination, failed.ResourceType)
	assert.Equal(t, dest.ID.String(), failed.ResourceID)
	assert.Equal(t, models.EventDeliveryFailed, failed.Details["status"])
	assert.Equal(t, 2, failed.Details["attempts"])
	assert.Equal(t, http.StatusUnauthorized, failed.Details["statusCode"])
	assert.Equal(t, evt.ID, failed.Details["eventId"])
	assert.Equal(t, false, failed.Details["monitorAlert"])
	assertShadowRecordSafe(t, failed, secretReply, "hook-secret-123", `"dest":"x"`)

	// The same delivery started again succeeds.
	key := deliveryKey(dest.ID, evt.ID)
	row := f.deliveries[key]
	row.Status, row.Attempts = models.EventDeliveryPending, 0
	f.deliveries[key] = row
	rec.events = nil
	f.driver.result = eventdestinations.Result{StatusCode: http.StatusOK}
	f.dispatcher.handleDelivery(ctx, &answeredMessage{data: body, attempt: 1})
	ok := rec.only(t, audit.ActionSystemEventDelivery)
	assert.Equal(t, audit.OutcomeSuccess, ok.Outcome)
	assert.Equal(t, models.EventDeliveryDelivered, ok.Details["status"])
	assert.Equal(t, 1, ok.Details["attempts"])
	assertShadowRecordSafe(t, ok)
}

// A destination whose settings cannot be read fails its delivery for good and
// is recorded; a delivery nobody wants any more is skipped, sends nothing out,
// and is recorded as skipped, with the reason.
func TestEventDispatcher_UnreadableDestinationAndSkippedDeliveries(t *testing.T) {
	f := newDispatcherFixture(t)
	dest := f.destination(models.DestinationAvailableAll)
	sub := f.subscription("agent", "payments", "refund-agent", dest.ID, "agent.deployed")
	rec := &shadowAuditRecorder{}
	ctx := audit.WithRecorder(context.Background(), rec)
	evt := matcherEvent("agent.deployed", events.ScopeAgent, "payments", "refund-agent", "")
	f.dispatcher.handleEvent(ctx, publish(t, evt))
	body := f.bus.enqueued[evt.ID+":"+dest.ID.String()]
	require.NotNil(t, body)

	// Skipped: the subscription was disabled since.
	disabled := f.subscriptions[sub.ID]
	disabled.Enabled = false
	f.subscriptions[sub.ID] = disabled
	f.dispatcher.handleDelivery(ctx, &answeredMessage{data: body, attempt: 1})
	assert.Equal(t, models.EventDeliverySkipped, f.recorded[len(f.recorded)-1].Status)
	skipped := rec.only(t, audit.ActionSystemEventDelivery)
	assert.Equal(t, audit.OutcomeFailure, skipped.Outcome, "the event was never delivered")
	assert.Equal(t, models.EventDeliverySkipped, skipped.Details["status"])
	assert.Equal(t, "unsubscribed", skipped.Details["reason"])
	assert.Equal(t, dest.ID.String(), skipped.ResourceID)
	assertShadowRecordSafe(t, skipped)
	rec.events = nil

	// Unreadable: the destination's kind has no driver.
	f.subscriptions[sub.ID] = sub
	key := deliveryKey(dest.ID, evt.ID)
	row := f.deliveries[key]
	row.Status = models.EventDeliveryPending
	f.deliveries[key] = row
	broken := f.destinations[dest.ID]
	broken.Kind = "no-such-kind"
	f.destinations[dest.ID] = broken
	f.dispatcher.handleDelivery(ctx, &answeredMessage{data: body, attempt: 1})
	e := rec.only(t, audit.ActionSystemEventDelivery)
	assert.Equal(t, audit.OutcomeFailure, e.Outcome)
	assert.Equal(t, models.EventDeliveryFailed, e.Details["status"])
	assertShadowRecordSafe(t, e)
}

func TestEventDestinationTest_IsRecordedWithoutTheReply(t *testing.T) {
	f := newDispatcherFixture(t)
	dest := f.destination(models.DestinationAvailableAll)
	svc := NewEventDestinationService(f.repo, eventdestinations.NewRegistry(f.driver), testEventKey, discardSlog())
	rec := &shadowAuditRecorder{}
	f.driver.result = eventdestinations.Result{StatusCode: http.StatusForbidden, Err: errors.New("bad signature secret=s3cr3t")}

	out, err := svc.Test(audit.WithRecorder(context.Background(), rec), "ou-1", dest.ID)
	require.NoError(t, err)
	assert.False(t, out.Delivered)

	e := rec.only(t, audit.ActionEventDestinationTest)
	assert.Equal(t, audit.OutcomeFailure, e.Outcome)
	assert.Equal(t, false, e.Details["delivered"])
	assert.Equal(t, http.StatusForbidden, e.Details["statusCode"])
	assert.Equal(t, dest.ID.String(), e.ResourceID)
	assertShadowRecordSafe(t, e, "s3cr3t", "bad signature")
}

// alertQueueRepo is a monitor alert repository that keeps the deliveries
// QueueAlerts queues, once per alert, event and notification kind, as the real
// one does (one per destination; this alert has destinations destinations).
func alertQueueRepo(alert models.MonitorAlert, destinations int) *repomocks.MonitorAlertRepositoryMock {
	var deliveries []models.EventDelivery
	seen := map[string]bool{}
	return &repomocks.MonitorAlertRepositoryMock{
		ListAlertsFunc: func(context.Context, uuid.UUID) ([]models.MonitorAlert, error) {
			return []models.MonitorAlert{alert}, nil
		},
		QueueAlertsFunc: func(_ context.Context, a *models.MonitorAlert, ns []models.Notification, e events.Event) error {
			for _, n := range ns {
				for d := 0; d < destinations; d++ {
					key := fmt.Sprintf("%s|%s|%d", e.ID, n.Kind, d)
					if seen[key] {
						continue
					}
					seen[key] = true
					id := a.ID
					deliveries = append(deliveries, models.EventDelivery{MonitorAlertID: &id, SourceEventID: e.ID})
				}
			}
			return nil
		},
		AlertDeliveriesFunc: func(_ context.Context, source string) ([]models.EventDelivery, error) {
			var out []models.EventDelivery
			for _, d := range deliveries {
				if d.SourceEventID == source {
					out = append(out, d)
				}
			}
			return out, nil
		},
		UpdateAlertBreachedFunc: func(context.Context, uuid.UUID, []string, time.Time) error { return nil },
	}
}

// alertsWithQueue is newTestMonitorAlerts with an in-memory bus, for tests whose
// alerts queue deliveries.
func alertsWithQueue(repo *repomocks.MonitorAlertRepositoryMock) *monitorAlertProcessor {
	p := newTestMonitorAlerts(repo)
	p.bus = &queueBus{enqueued: map[string][]byte{}}
	return p
}

func TestMonitorAlerts_RecordsAnAlertThatFired(t *testing.T) {
	monitorID := uuid.New()
	threshold := models.ScoreThreshold{
		Evaluator: "Helpfulness", Aggregation: "mean", Operator: models.ThresholdBelow, Value: 0.7,
	}
	alert := models.MonitorAlert{ID: uuid.New(), OUID: "ou-1", MonitorID: monitorID, Thresholds: []models.ScoreThreshold{threshold}}
	repo := alertQueueRepo(alert, 2)
	rec := &shadowAuditRecorder{}
	ctx := audit.WithRecorder(context.Background(), rec)

	// Above the threshold: nothing fires, nothing is recorded.
	alertsWithQueue(repo).handleEvent(ctx, &answeredMessage{
		data: monitorRunEventBytes(t, events.TypeMonitorRunSucceeded, monitorID, scoresData("Helpfulness", 0.9)),
	})
	assert.Empty(t, rec.events)

	// Below it: the alert fires.
	breach := monitorRunEventBytes(t, events.TypeMonitorRunSucceeded, monitorID, scoresData("Helpfulness", 0.62))
	alertsWithQueue(repo).handleEvent(ctx, &answeredMessage{data: breach})
	e := rec.only(t, audit.ActionSystemMonitorAlertFired)
	assert.Equal(t, "ou-1", e.OUID)
	assert.Equal(t, "proj", e.ProjectName)
	assert.Equal(t, "dev", e.Environment)
	assert.Equal(t, "agent", e.Details["agentName"])
	assert.Equal(t, audit.ResourceMonitorAlert, e.ResourceType)
	assert.Equal(t, alert.ID.String(), e.ResourceID)
	assert.Equal(t, monitorID.String(), e.Details["monitorId"])
	assert.Equal(t, "evt_monrun_1", e.Details["eventId"])
	assert.Equal(t, 1, e.Details["notifications"])
	assert.Equal(t, 2, e.Details["deliveries"], "one per destination")
	assert.Equal(t, []string{threshold.Key()}, e.Details["breachedThresholds"])
	assertShadowRecordSafe(t, e)
}

// A redelivered run event re-evaluates the alert, but queues nothing new: the
// alert is recorded once.
func TestMonitorAlerts_RedeliveredRunEventRecordsTheAlertOnce(t *testing.T) {
	monitorID := uuid.New()
	alert := models.MonitorAlert{ID: uuid.New(), OUID: "ou-1", MonitorID: monitorID, NotifyOnSuccess: true}
	repo := alertQueueRepo(alert, 1)
	rec := &shadowAuditRecorder{}
	ctx := audit.WithRecorder(context.Background(), rec)
	data := monitorRunEventBytes(t, events.TypeMonitorRunSucceeded, monitorID, scoresData("Helpfulness", 0.9))
	for i := 0; i < 3; i++ {
		alertsWithQueue(repo).handleEvent(ctx, &answeredMessage{data: data, attempt: i + 1})
	}
	rec.only(t, audit.ActionSystemMonitorAlertFired)
}

// An alert whose destinations were all deleted queues nothing, so it is not
// recorded as fired.
func TestMonitorAlerts_NoDeliveryNoRecord(t *testing.T) {
	monitorID := uuid.New()
	alert := models.MonitorAlert{ID: uuid.New(), OUID: "ou-1", MonitorID: monitorID, NotifyOnSuccess: true}
	rec := &shadowAuditRecorder{}
	alertsWithQueue(alertQueueRepo(alert, 0)).handleEvent(audit.WithRecorder(context.Background(), rec),
		&answeredMessage{data: monitorRunEventBytes(t, events.TypeMonitorRunSucceeded, monitorID, scoresData("Helpfulness", 0.9))})
	assert.Empty(t, rec.events)
}

func TestMonitorAlerts_NothingIsRecordedWhenTheAlertCannotBeQueued(t *testing.T) {
	monitorID := uuid.New()
	alert := models.MonitorAlert{ID: uuid.New(), OUID: "ou-1", MonitorID: monitorID, NotifyOnSuccess: true}
	repo := &repomocks.MonitorAlertRepositoryMock{
		ListAlertsFunc: func(context.Context, uuid.UUID) ([]models.MonitorAlert, error) {
			return []models.MonitorAlert{alert}, nil
		},
		QueueAlertsFunc: func(context.Context, *models.MonitorAlert, []models.Notification, events.Event) error {
			return errors.New("db down")
		},
	}
	rec := &shadowAuditRecorder{}
	msg := &answeredMessage{data: monitorRunEventBytes(t, events.TypeMonitorRunSucceeded, monitorID, scoresData("Helpfulness", 0.9))}
	newTestMonitorAlerts(repo).handleEvent(audit.WithRecorder(context.Background(), rec), msg)
	assert.Equal(t, "retry", msg.outcome)
	assert.Empty(t, rec.events)
}

// A destination deleted, with its delivery log, while a delivery was still
// queued: the event is never sent, and the trail says so, with the org taken
// from the event as fan-out recorded it.
func TestEventDispatcher_DeletedDestinationRecordsTheSkippedDelivery(t *testing.T) {
	f := newDispatcherFixture(t)
	dest := f.destination(models.DestinationAvailableAll)
	f.subscription("agent", "payments", "refund-agent", dest.ID, "agent.deployed")
	rec := &shadowAuditRecorder{}
	ctx := audit.WithRecorder(context.Background(), rec)
	evt := matcherEvent("agent.deployed", events.ScopeAgent, "payments", "refund-agent", "")
	f.dispatcher.handleEvent(ctx, publish(t, evt))
	body := f.bus.enqueued[evt.ID+":"+dest.ID.String()]
	require.NotNil(t, body)

	delete(f.destinations, dest.ID)
	delete(f.deliveries, deliveryKey(dest.ID, evt.ID))
	f.dispatcher.handleDelivery(ctx, &answeredMessage{data: body, attempt: 1})

	e := rec.only(t, audit.ActionSystemEventDelivery)
	assert.Equal(t, audit.OutcomeFailure, e.Outcome)
	assert.Equal(t, evt.OrgID, e.OUID, "the org-scoped audit API finds it")
	assert.Equal(t, dest.ID.String(), e.ResourceID)
	assert.Equal(t, models.EventDeliverySkipped, e.Details["status"])
	assert.Equal(t, "destination-deleted", e.Details["reason"])
	assert.Equal(t, evt.ID, e.Details["eventId"])
	assert.Equal(t, "refund-agent", e.Details["agentName"])
	for _, unknown := range []string{"attempts", "subscriptions", "monitorAlert", "destinationKind", "statusCode"} {
		assert.NotContains(t, e.Details, unknown, "went with the deleted delivery row; not recorded as zero")
	}
	assertShadowRecordSafe(t, e)
}

// The destination deleted after its delivery row was read: the row's counts
// are recorded, the destination's kind and a reply status, which nothing
// knows, are not.
func TestEventDispatcher_DestinationDeletedAfterTheRowWasReadRecordsWhatTheRowKnows(t *testing.T) {
	f := newDispatcherFixture(t)
	dest := f.destination(models.DestinationAvailableAll)
	f.subscription("agent", "payments", "refund-agent", dest.ID, "agent.deployed")
	rec := &shadowAuditRecorder{}
	ctx := audit.WithRecorder(context.Background(), rec)
	evt := matcherEvent("agent.deployed", events.ScopeAgent, "payments", "refund-agent", "")
	f.dispatcher.handleEvent(ctx, publish(t, evt))
	body := f.bus.enqueued[evt.ID+":"+dest.ID.String()]
	require.NotNil(t, body)

	delete(f.destinations, dest.ID)
	f.dispatcher.handleDelivery(ctx, &answeredMessage{data: body, attempt: 1})

	e := rec.only(t, audit.ActionSystemEventDelivery)
	assert.Equal(t, audit.OutcomeFailure, e.Outcome)
	assert.Equal(t, dest.ID.String(), e.ResourceID)
	assert.Equal(t, models.EventDeliverySkipped, e.Details["status"])
	assert.Equal(t, "destination-deleted", e.Details["reason"])
	assert.Equal(t, 0, e.Details["attempts"], "the row was read: nothing had been sent")
	assert.Equal(t, 1, e.Details["subscriptions"])
	assert.NotContains(t, e.Details, "destinationKind")
	assert.NotContains(t, e.Details, "statusCode")
	assertShadowRecordSafe(t, e)
}

// A missing delivery row whose destination still exists (a pruned row, or a
// redelivered job already delivered) is not recorded as a skipped delivery.
func TestEventDispatcher_MissingDeliveryRowAloneIsNotASkip(t *testing.T) {
	f := newDispatcherFixture(t)
	dest := f.destination(models.DestinationAvailableAll)
	f.subscription("agent", "payments", "refund-agent", dest.ID, "agent.deployed")
	rec := &shadowAuditRecorder{}
	ctx := audit.WithRecorder(context.Background(), rec)
	evt := matcherEvent("agent.deployed", events.ScopeAgent, "payments", "refund-agent", "")
	f.dispatcher.handleEvent(ctx, publish(t, evt))
	body := f.bus.enqueued[evt.ID+":"+dest.ID.String()]
	require.NotNil(t, body)

	delete(f.deliveries, deliveryKey(dest.ID, evt.ID))
	f.dispatcher.handleDelivery(ctx, &answeredMessage{data: body, attempt: 1})

	assert.Empty(t, rec.events, "the destination is still there; nothing says the event was never delivered")
}

// A delivery prune fails because its job was lost is recorded as failed, with
// reason lost: otherwise the trail never shows how it ended. The destination
// is named when it can be read and known by its id when it is gone, and a
// reply status is recorded only if an attempt got one.
func TestEventDispatcher_LostDeliveriesAreRecordedWhenPruneFailsThem(t *testing.T) {
	f := newDispatcherFixture(t)
	dest := f.destination(models.DestinationAvailableAll)
	gone := uuid.New()
	alert := uuid.New()
	replied := http.StatusBadGateway
	f.repo.FailStaleDeliveriesFunc = func(context.Context, time.Time, string) ([]models.EventDelivery, error) {
		return []models.EventDelivery{
			{
				OUID: dest.OUID, DestinationID: dest.ID, EventID: "evt-1", EventType: "agent.deployed",
				EventScope: "agent", ProjectName: "payments", AgentName: "refund-agent", Environment: "dev",
				SubscriptionIDs: []string{"s1"}, Attempts: 2, ResponseCode: &replied, Status: models.EventDeliveryFailed,
			},
			{
				OUID: dest.OUID, DestinationID: gone, EventID: "evt-2", EventType: "monitor.alert.fired",
				EventScope: "agent", MonitorAlertID: &alert, Status: models.EventDeliveryFailed,
			},
		}, nil
	}
	rec := &shadowAuditRecorder{}
	f.dispatcher.prune(audit.WithRecorder(context.Background(), rec))

	require.Len(t, rec.events, 2)
	byEvent := map[string]audit.Event{}
	for _, e := range rec.events {
		assert.Equal(t, audit.ActionSystemEventDelivery, e.Action)
		assert.Equal(t, audit.OutcomeFailure, e.Outcome)
		assert.Equal(t, dest.OUID, e.OUID, "the org-scoped audit API finds it")
		assert.Equal(t, models.EventDeliveryFailed, e.Details["status"])
		assert.Equal(t, "lost", e.Details["reason"])
		assertShadowRecordSafe(t, e)
		byEvent[fmt.Sprint(e.Details["eventId"])] = e
	}
	named := byEvent["evt-1"]
	assert.Equal(t, dest.ID.String(), named.ResourceID)
	assert.Equal(t, dest.Name, named.ResourceName)
	assert.Equal(t, dest.Kind, named.Details["destinationKind"])
	assert.Equal(t, 2, named.Details["attempts"])
	assert.Equal(t, http.StatusBadGateway, named.Details["statusCode"])
	assert.Equal(t, "payments", named.ProjectName)
	assert.Equal(t, "dev", named.Environment)

	unknown := byEvent["evt-2"]
	assert.Equal(t, gone.String(), unknown.ResourceID)
	assert.NotContains(t, unknown.Details, "destinationKind", "a deleted destination is known by its id")
	assert.NotContains(t, unknown.Details, "statusCode", "no attempt got a reply")
	assert.Equal(t, true, unknown.Details["monitorAlert"])
}
