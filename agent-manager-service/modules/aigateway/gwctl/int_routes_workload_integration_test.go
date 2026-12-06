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

package gwctl_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// workloadBeat is an accepted heartbeat: the token and the endpoints.
type workloadBeat struct {
	Token     string            `json:"token"`
	Endpoints map[string]string `json:"endpoints"`
}

// intNewCredential issues a token for gateway through the public route, and returns its id and the
// gateway-controller workload credential issued with it.
func (a *intAPI) intNewCredential(gateway string) (string, string) {
	a.t.Helper()
	body := expect(a.t, a.do(http.MethodPost, "/gateways/"+gateway+"/tokens", nil), http.StatusCreated)
	tokenID, _ := body["tokenId"].(string)
	credential, _ := body["workloadCredential"].(string)
	require.NotEmpty(a.t, credential, "token response: %v", body)
	return tokenID, credential
}

// heartbeat sends a gateway-controller heartbeat with credential and returns the status and, when
// accepted, the reply.
func (a *intAPI) heartbeat(credential string) (int, workloadBeat) {
	a.t.Helper()
	raw, err := json.Marshal(map[string]string{"credential": credential, "protocol": "amp-gateway/v1", "instance": "gw-0"})
	require.NoError(a.t, err)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/internal/v1/workloads/heartbeat", bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	a.internal.ServeHTTP(rec, req)
	var beat workloadBeat
	if rec.Code == http.StatusOK {
		require.NoError(a.t, json.Unmarshal(rec.Body.Bytes(), &beat))
	}
	return rec.Code, beat
}

// workloadCall sends method to the internal server at endpoint, an absolute URL from a heartbeat, with
// the workload token.
func (a *intAPI) workloadCall(method, endpoint, token string, body any) *httptest.ResponseRecorder {
	a.t.Helper()
	u, err := url.Parse(endpoint)
	require.NoError(a.t, err)
	var raw []byte
	if body != nil {
		raw, err = json.Marshal(body)
		require.NoError(a.t, err)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, u.Path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	a.internal.ServeHTTP(rec, req)
	return rec
}

// claims are the workload token's claims the gateway intake reads.
func claims(t *testing.T, token string) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var c map[string]any
	require.NoError(t, json.Unmarshal(payload, &c))
	return c
}

// TestINTWorkloadController: a gateway's controller heartbeats with the credential issued with its
// registration token, and its token reaches the controller routes and the WebSocket at the endpoints the
// heartbeat returns, as that gateway only. Revoking the token, or deleting the gateway, refuses the
// credential.
func TestINTWorkloadController(t *testing.T) {
	a := newINTAPI(t)
	gatewayID := a.gateway.UUID.String()
	tokenID, credential := a.intNewCredential(gatewayID)

	code, beat := a.heartbeat(credential)
	require.Equal(t, http.StatusOK, code)
	c := claims(t, beat.Token)
	assert.Equal(t, a.org, c["org_id"])
	assert.Equal(t, "gateway-controller", c["wl"])
	assert.Equal(t, "gateways.connect spans.write", c["scope"])
	assert.Equal(t, gatewayID, c["sub"])
	rest, ws := beat.Endpoints["rest"], beat.Endpoints["websocket"]
	require.True(t, strings.HasSuffix(rest, "/m/ai-gateway/internal"), rest)
	require.True(t, strings.HasSuffix(ws, "/m/ai-gateway/internal/ws/gateways/connect"), ws)

	// One REST call at rest + the controller's relative path, as its own gateway.
	rec := a.workloadCall(http.MethodGet, rest+"/deployments", beat.Token, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = a.workloadCall(http.MethodGet, rest+"/deployments", "", nil)
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "no workload token")
	// The registration token still works where released controllers call.
	assert.Equal(t, http.StatusOK, a.call(http.MethodGet, "/deployments", nil).Code)

	// The WebSocket upgrade at the websocket endpoint connects this gateway.
	srv := httptest.NewServer(a.internal)
	t.Cleanup(srv.Close)
	u, err := url.Parse(ws)
	require.NoError(t, err)
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+u.Path,
		http.Header{"Authorization": []string{"Bearer " + beat.Token}})
	require.NoError(t, err)
	_ = resp.Body.Close()
	var ack map[string]any
	require.NoError(t, conn.ReadJSON(&ack))
	assert.Equal(t, "connection.ack", ack["type"])
	assert.Equal(t, gatewayID, ack["gatewayId"])
	t.Cleanup(func() { _ = conn.Close() })

	// Another gateway's credential acts as that gateway, never as this one.
	other := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleBoth)
	_, otherCredential := a.intNewCredential(other.UUID.String())
	code, otherBeat := a.heartbeat(otherCredential)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, other.UUID.String(), claims(t, otherBeat.Token)["sub"])
	rec = a.workloadCall(http.MethodPost, rest+"/gateways/"+gatewayID+"/manifest", otherBeat.Token, map[string]any{"policies": []any{}})
	assert.Equal(t, http.StatusForbidden, rec.Code, "another gateway's token pushing this gateway's manifest")

	// Revoking the token revokes its credential.
	rec = a.do(http.MethodDelete, "/gateways/"+gatewayID+"/tokens/"+tokenID, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	code, _ = a.heartbeat(credential)
	assert.Equal(t, http.StatusUnauthorized, code, "the revoked token's credential")
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			assert.False(t, errors.Is(err, os.ErrDeadlineExceeded), "the workload's socket closes when its gateway's token is revoked: %v", err)
			break
		}
	}

	// Deleting a gateway revokes its credentials.
	name := unique("gw")
	deleted := gwRegisterUID(t, a.routeAPI, name)
	_, deletedCredential := a.intNewCredential(deleted)
	code, deletedBeat := a.heartbeat(deletedCredential)
	require.Equal(t, http.StatusOK, code)
	rec = a.do(http.MethodDelete, "/gateways/"+deleted, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	code, _ = a.heartbeat(deletedCredential)
	assert.Equal(t, http.StatusUnauthorized, code, "a deleted gateway's credential")
	rec = a.workloadCall(http.MethodGet, rest+"/deployments", deletedBeat.Token, nil)
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "a token issued before the delete names no gateway")
}

// TestINTWorkloadSocketClosesAtTokenExpiry: a workload's socket closes when the token that opened it expires, with
// 1000, on which a controller reconnects with its current token, not the 4001 that makes it stand by. A controller
// whose credential was revoked gets no new token, so it stays out.
func TestINTWorkloadSocketClosesAtTokenExpiry(t *testing.T) {
	a := newINTAPI(t)
	require.NotNil(t, a.signer)
	token, exp, err := a.signer.IssueWorkload(modkit.Workload{
		Module: "ai-gateway", Name: "gateway-controller", Instance: "gw-0", Subject: a.gateway.UUID.String(),
		OrgID: a.org, Scopes: []string{"gateways.connect"},
	}, 2*time.Second)
	require.NoError(t, err)

	srv := httptest.NewServer(a.internal)
	t.Cleanup(srv.Close)
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/m/ai-gateway/internal/ws/gateways/connect",
		http.Header{"Authorization": []string{"Bearer " + token}})
	require.NoError(t, err)
	_ = resp.Body.Close()
	t.Cleanup(func() { _ = conn.Close() })
	var ack map[string]any
	require.NoError(t, conn.ReadJSON(&ack))
	require.Equal(t, "connection.ack", ack["type"])

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(15*time.Second)))
	for {
		if _, _, err = conn.ReadMessage(); err != nil {
			break
		}
	}
	var closed *websocket.CloseError
	require.ErrorAs(t, err, &closed, "the socket closes before the read deadline")
	assert.Equal(t, websocket.CloseNormalClosure, closed.Code)
	assert.False(t, time.Now().Before(exp.Truncate(time.Second)), "closed at the token's expiry, not before")
}
