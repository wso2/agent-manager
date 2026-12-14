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
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// testJudgeKey is the judge key the tests' leases carry.
const testJudgeKey = "sk-example-not-a-real-key"

// runStart is the start of the tests' run window.
var runStart = time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

// testRunLease is a run over botScope's first hour from runStart, with a
// trace-level judge and an LLM-level code evaluator.
func testRunLease() obsproto.RunLease {
	return obsproto.RunLease{
		ID: "run-1", OrgID: botScope.OrgID, ProjectID: botScope.ProjectID, AgentID: botScope.AgentID, MonitorID: "mon-1",
		TraceStart: runStart, TraceEnd: runStart.Add(time.Hour), SamplingRate: 1,
		Evaluators: []obsproto.RunEvaluator{
			{Name: "helpful", Identifier: "helpfulness", Builtin: true, Kind: "llm_judge", Level: store.LevelTrace, Config: map[string]any{}},
			{Name: "llm-cost", Identifier: "llm-cost", Kind: "code", Level: store.LevelLLM, Source: "def score(span): ...", Config: map[string]any{}},
		},
		Judge: &obsproto.JudgeConnection{BaseURL: "http://llm:8080/v1", Model: "openai/gpt-4o-mini", APIKey: testJudgeKey},
	}
}

// runQueue is the core's run queue as the worker sees it: it leases runs in
// order, a run again once its lease ends, up to MaxRunAttempts times, and
// takes extensions and reports only under the live lease.
type runQueue struct {
	mu         sync.Mutex
	leaseFor   time.Duration
	runs       []*queuedRun
	reports    []obsproto.RunReport
	extensions int
	// refuseExtensions answers every extension 409.
	refuseExtensions bool
	// failExtensions answers every extension 503; failReports answers that many reports 503.
	failExtensions bool
	failReports    int
}

type queuedRun struct {
	lease    obsproto.RunLease
	attempts int
	leaseID  string
	expires  time.Time
	done     bool
}

func newRunQueue(f *fakeCore, leases ...obsproto.RunLease) *runQueue {
	q := &runQueue{leaseFor: 2 * time.Minute}
	for _, l := range leases {
		q.runs = append(q.runs, &queuedRun{lease: l})
	}
	f.mu.Lock()
	f.runs = q
	f.mu.Unlock()
	return q
}

func (q *runQueue) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	held := func(id, lease string) *queuedRun {
		for _, run := range q.runs {
			if run.lease.ID == id && run.leaseID == lease && !run.done && now.Before(run.expires) {
				return run
			}
		}
		return nil
	}
	switch r.URL.Path {
	case obsproto.PathRunsLease:
		var req obsproto.RunLeaseRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.RunID != "" {
			if q.failExtensions {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			run := held(req.RunID, req.LeaseID)
			if run == nil || q.refuseExtensions {
				w.WriteHeader(http.StatusConflict)
				return
			}
			q.extensions++
			run.expires = now.Add(q.leaseFor)
			_ = json.NewEncoder(w).Encode(obsproto.RunLeaseExtension{ID: run.lease.ID, LeaseID: run.leaseID, LeaseExpires: run.expires})
			return
		}
		for _, run := range q.runs {
			if run.done || now.Before(run.expires) || run.attempts >= obsproto.MaxRunAttempts {
				continue
			}
			run.attempts++
			run.leaseID = fmt.Sprintf("lease-%d", run.attempts)
			run.expires = now.Add(q.leaseFor)
			l := run.lease
			l.Attempt, l.LeaseID, l.LeaseExpires = run.attempts, run.leaseID, run.expires
			if l.Deadline.IsZero() {
				l.Deadline = now.Add(30 * time.Minute)
			}
			_ = json.NewEncoder(w).Encode(obsproto.RunLeaseResponse{Run: &l})
			return
		}
		_ = json.NewEncoder(w).Encode(obsproto.RunLeaseResponse{})
	case obsproto.PathRunsReport:
		if q.failReports > 0 {
			q.failReports--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var rep obsproto.RunReport
		_ = json.NewDecoder(r.Body).Decode(&rep)
		run := held(rep.RunID, rep.LeaseID)
		if run == nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		run.done = true
		q.reports = append(q.reports, rep)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func (q *runQueue) state() ([]obsproto.RunReport, int, int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	attempts := 0
	for _, run := range q.runs {
		attempts += run.attempts
	}
	return slices.Clone(q.reports), attempts, q.extensions
}

// batchSent is a batch as the fake runner got it.
type batchSent struct {
	Evaluators []obsproto.RunEvaluator `json:"evaluators"`
	Judge      *struct {
		BaseURL string `json:"baseUrl"`
		Model   string `json:"model"`
		APIKey  string `json:"apiKey"`
	} `json:"judge"`
	Traces []FullTrace `json:"traces"`
	// auth is the request's Authorization header.
	auth string
}

// fakeRunner is an evaluation runner whose answers the test picks.
type fakeRunner struct {
	srv *httptest.Server

	mu      sync.Mutex
	batches []batchSent
	// answer answers the nth batch, from 1; nil answers honestly.
	answer func(n int, b batchSent, w http.ResponseWriter, r *http.Request)
}

func newFakeRunner(t *testing.T) *fakeRunner {
	t.Helper()
	fr := &fakeRunner{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","customCode":"on"}`))
	})
	mux.HandleFunc("POST /v1/score", func(w http.ResponseWriter, r *http.Request) {
		var b batchSent
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		b.auth = r.Header.Get("Authorization")
		fr.mu.Lock()
		fr.batches = append(fr.batches, b)
		n, answer := len(fr.batches), fr.answer
		fr.mu.Unlock()
		if answer == nil {
			writeAnswer(w, honest(b), nil)
			return
		}
		answer(n, b, w, r)
	})
	fr.srv = httptest.NewServer(mux)
	t.Cleanup(fr.srv.Close)
	return fr
}

func (fr *fakeRunner) sent() []batchSent {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	return slices.Clone(fr.batches)
}

// sentIDs are the trace IDs the runner got, in order.
func (fr *fakeRunner) sentIDs() []string {
	var ids []string
	for _, b := range fr.sent() {
		for _, tr := range b.Traces {
			ids = append(ids, tr.TraceID)
		}
	}
	return ids
}

// honest scores every trace 0.8 for a trace evaluator and every llm span 0.4
// for an LLM evaluator, as a runner keeping to its contract does.
func honest(b batchSent) []map[string]any {
	rows := []map[string]any{}
	for _, tr := range b.Traces {
		for _, ev := range b.Evaluators {
			if ev.Level == store.LevelTrace {
				rows = append(rows, map[string]any{
					"evaluator": ev.Name, "level": ev.Level, "traceId": tr.TraceID, "score": 0.8, "explanation": "good",
				})
				continue
			}
			for _, sp := range tr.Spans {
				if strings.HasPrefix(sp.SpanID, "llm") {
					rows = append(rows, map[string]any{
						"evaluator": ev.Name, "level": ev.Level, "traceId": tr.TraceID, "spanId": sp.SpanID,
						"spanLabel": "gpt-4o-mini", "score": 0.4, "explanation": "cheap",
					})
				}
			}
		}
	}
	return rows
}

// writeAnswer writes a 200 answer with rows, then any raw rows as given.
func writeAnswer(w http.ResponseWriter, rows []map[string]any, raw []string, errs ...map[string]string) {
	parts := make([]string, 0, len(rows)+len(raw))
	for _, row := range rows {
		b, _ := json.Marshal(row)
		parts = append(parts, string(b))
	}
	parts = append(parts, raw...)
	if errs == nil {
		errs = []map[string]string{}
	}
	e, _ := json.Marshal(errs)
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"scores":[%s],"errors":%s}`, strings.Join(parts, ","), e)
}

// addRunTrace stores trace id at start under s, with an agent span and an llm span.
func addRunTrace(m *memory.Store, s store.Scope, id string, start time.Time) {
	m.Add(s, store.Trace{TraceID: id, StartTime: start},
		store.SpanDetails{SpanID: "agent-" + id, SpanName: "invoke_agent bot", StartTime: start, EndTime: start.Add(time.Second)},
		store.SpanDetails{
			SpanID: "llm-" + id, ParentSpanID: "agent-" + id, SpanName: "chat gpt-4o-mini", StartTime: start, EndTime: start.Add(time.Second),
			Attributes: map[string]any{"gen_ai.request.model": "gpt-4o-mini"},
		})
}

// newTestRunWorker is a run worker on a connected session to f, sending to
// runner, with short waits; its logs go to the returned buffer.
func newTestRunWorker(t *testing.T, s *Session, traces store.TraceStore, runner string) (*RunWorker, *syncBuffer) {
	t.Helper()
	if err := s.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	w, err := NewRunWorker(s, traces, RunnerSettings{
		URL: runner, BatchTraces: DefaultRunnerBatchTraces, BatchBytes: DefaultRunnerBatchBytes, Timeout: 10 * time.Second,
	}, slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	w.idle, w.keepEvery = 10*time.Millisecond, 20*time.Millisecond
	w.downWaits, w.reportWaits = []time.Duration{time.Millisecond, time.Millisecond}, []time.Duration{time.Millisecond}
	return w, logs
}

// syncBuffer is a log buffer the worker's goroutines may write together.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// runScores are a run's stored scores in botScope.
func runScores(t *testing.T, m *memory.Store, runID string) []store.Score {
	t.Helper()
	page, err := m.RunScores(context.Background(), botScope, "mon-1", runID, store.ScorePageQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return page.Scores
}

// totalsOf are a report's totals by evaluator.
func totalsOf(rep obsproto.RunReport) map[string]string {
	out := map[string]string{}
	for _, t := range rep.Totals {
		mean := "null"
		if t.Mean != nil {
			mean = fmt.Sprintf("%.2f", *t.Mean)
		}
		out[t.Evaluator] = fmt.Sprintf("total=%d skipped=%d failed=%d mean=%s", t.Total, t.Skipped, t.Failed, mean)
	}
	return out
}

// onlyReport is the queue's one report.
func onlyReport(t *testing.T, q *runQueue) obsproto.RunReport {
	t.Helper()
	reports, _, _ := q.state()
	if len(reports) != 1 {
		t.Fatalf("reports = %+v, want one", reports)
	}
	return reports[0]
}

// TestRunScoresAndReports: a run ends success with the runner's scores
// stored under the lease's monitor and run, and the right totals reported.
// The runner gets the lease's evaluators and judge, and no token.
func TestRunScoresAndReports(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	for i := range 3 {
		addRunTrace(traces, botScope, fmt.Sprintf("t%d", i), runStart.Add(time.Duration(i)*time.Minute))
	}
	q := newRunQueue(f, testRunLease())
	runner := newFakeRunner(t)
	w, logs := newTestRunWorker(t, s, traces, runner.srv.URL)

	if !w.once(context.Background()) {
		t.Fatal("the run was not reported")
	}
	rep := onlyReport(t, q)
	if rep.State != obsproto.RunSuccess || rep.Error != "" || rep.RunID != "run-1" || rep.LeaseID != "lease-1" {
		t.Errorf("report = %+v, want success under lease-1 with no error", rep)
	}
	want := map[string]string{
		"helpful":  "total=3 skipped=0 failed=0 mean=0.80",
		"llm-cost": "total=3 skipped=0 failed=0 mean=0.40",
	}
	if got := totalsOf(rep); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("totals = %v, want %v", got, want)
	}
	scores := runScores(t, traces, "run-1")
	if len(scores) != 6 {
		t.Fatalf("stored %d scores, want 6: %+v", len(scores), scores)
	}
	for _, sc := range scores {
		start := runStart.Add(time.Duration(sc.TraceID[1]-'0') * time.Minute)
		ok := sc.MonitorID == "mon-1" && sc.RunID == "run-1" && sc.TraceStart.Equal(start) && sc.Value != nil
		switch sc.Evaluator {
		case "helpful":
			ok = ok && sc.Level == store.LevelTrace && sc.SpanID == "" && *sc.Value == 0.8 && sc.Explanation == "good"
		case "llm-cost":
			ok = ok && sc.Level == store.LevelLLM && sc.SpanID == "llm-"+sc.TraceID && sc.SpanLabel == "gpt-4o-mini" && *sc.Value == 0.4
		default:
			ok = false
		}
		if !ok {
			t.Errorf("stored score = %+v", sc)
		}
	}
	sent := runner.sent()
	if len(sent) != 1 || len(sent[0].Traces) != 3 || sent[0].auth != "" {
		t.Fatalf("batches = %+v, want one of three traces with no Authorization", sent)
	}
	if got, want := fmt.Sprint(sent[0].Evaluators), fmt.Sprint(testRunLease().Evaluators); got != want {
		t.Errorf("evaluators sent = %s, want the lease's %s", got, want)
	}
	if j := sent[0].Judge; j == nil || j.APIKey != testJudgeKey || j.Model != "openai/gpt-4o-mini" || j.BaseURL != "http://llm:8080/v1" {
		t.Errorf("judge sent = %+v, want the lease's", j)
	}
	if len(sent[0].Traces[0].Spans) != 2 {
		t.Errorf("trace sent with %d spans, want 2", len(sent[0].Traces[0].Spans))
	}
	if _, _, ext := q.state(); ext < 1 {
		t.Error("the lease was not renewed before the scores were written")
	}
	if strings.Contains(logs.String(), testJudgeKey) {
		t.Errorf("the worker logged the judge key:\n%s", logs.String())
	}
}

// TestRunSendsOnlyTheLeasesTraces: only traces of the lease's organization,
// project, agent and window go to the runner, and a sampling rate picks the
// same traces every time.
func TestRunSendsOnlyTheLeasesTraces(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	addRunTrace(traces, botScope, "in-1", runStart)
	addRunTrace(traces, botScope, "in-2", runStart.Add(59*time.Minute))
	other := func(change func(*store.Scope)) store.Scope {
		sc := botScope
		change(&sc)
		return sc
	}
	addRunTrace(traces, other(func(s *store.Scope) { s.OrgID = "other-org" }), "other-org", runStart.Add(time.Minute))
	addRunTrace(traces, other(func(s *store.Scope) { s.ProjectID = "other-project" }), "other-project", runStart.Add(time.Minute))
	addRunTrace(traces, other(func(s *store.Scope) { s.AgentID = "other-agent" }), "other-agent", runStart.Add(time.Minute))
	addRunTrace(traces, botScope, "before", runStart.Add(-time.Minute))
	addRunTrace(traces, botScope, "after", runStart.Add(61*time.Minute))
	q := newRunQueue(f, testRunLease())
	runner := newFakeRunner(t)
	w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
	if !w.once(context.Background()) {
		t.Fatal("the run was not reported")
	}
	if got := runner.sentIDs(); !slices.Equal(got, []string{"in-1", "in-2"}) {
		t.Errorf("traces sent = %v, want only in-1 and in-2", got)
	}
	_ = onlyReport(t, q)

	// Half of 60 traces, the same half on a second run.
	sampledStore := memory.New()
	var want []string
	for i := range 60 {
		id := fmt.Sprintf("s%02d", i)
		addRunTrace(sampledStore, botScope, id, runStart.Add(time.Duration(i)*time.Second))
		if sampled(id, 0.5) {
			want = append(want, id)
		}
	}
	if len(want) < 15 || len(want) > 45 {
		t.Fatalf("a rate of 0.5 picked %d of 60 traces", len(want))
	}
	for run := range 2 {
		lease := testRunLease()
		lease.ID, lease.SamplingRate = fmt.Sprintf("sampled-%d", run), 0.5
		newRunQueue(f, lease)
		runner := newFakeRunner(t)
		w, _ := newTestRunWorker(t, s, sampledStore, runner.srv.URL)
		if !w.once(context.Background()) {
			t.Fatal("the sampled run was not reported")
		}
		if got := runner.sentIDs(); !slices.Equal(got, want) {
			t.Errorf("run %d sent %v, want %v", run, got, want)
		}
	}
}

// TestRunDropsScoresThatFailTheChecks: a score for a trace not in the batch,
// a span not in the trace, an evaluator not in the run, or a value of 7.5,
// NaN or a string is dropped and counted; the rest are stored under the
// lease's monitor and run, whatever the runner says they are.
func TestRunDropsScoresThatFailTheChecks(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	addRunTrace(traces, botScope, "t1", runStart)
	addRunTrace(traces, botScope, "t2", runStart.Add(time.Minute))
	addRunTrace(traces, botScope, "not-sent", runStart.Add(2*time.Hour))
	q := newRunQueue(f, testRunLease())
	runner := newFakeRunner(t)
	runner.answer = func(_ int, _ batchSent, w http.ResponseWriter, _ *http.Request) {
		writeAnswer(w, []map[string]any{
			// A lying runner's own org, monitor and run are not used.
			{"evaluator": "helpful", "level": "trace", "traceId": "t2", "score": 0.8, "orgId": "other-org", "monitorId": "other", "runId": "other"},
			{"evaluator": "llm-cost", "level": "llm", "traceId": "t1", "spanId": "llm-t1", "score": 0.4},
			{"evaluator": "llm-cost", "level": "llm", "traceId": "t2", "spanId": "llm-t2", "score": 0.4},
			{"evaluator": "helpful", "level": "trace", "traceId": "not-sent", "score": 0.9},
			{"evaluator": "llm-cost", "level": "llm", "traceId": "t1", "spanId": "llm-t2", "score": 0.9},
			{"evaluator": "ghost", "level": "trace", "traceId": "t1", "score": 0.9},
			{"evaluator": "helpful", "level": "trace", "traceId": "t1", "score": 7.5},
			{"evaluator": "helpful", "level": "trace", "traceId": "t1", "score": "0.5"},
		}, []string{
			`{"evaluator":"helpful","level":"trace","traceId":"t1","score":NaN}`,
			`{"evaluator":"helpful","level":"trace","traceId":"t1","score":-Infinity,"explanation":"NaN in a string stays"}`,
		})
	}
	w, logs := newTestRunWorker(t, s, traces, runner.srv.URL)
	if !w.once(context.Background()) {
		t.Fatal("the run was not reported")
	}
	rep := onlyReport(t, q)
	want := map[string]string{
		"helpful":  "total=2 skipped=0 failed=1 mean=0.80",
		"llm-cost": "total=2 skipped=0 failed=0 mean=0.40",
	}
	if got := totalsOf(rep); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("totals = %v, want %v", got, want)
	}
	if rep.State != obsproto.RunSuccess || !strings.Contains(rep.Error, "7 results from the runner failed the checks and were dropped") ||
		!strings.Contains(rep.Error, `evaluator "helpful" failed on 1 of 2`) {
		t.Errorf("report = %+v, want success naming 7 dropped and helpful's failure", rep)
	}
	var got []string
	for _, sc := range runScores(t, traces, "run-1") {
		if sc.MonitorID != "mon-1" || sc.RunID != "run-1" {
			t.Errorf("score stored under monitor %q run %q, want the lease's", sc.MonitorID, sc.RunID)
		}
		got = append(got, sc.Evaluator+"/"+sc.TraceID+"/"+sc.SpanID)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"helpful/t2/", "llm-cost/t1/llm-t1", "llm-cost/t2/llm-t2"}) {
		t.Errorf("stored = %v, want only the three good scores", got)
	}
	otherOrg := store.Scope{OrgID: "other-org", ProjectID: botScope.ProjectID, AgentID: botScope.AgentID}
	if s, _ := traces.TraceScores(context.Background(), otherOrg, []string{"t1", "t2"}); len(s) != 0 {
		t.Errorf("scores stored in another organization: %+v", s)
	}
	if strings.Contains(logs.String(), testJudgeKey) {
		t.Error("the worker logged the judge key")
	}
}

// TestRunCutsTheRunnersText: a long explanation, skip reason or error is
// cut with a note, the judge key in any text is replaced, and an error is
// stored as a skip that says so.
func TestRunCutsTheRunnersText(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	addRunTrace(traces, botScope, "t1", runStart)
	addRunTrace(traces, botScope, "t2", runStart.Add(time.Minute))
	addRunTrace(traces, botScope, "t3", runStart.Add(2*time.Minute))
	q := newRunQueue(f, testRunLease())
	runner := newFakeRunner(t)
	long := "the key " + testJudgeKey + " " + strings.Repeat("é", 20_000)
	runner.answer = func(_ int, _ batchSent, w http.ResponseWriter, _ *http.Request) {
		writeAnswer(w, []map[string]any{
			{"evaluator": "helpful", "level": "trace", "traceId": "t1", "score": 1, "explanation": long},
			{"evaluator": "helpful", "level": "trace", "traceId": "t2", "skipReason": "no output " + testJudgeKey},
			{"evaluator": "helpful", "level": "trace", "traceId": "t3", "error": long},
			{"evaluator": "llm-cost", "level": "llm", "traceId": "t1", "spanId": "llm-t1", "spanLabel": strings.Repeat("m", 1000), "score": 0},
		}, nil)
	}
	w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
	if !w.once(context.Background()) {
		t.Fatal("the run was not reported")
	}
	rep := onlyReport(t, q)
	want := map[string]string{
		"helpful":  "total=3 skipped=1 failed=1 mean=1.00",
		"llm-cost": "total=1 skipped=0 failed=0 mean=0.00",
	}
	if got := totalsOf(rep); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("totals = %v, want %v", got, want)
	}
	for _, sc := range runScores(t, traces, "run-1") {
		text := sc.Explanation + sc.SkipReason + sc.SpanLabel
		if strings.Contains(text, testJudgeKey) {
			t.Errorf("score %s/%s keeps the judge key", sc.Evaluator, sc.TraceID)
		}
		switch {
		case sc.Evaluator == "llm-cost":
			if utf8.RuneCountInString(sc.SpanLabel) > maxSpanLabel+40 || !strings.HasPrefix(sc.SpanLabel, "mmm") {
				t.Errorf("span label of %d characters, want it cut near %d", utf8.RuneCountInString(sc.SpanLabel), maxSpanLabel)
			}
		case sc.TraceID == "t1":
			n := utf8.RuneCountInString(sc.Explanation)
			if !strings.HasPrefix(sc.Explanation, "the key [judge key] ") || n > maxScoreText+40 ||
				!strings.HasSuffix(sc.Explanation, fmt.Sprintf("[truncated %d characters]", utf8.RuneCountInString(long)-len(testJudgeKey)+len(judgeKeyMark)-maxScoreText)) {
				t.Errorf("explanation of %d characters ends %q", n, sc.Explanation[len(sc.Explanation)-40:])
			}
		case sc.TraceID == "t2":
			if sc.SkipReason != "no output [judge key]" || sc.Value != nil {
				t.Errorf("skip = %q", sc.SkipReason)
			}
		case sc.TraceID == "t3":
			if !strings.HasPrefix(sc.SkipReason, "error: the key [judge key] ") || utf8.RuneCountInString(sc.SkipReason) > maxScoreText+50 {
				t.Errorf("error stored as %q...", sc.SkipReason[:40])
			}
		}
	}
}

// TestRunWhenTheRunnerIsDown: a run whose runner doesn't answer is left for
// its lease to end and leased again; the last attempt reports it failed,
// saying why.
func TestRunWhenTheRunnerIsDown(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	addRunTrace(traces, botScope, "t1", runStart)
	q := newRunQueue(f, testRunLease())
	q.leaseFor = 150 * time.Millisecond
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	w, _ := newTestRunWorker(t, s, traces, down.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if reports, _, _ := q.state(); len(reports) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no report within 10 seconds")
		}
	}
	cancel()
	reports, attempts, _ := q.state()
	if len(reports) != 1 || attempts != obsproto.MaxRunAttempts {
		t.Fatalf("%d reports after %d attempts, want one after %d", len(reports), attempts, obsproto.MaxRunAttempts)
	}
	rep := reports[0]
	if rep.State != obsproto.RunFailed || rep.LeaseID != "lease-3" || !strings.Contains(rep.Error, "the evaluation runner could not be reached") {
		t.Errorf("report = %+v, want the third lease failed with the reason", rep)
	}
	want := map[string]string{"helpful": "total=1 skipped=0 failed=1 mean=null", "llm-cost": "total=1 skipped=0 failed=1 mean=null"}
	if got := totalsOf(rep); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("totals = %v, want %v", got, want)
	}
}

// TestRunWaitsWhileTheRunnerIsBusy: a busy answer is waited out as
// Retry-After says, and the batch then scored.
func TestRunWaitsWhileTheRunnerIsBusy(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	addRunTrace(traces, botScope, "t1", runStart)
	q := newRunQueue(f, testRunLease())
	runner := newFakeRunner(t)
	runner.answer = func(n int, b batchSent, w http.ResponseWriter, _ *http.Request) {
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"busy"}`))
			return
		}
		writeAnswer(w, honest(b), nil)
	}
	w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
	start := time.Now()
	if !w.once(context.Background()) {
		t.Fatal("the run was not reported")
	}
	if waited := time.Since(start); waited < time.Second {
		t.Errorf("the worker came back after %s, want after Retry-After's second", waited)
	}
	if rep := onlyReport(t, q); rep.State != obsproto.RunSuccess || rep.Error != "" || len(runner.sent()) != 2 {
		t.Errorf("report = %+v after %d batches, want success after two", rep, len(runner.sent()))
	}
}

// TestRunStoppedMidRunIsRedone: a worker stopped mid-run reports nothing and
// stops extending, so the lease ends; the next lease redoes the run and the
// scores written before the stop are replaced, not doubled.
func TestRunStoppedMidRunIsRedone(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	for i := range 3 {
		addRunTrace(traces, botScope, fmt.Sprintf("t%d", i), runStart.Add(time.Duration(i)*time.Minute))
	}
	q := newRunQueue(f, testRunLease())
	q.leaseFor = 300 * time.Millisecond
	runner := newFakeRunner(t)
	blocked := make(chan struct{})
	runner.answer = func(n int, b batchSent, w http.ResponseWriter, r *http.Request) {
		if n == 2 {
			close(blocked)
			<-r.Context().Done()
			return
		}
		writeAnswer(w, honest(b), nil)
	}
	w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
	w.cfg.BatchTraces = 1
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { done <- w.once(ctx) }()
	<-blocked
	cancel()
	if <-done {
		t.Fatal("a stopped run was reported")
	}
	if got := len(runScores(t, traces, "run-1")); got != 2 {
		t.Fatalf("stored %d scores before the stop, want the first batch's 2", got)
	}
	_, _, before := q.state()
	time.Sleep(400 * time.Millisecond)
	if reports, _, after := q.state(); len(reports) != 0 || after != before {
		t.Fatalf("after the stop: %d reports and %d more extensions, want none", len(reports), after-before)
	}

	if !w.once(context.Background()) {
		t.Fatal("the redone run was not reported")
	}
	rep := onlyReport(t, q)
	want := map[string]string{"helpful": "total=3 skipped=0 failed=0 mean=0.80", "llm-cost": "total=3 skipped=0 failed=0 mean=0.40"}
	if got := totalsOf(rep); rep.LeaseID != "lease-2" || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("report = %+v, want lease-2 with %v", rep, want)
	}
	seen := map[string]int{}
	for _, sc := range runScores(t, traces, "run-1") {
		seen[sc.Evaluator+"/"+sc.TraceID+"/"+sc.SpanID]++
	}
	if len(seen) != 6 {
		t.Errorf("stored %v, want six scores", seen)
	}
	for k, n := range seen {
		if n != 1 {
			t.Errorf("%s stored %d times", k, n)
		}
	}
}

// TestRunReportsWhatFailed: one batch the runner refuses and one evaluator
// that fails don't stop the run; it reports success with what it has, and
// counts and says what failed.
func TestRunReportsWhatFailed(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	for i := range 3 {
		addRunTrace(traces, botScope, fmt.Sprintf("t%d", i), runStart.Add(time.Duration(i)*time.Minute))
	}
	q := newRunQueue(f, testRunLease())
	runner := newFakeRunner(t)
	runner.answer = func(n int, b batchSent, w http.ResponseWriter, _ *http.Request) {
		switch n {
		case 2:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"traces must be a list"}`))
		case 3:
			writeAnswer(w, nil, nil,
				map[string]string{"evaluator": "helpful", "error": "the evaluator could not be set up: " + testJudgeKey},
				map[string]string{"evaluator": "llm-cost", "error": "custom code is off"})
		default:
			rows := honest(b)
			rows = slices.DeleteFunc(rows, func(r map[string]any) bool { return r["evaluator"] == "llm-cost" })
			writeAnswer(w, rows, nil, map[string]string{"evaluator": "llm-cost", "error": "custom code is off"})
		}
	}
	w, logs := newTestRunWorker(t, s, traces, runner.srv.URL)
	w.cfg.BatchTraces = 1
	if !w.once(context.Background()) {
		t.Fatal("the run was not reported")
	}
	rep := onlyReport(t, q)
	want := map[string]string{"helpful": "total=3 skipped=0 failed=2 mean=0.80", "llm-cost": "total=3 skipped=0 failed=3 mean=null"}
	if got := totalsOf(rep); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("totals = %v, want %v", got, want)
	}
	for _, part := range []string{"1 of 3 batches failed (the runner refused a batch)", `evaluator "llm-cost" failed on 3 of 3`} {
		if rep.State != obsproto.RunSuccess || !strings.Contains(rep.Error, part) {
			t.Errorf("report = %+v, want success saying %q", rep, part)
		}
	}
	if strings.Contains(rep.Error, "traces must be a list") || strings.Contains(rep.Error, "custom code is off") {
		t.Errorf("the report carries the runner's text: %q", rep.Error)
	}
	var stored []string
	for _, sc := range runScores(t, traces, "run-1") {
		stored = append(stored, sc.Evaluator+"/"+sc.TraceID+"/"+sc.SkipReason)
	}
	slices.Sort(stored)
	wantStored := []string{"helpful/t0/", "helpful/t2/error: the evaluator could not be set up: [judge key]"}
	if !slices.Equal(stored, wantStored) {
		t.Errorf("stored %q, want %q", stored, wantStored)
	}
	if strings.Contains(logs.String(), testJudgeKey) {
		t.Error("the worker logged the judge key")
	}
}

// TestRunRefusesBadAnswers: an answer that is not the expected JSON, or is
// over the size limit, fails its batch only.
// A lying runner's answer of almost 30 MiB of tiny rows fails its batch at
// the batch's row bound, quickly and in little memory.
func TestRunReadsAHugeAnswerInLittleMemory(t *testing.T) {
	for name, row := range map[string]string{"numbers": "1", "objects": "{}"} {
		t.Run(name, func(t *testing.T) {
			f, s, _ := newFakeCore(t)
			traces := memory.New()
			for i := range DefaultRunnerBatchTraces {
				addRunTrace(traces, botScope, fmt.Sprintf("t%02d", i), runStart.Add(time.Duration(i)*time.Second))
			}
			q := newRunQueue(f, testRunLease())
			var b bytes.Buffer
			b.WriteString(`{"scores":[` + row)
			for b.Len() < 30<<20 {
				b.WriteString("," + row)
			}
			b.WriteString(`],"errors":[]}`)
			body := b.Bytes()
			runner := newFakeRunner(t)
			runner.answer = func(_ int, _ batchSent, w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }
			w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			start := time.Now()
			if !w.once(context.Background()) {
				t.Fatal("the run was not reported")
			}
			took := time.Since(start)
			runtime.ReadMemStats(&after)
			rep := onlyReport(t, q)
			if rep.State != obsproto.RunFailed || !strings.Contains(rep.Error, "had more results than the batch can have") {
				t.Errorf("report = %+v, want failed for too many results", rep)
			}
			if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 256<<20 || took > 5*time.Second {
				t.Errorf("reading the answer allocated %d MiB in %s, want under 256 MiB and 5 s", alloc>>20, took)
			}
		})
	}
}

// A runner slower than the batch timeout fails that batch only, and the run
// reports what the other batches scored.
func TestRunWhenTheRunnerIsSlow(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	for i := range 2 {
		addRunTrace(traces, botScope, fmt.Sprintf("t%d", i), runStart.Add(time.Duration(i)*time.Minute))
	}
	q := newRunQueue(f, testRunLease())
	runner := newFakeRunner(t)
	runner.answer = func(n int, b batchSent, w http.ResponseWriter, r *http.Request) {
		if n == 1 {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		writeAnswer(w, honest(b), nil)
	}
	w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
	w.cfg.BatchTraces, w.cfg.Timeout = 1, 200*time.Millisecond
	if !w.once(context.Background()) {
		t.Fatal("the run was not reported")
	}
	rep := onlyReport(t, q)
	if rep.State != obsproto.RunSuccess || !strings.Contains(rep.Error, "1 of 2 batches failed (the runner didn't answer a batch within 200ms)") {
		t.Errorf("report = %+v, want success saying one batch timed out", rep)
	}
	want := map[string]string{"helpful": "total=2 skipped=0 failed=1 mean=0.80", "llm-cost": "total=2 skipped=0 failed=1 mean=0.40"}
	if got := totalsOf(rep); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("totals = %v, want %v", got, want)
	}
	if n := len(runScores(t, traces, "run-1")); n != 2 || len(runner.sent()) != 2 {
		t.Errorf("stored %d scores from %d batches, want 2 from 2", n, len(runner.sent()))
	}
}

// One result row with a 30 MiB text, inside the batch's byte cap, fails its
// batch quickly and in little memory, as a score row or an evaluator error.
func TestRunRefusesAHugeRow(t *testing.T) {
	for _, list := range []string{"scores", "errors"} {
		t.Run(list, func(t *testing.T) {
			f, s, _ := newFakeCore(t)
			traces := memory.New()
			for i := range DefaultRunnerBatchTraces {
				addRunTrace(traces, botScope, fmt.Sprintf("t%02d", i), runStart.Add(time.Duration(i)*time.Second))
			}
			q := newRunQueue(f, testRunLease())
			big := strings.Repeat("x", 30<<20)
			body := []byte(`{"scores":[{"evaluator":"helpful","level":"trace","traceId":"t00","score":0.5,"explanation":"` + big + `"}],"errors":[]}`)
			if list == "errors" {
				body = []byte(`{"scores":[],"errors":[{"evaluator":"helpful","error":"` + big + `"}]}`)
			}
			runner := newFakeRunner(t)
			runner.answer = func(_ int, _ batchSent, w http.ResponseWriter, _ *http.Request) {
				// The runner sends its answer's length.
				w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				_, _ = w.Write(body)
			}
			w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			if !w.once(context.Background()) {
				t.Fatal("the run was not reported")
			}
			runtime.ReadMemStats(&after)
			rep := onlyReport(t, q)
			if rep.State != obsproto.RunFailed || !strings.Contains(rep.Error, "had a result larger than one result can be") {
				t.Errorf("report = %+v, want failed for a result too large", rep)
			}
			if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 200<<20 {
				t.Errorf("reading the answer allocated %d MiB, want under 200 MiB", alloc>>20)
			}
		})
	}
}

// Spans stored twice, as a retried export leaves them, are sent once, so an
// honest answer stays within the batch's bound.
func TestRunSendsASpanStoredTwiceOnce(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	lease := testRunLease()
	lease.Evaluators = lease.Evaluators[1:]
	for i := range DefaultRunnerBatchTraces {
		id := fmt.Sprintf("t%02d", i)
		start := runStart.Add(time.Duration(i) * time.Second)
		var spans []store.SpanDetails
		for k := range 5 {
			sp := store.SpanDetails{
				SpanID: fmt.Sprintf("llm-%s-%d", id, k), SpanName: "chat gpt-4o-mini", StartTime: start, EndTime: start.Add(time.Second),
				Attributes: map[string]any{"gen_ai.request.model": "gpt-4o-mini"},
			}
			spans = append(spans, sp, sp)
		}
		traces.Add(botScope, store.Trace{TraceID: id, StartTime: start}, spans...)
	}
	q := newRunQueue(f, lease)
	runner := newFakeRunner(t)
	w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
	if !w.once(context.Background()) {
		t.Fatal("the run was not reported")
	}
	if rep := onlyReport(t, q); rep.State != obsproto.RunSuccess || rep.Error != "" {
		t.Errorf("report = %+v, want success", rep)
	}
	sent := 0
	for _, tr := range runner.sent()[0].Traces {
		sent += len(tr.Spans)
	}
	if n := len(runScores(t, traces, "run-1")); sent != 100 || n != 100 {
		t.Errorf("sent %d spans and stored %d scores, want 100 and 100", sent, n)
	}
}

// A runner that answers 500 fails that batch only, with no retry, and the run goes on.
func TestRunGoesOnWhenTheRunnerFailsABatch(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	for i := range 2 {
		addRunTrace(traces, botScope, fmt.Sprintf("t%d", i), runStart.Add(time.Duration(i)*time.Minute))
	}
	q := newRunQueue(f, testRunLease())
	runner := newFakeRunner(t)
	runner.answer = func(n int, b batchSent, w http.ResponseWriter, _ *http.Request) {
		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"the batch could not be scored"}`))
			return
		}
		writeAnswer(w, honest(b), nil)
	}
	w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
	w.cfg.BatchTraces = 1
	if !w.once(context.Background()) {
		t.Fatal("the run was not reported")
	}
	rep := onlyReport(t, q)
	if rep.State != obsproto.RunSuccess || !strings.Contains(rep.Error, "1 of 2 batches failed (the runner could not score a batch)") {
		t.Errorf("report = %+v, want success saying one batch could not be scored", rep)
	}
	want := map[string]string{"helpful": "total=2 skipped=0 failed=1 mean=0.80", "llm-cost": "total=2 skipped=0 failed=1 mean=0.40"}
	if got := totalsOf(rep); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("totals = %v, want %v", got, want)
	}
	if n := len(runner.sent()); n != 2 {
		t.Errorf("the runner got %d batches, want 2: a 500 is not retried", n)
	}
}

// A runner that answers 502 or 404 is down, as one that doesn't answer is.
func TestRunWhenTheRunnerAnswersDown(t *testing.T) {
	for _, status := range []int{http.StatusBadGateway, http.StatusNotFound} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			f, s, _ := newFakeCore(t)
			traces := memory.New()
			addRunTrace(traces, botScope, "t1", runStart)
			q := newRunQueue(f, testRunLease())
			q.runs[0].attempts = obsproto.MaxRunAttempts - 1
			runner := newFakeRunner(t)
			runner.answer = func(_ int, _ batchSent, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
			w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
			if !w.once(context.Background()) {
				t.Fatal("the last attempt was not reported")
			}
			if rep := onlyReport(t, q); rep.State != obsproto.RunFailed || !strings.Contains(rep.Error, "the evaluation runner could not be reached") {
				t.Errorf("report = %+v, want failed: the runner could not be reached", rep)
			}
			if n := len(runner.sent()); n != 3 {
				t.Errorf("the runner got %d tries, want 3", n)
			}
		})
	}
}

func TestRunRefusesBadAnswers(t *testing.T) {
	for name, body := range map[string][]byte{
		"not JSON":                   []byte(`{"scores":[`),
		"scores a number":            []byte(`{"scores":5,"errors":[]}`),
		"too large":                  append(append([]byte(`{"scores":[],"errors":[],"pad":"`), bytes.Repeat([]byte("x"), maxRunnerAnswer)...), `"}`...),
		"too large, with its length": append(append([]byte(`{"scores":[],"errors":[],"pad":"`), bytes.Repeat([]byte("x"), 4<<20)...), `"}`...),
		"null":                       []byte(`null`),
		"trailing data":              []byte(`{"scores":[],"errors":[]} {}`),
		// One trace with two spans and two evaluators has at most 2 × (1 + 2 + 1) rows.
		"too many rows": []byte(`{"scores":[{},{},{},{},{},{},{},{},{}],"errors":[]}`),
	} {
		t.Run(name, func(t *testing.T) {
			f, s, _ := newFakeCore(t)
			traces := memory.New()
			addRunTrace(traces, botScope, "t1", runStart)
			q := newRunQueue(f, testRunLease())
			runner := newFakeRunner(t)
			runner.answer = func(_ int, _ batchSent, w http.ResponseWriter, _ *http.Request) {
				if strings.HasSuffix(name, "with its length") {
					w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				}
				_, _ = w.Write(body)
			}
			w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
			if !w.once(context.Background()) {
				t.Fatal("the run was not reported")
			}
			rep := onlyReport(t, q)
			if rep.State != obsproto.RunFailed || !strings.Contains(rep.Error, "1 of 1 batches failed (the runner's answer to a batch") {
				t.Errorf("report = %+v, want failed for the answer", rep)
			}
			if n := len(runScores(t, traces, "run-1")); n != 0 {
				t.Errorf("stored %d scores from a bad answer", n)
			}
		})
	}
}

// A run lease may be up to 8 MiB, for custom evaluators' source; any other
// answer from the core is read only up to 64 KiB.
func TestRunTakesALargeLease(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	addRunTrace(traces, botScope, "t1", runStart)
	big := testRunLease()
	big.Evaluators[1].Source = "# " + strings.Repeat("x", 1<<20) + "\ndef score(span): ..."
	other := big
	other.ID = "run-2"
	q := newRunQueue(f, big, other)
	runner := newFakeRunner(t)
	w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
	if !w.once(context.Background()) {
		t.Fatal("the run was not reported")
	}
	if rep := onlyReport(t, q); rep.State != obsproto.RunSuccess {
		t.Errorf("report = %+v, want success", rep)
	}
	if sent := runner.sent(); len(sent) != 1 || sent[0].Evaluators[1].Source != big.Evaluators[1].Source {
		t.Error("the runner didn't get the custom evaluator's whole source")
	}
	var resp obsproto.RunLeaseResponse
	if err := s.Call(context.Background(), obsproto.EndpointRunsLease, obsproto.RunLeaseRequest{}, &resp); err == nil {
		t.Error("a plain call read a 1 MiB answer")
	}
}

// TestRunWhenTheStoreFails: a trace store whose trace list or span read
// fails leaves the run for another lease, and its last attempt reports it
// failed.
func TestRunWhenTheStoreFails(t *testing.T) {
	for name, spans := range map[string]bool{"trace list": false, "span read": true} {
		t.Run(name, func(t *testing.T) {
			f, s, _ := newFakeCore(t)
			q := newRunQueue(f, testRunLease())
			runner := newFakeRunner(t)
			failing := failingTraces{Store: memory.New(), err: errors.New("dial tcp: connection refused"), spans: spans}
			addRunTrace(failing.Store, botScope, "t1", runStart)
			w, _ := newTestRunWorker(t, s, failing, runner.srv.URL)
			if w.once(context.Background()) {
				t.Fatal("a first attempt with the store down was reported")
			}
			q.mu.Lock()
			q.runs[0].attempts, q.runs[0].expires = obsproto.MaxRunAttempts-1, time.Time{}
			q.mu.Unlock()
			if !w.once(context.Background()) {
				t.Fatal("the last attempt was not reported")
			}
			if rep := onlyReport(t, q); rep.State != obsproto.RunFailed || rep.Error != "the trace store could not be read" {
				t.Errorf("report = %+v, want failed: the trace store could not be read", rep)
			}
			if len(runner.sent()) != 0 {
				t.Error("batches were sent with the store down")
			}
		})
	}
}

// failingTraces is a memory store whose trace list fails, or its span read when spans is set.
type failingTraces struct {
	*memory.Store
	err   error
	spans bool
}

func (f failingTraces) QueryTraces(ctx context.Context, s store.Scope, q store.TraceQuery) (*store.TracePage, error) {
	if f.spans {
		return f.Store.QueryTraces(ctx, s, q)
	}
	return nil, f.err
}

func (f failingTraces) QuerySpansByTrace(ctx context.Context, s store.Scope, ids []string, q store.SpanQuery) (map[string]*store.SpanPage, error) {
	if !f.spans {
		return f.Store.QuerySpansByTrace(ctx, s, ids, q)
	}
	return nil, f.err
}

// TestRunStopsWhenTheLeaseIsLost: a lease the core no longer extends stops
// the run before any score is written, and nothing is reported.
func TestRunStopsWhenTheLeaseIsLost(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	addRunTrace(traces, botScope, "t1", runStart)
	q := newRunQueue(f, testRunLease())
	q.refuseExtensions = true
	runner := newFakeRunner(t)
	w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
	if w.once(context.Background()) {
		t.Fatal("a run whose lease was lost was reported")
	}
	if n := len(runScores(t, traces, "run-1")); n != 0 {
		t.Errorf("stored %d scores without the lease", n)
	}
	if reports, _, _ := q.state(); len(reports) != 0 {
		t.Errorf("reports = %+v, want none", reports)
	}
}

// TestRunRefusesABadLease: a lease with no organization, an empty window
// or a sampling rate out of range is reported failed and reads nothing.
// While amp-api fails extensions and reports, a run whose lease has time
// left stores its scores and reports once amp-api takes the report.
func TestRunFinishesWhileTheCoreIsDown(t *testing.T) {
	f, s, _ := newFakeCore(t)
	traces := memory.New()
	for i := range 3 {
		addRunTrace(traces, botScope, fmt.Sprintf("t%d", i), runStart.Add(time.Duration(i)*time.Minute))
	}
	q := newRunQueue(f, testRunLease())
	q.failExtensions, q.failReports = true, 5
	runner := newFakeRunner(t)
	w, logs := newTestRunWorker(t, s, traces, runner.srv.URL)
	w.cfg.BatchTraces = 1
	if !w.once(context.Background()) {
		t.Fatalf("the run was not reported; logs: %s", logs)
	}
	if rep := onlyReport(t, q); rep.State != obsproto.RunSuccess || rep.Error != "" {
		t.Errorf("report = %+v, want success", rep)
	}
	if n := len(runScores(t, traces, "run-1")); n != 6 {
		t.Errorf("stored %d scores, want 6", n)
	}
	q.mu.Lock()
	reportsLeft := q.failReports
	q.mu.Unlock()
	if reportsLeft != 0 || len(runner.sent()) != 3 {
		t.Errorf("%d failing reports left and %d batches, want 0 and 3", reportsLeft, len(runner.sent()))
	}
}

// A lease that runs out while amp-api can't extend it stops the run: nothing
// more is stored and nothing is reported, also when the worker's clock is
// behind the core's.
func TestRunStopsWhenTheLeaseRunsOut(t *testing.T) {
	for name, skew := range map[string]time.Duration{"clocks agree": 0, "the worker's clock 90 s behind": -90 * time.Second} {
		t.Run(name, func(t *testing.T) {
			f, s, _ := newFakeCore(t)
			traces := memory.New()
			addRunTrace(traces, botScope, "t1", runStart)
			q := newRunQueue(f, testRunLease())
			q.leaseFor, q.failExtensions = 100*time.Millisecond, true
			runner := newFakeRunner(t)
			runner.answer = func(_ int, b batchSent, w http.ResponseWriter, _ *http.Request) {
				time.Sleep(300 * time.Millisecond)
				writeAnswer(w, honest(b), nil)
			}
			w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
			w.leaseFor = q.leaseFor
			w.now = func() time.Time { return time.Now().Add(skew) }
			if w.once(context.Background()) {
				t.Fatal("a run whose lease ran out was reported")
			}
			if n := len(runScores(t, traces, "run-1")); n != 0 {
				t.Errorf("stored %d scores after the lease ran out", n)
			}
			if reports, _, _ := q.state(); len(reports) != 0 {
				t.Errorf("reports = %+v, want none", reports)
			}
		})
	}
}

// When amp-api refuses the session mid-run (the module turned off), the run
// stops: no more batches, no score written and no report, however it learns
// of it.
func TestRunStopsWhenTheSessionStandsBy(t *testing.T) {
	for _, when := range []string{"between batches", "at the write", "during a batch", "before the report"} {
		t.Run(when, func(t *testing.T) {
			f, s, _ := newFakeCore(t)
			traces := memory.New()
			for i := range 3 {
				addRunTrace(traces, botScope, fmt.Sprintf("t%d", i), runStart.Add(time.Duration(i)*time.Minute))
			}
			lease := testRunLease()
			q := newRunQueue(f, lease)
			runner := newFakeRunner(t)
			runner.answer = func(_ int, b batchSent, w http.ResponseWriter, r *http.Request) {
				switch when {
				case "between batches":
					s.standBy()
					writeAnswer(w, nil, nil)
				case "at the write":
					f.set(http.StatusUnauthorized, http.StatusUnauthorized)
					writeAnswer(w, honest(b), nil)
				case "during a batch":
					f.set(http.StatusUnauthorized, http.StatusUnauthorized)
					<-r.Context().Done()
				default:
					f.set(http.StatusUnauthorized, http.StatusUnauthorized)
					writeAnswer(w, nil, nil)
				}
			}
			w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
			w.cfg.BatchTraces = 1
			if when == "before the report" {
				w.cfg.BatchTraces = 3
			}
			if when != "during a batch" {
				w.keepEvery = time.Hour
			}
			if w.once(context.Background()) {
				t.Fatal("the run was reported")
			}
			if n := len(runner.sent()); n != 1 {
				t.Errorf("the runner got %d batches, want 1", n)
			}
			if n := len(runScores(t, traces, "run-1")); n != 0 {
				t.Errorf("stored %d scores", n)
			}
			if reports, _, _ := q.state(); len(reports) != 0 {
				t.Errorf("reports = %+v, want none", reports)
			}
		})
	}
}

func TestRunRefusesABadLease(t *testing.T) {
	good := testRunLease()
	good.Deadline = runStart.Add(time.Hour)
	if err := checkLease(good); err != nil {
		t.Fatalf("a good lease was refused: %v", err)
	}
	for name, change := range map[string]func(*obsproto.RunLease){
		"no deadline":      func(l *obsproto.RunLease) { l.Deadline = time.Time{} },
		"no organization":  func(l *obsproto.RunLease) { l.OrgID = "" },
		"an empty window":  func(l *obsproto.RunLease) { l.TraceEnd = l.TraceStart },
		"a rate of 0":      func(l *obsproto.RunLease) { l.SamplingRate = 0 },
		"a rate above 1":   func(l *obsproto.RunLease) { l.SamplingRate = 1.5 },
		"a NaN rate":       func(l *obsproto.RunLease) { l.SamplingRate = math.NaN() },
		"two of one name":  func(l *obsproto.RunLease) { l.Evaluators[1].Name = l.Evaluators[0].Name },
		"an unknown level": func(l *obsproto.RunLease) { l.Evaluators[0].Level = "session" },
	} {
		t.Run(name, func(t *testing.T) {
			lease := testRunLease()
			lease.Deadline = good.Deadline
			change(&lease)
			if err := checkLease(lease); err == nil {
				t.Error("the lease was accepted")
			}
		})
	}
	f, s, _ := newFakeCore(t)
	lease := testRunLease()
	lease.OrgID = ""
	q := newRunQueue(f, lease)
	runner := newFakeRunner(t)
	traces := memory.New()
	w, _ := newTestRunWorker(t, s, traces, runner.srv.URL)
	if !w.once(context.Background()) {
		t.Fatal("a bad lease was not reported")
	}
	if rep := onlyReport(t, q); rep.State != obsproto.RunFailed || !strings.HasPrefix(rep.Error, "observability-query can't run this lease") {
		t.Errorf("report = %+v", rep)
	}
	if traces.Queries() != 0 || len(runner.sent()) != 0 {
		t.Error("a bad lease read traces or sent a batch")
	}
}

// TestQuoteNonFinite: Python's NaN and Infinity outside strings become
// strings, and text inside strings is left alone.
// cleanText cuts by characters, counts what it cut, and replaces the key before cutting.
func TestCleanText(t *testing.T) {
	for _, tc := range []struct{ in, key, want string }{
		{"short", "", "short"},
		{strings.Repeat("é", 12), "", strings.Repeat("é", 10) + " [truncated 2 characters]"},
		{"ab" + testJudgeKey + strings.Repeat("x", 20), testJudgeKey, "ab[judge k [truncated 23 characters]"},
		{"a\xffb", "", "a�b"},
	} {
		if got := cleanText(tc.in, tc.key, 10); got != tc.want {
			t.Errorf("cleanText(%.30q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestQuoteNonFinite(t *testing.T) {
	in := `{"a":NaN,"b":[Infinity,-Infinity],"c":"NaN \"Infinity\" \\","d":-1}`
	want := `{"a":"NaN","b":["Infinity","-Infinity"],"c":"NaN \"Infinity\" \\","d":-1}`
	if got := string(quoteNonFinite([]byte(in))); got != want {
		t.Errorf("quoteNonFinite = %s, want %s", got, want)
	}
	var v map[string]any
	if err := json.Unmarshal(quoteNonFinite([]byte(in)), &v); err != nil {
		t.Errorf("the quoted answer doesn't parse: %v", err)
	}
}

func TestCheckRunnerURL(t *testing.T) {
	for v, ok := range map[string]bool{
		"http://evaluation-runner:8080":      true,
		"https://runner.example.com/":        true,
		"evaluation-runner:8080":             false,
		"ftp://runner":                       false,
		"http://u:p@runner:8080":             false,
		"http://runner:8080/?a=b":            false,
		"http://runner:8080?":                false,
		"http://runner:8080#x":               false,
		"http:///v1":                         false,
		"file:///var/run/evaluation-runner":  false,
		"http://evaluation-runner:8080/base": true,
	} {
		if err := CheckRunnerURL(v); (err == nil) != ok {
			t.Errorf("CheckRunnerURL(%q) = %v, want ok %t", v, err, ok)
		}
	}
	for v, want := range map[string]time.Duration{"": busyWait, "x": busyWait, "-1": busyWait, "0": time.Second, "7": 7 * time.Second, "3600": maxBusyWait} {
		if got := retryAfter(v); got != want {
			t.Errorf("retryAfter(%q) = %s, want %s", v, got, want)
		}
	}
}

// TestReporterReportsTheRunner: the report says whether the runner answers
// its health check, and has no runner field when there is no runner.
func TestReporterReportsTheRunner(t *testing.T) {
	_, s, _ := newFakeCore(t)
	keys, _ := loadKeys(t, querytest.NewSigner(t, "k1"))
	runner := newFakeRunner(t)
	w, _ := newTestRunWorker(t, s, memory.New(), runner.srv.URL)
	r := NewReporter(s, "memory", memory.New(), keys, nil, w, slog.New(slog.DiscardHandler))
	if got := r.report(context.Background()).Runner; got != obsproto.RunnerConnected {
		t.Errorf("runner = %q, want connected", got)
	}
	runner.srv.Close()
	if got := r.report(context.Background()).Runner; got != obsproto.RunnerUnreachable {
		t.Errorf("runner after it stopped = %q, want unreachable", got)
	}
	b, _ := json.Marshal(NewReporter(s, "memory", memory.New(), keys, nil, nil, slog.New(slog.DiscardHandler)).report(context.Background()))
	if bytes.Contains(b, []byte("runner")) {
		t.Errorf("a report without a runner = %s, want no runner field", b)
	}
}
