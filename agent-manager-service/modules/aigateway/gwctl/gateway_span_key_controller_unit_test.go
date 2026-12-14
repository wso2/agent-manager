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
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspankey"
)

// spanKeyStub stands in for the gateway key service, recording what it was asked.
type spanKeyStub struct {
	err       error
	cancelErr error
	org, gw   string
	keyID     string
	cancelled int
	madeKeys  []gwspankey.Key
}

func (s *spanKeyStub) Make(_ context.Context, orgID, gatewayID string) (gwspankey.Made, error) {
	s.org, s.gw = orgID, gatewayID
	if s.err != nil {
		return gwspankey.Made{}, s.err
	}
	return gwspankey.Made{ID: "key-1", Key: "signed", CreatedAt: time.Unix(0, 0).UTC()}, nil
}

func (s *spanKeyStub) List(_ context.Context, orgID, gatewayID string) ([]gwspankey.Key, error) {
	s.org, s.gw = orgID, gatewayID
	return s.madeKeys, s.err
}

func (s *spanKeyStub) Cancel(_ context.Context, orgID, gatewayID, keyID string) error {
	s.org, s.gw, s.keyID = orgID, gatewayID, keyID
	return s.err
}

func (s *spanKeyStub) CancelDeleted(context.Context) error {
	s.cancelled++
	return s.cancelErr
}

// spanKeyRequest targets gateway gw-1, and key keyID when set, in org ou-org.
func spanKeyRequest(method, keyID string) *http.Request {
	req := httptest.NewRequest(method, "/gateways/gw-1/span-keys", nil)
	req.SetPathValue("gatewayID", " gw-1 ")
	if keyID != "" {
		req.SetPathValue("keyID", keyID)
	}
	return req.WithContext(modkit.WithOrgID(req.Context(), "ou-org"))
}

func TestGatewaySpanKeyRoutesAnswerWithTheServiceResult(t *testing.T) {
	stub := &spanKeyStub{madeKeys: []gwspankey.Key{{ID: "key-1", OrgID: "ou-org", GatewayID: "gw-1", CreatedAt: time.Unix(0, 0).UTC()}}}
	c := NewGatewaySpanKeyController(stub)

	rec := httptest.NewRecorder()
	c.MakeGatewaySpanKey(rec, spanKeyRequest(http.MethodPost, ""))
	require.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), `"key":"signed"`)
	assert.Equal(t, [2]string{"ou-org", "gw-1"}, [2]string{stub.org, stub.gw})

	rec = httptest.NewRecorder()
	c.ListGatewaySpanKeys(rec, spanKeyRequest(http.MethodGet, ""))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"id":"key-1"`)
	assert.NotContains(t, rec.Body.String(), `"key"`, "a listed key shows no key")

	rec = httptest.NewRecorder()
	c.CancelGatewaySpanKey(rec, spanKeyRequest(http.MethodDelete, "key-1"))
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "key-1", stub.keyID)
}

func TestGatewaySpanKeyRoutesMapServiceErrors(t *testing.T) {
	cases := map[string]struct {
		err  error
		code int
	}{
		"no gateway": {gwerr.ErrGatewayNotFound, http.StatusNotFound},
		"no key":     {gwspankey.ErrKeyNotFound, http.StatusNotFound},
		"no answer":  {spankeyv1.ErrNoAnswer, http.StatusServiceUnavailable},
		"busy":       {spankeyv1.ErrBusy, http.StatusTooManyRequests},
		"other":      {errors.New("database down"), http.StatusInternalServerError},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := NewGatewaySpanKeyController(&spanKeyStub{err: tc.err})
			for _, call := range []struct {
				route  func(http.ResponseWriter, *http.Request)
				method string
			}{
				{c.MakeGatewaySpanKey, http.MethodPost},
				{c.ListGatewaySpanKeys, http.MethodGet},
				{c.CancelGatewaySpanKey, http.MethodDelete},
			} {
				rec := httptest.NewRecorder()
				call.route(rec, spanKeyRequest(call.method, "key-1"))
				assert.Equal(t, tc.code, rec.Code, call.method)
				assert.NotContains(t, rec.Body.String(), "database down", "the cause is not shown")
			}
		})
	}
}

// TestSpanKeyRoutesAnswerObservabilityOffAsTheCoreDoes: with the observability
// module off, making or cancelling a key answers 501 module_disabled naming it.
func TestSpanKeyRoutesAnswerObservabilityOffAsTheCoreDoes(t *testing.T) {
	c := NewGatewaySpanKeyController(&spanKeyStub{err: gwspankey.ErrObservabilityOff})
	for _, call := range []struct {
		route  func(http.ResponseWriter, *http.Request)
		method string
	}{
		{c.MakeGatewaySpanKey, http.MethodPost},
		{c.CancelGatewaySpanKey, http.MethodDelete},
	} {
		rec := httptest.NewRecorder()
		call.route(rec, spanKeyRequest(call.method, "key-1"))
		require.Equal(t, http.StatusNotImplemented, rec.Code, call.method)
		var body map[string]string
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, "module_disabled", body["code"])
		assert.Equal(t, "observability", body["module"])
	}
}

// TestSpanKeyRoutesAskToTryAgainWhenTheDataPlaneDoesNotAnswer: a key the
// data plane didn't sign in time answers 503 with Retry-After and says so.
func TestSpanKeyRoutesAskToTryAgainWhenTheDataPlaneDoesNotAnswer(t *testing.T) {
	c := NewGatewaySpanKeyController(&spanKeyStub{err: spankeyv1.ErrNoAnswer})
	rec := httptest.NewRecorder()
	c.MakeGatewaySpanKey(rec, spanKeyRequest(http.MethodPost, ""))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "5", rec.Header().Get("Retry-After"))
	assert.Contains(t, rec.Body.String(), "didn't answer")
	assert.Contains(t, rec.Body.String(), "try again")
}

func TestCancelKeysAfterRunsTheHandlerThenCancelsDeletedGatewaysKeys(t *testing.T) {
	stub := &spanKeyStub{cancelErr: errors.New("database down")}
	c := NewGatewaySpanKeyController(stub)
	ran := false
	h := c.CancelKeysAfter(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		w.WriteHeader(http.StatusNoContent)
	})

	rec := httptest.NewRecorder()
	h(rec, spanKeyRequest(http.MethodDelete, ""))
	assert.True(t, ran)
	assert.Equal(t, http.StatusNoContent, rec.Code, "a failed cancel doesn't change the answer")
	assert.Equal(t, 1, stub.cancelled)
}
