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

package tests

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwctl"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwkey"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtracing"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/websocket"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// planeKeys runs observability-controller's channel with its key signer on signer, which signs gateway keys and carries out gateway key cancels, until stop is called.
func (w obsWorld) planeKeys(t *testing.T, signer *controller.Signer) (stop func()) {
	t.Helper()
	target, cfg := w.channelServer(t)
	log := slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c := controller.NewChannel(target, w.credential(t), "q-0", "test", cfg, log)
	controller.NewKeySigner(c, signer, log).Register()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
	t.Cleanup(stop)
	eventually(t, "the channel shown as connected", func() bool { return w.channelLine(t) == "connected" })
	return stop
}

// gatewayKeyWorkLeft counts organization A's key requests and every key.sign and key.cancel message still in the database.
func (w obsWorld) gatewayKeyWorkLeft(t *testing.T) int64 {
	t.Helper()
	var rows, messages int64
	require.NoError(t, w.db.Table("mod_observability_key_requests").Where("org_id = ?", w.a.id).Count(&rows).Error)
	require.NoError(t, w.db.Table("mod_observability_plane_messages").
		Where("kind IN ?", []string{obsproto.KindKeySign, obsproto.KindKeyCancel}).Count(&messages).Error)
	return rows + messages
}

// waitingKeyCancels are the key.cancel messages waiting for the shared plane that name organization A.
func (w obsWorld) waitingKeyCancels(t *testing.T) []obsproto.KeyCancel {
	t.Helper()
	var rows []struct{ Body string }
	require.NoError(t, w.db.Table("mod_observability_plane_messages").Select("body").
		Where("plane_id = ? AND kind = ?", obsproto.SharedPlane, obsproto.KindKeyCancel).Scan(&rows).Error)
	var out []obsproto.KeyCancel
	for _, r := range rows {
		var c obsproto.KeyCancel
		require.NoError(t, json.Unmarshal([]byte(r.Body), &c))
		if c.OrgID == w.a.id {
			out = append(out, c)
		}
	}
	return out
}

// gatewayKeyAt checks token against the keys URL's key set as the collector's
// gateway port does, with the gateway issuer and audience, and returns its
// claims.
func gatewayKeyAt(t *testing.T, signer *controller.Signer, token string) (jwt.MapClaims, bool) {
	t.Helper()
	set, err := signer.KeySet(context.Background())
	require.NoError(t, err)
	var keys struct {
		Keys []struct{ Kid, X, Y string } `json:"keys"`
	}
	require.NoError(t, json.Unmarshal(set, &keys))
	for _, k := range keys.Keys {
		x, err1 := base64.RawURLEncoding.DecodeString(k.X)
		y, err2 := base64.RawURLEncoding.DecodeString(k.Y)
		require.NoError(t, errors.Join(err1, err2))
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
		require.NoError(t, err)
		claims := jwt.MapClaims{}
		_, err = jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return pub, nil },
			jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(obsproto.KeyIssuer),
			jwt.WithAudience(obsproto.GatewayKeyAudience), jwt.WithExpirationRequired())
		if err == nil {
			return claims, true
		}
	}
	return nil, false
}

// gatewayKeyService is the AI Gateway module's gateway keys on database, with
// the observability module as the running modules have it, for the registered
// gateway bundled in org.
func gatewayKeyService(database *gorm.DB, bundled gwconfig.DefaultGateway, org string) *gwkey.Service {
	svc := gwkey.NewService(database, gwconfig.Settings{DefaultGateway: bundled}, fixedOrg(org), slog.New(slog.DiscardHandler))
	svc.Use(func() (spankeyv1.GatewayIssuer, bool) {
		return coreext.Lookup[spankeyv1.GatewayIssuer](spankeyv1.GatewayKeys.ID())
	})
	return svc
}

// fixedOrg is a core whose default organization is the string.
type fixedOrg string

func (o fixedOrg) DefaultOrgID(context.Context) string { return string(o) }

// TestObservabilityGatewayKeys: the AI Gateway module's gateway keys are asked
// for and cancelled over the observability module's channel to
// observability-controller: it signs each key with a key pair of its own, names
// the gateway and its organization, and serves the public half at the keys
// URL until a cancel reaches it, also one made while it was away. With no
// plane a key request gets "didn't answer" and leaves nothing. Keys outlive
// its restart; deleting a gateway queues the cancel of all its keys as it
// answers; another
// organization's gateway gets no key or cancel; no key is logged; with the
// module off there are none to make.
func TestObservabilityGatewayKeys(t *testing.T) {
	w := newObsWorld(t)
	ctx := context.Background()
	gw := gwtest.GatewayIn(t, w.db, w.a.id, "both")
	keys := gatewayKeyService(w.db, gwconfig.DefaultGateway{}, "")
	_, on := coreext.Lookup[spankeyv1.GatewayIssuer](spankeyv1.GatewayKeys.ID())
	assert.False(t, on, "the gateway key capability with the module off")
	_, err := keys.Make(ctx, w.a.id, gw.UUID.String())
	assert.ErrorIs(t, err, gwkey.ErrObservabilityOff)

	w = w.restart(observability.Name)
	signingKey := filepath.Join(t.TempDir(), "signing-key.pem")
	plane := newObsPlane(t)
	signer, err := controller.LoadSigner(signingKey, plane.db)
	require.NoError(t, err)

	// With no plane connected the request gets "didn't answer" within its wait and leaves nothing.
	_, err = keys.Make(ctx, w.a.id, gw.UUID.String())
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	assert.Zero(t, w.gatewayKeyWorkLeft(t), "a key request, its message or a cancel is left with no plane")
	listed, err := keys.List(ctx, w.a.id, gw.UUID.String())
	require.NoError(t, err)
	assert.Empty(t, listed, "a key nobody got is listed")

	stop := w.planeKeys(t, signer)
	first, err := keys.Make(ctx, w.a.id, gw.UUID.String())
	require.NoError(t, err)
	claims, ok := gatewayKeyAt(t, signer, first.Key)
	require.True(t, ok, "the gateway key doesn't verify at the keys URL")
	assert.Equal(t, gw.UUID.String(), claims["sub"])
	assert.Equal(t, w.a.id, claims["org_id"])
	assert.Equal(t, first.ID, claims["jti"])
	assert.False(t, verifiesAt(t, signer, first.Key), "the agent port's check takes a gateway key")
	listed, err = keys.List(ctx, w.a.id, gw.UUID.String())
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, first.ID, listed[0].ID)

	// Another organization's user names this gateway: not found, and nothing
	// is asked of the data plane.
	_, err = keys.Make(ctx, w.b.id, gw.UUID.String())
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
	assert.ErrorIs(t, keys.Cancel(ctx, w.b.id, gw.UUID.String(), first.ID), gwerr.ErrGatewayNotFound)
	_, ok = gatewayKeyAt(t, signer, first.Key)
	assert.True(t, ok, "another organization cancelled the key")

	// A cancel made while observability-controller is away arrives once it
	// connects again, after a restart that keeps the keys made before.
	second, err := keys.Make(ctx, w.a.id, gw.UUID.String())
	require.NoError(t, err)
	stop()
	require.NoError(t, keys.Cancel(ctx, w.a.id, gw.UUID.String(), first.ID))
	time.Sleep(200 * time.Millisecond)
	_, ok = gatewayKeyAt(t, signer, first.Key)
	assert.True(t, ok, "a cancel was carried out with no data plane")
	restarted, err := controller.LoadSigner(signingKey, plane.db)
	require.NoError(t, err)
	_, ok = gatewayKeyAt(t, restarted, second.Key)
	assert.True(t, ok, "a gateway key made before the restart doesn't verify")
	stop = w.planeKeys(t, restarted)
	defer func() { stop() }()
	require.Eventually(t, func() bool {
		_, ok := gatewayKeyAt(t, restarted, first.Key)
		return !ok
	}, 10*time.Second, 50*time.Millisecond, "the cancel made while the data plane was down")
	_, ok = gatewayKeyAt(t, restarted, second.Key)
	assert.True(t, ok, "cancelling one key cancelled another")

	// The registered gateway's key is written once while its file's key is listed.
	bundledGW := gwtest.GatewayIn(t, w.db, w.a.id, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	bundled := gatewayKeyService(w.db, gwconfig.DefaultGateway{Name: bundledGW.Name, KeyFile: keyFile}, w.a.id)
	require.NoError(t, bundled.EnsureBundled(ctx))
	line, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	token := strings.TrimSpace(strings.TrimPrefix(string(line), gwkey.HeaderPrefix))
	claims, ok = gatewayKeyAt(t, restarted, token)
	require.True(t, ok, "the registered gateway's key doesn't verify")
	assert.Equal(t, bundledGW.UUID.String(), claims["sub"])
	require.NoError(t, bundled.EnsureBundled(ctx))
	again, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	assert.Equal(t, string(line), string(again), "a second key for a listed one")

	// Deleting a gateway through its route drops its listed keys and queues
	// their cancel before it answers, with no round run; the plane takes it
	// once it connects.
	require.Eventually(t, func() bool { return w.gatewayKeyWorkLeft(t) == 0 }, 10*time.Second, 50*time.Millisecond,
		"a key request, its message or a cancel is left")
	stop()
	deleteGateway := gwctl.NewGatewayKeyController(keys).CancelDeletedAfter(func(rw http.ResponseWriter, _ *http.Request) {
		require.NoError(t, gwrepo.NewGatewayRepo(w.db).Delete(gw.UUID.String(), w.a.id))
		rw.WriteHeader(http.StatusNoContent)
	})
	deleteGateway(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/gateways/"+gw.UUID.String(), nil))
	var left int64
	require.NoError(t, w.db.Model(&gwkey.Key{}).Where("org_id = ? AND gateway_id = ?", w.a.id, gw.UUID.String()).Count(&left).Error)
	assert.Zero(t, left, "a deleted gateway's key is still listed")
	assert.Equal(t, []obsproto.KeyCancel{{OrgID: w.a.id, GatewayID: gw.UUID.String()}}, w.waitingKeyCancels(t),
		"the deleted gateway's cancel is not queued")
	stop = w.planeKeys(t, restarted)
	require.Eventually(t, func() bool {
		_, ok := gatewayKeyAt(t, restarted, second.Key)
		return !ok
	}, 10*time.Second, 50*time.Millisecond, "a deleted gateway's key")
	_, ok = gatewayKeyAt(t, restarted, token)
	assert.True(t, ok, "deleting a gateway cancelled another gateway's key")

	// Every request and cancel is answered and gone; neither table holds a key, and no log line does.
	require.Eventually(t, func() bool { return w.gatewayKeyWorkLeft(t) == 0 }, 10*time.Second, 50*time.Millisecond,
		"a key request, its message or a cancel is left")
	for _, key := range []string{first.Key, second.Key, token} {
		for _, part := range strings.Split(key, ".") {
			assert.NotContains(t, w.logs.String(), part, "a part of a gateway key is logged")
		}
	}
	rows, err := w.db.Table("mod_ai_gateway_gateway_keys").Limit(1).Rows()
	require.NoError(t, err)
	cols, err := rows.Columns()
	require.NoError(t, rows.Close())
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"id", "org_id", "gateway_id", "created_at", "sent"}, cols, "the list holds no key")
}

// gatewayController records what amp-api sends one gateway controller.
type gatewayController struct {
	mu   sync.Mutex
	sent [][]byte
}

func (c *gatewayController) Send(m []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, append([]byte(nil), m...))
	return nil
}

func (*gatewayController) Close(int, string) error              { return nil }
func (*gatewayController) SetReadDeadline(time.Time) error      { return nil }
func (*gatewayController) SetWriteDeadline(time.Time) error     { return nil }
func (*gatewayController) EnablePongHandler(func(string) error) {}
func (*gatewayController) SendPing() error                      { return nil }

// tracing is the tracing events sent so far, as their payloads; any other message fails the test.
func (c *gatewayController) tracing(t *testing.T) []gwtracing.Payload {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]gwtracing.Payload, 0, len(c.sent))
	for _, m := range c.sent {
		var env struct {
			Type    string            `json:"type"`
			Payload gwtracing.Payload `json:"payload"`
		}
		require.NoError(t, json.Unmarshal(m, &env))
		require.Equal(t, gwtracing.EventType, env.Type)
		out = append(out, env.Payload)
	}
	return out
}

// TestObservabilityGatewayTracingEvent: a gateway controller that accepts it
// is sent the collector's address with a gateway key observability-controller
// signed over the channel; cancelling that key sends a new one, and the
// cancel reaches the data plane. With the module off, or with no address for
// gateways, it is sent no address and no key, and uses its own settings. A
// controller that doesn't accept the event gets nothing, and no key is logged
// on either side.
func TestObservabilityGatewayTracingEvent(t *testing.T) {
	w := newObsWorld(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	hubCfg := eventhub.DefaultSQLBackendConfig()
	hubCfg.PollInterval = 20 * time.Millisecond
	hub, err := eventhub.NewSQLBackend(w.db, log, hubCfg)
	require.NoError(t, err)
	require.NoError(t, hub.Initialize())
	t.Cleanup(func() { _ = hub.Close() })
	manager := websocket.NewManager(websocket.DefaultManagerConfig(), hub)
	t.Cleanup(manager.Shutdown)
	keys := gwkey.NewService(w.db, gwconfig.Settings{}, fixedOrg(""), log)
	keys.Use(func() (spankeyv1.GatewayIssuer, bool) {
		return coreext.Lookup[spankeyv1.GatewayIssuer](spankeyv1.GatewayKeys.ID())
	})
	keys.UseChanged(gwsvc.NewGatewayEventsService(hub).PublishTracingChanged)
	pusher := gwtracing.New(keys, log)
	manager.UseTracing(pusher.Changed)
	connect := func(gatewayID string, accepts bool) *gatewayController {
		c := &gatewayController{}
		require.NoError(t, hub.RegisterGateway(gatewayID))
		conn, err := manager.Register(gatewayID, c, "")
		require.NoError(t, err)
		if accepts {
			pusher.Connected(conn, w.a.id)
		}
		t.Cleanup(func() {
			pusher.Disconnected(conn)
			manager.Unregister(gatewayID, conn.ConnectionID)
		})
		return c
	}

	for i, why := range []string{"the module off", "no address for gateways"} {
		if i == 1 {
			w = w.restart(observability.Name)
		}
		own := gwtest.GatewayIn(t, w.db, w.a.id, "both")
		toOwn := connect(own.UUID.String(), true)
		require.Eventually(t, func() bool { return len(toOwn.tracing(t)) == 1 }, 15*time.Second, 50*time.Millisecond,
			"the tracing event with %s", why)
		assert.Equal(t, []gwtracing.Payload{{}}, toOwn.tracing(t), "an address or key with %s", why)
		listed, err := keys.List(ctx, w.a.id, own.UUID.String())
		require.NoError(t, err)
		assert.Empty(t, listed, "a key made with %s", why)
	}

	t.Setenv("MODULE_OBSERVABILITY_GATEWAY_OTLP_ENDPOINT", "http://otel-collector:4319")
	w = w.restart(observability.Name)
	signer, err := controller.LoadSigner(filepath.Join(t.TempDir(), "signing-key.pem"), newObsPlane(t).db)
	require.NoError(t, err)
	w.planeKeys(t, signer)

	gw := gwtest.GatewayIn(t, w.db, w.a.id, "both")
	released := gwtest.GatewayIn(t, w.db, w.a.id, "both")
	toGW := connect(gw.UUID.String(), true)
	toReleased := connect(released.UUID.String(), false)

	require.Eventually(t, func() bool { return len(toGW.tracing(t)) == 1 }, 15*time.Second, 50*time.Millisecond, "the tracing event")
	first := toGW.tracing(t)[0]
	assert.Equal(t, "http://otel-collector:4319", first.Endpoint)
	claims, ok := gatewayKeyAt(t, signer, first.Token)
	require.True(t, ok, "the sent key doesn't verify at the keys URL")
	assert.Equal(t, gw.UUID.String(), claims["sub"])
	assert.Equal(t, w.a.id, claims["org_id"])
	firstID, _ := claims["jti"].(string)

	// Cancelling the sent key sends the gateway a new one, and the cancel reaches the data plane.
	require.NoError(t, keys.Cancel(ctx, w.a.id, gw.UUID.String(), firstID))
	require.Eventually(t, func() bool { return len(toGW.tracing(t)) == 2 }, 15*time.Second, 50*time.Millisecond,
		"the tracing event after a cancel")
	second := toGW.tracing(t)[1]
	claims, ok = gatewayKeyAt(t, signer, second.Token)
	require.True(t, ok, "the new sent key doesn't verify at the keys URL")
	assert.NotEqual(t, firstID, claims["jti"])
	require.Eventually(t, func() bool {
		_, ok := gatewayKeyAt(t, signer, first.Token)
		return !ok
	}, 10*time.Second, 50*time.Millisecond, "the cancelled sent key")

	time.Sleep(200 * time.Millisecond)
	assert.Len(t, toGW.tracing(t), 2, "a third tracing event")
	assert.Empty(t, toReleased.tracing(t), "a controller that doesn't accept the event was sent something")
	require.Eventually(t, func() bool { return w.gatewayKeyWorkLeft(t) == 0 }, 10*time.Second, 50*time.Millisecond,
		"a key request, its message or a cancel is left")
	for _, key := range []string{first.Token, second.Token} {
		for _, part := range strings.Split(key, ".") {
			assert.NotContains(t, w.logs.String(), part, "a part of a gateway key is logged")
		}
	}
}
