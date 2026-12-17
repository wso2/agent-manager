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

package gwtracing

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspankey"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/websocket"
)

// fakeTargets makes targets as gwspankey does, with a random stand-in key
// per target that replaces every key made before it, and records the keys
// each delivered target replaced, the keys not delivered and when each target
// was asked for. With no endpoint it makes the empty target.
type fakeTargets struct {
	mu          sync.Mutex
	endpoint    string
	errs        []error
	made        []gwspankey.Target
	asked       []string
	askedAt     []time.Time
	delivered   [][]string
	undelivered []string
}

func (f *fakeTargets) ConnectionTarget(_ context.Context, orgID, gatewayID string) (gwspankey.Target, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, orgID+"/"+gatewayID)
	f.askedAt = append(f.askedAt, time.Now())
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return gwspankey.Target{}, err
	}
	if f.endpoint == "" {
		return gwspankey.Target{}, nil
	}
	raw := make([]byte, 24)
	_, _ = rand.Read(raw)
	t := gwspankey.Target{Endpoint: f.endpoint, Key: "test-" + hex.EncodeToString(raw), KeyID: uuid.NewString(), Replaces: []string{}}
	for _, m := range f.made {
		t.Replaces = append(t.Replaces, m.KeyID)
	}
	f.made = append(f.made, t)
	return t, nil
}

func (f *fakeTargets) Delivered(_ context.Context, _, _ string, replaces []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered = append(f.delivered, replaces)
	return nil
}

func (f *fakeTargets) Undelivered(_ context.Context, _, _, keyID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.undelivered = append(f.undelivered, keyID)
	return nil
}

func (f *fakeTargets) set(fn func(*fakeTargets)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeTargets) snapshot() fakeTargets {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeTargets{
		made: append([]gwspankey.Target(nil), f.made...), asked: append([]string(nil), f.asked...), askedAt: append([]time.Time(nil), f.askedAt...),
		delivered: append([][]string(nil), f.delivered...), undelivered: append([]string(nil), f.undelivered...),
	}
}

// transport records what is sent to a controller; with fail set, sends fail.
type transport struct {
	mu   sync.Mutex
	sent [][]byte
	fail bool
}

func (t *transport) Send(m []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fail {
		return errors.New("broken pipe")
	}
	t.sent = append(t.sent, m)
	return nil
}

func (*transport) Close(int, string) error              { return nil }
func (*transport) SetReadDeadline(time.Time) error      { return nil }
func (*transport) SetWriteDeadline(time.Time) error     { return nil }
func (*transport) EnablePongHandler(func(string) error) {}
func (*transport) SendPing() error                      { return nil }

// events are the tracing events sent, as their payloads.
func (t *transport) events(tb testing.TB) []Payload {
	tb.Helper()
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Payload, 0, len(t.sent))
	for _, m := range t.sent {
		var env struct {
			Type    string  `json:"type"`
			Payload Payload `json:"payload"`
		}
		require.NoError(tb, json.Unmarshal(m, &env))
		require.Equal(tb, EventType, env.Type)
		out = append(out, env.Payload)
	}
	return out
}

func (t *transport) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.sent)
}

// syncBuffer is a log sink safe for the pusher's goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// newPusher is a pusher on targets that logs everything into the returned buffer.
func newPusher(targets Targets) (*Pusher, *syncBuffer) {
	logs := &syncBuffer{}
	p := New(targets, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	p.retry, p.maxRetry = 20*time.Millisecond, 80*time.Millisecond
	return p, logs
}

// connect is a connection of gateway on tr that the pusher was told of.
func connect(p *Pusher, gateway string, tr *transport) *websocket.Connection {
	conn := websocket.NewConnection(gateway, uuid.NewString(), tr, "")
	p.Connected(conn, "org-1")
	return conn
}

// noKeyIn checks that none of the keys made appear in the logs.
func noKeyIn(t *testing.T, logs *syncBuffer, targets *fakeTargets) {
	t.Helper()
	for _, m := range targets.snapshot().made {
		assert.NotContains(t, logs.String(), m.Key, "a gateway key in a log line")
	}
}

// On connect the controller is sent the collector's address and a new key;
// each change sends it another, and the one before is then cancelled.
func TestConnectAndEachChangeSendTheAddressAndANewKey(t *testing.T) {
	targets := &fakeTargets{endpoint: "http://otel-collector:4319"}
	p, logs := newPusher(targets)
	tr := &transport{}
	conn := connect(p, "gw-1", tr)
	t.Cleanup(func() { p.Disconnected(conn) })

	require.Eventually(t, func() bool { return tr.count() == 1 }, time.Second, 5*time.Millisecond)
	p.Changed(conn)
	require.Eventually(t, func() bool { return tr.count() == 2 }, time.Second, 5*time.Millisecond)

	got := targets.snapshot()
	require.Len(t, got.made, 2)
	assert.Equal(t, []Payload{
		{Endpoint: "http://otel-collector:4319", Token: got.made[0].Key},
		{Endpoint: "http://otel-collector:4319", Token: got.made[1].Key},
	}, tr.events(t))
	assert.Eventually(t, func() bool { return len(targets.snapshot().delivered) == 2 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, [][]string{{}, {got.made[0].KeyID}}, targets.snapshot().delivered,
		"each delivered key cancels the ones sent before it")
	assert.Equal(t, []string{"org-1/gw-1", "org-1/gw-1"}, got.asked, "the organization is the connection's")
	noKeyIn(t, logs, targets)
}

// A new address reaches the controller with the next send.
func TestAnAddressChangeReachesTheController(t *testing.T) {
	targets := &fakeTargets{endpoint: "http://otel-collector:4319"}
	p, logs := newPusher(targets)
	tr := &transport{}
	conn := connect(p, "gw-1", tr)
	t.Cleanup(func() { p.Disconnected(conn) })
	require.Eventually(t, func() bool { return tr.count() == 1 }, time.Second, 5*time.Millisecond)

	targets.set(func(f *fakeTargets) { f.endpoint = "https://gateway-otel.example.com:4319" })
	p.Changed(conn)
	require.Eventually(t, func() bool { return tr.count() == 2 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, "https://gateway-otel.example.com:4319", tr.events(t)[1].Endpoint)
	noKeyIn(t, logs, targets)
}

// When Agent Manager names no collector for the gateway, with the
// observability module off or no address for gateways, the controller is
// sent no address and no key, and uses its own tracing settings.
func TestNoAddressIsSentWhenAgentManagerNamesNoCollector(t *testing.T) {
	targets := &fakeTargets{}
	p, logs := newPusher(targets)
	tr := &transport{}
	conn := connect(p, "gw-1", tr)
	t.Cleanup(func() { p.Disconnected(conn) })

	require.Eventually(t, func() bool { return tr.count() == 1 }, time.Second, 5*time.Millisecond)
	tr.mu.Lock()
	raw := string(tr.sent[0])
	tr.mu.Unlock()
	assert.Equal(t, []Payload{{}}, tr.events(t))
	assert.Contains(t, raw, `"payload":{"endpoint":""}`, "no address and no key")
	got := targets.snapshot()
	assert.Empty(t, got.made)
	assert.Empty(t, got.delivered)
	// The pusher logs after the send, so the log is waited for.
	assert.Eventually(t, func() bool {
		out := logs.String()
		return strings.Contains(out, "Agent Manager names no collector for it") && strings.Contains(out, "orgID=org-1")
	}, time.Second, 5*time.Millisecond, "the log names the connection's organization")
}

// A change of one gateway reaches only that gateway's connection, and a
// connection the pusher wasn't told of, a controller that doesn't accept the
// event, gets nothing.
func TestAChangeReachesOnlyThatGatewaysConnection(t *testing.T) {
	targets := &fakeTargets{endpoint: "http://otel-collector:4319"}
	p, _ := newPusher(targets)
	one, two, released := &transport{}, &transport{}, &transport{}
	c1 := connect(p, "gw-1", one)
	c2 := connect(p, "gw-2", two)
	t.Cleanup(func() { p.Disconnected(c1); p.Disconnected(c2) })
	old := websocket.NewConnection("gw-3", uuid.NewString(), released, "")
	require.Eventually(t, func() bool { return one.count() == 1 && two.count() == 1 }, time.Second, 5*time.Millisecond)

	p.Changed(c1)
	p.Changed(old)
	require.Eventually(t, func() bool { return one.count() == 2 }, time.Second, 5*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, 1, two.count(), "another gateway's connection was sent the change")
	assert.Zero(t, released.count(), "a controller that doesn't accept the event was sent it")
	for _, a := range targets.snapshot().asked {
		assert.NotEqual(t, "org-1/gw-3", a, "a key was made for a controller that doesn't accept the event")
	}
}

// A target that can't be made is tried again until it can, and the failure
// is logged once.
func TestATargetThatCantBeMadeIsTriedAgain(t *testing.T) {
	noAnswer := errors.New("the observability data plane didn't answer")
	targets := &fakeTargets{endpoint: "http://otel-collector:4319", errs: []error{noAnswer, noAnswer, noAnswer}}
	p, logs := newPusher(targets)
	tr := &transport{}
	conn := connect(p, "gw-1", tr)
	t.Cleanup(func() { p.Disconnected(conn) })

	require.Eventually(t, func() bool { return tr.count() == 1 }, 2*time.Second, 5*time.Millisecond)
	assert.Len(t, targets.snapshot().asked, 4)
	assert.Equal(t, 1, strings.Count(logs.String(), "Failed to send the gateway where to send its spans"))
	noKeyIn(t, logs, targets)
}

// Each try of a target that can't be made waits twice as long as the one
// before, up to the longest wait.
func TestATargetThatCantBeMadeWaitsLongerEachTry(t *testing.T) {
	noAnswer := errors.New("the observability data plane didn't answer")
	targets := &fakeTargets{endpoint: "http://otel-collector:4319", errs: []error{noAnswer, noAnswer, noAnswer, noAnswer, noAnswer, noAnswer}}
	p, logs := newPusher(targets)
	p.retry, p.maxRetry = 10*time.Millisecond, 20*time.Millisecond
	tr := &transport{}
	conn := connect(p, "gw-1", tr)
	t.Cleanup(func() { p.Disconnected(conn) })

	require.Eventually(t, func() bool { return tr.count() == 1 }, 2*time.Second, 5*time.Millisecond)
	at := targets.snapshot().askedAt
	require.Len(t, at, 7)
	for i, least := range []time.Duration{10, 20, 20, 20, 20, 20} {
		assert.GreaterOrEqual(t, at[i+1].Sub(at[i]), least*time.Millisecond, "try %d came too soon", i+2)
	}
	// Waits that kept doubling would take at least 630 ms.
	assert.Less(t, at[6].Sub(at[0]), 500*time.Millisecond, "the wait grew past the longest wait")
	assert.Contains(t, logs.String(), "trying again after a wait that doubles up to a minute")
}

// A change while the target can't be made tries at once, and the wait after
// it starts from the shortest again.
func TestAChangeStartsTheWaitAgain(t *testing.T) {
	noAnswer := errors.New("the observability data plane didn't answer")
	errs := make([]error, 7)
	for i := range errs {
		errs[i] = noAnswer
	}
	targets := &fakeTargets{endpoint: "http://otel-collector:4319", errs: errs}
	p, _ := newPusher(targets)
	p.retry, p.maxRetry = 10*time.Millisecond, 10*time.Second
	tr := &transport{}
	conn := connect(p, "gw-1", tr)
	t.Cleanup(func() { p.Disconnected(conn) })

	// Five tries wait 10, 20, 40 and 80 ms; the next would wait 160 ms.
	require.Eventually(t, func() bool { return len(targets.snapshot().asked) == 5 }, 2*time.Second, time.Millisecond)
	p.Changed(conn)
	require.Eventually(t, func() bool { return len(targets.snapshot().asked) == 7 }, 2*time.Second, time.Millisecond)
	at := targets.snapshot().askedAt
	assert.Less(t, at[6].Sub(at[5]), 100*time.Millisecond, "the wait after a change did not start from the shortest")
}

// A gateway that isn't found is not tried again until its next change.
func TestAGatewayThatIsNotFoundWaitsForItsNextChange(t *testing.T) {
	targets := &fakeTargets{endpoint: "http://otel-collector:4319", errs: []error{gwerr.ErrGatewayNotFound}}
	p, logs := newPusher(targets)
	tr := &transport{}
	conn := connect(p, "gw-1", tr)
	t.Cleanup(func() { p.Disconnected(conn) })

	require.Eventually(t, func() bool { return len(targets.snapshot().asked) == 1 }, time.Second, 5*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	assert.Len(t, targets.snapshot().asked, 1, "a gateway that isn't found was tried again")
	assert.Zero(t, tr.count())
	assert.Contains(t, logs.String(), "the gateway is not found")

	p.Changed(conn)
	require.Eventually(t, func() bool { return tr.count() == 1 }, time.Second, 5*time.Millisecond)
}

// A key that doesn't reach the controller is cancelled.
func TestAKeyThatIsNotDeliveredIsCancelled(t *testing.T) {
	targets := &fakeTargets{endpoint: "http://otel-collector:4319"}
	p, logs := newPusher(targets)
	tr := &transport{fail: true}
	conn := connect(p, "gw-1", tr)
	t.Cleanup(func() { p.Disconnected(conn) })

	require.Eventually(t, func() bool { return len(targets.snapshot().undelivered) >= 1 }, time.Second, 5*time.Millisecond)
	got := targets.snapshot()
	assert.Equal(t, got.made[0].KeyID, got.undelivered[0])
	assert.Empty(t, got.delivered)
	noKeyIn(t, logs, targets)
}

// After a disconnect a change sends nothing.
func TestNothingIsSentAfterADisconnect(t *testing.T) {
	targets := &fakeTargets{endpoint: "http://otel-collector:4319"}
	p, _ := newPusher(targets)
	tr := &transport{}
	conn := connect(p, "gw-1", tr)
	require.Eventually(t, func() bool { return tr.count() == 1 }, time.Second, 5*time.Millisecond)

	p.Disconnected(conn)
	p.Changed(conn)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, 1, tr.count())
	assert.Len(t, targets.snapshot().asked, 1)
}
