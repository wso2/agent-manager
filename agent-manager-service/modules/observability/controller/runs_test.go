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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller/controllertest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// runServer serves the runs in db to tokens that core signs.
func runServer(t *testing.T, db *gorm.DB) (*Server, controllertest.Signer) {
	t.Helper()
	core := controllertest.NewSigner(t, "k1")
	srv := NewServer(memory.New(), fileLogin(loadKeys(t, core)), []string{console}, slog.New(slog.DiscardHandler)).ServeRuns(db, memory.New())
	srv.now = func() time.Time { return testNow }
	return srv, core
}

// tokenWith is a token of a user of org with scopes.
func tokenWith(t *testing.T, core controllertest.Signer, org string, scopes ...string) string {
	t.Helper()
	return core.Sign(t, with(with(controllertest.User("acme", testNow), "ouId", org), "scope", strings.Join(scopes, " ")))
}

// send sends a request with token.
func send(srv *Server, method, target, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	return w
}

// runPaths are a monitor's run routes for one of its runs, by name.
func runPaths(m monitorCopy, runID string) map[string][2]string {
	base := apiPrefix + "/monitors/" + m.ID + "/runs"
	ids := "?projectId=" + m.ProjectID + "&agentId=" + m.AgentID
	return map[string][2]string{
		"list": {http.MethodGet, base + ids},
		"get":  {http.MethodGet, base + "/" + runID + ids},
	}
}

// decode reads a response's body as T, after checking its status.
func decode[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	require.Equal(t, status, w.Code, w.Body.String())
	var out T
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}

// TestRunRoutesNeedTheirPermission: listing and reading runs need the permission to read monitors; a token without
// it, or none, gets nothing.
func TestRunRoutesNeedTheirPermission(t *testing.T) {
	db := planeDB(t)
	srv, core := runServer(t, db)
	mon := addMonitor(t, db, orgOne, monitorFuture, nil, testNow)
	paths := runPaths(mon, addRun(t, db, mon, testNow))

	tokens := map[string]string{
		"traces only": tokenWith(t, core, orgOne, obsproto.UserTracesScope),
		"read":        tokenWith(t, core, orgOne, obsproto.UserMonitorReadScope),
	}
	want := map[string]map[string]int{
		"traces only": {"list": http.StatusForbidden, "get": http.StatusForbidden},
		"read":        {"list": http.StatusOK, "get": http.StatusOK},
	}
	for who, token := range tokens {
		for route, path := range paths {
			w := send(srv, path[0], path[1], token)
			if w.Code != want[who][route] {
				t.Errorf("%s, %s: %d %s; want %d", who, route, w.Code, w.Body.String(), want[who][route])
			}
			if w.Code == http.StatusForbidden && !strings.Contains(w.Header().Get("WWW-Authenticate"), "insufficient_scope") {
				t.Errorf("%s, %s: a 403 without the scope challenge", who, route)
			}
		}
	}
	for route, path := range paths {
		for name, token := range map[string]string{
			"no token":          "",
			"an agent key":      core.Sign(t, controllertest.AgentKey("acme", "shop", "bot", testNow)),
			"a heartbeat token": core.Sign(t, controllertest.Heartbeat("acme", testNow)),
		} {
			if w := send(srv, path[0], path[1], token); w.Code != http.StatusUnauthorized {
				t.Errorf("%s, %s: %d; want 401", route, name, w.Code)
			}
		}
	}
}

// TestAnotherOrganizationsRunsStayHidden: a token reads only the runs of its own organization's monitors,
// under the project and agent the monitor belongs to, and a run only under its own monitor.
func TestAnotherOrganizationsRunsStayHidden(t *testing.T) {
	db := planeDB(t)
	srv, core := runServer(t, db)
	mon := addMonitor(t, db, orgOne, monitorFuture, nil, testNow)
	run := addRun(t, db, mon, testNow)
	other := addMonitor(t, db, orgOne, monitorFuture, nil, testNow)
	otherRun := addRun(t, db, other, testNow)
	all := []string{obsproto.UserMonitorReadScope}

	elsewhere := mon
	elsewhere.AgentID = uuid.NewString()
	noUUID := mon
	noUUID.ProjectID = "shop"
	for name, tc := range map[string]struct {
		token string
		paths map[string][2]string
	}{
		"another organization":     {tokenWith(t, core, orgTwo, all...), runPaths(mon, run)},
		"an organization named":    {tokenWith(t, core, "acme-id", all...), runPaths(mon, run)},
		"another agent":            {tokenWith(t, core, orgOne, all...), runPaths(elsewhere, run)},
		"a project that is no ID":  {tokenWith(t, core, orgOne, all...), runPaths(noUUID, run)},
		"another monitor's run":    {tokenWith(t, core, orgOne, all...), map[string][2]string{"get": runPaths(mon, otherRun)["get"]}},
		"a run that is no ID":      {tokenWith(t, core, orgOne, all...), map[string][2]string{"get": runPaths(mon, "latest")["get"]}},
		"a monitor that is no ID":  {tokenWith(t, core, orgOne, all...), runPaths(monitorCopy{ID: "quality", ProjectID: mon.ProjectID, AgentID: mon.AgentID}, run)},
		"a monitor nobody has yet": {tokenWith(t, core, orgOne, all...), runPaths(monitorCopy{ID: uuid.NewString(), ProjectID: mon.ProjectID, AgentID: mon.AgentID}, run)},
	} {
		for route, path := range tc.paths {
			if w := send(srv, path[0], path[1], tc.token); w.Code != http.StatusNotFound {
				t.Errorf("%s, %s: %d %s; want 404", name, route, w.Code, w.Body.String())
			}
		}
	}
	require.Len(t, runsOf(t, db, mon.ID), 1)
	require.Len(t, runsOf(t, db, other.ID), 1)

	mine := decode[RunListResponse](t, send(srv, http.MethodGet, runPaths(mon, run)["list"][1], tokenWith(t, core, orgOne, all...)), http.StatusOK)
	require.Equal(t, 1, mine.Pagination.Total)
	require.Equal(t, run, mine.List[0].ID)
}

// TestRunTotalsNeedScoreAndTraceRead: a run's totals show only to a token that may also read scores and traces; any
// other token that may read monitors gets the run without them.
func TestRunTotalsNeedScoreAndTraceRead(t *testing.T) {
	db := planeDB(t)
	srv, core := runServer(t, db)
	mon := addMonitor(t, db, orgOne, monitorPast, nil, testNow)
	run := addRun(t, db, mon, testNow.Add(-time.Hour))
	mean := 500_000
	require.NoError(t, db.Create(&runTotalRow{
		OrgID: orgOne, RunID: run, Name: "Speed", Hour: testNow.Add(-2 * time.Hour).Truncate(time.Hour),
		Identifier: "latency_performance", Level: "trace", Total: 2, MeanPPM: &mean,
	}).Error)
	paths := runPaths(mon, run)
	for _, c := range []struct {
		name   string
		scopes []string
		totals bool
	}{
		{"monitor read only", []string{obsproto.UserMonitorReadScope}, false},
		{"no trace read", []string{obsproto.UserMonitorReadScope, obsproto.UserScoresScope}, false},
		{"no score read", []string{obsproto.UserMonitorReadScope, obsproto.UserTracesScope}, false},
		{"score and trace read", []string{obsproto.UserMonitorReadScope, obsproto.UserTracesScope, obsproto.UserScoresScope}, true},
	} {
		token := tokenWith(t, core, orgOne, c.scopes...)
		list := decode[RunListResponse](t, send(srv, http.MethodGet, paths["list"][1], token), http.StatusOK)
		require.Len(t, list.List, 1, c.name)
		one := decode[RunResponse](t, send(srv, http.MethodGet, paths["get"][1], token), http.StatusOK)
		for _, got := range []RunResponse{list.List[0], one} {
			require.Equal(t, run, got.ID, c.name)
			require.Equal(t, c.totals, len(got.Scores) == 1, "%s: %+v", c.name, got.Scores)
		}
	}
}

// rerunMessage is the run.rerun message amp-api sends for a run of a monitor.
func rerunMessage(t *testing.T, orgID, monitorID, runID string) obsproto.Message {
	t.Helper()
	body, err := json.Marshal(obsproto.RunRerun{OrgID: orgID, MonitorID: monitorID, RunID: runID})
	require.NoError(t, err)
	return obsproto.Message{ID: uuid.NewString(), Kind: obsproto.KindRunRerun, Body: body}
}

// TestRerunMakesANewRunOverTheSameWindow: a run.rerun message adds a pending run with the first run's window and
// evaluators, even after the monitor's evaluators changed, and only one when it is sent again; the run routes list it
// before the first.
func TestRerunMakesANewRunOverTheSameWindow(t *testing.T) { eachDB(t, rerunMakesANewRun) }

func rerunMakesANewRun(t *testing.T, db *gorm.DB) {
	srv, core := runServer(t, db)
	token := tokenWith(t, core, orgOne, obsproto.UserMonitorReadScope, obsproto.UserTracesScope, obsproto.UserScoresScope)
	mon := addMonitor(t, db, orgOne, monitorPast, nil, testNow)
	first := addRun(t, db, mon, testNow.Add(-time.Hour))
	done, half, most := testNow.Add(-30*time.Minute), 500_000, 875_000
	require.NoError(t, db.Model(&runRow{}).Where("id = ?", first).Updates(map[string]any{"state": runSuccess, "started_at": done, "completed_at": done}).Error)
	// One evaluator's totals over two hours add up to 4 given, 1 skipped and a mean of 0.75.
	hour := testNow.Add(-3 * time.Hour).Truncate(time.Hour)
	require.NoError(t, db.Create(&[]runTotalRow{
		{OrgID: orgOne, RunID: first, Name: "Speed", Hour: hour, Identifier: "latency_performance", Level: "trace", Total: 2, Skipped: 1, MeanPPM: &half},
		{OrgID: orgOne, RunID: first, Name: "Speed", Hour: hour.Add(time.Hour), Identifier: "latency_performance", Level: "trace", Total: 2, MeanPPM: &most},
	}).Error)
	require.NoError(t, db.Model(&monitorCopy{}).Where("id = ?", mon.ID).
		Update("evaluators", `[{"identifier":"answer_relevancy","displayName":"Relevance"}]`).Error)
	paths := runPaths(mon, first)

	msg := rerunMessage(t, orgOne, mon.ID, first)
	require.NoError(t, Reruns(db, slog.New(slog.DiscardHandler))(context.Background(), msg))
	require.NoError(t, Reruns(db, slog.New(slog.DiscardHandler))(context.Background(), msg), "the message sent again")
	runs := runsOf(t, db, mon.ID)
	require.Len(t, runs, 2, "a message sent again makes no second run")
	orig, again := runs[0], runs[1]
	require.Equal(t, first, orig.ID)
	require.Equal(t, runPending, again.State)
	require.True(t, again.TraceStart.Equal(orig.TraceStart) && again.TraceEnd.Equal(orig.TraceEnd), "the same window")
	require.Equal(t, speed[0].DisplayName, again.Evaluators[0].DisplayName, "the first run's evaluators")

	list := decode[RunListResponse](t, send(srv, http.MethodGet, paths["list"][1], token), http.StatusOK)
	require.Equal(t, 2, list.Pagination.Total)
	require.Equal(t, []string{again.ID, first}, []string{list.List[0].ID, list.List[1].ID}, "newest first")
	require.Empty(t, list.List[0].Scores)
	require.Equal(t, mon.Name, list.List[1].MonitorName)
	require.Equal(t, []ScoreSummary{{EvaluatorName: "Speed", Level: "trace", Count: 4, SkippedCount: 1, Aggregations: map[string]any{"mean": 0.75}}}, list.List[1].Scores)

	one := decode[RunResponse](t, send(srv, http.MethodGet, runPaths(mon, first)["get"][1], token), http.StatusOK)
	require.Equal(t, runSuccess, one.Status)
	require.Equal(t, list.List[1].Scores, one.Scores)

	page := decode[RunListResponse](t, send(srv, http.MethodGet, paths["list"][1]+"&limit=1&offset=1", token), http.StatusOK)
	require.Equal(t, 2, page.Pagination.Total)
	require.Len(t, page.List, 1)
	require.Equal(t, first, page.List[0].ID)
	for _, bad := range []string{"&limit=0", "&limit=many", "&offset=-1"} {
		require.Equal(t, http.StatusBadRequest, send(srv, http.MethodGet, paths["list"][1]+bad, token).Code, bad)
	}
}

// TestRerunThatCantBeDoneIsConfirmed: a run.rerun message that names no run, a monitor or run the plane doesn't have,
// or a monitor with maxWaitingRuns runs waiting adds no run and is confirmed; a database error has it tried again.
func TestRerunThatCantBeDoneIsConfirmed(t *testing.T) {
	db := planeDB(t)
	mon := addMonitor(t, db, orgOne, monitorPast, nil, testNow)
	first := addRun(t, db, mon, testNow.Add(-time.Hour))
	other := addMonitor(t, db, orgOne, monitorPast, nil, testNow)
	otherRun := addRun(t, db, other, testNow.Add(-time.Hour))
	var logs strings.Builder
	rerun := Reruns(db, slog.New(slog.NewTextHandler(&logs, nil)))
	ctx := context.Background()

	unreadable, noRun := rerunMessage(t, orgOne, mon.ID, first), rerunMessage(t, orgOne, mon.ID, first)
	unreadable.Body = []byte(`not json`)
	noRun.Body = []byte(`{"orgId":"` + orgOne + `"}`)
	for name, msg := range map[string]obsproto.Message{
		"unreadable":            unreadable,
		"names no run":          noRun,
		"a monitor it hasn't":   rerunMessage(t, orgOne, uuid.NewString(), first),
		"another organization":  rerunMessage(t, orgTwo, mon.ID, first),
		"a run it hasn't":       rerunMessage(t, orgOne, mon.ID, uuid.NewString()),
		"another monitor's run": rerunMessage(t, orgOne, mon.ID, otherRun),
	} {
		require.NoError(t, rerun(ctx, msg), name)
	}
	require.Len(t, runsOf(t, db, mon.ID), 1)
	require.Len(t, runsOf(t, db, other.ID), 1)

	for range maxWaitingRuns - 1 {
		require.NoError(t, rerun(ctx, rerunMessage(t, orgOne, mon.ID, first)))
	}
	require.Len(t, runsOf(t, db, mon.ID), maxWaitingRuns)
	require.NoError(t, rerun(ctx, rerunMessage(t, orgOne, mon.ID, first)), "a full queue is confirmed")
	require.Len(t, runsOf(t, db, mon.ID), maxWaitingRuns, "no sixth run waiting")
	require.Contains(t, logs.String(), "runs waiting")

	gone, cancel := context.WithCancel(ctx)
	cancel()
	require.Error(t, rerun(gone, rerunMessage(t, orgOne, other.ID, otherRun)), "a database error is tried again")
}

// TestRerunOfARunThatNeverStartedIsRefusedOnceALaterRunCoversItsWindow: a run no runner started fails at its
// deadline, and the monitor's next run takes its window again; a rerun of the failed run is then skipped and
// confirmed, so that window isn't counted twice, while a rerun of the later run is taken.
func TestRerunOfARunThatNeverStartedIsRefusedOnceALaterRunCoversItsWindow(t *testing.T) {
	eachDB(t, rerunOfARunThatNeverStarted)
}

func rerunOfARunThatNeverStarted(t *testing.T, db *gorm.DB) {
	ctx := context.Background()
	var logs strings.Builder
	rerun := Reruns(db, slog.New(slog.NewTextHandler(&logs, nil)))
	clock := &testClock{t: dbx.Now()}
	mon := addMonitor(t, db, orgOne, monitorFuture, at(clock.now()), clock.now())
	sched := newTestScheduler(db, "q-0", clock)
	require.NoError(t, sched.Tick(ctx))
	clock.add(runWait + time.Second)
	require.NoError(t, sched.Tick(ctx))
	clock.add(time.Hour - runWait)
	require.NoError(t, sched.Tick(ctx))
	runs := runsOf(t, db, mon.ID)
	require.Len(t, runs, 2)
	unstarted, later := runs[0], runs[1]
	require.Equal(t, runFailed, unstarted.State)
	require.Nil(t, unstarted.StartedAt)
	require.True(t, later.TraceStart.Equal(unstarted.TraceStart) && later.TraceEnd.After(unstarted.TraceEnd), "the later run covers the failed run's window")

	require.NoError(t, rerun(ctx, rerunMessage(t, orgOne, mon.ID, unstarted.ID)), "the skipped rerun is confirmed")
	require.Contains(t, logs.String(), "a later run covers its window")
	require.Len(t, runsOf(t, db, mon.ID), 2, "the skipped rerun made a run")
	require.NoError(t, rerun(ctx, rerunMessage(t, orgOne, mon.ID, later.ID)))
	require.Len(t, runsOf(t, db, mon.ID), 3, "the later run's rerun is taken")
}

// TestRunRoutesAnswerABrowserOnlyWithTheirMethod: a preflight from the console is told the method each run route is
// served with.
func TestRunRoutesAnswerABrowserOnlyWithTheirMethod(t *testing.T) {
	srv, _ := runServer(t, planeDB(t))
	for route, path := range runPaths(monitorCopy{ID: uuid.NewString(), ProjectID: uuid.NewString(), AgentID: uuid.NewString()}, uuid.NewString()) {
		r := httptest.NewRequest(http.MethodOptions, path[1], nil)
		r.Header.Set("Origin", console)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Methods") != path[0] {
			t.Errorf("%s: %d, methods %q; want 204 and %s", route, w.Code, w.Header().Get("Access-Control-Allow-Methods"), path[0])
		}
	}
}
