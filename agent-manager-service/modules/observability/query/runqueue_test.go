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
					run, err := q.claim(context.Background())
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

		first, err := q.claim(ctx)
		require.NoError(t, err)
		require.NotNil(t, first)
		assert.Equal(t, older, first.ID, "oldest first")
		assert.Equal(t, []any{runRunning, 1}, []any{first.State, first.Attempts})
		require.NotNil(t, first.StartedAt)
		waits, err := q.claim(ctx)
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

		second, err := q.claim(ctx)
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
// fails when its third lease ends. Asking again keeps it. A run older than 30 minutes fails, running or not.
func TestRunIsTakenThreeTimesThenFails(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		clock := &testClock{t: dbx.Now()}
		q := runQueue{db: db, now: clock.now}
		m := addMonitor(t, db, orgOne, monitorFuture, nil, clock.now())
		id := addRun(t, db, m, clock.now())

		var leases []string
		for attempt := 1; attempt <= maxRunAttempts; attempt++ {
			run, err := q.claim(ctx)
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
		none, err := q.claim(ctx)
		require.NoError(t, err)
		assert.Nil(t, none)

		// The deadline: a running run and a pending one both fail at 30 minutes.
		other := addMonitor(t, db, orgOne, monitorFuture, nil, clock.now())
		taken, neverTaken := addRun(t, db, m, clock.now()), addRun(t, db, other, clock.now().Add(time.Second))
		run, err := q.claim(ctx)
		require.NoError(t, err)
		require.Equal(t, taken, run.ID)
		clock.add(runDeadline + 2*time.Second)
		late, err := q.claim(ctx)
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
