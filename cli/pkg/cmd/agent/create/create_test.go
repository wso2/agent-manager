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

package create

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

// --- test helpers ---

type capturedRequest struct {
	method string
	path   string
	query  string
	body   []byte
	count  int
}

func newTestClient(t *testing.T, status int, respBody any) (func(context.Context) (*amsvc.ClientWithResponses, error), *capturedRequest, func()) {
	t.Helper()
	captured := &capturedRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.method = r.Method
		captured.path = r.URL.Path
		captured.body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if respBody != nil {
			json.NewEncoder(w).Encode(respBody)
		}
	}))
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		server.Close()
		t.Fatalf("new client: %v", err)
	}
	return func(context.Context) (*amsvc.ClientWithResponses, error) { return client, nil }, captured, server.Close
}

type routeResponse struct {
	Status int
	Body   any
	// Block answers nothing until the caller gives up.
	Block bool
}

// newTestRouter mounts multiple routes on one httptest server. Each captured
// request is keyed by route pattern. Patterns are matched with strings.HasPrefix
// against r.URL.Path, longest-first, so a more specific route (e.g.
// /agents/foo/archive) wins over its prefix (/agents).
func newTestRouter(t *testing.T, routes map[string]routeResponse) (func(context.Context) (*amsvc.ClientWithResponses, error), map[string]*capturedRequest, func()) {
	t.Helper()
	keys := make([]string, 0, len(routes))
	for k := range routes {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })

	captured := map[string]*capturedRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, pattern := range keys {
			if !strings.HasPrefix(r.URL.Path, pattern) {
				continue
			}
			route := routes[pattern]
			cap := &capturedRequest{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery}
			cap.body, _ = io.ReadAll(r.Body)
			if prev := captured[pattern]; prev != nil {
				cap.count = prev.count
			}
			cap.count++
			captured[pattern] = cap
			if route.Block {
				<-r.Context().Done()
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(route.Status)
			if route.Body != nil {
				_ = json.NewEncoder(w).Encode(route.Body)
			}
			return
		}
		t.Errorf("unrouted request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		server.Close()
		t.Fatalf("new client: %v", err)
	}
	return func(context.Context) (*amsvc.ClientWithResponses, error) { return client, nil }, captured, server.Close
}

func newTestIO(jsonMode bool) (*iostreams.IOStreams, *bytes.Buffer, *bytes.Buffer) {
	ios, _, out, errOut := iostreams.Test()
	ios.JSON = jsonMode
	return ios, out, errOut
}

func testCreateCmd(t *testing.T, ios *iostreams.IOStreams, clientFn func(context.Context) (*amsvc.ClientWithResponses, error)) *cobra.Command {
	t.Helper()
	f := &cmdutil.Factory{
		IOStreams:    ios,
		AgentManager: clientFn,
		// The gateway's routes are served by the same test router.
		AIGateway: func(ctx context.Context) (*amsvc.ClientWithResponses, error) {
			core, err := clientFn(ctx)
			if err != nil {
				return nil, err
			}
			return amsvc.NewClientWithResponses(core.ClientInterface.(*amsvc.Client).Server)
		},
		Config: func() (*config.Config, error) {
			return &config.Config{
				CurrentInstance: "default",
				Instances: map[string]config.Instance{
					"default": {URL: "http://test", CurrentOrg: "acme"},
				},
			}, nil
		},
	}
	root := &cobra.Command{Use: "amctl", SilenceErrors: true, SilenceUsage: true}
	// Mirror the production root's persistent --json flag (pkg/cmd/root.go) so
	// mode gating that checks Changed("json") is exercisable. Output JSON mode
	// is still driven by newTestIO, not this flag.
	root.PersistentFlags().Bool("json", false, "Output as JSON envelopes")
	cmdutil.EnableOrgOverride(root, f)

	agentCmd := &cobra.Command{Use: "agent"}
	cmdutil.EnableProjectOverride(agentCmd, f)

	createCmd := NewCreateCmd(f)
	agentCmd.AddCommand(createCmd)
	root.AddCommand(agentCmd)
	return root
}

func decodeEnvelope(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("decode envelope: %v\nbody=%q", err, raw)
	}
	return m
}

func agentResponse() amsvc.AgentDocument {
	return testAgentDoc("my-agent", "My Agent", "test", amsvc.AgentType{Type: "agent-api"}, amsvc.Internal)
}

func buildpackArgs() []string {
	return []string{
		"agent", "create", "my-agent",
		"--project", "triage",
		"--display-name", "My Agent",
		"--subtype", "chat-api",
		"--repo-url", "https://github.com/example/repo",
		"--repo-branch", "main",
		"--repo-path", "/",
		"--build-type", "buildpack",
		"--language", "go",
		"--language-version", "1.22",
		"--run-command", "go run .",
	}
}

func dockerArgs() []string {
	return []string{
		"agent", "create", "my-agent",
		"--project", "triage",
		"--display-name", "My Agent",
		"--subtype", "chat-api",
		"--repo-url", "https://github.com/example/repo",
		"--repo-branch", "main",
		"--repo-path", "/",
		"--build-type", "docker",
		"--dockerfile", "Dockerfile",
	}
}

// --- tests ---

func TestCreate_Buildpack_JSON(t *testing.T) {
	ios, out, _ := newTestIO(true)
	clientFn, captured, cleanup := newTestClient(t, 202, agentResponse())
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs(buildpackArgs())
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if captured.method != http.MethodPost {
		t.Errorf("method = %q, want POST", captured.method)
	}
	if !strings.HasSuffix(captured.path, "/agents") {
		t.Errorf("path = %q, want suffix /agents", captured.path)
	}

	var reqBody amsvc.AgentDocument
	if err := json.Unmarshal(captured.body, &reqBody); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if reqBody.Kind != amsvc.AgentDocumentKindAgent || reqBody.Metadata.Name != "my-agent" || cmdutil.ProjectOf(reqBody.Metadata.Annotations) != "triage" {
		t.Errorf("request envelope = %s/%s/%s", reqBody.Kind, reqBody.Metadata.Name, cmdutil.ProjectOf(reqBody.Metadata.Annotations))
	}
	if reqBody.Spec.AgentType.Type != "agent-api" {
		t.Errorf("request spec.agentType.type = %q, want agent-api (derived from internal provisioning)", reqBody.Spec.AgentType.Type)
	}

	env := decodeEnvelope(t, out.String())
	if env["org"] != "acme" || env["project"] != "triage" {
		t.Errorf("scope = org:%v project:%v", env["org"], env["project"])
	}
	data, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data key, got %v", env)
	}
	if meta, _ := data["metadata"].(map[string]any); meta["name"] != "my-agent" {
		t.Errorf("data.metadata.name = %v", data["metadata"])
	}
}

func TestCreate_Docker_JSON(t *testing.T) {
	ios, out, _ := newTestIO(true)
	clientFn, captured, cleanup := newTestClient(t, 202, agentResponse())
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs(dockerArgs())
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if captured.path != "/agents" {
		t.Errorf("path = %q, want /agents", captured.path)
	}

	env := decodeEnvelope(t, out.String())
	if _, ok := env["data"]; !ok {
		t.Error("missing data key in response")
	}
}

func TestCreate_TextMode(t *testing.T) {
	ios, _, errOut := newTestIO(false)
	clientFn, _, cleanup := newTestClient(t, 202, agentResponse())
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs(buildpackArgs())
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output := errOut.String()
	if !strings.Contains(output, "Created agent my-agent") {
		t.Errorf("output missing success line, got:\n%s", output)
	}
	if !strings.Contains(output, "agent-api") {
		t.Errorf("output missing type, got:\n%s", output)
	}
}

func TestCreate_ChatAPI_RequestBody(t *testing.T) {
	ios, _, _ := newTestIO(true)
	clientFn, captured, cleanup := newTestClient(t, 202, agentResponse())
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "chat-bot",
		"--project", "triage",
		"--display-name", "Chat Bot",
		"--subtype", "chat-api",
		"--repo-url", "https://github.com/example/repo",
		"--repo-branch", "main",
		"--repo-path", "/",
		"--build-type", "buildpack",
		"--language", "python",
		"--language-version", "3.12",
		"--run-command", "python main.py",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var reqBody struct {
		Spec map[string]any `json:"spec"`
	}
	if err := json.Unmarshal(captured.body, &reqBody); err != nil {
		t.Fatalf("decode request: %v", err)
	}

	at := reqBody.Spec["agentType"].(map[string]any)
	if at["type"] != "agent-api" {
		t.Errorf("agentType.type = %v, want agent-api (derived from internal provisioning)", at["type"])
	}
	if at["subType"] != "chat-api" {
		t.Errorf("agentType.subType = %v, want chat-api", at["subType"])
	}
}

func TestCreate_400Error(t *testing.T) {
	ios, out, _ := newTestIO(true)
	errBody := amsvc.ErrorResponse{
		Code:    "VALIDATION_ERROR",
		Message: "name already exists",
	}
	clientFn, _, cleanup := newTestClient(t, 400, errBody)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs(buildpackArgs())
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error")
	}

	env := decodeEnvelope(t, out.String())
	errMap := env["error"].(map[string]any)
	if errMap["code"] != "VALIDATION_ERROR" {
		t.Errorf("code = %v", errMap["code"])
	}
}

func TestCreate_409Conflict(t *testing.T) {
	ios, out, _ := newTestIO(true)
	errBody := amsvc.ErrorResponse{
		Code:    "CONFLICT",
		Message: "agent already exists",
	}
	clientFn, _, cleanup := newTestClient(t, 409, errBody)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs(buildpackArgs())
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error")
	}

	env := decodeEnvelope(t, out.String())
	errMap := env["error"].(map[string]any)
	if errMap["code"] != "CONFLICT" {
		t.Errorf("code = %v", errMap["code"])
	}
}

func TestCreate_500Error(t *testing.T) {
	ios, out, _ := newTestIO(true)
	errBody := amsvc.ErrorResponse{
		Code:    "INTERNAL_ERROR",
		Message: "something went wrong",
	}
	clientFn, _, cleanup := newTestClient(t, 500, errBody)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs(buildpackArgs())
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error")
	}

	env := decodeEnvelope(t, out.String())
	errMap := env["error"].(map[string]any)
	if errMap["code"] != "INTERNAL_ERROR" {
		t.Errorf("code = %v", errMap["code"])
	}
}

func TestCreate_ValidationError_JSON(t *testing.T) {
	ios, out, _ := newTestIO(true)
	cmd := testCreateCmd(t, ios, nil)
	cmd.SetArgs([]string{"agent", "create", "--project", "triage"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error")
	}

	env := decodeEnvelope(t, out.String())
	errMap := env["error"].(map[string]any)
	if errMap["code"] != clierr.InvalidFlag {
		t.Errorf("code = %v, want %s", errMap["code"], clierr.InvalidFlag)
	}
	additional := errMap["additionalData"].(map[string]any)
	details, ok := additional["details"].([]any)
	if !ok {
		t.Fatalf("details type = %T", additional["details"])
	}
	if len(details) < 3 {
		t.Errorf("expected at least 3 violations, got %d: %v", len(details), details)
	}
}

func TestCreate_ValidationError_Text(t *testing.T) {
	ios, _, errOut := newTestIO(false)
	cmd := testCreateCmd(t, ios, nil)
	cmd.SetArgs([]string{"agent", "create", "--project", "triage"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error")
	}

	output := errOut.String()
	if !strings.Contains(output, "invalid agent spec") {
		t.Errorf("output missing 'invalid agent spec', got:\n%s", output)
	}
	if !strings.Contains(output, "spec.name is required") {
		t.Errorf("output missing 'spec.name is required', got:\n%s", output)
	}
}

func TestCreate_UnknownProvisioning(t *testing.T) {
	ios, out, _ := newTestIO(true)
	cmd := testCreateCmd(t, ios, nil)
	cmd.SetArgs([]string{
		"agent", "create", "foo",
		"--project", "triage",
		"--display-name", "Foo",
		"--provisioning", "cloud",
	})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error")
	}

	env := decodeEnvelope(t, out.String())
	errMap := env["error"].(map[string]any)
	additional := errMap["additionalData"].(map[string]any)
	details := additional["details"].([]any)
	found := false
	for _, d := range details {
		if strings.Contains(d.(string), `"cloud"`) {
			found = true
		}
	}
	if !found {
		t.Errorf("expected violation mentioning 'cloud', got %v", details)
	}
}

func TestCreate_MissingName_BatchedError(t *testing.T) {
	ios, out, _ := newTestIO(true)
	cmd := testCreateCmd(t, ios, nil)
	cmd.SetArgs([]string{"agent", "create", "--project", "triage"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error")
	}

	env := decodeEnvelope(t, out.String())
	errMap := env["error"].(map[string]any)
	if errMap["code"] != clierr.InvalidFlag {
		t.Errorf("code = %v, want %s", errMap["code"], clierr.InvalidFlag)
	}
	additional := errMap["additionalData"].(map[string]any)
	details, ok := additional["details"].([]any)
	if !ok {
		t.Fatalf("details type = %T", additional["details"])
	}
	foundName := false
	foundDisplayName := false
	for _, d := range details {
		s := d.(string)
		if strings.Contains(s, "spec.name is required") {
			foundName = true
		}
		if strings.Contains(s, "spec.displayName is required") {
			foundDisplayName = true
		}
	}
	if !foundName {
		t.Errorf("expected 'spec.name is required' in details, got %v", details)
	}
	if !foundDisplayName {
		t.Errorf("expected 'spec.displayName is required' in details, got %v", details)
	}
}

func TestCreate_External_Text(t *testing.T) {
	ios, _, errOut := newTestIO(false)
	routes := map[string]routeResponse{
		"/observability/agents/testing/span-key": {
			Status: 200,
			Body: amsvc.TokenResponse{
				Token:     "tok-abc",
				ExpiresAt: 1700000000,
				IssuedAt:  1690000000,
				TokenType: "Bearer",
			},
		},
		"/agents": {
			Status: 202,
			Body:   testAgentDoc("testing", "Testing", "dssdf", amsvc.AgentType{Type: "external-agent-api"}, amsvc.External),
		},
	}
	clientFn, captured, cleanup := newTestRouter(t, routes)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing",
		"--project", "triage",
		"--display-name", "Testing",
		"--description", "dssdf",
		"--provisioning", "external",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	createReq, ok := captured["/agents"]
	if !ok {
		t.Fatal("no create request captured")
	}
	var body map[string]any
	if err := json.Unmarshal(createReq.body, &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	spec := body["spec"].(map[string]any)
	prov := spec["provisioning"].(map[string]any)
	if prov["type"] != "external" {
		t.Errorf("provisioning.type = %v, want external", prov["type"])
	}
	if _, ok := prov["repository"]; ok {
		t.Errorf("provisioning.repository should be absent, got %v", prov["repository"])
	}
	for _, k := range []string{"build", "inputInterface", "configurations"} {
		if _, ok := spec[k]; ok {
			t.Errorf("spec.%s should be absent for external, got %v", k, spec[k])
		}
	}

	if _, ok := captured["/observability/agents/testing/span-key"]; !ok {
		t.Error("no span key request captured")
	}

	out := errOut.String()
	for _, sub := range []string{
		"Created agent testing",
		"Provisioning: external",
		"Agent API key (shown once)",
		"tok-abc",
	} {
		if !strings.Contains(out, sub) {
			t.Errorf("output missing %q\n---\n%s", sub, out)
		}
	}
}

func TestCreate_External_JSON(t *testing.T) {
	ios, out, _ := newTestIO(true)
	routes := map[string]routeResponse{
		"/observability/agents/testing/span-key": {
			Status: 200,
			Body:   amsvc.TokenResponse{Token: "tok-abc", ExpiresAt: 1700000000, IssuedAt: 1690000000, TokenType: "Bearer"},
		},
		"/agents": {
			Status: 202,
			Body:   testAgentDoc("testing", "Testing", "", amsvc.AgentType{Type: "external-agent-api"}, amsvc.External),
		},
	}
	clientFn, _, cleanup := newTestRouter(t, routes)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing",
		"--project", "triage",
		"--display-name", "Testing",
		"--provisioning", "external",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	env := decodeEnvelope(t, out.String())
	data, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data: %v", env)
	}
	if data["token"] != "tok-abc" {
		t.Errorf("data.token = %v, want tok-abc", data["token"])
	}
}

// External agent creation asks for the span key without an environment.
func TestCreate_External_TokenWithoutEnvironment(t *testing.T) {
	ios, _, _ := newTestIO(false)
	routes := map[string]routeResponse{
		"/observability/agents/testing/span-key": {
			Status: 200,
			Body:   amsvc.TokenResponse{Token: "tok-abc", ExpiresAt: 1700000000, IssuedAt: 1690000000, TokenType: "Bearer"},
		},
		"/agents": {
			Status: 202,
			Body:   testAgentDoc("testing", "Testing", "", amsvc.AgentType{Type: "external-agent-api"}, amsvc.External),
		},
	}
	clientFn, captured, cleanup := newTestRouter(t, routes)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing",
		"--project", "triage",
		"--display-name", "Testing",
		"--provisioning", "external",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	tokenReq, ok := captured["/observability/agents/testing/span-key"]
	if !ok {
		t.Fatal("no span key request captured")
	}
	if got := tokenReq.query; got != "project=triage" {
		t.Errorf("span key request query = %q, want project=triage only", got)
	}
}

// Agent creation succeeds server-side; the observability data plane doesn't
// answer. The CLI must exit 0 with a warning so the user does not retry into
// a 409.
func TestCreate_External_TokenFailure_WarnsAndSucceeds(t *testing.T) {
	ios, out, errOut := newTestIO(true)
	routes := map[string]routeResponse{
		"/observability/agents/testing/span-key": {
			Status: 503,
			Body:   amsvc.ObservabilityErrorResponse{Error: "unavailable", Message: "the observability data plane didn't answer"},
		},
		"/agents": {
			Status: 202,
			Body:   testAgentDoc("testing", "Testing", "", amsvc.AgentType{Type: "external-agent-api"}, amsvc.External),
		},
	}
	clientFn, _, cleanup := newTestRouter(t, routes)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing",
		"--project", "triage",
		"--display-name", "Testing",
		"--provisioning", "external",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected nil error (post-create failure is a warning), got %v", err)
	}

	if !strings.Contains(errOut.String(), "warning:") {
		t.Errorf("stderr missing warning prefix: %q", errOut.String())
	}

	env := decodeEnvelope(t, out.String())
	data, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data envelope: %v", env)
	}
	agent, ok := data["agent"].(map[string]any)
	if !ok {
		t.Fatalf("data.agent missing or wrong shape (success and failure envelopes must share the .data.agent selector): %v", data)
	}
	if meta, _ := agent["metadata"].(map[string]any); meta["name"] != "testing" {
		t.Errorf("data.agent.metadata.name = %v, want testing", agent["metadata"])
	}
	if _, hasToken := data["token"]; hasToken {
		t.Errorf("data.token should be absent on failure fallback: %v", data["token"])
	}
}

func TestCreate_External_TokenFailure_TextMode(t *testing.T) {
	ios, _, errOut := newTestIO(false)
	routes := map[string]routeResponse{
		"/observability/agents/testing/span-key": {
			Status: 503,
			Body:   amsvc.ObservabilityErrorResponse{Error: "unavailable", Message: "the observability data plane didn't answer"},
		},
		"/agents": {
			Status: 202,
			Body:   testAgentDoc("testing", "Testing", "", amsvc.AgentType{Type: "external-agent-api"}, amsvc.External),
		},
	}
	clientFn, _, cleanup := newTestRouter(t, routes)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing",
		"--project", "triage",
		"--display-name", "Testing",
		"--provisioning", "external",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected nil error (post-create failure is a warning), got %v", err)
	}

	stderr := errOut.String()
	if !strings.Contains(stderr, "Created agent testing") {
		t.Errorf("stderr missing success line: %q", stderr)
	}
	if !strings.Contains(stderr, "warning:") {
		t.Errorf("stderr missing warning prefix: %q", stderr)
	}
	if strings.Contains(stderr, "Agent API key") {
		t.Errorf("stderr should not show a key when none came: %q", stderr)
	}
	for _, sub := range []string{"didn't answer", "/api/v1/observability/agents/testing/span-key?project=triage"} {
		if !strings.Contains(stderr, sub) {
			t.Errorf("stderr missing %q: %q", sub, stderr)
		}
	}
}

// When the data plane doesn't answer, create waits 5 seconds for the key, then
// warns and says how to get one later.
func TestCreate_External_SpanKeyWaitIsCapped(t *testing.T) {
	ios, _, errOut := newTestIO(false)
	routes := map[string]routeResponse{
		"/observability/agents/testing/span-key": {Block: true},
		"/agents": {
			Status: 202,
			Body:   testAgentDoc("testing", "Testing", "", amsvc.AgentType{Type: "external-agent-api"}, amsvc.External),
		},
	}
	clientFn, _, cleanup := newTestRouter(t, routes)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing",
		"--project", "triage",
		"--display-name", "Testing",
		"--provisioning", "external",
	})
	start := time.Now()
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected nil error (post-create failure is a warning), got %v", err)
	}
	if took := time.Since(start); took < spanKeyWait || took > spanKeyWait+2*time.Second {
		t.Errorf("create took %v, want about %v", took, spanKeyWait)
	}
	if spanKeyWait != 5*time.Second {
		t.Errorf("the span key wait is %v, want 5s", spanKeyWait)
	}
	stderr := errOut.String()
	for _, sub := range []string{"warning:", "didn't answer within 5 seconds", "/api/v1/observability/agents/testing/span-key?project=triage"} {
		if !strings.Contains(stderr, sub) {
			t.Errorf("stderr missing %q: %q", sub, stderr)
		}
	}
}

// With the observability module off the agent is created without a key, and
// that is no warning.
func TestCreate_External_ObservabilityOff(t *testing.T) {
	ios, _, errOut := newTestIO(false)
	routes := map[string]routeResponse{
		"/observability/agents/testing/span-key": {
			Status: 501,
			Body:   amsvc.ModuleDisabled{Code: amsvc.ModuleDisabledResponseCodeModuleDisabled, Message: "the observability module is off", Module: "observability"},
		},
		"/agents": {
			Status: 202,
			Body:   testAgentDoc("testing", "Testing", "", amsvc.AgentType{Type: "external-agent-api"}, amsvc.External),
		},
	}
	clientFn, _, cleanup := newTestRouter(t, routes)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing",
		"--project", "triage",
		"--display-name", "Testing",
		"--provisioning", "external",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected nil error with observability off, got %v", err)
	}
	stderr := errOut.String()
	if !strings.Contains(stderr, "Observability is off") || strings.Contains(stderr, "warning:") {
		t.Errorf("stderr: %q", stderr)
	}
}

func externalA2AAgentRoutes() map[string]routeResponse {
	return map[string]routeResponse{
		"/observability/agents/testing/span-key": {
			Status: 200,
			Body:   amsvc.TokenResponse{Token: "tok-abc", ExpiresAt: 1700000000, IssuedAt: 1690000000, TokenType: "Bearer"},
		},
		"/agents": {
			Status: 202,
			Body:   testAgentDoc("testing", "Testing", "", amsvc.AgentType{Type: "external-agent-api"}, amsvc.External),
		},
	}
}

const testCardURL = "https://a.example/.well-known/agent-card.json"

// An external agent is created without a subtype; --card-url alone makes it an A2A agent.
func TestCreate_External_SendsNoSubtype(t *testing.T) {
	ios, _, _ := newTestIO(false)
	clientFn, captured, cleanup := newTestRouter(t, externalA2AAgentRoutes())
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing", "--project", "triage", "--display-name", "Testing",
		"--provisioning", "external",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var body struct {
		Spec struct {
			AgentType map[string]any `json:"agentType"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(captured["/agents"].body, &body); err != nil {
		t.Fatal(err)
	}
	if _, has := body.Spec.AgentType["subType"]; has {
		t.Errorf("agentType = %v, want no subType", body.Spec.AgentType)
	}
}

func TestCreate_External_CardURL_JSON(t *testing.T) {
	ios, out, _ := newTestIO(true)
	routes := externalA2AAgentRoutes()
	routes["/agents/testing/agent-card/source"] = routeResponse{Status: 202, Body: map[string]string{}}
	routes["/agents/testing/a2a-proxy"] = routeResponse{Status: 404, Body: amsvc.ErrorResponse{Code: "NOT_FOUND", Message: "none"}}
	clientFn, captured, cleanup := newTestRouter(t, routes)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing", "--project", "triage", "--display-name", "Testing",
		"--provisioning", "external", "--card-url", testCardURL, "--json",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	src := captured["/agents/testing/agent-card/source"]
	if src == nil {
		t.Fatal("card source was not set")
	}
	if want := `{"url":"` + testCardURL + `"}`; strings.TrimSpace(string(src.body)) != want {
		t.Errorf("source body = %s, want %s", src.body, want)
	}
	data := decodeEnvelope(t, out.String())["data"].(map[string]any)
	card, _ := data["card"].(map[string]any)
	if card["url"] != testCardURL || card["routing"] != "direct" {
		t.Errorf("data.card = %v", data["card"])
	}
}

func cardFailureRoutes() map[string]routeResponse {
	routes := externalA2AAgentRoutes()
	routes["/agents/testing/agent-card/source"] = routeResponse{
		Status: 400,
		Body:   map[string]string{"message": "invalid URL: url host must be publicly reachable"},
	}
	return routes
}

func TestCreate_External_CardURLFailure_JSON(t *testing.T) {
	ios, out, _ := newTestIO(true)
	clientFn, _, cleanup := newTestRouter(t, cardFailureRoutes())
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing", "--project", "triage", "--display-name", "Testing",
		"--provisioning", "external", "--card-url", testCardURL, "--json",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	data := decodeEnvelope(t, out.String())["data"].(map[string]any)
	card, _ := data["card"].(map[string]any)
	if msg, _ := card["error"].(string); !strings.Contains(msg, "publicly reachable") {
		t.Errorf("data.card.error = %v", card["error"])
	}
	if data["token"] != "tok-abc" {
		t.Errorf("data.token = %v, want tok-abc", data["token"])
	}
}

func TestCreate_External_CardURLFailure_Text(t *testing.T) {
	ios, _, errOut := newTestIO(false)
	clientFn, _, cleanup := newTestRouter(t, cardFailureRoutes())
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing", "--project", "triage", "--display-name", "Testing",
		"--provisioning", "external", "--card-url", testCardURL,
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	stderr := errOut.String()
	for _, want := range []string{"warning: agent created but card setup failed", "amctl agent card update testing --url '" + testCardURL + "'"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q: %q", want, stderr)
		}
	}
}

func TestCreate_FileMode_RejectsCardURL(t *testing.T) {
	ios, _, _ := newTestIO(true)
	cmd := testCreateCmd(t, ios, nil)
	cmd.SetArgs([]string{"agent", "create", "-f", "x.yaml", "--project", "triage", "--card-url", testCardURL})
	details := mustFlagDetails(t, cmd.Execute())
	assertContains(t, details, "--card-url is not allowed with --file")
}

func TestCreate_External_CardURL_TokenFailure_JSON(t *testing.T) {
	ios, out, _ := newTestIO(true)
	routes := externalA2AAgentRoutes()
	routes["/observability/agents/testing/span-key"] = routeResponse{Status: 500, Body: amsvc.ErrorResponse{Code: "INTERNAL", Message: "boom"}}
	routes["/agents/testing/agent-card/source"] = routeResponse{Status: 202, Body: map[string]string{}}
	routes["/agents/testing/a2a-proxy"] = routeResponse{Status: 404, Body: amsvc.ErrorResponse{Code: "NOT_FOUND", Message: "none"}}
	clientFn, _, cleanup := newTestRouter(t, routes)
	defer cleanup()

	cmd := testCreateCmd(t, ios, clientFn)
	cmd.SetArgs([]string{
		"agent", "create", "testing", "--project", "triage", "--display-name", "Testing",
		"--provisioning", "external", "--card-url", testCardURL, "--json",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	data := decodeEnvelope(t, out.String())["data"].(map[string]any)
	if data["agent"] == nil {
		t.Errorf("data.agent missing: %v", data)
	}
	card, _ := data["card"].(map[string]any)
	if card["routing"] != "direct" {
		t.Errorf("data.card.routing = %v, want direct", card["routing"])
	}
}

func testAgentDoc(name, displayName, description string, agentType amsvc.AgentType, provisioning amsvc.ProvisioningType) amsvc.AgentDocument {
	created := time.Date(2026, 5, 7, 12, 0, 0, 0, time.UTC)
	doc := amsvc.AgentDocument{
		ApiVersion: amsvc.AgentDocumentApiVersionAiControlPlaneChoreolabsComv1,
		Kind:       amsvc.AgentDocumentKindAgent,
		Metadata:   amsvc.DocumentMetadata{Name: name, Annotations: cmdutil.ProjectAnnotations("triage"), CreationTimestamp: &created},
		Spec: amsvc.AgentSpec{
			DisplayName:  displayName,
			AgentType:    agentType,
			Provisioning: amsvc.AgentProvisioning{Type: amsvc.AgentProvisioningKind(provisioning)},
		},
	}
	if description != "" {
		doc.Spec.Description = &description
	}
	return doc
}

// spanKeyError keeps the observability module's reason and status.
func TestSpanKeyError(t *testing.T) {
	body := &amsvc.ObservabilityErrorResponse{Error: "e", Message: "why"}
	for _, tc := range []struct {
		status int
		resp   amsvc.CreateSpanKeyResp
		code   string
		msg    string
	}{
		{400, amsvc.CreateSpanKeyResp{JSON400: body}, clierr.Validation, "why"},
		{404, amsvc.CreateSpanKeyResp{JSON404: body}, clierr.NotFound, "why"},
		{429, amsvc.CreateSpanKeyResp{JSON429: body}, clierr.ServerError, "why"},
		{503, amsvc.CreateSpanKeyResp{JSON503: body}, clierr.ServerError, "why"},
		{501, amsvc.CreateSpanKeyResp{}, clierr.FeatureUnavailable, "not on"},
		{500, amsvc.CreateSpanKeyResp{}, clierr.ServerInvalid, "no JSON body"},
	} {
		tc.resp.HTTPResponse = &http.Response{StatusCode: tc.status}
		var got clierr.CLIError
		if !errors.As(spanKeyError(&tc.resp), &got) {
			t.Fatalf("%d: not a CLIError", tc.status)
		}
		if got.Status != tc.status || got.Code != tc.code || !strings.Contains(got.Message, tc.msg) {
			t.Errorf("%d: got %+v, want code %s and a message with %q", tc.status, got, tc.code, tc.msg)
		}
	}
}
