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
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller/controllertest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// failingCleaner fails for one agent, for its first failures deletes when that is set, and deletes the rest from its store.
type failingCleaner struct {
	*memory.Store
	fail     string
	failures int
	mu       sync.Mutex
	calls    []string
}

func (c *failingCleaner) DeleteAgent(ctx context.Context, orgID, agentID string) error {
	c.mu.Lock()
	c.calls = append(c.calls, orgID+"/"+agentID)
	failed := 0
	for _, call := range c.calls {
		if strings.HasSuffix(call, "/"+c.fail) {
			failed++
		}
	}
	c.mu.Unlock()
	if agentID == c.fail && (c.failures == 0 || failed <= c.failures) {
		return errors.New("store down")
	}
	return c.Store.DeleteAgent(ctx, orgID, agentID)
}

// agentDeleted is an agent.deleted message for agent of org.
func agentDeleted(id, org, agent string) obsproto.Message {
	body, _ := json.Marshal(obsproto.AgentDeleted{OrgID: org, AgentID: agent})
	return obsproto.Message{ID: id, Kind: obsproto.KindAgentDeleted, Body: body}
}

// TestDeleterDeletesTheNamedAgentsSpans: a message deletes its organization's agent, fails when the store does, and is dropped when it names none.
func TestDeleterDeletesTheNamedAgentsSpans(t *testing.T) {
	cleaner := &failingCleaner{Store: memory.New(), fail: "y"}
	traces := cleaner.Store
	traces.Add(store.Scope{OrgID: "org-a", AgentID: "x"}, store.Trace{TraceID: "tx"}, store.SpanDetails{SpanID: "s"})
	traces.Add(store.Scope{OrgID: "org-b", AgentID: "x"}, store.Trace{TraceID: "ty"}, store.SpanDetails{SpanID: "s"})
	log, logs := jsonLog()
	d := NewDeleter(cleaner, log)
	ctx := context.Background()
	if err := d.AgentDeleted(ctx, agentDeleted("m1", "org-a", "x")); err != nil {
		t.Fatal(err)
	}
	if err := d.AgentDeleted(ctx, agentDeleted("m2", "org-b", "y")); err == nil {
		t.Error("a delete the store failed was reported done")
	} else if !strings.Contains(err.Error(), "agent y in organization org-b") || !strings.Contains(err.Error(), "store down") {
		t.Errorf("a failed delete's error = %q, want the agent, its organization and the store's error", err)
	}
	for name, body := range map[string]string{"no agent": `{"orgId":"org-a"}`, "no organization": `{"agentId":"x"}`, "not JSON": `x`} {
		if err := d.AgentDeleted(ctx, obsproto.Message{ID: "m3", Kind: obsproto.KindAgentDeleted, Body: json.RawMessage(body)}); err != nil {
			t.Errorf("%s: %v, want the message dropped, not tried again", name, err)
		}
	}
	if !slices.Equal(cleaner.calls, []string{"org-a/x", "org-b/y"}) {
		t.Errorf("deleted %v, want each message's organization and agent", cleaner.calls)
	}
	for org, want := range map[string]int{"org-a": 0, "org-b": 1} {
		page, err := traces.QueryTraces(ctx, store.Scope{OrgID: org, AgentID: "x"}, store.TraceQuery{})
		if err != nil || len(page.Traces) != want {
			t.Errorf("%s: agent x has %d traces (%v), want %d", org, len(page.Traces), err, want)
		}
	}
	if strings.Contains(logs.String(), "store down") {
		t.Errorf("the deleter logged the store's error itself:\n%s", logs.String())
	}
}

// TestDeletedAgentsScoresAreGone: an agent.deleted message deletes the agent's scores and keeps other agents' and
// other organizations'; deleting it again succeeds.
func TestDeletedAgentsScoresAreGone(t *testing.T) {
	ctx, cleaner, monitor := context.Background(), memory.New(), uuid.NewString()
	gone := store.Scope{OrgID: uuid.NewString(), ProjectID: uuid.NewString(), AgentID: uuid.NewString()}
	sameOrg, otherOrg := gone, gone
	sameOrg.AgentID, otherOrg.OrgID = uuid.NewString(), uuid.NewString()
	scopes := []store.Scope{gone, gone, sameOrg, otherOrg}
	half := 0.5
	for n, sc := range scopes {
		require.NoError(t, cleaner.WriteScores(ctx, sc, []store.Score{{
			MonitorID: monitor, RunID: uuid.NewString(), RunCreatedAt: testNow, Evaluator: "Speed", Level: levelTrace,
			TraceID: traceID(n), TraceStart: testNow, ScoredAt: testNow, Value: &half,
		}}))
	}
	left := func() []string {
		var ids []string
		for n, sc := range scopes {
			rows, err := cleaner.TraceScores(ctx, sc, []string{monitor}, []string{traceID(n)}, time.Time{}, time.Time{})
			require.NoError(t, err)
			for _, r := range rows {
				ids = append(ids, r.TraceID)
			}
		}
		return ids
	}
	d := NewDeleter(cleaner, slog.New(slog.DiscardHandler))
	for range 2 {
		require.NoError(t, d.AgentDeleted(ctx, agentDeleted(uuid.NewString(), gone.OrgID, gone.AgentID)))
		assert.Equal(t, []string{traceID(2), traceID(3)}, left())
	}
}

// TestMessageWithNoHandlerWaitsInAmpAPI: a kind of message no handler is set for is left unconfirmed, and logged.
func TestMessageWithNoHandlerWaitsInAmpAPI(t *testing.T) {
	f, c, logs := newFakeAmp(t)
	run(t, c)
	ws := f.accepted(t)
	if err := ws.WriteJSON(work("m1")); err != nil {
		t.Fatal(err)
	}
	f.silent(t, "a message with no handler is not confirmed")
	if !strings.Contains(logs.String(), "it waits in amp-api") {
		t.Errorf("the unhandled message was not logged:\n%s", logs.String())
	}
}

// TestAgentDeleteWithNoCleanerDropsTheMonitorsAndWaits: with no cleaner login, agent.deleted still drops the agent's
// monitors, but is not confirmed, so it waits in amp-api for a cleaner login. Nothing is logged for it, and the next
// connection handles it again.
func TestAgentDeleteWithNoCleanerDropsTheMonitorsAndWaits(t *testing.T) {
	ts := newTestSettings(t, planeDB(t))
	m, other := futureMonitor(orgOne, 60), futureMonitor(orgOne, 60)
	require.NoError(t, ts.copy(t, 1, obsproto.Settings{Monitors: []obsproto.Monitor{m, other}}))
	gone := func(id string) func() bool {
		return func() bool {
			var n int64
			return ts.db.Model(&monitorCopy{}).Where("id = ?", id).Count(&n).Error == nil && n == 0
		}
	}
	f, c, logs := newFakeAmp(t)
	c.Handle(obsproto.KindAgentDeleted, AgentDeletes(ts.Settings, nil))
	run(t, c)
	ws := f.accepted(t)
	msg := agentDeleted("m1", orgOne, m.AgentID)
	require.NoError(t, ws.WriteJSON(msg))
	require.Eventually(t, gone(m.ID), 5*time.Second, 10*time.Millisecond, "the agent's monitor is dropped")
	f.silent(t, "a delete with no cleaner is not confirmed")
	assert.NotNil(t, ts.monitor(t, other.ID), "another agent's monitor stays")

	again := m
	again.ID = uuid.NewString()
	require.NoError(t, ts.change(t, 2, monitorChange(again)))
	_ = ws.Close()
	ws = f.accepted(t)
	require.NoError(t, ws.WriteJSON(msg))
	require.Eventually(t, gone(again.ID), 5*time.Second, 10*time.Millisecond, "the next connection handles it again")
	f.silent(t, "still not confirmed")
	assert.NotContains(t, logs.String(), "handling a message from amp-api failed")
	assert.NotContains(t, logs.String(), "it waits in amp-api")
}

// TestDeleterOverTheChannel: an agent.deleted message deletes the agent's spans and is confirmed, a failed delete is tried again, and a repeat deletes nothing twice.
func TestDeleterOverTheChannel(t *testing.T) {
	f, c, _ := newFakeAmp(t)
	cleaner := &failingCleaner{Store: memory.New(), fail: "y", failures: 2}
	cleaner.Add(store.Scope{OrgID: "org-a", AgentID: "x"}, store.Trace{TraceID: "tx"}, store.SpanDetails{SpanID: "s"})
	c.Handle(obsproto.KindAgentDeleted, NewDeleter(cleaner, slog.New(slog.DiscardHandler)).AgentDeleted)
	run(t, c)
	ws := f.accepted(t)
	confirmed := map[string]int{}
	for _, batch := range [][]obsproto.Message{
		{agentDeleted("m1", "org-a", "x")},
		{agentDeleted("m2", "org-a", "y"), agentDeleted("m1", "org-a", "x")},
	} {
		for _, msg := range batch {
			if err := ws.WriteJSON(msg); err != nil {
				t.Fatal(err)
			}
		}
		for range batch {
			msg := f.sent(t)
			if msg.Kind != obsproto.KindConfirm {
				t.Fatalf("the plane sent a %s, want only confirmations", msg.Kind)
			}
			confirmed[msg.ID]++
		}
	}
	f.silent(t, "every message is confirmed")
	if confirmed["m1"] != 2 || confirmed["m2"] != 1 {
		t.Errorf("confirmations = %v, want m1 twice (once for its repeat) and m2 once it was deleted", confirmed)
	}
	cleaner.mu.Lock()
	defer cleaner.mu.Unlock()
	if !slices.Equal(cleaner.calls, []string{"org-a/x", "org-a/y", "org-a/y", "org-a/y"}) {
		t.Errorf("deleted %v, want x once and y until the store took it", cleaner.calls)
	}
	page, err := cleaner.QueryTraces(context.Background(), store.Scope{OrgID: "org-a", AgentID: "x"}, store.TraceQuery{})
	if err != nil || len(page.Traces) != 0 {
		t.Errorf("agent x's traces after its delete: %v, %v", page, err)
	}
}

// emptyStore reads no traces and has no newest-span method.
type emptyStore struct{ store.TraceStore }

// brokenStore answers every newest-span query with an error holding text a
// report must not carry.
type brokenStore struct {
	store.TraceStore
	err error
}

func (b brokenStore) NewestSpan(context.Context, time.Time, time.Time) (time.Time, error) {
	return time.Time{}, b.err
}

// stoppingStore ends the reporter's context while its newest-span query runs.
type stoppingStore struct {
	store.TraceStore
	stop context.CancelFunc
}

func (s stoppingStore) NewestSpan(ctx context.Context, _, _ time.Time) (time.Time, error) {
	s.stop()
	return time.Time{}, ctx.Err()
}

// TestReporterSendsNoReportOnceStopped: a report whose store check was cut short by the stop is not sent.
func TestReporterSendsNoReportOnceStopped(t *testing.T) {
	f, c, _ := newFakeAmp(t)
	keys := loadKeys(t, controllertest.NewSigner(t, "k1"))
	run(t, c)
	f.accepted(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	NewReporter(c, "memory", stoppingStore{stop: cancel}, keys, slog.New(slog.DiscardHandler)).Run(ctx)
	f.silent(t, "a report made while stopping")
}

// TestReporterReportsOnceConnected: the first report follows the channel opening, not the report interval, and goes on the channel.
func TestReporterReportsOnceConnected(t *testing.T) {
	f, c, _ := newFakeAmp(t)
	keys := loadKeys(t, controllertest.NewSigner(t, "k1"))
	r := NewReporter(c, "memory", memory.New(), keys, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Run(ctx)
	time.Sleep(100 * time.Millisecond)
	run(t, c)
	msg := f.sent(t)
	var rep obsproto.Report
	if err := json.Unmarshal(msg.Body, &rep); err != nil || msg.Kind != obsproto.KindHealthReport || msg.ID != "" || rep.Store != "memory" {
		t.Fatalf("the plane sent %s %s (%v), want a health.report of the memory store that asks for no confirmation", msg.Kind, msg.Body, err)
	}
}

func TestReporterReportsAggregatesOnly(t *testing.T) {
	_, c, _ := newFakeAmp(t)
	core := controllertest.NewSigner(t, "k1")
	keys := loadKeys(t, core)
	now := time.Now()
	traces := memory.New()
	traces.Add(botScope, store.Trace{TraceID: "t"}, store.SpanDetails{SpanID: "s", StartTime: now.Add(-time.Hour), Attributes: map[string]any{"prompt": "secret-span-content"}})
	r := NewReporter(c, "memory", traces, keys, slog.New(slog.DiscardHandler))
	r.now = func() time.Time { return now }

	rep := r.report(context.Background())
	if rep.Store != "memory" || rep.StoreReachable == nil || !*rep.StoreReachable || rep.NewestSpan == nil ||
		!rep.NewestSpan.Equal(now.Add(-time.Hour)) || rep.Error != "" || rep.KeysAgeSeconds < 0 || rep.KeysAgeSeconds > 60 {
		t.Errorf("report = %+v", rep)
	}
	b, _ := json.Marshal(rep)
	if bytes.Contains(b, []byte("secret-span-content")) {
		t.Errorf("the report holds span content: %s", b)
	}

	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"refused":   {errors.New("Code: 516. DB::Exception: amp_reader: Authentication failed, password secret-pw"), obsproto.ErrorUnreachable},
		"timed out": {fmt.Errorf("query: %w", context.DeadlineExceeded), obsproto.ErrorTimeout},
	} {
		r.traces = brokenStore{err: tc.err}
		rep := r.report(context.Background())
		b, _ := json.Marshal(rep)
		if rep.StoreReachable == nil || *rep.StoreReachable || rep.Error != tc.want || bytes.Contains(b, []byte("secret-pw")) {
			t.Errorf("%s: report = %s, want unreachable with the code %s only", name, b, tc.want)
		}
	}
	r.traces = emptyStore{}
	if rep := r.report(context.Background()); rep.StoreReachable != nil || rep.NewestSpan != nil {
		t.Errorf("a store with no check: report = %+v, want no reachability claimed", rep)
	}
	keys.set(keys.keys, now.Add(-90*time.Second))
	if rep := r.report(context.Background()); rep.KeysAgeSeconds != 90 {
		t.Errorf("keys fetched 90 s ago: age = %d, want 90", rep.KeysAgeSeconds)
	}
	r.now = func() time.Time { return keys.checkedAt().Add(-5 * time.Second) }
	if rep := r.report(context.Background()); rep.KeysAgeSeconds != 0 {
		t.Errorf("keys fetched after now: age = %d, want 0", rep.KeysAgeSeconds)
	}
}

// TestReporterReportsTheRunnerAndTheWaitingRuns: a report says how long ago a runner last asked for work, or nothing
// when none has, and how many runs wait for a runner.
func TestReporterReportsTheRunnerAndTheWaitingRuns(t *testing.T) {
	_, c, _ := newFakeAmp(t)
	db := planeDB(t)
	runners, err := NewRunners(randomToken(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	r := NewReporter(c, "memory", emptyStore{}, NewKeys(), slog.New(slog.DiscardHandler)).ReportRuns(runners, db)
	r.now = func() time.Time { return now }
	if rep := r.report(context.Background()); rep.RunnerAskedAgeSeconds != nil || rep.RunsWaiting == nil || *rep.RunsWaiting != 0 {
		t.Errorf("no runner and no run: report = %+v", rep)
	}
	m := addMonitor(t, db, uuid.NewString(), monitorFuture, at(now), now)
	addRun(t, db, m, now)
	addRun(t, db, m, now.Add(time.Second))
	scored := addRun(t, db, m, now.Add(2*time.Second))
	if err := db.Model(&runRow{}).Where("id = ?", scored).Update("state", runSuccess).Error; err != nil {
		t.Fatal(err)
	}
	runners.now = func() time.Time { return now.Add(-40 * time.Second) }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runners.take(ctx, "runner-1", true)
	rep := r.report(context.Background())
	if rep.RunnerAskedAgeSeconds == nil || *rep.RunnerAskedAgeSeconds != 40 || rep.RunsWaiting == nil || *rep.RunsWaiting != 2 {
		t.Errorf("a runner asked 40 s ago and 2 runs wait: report = %+v", rep)
	}
}

// TestReporterCountsKeysNeverFetched: while the keys that check user tokens
// never arrive, the reported age grows from start; once they arrive, their
// fetch's age is reported.
func TestReporterCountsKeysNeverFetched(t *testing.T) {
	_, c, _ := newFakeAmp(t)
	keys := NewKeys()
	r := NewReporter(c, "memory", emptyStore{}, keys, slog.New(slog.DiscardHandler))
	start := keys.checkedAt()
	if since := time.Since(start); since < 0 || since > time.Minute {
		t.Fatalf("keys never fetched count from %v, want when they were made", start)
	}
	for _, after := range []time.Duration{time.Minute, 11 * time.Minute} {
		now := start.Add(after)
		r.now = func() time.Time { return now }
		if got := r.report(context.Background()).KeysAgeSeconds; got != int64(after.Seconds()) {
			t.Errorf("%v after start: age = %d, want %d", after, got, int64(after.Seconds()))
		}
	}
	keys.set(loadKeys(t, controllertest.NewSigner(t, "k1")).keys, r.now().Add(-10*time.Second))
	if got := r.report(context.Background()).KeysAgeSeconds; got != 10 {
		t.Errorf("keys just fetched: age = %d, want 10", got)
	}
}
