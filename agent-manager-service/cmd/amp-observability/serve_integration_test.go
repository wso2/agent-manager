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
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	t.Setenv("MODULE_OBSERVABILITY_QUERY_LISTEN", addr)
	return addr
}

// TestServeAgainstClickHouse runs the serve command: it checks the schema,
// answers /healthz and a read token, and stops when its context ends.
func TestServeAgainstClickHouse(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	addr := serveEnv(t, core)
	// The schema, applied as the schema step applies it, so serve starts on a
	// ClickHouse no other test has migrated. The TTL is far off, so the store
	// tests' November 2026 spans in the same database never expire.
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS", "3650")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_USER", "amp_migrator")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_PASSWORD_FILE", writeFile(t, "migrator-password", os.Getenv("AMP_CLICKHOUSE_MIGRATOR_PASSWORD")))
	if err := run(context.Background(), []string{"migrate"}, &bytes.Buffer{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var logs bytes.Buffer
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
	token := core.Sign(t, querytest.Read("serve-acme", "shop", "bot", time.Now()))
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/traces?startTime=2026-11-01T00:00:00Z&endTime=2026-11-02T00:00:00Z", nil)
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
		t.Errorf("a read token: %d, want 200", resp.StatusCode)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve after its context ended = %v, want nil", err)
	}
	if strings.Contains(logs.String(), token) || strings.Contains(logs.String(), os.Getenv("AMP_CLICKHOUSE_READER_PASSWORD")) {
		t.Error("serve logged the token or the reader's password")
	}
}

// TestServeRefusesASchemaBehindItsBuild: a database the schema was never
// applied to stops serve before it listens.
func TestServeRefusesASchemaBehindItsBuild(t *testing.T) {
	serveEnv(t, querytest.NewSigner(t, "k1"))
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE", "otel_never_migrated")
	err := run(context.Background(), []string{"serve"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "run amp-observability migrate") {
		t.Fatalf("serve = %v, want a refusal saying to migrate", err)
	}
}
