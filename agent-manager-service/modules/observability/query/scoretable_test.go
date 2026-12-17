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
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// spanScore is a score of one span of trace by a monitor of sc's agent, given by run at scoredAt.
func spanScore(sc store.Scope, monitor, run, trace string, start, scoredAt time.Time, v float64) scoreRow {
	ppm := toPPM(v)
	return scoreRow{
		OrgID: sc.OrgID, ProjectID: sc.ProjectID, AgentID: sc.AgentID, MonitorID: monitor, RunID: run, Evaluator: "Short", Level: levelLLM,
		TraceID: trace, SpanID: spanID(0, 1), SpanLabel: "gpt-4o", ScorePPM: &ppm, TraceStart: start, ScoredAt: scoredAt,
	}
}

// newScope is a scope of a new organization, project and agent.
func newScope() store.Scope {
	return store.Scope{OrgID: uuid.NewString(), ProjectID: uuid.NewString(), AgentID: uuid.NewString()}
}

// TestTheNewestScoreOfASpanWins: a span scored again by its monitor keeps one row, the newer score; an older score
// saved after it changes nothing, and so does saving the same batch twice. Another monitor's score of the span is a
// row of its own.
func TestTheNewestScoreOfASpanWins(t *testing.T) { eachDB(t, newestScoreWins) }

func newestScoreWins(t *testing.T, db *gorm.DB) {
	ctx, sc, start := context.Background(), newScope(), testNow.Add(-time.Hour)
	monitor, other := uuid.NewString(), uuid.NewString()
	first, rerun, late := uuid.NewString(), uuid.NewString(), uuid.NewString()
	require.NoError(t, saveScores(ctx, db, []scoreRow{spanScore(sc, monitor, first, traceID(0), start, testNow, 0.2)}))
	newer := []scoreRow{spanScore(sc, monitor, rerun, traceID(0), start, testNow.Add(time.Minute), 0.8)}
	require.NoError(t, saveScores(ctx, db, newer))
	require.NoError(t, saveScores(ctx, db, newer))
	require.NoError(t, saveScores(ctx, db, []scoreRow{spanScore(sc, monitor, late, traceID(0), start, testNow.Add(-time.Minute), 0.1)}))

	rows := savedScores(t, db)
	require.Len(t, rows, 1)
	assert.Equal(t, rerun, rows[0].RunID)
	assert.InDelta(t, 0.8, *rows[0].value(), 1e-9)
	assert.True(t, rows[0].ScoredAt.Equal(testNow.Add(time.Minute)), "scored at %v", rows[0].ScoredAt)

	require.NoError(t, saveScores(ctx, db, []scoreRow{spanScore(sc, other, uuid.NewString(), traceID(0), start, testNow, 0.3)}))
	got, err := traceScoreRows(ctx, db, sc, []string{monitor, other}, []string{traceID(0)}, time.Time{}, time.Time{})
	require.NoError(t, err)
	require.Len(t, got, 2)
	values := map[string]float64{}
	for _, r := range got {
		values[r.MonitorID] = *r.value()
	}
	assert.Equal(t, map[string]float64{monitor: 0.8, other: 0.3}, values)
}

// TestATraceKeepsItsEarliestStart: every row of a trace has the earliest start a run saw for it, and its minute, so
// the trace has one place in the score filter's order.
func TestATraceKeepsItsEarliestStart(t *testing.T) { eachDB(t, earliestStart) }

func earliestStart(t *testing.T, db *gorm.DB) {
	ctx, sc, monitor := context.Background(), newScope(), uuid.NewString()
	start := testNow.Add(-time.Hour).Truncate(time.Minute).Add(30 * time.Second)
	later := spanScore(sc, monitor, uuid.NewString(), traceID(0), start.Add(45*time.Second), testNow, 0.5)
	require.NoError(t, saveScores(ctx, db, []scoreRow{later}))
	earlier := spanScore(sc, monitor, uuid.NewString(), traceID(0), start, testNow, 0.5)
	earlier.Evaluator = "Other"
	require.NoError(t, saveScores(ctx, db, []scoreRow{earlier}))
	again := later
	again.TraceStart, again.ScoredAt = start.Add(2*time.Minute), testNow.Add(time.Minute)
	require.NoError(t, saveScores(ctx, db, []scoreRow{again}))

	rows := savedScores(t, db)
	require.Len(t, rows, 2)
	for _, r := range rows {
		assert.True(t, r.TraceStart.Equal(start), "%s: start %v, want %v", r.Evaluator, r.TraceStart, start)
		assert.True(t, r.TraceMinute.Equal(start.Truncate(time.Minute)), "%s: minute %v", r.Evaluator, r.TraceMinute)
	}
}

// TestExpiredScoresAreDeletedOnceAnHour: the scheduler that holds the lock deletes the rows of traces that started
// more than the retention ago and keeps the rest, at most once an hour; another one deletes nothing, and so does a
// scheduler with no retention.
func TestExpiredScoresAreDeletedOnceAnHour(t *testing.T) { eachDB(t, expiredScores) }

func expiredScores(t *testing.T, db *gorm.DB) {
	ctx, sc, monitor := context.Background(), newScope(), uuid.NewString()
	clock := &testClock{t: testNow}
	day := 24 * time.Hour
	saved := func(n int, age time.Duration) {
		t.Helper()
		require.NoError(t, saveScores(ctx, db, []scoreRow{spanScore(sc, monitor, uuid.NewString(), traceID(n), clock.now().Add(-age), testNow, 0.5)}))
	}
	traces := func() []string {
		var ids []string
		for _, r := range savedScores(t, db) {
			ids = append(ids, r.TraceID)
		}
		return ids
	}
	saved(0, 31*day)
	saved(1, 30*day-time.Minute)
	saved(2, time.Hour)

	require.NoError(t, newTestScheduler(db, "q-0", clock).Tick(ctx), "no retention")
	assert.Len(t, traces(), 3)
	s := newTestScheduler(db, "q-0", clock).ExpireScores(30 * day)
	require.NoError(t, newTestScheduler(db, "q-1", clock).ExpireScores(30*day).Tick(ctx))
	assert.Len(t, traces(), 3, "a scheduler without the lock deleted scores")
	require.NoError(t, s.Tick(ctx))
	assert.Equal(t, []string{traceID(1), traceID(2)}, traces())

	clock.add(10 * time.Minute)
	saved(3, 40*day)
	require.NoError(t, s.Tick(ctx))
	assert.Len(t, traces(), 3, "scores were deleted twice in an hour")
	clock.add(time.Hour)
	require.NoError(t, s.Tick(ctx))
	assert.Equal(t, []string{traceID(2)}, traces())
}

// TestDeletedAgentsScoresAreGone: an agent.deleted message deletes the agent's rows and keeps other agents' and other
// organizations' rows; deleting it again succeeds.
func TestDeletedAgentsScoresAreGone(t *testing.T) { eachDB(t, deletedAgentsScores) }

func deletedAgentsScores(t *testing.T, db *gorm.DB) {
	ctx, gone, monitor := context.Background(), newScope(), uuid.NewString()
	sameOrg, otherOrg := gone, gone
	sameOrg.AgentID, otherOrg.OrgID = uuid.NewString(), uuid.NewString()
	for n, sc := range []store.Scope{gone, gone, sameOrg, otherOrg} {
		require.NoError(t, saveScores(ctx, db, []scoreRow{spanScore(sc, monitor, uuid.NewString(), traceID(n), testNow, testNow, 0.5)}))
	}
	d := NewDeleter(memory.New(), db, slog.New(slog.DiscardHandler))
	for range 2 {
		require.NoError(t, d.AgentDeleted(ctx, agentDeleted(uuid.NewString(), gone.OrgID, gone.AgentID)))
		var left []string
		for _, r := range savedScores(t, db) {
			left = append(left, r.TraceID)
		}
		assert.ElementsMatch(t, []string{traceID(2), traceID(3)}, left)
	}
}

// TestAnotherScopeReadsNoScoreRow: a read with another organization's or another agent's Scope gets no row, even
// with the right monitor, run and trace IDs.
func TestAnotherScopeReadsNoScoreRow(t *testing.T) { eachDB(t, anotherScope) }

func anotherScope(t *testing.T, db *gorm.DB) {
	ctx, sc, monitor, run := context.Background(), newScope(), uuid.NewString(), uuid.NewString()
	start := testNow.Add(-time.Hour)
	row := spanScore(sc, monitor, run, traceID(0), start, testNow, 0.5)
	require.NoError(t, saveScores(ctx, db, []scoreRow{row}))
	otherOrg, otherAgent := sc, sc
	otherOrg.OrgID, otherAgent.AgentID = uuid.NewString(), uuid.NewString()
	from, to := start.Add(-time.Hour), start.Add(time.Hour)
	for name, s := range map[string]store.Scope{"the agent's own": sc, "another organization's": otherOrg, "another agent's": otherAgent} {
		want := 0
		if s == sc {
			want = 1
		}
		scores, err := traceScoreRows(ctx, db, s, []string{monitor}, []string{traceID(0)}, from, to)
		require.NoError(t, err)
		assert.Len(t, scores, want, "%s: trace scores", name)
		runScores, err := runScoreRows(ctx, db, s, monitor, run, nil, 10)
		require.NoError(t, err)
		assert.Len(t, runScores, want, "%s: run scores", name)
		ids, err := matchingTraces(ctx, db, s, []string{monitor}, scoreFilter{level: scoreLevelSpan}, from, to, "asc", nil, 10)
		require.NoError(t, err)
		assert.Len(t, ids, want, "%s: the score filter", name)
		q := monitorScoreQuery{mon: monitorCopy{ID: monitor}, from: from, to: to}
		points, err := tracePointRows(ctx, db, s, q, 10)
		require.NoError(t, err)
		assert.Len(t, points, want, "%s: chart points", name)
		minutes, err := minutePointRows(ctx, db, s, q, 10)
		require.NoError(t, err)
		assert.Len(t, minutes, want, "%s: minute points", name)
	}
}
