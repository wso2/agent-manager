// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/harness"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/ledger"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/llm"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/policy"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/session"
)

type echoModel struct{}

func (echoModel) Chat(_ context.Context, msgs []llm.Message, _ []llm.Tool) (llm.Message, llm.Usage, error) {
	return llm.Message{Role: "assistant", Content: "echo: " + msgs[len(msgs)-1].Content}, llm.Usage{}, nil
}

func token(sub string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return "Bearer " + enc([]byte(`{"alg":"RS256"}`)) + "." + enc([]byte(`{"sub":"`+sub+`"}`)) + ".sig"
}

func newServer(t *testing.T, requireUser bool) *httptest.Server {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	led, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { led.Close() })
	h := harness.New(harness.Config{MaxSteps: 3, MaxWallTime: 10 * time.Second, MaxHistory: 20},
		echoModel{}, &policy.Engine{Allowed: []string{"*"}, Resolver: policy.DefaultResolver}, led, log)
	mgr := session.NewManager(2, time.Minute, nil)
	t.Cleanup(mgr.CloseAll)
	srv := httptest.NewServer((&Server{Harness: h, Sessions: mgr, Ledger: led, Mode: policy.ModeGuarded,
		Version: "test", RequireUser: requireUser, IdentityHeader: "Authorization", Log: log}).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, method, url, auth, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestChatContract(t *testing.T) {
	srv := newServer(t, true)

	if code, out := do(t, "GET", srv.URL+"/health", "", ""); code != 200 || out["status"] != "ok" {
		t.Fatalf("health: %d %v", code, out)
	}
	if code, _ := do(t, "POST", srv.URL+"/chat", "", `{"message":"hi"}`); code != 401 {
		t.Fatalf("missing identity must be rejected when REQUIRE_USER is on, got %d", code)
	}

	code, out := do(t, "POST", srv.URL+"/chat", token("alice"), `{"message":"hi","mode":"auto"}`)
	if code != 200 || out["response"] != "echo: hi" {
		t.Fatalf("chat: %d %v", code, out)
	}
	if out["mode"] != "guarded" {
		t.Fatalf("a session must not raise the mode above the environment's, got %v", out["mode"])
	}
	sid := out["session_id"].(string)

	// Follow-up in the same session.
	if code, out := do(t, "POST", srv.URL+"/chat", token("alice"), `{"message":"again","session_id":"`+sid+`"}`); code != 200 || out["session_id"] != sid {
		t.Fatalf("follow-up: %d %v", code, out)
	}

	// Another user cannot use, read or kill alice's session.
	if code, _ := do(t, "POST", srv.URL+"/chat", token("mallory"), `{"message":"x","session_id":"`+sid+`"}`); code != 404 {
		t.Fatalf("foreign chat: %d", code)
	}
	if code, _ := do(t, "GET", srv.URL+"/sessions/"+sid+"/ledger", token("mallory"), ""); code != 404 {
		t.Fatalf("foreign ledger read: %d", code)
	}
	if code, _ := do(t, "POST", srv.URL+"/sessions/"+sid+"/kill", token("mallory"), ""); code != 404 {
		t.Fatalf("foreign kill: %d", code)
	}

	// The owner can read the ledger and kill the session.
	if code, out := do(t, "GET", srv.URL+"/sessions/"+sid+"/ledger", token("alice"), ""); code != 200 || len(out["records"].([]any)) == 0 {
		t.Fatalf("ledger: %d %v", code, out)
	}
	if code, _ := do(t, "POST", srv.URL+"/sessions/"+sid+"/kill", token("alice"), ""); code != 200 {
		t.Fatalf("kill: %d", code)
	}
	if code, _ := do(t, "POST", srv.URL+"/chat", token("alice"), `{"message":"x","session_id":"`+sid+`"}`); code != 404 {
		t.Fatalf("killed session must be gone, got %d", code)
	}
	// The ledger outlives the session.
	if code, _ := do(t, "GET", srv.URL+"/sessions/"+sid+"/ledger", token("alice"), ""); code != 200 {
		t.Fatalf("ledger after kill: %d", code)
	}
}

func TestSessionLimitAndBadInput(t *testing.T) {
	srv := newServer(t, false)
	if code, _ := do(t, "POST", srv.URL+"/chat", "", `{"message":""}`); code != 400 {
		t.Fatalf("empty message: %d", code)
	}
	if code, _ := do(t, "POST", srv.URL+"/chat", "", `not json`); code != 400 {
		t.Fatalf("bad json: %d", code)
	}
	do(t, "POST", srv.URL+"/chat", "", `{"message":"1"}`)
	do(t, "POST", srv.URL+"/chat", "", `{"message":"2"}`)
	if code, _ := do(t, "POST", srv.URL+"/chat", "", `{"message":"3"}`); code != 429 {
		t.Fatalf("third session over a limit of 2: %d", code)
	}
}
