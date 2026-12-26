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
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modules/observability/catalog"
	"github.com/wso2/agent-manager/acp/modules/observability/store"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
)

// The run worker's defaults: the runner's own batch limits.
const (
	DefaultRunnerBatchTraces = 20
	DefaultRunnerBatchBytes  = 8 << 20
)

const (
	// runIdle is how often the worker looks for a run while a runner waits with nothing to score.
	runIdle = 5 * time.Second
	// runKeepEvery is how often a held run's lease is extended; a lease lasts 2 minutes.
	runKeepEvery = 30 * time.Second
	// reportMargin is how long before the run's deadline the scoring stops, so its end is saved in time.
	reportMargin = time.Minute
	// runTracePage is how many traces one trace-list query reads.
	runTracePage = 100
	// batchesAhead is how many batches of one run are ready or with runners at once.
	batchesAhead = 2
	// maxRunsAtOnce is how many runs one observability-controller scores at
	// once.
	maxRunsAtOnce = 4
	// endTimeout bounds saving a run's end.
	endTimeout = 30 * time.Second
	// kindLLMJudge is the kind of an evaluator that asks the judge.
	kindLLMJudge = "llm_judge"
)

// Why a run stops before its last batch.
var (
	errLeaseLost   = errors.New("the run's lease was lost")
	errTraceStore  = errors.New("the trace store could not be read")
	errScoreSave   = errors.New("did not save the run's scores")
	errRunDeadline = errors.New("the run reached its deadline")
	errModuleOff   = errors.New("acp refuses this plane")
)

// runFailure is why a run can't be scored at all; its text is the run's error.
type runFailure string

func (e runFailure) Error() string { return string(e) }

// WorkerSettings say how much one batch holds and which judge hosts runners may call.
type WorkerSettings struct {
	// BatchTraces is the most traces in one batch.
	BatchTraces int
	// BatchBytes is the most bytes in one batch's JSON.
	BatchBytes int
	// JudgeHosts are the hosts runners may call judges at; none refuses every judge.
	JudgeHosts JudgeHosts
}

// JudgeHosts are the controller.judge_hosts entries: exact host:port pairs, *.domain:port wildcards, or every host.
type JudgeHosts struct {
	exact map[string]bool
	// wildcards maps a port to the domains whose subdomains may be called on it, each with its leading dot.
	wildcards map[string][]string
	all       bool
}

// ParseJudgeHosts reads host:port, *.domain:port and * entries, the host lower-cased.
func ParseJudgeHosts(list []string) (JudgeHosts, error) {
	hosts := JudgeHosts{exact: map[string]bool{}, wildcards: map[string][]string{}}
	for _, h := range list {
		if h == "*" {
			hosts.all = true
			continue
		}
		host, port, err := net.SplitHostPort(h)
		if err != nil || host == "" || !validPort(port) {
			return JudgeHosts{}, fmt.Errorf("%q is not host:port", h)
		}
		host = strings.ToLower(host)
		if !strings.Contains(host, "*") {
			hosts.exact[net.JoinHostPort(host, port)] = true
			continue
		}
		domain, ok := strings.CutPrefix(host, "*.")
		if !ok || domain == "" || strings.Contains(domain, "*") || strings.HasPrefix(domain, ".") {
			return JudgeHosts{}, fmt.Errorf("%q: a * stands only for a whole first label, as in *.example.com:443, or alone", h)
		}
		hosts.wildcards[port] = append(hosts.wildcards[port], "."+domain)
	}
	return hosts, nil
}

// All reports whether every host may be called.
func (h JudgeHosts) All() bool { return h.all }

// Allows reports whether a lower-cased host:port may be called; a wildcard never matches an IP address.
func (h JudgeHosts) Allows(hostPort string) bool {
	if h.all || h.exact[hostPort] {
		return true
	}
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil || net.ParseIP(host) != nil {
		return false
	}
	return slices.ContainsFunc(h.wildcards[port], func(domain string) bool { return strings.HasSuffix(host, domain) })
}

// validPort is a port number from 1 to 65535.
func validPort(p string) bool {
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535 && strconv.Itoa(n) == p
}

// judgeHost is a judge address's lower-cased host:port, with the scheme's port when it names none.
func judgeHost(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[strings.ToLower(u.Scheme)]
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// RunWorker scores the waiting runs: it reads a run's traces, keeps batches of them ready for the runners that ask,
// checks each answer, saves its scores in the score store and the run's totals when it ends. It takes a run only
// while a runner waits for work, and needs no acp.
type RunWorker struct {
	db     *gorm.DB
	scores store.ScoreStore
	// storeName names the score store in a run's error.
	storeName string
	queue     runQueue
	settings  *Settings
	traces    store.TraceStore
	runners   *Runners
	// report sends acp the reports of ended runs.
	report func(context.Context) error
	// off reports whether acp refuses this plane: while it does, nothing is scored.
	off func() bool
	cfg WorkerSettings
	log *slog.Logger
	now func() time.Time
	// starting counts the runs taken that have no batch ready yet.
	starting atomic.Int32
	// pastRuns counts the past monitors' runs in hand.
	pastRuns atomic.Int32
	// idle, keepEvery and saveWaits are settable in tests.
	idle      time.Duration
	keepEvery time.Duration
	// saveWaits are the waits before a batch's scores are saved again; after the last the run fails.
	saveWaits []time.Duration
}

// NewRunWorker scores the runs in db for the runners that ask at runners, and saves their scores in scores, the store
// storeName names.
func NewRunWorker(db *gorm.DB, scores store.ScoreStore, storeName string, settings *Settings, traces store.TraceStore, runners *Runners,
	report func(context.Context) error, off func() bool, cfg WorkerSettings, log *slog.Logger,
) (*RunWorker, error) {
	if cfg.BatchTraces < 1 || cfg.BatchBytes < 1<<10 {
		return nil, errors.New("a batch needs at least 1 trace and 1 KiB")
	}
	return &RunWorker{
		db: db, scores: scores, storeName: storeName, queue: runQueue{db: db, now: dbx.Now}, settings: settings, traces: traces, runners: runners,
		report: report, off: off, cfg: cfg, log: log, now: dbx.Now, idle: runIdle, keepEvery: runKeepEvery,
		saveWaits: []time.Duration{10 * time.Second, 30 * time.Second},
	}, nil
}

// Run takes and scores runs until ctx ends, at most maxRunsAtOnce at once, and returns when the runs in hand stopped.
func (w *RunWorker) Run(ctx context.Context) {
	var working sync.WaitGroup
	defer working.Wait()
	slots := make(chan struct{}, maxRunsAtOnce)
	for {
		select {
		case <-ctx.Done():
			return
		case slots <- struct{}{}:
		}
		run := w.take(ctx)
		if run == nil {
			<-slots
			t := time.NewTimer(w.idle)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-w.runners.wanted:
				t.Stop()
			case <-t.C:
			}
			continue
		}
		working.Go(func() {
			defer func() { <-slots }()
			if run.Past {
				defer w.pastRuns.Add(-1)
			}
			w.work(ctx, *run)
		})
	}
}

// take takes the next waiting run, when a runner waits for work and acp doesn't refuse this plane; a past
// monitor's run only while fewer than maxPastRuns are in hand. nil when none.
func (w *RunWorker) take(ctx context.Context) *runRow {
	// A runner that waits is first given the batch of a run already taken.
	if w.off() || w.runners.idle() <= int(w.starting.Load()) {
		return nil
	}
	run, err := w.queue.claim(ctx, w.pastRuns.Load() < maxPastRuns)
	if err != nil && ctx.Err() == nil {
		w.log.ErrorContext(ctx, "observability-controller: taking a run failed", "error", err)
	}
	if run != nil {
		w.starting.Add(1)
		if run.Past {
			w.pastRuns.Add(1)
		}
	}
	return run
}

// runWork is a run while it is scored.
type runWork struct {
	run   runRow
	scope store.Scope
	// rate is the share of the window's traces the run scores.
	rate       float64
	evaluators []runEvaluator
	// judge is the judge connection, when an evaluator needs one; key is its key, never written anywhere.
	judge *runnerJudge
	key   string
	// customCode says an evaluator runs custom code, which a runner may have turned off.
	customCode bool
	// outcomes is how each of the run's batches ended; it holds as many as are out at once, so a send never waits.
	outcomes chan outcome
}

// runEvaluator is one evaluator of a run as a runner takes it. A built-in one runs from the library by Identifier; a
// custom one runs Source.
type runEvaluator struct {
	// Name is the evaluator's name in the monitor; scores and totals use it.
	Name       string `json:"name"`
	Identifier string `json:"identifier"`
	Builtin    bool   `json:"builtin"`
	// Kind is code or llm_judge.
	Kind string `json:"kind"`
	// Level is trace, agent or llm: what one score is for.
	Level string `json:"level"`
	// Source is a custom evaluator's Python code or judge prompt.
	Source string `json:"source,omitempty"`
	// Config is the evaluator's settings; a judge's empty model is the judge connection's.
	Config map[string]any `json:"config"`
	// DisplayName is the user's name for it, for the run's error; the runner doesn't get it.
	DisplayName string `json:"-"`
}

// runnerRequest is one batch: the run's evaluators, the judge connection and the traces.
type runnerRequest struct {
	Evaluators []runEvaluator    `json:"evaluators"`
	Judge      *runnerJudge      `json:"judge,omitempty"`
	Traces     []json.RawMessage `json:"traces"`
}

// runnerJudge is the judge connection as the runner takes it.
type runnerJudge struct {
	BaseURL      string `json:"baseUrl"`
	Model        string `json:"model"`
	APIKey       string `json:"apiKey"`
	APIKeyHeader string `json:"apiKeyHeader,omitempty"`
}

// plan is the run ready to score: its monitor's agent and sampling, and its evaluators with their source and, for LLM
// judges, the judge connection. A runFailure is a run that can't be scored.
func (w *RunWorker) plan(ctx context.Context, run runRow) (*runWork, error) {
	db := w.db.WithContext(ctx)
	var monitors []monitorCopy
	if err := db.Where("org_id = ? AND id = ?", run.OrgID, run.MonitorID).Find(&monitors).Error; err != nil {
		return nil, err
	}
	switch {
	case len(monitors) == 0:
		return nil, runFailure("the monitor no longer exists")
	case !run.TraceEnd.After(run.TraceStart):
		return nil, runFailure("the run's window is empty")
	case len(run.Evaluators) == 0:
		return nil, runFailure("the run has no evaluators")
	}
	mon := monitors[0]
	rw := &runWork{
		run: run, scope: store.Scope{OrgID: run.OrgID, ProjectID: mon.ProjectID, AgentID: mon.AgentID},
		rate: float64(mon.SamplingPPM) / 1e6, outcomes: make(chan outcome, batchesAhead),
	}
	if !(rw.rate > 0 && rw.rate <= 1) {
		return nil, runFailure("the monitor's sampling rate is not above 0 and at most 100%")
	}
	var custom []string
	for _, ev := range run.Evaluators {
		if catalog.Get(ev.Identifier) == nil {
			custom = append(custom, ev.Identifier)
		}
	}
	byID := map[string]evaluatorCopy{}
	if len(custom) > 0 {
		var rows []evaluatorCopy
		if err := db.Where("org_id = ? AND identifier IN ?", run.OrgID, custom).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, c := range rows {
			byID[c.Identifier] = c
		}
	}
	names := map[string]bool{}
	for _, ev := range run.Evaluators {
		e := runEvaluator{Name: ev.Name, Identifier: ev.Identifier, Config: maps.Clone(ev.Config), DisplayName: ev.DisplayName}
		if e.Config == nil {
			e.Config = map[string]any{}
		}
		if b := catalog.Get(ev.Identifier); b != nil {
			e.Builtin, e.Kind, e.Level = true, b.Type, b.Level
		} else if c, ok := byID[ev.Identifier]; ok {
			e.Kind, e.Level, e.Source = c.Kind, c.Level, c.Source
		} else {
			return nil, runFailure(fmt.Sprintf("the evaluator %q no longer exists", ev.Identifier))
		}
		switch {
		case e.Name == "" || names[e.Name]:
			return nil, runFailure("the run's evaluators' names are not unique")
		case e.Level != levelTrace && e.Level != levelAgent && e.Level != levelLLM:
			return nil, runFailure(fmt.Sprintf("the evaluator %q has no known level", ev.Identifier))
		}
		names[e.Name] = true
		rw.customCode = rw.customCode || (!e.Builtin && e.Kind != kindLLMJudge)
		if e.Kind == kindLLMJudge {
			if rw.judge == nil {
				conn, err := w.settings.Judge(ctx, run.OrgID)
				switch {
				case err != nil:
					return nil, err
				case conn == nil:
					return nil, runFailure("an evaluator is an LLM judge, but no judge connection is set: an ACP Admin sets it")
				case conn.APIKey == "":
					return nil, runFailure("the judge connection has no key: an ACP Admin sets it again")
				case !w.cfg.JudgeHosts.Allows(judgeHost(conn.BaseURL)):
					return nil, runFailure(fmt.Sprintf("the judge connection's host %s is not one this plane's runners may call: "+
						"whoever runs the plane adds it to controller.judge_hosts", judgeHost(conn.BaseURL)))
				}
				rw.judge, rw.key = &runnerJudge{BaseURL: conn.BaseURL, Model: conn.Model, APIKey: conn.APIKey, APIKeyHeader: conn.APIKeyHeader}, conn.APIKey
			}
			if model, _ := e.Config["model"].(string); model == "" {
				e.Config["model"] = rw.judge.Model
			}
		}
		rw.evaluators = append(rw.evaluators, e)
	}
	return rw, nil
}

// work scores one taken run and saves how it ended. A run it can't finish now is left: when its lease ends it is
// taken again, or fails after its last attempt.
func (w *RunWorker) work(ctx context.Context, run runRow) {
	log := w.log.With("run", run.ID, "monitor", run.MonitorID, "org", run.OrgID, "attempt", run.Attempts)
	started := sync.OnceFunc(func() { w.starting.Add(-1) })
	defer started()
	lease := ""
	if run.ClaimedBy != nil {
		lease = *run.ClaimedBy
	}
	rw, err := w.plan(ctx, run)
	var failure runFailure
	switch {
	case errors.As(err, &failure):
		log.WarnContext(ctx, "observability-controller: a monitor run can't be scored", "reason", failure.Error())
		w.end(ctx, run, lease, runFailed, failure.Error(), nil, log)
		return
	case err != nil:
		if ctx.Err() == nil {
			log.ErrorContext(ctx, "observability-controller: reading a run's settings failed; it runs again when its lease ends", "error", err)
		}
		return
	}
	runCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	defer w.runners.drop(rw)
	go w.keep(runCtx, run.ID, lease, stop, log)

	tally := newRunTally(rw)
	// The deadline counts from the run's first start, which claim sets.
	workCtx, cancel := context.WithDeadline(runCtx, run.StartedAt.Add(run.timeToRun()-reportMargin))
	err = w.score(workCtx, rw, tally, started, log)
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
	w.runners.drop(rw)
	switch {
	case err == nil:
	case errors.Is(err, context.Canceled):
		log.InfoContext(ctx, "observability-controller: stopped during a run; it runs again when its lease ends")
		return
	case errors.Is(err, errLeaseLost):
		log.WarnContext(ctx, "observability-controller: a run's lease was lost; the run is left to the queue")
		return
	case errors.Is(err, errModuleOff):
		log.WarnContext(ctx, "observability-controller: acp refused this plane during a run; the run is left to the queue")
		return
	case errors.Is(err, errRunDeadline):
		// Its saved scores stay and replace older ones of their traces; as it fails, its totals never count.
		tally.stopped, tally.failed = fmt.Sprintf("the run reached its deadline after %d traces", tally.traces), true
	case errors.Is(err, errScoreSave):
		// Its saved scores stay and replace older ones of their traces; as it fails, its totals never count.
		tally.stopped, tally.failed = err.Error(), true
	case run.Attempts < maxRunAttempts:
		log.WarnContext(ctx, "observability-controller: a run stopped; it runs again when its lease ends", "error", err)
		return
	default:
		tally.stopped, tally.failed = err.Error(), true
	}
	state, message, totals := tally.end()
	log.InfoContext(ctx, "observability-controller: a run was scored", "state", state, "traces", tally.traces, "batches", tally.batches,
		"scores", tally.saved, "dropped", tally.dropped)
	w.end(ctx, run, lease, state, message, totals, log)
}

// end saves how a run ended and has its report sent; the report goes later when acp is away.
func (w *RunWorker) end(ctx context.Context, run runRow, lease, state, message string, totals []runTotalRow, log *slog.Logger) {
	// A run scored as the process stops is still saved.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endTimeout)
	defer cancel()
	switch err := w.queue.finish(ctx, run.ID, lease, state, message, totals); {
	case errors.Is(err, errNotHeld):
		log.WarnContext(ctx, "observability-controller: a run's lease ended before its end was saved; it runs again")
		return
	case err != nil:
		log.ErrorContext(ctx, "observability-controller: saving a run's end failed; it runs again when its lease ends", "error", err)
		return
	}
	if err := w.report(ctx); err != nil && !errors.Is(err, errNotConnected) {
		log.WarnContext(ctx, "observability-controller: sending a run's report failed; it is sent again", "error", err)
	}
}

// keep extends the run's lease every keepEvery until ctx ends, and stops the run once the queue no longer holds it
// for this worker.
func (w *RunWorker) keep(ctx context.Context, runID, lease string, stop context.CancelCauseFunc, log *slog.Logger) {
	for sleep(ctx, w.keepEvery) {
		_, err := w.queue.extend(ctx, runID, lease)
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return
		case errors.Is(err, errNotHeld):
			stop(errLeaseLost)
			return
		default:
			log.WarnContext(ctx, "observability-controller: extending a run's lease failed; trying again", "error", err)
		}
	}
}

// score keeps up to batchesAhead of the run's batches ready or with runners, and takes each one's outcome, until the
// run's last batch ended. It calls started once the run's first batch is ready.
func (w *RunWorker) score(ctx context.Context, rw *runWork, t *runTally, started func(), log *slog.Logger) error {
	src, err := w.source(rw, t)
	if err != nil {
		return err
	}
	out := 0
	for {
		for out < batchesAhead {
			if w.off() {
				return errModuleOff
			}
			b, err := src.next(ctx, log)
			if err != nil {
				return err
			}
			if b == nil {
				break
			}
			w.runners.offer(b)
			started()
			out++
		}
		if out == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case o := <-rw.outcomes:
			out--
			if err := w.took(ctx, rw, o, t, log); err != nil {
				return err
			}
		}
	}
}

// took counts a batch's outcome: a batch that came to nothing fails its traces and saves its trace evaluators' error
// rows; an answer is checked and its scores saved, and counted once they are committed.
func (w *RunWorker) took(ctx context.Context, rw *runWork, o outcome, t *runTally, log *slog.Logger) error {
	t.batches++
	t.traces += len(o.batch.traces)
	if o.answer == nil {
		log.WarnContext(ctx, "observability-controller: a batch of a run failed", "traces", len(o.batch.traces), "reason", o.reason)
		t.batchFailed(o.reason, o.batch.traces)
		rows := failedRows(rw, o.batch.traces, o.reason, w.now())
		if err := w.save(ctx, rw.scope, rows, log); err != nil {
			return err
		}
		t.saved += len(rows)
		return nil
	}
	rows, counts := check(rw, o.batch.traces, o.answer, w.now(), log)
	if err := w.save(ctx, rw.scope, rows, log); err != nil {
		t.failAll(o.batch.traces)
		return err
	}
	t.add(counts)
	t.saved += len(rows)
	return nil
}

// save saves a batch's scores, again after each of saveWaits while the score store fails; errScoreSave, naming the
// store, when it still does after the last.
func (w *RunWorker) save(ctx context.Context, sc store.Scope, rows []store.Score, log *slog.Logger) error {
	if len(rows) == 0 {
		return nil
	}
	for i := 0; ; i++ {
		err := w.scores.WriteScores(ctx, sc, rows)
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case i >= len(w.saveWaits):
			log.ErrorContext(ctx, "observability-controller: the score store did not save a batch's scores", "store", w.storeName, "scores", len(rows), "tries", i+1, "error", err)
			return fmt.Errorf("the %s store %w", w.storeName, errScoreSave)
		}
		log.WarnContext(ctx, "observability-controller: saving a batch's scores failed; trying again", "scores", len(rows), "error", err)
		if !sleep(ctx, w.saveWaits[i]) {
			return ctx.Err()
		}
	}
}

// sentTrace is a trace as a batch sent it.
type sentTrace struct {
	id    string
	start time.Time
	// spans are the trace's span IDs.
	spans map[string]bool
	body  json.RawMessage
}

// hour is the hour, in UTC, the trace started in.
func (s sentTrace) hour() time.Time { return s.start.UTC().Truncate(time.Hour) }

// batchSource makes a run's batches one at a time: it reads the window's traces in pages, keeps those the sampling
// rate picks, and reads their spans as the batches need them.
type batchSource struct {
	w  *RunWorker
	rw *runWork
	t  *runTally
	// request is the batch without its traces, and baseSize its size.
	request  runnerRequest
	baseSize int
	cursor   string
	// picked are the page's traces not yet in a batch, built the batches made and not yet handed out, and done is
	// set after the last page.
	picked []store.Trace
	built  []*batch
	done   bool
}

// source is the run's batches.
func (w *RunWorker) source(rw *runWork, t *runTally) (*batchSource, error) {
	req := runnerRequest{Evaluators: rw.evaluators, Judge: rw.judge, Traces: []json.RawMessage{}}
	base, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return &batchSource{w: w, rw: rw, t: t, request: req, baseSize: len(base)}, nil
}

// next is the run's next batch, or nil after its last.
func (s *batchSource) next(ctx context.Context, log *slog.Logger) (*batch, error) {
	for {
		switch {
		case len(s.built) > 0:
			b := s.built[0]
			s.built = s.built[1:]
			return b, nil
		case len(s.picked) > 0:
			n := min(len(s.picked), s.w.cfg.BatchTraces)
			chunk := s.picked[:n]
			s.picked = s.picked[n:]
			if err := s.build(ctx, chunk, log); err != nil {
				return nil, err
			}
		case s.done:
			return nil, nil //nolint:nilnil // no batch left is a value, not a failure
		default:
			page, err := s.w.traces.QueryTraces(ctx, s.rw.scope, store.TraceQuery{
				StartTime: s.rw.run.TraceStart, EndTime: s.rw.run.TraceEnd, Limit: runTracePage, SortOrder: "asc", Cursor: s.cursor,
			})
			if err != nil {
				log.WarnContext(ctx, "observability-controller: reading a run's traces failed", "error", err)
				return nil, errTraceStore
			}
			for _, tr := range page.Traces {
				if sampled(tr.TraceID, s.rw.rate) {
					s.picked = append(s.picked, tr)
				}
			}
			s.cursor, s.done = page.NextCursor, page.NextCursor == ""
		}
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

// build reads a chunk's spans and makes as many batches of it as the batch size needs.
func (s *batchSource) build(ctx context.Context, chunk []store.Trace, log *slog.Logger) error {
	ids := make([]string, len(chunk))
	for i, tr := range chunk {
		ids[i] = tr.TraceID
	}
	pages, err := s.w.traces.QuerySpansByTrace(ctx, s.rw.scope, ids, store.SpanQuery{
		StartTime: s.rw.run.TraceStart, EndTime: s.rw.run.TraceEnd, Limit: maxExportSpans, SortOrder: "asc", IncludeAttributes: true,
	})
	if err != nil {
		log.WarnContext(ctx, "observability-controller: reading a run's spans failed", "error", err)
		return errTraceStore
	}
	var group []sentTrace
	size := s.baseSize
	for _, tr := range chunk {
		sent := sentTrace{id: tr.TraceID, start: tr.StartTime, spans: map[string]bool{}}
		full := FullTrace{TraceOverview: overview(tr), Spans: []Span{}}
		// A trace with more spans than one read returns would be scored cut short.
		cut := false
		if p := pages[tr.TraceID]; p != nil {
			cut = p.Total > len(p.Spans)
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
		if err != nil || cut || len(sent.spans) == 0 || s.baseSize+len(b)+1 > s.w.cfg.BatchBytes {
			s.t.tooLarge++
			s.t.traces++
			s.t.failAll([]sentTrace{sent})
			continue
		}
		if size+len(b)+1 > s.w.cfg.BatchBytes {
			s.built = append(s.built, s.batch(group))
			group, size = nil, s.baseSize
		}
		sent.body = b
		group = append(group, sent)
		size += len(b) + 1
	}
	if len(group) > 0 {
		s.built = append(s.built, s.batch(group))
	}
	return nil
}

// batch is group as one batch.
func (s *batchSource) batch(group []sentTrace) *batch {
	req := s.request
	req.Traces = make([]json.RawMessage, len(group))
	spans := 0
	for i, g := range group {
		req.Traces[i] = g.body
		spans += len(g.spans)
	}
	// The parts were marshalled before, so this can't fail.
	body, _ := json.Marshal(req)
	for i := range group {
		group[i].body = nil
	}
	// An honest answer has at most a row for each trace and span per evaluator, and one error per evaluator.
	return &batch{run: s.rw, body: body, traces: group, maxRows: len(s.rw.evaluators) * (len(group) + spans + 1)}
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

// tallyKey is what a run's totals are kept by: the evaluator, the scored spans' label and the hour their traces started in.
type tallyKey struct {
	evaluator, label string
	hour             time.Time
}

// evalCount is the results counted under one tallyKey.
type evalCount struct {
	scored, skipped, failed int
	sum                     float64
}

// batchTally is what one batch's answer counted.
type batchTally struct {
	counts  map[tallyKey]*evalCount
	dropped int
}

// count is the batch's count for key.
func (b *batchTally) count(evaluator, label string, tr *sentTrace) *evalCount {
	key := tallyKey{evaluator, label, tr.hour()}
	if b.counts[key] == nil {
		b.counts[key] = &evalCount{}
	}
	return b.counts[key]
}

// runTally is what a run did, for its totals and its error.
type runTally struct {
	rw            *runWork
	counts        map[tallyKey]*evalCount
	traces        int
	batches       int
	failedBatches int
	reasons       []string
	tooLarge      int
	dropped       int
	// saved is how many scores were saved.
	saved int
	// stopped is why the run ended before its last batch, if it did; failed makes it end as failed whatever it scored.
	stopped string
	failed  bool
}

func newRunTally(rw *runWork) *runTally {
	return &runTally{rw: rw, counts: map[tallyKey]*evalCount{}}
}

// add counts a batch whose scores were saved.
func (t *runTally) add(b batchTally) {
	for key, c := range b.counts {
		have := t.counts[key]
		if have == nil {
			have = &evalCount{}
			t.counts[key] = have
		}
		have.scored += c.scored
		have.skipped += c.skipped
		have.failed += c.failed
		have.sum += c.sum
	}
	t.dropped += b.dropped
}

// failAll counts each of traces as failed for every evaluator.
func (t *runTally) failAll(traces []sentTrace) {
	b := batchTally{counts: map[tallyKey]*evalCount{}}
	for i := range traces {
		for _, ev := range t.rw.evaluators {
			b.count(ev.Name, "", &traces[i]).failed++
		}
	}
	t.add(b)
}

// batchFailed counts a batch that came to nothing.
func (t *runTally) batchFailed(reason string, traces []sentTrace) {
	t.failedBatches++
	if !slices.Contains(t.reasons, reason) {
		t.reasons = append(t.reasons, reason)
	}
	t.failAll(traces)
}

// end is how the run ends: its state, an error in the worker's own words with counts and the run's evaluators' display
// names only, and its totals per evaluator, span label and hour.
func (t *runTally) end() (state, message string, totals []runTotalRow) {
	keys := slices.SortedFunc(maps.Keys(t.counts), func(a, b tallyKey) int {
		if c := strings.Compare(a.evaluator, b.evaluator); c != 0 {
			return c
		}
		if c := strings.Compare(a.label, b.label); c != 0 {
			return c
		}
		return a.hour.Compare(b.hour)
	})
	byName := map[string]runEvaluator{}
	for _, ev := range t.rw.evaluators {
		byName[ev.Name] = ev
	}
	for _, key := range keys {
		c, ev := t.counts[key], byName[key.evaluator]
		row := runTotalRow{
			OrgID: t.rw.run.OrgID, RunID: t.rw.run.ID, Name: key.evaluator, SpanLabel: key.label, Hour: key.hour,
			Identifier: ev.Identifier, Level: ev.Level, Total: c.scored + c.skipped + c.failed, Skipped: c.skipped, Failed: c.failed,
		}
		if c.scored > 0 {
			ppm := int(min(max(c.sum/float64(c.scored), 0), 1)*1e6 + 0.5)
			row.MeanPPM = &ppm
		}
		totals = append(totals, row)
	}
	var parts []string
	if t.stopped != "" {
		parts = append(parts, t.stopped)
	}
	if t.failedBatches > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d batches failed (%s)", t.failedBatches, t.batches, strings.Join(t.reasons, "; ")))
	}
	if t.tooLarge > 0 {
		parts = append(parts, fmt.Sprintf("%d traces were empty or too large to send to a runner", t.tooLarge))
	}
	useful := 0
	for _, e := range byEvaluator(totals) {
		useful += e.Total - e.Failed
		if e.Failed > 0 {
			parts = append(parts, fmt.Sprintf("evaluator %q failed on %d of %d", cmp.Or(byName[e.Name].DisplayName, e.Name), e.Failed, e.Total))
		}
	}
	if t.dropped > 0 {
		parts = append(parts, fmt.Sprintf("%d results from the runner failed the checks and were dropped", t.dropped))
	}
	message = cleanText(strings.Join(parts, "; "), t.rw.key, maxRunError-40)
	state = runSuccess
	if t.failed || (message != "" && useful == 0) {
		state = runFailed
	}
	return state, message, totals
}
