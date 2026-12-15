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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// randomToken is a runner token or judge key made when the test runs: 32 random bytes in hex.
func randomToken() string { return randomHex() + randomHex() }

// fakeSink is a collector that keeps the score spans it accepted; it refuses the first refuse sends, or every send
// when refuse is below zero.
type fakeSink struct {
	mu     sync.Mutex
	refuse int
	sends  int
	spans  []store.ScoreSpan
	scopes []store.Scope
	// into, when set, stores each accepted score span as the collector would.
	into *memory.Store
}

func (f *fakeSink) Send(_ context.Context, sc store.Scope, spans []store.ScoreSpan) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sends++
	if f.refuse != 0 {
		if f.refuse > 0 {
			f.refuse--
		}
		return errors.New("the collector answered 503 to the score spans")
	}
	for _, s := range spans {
		f.spans = append(f.spans, s)
		f.scopes = append(f.scopes, sc)
		if f.into != nil {
			f.into.AddSpans(sc, s.TraceID, s.Details())
		}
	}
	return nil
}

// accepted are the score spans the sink accepted.
func (f *fakeSink) accepted() []store.ScoreSpan {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]store.ScoreSpan{}, f.spans...)
}

// scoring is a run worker with its runner port, a trace store in memory and a fake collector.
type scoring struct {
	db       *gorm.DB
	settings *testSettings
	traces   *memory.Store
	sink     *fakeSink
	runners  *Runners
	worker   *RunWorker
	clock    *testClock
	port     *httptest.Server
	token    string
	logs     *lockedBuffer
	// reported counts the times the worker asked for the run reports to be sent.
	reported int
	mu       sync.Mutex
}

// newScoring starts a run worker on db; its runners' leases run on a clock the test moves.
func newScoring(t *testing.T, db *gorm.DB) *scoring {
	t.Helper()
	s := &scoring{
		db: db, settings: newTestSettings(t, db), traces: memory.New(), sink: &fakeSink{}, clock: &testClock{t: dbx.Now()},
		token: randomToken(), logs: &lockedBuffer{},
	}
	s.sink.into = s.traces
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
	s.worker, err = NewRunWorker(db, s.settings.Settings, s.traces, s.sink, s.runners, report, func() bool { return false },
		WorkerSettings{BatchTraces: 2, BatchBytes: DefaultRunnerBatchBytes}, log)
	require.NoError(t, err)
	s.worker.idle = 20 * time.Millisecond
	s.worker.sendWaits = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond}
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
			if ev.Level == store.LevelTrace {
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
			require.Equal(t, http.StatusOK, s.answer(t, j.ID, scoreAll(j)))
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
		ID: uuid.NewString(), OrgID: org, Identifier: shortID, Kind: "code", Level: store.LevelLLM, Source: "def short(call): ...",
	}).Error)
	return []obsproto.MonitorEvaluator{speed[0], {Identifier: shortID, DisplayName: "Short"}}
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
// back as a score span under the span it scores (the trace's first span for a trace's own score), starting and ending
// when that span started, in the score scope, with the monitor, run, evaluator, level, label and time; a skipped
// score has no value and a reason; the run ends as done with totals that equal a count by hand per evaluator, span
// label and hour; and its report is asked to be sent.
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

	spans := s.sink.accepted()
	type key struct{ evaluator, trace, span string }
	got := map[key]store.ScoreSpan{}
	ids := map[string]bool{}
	for i, sp := range spans {
		got[key{sp.Evaluator, sp.TraceID, sp.SpanID}] = sp
		assert.False(t, ids[sp.ID], "two score spans share an ID")
		ids[sp.ID] = true
		assert.Regexp(t, `^[0-9a-f]{16}$`, sp.ID)
		assert.Equal(t, store.Scope{OrgID: m.OrgID, ProjectID: m.ProjectID, AgentID: m.AgentID}, s.sink.scopes[i])
		assert.Equal(t, m.ID, sp.MonitorID)
		assert.Equal(t, runID, sp.RunID)
		assert.WithinDuration(t, dbx.Now(), sp.ScoredAt, time.Minute)
		d := sp.Details()
		assert.Equal(t, store.ScoreScope, d.ScopeName)
		assert.True(t, d.StartTime.Equal(d.EndTime), "a score span has a duration")
		assert.Equal(t, sp.ParentSpanID, d.ParentSpanID)
	}
	// 4 trace scores, and a score for each of the 5 LLM spans.
	require.Len(t, got, 9, "score spans: %+v", spans)
	for n, minute := range []int{5, 20, 40, 70} {
		sp, ok := got[key{"Speed", traceID(n), ""}]
		require.True(t, ok, "trace %d has no Speed score", n)
		assert.Equal(t, spanID(n, 0), sp.ParentSpanID, "a trace's own score sits under its first span")
		assert.True(t, sp.At.Equal(h10.Add(time.Duration(minute)*time.Minute)), "a trace's own score starts when its first span did")
		attrs := sp.Attributes()
		assert.Equal(t, "Speed", attrs[store.AttrScoreEvaluator])
		assert.Equal(t, "0.5", attrs[store.AttrScoreValue])
		assert.Equal(t, "half", attrs[store.AttrScoreExplanation])
		assert.Equal(t, store.LevelTrace, attrs[store.AttrScoreLevel])
		assert.Equal(t, m.ID, attrs[store.AttrScoreMonitor])
		assert.Equal(t, runID, attrs[store.AttrScoreRun])
		assert.NotContains(t, attrs, store.AttrScoreSpanLabel)
	}
	first := got[key{"Short", traceID(0), spanID(0, 1)}]
	assert.Equal(t, spanID(0, 1), first.ParentSpanID, "a span's score sits under the span")
	assert.True(t, first.At.Equal(h10.Add(5*time.Minute+time.Second)), "a span's score starts when the span did")
	assert.Equal(t, "gpt-4o", first.Attributes()[store.AttrScoreSpanLabel])
	assert.Equal(t, store.LevelLLM, first.Attributes()[store.AttrScoreLevel])
	assert.Equal(t, "1", first.Attributes()[store.AttrScoreValue])
	skipped := got[key{"Short", traceID(2), spanID(2, 1)}]
	assert.Nil(t, skipped.Value, "a skipped score has a value")
	assert.NotContains(t, skipped.Attributes(), store.AttrScoreValue)
	assert.Equal(t, "nothing to judge", skipped.Attributes()[store.AttrScoreSkipReason])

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
		have[total{row.DisplayName, row.SpanLabel, row.Hour.UTC().Hour()}] = c
		assert.Equal(t, m.OrgID, row.OrgID)
	}
	assert.Equal(t, map[total]counts{
		{"Speed", "", 10}:       {total: 3, mean: 0.5},
		{"Speed", "", 11}:       {total: 1, mean: 0.5},
		{"Short", "gpt-4o", 10}: {total: 3, skipped: 1, mean: 0.75},
		{"Short", "claude", 10}: {total: 1, mean: 0},
		{"Short", "gpt-4o", 11}: {total: 1, mean: 0.25},
	}, have)
	s.mu.Lock()
	assert.Positive(t, s.reported, "the worker did not ask for the run's report to be sent")
	s.mu.Unlock()
	assert.Nil(t, s.ask(t, "runner-1", 0), "a batch was left after the run ended")
}

// TestRunIsScoredWhileAmpAPIIsDownAndItsReportWaits: with no channel to amp-api a run is scored to its end, and its
// report, made from the same totals, is sent once the channel is back.
func TestRunIsScoredWhileAmpAPIIsDownAndItsReportWaits(t *testing.T) {
	db := planeDB(t)
	s := newScoring(t, db)
	m := monitorWith(t, db)
	s.addTrace(m, 0, testNow, llmSpan(0, 1, testNow.Add(time.Second), "gpt-4o", 0.5))
	runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))
	down := true
	var sent []obsproto.RunReport
	reports := NewRunReports(db, func(_, _ string, body any) error {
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
	assert.Len(t, s.sink.accepted(), 2, "the scores did not reach the collector while amp-api was down")

	down = false
	require.NoError(t, reports.Send(context.Background()))
	require.Len(t, sent, 1)
	half := 0.5
	assert.Equal(t, []obsproto.RunTotal{
		{Evaluator: "Short", Identifier: shortID, Level: store.LevelLLM, Total: 1, Mean: &half},
		{Evaluator: "Speed", Identifier: "latency_performance", Level: store.LevelTrace, Total: 1, Mean: &half},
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
	assert.Empty(t, s.sink.accepted(), "a late runner's result was counted")
	require.Equal(t, http.StatusOK, s.answer(t, again.ID, scoreAll(again)))

	run := s.work(t, "runner-2", runID)
	require.Equal(t, runSuccess, run.State, deref(run.Error))
	assert.Len(t, s.sink.accepted(), 2, "a score was sent twice")
	totals, err := runTotals(db, []string{runID})
	require.NoError(t, err)
	for _, e := range byEvaluator(totals[runID]) {
		assert.Equal(t, 1, e.Total, "%s was counted twice", e.DisplayName)
	}
	assert.Contains(t, s.logs.String(), "stopped renewing")
}

// TestBatchNoRunnerFinishesFailsAfterThreeTries: a batch handed out three times and never answered fails, and the run
// ends as failed saying so.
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
	assert.Empty(t, s.sink.accepted())
}

// TestCollectorRefusingScoreSpansFailsTheRunAfterItsTries: while the collector refuses a batch's score spans they are
// sent again; once it accepts, the run goes on and each score is kept once. If it never does, the run ends as failed
// saying so, with nothing counted as scored and no batch left for a runner.
func TestCollectorRefusingScoreSpansFailsTheRunAfterItsTries(t *testing.T) {
	t.Run("accepted on a later try", func(t *testing.T) {
		db := planeDB(t)
		s := newScoring(t, db)
		s.sink.refuse = 2
		m := monitorWith(t, db)
		s.addTrace(m, 0, testNow, llmSpan(0, 1, testNow.Add(time.Second), "gpt-4o", 1.0))
		run := s.work(t, "runner-1", addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour)))
		require.Equal(t, runSuccess, run.State, deref(run.Error))
		assert.Equal(t, 3, s.sink.sends)
		assert.Len(t, s.sink.accepted(), 2)
	})
	t.Run("never accepted", func(t *testing.T) {
		db := planeDB(t)
		s := newScoring(t, db)
		s.sink.refuse = -1
		m := monitorWith(t, db)
		for n := range 5 {
			s.addTrace(m, n, testNow.Add(time.Duration(n)*time.Minute))
		}
		runID := addRunOver(t, db, m, testNow.Add(-time.Hour), testNow.Add(time.Hour))
		run := s.work(t, "runner-1", runID)
		require.Equal(t, runFailed, run.State)
		assert.Contains(t, deref(run.Error), errScoreSink.Error())
		assert.Equal(t, 1+len(s.worker.sendWaits), s.sink.sends, "the batch's score spans were not sent again")
		totals, err := runTotals(db, []string{runID})
		require.NoError(t, err)
		for _, e := range byEvaluator(totals[runID]) {
			assert.Nil(t, e.Mean, "%s has a mean though the collector took no score", e.DisplayName)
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
	core := querytest.NewSigner(t, "k1")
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
		Evaluators: []obsproto.Evaluator{{ID: uuid.NewString(), OrgID: org, Identifier: "polite", Kind: kindLLMJudge, Level: store.LevelTrace, Source: "Is it polite?"}},
		Judges:     []obsproto.JudgeConnection{{OrgID: org, BaseURL: "http://ai-gateway.invalid/openai/v1", Model: "judge-model", APIKey: judgeKey}},
	}))
	m := addMonitor(t, db, org, monitorFuture, at(dbx.Now().Add(time.Hour)), dbx.Now())
	m.Evaluators = []obsproto.MonitorEvaluator{{Identifier: "polite", DisplayName: "Polite"}}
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
	j = s.ask(t, "runner-1", 10*time.Second)
	require.NotNil(t, j)
	status, _ := s.call(t, s.token, "/runner/v1/jobs/"+j.ID+"/result", map[string]any{"error": "the scorer failed with " + judgeKey})
	require.Equal(t, http.StatusOK, status)
	run := s.work(t, "runner-1", runID)
	require.Equal(t, runSuccess, run.State)
	assert.Contains(t, deref(run.Error), judgeKeyMark)
	assert.NotContains(t, deref(run.Error), judgeKey)
	spans := s.sink.accepted()
	require.Len(t, spans, 2)
	for _, sp := range spans {
		for _, text := range sp.Attributes() {
			assert.NotContains(t, text, judgeKey)
		}
	}
	logs := s.logs.String()
	assert.Contains(t, logs, "a batch of a run failed")
	assert.NotContains(t, logs, judgeKey, "the judge key was logged")
	assert.NotContains(t, logs, s.token, "the runner token was logged")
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
	for _, path := range []string{"/traces" + ids, "/traces/export" + ids, "/monitors/" + m.ID + "/runs" + ids, "/healthz", obsproto.PathKeys, "/"} {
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
	require.Eventually(t, func() bool { return len(s.sink.accepted()) == 3 }, 10*time.Second, 10*time.Millisecond)
	before := s.sink.accepted()
	for what, id := range map[string]string{"never handed out": newJobID(), "ended": ended.ID, "lease ran out": expired.ID} {
		assert.Equal(t, http.StatusConflict, s.renew(t, id), "renewing a job that %s", what)
		assert.Equal(t, http.StatusConflict, s.answer(t, id, forged), "the result of a job that %s", what)
	}
	assert.Equal(t, before, s.sink.accepted(), "a job not on lease changed the scores")

	run := s.work(t, "runner-2", runID)
	require.Equal(t, runSuccess, run.State, deref(run.Error))
	totals, err := runTotals(db, []string{runID})
	require.NoError(t, err)
	for _, e := range byEvaluator(totals[runID]) {
		if e.DisplayName == "Speed" {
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
// a score from 0 to 1; a long explanation is cut; an evaluator that failed whole counts each trace as failed.
func TestRunnerAnswersAreChecked(t *testing.T) {
	rw := &runWork{
		run: runRow{ID: "run-id", MonitorID: "monitor-id"}, key: "judge-key-of-the-test",
		evaluators: []runEvaluator{{Name: "Speed", Level: store.LevelTrace}, {Name: "Short", Level: store.LevelLLM}, {Name: "Whole", Level: store.LevelTrace}},
	}
	group := []sentTrace{
		{id: traceID(0), start: testNow, first: spanID(0, 0), spans: map[string]time.Time{spanID(0, 0): testNow, spanID(0, 1): testNow.Add(time.Second)}},
		{id: traceID(1), start: testNow, first: spanID(1, 0), spans: map[string]time.Time{spanID(1, 0): testNow}},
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
			row(map[string]any{"evaluator": "Short", "level": "llm", "traceId": traceID(0), "spanId": spanID(0, 1), "spanLabel": strings.Repeat("m", maxSpanLabel+1), "score": 0}),
		},
		Errors: []json.RawMessage{row(map[string]any{"evaluator": "Whole", "error": "boom with judge-key-of-the-test"})},
	}
	spans, tally := check(rw, group, ans, testNow, slog.New(slog.DiscardHandler))
	assert.Equal(t, 8, tally.dropped)
	require.Len(t, spans, 4)
	assert.Equal(t, 0.75, *spans[0].Value)
	assert.Equal(t, maxScoreText+len(" [truncated 50 characters]"), len([]rune(spans[0].Explanation)))
	assert.True(t, strings.HasSuffix(spans[1].SpanLabel, "[truncated 1 characters]"))
	for _, sp := range spans[2:] {
		assert.Equal(t, "Whole", sp.Evaluator)
		assert.Nil(t, sp.Value)
		assert.Equal(t, "error: boom with "+judgeKeyMark, sp.SkipReason)
	}
	hour := testNow.Truncate(time.Hour)
	// The trace whose only Speed rows were dropped got nothing back: it counts as failed.
	assert.Equal(t, evalCount{scored: 1, failed: 1, sum: 0.75}, *tally.counts[tallyKey{"Speed", "", hour}])
	assert.Equal(t, evalCount{failed: 2}, *tally.counts[tallyKey{"Whole", "", hour}])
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
	assert.Empty(t, s.sink.accepted())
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
	assert.Len(t, s.sink.accepted(), 2)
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
	// Made so long ago that its scoring stops in 3 seconds.
	run := runRow{
		ID: uuid.NewString(), OrgID: m.OrgID, MonitorID: m.ID, TraceStart: testNow.Add(-time.Hour), TraceEnd: testNow.Add(time.Hour),
		Evaluators: m.Evaluators, State: runPending, CreatedAt: dbx.Now().Add(reportMargin - runDeadline + 3*time.Second),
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
	assert.NotEmpty(t, s.sink.accepted(), "the first batch's scores were not sent")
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
		first, err := q.claim(context.Background())
		require.NoError(t, err)
		require.NotNil(t, first)
		assert.Equal(t, busyRuns[0], first.ID, "with nothing running the oldest run goes first")
		second, err := q.claim(context.Background())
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
