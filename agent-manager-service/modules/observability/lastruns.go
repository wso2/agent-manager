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

package observability

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	lastRunsTable = "mod_observability_last_runs"
	// maxRunError is the longest error kept of a run report.
	maxRunError = 1024
)

// lastRunRow is the newest run report a monitor's plane sent.
type lastRunRow struct {
	MonitorID   string              `gorm:"column:monitor_id;primaryKey"`
	OrgID       string              `gorm:"column:org_id"`
	RunID       string              `gorm:"column:run_id"`
	State       string              `gorm:"column:state"`
	TraceStart  time.Time           `gorm:"column:trace_start"`
	TraceEnd    time.Time           `gorm:"column:trace_end"`
	StartedAt   *time.Time          `gorm:"column:started_at"`
	CompletedAt time.Time           `gorm:"column:completed_at"`
	Error       *string             `gorm:"column:error"`
	Totals      []obsproto.RunTotal `gorm:"column:totals;serializer:json"`
	ReceivedAt  time.Time           `gorm:"column:received_at"`
	// NextRunAt is when the monitor runs next, as the report said; cleared when the monitor is started, stopped or given a new interval.
	NextRunAt *time.Time `gorm:"column:next_run_at"`
}

func (lastRunRow) TableName() string { return lastRunsTable }

// LatestRun is the last run of a monitor that observability-controller reported, with its totals for each evaluator.
type LatestRun struct {
	ID           string                  `json:"id"`
	TraceStart   time.Time               `json:"traceStart"`
	TraceEnd     time.Time               `json:"traceEnd"`
	StartedAt    *time.Time              `json:"startedAt,omitempty"`
	CompletedAt  time.Time               `json:"completedAt"`
	Status       string                  `json:"status"`
	ErrorMessage *string                 `json:"errorMessage,omitempty"`
	Scores       []EvaluatorScoreSummary `json:"scores"`
}

// EvaluatorScoreSummary is a run's totals for one evaluator, by the name it has in the monitor. aggregations always
// holds "mean": a number from 0 to 1, or null when nothing was scored.
type EvaluatorScoreSummary struct {
	EvaluatorName string         `json:"evaluatorName"`
	Level         string         `json:"level"`
	Count         int            `json:"count"`
	SkippedCount  int            `json:"skippedCount"`
	FailedCount   int            `json:"failedCount"`
	Aggregations  map[string]any `json:"aggregations"`
}

// response is the last run as the monitor routes return it, each evaluator shown by its display name in labels.
func (row lastRunRow) response(labels map[string]string) *LatestRun {
	out := &LatestRun{
		ID: row.RunID, TraceStart: row.TraceStart.UTC(), TraceEnd: row.TraceEnd.UTC(), StartedAt: row.StartedAt, CompletedAt: row.CompletedAt.UTC(),
		Status: row.State, ErrorMessage: row.Error, Scores: make([]EvaluatorScoreSummary, 0, len(row.Totals)),
	}
	for _, t := range row.Totals {
		mean := any(nil)
		if t.Mean != nil {
			mean = *t.Mean
		}
		out.Scores = append(out.Scores, EvaluatorScoreSummary{
			EvaluatorName: cmp.Or(labels[t.Evaluator], t.Evaluator), Level: t.Level, Count: t.Total, SkippedCount: t.Skipped, FailedCount: t.Failed,
			Aggregations: map[string]any{"mean": mean},
		})
	}
	return out
}

// latestRuns are the last runs of an organization's monitors, by monitor.
func latestRuns(db *gorm.DB, orgID string, monitorIDs []string) (map[string]lastRunRow, error) {
	out := map[string]lastRunRow{}
	for _, ids := range dbx.Chunks(monitorIDs) {
		var rows []lastRunRow
		if err := db.Where("org_id = ? AND monitor_id IN ?", orgID, ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.MonitorID] = row
		}
	}
	return out, nil
}

// lastRuns keeps the last run report of each monitor and sends the alerts each report raises.
type lastRuns struct {
	db     func() *gorm.DB
	hub    *hub
	log    *slog.Logger
	alerts monitorAlerts
}

// report handles a plane's run.report: the report is kept when its monitor has no newer one, and its alerts are
// queued in the same transaction, so a report sent again alerts once. A late report is not kept but still alerts. A
// report that is not one, from a plane that doesn't serve its organization, or of a monitor that is gone is dropped;
// the plane is told it was handled either way, so it stops sending it.
func (l lastRuns) report(ctx context.Context, from *planeConn, msg obsproto.Message) error {
	row, ok := readRunReport(msg)
	if !ok {
		l.log.WarnContext(ctx, "observability: a plane sent a run report that is not one; dropped", "plane", from.plane, "message", msg.ID)
		return nil
	}
	serving, err := l.hub.planeFor(ctx, l.db(), row.OrgID)
	if err != nil {
		return err
	}
	if serving != from.plane {
		l.log.WarnContext(ctx, "observability: a plane sent a run report for an organization it doesn't serve; dropped", "plane", from.plane, "org", row.OrgID)
		return nil
	}
	row.ReceivedAt = dbx.Now()
	// The core is read before the transaction; the rules and channels are read in it, after the monitor's lock.
	target, alerting, err := l.alerts.target(ctx, l.db().WithContext(ctx), row)
	if err != nil {
		return fmt.Errorf("looking up what the run report's alerts name: %w", err)
	}
	err = l.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked so two reports of one monitor are kept one after the other.
		if err := dbx.LockRow(tx, monitorsTable, "updated_at", "org_id = ? AND id = ?", row.OrgID, row.MonitorID); err != nil {
			return err
		}
		var held []lastRunRow
		if err := tx.Where("monitor_id = ?", row.MonitorID).Find(&held).Error; err != nil {
			return err
		}
		switch {
		case len(held) == 0:
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		case held[0].RunID == row.RunID:
			// Kept already, and its alerts queued with it.
			return nil
		case held[0].CompletedAt.After(row.CompletedAt):
			// Late: a newer run is kept, but this one's alerts still go out, under IDs that send each once.
		default:
			if err := tx.Model(&lastRunRow{}).Where("monitor_id = ?", row.MonitorID).Select("*").Updates(&row).Error; err != nil {
				return err
			}
		}
		if !alerting {
			return nil
		}
		alerts, err := l.alerts.of(tx, row, target)
		if err != nil {
			return err
		}
		return l.alerts.queue(ctx, tx, alerts)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("keeping the run report: %w", err)
	}
	return nil
}

// clearNextRun forgets, in tx, when the monitor runs next: the next report says it again.
func clearNextRun(tx *gorm.DB, orgID, monitorID string) error {
	return tx.Model(&lastRunRow{}).Where("org_id = ? AND monitor_id = ?", orgID, monitorID).Update("next_run_at", nil).Error
}

// readRunReport is the report a run.report message holds, as its row; false when the message holds no good report.
func readRunReport(msg obsproto.Message) (lastRunRow, bool) {
	var rep obsproto.RunReport
	if json.Unmarshal(msg.Body, &rep) != nil {
		return lastRunRow{}, false
	}
	switch {
	case rep.RunID != msg.ID, !isUUID(rep.RunID), !isUUID(rep.OrgID), !isUUID(rep.MonitorID):
		return lastRunRow{}, false
	case rep.State != obsproto.RunSuccess && rep.State != obsproto.RunFailed:
		return lastRunRow{}, false
	case rep.CompletedAt.IsZero(), rep.TraceStart.IsZero(), !rep.TraceEnd.After(rep.TraceStart), len(rep.Totals) > maxMonitorEvaluators:
		return lastRunRow{}, false
	}
	for _, t := range rep.Totals {
		if !lengthOK(t.Evaluator, 1, 128) || len(t.Identifier) > 128 || len(t.Level) > 16 ||
			t.Total < 0 || t.Skipped < 0 || t.Failed < 0 || (t.Mean != nil && (*t.Mean < 0 || *t.Mean > 1)) {
			return lastRunRow{}, false
		}
	}
	row := lastRunRow{
		MonitorID: rep.MonitorID, OrgID: rep.OrgID, RunID: rep.RunID, State: rep.State,
		TraceStart: rep.TraceStart.UTC().Truncate(time.Microsecond), TraceEnd: rep.TraceEnd.UTC().Truncate(time.Microsecond),
		CompletedAt: rep.CompletedAt.UTC().Truncate(time.Microsecond), Totals: rep.Totals,
	}
	if row.Totals == nil {
		row.Totals = []obsproto.RunTotal{}
	}
	if rep.StartedAt != nil {
		at := rep.StartedAt.UTC().Truncate(time.Microsecond)
		row.StartedAt = &at
	}
	if rep.NextRunAt != nil {
		at := rep.NextRunAt.UTC().Truncate(time.Microsecond)
		row.NextRunAt = &at
	}
	if rep.Error != "" {
		message := []rune(rep.Error)
		kept := string(message[:min(len(message), maxRunError)])
		row.Error = &kept
	}
	return row, true
}
