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
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspankey"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query"
)

// planeKeys runs observability-query's channel with its key signer on signer, which signs gateway keys and carries out gateway key cancels, until stop is called.
func (w obsWorld) planeKeys(t *testing.T, signer *query.Signer) (stop func()) {
	t.Helper()
	target, cfg := w.channelServer(t)
	log := slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c := query.NewChannel(target, w.credential(t), "q-0", "test", cfg, log)
	query.NewKeySigner(c, signer, log).Register()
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

// gatewayKeyAt checks token against the keys URL's key set as the collector's
// gateway port does, with the gateway issuer and audience, and returns its
// claims.
func gatewayKeyAt(t *testing.T, signer *query.Signer, token string) (jwt.MapClaims, bool) {
	t.Helper()
	set, err := signer.KeySet()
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
			jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(obsproto.GatewayKeyIssuer),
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
func gatewayKeyService(database *gorm.DB, bundled gwconfig.DefaultGateway, org string) *gwspankey.Service {
	svc := gwspankey.NewService(database, gwconfig.Settings{DefaultGateway: bundled}, fixedOrg(org), slog.New(slog.DiscardHandler))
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
// observability-query: it signs each key with a key pair of its own, names
// the gateway and its organization, and serves the public half at the keys
// URL until a cancel reaches it, also one made while it was away. With no
// plane a key request gets "didn't answer" and leaves nothing. Keys outlive
// its restart; deleting a gateway cancels all its keys; another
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
	assert.ErrorIs(t, err, gwspankey.ErrObservabilityOff)

	w = w.restart(observability.Name)
	signingKey := filepath.Join(t.TempDir(), "signing-key.pem")
	signer, err := query.LoadSigner(signingKey)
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

	// A cancel made while observability-query is away arrives once it
	// connects again, after a restart that keeps the keys made before.
	second, err := keys.Make(ctx, w.a.id, gw.UUID.String())
	require.NoError(t, err)
	stop()
	require.NoError(t, keys.Cancel(ctx, w.a.id, gw.UUID.String(), first.ID))
	time.Sleep(200 * time.Millisecond)
	_, ok = gatewayKeyAt(t, signer, first.Key)
	assert.True(t, ok, "a cancel was carried out with no data plane")
	restarted, err := query.LoadSigner(signingKey)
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
	bundled := gatewayKeyService(w.db, gwconfig.DefaultGateway{Name: bundledGW.Name, SpanKeyFile: keyFile}, w.a.id)
	require.NoError(t, bundled.EnsureBundled(ctx))
	line, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	token := strings.TrimSpace(strings.TrimPrefix(string(line), gwspankey.HeaderPrefix))
	claims, ok = gatewayKeyAt(t, restarted, token)
	require.True(t, ok, "the registered gateway's key doesn't verify")
	assert.Equal(t, bundledGW.UUID.String(), claims["sub"])
	require.NoError(t, bundled.EnsureBundled(ctx))
	again, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	assert.Equal(t, string(line), string(again), "a second key for a listed one")

	// Deleting a gateway cancels all its keys, on the gateway keys round.
	require.NoError(t, gwrepo.NewGatewayRepo(w.db).Delete(gw.UUID.String(), w.a.id))
	require.NoError(t, keys.CancelDeleted(ctx))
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
	rows, err := w.db.Table("mod_ai_gateway_gateway_span_keys").Limit(1).Rows()
	require.NoError(t, err)
	cols, err := rows.Columns()
	require.NoError(t, rows.Close())
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"id", "org_id", "gateway_id", "created_at"}, cols, "the list holds no key")
}
