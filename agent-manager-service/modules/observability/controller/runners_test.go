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
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// runnerPort is a runner port on clock whose requests for work wait at most hold.
type runnerPort struct {
	runners *Runners
	srv     *httptest.Server
	token   string
}

func newRunnerPort(t *testing.T, clock *testClock, hold time.Duration) *runnerPort {
	t.Helper()
	p := &runnerPort{token: randomToken()}
	var err error
	p.runners, err = NewRunners(p.token, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	p.runners.now, p.runners.hold = clock.now, hold
	p.srv = httptest.NewServer(p.runners.Handler())
	t.Cleanup(p.srv.Close)
	return p
}

// handed is what a runner's request for work got: the status and the batch's body.
type handed struct {
	runner string
	status int
	batch  string
}

// ask asks for work as runner, with custom_code left out when customCode is nil, and sends what it got to out.
func (p *runnerPort) ask(t *testing.T, runner string, customCode *bool, out chan<- handed) {
	body, err := json.Marshal(jobRequest{RunnerID: runner, Python: "3.13", CustomCode: customCode})
	if err != nil {
		t.Error(err)
		return
	}
	if customCode == nil {
		body = bytes.Replace(body, []byte(`,"custom_code":null`), nil, 1)
	}
	req, err := http.NewRequest(http.MethodPost, p.srv.URL+"/runner/v1/jobs/request", bytes.NewReader(body))
	if err != nil {
		t.Error(err)
		return
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Error(err)
		return
	}
	raw, _ := io.ReadAll(resp.Body)
	if err := resp.Body.Close(); err != nil {
		t.Error(err)
	}
	var job jobAnswer
	_ = json.Unmarshal(raw, &job)
	out <- handed{runner: runner, status: resp.StatusCode, batch: string(job.Batch)}
}

// waiting reports whether n requests for work are held and a runner that can run custom code asked, if want says so.
func (p *runnerPort) waiting(n int, customAsked bool) func() bool {
	return func() bool {
		p.runners.mu.Lock()
		defer p.runners.mu.Unlock()
		return p.runners.waiters == n && p.runners.customAsked.IsZero() != customAsked
	}
}

// batchOf is a ready batch named name, of a run with or without a custom code evaluator.
func batchOf(name string, customCode bool) *batch {
	return &batch{run: &runWork{customCode: customCode}, body: json.RawMessage(`"` + name + `"`)}
}

// TestACustomCodeBatchGoesToARunnerThatCanRunCustomCode: with a runner that can run custom code and one that can't
// both asking, the batch with a custom code evaluator goes to the first and the other batch to the second. A runner
// that leaves custom_code out can run custom code.
func TestACustomCodeBatchGoesToARunnerThatCanRunCustomCode(t *testing.T) {
	p := newRunnerPort(t, &testClock{t: dbx.Now()}, 10*time.Second)
	off := false
	out := make(chan handed, 2)
	go p.ask(t, "with", nil, out)
	require.Eventually(t, p.waiting(1, true), 5*time.Second, 5*time.Millisecond)
	go p.ask(t, "without", &off, out)
	require.Eventually(t, p.waiting(2, true), 5*time.Second, 5*time.Millisecond)

	p.runners.offer(batchOf("custom", true))
	p.runners.offer(batchOf("plain", false))
	got := map[string]handed{}
	for range 2 {
		h := <-out
		got[h.runner] = h
	}
	assert.Equal(t, handed{runner: "with", status: http.StatusOK, batch: `"custom"`}, got["with"])
	assert.Equal(t, handed{runner: "without", status: http.StatusOK, batch: `"plain"`}, got["without"])
}

// TestOnlyARunnerWithoutCustomCodeGetsTheCustomCodeBatch: a runner that can't run custom code gets the batch with a
// custom code evaluator when no runner that can asked for work within a lease.
func TestOnlyARunnerWithoutCustomCodeGetsTheCustomCodeBatch(t *testing.T) {
	clock := &testClock{t: dbx.Now()}
	p := newRunnerPort(t, clock, 300*time.Millisecond)
	off := false
	out := make(chan handed, 1)

	// alone asks as a runner without custom code while the custom code batch is offered, and returns what it got; the
	// batch's run then ends.
	alone := func() handed {
		t.Helper()
		go p.ask(t, "without", &off, out)
		require.Eventually(t, func() bool {
			p.runners.mu.Lock()
			defer p.runners.mu.Unlock()
			return p.runners.waiters == 1
		}, 5*time.Second, 5*time.Millisecond)
		b := batchOf("custom", true)
		p.runners.offer(b)
		got := <-out
		p.runners.drop(b.run)
		return got
	}
	assert.Equal(t, handed{runner: "without", status: http.StatusOK, batch: `"custom"`}, alone(), "no runner can run custom code")

	go p.ask(t, "with", nil, out)
	assert.Equal(t, http.StatusNoContent, (<-out).status, "nothing is ready for it")
	clock.add(jobLease)
	assert.Equal(t, handed{runner: "without", status: http.StatusOK, batch: `"custom"`}, alone(),
		"the runner that can run custom code asked a lease ago")
}

// TestARunWithACustomCodeEvaluatorIsMarked: a run with a custom code evaluator is marked as one, and a run of
// built-ins is not.
func TestARunWithACustomCodeEvaluatorIsMarked(t *testing.T) {
	db := planeDB(t)
	w := &RunWorker{db: db, settings: newTestSettings(t, db).Settings}
	ctx := context.Background()
	custom := monitorWith(t, db)
	builtIn := addMonitor(t, db, orgOne, monitorFuture, nil, dbx.Now())
	for m, want := range map[*monitorCopy]bool{&custom: true, &builtIn: false} {
		rw, err := w.plan(ctx, runNow(t, db, addRun(t, db, *m, dbx.Now())))
		require.NoError(t, err)
		assert.Equal(t, want, rw.customCode, "monitor with %d evaluators", len(m.Evaluators))
	}
}
