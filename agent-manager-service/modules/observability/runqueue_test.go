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
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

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

// queueWorld is the evaluation routes and the run queue over one database, on a test clock.
type queueWorld struct {
	evalWorld
	q     runQueue
	clock *testClock
}

func newQueueWorld(t *testing.T) queueWorld {
	t.Helper()
	w := newEvalWorld(t)
	clock := &testClock{t: dbx.Now()}
	q := runQueue{db: func() *gorm.DB { return w.db }, secrets: w.rt.Secrets, log: w.rt.Logger(), now: clock.now}
	return queueWorld{evalWorld: w, q: q, clock: clock}
}

// queryCaller is observability-query's heartbeat token, for every organization.
var queryCaller = modkit.Workload{Module: Name, Name: QueryWorkload, Scopes: []string{obsproto.ScopeRunsExecute}}

// internal calls an internal handler as wl with body, a value or raw JSON text.
func internal(h http.HandlerFunc, wl modkit.Workload, body any) *httptest.ResponseRecorder {
	b, ok := body.(string)
	if !ok {
		raw, _ := json.Marshal(body)
		b = string(raw)
	}
	r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader([]byte(b)))
	r = r.WithContext(modkit.WithWorkload(r.Context(), wl))
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

// leaseRun asks for a run as wl; nil when none waits.
func (w queueWorld) leaseRun(t *testing.T, wl modkit.Workload) *obsproto.RunLease {
	t.Helper()
	rec := internal(w.q.lease, wl, obsproto.RunLeaseRequest{})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var resp obsproto.RunLeaseResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return resp.Run
}

// monitorID makes a future monitor of org's agent "bot" and returns its ID.
func (w queueWorld) monitorID(t *testing.T, org, name string, evals ...map[string]any) string {
	t.Helper()
	var m MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, org, admin, http.MethodPost, monitorsURL, futureMonitor(name, evals...), &m))
	return m.ID
}

// addRun stores a pending run of a monitor over the hour before created, with the monitor's evaluators.
func (w queueWorld) addRun(t *testing.T, org, monitorID string, created time.Time) string {
	t.Helper()
	var rows []monitorEvaluatorRow
	require.NoError(t, w.db.Where("monitor_id = ?", monitorID).Order("sort_order").Find(&rows).Error)
	evals := make([]MonitorEvaluator, len(rows))
	for i, r := range rows {
		evals[i] = MonitorEvaluator{Identifier: r.Identifier, DisplayName: r.DisplayName, Config: r.Config}
	}
	id := uuid.NewString()
	require.NoError(t, w.db.Create(&runRow{
		ID: id, OrgID: org, MonitorID: monitorID, TraceStart: created.Add(-time.Hour), TraceEnd: created,
		Evaluators: evals, State: runPending, CreatedAt: created,
	}).Error)
	return id
}

// run reads a run back.
func (w queueWorld) run(t *testing.T, id string) runRow {
	t.Helper()
	var row runRow
	require.NoError(t, w.db.Where("id = ?", id).Take(&row).Error)
	return row
}

// TestRunLeaseCarriesItsMonitor: a lease gives the oldest pending run with
// the organization, project, agent and window of the run's own monitor, its
// sampling rate, and its evaluators: built-in ones by identifier, custom ones
// with their source, and the judge connection with its key only when an
// evaluator is a judge. A judge's empty model is the connection's.
func TestRunLeaseCarriesItsMonitor(t *testing.T) {
	w := newQueueWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Polite"), nil))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators",
		map[string]any{"displayName": "Half", "type": "code", "level": "agent", "source": codeSource}, nil))
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPut, "/observability/judge-connection", judgeBodyWithKey(judgeKey), nil))
	monA := w.monitorID(t, orgA, "quality",
		eval("accuracy", "Accuracy", nil), eval("accuracy", "Accuracy on 4o", map[string]any{"model": "gpt-4o"}),
		eval("latency_performance", "Speed", nil), eval("polite", "Polite", nil), eval("half", "Half", nil))
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPatch, monitorURL("quality", ""), map[string]any{"samplingRate": 0.25}, nil))
	monB := w.monitorID(t, orgB, "speed", eval("latency_performance", "Speed", map[string]any{"max_latency_ms": 500}))

	base := w.clock.now()
	runB := w.addRun(t, orgB, monB, base.Add(-2*time.Minute))
	runA := w.addRun(t, orgA, monA, base.Add(-time.Minute))

	first := w.leaseRun(t, queryCaller)
	require.NotNil(t, first)
	assert.Equal(t, runB, first.ID, "the oldest first")
	assert.Equal(t, orgB, first.OrgID)
	assert.Equal(t, "p-"+orgB, first.ProjectID)
	assert.Equal(t, agent2, first.AgentID)
	assert.Equal(t, monB, first.MonitorID)
	assert.Nil(t, first.Judge, "no judge, no judge connection")
	assert.Equal(t, []obsproto.RunEvaluator{{
		Name: "Speed", Identifier: "latency_performance", Builtin: true, Kind: kindCode, Level: "trace",
		Config: map[string]any{"max_latency_ms": float64(500), "use_task_constraint": true},
	}}, first.Evaluators)

	lease := w.leaseRun(t, queryCaller)
	require.NotNil(t, lease)
	assert.Equal(t, runA, lease.ID)
	assert.Equal(t, orgA, lease.OrgID)
	assert.Equal(t, "p-"+orgA, lease.ProjectID)
	assert.Equal(t, agent1, lease.AgentID)
	assert.Equal(t, monA, lease.MonitorID)
	assert.True(t, lease.TraceStart.Equal(base.Add(-time.Minute-time.Hour)), lease.TraceStart)
	assert.True(t, lease.TraceEnd.Equal(base.Add(-time.Minute)), lease.TraceEnd)
	assert.Equal(t, 0.25, lease.SamplingRate)
	assert.Equal(t, 1, lease.Attempt)
	assert.NotEmpty(t, lease.LeaseID)
	assert.True(t, lease.LeaseExpires.Equal(base.Add(runLease)), lease.LeaseExpires)
	assert.True(t, lease.Deadline.Equal(base.Add(-time.Minute+runDeadline)), lease.Deadline)
	assert.Equal(t, &obsproto.JudgeConnection{BaseURL: "https://llm.example.com/v1", Model: "gpt-4o-mini", APIKey: judgeKey}, lease.Judge)

	byName := map[string]obsproto.RunEvaluator{}
	for _, e := range lease.Evaluators {
		byName[e.Name] = e
	}
	assert.Equal(t, []string{"Accuracy", "Accuracy on 4o", "Speed", "Polite", "Half"}, names(lease.Evaluators), "in the monitor's order")
	accuracy := byName["Accuracy"]
	assert.True(t, accuracy.Builtin)
	assert.Equal(t, kindLLMJudge, accuracy.Kind)
	assert.Empty(t, accuracy.Source, "a built-in runs from the library")
	assert.Equal(t, "gpt-4o-mini", accuracy.Config["model"], "an empty model is the connection's")
	assert.Equal(t, "gpt-4o", byName["Accuracy on 4o"].Config["model"], "a model the monitor names is kept")
	polite := byName["Polite"]
	assert.Equal(t, obsproto.RunEvaluator{Name: "Polite", Identifier: "polite", Kind: kindLLMJudge, Level: "trace", Source: judgeSource, Config: polite.Config}, polite)
	assert.Equal(t, "gpt-4o-mini", polite.Config["model"])
	assert.Equal(t, obsproto.RunEvaluator{Name: "Half", Identifier: "half", Kind: kindCode, Level: "agent", Source: codeSource, Config: map[string]any{}}, byName["Half"])

	// The stored settings keep the empty model: only the lease fills it in.
	var stored []monitorEvaluatorRow
	require.NoError(t, w.db.Where("monitor_id = ?", monA).Order("sort_order").Find(&stored).Error)
	assert.Empty(t, stored[0].Config["model"])

	row := w.run(t, runA)
	assert.Equal(t, runRunning, row.State)
	assert.Equal(t, 1, row.Attempts)
	require.NotNil(t, row.StartedAt)
	assert.Nil(t, w.leaseRun(t, queryCaller), "nothing else waits")

	// An extension sends no key or source again, and doesn't fail the run if an evaluator went meanwhile.
	require.NoError(t, w.db.Model(&runRow{}).Where("id = ?", runA).
		Update("evaluators", dbx.JSON([]MonitorEvaluator{{Identifier: "deleted-one", DisplayName: "Gone"}})).Error)
	rec := internal(w.q.lease, queryCaller, obsproto.RunLeaseRequest{RunID: runA, LeaseID: lease.LeaseID})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), judgeKey)
	assert.NotContains(t, rec.Body.String(), judgeSource)
	assert.Equal(t, runRunning, w.run(t, runA).State)
	assert.NotContains(t, w.logs.String(), judgeKey)
}

func names(evals []obsproto.RunEvaluator) []string {
	out := make([]string, len(evals))
	for i, e := range evals {
		out[i] = e.Name
	}
	return out
}

// TestRunLeaseFailsARunItCantScore: a run whose custom evaluator is gone, or
// whose judge has no judge connection, fails with a clear message, and the
// lease tries the next run, up to maxLeaseTries runs in one call.
func TestRunLeaseFailsARunItCantScore(t *testing.T) {
	w := newQueueWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Polite"), nil))
	judged := w.monitorID(t, orgA, "judged", eval("polite", "Polite", nil))
	coded := w.monitorID(t, orgA, "coded", eval("latency_performance", "Speed", nil))
	base := w.clock.now().Add(-10 * time.Minute)
	gone := func(created time.Time) string {
		id := w.addRun(t, orgA, coded, created)
		require.NoError(t, w.db.Model(&runRow{}).Where("id = ?", id).
			Update("evaluators", dbx.JSON([]MonitorEvaluator{{Identifier: "deleted-one", DisplayName: "Gone"}})).Error)
		return id
	}
	noJudge := w.addRun(t, orgA, judged, base)
	goneOne := gone(base.Add(time.Minute))
	fine := w.addRun(t, orgA, coded, base.Add(2*time.Minute))

	lease := w.leaseRun(t, queryCaller)
	require.NotNil(t, lease)
	assert.Equal(t, fine, lease.ID, "the runs before it failed in the same call")
	row := w.run(t, noJudge)
	assert.Equal(t, runFailed, row.State)
	assert.Equal(t, "an evaluator is an LLM judge, but no judge connection is set: an Agent Manager Admin sets it", deref(row.Error))
	require.NotNil(t, row.CompletedAt)
	row = w.run(t, goneOne)
	assert.Equal(t, runFailed, row.State)
	assert.Equal(t, `the evaluator "deleted-one" no longer exists`, deref(row.Error))

	// One call fails at most maxLeaseTries runs; the next call goes on.
	var failing []string
	for i := range maxLeaseTries {
		failing = append(failing, gone(base.Add(time.Duration(3+i)*time.Minute)))
	}
	next := w.addRun(t, orgA, coded, base.Add(time.Duration(3+maxLeaseTries)*time.Minute))
	assert.Nil(t, w.leaseRun(t, queryCaller))
	for _, id := range failing {
		assert.Equal(t, runFailed, w.run(t, id).State)
	}
	assert.Equal(t, runPending, w.run(t, next).State)
	lease = w.leaseRun(t, queryCaller)
	require.NotNil(t, lease)
	assert.Equal(t, next, lease.ID)
}

// TestTwoCallersNeverGetTheSameRun: callers leasing together each get
// different runs, and every run is leased once.
func TestTwoCallersNeverGetTheSameRun(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		clock := &testClock{t: dbx.Now()}
		q := runQueue{
			db: func() *gorm.DB { return db }, secrets: func() modkit.Secrets { return &memSecrets{m: map[string]string{}} },
			log: slog.New(slog.DiscardHandler), now: clock.now,
		}
		m := addMonitor(t, db, orgA, monitorFuture, nil, clock.now())
		evals, err := monitorEvaluators(db, m)
		require.NoError(t, err)
		const runs = 20
		for i := range runs {
			require.NoError(t, db.Create(&runRow{
				ID: uuid.NewString(), OrgID: orgA, MonitorID: m.ID, TraceStart: clock.now().Add(-time.Hour), TraceEnd: clock.now(),
				Evaluators: evals, State: runPending, CreatedAt: clock.now().Add(-time.Duration(runs-i) * time.Second),
			}).Error)
		}
		var mu sync.Mutex
		got := map[string]int{}
		var wg sync.WaitGroup
		for range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 3 * runs {
					rec := internal(q.lease, queryCaller, obsproto.RunLeaseRequest{})
					if rec.Code != http.StatusOK {
						t.Errorf("lease: %d %s", rec.Code, rec.Body.String())
						return
					}
					var resp obsproto.RunLeaseResponse
					if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
						t.Error(err)
						return
					}
					if resp.Run != nil {
						mu.Lock()
						got[resp.Run.ID]++
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()
		assert.Len(t, got, runs, "every run leased")
		for id, n := range got {
			assert.Equal(t, 1, n, "run %s leased %d times", id, n)
		}
	})
}

// TestLeaseEndsAndRetries: only observability-query leases; asking again
// with the lease extends it; an ended lease returns the run to pending
// under a new lease, the old one no longer reports, and the third ended
// lease fails the run. A run older than 30 minutes fails.
func TestLeaseEndsAndRetries(t *testing.T) {
	w := newQueueWorld(t)
	mon := w.monitorID(t, orgA, "quality", eval("latency_performance", "Speed", nil))
	id := w.addRun(t, orgA, mon, w.clock.now())

	for name, wl := range map[string]modkit.Workload{
		"a token from IssueToken": {Module: Name, Scopes: []string{obsproto.ScopeRunsExecute}},
		"another workload":        {Module: Name, Name: "other", Scopes: []string{obsproto.ScopeRunsExecute}},
	} {
		assert.Equal(t, http.StatusForbidden, internal(w.q.lease, wl, obsproto.RunLeaseRequest{}).Code, name)
		assert.Equal(t, http.StatusForbidden, internal(w.q.report, wl, obsproto.RunReport{}).Code, name)
	}
	for _, body := range []any{"not json", obsproto.RunLeaseRequest{RunID: id}, obsproto.RunLeaseRequest{LeaseID: "x"}, obsproto.RunLeaseRequest{RunID: "r1", LeaseID: "x"}} {
		assert.Equal(t, http.StatusBadRequest, internal(w.q.lease, queryCaller, body).Code, body)
	}

	var leases []string
	for attempt := 1; attempt <= maxRunAttempts; attempt++ {
		lease := w.leaseRun(t, queryCaller)
		require.NotNil(t, lease, "attempt %d", attempt)
		assert.Equal(t, attempt, lease.Attempt)
		assert.NotContains(t, leases, lease.LeaseID, "a new lease each time")
		leases = append(leases, lease.LeaseID)
		assert.Nil(t, w.leaseRun(t, queryCaller), "held while its lease lasts")

		// Asking again extends it.
		w.clock.add(time.Minute)
		rec := internal(w.q.lease, queryCaller, obsproto.RunLeaseRequest{RunID: id, LeaseID: lease.LeaseID})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var again map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &again))
		assert.Equal(t, map[string]any{
			"id": id, "leaseId": lease.LeaseID, "leaseExpires": w.clock.now().Add(runLease).UTC().Format(time.RFC3339Nano),
		}, again, "only the new end of the lease")
		assert.Equal(t, http.StatusConflict, internal(w.q.lease, queryCaller, obsproto.RunLeaseRequest{RunID: id, LeaseID: "not-mine"}).Code)
		w.clock.add(runLease - time.Second)
		require.NoError(t, expireRuns(context.Background(), w.db, w.clock.now()))
		assert.Equal(t, runRunning, w.run(t, id).State, "the extended lease still holds")

		w.clock.add(2 * time.Second)
		require.NoError(t, expireRuns(context.Background(), w.db, w.clock.now()))
		row := w.run(t, id)
		if attempt < maxRunAttempts {
			assert.Equal(t, runPending, row.State, "an ended lease returns the run to pending")
			assert.Nil(t, row.ClaimedBy)
			rec := internal(w.q.report, queryCaller, obsproto.RunReport{RunID: id, LeaseID: lease.LeaseID, State: obsproto.RunSuccess, Totals: []obsproto.RunTotal{}})
			assert.Equal(t, http.StatusConflict, rec.Code, "the ended lease no longer reports")
			continue
		}
		assert.Equal(t, runFailed, row.State, "the third ended lease fails it")
		assert.Equal(t, errNoReport, deref(row.Error))
		assert.Equal(t, maxRunAttempts, row.Attempts)
		assert.Equal(t, http.StatusConflict, internal(w.q.report, queryCaller,
			obsproto.RunReport{RunID: id, LeaseID: lease.LeaseID, State: obsproto.RunSuccess, Totals: []obsproto.RunTotal{}}).Code,
			"a failed run takes no report")
		assert.Equal(t, runFailed, w.run(t, id).State)
	}
	assert.Nil(t, w.leaseRun(t, queryCaller))

	// The deadline: a running run and a pending one both fail at 30 minutes.
	leased := w.addRun(t, orgA, mon, w.clock.now())
	neverLeased := w.addRun(t, orgA, mon, w.clock.now().Add(time.Second))
	lease := w.leaseRun(t, queryCaller)
	require.NotNil(t, lease)
	require.Equal(t, leased, lease.ID)
	w.clock.add(runDeadline + 2*time.Second)
	assert.Nil(t, w.leaseRun(t, queryCaller), "a run past its deadline isn't leased")
	require.NoError(t, expireRuns(context.Background(), w.db, w.clock.now()))
	for id, message := range map[string]string{leased: errTooLong, neverLeased: errNotStarted} {
		row := w.run(t, id)
		assert.Equal(t, runFailed, row.State)
		assert.Equal(t, message, deref(row.Error))
	}
}

// TestRunReport: only the leaseholder reports a running run, once; the
// totals are stored and read back with the run; a report that doesn't fit
// the run is refused and changes nothing.
func TestRunReport(t *testing.T) {
	w := newQueueWorld(t)
	mon := w.monitorID(t, orgA, "quality", eval("latency_performance", "Speed", nil), eval("iteration_efficiency", "Steps", nil))
	id := w.addRun(t, orgA, mon, w.clock.now())
	mean := 0.75
	good := obsproto.RunReport{RunID: id, State: obsproto.RunSuccess, Error: "2 traces could not be read", Totals: []obsproto.RunTotal{
		{Evaluator: "Speed", Total: 10, Skipped: 1, Failed: 1, Mean: &mean},
		{Evaluator: "Steps", Total: 3, Skipped: 3},
	}}
	good.LeaseID = uuid.NewString()
	assert.Equal(t, http.StatusConflict, internal(w.q.report, queryCaller, good).Code, "a pending run")

	lease := w.leaseRun(t, queryCaller)
	require.NotNil(t, lease)
	assert.Equal(t, http.StatusConflict, internal(w.q.report, queryCaller, good).Code, "another caller's lease")
	good.LeaseID = lease.LeaseID
	assert.Equal(t, http.StatusConflict, internal(w.q.report, modkit.Workload{Module: Name, Name: QueryWorkload, OrgID: orgB}, good).Code,
		"a query token for another organization")

	one := 1.0
	half := 0.5
	for name, change := range map[string]func(r *obsproto.RunReport){
		"an unknown state":         func(r *obsproto.RunReport) { r.State = "done" },
		"failed without its error": func(r *obsproto.RunReport) { r.State, r.Error = obsproto.RunFailed, " " },
		"an unknown evaluator":     func(r *obsproto.RunReport) { r.Totals[0].Evaluator = "Other" },
		"an evaluator twice":       func(r *obsproto.RunReport) { r.Totals[1] = r.Totals[0] },
		"too many totals":          func(r *obsproto.RunReport) { r.Totals = append(r.Totals, r.Totals[0]) },
		"a negative count":         func(r *obsproto.RunReport) { r.Totals[0].Skipped = -1 },
		"more skipped than given":  func(r *obsproto.RunReport) { r.Totals[0].Skipped = 11 },
		"a huge count":             func(r *obsproto.RunReport) { r.Totals[0].Total = maxRunTotal + 1 },
		"a huge skipped count":     func(r *obsproto.RunReport) { r.Totals[0].Skipped = math.MaxInt },
		"a huge failed count":      func(r *obsproto.RunReport) { r.Totals[0].Failed = math.MinInt + 5 },
		"both huge, wrapping":      func(r *obsproto.RunReport) { r.Totals[0].Skipped, r.Totals[0].Failed = math.MaxInt, math.MaxInt },
		"a mean with none scored":  func(r *obsproto.RunReport) { r.Totals[1].Mean = &one },
		"no mean with some scored": func(r *obsproto.RunReport) { r.Totals[0].Mean = nil },
		"a mean above 1":           func(r *obsproto.RunReport) { big := 1.5; r.Totals[0].Mean = &big },
		"a mean below 0":           func(r *obsproto.RunReport) { neg := -half; r.Totals[0].Mean = &neg },
	} {
		bad := good
		bad.Totals = slices.Clone(good.Totals)
		change(&bad)
		rec := internal(w.q.report, queryCaller, bad)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "%s: %s", name, rec.Body.String())
	}
	assert.Equal(t, runRunning, w.run(t, id).State, "a refused report changes nothing")

	rec := internal(w.q.report, queryCaller, good)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, http.StatusConflict, internal(w.q.report, queryCaller, good).Code, "a second report")
	failed := good
	failed.State, failed.Totals = obsproto.RunFailed, nil
	assert.Equal(t, http.StatusConflict, internal(w.q.report, queryCaller, failed).Code)

	var got RunResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", "/runs/"+id), nil, &got))
	assert.Equal(t, runSuccess, got.Status)
	assert.Equal(t, "2 traces could not be read", deref(got.ErrorMessage))
	require.NotNil(t, got.CompletedAt)
	assert.Equal(t, []ScoreSummary{
		{EvaluatorName: "Speed", Level: "trace", Count: 10, SkippedCount: 1, FailedCount: 1, Aggregations: map[string]any{"mean": 0.75}},
		{EvaluatorName: "Steps", Level: "agent", Count: 3, SkippedCount: 3, Aggregations: map[string]any{"mean": nil}},
	}, got.Scores, "each level is its evaluator's")
	var totals []runTotalRow
	require.NoError(t, w.db.Where("run_id = ?", id).Order("display_name").Find(&totals).Error)
	require.Len(t, totals, 2)
	assert.Equal(t, "latency_performance", totals[0].Identifier)
	assert.Equal(t, "iteration_efficiency", totals[1].Identifier)
	assert.Equal(t, orgA, totals[1].OrgID)

	// Another run fails, with its error cut to the column.
	id2 := w.addRun(t, orgA, mon, w.clock.now())
	lease = w.leaseRun(t, queryCaller)
	require.Equal(t, id2, lease.ID)
	long := bytes.Repeat([]byte("é"), maxRunError+10)
	rec = internal(w.q.report, queryCaller, obsproto.RunReport{RunID: id2, LeaseID: lease.LeaseID, State: obsproto.RunFailed, Error: string(long)})
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	row := w.run(t, id2)
	assert.Equal(t, runFailed, row.State)
	assert.Equal(t, string(long[:2*maxRunError]), deref(row.Error))

	// A run whose custom evaluator was deleted while it ran fails; its report isn't stored.
	id3 := w.addRun(t, orgA, mon, w.clock.now())
	lease = w.leaseRun(t, queryCaller)
	require.Equal(t, id3, lease.ID)
	require.NoError(t, w.db.Model(&runRow{}).Where("id = ?", id3).
		Update("evaluators", dbx.JSON([]MonitorEvaluator{{Identifier: "deleted-one", DisplayName: "Gone"}})).Error)
	rec = internal(w.q.report, queryCaller, obsproto.RunReport{
		RunID: id3, LeaseID: lease.LeaseID, State: obsproto.RunSuccess,
		Totals: []obsproto.RunTotal{{Evaluator: "Gone", Total: 1, Skipped: 1}},
	})
	assert.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `the evaluator \"deleted-one\" no longer exists`)
	assert.Equal(t, runFailed, w.run(t, id3).State)
	var stored int64
	require.NoError(t, w.db.Model(&runTotalRow{}).Where("run_id = ?", id3).Count(&stored).Error)
	assert.Zero(t, stored)
}

// TestReportCarriesTotalsOnly: a report has no field for a score, a trace,
// a span or an explanation, and one that sends such a field is refused (rule R10).
func TestReportCarriesTotalsOnly(t *testing.T) {
	assert.Equal(t, []string{"error", "leaseId", "runId", "state", "totals"}, slices.Sorted(maps.Keys(jsonFields(reflect.TypeOf(obsproto.RunReport{})))))
	assert.Equal(t, []string{"evaluator", "failed", "mean", "skipped", "total"}, slices.Sorted(maps.Keys(jsonFields(reflect.TypeOf(obsproto.RunTotal{})))))
	total := reflect.TypeOf(obsproto.RunTotal{})
	for i := range total.NumField() {
		f := total.Field(i)
		switch f.Name {
		case "Evaluator":
			assert.Equal(t, reflect.String, f.Type.Kind(), f.Name)
		default:
			assert.Contains(t, []reflect.Kind{reflect.Int, reflect.Pointer}, f.Type.Kind(), "%s is a number", f.Name)
		}
	}

	w := newQueueWorld(t)
	mon := w.monitorID(t, orgA, "quality", eval("latency_performance", "Speed", nil))
	id := w.addRun(t, orgA, mon, w.clock.now())
	lease := w.leaseRun(t, queryCaller)
	require.NotNil(t, lease)
	head := `{"runId":"` + id + `","leaseId":"` + lease.LeaseID + `","state":"success",`
	for name, body := range map[string]string{
		"scores beside the totals": head + `"totals":[],"scores":[{"traceId":"t1","score":0.2}]}`,
		"a trace in a total":       head + `"totals":[{"evaluator":"Speed","total":1,"skipped":0,"failed":0,"mean":0.2,"traceId":"t1"}]}`,
		"an explanation":           head + `"totals":[{"evaluator":"Speed","total":1,"skipped":0,"failed":0,"mean":0.2,"explanation":"x"}]}`,
		"a list as the mean":       head + `"totals":[{"evaluator":"Speed","total":1,"skipped":0,"failed":0,"mean":[0.2]}]}`,
		"a level of its own":       head + `"totals":[{"evaluator":"Speed","level":"agent","total":1,"skipped":0,"failed":0,"mean":0.2}]}`,
	} {
		assert.Equal(t, http.StatusBadRequest, internal(w.q.report, queryCaller, body).Code, name)
	}
	assert.Equal(t, runRunning, w.run(t, id).State)
}

// TestQueryTokenOfOneOrganization: a query token that names an organization
// leases and reports only that organization's runs.
func TestQueryTokenOfOneOrganization(t *testing.T) {
	w := newQueueWorld(t)
	monA := w.monitorID(t, orgA, "quality", eval("latency_performance", "Speed", nil))
	monB := w.monitorID(t, orgB, "quality", eval("latency_performance", "Speed", nil))
	runA := w.addRun(t, orgA, monA, w.clock.now().Add(-time.Minute))
	runB := w.addRun(t, orgB, monB, w.clock.now())
	onlyB := modkit.Workload{Module: Name, Name: QueryWorkload, OrgID: orgB}

	lease := w.leaseRun(t, onlyB)
	require.NotNil(t, lease)
	assert.Equal(t, runB, lease.ID, "orgA's older run is not offered")
	assert.Nil(t, w.leaseRun(t, onlyB))
	leaseA := w.leaseRun(t, queryCaller)
	require.NotNil(t, leaseA)
	require.Equal(t, runA, leaseA.ID)
	rec := internal(w.q.lease, onlyB, obsproto.RunLeaseRequest{RunID: runA, LeaseID: leaseA.LeaseID})
	assert.Equal(t, http.StatusConflict, rec.Code)
	rec = internal(w.q.report, onlyB, obsproto.RunReport{RunID: runA, LeaseID: leaseA.LeaseID, State: obsproto.RunSuccess})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, runRunning, w.run(t, runA).State)
}
