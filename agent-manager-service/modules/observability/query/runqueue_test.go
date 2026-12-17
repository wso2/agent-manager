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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// addRun adds a pending run of a monitor, made at created.
func addRun(t *testing.T, db *gorm.DB, m monitorCopy, created time.Time) string {
	t.Helper()
	run := runRow{
		ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: created.Add(-time.Hour), TraceEnd: created,
		Evaluators: m.Evaluators, State: runPending, CreatedAt: created,
	}
	require.NoError(t, db.Create(&run).Error)
	return run.ID
}

// runNow reads a run back.
func runNow(t *testing.T, db *gorm.DB, id string) runRow {
	t.Helper()
	var row runRow
	require.NoError(t, db.Where("id = ?", id).Take(&row).Error)
	return row
}

// TestTwoRunnersNeverGetTheSameRun: runners asking together each get a run nobody else has, and never two runs of one monitor.
func TestTwoRunnersNeverGetTheSameRun(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		clock := &testClock{t: dbx.Now()}
		q := runQueue{db: db, now: clock.now}
		const monitors = 12
		byRun := map[string]string{}
		for i := range monitors {
			m := addMonitor(t, db, orgOne, monitorFuture, nil, clock.now())
			for j := range 2 {
				byRun[addRun(t, db, m, clock.now().Add(-time.Duration(2*monitors-2*i-j)*time.Second))] = m.ID
			}
		}
		var mu sync.Mutex
		got := map[string]int{}
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				for range 3 * monitors {
					run, err := q.claim(context.Background(), true)
					if err != nil {
						t.Errorf("claim: %v", err)
						return
					}
					if run != nil {
						mu.Lock()
						got[run.ID]++
						mu.Unlock()
					}
				}
			})
		}
		wg.Wait()
		assert.Len(t, got, monitors, "one run of each monitor is taken, the other waits")
		perMonitor := map[string]int{}
		for id, n := range got {
			assert.Equal(t, 1, n, "run %s taken %d times", id, n)
			perMonitor[byRun[id]]++
		}
		for m, n := range perMonitor {
			assert.Equal(t, 1, n, "monitor %s has %d runs running", m, n)
		}
		var running int64
		require.NoError(t, db.Model(&runRow{}).Where("state = ?", runRunning).Count(&running).Error)
		assert.Equal(t, int64(monitors), running)
	})
}

// TestOneRunOfAMonitorAtATime: a monitor's next run is taken only once the one before it has ended; its holder alone
// ends it, once, with its totals.
func TestOneRunOfAMonitorAtATime(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		q := runQueue{db: db, now: clock.now}
		m := addMonitor(t, db, orgOne, monitorFuture, nil, clock.now())
		older, newer := addRun(t, db, m, clock.now().Add(-2*time.Second)), addRun(t, db, m, clock.now().Add(-time.Second))

		first, err := q.claim(ctx, true)
		require.NoError(t, err)
		require.NotNil(t, first)
		assert.Equal(t, older, first.ID, "oldest first")
		assert.Equal(t, []any{runRunning, 1}, []any{first.State, first.Attempts})
		require.NotNil(t, first.StartedAt)
		waits, err := q.claim(ctx, true)
		require.NoError(t, err)
		assert.Nil(t, waits, "the monitor's other run waits")
		assert.Equal(t, runPending, runNow(t, db, newer).State)

		mean := 750_000
		hour := clock.now().UTC().Truncate(time.Hour)
		totals := []runTotalRow{{
			OrgID: orgOne, RunID: older, DisplayName: "Speed", SpanLabel: "planner", Hour: hour, Identifier: "latency_performance", Level: "agent",
			Total: 4, Skipped: 1, MeanPPM: &mean,
		}}
		require.ErrorIs(t, q.finish(ctx, older, "not-its-lease", runSuccess, "", totals), errNotHeld)
		require.NoError(t, q.finish(ctx, older, deref(first.ClaimedBy), runSuccess, "", totals))
		require.ErrorIs(t, q.finish(ctx, older, deref(first.ClaimedBy), runFailed, "again", nil), errNotHeld, "a run ends once")
		done := runNow(t, db, older)
		assert.Equal(t, runSuccess, done.State)
		assert.Nil(t, done.Error)
		require.NotNil(t, done.CompletedAt)
		var kept []runTotalRow
		require.NoError(t, db.Where("run_id = ?", older).Find(&kept).Error)
		require.Len(t, kept, 1)
		assert.True(t, kept[0].Hour.Equal(hour), "the hour is kept: %s", kept[0].Hour)
		kept[0].Hour = hour
		assert.Equal(t, totals, kept)

		second, err := q.claim(ctx, true)
		require.NoError(t, err)
		require.NotNil(t, second, "the next run, once the first ended")
		assert.Equal(t, newer, second.ID)
		long := strings.Repeat("é", maxRunError+10)
		require.NoError(t, q.finish(ctx, newer, deref(second.ClaimedBy), runFailed, " the runner is unreachable "+long, nil))
		failed := runNow(t, db, newer)
		assert.Equal(t, runFailed, failed.State)
		assert.Len(t, []rune(deref(failed.Error)), maxRunError, "the error is cut to its column")
	})
}

// TestRunIsTakenThreeTimesThenFails: a run its holder stops asking for returns to pending under a new lease, and
// fails when its third lease ends. Asking again keeps it. A run fails 30 minutes after its start, or after it was made
// when it never started.
func TestRunIsTakenThreeTimesThenFails(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		q := runQueue{db: db, now: clock.now}
		m := addMonitor(t, db, orgOne, monitorFuture, at(clock.now().Add(24*time.Hour)), clock.now())
		id := addRun(t, db, m, clock.now())

		var leases []string
		for attempt := 1; attempt <= maxRunAttempts; attempt++ {
			run, err := q.claim(ctx, true)
			require.NoError(t, err)
			require.NotNil(t, run, "attempt %d", attempt)
			lease := deref(run.ClaimedBy)
			assert.Equal(t, attempt, run.Attempts)
			assert.NotContains(t, leases, lease, "a new lease each time")
			leases = append(leases, lease)

			clock.add(time.Minute)
			until, err := q.extend(ctx, id, lease)
			require.NoError(t, err)
			assert.True(t, until.Equal(clock.now().Add(runLease)))
			_, err = q.extend(ctx, id, "not-its-lease")
			require.ErrorIs(t, err, errNotHeld)
			clock.add(runLease - time.Second)
			require.NoError(t, q.expire(ctx, clock.now()))
			assert.Equal(t, runRunning, runNow(t, db, id).State, "the extended lease still holds")

			clock.add(2 * time.Second)
			require.NoError(t, q.expire(ctx, clock.now()))
			row := runNow(t, db, id)
			require.ErrorIs(t, q.finish(ctx, id, lease, runSuccess, "", nil), errNotHeld, "the ended lease no longer ends the run")
			if attempt < maxRunAttempts {
				assert.Equal(t, runPending, row.State, "an ended lease returns the run to pending")
				assert.Nil(t, row.ClaimedBy)
				continue
			}
			assert.Equal(t, runFailed, row.State, "the third ended lease fails it")
			assert.Equal(t, errNoReport, deref(row.Error))
			assert.Equal(t, maxRunAttempts, row.Attempts)
		}
		none, err := q.claim(ctx, true)
		require.NoError(t, err)
		assert.Nil(t, none)

		// The deadline: a running run and a pending one both fail at 30 minutes.
		other := addMonitor(t, db, orgOne, monitorFuture, at(clock.now().Add(24*time.Hour)), clock.now())
		taken, neverTaken := addRun(t, db, m, clock.now()), addRun(t, db, other, clock.now().Add(time.Second))
		run, err := q.claim(ctx, true)
		require.NoError(t, err)
		require.Equal(t, taken, run.ID)
		clock.add(runTime + 2*time.Second)
		late, err := q.claim(ctx, true)
		require.NoError(t, err)
		assert.Nil(t, late, "a run past its deadline isn't taken")
		require.NoError(t, q.expire(ctx, clock.now()))
		for id, message := range map[string]string{taken: errTooLong, neverTaken: errNotStarted} {
			row := runNow(t, db, id)
			assert.Equal(t, runFailed, row.State)
			assert.Equal(t, message, deref(row.Error))
		}
	})
}

// TestRunTotalsAddUpPerEvaluator: a run's totals for each span label and hour add up to one line per evaluator, whose
// mean weighs each row by the scores it holds.
func TestRunTotalsAddUpPerEvaluator(t *testing.T) {
	ppm := func(v int) *int { return &v }
	hour := testNow.Truncate(time.Hour)
	got := byEvaluator([]runTotalRow{
		{DisplayName: "Tone", SpanLabel: "planner", Hour: hour, Identifier: "tone", Level: "agent", Total: 3, Skipped: 1, MeanPPM: ppm(500_000)},
		{DisplayName: "Tone", SpanLabel: "writer", Hour: hour, Identifier: "tone", Level: "agent", Total: 6, Failed: 2, MeanPPM: ppm(1_000_000)},
		{DisplayName: "Tone", SpanLabel: "writer", Hour: hour.Add(time.Hour), Identifier: "tone", Level: "agent", Total: 2, Skipped: 2},
		{DisplayName: "Speed", Hour: hour, Identifier: "latency_performance", Level: "trace", Total: 1, Failed: 1},
	})
	require.Len(t, got, 2)
	require.NotNil(t, got[0].Mean)
	assert.InDelta(t, (0.5*2+1.0*4)/6, *got[0].Mean, 1e-9)
	got[0].Mean = nil
	assert.Equal(t, []evaluatorTotal{
		{DisplayName: "Tone", Identifier: "tone", Level: "agent", Total: 11, Skipped: 3, Failed: 2},
		{DisplayName: "Speed", Identifier: "latency_performance", Level: "trace", Total: 1, Failed: 1},
	}, got)
}

// TestRunHasThirtyMinutesFromItsFirstStart: waiting is not running. A run that waited 20 minutes and then started is
// still running 35 minutes after it was made, is taken again after a lost lease, and fails 30 minutes after its first
// start. A run that never started fails 30 minutes after it was made.
func TestRunHasThirtyMinutesFromItsFirstStart(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		made := dbx.Now()
		clock := &testClock{t: made}
		q := runQueue{db: db, now: clock.now}
		next := at(made.Add(24 * time.Hour))
		waited := addRun(t, db, addMonitor(t, db, orgOne, monitorFuture, next, made), made)
		never := addRun(t, db, addMonitor(t, db, orgTwo, monitorFuture, next, made), made.Add(time.Second))
		expire := func(d time.Duration) {
			t.Helper()
			clock.t = made.Add(d)
			require.NoError(t, q.expire(ctx, clock.now()))
		}

		clock.t = made.Add(20 * time.Minute)
		run, err := q.claim(ctx, true)
		require.NoError(t, err)
		require.Equal(t, waited, run.ID)
		expire(23 * time.Minute)
		require.Equal(t, runPending, runNow(t, db, waited).State, "its lease ended: it waits again")

		expire(30 * time.Minute)
		require.Equal(t, runPending, runNow(t, db, never).State, "30 minutes after it was made, less a second")
		expire(31 * time.Minute)
		require.Equal(t, []any{runFailed, errNotStarted}, []any{runNow(t, db, never).State, deref(runNow(t, db, never).Error)})

		clock.t = made.Add(35 * time.Minute)
		run, err = q.claim(ctx, true)
		require.NoError(t, err)
		require.NotNil(t, run, "taken again 35 minutes after it was made, 15 after its start")
		require.Equal(t, waited, run.ID)
		require.True(t, run.StartedAt.Equal(made.Add(20*time.Minute)), "it keeps its first start: %s", run.StartedAt)
		expire(35 * time.Minute)
		require.Equal(t, runRunning, runNow(t, db, waited).State)

		clock.t = made.Add(49 * time.Minute)
		_, err = q.extend(ctx, waited, deref(run.ClaimedBy))
		require.NoError(t, err)
		expire(50 * time.Minute)
		require.Equal(t, runRunning, runNow(t, db, waited).State, "30 minutes after its start, not more")
		expire(50*time.Minute + time.Second)
		require.Equal(t, []any{runFailed, errTooLong}, []any{runNow(t, db, waited).State, deref(runNow(t, db, waited).Error)})
	})
}

// TestClaimLeavesARunAStopFailedMeanwhile: a stop that fails a run after claim read it, while claim waits for the
// monitor's lock, leaves it failed, and claim takes no run. Only PostgreSQL lets another transaction write between
// claim's read and its lock: SQLite takes the write lock when a transaction begins.
func TestClaimLeavesARunAStopFailedMeanwhile(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		if db.Name() != "postgres" {
			t.Skip("only PostgreSQL lets a write in between")
		}
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		q := runQueue{db: db, now: clock.now}
		m := addMonitor(t, db, orgOne, monitorFuture, at(clock.now().Add(time.Hour)), clock.now())
		id := addRun(t, db, m, clock.now())

		stop := db.Begin()
		require.NoError(t, stop.Error)
		require.NoError(t, lockMonitor(stop, orgOne, m.ID))
		type claimed struct {
			run *runRow
			err error
		}
		done := make(chan claimed, 1)
		go func() {
			run, err := q.claim(ctx, true)
			done <- claimed{run, err}
		}()
		require.Eventually(t, func() bool {
			var waiting int64
			err := db.Raw("SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting).Error
			return err == nil && waiting > 0
		}, 10*time.Second, 10*time.Millisecond, "claim read the run and waits for the monitor's lock")
		require.NoError(t, failWaitingRuns(stop, orgOne, m.ID, errMonitorStopped, clock.now()))
		require.NoError(t, stop.Commit().Error)

		got := <-done
		require.NoError(t, got.err)
		assert.Nil(t, got.run, "no run is taken")
		assert.Equal(t, []any{runFailed, errMonitorStopped}, []any{runNow(t, db, id).State, deref(runNow(t, db, id).Error)})
	})
}

// TestAPastMonitorsRunHasSixHours: a future monitor's run fails 30 minutes after its first start, and a past
// monitor's run 6 hours after. A past monitor's run started 2 hours ago is still running, and is taken again after a
// lost lease.
func TestAPastMonitorsRunHasSixHours(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		made := dbx.Now()
		clock := &testClock{t: made}
		q := runQueue{db: db, now: clock.now}
		past := addRun(t, db, addMonitor(t, db, orgOne, monitorPast, nil, made), made)
		future := addRun(t, db, addMonitor(t, db, orgTwo, monitorFuture, at(made.Add(24*time.Hour)), made), made)
		leases := map[string]string{}
		for range 2 {
			run, err := q.claim(ctx, true)
			require.NoError(t, err)
			require.NotNil(t, run)
			assert.Equal(t, run.ID == past, run.Past, "claim says whether the run is a past monitor's")
			leases[run.ID] = deref(run.ClaimedBy)
		}
		require.Len(t, leases, 2)
		// after moves the clock to d after the first start, keeps the running runs' leases, and ends what is due.
		after := func(d time.Duration) {
			t.Helper()
			clock.t = made.Add(d)
			for id, lease := range leases {
				if runNow(t, db, id).State == runRunning {
					_, err := q.extend(ctx, id, lease)
					require.NoError(t, err)
				}
			}
			require.NoError(t, q.expire(ctx, clock.now()))
		}
		state := func(id string) []any {
			t.Helper()
			row := runNow(t, db, id)
			return []any{row.State, deref(row.Error)}
		}

		after(runTime)
		assert.Equal(t, []any{runRunning, ""}, state(future), "30 minutes after its start, less a second")
		after(runTime + time.Second)
		assert.Equal(t, []any{runFailed, errTooLong}, state(future))
		after(2 * time.Hour)
		assert.Equal(t, []any{runRunning, ""}, state(past), "a past monitor's run started 2 hours ago is still running")

		clock.t = made.Add(2*time.Hour + runLease + time.Second)
		require.NoError(t, q.expire(ctx, clock.now()))
		require.Equal(t, runPending, runNow(t, db, past).State, "its lease ended: it waits again")
		run, err := q.claim(ctx, true)
		require.NoError(t, err)
		require.NotNil(t, run, "taken again 2 hours after its first start")
		require.Equal(t, past, run.ID)
		leases[past] = deref(run.ClaimedBy)

		after(pastRunTime)
		assert.Equal(t, []any{runRunning, ""}, state(past), "6 hours after its first start, less a second")
		after(pastRunTime + time.Second)
		assert.Equal(t, []any{runFailed, errPastTooLong}, state(past))
	})
}
