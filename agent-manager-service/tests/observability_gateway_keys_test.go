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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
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

// planeKeys plays observability-query's key signer: with its heartbeat token
// it leases key requests, signs each gateway key with signer and returns it
// sealed, and carries out each gateway key cancel and confirms it, until stop
// is called.
func (w obsWorld) planeKeys(t *testing.T, signer *query.Signer) (stop func()) {
	t.Helper()
	token := w.heartbeat(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			var lease obsproto.KeyLeaseResponse
			if w.internalPost(obsproto.PathKeysLease, token, obsproto.LeaseRequest{Max: 10}, &lease) == http.StatusOK {
				for _, task := range lease.Tasks {
					answer := obsproto.KeyDoneRequest{ID: task.ID, LeaseID: task.LeaseID}
					switch task.Kind {
					case obsproto.KeyKindGateway:
						key, err := signer.SignGatewayKey(query.GatewayKey{ID: task.ID, OrgID: task.OrgID, GatewayID: task.GatewayID})
						if err != nil {
							continue
						}
						if answer.SealedKey, err = obsproto.Seal(task.SealKey, task.ID, []byte(key)); err != nil {
							continue
						}
					case obsproto.KeyKindGatewayCancel:
						if _, err := signer.CancelGatewayKeys(task.OrgID, task.GatewayID, task.KeyID); err != nil {
							continue
						}
					default:
						continue
					}
					w.internalPost(obsproto.PathKeysDone, token, answer, nil)
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	return func() { cancel(); <-done }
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

// TestObservabilityGatewayKeys: the AI Gateway module's gateway keys are made
// and cancelled through the observability module's key requests, which
// observability-query takes: it signs each key with a key pair of its own,
// names the gateway and its organization, and serves the public half at the
// keys URL until a cancel reaches it, also one made while it was down. Keys
// outlive its restart; another organization's gateway gets no key or cancel;
// with the module off there are none to make.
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
	stop := w.planeKeys(t, signer)
	first, err := keys.Make(ctx, w.a.id, gw.UUID.String())
	require.NoError(t, err)
	claims, ok := gatewayKeyAt(t, signer, first.Key)
	require.True(t, ok, "the gateway key doesn't verify at the keys URL")
	assert.Equal(t, gw.UUID.String(), claims["sub"])
	assert.Equal(t, w.a.id, claims["org_id"])
	assert.Equal(t, first.ID, claims["jti"])
	assert.False(t, verifiesAt(t, signer, first.Key), "the agent port's check takes a gateway key")
	listed, err := keys.List(ctx, w.a.id, gw.UUID.String())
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

	// A cancel made while observability-query is down is carried out once it
	// is back, after a restart that keeps the keys made before.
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

	// Deleting a gateway cancels all its keys. Other packages' sweeps would
	// take this one's deleted gateways on PostgreSQL, where packages run in
	// parallel.
	if config.GetConfig().Database.Driver == "sqlite" {
		require.NoError(t, gwrepo.NewGatewayRepo(w.db).Delete(gw.UUID.String(), w.a.id))
		require.NoError(t, keys.CancelDeleted(ctx))
		require.Eventually(t, func() bool {
			_, ok := gatewayKeyAt(t, restarted, second.Key)
			return !ok
		}, 10*time.Second, 50*time.Millisecond, "a deleted gateway's key")
		_, ok = gatewayKeyAt(t, restarted, token)
		assert.True(t, ok, "deleting a gateway cancelled another gateway's key")
	}

	// Every request and cancel is answered and gone; neither table holds a key.
	require.Eventually(t, func() bool {
		var left int64
		require.NoError(t, w.db.Table("mod_observability_key_requests").Where("org_id = ?", w.a.id).Count(&left).Error)
		return left == 0
	}, 10*time.Second, 50*time.Millisecond, "a key request is left")
	rows, err := w.db.Table("mod_ai_gateway_gateway_span_keys").Limit(1).Rows()
	require.NoError(t, err)
	cols, err := rows.Columns()
	require.NoError(t, rows.Close())
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"id", "org_id", "gateway_id", "created_at"}, cols, "the list holds no key")
}
