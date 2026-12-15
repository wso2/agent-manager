// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

const monitorAlertFanoutConsumer = events.MonitorAlertFanoutConsumer

// MonitorAlertProcessor evaluates runs and queues durable destination deliveries.
type MonitorAlertProcessor interface {
	Start(ctx context.Context) error
	Stop() error
}

type monitorAlertProcessor struct {
	bus  events.Bus
	repo repositories.MonitorAlertRepository

	logger *slog.Logger

	sub events.Subscription

	cancel context.CancelFunc
}

// NewMonitorAlertProcessor creates the monitor alert processor. bus may be
// nil (events off), in which case Start does nothing.
func NewMonitorAlertProcessor(
	bus events.Bus,
	repo repositories.MonitorAlertRepository,

	logger *slog.Logger,
) MonitorAlertProcessor {
	return &monitorAlertProcessor{
		bus:  bus,
		repo: repo,

		logger: logger.With("component", "monitor-alerting"),
	}
}

func (n *monitorAlertProcessor) Start(ctx context.Context) error {
	if n.bus == nil {
		n.logger.Info("Monitor alerting not started: events are off")
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	n.cancel = cancel

	sub, err := n.bus.SubscribeEvents(runCtx, monitorAlertFanoutConsumer, func(msg events.Message) {
		n.handleEvent(runCtx, msg)
	})
	if err != nil {
		cancel()
		return fmt.Errorf("failed to consume events: %w", err)
	}
	n.sub = sub

	n.logger.Info("Monitor alerting started")
	return nil
}

func (n *monitorAlertProcessor) Stop() error {
	if n.cancel != nil {
		n.cancel()
	}
	if n.sub != nil {
		n.sub.Stop()
	}

	return nil
}

// handleEvent evaluates the shared alerts for a monitor run.
func (n *monitorAlertProcessor) handleEvent(ctx context.Context, msg events.Message) {
	var e events.Event
	if err := json.Unmarshal(msg.Data(), &e); err != nil || e.ID == "" {
		n.logger.Error("Dropping malformed event", "error", err)
		_ = msg.Drop()
		return
	}
	run, ok := parseMonitorRunEvent(e, msg.Data())
	if !ok {
		_ = msg.Ack() // not about a monitor run
		return
	}
	log := n.logger.With("eventId", e.ID, "monitorId", run.MonitorID)

	alerts, err := n.repo.ListAlerts(ctx, run.MonitorID)
	if err != nil {
		log.Error("Failed to load monitor alerts; will retry", "error", err)
		n.retry(msg, log)
		return
	}
	for i := range alerts {
		w := &alerts[i]
		if w.OUID != run.OrgID {
			continue
		}
		var fired *alertOutcome
		queued := 0
		err := n.repo.WithAlert(ctx, w.ID, func(current *models.MonitorAlert, txRepo repositories.MonitorAlertRepository) error {
			fired, queued = nil, 0
			if current.OUID != run.OrgID {
				return nil
			}
			outcome := evaluateAlert(current, run)
			// Counted under the alert's lock, before and after: a redelivered
			// run event re-evaluates the alert, but QueueAlerts queues each
			// delivery once, so only deliveries new to this pass are a firing.
			before := 0
			if len(outcome.Notifications) > 0 {
				var err error
				if before, err = alertDeliveryCount(ctx, txRepo, e.ID, current.ID); err != nil {
					return err
				}
			}
			if err := txRepo.QueueAlerts(ctx, current, outcome.Notifications, e); err != nil {
				return err
			}
			if outcome.Evaluated {
				if err := txRepo.UpdateAlertBreached(ctx, current.ID, outcome.Breached, run.Time); err != nil {
					return err
				}
			}
			if len(outcome.Notifications) > 0 {
				after, err := alertDeliveryCount(ctx, txRepo, e.ID, current.ID)
				if err != nil {
					return err
				}
				if after > before {
					fired, queued = &outcome, after-before
				}
			}
			return nil
		})
		if err != nil {
			log.Error("Failed to evaluate monitor alert; will retry", "alertId", w.ID, "error", err)
			n.retry(msg, log)
			return
		}
		if fired != nil {
			recordMonitorAlertFired(ctx, w, run, fired, queued)
		}
	}
	deliveries, err := n.repo.AlertDeliveries(ctx, e.ID)
	if err != nil {
		log.Error("Failed to load monitor alert deliveries; will retry", "error", err)
		n.retry(msg, log)
		return
	}
	for _, delivery := range deliveries {
		body, err := json.Marshal(eventDeliveryJob{DestinationID: delivery.DestinationID.String(), Event: delivery.Payload})
		if err != nil {
			log.Error("Failed to encode monitor alert delivery; will retry", "destinationId", delivery.DestinationID, "error", err)
			n.retry(msg, log)
			return
		}
		if err := n.bus.Enqueue(ctx, events.QueueEventDeliveries, delivery.EventID+":"+delivery.DestinationID.String(), body); err != nil {
			log.Error("Failed to queue monitor alert delivery; will retry", "destinationId", delivery.DestinationID, "error", err)
			n.retry(msg, log)
			return
		}
	}
	_ = msg.Ack()
}

// systemActorMonitorAlerts is the audit actor of monitor alerting.
const systemActorMonitorAlerts = "system:monitor-alerts"

// alertDeliveryCount is the number of deliveries queued for one alert from one
// run event.
func alertDeliveryCount(ctx context.Context, repo repositories.MonitorAlertRepository, sourceEventID string, alertID uuid.UUID) (int, error) {
	deliveries, err := repo.AlertDeliveries(ctx, sourceEventID)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range deliveries {
		if id := deliveries[i].MonitorAlertID; id != nil && *id == alertID {
			n++
		}
	}
	return n, nil
}

// recordMonitorAlertFired records an alert a monitor run triggered, after its
// new deliveries were committed to the queue: queued is how many (one per
// notification and destination). Each delivery is then recorded by the event
// dispatcher (system:event-delivery). A redelivered run event queues nothing
// new and records nothing.
func recordMonitorAlertFired(ctx context.Context, w *models.MonitorAlert, run monitorRunEvent, outcome *alertOutcome, queued int) {
	opts := []audit.Option{
		audit.Org(run.OrgID),
		audit.Resource(audit.ResourceMonitorAlert, w.ID.String()),
		audit.Actor(audit.ActorSystem, systemActorMonitorAlerts, ""),
		audit.SurfaceOpt(audit.SurfaceSystem),
		audit.Detail("alertId", w.ID.String()),
		audit.Detail("monitorId", run.MonitorID.String()),
		audit.Detail("monitorName", run.Monitor.Name),
		audit.Detail("eventId", run.EventID),
		audit.Detail("notifications", len(outcome.Notifications)),
		audit.Detail("deliveries", queued),
		audit.Detail("breachedThresholds", append([]string{}, outcome.Breached...)),
		audit.Detail("runFailed", run.Failed),
	}
	if run.Project != "" {
		opts = append(opts, audit.Project(run.Project))
	}
	if run.Agent != "" {
		opts = append(opts, audit.Detail("agentName", run.Agent))
	}
	if run.Environment != "" {
		opts = append(opts, audit.Environment(run.Environment))
	}
	audit.Record(ctx, audit.ActionSystemMonitorAlertFired, opts...)
}

// retry hands msg back for another evaluation, waiting longer each time as
// the event fan-out does. On the bus's last delivery the event is dropped
// and the loss logged: the alerts it would have sent are not sent.
func (n *monitorAlertProcessor) retry(msg events.Message, log *slog.Logger) {
	attempt := msg.Attempt()
	if attempt >= events.EventMaxDeliver {
		log.Error("Giving up on monitor alert evaluation; its alerts will not be sent", "attempts", attempt)
		_ = msg.Drop()
		return
	}
	_ = msg.Retry(eventFanoutDelay(attempt))
}
