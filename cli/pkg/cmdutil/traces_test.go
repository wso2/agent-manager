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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/clients/observersvc"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

const (
	testProjectID = "11111111-1111-1111-1111-111111111111"
	testAgentID   = "22222222-2222-2222-2222-222222222222"

	// The paths acp answers for the project triage and its agent bot.
	setupPath   = "/api/v2/observability/setup"
	projectPath = "/api/v2/projects/triage"
	agentPath   = "/api/v2/agents/bot"
)

// answer is a status and body that replace a fake server's own.
type answer struct {
	status int
	body   string
}

// traceServers are a fake acp, which names observability-controller's URL
// and holds the project and the agent, and a fake observability-controller.
type traceServers struct {
	acp, controller *httptest.Server

	mu sync.Mutex
	// answers replace acp's own, by path.
	answers        map[string]answer
	acpAuth        []string
	controllerAuth []string
	queries        []url.Values
}

func newTraceServers(t *testing.T) *traceServers {
	t.Helper()
	s := &traceServers{answers: map[string]answer{}}
	s.controller = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.controllerAuth = append(s.controllerAuth, r.Header.Get("Authorization"))
		s.queries = append(s.queries, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"traces":[]}`))
	}))
	t.Cleanup(s.controller.Close)
	s.acp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.acpAuth = append(s.acpAuth, r.Header.Get("Authorization"))
		a, ok := s.answers[r.URL.Path]
		switch {
		case ok:
		case r.URL.Path == setupPath:
			a = answer{http.StatusOK, setupBody(s.controller.URL)}
		case r.URL.Path == projectPath:
			a = answer{http.StatusOK, documentBody("triage", testProjectID)}
		case r.URL.Path == agentPath && r.URL.Query().Get("project") == "triage":
			a = answer{http.StatusOK, documentBody("bot", testAgentID)}
		default:
			a = answer{http.StatusNotFound, `{"code":"NOT_FOUND","message":"not found"}`}
		}
		if a.body != "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(a.status)
		_, _ = w.Write([]byte(a.body))
	}))
	t.Cleanup(s.acp.Close)
	return s
}

// setupBody is the observability module's setup, with controllerURL.
func setupBody(controllerURL string) string {
	return fmt.Sprintf(`{"plane":"shared","otlpEndpoint":"http://localhost:4318","controllerUrl":%q}`, controllerURL)
}

// documentBody is a project's or an agent's document; an empty uid leaves the ID out.
func documentBody(name, uid string) string {
	if uid == "" {
		return fmt.Sprintf(`{"metadata":{"name":%q}}`, name)
	}
	return fmt.Sprintf(`{"metadata":{"name":%q,"uid":%q}}`, name, uid)
}

// traceFactory is a Factory signed in to acp.
func traceFactory(t *testing.T, acp string) *Factory {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		Path:            filepath.Join(dir, "config.yaml"),
		CurrentInstance: "work",
		Instances: map[string]config.Instance{"work": {
			URL: acp, CurrentOrg: "acme", Auth: config.AuthConfig{AccessToken: "sign-in-token"},
		}},
	}
	ios, _, _, _ := iostreams.Test()
	return NewFactory(cfg, ios)
}

func TestTracesReadsWithTheUserToken(t *testing.T) {
	s := newTraceServers(t)
	f := traceFactory(t, s.acp.URL)
	ctx := context.Background()
	client, err := f.Traces(ctx, "triage", "bot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListTraces(ctx, &observersvc.ListTracesParams{}); err != nil {
		t.Fatal(err)
	}
	if len(s.acpAuth) != 3 {
		t.Errorf("acp got %d requests, want the setup, the project and the agent", len(s.acpAuth))
	}
	for _, auth := range append(s.acpAuth, s.controllerAuth...) {
		if auth != "Bearer sign-in-token" {
			t.Errorf("Authorization = %q, want the sign-in token", auth)
		}
	}
	if len(s.queries) != 1 || s.queries[0].Get("projectId") != testProjectID || s.queries[0].Get("agentId") != testAgentID {
		t.Errorf("observability-controller got %v, want the project and agent IDs", s.queries)
	}
}

func TestTracesExplainsARefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		path    string
		answer  answer
		code    string
		message string
	}{
		"module not on":      {setupPath, answer{http.StatusNotImplemented, `{"code":"module_disabled","module":"observability","message":"The observability module is not on in this deployment."}`}, clierr.FeatureUnavailable, "not on in this deployment"},
		"no plane":           {setupPath, answer{http.StatusOK, `{"plane":"none"}`}, clierr.FeatureUnavailable, "no observability plane serves this organization"},
		"signed out":         {setupPath, answer{http.StatusUnauthorized, `{"error":"Unauthorized","message":"sign in"}`}, clierr.Unauthorized, "amctl login"},
		"unknown project":    {projectPath, answer{http.StatusNotFound, `{"code":"PROJECT_NOT_FOUND","message":"project not found"}`}, "PROJECT_NOT_FOUND", "project not found"},
		"unknown agent":      {agentPath, answer{http.StatusNotFound, `{"code":"AGENT_NOT_FOUND","message":"agent not found"}`}, "AGENT_NOT_FOUND", "agent not found"},
		"a bodiless failure": {agentPath, answer{http.StatusInternalServerError, ""}, clierr.ServerInvalid, "server returned 500"},
		"no project ID":      {projectPath, answer{http.StatusOK, documentBody("triage", "")}, clierr.ServerInvalid, "no project or agent ID"},
		"no agent ID":        {agentPath, answer{http.StatusOK, documentBody("bot", "")}, clierr.ServerInvalid, "no project or agent ID"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTraceServers(t)
			s.answers[tc.path] = tc.answer
			f := traceFactory(t, s.acp.URL)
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

func TestTracesFollowsNoRedirect(t *testing.T) {
	var mu sync.Mutex
	var elsewhereAuth []string
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		elsewhereAuth = append(elsewhereAuth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"traces":[]}`))
	}))
	t.Cleanup(elsewhere.Close)
	// An https observability-controller that redirects to plain http on the same host.
	controller := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	t.Cleanup(controller.Close)
	s := newTraceServers(t)
	s.answers[setupPath] = answer{http.StatusOK, setupBody(controller.URL)}
	f := traceFactory(t, s.acp.URL)
	f.HTTPClient = controller.Client

	ctx := context.Background()
	client, err := f.Traces(ctx, "triage", "bot")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.ListTraces(ctx, &observersvc.ListTracesParams{})
	mu.Lock()
	if len(elsewhereAuth) != 0 {
		t.Errorf("the redirect's target got %d requests, with Authorization %q; want none", len(elsewhereAuth), elsewhereAuth)
	}
	mu.Unlock()
	if err == nil {
		t.Fatal("the redirect was followed; want the 302 as an error")
	}
	if got := TracesErrorFromResponse(err); got.Message != "observability-controller returned 302" {
		t.Errorf("err = %s %q, want observability-controller's 302", got.Code, got.Message)
	}
	if f.HTTPClient().CheckRedirect != nil {
		t.Error("the shared client's redirect policy changed")
	}
}

func TestTracesRefusesNamesThatArePaths(t *testing.T) {
	s := newTraceServers(t)
	f := traceFactory(t, s.acp.URL)
	for _, names := range [][2]string{{"", "bot"}, {"../x", "bot"}, {"triage", ""}, {"triage", "bot/../x"}} {
		if _, err := f.Traces(context.Background(), names[0], names[1]); err == nil {
			t.Errorf("project %q, agent %q: accepted", names[0], names[1])
		}
	}
	if len(s.acpAuth) != 0 {
		t.Errorf("the server got %d requests, want none", len(s.acpAuth))
	}
}

func TestTracesErrorFromResponse(t *testing.T) {
	s := newTraceServers(t)
	f := traceFactory(t, s.acp.URL)
	client, err := f.Traces(context.Background(), "triage", "bot")
	if err != nil {
		t.Fatal(err)
	}
	s.controller.Close()
	_, err = client.ListTraces(context.Background(), &observersvc.ListTracesParams{})
	if got := TracesErrorFromResponse(err); got.Code != clierr.Transport || !strings.Contains(got.Message, "observability-controller is not reachable") {
		t.Errorf("unreachable: %s %q", got.Code, got.Message)
	}
	got := TracesErrorFromResponse(&observersvc.HTTPError{StatusCode: http.StatusForbidden})
	if got.Code != clierr.Forbidden || got.Message != "observability-controller returned 403" {
		t.Errorf("403 without a body: %s %q", got.Code, got.Message)
	}
	got = TracesErrorFromResponse(&observersvc.HTTPError{StatusCode: http.StatusForbidden, Body: &observersvc.ErrorResponse{Message: "the permission to read traces is required"}})
	if got.Message != "the permission to read traces is required" {
		t.Errorf("403 with a body: %q", got.Message)
	}
}
