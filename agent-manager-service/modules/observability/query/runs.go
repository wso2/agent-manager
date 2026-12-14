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
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// The run worker's defaults: the runner's own batch limits, and a batch
// timeout longer than the runner's 600 s.
const (
	DefaultRunnerBatchTraces = 20
	DefaultRunnerBatchBytes  = 8 << 20
	DefaultRunnerTimeout     = 660 * time.Second
)

const (
	// runIdle is the wait after finding no run.
	runIdle = 10 * time.Second
	// runKeepEvery is how often a held run lease is extended; a lease lasts 2 minutes.
	runKeepEvery = 30 * time.Second
	// reportMargin is how long before the run's deadline the scoring stops, so the report gets in.
	reportMargin = time.Minute
	// runTracePage is how many traces one trace-list query reads.
	runTracePage = 100
	// scoreWriteTimeout bounds one score write.
	scoreWriteTimeout = 30 * time.Second
	// maxScoreText caps an explanation, skip reason or error, as main does.
	maxScoreText = 10_000
	// maxSpanLabel caps a span label.
	maxSpanLabel = 256
	// maxRunError caps the run's error; amp-api keeps 1024 characters.
	maxRunError = 1000
	// maxLoggedError caps an evaluator's error in the log.
	maxLoggedError = 500
	// maxLeaseBytes caps a run lease, which carries custom evaluators' source.
	maxLeaseBytes = 8 << 20
	// maxRunnerAnswer caps any runner answer; a batch's own cap is its rows times maxRunnerRow.
	maxRunnerAnswer = 32 << 20
	// maxRunnerRow is the most one result row can take: two texts of 10,000 characters, \u-escaped.
	maxRunnerRow = 256 << 10
	// busyWait is the wait after a busy answer without Retry-After; maxBusyWait caps any.
	busyWait    = 5 * time.Second
	maxBusyWait = 30 * time.Second
	// probeTimeout bounds the runner's health check.
	probeTimeout = 4 * time.Second
	// judgeKeyMark replaces the judge key in runner text.
	judgeKeyMark = "[judge key]"
)

// Why a run stops before its last batch.
var (
	errLeaseLost   = errors.New("the run's lease was lost")
	errRunnerDown  = errors.New("the evaluation runner could not be reached")
	errTraceStore  = errors.New("the trace store could not be read")
	errScoreStore  = errors.New("the scores could not be stored")
	errRunDeadline = errors.New("the run reached its deadline")
)

// batchError fails one batch only; its reason is the worker's own text.
type batchError struct{ reason string }

func (e batchError) Error() string { return e.reason }

// RunnerSettings say where the evaluation runner is and how much one batch sends it.
type RunnerSettings struct {
	// URL is the runner's address: http or https, with no login, query or fragment.
	URL string
	// BatchTraces is the most traces in one batch.
	BatchTraces int
	// BatchBytes is the most bytes in one batch's body.
	BatchBytes int
	// Timeout bounds one batch, from sending it to reading the answer.
	Timeout time.Duration
}

// CheckRunnerURL refuses a runner address that is not http or https with a host, or has a login, query or fragment.
func CheckRunnerURL(v string) error {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return errors.New("must be an http or https URL with no login, query or fragment")
	}
	return nil
}

// RunWorker leases monitor runs from the core, has the evaluation runner
// score each run's traces, checks and stores the scores, and reports the
// run's totals. It runs one run at a time.
type RunWorker struct {
	session  *Session
	traces   store.TraceStore
	scores   store.ScoreStore
	cfg      RunnerSettings
	client   *http.Client
	scoreURL string
	health   string
	log      *slog.Logger
	now      func() time.Time
	// idle, keepEvery, leaseFor, downWaits and reportWaits are settable in tests.
	idle        time.Duration
	keepEvery   time.Duration
	leaseFor    time.Duration
	downWaits   []time.Duration
	reportWaits []time.Duration
}

// NewRunWorker scores runs through the runner cfg names; traces must keep scores too.
func NewRunWorker(session *Session, traces store.TraceStore, cfg RunnerSettings, log *slog.Logger) (*RunWorker, error) {
	if err := CheckRunnerURL(cfg.URL); err != nil {
		return nil, fmt.Errorf("the runner address %w", err)
	}
	scores, ok := traces.(store.ScoreStore)
	if !ok {
		return nil, errors.New("the trace store keeps no scores")
	}
	if cfg.BatchTraces < 1 || cfg.BatchBytes < 1<<10 || cfg.Timeout <= 0 {
		return nil, errors.New("a batch needs at least 1 trace, 1 KiB and a timeout")
	}
	// The judge key is in the body: no proxy and no redirect may take it elsewhere.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	base := strings.TrimSuffix(cfg.URL, "/")
	return &RunWorker{
		session: session, traces: traces, scores: scores, cfg: cfg, client: client,
		scoreURL: base + "/v1/score", health: base + "/healthz", log: log, now: time.Now,
		idle: runIdle, keepEvery: runKeepEvery, leaseFor: obsproto.RunLeaseLength,
		downWaits:   []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second},
		reportWaits: []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second},
	}, nil
}

// Probe is the runner's state for the core: connected when its health check answers 200.
func (w *RunWorker) Probe(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.health, nil)
	if err != nil {
		return obsproto.RunnerUnreachable
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return obsproto.RunnerUnreachable
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return obsproto.RunnerUnreachable
	}
	return obsproto.RunnerConnected
}

// Run leases and scores runs until ctx ends. While the session has no token
// it waits for one.
func (w *RunWorker) Run(ctx context.Context) {
	for {
		wait := w.idle
		if !w.session.ready() {
			wait = standByPoll
		} else if w.once(ctx) {
			wait = 0
		}
		if !sleep(ctx, wait) {
			return
		}
	}
}

// once leases a run and works it; true when it was reported, so another may be waiting.
func (w *RunWorker) once(ctx context.Context) bool {
	var resp obsproto.RunLeaseResponse
	asked := w.now()
	if err := w.session.callUpTo(ctx, obsproto.EndpointRunsLease, obsproto.RunLeaseRequest{}, &resp, maxLeaseBytes); err != nil {
		if !errors.Is(err, errStandBy) && ctx.Err() == nil {
			w.log.Warn("observability-query: leasing a run failed", "error", err)
		}
		return false
	}
	if resp.Run == nil {
		return false
	}
	return w.work(ctx, *resp.Run, asked)
}

// work scores one leased run, asked for at asked, and reports it; false when
// it is left for its lease to end, to run again.
func (w *RunWorker) work(ctx context.Context, lease obsproto.RunLease, asked time.Time) bool {
	log := w.log.With("run", lease.ID, "monitor", lease.MonitorID, "org", lease.OrgID, "attempt", lease.Attempt)
	if lease.ID == "" || lease.LeaseID == "" {
		log.Error("observability-query: the core leased a run with no run or lease ID")
		return false
	}
	runCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	hold := &runHold{w: w, runID: lease.ID, leaseID: lease.LeaseID, expires: lease.LeaseExpires, until: asked.Add(w.leaseFor)}
	go hold.keep(runCtx, stop)

	tally := newRunTally(lease)
	if err := checkLease(lease); err != nil {
		tally.stopped = "observability-query can't run this lease: " + err.Error()
		return w.report(ctx, lease, tally, log)
	}
	workCtx, cancel := context.WithDeadline(runCtx, lease.Deadline.Add(-reportMargin))
	err := w.score(workCtx, lease, hold, tally, log)
	if err != nil && workCtx.Err() != nil {
		switch {
		case ctx.Err() != nil:
			err = context.Canceled
		case context.Cause(runCtx) != nil:
			err = context.Cause(runCtx)
		default:
			err = errRunDeadline
		}
	}
	cancel()
	switch {
	case err == nil:
	case errors.Is(err, context.Canceled):
		log.Info("observability-query: stopped during a run; it runs again when its lease ends")
		return false
	case errors.Is(err, errLeaseLost):
		log.Warn("observability-query: a run's lease was lost; the run is left to the core")
		return false
	case errors.Is(err, errStandBy):
		log.Warn("observability-query: amp-api refused the session during a run; the run is left to the core")
		return false
	case errors.Is(err, errRunDeadline):
		tally.stopped = fmt.Sprintf("the run reached its deadline after %d traces", tally.traces)
	case lease.Attempt < obsproto.MaxRunAttempts:
		log.Warn("observability-query: a run stopped; it runs again when its lease ends", "error", err)
		return false
	default:
		tally.stopped = err.Error()
	}
	// The report goes on when the keeper gives up: the core takes it while the run is still this lease's.
	return w.report(ctx, lease, tally, log)
}

// report sends the run's state, error and totals. While the core can't take
// it, it tries again until the run's deadline; a 409, or a report the core
// refuses as it is, ends it.
func (w *RunWorker) report(ctx context.Context, lease obsproto.RunLease, t *runTally, log *slog.Logger) bool {
	rep := t.report(lease)
	end := lease.Deadline
	if end.IsZero() {
		end = lease.LeaseExpires
	}
	ctx, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	for i := 0; ; i++ {
		err := w.session.Call(ctx, obsproto.EndpointRunsReport, rep, nil)
		switch {
		case err == nil:
			log.Info("observability-query: reported a run", "state", rep.State, "traces", t.traces,
				"stored", t.stored, "dropped", t.dropped)
			return true
		case conflicted(err):
			log.Warn("observability-query: a run's lease ended before its report; it runs again")
			return false
		case refused(err):
			log.Error("observability-query: the core refused a run's report", "error", err)
			return false
		case errors.Is(err, errStandBy):
			log.Warn("observability-query: amp-api refused the session before a run's report; the run is left to the core")
			return false
		case i == 0:
			log.Warn("observability-query: reporting a run failed; trying again until its deadline", "error", err)
		}
		if !sleep(ctx, w.reportWaits[min(i, len(w.reportWaits)-1)]) {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				log.Warn("observability-query: a run reached its deadline before it could be reported", "error", err)
			}
			return false
		}
	}
}

// refused reports whether the core refused a call as it is, which no retry changes.
func refused(err error) bool {
	var ce *callError
	return errors.As(err, &ce) && ce.status/100 == 4 &&
		ce.status != http.StatusRequestTimeout && ce.status != http.StatusTooManyRequests
}

// checkLease refuses a lease the worker can't run as given.
func checkLease(l obsproto.RunLease) error {
	switch {
	case l.OrgID == "" || l.ProjectID == "" || l.AgentID == "" || l.MonitorID == "":
		return errors.New("it doesn't name its organization, project, agent and monitor")
	case !l.TraceEnd.After(l.TraceStart):
		return errors.New("its window is empty")
	case l.Deadline.IsZero():
		return errors.New("it has no deadline")
	case !(l.SamplingRate > 0 && l.SamplingRate <= 1):
		return errors.New("its sampling rate is not above 0 and at most 1")
	case len(l.Evaluators) == 0:
		return errors.New("it has no evaluators")
	}
	names := map[string]bool{}
	for _, e := range l.Evaluators {
		if e.Name == "" || names[e.Name] {
			return errors.New("its evaluators' names are not unique")
		}
		if e.Level != store.LevelTrace && e.Level != store.LevelAgent && e.Level != store.LevelLLM {
			return errors.New("an evaluator has no known level")
		}
		names[e.Name] = true
	}
	return nil
}

// runHold keeps a run's lease: extended every keepEvery, and given up only
// when the core says it is not held or its time has run out.
type runHold struct {
	w              *RunWorker
	runID, leaseID string

	mu sync.Mutex
	// expires is the lease's end on the core's clock; until is the lease
	// length from when the worker asked, on this clock's monotonic reading.
	expires time.Time
	until   time.Time
}

// extend extends the lease once; errLeaseLost when the core no longer holds it for this worker.
func (h *runHold) extend(ctx context.Context) error {
	var ext obsproto.RunLeaseExtension
	asked := h.w.now()
	err := h.w.session.Call(ctx, obsproto.EndpointRunsLease, obsproto.RunLeaseRequest{RunID: h.runID, LeaseID: h.leaseID}, &ext)
	switch {
	case conflicted(err):
		return errLeaseLost
	case err != nil:
		return err
	case ext.ID != h.runID || ext.LeaseID != h.leaseID:
		return errLeaseLost
	}
	h.mu.Lock()
	h.expires, h.until = ext.LeaseExpires, asked.Add(h.w.leaseFor)
	h.mu.Unlock()
	return nil
}

// left is how long the lease has: the shorter of the time to the core's end
// and the time to its own, so a clock behind the core's can't stretch it.
func (h *runHold) left() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.w.now()
	return min(h.expires.Sub(now), h.until.Sub(now))
}

// keep extends the lease until ctx ends. While the core can't be reached it
// tries again within the lease's time, and stops the run once that runs out
// or the core refuses the session.
func (h *runHold) keep(ctx context.Context, stop context.CancelCauseFunc) {
	wait := h.w.keepEvery
	for sleep(ctx, wait) {
		wait = h.w.keepEvery
		err := h.extend(ctx)
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return
		case errors.Is(err, errStandBy):
			stop(errStandBy)
			return
		case errors.Is(err, errLeaseLost) || h.left() <= 0:
			stop(errLeaseLost)
			return
		default:
			h.w.log.Warn("observability-query: extending a run's lease failed; trying again", "run", h.runID, "error", err)
			wait = min(wait, h.left())
		}
	}
}

// renew extends the lease before a score write and gives the write's time:
// what the lease has left, at most scoreWriteTimeout. A 409, a refused
// session or a lease that has run out stops the run; while the core can't be
// reached the write goes on within the lease's time.
func (h *runHold) renew(ctx context.Context) (time.Duration, error) {
	ectx, cancel := context.WithTimeout(ctx, max(h.left(), 0))
	err := h.extend(ectx)
	cancel()
	switch {
	case errors.Is(err, errLeaseLost), errors.Is(err, errStandBy):
		return 0, err
	case err != nil && ctx.Err() != nil:
		return 0, ctx.Err()
	case err != nil:
		h.w.log.Warn("observability-query: extending a run's lease before a write failed; writing within its time",
			"run", h.runID, "error", err)
	}
	left := h.left()
	if left <= 0 {
		return 0, errLeaseLost
	}
	return min(scoreWriteTimeout, left), nil
}

// runnerRequest is one batch: the run's evaluators, the judge connection and the traces.
type runnerRequest struct {
	Evaluators []obsproto.RunEvaluator `json:"evaluators"`
	Judge      *runnerJudge            `json:"judge,omitempty"`
	Traces     []json.RawMessage       `json:"traces"`
}

// runnerJudge is the judge connection as the runner takes it.
type runnerJudge struct {
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	APIKey  string `json:"apiKey"`
}

// runnerAnswer is a 200 answer's rows; each is read on its own, so one bad row fails only itself.
type runnerAnswer struct {
	Scores []json.RawMessage
	Errors []json.RawMessage
}

// runnerRow is one score, skip or error the runner gave.
type runnerRow struct {
	Evaluator   string          `json:"evaluator"`
	Level       string          `json:"level"`
	TraceID     string          `json:"traceId"`
	SpanID      string          `json:"spanId"`
	SpanLabel   string          `json:"spanLabel"`
	Score       json.RawMessage `json:"score"`
	Explanation string          `json:"explanation"`
	SkipReason  *string         `json:"skipReason"`
	Error       *string         `json:"error"`
}

// sentTrace is a trace as a batch sent it.
type sentTrace struct {
	id    string
	start time.Time
	spans map[string]bool
	body  json.RawMessage
}

// score reads the run's traces in pages with the lease's scope and window,
// keeps those the sampling rate picks, and sends them to the runner in batches.
func (w *RunWorker) score(ctx context.Context, lease obsproto.RunLease, hold *runHold, t *runTally, log *slog.Logger) error {
	s := store.Scope{OrgID: lease.OrgID, ProjectID: lease.ProjectID, AgentID: lease.AgentID}
	req := runnerRequest{Evaluators: lease.Evaluators, Traces: []json.RawMessage{}}
	if lease.Judge != nil && lease.Judge.APIKey != "" {
		req.Judge = &runnerJudge{BaseURL: lease.Judge.BaseURL, Model: lease.Judge.Model, APIKey: lease.Judge.APIKey}
	}
	base, err := json.Marshal(req)
	if err != nil {
		return err
	}
	cursor := ""
	for {
		page, err := w.traces.QueryTraces(ctx, s, store.TraceQuery{
			StartTime: lease.TraceStart, EndTime: lease.TraceEnd, Limit: runTracePage, SortOrder: "asc", Cursor: cursor,
		})
		if err != nil {
			log.Warn("observability-query: reading a run's traces failed", "error", err)
			return errTraceStore
		}
		var picked []store.Trace
		for _, tr := range page.Traces {
			if sampled(tr.TraceID, lease.SamplingRate) {
				picked = append(picked, tr)
			}
		}
		for chunk := range slices.Chunk(picked, w.cfg.BatchTraces) {
			if err := w.chunk(ctx, lease, s, hold, req, len(base), chunk, t, log); err != nil {
				return err
			}
		}
		if page.NextCursor == "" {
			return nil
		}
		cursor = page.NextCursor
	}
}

// sampled reports whether a run at rate scores traceID: the same answer every time for the same trace.
func sampled(traceID string, rate float64) bool {
	if rate >= 1 {
		return true
	}
	sum := sha256.Sum256([]byte(traceID))
	return float64(binary.BigEndian.Uint64(sum[:8])>>11)/(1<<53) < rate
}

// chunk reads a chunk's spans and sends it in as many batches as the body size needs.
func (w *RunWorker) chunk(ctx context.Context, lease obsproto.RunLease, s store.Scope, hold *runHold,
	req runnerRequest, baseSize int, chunk []store.Trace, t *runTally, log *slog.Logger,
) error {
	ids := make([]string, len(chunk))
	for i, tr := range chunk {
		ids[i] = tr.TraceID
	}
	pages, err := w.traces.QuerySpansByTrace(ctx, s, ids, store.SpanQuery{
		StartTime: lease.TraceStart, EndTime: lease.TraceEnd, Limit: maxExportSpans, SortOrder: "asc", IncludeAttributes: true,
	})
	if err != nil {
		log.Warn("observability-query: reading a run's spans failed", "error", err)
		return errTraceStore
	}
	var group []sentTrace
	size := baseSize
	for _, tr := range chunk {
		sent := sentTrace{id: tr.TraceID, start: tr.StartTime, spans: map[string]bool{}}
		full := FullTrace{TraceOverview: overview(tr), Spans: []Span{}}
		if p := pages[tr.TraceID]; p != nil {
			for _, sp := range p.Spans {
				// A span stored twice, as by a retried export, is sent and scored once.
				if sent.spans[sp.SpanID] {
					continue
				}
				full.Spans = append(full.Spans, toSpan(tr.TraceID, sp.Details()))
				sent.spans[sp.SpanID] = true
			}
		}
		b, err := json.Marshal(full)
		if err != nil || baseSize+len(b)+1 > w.cfg.BatchBytes {
			t.tooLarge++
			t.failAll(1)
			continue
		}
		if size+len(b)+1 > w.cfg.BatchBytes {
			if err := w.batch(ctx, lease, s, hold, req, group, t, log); err != nil {
				return err
			}
			group, size = nil, baseSize
		}
		sent.body = b
		group = append(group, sent)
		size += len(b) + 1
	}
	if len(group) == 0 {
		return nil
	}
	return w.batch(ctx, lease, s, hold, req, group, t, log)
}

// batch sends one batch, checks the answer and stores what passes, renewing
// the lease just before the write.
func (w *RunWorker) batch(ctx context.Context, lease obsproto.RunLease, s store.Scope, hold *runHold,
	req runnerRequest, group []sentTrace, t *runTally, log *slog.Logger,
) error {
	// The module turned off or the credential revoked: no more batches.
	if !w.session.ready() {
		return errStandBy
	}
	req.Traces = make([]json.RawMessage, len(group))
	for i, g := range group {
		req.Traces[i] = g.body
	}
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	spans := 0
	for _, g := range group {
		spans += len(g.spans)
	}
	// An honest answer has at most a row for each trace and span per evaluator, and one error per evaluator.
	maxRows := len(lease.Evaluators) * (len(group) + spans + 1)
	ans, err := w.send(ctx, body, maxRows, log)
	var be batchError
	isBatchErr := errors.As(err, &be)
	if err != nil && !isBatchErr && !errors.Is(err, errRunnerDown) {
		// Stopped mid-batch: the batch is not counted.
		return err
	}
	t.batches++
	t.traces += len(group)
	switch {
	case isBatchErr:
		log.Warn("observability-query: a batch of a run failed", "traces", len(group), "reason", be.reason)
		t.batchFailed(be.reason, len(group))
		return nil
	case err != nil:
		t.failAll(len(group))
		return err
	}
	key := ""
	if lease.Judge != nil {
		key = lease.Judge.APIKey
	}
	rows, counts := check(lease, group, ans, key, log)
	if len(rows) > 0 {
		budget, err := hold.renew(ctx)
		if err != nil {
			return err
		}
		wctx, cancel := context.WithTimeout(ctx, budget)
		err = w.scores.WriteScores(wctx, s, rows)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Warn("observability-query: storing a run's scores failed", "scores", len(rows), "error", err)
			t.failAll(len(group))
			return errScoreStore
		}
	}
	t.add(counts)
	t.stored += len(rows)
	return nil
}

// send posts one batch and reads the answer. It waits while the runner is
// busy, retries one that doesn't answer (or answers 502 or 404) downWaits
// times and then gives errRunnerDown; an answer that fails only this batch,
// a 500 among them, is a batchError.
func (w *RunWorker) send(ctx context.Context, body []byte, rows int, log *slog.Logger) (*runnerAnswer, error) {
	downs, busy := 0, false
	for {
		status, retryAfter, ans, err := w.post(ctx, body, rows)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var be batchError
		var wait time.Duration
		switch {
		case errors.As(err, &be):
			return nil, err
		case err == nil && status == http.StatusOK:
			return ans, nil
		case err == nil && status == http.StatusServiceUnavailable:
			if !busy {
				log.Info("observability-query: the evaluation runner is busy; waiting")
				busy = true
			}
			wait = retryAfter
		case err == nil && status == http.StatusBadRequest:
			return nil, batchError{"the runner refused a batch"}
		case err == nil && (status == http.StatusLengthRequired || status == http.StatusRequestEntityTooLarge):
			return nil, batchError{"a batch was too large for the runner"}
		case err == nil && status == http.StatusGatewayTimeout:
			return nil, batchError{"the runner ran out of time on a batch"}
		case err == nil && status == http.StatusInternalServerError:
			return nil, batchError{"the runner could not score a batch"}
		default:
			if downs >= len(w.downWaits) {
				log.Warn("observability-query: the evaluation runner didn't answer", "status", status, "error", err)
				return nil, errRunnerDown
			}
			wait = w.downWaits[downs]
			downs++
		}
		if !sleep(ctx, wait) {
			return nil, ctx.Err()
		}
	}
}

// post sends a batch body once: the status, a busy answer's wait, and a 200
// answer of at most rows rows, read under rows times maxRunnerRow bytes.
func (w *RunWorker) post(ctx context.Context, body []byte, rows int) (int, time.Duration, *runnerAnswer, error) {
	rctx, cancel := context.WithTimeout(ctx, w.cfg.Timeout)
	defer cancel()
	timedOut := func() bool { return ctx.Err() == nil && rctx.Err() != nil }
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, w.scoreURL, bytes.NewReader(body))
	if err != nil {
		return 0, 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		if timedOut() {
			return 0, 0, nil, batchError{fmt.Sprintf("the runner didn't answer a batch within %s", w.cfg.Timeout)}
		}
		return 0, 0, nil, redact(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return resp.StatusCode, retryAfter(resp.Header.Get("Retry-After")), nil, nil
	}
	limit := min(maxRunnerAnswer, rows*maxRunnerRow)
	var b []byte
	switch n := resp.ContentLength; {
	case n > int64(limit):
		return 0, 0, nil, batchError{"the runner's answer to a batch was larger than the batch's results can be"}
	case n >= 0:
		// The runner gives the length: one buffer of that size, not one grown as it reads.
		b = make([]byte, n)
		_, err = io.ReadFull(resp.Body, b)
	default:
		b, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	}
	switch {
	case err != nil && timedOut():
		return 0, 0, nil, batchError{fmt.Sprintf("the runner didn't answer a batch within %s", w.cfg.Timeout)}
	case err != nil:
		return 0, 0, nil, batchError{"the runner's answer to a batch could not be read"}
	case len(b) > limit:
		return 0, 0, nil, batchError{"the runner's answer to a batch was larger than the batch's results can be"}
	}
	ans, err := readAnswer(quoteNonFinite(b), rows)
	if err != nil {
		return 0, 0, nil, err
	}
	return http.StatusOK, 0, ans, nil
}

// readAnswer reads a 200 answer, {"scores":[...],"errors":[...]}, a row at a
// time, and fails the batch as soon as it has more than rows rows or a row
// over maxRunnerRow.
func readAnswer(b []byte, rows int) (*runnerAnswer, error) {
	bad := batchError{"the runner's answer to a batch was not the expected JSON"}
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, bad
	}
	ans, n := &runnerAnswer{}, 0
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, bad
		}
		var list *[]json.RawMessage
		switch tok {
		case "scores":
			list = &ans.Scores
		case "errors":
			list = &ans.Errors
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, bad
			}
			continue
		}
		switch tok, err := dec.Token(); {
		case err != nil:
			return nil, bad
		case tok == nil:
			continue
		case tok != json.Delim('['):
			return nil, bad
		}
		for dec.More() {
			if n++; n > rows {
				return nil, batchError{"the runner's answer to a batch had more results than the batch can have"}
			}
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return nil, bad
			}
			if len(raw) > maxRunnerRow {
				return nil, batchError{"the runner's answer to a batch had a result larger than one result can be"}
			}
			*list = append(*list, raw)
		}
		if _, err := dec.Token(); err != nil {
			return nil, bad
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, bad
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, bad
	}
	return ans, nil
}

// retryAfter is a busy answer's wait in seconds: 1 to 30, or busyWait when not given.
func retryAfter(v string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return busyWait
	}
	return min(max(time.Duration(n)*time.Second, time.Second), maxBusyWait)
}

// quoteNonFinite quotes the NaN and Infinity tokens Python writes outside
// strings, so a row with one fails on its own and not the whole answer.
func quoteNonFinite(b []byte) []byte {
	if !bytes.Contains(b, []byte("NaN")) && !bytes.Contains(b, []byte("Infinity")) {
		return b
	}
	out := make([]byte, 0, len(b)+16)
	inString := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inString {
			out = append(out, c)
			if c == '\\' && i+1 < len(b) {
				i++
				out = append(out, b[i])
			} else if c == '"' {
				inString = false
			}
			continue
		}
		rest := b[i:]
		switch {
		case c == '"':
			inString = true
			out = append(out, c)
		case bytes.HasPrefix(rest, []byte("NaN")):
			out = append(out, `"NaN"`...)
			i += len("NaN") - 1
		case bytes.HasPrefix(rest, []byte("-Infinity")):
			out = append(out, `"-Infinity"`...)
			i += len("-Infinity") - 1
		case bytes.HasPrefix(rest, []byte("Infinity")):
			out = append(out, `"Infinity"`...)
			i += len("Infinity") - 1
		default:
			out = append(out, c)
		}
	}
	return out
}

// Kinds of runner result.
const (
	resultScore = iota
	resultSkip
	resultError
)

// result is the row's one result: a score from 0 to 1, a skip reason or an error.
func (r runnerRow) result() (float64, int, bool) {
	hasScore := len(r.Score) > 0 && !bytes.Equal(r.Score, []byte("null"))
	n := 0
	for _, has := range []bool{hasScore, r.SkipReason != nil, r.Error != nil} {
		if has {
			n++
		}
	}
	switch {
	case n != 1:
		return 0, 0, false
	case r.SkipReason != nil:
		return 0, resultSkip, true
	case r.Error != nil:
		return 0, resultError, true
	}
	var v float64
	// NaN fails both comparisons.
	if err := json.Unmarshal(r.Score, &v); err != nil || !(v >= 0 && v <= 1) {
		return 0, 0, false
	}
	return v, resultScore, true
}

// check keeps the answer's rows that pass R6: an evaluator of the run at its
// level, a trace of the batch, a span of that trace for a span score, and
// exactly one of a score from 0 to 1, a skip reason or an error. Text is cut
// and holds no judge key. It also counts, for each evaluator, the traces that
// got nothing back.
func check(lease obsproto.RunLease, group []sentTrace, ans *runnerAnswer, key string, log *slog.Logger) ([]store.Score, batchTally) {
	evals := map[string]obsproto.RunEvaluator{}
	for _, e := range lease.Evaluators {
		evals[e.Name] = e
	}
	traces := map[string]*sentTrace{}
	for i := range group {
		traces[group[i].id] = &group[i]
	}
	b := batchTally{counts: map[string]*evalCount{}}
	for _, e := range lease.Evaluators {
		b.counts[e.Name] = &evalCount{}
	}
	type rowKey struct{ evaluator, trace, span string }
	type traceKey struct{ evaluator, trace string }
	seen := map[rowKey]bool{}
	answered := map[traceKey]bool{}
	var rows []store.Score
	for _, raw := range ans.Scores {
		var r runnerRow
		if err := json.Unmarshal(raw, &r); err != nil {
			b.dropped++
			continue
		}
		ev, known := evals[r.Evaluator]
		tr, inBatch := traces[r.TraceID]
		value, kind, ok := r.result()
		switch {
		case !known || r.Level != ev.Level || !inBatch || !ok:
			b.dropped++
			continue
		case ev.Level == store.LevelTrace && r.SpanID != "":
			b.dropped++
			continue
		case ev.Level != store.LevelTrace && r.SpanID == "":
			// A span evaluator's error for the whole trace has no span to store it under.
			if kind != resultError {
				b.dropped++
				continue
			}
			b.counts[ev.Name].failed++
			answered[traceKey{ev.Name, tr.id}] = true
			continue
		case ev.Level != store.LevelTrace && !tr.spans[r.SpanID]:
			b.dropped++
			continue
		case seen[rowKey{ev.Name, tr.id, r.SpanID}]:
			b.dropped++
			continue
		}
		seen[rowKey{ev.Name, tr.id, r.SpanID}] = true
		answered[traceKey{ev.Name, tr.id}] = true
		sc := store.Score{
			MonitorID: lease.MonitorID, RunID: lease.ID, Evaluator: ev.Name, Level: ev.Level,
			TraceID: tr.id, SpanID: r.SpanID, TraceStart: tr.start,
		}
		if ev.Level != store.LevelTrace {
			sc.SpanLabel = cleanText(r.SpanLabel, key, maxSpanLabel)
		}
		c := b.counts[ev.Name]
		switch kind {
		case resultScore:
			sc.Value = &value
			sc.Explanation = cleanText(r.Explanation, key, maxScoreText)
			c.scored++
			c.sum += value
		case resultSkip:
			sc.SkipReason = cmpText(cleanText(*r.SkipReason, key, maxScoreText), "skipped")
			c.skipped++
		default:
			sc.SkipReason = "error: " + cmpText(cleanText(*r.Error, key, maxScoreText), "failed")
			c.failed++
		}
		rows = append(rows, sc)
	}
	failedWhole := map[string]string{}
	for _, raw := range ans.Errors {
		var e struct {
			Evaluator string `json:"evaluator"`
			Error     string `json:"error"`
		}
		if err := json.Unmarshal(raw, &e); err != nil || evals[e.Evaluator].Name == "" {
			b.dropped++
			continue
		}
		if _, ok := failedWhole[e.Evaluator]; !ok {
			text := cmpText(cleanText(e.Error, key, maxScoreText), "failed")
			failedWhole[e.Evaluator] = text
			log.Warn("observability-query: an evaluator failed on a batch", "evaluator", e.Evaluator,
				"traces", len(group), "error", cleanText(text, key, maxLoggedError))
		}
	}
	for _, ev := range lease.Evaluators {
		text, whole := failedWhole[ev.Name]
		for _, tr := range group {
			if answered[traceKey{ev.Name, tr.id}] || (ev.Level != store.LevelTrace && !whole) {
				continue
			}
			b.counts[ev.Name].failed++
			if whole && ev.Level == store.LevelTrace {
				rows = append(rows, store.Score{
					MonitorID: lease.MonitorID, RunID: lease.ID, Evaluator: ev.Name, Level: ev.Level,
					TraceID: tr.id, TraceStart: tr.start, SkipReason: "error: " + text,
				})
			}
		}
	}
	return rows, b
}

// cleanText is runner text as stored: valid UTF-8, no judge key, at most
// limit characters with a note of how many were cut.
func cleanText(s, key string, limit int) string {
	if len(key) >= 4 {
		s = strings.ReplaceAll(s, key, judgeKeyMark)
	}
	s = strings.ToValidUTF8(s, "�")
	n := utf8.RuneCountInString(s)
	if n <= limit {
		return s
	}
	end := 0
	for range limit {
		_, size := utf8.DecodeRuneInString(s[end:])
		end += size
	}
	return s[:end] + fmt.Sprintf(" [truncated %d characters]", n-limit)
}

// cmpText is s, or fallback when s is empty.
func cmpText(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// sleep waits d, or less when ctx ends first; false when ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// evalCount is one evaluator's results so far.
type evalCount struct {
	scored, skipped, failed int
	sum                     float64
}

// batchTally is what one batch's answer counted.
type batchTally struct {
	counts  map[string]*evalCount
	dropped int
}

// runTally is what a run did, for its report.
type runTally struct {
	evals         []string
	counts        map[string]*evalCount
	traces        int
	batches       int
	failedBatches int
	reasons       []string
	tooLarge      int
	dropped       int
	stored        int
	// stopped is why the run ended before its last batch, if it did.
	stopped string
}

func newRunTally(lease obsproto.RunLease) *runTally {
	t := &runTally{counts: map[string]*evalCount{}}
	for _, e := range lease.Evaluators {
		if _, ok := t.counts[e.Name]; !ok {
			t.evals = append(t.evals, e.Name)
			t.counts[e.Name] = &evalCount{}
		}
	}
	return t
}

// add counts a stored batch.
func (t *runTally) add(b batchTally) {
	for name, c := range b.counts {
		if have := t.counts[name]; have != nil {
			have.scored += c.scored
			have.skipped += c.skipped
			have.failed += c.failed
			have.sum += c.sum
		}
	}
	t.dropped += b.dropped
}

// failAll counts n traces as failed for every evaluator.
func (t *runTally) failAll(n int) {
	for _, c := range t.counts {
		c.failed += n
	}
}

// batchFailed counts a batch of n traces that came to nothing.
func (t *runTally) batchFailed(reason string, n int) {
	t.failedBatches++
	if !slices.Contains(t.reasons, reason) {
		t.reasons = append(t.reasons, reason)
	}
	t.failAll(n)
}

// report is the run's report: totals for each evaluator, and an error of
// the worker's own words with counts and the run's evaluator names only.
func (t *runTally) report(lease obsproto.RunLease) obsproto.RunReport {
	rep := obsproto.RunReport{RunID: lease.ID, LeaseID: lease.LeaseID, State: obsproto.RunSuccess, Totals: []obsproto.RunTotal{}}
	useful := 0
	var parts []string
	if t.stopped != "" {
		parts = append(parts, t.stopped)
	}
	if t.failedBatches > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d batches failed (%s)", t.failedBatches, t.batches, strings.Join(t.reasons, "; ")))
	}
	if t.tooLarge > 0 {
		parts = append(parts, fmt.Sprintf("%d traces were too large to send to the runner", t.tooLarge))
	}
	for _, name := range t.evals {
		c := t.counts[name]
		total := obsproto.RunTotal{Evaluator: name, Total: c.scored + c.skipped + c.failed, Skipped: c.skipped, Failed: c.failed}
		if c.scored > 0 {
			mean := min(max(c.sum/float64(c.scored), 0), 1)
			total.Mean = &mean
		}
		rep.Totals = append(rep.Totals, total)
		useful += c.scored + c.skipped
		if c.failed > 0 {
			parts = append(parts, fmt.Sprintf("evaluator %q failed on %d of %d", name, c.failed, total.Total))
		}
	}
	if t.dropped > 0 {
		parts = append(parts, fmt.Sprintf("%d results from the runner failed the checks and were dropped", t.dropped))
	}
	rep.Error = cleanText(strings.Join(parts, "; "), "", maxRunError)
	if rep.Error != "" && useful == 0 {
		rep.State = obsproto.RunFailed
	}
	return rep
}
