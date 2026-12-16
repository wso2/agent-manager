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

package apply

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	applypkg "github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/kinds"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// stub is one canned response.
type stub struct {
	status int
	body   any
}

// fakeAPI records every request and answers from a route table; unrouted
// requests get a 500 so a stray call fails loudly.
type fakeAPI struct {
	mu     sync.Mutex
	routes map[string]stub
	calls  []string
	bodies map[string]string
}

func newAPI(t *testing.T, routes map[string]stub) (func(context.Context) (*amsvc.ClientWithResponses, error), *fakeAPI) {
	t.Helper()
	f := &fakeAPI{routes: routes, bodies: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, key)
		f.bodies[key] = string(raw)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		projectScoped := strings.HasPrefix(r.URL.Path, "/agents") || strings.HasPrefix(r.URL.Path, "/a2a-proxies")
		if projectScoped && r.Method != http.MethodPost && r.URL.Query().Get("project") != "triage" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "NO_PROJECT", "message": "missing project"})
			return
		}
		if !projectScoped && r.URL.Query().Has("project") {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "UNEXPECTED_PROJECT", "message": "org-level route sent a project: " + key})
			return
		}
		st, ok := f.routes[key]
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "NOT_STUBBED", "message": key})
			return
		}
		w.WriteHeader(st.status)
		if st.body != nil {
			_ = json.NewEncoder(w).Encode(st.body)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return func(context.Context) (*amsvc.ClientWithResponses, error) { return c, nil }, f
}

func (f *fakeAPI) writes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if !strings.HasPrefix(c, "GET ") {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeAPI) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

var notFound = stub{status: 404, body: map[string]any{"code": "NOT_FOUND", "message": "none"}}

func emptyList() stub {
	return stub{status: 200, body: map[string]any{"count": 0, "list": []any{}, "pagination": map[string]any{"count": 0, "limit": 100, "offset": 0, "total": 0}}}
}

// nothingExists is the server state for triage-bot when nothing was applied.
func nothingExists() map[string]stub {
	return map[string]stub{
		"GET /agents/triage-bot":               notFound,
		"GET /agents/triage-bot/agent-card":    notFound,
		"GET /a2a-proxies/triage-bot":          notFound,
		"GET /agents/triage-bot/model-configs": emptyList(),
	}
}

func testOpts(t *testing.T, client func(context.Context) (*amsvc.ClientWithResponses, error), files ...string) (*ApplyOptions, *iostreams.IOStreams, func() string, func() string) {
	t.Helper()
	ios, _, out, errOut := iostreams.Test()
	return &ApplyOptions{
		IO:           ios,
		Client:       client,
		ResolveScope: func(*cobra.Command, bool, bool) (string, string, error) { return "acme", "triage", nil },
		MakeScope:    func(org, proj string) render.Scope { return render.Scope{Instance: "test", Org: org, Project: proj} },
		Scope:        render.Scope{Instance: "test", Org: "acme", Project: "triage"},
		Env:          func(string) (string, bool) { return "", false },
		Files:        files,
		WaitTimeout:  time.Second,
	}, ios, out.String, errOut.String
}

const fixture = "testdata/triage-bot"

func TestApplyDryRunTable(t *testing.T) {
	client, api := newAPI(t, nothingExists())
	opts, _, out, _ := testOpts(t, client, fixture)
	opts.DryRun = true
	if err := runApply(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runApply: %v", err)
	}
	if w := api.writes(); len(w) != 0 {
		t.Fatalf("dry run wrote: %v", w)
	}
	// Expand turns the one Agent document into the Agent, its A2A, its model
	// config and the model config Set (which prunes configs the file drops).
	// The Set removes nothing here, so it has no row.
	want := [][]string{
		{"Agent", "triage-bot", "triage", "created", "(dry", "run)"},
		{"AgentA2A", "triage-bot", "triage", "created", "(dry", "run)"},
		{"AgentModelConfig", "primary-llm", "triage", "created", "(dry", "run)"},
	}
	lines := strings.Split(strings.TrimSpace(out()), "\n")
	if len(lines) != len(want) {
		t.Fatalf("rows = %d, want %d:\n%s", len(lines), len(want), out())
	}
	for i, w := range want {
		if f := strings.Fields(lines[i]); strings.Join(f, " ") != strings.Join(w, " ") {
			t.Errorf("row %d = %q, want %v", i, lines[i], w)
		}
	}
}

func TestApplyDryRunJSONKeepsPlainActions(t *testing.T) {
	client, _ := newAPI(t, nothingExists())
	opts, ios, out, _ := testOpts(t, client, fixture)
	opts.DryRun = true
	ios.JSON = true
	if err := runApply(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runApply: %v", err)
	}
	var env struct {
		Data struct {
			DryRun bool `json:"dryRun"`
			Rows   []struct {
				Action string `json:"action"`
			} `json:"rows"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out()), &env); err != nil {
		t.Fatalf("json: %v %q", err, out())
	}
	if !env.Data.DryRun || len(env.Data.Rows) == 0 {
		t.Fatalf("data = %+v", env.Data)
	}
	for _, r := range env.Data.Rows {
		if r.Action != "created" {
			t.Errorf("action = %q, want plain \"created\"", r.Action)
		}
	}
}

func TestActionTextMarksDryRunButNotFailure(t *testing.T) {
	if got := actionText(applypkg.Unchanged, true); got != "unchanged (dry run)" {
		t.Errorf("got %q", got)
	}
	if got := actionText(applypkg.Failed, true); got != "failed" {
		t.Errorf("got %q", got)
	}
	if got := actionText(applypkg.Created, false); got != "created" {
		t.Errorf("got %q", got)
	}
}

func TestApplyReportsIgnoredProjectFlag(t *testing.T) {
	client, _ := newAPI(t, nothingExists())
	opts, ios, out, _ := testOpts(t, client, fixture)
	opts.DryRun = true
	opts.ProjectFlag = "staging"
	ios.JSON = true
	if err := runApply(context.Background(), opts, "staging"); err != nil {
		t.Fatalf("runApply: %v", err)
	}
	var env struct {
		Data struct {
			Rows []struct {
				Kind, Project, Detail string
			} `json:"rows"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out()), &env); err != nil {
		t.Fatal(err)
	}
	r := env.Data.Rows[0]
	if r.Kind != "Agent" || r.Project != "triage" || r.Detail != `project "triage" from the annotation; --project "staging" ignored` {
		t.Fatalf("row = %+v", r)
	}
}

func createRoutes() map[string]stub {
	r := nothingExists()
	r["POST /agents"] = stub{status: 202, body: map[string]any{}}
	r["PUT /agents/triage-bot/agent-card/source"] = stub{status: 202}
	r["POST /agents/triage-bot/model-configs"] = stub{status: 201, body: map[string]any{
		"apiVersion": applypkg.APIVersion, "kind": "AgentModelConfig",
		"metadata": map[string]any{"name": "primary-llm", "uid": "11111111-1111-1111-1111-111111111111"},
		"spec":     map[string]any{"providerName": "openai"},
		"status":   map[string]any{"authInfo": map[string]any{"type": "api-key", "in": "header", "name": "X-Key", "value": "s3cret-key"}},
	}}
	return r
}

func TestApplyJSON(t *testing.T) {
	client, _ := newAPI(t, createRoutes())
	opts, ios, out, _ := testOpts(t, client, fixture)
	ios.JSON = true
	ios.SetTerminal(false, true, false)
	if err := runApply(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runApply: %v", err)
	}
	var env struct {
		Org  string `json:"org"`
		Data struct {
			Rows []struct {
				Kind   string `json:"kind"`
				Action string `json:"action"`
			} `json:"rows"`
			Keys []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"keys"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out()), &env); err != nil {
		t.Fatalf("output is not one JSON envelope: %v\n%s", err, out())
	}
	if len(env.Data.Rows) == 0 || env.Data.Rows[0].Action != "created" {
		t.Fatalf("rows = %+v", env.Data.Rows)
	}
	if len(env.Data.Keys) != 1 || env.Data.Keys[0].Name != "primary-llm" || env.Data.Keys[0].Value != "s3cret-key" {
		t.Fatalf("keys = %+v", env.Data.Keys)
	}
	if strings.Count(out(), "s3cret-key") != 1 {
		t.Error("the key must appear exactly once, in keys")
	}
}

func TestApplyTextKeysBlock(t *testing.T) {
	client, _ := newAPI(t, createRoutes())
	opts, ios, out, errOut := testOpts(t, client, fixture)
	ios.SetTerminal(false, true, false)
	if err := runApply(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runApply: %v", err)
	}
	if strings.Count(out(), "s3cret-key") != 1 || !strings.Contains(errOut(), "only once") {
		t.Errorf("out=%q err=%q", out(), errOut())
	}
	rows := strings.Split(out(), "\n")[0]
	if strings.Contains(rows, "s3cret-key") {
		t.Error("key leaked into a row")
	}
}

// In CI stdout is a log: a new key must not be printed there unless asked.
func TestApplyWithholdsKeysWithoutTerminal(t *testing.T) {
	client, _ := newAPI(t, createRoutes())
	opts, _, out, errOut := testOpts(t, client, fixture)
	if err := runApply(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runApply: %v", err)
	}
	if strings.Contains(out()+errOut(), "s3cret-key") {
		t.Fatalf("key printed: out=%q err=%q", out(), errOut())
	}
	want := "1 API key was created but not shown because output is not a terminal; use --keys-file to save it"
	if !strings.Contains(errOut(), want) {
		t.Errorf("err = %q, want %q", errOut(), want)
	}
}

func TestApplyJSONWithholdsKeysWithoutTerminal(t *testing.T) {
	client, _ := newAPI(t, createRoutes())
	opts, ios, out, errOut := testOpts(t, client, fixture)
	ios.JSON = true
	if err := runApply(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runApply: %v", err)
	}
	if strings.Contains(out()+errOut(), "s3cret-key") {
		t.Fatalf("key printed: out=%q err=%q", out(), errOut())
	}
	var env struct {
		Data struct {
			Keys []map[string]any `json:"keys"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out()), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Data.Keys) != 1 || env.Data.Keys[0]["withheld"] != true || env.Data.Keys[0]["name"] != "primary-llm" {
		t.Fatalf("keys = %+v", env.Data.Keys)
	}
	if _, ok := env.Data.Keys[0]["value"]; ok {
		t.Error("withheld key has a value field")
	}
	if !strings.Contains(errOut(), "--keys-file") {
		t.Errorf("no warning: %q", errOut())
	}
}

func TestApplyKeysFile(t *testing.T) {
	for _, jsonMode := range []bool{false, true} {
		client, _ := newAPI(t, createRoutes())
		opts, ios, out, errOut := testOpts(t, client, fixture)
		ios.JSON = jsonMode
		ios.SetTerminal(false, true, false) // a file is used even on a terminal
		path := filepath.Join(t.TempDir(), "keys.json")
		if err := os.WriteFile(path, []byte("old contents that are longer than the new ones will be, surely, by a lot of bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
		opts.KeysFile = path
		if err := runApply(context.Background(), opts, "triage"); err != nil {
			t.Fatalf("runApply: %v", err)
		}
		if strings.Contains(out()+errOut(), "s3cret-key") {
			t.Fatalf("key printed: out=%q err=%q", out(), errOut())
		}
		if !strings.Contains(errOut(), "1 API key written to "+path) {
			t.Errorf("err = %q", errOut())
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, %v", info, err)
		}
		b, _ := os.ReadFile(path)
		var keys []map[string]string
		if err := json.Unmarshal(b, &keys); err != nil {
			t.Fatalf("keys file %q: %v", b, err)
		}
		if len(keys) != 1 || keys[0]["value"] != "s3cret-key" || keys[0]["name"] != "primary-llm" || keys[0]["owner"] != "triage-bot" || keys[0]["kind"] == "" {
			t.Fatalf("keys = %+v", keys)
		}
	}
}

func TestApplyKeysFileIsDirectory(t *testing.T) {
	client, api := newAPI(t, createRoutes())
	opts, _, _, _ := testOpts(t, client, fixture)
	opts.KeysFile = t.TempDir()
	err := runApply(context.Background(), opts, "triage")
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Validation || api.total() != 0 {
		t.Fatalf("err = %v, requests = %d", err, api.total())
	}
}

// A destination that cannot be written is refused before any request, since
// a key the server returns is shown once and a retry would not return it.
func TestApplyKeysFileWriteFails(t *testing.T) {
	base := t.TempDir()
	notDir := filepath.Join(base, "plain")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	readOnly := filepath.Join(base, "ro")
	if err := os.Mkdir(readOnly, 0o500); err != nil {
		t.Fatal(err)
	}
	paths := []string{
		filepath.Join(base, "missing-dir", "keys.json"),
		filepath.Join(notDir, "keys.json"),
	}
	if os.Getuid() != 0 { // root writes through 0500
		paths = append(paths, filepath.Join(readOnly, "keys.json"))
	}
	for _, path := range paths {
		client, api := newAPI(t, createRoutes())
		opts, _, _, _ := testOpts(t, client, fixture)
		opts.KeysFile = path
		err := runApply(context.Background(), opts, "triage")
		var ce clierr.CLIError
		if !errors.As(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(ce.Message, "--keys-file") {
			t.Errorf("%s: err = %v", path, err)
		}
		if api.total() != 0 {
			t.Errorf("%s: %d requests sent before the keys file was refused", path, api.total())
		}
	}
	entries, _ := os.ReadDir(readOnly)
	if len(entries) != 0 {
		t.Errorf("the check left files behind: %v", entries)
	}
}

// When the write itself fails after keys were created, the key is still not
// printed and the error says it was not saved.
func TestWithholdKeysWriteFails(t *testing.T) {
	ios, _, out, errOut := iostreams.Test()
	keys := []applypkg.KeyOut{{Kind: "AgentModelConfig", Owner: "triage-bot", Name: "primary-llm", Value: "s3cret-key"}}
	withheld, err := withholdKeys(ios, keys, filepath.Join(t.TempDir(), "missing-dir", "keys.json"))
	if !withheld || err == nil || !strings.Contains(err.Error(), "created but not saved") {
		t.Fatalf("withheld = %v, err = %v", withheld, err)
	}
	if strings.Contains(out.String()+errOut.String()+err.Error(), "s3cret-key") {
		t.Fatal("key printed")
	}
}

// A failed replacement leaves the earlier keys file as it was, and no
// temporary file behind.
func TestWriteKeysFileKeepsOldFileOnFailure(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes through 0500")
	}
	dir := filepath.Join(t.TempDir(), "keys")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "keys.json")
	if err := os.WriteFile(path, []byte("earlier keys"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := writeKeysFile(path, []applypkg.KeyOut{{Name: "k", Value: "v"}}); err == nil {
		t.Fatal("expected an error")
	}
	if b, _ := os.ReadFile(path); string(b) != "earlier keys" {
		t.Errorf("keys file = %q", b)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("entries = %v", entries)
	}
}

// A rename that fails (here the destination is a folder) removes the
// temporary file.
func TestWriteKeysFileRenameFails(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "keys.json")
	if err := os.MkdirAll(filepath.Join(dest, "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeKeysFile(dest, []applypkg.KeyOut{{Name: "k", Value: "v"}}); err == nil {
		t.Fatal("expected an error")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("entries = %v", entries)
	}
}

// The new file replaces the old one whole, with mode 0600 even when the old
// one was wider, and no temporary file is left.
func TestWriteKeysFileReplaces(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keys.json")
	if err := os.WriteFile(path, []byte("old contents"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeKeysFile(path, []applypkg.KeyOut{{Name: "k", Value: "v"}}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v", info, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("entries = %v", entries)
	}
}

// A destination name near the filesystem's 255-byte limit still saves: the
// temporary file uses a fixed short prefix, not the destination's name.
func TestWriteKeysFileLongName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, strings.Repeat("k", 245)+".json")
	if err := writeKeysFile(path, []applypkg.KeyOut{{Name: "k", Value: "v"}}); err != nil {
		t.Fatalf("writeKeysFile: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

// A run that creates no key leaves an earlier keys file alone.
func TestApplyKeysFileUntouchedWithoutKeys(t *testing.T) {
	client, _ := newAPI(t, nothingExists())
	opts, _, _, errOut := testOpts(t, client, fixture)
	opts.DryRun = true
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(path, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.KeysFile = path
	if err := runApply(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runApply: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "kept" || strings.Contains(errOut(), "written") {
		t.Errorf("file = %q, err = %q", b, errOut())
	}
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agent.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const envAgent = `apiVersion: ai-control-plane.choreolabs.com/v1
kind: Agent
metadata:
  name: triage-bot
  annotations:
    ai-control-plane.choreolabs.com/project-id: triage
spec:
  displayName: Triage Bot
  provisioning:
    type: external
  agentType:
    type: agent-api
  a2a:
    cardUrl: https://agent.example.com/card.json
  a2aProxy:
    spec:
      upstream:
        auth:
          header: X-Agent-Key
          value: ${env:%s}
`

func TestApplyValidationStopsBeforeRequests(t *testing.T) {
	client, api := newAPI(t, nothingExists())
	opts, _, _, _ := testOpts(t, client, writeFile(t, strings.Replace(envAgent, "%s", "CHOREO_AM_MISSING", 1)))
	err := runApply(context.Background(), opts, "triage")
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Validation {
		t.Fatalf("err = %v, want VALIDATION", err)
	}
	if api.total() != 0 {
		t.Errorf("server saw %d requests", api.total())
	}
}

func TestApplyFailureExitsNonZero(t *testing.T) {
	routes := nothingExists()
	routes["POST /agents"] = stub{status: 400, body: map[string]any{"code": "BAD", "message": "bad agent"}}
	client, _ := newAPI(t, routes)
	opts, _, out, errOut := testOpts(t, client, fixture)
	err := runApply(context.Background(), opts, "triage")
	if err == nil {
		t.Fatal("want an error for a failed row")
	}
	if !strings.Contains(out(), "failed") || !strings.Contains(out(), "Agent") {
		t.Errorf("table not printed first: %q", out())
	}
	if !strings.Contains(errOut(), "bad agent") {
		t.Errorf("error not rendered: %q", errOut())
	}
	if !render.IsRendered(err) {
		t.Error("error must go through the render path")
	}
}

func TestApplyEnvFile(t *testing.T) {
	routes := createRoutes()
	routes["POST /a2a-proxies"] = stub{status: 201, body: map[string]any{"kind": "A2aProxy"}}
	routes["GET /agents/triage-bot/model-configs"] = emptyList()
	client, api := newAPI(t, routes)
	file := writeFile(t, strings.Replace(envAgent, "%s", "CHOREO_AM_KEY", 1))
	envFile := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(envFile, []byte("# c\nexport CHOREO_AM_KEY=\"upstream-secret-value\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, _, out, errOut := testOpts(t, client, file)
	opts.EnvFiles = []string{envFile}
	if err := runApply(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runApply: %v", err)
	}
	if !strings.Contains(api.bodies["POST /a2a-proxies"], "upstream-secret-value") {
		t.Errorf("proxy body = %q", api.bodies["POST /a2a-proxies"])
	}
	if strings.Contains(out(), "upstream-secret-value") || strings.Contains(errOut(), "upstream-secret-value") {
		t.Errorf("env value leaked: out=%q err=%q", out(), errOut())
	}
}

func TestApplyBadEnvFile(t *testing.T) {
	client, api := newAPI(t, nothingExists())
	opts, _, _, _ := testOpts(t, client, fixture)
	opts.EnvFiles = []string{filepath.Join(t.TempDir(), "missing.env")}
	if err := runApply(context.Background(), opts, "triage"); err == nil || api.total() != 0 {
		t.Fatalf("err = %v, requests = %d", err, api.total())
	}
}

func TestApplyEnvFilesConflict(t *testing.T) {
	client, api := newAPI(t, nothingExists())
	file := writeFile(t, strings.Replace(envAgent, "%s", "CHOREO_AM_KEY", 1))
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.env"), filepath.Join(dir, "b.env")
	if err := os.WriteFile(a, []byte("CHOREO_AM_KEY=one-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("CHOREO_AM_KEY=two-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, _, out, errOut := testOpts(t, client, file)
	opts.EnvFiles = []string{a, b}
	err := runApply(context.Background(), opts, "triage")
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Validation || api.total() != 0 {
		t.Fatalf("err = %v, requests = %d", err, api.total())
	}
	all := out() + errOut()
	if !strings.Contains(all, "CHOREO_AM_KEY") || strings.Contains(all, "one-value") || strings.Contains(all, "two-value") {
		t.Errorf("output = %q", all)
	}
}

func TestApplyEnvFileRepeatable(t *testing.T) {
	cmd := NewApplyCmd(testFactory(t))
	if err := cmd.ParseFlags([]string{"--env-file", "a.env", "--env-file", "b.env"}); err != nil {
		t.Fatal(err)
	}
	got, err := cmd.Flags().GetStringArray("env-file")
	if err != nil || len(got) != 2 || got[0] != "a.env" || got[1] != "b.env" {
		t.Fatalf("env-file = %v, %v", got, err)
	}
}

func TestApplyNoDocuments(t *testing.T) {
	client, api := newAPI(t, nil)
	opts, _, _, _ := testOpts(t, client, t.TempDir())
	err := runApply(context.Background(), opts, "triage")
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Validation || api.total() != 0 {
		t.Fatalf("err = %v, requests = %d", err, api.total())
	}
}

func TestApplyClientError(t *testing.T) {
	opts, _, _, _ := testOpts(t, func(context.Context) (*amsvc.ClientWithResponses, error) {
		return nil, errors.New("no login")
	}, fixture)
	if err := runApply(context.Background(), opts, "triage"); err == nil || !strings.Contains(err.Error(), "no login") {
		t.Fatalf("err = %v", err)
	}
}

func TestRegistryHandlesEveryExpandedKind(t *testing.T) {
	docs, err := applypkg.Read([]string{fixture})
	if err != nil {
		t.Fatal(err)
	}
	if err := applypkg.Resolve(docs, applypkg.ResolveOptions{DefaultProject: "triage"}); err != nil {
		t.Fatal(err)
	}
	docs, err = applypkg.Expand(docs)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := amsvc.NewClientWithResponses("http://127.0.0.1:0")
	reg := kinds.Registry(c)
	for _, d := range docs {
		if reg[d.Kind] == nil {
			t.Errorf("no handler for expanded kind %s", d.Kind)
		}
	}
}

func TestNewApplyCmdFlags(t *testing.T) {
	f := testFactory(t)
	cmd := NewApplyCmd(f)
	for _, f := range []string{"file", "project", "dry-run", "wait", "wait-timeout", "continue-on-error", "resend", "env-file", "keys-file"} {
		if cmd.Flags().Lookup(f) == nil {
			t.Errorf("missing --%s", f)
		}
	}
	if cmd.Flags().Lookup("wait-timeout").DefValue != "5m0s" {
		t.Errorf("wait-timeout default = %s", cmd.Flags().Lookup("wait-timeout").DefValue)
	}
	if cmd.Flags().ShorthandLookup("f") == nil {
		t.Error("missing -f")
	}
	del := NewDeleteCmd(f)
	for _, f := range []string{"file", "project", "yes"} {
		if del.Flags().Lookup(f) == nil {
			t.Errorf("delete missing --%s", f)
		}
	}
	// Destructive commands take --yes only, as in the Choreo shell.
	if del.Flags().ShorthandLookup("y") != nil {
		t.Error("delete must not have a -y shorthand")
	}
}

func testFactory(t *testing.T) *cmdutil.Factory {
	t.Helper()
	ios, _, _, _ := iostreams.Test()
	cfg := &config.Config{Path: filepath.Join(t.TempDir(), "config.yaml"), Instances: map[string]config.Instance{}}
	return cmdutil.NewFactory(cfg, ios)
}

func TestApplyFailureDoesNotEchoSecrets(t *testing.T) {
	const secret = "upstream-secret-value"
	for _, asJSON := range []bool{false, true} {
		routes := createRoutes()
		routes["POST /a2a-proxies"] = stub{status: 400, body: map[string]any{"code": "BAD", "message": "rejected header value " + secret}}
		routes["GET /agents/triage-bot/model-configs"] = emptyList()
		client, _ := newAPI(t, routes)
		file := writeFile(t, strings.Replace(envAgent, "%s", "CHOREO_AM_KEY", 1))
		opts, ios, out, errOut := testOpts(t, client, file)
		ios.JSON = asJSON
		opts.Env = func(n string) (string, bool) { return secret, n == "CHOREO_AM_KEY" }
		if err := runApply(context.Background(), opts, "triage"); err == nil {
			t.Fatal("want a failure")
		}
		if strings.Contains(out(), secret) || strings.Contains(errOut(), secret) {
			t.Fatalf("json=%v: secret leaked: out=%q err=%q", asJSON, out(), errOut())
		}
		if !strings.Contains(out()+errOut(), "rejected header value") {
			t.Fatalf("json=%v: the rest of the message must survive: out=%q err=%q", asJSON, out(), errOut())
		}
	}
}

func TestApplyJSONMarksFailure(t *testing.T) {
	routes := nothingExists()
	routes["POST /agents"] = stub{status: 400, body: map[string]any{"code": "BAD", "message": "bad agent"}}
	client, _ := newAPI(t, routes)
	opts, ios, out, _ := testOpts(t, client, fixture)
	ios.JSON = true
	_ = runApply(context.Background(), opts, "triage")
	var env struct {
		Data struct {
			Failed bool `json:"failed"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out()), &env); err != nil || !env.Data.Failed {
		t.Fatalf("data.failed missing: %v %q", err, out())
	}
}

func TestApplyFailureDoesNotEchoSecretsFromAnyHandler(t *testing.T) {
	const secret = "agent-desc-secret-9"
	body := strings.Replace(envAgent, "  displayName: Triage Bot\n", "  displayName: Triage Bot\n  description: ${env:CHOREO_AM_DESC}\n", 1)
	body = strings.Replace(body, "${env:%s}", "plain-upstream", 1)
	for _, asJSON := range []bool{false, true} {
		routes := nothingExists()
		routes["POST /agents"] = stub{status: 400, body: map[string]any{"code": "BAD", "message": "invalid description " + secret}}
		client, _ := newAPI(t, routes)
		opts, ios, out, errOut := testOpts(t, client, writeFile(t, body))
		ios.JSON = asJSON
		opts.Env = func(n string) (string, bool) { return secret, n == "CHOREO_AM_DESC" }
		if err := runApply(context.Background(), opts, "triage"); err == nil {
			t.Fatal("want a failure")
		}
		if strings.Contains(out(), secret) || strings.Contains(errOut(), secret) {
			t.Fatalf("json=%v: secret leaked: out=%q err=%q", asJSON, out(), errOut())
		}
		if !strings.Contains(out()+errOut(), "invalid description") {
			t.Fatalf("json=%v: message lost: out=%q err=%q", asJSON, out(), errOut())
		}
	}
}

const providerWithGatewayConfig = `apiVersion: ai-control-plane.choreolabs.com/v1
kind: LlmProvider
metadata:
  name: openai-main
spec:
  displayName: OpenAI main
  template: openai
  upstream:
    main:
      url: https://api.openai.com
      auth:
        type: api-key
        header: Authorization
        value: sk-test
  gatewayConfig:
    context: /openai
    gateways: [default]
`

func TestApplyProviderWithGatewayConfig(t *testing.T) {
	client, api := newAPI(t, map[string]stub{
		"GET /llm-providers/openai-main":                notFound,
		"POST /llm-providers":                           {status: 201, body: map[string]any{}},
		"GET /llm-providers/openai-main/gateway-config": notFound,
		"PUT /llm-providers/openai-main/gateway-config": {status: 200, body: map[string]any{"context": "/openai", "gateways": []any{"default"}}},
	})
	opts, _, _, _ := testOpts(t, client, writeFile(t, providerWithGatewayConfig))
	if err := runApply(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runApply: %v", err)
	}
	if got := strings.Join(api.writes(), ","); got != "POST /llm-providers,PUT /llm-providers/openai-main/gateway-config" {
		t.Fatalf("writes = %s", got)
	}
	if strings.Contains(api.bodies["POST /llm-providers"], "gatewayConfig") {
		t.Errorf("provider body carries gatewayConfig: %s", api.bodies["POST /llm-providers"])
	}
	put := api.bodies["PUT /llm-providers/openai-main/gateway-config"]
	if !strings.Contains(put, `"context":"/openai"`) || !strings.Contains(put, "default") {
		t.Errorf("gateway-config body = %s", put)
	}
}

func TestApplyRefusesSeparateGatewayConfigFile(t *testing.T) {
	client, api := newAPI(t, nil)
	opts, _, _, _ := testOpts(t, client, writeFile(t, "apiVersion: ai-control-plane.choreolabs.com/v1\nkind: LlmProviderGatewayConfig\nmetadata:\n  name: openai-main\nspec:\n  context: /x\n"))
	err := runApply(context.Background(), opts, "triage")
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(err.Error(), "spec.gatewayConfig") || api.total() != 0 {
		t.Fatalf("err = %v, requests = %d", err, api.total())
	}
}

const dupConfigAgent = `apiVersion: ai-control-plane.choreolabs.com/v1
kind: Agent
metadata:
  name: triage-bot
  annotations:
    ai-control-plane.choreolabs.com/project-id: triage
spec:
  displayName: Triage Bot
  provisioning:
    type: external
  agentType:
    type: external-agent-api
  modelConfigs:
    - metadata:
        name: ${env:CHOREO_AM_KEY}
      spec: {}
    - metadata:
        name: ${env:CHOREO_AM_KEY}
      spec: {}
`

func TestApplyPreparationErrorDoesNotEchoSecrets(t *testing.T) {
	const secret = "s3cret-name"
	for _, asJSON := range []bool{false, true} {
		client, api := newAPI(t, nothingExists())
		opts, ios, out, errOut := testOpts(t, client, writeFile(t, dupConfigAgent))
		ios.JSON = asJSON
		opts.Env = func(n string) (string, bool) { return secret, n == "CHOREO_AM_KEY" }
		err := runApply(context.Background(), opts, "triage")
		if err == nil {
			t.Fatal("want a duplicate error")
		}
		all := out() + errOut() + err.Error()
		if strings.Contains(all, secret) {
			t.Fatalf("json=%v: secret leaked: %q", asJSON, all)
		}
		if !strings.Contains(all, "duplicate") {
			t.Fatalf("json=%v: diagnostic lost: %q", asJSON, all)
		}
		if api.total() != 0 {
			t.Errorf("server saw %d requests", api.total())
		}
	}
}

func TestApplyFailureShowsServerReason(t *testing.T) {
	routes := nothingExists()
	routes["POST /agents"] = stub{status: 400, body: map[string]any{"code": "BAD", "message": "Bad request", "reason": "invalid URL: host could not be resolved"}}
	client, _ := newAPI(t, routes)
	opts, _, out, errOut := testOpts(t, client, fixture)
	if err := runApply(context.Background(), opts, "triage"); err == nil {
		t.Fatal("want a failure")
	}
	want := "Bad request: invalid URL: host could not be resolved"
	if !strings.Contains(out(), want) || !strings.Contains(errOut(), want) {
		t.Fatalf("out=%q err=%q", out(), errOut())
	}
}
