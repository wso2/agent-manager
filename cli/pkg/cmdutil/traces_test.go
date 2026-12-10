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

package cmdutil

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/clients/observersvc"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

// traceServers are a fake amp, which mints read tokens, and a fake
// observability-query, which serves traces to them.
type traceServers struct {
	amp, query *httptest.Server

	mu sync.Mutex
	// mintStatus and mintBody answer read-token requests; queryURL, when set,
	// replaces the query server's URL in a minted token.
	mintStatus int
	mintBody   string
	queryURL   string
	mints      []map[string]string
	mintAuth   []string
	queryAuth  []string
}

func newTraceServers(t *testing.T) *traceServers {
	t.Helper()
	s := &traceServers{mintStatus: http.StatusOK}
	s.query = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.queryAuth = append(s.queryAuth, r.Header.Get("Authorization"))
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"traces":[]}`))
	}))
	t.Cleanup(s.query.Close)
	s.amp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/observability/read-token" {
			http.NotFound(w, r)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.mints = append(s.mints, body)
		s.mintAuth = append(s.mintAuth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.mintStatus)
		if s.mintBody != "" {
			_, _ = w.Write([]byte(s.mintBody))
			return
		}
		queryURL := s.queryURL
		if queryURL == "" {
			queryURL = s.query.URL
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"token": "read-token-" + body["agent"], "expiresAt": "2099-01-01T00:00:00Z", "queryUrl": queryURL,
		})
	}))
	t.Cleanup(s.amp.Close)
	return s
}

// traceFactory is a Factory signed in to amp, with its config in dir.
func traceFactory(t *testing.T, amp string) (*Factory, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		Path:            filepath.Join(dir, "config.yaml"),
		CurrentInstance: "work",
		Instances: map[string]config.Instance{"work": {
			URL: amp, CurrentOrg: "acme", Auth: config.AuthConfig{AccessToken: "sign-in-token"},
		}},
	}
	ios, _, _, _ := iostreams.Test()
	return NewFactory(cfg, ios), dir
}

func TestTracesReadsWithAReadTokenPerCommand(t *testing.T) {
	s := newTraceServers(t)
	f, dir := traceFactory(t, s.amp.URL)
	ctx := context.Background()
	for _, agent := range []string{"bot", "bot"} {
		client, err := f.Traces(ctx, "triage", agent)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.ListTraces(ctx, &observersvc.ListTracesParams{Project: "triage", Agent: agent}); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.mints) != 2 || s.mints[0]["project"] != "triage" || s.mints[0]["agent"] != "bot" {
		t.Errorf("read-token requests = %v, want one per command naming the project and agent", s.mints)
	}
	for _, auth := range s.mintAuth {
		if auth != "Bearer sign-in-token" {
			t.Errorf("read-token request Authorization = %q, want the sign-in token", auth)
		}
	}
	for _, auth := range s.queryAuth {
		if auth != "Bearer read-token-bot" {
			t.Errorf("observability-query got Authorization %q, want the read token only", auth)
		}
	}
	// Nothing is written: neither the read token nor anything else.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the config folder holds %d entries, want none", len(entries))
	}
}

func TestTracesExplainsARefusedReadToken(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		body     string
		queryURL string
		code     string
		message  string
	}{
		"module not on":      {http.StatusNotImplemented, `{"code":"module_disabled","module":"observability","message":"The observability module is not on in this deployment."}`, "", clierr.FeatureUnavailable, "the observability module is not on in this deployment"},
		"unknown agent":      {http.StatusNotFound, `{"error":"Not Found","message":"agent not found"}`, "", clierr.NotFound, "agent not found"},
		"no permission":      {http.StatusForbidden, `{"message":"missing permission"}`, "", clierr.Forbidden, "missing permission"},
		"a bodiless failure": {http.StatusBadGateway, "", "", clierr.ServerError, "the observability module returned 502"},
		"no token":           {http.StatusOK, `{"queryUrl":"http://localhost:9098"}`, "", clierr.ServerInvalid, "no token or query URL"},
		"a non-http URL":     {http.StatusOK, "", "file:///etc/passwd", clierr.ServerInvalid, "must be an http(s) URL"},
		"a URL with a login": {http.StatusOK, "", "http://user:pw@localhost:9098", clierr.ServerInvalid, "must be an http(s) URL"},
		"a URL with a query": {http.StatusOK, "", "http://localhost:9098?x=1", clierr.ServerInvalid, "must be an http(s) URL"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTraceServers(t)
			s.mintStatus, s.mintBody, s.queryURL = tc.status, tc.body, tc.queryURL
			if tc.status == http.StatusBadGateway {
				s.mintBody = " "
			}
			f, _ := traceFactory(t, s.amp.URL)
			_, err := f.Traces(context.Background(), "triage", "bot")
			var cerr clierr.CLIError
			if !errors.As(err, &cerr) {
				t.Fatalf("err = %v, want a CLIError", err)
			}
			if cerr.Code != tc.code || !strings.Contains(cerr.Message, tc.message) {
				t.Errorf("err = %s %q, want %s %q", cerr.Code, cerr.Message, tc.code, tc.message)
			}
		})
	}
}

func TestTracesErrorFromResponse(t *testing.T) {
	s := newTraceServers(t)
	f, _ := traceFactory(t, s.amp.URL)
	client, err := f.Traces(context.Background(), "triage", "bot")
	if err != nil {
		t.Fatal(err)
	}
	s.query.Close()
	_, err = client.ListTraces(context.Background(), &observersvc.ListTracesParams{})
	if got := TracesErrorFromResponse(err); got.Code != clierr.Transport || !strings.Contains(got.Message, "observability-query is not reachable") {
		t.Errorf("unreachable: %s %q", got.Code, got.Message)
	}
	got := TracesErrorFromResponse(&observersvc.HTTPError{StatusCode: http.StatusForbidden})
	if got.Code != clierr.Forbidden || got.Message != "observability-query returned 403" {
		t.Errorf("403 without a body: %s %q", got.Code, got.Message)
	}
	got = TracesErrorFromResponse(&observersvc.HTTPError{StatusCode: http.StatusForbidden, Body: &observersvc.ErrorResponse{Message: "the read token's agent is bot"}})
	if got.Message != "the read token's agent is bot" {
		t.Errorf("403 with a body: %q", got.Message)
	}
}
