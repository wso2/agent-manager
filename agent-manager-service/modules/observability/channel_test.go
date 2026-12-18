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

package observability

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// lockedBuffer is a log buffer a test reads while the hub writes.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// fakeCore checks credentials in as the core does: each one it knows is a workload.
type fakeCore struct {
	mu    sync.Mutex
	creds map[string]modkit.Workload
	err   error
	// checkIns counts the check-ins asked for.
	checkIns int
}

// newCredential adds a credential of workload, bound to org when it is set, and returns it.
func (f *fakeCore) newCredential(workload, org string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.creds == nil {
		f.creds = map[string]modkit.Workload{}
	}
	credential := uuid.NewString() + "." + uuid.NewString()
	f.creds[credential] = modkit.Workload{Module: Name, Name: workload, OrgID: org}
	return credential
}

// revoke forgets a credential.
func (f *fakeCore) revoke(credential string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.creds, credential)
}

// fail makes every check-in fail with err.
func (f *fakeCore) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakeCore) checkIn(_ context.Context, in modkit.CheckIn) (modkit.Workload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkIns++
	wl, ok := f.creds[in.Credential]
	switch {
	case f.err != nil:
		return modkit.Workload{}, f.err
	case !ok:
		return modkit.Workload{}, modkit.ErrInvalidCredential
	case in.Protocol != obsproto.Protocol:
		return modkit.Workload{}, modkit.ErrUnsupportedProtocol
	}
	wl.Instance = cmp.Or(in.Instance, "default")
	return wl, nil
}

// testHub is a hub served over HTTP, as one amp-api copy serves it.
type testHub struct {
	*hub
	url  string
	logs *lockedBuffer
}

// startHub runs a hub on db that polls fast; tune, when set, changes it before it serves.
func startHub(t *testing.T, db *gorm.DB, core *fakeCore, tune func(*hub)) *testHub {
	t.Helper()
	logs := &lockedBuffer{}
	h := newHub(func() *gorm.DB { return db }, slog.New(slog.NewJSONHandler(logs, nil)), core.checkIn)
	h.poll = 10 * time.Millisecond
	if tune != nil {
		tune(h)
	}
	var serving sync.WaitGroup
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serving.Add(1)
		defer serving.Done()
		h.serveChannel(w, r)
	}))
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = h.run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-stopped
		serving.Wait()
		srv.Close()
	})
	return &testHub{hub: h, url: "ws" + strings.TrimPrefix(srv.URL, "http"), logs: logs}
}

// connected is how many connections the hub holds.
func (h *testHub) connected() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, p := range h.planes {
		n += len(p.conns)
	}
	return n
}

// dial opens the channel with headers.
func dial(url string, headers map[string]string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{}
	for k, v := range headers {
		h.Set(k, v)
	}
	return websocket.DefaultDialer.Dial(url, h)
}

// planeHeaders are the headers observability-controller opens the channel with.
func planeHeaders(credential, instance string) map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + credential, obsproto.HeaderInstance: instance,
		obsproto.HeaderProtocol: obsproto.Protocol, obsproto.HeaderVersion: "test",
	}
}

// testPlane is a test's end of an open channel.
type testPlane struct {
	t    *testing.T
	ws   *websocket.Conn
	msgs chan obsproto.Message
	// closed is the close code the hub sent, once msgs is closed.
	closed int
}

// connect opens the channel as instance and reads its messages; pong false leaves the hub's pings unanswered.
func (h *testHub) connect(t *testing.T, credential, instance string, pong bool) *testPlane {
	t.Helper()
	ws, resp, err := dial(h.url, planeHeaders(credential, instance))
	require.NoError(t, err)
	_ = resp.Body.Close()
	p := &testPlane{t: t, ws: ws, msgs: make(chan obsproto.Message, 100)}
	if !pong {
		ws.SetPingHandler(func(string) error { return nil })
	}
	go func() {
		defer close(p.msgs)
		for {
			_, data, err := ws.ReadMessage()
			if err != nil {
				var closed *websocket.CloseError
				if errors.As(err, &closed) {
					p.closed = closed.Code
				}
				return
			}
			var msg obsproto.Message
			if json.Unmarshal(data, &msg) == nil {
				p.msgs <- msg
			}
		}
	}()
	t.Cleanup(func() { _ = ws.Close() })
	return p
}

// next is the next message the hub sent.
func (p *testPlane) next() obsproto.Message {
	p.t.Helper()
	select {
	case msg, ok := <-p.msgs:
		require.True(p.t, ok, "the hub closed the channel")
		return msg
	case <-time.After(5 * time.Second):
		require.FailNow(p.t, "no message within 5 seconds")
		return obsproto.Message{}
	}
}

// testCopy is a full copy as a plane got it: its last message, with the last piece of each part, and every piece.
type testCopy struct {
	obsproto.Copy
	pieces map[string][]json.RawMessage
}

// fullCopy is the next messages, which must be the full copy up to its last message.
func (p *testPlane) fullCopy() testCopy {
	p.t.Helper()
	full := testCopy{pieces: map[string][]json.RawMessage{}}
	parts := map[string]json.RawMessage{}
	for more := true; more; more = full.More {
		msg := p.next()
		require.Equal(p.t, obsproto.KindCopy, msg.Kind)
		require.Empty(p.t, msg.ID, "the full copy asks for no confirmation")
		full.Copy = obsproto.Copy{}
		require.NoError(p.t, json.Unmarshal(msg.Body, &full.Copy))
		for part, piece := range full.Parts {
			parts[part] = piece
			full.pieces[part] = append(full.pieces[part], piece)
		}
	}
	if len(parts) > 0 {
		full.Parts = parts
	}
	return full
}

// quiet fails if the hub sends anything within twenty of its polls.
func (p *testPlane) quiet(why string) {
	p.t.Helper()
	select {
	case msg, ok := <-p.msgs:
		if ok {
			require.FailNow(p.t, "a message nobody should get", "%s: %s %s", why, msg.Kind, msg.ID)
		}
	case <-time.After(200 * time.Millisecond):
	}
}

// send writes one message to the hub.
func (p *testPlane) send(msg obsproto.Message) {
	p.t.Helper()
	b, err := json.Marshal(msg)
	require.NoError(p.t, err)
	require.NoError(p.t, p.ws.WriteMessage(websocket.TextMessage, b))
}

// confirm confirms a message.
func (p *testPlane) confirm(id string) {
	p.t.Helper()
	p.send(obsproto.Message{ID: id, Kind: obsproto.KindConfirm})
}

// gone waits for the hub to close the channel and returns its close code.
func (p *testPlane) gone() int {
	p.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-p.msgs:
			if !ok {
				return p.closed
			}
		case <-deadline:
			require.FailNow(p.t, "the hub kept the channel open")
		}
	}
}

// waiting are the IDs of the messages that wait for plane, in order.
func waiting(t *testing.T, db *gorm.DB, plane string) []string {
	t.Helper()
	ids := []string{}
	require.NoError(t, db.Model(&planeMessage{}).Where("plane_id = ?", plane).Order("seq").Pluck("id", &ids).Error)
	return ids
}

// queued queues n messages of kind test.work for the shared plane and returns their IDs.
func queued(t *testing.T, h *testHub, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = uuid.NewString()
		require.NoError(t, h.queue(context.Background(), obsproto.SharedPlane, outbound{ID: ids[i], Kind: "test.work", Body: map[string]int{"n": i}}))
	}
	return ids
}

// healthBecomes waits for Health's channel line to say want.
func healthBecomes(t *testing.T, db *gorm.DB, want string) {
	t.Helper()
	var got string
	require.Eventually(t, func() bool {
		got = channelHealth(context.Background(), db, time.Now())
		return got == want
	}, 5*time.Second, 10*time.Millisecond, "the channel line stayed %q, want %q", got, want)
}

// refusal dials with headers and returns the status and code the hub refused with.
func refusal(t *testing.T, url string, headers map[string]string) (int, string, string) {
	t.Helper()
	ws, resp, err := dial(url, headers)
	if err == nil {
		_ = ws.Close()
		require.FailNow(t, "the hub opened the channel")
	}
	require.NotNil(t, resp, "no answer: %v", err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var r obsproto.Refusal
	require.NoError(t, json.Unmarshal(body, &r), string(body))
	return resp.StatusCode, r.Error, string(body)
}

// TestChannelOpensOnlyForThePlanesCredential: a good credential opens the channel; a wrong one, none, another plane's and another workload's are refused, and no credential is logged or echoed.
func TestChannelOpensOnlyForThePlanesCredential(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	good := core.newCredential(ControllerWorkload, "")
	otherPlane := core.newCredential(ControllerWorkload, orgA)
	otherWorkload := core.newCredential("other-workload", "")
	wrong := uuid.NewString() + "." + uuid.NewString()
	h := startHub(t, db, core, nil)

	for name, credential := range map[string]string{
		"a wrong credential": wrong, "another plane's credential": otherPlane, "another workload's credential": otherWorkload,
	} {
		status, code, body := refusal(t, h.url, planeHeaders(credential, "q-0"))
		assert.Equal(t, http.StatusUnauthorized, status, name)
		assert.Equal(t, obsproto.CredentialRefused, code, name)
		assert.NotContains(t, body, credential, name)
	}
	for name, authorization := range map[string]string{"no credential": "", "an empty credential": "Bearer ", "a credential not Bearer": good} {
		headers := map[string]string{obsproto.HeaderProtocol: obsproto.Protocol}
		if authorization != "" {
			headers["Authorization"] = authorization
		}
		status, code, _ := refusal(t, h.url, headers)
		assert.Equal(t, http.StatusUnauthorized, status, name)
		assert.Equal(t, obsproto.CredentialRefused, code, name)
	}
	status, code, _ := refusal(t, h.url+"?credential="+good, map[string]string{obsproto.HeaderProtocol: obsproto.Protocol})
	assert.Equal(t, http.StatusUnauthorized, status, "a credential in the URL")
	assert.Equal(t, obsproto.CredentialRefused, code)
	status, code, _ = refusal(t, h.url, map[string]string{"Authorization": "Bearer " + good})
	assert.Equal(t, http.StatusBadRequest, status, "no protocol")
	assert.Equal(t, "invalid_request", code)
	old := planeHeaders(good, "q-0")
	old[obsproto.HeaderProtocol] = "observability-controller.v0"
	status, code, _ = refusal(t, h.url, old)
	assert.Equal(t, http.StatusConflict, status, "a protocol amp-api doesn't speak")
	assert.Equal(t, obsproto.ProtocolRefused, code)
	core.fail(errors.New("the database is down"))
	status, code, body := refusal(t, h.url, planeHeaders(good, "q-0"))
	assert.Equal(t, http.StatusServiceUnavailable, status, "a check that failed is no refusal of the credential")
	assert.Equal(t, "unavailable", code)
	assert.NotContains(t, body, "database")
	core.fail(modkit.ErrInvalidCheckIn)
	status, code, _ = refusal(t, h.url, planeHeaders(good, "q 0"))
	assert.Equal(t, http.StatusBadRequest, status, "a header the core takes no check-in with")
	assert.Equal(t, "invalid_request", code)
	core.fail(nil)
	assert.Zero(t, h.connected(), "a refused request opens no channel")

	p := h.connect(t, good, "q-0", true)
	assert.Equal(t, obsproto.Copy{Plane: obsproto.SharedPlane, Parts: map[string]json.RawMessage{obsproto.PartOrgs: json.RawMessage(`{"all":true}`)}}, p.fullCopy().Copy)
	require.Eventually(t, func() bool { return h.connected() == 1 }, 5*time.Second, 10*time.Millisecond)
	healthBecomes(t, db, channelConnected)
	for _, credential := range []string{good, otherPlane, otherWorkload, wrong} {
		assert.NotContains(t, h.logs.String(), credential, "a credential in a log line")
		assert.NotContains(t, h.logs.String(), strings.Split(credential, ".")[1], "a credential's secret in a log line")
	}
}

// TestChannelSendsWaitingMessagesOnceInOrder: messages queued while the plane is away arrive after it connects, once and in order, and wait until confirmed.
func TestChannelSendsWaitingMessagesOnceInOrder(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	h := startHub(t, db, core, nil)
	ctx := context.Background()
	assert.Equal(t, channelNotConnected, channelHealth(ctx, db, time.Now()), "before any plane connected")

	ids := queued(t, h, 3)
	require.NoError(t, h.queue(ctx, obsproto.SharedPlane, outbound{ID: ids[1], Kind: "test.work", Body: "again"}), "a second message with a waiting one's ID")
	assert.Equal(t, ids, waiting(t, db, obsproto.SharedPlane))
	assert.Equal(t, "not connected: 3 messages wait for observability-controller", channelHealth(ctx, db, time.Now()))

	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	assert.Equal(t, int64(4), p.fullCopy().Seq, "the copy says the number of the newest message made before it")
	for i, id := range ids {
		assert.Equal(t, obsproto.Message{ID: id, Kind: "test.work", Seq: int64(i + 1), Body: json.RawMessage(fmt.Sprintf(`{"n":%d}`, i))}, p.next())
	}
	p.quiet("every waiting message was sent once")
	assert.Equal(t, ids, waiting(t, db, obsproto.SharedPlane), "a sent message waits until it is confirmed")
	healthBecomes(t, db, channelConnected)

	for _, id := range ids {
		p.confirm(id)
	}
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 0 }, 5*time.Second, 10*time.Millisecond)

	later := queued(t, h, 2)
	assert.Equal(t, later[0], p.next().ID, "a message queued while connected is sent at once")
	assert.Equal(t, later[1], p.next().ID)
	p.quiet("each was sent once")
}

// TestChannelNumbersAPlanesFirstMessagesFromTwoCopies: two amp-api copies that queue a plane's first messages at once add its row once and number each message.
func TestChannelNumbersAPlanesFirstMessagesFromTwoCopies(t *testing.T) {
	db := queueDB(t)
	copies := []*hub{
		newHub(func() *gorm.DB { return db }, slog.New(slog.DiscardHandler), (&fakeCore{}).checkIn),
		newHub(func() *gorm.DB { return db }, slog.New(slog.DiscardHandler), (&fakeCore{}).checkIn),
	}
	const messages = 20
	errs := make(chan error, messages)
	start := make(chan struct{})
	for i := range messages {
		go func() {
			<-start
			errs <- copies[i%2].queue(context.Background(), orgA, outbound{ID: uuid.NewString(), Kind: "test.work"})
		}()
	}
	close(start)
	for range messages {
		require.NoError(t, <-errs)
	}
	var seqs []int64
	require.NoError(t, db.Model(&planeMessage{}).Where("plane_id = ?", orgA).Order("seq").Pluck("seq", &seqs).Error)
	want := make([]int64, messages)
	for i := range want {
		want[i] = int64(i + 1)
	}
	assert.Equal(t, want, seqs)
	var rows int64
	require.NoError(t, db.Model(&planeState{}).Where("plane_id = ?", orgA).Count(&rows).Error)
	assert.Equal(t, int64(1), rows)

	// A plane that connects before it has any message gets its row from the connection.
	other := copies[0]
	other.seen(context.Background(), orgB)
	other.seen(context.Background(), orgB)
	var state planeState
	require.NoError(t, db.Where("plane_id = ?", orgB).Take(&state).Error)
	assert.NotNil(t, state.SeenAt)
	assert.Zero(t, state.Seq)
}

// TestChannelSendsAgainWhatWasNotConfirmed: after a reconnect the plane gets every message it didn't confirm, and none it did.
func TestChannelSendsAgainWhatWasNotConfirmed(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	credential := core.newCredential(ControllerWorkload, "")
	h := startHub(t, db, core, nil)

	ids := queued(t, h, 3)
	p := h.connect(t, credential, "q-0", true)
	p.fullCopy()
	for range ids {
		p.next()
	}
	p.confirm(ids[1])
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 2 }, 5*time.Second, 10*time.Millisecond)
	_ = p.ws.Close()
	require.Eventually(t, func() bool { return h.connected() == 0 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, "not connected: 2 messages wait for observability-controller", channelHealth(context.Background(), db, time.Now().Add(seenFor+time.Second)), "once seen_at goes stale")

	again := h.connect(t, credential, "q-0", true)
	again.fullCopy()
	assert.Equal(t, ids[0], again.next().ID)
	assert.Equal(t, ids[2], again.next().ID)
	again.quiet("the confirmed message is not sent again")
	again.confirm(ids[0])
	again.confirm(ids[2])
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 0 }, 5*time.Second, 10*time.Millisecond)
}

// TestChannelTriesThriceToRemoveAConfirmedMessage: a confirmed message's delete that fails is tried three times, then the message waits, unsent, for the plane's next connection.
func TestChannelTriesThriceToRemoveAConfirmedMessage(t *testing.T) {
	db := queueDB(t)
	var failing, tries atomic.Int64
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register("test:failing_delete", func(tx *gorm.DB) {
		if tx.Statement.Table != (planeMessage{}).TableName() {
			return
		}
		tries.Add(1)
		if failing.Add(-1) >= 0 {
			_ = tx.AddError(errors.New("the database is busy"))
		}
	}))
	core := &fakeCore{}
	credential := core.newCredential(ControllerWorkload, "")
	h := startHub(t, db, core, nil)

	ids := queued(t, h, 2)
	p := h.connect(t, credential, "q-0", true)
	p.fullCopy()
	for range ids {
		p.next()
	}
	failing.Store(2)
	p.confirm(ids[0])
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.EqualValues(t, 3, tries.Load(), "removed at the third try")

	tries.Store(0)
	failing.Store(100)
	p.confirm(ids[1])
	require.Eventually(t, func() bool { return tries.Load() == confirmTries }, 5*time.Second, 10*time.Millisecond)
	p.quiet("a message that couldn't be removed is not sent again on the same connection")
	assert.EqualValues(t, confirmTries, tries.Load(), "the delete is not tried for ever")
	assert.Equal(t, []string{ids[1]}, waiting(t, db, obsproto.SharedPlane))

	failing.Store(0)
	_ = p.ws.Close()
	require.Eventually(t, func() bool { return h.connected() == 0 }, 5*time.Second, 10*time.Millisecond)
	again := h.connect(t, credential, "q-0", true)
	again.fullCopy()
	assert.Equal(t, ids[1], again.next().ID, "sent again after a reconnect")
	again.confirm(ids[1])
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 0 }, 5*time.Second, 10*time.Millisecond)
}

// TestChannelAcrossTwoCopiesOfAmpAPI: a message one amp-api copy queues reaches the plane through the copy it is connected to.
func TestChannelAcrossTwoCopiesOfAmpAPI(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	credential := core.newCredential(ControllerWorkload, "")
	a, b := startHub(t, db, core, nil), startHub(t, db, core, nil)
	ctx := context.Background()

	p := b.connect(t, credential, "q-0", true)
	p.fullCopy()
	healthBecomes(t, db, channelConnected)

	ids := queued(t, a, 2)
	assert.Equal(t, ids[0], p.next().ID, "queued by the copy the plane is not connected to")
	assert.Equal(t, ids[1], p.next().ID)
	p.quiet("each was sent once")
	p.confirm(ids[0])
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 1 }, 5*time.Second, 10*time.Millisecond)

	// A message written in a transaction that fails is never sent.
	failed := errors.New("the caller's write failed")
	err := db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, a.queueTx(ctx, tx, obsproto.SharedPlane, outbound{ID: uuid.NewString(), Kind: "test.work"}))
		return failed
	})
	require.ErrorIs(t, err, failed)
	p.quiet("the transaction rolled back")

	// The plane moves to the other copy, which sends what is unconfirmed.
	_ = p.ws.Close()
	require.Eventually(t, func() bool { return b.connected() == 0 }, 5*time.Second, 10*time.Millisecond)
	moved := a.connect(t, credential, "q-0", true)
	moved.fullCopy()
	assert.Equal(t, ids[1], moved.next().ID)
	moved.confirm(ids[1])
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 0 }, 5*time.Second, 10*time.Millisecond)
}

// TestChannelSendsTheFullCopyFirst: every connection starts with the full copy of each part, read as it is then.
func TestChannelSendsTheFullCopyFirst(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	credential := core.newCredential(ControllerWorkload, "")
	var mu sync.Mutex
	limit, failing := 1, false
	h := startHub(t, db, core, func(h *hub) {
		h.addCopy("limits", func(_ context.Context, plane string, send func(any) error) error {
			mu.Lock()
			defer mu.Unlock()
			if failing {
				return errors.New("reading the limits failed")
			}
			return send(map[string]any{"plane": plane, "limit": limit})
		})
	})

	ids := queued(t, h, 2)
	p := h.connect(t, credential, "q-0", true)
	full := p.fullCopy()
	assert.Equal(t, obsproto.SharedPlane, full.Plane)
	assert.Equal(t, int64(2), full.Seq)
	assert.JSONEq(t, `{"plane":"shared","limit":1}`, string(full.Parts["limits"]))
	assert.Equal(t, ids[0], p.next().ID, "messages follow the copy")

	mu.Lock()
	limit = 2
	mu.Unlock()
	again := h.connect(t, credential, "q-1", true)
	assert.JSONEq(t, `{"plane":"shared","limit":2}`, string(again.fullCopy().Parts["limits"]), "a new connection gets the copy as it is now")

	mu.Lock()
	failing = true
	mu.Unlock()
	require.Eventually(t, func() bool { return h.connected() == 2 }, 5*time.Second, 10*time.Millisecond)
	broken := h.connect(t, credential, "q-2", true)
	assert.Equal(t, websocket.CloseInternalServerErr, broken.gone(), "a connection with no copy is closed, not kept")
	assert.Equal(t, 2, h.connected())
}

// TestChannelKeepsPlanesApart: a plane gets and confirms only its own messages.
func TestChannelKeepsPlanesApart(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	shared := core.newCredential(ControllerWorkload, "")
	planeA, own := addPlane(t, db, core, orgA)
	h := startHub(t, db, core, nil)
	ctx := context.Background()

	live, theirs := uuid.NewString(), uuid.NewString()
	require.NoError(t, h.queue(ctx, obsproto.SharedPlane, outbound{ID: live, Kind: "test.work"}))
	require.NoError(t, h.queue(ctx, planeA, outbound{ID: theirs, Kind: "test.work"}))

	p := h.connect(t, shared, "q-0", true)
	assert.Equal(t, obsproto.SharedPlane, p.fullCopy().Plane)
	assert.Equal(t, live, p.next().ID)
	p.quiet("the other plane's message is not sent")

	p.confirm(theirs)
	p.confirm("not-a-uuid")
	p.confirm(live)
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 0 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, []string{theirs}, waiting(t, db, planeA), "a plane can't confirm another plane's message")

	other := h.connect(t, own, "q-0", true)
	assert.Equal(t, planeA, other.fullCopy().Plane)
	assert.Equal(t, theirs, other.next().ID)
	require.NoError(t, h.drop(ctx, theirs))
	assert.NotContains(t, waiting(t, db, planeA), theirs)
}

// TestChannelClosesAConnectionItNoLongerTrusts: a newer connection of the same instance, a revoked credential and unanswered pings each close a connection.
func TestChannelClosesAConnectionItNoLongerTrusts(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	credential := core.newCredential(ControllerWorkload, "")
	h := startHub(t, db, core, func(h *hub) { h.pingEvery, h.pongWait = 20*time.Millisecond, 5*time.Second })

	first := h.connect(t, credential, "q-0", true)
	first.fullCopy()
	require.Eventually(t, func() bool { return h.connected() == 1 }, 5*time.Second, 10*time.Millisecond)
	second := h.connect(t, credential, "q-0", true)
	second.fullCopy()
	assert.Equal(t, websocket.CloseNormalClosure, first.gone(), "the older connection of the same instance")
	require.Eventually(t, func() bool { return h.connected() == 1 }, 5*time.Second, 10*time.Millisecond)
	ids := queued(t, h, 1)
	assert.Equal(t, ids[0], second.next().ID)
	second.confirm(ids[0])

	// A stale seen_at is refreshed on the next ping while the credential holds.
	old := time.Now().UTC().Add(-time.Hour)
	require.NoError(t, db.Model(&planeState{}).Where("plane_id = ?", obsproto.SharedPlane).Update("seen_at", old).Error)
	healthBecomes(t, db, channelConnected)

	core.revoke(credential)
	assert.Equal(t, websocket.ClosePolicyViolation, second.gone(), "a connection whose credential was revoked")
	require.Eventually(t, func() bool { return h.connected() == 0 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, channelNotConnected, channelHealth(context.Background(), db, time.Now().Add(seenFor+time.Second)), "once seen_at goes stale")
	assert.NotContains(t, h.logs.String(), credential)

	silent := startHub(t, db, core, func(h *hub) { h.pingEvery, h.pongWait = 20*time.Millisecond, 60*time.Millisecond })
	mute := silent.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", false)
	mute.fullCopy()
	assert.Equal(t, websocket.CloseGoingAway, mute.gone(), "a plane that answers no ping")
}

// TestChannelKeepsAPlaneWhoseFullCopyIsSlow: a full copy that takes longer than the wait for a pong doesn't close a
// plane that answers pings, since nothing reads its pongs while the copy is sent.
func TestChannelKeepsAPlaneWhoseFullCopyIsSlow(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	h := startHub(t, db, core, func(h *hub) {
		h.pingEvery, h.pongWait = 20*time.Millisecond, 200*time.Millisecond
		h.addCopy("slow", func(_ context.Context, _ string, send func(any) error) error {
			time.Sleep(500 * time.Millisecond)
			return send(map[string]any{"slow": true})
		})
	})
	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	p.fullCopy()
	require.Eventually(t, func() bool { return h.connected() == 1 }, 5*time.Second, 10*time.Millisecond)
	time.Sleep(500 * time.Millisecond)
	assert.Equal(t, 1, h.connected(), "the plane answered every ping after the copy")
	assert.Zero(t, p.closed)
}

// TestChannelLimitsHowOftenAPlaneConnects: over connectsPerMinute in a minute a credential is refused before its
// check-in, which would record the instance, and before any upgrade.
func TestChannelLimitsHowOftenAPlaneConnects(t *testing.T) {
	core := &fakeCore{}
	credential := core.newCredential(ControllerWorkload, "")
	h := startHub(t, queueDB(t), core, nil)
	key := credentialKey(credential)
	for range connectsPerMinute {
		require.True(t, h.mayConnect(key))
	}
	assert.False(t, h.mayConnect(key))
	assert.True(t, h.mayConnect(credentialKey("another")), "another credential has its own count")
	status, code, _ := refusal(t, h.url, planeHeaders(credential, "q-new"))
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, "rate_limited", code)
	core.mu.Lock()
	assert.Zero(t, core.checkIns, "refused before its check-in")
	core.mu.Unlock()

	h.mu.Lock()
	for i := range h.tries[key] {
		h.tries[key][i] = time.Now().Add(-2 * time.Minute)
	}
	h.mu.Unlock()
	assert.True(t, h.mayConnect(key), "a minute later")

	h.mu.Lock()
	for i := range maxCountedCredentials {
		h.tries[strconv.Itoa(i)] = []time.Time{time.Now().Add(-2 * time.Minute)}
	}
	h.mu.Unlock()
	require.True(t, h.mayConnect(credentialKey("one more")))
	h.mu.Lock()
	assert.Len(t, h.tries, 3, "only the credentials used in the last minute are kept")
	for i := range maxCountedCredentials {
		h.tries["new-"+strconv.Itoa(i)] = []time.Time{time.Now()}
	}
	h.mu.Unlock()
	require.True(t, h.mayConnect(credentialKey("after a flood")))
	h.mu.Lock()
	assert.Len(t, h.tries, 1, "a map full of opens from the last minute is forgotten")
	h.mu.Unlock()
}

// TestChannelHandlesWhatAPlaneSends: a plane's message goes to its kind's handler and is confirmed when it asks and the handler succeeds.
func TestChannelHandlesWhatAPlaneSends(t *testing.T) {
	core := &fakeCore{}
	type got struct{ plane, instance, body string }
	handled := make(chan got, 10)
	h := startHub(t, queueDB(t), core, func(h *hub) {
		h.on("test.note", func(_ context.Context, from *planeConn, msg obsproto.Message) error {
			handled <- got{from.plane, from.instance, string(msg.Body)}
			if string(msg.Body) == `"fail"` {
				return errors.New("not now")
			}
			return nil
		})
	})
	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-7", true)
	p.fullCopy()

	require.NoError(t, p.ws.WriteMessage(websocket.TextMessage, []byte("not a message")))
	p.send(obsproto.Message{ID: uuid.NewString(), Kind: "test.unknown"})
	p.send(obsproto.Message{Kind: "test.note", Body: json.RawMessage(`"plain"`)})
	assert.Equal(t, got{obsproto.SharedPlane, "q-7", `"plain"`}, <-handled)
	failing, asking := uuid.NewString(), uuid.NewString()
	p.send(obsproto.Message{ID: failing, Kind: "test.note", Body: json.RawMessage(`"fail"`)})
	<-handled
	p.send(obsproto.Message{ID: asking, Kind: "test.note", Body: json.RawMessage(`"ask"`)})
	<-handled
	assert.Equal(t, obsproto.Message{ID: asking, Kind: obsproto.KindConfirm}, p.next(), "only the handled message that asked is confirmed")
	p.quiet("nothing else is confirmed")
}

// TestChannelHealthLine: the line says connected only while seen_at is fresh.
func TestChannelHealthLine(t *testing.T) {
	db := queueDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	assert.Equal(t, channelNotConnected, channelHealth(ctx, db, now))
	seen := now.Add(-seenFor)
	require.NoError(t, db.Create(&planeState{PlaneID: obsproto.SharedPlane, SeenAt: &seen, UpdatedAt: now}).Error)
	assert.Equal(t, channelConnected, channelHealth(ctx, db, now))
	assert.Equal(t, channelNotConnected, channelHealth(ctx, db, now.Add(time.Second)), "an amp-api copy that stopped without closing leaves seen_at to go stale")
	require.NoError(t, db.Create(&planeMessage{ID: uuid.NewString(), PlaneID: obsproto.SharedPlane, Seq: 1, Kind: "test.work", Body: "{}", CreatedAt: now}).Error)
	require.NoError(t, db.Create(&planeMessage{ID: uuid.NewString(), PlaneID: orgA, Seq: 1, Kind: "test.work", Body: "{}", CreatedAt: now}).Error)
	assert.Equal(t, "not connected: 1 message waits for observability-controller", channelHealth(ctx, db, now.Add(time.Second)))
	require.NoError(t, db.Migrator().DropTable(&planeMessage{}))
	assert.Equal(t, "unknown: counting the plane's messages failed", channelHealth(ctx, db, now.Add(time.Second)), "a failed count is no empty queue")
}
