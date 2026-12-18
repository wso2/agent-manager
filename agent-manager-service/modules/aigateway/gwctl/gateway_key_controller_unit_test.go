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

package gwctl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwkey"
)

// gatewayKeyStub stands in for the gateway key service, recording what it was asked.
type gatewayKeyStub struct {
	err      error
	org, gw  string
	keyID    string
	madeKeys []gwkey.Key
}

func (s *gatewayKeyStub) Make(_ context.Context, orgID, gatewayID string) (gwkey.Made, error) {
	s.org, s.gw = orgID, gatewayID
	if s.err != nil {
		return gwkey.Made{}, s.err
	}
	return gwkey.Made{ID: "key-1", Key: "signed", CreatedAt: time.Unix(0, 0).UTC()}, nil
}

func (s *gatewayKeyStub) List(_ context.Context, orgID, gatewayID string) ([]gwkey.Key, error) {
	s.org, s.gw = orgID, gatewayID
	return s.madeKeys, s.err
}

func (s *gatewayKeyStub) Cancel(_ context.Context, orgID, gatewayID, keyID string) error {
	s.org, s.gw, s.keyID = orgID, gatewayID, keyID
	return s.err
}

func (s *gatewayKeyStub) CancelDeleted(context.Context) error { return s.err }

// gatewayKeyRequest targets gateway gw-1, and key keyID when set, in org ou-org.
func gatewayKeyRequest(method, keyID string) *http.Request {
	req := httptest.NewRequest(method, "/gateways/gw-1/gateway-keys", nil)
	req.SetPathValue("gatewayID", " gw-1 ")
	if keyID != "" {
		req.SetPathValue("keyID", keyID)
	}
	return req.WithContext(modkit.WithOrgID(req.Context(), "ou-org"))
}

func TestGatewayKeyRoutesAnswerWithTheServiceResult(t *testing.T) {
	stub := &gatewayKeyStub{madeKeys: []gwkey.Key{
		{ID: "key-1", OrgID: "ou-org", GatewayID: "gw-1", CreatedAt: time.Unix(0, 0).UTC()},
		{ID: "key-2", OrgID: "ou-org", GatewayID: "gw-1", CreatedAt: time.Unix(1, 0).UTC(), Sent: true},
	}}
	c := NewGatewayKeyController(stub)

	rec := httptest.NewRecorder()
	c.MakeGatewayKey(rec, gatewayKeyRequest(http.MethodPost, ""))
	require.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), `"key":"signed"`)
	assert.Equal(t, [2]string{"ou-org", "gw-1"}, [2]string{stub.org, stub.gw})

	rec = httptest.NewRecorder()
	c.ListGatewayKeys(rec, gatewayKeyRequest(http.MethodGet, ""))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `"key"`, "a listed key shows no key")
	var list struct {
		List []struct {
			ID                 string `json:"id"`
			SentOverConnection bool   `json:"sentOverConnection"`
		} `json:"list"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	require.Len(t, list.List, 2)
	assert.Equal(t, "key-1", list.List[0].ID)
	assert.False(t, list.List[0].SentOverConnection, "a key a user made is marked sent")
	assert.True(t, list.List[1].SentOverConnection, "a sent key is not marked")

	rec = httptest.NewRecorder()
	c.CancelGatewayKey(rec, gatewayKeyRequest(http.MethodDelete, "key-1"))
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "key-1", stub.keyID)
}

func TestGatewayKeyRoutesMapServiceErrors(t *testing.T) {
	cases := map[string]struct {
		err  error
		code int
	}{
		"no gateway": {gwerr.ErrGatewayNotFound, http.StatusNotFound},
		"no key":     {gwkey.ErrKeyNotFound, http.StatusNotFound},
		"no answer":  {spankeyv1.ErrNoAnswer, http.StatusServiceUnavailable},
		"busy":       {spankeyv1.ErrBusy, http.StatusTooManyRequests},
		"no plane":   {spankeyv1.ErrNoPlane, http.StatusConflict},
		"other":      {errors.New("database down"), http.StatusInternalServerError},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := NewGatewayKeyController(&gatewayKeyStub{err: tc.err})
			for _, call := range []struct {
				route  func(http.ResponseWriter, *http.Request)
				method string
			}{
				{c.MakeGatewayKey, http.MethodPost},
				{c.ListGatewayKeys, http.MethodGet},
				{c.CancelGatewayKey, http.MethodDelete},
			} {
				rec := httptest.NewRecorder()
				call.route(rec, gatewayKeyRequest(call.method, "key-1"))
				assert.Equal(t, tc.code, rec.Code, call.method)
				assert.NotContains(t, rec.Body.String(), "database down", "the cause is not shown")
			}
		})
	}
}

// TestGatewayKeyRoutesAnswerObservabilityOffAsTheCoreDoes: with the observability
// module off, making or cancelling a key answers 501 module_disabled naming it.
func TestGatewayKeyRoutesAnswerObservabilityOffAsTheCoreDoes(t *testing.T) {
	c := NewGatewayKeyController(&gatewayKeyStub{err: gwkey.ErrObservabilityOff})
	for _, call := range []struct {
		route  func(http.ResponseWriter, *http.Request)
		method string
	}{
		{c.MakeGatewayKey, http.MethodPost},
		{c.CancelGatewayKey, http.MethodDelete},
	} {
		rec := httptest.NewRecorder()
		call.route(rec, gatewayKeyRequest(call.method, "key-1"))
		require.Equal(t, http.StatusNotImplemented, rec.Code, call.method)
		var body map[string]string
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, "module_disabled", body["code"])
		assert.Equal(t, "observability", body["module"])
	}
}

// TestGatewayKeyRoutesAskToTryAgainWhenTheDataPlaneDoesNotAnswer: a key the
// data plane didn't sign in time answers 503 with Retry-After and says so.
func TestGatewayKeyRoutesAskToTryAgainWhenTheDataPlaneDoesNotAnswer(t *testing.T) {
	c := NewGatewayKeyController(&gatewayKeyStub{err: spankeyv1.ErrNoAnswer})
	rec := httptest.NewRecorder()
	c.MakeGatewayKey(rec, gatewayKeyRequest(http.MethodPost, ""))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "5", rec.Header().Get("Retry-After"))
	assert.Contains(t, rec.Body.String(), "didn't answer")
	assert.Contains(t, rec.Body.String(), "try again")
}
