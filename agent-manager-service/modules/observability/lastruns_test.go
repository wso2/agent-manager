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
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// reportOf is a report of a run of the monitor over the hour before ended.
func reportOf(m MonitorDocument, org, state string, ended time.Time) obsproto.RunReport {
	return obsproto.RunReport{
		RunID: uuid.NewString(), OrgID: org, MonitorID: m.Metadata.UID, State: state,
		TraceStart: ended.Add(-time.Hour), TraceEnd: ended.Add(-time.Minute), CompletedAt: ended, Totals: []obsproto.RunTotal{},
	}
}

// sendReport sends a run report as the plane does, under its run's ID, and waits for amp-api to confirm it.
func sendReport(t *testing.T, p *testPlane, rep obsproto.RunReport) {
	t.Helper()
	body, err := json.Marshal(rep)
	require.NoError(t, err)
	p.send(obsproto.Message{ID: rep.RunID, Kind: obsproto.KindRunReport, Body: body})
	confirmed(t, p, rep.RunID)
}

// confirmed waits for amp-api's confirm of the message with id, passing over the setting changes it sends meanwhile.
func confirmed(t *testing.T, p *testPlane, id string) {
	t.Helper()
	for {
		msg := p.next()
		if msg.Kind == obsproto.KindConfirm {
			require.Equal(t, id, msg.ID)
			return
		}
		require.Equal(t, obsproto.KindSettingChanged, msg.Kind)
	}
}

// lastRunWorld is the evaluation routes and a served hub that keeps run reports, with observability-controller connected.
func lastRunWorld(t *testing.T) (evalWorld, *testPlane) {
	t.Helper()
	w := newEvalWorld(t)
	core := &fakeCore{}
	h := startHub(t, w.db, core, func(h *hub) {
		h.on(obsproto.KindRunReport, lastRuns{db: w.rt.DB, hub: h, log: w.rt.Logger()}.report)
	})
	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	p.fullCopy()
	return w, p
}

// TestLastRunReportShowsInTheMonitor: amp-api keeps the newest run report of a monitor and confirms each one. The
// monitor's answers show it; an older report, or the same one again, changes nothing.
func TestLastRunReportShowsInTheMonitor(t *testing.T) {
	w, p := lastRunWorld(t)
	var m, other MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &m))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("speed", eval("latency_performance", "Latency", nil)), &other))
	assert.Nil(t, m.Status.LatestRun, "no run was reported yet")

	now := time.Now().UTC().Truncate(time.Microsecond)
	mean, started := 0.75, now.Add(-10*time.Minute)
	first := reportOf(m, orgA, obsproto.RunSuccess, now.Add(-5*time.Minute))
	first.StartedAt = &started
	first.Totals = []obsproto.RunTotal{
		{Evaluator: "accuracy", Identifier: "accuracy", Level: "trace", Total: 4, Skipped: 1, Mean: &mean},
		{Evaluator: "Tone", Identifier: "tone", Level: "llm", Total: 2, Failed: 2},
	}
	sendReport(t, p, first)

	var list MonitorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, reader, http.MethodGet, monitorsURL, nil, &list))
	require.Len(t, list.List, 2)
	for _, got := range list.List {
		if got.Metadata.UID != m.Metadata.UID {
			assert.Nil(t, got.Status.LatestRun, "the other monitor has no run")
			continue
		}
		require.NotNil(t, got.Status.LatestRun)
		run := *got.Status.LatestRun
		assert.Equal(t, []any{first.RunID, obsproto.RunSuccess, (*string)(nil)}, []any{run.ID, run.Status, run.ErrorMessage})
		assert.True(t, run.TraceStart.Equal(first.TraceStart) && run.TraceEnd.Equal(first.TraceEnd), "the run's window")
		assert.True(t, run.CompletedAt.Equal(first.CompletedAt) && run.StartedAt != nil && run.StartedAt.Equal(started))
		assert.Equal(t, []EvaluatorScoreSummary{
			{EvaluatorName: "Accuracy", Level: "trace", Count: 4, SkippedCount: 1, Aggregations: map[string]any{"mean": 0.75}},
			{EvaluatorName: "Tone", Level: "llm", Count: 2, FailedCount: 2, Aggregations: map[string]any{"mean": nil}},
		}, run.Scores)
		assert.Equal(t, "Active", got.Status.State)
	}

	// A newer report replaces it; the older one sent again, and the newer one sent twice, change nothing.
	second := reportOf(m, orgA, obsproto.RunFailed, now)
	second.Error = strings.Repeat("é", maxRunError+10)
	for _, rep := range []obsproto.RunReport{second, first, second} {
		sendReport(t, p, rep)
	}
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	require.NotNil(t, m.Status.LatestRun)
	assert.Equal(t, []any{second.RunID, obsproto.RunFailed}, []any{m.Status.LatestRun.ID, m.Status.LatestRun.Status})
	require.NotNil(t, m.Status.LatestRun.ErrorMessage)
	assert.Len(t, []rune(*m.Status.LatestRun.ErrorMessage), maxRunError, "the error is cut to its column")
	assert.Empty(t, m.Status.LatestRun.Scores)
	assert.Equal(t, "Active", m.Status.State, "a future monitor goes on after a failed run")
	var rows int64
	require.NoError(t, w.db.Model(&lastRunRow{}).Count(&rows).Error)
	assert.Equal(t, int64(1), rows, "one row for the monitor")

	// The last run goes with its monitor.
	require.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, monitorURL("quality", ""), nil, nil))
	require.NoError(t, w.db.Model(&lastRunRow{}).Count(&rows).Error)
	assert.Zero(t, rows)
}

// reader is a Developer with the trace:read every role has, so it may read a run's means.
var reader = grants(roleGrants()["Developer"]...)

// TestLastRunScoresNeedScoreAndTraceRead: a monitor's last run shows its means only to a caller who may read scores
// and traces; any other caller gets the run with no scores.
func TestLastRunScoresNeedScoreAndTraceRead(t *testing.T) {
	w, p := lastRunWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &m))
	mean := 0.5
	rep := reportOf(m, orgA, obsproto.RunSuccess, time.Now().UTC().Truncate(time.Microsecond))
	rep.Totals = []obsproto.RunTotal{{Evaluator: "accuracy", Identifier: "accuracy", Level: "trace", Total: 2, Mean: &mean}}
	sendReport(t, p, rep)

	for _, c := range []struct {
		name   string
		perms  map[string]bool
		scores int
	}{
		{"monitor read only", grants(PermMonitorRead), 0},
		{"no score read", grants(PermMonitorRead, PermTracesRead), 0},
		{"no trace read", grants(PermMonitorRead, PermScoreRead), 0},
		{"score and trace read", grants(PermMonitorRead, PermScoreRead, PermTracesRead), 1},
	} {
		var list MonitorListResponse
		require.Equal(t, http.StatusOK, w.call(t, orgA, c.perms, http.MethodGet, monitorsURL, nil, &list), c.name)
		require.Len(t, list.List, 1, c.name)
		var got MonitorDocument
		require.Equal(t, http.StatusOK, w.call(t, orgA, c.perms, http.MethodGet, monitorURL("quality", ""), nil, &got), c.name)
		for _, mon := range []MonitorDocument{list.List[0], got} {
			require.NotNil(t, mon.Status.LatestRun, c.name)
			assert.Equal(t, []any{rep.RunID, obsproto.RunSuccess}, []any{mon.Status.LatestRun.ID, mon.Status.LatestRun.Status}, c.name)
			assert.NotNil(t, mon.Status.LatestRun.Scores, "%s: scores is a list, never null", c.name)
			assert.Len(t, mon.Status.LatestRun.Scores, c.scores, c.name)
		}
	}
}

// TestLargestRunReportIsRead: a report as large as a monitor's limits allow, 50 evaluators with the longest names and
// the longest error, is smaller than the largest message amp-api reads from a plane, and is kept whole.
func TestLargestRunReportIsRead(t *testing.T) {
	w, p := lastRunWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &m))
	now := time.Now().UTC().Truncate(time.Microsecond)
	rep := reportOf(m, orgA, obsproto.RunFailed, now)
	rep.StartedAt = &now
	rep.Error = strings.Repeat("<", maxRunError)
	mean := 1.0 / 3
	for i := range maxMonitorEvaluators {
		// 128 characters that each take six bytes as JSON.
		name := fmt.Sprintf("%03d", i) + strings.Repeat("<", 125)
		rep.Totals = append(rep.Totals, obsproto.RunTotal{
			Evaluator: name, Identifier: strings.Repeat("a", 128), Level: "trace", Total: math.MaxInt, Skipped: math.MaxInt, Failed: math.MaxInt, Mean: &mean,
		})
	}
	body, err := json.Marshal(rep)
	require.NoError(t, err)
	msg, err := json.Marshal(obsproto.Message{ID: rep.RunID, Kind: obsproto.KindRunReport, Body: body})
	require.NoError(t, err)
	require.Less(t, len(msg), maxInbound)

	sendReport(t, p, rep)
	require.Equal(t, http.StatusOK, w.call(t, orgA, reader, http.MethodGet, monitorURL("quality", ""), nil, &m))
	require.NotNil(t, m.Status.LatestRun)
	assert.Equal(t, rep.RunID, m.Status.LatestRun.ID)
	assert.Len(t, m.Status.LatestRun.Scores, maxMonitorEvaluators)
	assert.Equal(t, rep.Error, *m.Status.LatestRun.ErrorMessage)
}

// TestRunReportsThatAreDropped: a report that is not one, of a monitor that is gone, or naming another
// organization's monitor is confirmed, so the plane stops sending it, and never kept.
func TestRunReportsThatAreDropped(t *testing.T) {
	w, p := lastRunWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &m))
	now := time.Now().UTC()
	good := reportOf(m, orgA, obsproto.RunSuccess, now)
	high := 1.5
	change := func(edit func(*obsproto.RunReport)) obsproto.RunReport {
		rep := good
		rep.RunID = uuid.NewString()
		edit(&rep)
		return rep
	}
	for _, rep := range map[string]obsproto.RunReport{
		"a state that is no end":      change(func(r *obsproto.RunReport) { r.State = "running" }),
		"no end time":                 change(func(r *obsproto.RunReport) { r.CompletedAt = time.Time{} }),
		"a window that ends first":    change(func(r *obsproto.RunReport) { r.TraceEnd = r.TraceStart.Add(-time.Second) }),
		"a monitor that is no ID":     change(func(r *obsproto.RunReport) { r.MonitorID = "quality" }),
		"a mean above one":            change(func(r *obsproto.RunReport) { r.Totals = []obsproto.RunTotal{{Evaluator: "Accuracy", Mean: &high}} }),
		"a total with no evaluator":   change(func(r *obsproto.RunReport) { r.Totals = []obsproto.RunTotal{{Total: 1}} }),
		"too many totals":             change(func(r *obsproto.RunReport) { r.Totals = make([]obsproto.RunTotal, maxMonitorEvaluators+1) }),
		"a monitor that is gone":      change(func(r *obsproto.RunReport) { r.MonitorID = uuid.NewString() }),
		"another organization's name": change(func(r *obsproto.RunReport) { r.OrgID = orgB }),
	} {
		sendReport(t, p, rep)
	}
	body, err := json.Marshal(good)
	require.NoError(t, err)
	// A report under another ID than its run's.
	otherID := uuid.NewString()
	p.send(obsproto.Message{ID: otherID, Kind: obsproto.KindRunReport, Body: body})
	confirmed(t, p, otherID)

	var rows int64
	require.NoError(t, w.db.Model(&lastRunRow{}).Count(&rows).Error)
	assert.Zero(t, rows)
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	assert.Nil(t, m.Status.LatestRun)
}

// TestPastMonitorFailsWithItsRun: a past monitor is Failed once the run over its window failed, and Active again
// when its window changes, until the new window's run is reported.
func TestPastMonitorFailsWithItsRun(t *testing.T) {
	w, p := lastRunWorld(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	start, end := now.Add(-7*24*time.Hour), now.Add(-time.Hour)
	body := monitorDoc("last-week", map[string]any{
		"displayName": "Last week", "type": "past", "evaluators": []any{eval("accuracy", "Accuracy", nil)},
		"traceStart": start, "traceEnd": end,
	})
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, body, &m))
	assert.Equal(t, "Active", m.Status.State)

	failed := reportOf(m, orgA, obsproto.RunFailed, now)
	failed.TraceStart, failed.TraceEnd, failed.Error = start, end, "the trace store did not answer"
	sendReport(t, p, failed)
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("last-week", ""), nil, &m))
	assert.Equal(t, "Failed", m.Status.State)
	require.NotNil(t, m.Status.LatestRun)
	assert.Equal(t, "the trace store did not answer", *m.Status.LatestRun.ErrorMessage)

	require.Equal(t, http.StatusOK, w.put(t, orgA, admin, monitorURL("last-week", ""), map[string]any{"traceStart": start.Add(time.Hour)}, &m))
	assert.Equal(t, "Active", m.Status.State, "the failed run was over the old window")
	require.NotNil(t, m.Status.LatestRun, "the last report stays until the next")

	again := reportOf(m, orgA, obsproto.RunSuccess, now.Add(time.Minute))
	again.TraceStart, again.TraceEnd = start.Add(time.Hour), end
	sendReport(t, p, again)
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("last-week", ""), nil, &m))
	assert.Equal(t, []any{"Active", again.RunID}, []any{m.Status.State, m.Status.LatestRun.ID})
}

// TestNextRunTimeOnlyWhileAhead: a report whose next run time has passed shows none, and one still ahead shows it.
func TestNextRunTimeOnlyWhileAhead(t *testing.T) {
	w, p := lastRunWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &m))
	now := time.Now().UTC().Truncate(time.Microsecond)
	for i, tc := range []struct {
		next time.Time
		show bool
	}{{now.Add(-time.Minute), false}, {now.Add(time.Hour), true}} {
		rep := reportOf(m, orgA, obsproto.RunSuccess, now.Add(time.Duration(i)*time.Second))
		rep.NextRunAt = &tc.next
		sendReport(t, p, rep)
		var got MonitorDocument
		require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &got))
		require.Equal(t, rep.RunID, got.Status.LatestRun.ID)
		if !tc.show {
			assert.Nil(t, got.Status.NextRunTime, "a time that has passed")
			continue
		}
		if assert.NotNil(t, got.Status.NextRunTime, "a time still ahead") {
			assert.True(t, got.Status.NextRunTime.Equal(tc.next), "%s", got.Status.NextRunTime)
		}
	}
}

// TestNextRunTimeIsTheLastReports: a started future monitor shows when it runs next as its last report said. Stopping
// and starting it, and changing its interval, clear the stored time, and a stopped monitor and a past monitor never
// show one.
func TestNextRunTimeIsTheLastReports(t *testing.T) {
	w, p := lastRunWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &m))
	assert.Nil(t, m.Status.NextRunTime, "no run was reported yet")
	stored := func() *time.Time {
		t.Helper()
		var row lastRunRow
		require.NoError(t, w.db.Where("monitor_id = ?", m.Metadata.UID).Take(&row).Error)
		return row.NextRunAt
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	report := func(ended, next time.Time) {
		t.Helper()
		rep := reportOf(m, orgA, obsproto.RunSuccess, ended)
		rep.NextRunAt = &next
		sendReport(t, p, rep)
	}

	report(now, now.Add(time.Hour))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	require.NotNil(t, m.Status.NextRunTime)
	assert.True(t, m.Status.NextRunTime.Equal(now.Add(time.Hour)), "the report's time: %s", m.Status.NextRunTime)

	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/stop"), nil, &m))
	assert.Nil(t, m.Status.NextRunTime, "stopped")
	assert.Nil(t, stored(), "the stop cleared it")
	report(now.Add(time.Minute), now.Add(2*time.Hour))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	assert.Nil(t, m.Status.NextRunTime, "a report sent before the plane had the stop shows no time on a stopped monitor")
	require.NotNil(t, stored())

	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/start"), nil, &m))
	assert.Nil(t, m.Status.NextRunTime, "started: no time until the next report")
	assert.Nil(t, stored(), "the start cleared it")
	report(now.Add(2*time.Minute), now.Add(3*time.Hour))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	require.NotNil(t, m.Status.NextRunTime)
	assert.True(t, m.Status.NextRunTime.Equal(now.Add(3*time.Hour)), "the newest report's time: %s", m.Status.NextRunTime)
	require.Equal(t, http.StatusOK, w.put(t, orgA, admin, monitorURL("quality", ""), map[string]any{"description": "Same interval", "intervalMinutes": 60}, &m))
	assert.NotNil(t, m.Status.NextRunTime, "a change that keeps the interval keeps the time")
	require.Equal(t, http.StatusOK, w.put(t, orgA, admin, monitorURL("quality", ""), map[string]any{"intervalMinutes": 15}, &m))
	assert.Nil(t, m.Status.NextRunTime, "a new interval clears it until the next report")
	assert.Nil(t, stored())

	var past MonitorDocument
	body := monitorDoc("last-week", map[string]any{
		"displayName": "Last week", "type": "past", "evaluators": []any{eval("accuracy", "Accuracy", nil)},
		"traceStart": now.Add(-7 * 24 * time.Hour), "traceEnd": now.Add(-time.Hour),
	})
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, body, &past))
	m = past
	report(now.Add(3*time.Minute), now.Add(time.Hour))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("last-week", ""), nil, &past))
	require.NotNil(t, past.Status.LatestRun)
	assert.Nil(t, past.Status.NextRunTime, "a past monitor")
}
