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

	"github.com/gorilla/websocket"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller/controllertest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// serveEnv points serve at the ClickHouse at CLICKHOUSE_TEST_URL, as the
// reader and scorer logins, with core's key at the keys URL; it skips when
// that is unset.
func serveEnv(t *testing.T, core controllertest.Signer) string {
	t.Helper()
	url := os.Getenv("CLICKHOUSE_TEST_URL")
	if url == "" {
		t.Skip("CLICKHOUSE_TEST_URL is not set")
	}
	clearSettings(t)
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(controllertest.KeySet(t, core))
	}))
	t.Cleanup(keys.Close)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	runnerLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	runnerAddr := runnerLn.Addr().String()
	// serve gets these listeners, still open, so no other process takes the ports.
	listen = func(_, address string) (net.Listener, error) {
		if address == runnerAddr {
			return runnerLn, nil
		}
		return ln, nil
	}
	t.Cleanup(func() {
		listen = net.Listen
		_ = ln.Close()
		_ = runnerLn.Close()
	})
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_RUNNER_LISTEN", runnerAddr)
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_RUNNER_TOKEN_FILE", writeFile(t, "runner-token", newRunnerToken(t)+"\n"))
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", url)
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_READER_USER", "amp_reader")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_READER_PASSWORD_FILE", writeFile(t, "reader-password", os.Getenv("AMP_CLICKHOUSE_READER_PASSWORD")))
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_USER", "amp_scorer")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_PASSWORD_FILE", writeFile(t, "scorer-password", os.Getenv("AMP_CLICKHOUSE_SCORER_PASSWORD")))
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_SIGNING_KEY_FILE", filepath.Join(t.TempDir(), "signing-key.pem"))
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_ENCRYPTION_KEY_FILE", filepath.Join(t.TempDir(), "encryption-key"))
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_DATABASE_FILE", filepath.Join(t.TempDir(), "observability.db"))
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_ORGS_FILE", filepath.Join(t.TempDir(), "plane-orgs.json"))
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL", keys.URL)
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_LISTEN", addr)
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_CREDENTIAL_FILE", writeFile(t, "credential", testCredential+"\n"))
	return addr
}

// testCredential is the workload credential serve presents.
const testCredential = "cred-id.s3cret-credential"

// coreFake is amp-api's end of the channel, over TLS with a self-signed certificate, which serve is told not to check, as in Compose.
type coreFake struct {
	mu      sync.Mutex
	opens   []http.Header
	reports []obsproto.Report
}

// startCore starts a coreFake and points serve's channel at it.
func startCore(t *testing.T) *coreFake {
	t.Helper()
	c := &coreFake{}
	upgrader := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+obsproto.PathChannel, func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.opens = append(c.opens, r.Header.Clone())
		c.mu.Unlock()
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		body, _ := json.Marshal(obsproto.Copy{Plane: obsproto.SharedPlane, Parts: map[string]json.RawMessage{
			obsproto.PartOrgs: json.RawMessage(`{"all":true}`), obsproto.CopySettings: json.RawMessage("{}"),
		}})
		_ = ws.WriteJSON(obsproto.Message{Kind: obsproto.KindCopy, Body: body})
		for {
			var msg obsproto.Message
			if err := ws.ReadJSON(&msg); err != nil {
				return
			}
			var rep obsproto.Report
			if msg.Kind == obsproto.KindHealthReport && json.Unmarshal(msg.Body, &rep) == nil {
				c.mu.Lock()
				c.reports = append(c.reports, rep)
				c.mu.Unlock()
			}
		}
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_CORE_INSECURE_SKIP_VERIFY", "true")
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL", "wss"+strings.TrimPrefix(srv.URL, "https")+obsproto.PathChannel)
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
// answers /healthz and a user token, and stops when its context ends, at
// once also with a runner's request for work held.
func TestServeAgainstClickHouse(t *testing.T) {
	core := controllertest.NewSigner(t, "k1")
	addr := serveEnv(t, core)
	fake := startCore(t)
	migrateStore(t)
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
	token := core.Sign(t, controllertest.User("serve-acme", time.Now()))
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/api/v1/traces?projectId=shop-id&agentId=bot-id&startTime=2026-11-01T00:00:00Z&endTime=2026-11-02T00:00:00Z", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	// Reads wait until the keys download after serve answers, and until the channel's full copy says which
	// organizations the plane serves; until then a user token gets 503.
	status := http.StatusServiceUnavailable
	for deadline = time.Now().Add(10 * time.Second); status == http.StatusServiceUnavailable && time.Now().Before(deadline); {
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if status = resp.StatusCode; status == http.StatusServiceUnavailable {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if status != http.StatusOK {
		t.Errorf("a user token: %d, want 200", status)
	}
	// It opens the channel with its credential and reports the store as reachable.
	deadline = time.Now().Add(10 * time.Second)
	for {
		fake.mu.Lock()
		ok := len(fake.reports) > 0
		fake.mu.Unlock()
		if ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// A runner's request for work, held as no batch is ready, ends when the stop starts.
	held := heldRunnerRequest(t)
	time.Sleep(200 * time.Millisecond)
	stopping := time.Now()
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve after its context ended = %v, want nil", err)
	}
	if took := time.Since(stopping); took > shutdownTimeout/2 {
		t.Errorf("serve took %s to stop with a runner's request held", took)
	}
	if status := <-held; status != http.StatusNoContent {
		t.Errorf("the held runner request = %d, want 204", status)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.opens) == 0 || fake.opens[0].Get("Authorization") != "Bearer "+testCredential || fake.opens[0].Get(obsproto.HeaderProtocol) != obsproto.Protocol {
		t.Errorf("the channel was opened %d times, want once with the credential and protocol", len(fake.opens))
	}
	if len(fake.reports) == 0 || fake.reports[0].Store != "clickhouse" || fake.reports[0].StoreReachable == nil || !*fake.reports[0].StoreReachable {
		t.Errorf("reports = %+v, want the store reachable", fake.reports)
	}
	for _, leak := range []string{token, testCredential, os.Getenv("AMP_CLICKHOUSE_READER_PASSWORD")} {
		if strings.Contains(logs.String(), leak) {
			t.Errorf("serve logged a secret:\n%s", logs.String())
		}
	}
}

// heldRunnerRequest asks serve's runner port for work, as a runner does, and
// sends the answer's status once it comes.
func heldRunnerRequest(t *testing.T) <-chan int {
	t.Helper()
	token, err := os.ReadFile(os.Getenv("MODULE_OBSERVABILITY_CONTROLLER_RUNNER_TOKEN_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, "http://"+os.Getenv("MODULE_OBSERVABILITY_CONTROLLER_RUNNER_LISTEN")+"/runner/v1/jobs/request",
		strings.NewReader(`{"runner_id":"runner-1","python":"3.13"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	status := make(chan int, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			status <- 0
			return
		}
		_ = resp.Body.Close()
		status <- resp.StatusCode
	}()
	return status
}

// TestServeConnectsOnlyOnceItListens: a serve that can't listen never opens the channel.
func TestServeConnectsOnlyOnceItListens(t *testing.T) {
	serveEnv(t, controllertest.NewSigner(t, "k1"))
	fake := startCore(t)
	migrateStore(t)
	taken := errors.New("the address is taken")
	listen = func(string, string) (net.Listener, error) {
		time.Sleep(500 * time.Millisecond) // time to open the channel
		return nil, taken
	}
	if err := run(context.Background(), []string{"serve"}, &bytes.Buffer{}); !errors.Is(err, taken) {
		t.Fatalf("serve = %v, want %v", err, taken)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.opens) != 0 {
		t.Errorf("the channel was opened %d times before it listened, want none", len(fake.opens))
	}
}

// TestServeRefusesASchemaBehindItsBuild: a database the schema was never
// applied to stops serve before it listens.
func TestServeRefusesASchemaBehindItsBuild(t *testing.T) {
	serveEnv(t, controllertest.NewSigner(t, "k1"))
	startCore(t)
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE", "otel_never_migrated")
	err := run(context.Background(), []string{"serve"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "run amp-observability migrate") {
		t.Fatalf("serve = %v, want a refusal saying to migrate", err)
	}
}
