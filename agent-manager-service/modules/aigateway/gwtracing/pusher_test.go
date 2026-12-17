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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspankey"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/websocket"
)

// fakeTargets makes targets as gwspankey does, with a random stand-in key
// per target, and records which keys were delivered or not.
type fakeTargets struct {
	mu          sync.Mutex
	endpoint    string
	off         bool
	errs        []error
	made        []gwspankey.Target
	asked       []string
	delivered   []string
	undelivered []string
}

func (f *fakeTargets) ConnectionTarget(_ context.Context, orgID, gatewayID string) (gwspankey.Target, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, orgID+"/"+gatewayID)
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return gwspankey.Target{}, err
	}
	if f.off {
		return gwspankey.Target{}, nil
	}
	if f.endpoint == "" {
		return gwspankey.Target{}, gwspankey.ErrNoGatewayEndpoint
	}
	raw := make([]byte, 24)
	_, _ = rand.Read(raw)
	t := gwspankey.Target{Endpoint: f.endpoint, Key: "test-" + hex.EncodeToString(raw), KeyID: uuid.NewString()}
	f.made = append(f.made, t)
	return t, nil
}

func (f *fakeTargets) Delivered(_ context.Context, _, _, keyID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered = append(f.delivered, keyID)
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
		made: append([]gwspankey.Target(nil), f.made...), asked: append([]string(nil), f.asked...),
		delivered: append([]string(nil), f.delivered...), undelivered: append([]string(nil), f.undelivered...),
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
	p.retry = 20 * time.Millisecond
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
	assert.Equal(t, []string{got.made[0].KeyID, got.made[1].KeyID}, targets.snapshot().delivered,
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

// With observability off the controller is told tracing is off: no address,
// no key, and nothing to cancel.
func TestObservabilityOffSaysTracingOff(t *testing.T) {
	targets := &fakeTargets{off: true}
	p, _ := newPusher(targets)
	tr := &transport{}
	conn := connect(p, "gw-1", tr)
	t.Cleanup(func() { p.Disconnected(conn) })

	require.Eventually(t, func() bool { return tr.count() == 1 }, time.Second, 5*time.Millisecond)
	tr.mu.Lock()
	raw := string(tr.sent[0])
	tr.mu.Unlock()
	assert.Equal(t, []Payload{{}}, tr.events(t))
	assert.Contains(t, raw, `"payload":{"endpoint":""}`, "tracing off carries an empty address and no key")
	got := targets.snapshot()
	assert.Empty(t, got.made)
	assert.Empty(t, got.delivered)
}

// With no address for gateways nothing is sent: the gateway keeps its own
// settings.
func TestNoAddressSendsNothing(t *testing.T) {
	targets := &fakeTargets{}
	p, _ := newPusher(targets)
	tr := &transport{}
	conn := connect(p, "gw-1", tr)
	t.Cleanup(func() { p.Disconnected(conn) })

	require.Eventually(t, func() bool { return len(targets.snapshot().asked) == 1 }, time.Second, 5*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, tr.count())
	assert.Len(t, targets.snapshot().asked, 1, "no address is not tried again")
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
