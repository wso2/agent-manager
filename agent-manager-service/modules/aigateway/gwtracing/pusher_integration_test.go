//go:build integration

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
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspankey"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/websocket"
)

// issuer stands in for the observability module: it hands out random
// stand-in keys and records what it was asked for and told to cancel.
type issuer struct {
	mu       sync.Mutex
	endpoint string
	keys     map[string]string
	asked    int
	cancels  []string
}

func (f *issuer) GatewayKey(context.Context, spankeyv1.GatewayKeyRequest) (spankeyv1.GatewayKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	raw := make([]byte, 24)
	_, _ = rand.Read(raw)
	id, key := uuid.NewString(), "test-"+hex.EncodeToString(raw)
	f.keys[id] = key
	return spankeyv1.GatewayKey{ID: id, Token: key, IssuedAt: time.Now()}, nil
}

func (f *issuer) CancelGatewayKeys(_ context.Context, _ *gorm.DB, c spankeyv1.GatewayKeyCancel) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancels = append(f.cancels, c.KeyID)
	return nil
}

func (f *issuer) GatewayEndpoint(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.endpoint, nil
}

func (f *issuer) setEndpoint(endpoint string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.endpoint = endpoint
}

// cancelled are the IDs of the keys cancelled so far.
func (f *issuer) cancelled() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.cancels...)
}

// key is the key handed out as id.
func (f *issuer) key(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keys[id]
}

// askedCount is how many keys were asked for.
func (f *issuer) askedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked
}

// made are all keys handed out so far.
func (f *issuer) made() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.keys))
	for _, k := range f.keys {
		out = append(out, k)
	}
	return out
}

// noDefaultOrg is a core with no default organization.
type noDefaultOrg struct{}

func (noDefaultOrg) DefaultOrgID(context.Context) string { return "" }

// replica is one amp-api's share of the work: its event hub, its gateway
// connections and its pusher, over the shared database.
type replica struct {
	hub     *eventhub.SQLBackend
	manager *websocket.Manager
	keys    *gwspankey.Service
	pusher  *Pusher
}

// newReplica is an amp-api whose observability module is on as iss, or off
// when on is false.
func newReplica(t *testing.T, iss *issuer, on bool, log *slog.Logger) *replica {
	t.Helper()
	cfg := eventhub.DefaultSQLBackendConfig()
	cfg.PollInterval = 20 * time.Millisecond
	hub, err := eventhub.NewSQLBackend(db.GetDB(), log, cfg)
	require.NoError(t, err)
	require.NoError(t, hub.Initialize())
	t.Cleanup(func() { _ = hub.Close() })
	manager := websocket.NewManager(websocket.DefaultManagerConfig(), hub)
	t.Cleanup(manager.Shutdown)
	keys := gwspankey.NewService(db.GetDB(), gwconfig.Settings{}, noDefaultOrg{}, log)
	keys.Use(func() (spankeyv1.GatewayIssuer, bool) { return iss, on })
	keys.UseChanged(gwsvc.NewGatewayEventsService(hub).PublishTracingChanged)
	pusher := New(keys, log)
	pusher.retry = 20 * time.Millisecond
	manager.UseTracing(pusher.Changed)
	return &replica{hub: hub, manager: manager, keys: keys, pusher: pusher}
}

// connect connects the organization's gateway to r as the WebSocket route
// does; accepts says whether its controller accepts the tracing event.
func (r *replica) connect(t *testing.T, org, gatewayID string, accepts bool) *transport {
	t.Helper()
	tr := &transport{}
	require.NoError(t, r.hub.RegisterGateway(gatewayID))
	conn, err := r.manager.Register(gatewayID, tr, "")
	require.NoError(t, err)
	if accepts {
		r.pusher.Connected(conn, org)
	}
	t.Cleanup(func() {
		r.pusher.Disconnected(conn)
		r.manager.Unregister(gatewayID, conn.ConnectionID)
	})
	return tr
}

// captureLogs sends every log line, the default logger's too, to the returned buffer.
func captureLogs(t *testing.T) (*slog.Logger, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	old := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(old) })
	return log, logs
}

// noKeyStored checks that no key made is in a log line or an event row.
func noKeyStored(t *testing.T, logs *syncBuffer, iss *issuer, gateways ...string) {
	t.Helper()
	var data []string
	require.NoError(t, db.GetDB().Table("mod_ai_gateway_gateway_events").Where("gateway_id IN ?", gateways).
		Pluck("event_data", &data).Error)
	require.NotEmpty(t, data)
	for _, key := range iss.made() {
		assert.NotContains(t, logs.String(), key, "a gateway key in a log line")
		for _, d := range data {
			assert.NotContains(t, d, key, "a gateway key in an event row")
		}
	}
}

// A sent key cancelled on one amp-api has the gateway connected to the other
// sent a new key; a key a user makes or cancels sends nothing. Other
// gateways, and a controller that doesn't accept the event, get nothing.
func TestAChangeOnOneAmpAPIReachesTheGatewayOnTheOther(t *testing.T) {
	ctx := context.Background()
	log, logs := captureLogs(t)
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both").UUID.String()
	other := gwtest.Gateway(t, db.GetDB(), org, "both").UUID.String()
	released := gwtest.Gateway(t, db.GetDB(), org, "both").UUID.String()
	iss := &issuer{endpoint: "http://otel-collector:4319", keys: map[string]string{}}
	a, b := newReplica(t, iss, true, log), newReplica(t, iss, true, log)

	toGW := b.connect(t, org, gw, true)
	toOther := b.connect(t, org, other, true)
	toReleased := b.connect(t, org, released, false)
	require.Eventually(t, func() bool { return toGW.count() == 1 && toOther.count() == 1 }, 5*time.Second, 10*time.Millisecond)
	first := toGW.events(t)[0]
	assert.Equal(t, "http://otel-collector:4319", first.Endpoint)
	assert.NotEmpty(t, first.Token)

	// sentKey is the ID of the gateway's one listed sent key.
	sentKey := func() string {
		keys, err := a.keys.List(ctx, org, gw)
		require.NoError(t, err)
		var ids []string
		for _, k := range keys {
			if k.Sent {
				ids = append(ids, k.ID)
			}
		}
		require.Len(t, ids, 1)
		return ids[0]
	}

	require.NoError(t, a.keys.Cancel(ctx, org, gw, sentKey()))
	require.Eventually(t, func() bool { return toGW.count() == 2 }, 5*time.Second, 10*time.Millisecond)
	second := toGW.events(t)[1]
	assert.Equal(t, "http://otel-collector:4319", second.Endpoint)
	assert.NotEqual(t, first.Token, second.Token)

	made, err := a.keys.Make(ctx, org, gw)
	require.NoError(t, err)
	require.NoError(t, a.keys.Cancel(ctx, org, gw, made.ID))
	require.NoError(t, gwsvc.NewGatewayEventsService(a.hub).PublishTracingChanged(ctx, nil, released))
	require.NoError(t, a.keys.Cancel(ctx, org, gw, sentKey()))
	require.Eventually(t, func() bool { return toGW.count() == 3 }, 5*time.Second, 10*time.Millisecond)
	third := toGW.events(t)[2]

	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 3, toGW.count(), "a key a user made or cancelled sent something")
	assert.Equal(t, 1, toOther.count(), "another gateway was sent the change")
	assert.Zero(t, toReleased.count(), "a controller that doesn't accept the event was sent something")
	assert.Len(t, iss.cancelled(), 3, "only the two sent keys and the user's key are cancelled")
	listed, err := a.keys.List(ctx, org, gw)
	require.NoError(t, err)
	require.Len(t, listed, 1, "only the last key sent stays")
	assert.Equal(t, iss.key(listed[0].ID), third.Token)
	noKeyStored(t, logs, iss, gw, released)
}

// After a restart with a new address, the gateway that reconnects is sent it,
// with a new key, and the key sent before is cancelled.
func TestANewAddressReachesTheGatewayWhenItReconnects(t *testing.T) {
	log, logs := captureLogs(t)
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both").UUID.String()
	iss := &issuer{endpoint: "http://otel-collector:4319", keys: map[string]string{}}

	before := newReplica(t, iss, true, log).connect(t, org, gw, true)
	require.Eventually(t, func() bool { return before.count() == 1 }, 5*time.Second, 10*time.Millisecond)
	old := before.events(t)[0]

	iss.setEndpoint("https://gateway-otel.example.com:4319")
	after := newReplica(t, iss, true, log).connect(t, org, gw, true)
	require.Eventually(t, func() bool { return after.count() == 1 }, 5*time.Second, 10*time.Millisecond)
	got := after.events(t)[0]
	assert.Equal(t, "https://gateway-otel.example.com:4319", got.Endpoint)
	assert.NotEqual(t, old.Token, got.Token)
	require.Eventually(t, func() bool { return len(iss.cancelled()) == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, old.Token, iss.key(iss.cancelled()[0]), "the key sent before wasn't cancelled")
	assert.NotContains(t, logs.String(), got.Token)
}

// With the observability module off, or with no address for gateways, the
// gateway is sent no address, so it uses its own tracing settings, and no key
// is asked for.
func TestWithNoCollectorNamedTheGatewayIsSentNoAddress(t *testing.T) {
	for name, tc := range map[string]struct {
		endpoint string
		on       bool
	}{
		"module off":    {endpoint: "http://otel-collector:4319"},
		"address unset": {on: true},
	} {
		t.Run(name, func(t *testing.T) {
			log, _ := captureLogs(t)
			org := dbtest.Org(t, db.GetDB())
			gw := gwtest.Gateway(t, db.GetDB(), org, "both").UUID.String()
			iss := &issuer{endpoint: tc.endpoint, keys: map[string]string{}}

			tr := newReplica(t, iss, tc.on, log).connect(t, org, gw, true)
			require.Eventually(t, func() bool { return tr.count() == 1 }, 5*time.Second, 10*time.Millisecond)
			assert.Equal(t, []Payload{{}}, tr.events(t))
			assert.Zero(t, iss.askedCount())
		})
	}
}
