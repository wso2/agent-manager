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

package controller

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// postgresPlaneDB is set by the integration tier, which runs these tests on PostgreSQL too when the test environment points at one.
var postgresPlaneDB func(t *testing.T) (*gorm.DB, bool)

// eachDB runs f on a fresh database with the plane's tables: SQLite, and PostgreSQL in the integration tier.
func eachDB(t *testing.T, f func(t *testing.T, db *gorm.DB)) {
	t.Run("sqlite", func(t *testing.T) { f(t, planeDB(t)) })
	if postgresPlaneDB == nil {
		return
	}
	t.Run("postgres", func(t *testing.T) {
		db, ok := postgresPlaneDB(t)
		if !ok {
			t.Skip("the integration tier is not on PostgreSQL")
		}
		f(t, db)
	})
}

// testClock is a clock the tests move.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// newTestScheduler is a scheduler named owner on db, on clock, that amp-api never refuses.
func newTestScheduler(db *gorm.DB, owner string, clock *testClock) *Scheduler {
	return &Scheduler{
		db: db, queue: runQueue{db: db, now: clock.now}, off: func() bool { return false },
		log: slog.New(slog.DiscardHandler), owner: owner, now: clock.now,
	}
}

// speed is the evaluator the tests' monitors hold.
var speed = []obsproto.MonitorEvaluator{{Name: "Speed", Identifier: "latency_performance", DisplayName: "Speed", Config: map[string]any{"max_latency_ms": 500.0}}}

// addMonitor stores a monitor of org with one evaluator: future every hour, or past over the day before now.
func addMonitor(t *testing.T, db *gorm.DB, org, kind string, next *time.Time, now time.Time) monitorCopy {
	t.Helper()
	id := uuid.NewString()
	m := monitorCopy{
		ID: id, OrgID: org, ProjectID: uuid.NewString(), AgentID: uuid.NewString(), Name: "m-" + id[:8], Kind: kind,
		SamplingPPM: 1_000_000, Started: next != nil || kind == monitorPast, Evaluators: speed, NextRunAt: next,
	}
	if kind == monitorFuture {
		hour := 60
		m.IntervalMinutes = &hour
	} else {
		start, end := now.Add(-24*time.Hour), now.Add(-time.Hour)
		m.TraceStart, m.TraceEnd = &start, &end
	}
	require.NoError(t, db.Create(&m).Error)
	return m
}

// runsOf are a monitor's runs, oldest first.
func runsOf(t *testing.T, db *gorm.DB, monitorID string) []runRow {
	t.Helper()
	var rows []runRow
	require.NoError(t, db.Where("monitor_id = ?", monitorID).Order("created_at, trace_start, id").Find(&rows).Error)
	return rows
}

// monitorNow reads a monitor back.
func monitorNow(t *testing.T, db *gorm.DB, id string) monitorCopy {
	t.Helper()
	var m monitorCopy
	require.NoError(t, db.Where("id = ?", id).Take(&m).Error)
	return m
}

func at(t time.Time) *time.Time { return &t }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// scoreRuns ends a monitor's waiting runs as scored, as a runner would.
func scoreRuns(t *testing.T, db *gorm.DB, monitorID string, now time.Time) {
	t.Helper()
	require.NoError(t, db.Model(&runRow{}).Where("monitor_id = ? AND state = ?", monitorID, runPending).
		Updates(map[string]any{"state": runSuccess, "started_at": now}).Error)
}

// TestSchedulerMakesOneRunPerWindow: a due future monitor gets one pending run over its window, with its evaluators,
// and its next run one interval after it was due; the next window starts where the last one ended, at most a day
// back. A past monitor gets its one run, and no more. A stopped monitor gets none.
func TestSchedulerMakesOneRunPerWindow(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		s := newTestScheduler(db, "controller-1", clock)
		now := clock.now()
		future := addMonitor(t, db, orgOne, monitorFuture, at(now.Add(-time.Second)), now)
		past := addMonitor(t, db, orgTwo, monitorPast, at(now), now)
		stopped := addMonitor(t, db, orgOne, monitorFuture, nil, now)
		later := addMonitor(t, db, orgOne, monitorFuture, at(now.Add(time.Minute)), now)

		require.NoError(t, s.Tick(ctx))
		require.NoError(t, s.Tick(ctx), "a second tick at the same time")
		runs := runsOf(t, db, future.ID)
		require.Len(t, runs, 1)
		first := runs[0]
		assert.Equal(t, runPending, first.State)
		assert.Equal(t, orgOne, first.OrgID)
		assert.Zero(t, first.Attempts)
		assert.True(t, first.TraceStart.Equal(now.Add(-time.Second-time.Hour)), first.TraceStart)
		assert.True(t, first.TraceEnd.Equal(now.Add(-3*time.Minute)), "the window ends 5%% of the interval before now: %s", first.TraceEnd)
		assert.Equal(t, speed, first.Evaluators)
		next := monitorNow(t, db, future.ID).NextRunAt
		require.NotNil(t, next)
		assert.True(t, next.Equal(now.Add(-time.Second+time.Hour)), "one interval after it was due: %s", *next)

		pastRuns := runsOf(t, db, past.ID)
		require.Len(t, pastRuns, 1)
		assert.True(t, pastRuns[0].TraceStart.Equal(*past.TraceStart))
		assert.True(t, pastRuns[0].TraceEnd.Equal(*past.TraceEnd))
		assert.Equal(t, orgTwo, pastRuns[0].OrgID)
		assert.Nil(t, monitorNow(t, db, past.ID).NextRunAt, "a past monitor runs once")
		assert.Empty(t, runsOf(t, db, stopped.ID), "a stopped monitor gets none")
		assert.Empty(t, runsOf(t, db, later.ID), "not due yet")

		scoreRuns(t, db, future.ID, now)
		clock.add(time.Hour)
		require.NoError(t, s.Tick(ctx))
		runs = runsOf(t, db, future.ID)
		require.Len(t, runs, 2)
		assert.True(t, runs[1].TraceStart.Equal(first.TraceEnd), "the next window starts where the last ended")
		assert.Len(t, runsOf(t, db, past.ID), 1)
		assert.Len(t, runsOf(t, db, later.ID), 1)
		assert.Empty(t, runsOf(t, db, stopped.ID))

		// No tick for three days, as while observability-controller is stopped.
		scoreRuns(t, db, future.ID, clock.now())
		clock.add(72 * time.Hour)
		require.NoError(t, s.Tick(ctx))
		runs = runsOf(t, db, future.ID)
		require.Len(t, runs, 3)
		assert.True(t, runs[2].TraceStart.Equal(runs[2].TraceEnd.Add(-minMaxWindow)), "the window is at most a day: %s", runs[2].TraceStart)
	})
}

// TestTwoSchedulersTickTogether: schedulers that tick at the same time make one run for each due monitor. The lock
// lets only one of them schedule; even without it, a monitor's run is made once. A run is not made for a monitor
// stopped, or stopped and started, after the scheduler read it, and a run holds the monitor's evaluators as they are
// when it is made.
func TestTwoSchedulersTickTogether(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		now := clock.now()
		var monitors []monitorCopy
		for range 12 {
			monitors = append(monitors, addMonitor(t, db, orgOne, monitorFuture, at(now.Add(-time.Minute)), now))
		}
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Go(func() {
				s := newTestScheduler(db, "controller-"+string(rune('a'+i)), clock)
				// schedule, not tick: no lock keeps them apart.
				assert.NoError(t, s.schedule(ctx, now))
			})
		}
		wg.Wait()
		for _, m := range monitors {
			assert.Len(t, runsOf(t, db, m.ID), 1, "monitor %s", m.ID)
		}

		// With the lock, the second scheduler waits until the first one's lease ends.
		clock.add(2 * time.Hour)
		one, two := newTestScheduler(db, "controller-one", clock), newTestScheduler(db, "controller-two", clock)
		require.NoError(t, one.Tick(ctx))
		require.NoError(t, two.Tick(ctx))
		var owner string
		require.NoError(t, db.Table(locksTable).Where("name = ?", schedulerLock).Pluck("owner", &owner).Error)
		assert.Equal(t, "controller-one", owner)
		for _, m := range monitors {
			assert.Len(t, runsOf(t, db, m.ID), 2)
		}
		m := addMonitor(t, db, orgOne, monitorFuture, at(clock.now()), clock.now())
		require.NoError(t, two.Tick(ctx))
		assert.Empty(t, runsOf(t, db, m.ID), "controller-two doesn't hold the lock")
		clock.add(schedulerLease + time.Second)
		require.NoError(t, two.Tick(ctx))
		assert.Len(t, runsOf(t, db, m.ID), 1, "controller-one stopped ticking, so controller-two took over")

		// Stopped, or stopped and started, after the scheduler read it.
		stale := addMonitor(t, db, orgOne, monitorFuture, at(clock.now()), clock.now())
		require.NoError(t, db.Model(&monitorCopy{}).Where("id = ?", stale.ID).Updates(map[string]any{"started": false, "next_run_at": nil}).Error)
		assert.ErrorIs(t, two.makeRun(ctx, stale, clock.now()), errNotDue)
		restarted := clock.now().Add(time.Second)
		require.NoError(t, db.Model(&monitorCopy{}).Where("id = ?", stale.ID).Updates(map[string]any{"started": true, "next_run_at": restarted}).Error)
		assert.ErrorIs(t, two.makeRun(ctx, stale, clock.now()), errNotDue)
		assert.Empty(t, runsOf(t, db, stale.ID))
		assert.True(t, monitorNow(t, db, stale.ID).NextRunAt.Equal(restarted), "the start is kept")

		// Changed after the scheduler read it, with its next run time as it was.
		edited := addMonitor(t, db, orgOne, monitorFuture, at(clock.now()), clock.now())
		clarity := []obsproto.MonitorEvaluator{{Name: "Clarity", Identifier: "clarity", DisplayName: "Clarity"}}
		require.NoError(t, db.Model(&monitorCopy{}).Where("id = ?", edited.ID).Update("evaluators", dbx.JSON(clarity)).Error)
		require.NoError(t, two.makeRun(ctx, edited, clock.now()))
		runs := runsOf(t, db, edited.ID)
		require.Len(t, runs, 1)
		assert.Equal(t, clarity, runs[0].Evaluators)
	})
}

// TestSchedulerCapsWaitingRuns: a monitor with maxWaitingRuns pending runs gets no new run, however long it waits;
// once one is taken, its next run's window covers the whole wait.
func TestSchedulerCapsWaitingRuns(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		s := newTestScheduler(db, "controller-1", clock)
		begin := clock.now()
		m := addMonitor(t, db, orgOne, monitorFuture, at(begin), begin)
		// schedule, not tick: no deadline ends the waiting runs.
		for range maxWaitingRuns + 10 {
			require.NoError(t, s.schedule(ctx, clock.now()))
			clock.add(2 * time.Hour)
		}
		runs := runsOf(t, db, m.ID)
		require.Len(t, runs, maxWaitingRuns, "no more than %d wait", maxWaitingRuns)
		lastEnd := runs[maxWaitingRuns-1].TraceEnd
		next := monitorNow(t, db, m.ID).NextRunAt
		require.NotNil(t, next)
		// The last run was made 2 hours apart from the one before, at begin + 8 hours.
		assert.True(t, next.Equal(begin.Add(time.Duration(2*maxWaitingRuns-1)*time.Hour)), "the next run time stays: %s", *next)

		require.NoError(t, db.Model(&runRow{}).Where("id = ?", runs[0].ID).Update("state", runRunning).Error)
		require.NoError(t, s.schedule(ctx, clock.now()))
		runs = runsOf(t, db, m.ID)
		require.Len(t, runs, maxWaitingRuns+1)
		newest := runs[len(runs)-1]
		assert.True(t, newest.TraceStart.Equal(lastEnd), "the window starts where the last one ended")
		assert.True(t, newest.TraceEnd.Equal(clock.now().Add(-3*time.Minute)), "and covers the wait")
	})
}

// TestScheduleKeepsItsTimeOfDay: a 24-hour monitor whose ticks come 40 seconds late runs at the same time each day,
// and one due three intervals ago runs next at the first of its times after now.
func TestScheduleKeepsItsTimeOfDay(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		due := dbx.Now().Truncate(time.Hour)
		clock := &testClock{t: due}
		s := newTestScheduler(db, "controller-1", clock)
		m := addMonitor(t, db, orgOne, monitorFuture, at(due), due)
		day := 24 * 60
		require.NoError(t, db.Model(&monitorCopy{}).Where("id = ?", m.ID).Update("interval_minutes", day).Error)
		for i := range 3 {
			clock.t = due.Add(40 * time.Second)
			require.NoError(t, s.schedule(ctx, clock.now()))
			require.Len(t, runsOf(t, db, m.ID), i+1)
			scoreRuns(t, db, m.ID, clock.now())
			next := monitorNow(t, db, m.ID).NextRunAt
			require.NotNil(t, next)
			require.True(t, next.Equal(due.Add(24*time.Hour)), "run %d: next %s, want %s", i+1, *next, due.Add(24*time.Hour))
			due = *next
		}

		away := addMonitor(t, db, orgOne, monitorFuture, at(due.Add(-3*time.Hour)), due)
		clock.t = due.Add(10 * time.Minute)
		require.NoError(t, s.schedule(ctx, clock.now()))
		require.Len(t, runsOf(t, db, away.ID), 1)
		next := monitorNow(t, db, away.ID).NextRunAt
		require.NotNil(t, next)
		assert.True(t, next.Equal(due.Add(time.Hour)), "the first of its times after now: %s", *next)
	})
}

// TestSchedulerEndsExpiredRuns: a tick returns a run whose lease ended to pending and fails a run past its deadline.
func TestSchedulerEndsExpiredRuns(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		s := newTestScheduler(db, "controller-1", clock)
		now, lease := clock.now(), "lease-1"
		m := addMonitor(t, db, orgOne, monitorFuture, at(now.Add(time.Hour)), now)
		stopped := addMonitor(t, db, orgOne, monitorFuture, nil, now)
		leaseEnded := func(m monitorCopy) runRow {
			return runRow{
				ID: uuid.NewString(), OrgID: orgOne, MonitorID: m.ID, TraceStart: now.Add(-time.Hour), TraceEnd: now, Evaluators: speed, State: runRunning,
				Attempts: 1, ClaimedBy: &lease, ClaimedUntil: at(now.Add(-time.Second)), StartedAt: at(now.Add(-4 * time.Minute)), CreatedAt: now.Add(-5 * time.Minute),
			}
		}
		returns, stops := leaseEnded(m), leaseEnded(stopped)
		old := runRow{
			ID: uuid.NewString(), OrgID: orgOne, MonitorID: m.ID, TraceStart: now.Add(-time.Hour), TraceEnd: now,
			Evaluators: speed, State: runPending, CreatedAt: now.Add(-runWait - time.Second),
		}
		require.NoError(t, db.Create(&[]runRow{returns, stops, old}).Error)

		require.NoError(t, s.Tick(ctx))
		returned := runNow(t, db, returns.ID)
		assert.Equal(t, runPending, returned.State)
		assert.Nil(t, returned.ClaimedBy)
		require.NotNil(t, returned.StartedAt, "it keeps its first start")
		failed := runNow(t, db, old.ID)
		assert.Equal(t, runFailed, failed.State)
		assert.Equal(t, errNotStarted, deref(failed.Error))
		ended := runNow(t, db, stops.ID)
		assert.Equal(t, []any{runFailed, errStoppedInRunning}, []any{ended.State, deref(ended.Error)}, "a run of a stopped monitor is not taken again")
	})
}

// TestWindowTakesAgainARunThatNeverStarted: a run that failed before it started scored nothing, so the next window
// starts where the run before it ended, or at its own start when no run before it counts.
func TestWindowTakesAgainARunThatNeverStarted(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		now := dbx.Now()
		m := addMonitor(t, db, orgOne, monitorFuture, nil, now)
		addEnded := func(state string, started *time.Time, end time.Time) {
			require.NoError(t, db.Create(&runRow{
				ID: uuid.NewString(), OrgID: orgOne, MonitorID: m.ID, TraceStart: end.Add(-time.Hour), TraceEnd: end,
				Evaluators: speed, State: state, StartedAt: started, CreatedAt: end,
			}).Error)
		}
		scored := now.Add(-3 * time.Hour)
		addEnded(runFailed, at(scored), scored)
		addEnded(runFailed, nil, now.Add(-2*time.Hour))

		start, err := continueWindow(db, m, now.Add(-time.Hour), now)
		require.NoError(t, err)
		assert.True(t, start.Equal(scored), "a run that failed after starting counts: %s", start)
		require.NoError(t, db.Where("monitor_id = ? AND started_at IS NOT NULL", m.ID).Delete(&runRow{}).Error)
		start, err = continueWindow(db, m, now.Add(-time.Hour), now)
		require.NoError(t, err)
		assert.True(t, start.Equal(now.Add(-3*time.Hour)), "with only runs that never started, from the first one's start: %s", start)

		addEnded(runPending, nil, now.Add(-90*time.Minute))
		start, err = continueWindow(db, m, now.Add(-time.Hour), now)
		require.NoError(t, err)
		assert.True(t, start.Equal(now.Add(-90*time.Minute)), "a waiting run counts: %s", start)
	})
}

// TestCappedMonitorsDontHoldBackOthers: monitors with maxWaitingRuns runs waiting, more than one tick takes, don't
// keep a due monitor from its run.
func TestCappedMonitorsDontHoldBackOthers(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		clock := &testClock{t: dbx.Now()}
		now := clock.now()
		var capped []monitorCopy
		var waiting []runRow
		for i := range maxDuePerTick + 1 {
			id := uuid.NewString()
			hour := 60
			capped = append(capped, monitorCopy{
				ID: id, OrgID: orgOne, ProjectID: uuid.NewString(), AgentID: uuid.NewString(), Name: "c-" + id[:8], Kind: monitorFuture,
				IntervalMinutes: &hour, SamplingPPM: 1_000_000, Started: true, Evaluators: speed,
				NextRunAt: at(now.Add(-time.Hour - time.Duration(i)*time.Second)),
			})
			for range maxWaitingRuns {
				waiting = append(waiting, runRow{
					ID: uuid.NewString(), OrgID: orgOne, MonitorID: id, TraceStart: now.Add(-2 * time.Hour), TraceEnd: now.Add(-time.Hour),
					Evaluators: speed, State: runPending, CreatedAt: now,
				})
			}
		}
		require.NoError(t, db.CreateInBatches(capped, 100).Error)
		require.NoError(t, db.CreateInBatches(waiting, 100).Error)
		fresh := addMonitor(t, db, orgOne, monitorFuture, at(now.Add(-time.Minute)), now)

		require.NoError(t, newTestScheduler(db, "controller-1", clock).Tick(context.Background()))
		assert.Len(t, runsOf(t, db, fresh.ID), 1, "the due monitor got its run in the first tick")
		var total int64
		require.NoError(t, db.Model(&runRow{}).Count(&total).Error)
		assert.Equal(t, int64(len(waiting)+1), total, "the capped monitors got none")
	})
}

// TestTicksTogetherMakeOneRunPerWindow: several observability-controller copies ticking at once on one database make one
// run for each due monitor and window.
func TestTicksTogetherMakeOneRunPerWindow(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		clock := &testClock{t: dbx.Now()}
		var monitors []monitorCopy
		for range 6 {
			monitors = append(monitors, addMonitor(t, db, orgOne, monitorFuture, at(clock.now().Add(-time.Minute)), clock.now()))
		}
		for round := 1; round <= 2; round++ {
			var wg sync.WaitGroup
			for i := range 6 {
				wg.Go(func() {
					assert.NoError(t, newTestScheduler(db, "controller-"+string(rune('a'+i)), clock).Tick(context.Background()))
				})
			}
			wg.Wait()
			for _, m := range monitors {
				runs := runsOf(t, db, m.ID)
				require.Len(t, runs, round, "monitor %s", m.ID)
				if round == 2 {
					assert.True(t, runs[1].TraceStart.Equal(runs[0].TraceEnd))
				}
				scoreRuns(t, db, m.ID, clock.now())
			}
			clock.add(2 * time.Hour)
		}
	})
}

// TestSchedulerRunsUntilStopped: the scheduler ticks once at start, and returns when its context ends, freeing the lock.
func TestSchedulerRunsUntilStopped(t *testing.T) {
	db := planeDB(t)
	clock := &testClock{t: dbx.Now()}
	m := addMonitor(t, db, orgOne, monitorFuture, at(clock.now()), clock.now())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		newTestScheduler(db, "controller-1", clock).Run(ctx)
	}()
	require.Eventually(t, func() bool {
		var n int64
		return db.Model(&runRow{}).Where("monitor_id = ?", m.ID).Count(&n).Error == nil && n == 1
	}, 5*time.Second, 10*time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the scheduler didn't stop")
	}
	var free int64
	require.NoError(t, db.Table(locksTable).Where("name = ? AND owner IS NULL AND expires_at IS NULL", schedulerLock).Count(&free).Error)
	assert.Equal(t, int64(1), free, "it freed the lock")
	other := addMonitor(t, db, orgOne, monitorFuture, at(clock.now()), clock.now())
	require.NoError(t, newTestScheduler(db, "controller-2", clock).Tick(context.Background()))
	assert.Len(t, runsOf(t, db, other.ID), 1, "another observability-controller schedules at once")
}

// scheduled is a copy of the settings and a scheduler on one database and one clock.
type scheduled struct {
	*testSettings
	s     *Scheduler
	clock *testClock
	seq   int64
}

func newScheduled(t *testing.T, db *gorm.DB) *scheduled {
	t.Helper()
	clock := &testClock{t: dbx.Now()}
	ts := newTestSettings(t, db)
	ts.now = clock.now
	return &scheduled{testSettings: ts, s: newTestScheduler(db, "controller-1", clock), clock: clock}
}

// put sends the monitor as a change from amp-api.
func (w *scheduled) put(t *testing.T, m obsproto.Monitor) {
	t.Helper()
	w.seq++
	require.NoError(t, w.change(t, w.seq, monitorChange(m)))
}

// tickAfter moves the clock on by d, ticks, and returns the monitor's runs.
func (w *scheduled) tickAfter(t *testing.T, d time.Duration, monitorID string) []runRow {
	t.Helper()
	w.clock.add(d)
	require.NoError(t, w.s.Tick(context.Background()))
	return runsOf(t, w.db, monitorID)
}

// TestScheduleGoesOnWhileAmpAPIIsDown: a started monitor's next runs are made on time from the copy, with amp-api
// stopped; while amp-api refuses the plane, none is made.
func TestScheduleGoesOnWhileAmpAPIIsDown(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		w := newScheduled(t, db)
		amp, channel, _ := newFakeAmp(t)
		w.s.off = channel.Off
		m := futureMonitor(orgOne, 60)
		w.put(t, m)
		amp.srv.Close()
		require.Error(t, tryOpen(channel), "amp-api is stopped")
		require.False(t, channel.Off(), "an amp-api that is down has not refused the plane")

		first := w.tickAfter(t, time.Second, m.ID)
		require.Len(t, first, 1, "the first run, with amp-api down")
		assert.Empty(t, w.tickAfter(t, 30*time.Minute, m.ID)[1:], "not due again yet")
		scoreRuns(t, db, m.ID, w.clock.now())
		runs := w.tickAfter(t, 30*time.Minute, m.ID)
		require.Len(t, runs, 2, "the next run an interval later, still with amp-api down")
		assert.True(t, runs[1].TraceStart.Equal(first[0].TraceEnd))

		w.s.off = func() bool { return true }
		scoreRuns(t, db, m.ID, w.clock.now())
		assert.Len(t, w.tickAfter(t, 2*time.Hour, m.ID), 2, "amp-api refuses the plane: the module is off or its credential revoked")
	})
}

// TestStopAndStartThroughTheCopy: a stopped monitor's waiting runs fail and it gets no further run; started again,
// its runs go on from the start: the first comes one interval later and its window begins at the start, so no time
// from before the start is scored.
func TestStopAndStartThroughTheCopy(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		w := newScheduled(t, db)
		m, other := futureMonitor(orgOne, 60), futureMonitor(orgOne, 60)
		w.put(t, m)
		w.put(t, other)
		first := w.tickAfter(t, time.Second, m.ID)
		require.Len(t, first, 1)
		scoreRuns(t, db, m.ID, w.clock.now())
		require.Len(t, w.tickAfter(t, time.Hour, m.ID), 2, "a second run waits")

		m.Started = false
		w.put(t, m)
		runs := runsOf(t, db, m.ID)
		assert.Equal(t, runSuccess, runs[0].State, "a run that ended is left as it is")
		assert.Equal(t, runFailed, runs[1].State)
		assert.Equal(t, errMonitorStopped, deref(runs[1].Error))
		require.NotNil(t, runs[1].CompletedAt)
		for _, run := range runsOf(t, db, other.ID) {
			assert.NotEqual(t, errMonitorStopped, deref(run.Error), "another monitor's runs are left alone")
		}
		for range 5 {
			assert.Len(t, w.tickAfter(t, time.Hour, m.ID), 2, "stopped: no further runs")
		}

		m.Started = true
		w.put(t, m)
		started := w.clock.now()
		assert.Len(t, w.tickAfter(t, time.Second, m.ID), 2, "started: no run over the time it was stopped")
		assert.Len(t, w.tickAfter(t, 30*time.Minute, m.ID), 2, "nor before an interval passed")
		runs = w.tickAfter(t, 30*time.Minute, m.ID)
		require.Len(t, runs, 3, "one run an interval after the start")
		assert.True(t, runs[2].TraceStart.Equal(started), "its window begins at the start: %s", runs[2].TraceStart)
		assert.True(t, runs[2].TraceEnd.Equal(w.clock.now().Add(-3*time.Minute)), runs[2].TraceEnd)
		scoreRuns(t, db, m.ID, w.clock.now())
		runs = w.tickAfter(t, time.Hour, m.ID)
		require.Len(t, runs, 4, "then every interval")
		assert.True(t, runs[3].TraceStart.Equal(runs[2].TraceEnd), "from where the last window ended")

		// A change that is no start keeps the time of the start.
		m.Name = "renamed"
		w.put(t, m)
		assert.True(t, monitorNow(t, db, m.ID).StartedAt.Equal(started))
	})
}

// TestPastMonitorRunsOnceAndAgainWhenItsWindowChanges: a past monitor gets one run; a change to its window makes a
// new run over the new window, and the same monitor in a full copy makes none.
func TestPastMonitorRunsOnceAndAgainWhenItsWindowChanges(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		w := newScheduled(t, db)
		start, end := w.clock.now().Add(-48*time.Hour), w.clock.now().Add(-24*time.Hour)
		m := pastMonitor(orgOne, start, end)
		w.put(t, m)
		runs := w.tickAfter(t, time.Second, m.ID)
		require.Len(t, runs, 1)
		assert.True(t, runs[0].TraceStart.Equal(start) && runs[0].TraceEnd.Equal(end))
		for range 3 {
			assert.Len(t, w.tickAfter(t, time.Hour, m.ID), 1, "one run")
		}
		m.Name = "renamed"
		w.put(t, m)
		w.seq++
		require.NoError(t, w.copy(t, w.seq, obsproto.Settings{Monitors: []obsproto.Monitor{m}}))
		assert.Len(t, w.tickAfter(t, time.Hour, m.ID), 1, "a change that scores the same makes none")

		earlier := end.Add(-time.Hour)
		m.TraceEnd = &earlier
		w.put(t, m)
		runs = w.tickAfter(t, time.Second, m.ID)
		require.Len(t, runs, 2, "the edited window is a new run")
		assert.True(t, runs[1].TraceStart.Equal(start) && runs[1].TraceEnd.Equal(earlier), "over the new window")
		assert.True(t, runs[0].TraceEnd.Equal(end), "the first run keeps its window")
		assert.Len(t, w.tickAfter(t, time.Hour, m.ID), 2)
	})
}

// TestMonitorChangeWaitsForTheScheduler: a change to a monitor that arrives while the scheduler makes the monitor's
// run waits for it, so it keeps the next run time the scheduler set and not the one from before: a past monitor runs once.
func TestMonitorChangeWaitsForTheScheduler(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		w := newScheduled(t, db)
		m := pastMonitor(orgOne, w.clock.now().Add(-48*time.Hour), w.clock.now().Add(-24*time.Hour))
		w.put(t, m)

		// The scheduler's transaction, open after it locked the due monitor.
		tx := db.Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		require.NoError(t, lockMonitor(tx, m.OrgID, m.ID))
		m.Name = "renamed"
		body, err := json.Marshal(monitorChange(m))
		require.NoError(t, err)
		w.seq++
		changed := make(chan error, 1)
		go func() {
			changed <- w.Changed(context.Background(), obsproto.Message{ID: uuid.NewString(), Kind: obsproto.KindSettingChanged, Seq: w.seq, Body: body})
		}()
		select {
		case err := <-changed:
			require.FailNow(t, "the change did not wait for the scheduler", "%v", err)
		case <-time.After(500 * time.Millisecond):
		}
		require.NoError(t, addPendingRun(tx, runRow{
			ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: *m.TraceStart, TraceEnd: *m.TraceEnd, Evaluators: m.Evaluators, CreatedAt: w.clock.now(),
		}))
		require.NoError(t, tx.Model(&monitorCopy{}).Where("id = ?", m.ID).Update("next_run_at", nil).Error)
		require.NoError(t, tx.Commit().Error)

		require.NoError(t, <-changed)
		kept := monitorNow(t, db, m.ID)
		assert.Equal(t, "renamed", kept.Name)
		assert.Nil(t, kept.NextRunAt, "the change keeps the time the scheduler set")
		assert.Len(t, w.tickAfter(t, time.Minute, m.ID), 1, "the past monitor's one run")
	})
}

// TestDeletedMonitorsAndAgentsTakeTheirRuns: a deleted monitor, and a deleted agent's monitors, go with their runs
// and totals; others stay.
func TestDeletedMonitorsAndAgentsTakeTheirRuns(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		w := newScheduled(t, db)
		deleted, ofAgent, kept := futureMonitor(orgOne, 60), futureMonitor(orgOne, 60), futureMonitor(orgTwo, 60)
		sibling := futureMonitor(orgOne, 60)
		sibling.AgentID = ofAgent.AgentID
		all := []obsproto.Monitor{deleted, ofAgent, sibling, kept}
		for _, m := range all {
			w.put(t, m)
		}
		w.clock.add(time.Second)
		require.NoError(t, w.s.Tick(context.Background()))
		for _, m := range all {
			runs := runsOf(t, db, m.ID)
			require.Len(t, runs, 1)
			require.NoError(t, db.Create(&runTotalRow{OrgID: m.OrgID, RunID: runs[0].ID, Name: "Accuracy", Identifier: "accuracy", Level: "trace", Total: 3}).Error)
		}
		count := func(model any) int64 {
			var n int64
			require.NoError(t, db.Model(model).Count(&n).Error)
			return n
		}

		w.seq++
		require.NoError(t, w.change(t, w.seq, obsproto.SettingChanged{OrgID: orgOne, Setting: obsproto.SettingMonitor, ID: deleted.ID, Deleted: true}))
		assert.Equal(t, []int64{3, 3, 3}, []int64{count(&monitorCopy{}), count(&runRow{}), count(&runTotalRow{})})

		body := func(org, agent string) obsproto.Message {
			return obsproto.Message{ID: uuid.NewString(), Kind: obsproto.KindAgentDeleted, Body: []byte(`{"orgId":"` + org + `","agentId":"` + agent + `"}`)}
		}
		require.NoError(t, w.AgentDeleted(context.Background(), body(orgTwo, ofAgent.AgentID)), "the same agent ID in another organization")
		require.NoError(t, w.AgentDeleted(context.Background(), body("default", "agent-1")), "a message that names no agent is dropped")
		assert.Equal(t, int64(3), count(&monitorCopy{}))
		require.NoError(t, w.AgentDeleted(context.Background(), body(orgOne, ofAgent.AgentID)))
		assert.Equal(t, []int64{1, 1, 1}, []int64{count(&monitorCopy{}), count(&runRow{}), count(&runTotalRow{})})
		assert.Len(t, runsOf(t, db, kept.ID), 1, "another organization's monitor keeps its run")
	})
}

// TestExpiredWaitingRunFailsTheMonitorsOtherWaitingRuns: a 5-minute monitor with 5 runs waiting. When the oldest finds
// no runner within 30 minutes, no later run is taken, all 5 fail, and the next run's window starts where the last
// scored run ended, so no window is lost.
func TestExpiredWaitingRunFailsTheMonitorsOtherWaitingRuns(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		s := newTestScheduler(db, "controller-1", clock)
		m := addMonitor(t, db, orgOne, monitorFuture, at(clock.now()), clock.now())
		require.NoError(t, db.Model(&monitorCopy{}).Where("id = ?", m.ID).Update("interval_minutes", 5).Error)

		require.NoError(t, s.Tick(ctx))
		scoreRuns(t, db, m.ID, clock.now())
		scored := runsOf(t, db, m.ID)[0]
		for range maxWaitingRuns {
			clock.add(5 * time.Minute)
			require.NoError(t, s.Tick(ctx))
		}
		waiting := runsOf(t, db, m.ID)[1:]
		require.Len(t, waiting, maxWaitingRuns)
		for _, run := range waiting {
			require.Equal(t, runPending, run.State)
		}

		clock.t = waiting[0].CreatedAt.Add(runWait + time.Second)
		run, err := runQueue{db: db, now: clock.now}.claim(ctx, true)
		require.NoError(t, err)
		require.Nil(t, run, "no later run is taken before the expired one ends")
		require.NoError(t, s.Tick(ctx))
		runs := runsOf(t, db, m.ID)
		require.Len(t, runs, maxWaitingRuns+2, "the scored run, the 5 that failed and the next")
		for i, run := range runs[1 : maxWaitingRuns+1] {
			want := errOlderNotStarted
			if i == 0 {
				want = errNotStarted
			}
			assert.Equal(t, []any{runFailed, want}, []any{run.State, deref(run.Error)}, "waiting run %d", i)
		}
		next := runs[maxWaitingRuns+1]
		assert.Equal(t, runPending, next.State)
		assert.True(t, next.TraceStart.Equal(scored.TraceEnd), "the next window starts where the scored run ended: %s, want %s", next.TraceStart, scored.TraceEnd)
	})
}

// TestOldRunsAreDeletedWithTheirTotals: once an hour, an ended run amp-api confirmed that was made more than 400 days
// ago, or the traces' retention if longer, is deleted with its totals. An old run amp-api hasn't confirmed, an old
// pending run and a recent run stay. With no retention nothing is deleted.
func TestOldRunsAreDeletedWithTheirTotals(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		m := addMonitor(t, db, orgOne, monitorFuture, nil, clock.now())
		old := clock.now().Add(-runRetention - time.Hour)
		run := func(state string, reported bool, made time.Time) string {
			t.Helper()
			r := runRow{
				ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: made.Add(-time.Hour), TraceEnd: made,
				Evaluators: m.Evaluators, State: state, Reported: reported, CreatedAt: made,
			}
			require.NoError(t, db.Create(&r).Error)
			require.NoError(t, db.Create(&runTotalRow{OrgID: m.OrgID, RunID: r.ID, Name: "Speed", Hour: made.UTC().Truncate(time.Hour), Total: 1}).Error)
			return r.ID
		}
		succeeded, failed := run(runSuccess, true, old), run(runFailed, true, old)
		unconfirmed, pending := run(runSuccess, false, old), run(runPending, false, old)
		recent := run(runSuccess, true, clock.now().Add(-runRetention+time.Hour))
		ids := func() []string {
			t.Helper()
			var got []string
			require.NoError(t, db.Model(&runRow{}).Order("id").Pluck("id", &got).Error)
			return got
		}
		totalsOf := func(id string) int64 {
			t.Helper()
			var n int64
			require.NoError(t, db.Model(&runTotalRow{}).Where("run_id = ?", id).Count(&n).Error)
			return n
		}
		all := ids()

		require.NoError(t, newTestScheduler(db, "q-0", clock).expireOld(ctx, clock.now()))
		assert.Equal(t, all, ids(), "no retention keeps every run")
		require.NoError(t, newTestScheduler(db, "q-0", clock).ExpireOld(runRetention+2*time.Hour).expireOld(ctx, clock.now()))
		assert.Equal(t, all, ids(), "a longer retention keeps the runs as long")

		require.NoError(t, newTestScheduler(db, "q-0", clock).ExpireOld(30*24*time.Hour).expireOld(ctx, clock.now()))
		assert.ElementsMatch(t, []string{unconfirmed, pending, recent}, ids())
		for _, id := range []string{succeeded, failed} {
			assert.Zero(t, totalsOf(id), "the deleted run's totals go with it")
		}
		for _, id := range []string{unconfirmed, pending, recent} {
			assert.Equal(t, int64(1), totalsOf(id), "a kept run keeps its totals")
		}
	})
}
