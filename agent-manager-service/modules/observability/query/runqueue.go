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
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	runsTable      = "mod_observability_runs"
	runTotalsTable = "mod_observability_run_totals"
)

// A run's states: made and waiting, taken by a runner, and how it ended.
const (
	runPending = "pending"
	runRunning = "running"
	runSuccess = "success"
	runFailed  = "failed"
)

const (
	// runLease is how long a taken run is its holder's unless it asks again.
	runLease = 2 * time.Minute
	// runWait is how long a run may wait for its first start.
	runWait = 30 * time.Minute
	// runTime is how long a future monitor's run may take from its first start.
	runTime = 30 * time.Minute
	// pastRunTime is how long a past monitor's run, also a rerun of one, may take from its first start.
	pastRunTime = 6 * time.Hour
	// maxPastRuns is how many past monitors' runs one observability-query scores at once, so future monitors keep slots.
	maxPastRuns = 2
	// maxRunAttempts is how many times a run is taken before it fails.
	maxRunAttempts = 3
	// maxWaitingRuns is how many pending runs a monitor may have. While it has
	// them it gets no new run, and its next run's window grows to cover the wait.
	maxWaitingRuns = 5
	// maxRunError is the error column's size.
	maxRunError = 1024
	// totalsBatch is how many totals rows one insert holds.
	totalsBatch = 200
	// runOrder is the order runs are taken in: first those of the organization with the fewest runs running, so one
	// organization's many runs don't hold back another's, then oldest first.
	runOrder = "(SELECT COUNT(*) FROM " + runsTable + " o WHERE o.org_id = " + runsTable + ".org_id AND o.state = '" + runRunning + "'), created_at, id"
	// pastRun matches the runs of past monitors.
	pastRun = "EXISTS (SELECT 1 FROM " + monitorCopiesTable + " m WHERE m.id = " + runsTable + ".monitor_id AND m.kind = '" + monitorPast + "')"
)

// Why the queue fails a run on its own.
const (
	errNotStarted       = "no runner started the run within 30 minutes: the evaluation runner may not be running"
	errOlderNotStarted  = "an older run of the monitor found no runner within 30 minutes"
	errTooLong          = "the run did not finish within 30 minutes"
	errPastTooLong      = "the run did not finish within 6 hours"
	errNoReport         = "the run was started 3 times and never finished"
	errMonitorStopped   = "the monitor was stopped before the run started"
	errStoppedInRunning = "the monitor was stopped while the run was running"
)

var (
	// errTooManyWaiting is a run refused because its monitor has maxWaitingRuns runs waiting.
	errTooManyWaiting = errors.New("too many runs waiting")
	// errNotHeld is a run the caller no longer holds.
	errNotHeld = errors.New("the run is not running under that lease")
)

// runRow is one run of a monitor over one window. evaluators is the monitor's evaluators when the run was made.
type runRow struct {
	ID           string                      `gorm:"column:id;primaryKey"`
	OrgID        string                      `gorm:"column:org_id"`
	MonitorID    string                      `gorm:"column:monitor_id"`
	TraceStart   time.Time                   `gorm:"column:trace_start"`
	TraceEnd     time.Time                   `gorm:"column:trace_end"`
	Evaluators   []obsproto.MonitorEvaluator `gorm:"column:evaluators;serializer:json"`
	State        string                      `gorm:"column:state"`
	Attempts     int                         `gorm:"column:attempts"`
	ClaimedBy    *string                     `gorm:"column:claimed_by"`
	ClaimedUntil *time.Time                  `gorm:"column:claimed_until"`
	StartedAt    *time.Time                  `gorm:"column:started_at"`
	CompletedAt  *time.Time                  `gorm:"column:completed_at"`
	Error        *string                     `gorm:"column:error"`
	// Reported is set once amp-api confirmed the ended run's report.
	Reported  bool      `gorm:"column:reported"`
	CreatedAt time.Time `gorm:"column:created_at"`
	// Past says the run is a past monitor's; claim sets it.
	Past bool `gorm:"-"`
}

func (runRow) TableName() string { return runsTable }

// timeToRun is how long the run may take from its first start.
func (r runRow) timeToRun() time.Duration {
	if r.Past {
		return pastRunTime
	}
	return runTime
}

// runTotalRow is a run's totals for one of its evaluators, one span label and one hour of trace starts; mean_ppm is
// the mean score in millionths.
type runTotalRow struct {
	OrgID       string `gorm:"column:org_id"`
	RunID       string `gorm:"column:run_id;primaryKey"`
	DisplayName string `gorm:"column:display_name;primaryKey"`
	// SpanLabel is the scored spans' agent name or model; empty for a trace's own score.
	SpanLabel string `gorm:"column:span_label;primaryKey"`
	// Hour is the hour, in UTC, the scored traces started in.
	Hour       time.Time `gorm:"column:hour;primaryKey"`
	Identifier string    `gorm:"column:identifier"`
	Level      string    `gorm:"column:level"`
	Total      int       `gorm:"column:total"`
	Skipped    int       `gorm:"column:skipped"`
	Failed     int       `gorm:"column:failed"`
	MeanPPM    *int      `gorm:"column:mean_ppm"`
}

func (runTotalRow) TableName() string { return runTotalsTable }

// evaluatorTotal is a run's totals for one evaluator, over every span label and hour.
type evaluatorTotal struct {
	DisplayName, Identifier, Level string
	Total, Skipped, Failed         int
	// Mean is the mean of the scores, from 0 to 1; nil when none was scored.
	Mean *float64
}

// byEvaluator adds a run's totals up for each evaluator, in the rows' order.
func byEvaluator(rows []runTotalRow) []evaluatorTotal {
	var out []evaluatorTotal
	index := map[string]int{}
	scored, sums := map[string]int{}, map[string]float64{}
	for _, row := range rows {
		i, ok := index[row.DisplayName]
		if !ok {
			i = len(out)
			index[row.DisplayName] = i
			out = append(out, evaluatorTotal{DisplayName: row.DisplayName, Identifier: row.Identifier, Level: row.Level})
		}
		out[i].Total, out[i].Skipped, out[i].Failed = out[i].Total+row.Total, out[i].Skipped+row.Skipped, out[i].Failed+row.Failed
		if n := row.Total - row.Skipped - row.Failed; row.MeanPPM != nil && n > 0 {
			scored[row.DisplayName] += n
			sums[row.DisplayName] += float64(*row.MeanPPM) / 1e6 * float64(n)
		}
	}
	for i := range out {
		if n := scored[out[i].DisplayName]; n > 0 {
			mean := min(max(sums[out[i].DisplayName]/float64(n), 0), 1)
			out[i].Mean = &mean
		}
	}
	return out
}

// lockMonitor locks a monitor's row for the rest of tx, so its runs change one at a time; gorm.ErrRecordNotFound when the copy holds no such monitor.
func lockMonitor(tx *gorm.DB, orgID, monitorID string) error {
	return dbx.LockRow(tx, monitorCopiesTable, "started", "org_id = ? AND id = ?", orgID, monitorID)
}

// addPendingRun adds run as pending, unless its monitor already has maxWaitingRuns runs waiting. The caller has
// locked the monitor's row, so no other run is added between the count and the insert.
func addPendingRun(tx *gorm.DB, run runRow) error {
	var waiting int64
	if err := tx.Model(&runRow{}).Where("org_id = ? AND monitor_id = ? AND state = ?", run.OrgID, run.MonitorID, runPending).
		Count(&waiting).Error; err != nil {
		return err
	}
	if waiting >= maxWaitingRuns {
		return errTooManyWaiting
	}
	run.State = runPending
	return tx.Create(&run).Error
}

// failWaitingRuns fails a monitor's pending runs with message, so none starts after.
func failWaitingRuns(tx *gorm.DB, orgID, monitorID, message string, now time.Time) error {
	return tx.Model(&runRow{}).Where("org_id = ? AND monitor_id = ? AND state = ?", orgID, monitorID, runPending).
		Updates(map[string]any{"state": runFailed, "error": message, "completed_at": now}).Error
}

// runQueue hands the pending runs out one at a time and records how each ended.
type runQueue struct {
	db  *gorm.DB
	now func() time.Time
}

// claim takes the next pending run in runOrder whose monitor has no run running, marks it running under a new lease
// and returns it; nil when none waits. One run of a monitor runs at a time. With past false, past monitors' runs wait.
func (q runQueue) claim(ctx context.Context, past bool) (*runRow, error) {
	now := q.now()
	db := q.db.WithContext(ctx)
	claimed, err := dbx.ClaimRows(ctx, db, dbx.Claim{
		Table: runsTable, Key: []string{"id"}, Limit: 1, Now: now, Lease: runLease,
		Due: func(c *gorm.DB) *gorm.DB {
			waited := now.Add(-runWait)
			c = c.Where("state = ?", runPending).
				// Within its wait if it never started, else within its time from its first start.
				Where("((started_at IS NULL AND created_at >= ?) OR started_at >= ? OR (started_at >= ? AND "+pastRun+"))",
					waited, now.Add(-runTime), now.Add(-pastRunTime)).
				Where("NOT EXISTS (SELECT 1 FROM "+runsTable+" r WHERE r.monitor_id = "+runsTable+".monitor_id AND r.state = ?)", runRunning).
				// A monitor whose oldest waiting run expired waits for expire, which fails its other waiting runs too.
				Where("NOT EXISTS (SELECT 1 FROM "+runsTable+" r WHERE r.monitor_id = "+runsTable+".monitor_id AND r.state = ? AND r.started_at IS NULL AND r.created_at < ?)", runPending, waited)
			if !past {
				c = c.Where("NOT " + pastRun)
			}
			return c.Order(runOrder)
		},
	})
	if err != nil || len(claimed.Keys) == 0 {
		return nil, err
	}
	id := fmt.Sprint(claimed.Keys[0][0])
	var run runRow
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ? AND claimed_by = ? AND state = ?", id, claimed.Token, runPending).Take(&run).Error; err != nil {
			return err
		}
		// Under the monitor's lock, so two runners never start two of its runs.
		if err := lockMonitor(tx, run.OrgID, run.MonitorID); err != nil {
			return err
		}
		var mon monitorCopy
		if err := tx.Select("kind").Where("org_id = ? AND id = ?", run.OrgID, run.MonitorID).Take(&mon).Error; err != nil {
			return err
		}
		run.Past = mon.Kind == monitorPast
		var running int64
		if err := tx.Model(&runRow{}).Where("monitor_id = ? AND state = ?", run.MonitorID, runRunning).Count(&running).Error; err != nil {
			return err
		}
		if running > 0 {
			run = runRow{}
			return tx.Model(&runRow{}).Where("id = ? AND claimed_by = ?", id, claimed.Token).
				Updates(map[string]any{"claimed_by": nil, "claimed_until": nil}).Error
		}
		run.State, run.Attempts = runRunning, run.Attempts+1
		if run.StartedAt == nil {
			run.StartedAt = &now
		}
		// Still pending under this claim: a stop or the deadline may have failed it since it was read.
		res := tx.Model(&runRow{}).Where("id = ? AND state = ? AND claimed_by = ?", id, runPending, claimed.Token).
			Updates(map[string]any{"state": run.State, "attempts": run.Attempts, "started_at": run.StartedAt})
		if res.Error == nil && res.RowsAffected == 0 {
			run = runRow{}
		}
		return res.Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && run.ID == "") {
		// Stopped, deleted or failed by its deadline meanwhile, or another of its monitor's runs started first.
		return nil, nil //nolint:nilnil // no run to take is a value, not a failure
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// held narrows q to the run running under lease.
func held(q *gorm.DB, runID, lease string) *gorm.DB {
	return q.Where("id = ? AND claimed_by = ? AND state = ?", runID, lease, runRunning)
}

// extend keeps a running run its holder's for another runLease, and returns when the lease now ends.
func (q runQueue) extend(ctx context.Context, runID, lease string) (time.Time, error) {
	until := q.now().Add(runLease)
	res := held(q.db.WithContext(ctx).Model(&runRow{}), runID, lease).Update("claimed_until", until)
	if res.Error == nil && res.RowsAffected == 0 {
		return time.Time{}, errNotHeld
	}
	return until, res.Error
}

// finish ends the run its holder still holds as success or failed, with its totals.
func (q runQueue) finish(ctx context.Context, runID, lease, state, message string, totals []runTotalRow) error {
	return q.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		fields := map[string]any{"state": state, "completed_at": q.now(), "error": nil}
		if message = cut(strings.TrimSpace(message), maxRunError); message != "" {
			fields["error"] = message
		}
		res := held(tx.Model(&runRow{}), runID, lease).Updates(fields)
		switch {
		case res.Error != nil:
			return res.Error
		case res.RowsAffected == 0:
			return errNotHeld
		case len(totals) == 0:
			return nil
		}
		return tx.CreateInBatches(&totals, totalsBatch).Error
	})
}

// expire fails runs past their deadline: one that never started 30 minutes after it was made, with the other runs of
// its monitor that never started, and one that started 30 minutes after its first start, or 6 hours for a past
// monitor's run. A run whose lease ended goes back to pending, or fails after its last attempt or when its monitor
// was stopped.
func (q runQueue) expire(ctx context.Context, now time.Time) error {
	db := q.db.WithContext(ctx)
	failed := func(message string) map[string]any {
		return map[string]any{"state": runFailed, "error": message, "completed_at": now}
	}
	waited := now.Add(-runWait)
	for _, step := range []struct {
		where  string
		args   []any
		fields map[string]any
	}{
		{
			"state = ? AND started_at IS NULL AND monitor_id IN (SELECT r.monitor_id FROM " + runsTable + " r WHERE r.state = ? AND r.started_at IS NULL AND r.created_at < ?) AND created_at >= ?",
			[]any{runPending, runPending, waited, waited},
			failed(errOlderNotStarted),
		},
		{"state = ? AND started_at IS NULL AND created_at < ?", []any{runPending, waited}, failed(errNotStarted)},
		{"state IN ? AND started_at < ? AND NOT " + pastRun, []any{[]string{runPending, runRunning}, now.Add(-runTime)}, failed(errTooLong)},
		{"state IN ? AND started_at < ? AND " + pastRun, []any{[]string{runPending, runRunning}, now.Add(-pastRunTime)}, failed(errPastTooLong)},
		{"state = ? AND claimed_until < ? AND attempts >= ?", []any{runRunning, now, maxRunAttempts}, failed(errNoReport)},
		{
			"state = ? AND claimed_until < ? AND NOT EXISTS (SELECT 1 FROM " + monitorCopiesTable + " m WHERE m.id = " + runsTable + ".monitor_id AND m.started = ?)",
			[]any{runRunning, now, true},
			failed(errStoppedInRunning),
		},
		{
			// Checked again here, so a stop that lands after the step above leaves the run to fail on the next pass.
			"state = ? AND claimed_until < ? AND attempts < ? AND EXISTS (SELECT 1 FROM " + monitorCopiesTable + " m WHERE m.id = " + runsTable + ".monitor_id AND m.started = ?)",
			[]any{runRunning, now, maxRunAttempts, true},
			map[string]any{"state": runPending, "claimed_by": nil, "claimed_until": nil},
		},
	} {
		if err := db.Model(&runRow{}).Where(step.where, step.args...).Updates(step.fields).Error; err != nil {
			return err
		}
	}
	return nil
}

// expireRuns deletes the runs made before cutoff that ended and whose report amp-api confirmed; their totals go with
// them.
func expireRuns(ctx context.Context, db *gorm.DB, cutoff time.Time) (int64, error) {
	res := db.WithContext(ctx).Where("state IN ? AND reported = ? AND created_at < ?", []string{runSuccess, runFailed}, true, cutoff).
		Delete(&runRow{})
	return res.RowsAffected, res.Error
}

// cut is s cut to at most n characters.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
