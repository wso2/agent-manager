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

package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

const (
	// reportTick is how often the reports amp-api hasn't confirmed are sent again.
	reportTick = 15 * time.Second
	// maxReportsPerSend bounds the reports one send takes, oldest first; the rest go with the next.
	maxReportsPerSend = 100
	// maxRunReportBytes is the largest a run report may be as JSON: with its ID and kind it fits one message to amp-api.
	maxRunReportBytes = obsproto.MaxPlaneMessageBytes - 1024
	// errTotalsTooLarge is the error of a report whose totals were left out.
	errTotalsTooLarge = "the run's totals are too large to report"
)

// RunReports tells amp-api how each run ended. An ended run's report is made from the run in the plane's database and
// sent until amp-api confirms it, so a report made while amp-api is away arrives once it is back.
type RunReports struct {
	db *gorm.DB
	// send sends amp-api a message it confirms with the same ID.
	send func(ctx context.Context, id, kind string, body any) error
	log  *slog.Logger
}

// NewRunReports reports the ended runs in db with send, the channel's SendForConfirm.
func NewRunReports(db *gorm.DB, send func(ctx context.Context, id, kind string, body any) error, log *slog.Logger) *RunReports {
	return &RunReports{db: db, send: send, log: log}
}

// Run sends the waiting reports every reportTick until ctx ends.
func (r *RunReports) Run(ctx context.Context) {
	t := time.NewTicker(reportTick)
	defer t.Stop()
	for {
		if err := r.Send(ctx); err != nil && ctx.Err() == nil && !errors.Is(err, errNotConnected) {
			r.log.WarnContext(ctx, "observability-query: sending run reports to amp-api failed; trying again", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Send sends the report of each ended run amp-api hasn't confirmed, oldest first. A report that can't be sent waits
// for the next send and those after it still go; only a closed channel stops the send.
func (r *RunReports) Send(ctx context.Context) error {
	db := r.db.WithContext(ctx)
	var runs []runRow
	if err := db.Where("reported = ? AND completed_at IS NOT NULL", false).Order("completed_at, id").Limit(maxReportsPerSend).Find(&runs).Error; err != nil {
		return err
	}
	ids := make([]string, len(runs))
	for i, run := range runs {
		ids[i] = run.ID
	}
	byRun, err := runTotals(db, ids)
	if err != nil {
		return err
	}
	next, err := nextRuns(db, runs)
	if err != nil {
		return err
	}
	var failed error
	for _, run := range runs {
		err := r.send(ctx, run.ID, obsproto.KindRunReport, run.report(byRun[run.ID], next[run.MonitorID]))
		if errors.Is(err, errNotConnected) {
			return err
		}
		if err != nil && failed == nil {
			failed = fmt.Errorf("the report of run %s: %w", run.ID, err)
		}
	}
	return failed
}

// Confirmed handles amp-api's confirm of a run report: the run's report is sent no more.
func (r *RunReports) Confirmed(ctx context.Context, msg obsproto.Message) error {
	if !isUUID(msg.ID) {
		return nil
	}
	return r.db.WithContext(ctx).Model(&runRow{}).Where("id = ? AND reported = ?", msg.ID, false).Update("reported", true).Error
}

// nextRuns is when each started future monitor of runs runs next, by monitor.
func nextRuns(db *gorm.DB, runs []runRow) (map[string]*time.Time, error) {
	out := map[string]*time.Time{}
	if len(runs) == 0 {
		return out, nil
	}
	ids := make([]string, len(runs))
	for i, run := range runs {
		ids[i] = run.MonitorID
	}
	var monitors []monitorCopy
	if err := db.Select("id", "next_run_at").Where("id IN ? AND kind = ? AND started = ? AND next_run_at IS NOT NULL", ids, monitorFuture, true).
		Find(&monitors).Error; err != nil {
		return nil, err
	}
	for _, m := range monitors {
		at := m.NextRunAt.UTC()
		out[m.ID] = &at
	}
	return out, nil
}

// report is the ended run's report, with its totals and when its monitor runs next. Totals that would make it larger
// than maxRunReportBytes are left out and its error says so, so a report always fits one message to amp-api.
func (row runRow) report(totals []runTotalRow, next *time.Time) obsproto.RunReport {
	out := obsproto.RunReport{
		RunID: row.ID, OrgID: row.OrgID, MonitorID: row.MonitorID, State: row.State, TraceStart: row.TraceStart.UTC(), TraceEnd: row.TraceEnd.UTC(),
		StartedAt: row.StartedAt, Totals: make([]obsproto.RunTotal, 0, len(totals)), NextRunAt: next,
	}
	if row.CompletedAt != nil {
		out.CompletedAt = row.CompletedAt.UTC()
	}
	if row.Error != nil {
		out.Error = *row.Error
	}
	for _, t := range totals {
		total := obsproto.RunTotal{Evaluator: t.DisplayName, Identifier: t.Identifier, Level: t.Level, Total: t.Total, Skipped: t.Skipped, Failed: t.Failed}
		if t.MeanPPM != nil {
			mean := float64(*t.MeanPPM) / 1e6
			total.Mean = &mean
		}
		out.Totals = append(out.Totals, total)
	}
	if raw, _ := json.Marshal(out); len(raw) > maxRunReportBytes {
		out.Totals = []obsproto.RunTotal{}
		out.Error = cut(strings.TrimSuffix(errTotalsTooLarge+"; "+out.Error, "; "), maxRunError)
	}
	return out
}
