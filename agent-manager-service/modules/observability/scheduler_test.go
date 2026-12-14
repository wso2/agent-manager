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
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// postgresQueueDB is set by the integration tier, which runs these tests on
// PostgreSQL too when the test environment points at one.
var postgresQueueDB func(t *testing.T) (*gorm.DB, bool)

// eachDB runs f on a fresh database with the module's tables: SQLite, and
// PostgreSQL in the integration tier.
func eachDB(t *testing.T, f func(t *testing.T, db *gorm.DB)) {
	t.Run("sqlite", func(t *testing.T) { f(t, queueDB(t)) })
	if postgresQueueDB == nil {
		return
	}
	t.Run("postgres", func(t *testing.T) {
		db, ok := postgresQueueDB(t)
		if !ok {
			t.Skip("the integration tier is not on PostgreSQL")
		}
		f(t, db)
	})
}

// newTestScheduler is a scheduler named owner on db, on clock.
func newTestScheduler(db *gorm.DB, owner string, clock *testClock) scheduler {
	return scheduler{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler), owner: owner, now: clock.now}
}

// addMonitor stores a monitor of org with one evaluator: future every hour, or past over the day before now.
func addMonitor(t *testing.T, db *gorm.DB, org, kind string, next *time.Time, now time.Time) monitorRow {
	t.Helper()
	id := uuid.NewString()
	m := monitorRow{
		ID: id, OrgID: org, ProjectID: uuid.NewString(), AgentID: agent1, Name: "m-" + id[:8], DisplayName: "M", Kind: kind,
		SamplingPPM: 1_000_000, NextRunAt: next, CreatedBy: "u", CreatedAt: now, UpdatedAt: now,
	}
	if kind == monitorFuture {
		hour := 60
		m.IntervalMinutes = &hour
	} else {
		start, end := now.Add(-24*time.Hour), now.Add(-time.Hour)
		m.TraceStart, m.TraceEnd = &start, &end
	}
	require.NoError(t, db.Create(&m).Error)
	require.NoError(t, db.Create(&monitorEvaluatorRow{
		OrgID: org, MonitorID: id, Identifier: "latency_performance", DisplayName: "Speed", Config: map[string]any{"max_latency_ms": 500.0},
	}).Error)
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
func monitorNow(t *testing.T, db *gorm.DB, id string) monitorRow {
	t.Helper()
	var m monitorRow
	require.NoError(t, db.Where("id = ?", id).Take(&m).Error)
	return m
}

func at(t time.Time) *time.Time { return &t }

// TestSchedulerMakesOneRunPerWindow: a due future monitor gets one pending
// run over main's window, with its evaluators, and its next run one interval
// after the window; the next window starts where the last one ended. A past
// monitor gets its one run, and no more. A stopped monitor gets none.
func TestSchedulerMakesOneRunPerWindow(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		s := newTestScheduler(db, "amp-1", clock)
		now := clock.now()
		future := addMonitor(t, db, orgA, monitorFuture, at(now.Add(-time.Second)), now)
		past := addMonitor(t, db, orgB, monitorPast, at(now), now)
		stopped := addMonitor(t, db, orgA, monitorFuture, nil, now)
		later := addMonitor(t, db, orgA, monitorFuture, at(now.Add(time.Minute)), now)

		require.NoError(t, s.tick(ctx))
		require.NoError(t, s.tick(ctx), "a second tick at the same time")
		runs := runsOf(t, db, future.ID)
		require.Len(t, runs, 1)
		first := runs[0]
		assert.Equal(t, runPending, first.State)
		assert.Equal(t, orgA, first.OrgID)
		assert.Zero(t, first.Attempts)
		assert.True(t, first.TraceStart.Equal(now.Add(-time.Second-time.Hour)), first.TraceStart)
		assert.True(t, first.TraceEnd.Equal(now.Add(-3*time.Minute)), "the window ends 5%% of the interval before now: %s", first.TraceEnd)
		assert.Equal(t, []MonitorEvaluator{{Identifier: "latency_performance", DisplayName: "Speed", Config: map[string]any{"max_latency_ms": 500.0}}}, first.Evaluators)
		next := monitorNow(t, db, future.ID).NextRunAt
		require.NotNil(t, next)
		assert.True(t, next.Equal(first.TraceEnd.Add(time.Hour)), *next)

		pastRuns := runsOf(t, db, past.ID)
		require.Len(t, pastRuns, 1)
		assert.True(t, pastRuns[0].TraceStart.Equal(*past.TraceStart))
		assert.True(t, pastRuns[0].TraceEnd.Equal(*past.TraceEnd))
		assert.Equal(t, orgB, pastRuns[0].OrgID)
		assert.Nil(t, monitorNow(t, db, past.ID).NextRunAt, "a past monitor runs once")
		assert.Empty(t, runsOf(t, db, stopped.ID), "a stopped monitor gets none")
		assert.Empty(t, runsOf(t, db, later.ID), "not due yet")

		clock.add(time.Hour)
		require.NoError(t, s.tick(ctx))
		runs = runsOf(t, db, future.ID)
		require.Len(t, runs, 2)
		assert.True(t, runs[1].TraceStart.Equal(first.TraceEnd), "the next window starts where the last ended")
		assert.Len(t, runsOf(t, db, past.ID), 1)
		assert.Len(t, runsOf(t, db, later.ID), 1)
		assert.Empty(t, runsOf(t, db, stopped.ID))
	})
}

// TestTwoSchedulersTickTogether: schedulers that tick at the same time make
// one run for each due monitor. The lock lets only one of them schedule; even
// without it, a monitor's run is made once. A run is not made for a monitor
// stopped, or stopped and started, after the scheduler read it.
func TestTwoSchedulersTickTogether(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		now := clock.now()
		var monitors []monitorRow
		for range 12 {
			monitors = append(monitors, addMonitor(t, db, orgA, monitorFuture, at(now.Add(-time.Minute)), now))
		}
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s := newTestScheduler(db, "amp-"+string(rune('a'+i)), clock)
				// schedule, not tick: no lock keeps them apart.
				assert.NoError(t, s.schedule(ctx, now))
			}()
		}
		wg.Wait()
		for _, m := range monitors {
			assert.Len(t, runsOf(t, db, m.ID), 1, "monitor %s", m.ID)
		}

		// With the lock, the second scheduler waits until the first one's lease ends.
		clock.add(2 * time.Hour)
		one, two := newTestScheduler(db, "amp-one", clock), newTestScheduler(db, "amp-two", clock)
		require.NoError(t, one.tick(ctx))
		require.NoError(t, two.tick(ctx))
		var owner string
		require.NoError(t, db.Table(locksTable).Where("name = ?", schedulerLock).Pluck("owner", &owner).Error)
		assert.Equal(t, "amp-one", owner)
		for _, m := range monitors {
			assert.Len(t, runsOf(t, db, m.ID), 2)
		}
		m := addMonitor(t, db, orgA, monitorFuture, at(clock.now()), clock.now())
		require.NoError(t, two.tick(ctx))
		assert.Empty(t, runsOf(t, db, m.ID), "amp-two doesn't hold the lock")
		clock.add(schedulerLease + time.Second)
		require.NoError(t, two.tick(ctx))
		assert.Len(t, runsOf(t, db, m.ID), 1, "amp-one stopped ticking, so amp-two took over")

		// Stopped, or stopped and started, after the scheduler read it.
		stale := addMonitor(t, db, orgA, monitorFuture, at(clock.now()), clock.now())
		require.NoError(t, db.Model(&monitorRow{}).Where("id = ?", stale.ID).Update("next_run_at", nil).Error)
		assert.ErrorIs(t, two.makeRun(ctx, stale, clock.now()), errNotDue)
		restarted := clock.now().Add(time.Second)
		require.NoError(t, db.Model(&monitorRow{}).Where("id = ?", stale.ID).Update("next_run_at", restarted).Error)
		assert.ErrorIs(t, two.makeRun(ctx, stale, clock.now()), errNotDue)
		assert.Empty(t, runsOf(t, db, stale.ID))
		assert.True(t, monitorNow(t, db, stale.ID).NextRunAt.Equal(restarted), "the start is kept")
	})
}

// TestSchedulerCapsWaitingRuns: a monitor with maxWaitingRuns pending runs
// gets no new run, however long it waits; once one is leased, its next run's
// window covers the whole wait.
func TestSchedulerCapsWaitingRuns(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		s := newTestScheduler(db, "amp-1", clock)
		m := addMonitor(t, db, orgA, monitorFuture, at(clock.now()), clock.now())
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
		assert.True(t, next.Equal(lastEnd.Add(time.Hour)), "the next run time stays")

		require.NoError(t, db.Model(&runRow{}).Where("id = ?", runs[0].ID).Update("state", runRunning).Error)
		require.NoError(t, s.schedule(ctx, clock.now()))
		runs = runsOf(t, db, m.ID)
		require.Len(t, runs, maxWaitingRuns+1)
		newest := runs[len(runs)-1]
		assert.True(t, newest.TraceStart.Equal(lastEnd), "the window starts where the last one ended")
		assert.True(t, newest.TraceEnd.Equal(clock.now().Add(-3*time.Minute)), "and covers the wait")
	})
}

// TestSchedulerEndsExpiredRuns: a tick returns a run whose lease ended to
// pending and fails a run past its deadline.
func TestSchedulerEndsExpiredRuns(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		s := newTestScheduler(db, "amp-1", clock)
		m := addMonitor(t, db, orgA, monitorFuture, nil, clock.now())
		now, lease := clock.now(), "lease-1"
		leaseEnded := runRow{
			ID: uuid.NewString(), OrgID: orgA, MonitorID: m.ID, TraceStart: now.Add(-time.Hour), TraceEnd: now,
			Evaluators: []MonitorEvaluator{}, State: runRunning, Attempts: 1, ClaimedBy: &lease, ClaimedUntil: at(now.Add(-time.Second)), CreatedAt: now.Add(-5 * time.Minute),
		}
		old := runRow{
			ID: uuid.NewString(), OrgID: orgA, MonitorID: m.ID, TraceStart: now.Add(-time.Hour), TraceEnd: now,
			Evaluators: []MonitorEvaluator{}, State: runPending, CreatedAt: now.Add(-runDeadline - time.Second),
		}
		require.NoError(t, db.Create(&leaseEnded).Error)
		require.NoError(t, db.Create(&old).Error)

		require.NoError(t, s.tick(ctx))
		var returned, failed runRow
		require.NoError(t, db.Where("id = ?", leaseEnded.ID).Take(&returned).Error)
		assert.Equal(t, runPending, returned.State)
		assert.Nil(t, returned.ClaimedBy)
		require.NoError(t, db.Where("id = ?", old.ID).Take(&failed).Error)
		assert.Equal(t, runFailed, failed.State)
		assert.Equal(t, errNotStarted, deref(failed.Error))
	})
}

// TestCappedMonitorsDontHoldBackOthers: monitors with maxWaitingRuns runs
// waiting, more than one tick takes, don't keep a due monitor from its run.
func TestCappedMonitorsDontHoldBackOthers(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		clock := &testClock{t: dbx.Now()}
		now := clock.now()
		var capped []monitorRow
		var waiting []runRow
		for i := range maxDuePerTick + 1 {
			id := uuid.NewString()
			hour := 60
			capped = append(capped, monitorRow{
				ID: id, OrgID: orgA, ProjectID: uuid.NewString(), AgentID: agent1, Name: "c-" + id[:8], DisplayName: "C", Kind: monitorFuture,
				IntervalMinutes: &hour, SamplingPPM: 1_000_000, NextRunAt: at(now.Add(-time.Hour - time.Duration(i)*time.Second)),
				CreatedBy: "u", CreatedAt: now, UpdatedAt: now,
			})
			for range maxWaitingRuns {
				waiting = append(waiting, runRow{
					ID: uuid.NewString(), OrgID: orgA, MonitorID: id, TraceStart: now.Add(-2 * time.Hour), TraceEnd: now.Add(-time.Hour),
					Evaluators: []MonitorEvaluator{}, State: runPending, CreatedAt: now,
				})
			}
		}
		require.NoError(t, db.CreateInBatches(capped, 100).Error)
		require.NoError(t, db.CreateInBatches(waiting, 100).Error)
		fresh := addMonitor(t, db, orgA, monitorFuture, at(now.Add(-time.Minute)), now)

		require.NoError(t, newTestScheduler(db, "amp-1", clock).tick(context.Background()))
		assert.Len(t, runsOf(t, db, fresh.ID), 1, "the due monitor got its run in the first tick")
		var total int64
		require.NoError(t, db.Model(&runRow{}).Count(&total).Error)
		assert.Equal(t, int64(len(waiting)+1), total, "the capped monitors got none")
	})
}

// TestWindowsFollowEachOther: each run of a future monitor starts where the
// last one ended, also after its interval changes or it is stopped and
// started; after a long stop the window is at most a day.
func TestWindowsFollowEachOther(t *testing.T) {
	w := newEvalWorld(t)
	clock := &testClock{t: dbx.Now()}
	s := newTestScheduler(w.db, "amp-1", clock)
	ctx := context.Background()
	var m MonitorResponse
	body := with(futureMonitor("quality", eval("latency_performance", "Speed", nil)), "intervalMinutes", 60)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, body, &m))
	tickAt := func(d time.Duration) runRow {
		t.Helper()
		clock.add(d)
		require.NoError(t, s.tick(ctx))
		runs := runsOf(t, w.db, m.ID)
		require.NotEmpty(t, runs)
		return runs[len(runs)-1]
	}

	first := tickAt(time.Minute)
	assert.True(t, first.TraceEnd.Equal(clock.now().Add(-3*time.Minute)), first.TraceEnd)
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPatch, monitorURL("quality", ""), map[string]any{"intervalMinutes": 10}, nil))
	second := tickAt(time.Hour)
	assert.True(t, second.TraceStart.Equal(first.TraceEnd), "after an interval change: %s, %s", second.TraceStart, first.TraceEnd)
	assert.True(t, second.TraceEnd.Equal(clock.now().Add(-30*time.Second)), second.TraceEnd)

	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPost, monitorURL("quality", "/stop"), nil, nil))
	clock.add(3 * time.Hour)
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPost, monitorURL("quality", "/start"), nil, nil))
	third := tickAt(time.Minute)
	assert.True(t, third.TraceStart.Equal(second.TraceEnd), "after a stop and start: %s, %s", third.TraceStart, second.TraceEnd)

	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPost, monitorURL("quality", "/stop"), nil, nil))
	clock.add(72 * time.Hour)
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPost, monitorURL("quality", "/start"), nil, nil))
	fourth := tickAt(time.Minute)
	assert.True(t, fourth.TraceStart.Equal(fourth.TraceEnd.Add(-minMaxWindow)), "after a long stop, a day: %s", fourth.TraceStart)

	// Ticks with nothing new to score make no run.
	runs := len(runsOf(t, w.db, m.ID))
	require.NoError(t, w.db.Model(&monitorRow{}).Where("id = ?", m.ID).Update("next_run_at", clock.now()).Error)
	require.NoError(t, s.tick(ctx))
	assert.Len(t, runsOf(t, w.db, m.ID), runs)
}

// TestTicksTogetherMakeOneRunPerWindow: schedulers ticking at once, with the
// lock, make one run for each due monitor and window.
func TestTicksTogetherMakeOneRunPerWindow(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		clock := &testClock{t: dbx.Now()}
		var monitors []monitorRow
		for range 6 {
			monitors = append(monitors, addMonitor(t, db, orgA, monitorFuture, at(clock.now().Add(-time.Minute)), clock.now()))
		}
		for round := 1; round <= 2; round++ {
			var wg sync.WaitGroup
			for i := range 6 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					assert.NoError(t, newTestScheduler(db, "amp-"+string(rune('a'+i)), clock).tick(context.Background()))
				}()
			}
			wg.Wait()
			for _, m := range monitors {
				runs := runsOf(t, db, m.ID)
				require.Len(t, runs, round, "monitor %s", m.ID)
				if round == 2 {
					assert.True(t, runs[1].TraceStart.Equal(runs[0].TraceEnd))
				}
			}
			clock.add(2 * time.Hour)
		}
	})
}

// TestSchedulerRunsUntilStopped: the scheduler ticks once at start, and
// returns when its context ends, freeing the lock.
func TestSchedulerRunsUntilStopped(t *testing.T) {
	db := queueDB(t)
	clock := &testClock{t: dbx.Now()}
	m := addMonitor(t, db, orgA, monitorFuture, at(clock.now()), clock.now())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- newTestScheduler(db, "amp-1", clock).run(ctx) }()
	require.Eventually(t, func() bool {
		var n int64
		return db.Model(&runRow{}).Where("monitor_id = ?", m.ID).Count(&n).Error == nil && n == 1
	}, 5*time.Second, 10*time.Millisecond)
	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the scheduler didn't stop")
	}
	var free int64
	require.NoError(t, db.Table(locksTable).Where("name = ? AND owner IS NULL AND expires_at IS NULL", schedulerLock).Count(&free).Error)
	assert.Equal(t, int64(1), free, "it freed the lock")
	other := addMonitor(t, db, orgA, monitorFuture, at(clock.now()), clock.now())
	require.NoError(t, newTestScheduler(db, "amp-2", clock).tick(context.Background()))
	assert.Len(t, runsOf(t, db, other.ID), 1, "another amp-api schedules at once")
}

// TestStartAndStopTurnSchedulingOnAndOff: through the routes, a stopped
// monitor gets no run, and a started one gets its run at the next tick.
func TestStartAndStopTurnSchedulingOnAndOff(t *testing.T) {
	w := newEvalWorld(t)
	clock := &testClock{t: dbx.Now()}
	s := newTestScheduler(w.db, "amp-1", clock)
	ctx := context.Background()
	var m MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("latency_performance", "Speed", nil)), &m))
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPost, monitorURL("quality", "/stop"), nil, nil))
	clock.add(time.Minute)
	require.NoError(t, s.tick(ctx))
	assert.Empty(t, runsOf(t, w.db, m.ID))

	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPost, monitorURL("quality", "/start"), nil, nil))
	clock.add(time.Minute)
	require.NoError(t, s.tick(ctx))
	assert.Len(t, runsOf(t, w.db, m.ID), 1)
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, monitorURL("quality", ""), nil, &m))
	assert.Equal(t, "Active", m.Status)
	require.NotNil(t, m.LatestRun)
	assert.Equal(t, runPending, m.LatestRun.Status)
}

// TestStopFailsWaitingRuns: stopping a future monitor fails its waiting runs,
// so none is leased after the stop; a running run goes on. A failed run
// doesn't change a future monitor's status, as on main.
func TestStopFailsWaitingRuns(t *testing.T) {
	w := newQueueWorld(t)
	s := newTestScheduler(w.db, "amp-1", w.clock)
	ctx := context.Background()
	var m MonitorResponse
	body := with(futureMonitor("quality", eval("latency_performance", "Speed", nil)), "intervalMinutes", 10)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, body, &m))
	w.clock.add(time.Minute)
	require.NoError(t, s.tick(ctx))
	w.clock.add(10 * time.Minute)
	require.NoError(t, s.tick(ctx))
	runs := runsOf(t, w.db, m.ID)
	require.Len(t, runs, 2)
	running := w.leaseRun(t, queryCaller)
	require.NotNil(t, running)
	require.Equal(t, runs[0].ID, running.ID)
	waiting := runs[1]
	require.Equal(t, runPending, waiting.State)

	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPost, monitorURL("quality", "/stop"), nil, &m))
	assert.Equal(t, "Suspended", m.Status)
	got := w.run(t, waiting.ID)
	assert.Equal(t, runFailed, got.State)
	assert.Equal(t, errMonitorStopped, deref(got.Error))
	require.NotNil(t, got.CompletedAt)
	assert.Equal(t, runRunning, w.run(t, running.ID).State, "a running run goes on")
	assert.Nil(t, w.leaseRun(t, queryCaller), "nothing is leased after the stop")

	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPost, monitorURL("quality", "/start"), nil, nil))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	require.NotNil(t, m.LatestRun)
	assert.Equal(t, runFailed, m.LatestRun.Status)
	assert.Equal(t, "Active", m.Status, "a future monitor is Active while it is scheduled, whatever its latest run")
}

// TestPastMonitorStatusFollowsItsScheduledRun: a past monitor is Active while its run
// waits or runs, and Failed once its run failed; its status comes from its
// latest run.
func TestPastMonitorStatusFollowsItsScheduledRun(t *testing.T) {
	w := newEvalWorld(t)
	clock := &testClock{t: dbx.Now()}
	s := newTestScheduler(w.db, "amp-1", clock)
	ctx := context.Background()
	start, end := clock.now().Add(-48*time.Hour), clock.now().Add(-24*time.Hour)
	body := map[string]any{
		"name": "backfill", "displayName": "Backfill", "type": "past", "traceStart": start, "traceEnd": end,
		"evaluators": []any{eval("latency_performance", "Speed", nil)},
	}
	var m MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, body, &m))
	clock.add(time.Minute)
	require.NoError(t, s.tick(ctx))
	runs := runsOf(t, w.db, m.ID)
	require.Len(t, runs, 1)
	assert.True(t, runs[0].TraceStart.Equal(start), "the monitor's window: %s", runs[0].TraceStart)
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("backfill", ""), nil, &m))
	assert.Equal(t, "Active", m.Status, "its run waits")

	require.NoError(t, w.db.Model(&runRow{}).Where("id = ?", runs[0].ID).Updates(map[string]any{"state": runFailed, "error": "boom"}).Error)
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("backfill", ""), nil, &m))
	assert.Equal(t, "Failed", m.Status)
	clock.add(time.Hour)
	require.NoError(t, s.tick(ctx))
	assert.Len(t, runsOf(t, w.db, m.ID), 1, "a past monitor runs once")
}
