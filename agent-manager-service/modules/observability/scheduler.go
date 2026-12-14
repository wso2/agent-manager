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
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	locksTable    = "mod_observability_locks"
	schedulerLock = "scheduler"
	// schedulerTick is how often the scheduler looks for due monitors, as on main.
	schedulerTick = time.Minute
	// schedulerLease is how long one amp-api keeps scheduling to itself; it renews it every tick.
	schedulerLease = 2 * time.Minute
	// maxDuePerTick bounds the monitors one tick makes runs for; the rest wait for the next tick.
	maxDuePerTick = 500
	// maxWaitingRuns is how many pending runs a monitor may have. While it has
	// them it gets no new run, and its next run's window grows to cover the wait.
	maxWaitingRuns = 5
	// minMaxWindow is the longest a future monitor's window may be, unless its interval is longer.
	minMaxWindow = 24 * time.Hour
	// safetyShare is the share of a future monitor's interval its window ends
	// before now, so spans that arrive late are in it, as on main.
	safetyShare = 0.05
)

// errNotDue is a monitor that was stopped, started or scheduled since the tick read it.
var errNotDue = errors.New("the monitor is no longer due")

// scheduler adds a pending run for each due monitor and ends runs whose lease
// or deadline passed. Only the amp-api holding the scheduler lock does it.
type scheduler struct {
	db    func() *gorm.DB
	log   *slog.Logger
	owner string
	now   func() time.Time
}

// newScheduler is a scheduler with an owner name of its own.
func newScheduler(db func() *gorm.DB, log *slog.Logger) scheduler {
	return scheduler{db: db, log: log, owner: "amp-" + uuid.NewString(), now: dbx.Now}
}

// run ticks every minute until ctx ends, the first time at once, and then frees the scheduler lock.
func (s scheduler) run(ctx context.Context) error {
	t := time.NewTicker(schedulerTick)
	defer t.Stop()
	defer s.unlock(ctx)
	for {
		if err := s.tick(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "observability: scheduling monitor runs failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// unlock frees the scheduler lock if this amp-api holds it, so another one schedules at once.
func (s scheduler) unlock(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := dbx.Unlock(ctx, s.db(), locksTable, schedulerLock, s.owner); err != nil {
		s.log.WarnContext(ctx, "observability: freeing the scheduler lock failed", "error", err)
	}
}

// tick ends expired runs and makes the due ones, if this amp-api holds the scheduler lock.
func (s scheduler) tick(ctx context.Context) error {
	now := s.now()
	db := s.db().WithContext(ctx)
	locked, err := dbx.TryLock(ctx, db, locksTable, schedulerLock, s.owner, now, schedulerLease)
	if err != nil || !locked {
		return err
	}
	if err := expireRuns(ctx, db, now); err != nil {
		return err
	}
	return s.schedule(ctx, now)
}

// schedule makes a run for each monitor due at now. A monitor with
// maxWaitingRuns runs waiting is left out, so it doesn't hold back the rest.
func (s scheduler) schedule(ctx context.Context, now time.Time) error {
	var due []monitorRow
	if err := s.db().WithContext(ctx).Where("next_run_at IS NOT NULL AND next_run_at <= ?", now).
		Where("(SELECT COUNT(*) FROM "+runsTable+" r WHERE r.monitor_id = "+monitorsTable+".id AND r.state = ?) < ?", runPending, maxWaitingRuns).
		Order("next_run_at, id").Limit(maxDuePerTick).Find(&due).Error; err != nil {
		return err
	}
	var errs []error
	for _, m := range due {
		if err := s.makeRun(ctx, m, now); err != nil && !errors.Is(err, errNotDue) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// makeRun adds the monitor's pending run and moves its next run time on, in
// one transaction. It does nothing when the monitor's next run time changed
// since m was read: another scheduler made the run, or a user stopped or
// started the monitor. A future monitor with no new time to score gets no
// run, only its next run time.
func (s scheduler) makeRun(ctx context.Context, m monitorRow, now time.Time) error {
	start, end, next, ok := runWindow(m, now)
	if !ok {
		s.log.WarnContext(ctx, "observability: a monitor has no interval or window", "org", m.OrgID, "monitor", m.ID)
		return nil
	}
	err := s.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&monitorRow{}).Where("org_id = ? AND id = ? AND next_run_at = ?", m.OrgID, m.ID, *m.NextRunAt).
			Update("next_run_at", next)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errNotDue
		}
		if m.Kind == monitorFuture {
			var err error
			if start, err = continueWindow(tx, m, start, end); err != nil {
				return err
			}
			if !end.After(start) {
				return nil
			}
		}
		evals, err := monitorEvaluators(tx, m)
		if err != nil {
			return err
		}
		return addPendingRun(tx, runRow{
			ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: start, TraceEnd: end, Evaluators: evals, CreatedAt: now,
		})
	})
	if errors.Is(err, errTooManyWaiting) {
		return errNotDue
	}
	return err
}

// continueWindow starts a future monitor's window where its latest run's
// window ended, so no time is scored twice or skipped, or at start when it has
// no run; never more than a day, or one interval if longer, before end.
func continueWindow(tx *gorm.DB, m monitorRow, start, end time.Time) (time.Time, error) {
	var last runRow
	err := tx.Select("trace_end").Where("org_id = ? AND monitor_id = ?", m.OrgID, m.ID).Order("trace_end DESC").Take(&last).Error
	switch {
	case err == nil:
		start = last.TraceEnd.UTC()
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return start, err
	}
	longest := max(minMaxWindow, time.Duration(*m.IntervalMinutes)*time.Minute)
	if end.Sub(start) > longest {
		start = end.Add(-longest)
	}
	return start, nil
}

// runWindow is the window of a due monitor's run and its next run time, as
// main gives them: a past monitor's window once, then no next run; a future
// monitor's window from one interval before it was due to just before now,
// and the next run one interval after that. false: a monitor without its
// interval or window.
func runWindow(m monitorRow, now time.Time) (start, end time.Time, next *time.Time, ok bool) {
	if m.Kind == monitorPast {
		if m.TraceStart == nil || m.TraceEnd == nil {
			return start, end, nil, false
		}
		return m.TraceStart.UTC(), m.TraceEnd.UTC(), nil, true
	}
	if m.IntervalMinutes == nil || *m.IntervalMinutes <= 0 {
		return start, end, nil, false
	}
	interval := time.Duration(*m.IntervalMinutes) * time.Minute
	safety := time.Duration(float64(interval) * safetyShare)
	start = m.NextRunAt.Add(-interval).UTC()
	end = now.Add(-safety).UTC().Truncate(time.Microsecond)
	n := end.Add(interval)
	return start, end, &n, true
}

// monitorEvaluators are the monitor's evaluators now, in order: the run keeps them.
func monitorEvaluators(db *gorm.DB, m monitorRow) ([]MonitorEvaluator, error) {
	var rows []monitorEvaluatorRow
	if err := db.Where("org_id = ? AND monitor_id = ?", m.OrgID, m.ID).Order("sort_order").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]MonitorEvaluator, len(rows))
	for i, r := range rows {
		out[i] = MonitorEvaluator{Identifier: r.Identifier, DisplayName: r.DisplayName, Config: r.Config}
	}
	return out, nil
}
