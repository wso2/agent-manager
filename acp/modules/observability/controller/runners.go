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
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"
)

const (
	// jobLease is how long a handed-out batch is its runner's unless it renews.
	jobLease = 60 * time.Second
	// requestHold is how long a runner's request for work is held when there is none.
	requestHold = 50 * time.Second
	// maxBatchAttempts is how many times a batch is handed out before it fails.
	maxBatchAttempts = 3
	// leaseSweep is how often leases that ran out are looked for.
	leaseSweep = 5 * time.Second
	// maxRunnerRequest caps the body of a request for work.
	maxRunnerRequest = 4 << 10
	// maxRunnerID caps a runner's name.
	maxRunnerID = 128
	// minRunnerToken is the shortest runner token accepted.
	minRunnerToken = 32
)

// Why a batch came to nothing without an answer.
const (
	reasonNoRunner  = "no runner finished a batch in 3 tries"
	reasonBadAnswer = "the runner's answer to a batch was not the expected JSON"
	reasonTooLarge  = "the runner's answer to a batch was larger than the batch's results can be"
)

// batch is some of a run's traces, as one runner scores them at once.
type batch struct {
	run *runWork
	// body is the batch as a runner takes it: the evaluators, the judge connection and the traces.
	body json.RawMessage
	// traces are the batch's traces, to check the answer against.
	traces []sentTrace
	// maxRows is the most rows an honest answer has.
	maxRows int
	// attempts counts the times the batch was handed out.
	attempts int
}

// outcome is how a batch ended: with the runner's answer, or with reason.
type outcome struct {
	batch  *batch
	answer *runnerAnswer
	reason string
}

// jobLeaseState is one hand-out of a batch: the runner holds it until until.
type jobLeaseState struct {
	batch  *batch
	until  time.Time
	runner string
	// customCode says the runner can run custom code.
	customCode bool
}

// Runners hands the run worker's batches to the evaluation runners that ask for work, on the runner port. Every
// hand-out has a job ID of its own; a batch whose runner stops renewing, or reports it failed, goes back and is handed
// out again.
type Runners struct {
	// tokenSum is the SHA-256 of the runner token.
	tokenSum [sha256.Size]byte
	log      *slog.Logger
	now      func() time.Time
	// hold is how long a request for work waits; settable in tests.
	hold time.Duration

	mu sync.Mutex
	// ready are the batches waiting for a runner, oldest first.
	ready []*batch
	// leased are the batches handed out, by job ID.
	leased map[string]*jobLeaseState
	// changed is closed when a batch becomes ready.
	changed chan struct{}
	// waiters counts the requests for work being held.
	waiters int
	// asked is when a runner last asked for work or renewed a job.
	asked time.Time
	// customAsked is when a runner that can run custom code last asked for work or renewed a job.
	customAsked time.Time
	// wanted tells the run worker a runner waits and nothing is ready.
	wanted chan struct{}
}

// NewRunners serves runners that send token.
func NewRunners(token string, log *slog.Logger) (*Runners, error) {
	if len(token) < minRunnerToken {
		return nil, errors.New("the runner token is too short")
	}
	return &Runners{
		tokenSum: sha256.Sum256([]byte(token)), log: log, now: time.Now, hold: requestHold,
		leased: map[string]*jobLeaseState{}, changed: make(chan struct{}), wanted: make(chan struct{}, 1),
	}, nil
}

// Handler is the runner port: the three runner routes and nothing else. Every call needs the runner token.
func (r *Runners) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /runner/v1/jobs/request", r.withToken(r.request))
	mux.HandleFunc("POST /runner/v1/jobs/{job_id}/renew", r.withToken(r.renew))
	mux.HandleFunc("POST /runner/v1/jobs/{job_id}/result", r.withToken(r.result))
	return mux
}

// Sweep returns batches whose lease ran out, every leaseSweep until ctx ends.
func (r *Runners) Sweep(ctx context.Context) {
	t := time.NewTicker(leaseSweep)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.mu.Lock()
			r.expire()
			r.mu.Unlock()
		}
	}
}

// LastAsked is when a runner last asked for work or renewed a job; zero when none has since the start.
func (r *Runners) LastAsked() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.asked
}

// idle is how many held requests for work have no batch ready for them; below zero when more batches are ready than
// runners wait.
func (r *Runners) idle() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.waiters - len(r.ready)
}

// withToken runs h for a call that carries the runner token, and answers any other 401 with no detail.
func (r *Runners) withToken(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		sum := sha256.Sum256([]byte(bearer(req)))
		if subtle.ConstantTimeCompare(sum[:], r.tokenSum[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h(w, req)
	}
}

// jobRequest is a runner's request for work.
type jobRequest struct {
	RunnerID   string `json:"runner_id"`
	Python     string `json:"python"`
	CustomCode *bool  `json:"custom_code"`
}

// jobAnswer is a batch handed to a runner.
type jobAnswer struct {
	JobID        string          `json:"job_id"`
	LeaseSeconds int             `json:"lease_seconds"`
	Batch        json.RawMessage `json:"batch"`
}

// request serves POST /runner/v1/jobs/request: a batch, or 204 when none is ready within the hold.
func (r *Runners) request(w http.ResponseWriter, req *http.Request) {
	var ask jobRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxRunnerRequest)).Decode(&ask); err != nil || len(ask.RunnerID) > maxRunnerID {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), r.hold)
	defer cancel()
	// Only false marks a runner that can't run custom code.
	id, b := r.take(ctx, ask.RunnerID, ask.CustomCode == nil || *ask.CustomCode)
	if b == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	r.log.InfoContext(req.Context(), "observability-controller: a batch was handed to a runner",
		"runner", ask.RunnerID, "run", b.run.run.ID, "traces", len(b.traces), "attempt", b.attempts)
	writeJSON(w, http.StatusOK, jobAnswer{JobID: id, LeaseSeconds: int(jobLease / time.Second), Batch: b.body})
}

// renew serves POST /runner/v1/jobs/{job_id}/renew: the lease starts again, or 409 for a job that isn't on lease.
func (r *Runners) renew(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expire()
	l, ok := r.leased[req.PathValue("job_id")]
	if !ok {
		w.WriteHeader(http.StatusConflict)
		return
	}
	r.asked = r.now()
	if l.customCode {
		r.customAsked = r.asked
	}
	l.until = r.asked.Add(jobLease)
	w.WriteHeader(http.StatusOK)
}

// jobResult is a runner's result: the answer, or why the whole batch could not be scored.
type jobResult struct {
	Answer json.RawMessage `json:"answer"`
	Error  *string         `json:"error"`
}

// result serves POST /runner/v1/jobs/{job_id}/result: the job ends and its batch's answer goes to its run, or the batch
// goes back when its runner could not score it; 409 for a job that isn't on lease, which changes nothing.
func (r *Runners) result(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("job_id")
	b := r.held(id)
	if b == nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	limit := int64(min(maxRunnerAnswer, b.maxRows*maxRunnerRow)) + maxRunnerRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, req.Body, limit))
	out := outcome{batch: b}
	status := http.StatusOK
	var tooLarge *http.MaxBytesError
	var res jobResult
	switch {
	case errors.As(err, &tooLarge):
		out.reason, status = reasonTooLarge, http.StatusRequestEntityTooLarge
	case err != nil:
		// The upload broke: 408 has the runner send it again, and the job stays on lease for that.
		w.WriteHeader(http.StatusRequestTimeout)
		return
	case json.Unmarshal(raw, &res) != nil || (res.Error == nil) == (len(res.Answer) == 0):
		out.reason, status = reasonBadAnswer, http.StatusBadRequest
	case res.Error != nil:
		if !r.fail(id, "the runner could not score a batch: "+cleanText(*res.Error, b.run.key, maxRunnerReason)) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	default:
		if out.answer, err = readAnswer(res.Answer, b.maxRows); err != nil {
			out.reason, status = err.Error(), http.StatusBadRequest
		}
	}
	if !r.end(id, out) {
		w.WriteHeader(http.StatusConflict)
		return
	}
	w.WriteHeader(status)
}

// held is the batch of a job on lease, or nil.
func (r *Runners) held(jobID string) *batch {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expire()
	if l, ok := r.leased[jobID]; ok {
		return l.batch
	}
	return nil
}

// end ends a job on lease and hands its batch's outcome to its run; false when the job is no longer on lease.
func (r *Runners) end(jobID string, out outcome) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expire()
	if _, ok := r.leased[jobID]; !ok {
		return false
	}
	delete(r.leased, jobID)
	out.batch.run.outcomes <- out
	return true
}

// fail ends a job on lease whose runner could not score its batch: the batch is ready again, first in line, or fails
// with reason after its last attempt; false when the job is no longer on lease.
func (r *Runners) fail(jobID, reason string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expire()
	l, ok := r.leased[jobID]
	if !ok {
		return false
	}
	delete(r.leased, jobID)
	r.log.Warn("observability-controller: a runner could not score a batch", "runner", l.runner, "run", l.batch.run.run.ID, "attempt", l.batch.attempts, "reason", reason)
	if r.takeBack(l.batch, reason) {
		r.wake()
	}
	return true
}

// newJobID is a job ID no one can guess: 128 random bits in hex.
func newJobID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("no random bytes for a job ID: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// take hands the oldest ready batch that runner may take to it under a new job ID, waiting for one until ctx ends; nil
// when none came. A request whose caller has gone gets no batch.
func (r *Runners) take(ctx context.Context, runner string, customCode bool) (string, *batch) {
	r.mu.Lock()
	r.waiters++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.waiters--
		r.mu.Unlock()
	}()
	for {
		r.mu.Lock()
		r.asked = r.now()
		if customCode {
			r.customAsked = r.asked
		}
		r.expire()
		if i := r.next(customCode); i >= 0 && ctx.Err() == nil {
			b := r.ready[i]
			r.ready = slices.Delete(r.ready, i, i+1)
			b.attempts++
			id := newJobID()
			r.leased[id] = &jobLeaseState{batch: b, until: r.asked.Add(jobLease), runner: runner, customCode: customCode}
			r.mu.Unlock()
			return id, b
		}
		changed := r.changed
		r.mu.Unlock()
		select {
		case r.wanted <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return "", nil
		case <-changed:
		}
	}
}

// next is the place of the oldest ready batch for a runner, or -1. A runner that can't run custom code gets no batch
// with a custom code evaluator while one that can asked for work or renewed a job within jobLease. The caller holds
// the lock.
func (r *Runners) next(customCode bool) int {
	others := !customCode && r.now().Sub(r.customAsked) < jobLease
	for i, b := range r.ready {
		if !others || !b.run.customCode {
			return i
		}
	}
	return -1
}

// offer makes a batch ready for the next runner that asks.
func (r *Runners) offer(b *batch) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ready = append(r.ready, b)
	r.wake()
}

// wake lets the waiting requests look again; the caller holds the lock.
func (r *Runners) wake() {
	close(r.changed)
	r.changed = make(chan struct{})
}

// expire takes back each batch whose lease ran out: it is ready again, first in line, or has failed after its last
// attempt. The caller holds the lock.
func (r *Runners) expire() {
	now := r.now()
	back := false
	for id, l := range r.leased {
		if now.Before(l.until) {
			continue
		}
		delete(r.leased, id)
		r.log.Warn("observability-controller: a runner stopped renewing a batch", "runner", l.runner, "run", l.batch.run.run.ID, "attempt", l.batch.attempts)
		back = r.takeBack(l.batch, reasonNoRunner) || back
	}
	if back {
		r.wake()
	}
}

// takeBack makes a batch ready again, first in line, or fails it with reason after its last attempt; true when it is
// ready, and the caller then wakes the waiting requests. The caller holds the lock.
func (r *Runners) takeBack(b *batch, reason string) bool {
	if b.attempts >= maxBatchAttempts {
		b.run.outcomes <- outcome{batch: b, reason: reason}
		return false
	}
	r.ready = append([]*batch{b}, r.ready...)
	return true
}

// drop forgets a run's batches, ready or handed out: a later renewal or result of one gets 409.
func (r *Runners) drop(run *runWork) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ready = slices.DeleteFunc(r.ready, func(b *batch) bool { return b.run == run })
	for id, l := range r.leased {
		if l.batch.run == run {
			delete(r.leased, id)
		}
	}
}
