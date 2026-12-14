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

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
)

// serveEnv points serve at the ClickHouse at CLICKHOUSE_TEST_URL, as the
// reader login, with a keys file of core's key; it skips when that is unset.
func serveEnv(t *testing.T, core querytest.Signer) string {
	t.Helper()
	url := os.Getenv("CLICKHOUSE_TEST_URL")
	if url == "" {
		t.Skip("CLICKHOUSE_TEST_URL is not set")
	}
	clearSettings(t)
	keys := filepath.Join(t.TempDir(), "jwks.json")
	querytest.WriteKeySet(t, keys, core)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	// serve gets this listener, still open, so no other process takes the port.
	listen = func(string, string) (net.Listener, error) { return ln, nil }
	t.Cleanup(func() {
		listen = net.Listen
		_ = ln.Close()
	})
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", url)
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_USER", "amp_reader")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_PASSWORD_FILE", writeFile(t, "reader-password", os.Getenv("AMP_CLICKHOUSE_READER_PASSWORD")))
	t.Setenv("MODULE_OBSERVABILITY_QUERY_KEYS_FILE", keys)
	// Nothing answers here, so serve keeps the keys file's keys.
	t.Setenv("MODULE_OBSERVABILITY_QUERY_KEYS_URL", "http://127.0.0.1:1/jwks.json")
	t.Setenv("MODULE_OBSERVABILITY_QUERY_LISTEN", addr)
	t.Setenv("MODULE_OBSERVABILITY_QUERY_CREDENTIAL_FILE", writeFile(t, "credential", testCredential+"\n"))
	return addr
}

// syncBuffer is a log buffer serve's goroutines may still write to while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// testCredential is the workload credential serve presents.
const testCredential = "cred-id.s3cret-credential"

// coreFake answers heartbeats and records the reports, over TLS with a
// self-signed certificate, which serve is told not to check, as in Compose.
type coreFake struct {
	mu         sync.Mutex
	heartbeats []map[string]string
	reports    []obsproto.Report
	// gatewayKeys is the JWK Set the gateway keys endpoint answers.
	gatewayKeys []byte
}

// startCore starts a coreFake and points serve's heartbeat at it.
func startCore(t *testing.T) *coreFake {
	t.Helper()
	c := &coreFake{gatewayKeys: []byte(`{"keys":[]}`)}
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/internal/v1/workloads/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.mu.Lock()
		c.heartbeats = append(c.heartbeats, body)
		c.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "workload-token", "endpoints": map[string]string{
			obsproto.EndpointLease: srv.URL + "/lease", obsproto.EndpointDone: srv.URL + "/done", obsproto.EndpointReport: srv.URL + "/report",
			obsproto.EndpointGatewayKeys: srv.URL + "/gateway-keys",
		}})
	})
	mux.HandleFunc("GET /gateway-keys", func(w http.ResponseWriter, _ *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		_, _ = w.Write(c.gatewayKeys)
	})
	mux.HandleFunc("POST /lease", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(obsproto.LeaseResponse{Tasks: []obsproto.DeleteTask{}})
	})
	mux.HandleFunc("POST /report", func(w http.ResponseWriter, r *http.Request) {
		var rep obsproto.Report
		_ = json.NewDecoder(r.Body).Decode(&rep)
		c.mu.Lock()
		c.reports = append(c.reports, rep)
		c.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	srv = httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("MODULE_OBSERVABILITY_QUERY_CORE_INSECURE_SKIP_VERIFY", "true")
	t.Setenv("MODULE_OBSERVABILITY_QUERY_HEARTBEAT_URL", srv.URL+"/api/internal/v1/workloads/heartbeat")
	return c
}

// migrateStore applies the schema as the schema step does, so serve starts on a
// ClickHouse no other test has migrated. The TTL is far off, so the store
// tests' November 2026 spans in the same database never expire.
func migrateStore(t *testing.T) {
	t.Helper()
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS", "3650")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_USER", "amp_migrator")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_PASSWORD_FILE", writeFile(t, "migrator-password", os.Getenv("AMP_CLICKHOUSE_MIGRATOR_PASSWORD")))
	if err := run(context.Background(), []string{"migrate"}, &bytes.Buffer{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
}

// TestServeAgainstClickHouse runs the serve command: it checks the schema,
// answers /healthz and a user token, and stops when its context ends.
func TestServeAgainstClickHouse(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	addr := serveEnv(t, core)
	fake := startCore(t)
	fake.gatewayKeys = querytest.KeySet(t, querytest.NewSigner(t, "gw-1"))
	gatewayKeysFile := filepath.Join(filepath.Dir(os.Getenv("MODULE_OBSERVABILITY_QUERY_KEYS_FILE")), "gateway-jwks.json")
	migrateStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var logs syncBuffer
	go func() { done <- run(ctx, []string{"serve"}, &logs) }()

	// A client that gives up, so a serve that stopped fails the test: its
	// listener stays open and would hold a request forever.
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case err := <-done:
			t.Fatalf("serve stopped before answering: %v", err)
		default:
		}
		resp, err := client.Get("http://" + addr + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("serve never answered: %v (%v)", err, <-done)
		}
		time.Sleep(50 * time.Millisecond)
	}
	token := core.Sign(t, querytest.User("serve-acme", time.Now()))
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/traces?projectId=shop-id&agentId=bot-id&startTime=2026-11-01T00:00:00Z&endTime=2026-11-02T00:00:00Z", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a user token: %d, want 200", resp.StatusCode)
	}
	// It heartbeats with its credential, reports the store as reachable and
	// writes the gateway keys beside the keys file.
	deadline = time.Now().Add(10 * time.Second)
	for {
		fake.mu.Lock()
		ok := len(fake.reports) > 0
		fake.mu.Unlock()
		gw, _ := os.ReadFile(gatewayKeysFile)
		if ok && strings.Contains(string(gw), `"gw-1"`) || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if gw, err := os.ReadFile(gatewayKeysFile); err != nil || !strings.Contains(string(gw), `"gw-1"`) {
		t.Errorf("gateway keys file = %s, %v; want gateway key gw-1", gw, err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve after its context ended = %v, want nil", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.heartbeats) == 0 || fake.heartbeats[0]["credential"] != testCredential || fake.heartbeats[0]["protocol"] != obsproto.Protocol {
		t.Errorf("heartbeats = %v, want the credential and protocol", fake.heartbeats)
	}
	if len(fake.reports) == 0 || fake.reports[0].Store != "clickhouse" || fake.reports[0].StoreReachable == nil || !*fake.reports[0].StoreReachable {
		t.Errorf("reports = %+v, want the store reachable", fake.reports)
	}
	for _, leak := range []string{token, testCredential, "workload-token", os.Getenv("AMP_CLICKHOUSE_READER_PASSWORD")} {
		if strings.Contains(logs.String(), leak) {
			t.Errorf("serve logged a secret:\n%s", logs.String())
		}
	}
}

// TestServeConnectsOnlyOnceItListens: a serve that can't listen never heartbeats.
func TestServeConnectsOnlyOnceItListens(t *testing.T) {
	serveEnv(t, querytest.NewSigner(t, "k1"))
	fake := startCore(t)
	migrateStore(t)
	taken := errors.New("the address is taken")
	listen = func(string, string) (net.Listener, error) {
		time.Sleep(500 * time.Millisecond) // time for a heartbeat
		return nil, taken
	}
	if err := run(context.Background(), []string{"serve"}, &bytes.Buffer{}); !errors.Is(err, taken) {
		t.Fatalf("serve = %v, want %v", err, taken)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.heartbeats) != 0 {
		t.Errorf("%d heartbeats before it listened, want none", len(fake.heartbeats))
	}
}

// TestServeRefusesASchemaBehindItsBuild: a database the schema was never
// applied to stops serve before it listens.
func TestServeRefusesASchemaBehindItsBuild(t *testing.T) {
	serveEnv(t, querytest.NewSigner(t, "k1"))
	startCore(t)
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE", "otel_never_migrated")
	err := run(context.Background(), []string{"serve"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "run amp-observability migrate") {
		t.Fatalf("serve = %v, want a refusal saying to migrate", err)
	}
}
