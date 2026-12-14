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
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// testCredential is the credential the tests' session presents.
const testCredential = "cred-id.s3cret-credential"

// fakeCore answers heartbeats and the module's internal routes over TLS.
type fakeCore struct {
	srv *httptest.Server

	mu         sync.Mutex
	beatStatus int
	beatError  string
	callStatus int
	heartbeats []map[string]string
	auth       []string
	leases     []obsproto.LeaseResponse
	done       []obsproto.DoneRequest
	reports    []obsproto.Report
	keyLeases  []obsproto.KeyLeaseResponse
	keysDone   []obsproto.KeyDoneRequest
	// endpoints, when set, replace the URLs the heartbeat gives.
	endpoints map[string]string
	// org is the organization the heartbeat's tokens name, "" for none;
	// token is the last one it gave.
	org   string
	token string
	// opaque makes the heartbeat give a token that isn't a JWT.
	opaque bool
}

// workloadToken is a token like the core's, naming org, signed with a key
// made for the call: the session reads it without checking it.
func workloadToken(org string) string {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		panic(err)
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "observability-query", "org_id": org, "exp": time.Now().Add(time.Minute).Unix(),
	}).SignedString(secret)
	if err != nil {
		panic(err)
	}
	return tok
}

// lastToken is the last token the heartbeat gave.
func (f *fakeCore) lastToken() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.token
}

// newFakeCore starts a fake core and a session that trusts its certificate.
func newFakeCore(t *testing.T) (*fakeCore, *Session, *bytes.Buffer) {
	t.Helper()
	f := &fakeCore{beatStatus: http.StatusOK, beatError: "module_inactive", callStatus: http.StatusOK}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /hb", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.heartbeats = append(f.heartbeats, body)
		if f.beatStatus != http.StatusOK {
			w.WriteHeader(f.beatStatus)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": f.beatError})
			return
		}
		endpoints := map[string]string{
			"rest": f.srv.URL + "/m/observability/internal", obsproto.EndpointLease: f.srv.URL + "/lease",
			obsproto.EndpointDone: f.srv.URL + "/done", obsproto.EndpointReport: f.srv.URL + "/report",
			obsproto.EndpointKeysLease: f.srv.URL + "/key-lease", obsproto.EndpointKeysDone: f.srv.URL + "/key-done",
		}
		if f.endpoints != nil {
			endpoints = f.endpoints
		}
		f.token = workloadToken(f.org)
		if f.opaque {
			f.token = "opaque-" + f.token[:8]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"token": f.token, "endpoints": endpoints})
	})
	internal := func(handle func(w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.auth = append(f.auth, r.Header.Get("Authorization"))
			status := f.callStatus
			f.mu.Unlock()
			if status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
			handle(w, r)
		}
	}
	mux.HandleFunc("POST /lease", internal(func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		resp := obsproto.LeaseResponse{Tasks: []obsproto.DeleteTask{}}
		if len(f.leases) > 0 {
			resp, f.leases = f.leases[0], f.leases[1:]
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	mux.HandleFunc("POST /done", internal(func(w http.ResponseWriter, r *http.Request) {
		var d obsproto.DoneRequest
		_ = json.NewDecoder(r.Body).Decode(&d)
		f.mu.Lock()
		f.done = append(f.done, d)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /report", internal(func(w http.ResponseWriter, r *http.Request) {
		var rep obsproto.Report
		_ = json.NewDecoder(r.Body).Decode(&rep)
		f.mu.Lock()
		f.reports = append(f.reports, rep)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /key-lease", internal(func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		resp := obsproto.KeyLeaseResponse{Tasks: []obsproto.KeyTask{}}
		if len(f.keyLeases) > 0 {
			resp, f.keyLeases = f.keyLeases[0], f.keyLeases[1:]
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	mux.HandleFunc("POST /key-done", internal(func(w http.ResponseWriter, r *http.Request) {
		var d obsproto.KeyDoneRequest
		_ = json.NewDecoder(r.Body).Decode(&d)
		f.mu.Lock()
		f.keysDone = append(f.keysDone, d)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(f.srv.Close)
	client, err := CoreClient(f.srv.URL+"/hb", false)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(f.srv.Certificate())
	client.Transport.(*http.Transport).TLSClientConfig.RootCAs = roots
	var logs bytes.Buffer
	return f, NewSession(f.srv.URL+"/hb", testCredential, "q-1", "test", client, slog.New(slog.NewJSONHandler(&logs, nil))), &logs
}

func (f *fakeCore) set(beat, call int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.beatStatus, f.callStatus = beat, call
}

func TestSessionHeartbeatsThenCallsWithItsToken(t *testing.T) {
	f, s, _ := newFakeCore(t)
	ctx := context.Background()
	if err := s.Call(ctx, obsproto.EndpointLease, obsproto.LeaseRequest{Max: 1}, nil); !errors.Is(err, errStandBy) {
		t.Fatalf("a call before any heartbeat = %v, want standing by", err)
	}
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"credential": testCredential, "instance": "q-1", "protocol": obsproto.Protocol, "version": "test"}
	if got := f.heartbeats[0]; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("heartbeat = %v, want %v", got, want)
	}
	var lease obsproto.LeaseResponse
	if err := s.Call(ctx, obsproto.EndpointLease, obsproto.LeaseRequest{Max: 1}, &lease); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.auth, []string{"Bearer " + f.lastToken()}) {
		t.Errorf("internal call's Authorization = %q, want the workload token", f.auth)
	}
}

// TestSessionSaysOnceWhenItsCredentialIsRefused: a credential the core
// doesn't hold is logged once each time it starts being refused, and a
// module the core has disabled is not taken for one.
func TestSessionSaysOnceWhenItsCredentialIsRefused(t *testing.T) {
	const refused = "amp-api doesn't accept observability-query's credential; rerun observability-credential"
	f, s, logs := newFakeCore(t)
	ctx := context.Background()
	f.mu.Lock()
	f.beatStatus, f.beatError = http.StatusUnauthorized, obsproto.CredentialRefused
	f.mu.Unlock()
	for range 3 {
		if err := s.beat(ctx); err == nil {
			t.Fatal("a refused heartbeat succeeded")
		}
	}
	if n := strings.Count(logs.String(), refused); n != 1 {
		t.Errorf("three refused heartbeats logged it %d times, want once:\n%s", n, logs.String())
	}
	f.set(http.StatusOK, http.StatusOK)
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.beatStatus = http.StatusUnauthorized
	f.mu.Unlock()
	_ = s.beat(ctx)
	if n := strings.Count(logs.String(), refused); n != 2 {
		t.Errorf("refused again after connecting: logged %d times, want twice", n)
	}
	f.mu.Lock()
	f.beatError = "module_inactive"
	f.mu.Unlock()
	logs.Reset()
	_ = s.beat(ctx)
	if strings.Contains(logs.String(), refused) {
		t.Errorf("a disabled module was logged as a refused credential:\n%s", logs.String())
	}
}

// TestSessionStandsBy: a refused heartbeat leaves no token, and a call the
// core refuses drops the token and asks for a heartbeat at once.
func TestSessionStandsBy(t *testing.T) {
	f, s, logs := newFakeCore(t)
	ctx := context.Background()
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	f.set(http.StatusOK, http.StatusUnauthorized)
	if err := s.Call(ctx, obsproto.EndpointReport, obsproto.Report{}, nil); !errors.Is(err, errStandBy) {
		t.Fatalf("a refused call = %v, want standing by", err)
	}
	select {
	case <-s.kick:
	default:
		t.Error("a refused call asked for no heartbeat")
	}
	// A route the core lacks is an error, not a reason to drop the token.
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	f.set(http.StatusOK, http.StatusNotFound)
	if err := s.Call(ctx, obsproto.EndpointReport, obsproto.Report{}, nil); err == nil || errors.Is(err, errStandBy) {
		t.Errorf("a 404 = %v, want an error that keeps the token", err)
	}
	f.set(http.StatusOK, http.StatusOK)
	if err := s.Call(ctx, obsproto.EndpointReport, obsproto.Report{}, nil); err != nil {
		t.Errorf("the next call after a 404 = %v, want the same token used", err)
	}
	f.set(http.StatusUnauthorized, http.StatusOK)
	if err := s.beat(ctx); err == nil {
		t.Fatal("a refused heartbeat succeeded")
	}
	if err := s.Call(ctx, obsproto.EndpointReport, obsproto.Report{}, nil); !errors.Is(err, errStandBy) {
		t.Errorf("a call after a refused heartbeat = %v, want standing by", err)
	}
	if strings.Contains(logs.String(), testCredential) || strings.Contains(logs.String(), f.lastToken()) {
		t.Errorf("the session logged its credential or token:\n%s", logs.String())
	}
}

// TestSessionSendsTheTokenOnlyOverHTTPS: an endpoint the heartbeat gives as
// plain http, or with a login in its URL, gets no request and no token.
func TestSessionSendsTheTokenOnlyOverHTTPS(t *testing.T) {
	var hits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer plain.Close()
	f, s, _ := newFakeCore(t)
	withLogin := strings.Replace(f.srv.URL, "https://", "https://u:s3cret@", 1) + "/report"
	f.endpoints = map[string]string{obsproto.EndpointReport: plain.URL + "/report", obsproto.EndpointLease: withLogin}
	ctx := context.Background()
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{obsproto.EndpointReport, obsproto.EndpointLease} {
		err := s.Call(ctx, endpoint, obsproto.Report{}, nil)
		if err == nil || errors.Is(err, errStandBy) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: Call = %v, want a refusal that names no login", endpoint, err)
		}
	}
	if hits.Load() != 0 || len(f.auth) != 0 {
		t.Errorf("the http endpoint got %d requests and the login endpoint %d; want none", hits.Load(), len(f.auth))
	}
}

func TestBackoffGrowsToTheCap(t *testing.T) {
	for n, max := range map[int]time.Duration{1: minRetry, 2: 2 * minRetry, 3: 4 * minRetry, 20: maxRetry} {
		if d := backoff(n); d < max/2 || d > max {
			t.Errorf("backoff(%d) = %s, want between %s and %s", n, d, max/2, max)
		}
	}
}

// failingCleaner fails for one agent and deletes the rest from its store.
type failingCleaner struct {
	*memory.Store
	fail  string
	mu    sync.Mutex
	calls []string
}

func (c *failingCleaner) DeleteAgent(ctx context.Context, orgID, agentID string) error {
	c.mu.Lock()
	c.calls = append(c.calls, orgID+"/"+agentID)
	c.mu.Unlock()
	if agentID == c.fail {
		return errors.New("store down")
	}
	return c.Store.DeleteAgent(ctx, orgID, agentID)
}

// TestDeleterMarksDoneOnlyWhatItDeleted: each task's spans are deleted with
// its organization and agent, and only a task whose delete succeeded is
// marked done, under its own lease.
func TestDeleterMarksDoneOnlyWhatItDeleted(t *testing.T) {
	f, s, logs := newFakeCore(t)
	lease := time.Now().Add(time.Minute)
	f.leases = []obsproto.LeaseResponse{{Tasks: []obsproto.DeleteTask{
		{ID: "t1", OrgID: "org-a", AgentID: "x", LeaseID: "l1", Attempt: 1, LeaseExpires: lease},
		{ID: "t2", OrgID: "org-b", AgentID: "y", LeaseID: "l2", Attempt: 2, LeaseExpires: lease},
	}}}
	cleaner := &failingCleaner{Store: memory.New(), fail: "y"}
	traces := cleaner.Store
	traces.Add(store.Scope{OrgID: "org-a", AgentID: "x"}, store.Trace{TraceID: "tx"}, store.SpanDetails{SpanID: "s"})
	ctx := context.Background()
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	d := NewDeleter(s, cleaner, slog.New(slog.NewJSONHandler(logs, nil)))
	if more := d.once(ctx); more {
		t.Error("a lease of two said more were waiting")
	}
	if !slices.Equal(cleaner.calls, []string{"org-a/x", "org-b/y"}) {
		t.Errorf("deleted %v, want each task's organization and agent", cleaner.calls)
	}
	if !slices.Equal(f.done, []obsproto.DoneRequest{{ID: "t1", LeaseID: "l1"}}) {
		t.Errorf("done = %v, want only t1 under its lease", f.done)
	}
	page, err := traces.QueryTraces(ctx, store.Scope{OrgID: "org-a", AgentID: "x"}, store.TraceQuery{})
	if err != nil || len(page.Traces) != 0 {
		t.Errorf("agent x's traces after its delete: %v, %v", page, err)
	}

	full := func(agent string) []obsproto.DeleteTask {
		tasks := make([]obsproto.DeleteTask, obsproto.MaxLease)
		for i := range tasks {
			tasks[i] = obsproto.DeleteTask{ID: fmt.Sprint("f", i), OrgID: "org-a", AgentID: agent, LeaseID: "l", LeaseExpires: lease}
		}
		return tasks
	}
	f.leases = []obsproto.LeaseResponse{{Tasks: full("x")}}
	if more := d.once(ctx); !more {
		t.Error("a full lease whose deletes succeeded said none were waiting")
	}
	// A store that fails every delete waits for the next lease instead of
	// sweeping the queue at once.
	f.leases = []obsproto.LeaseResponse{{Tasks: full("y")}}
	if more := d.once(ctx); more {
		t.Error("a full lease whose every delete failed asked for another at once")
	}
	f.leases = []obsproto.LeaseResponse{{Tasks: make([]obsproto.DeleteTask, obsproto.MaxLease)}}
	if more := d.once(ctx); more {
		t.Error("a full lease whose every lease had passed asked for another at once")
	}
}

// deadlineCleaner records each delete and the deadline it was given.
type deadlineCleaner struct {
	mu        sync.Mutex
	agents    []string
	deadlines []time.Time
}

func (c *deadlineCleaner) DeleteAgent(ctx context.Context, _, agentID string) error {
	d, _ := ctx.Deadline()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.agents, c.deadlines = append(c.agents, agentID), append(c.deadlines, d)
	return nil
}

// TestDeleterKeepsWithinEachLease: a task whose lease has passed is skipped
// and not marked done, and a delete is given no longer than its lease has
// left.
func TestDeleterKeepsWithinEachLease(t *testing.T) {
	f, s, _ := newFakeCore(t)
	now := time.Now()
	soon := now.Add(2 * time.Second)
	f.leases = []obsproto.LeaseResponse{{Tasks: []obsproto.DeleteTask{
		{ID: "gone", OrgID: "org-a", AgentID: "passed", LeaseID: "l1", LeaseExpires: now.Add(-time.Second)},
		{ID: "late", OrgID: "org-a", AgentID: "unset", LeaseID: "l2"},
		{ID: "short", OrgID: "org-a", AgentID: "short", LeaseID: "l3", LeaseExpires: soon},
	}}}
	ctx := context.Background()
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	cleaner := &deadlineCleaner{}
	NewDeleter(s, cleaner, slog.New(slog.DiscardHandler)).once(ctx)
	if !slices.Equal(cleaner.agents, []string{"short"}) {
		t.Fatalf("deleted %v, want only the task whose lease is live", cleaner.agents)
	}
	if d := cleaner.deadlines[0]; d.IsZero() || d.After(soon.Add(50*time.Millisecond)) || d.Before(now) {
		t.Errorf("the delete's deadline = %s, want by the lease's end %s, not the minute a delete may take", d, soon)
	}
	if !slices.Equal(f.done, []obsproto.DoneRequest{{ID: "short", LeaseID: "l3"}}) {
		t.Errorf("done = %v, want only the task it deleted", f.done)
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

// TestReporterReportsOnceConnected: the first report follows the first
// heartbeat, not the report interval.
func TestReporterReportsOnceConnected(t *testing.T) {
	f, s, _ := newFakeCore(t)
	keys := loadKeys(t, querytest.NewSigner(t, "k1"))
	r := NewReporter(s, "memory", memory.New(), keys, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Run(ctx)
	time.Sleep(100 * time.Millisecond)
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		f.mu.Lock()
		n := len(f.reports)
		f.mu.Unlock()
		if n > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no report within 5 seconds of the first heartbeat")
		}
	}
}

func TestReporterReportsAggregatesOnly(t *testing.T) {
	_, s, _ := newFakeCore(t)
	core := querytest.NewSigner(t, "k1")
	keys := loadKeys(t, core)
	now := time.Now()
	traces := memory.New()
	traces.Add(botScope, store.Trace{TraceID: "t"}, store.SpanDetails{SpanID: "s", StartTime: now.Add(-time.Hour), Attributes: map[string]any{"prompt": "secret-span-content"}})
	r := NewReporter(s, "memory", traces, keys, slog.New(slog.DiscardHandler))
	r.now = func() time.Time { return now }

	rep := r.report(context.Background())
	if rep.Store != "memory" || rep.StoreReachable == nil || !*rep.StoreReachable || rep.NewestSpan == nil ||
		!rep.NewestSpan.Equal(now.Add(-time.Hour)) || rep.Error != "" || rep.KeysFileAgeSeconds < 0 || rep.KeysFileAgeSeconds > 60 {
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
	if rep := r.report(context.Background()); rep.KeysFileAgeSeconds != 90 {
		t.Errorf("keys fetched 90 s ago: age = %d, want 90", rep.KeysFileAgeSeconds)
	}
	r.now = func() time.Time { return keys.checkedAt().Add(-5 * time.Second) }
	if rep := r.report(context.Background()); rep.KeysFileAgeSeconds != 0 {
		t.Errorf("keys fetched after now: age = %d, want 0", rep.KeysFileAgeSeconds)
	}
}

// TestReporterCountsKeysNeverFetched: while the keys that check user tokens
// never arrive, the reported age grows from start; once they arrive, their
// fetch's age is reported.
func TestReporterCountsKeysNeverFetched(t *testing.T) {
	_, s, _ := newFakeCore(t)
	keys := NewKeys()
	r := NewReporter(s, "memory", emptyStore{}, keys, slog.New(slog.DiscardHandler))
	start := keys.checkedAt()
	if since := time.Since(start); since < 0 || since > time.Minute {
		t.Fatalf("keys never fetched count from %v, want when they were made", start)
	}
	for _, after := range []time.Duration{time.Minute, 11 * time.Minute} {
		now := start.Add(after)
		r.now = func() time.Time { return now }
		if got := r.report(context.Background()).KeysFileAgeSeconds; got != int64(after.Seconds()) {
			t.Errorf("%v after start: age = %d, want %d", after, got, int64(after.Seconds()))
		}
	}
	keys.set(loadKeys(t, querytest.NewSigner(t, "k1")).keys, r.now().Add(-10*time.Second))
	if got := r.report(context.Background()).KeysFileAgeSeconds; got != 10 {
		t.Errorf("keys just fetched: age = %d, want 10", got)
	}
}
