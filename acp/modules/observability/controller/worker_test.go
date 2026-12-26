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
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modules/observability/controller/controllertest"
	"github.com/wso2/agent-manager/acp/modules/observability/obsproto"
	"github.com/wso2/agent-manager/acp/modules/observability/store"
	"github.com/wso2/agent-manager/acp/modules/observability/store/memory"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
)

// randomToken is a runner token or judge key made when the test runs: 32 random bytes in hex.
func randomToken() string { return randomHex() + randomHex() }

// testScores is the memory store's scores, whose writes fail while failing is not zero, and which remembers every
// Scope, monitor and trace written so the tests can read every score back.
type testScores struct {
	*memory.Store
	mu sync.Mutex
	// failing is how many writes still fail; below zero, every write does.
	failing  int
	tried    atomic.Int32
	scopes   map[store.Scope]bool
	monitors map[string]bool
	traces   map[string]bool
}

func (s *testScores) WriteScores(ctx context.Context, sc store.Scope, scores []store.Score) error {
	s.tried.Add(1)
	s.mu.Lock()
	failed := s.failing != 0
	if s.failing > 0 {
		s.failing--
	}
	if !failed {
		s.scopes[sc] = true
		for _, x := range scores {
			s.monitors[x.MonitorID], s.traces[x.TraceID] = true, true
		}
	}
	s.mu.Unlock()
	if failed {
		return errors.New("ClickHouse is away")
	}
	return s.Store.WriteScores(ctx, sc, scores)
}

// failWrites makes the next n writes fail, or every write when n is below zero, and counts the writes tried.
func (s *testScores) failWrites(n int) *atomic.Int32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failing = n
	s.tried.Store(0)
	return &s.tried
}

// testTraces is the memory store as the run worker reads it: while failSpans is set, a span read fails once a batch's
// scores were saved.
type testTraces struct {
	*memory.Store
	scores    *testScores
	failSpans atomic.Bool
}

func (s *testTraces) QuerySpansByTrace(ctx context.Context, sc store.Scope, ids []string, q store.SpanQuery) (map[string]*store.SpanPage, error) {
	if s.failSpans.Load() && s.scores.tried.Load() > 0 {
		return nil, errors.New("the trace store is away")
	}
	return s.Store.QuerySpansByTrace(ctx, sc, ids, q)
}

// savedScore is a saved score with the Scope it was saved under.
type savedScore struct {
	store.Score
	store.Scope
}

// savedScores are every saved score, by monitor, evaluator, trace and span.
func (s *scoring) savedScores(t *testing.T) []savedScore {
	t.Helper()
	s.scores.mu.Lock()
	scopes := slices.Collect(maps.Keys(s.scores.scopes))
	monitors, traces := slices.Collect(maps.Keys(s.scores.monitors)), slices.Collect(maps.Keys(s.scores.traces))
	s.scores.mu.Unlock()
	out := []savedScore{}
	for _, sc := range scopes {
		rows, err := s.scores.TraceScores(context.Background(), sc, monitors, traces, time.Time{}, time.Time{})
		require.NoError(t, err)
		for _, r := range rows {
			out = append(out, savedScore{r, sc})
		}
	}
	slices.SortFunc(out, func(a, b savedScore) int {
		return cmp.Or(strings.Compare(a.MonitorID, b.MonitorID), strings.Compare(a.Evaluator, b.Evaluator),
			strings.Compare(a.TraceID, b.TraceID), strings.Compare(a.SpanID, b.SpanID))
	})
	return out
}

// scoring is a run worker with its runner port, a trace and score store in memory and the plane's database.
type scoring struct {
	db       *gorm.DB
	settings *testSettings
	traces   *memory.Store
	scores   *testScores
	runners  *Runners
	worker   *RunWorker
	clock    *testClock
	port     *httptest.Server
	token    string
	logs     *lockedBuffer
	// reads is the trace store as the worker reads it.
	reads *testTraces
	// reported counts the times the worker asked for the run reports to be sent.
	reported int
	mu       sync.Mutex
}

// newScoring starts a run worker on db; its runners' leases run on a clock the test moves.
func newScoring(t *testing.T, db *gorm.DB) *scoring {
	t.Helper()
	s := &scoring{
		db: db, settings: newTestSettings(t, db), traces: memory.New(), clock: &testClock{t: dbx.Now()},
		token: randomToken(), logs: &lockedBuffer{},
	}
	s.scores = &testScores{Store: s.traces, scopes: map[store.Scope]bool{}, monitors: map[string]bool{}, traces: map[string]bool{}}
	s.reads = &testTraces{Store: s.traces, scores: s.scores}
	log := slog.New(slog.NewTextHandler(s.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var err error
	s.runners, err = NewRunners(s.token, log)
	require.NoError(t, err)
	s.runners.now = s.clock.now
	s.runners.hold = 300 * time.Millisecond
	report := func(context.Context) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.reported++
		return errNotConnected
	}
	hosts, err := ParseJudgeHosts([]string{"ai-gateway.invalid:80"})
	require.NoError(t, err)
	s.worker, err = NewRunWorker(db, s.scores, "clickhouse", s.settings.Settings, s.reads, s.runners, report, func() bool { return false },
		WorkerSettings{BatchTraces: 2, BatchBytes: DefaultRunnerBatchBytes, JudgeHosts: hosts}, log)
	require.NoError(t, err)
	s.worker.idle = 20 * time.Millisecond
	s.worker.saveWaits = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond}
	s.port = httptest.NewServer(s.runners.Handler())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.worker.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		s.port.Close()
		<-done
	})
	return s
}

// call sends a runner's call with token and returns its status and body; a []byte body is sent as it is.
func (s *scoring) call(t *testing.T, token, path string, body any) (int, []byte) {
	t.Helper()
	var r io.Reader
	if raw, ok := body.([]byte); ok {
		r = bytes.NewReader(raw)
	} else if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(http.MethodPost, s.port.URL+path, r)
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, resp.Body.Close())
	require.NoError(t, err)
	return resp.StatusCode, out
}

// handedJob is a job as a runner reads it.
type handedJob struct {
	ID    string `json:"job_id"`
	Lease int    `json:"lease_seconds"`
	Batch struct {
		Evaluators []runEvaluator `json:"evaluators"`
		Judge      *runnerJudge   `json:"judge"`
		Traces     []FullTrace    `json:"traces"`
	} `json:"batch"`
}

// ask asks for work as runner until a job comes or the wait is over; nil when none came.
func (s *scoring) ask(t *testing.T, runner string, wait time.Duration) *handedJob {
	t.Helper()
	for end := time.Now().Add(wait); ; {
		status, body := s.call(t, s.token, "/runner/v1/jobs/request", jobRequest{RunnerID: runner, Python: "3.13"})
		switch status {
		case http.StatusOK:
			var j handedJob
			require.NoError(t, json.Unmarshal(body, &j))
			require.Regexp(t, `^[A-Za-z0-9_-]{22,128}$`, j.ID)
			require.Equal(t, 60, j.Lease)
			return &j
		case http.StatusNoContent:
		default:
			t.Fatalf("asking for work answered %d: %s", status, body)
		}
		if time.Now().After(end) {
			return nil
		}
	}
}

// renew renews a job and returns the status.
func (s *scoring) renew(t *testing.T, jobID string) int {
	t.Helper()
	status, _ := s.call(t, s.token, "/runner/v1/jobs/"+jobID+"/renew", nil)
	return status
}

// answer sends a job's rows as its result and returns the status.
func (s *scoring) answer(t *testing.T, jobID string, rows []map[string]any, errs ...map[string]any) int {
	t.Helper()
	if rows == nil {
		rows = []map[string]any{}
	}
	if errs == nil {
		errs = []map[string]any{}
	}
	status, _ := s.call(t, s.token, "/runner/v1/jobs/"+jobID+"/result", map[string]any{"answer": map[string]any{"scores": rows, "errors": errs}})
	return status
}

// scoreAll scores a job the way the tests' runner does: every trace-level evaluator gives each trace 0.5, and every
// other evaluator gives each span named llm its attribute "want" as the score, or skips it when it has none; the span
// label is the span's attribute "model".
func scoreAll(j *handedJob) []map[string]any {
	var rows []map[string]any
	for _, ev := range j.Batch.Evaluators {
		for _, tr := range j.Batch.Traces {
			if ev.Level == levelTrace {
				rows = append(rows, map[string]any{"evaluator": ev.Name, "level": ev.Level, "traceId": tr.TraceID, "score": 0.5, "explanation": "half"})
				continue
			}
			for _, sp := range tr.Spans {
				if sp.Name != "llm" {
					continue
				}
				row := map[string]any{"evaluator": ev.Name, "level": ev.Level, "traceId": tr.TraceID, "spanId": sp.SpanID, "spanLabel": sp.Attributes["model"]}
				if want, ok := sp.Attributes["want"]; ok {
					row["score"], row["explanation"] = want, "as wanted"
				} else {
					row["skipReason"] = "nothing to judge"
				}
				rows = append(rows, row)
			}
		}
	}
	return rows
}

// work answers every job with scoreAll as runner until the run ended, and returns the run.
func (s *scoring) work(t *testing.T, runner, runID string) runRow {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		if run := runNow(t, s.db, runID); run.CompletedAt != nil {
			return run
		}
		if j := s.ask(t, runner, 0); j != nil {
			// A batch the worker dropped meanwhile, as when its run ended, gets 409.
			if status := s.answer(t, j.ID, scoreAll(j)); status != http.StatusConflict {
				require.Equal(t, http.StatusOK, status)
			}
		}
	}
	t.Fatal("the run did not end")
	return runRow{}
}

// short is a custom code evaluator that scores LLM spans.
const shortID = "short"

// withShort gives org the custom evaluator "short" and returns the evaluators "Speed" and "Short" for a monitor.
func withShort(t *testing.T, db *gorm.DB, org string) []obsproto.MonitorEvaluator {
	t.Helper()
	require.NoError(t, db.Create(&evaluatorCopy{
		ID: uuid.NewString(), OrgID: org, Identifier: shortID, Kind: "code", Level: levelLLM, Source: "def short(call): ...",
	}).Error)
	return []obsproto.MonitorEvaluator{speed[0], {Name: "Short", Identifier: shortID, DisplayName: "Short"}}
}

// traceID and spanID are OTLP IDs for the n-th trace and its m-th span.
func traceID(n int) string   { return fmt.Sprintf("%032x", n+1) }
func spanID(n, m int) string { return fmt.Sprintf("%08x%08x", n+1, m+1) }

// llmSpan is an LLM span of the n-th trace, its m-th span, under the trace's first, starting at at.
func llmSpan(n, m int, at time.Time, model string, want any) store.SpanDetails {
	attrs := map[string]any{"model": model}
	if want != nil {
		attrs["want"] = want
	}
	return store.SpanDetails{
		SpanID: spanID(n, m), SpanName: "llm", ParentSpanID: spanID(n, 0), StartTime: at, EndTime: at.Add(time.Second),
		DurationNs: time.Second.Nanoseconds(), Kind: "Client", Attributes: attrs,
	}
}

// addTrace stores the n-th trace of a monitor's agent, starting at at, with its first span and more.
func (s *scoring) addTrace(m monitorCopy, n int, at time.Time, more ...store.SpanDetails) {
	root := store.SpanDetails{
		SpanID: spanID(n, 0), SpanName: "agent", StartTime: at, EndTime: at.Add(3 * time.Second), DurationNs: (3 * time.Second).Nanoseconds(), Kind: "Server",
	}
	sc := store.Scope{OrgID: m.OrgID, ProjectID: m.ProjectID, AgentID: m.AgentID}
	s.traces.Add(sc, store.Trace{TraceID: traceID(n), RootSpanID: root.SpanID, StartTime: at, EndTime: root.EndTime}, append([]store.SpanDetails{root}, more...)...)
}

// addRunOver adds a pending run of a monitor over a window, made now.
func addRunOver(t *testing.T, db *gorm.DB, m monitorCopy, from, to time.Time) string {
	t.Helper()
	run := runRow{
		ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: from, TraceEnd: to, Evaluators: m.Evaluators,
		State: runPending, CreatedAt: dbx.Now(),
	}
	require.NoError(t, db.Create(&run).Error)
	return run.ID
}

// monitorWith adds a started future monitor of a new organization with the evaluators "Speed" and "Short".
func monitorWith(t *testing.T, db *gorm.DB) monitorCopy {
	t.Helper()
	org := uuid.NewString()
	evals := withShort(t, db, org)
	m := addMonitor(t, db, org, monitorFuture, at(dbx.Now().Add(time.Hour)), dbx.Now())
	m.Evaluators = evals
	require.NoError(t, db.Save(&m).Error)
	return m
}

// TestRunIsScoredThroughAFakeRunner: a waiting run's traces go to the runner that asks, in batches; every score comes
// back as a score in the score store for the span it scores (none for a trace's own score), in the agent's scope, with
// the monitor, run and its creation time, evaluator, level, label, value, the trace's start and when it was scored; a skipped score has no
// value and a reason; the run ends as done with totals that equal a count by hand per evaluator, span label and hour;
// and its report is asked to be sent. The worker holds no collector client: scores never leave the plane.
func TestRunIsScoredThroughAFakeRunner(t *testing.T) { eachDB(t, runIsScored) }

func runIsScored(t *testing.T, db *gorm.DB) {
	s := newScoring(t, db)
	m := monitorWith(t, db)
	h10 := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	// Three traces in the 10 o'clock hour and one in the 11 o'clock hour.
	s.addTrace(m, 0, h10.Add(5*time.Minute), llmSpan(0, 1, h10.Add(5*time.Minute+time.Second), "gpt-4o", 1.0), llmSpan(0, 2, h10.Add(5*time.Minute+2*time.Second), "claude", 0.0))
	s.addTrace(m, 1, h10.Add(20*time.Minute), llmSpan(1, 1, h10.Add(20*time.Minute+time.Second), "gpt-4o", 0.5))
	s.addTrace(m, 2, h10.Add(40*time.Minute), llmSpan(2, 1, h10.Add(40*time.Minute+time.Second), "gpt-4o", nil))
	s.addTrace(m, 3, h10.Add(70*time.Minute), llmSpan(3, 1, h10.Add(70*time.Minute+time.Second), "gpt-4o", 0.25))
	// A trace outside the window and one of another agent are not scored.
	s.addTrace(m, 4, h10.Add(3*time.Hour))
	other := m
	other.AgentID = uuid.NewString()
	s.addTrace(other, 5, h10.Add(10*time.Minute))
	runID := addRunOver(t, db, m, h10, h10.Add(2*time.Hour))

	run := s.work(t, "runner-1", runID)
	require.Equal(t, runSuccess, run.State, deref(run.Error))
	assert.Nil(t, run.Error)

	rows := s.savedScores(t)
	type key struct{ evaluator, trace, span string }
	got := map[key]savedScore{}
	starts := map[string]time.Time{traceID(0): h10.Add(5 * time.Minute), traceID(1): h10.Add(20 * time.Minute), traceID(2): h10.Add(40 * time.Minute), traceID(3): h10.Add(70 * time.Minute)}
	for _, r := range rows {
		got[key{r.Evaluator, r.TraceID, r.SpanID}] = r
		assert.Equal(t, store.Scope{OrgID: m.OrgID, ProjectID: m.ProjectID, AgentID: m.AgentID}, store.Scope{OrgID: r.OrgID, ProjectID: r.ProjectID, AgentID: r.AgentID})
		assert.Equal(t, m.ID, r.MonitorID)
		assert.Equal(t, runID, r.RunID)
		assert.WithinDuration(t, dbx.Now(), r.ScoredAt, time.Minute)
		assert.True(t, r.TraceStart.Equal(starts[r.TraceID]), "a score holds its trace's start, not its span's: %v", r.TraceStart)
		assert.True(t, r.RunCreatedAt.Equal(runNow(t, db, runID).CreatedAt), "a score's version is not its run's creation time")
	}
	// 4 trace scores, and a score for each of the 5 LLM spans.
	require.Len(t, got, 9, "scores: %+v", rows)
	require.Len(t, rows, 9)
	for n := range 4 {
		r, ok := got[key{"Speed", traceID(n), ""}]
		require.True(t, ok, "trace %d has no Speed score", n)
		assert.Equal(t, levelTrace, r.Level)
		require.NotNil(t, r.Value)
		assert.InDelta(t, 0.5, *r.Value, 1e-9)
		assert.Equal(t, "half", r.Explanation)
		assert.Empty(t, r.SpanLabel)
		assert.Empty(t, r.SkipReason)
	}
	first := got[key{"Short", traceID(0), spanID(0, 1)}]
	assert.Equal(t, "gpt-4o", first.SpanLabel)
	assert.Equal(t, levelLLM, first.Level)
	assert.InDelta(t, 1.0, *first.Value, 1e-9)
	skipped := got[key{"Short", traceID(2), spanID(2, 1)}]
	assert.Nil(t, skipped.Value, "a skipped score has a value")
	assert.Equal(t, "nothing to judge", skipped.SkipReason)
	assert.Empty(t, skipped.Explanation)
	for i := range reflect.TypeFor[RunWorker]().NumField() {
		f := reflect.TypeFor[RunWorker]().Field(i)
		assert.NotEqual(t, reflect.TypeFor[*http.Client](), f.Type, "the worker holds an HTTP client: %s", f.Name)
	}

	// The totals, counted by hand from the traces above.
	totals, err := runTotals(db, []string{runID})
	require.NoError(t, err)
	type total struct {
		evaluator, label string
		hour             int
	}
	type counts struct {
		total, skipped, failed int
		mean                   float64
	}
	have := map[total]counts{}
	for _, row := range totals[runID] {
		c := counts{total: row.Total, skipped: row.Skipped, failed: row.Failed, mean: -1}
		if row.MeanPPM != nil {
			c.mean = float64(*row.MeanPPM) / 1e6
		}
		have[total{row.Name, row.SpanLabel, row.Hour.UTC().Hour()}] = c
		assert.Equal(t, m.OrgID, row.OrgID)
	}
	assert.Equal(t, map[total]counts{
		{"Speed", "", 10}:       {total: 3, mean: 0.5},
		{"Speed", "", 11}:       {total: 1, mean: 0.5},
		{"Short", "gpt-4o", 10}: {total: 3, skipped: 1, mean: 0.75},
		{"Short", "claude", 10}: {total: 1, mean: 0},
		{"Short", "gpt-4o", 11}: {total: 1, mean: 0.25},
	}, have)
	// The worker asks for the report after it saved the run's end.
	assert.Eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.reported > 0
	}, 10*time.Second, 10*time.Millisecond, "the worker did not ask for the run's report to be sent")
	assert.Nil(t, s.ask(t, "runner-1", 0), "a batch was left after the run ended")
}

// TestRunIsScoredWhileAcpAPIIsDownAndItsReportWaits: with no channel to acp a run is scored to its end, and its
// report, made from the same totals, is sent once the channel is back.
func TestRunIsScoredWhileAcpAPIIsDownAndItsReportWaits(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	s.addTrace(m, 0, testNow, llmSpan(0, 1, testNow.Add(time.Second), "gpt-4o", 0.5))
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))
	down := true
	var sent []obsproto.RunReport
	reports := NewRunReports(db, func(_ context.Context, _, _ string, body any) error {
		if down {
			return errNotConnected
		}
		sent = append(sent, body.(obsproto.RunReport))
		return nil
	}, slog.New(slog.DiscardHandler))

	// With no runner asking, the run is not taken.
	time.Sleep(10 * s.worker.idle)
	require.Equal(t, runPending, runNow(t, db, runID).State, "a run was taken though no runner asked for work")
	run := s.work(t, "runner-1", runID)
	require.Equal(t, runSuccess, run.State, deref(run.Error))
	require.ErrorIs(t, reports.Send(context.Background()), errNotConnected)
	assert.False(t, runNow(t, db, runID).Reported)
	assert.Len(t, s.savedScores(t), 2, "the scores were not saved while acp was down")

	down = false
	require.NoError(t, reports.Send(context.Background()))
	require.Len(t, sent, 1)
	half := 0.5
	assert.Equal(t, []obsproto.RunTotal{
		{Evaluator: "Short", Identifier: shortID, Level: levelLLM, Total: 1, Mean: &half},
		{Evaluator: "Speed", Identifier: "latency_performance", Level: levelTrace, Total: 1, Mean: &half},
	}, sent[0].Totals)
}

// TestBatchOfARunnerThatStopsRenewingGoesToAnother: a batch whose runner stops renewing is handed to the next runner
// under a new job ID; the first runner's renewal and result get 409 and count nothing, and the totals count each
// score once. A runner that renews keeps its batch.
func TestBatchOfARunnerThatStopsRenewingGoesToAnother(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	s.addTrace(m, 0, testNow, llmSpan(0, 1, testNow.Add(time.Second), "gpt-4o", 1.0))
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))

	lost := s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, lost)
	s.clock.add(45 * time.Second)
	require.Equal(t, http.StatusOK, s.renew(t, lost.ID))
	s.clock.add(45 * time.Second)
	assert.Nil(t, s.ask(t, "runner-2", 0), "a renewed batch was handed to another runner")
	s.clock.add(jobLease)

	again := s.ask(t, "runner-2", 10*time.Second)
	require.NotNil(t, again, "the batch did not come back")
	assert.NotEqual(t, lost.ID, again.ID, "the second hand-out has the first one's job ID")
	assert.Equal(t, lost.Batch.Traces[0].TraceID, again.Batch.Traces[0].TraceID)
	assert.Equal(t, http.StatusConflict, s.renew(t, lost.ID))
	assert.Equal(t, http.StatusConflict, s.answer(t, lost.ID, scoreAll(lost)))
	assert.Empty(t, s.savedScores(t), "a late runner's result was counted")
	require.Equal(t, http.StatusOK, s.answer(t, again.ID, scoreAll(again)))

	run := s.work(t, "runner-2", runID)
	require.Equal(t, runSuccess, run.State, deref(run.Error))
	assert.Len(t, s.savedScores(t), 2, "a score was saved twice")
	totals, err := runTotals(db, []string{runID})
	require.NoError(t, err)
	for _, e := range byEvaluator(totals[runID]) {
		assert.Equal(t, 1, e.Total, "%s was counted twice", e.Name)
	}
	assert.Contains(t, s.logs.String(), "stopped renewing")
}

// TestBatchNoRunnerFinishesFailsAfterThreeTries: a batch handed out three times and never answered fails, and the run
// ends as failed saying so; its trace evaluator gets an error row for the trace.
func TestBatchNoRunnerFinishesFailsAfterThreeTries(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	s.addTrace(m, 0, testNow)
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))
	for range maxBatchAttempts {
		require.NotNil(t, s.ask(t, "runner-1", 10*time.Second))
		s.clock.add(jobLease + time.Second)
	}
	run := s.work(t, "runner-1", runID)
	assert.Equal(t, runFailed, run.State)
	assert.Contains(t, deref(run.Error), reasonNoRunner)
	rows := s.savedScores(t)
	require.Len(t, rows, 1)
	assert.Equal(t, []any{"Speed", traceID(0), (*float64)(nil), "error: " + reasonNoRunner},
		[]any{rows[0].Evaluator, rows[0].TraceID, rows[0].Value, rows[0].SkipReason})
}

// TestBatchARunnerCouldNotScoreGoesToAnother: a batch whose runner answers with an error, which it took with 200, goes
// to the next runner that asks under a new job ID, and that runner's scores are saved; the runner's reason is logged.
func TestBatchARunnerCouldNotScoreGoesToAnother(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	s.addTrace(m, 0, testNow, llmSpan(0, 1, testNow.Add(time.Second), "gpt-4o", 1.0))
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))

	failed := s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, failed)
	status, _ := s.call(t, s.token, "/runner/v1/jobs/"+failed.ID+"/result", map[string]any{"error": "the scorer failed"})
	require.Equal(t, http.StatusOK, status)
	again := s.ask(t, "runner-2", 10*time.Second)
	require.NotNil(t, again, "the batch did not come back")
	assert.NotEqual(t, failed.ID, again.ID, "the second hand-out has the first one's job ID")
	assert.Equal(t, failed.Batch.Traces[0].TraceID, again.Batch.Traces[0].TraceID)
	require.Equal(t, http.StatusOK, s.answer(t, again.ID, scoreAll(again)))

	run := s.work(t, "runner-2", runID)
	require.Equal(t, runSuccess, run.State, deref(run.Error))
	assert.Nil(t, run.Error)
	assert.Len(t, s.savedScores(t), 2)
	assert.Contains(t, s.logs.String(), "the runner could not score a batch: the scorer failed")
}

// TestBatchEveryRunnerCouldNotScoreFailsAfterThreeTries: a batch answered with an error three times fails: its traces
// count as failed once, the run's error holds the runner's reason, and its trace evaluator's error row replaces an older
// run's score of the trace.
func TestBatchEveryRunnerCouldNotScoreFailsAfterThreeTries(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	s.addTrace(m, 0, testNow)
	older := 1.0
	require.NoError(t, s.scores.WriteScores(context.Background(), store.Scope{OrgID: m.OrgID, ProjectID: m.ProjectID, AgentID: m.AgentID},
		[]store.Score{{
			MonitorID: m.ID, RunID: "older-run", RunCreatedAt: dbx.Now().Add(-time.Hour), Evaluator: "Speed", Level: levelTrace,
			TraceID: traceID(0), Value: &older, TraceStart: testNow, ScoredAt: dbx.Now().Add(-time.Hour),
		}}))
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))
	for range maxBatchAttempts {
		j := s.ask(t, "runner-1", 10*time.Second)
		require.NotNil(t, j)
		status, _ := s.call(t, s.token, "/runner/v1/jobs/"+j.ID+"/result", map[string]any{"error": "the batch took longer than 600 s"})
		require.Equal(t, http.StatusOK, status)
	}
	run := s.work(t, "runner-1", runID)
	assert.Equal(t, runFailed, run.State)
	assert.Contains(t, deref(run.Error), "the runner could not score a batch: the batch took longer than 600 s")
	rows := s.savedScores(t)
	require.Len(t, rows, 1)
	assert.Equal(t, []any{"Speed", traceID(0), runID, (*float64)(nil), "error: the runner could not score a batch: the batch took longer than 600 s"},
		[]any{rows[0].Evaluator, rows[0].TraceID, rows[0].RunID, rows[0].Value, rows[0].SkipReason})
	totals, err := runTotals(db, []string{runID})
	require.NoError(t, err)
	require.NotEmpty(t, totals[runID])
	for _, e := range byEvaluator(totals[runID]) {
		assert.Equal(t, []int{1, 1}, []int{e.Total, e.Failed}, "%s: the trace does not count as failed", e.Name)
	}
}

// TestFailingScoreSaveIsTriedAgainThenFailsTheRun: while ClickHouse fails a batch's save it is tried again; once it
// succeeds, the run goes on and each score is kept once. If it never does, the run ends as failed with an error that
// names ClickHouse, with nothing counted as scored and no batch left for a runner.
func TestFailingScoreSaveIsTriedAgainThenFailsTheRun(t *testing.T) {
	t.Run("saved on a later try", func(t *testing.T) {
		db := planeDB(t)
		s := newScoring(t, db)
		tried := s.scores.failWrites(2)
		m := monitorWith(t, db)
		s.addTrace(m, 0, testNow, llmSpan(0, 1, testNow.Add(time.Second), "gpt-4o", 1.0))
		run := s.work(t, "runner-1", addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour)))
		require.Equal(t, runSuccess, run.State, deref(run.Error))
		assert.Equal(t, int32(3), tried.Load())
		assert.Len(t, s.savedScores(t), 2)
		totals, err := runTotals(db, []string{run.ID})
		require.NoError(t, err)
		for _, e := range byEvaluator(totals[run.ID]) {
			assert.Equal(t, 1, e.Total, "%s counted a batch saved after failed tries more than once", e.Name)
		}
	})
	t.Run("never saved", func(t *testing.T) {
		db := planeDB(t)
		s := newScoring(t, db)
		tried := s.scores.failWrites(-1)
		m := monitorWith(t, db)
		for n := range 5 {
			s.addTrace(m, n, testNow.Add(time.Duration(n)*time.Minute))
		}
		runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))
		run := s.work(t, "runner-1", runID)
		require.Equal(t, runFailed, run.State)
		assert.Contains(t, deref(run.Error), "the clickhouse store did not save the run's scores")
		assert.NotContains(t, deref(run.Error), "collector")
		assert.Equal(t, int32(1+len(s.worker.saveWaits)), tried.Load(), "the batch's save was not tried again")
		assert.Empty(t, s.savedScores(t))
		totals, err := runTotals(db, []string{runID})
		require.NoError(t, err)
		for _, e := range byEvaluator(totals[runID]) {
			assert.Nil(t, e.Mean, "%s has a mean though no score was saved", e.Name)
			assert.Equal(t, e.Total, e.Failed)
		}
		assert.Nil(t, s.ask(t, "runner-1", 0), "a batch of the failed run was still handed out")
		assert.Equal(t, 1, runNow(t, db, runID).Attempts, "the run was scored again")
	})
}

// TestRunnerTokenIsNeededAndNoSecretIsLogged: a call with no token, a wrong one or a user's gets 401 with no detail
// on each runner route; and after a run with an LLM judge whose runner echoes the judge key, neither the runner token
// nor the judge key is in a log line, a score or the run's error.
func TestRunnerTokenIsNeededAndNoSecretIsLogged(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	core := controllertest.NewSigner(t, "k1")
	for _, token := range []string{"", randomToken(), s.token[:len(s.token)-1], s.token + "0", userToken(t, core, "org-id")} {
		for _, path := range []string{"/runner/v1/jobs/request", "/runner/v1/jobs/some-job/renew", "/runner/v1/jobs/some-job/result"} {
			status, body := s.call(t, token, path, jobRequest{RunnerID: "runner-1"})
			assert.Equal(t, http.StatusUnauthorized, status, path)
			assert.Empty(t, body, "a refused call got a detail")
		}
	}

	org := uuid.NewString()
	judgeKey := randomToken()
	require.NoError(t, s.settings.copy(t, 1, obsproto.Settings{
		Evaluators: []obsproto.Evaluator{{ID: uuid.NewString(), OrgID: org, Identifier: "polite", Kind: kindLLMJudge, Level: levelTrace, Source: "Is it polite?"}},
		Judges:     []obsproto.JudgeConnection{{OrgID: org, BaseURL: "http://ai-gateway.invalid/openai/v1", Model: "judge-model", APIKey: judgeKey}},
	}))
	m := addMonitor(t, db, org, monitorFuture, at(dbx.Now().Add(time.Hour)), dbx.Now())
	m.Evaluators = []obsproto.MonitorEvaluator{{Name: "Polite", Identifier: "polite", DisplayName: "Polite"}}
	require.NoError(t, db.Save(&m).Error)
	s.addTrace(m, 0, testNow)
	s.addTrace(m, 1, testNow.Add(time.Minute))
	s.addTrace(m, 2, testNow.Add(2*time.Minute))
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))

	j := s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, j)
	require.NotNil(t, j.Batch.Judge, "the batch has no judge connection")
	assert.Equal(t, runnerJudge{BaseURL: "http://ai-gateway.invalid/openai/v1", Model: "judge-model", APIKey: judgeKey}, *j.Batch.Judge)
	assert.Equal(t, "judge-model", j.Batch.Evaluators[0].Config["model"], "a judge that names no model gets the connection's")
	require.Len(t, j.Batch.Traces, 2)
	require.Equal(t, http.StatusOK, s.answer(t, j.ID, []map[string]any{
		{"evaluator": "Polite", "level": "trace", "traceId": j.Batch.Traces[0].TraceID, "score": 1, "explanation": "called with " + judgeKey},
		{"evaluator": "Polite", "level": "trace", "traceId": j.Batch.Traces[1].TraceID, "error": "401 for " + judgeKey},
	}))
	for range maxBatchAttempts {
		j = s.ask(t, "runner-1", 10*time.Second)
		require.NotNil(t, j)
		status, _ := s.call(t, s.token, "/runner/v1/jobs/"+j.ID+"/result", map[string]any{"error": "the scorer failed with " + judgeKey})
		require.Equal(t, http.StatusOK, status)
	}
	run := s.work(t, "runner-1", runID)
	require.Equal(t, runSuccess, run.State)
	assert.Contains(t, deref(run.Error), judgeKeyMark)
	assert.NotContains(t, deref(run.Error), judgeKey)
	// The answered batch's two rows and the failed batch's error row.
	rows := s.savedScores(t)
	require.Len(t, rows, 3)
	for _, r := range rows {
		for _, text := range []string{r.Explanation, r.SkipReason, r.SpanLabel} {
			assert.NotContains(t, text, judgeKey)
		}
	}
	logs := s.logs.String()
	assert.Contains(t, logs, "a batch of a run failed")
	assert.NotContains(t, logs, judgeKey, "the judge key was logged")
	assert.NotContains(t, logs, s.token, "the runner token was logged")
}

// TestOnlyAListedJudgeHostIsCalled: a judge connection whose host and port controller.judge_hosts allows goes to the
// runner, compared lower-cased and with the scheme's port when the address names none; another host, or no list,
// fails the run with the host and the setting to add it to.
func TestOnlyAListedJudgeHostIsCalled(t *testing.T) {
	for _, tc := range []struct {
		hosts   []string
		baseURL string
		refused string
	}{
		{[]string{"AI-Gateway.invalid:443"}, "https://ai-gateway.invalid/openai/v1", ""},
		{[]string{"ai-gateway.invalid:443"}, "https://AI-GATEWAY.invalid:443/openai/v1", ""},
		{[]string{"ai-gateway.invalid:80", "other.invalid:443"}, "http://ai-gateway.invalid/openai/v1", ""},
		{[]string{"ai-gateway.invalid:443"}, "http://ai-gateway.invalid/openai/v1", "ai-gateway.invalid:80"},
		{[]string{"ai-gateway.invalid:443"}, "https://ai-gateway.invalid:8443/openai/v1", "ai-gateway.invalid:8443"},
		{[]string{"ai-gateway.invalid:443"}, "https://llm.example.com/v1", "llm.example.com:443"},
		{[]string{"*.example.com:443"}, "https://LLM.Example.com/v1", ""},
		{[]string{"*.example.com:443"}, "https://example.com/v1", "example.com:443"},
		{[]string{"*"}, "http://10.0.0.1:8080/v1", ""},
		{nil, "https://ai-gateway.invalid/openai/v1", "ai-gateway.invalid:443"},
	} {
		db := planeDB(t)
		settings := newTestSettings(t, db)
		org := uuid.NewString()
		require.NoError(t, settings.copy(t, 1, obsproto.Settings{
			Evaluators: []obsproto.Evaluator{{ID: uuid.NewString(), OrgID: org, Identifier: "polite", Kind: kindLLMJudge, Level: levelTrace, Source: "Is it polite?"}},
			Judges:     []obsproto.JudgeConnection{{OrgID: org, BaseURL: tc.baseURL, Model: "judge-model", APIKey: randomToken()}},
		}))
		m := addMonitor(t, db, org, monitorFuture, at(dbx.Now().Add(time.Hour)), dbx.Now())
		m.Evaluators = []obsproto.MonitorEvaluator{{Name: "Polite", Identifier: "polite", DisplayName: "Polite"}}
		require.NoError(t, db.Save(&m).Error)
		hosts, err := ParseJudgeHosts(tc.hosts)
		require.NoError(t, err)
		w := &RunWorker{db: db, settings: settings.Settings, cfg: WorkerSettings{JudgeHosts: hosts}}

		rw, err := w.plan(context.Background(), runNow(t, db, addRun(t, db, m, dbx.Now())))
		if tc.refused == "" {
			require.NoError(t, err, "%v %s", tc.hosts, tc.baseURL)
			require.NotNil(t, rw.judge)
			assert.Equal(t, tc.baseURL, rw.judge.BaseURL)
			continue
		}
		var failure runFailure
		require.ErrorAs(t, err, &failure, "%v %s", tc.hosts, tc.baseURL)
		assert.Equal(t, "the judge connection's host "+tc.refused+" is not one this plane's runners may call: "+
			"whoever runs the plane adds it to controller.judge_hosts", failure.Error())
	}
}

// TestJudgeHostsTakeExactPairsWildcardsAndAll: an entry is host:port, *.domain:port or *; any other * is refused,
// naming the entry. A wildcard matches subdomains at any depth on its port, never the bare domain or an IP address.
func TestJudgeHostsTakeExactPairsWildcardsAndAll(t *testing.T) {
	for _, bad := range []string{"a.*.com:443", "*a.com:443", "*:443", "*.example.com", "*.*.com:443", "*..com:443", "*.:443", "**", "gateway.example.com"} {
		_, err := ParseJudgeHosts([]string{"api.openai.com:443", bad})
		require.Error(t, err, "%q was accepted", bad)
		assert.Contains(t, err.Error(), fmt.Sprintf("%q", bad))
	}
	hosts, err := ParseJudgeHosts([]string{"API.OpenAI.com:443", "*.Example.com:443", "10.0.0.1:443"})
	require.NoError(t, err)
	assert.False(t, hosts.All())
	for hostPort, want := range map[string]bool{
		"api.openai.com:443":       true,
		"api.openai.com:80":        false,
		"llm.example.com:443":      true,
		"eu.llm.example.com:443":   true,
		"example.com:443":          false,
		"llm.example.com:8443":     false,
		"badexample.com:443":       false,
		"10.0.0.1:443":             true,
		"10.0.0.2:443":             false,
		"[::1]:443":                false,
		"llm.example.com.evil:443": false,
	} {
		assert.Equal(t, want, hosts.Allows(hostPort), hostPort)
	}
	wild, err := ParseJudgeHosts([]string{"*.0.0.1:443"})
	require.NoError(t, err)
	assert.False(t, wild.Allows("10.0.0.1:443"), "a wildcard matched an IP address")
	all, err := ParseJudgeHosts([]string{"*"})
	require.NoError(t, err)
	assert.True(t, all.All())
	for _, hostPort := range []string{"anything.invalid:1", "10.0.0.1:443", "[::1]:19080"} {
		assert.True(t, all.Allows(hostPort), hostPort)
	}
	none, err := ParseJudgeHosts(nil)
	require.NoError(t, err)
	assert.False(t, none.Allows("api.openai.com:443"))
}

// TestUserPortAndRunnerPortServeOnlyTheirOwnRoutes: the user API's port answers 404 for the three runner routes,
// whatever token they carry, and the runner port answers 404 for the user API's routes.
func TestUserPortAndRunnerPortServeOnlyTheirOwnRoutes(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	users, core := runServer(t, db)
	userToken := tokenWith(t, core, m.OrgID, obsproto.UserTracesScope, obsproto.UserMonitorReadScope)
	for _, path := range []string{"/runner/v1/jobs/request", "/runner/v1/jobs/some-job/renew", "/runner/v1/jobs/some-job/result"} {
		for _, token := range []string{"", s.token, userToken} {
			w := send(users, http.MethodPost, path, token)
			assert.Equal(t, http.StatusNotFound, w.Code, "the user API's port answered %s", path)
		}
	}
	ids := "?projectId=" + m.ProjectID + "&agentId=" + m.AgentID
	for _, path := range []string{apiPrefix + "/traces" + ids, apiPrefix + "/traces/export" + ids, apiPrefix + "/monitors/" + m.ID + "/runs" + ids, "/healthz", obsproto.PathKeys, "/"} {
		for _, token := range []string{s.token, userToken} {
			req, err := http.NewRequest(http.MethodGet, s.port.URL+path, nil)
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			_ = resp.Body.Close()
			assert.Equal(t, http.StatusNotFound, resp.StatusCode, "the runner port answered GET %s", path)
		}
	}
}

// TestRenewAndResultOfAJobNotOnLeaseGet409: a renewal or a result for a job ID that was never handed out, that has
// ended, or whose lease ran out gets 409, and the run's scores and totals stay as they were.
func TestRenewAndResultOfAJobNotOnLeaseGet409(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	s.addTrace(m, 0, testNow, llmSpan(0, 1, testNow.Add(time.Second), "gpt-4o", 1.0))
	s.addTrace(m, 1, testNow.Add(time.Minute))
	s.addTrace(m, 2, testNow.Add(2*time.Minute))
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))

	ended := s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, ended)
	require.Equal(t, http.StatusOK, s.answer(t, ended.ID, scoreAll(ended)))
	expired := s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, expired)
	s.clock.add(jobLease + time.Second)
	// Good scores for the run's own traces, under each job ID that is not on lease.
	forged := []map[string]any{{"evaluator": "Speed", "level": "trace", "traceId": traceID(2), "score": 1}}
	require.Eventually(t, func() bool { return len(s.savedScores(t)) == 3 }, 10*time.Second, 10*time.Millisecond)
	before := s.savedScores(t)
	for what, id := range map[string]string{"never handed out": newJobID(), "ended": ended.ID, "lease ran out": expired.ID} {
		assert.Equal(t, http.StatusConflict, s.renew(t, id), "renewing a job that %s", what)
		assert.Equal(t, http.StatusConflict, s.answer(t, id, forged), "the result of a job that %s", what)
	}
	assert.Equal(t, before, s.savedScores(t), "a job not on lease changed the scores")

	run := s.work(t, "runner-2", runID)
	require.Equal(t, runSuccess, run.State, deref(run.Error))
	totals, err := runTotals(db, []string{runID})
	require.NoError(t, err)
	for _, e := range byEvaluator(totals[runID]) {
		if e.Name == "Speed" {
			assert.Equal(t, 3, e.Total)
			assert.InDelta(t, 0.5, *e.Mean, 1e-9, "a forged score reached the totals")
		}
	}
}

// TestJobIDsAreUnrelated: job IDs are 128 random bits, so one tells nothing of the next: of many IDs, none comes
// twice, no two in a row share a long prefix or are close as numbers, and each bit is set in about half of them.
func TestJobIDsAreUnrelated(t *testing.T) {
	const n = 1000
	seen := map[string]bool{}
	var set [128]int
	far := new(big.Int).Lsh(big.NewInt(1), 64)
	var last string
	prev := new(big.Int)
	for i := range n {
		id := newJobID()
		require.Regexp(t, `^[0-9a-f]{32}$`, id)
		require.False(t, seen[id], "an ID came twice")
		seen[id] = true
		v, _ := new(big.Int).SetString(id, 16)
		if i > 0 {
			same := 0
			for same < len(id) && id[same] == last[same] {
				same++
			}
			require.Less(t, same, 8, "%s and %s share a long prefix", last, id)
			require.True(t, new(big.Int).Abs(new(big.Int).Sub(v, prev)).Cmp(far) >= 0, "%s and %s are close as numbers", last, id)
		}
		for b := range set {
			set[b] += int(v.Bit(b))
		}
		last, prev = id, v
	}
	for b, c := range set {
		assert.InDelta(t, n/2, c, n*0.15, "bit %d is set in %d of %d IDs", b, c, n)
	}
}

// TestRunnerAnswersAreChecked: only an answer's rows for the batch's own evaluators, traces and spans are kept, with
// a score from 0 to 1; a long explanation is cut, and a long span label fits its column with its note; an evaluator
// that failed whole counts each trace as failed; a trace evaluator's trace that got nothing back gets an error row; a
// span evaluator's error for a whole trace counts once. Every kept row is the run's, with its creation time, and holds
// its trace's start.
func TestRunnerAnswersAreChecked(t *testing.T) {
	scope := store.Scope{OrgID: uuid.NewString(), ProjectID: uuid.NewString(), AgentID: uuid.NewString()}
	created := testNow.Add(-time.Hour)
	rw := &runWork{
		run: runRow{ID: "run-id", MonitorID: "monitor-id", CreatedAt: created}, key: "judge-key-of-the-test", scope: scope,
		evaluators: []runEvaluator{{Name: "Speed", Level: levelTrace}, {Name: "Short", Level: levelLLM}, {Name: "Whole", Level: levelTrace}},
	}
	group := []sentTrace{
		{id: traceID(0), start: testNow, spans: map[string]bool{spanID(0, 0): true, spanID(0, 1): true}},
		{id: traceID(1), start: testNow.Add(time.Minute), spans: map[string]bool{spanID(1, 0): true}},
	}
	row := func(v map[string]any) json.RawMessage {
		raw, err := json.Marshal(v)
		require.NoError(t, err)
		return raw
	}
	long := strings.Repeat("é", maxScoreText+50)
	ans := &runnerAnswer{
		Scores: []json.RawMessage{
			row(map[string]any{"evaluator": "Speed", "level": "trace", "traceId": traceID(0), "score": 0.75, "explanation": long}),
			// Dropped: out of range, another batch's trace, an unknown evaluator, the wrong level, a span of another
			// trace, a second row for the same trace, two results in one row, and a score that is no number.
			row(map[string]any{"evaluator": "Speed", "level": "trace", "traceId": traceID(1), "score": 1.5}),
			row(map[string]any{"evaluator": "Speed", "level": "trace", "traceId": traceID(7), "score": 1}),
			row(map[string]any{"evaluator": "Other", "level": "trace", "traceId": traceID(0), "score": 1}),
			row(map[string]any{"evaluator": "Short", "level": "trace", "traceId": traceID(0), "score": 1}),
			row(map[string]any{"evaluator": "Short", "level": "llm", "traceId": traceID(1), "spanId": spanID(0, 1), "score": 1}),
			row(map[string]any{"evaluator": "Speed", "level": "trace", "traceId": traceID(0), "score": 1}),
			row(map[string]any{"evaluator": "Short", "level": "llm", "traceId": traceID(0), "spanId": spanID(0, 1), "score": 1, "skipReason": "both"}),
			json.RawMessage(`{"evaluator":"Speed","level":"trace","traceId":"` + traceID(1) + `","score":"NaN"}`),
			row(map[string]any{"evaluator": "Short", "level": "llm", "traceId": traceID(0), "spanId": spanID(0, 1), "spanLabel": strings.Repeat("m", 10_000), "score": 0}),
			// A span evaluator's error for a whole trace, sent twice: the second is dropped.
			row(map[string]any{"evaluator": "Short", "level": "llm", "traceId": traceID(1), "error": "no spans to judge"}),
			row(map[string]any{"evaluator": "Short", "level": "llm", "traceId": traceID(1), "error": "no spans to judge"}),
		},
		Errors: []json.RawMessage{row(map[string]any{"evaluator": "Whole", "error": "boom with judge-key-of-the-test"})},
	}
	rows, tally := check(rw, group, ans, testNow, slog.New(slog.DiscardHandler))
	assert.Equal(t, 9, tally.dropped)
	require.Len(t, rows, 5)
	assert.Equal(t, 0.75, *rows[0].Value)
	assert.Equal(t, maxScoreText+len(" [truncated 50 characters]"), len([]rune(rows[0].Explanation)))
	assert.True(t, strings.HasSuffix(rows[1].SpanLabel, " characters]"), rows[1].SpanLabel)
	assert.LessOrEqual(t, len([]rune(rows[1].SpanLabel)), maxSpanLabel, "the label does not fit its column")
	// The trace whose only Speed rows were dropped has an error row, so it replaces an older run's score.
	assert.Equal(t, []any{"Speed", traceID(1), (*float64)(nil), "error: the runner sent no answer"},
		[]any{rows[2].Evaluator, rows[2].TraceID, rows[2].Value, rows[2].SkipReason})
	for _, r := range rows[3:] {
		assert.Equal(t, "Whole", r.Evaluator)
		assert.Nil(t, r.Value)
		assert.Equal(t, "error: boom with "+judgeKeyMark, r.SkipReason)
	}
	for _, r := range rows {
		assert.True(t, r.RunCreatedAt.Equal(created))
		assert.Equal(t, "monitor-id", r.MonitorID)
		assert.Equal(t, "run-id", r.RunID)
		start := testNow
		if r.TraceID == traceID(1) {
			start = testNow.Add(time.Minute)
		}
		assert.True(t, r.TraceStart.Equal(start))
	}
	hour := testNow.Truncate(time.Hour)
	// The trace whose only Speed rows were dropped got nothing back: it counts as failed.
	assert.Equal(t, evalCount{scored: 1, failed: 1, sum: 0.75}, *tally.counts[tallyKey{"Speed", "", hour}])
	assert.Equal(t, evalCount{failed: 2}, *tally.counts[tallyKey{"Whole", "", hour}])
	assert.Equal(t, evalCount{failed: 1}, *tally.counts[tallyKey{"Short", "", hour}])
}

// TestRunnerResultsThatAreNotAnAnswerFailTheirBatch: a result that is not the expected JSON (also one with a bare
// NaN), or larger than the batch's results can be, is refused and fails its batch, never the worker.
func TestRunnerResultsThatAreNotAnAnswerFailTheirBatch(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	for n := range 6 {
		s.addTrace(m, n, testNow.Add(time.Duration(n)*time.Minute))
	}
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))
	j := s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, j)
	status, _ := s.call(t, s.token, "/runner/v1/jobs/"+j.ID+"/result", map[string]any{"answer": []int{1}, "error": "both"})
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, http.StatusConflict, s.renew(t, j.ID), "a refused result left its job on lease")
	j = s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, j)
	huge := map[string]any{"answer": map[string]any{"scores": []string{strings.Repeat("x", maxRunnerAnswer)}}}
	status, _ = s.call(t, s.token, "/runner/v1/jobs/"+j.ID+"/result", huge)
	assert.Equal(t, http.StatusRequestEntityTooLarge, status)
	j = s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, j)
	nan := `{"answer":{"scores":[{"evaluator":"Speed","level":"trace","traceId":"` + j.Batch.Traces[0].TraceID + `","score":NaN}],"errors":[]}}`
	status, _ = s.call(t, s.token, "/runner/v1/jobs/"+j.ID+"/result", []byte(nan))
	assert.Equal(t, http.StatusBadRequest, status)
	run := s.work(t, "runner-1", runID)
	assert.Equal(t, runFailed, run.State)
	assert.Contains(t, deref(run.Error), "3 of 3 batches failed")
	assert.Contains(t, deref(run.Error), reasonBadAnswer)
	assert.Contains(t, deref(run.Error), reasonTooLarge)
	// Only the trace evaluator's error rows are saved; none holds the refused answers.
	rows := s.savedScores(t)
	require.Len(t, rows, 6)
	for _, r := range rows {
		assert.Equal(t, "Speed", r.Evaluator)
		assert.Nil(t, r.Value)
		assert.Contains(t, []string{"error: " + reasonBadAnswer, "error: " + reasonTooLarge}, r.SkipReason)
	}
}

// TestABrokenUploadIsSentAgain: a result whose upload broke gets 408, which the runner sends again, and its job stays
// on lease until it does.
func TestABrokenUploadIsSentAgain(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	s.addTrace(m, 0, testNow, llmSpan(0, 1, testNow.Add(time.Second), "gpt-4o", 1.0))
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))
	j := s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, j)

	req := httptest.NewRequest(http.MethodPost, "/runner/v1/jobs/"+j.ID+"/result", iotest.ErrReader(io.ErrUnexpectedEOF))
	req.Header.Set("Authorization", "Bearer "+s.token)
	w := httptest.NewRecorder()
	s.runners.Handler().ServeHTTP(w, req)
	assert.Equal(t, http.StatusRequestTimeout, w.Code)
	assert.Equal(t, http.StatusOK, s.renew(t, j.ID), "the job left its lease")
	require.Equal(t, http.StatusOK, s.answer(t, j.ID, scoreAll(j)))

	run := s.work(t, "runner-1", runID)
	assert.Equal(t, runSuccess, run.State, deref(run.Error))
	assert.Len(t, s.savedScores(t), 2)
}

// TestRunCutOffByItsDeadlineFails: a run that reaches its deadline before its last batch ends as failed, saying so,
// so the part of its window it scored never replaces a run that scored the whole window.
func TestRunCutOffByItsDeadlineFails(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	for n := range 4 {
		s.addTrace(m, n, testNow.Add(time.Duration(n)*time.Minute))
	}
	// Back to waiting after a lost lease, and first started so long ago that its scoring stops in 3 seconds.
	first := dbx.Now().Add(reportMargin - runTime + 3*time.Second)
	run := runRow{
		ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: testNow.Add(-time.Hour), TraceEnd: testNow.Add(time.Hour),
		Evaluators: m.Evaluators, State: runPending, Attempts: 1, StartedAt: &first, CreatedAt: first.Add(-20 * time.Minute),
	}
	require.NoError(t, db.Create(&run).Error)
	j := s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, j)
	require.Equal(t, http.StatusOK, s.answer(t, j.ID, scoreAll(j)))

	// Nobody asks for the second batch.
	for end := time.Now().Add(15 * time.Second); runNow(t, db, run.ID).CompletedAt == nil; time.Sleep(20 * time.Millisecond) {
		require.True(t, time.Now().Before(end), "the run did not end at its deadline")
	}
	got := runNow(t, db, run.ID)
	assert.Equal(t, runFailed, got.State)
	assert.Contains(t, deref(got.Error), "the run reached its deadline")
	assert.NotEmpty(t, s.savedScores(t), "the first batch's scores were not saved")
}

// TestALastAttemptStoppedByAnErrorFails: a run on its last attempt whose span read fails after a batch was saved ends
// as failed, so its totals of part of the window never replace a whole run's: the summary keeps the earlier run's.
func TestALastAttemptStoppedByAnErrorFails(t *testing.T) {
	db := planeDB(t)
	s := newScored(t, db)
	m := monitorWith(t, db)
	s.addTraces(m)
	s.run(t, m, nil)
	s.scores.failWrites(0)
	s.reads.failSpans.Store(true)
	started := dbx.Now()
	last := runRow{
		ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: s.h10, TraceEnd: s.h10.Add(3 * time.Hour), Evaluators: m.Evaluators,
		State: runPending, Attempts: maxRunAttempts - 1, StartedAt: &started, CreatedAt: started,
	}
	require.NoError(t, db.Create(&last).Error)

	run := s.work(t, "runner-1", last.ID)
	assert.Equal(t, runFailed, run.State, deref(run.Error))
	assert.Contains(t, deref(run.Error), errTraceStore.Error())
	assert.Positive(t, s.scores.tried.Load(), "no batch was saved before the span read failed")
	summary := read[MonitorScoresResponse](t, s, s.reader(t, m), apiPrefix+"/monitors/"+m.ID+"/scores"+s.params(m))
	require.Len(t, summary.Evaluators, 2)
	for _, e := range summary.Evaluators {
		assert.Equal(t, 5, e.Count, "%s shows the stopped run's totals", e.EvaluatorName)
	}
}

// TestATraceWithMoreSpansThanOneReadIsNotScored: a trace with more spans than one span read returns counts as too
// large and gets no score; a trace with as many as one read returns is scored.
func TestATraceWithMoreSpansThanOneReadIsNotScored(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	steps := func(n, count int) []store.SpanDetails {
		var out []store.SpanDetails
		for k := 1; k <= count; k++ {
			at := testNow.Add(time.Duration(n)*time.Minute + time.Duration(k)*time.Millisecond)
			out = append(out, store.SpanDetails{SpanID: spanID(n, k), SpanName: "step", ParentSpanID: spanID(n, 0), StartTime: at, EndTime: at, Kind: "Internal"})
		}
		return out
	}
	// With its first span, one trace has as many spans as a read returns, the other one more.
	s.addTrace(m, 0, testNow, steps(0, maxExportSpans-1)...)
	s.addTrace(m, 1, testNow.Add(time.Minute), steps(1, maxExportSpans)...)
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))

	run := s.work(t, "runner-1", runID)
	require.Equal(t, runSuccess, run.State, deref(run.Error))
	assert.Contains(t, deref(run.Error), "1 traces were empty or too large to send to a runner")
	var traces []string
	for _, r := range s.savedScores(t) {
		traces = append(traces, r.TraceID)
	}
	assert.Equal(t, []string{traceID(0)}, traces, "only the trace a read returns whole is scored")
}

// TestALongSpanLabelFitsItsTotals: a span score with a label of 10,000 characters is kept with a label that fits the
// totals' column, and the run ends with its totals.
func TestALongSpanLabelFitsItsTotals(t *testing.T) { eachDB(t, longSpanLabel) }

func longSpanLabel(t *testing.T, db *gorm.DB) {
	s := newScoring(t, db)
	m := monitorWith(t, db)
	s.addTrace(m, 0, testNow, llmSpan(0, 1, testNow.Add(time.Second), strings.Repeat("m", 10_000), 0.5))
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))

	run := s.work(t, "runner-1", runID)
	require.Equal(t, runSuccess, run.State, deref(run.Error))
	totals, err := runTotals(db, []string{runID})
	require.NoError(t, err)
	labels := 0
	for _, row := range totals[runID] {
		if row.Name == "Short" {
			labels++
			assert.LessOrEqual(t, len([]rune(row.SpanLabel)), maxSpanLabel)
		}
	}
	assert.Equal(t, 1, labels, "the span's totals were not saved")
	for _, r := range s.savedScores(t) {
		assert.LessOrEqual(t, len([]rune(r.SpanLabel)), maxSpanLabel)
	}
}

// TestRunsAreTakenFairlyAcrossOrganizations: of the waiting runs, one of the organization with the fewest runs
// running is taken first, so one organization's backlog doesn't hold back another's.
func TestRunsAreTakenFairlyAcrossOrganizations(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		now := dbx.Now()
		q := runQueue{db: db, now: func() time.Time { return now }}
		busy, quiet := uuid.NewString(), uuid.NewString()
		var busyRuns []string
		for i := range 3 {
			m := addMonitor(t, db, busy, monitorFuture, at(now), now)
			busyRuns = append(busyRuns, addRun(t, db, m, now.Add(time.Duration(i-10)*time.Minute)))
		}
		late := addRun(t, db, addMonitor(t, db, quiet, monitorFuture, at(now), now), now.Add(-time.Minute))
		first, err := q.claim(context.Background(), true)
		require.NoError(t, err)
		require.NotNil(t, first)
		assert.Equal(t, busyRuns[0], first.ID, "with nothing running the oldest run goes first")
		second, err := q.claim(context.Background(), true)
		require.NoError(t, err)
		require.NotNil(t, second)
		assert.Equal(t, late, second.ID, "the organization with a run running went before the one with none")
	})
}

// TestSamplingPicksTheSameTracesEveryTime: a run at a rate scores the same share of traces whenever it runs.
func TestSamplingPicksTheSameTracesEveryTime(t *testing.T) {
	picked := 0
	for n := range 10_000 {
		id := traceID(n)
		if sampled(id, 0.25) {
			picked++
		}
		assert.Equal(t, sampled(id, 0.25), sampled(id, 0.25))
		assert.True(t, sampled(id, 1))
	}
	assert.InDelta(t, 2500, picked, 200)
}

// TestAtMostTwoPastRunsScoreAtOnce: while 2 past monitors' runs score, the worker takes a future monitor's run and not
// a third past one, so future monitors keep slots.
func TestAtMostTwoPastRunsScoreAtOnce(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		s := newScoring(t, db)
		now := dbx.Now()
		var past []string
		for i := range 3 {
			m := addMonitor(t, db, uuid.NewString(), monitorPast, nil, now)
			s.addTrace(m, i, now.Add(-2*time.Hour))
			past = append(past, addRunOver(t, db, m, now.Add(-3*time.Hour), now.Add(-time.Hour)))
		}
		f := addMonitor(t, db, uuid.NewString(), monitorFuture, at(now.Add(time.Hour)), now)
		s.addTrace(f, 3, now.Add(-2*time.Hour))
		future := addRunOver(t, db, f, now.Add(-3*time.Hour), now.Add(-time.Hour))

		for i := range 3 {
			require.NotNil(t, s.ask(t, "runner-1", 10*time.Second), "a batch of run %d", i)
		}
		assert.Nil(t, s.ask(t, "runner-1", time.Second), "no third past monitor's run is taken")
		var states []string
		for _, id := range past {
			states = append(states, runNow(t, db, id).State)
		}
		assert.Equal(t, []string{runRunning, runRunning, runPending}, states)
		assert.Equal(t, runRunning, runNow(t, db, future).State, "the future monitor's run is taken")
	})
}
