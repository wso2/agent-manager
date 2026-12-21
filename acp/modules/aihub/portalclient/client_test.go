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
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/acp/pkg/ssrf"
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

func TestExists(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, testAuth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/api-portal/api/v0.9/mcp-servers/present":
			w.WriteHeader(http.StatusOK)
		case "/api-portal/api/v0.9/mcp-servers/denied":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ok, err := c.Exists(context.Background(), target(srv), MCPServer, "present")
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = c.Exists(context.Background(), target(srv), MCPServer, "absent")
	require.NoError(t, err)
	assert.False(t, ok)

	_, err = c.Exists(context.Background(), target(srv), MCPServer, "denied")
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureUnauthorized, portalErr.Failure)
	assert.ErrorIs(t, err, ErrUnavailable)
}

func TestCreateSendsMetadataAndDefinition(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api-portal/api/v0.9/mcp-servers", r.URL.Path)
		require.NoError(t, r.ParseMultipartForm(1<<20))
		meta, _, err := r.FormFile("metadata")
		require.NoError(t, err)
		raw, _ := io.ReadAll(meta)
		var envelope map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &envelope))
		assert.Equal(t, "MCP", envelope["kind"])
		spec := envelope["spec"].(map[string]any)
		assert.Equal(t, "MCP", spec["type"])
		assert.Equal(t, "DeepWiki", spec["displayName"])
		assert.Equal(t, "PUBLISHED", spec["status"])
		assert.Equal(t, "deepwiki", spec["referenceId"])
		assert.Equal(t, []any{}, spec["subscriptionPlans"])
		endpoints := spec["endpoints"].(map[string]any)
		assert.Equal(t, "https://gw/mcp", endpoints["productionUrl"])
		assert.Equal(t, "https://sandbox/mcp", endpoints["sandboxUrl"])

		def, header, err := r.FormFile("definition")
		require.NoError(t, err)
		assert.Equal(t, "definition.json", header.Filename)
		body, _ := io.ReadAll(def)
		assert.JSONEq(t, `{"tools":[{"name":"a"}]}`, string(body))
		w.WriteHeader(http.StatusCreated)
	})
	err := c.Create(context.Background(), target(srv), MCPServer, Listing{
		Handle: "deepwiki", DisplayName: "DeepWiki", Version: "v1", ProductionURL: "https://gw/mcp", SandboxURL: "https://sandbox/mcp",
		Definition: []byte(`{"tools":[{"name":"a"}]}`),
	})
	require.NoError(t, err)
}

func TestRejectionKeepsOnlyTheErrorCode(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"ERR_SUB_EXIST","errors":[{"message":"internal detail"}]}`))
	})
	_, err := c.Delete(context.Background(), target(srv), MCPServer, "deepwiki")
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
	err := c.Update(context.Background(), target(srv), MCPServer, Listing{Handle: "x"})
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Empty(t, portalErr.Code)
}

// A 404 on delete is not an error, but is reported: a portal with the kind off answers it too.
func TestDeleteTreatsMissingAsDone(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodDelete, r.Method)
		w.WriteHeader(http.StatusNotFound)
	})
	existed, err := c.Delete(context.Background(), target(srv), MCPServer, "gone")
	require.NoError(t, err)
	assert.False(t, existed)
}

func TestIdempotentCallsRetryOnServerErrors(t *testing.T) {
	var calls atomic.Int32
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < maxAttempts {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	ok, err := c.Exists(context.Background(), target(srv), MCPServer, "x")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int32(maxAttempts), calls.Load())
}

func TestCreateIsNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	err := c.Create(context.Background(), target(srv), MCPServer, Listing{Handle: "x"})
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureUnexpectedStatus, portalErr.Failure)
	assert.Equal(t, int32(1), calls.Load())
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
	_, err := c.Exists(context.Background(), target(srv), MCPServer, "x")
	require.Error(t, err)
	assert.False(t, followed.Load(), "the shared key is never sent to a redirect target")
}

func TestUntrustedCertificateIsATLSFailure(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	c, err := New(Config{AllowPrivateAddresses: true, Timeout: 5 * time.Second})
	require.NoError(t, err)
	_, err = c.Exists(context.Background(), target(srv), MCPServer, "x")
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
	_, err = c.Exists(context.Background(), target(srv), MCPServer, "x")
	assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	assert.ErrorIs(t, err, ErrUnavailable)
	assert.False(t, reached.Load())
}

func TestPlainHTTPIsRefused(t *testing.T) {
	c, err := New(Config{AllowPrivateAddresses: true, Timeout: time.Second})
	require.NoError(t, err)
	_, err = c.Exists(context.Background(), Target{BaseURL: "http://127.0.0.1:1", Authorization: testAuth}, MCPServer, "x")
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

// Every call reports a portal that refuses it, and one that can't be reached.
func TestEveryCallReportsFailures(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) })
	ctx, plans := context.Background(), []Plan{{Handle: "gold"}}
	calls := map[string]func(Target) error{
		"exists":       func(t Target) error { _, err := c.Exists(ctx, t, MCPServer, "x"); return err },
		"create":       func(t Target) error { return c.Create(ctx, t, MCPServer, Listing{Handle: "x"}) },
		"update":       func(t Target) error { return c.Update(ctx, t, MCPServer, Listing{Handle: "x"}) },
		"delete":       func(t Target) error { _, err := c.Delete(ctx, t, MCPServer, "x"); return err },
		"put content":  func(t Target) error { return c.PutContent(ctx, t, MCPServer, "x", []byte("zip")) },
		"find plans":   func(t Target) error { _, err := c.FindPlans(ctx, t, []string{"gold"}); return err },
		"create plans": func(t Target) error { return c.CreatePlans(ctx, t, plans) },
		"update plans": func(t Target) error { return c.UpdatePlans(ctx, t, plans) },
		"delete plan":  func(t Target) error { return c.DeletePlan(ctx, t, "gold") },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			var portalErr *Error
			require.ErrorAs(t, call(target(srv)), &portalErr)
			assert.Equal(t, http.StatusBadRequest, portalErr.StatusCode)
			require.ErrorAs(t, call(Target{BaseURL: "http://plain.example.com"}), &portalErr)
			assert.Equal(t, FailureUnreachable, portalErr.Failure)
		})
	}
	assert.Error(t, c.DeletePlan(ctx, target(srv), " "))
}

func TestFindPlansRefusesAnUnreadableListing(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("not json")) })
	var portalErr *Error
	_, err := c.FindPlans(context.Background(), target(srv), []string{"gold"})
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureUnexpectedStatus, portalErr.Failure)
}

// The client dials through the guard with private addresses allowed: the metadata endpoint is
// refused before any connection is made.
func TestClientRefusesMetadataWithPrivateAllowed(t *testing.T) {
	c, err := New(Config{AllowPrivateAddresses: true, Timeout: 2 * time.Second})
	require.NoError(t, err)
	start := time.Now()
	_, err = c.Exists(context.Background(), Target{BaseURL: "https://169.254.169.254", Authorization: "Bearer k"}, MCPServer, "x")
	require.Error(t, err)
	assert.ErrorIs(t, err, ssrf.ErrAddressRefused)
	// Refused once, not retried with backoff.
	assert.Less(t, time.Since(start), 400*time.Millisecond)
}
