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

func TestMonitorAlerts_RecordsAnAlertThatFired(t *testing.T) {
	monitorID := uuid.New()
	threshold := models.ScoreThreshold{
		Evaluator: "Helpfulness", Aggregation: "mean", Operator: models.ThresholdBelow, Value: 0.7,
	}
	alert := models.MonitorAlert{ID: uuid.New(), OUID: "ou-1", MonitorID: monitorID, Thresholds: []models.ScoreThreshold{threshold}}
	repo := &repomocks.MonitorAlertRepositoryMock{
		ListAlertsFunc: func(context.Context, uuid.UUID) ([]models.MonitorAlert, error) {
			return []models.MonitorAlert{alert}, nil
		},
		QueueAlertsFunc: func(context.Context, *models.MonitorAlert, []models.Notification, events.Event) error {
			return nil
		},
		UpdateAlertBreachedFunc: func(context.Context, uuid.UUID, []string, time.Time) error { return nil },
	}
	rec := &shadowAuditRecorder{}
	ctx := audit.WithRecorder(context.Background(), rec)

	// Above the threshold: nothing fires, nothing is recorded.
	newTestMonitorAlerts(repo).handleEvent(ctx, &answeredMessage{
		data: monitorRunEventBytes(t, events.TypeMonitorRunSucceeded, monitorID, scoresData("Helpfulness", 0.9)),
	})
	assert.Empty(t, rec.events)

	// Below it: the alert fires.
	newTestMonitorAlerts(repo).handleEvent(ctx, &answeredMessage{
		data: monitorRunEventBytes(t, events.TypeMonitorRunSucceeded, monitorID, scoresData("Helpfulness", 0.62)),
	})
	e := rec.only(t, audit.ActionSystemMonitorAlertFired)
	assert.Equal(t, "ou-1", e.OUID)
	assert.Equal(t, "proj", e.ProjectName)
	assert.Equal(t, "agent", e.Details["agentName"])
	assert.Equal(t, "dev", e.Environment)
	assert.Equal(t, audit.ResourceMonitorAlert, e.ResourceType)
	assert.Equal(t, alert.ID.String(), e.ResourceID)
	assert.Equal(t, monitorID.String(), e.Details["monitorId"])
	assert.Equal(t, "evt_monrun_1", e.Details["eventId"])
	assert.Equal(t, 1, e.Details["notifications"])
	assert.Equal(t, []string{threshold.Key()}, e.Details["breachedThresholds"])
	assertShadowRecordSafe(t, e)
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
