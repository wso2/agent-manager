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
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ampAPI takes the reports a RunReports sends, unless it is away; the report of the run named refused can't be sent.
type ampAPI struct {
	away    bool
	refused string
	got     []obsproto.RunReport
}

func (a *ampAPI) send(_ context.Context, id, kind string, body any) error {
	if a.away {
		return errNotConnected
	}
	if id == a.refused {
		return errors.New("the report can't be sent")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	var rep obsproto.RunReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return err
	}
	if kind != obsproto.KindRunReport || id != rep.RunID {
		panic("a run report is sent as run.report under its run's ID")
	}
	a.got = append(a.got, rep)
	return nil
}

// confirm confirms a report as amp-api does.
func confirm(t *testing.T, r *RunReports, runID string) {
	t.Helper()
	require.NoError(t, r.Confirmed(context.Background(), obsproto.Message{ID: runID, Kind: obsproto.KindConfirm}))
}

// TestRunReportWaitsUntilAmpAPIConfirmsIt: an ended run's report holds its state, window, error and totals. It waits
// while amp-api is away, is sent again until amp-api confirms it, and never after. A run that hasn't ended has none.
func TestRunReportWaitsUntilAmpAPIConfirmsIt(t *testing.T) { eachDB(t, runReportWaits) }

func runReportWaits(t *testing.T, db *gorm.DB) {
	ctx := context.Background()
	clock := &testClock{t: dbx.Now()}
	q := runQueue{db: db, now: clock.now}
	api := &ampAPI{away: true}
	reports := NewRunReports(db, api.send, nil)
	m := addMonitor(t, db, orgOne, monitorFuture, nil, clock.now())
	scored, stopped := addRun(t, db, m, clock.now().Add(-2*time.Second)), addRun(t, db, m, clock.now().Add(-time.Second))
	waiting := addRun(t, db, addMonitor(t, db, orgTwo, monitorFuture, nil, clock.now()), clock.now())

	require.NoError(t, reports.Send(ctx))
	require.Empty(t, api.got, "no run has ended")

	run, err := q.claim(ctx, true)
	require.NoError(t, err)
	require.Equal(t, scored, run.ID)
	mean := 750_000
	clock.add(time.Minute)
	require.NoError(t, q.finish(ctx, scored, deref(run.ClaimedBy), runSuccess, "", []runTotalRow{
		{OrgID: orgOne, RunID: scored, DisplayName: "Speed", Identifier: "latency_performance", Level: "trace", Total: 4, Skipped: 1, MeanPPM: &mean},
		{OrgID: orgOne, RunID: scored, DisplayName: "Tone", Identifier: "tone", Level: "llm", Total: 2, Failed: 2},
	}))
	clock.add(time.Minute)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return failWaitingRuns(tx, orgOne, m.ID, errMonitorStopped, clock.now())
	}))

	require.ErrorIs(t, reports.Send(ctx), errNotConnected, "amp-api is away")
	require.Empty(t, api.got)

	api.away = false
	require.NoError(t, reports.Send(ctx))
	require.Len(t, api.got, 2, "both ended runs, and not the one that waits")
	first, second := api.got[0], api.got[1]
	orig := runNow(t, db, scored)
	mean75 := 0.75
	require.Equal(t, []any{scored, orgOne, m.ID, obsproto.RunSuccess, ""}, []any{first.RunID, first.OrgID, first.MonitorID, first.State, first.Error})
	require.True(t, first.TraceStart.Equal(orig.TraceStart) && first.TraceEnd.Equal(orig.TraceEnd), "the run's window")
	require.True(t, first.CompletedAt.Equal(*orig.CompletedAt) && first.StartedAt != nil)
	require.Equal(t, []obsproto.RunTotal{
		{Evaluator: "Speed", Identifier: "latency_performance", Level: "trace", Total: 4, Skipped: 1, Mean: &mean75},
		{Evaluator: "Tone", Identifier: "tone", Level: "llm", Total: 2, Failed: 2},
	}, first.Totals)
	require.Equal(t, []any{stopped, obsproto.RunFailed, errMonitorStopped}, []any{second.RunID, second.State, second.Error})
	require.Empty(t, second.Totals)

	confirm(t, reports, scored)
	confirm(t, reports, scored)
	confirm(t, reports, uuid.NewString())
	confirm(t, reports, "")
	api.got = nil
	require.NoError(t, reports.Send(ctx))
	require.Len(t, api.got, 1, "only the report amp-api hasn't confirmed is sent again")
	require.Equal(t, stopped, api.got[0].RunID)

	confirm(t, reports, stopped)
	api.got = nil
	require.NoError(t, reports.Send(ctx))
	require.Empty(t, api.got, "a confirmed report is sent no more")
	require.False(t, runNow(t, db, waiting).Reported)
	require.Equal(t, runPending, runNow(t, db, waiting).State)
}

// TestReportThatCannotBeSentDoesNotHoldBackTheOthers: when one report can't be sent, those after it still go, and it
// goes with a later send.
func TestReportThatCannotBeSentDoesNotHoldBackTheOthers(t *testing.T) {
	db := planeDB(t)
	ctx := context.Background()
	now := dbx.Now()
	api := &ampAPI{}
	reports := NewRunReports(db, api.send, nil)
	m := addMonitor(t, db, orgOne, monitorFuture, nil, now)
	ids := []string{addRun(t, db, m, now), addRun(t, db, m, now), addRun(t, db, m, now)}
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return failWaitingRuns(tx, orgOne, m.ID, errMonitorStopped, now) }))
	slices.Sort(ids)

	api.refused = ids[0]
	require.ErrorContains(t, reports.Send(ctx), "can't be sent", "the send says one report failed")
	require.Len(t, api.got, 2, "the reports after the one that failed")
	require.Equal(t, ids[1:], []string{api.got[0].RunID, api.got[1].RunID})
	confirm(t, reports, ids[1])
	confirm(t, reports, ids[2])

	api.refused, api.got = "", nil
	require.NoError(t, reports.Send(ctx))
	require.Len(t, api.got, 1)
	require.Equal(t, ids[0], api.got[0].RunID, "the report that failed is sent again")
}

// TestRunReportFitsOneMessage: the largest report a monitor's limits allow, 50 evaluators with the longest names and
// the longest error, keeps its totals. One with more totals than fit is sent without them and says so. Both are
// smaller than the largest message amp-api reads from a plane.
func TestRunReportFitsOneMessage(t *testing.T) {
	now := dbx.Now()
	failed := strings.Repeat("<", maxRunError)
	run := runRow{
		ID: uuid.NewString(), OrgID: orgOne, MonitorID: uuid.NewString(), State: runFailed,
		TraceStart: now.Add(-time.Hour), TraceEnd: now, StartedAt: &now, CompletedAt: &now, Error: &failed,
	}
	totals := func(n int) []runTotalRow {
		mean := 333_333
		rows := make([]runTotalRow, n)
		for i := range rows {
			// 128 characters that each take six bytes as JSON.
			name := fmt.Sprintf("%03d", i) + strings.Repeat("<", 125)
			rows[i] = runTotalRow{
				OrgID: orgOne, RunID: run.ID, DisplayName: name, Identifier: strings.Repeat("a", 128), Level: "trace",
				Total: math.MaxInt, Skipped: math.MaxInt, Failed: math.MaxInt, MeanPPM: &mean,
			}
		}
		return rows
	}
	size := func(rep obsproto.RunReport) int {
		body, err := json.Marshal(rep)
		require.NoError(t, err)
		msg, err := json.Marshal(obsproto.Message{ID: run.ID, Kind: obsproto.KindRunReport, Body: body})
		require.NoError(t, err)
		return len(msg)
	}

	largest := run.report(totals(50), nil)
	require.Len(t, largest.Totals, 50, "the most evaluators a monitor has fit")
	require.Equal(t, failed, largest.Error)
	require.LessOrEqual(t, size(largest), obsproto.MaxPlaneMessageBytes)

	over := run.report(totals(500), nil)
	require.Empty(t, over.Totals, "totals that don't fit are left out")
	require.True(t, strings.HasPrefix(over.Error, errTotalsTooLarge+"; <"), "the error says so, before the run's own")
	require.Len(t, []rune(over.Error), maxRunError)
	require.LessOrEqual(t, size(over), obsproto.MaxPlaneMessageBytes)

	run.State, run.Error = runSuccess, nil
	require.Equal(t, errTotalsTooLarge, run.report(totals(500), nil).Error)
}

// TestRunReportSaysWhenTheMonitorRunsNext: the report of a started future monitor's run carries when the monitor runs
// next, as the plane has it when the report is sent; a stopped or past monitor's carries none.
func TestRunReportSaysWhenTheMonitorRunsNext(t *testing.T) { eachDB(t, runReportNextRun) }

func runReportNextRun(t *testing.T, db *gorm.DB) {
	ctx := context.Background()
	now := dbx.Now()
	next := now.Add(time.Hour)
	started := addMonitor(t, db, orgOne, monitorFuture, &next, now)
	stopped := addMonitor(t, db, orgOne, monitorFuture, nil, now)
	past := addMonitor(t, db, orgOne, monitorPast, nil, now)
	require.NoError(t, db.Model(&monitorCopy{}).Where("id = ?", past.ID).Update("next_run_at", next).Error)
	for _, m := range []monitorCopy{started, stopped, past} {
		id := addRun(t, db, m, now.Add(-time.Minute))
		require.NoError(t, db.Model(&runRow{}).Where("id = ?", id).Updates(map[string]any{"state": runFailed, "completed_at": now}).Error)
	}
	api := &ampAPI{}
	reports := NewRunReports(db, api.send, nil)
	sent := func() map[string]*time.Time {
		t.Helper()
		api.got = nil
		require.NoError(t, reports.Send(ctx))
		require.Len(t, api.got, 3)
		out := map[string]*time.Time{}
		for _, rep := range api.got {
			out[rep.MonitorID] = rep.NextRunAt
		}
		return out
	}

	got := sent()
	require.NotNil(t, got[started.ID])
	require.True(t, got[started.ID].Equal(next), "the started monitor's next run: %s", got[started.ID])
	require.Nil(t, got[stopped.ID], "a stopped monitor")
	require.Nil(t, got[past.ID], "a past monitor")

	later := next.Add(time.Hour)
	require.NoError(t, db.Model(&monitorCopy{}).Where("id = ?", started.ID).Update("next_run_at", later).Error)
	got = sent()
	require.NotNil(t, got[started.ID])
	require.True(t, got[started.ID].Equal(later), "a report sent again carries the time as it is now: %s", got[started.ID])
}
