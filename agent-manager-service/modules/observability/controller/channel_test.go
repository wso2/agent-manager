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
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// testCredential is the credential the tests' channel presents, an ID and a secret made for this run.
var testCredential = randomHex() + "." + randomHex()

// randomHex is 32 random hex characters.
func randomHex() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// fakeAmp is amp-api's end of the channel over TLS: it refuses or accepts, and keeps what the plane sends.
type fakeAmp struct {
	srv *httptest.Server
	url string

	mu     sync.Mutex
	status int
	code   string
	copy   obsproto.Copy
	// rest are the messages of the full copy after the first.
	rest    []obsproto.Copy
	headers []http.Header
	queries []string
	// opened are the accepted connections, and got the messages the plane sent on any of them.
	opened chan *websocket.Conn
	got    chan obsproto.Message
}

// newFakeAmp starts a fake amp-api and a channel to it that trusts its certificate and waits little.
func newFakeAmp(t *testing.T) (*fakeAmp, *Channel, *lockedBuffer) {
	t.Helper()
	f := &fakeAmp{opened: make(chan *websocket.Conn, 100), got: make(chan obsproto.Message, 100)}
	upgrader := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+obsproto.PathChannel, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.headers, f.queries = append(f.headers, r.Header.Clone()), append(f.queries, r.URL.RawQuery)
		status, code, copies := f.status, f.code, append([]obsproto.Copy{f.copy}, f.rest...)
		f.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(obsproto.Refusal{Error: code})
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.Close() }()
		for _, full := range copies {
			body, _ := json.Marshal(full)
			_ = ws.WriteJSON(obsproto.Message{Kind: obsproto.KindCopy, Body: body})
		}
		f.opened <- ws
		for {
			var msg obsproto.Message
			if err := ws.ReadJSON(&msg); err != nil {
				return
			}
			f.got <- msg
		}
	})
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(f.srv.Close)
	f.url = "wss" + strings.TrimPrefix(f.srv.URL, "https") + obsproto.PathChannel
	tlsConfig, err := CoreTLS(f.url, false)
	if err != nil {
		t.Fatal(err)
	}
	tlsConfig.RootCAs = x509.NewCertPool()
	tlsConfig.RootCAs.AddCert(f.srv.Certificate())
	log, logs := jsonLog()
	c := NewChannel(f.url, testCredential, "q-1", "test", tlsConfig, log)
	c.retry = func(int) time.Duration { return 10 * time.Millisecond }
	c.workRetry = func(int) time.Duration { return 10 * time.Millisecond }
	return f, c, logs
}

// answer sets how the fake answers the next connections: status 0 accepts.
func (f *fakeAmp) answer(status int, code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.code = status, code
}

// accepted is the next connection the fake accepted.
func (f *fakeAmp) accepted(t *testing.T) *websocket.Conn {
	t.Helper()
	select {
	case ws := <-f.opened:
		return ws
	case <-time.After(5 * time.Second):
		t.Fatal("the channel wasn't opened within 5 seconds")
		return nil
	}
}

// sent is the next message the plane sent.
func (f *fakeAmp) sent(t *testing.T) obsproto.Message {
	t.Helper()
	select {
	case msg := <-f.got:
		return msg
	case <-time.After(5 * time.Second):
		t.Fatal("the plane sent nothing within 5 seconds")
		return obsproto.Message{}
	}
}

// silent fails if the plane sends anything in the next 200 milliseconds.
func (f *fakeAmp) silent(t *testing.T, why string) {
	t.Helper()
	select {
	case msg := <-f.got:
		t.Fatalf("%s: the plane sent %s %s", why, msg.Kind, msg.ID)
	case <-time.After(200 * time.Millisecond):
	}
}

// work is a message of kind test.work with an ID.
func work(id string) obsproto.Message {
	return obsproto.Message{ID: id, Kind: "test.work", Seq: 1, Body: json.RawMessage(`{"id":"` + id + `"}`)}
}

// run runs the channel until the test ends.
func run(t *testing.T, c *Channel) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

// tryOpen opens the channel once and closes what it opened.
func tryOpen(c *Channel) error {
	ws, err := c.open(context.Background())
	if err == nil {
		_ = ws.Close()
	}
	return err
}

// TestChannelPresentsItsCredentialInAHeader: the credential goes in the Authorization header, never the URL.
func TestChannelPresentsItsCredentialInAHeader(t *testing.T) {
	f, c, logs := newFakeAmp(t)
	if err := tryOpen(c); err != nil {
		t.Fatal(err)
	}
	h := f.headers[0]
	got := []string{h.Get("Authorization"), h.Get(obsproto.HeaderInstance), h.Get(obsproto.HeaderProtocol), h.Get(obsproto.HeaderVersion)}
	if want := []string{"Bearer " + testCredential, "q-1", obsproto.Protocol, "test"}; !slices.Equal(got, want) {
		t.Errorf("the channel opened with %v, want %v", got, want)
	}
	if f.queries[0] != "" || strings.Contains(f.url, testCredential) {
		t.Errorf("the channel's URL carries a query %q", f.queries[0])
	}
	if strings.Contains(logs.String(), testCredential) {
		t.Errorf("the channel logged its credential:\n%s", logs.String())
	}
}

// TestChannelTurnsOffAfterTwoRefusalsInARow: two refusals in a row for the credential or a missing route turn the module off, and an opened channel turns it on.
func TestChannelTurnsOffAfterTwoRefusalsInARow(t *testing.T) {
	for name, refusal := range map[string]struct {
		status int
		code   string
	}{
		"the credential":        {http.StatusUnauthorized, obsproto.CredentialRefused},
		"the module turned off": {http.StatusNotFound, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f, c, _ := newFakeAmp(t)
			f.answer(refusal.status, refusal.code)
			_ = tryOpen(c)
			f.answer(http.StatusServiceUnavailable, "unavailable")
			_ = tryOpen(c)
			f.answer(refusal.status, refusal.code)
			_ = tryOpen(c)
			if c.Off() {
				t.Fatal("off after refusals that weren't in a row")
			}
			_ = tryOpen(c)
			if !c.Off() || !signalled(c.Changed()) {
				t.Fatalf("off = %v after two refusals in a row, want true and a signal", c.Off())
			}
			f.answer(0, "")
			if err := tryOpen(c); err != nil {
				t.Fatal(err)
			}
			if c.Off() || !signalled(c.Changed()) {
				t.Fatalf("off = %v after the channel opened, want false and a signal", c.Off())
			}
		})
	}
}

// TestChannelRetriesSoonAfterAnOffRefusal: after an off refusal the next try comes within offRetry, however many failed before.
func TestChannelRetriesSoonAfterAnOffRefusal(t *testing.T) {
	f, c, _ := newFakeAmp(t)
	if w := c.retryWait(6); w <= offRetry {
		t.Fatalf("wait after 6 failures = %v, want the backoff, over %v", w, offRetry)
	}
	f.answer(http.StatusNotFound, "")
	_ = tryOpen(c)
	if w := c.retryWait(6); w > offRetry {
		t.Errorf("wait after an off refusal = %v, want at most %v", w, offRetry)
	}
}

// TestChannelStaysOnForOtherFailures: another refusal, or an amp-api that can't be reached, doesn't turn the module off, and names no credential.
func TestChannelStaysOnForOtherFailures(t *testing.T) {
	f, c, logs := newFakeAmp(t)
	for _, refusal := range []struct {
		status int
		code   string
	}{
		{http.StatusUnauthorized, "invalid_request"},
		{http.StatusConflict, obsproto.ProtocolRefused},
		{http.StatusTooManyRequests, "rate_limited"},
		{http.StatusServiceUnavailable, "unavailable"},
	} {
		f.answer(refusal.status, refusal.code)
		for range 3 {
			if err := tryOpen(c); err == nil || strings.Contains(err.Error(), testCredential) {
				t.Fatalf("%d %s: open = %v, want an error that names no credential", refusal.status, refusal.code, err)
			}
		}
	}
	f.srv.Close()
	for range 3 {
		if err := tryOpen(c); err == nil || strings.Contains(err.Error(), testCredential) {
			t.Fatalf("amp-api down: open = %v, want an error that names no credential", err)
		}
	}
	if c.Off() {
		t.Error("off after failures that don't say the module is off")
	}
	if _, secret, _ := strings.Cut(testCredential, "."); strings.Contains(logs.String(), secret) {
		t.Errorf("the channel logged its credential:\n%s", logs.String())
	}
}

// TestChannelSaysOnceWhenItsCredentialIsRefused: a refused credential is logged once each time it starts being refused.
func TestChannelSaysOnceWhenItsCredentialIsRefused(t *testing.T) {
	const refused = "amp-api doesn't accept observability-controller's credential; rerun observability-credential"
	f, c, logs := newFakeAmp(t)
	f.answer(http.StatusUnauthorized, obsproto.CredentialRefused)
	for range 3 {
		if err := tryOpen(c); err == nil {
			t.Fatal("a refused channel opened")
		}
	}
	if n := strings.Count(logs.String(), refused); n != 1 {
		t.Errorf("three refusals logged it %d times, want once:\n%s", n, logs.String())
	}
	f.answer(0, "")
	if err := tryOpen(c); err != nil {
		t.Fatal(err)
	}
	f.answer(http.StatusUnauthorized, obsproto.CredentialRefused)
	_ = tryOpen(c)
	if n := strings.Count(logs.String(), refused); n != 2 {
		t.Errorf("refused again after connecting: logged %d times, want twice", n)
	}
	if strings.Contains(logs.String(), testCredential) {
		t.Errorf("the channel logged its credential:\n%s", logs.String())
	}
}

// TestChannelSaysWhenItsURLAnswers404: a 404 is logged as its own case, once until the channel opens, and never as a refused credential.
func TestChannelSaysWhenItsURLAnswers404(t *testing.T) {
	const notFound = "the channel URL answered 404: the observability module is off in amp-api, or controller.channel_url is wrong"
	f, c, logs := newFakeAmp(t)
	f.answer(http.StatusNotFound, "")
	for range 3 {
		if err := tryOpen(c); err == nil {
			t.Fatal("a channel whose URL answers 404 opened")
		}
	}
	if !c.Off() {
		t.Error("on after the channel URL answered 404 three times in a row")
	}
	if n := strings.Count(logs.String(), notFound); n != 1 {
		t.Errorf("three 404s logged it %d times, want once:\n%s", n, logs.String())
	}
	if strings.Contains(logs.String(), "credential") {
		t.Errorf("a 404 was logged as a credential problem:\n%s", logs.String())
	}
	f.answer(0, "")
	if err := tryOpen(c); err != nil {
		t.Fatal(err)
	}
	f.answer(http.StatusNotFound, "")
	_ = tryOpen(c)
	if n := strings.Count(logs.String(), notFound); n != 2 {
		t.Errorf("a 404 after connecting: logged %d times, want twice", n)
	}
}

// TestChannelTakesAConfirmationSilently: a confirmation from amp-api is taken with no answer and no log line.
func TestChannelTakesAConfirmationSilently(t *testing.T) {
	f, c, logs := newFakeAmp(t)
	c.Handle("test.work", func(context.Context, obsproto.Message) error { return nil })
	run(t, c)
	ws := f.accepted(t)
	if err := ws.WriteJSON(obsproto.Message{ID: "r1", Kind: obsproto.KindConfirm}); err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteJSON(work("m1")); err != nil {
		t.Fatal(err)
	}
	if got := f.sent(t); got.Kind != obsproto.KindConfirm || got.ID != "m1" {
		t.Fatalf("the plane sent %s %s, want only the confirmation of m1", got.Kind, got.ID)
	}
	f.silent(t, "a confirmation is not answered")
	if strings.Contains(logs.String(), "handles no kind of") {
		t.Errorf("a confirmation was logged as an unknown kind:\n%s", logs.String())
	}
}

// TestChannelHandlesAMessageOnce: a message is handled and confirmed, and its repeat, on this connection or the next, is confirmed without the work.
func TestChannelHandlesAMessageOnce(t *testing.T) {
	f, c, _ := newFakeAmp(t)
	var mu sync.Mutex
	var handled []string
	c.Handle("test.work", func(_ context.Context, msg obsproto.Message) error {
		mu.Lock()
		defer mu.Unlock()
		handled = append(handled, msg.ID)
		return nil
	})
	if err := c.Send("test.note", "early"); !errors.Is(err, errNotConnected) {
		t.Fatalf("a send before the channel opened = %v, want not connected", err)
	}
	run(t, c)
	ws := f.accepted(t)
	for _, id := range []string{"m1", "m2", "m3"} {
		if err := ws.WriteJSON(work(id)); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"m1", "m2", "m3"} {
		if got := f.sent(t); got.Kind != obsproto.KindConfirm || got.ID != id {
			t.Fatalf("the plane sent %s %s, want the confirmation of %s", got.Kind, got.ID, id)
		}
	}
	_ = ws.WriteJSON(obsproto.Message{ID: "m4", Kind: "test.unknown"})
	f.silent(t, "a kind the plane doesn't handle is not confirmed")
	_ = ws.WriteJSON(work("m2"))
	if got := f.sent(t); got.Kind != obsproto.KindConfirm || got.ID != "m2" {
		t.Fatalf("a repeat got %s %s, want its confirmation again", got.Kind, got.ID)
	}

	// amp-api drops the connection: the plane opens it again and is sent what amp-api holds unconfirmed.
	_ = ws.Close()
	again := f.accepted(t)
	_ = again.WriteJSON(work("m3"))
	if got := f.sent(t); got.Kind != obsproto.KindConfirm || got.ID != "m3" {
		t.Fatalf("a repeat after a reconnect got %s %s, want its confirmation again", got.Kind, got.ID)
	}
	if err := c.Send("test.note", "hello"); err != nil {
		t.Fatal(err)
	}
	if got := f.sent(t); got.Kind != "test.note" || got.ID != "" || string(got.Body) != `"hello"` {
		t.Errorf("Send sent %+v, want a test.note that asks for no confirmation", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(handled, []string{"m1", "m2", "m3"}) {
		t.Errorf("handled %v, want each message once, in order", handled)
	}
}

// TestChannelSendGivesUpWhileWaitingItsTurn: a send waiting for another
// frame to be written gives up when its context ends, and is never sent;
// nor is one whose context already ended.
func TestChannelSendGivesUpWhileWaitingItsTurn(t *testing.T) {
	f, c, _ := newFakeAmp(t)
	run(t, c)
	f.accepted(t)
	waitFor(t, func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.conn != nil }, "open channel")
	c.write <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.SendContext(ctx, "test.note", "late"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a send that waited past its context = %v, want it given up", err)
	}
	<-c.write
	f.silent(t, "a send that gave up")
	ended, end := context.WithCancel(context.Background())
	end()
	for range 20 {
		if err := c.SendContext(ended, "test.note", "ended"); !errors.Is(err, context.Canceled) {
			t.Fatalf("a send whose context already ended = %v, want it given up", err)
		}
	}
	f.silent(t, "a send whose context already ended")
	if err := c.SendContext(context.Background(), "test.note", "hello"); err != nil {
		t.Fatal(err)
	}
	if got := f.sent(t); got.Kind != "test.note" || string(got.Body) != `"hello"` {
		t.Errorf("sent %+v, want the next send written", got)
	}
}

// TestChannelTriesAFailedMessageAgain: a message whose handler fails is tried again and confirmed only once it succeeds, and a repeat meanwhile adds no work.
func TestChannelTriesAFailedMessageAgain(t *testing.T) {
	f, c, logs := newFakeAmp(t)
	var calls atomic.Int32
	release := make(chan struct{})
	c.Handle("test.work", func(context.Context, obsproto.Message) error {
		if calls.Add(1) < 3 {
			return errors.New("store down")
		}
		<-release
		return nil
	})
	run(t, c)
	ws := f.accepted(t)
	_ = ws.WriteJSON(work("m1"))
	waitFor(t, func() bool { return calls.Load() == 3 }, "third try of the message")
	_ = ws.WriteJSON(work("m1"))
	f.silent(t, "a message still worked on is not confirmed")
	close(release)
	if got := f.sent(t); got.Kind != obsproto.KindConfirm || got.ID != "m1" {
		t.Fatalf("the plane sent %s %s, want the confirmation of m1", got.Kind, got.ID)
	}
	f.silent(t, "one confirmation")
	if n := calls.Load(); n != 3 {
		t.Errorf("the handler ran %d times, want two failures and one success", n)
	}
	if !strings.Contains(logs.String(), "trying it again later") {
		t.Errorf("a failed message was not logged:\n%s", logs.String())
	}
}

// copyRecorder is a CopyHandler that records its calls and fails the piece numbered fail.
type copyRecorder struct {
	got    chan string
	pieces atomic.Int32
	fail   atomic.Int32
}

func (r *copyRecorder) BeginCopy(_ context.Context, seq int64) error {
	r.got <- fmt.Sprintf("begin %d", seq)
	return nil
}

func (r *copyRecorder) CopyPiece(_ context.Context, piece json.RawMessage) error {
	r.got <- "piece " + string(piece)
	if r.pieces.Add(1) == r.fail.Load() {
		return errors.New("disk full")
	}
	return nil
}

func (r *copyRecorder) EndCopy(context.Context) error {
	r.got <- "end"
	return nil
}

// TestChannelAppliesTheFullCopyOfEachConnection: each connection starts with the full copy, which a part's handler
// gets as a begin, the piece of each message and an end; a copy it can't keep reopens the channel for a new one.
func TestChannelAppliesTheFullCopyOfEachConnection(t *testing.T) {
	f, c, _ := newFakeAmp(t)
	piece := func(n string) obsproto.Copy {
		return obsproto.Copy{Plane: obsproto.SharedPlane, Seq: 7, Parts: map[string]json.RawMessage{"limits": json.RawMessage(n)}, More: true}
	}
	f.copy, f.rest = piece(`{"n":1}`), []obsproto.Copy{piece(`{"n":2}`), {Plane: obsproto.SharedPlane, Seq: 7}}
	r := &copyRecorder{got: make(chan string, 20)}
	c.HandleCopy("limits", r)
	run(t, c)
	ws := f.accepted(t)
	want := func(why string, calls ...string) {
		t.Helper()
		for _, call := range calls {
			select {
			case got := <-r.got:
				if got != call {
					t.Fatalf("%s: the handler got %q, want %q", why, got, call)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: no %q within 5 seconds", why, call)
			}
		}
	}
	want("a copy in three messages", "begin 7", `piece {"n":1}`, `piece {"n":2}`, "end")

	r.fail.Store(3)
	_ = ws.Close()
	want("a piece that can't be kept", "begin 7", `piece {"n":1}`)
	want("the copy asked for again, from its start", "begin 7", `piece {"n":1}`, `piece {"n":2}`, "end")
}

func TestBackoffGrowsToTheCap(t *testing.T) {
	for n, max := range map[int]time.Duration{1: minRetry, 2: 2 * minRetry, 3: 4 * minRetry, 20: maxRetry} {
		if d := backoff(n); d < max/2 || d > max {
			t.Errorf("backoff(%d) = %s, want between %s and %s", n, d, max/2, max)
		}
	}
	for n, want := range map[int]time.Duration{1: minWorkRetry, 2: 2 * minWorkRetry, 30: maxWorkRetry} {
		if d := workBackoff(n); d != want {
			t.Errorf("workBackoff(%d) = %s, want %s", n, d, want)
		}
	}
}
