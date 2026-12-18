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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

const (
	// writeWait bounds one write to a plane.
	writeWait = 10 * time.Second
	// maxInbound caps a message a plane sends.
	maxInbound = obsproto.MaxPlaneMessageBytes
	// connectsPerMinute caps how often one credential may open the channel.
	connectsPerMinute = 30
	// maxCountedCredentials is how many credentials' tries the hub counts before it forgets the idle ones.
	maxCountedCredentials = 10000
	// connsPerPlane caps a plane's open connections to one amp-api copy, so one plane can't fill the hub.
	connsPerPlane = 8
	// WebSocket close codes the hub uses.
	closeNormal    = websocket.CloseNormalClosure
	closeGoingAway = websocket.CloseGoingAway
	closeRefused   = websocket.ClosePolicyViolation
)

// upgrader upgrades a plane's request; a plane is no browser, so any origin passes.
var upgrader = websocket.Upgrader{
	HandshakeTimeout: 10 * time.Second,
	CheckOrigin:      func(*http.Request) bool { return true },
}

// planeConn is one open channel: a plane's instance connected to this amp-api copy.
type planeConn struct {
	plane    string
	instance string
	ws       *websocket.Conn
	// write serializes frames: the WebSocket takes one writer at a time.
	write  sync.Mutex
	closed atomic.Bool
	// pong is when the plane last answered a ping, in Unix nanoseconds.
	pong atomic.Int64
}

// send writes one message.
func (c *planeConn) send(msg obsproto.Message) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return c.frame(websocket.TextMessage, b)
}

// frame writes one frame within writeWait.
func (c *planeConn) frame(kind int, data []byte) error {
	if c.closed.Load() {
		return errors.New("the connection is closed")
	}
	c.write.Lock()
	defer c.write.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(writeWait))
	return c.ws.WriteMessage(kind, data)
}

// close says why and closes the connection, once.
func (c *planeConn) close(code int, reason string) {
	if c.closed.Swap(true) {
		return
	}
	c.write.Lock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(time.Second))
	_ = c.ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason))
	c.write.Unlock()
	_ = c.ws.Close()
}

// refuse answers a request that opens no channel.
func refuse(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, obsproto.Refusal{Error: code, Message: message})
}

// serveChannel serves GET /api/internal/v1/ws/observability/connect: it checks the credential, then keeps the channel.
func (h *hub) serveChannel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	credential, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	in := modkit.CheckIn{
		Credential: strings.TrimSpace(credential), Instance: r.Header.Get(obsproto.HeaderInstance),
		Protocol: r.Header.Get(obsproto.HeaderProtocol), Version: r.Header.Get(obsproto.HeaderVersion),
	}
	if !ok || in.Credential == "" {
		refuse(w, http.StatusUnauthorized, obsproto.CredentialRefused, "a credential is required")
		return
	}
	if in.Protocol == "" {
		refuse(w, http.StatusBadRequest, "invalid_request", "the "+obsproto.HeaderProtocol+" header is required")
		return
	}
	// Counted before the check-in, which records the instance, so too many opens write nothing.
	if !h.mayConnect(credentialKey(in.Credential)) {
		w.Header().Set("Retry-After", "60")
		refuse(w, http.StatusTooManyRequests, "rate_limited", "the plane opened the channel too often; retry in a minute")
		return
	}
	wl, err := h.checkIn(ctx, in)
	plane, known := "", false
	if err == nil {
		plane, known, err = h.planeOf(ctx, wl)
	}
	switch {
	case errors.Is(err, modkit.ErrInvalidCredential), err == nil && !known:
		refuse(w, http.StatusUnauthorized, obsproto.CredentialRefused, "the credential opens no observability plane's channel")
		return
	case errors.Is(err, modkit.ErrUnsupportedProtocol):
		refuse(w, http.StatusConflict, obsproto.ProtocolRefused, "amp-api speaks "+obsproto.Protocol)
		return
	case errors.Is(err, modkit.ErrInvalidCheckIn):
		refuse(w, http.StatusBadRequest, "invalid_request", "the instance, protocol and version headers hold no spaces")
		return
	case err != nil:
		h.log.ErrorContext(ctx, "observability: checking a plane's connection failed", "error", err)
		refuse(w, http.StatusServiceUnavailable, "unavailable", "the connection could not be checked; retry")
		return
	}
	if !h.reserve(plane, wl.Instance) {
		h.log.WarnContext(ctx, "observability: a plane has as many open connections as it may; refusing another", "plane", plane, "instance", wl.Instance, "limit", connsPerPlane)
		w.Header().Set("Retry-After", "60")
		refuse(w, http.StatusTooManyRequests, "too_many_connections", "the plane has as many open connections as it may; retry in a minute")
		return
	}
	reserved := true
	defer func() {
		if reserved {
			h.release(plane)
		}
	}()
	if err := h.opened(ctx, plane); err != nil {
		h.log.ErrorContext(ctx, "observability: recording a plane's first connection failed", "plane", plane, "error", err)
		refuse(w, http.StatusServiceUnavailable, "unavailable", "the connection could not be recorded; retry")
		return
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(maxInbound)
	c := &planeConn{plane: plane, instance: wl.Instance, ws: ws}
	c.pong.Store(time.Now().UnixNano())
	ws.SetPongHandler(func(string) error {
		c.pong.Store(time.Now().UnixNano())
		return nil
	})
	if err := h.sendFullCopy(ctx, c); err != nil {
		h.log.ErrorContext(ctx, "observability: sending a plane its full copy failed", "plane", plane, "instance", c.instance, "error", err)
		c.close(websocket.CloseInternalServerErr, "the full copy could not be sent")
		return
	}
	// Nothing reads pongs while the copy is sent, so the wait for one starts after it.
	c.pong.Store(time.Now().UnixNano())
	// Seen before it can get a message, so a call that gives up on a message sent to it cancels what it asked for.
	h.seen(ctx, plane)
	h.register(c)
	h.release(plane)
	reserved = false
	h.log.InfoContext(ctx, "observability: a plane connected", "plane", plane, "instance", c.instance)
	stop, kept := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(kept)
		h.keepAlive(ctx, c, in, stop)
	}()
	h.read(ctx, c)
	close(stop)
	// keepAlive may be recording the plane as seen; the connection is over once that is done.
	<-kept
	h.unregister(c)
	h.log.InfoContext(ctx, "observability: a plane disconnected", "plane", plane, "instance", c.instance)
}

// mayConnect counts a connection with the credential key and reports whether it is within connectsPerMinute.
func (h *hub) mayConnect(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if len(h.tries) >= maxCountedCredentials {
		for k, at := range h.tries {
			if len(at) == 0 || now.Sub(at[len(at)-1]) >= time.Minute {
				delete(h.tries, k)
			}
		}
		// Opens with made-up credentials can fill it within a minute, so then it forgets them all.
		if len(h.tries) >= maxCountedCredentials {
			clear(h.tries)
		}
	}
	recent := h.tries[key][:0]
	for _, at := range h.tries[key] {
		if now.Sub(at) < time.Minute {
			recent = append(recent, at)
		}
	}
	if len(recent) >= connectsPerMinute {
		h.tries[key] = recent
		return false
	}
	h.tries[key] = append(recent, now)
	return true
}

// credentialKey is a credential as mayConnect counts it, which keeps no credential in memory.
func credentialKey(credential string) string {
	sum := sha256.Sum256([]byte(credential))
	return hex.EncodeToString(sum[:])
}

// reserve holds one of plane's connsPerPlane places on this copy for a connection being opened; one that replaces an
// open connection of the same instance needs no new place.
func (h *hub) reserve(plane, instance string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.opening[plane]
	if p := h.planes[plane]; p != nil {
		for _, c := range p.conns {
			if c.instance != instance {
				n++
			}
		}
	}
	if n >= connsPerPlane {
		return false
	}
	h.opening[plane]++
	return true
}

// release gives back the place reserve held, once the connection is registered or failed to open.
func (h *hub) release(plane string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.opening[plane]--; h.opening[plane] <= 0 {
		delete(h.opening, plane)
	}
}

// read handles what the plane sends until the connection ends.
func (h *hub) read(ctx context.Context, c *planeConn) {
	for {
		_, data, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		var msg obsproto.Message
		if err := json.Unmarshal(data, &msg); err != nil || msg.Kind == "" {
			h.log.WarnContext(ctx, "observability: a plane sent a frame that is no message", "plane", c.plane, "instance", c.instance)
			continue
		}
		if msg.Kind == obsproto.KindConfirm {
			h.confirmed(ctx, c.plane, msg.ID)
			continue
		}
		handle := h.handlers[msg.Kind]
		if handle == nil {
			h.log.WarnContext(ctx, "observability: a plane sent a message of an unknown kind", "plane", c.plane, "kind", msg.Kind)
			continue
		}
		if err := handle(ctx, c, msg); err != nil {
			h.log.WarnContext(ctx, "observability: handling a plane's message failed", "plane", c.plane, "kind", msg.Kind, "error", err)
			continue
		}
		if msg.ID != "" {
			_ = c.send(obsproto.Message{ID: msg.ID, Kind: obsproto.KindConfirm})
		}
	}
}

// keepAlive pings the plane and checks its credential again on every tick, and closes a connection that fails either.
func (h *hub) keepAlive(ctx context.Context, c *planeConn, in modkit.CheckIn, stop <-chan struct{}) {
	t := time.NewTicker(h.pingEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		if time.Since(time.Unix(0, c.pong.Load())) > h.pongWait {
			h.log.WarnContext(ctx, "observability: a plane answered no ping; closing its connection", "plane", c.plane, "instance", c.instance)
			c.close(closeGoingAway, "no pong")
			return
		}
		if !h.stillTrusted(ctx, c, in) {
			c.close(closeRefused, "the credential is no longer accepted")
			return
		}
		h.mark(ctx, c.plane, false)
		if err := c.frame(websocket.PingMessage, nil); err != nil {
			c.close(closeGoingAway, "ping failed")
			return
		}
	}
}

// stillTrusted reports whether c's credential is still accepted and still names c's plane; a check that fails for
// another reason keeps the connection.
func (h *hub) stillTrusted(ctx context.Context, c *planeConn, in modkit.CheckIn) bool {
	wl, err := h.checkIn(ctx, in)
	plane, known := c.plane, true
	if err == nil {
		plane, known, err = h.planeOf(ctx, wl)
	}
	switch {
	case errors.Is(err, modkit.ErrInvalidCredential), err == nil && (!known || plane != c.plane):
		h.log.WarnContext(ctx, "observability: a connected plane's credential is no longer accepted; closing its connection", "plane", c.plane, "instance", c.instance)
		return false
	case err != nil:
		h.log.WarnContext(ctx, "observability: checking a connected plane failed", "plane", c.plane, "error", err)
	}
	return true
}
