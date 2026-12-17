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
	"log/slog"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	locksTable    = "mod_observability_locks"
	schedulerLock = "scheduler"
	// schedulerTick is how often the scheduler looks for due monitors.
	schedulerTick = time.Minute
	// schedulerLease is how long one observability-query keeps scheduling to itself; it renews it every tick.
	schedulerLease = 2 * time.Minute
	// maxDuePerTick bounds the monitors one tick makes runs for; the rest wait for the next tick.
	maxDuePerTick = 500
	// minMaxWindow is the longest a future monitor's window may be, unless its interval is longer.
	minMaxWindow = 24 * time.Hour
	// safetyShare is the share of a future monitor's interval its window ends before now, so spans that arrive late are in it.
	safetyShare = 0.05
	// expiryEvery is how often the scheduler deletes expired scores and old runs.
	expiryEvery = time.Hour
	// runRetention is how long an ended run and its totals are kept, unless the traces are kept longer.
	runRetention = 400 * 24 * time.Hour
)

// errNotDue is a monitor that was stopped, started, changed or scheduled since the tick read it.
var errNotDue = errors.New("the monitor is no longer due")

// Scheduler adds a pending run for each due monitor of the plane's copy, ends runs whose lease or deadline passed,
// and once an hour deletes the scores whose traces expired and old runs. It needs no amp-api. Of several observability-query
// copies on one database, the one holding the scheduler lock does it.
type Scheduler struct {
	db    *gorm.DB
	queue runQueue
	// off reports whether amp-api refuses this plane: while it does, no run is made.
	off   func() bool
	log   *slog.Logger
	owner string
	now   func() time.Time
	// retention is how long the trace store keeps traces, and the score table their scores; zero keeps them, and the runs.
	retention time.Duration
	// expiredAt is when this scheduler last deleted expired scores and old runs.
	expiredAt time.Time
}

// NewScheduler schedules from the copy of the monitors in db; off reports whether amp-api refuses this plane.
func NewScheduler(db *gorm.DB, off func() bool, log *slog.Logger) *Scheduler {
	return &Scheduler{db: db, queue: runQueue{db: db, now: dbx.Now}, off: off, log: log, owner: "query-" + uuid.NewString(), now: dbx.Now}
}

// ExpireOld has the scheduler delete, once an hour, the scores of traces that started more than retention ago, and
// the ended runs amp-api confirmed that were made more than runRetention ago, or retention if longer.
func (s *Scheduler) ExpireOld(retention time.Duration) *Scheduler {
	s.retention = retention
	return s
}

// Run ticks every minute until ctx ends, the first time at once, and then frees the scheduler lock.
func (s *Scheduler) Run(ctx context.Context) {
	t := time.NewTicker(schedulerTick)
	defer t.Stop()
	defer s.unlock(ctx)
	for {
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "observability-query: scheduling monitor runs failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// unlock frees the scheduler lock if this observability-query holds it, so another one schedules at once.
func (s *Scheduler) unlock(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := dbx.Unlock(ctx, s.db, locksTable, schedulerLock, s.owner); err != nil {
		s.log.WarnContext(ctx, "observability-query: freeing the scheduler lock failed", "error", err)
	}
}

// Tick ends expired runs, makes the due ones now and, once an hour, deletes expired scores and old runs, if this
// observability-query holds the scheduler lock; Run calls it every minute.
func (s *Scheduler) Tick(ctx context.Context) error {
	if s.off() {
		return nil
	}
	now := s.now()
	locked, err := dbx.TryLock(ctx, s.db.WithContext(ctx), locksTable, schedulerLock, s.owner, now, schedulerLease)
	if err != nil || !locked {
		return err
	}
	if err := s.queue.expire(ctx, now); err != nil {
		return err
	}
	if err := s.expireOld(ctx, now); err != nil {
		return err
	}
	return s.schedule(ctx, now)
}

// expireOld deletes the scores whose traces started more than the retention before now, and the old runs with their
// totals, at most once an hour.
func (s *Scheduler) expireOld(ctx context.Context, now time.Time) error {
	if s.retention <= 0 || now.Sub(s.expiredAt) < expiryEvery {
		return nil
	}
	scores, err := expireScores(ctx, s.db, now.Add(-s.retention))
	if err != nil {
		return err
	}
	runs, err := expireRuns(ctx, s.db, now.Add(-max(runRetention, s.retention)))
	if err != nil {
		return err
	}
	s.expiredAt = now
	if scores > 0 || runs > 0 {
		s.log.InfoContext(ctx, "observability-query: deleted the scores of expired traces and old runs", "scores", scores, "runs", runs)
	}
	return nil
}

// schedule makes a run for each monitor due at now. A monitor with maxWaitingRuns runs waiting is left out, so it doesn't hold back the rest.
func (s *Scheduler) schedule(ctx context.Context, now time.Time) error {
	var due []monitorCopy
	if err := s.db.WithContext(ctx).Where("started = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", true, now).
		Where("(SELECT COUNT(*) FROM "+runsTable+" r WHERE r.monitor_id = "+monitorCopiesTable+".id AND r.state = ?) < ?", runPending, maxWaitingRuns).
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

// makeRun adds the monitor's pending run and moves its next run time on, in one transaction. It does nothing when
// the monitor's next run time changed since m was read: another scheduler made the run, or the monitor was stopped,
// started or changed. A future monitor with no new time to score gets no run, only its next run time.
func (s *Scheduler) makeRun(ctx context.Context, m monitorCopy, now time.Time) error {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&monitorCopy{}).Where("org_id = ? AND id = ? AND started = ? AND next_run_at = ?", m.OrgID, m.ID, true, *m.NextRunAt).
			Update("next_run_at", gorm.Expr("next_run_at"))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errNotDue
		}
		// Read under its lock: the monitor as it is now.
		if err := tx.Where("id = ?", m.ID).Take(&m).Error; err != nil {
			return err
		}
		start, end, next, ok := runWindow(m, now)
		if !ok {
			s.log.WarnContext(ctx, "observability-query: a monitor has no interval or window", "org", m.OrgID, "monitor", m.ID)
			return tx.Model(&monitorCopy{}).Where("id = ?", m.ID).Update("next_run_at", nil).Error
		}
		if err := tx.Model(&monitorCopy{}).Where("id = ?", m.ID).Update("next_run_at", next).Error; err != nil {
			return err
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
		return addPendingRun(tx, runRow{
			ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: start, TraceEnd: end, Evaluators: m.Evaluators, CreatedAt: now,
		})
	})
	if errors.Is(err, errTooManyWaiting) {
		return errNotDue
	}
	return err
}

// continueWindow starts a future monitor's window where its latest run's window ended, so no time is scored twice or
// skipped, or at start when it has no run; never more than a day, or one interval if longer, before end, and never
// before the monitor was last started after a stop. A run that failed without starting scored nothing, so its window
// is taken again.
func continueWindow(tx *gorm.DB, m monitorCopy, start, end time.Time) (time.Time, error) {
	runs := tx.Model(&runRow{}).Where("org_id = ? AND monitor_id = ?", m.OrgID, m.ID).Session(&gorm.Session{})
	var last runRow
	err := runs.Select("trace_end").Where("NOT (state = ? AND started_at IS NULL)", runFailed).
		Order("trace_end DESC").Take(&last).Error
	switch {
	case err == nil:
		start = last.TraceEnd.UTC()
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return start, err
	default:
		// Only runs that never started, if any: from the first of them.
		var first runRow
		err = runs.Select("trace_start").Order("trace_start").Take(&first).Error
		switch {
		case err == nil:
			start = first.TraceStart.UTC()
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return start, err
		}
	}
	longest := max(minMaxWindow, time.Duration(*m.IntervalMinutes)*time.Minute)
	if end.Sub(start) > longest {
		start = end.Add(-longest)
	}
	if m.StartedAt != nil && start.Before(*m.StartedAt) {
		start = m.StartedAt.UTC()
	}
	return start, nil
}

// runWindow is the window of a due monitor's run and its next run time: a past monitor's window once, then no next
// run; a future monitor's window from one interval before it was due to just before now, and the next run one
// interval after the time it was due, or the first such step after now, so it keeps its time of day. false: a
// monitor without its interval or window.
func runWindow(m monitorCopy, now time.Time) (start, end time.Time, next *time.Time, ok bool) {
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
	due := m.NextRunAt.UTC()
	start = due.Add(-interval)
	end = now.Add(-safety).UTC().Truncate(time.Microsecond)
	n := due.Add(interval)
	if !n.After(now) {
		steps := int64(now.Sub(due)/interval) + 1
		n = due.Add(time.Duration(steps) * interval)
	}
	return start, end, &n, true
}
