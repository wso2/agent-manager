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

// Package gwtracing tells each connected gateway controller that accepts it
// where to send its spans, with a gateway key made for its connection: when
// it connects, and again when that changes.
package gwtracing

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspankey"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/websocket"
)

// EventType is the event a controller is sent: send spans to Endpoint, with
// Token as a bearer token. No endpoint means Agent Manager names no collector,
// and the gateway uses its own tracing settings.
const EventType = "tracing.updated"

// A target that couldn't be made is tried again after retryInterval, then after twice the wait before, up to maxRetryInterval.
const (
	retryInterval    = 5 * time.Second
	maxRetryInterval = time.Minute
)

// cleanupTimeout bounds cancelling keys once the send is done.
const cleanupTimeout = 10 * time.Second

// Payload is the event's payload.
type Payload struct {
	Endpoint string `json:"endpoint"`
	Token    string `json:"token,omitempty"`
}

// Targets makes what a gateway's connection is sent, and cancels the sent
// keys it replaces.
type Targets interface {
	ConnectionTarget(ctx context.Context, orgID, gatewayID string) (gwspankey.Target, error)
	Delivered(ctx context.Context, orgID, gatewayID string, replaces []string) error
	Undelivered(ctx context.Context, orgID, gatewayID, keyID string) error
}

// Pusher sends connected gateways their tracing target.
type Pusher struct {
	targets  Targets
	log      *slog.Logger
	retry    time.Duration
	maxRetry time.Duration

	mu    sync.Mutex
	conns map[*websocket.Connection]*pushes
}

// pushes is one connection's sends: kick asks for one more.
type pushes struct {
	orgID  string
	kick   chan struct{}
	cancel context.CancelFunc
}

// New returns a pusher that makes targets with targets.
func New(targets Targets, log *slog.Logger) *Pusher {
	return &Pusher{targets: targets, log: log, retry: retryInterval, maxRetry: maxRetryInterval, conns: map[*websocket.Connection]*pushes{}}
}

// Connected sends conn, of the organization's gateway, its target now and on
// each Changed, until Disconnected.
func (p *Pusher) Connected(conn *websocket.Connection, orgID string) {
	ctx, cancel := context.WithCancel(context.Background())
	st := &pushes{orgID: orgID, kick: make(chan struct{}, 1), cancel: cancel}
	st.kick <- struct{}{}
	p.mu.Lock()
	if old := p.conns[conn]; old != nil {
		old.cancel()
	}
	p.conns[conn] = st
	p.mu.Unlock()
	go p.run(ctx, conn, st)
}

// Changed sends conn its target again, if it is connected here; changes that
// come while a send waits make one more send.
func (p *Pusher) Changed(conn *websocket.Connection) {
	p.mu.Lock()
	st := p.conns[conn]
	p.mu.Unlock()
	if st == nil {
		return
	}
	select {
	case st.kick <- struct{}{}:
	default:
	}
}

// Disconnected stops sending conn its target.
func (p *Pusher) Disconnected(conn *websocket.Connection) {
	p.mu.Lock()
	st := p.conns[conn]
	delete(p.conns, conn)
	p.mu.Unlock()
	if st != nil {
		st.cancel()
	}
}

// run sends conn its target on each kick, and again while one can't be made,
// waiting twice as long each time up to maxRetry, until ctx ends. A kick or a
// send that works starts the wait from retry again; a gateway that isn't
// found waits for the next kick. A failure is logged once until a send works.
func (p *Pusher) run(ctx context.Context, conn *websocket.Connection, st *pushes) {
	var retry <-chan time.Time
	wait := p.retry
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-st.kick:
			wait = p.retry
		case <-retry:
		}
		retry = nil
		err := p.push(ctx, conn, st.orgID)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, gwerr.ErrGatewayNotFound):
			p.log.Warn("Failed to send the gateway where to send its spans: the gateway is not found, so it is tried again on its next change",
				"orgID", st.orgID, "gatewayID", conn.GatewayID)
			failing = false
		case err != nil:
			if !failing {
				p.log.Warn("Failed to send the gateway where to send its spans, trying again after a wait that doubles up to a minute",
					"orgID", st.orgID, "gatewayID", conn.GatewayID, "error", err)
			}
			failing = true
			retry = time.After(wait)
			wait = min(wait*2, p.maxRetry)
		default:
			failing = false
			wait = p.retry
		}
	}
}

// push sends conn its target once. A target with an address is a new key:
// one that doesn't reach the gateway is cancelled, and one that does cancels
// the sent keys it replaces. The key is never logged.
func (p *Pusher) push(ctx context.Context, conn *websocket.Connection, orgID string) error {
	target, err := p.targets.ConnectionTarget(ctx, orgID, conn.GatewayID)
	if err != nil {
		return err
	}
	evt := eventhub.NewGatewayEvent(EventType, "UPDATE", conn.GatewayID, Payload{Endpoint: target.Endpoint, Token: target.Key})
	err = evt.Err()
	if err == nil {
		err = conn.Send([]byte(evt.EventData))
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	if err != nil {
		if target.KeyID != "" {
			if cerr := p.targets.Undelivered(cleanup, orgID, conn.GatewayID, target.KeyID); cerr != nil {
				p.log.Error("Failed to cancel a gateway key that didn't reach its gateway", "orgID", orgID,
					"gatewayID", conn.GatewayID, "keyID", target.KeyID, "error", cerr)
			}
		}
		if conn.IsClosed() {
			return nil
		}
		return err
	}
	if target.KeyID == "" {
		p.log.Info("Told the gateway that Agent Manager names no collector for it, so it uses its own tracing settings",
			"orgID", orgID, "gatewayID", conn.GatewayID)
		return nil
	}
	p.log.Info("Sent the gateway where to send its spans, with a new gateway key", "orgID", orgID,
		"gatewayID", conn.GatewayID, "keyID", target.KeyID, "endpoint", target.Endpoint)
	if err := p.targets.Delivered(cleanup, orgID, conn.GatewayID, target.Replaces); err != nil {
		p.log.Error("Failed to cancel the gateway keys sent before", "orgID", orgID, "gatewayID", conn.GatewayID, "error", err)
	}
	return nil
}
