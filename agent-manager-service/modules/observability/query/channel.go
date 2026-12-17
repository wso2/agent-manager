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
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

const (
	// minRetry and maxRetry bound the wait before the channel is opened again.
	minRetry = 2 * time.Second
	maxRetry = time.Minute
	// offRetry is the longest wait while amp-api refuses the channel, so turning the module on is seen soon.
	offRetry = 10 * time.Second
	// steadyAfter is how long a connection must last for the next wait to start over.
	steadyAfter = 30 * time.Second
	// refusalsToTurnOff is how many refusals in a row, for the credential or a channel URL that answers 404, turn the module off.
	refusalsToTurnOff = 2
	// dialTimeout bounds opening the channel.
	dialTimeout = 15 * time.Second
	// silentFor is how long amp-api, which pings every 20 seconds, may stay silent before the connection is dropped.
	silentFor = 45 * time.Second
	// writeWait bounds one write to amp-api.
	writeWait = 10 * time.Second
	// maxMessageBytes caps a message from amp-api.
	maxMessageBytes = 32 << 20
	// keepHandled is how long a handled message's ID is remembered, to confirm a repeat without doing it again.
	keepHandled = 30 * time.Minute
	// minWorkRetry and maxWorkRetry bound the wait before a message whose handler failed is tried again.
	minWorkRetry = 5 * time.Second
	maxWorkRetry = 5 * time.Minute
)

// errNotConnected is a message that couldn't be sent because the channel is closed.
var errNotConnected = errors.New("not connected to amp-api")

// Handler does what a message from amp-api asks; nil confirms the message, an error has it tried again later.
type Handler func(ctx context.Context, msg obsproto.Message) error

// Channel is observability-query's end of the one WebSocket to amp-api: it keeps it open and handles each message once.
type Channel struct {
	url        string
	credential string
	instance   string
	version    string
	dialer     *websocket.Dialer
	log        *slog.Logger
	// retry and workRetry are the waits before the channel is opened again and before a failed message is tried again.
	retry     func(failures int) time.Duration
	workRetry func(failures int) time.Duration

	// workers are set before Run.
	workers map[string]*worker

	// write holds a token while a frame is written: the WebSocket takes one
	// writer at a time, and a send waiting its turn can give up.
	write chan struct{}

	mu   sync.Mutex
	conn *websocket.Conn
	// refused and missing are set once the refused credential and the 404 are logged, until the channel opens.
	refused bool
	missing bool
	// refusals counts refusals in a row for the credential or a channel URL that answers 404.
	refusals int
	off      bool
	changed  chan struct{}
	// handled is each message's ID while it is worked on, and when it was done after.
	handled map[string]time.Time
}

// NewChannel opens channelURL with credential, checking amp-api's certificate as tlsConfig says.
func NewChannel(channelURL, credential, instance, version string, tlsConfig *tls.Config, log *slog.Logger) *Channel {
	c := &Channel{
		url: channelURL, credential: credential, instance: instance, version: version, log: log,
		dialer:  &websocket.Dialer{TLSClientConfig: tlsConfig, HandshakeTimeout: dialTimeout},
		workers: map[string]*worker{}, write: make(chan struct{}, 1),
		changed: make(chan struct{}, 1), handled: map[string]time.Time{},
	}
	c.retry, c.workRetry = c.retryWait, workBackoff
	return c
}

// Handle sets the handler of a kind of message; each kind's messages are handled one at a time, in order.
func (c *Channel) Handle(kind string, h Handler) {
	c.workers[kind] = &worker{handle: h, more: make(chan struct{}, 1)}
}

// HandleInOrder sets one handler for several kinds of message, which share one worker: they are handled one at a time, in the order they came.
func (c *Channel) HandleInOrder(h Handler, kinds ...string) {
	w := &worker{handle: h, more: make(chan struct{}, 1)}
	for _, kind := range kinds {
		c.workers[kind] = w
	}
}

// Off reports whether amp-api refused the channel twice in a row: it doesn't know the credential, or the channel URL answers 404.
func (c *Channel) Off() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.off
}

// Changed is signalled each time Off changes.
func (c *Channel) Changed() <-chan struct{} { return c.changed }

// ready reports whether the channel is open.
func (c *Channel) ready() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil
}

// Run keeps the channel open until ctx ends, waiting a little longer after each failure in a row.
func (c *Channel) Run(ctx context.Context) {
	started := map[*worker]bool{}
	for _, w := range c.workers {
		if !started[w] {
			started[w] = true
			go w.run(ctx, c)
		}
	}
	failures := 0
	for ctx.Err() == nil {
		opened := time.Now()
		if ws, err := c.open(ctx); err == nil {
			c.serve(ctx, ws)
		}
		if time.Since(opened) >= steadyAfter {
			failures = 0
		}
		failures++
		select {
		case <-ctx.Done():
		case <-time.After(c.retry(failures)):
		}
	}
}

// retryWait is the wait after failures failed or dropped connections in a row: the backoff, capped while refused.
func (c *Channel) retryWait(failures int) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	wait := backoff(failures)
	if c.off || c.refusals > 0 {
		wait = min(wait, offRetry)
	}
	return wait
}

// backoff is the wait after n failures in a row: doubling from minRetry up to maxRetry, with jitter.
func backoff(n int) time.Duration {
	d := minRetry << min(n-1, 5)
	d = min(d, maxRetry)
	return d/2 + rand.N(d/2+1) //nolint:gosec // jitter, not a secret
}

// open dials amp-api with the credential in a header and notes how amp-api answered.
func (c *Channel) open(ctx context.Context) (*websocket.Conn, error) {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+c.credential)
	header.Set(obsproto.HeaderInstance, c.instance)
	header.Set(obsproto.HeaderProtocol, obsproto.Protocol)
	header.Set(obsproto.HeaderVersion, c.version)
	ws, resp, err := c.dialer.DialContext(ctx, c.url, header)
	status, code := 0, ""
	if resp != nil {
		status = resp.StatusCode
		if err != nil {
			var refusal obsproto.Refusal
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
			_ = json.Unmarshal(b, &refusal)
			code = refusal.Error
		}
		_ = resp.Body.Close()
	}
	if err != nil && status != 0 {
		err = fmt.Errorf("amp-api answered %d %s", status, code)
	} else if err != nil {
		err = fmt.Errorf("reaching amp-api: %w", redact(err))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		credential := status == http.StatusUnauthorized && code == obsproto.CredentialRefused
		notFound := status == http.StatusNotFound
		switch {
		case ctx.Err() != nil:
		case credential && !c.refused:
			c.log.Warn("observability-query: amp-api doesn't accept observability-query's credential; rerun observability-credential")
			c.refused = true
		case notFound && !c.missing:
			c.log.Warn("observability-query: the channel URL answered 404: the observability module is off in amp-api, or query.channel-url is wrong")
			c.missing = true
		case !credential && !notFound && c.refusals == 0 && !c.off:
			c.log.Warn("observability-query: opening the channel to amp-api failed; trying again", "error", err)
		}
		c.tally(credential || notFound)
		return nil, err
	}
	c.log.Info("observability-query: connected to the core", "instance", c.instance)
	c.conn, c.refused, c.missing, c.refusals = ws, false, false, 0
	if c.off {
		c.log.Info("observability-query: amp-api accepts observability-query again; accepting agent keys and reads")
		c.setOff(false)
	}
	return ws, nil
}

// tally counts a failed open and turns the module off at the second off refusal in a row. Call it holding mu.
func (c *Channel) tally(off bool) {
	if !off {
		c.refusals = 0
		return
	}
	c.refusals++
	if c.refusals >= refusalsToTurnOff && !c.off {
		c.log.Warn("observability-query: amp-api refused the channel twice in a row; refusing agent keys and reads until it opens the channel")
		c.setOff(true)
	}
}

// setOff sets off and signals Changed. Call it holding mu.
func (c *Channel) setOff(off bool) {
	c.off = off
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

// serve reads messages until the connection ends or ctx does.
func (c *Channel) serve(ctx context.Context, ws *websocket.Conn) {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
		case <-done:
		}
		_ = ws.Close()
	}()
	alive := func() { _ = ws.SetReadDeadline(time.Now().Add(silentFor)) }
	ws.SetReadLimit(maxMessageBytes)
	ws.SetPingHandler(func(data string) error {
		alive()
		_ = ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(writeWait))
		return nil
	})
	alive()
	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			break
		}
		alive()
		var msg obsproto.Message
		if err := json.Unmarshal(data, &msg); err != nil || msg.Kind == "" {
			c.log.Warn("observability-query: amp-api sent a frame that is no message")
			continue
		}
		c.take(msg)
	}
	c.mu.Lock()
	c.conn = nil
	c.mu.Unlock()
	if ctx.Err() == nil {
		c.log.Warn("observability-query: the channel to amp-api closed; opening it again")
	}
}

// take passes one message on to its kind's worker.
func (c *Channel) take(msg obsproto.Message) {
	w := c.workers[msg.Kind]
	if w == nil && msg.Kind == obsproto.KindConfirm {
		return
	}
	if w == nil {
		c.log.Warn("observability-query: amp-api sent a message this observability-query handles no kind of; it waits in amp-api", "kind", msg.Kind)
		return
	}
	if msg.ID != "" && msg.Kind != obsproto.KindConfirm {
		c.mu.Lock()
		done, known := c.handled[msg.ID]
		if !known {
			c.handled[msg.ID] = time.Time{}
		}
		c.mu.Unlock()
		if known {
			if !done.IsZero() {
				_ = c.send(context.Background(), obsproto.Message{ID: msg.ID, Kind: obsproto.KindConfirm})
			}
			return
		}
	}
	w.add(job{msg: msg})
}

// finished marks a message handled, forgets those handled long ago, and confirms it.
func (c *Channel) finished(id string) {
	now := time.Now()
	c.mu.Lock()
	c.handled[id] = now
	for old, at := range c.handled {
		if !at.IsZero() && now.Sub(at) > keepHandled {
			delete(c.handled, old)
		}
	}
	c.mu.Unlock()
	_ = c.send(context.Background(), obsproto.Message{ID: id, Kind: obsproto.KindConfirm})
}

// Send sends amp-api a message that asks for no confirmation.
func (c *Channel) Send(kind string, body any) error {
	return c.SendContext(context.Background(), kind, body)
}

// SendContext is Send, giving up if ctx ends while the message waits its turn.
func (c *Channel) SendContext(ctx context.Context, kind string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.send(ctx, obsproto.Message{Kind: kind, Body: raw})
}

// send writes one message on the open connection, unless ctx ends while it waits its turn.
func (c *Channel) send(ctx context.Context, msg obsproto.Message) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	c.mu.Lock()
	ws := c.conn
	c.mu.Unlock()
	if ws == nil {
		return errNotConnected
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case c.write <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-c.write }()
	_ = ws.SetWriteDeadline(time.Now().Add(writeWait))
	if err := ws.WriteMessage(websocket.TextMessage, b); err != nil {
		return fmt.Errorf("writing to amp-api: %w", redact(err))
	}
	return nil
}

// job is a message waiting for its handler, and how often the handler failed on it.
type job struct {
	msg      obsproto.Message
	failures int
}

// worker runs one kind's handler on its messages, one at a time, in the order they came.
type worker struct {
	handle Handler
	more   chan struct{}

	mu    sync.Mutex
	queue []job
}

// add queues a job.
func (w *worker) add(j job) {
	w.mu.Lock()
	w.queue = append(w.queue, j)
	w.mu.Unlock()
	select {
	case w.more <- struct{}{}:
	default:
	}
}

// next takes the oldest job, if any.
func (w *worker) next() (job, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.queue) == 0 {
		return job{}, false
	}
	j := w.queue[0]
	w.queue = w.queue[1:]
	return j, true
}

// run handles jobs until ctx ends: a handled message is confirmed, a failed one goes to the back after a wait.
func (w *worker) run(ctx context.Context, c *Channel) {
	for {
		j, ok := w.next()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-w.more:
			}
			continue
		}
		err := w.handle(ctx, j.msg)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			j.failures++
			wait := c.workRetry(j.failures)
			c.log.Warn("observability-query: handling a message from amp-api failed; trying it again later",
				"kind", j.msg.Kind, "message", j.msg.ID, "attempt", j.failures, "retryIn", wait.String(), "error", err)
			time.AfterFunc(wait, func() { w.add(j) })
		case j.msg.ID != "" && j.msg.Kind != obsproto.KindConfirm:
			c.finished(j.msg.ID)
		}
	}
}

// workBackoff is the wait after a message's handler failed n times: doubling from minWorkRetry up to maxWorkRetry.
func workBackoff(n int) time.Duration {
	return min(minWorkRetry<<min(n-1, 6), maxWorkRetry)
}

// redact keeps a transport error's cause without the URL it was for.
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// CoreTLS checks channelURL is wss with no login and says how amp-api's certificate is checked: fully, unless skipVerify.
func CoreTLS(channelURL string, skipVerify bool) (*tls.Config, error) {
	u, err := url.Parse(channelURL)
	if err != nil || u.Scheme != "wss" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("amp-api's channel URL must be wss://host[:port]/path with no login or query")
	}
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: skipVerify, //nolint:gosec // only when the operator sets it; serve logs a warning
	}, nil
}
