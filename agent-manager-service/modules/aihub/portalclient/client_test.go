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

package portalclient

import (
	"context"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

const testAuth = "SharedKey secret"

// newPortal starts a TLS test server and a client that trusts it.
func newPortal(t *testing.T, handler http.HandlerFunc) (*httptest.Server, Client) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	require.NoError(t, os.WriteFile(caPath, pemBytes, 0o600))
	c, err := New(Config{CACertPath: caPath, AllowPrivateAddresses: true, Timeout: 5 * time.Second})
	require.NoError(t, err)
	c.(*client).backoff = time.Millisecond
	return srv, c
}

func target(srv *httptest.Server) Target {
	return Target{BaseURL: srv.URL, Authorization: testAuth}
}

func TestCheckConnection(t *testing.T) {
	status := http.StatusNoContent
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, testAuth, r.Header.Get("Authorization"))
		assert.Equal(t, "/api-portal/api/v0.9/control-plane/connection", r.URL.Path)
		w.WriteHeader(status)
	})
	require.NoError(t, c.CheckConnection(context.Background(), target(srv)))

	// A refused key is the credential's fault, as on every other call.
	status = http.StatusUnauthorized
	err := c.CheckConnection(context.Background(), target(srv))
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureUnauthorized, portalErr.Failure)

	// No such operation: the URL does not lead to a portal's REST API.
	status = http.StatusNotFound
	err = c.CheckConnection(context.Background(), target(srv))
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureUnexpectedStatus, portalErr.Failure)
}

func TestRejectionKeepsOnlyTheErrorCode(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"ERR_SUB_EXIST","errors":[{"message":"internal detail"}]}`))
	})
	err := c.CheckConnection(context.Background(), target(srv))
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureRejected, portalErr.Failure)
	assert.Equal(t, "ERR_SUB_EXIST", portalErr.Code)
	assert.ErrorIs(t, err, ErrRejected)
	assert.NotContains(t, err.Error(), "internal detail")
}

func TestRejectionIgnoresFreeTextMessage(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"Something bad: <script>"}`))
	})
	err := c.CheckConnection(context.Background(), target(srv))
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Empty(t, portalErr.Code)
}

func TestIdempotentCallsRetryOnServerErrors(t *testing.T) {
	var calls atomic.Int32
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	require.NoError(t, c.CheckConnection(context.Background(), target(srv)))
	assert.Equal(t, int32(3), calls.Load())
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	var followed atomic.Bool
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed.Store(true)
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})
	err := c.CheckConnection(context.Background(), target(srv))
	require.Error(t, err)
	assert.False(t, followed.Load(), "the shared key is never sent to a redirect target")
}

func TestUntrustedCertificateIsATLSFailure(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	c, err := New(Config{AllowPrivateAddresses: true, Timeout: 5 * time.Second})
	require.NoError(t, err)
	err = c.CheckConnection(context.Background(), target(srv))
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureTLS, portalErr.Failure)
}

func TestPrivateAddressesAreRefusedByDefault(t *testing.T) {
	var reached atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c, err := New(Config{Timeout: 5 * time.Second})
	require.NoError(t, err)
	err = c.CheckConnection(context.Background(), target(srv))
	assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	assert.ErrorIs(t, err, ErrUnavailable)
	assert.False(t, reached.Load())
}

func TestPlainHTTPIsRefused(t *testing.T) {
	c, err := New(Config{AllowPrivateAddresses: true, Timeout: time.Second})
	require.NoError(t, err)
	err = c.CheckConnection(context.Background(), Target{BaseURL: "http://127.0.0.1:1", Authorization: testAuth})
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureUnreachable, portalErr.Failure)
}

func TestNewRejectsBadCABundle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ca.pem")
	require.NoError(t, os.WriteFile(path, []byte("not a certificate"), 0o600))
	_, err := New(Config{CACertPath: path, Timeout: time.Second})
	require.Error(t, err)

	_, err = New(Config{CACertPath: filepath.Join(t.TempDir(), "missing.pem"), Timeout: time.Second})
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrUnavailable))
}
