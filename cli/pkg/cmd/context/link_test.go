// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/prompter"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

type selectCall struct {
	prompt       string
	options      []string
	defaultIndex int
}

type fakeSelector struct {
	choices []int
	errs    []error
	calls   []selectCall
}

func (f *fakeSelector) Select(prompt string, options []string, defaultIndex int) (int, error) {
	idx := len(f.calls)
	optsCopy := append([]string(nil), options...)
	f.calls = append(f.calls, selectCall{prompt: prompt, options: optsCopy, defaultIndex: defaultIndex})
	if idx < len(f.errs) && f.errs[idx] != nil {
		return 0, f.errs[idx]
	}
	if idx < len(f.choices) {
		return f.choices[idx], nil
	}
	return defaultIndex, nil
}

type mockLinkServer struct {
	projects        []amsvc.ProjectListItem
	agentsByProject map[string][]amsvc.AgentResponse
	listProjectsErr int
	listAgentsErr   int
	getAgentErr     int

	requests []string
}

func (m *mockLinkServer) start(t *testing.T) (func(context.Context) (*amsvc.ClientWithResponses, error), func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.requests = append(m.requests, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")

		if len(parts) == 3 && parts[0] == "orgs" && parts[2] == "projects" {
			if m.listProjectsErr != 0 {
				w.WriteHeader(m.listProjectsErr)
				_ = json.NewEncoder(w).Encode(amsvc.ErrorResponse{Code: "SERVER_ERROR", Message: "projects failed"})
				return
			}
			page := slicePage(m.projects, r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(amsvc.ProjectListResponse{
				Projects: page,
				Total:    len(m.projects),
			})
			return
		}

		if len(parts) == 4 && parts[0] == "orgs" && parts[2] == "projects" {
			projName := parts[3]
			for _, p := range m.projects {
				if p.Name == projName {
					w.WriteHeader(http.StatusOK)
					_ = json.NewEncoder(w).Encode(amsvc.ProjectResponse{Name: p.Name, DisplayName: p.DisplayName})
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(amsvc.ErrorResponse{Code: "PROJECT_NOT_FOUND", Message: "project not found"})
			return
		}

		if len(parts) == 4 && parts[0] == "orgs" && parts[2] == "environments" && parts[3] == defaultEnvironment {
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(amsvc.GatewayEnvironmentResponse{Name: defaultEnvironment})
			return
		}

		if len(parts) == 5 && parts[0] == "orgs" && parts[2] == "projects" && parts[4] == "agents" {
			if m.listAgentsErr != 0 {
				w.WriteHeader(m.listAgentsErr)
				_ = json.NewEncoder(w).Encode(amsvc.ErrorResponse{Code: "SERVER_ERROR", Message: "agents failed"})
				return
			}
			agents := m.agentsByProject[parts[3]]
			page := slicePage(agents, r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(amsvc.AgentListResponse{
				Agents: page,
				Total:  len(agents),
			})
			return
		}

		if len(parts) == 6 && parts[0] == "orgs" && parts[2] == "projects" && parts[4] == "agents" {
			if m.getAgentErr != 0 {
				w.WriteHeader(m.getAgentErr)
				_ = json.NewEncoder(w).Encode(amsvc.ErrorResponse{Code: "AGENT_NOT_FOUND", Message: "agent not found"})
				return
			}
			for _, a := range m.agentsByProject[parts[3]] {
				if a.Name == parts[5] {
					w.WriteHeader(http.StatusOK)
					_ = json.NewEncoder(w).Encode(a)
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(amsvc.ErrorResponse{Code: "AGENT_NOT_FOUND", Message: "agent not found"})
			return
		}

		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(amsvc.ErrorResponse{Code: "NOT_FOUND", Message: "unexpected path " + r.URL.Path})
	}))

	client, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		srv.Close()
		t.Fatalf("new client: %v", err)
	}
	return func(context.Context) (*amsvc.ClientWithResponses, error) { return client, nil }, srv.Close
}

func slicePage[T any](items []T, limitStr, offsetStr string) []T {
	limit := 10
	if n, err := strconv.Atoi(limitStr); err == nil && n > 0 {
		limit = n
	}
	offset := 0
	if n, err := strconv.Atoi(offsetStr); err == nil && n >= 0 {
		offset = n
	}
	if offset >= len(items) {
		return []T{}
	}
	end := min(offset+limit, len(items))
	return items[offset:end]
}

func setupLinkTest(t *testing.T, existingLink *config.LinkedProject) (string, func() (*config.Config, error), string) {
	t.Helper()
	workDir := t.TempDir()
	t.Chdir(workDir)

	cfg := &config.Config{
		CurrentInstance: "prod",
		Instances:       map[string]config.Instance{"prod": {URL: "https://example.com", CurrentOrg: "acme"}},
	}
	if existingLink != nil {
		cfg.LinkedProjects = map[string]config.LinkedProject{workDir: *existingLink}
	}
	cfgPath := filepath.Join(t.TempDir(), "config")
	cfg.Path = cfgPath
	if err := cfg.Save(); err != nil {
		t.Fatalf("save initial config: %v", err)
	}
	return workDir, func() (*config.Config, error) { return config.Load(cfgPath) }, cfgPath
}

func mustLoadLinked(t *testing.T, cfgPath, workDir string) *config.LinkedProject {
	t.Helper()
	saved, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	_, lp := saved.GetLinkedProject(workDir)
	return lp
}

func unreachableLinkClient(context.Context) (*amsvc.ClientWithResponses, error) {
	return nil, errors.New("client should not be constructed")
}

func decodeEnvelope(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("decode envelope: %v\nbody=%q", err, raw)
	}
	return m
}

func TestLink_InteractivePicksProjectAndAgent(t *testing.T) {
	workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

	srv := &mockLinkServer{
		projects: []amsvc.ProjectListItem{
			{Name: "zebra", DisplayName: "zebra"},
			{Name: "alpha", DisplayName: "Alpha Project"},
		},
		agentsByProject: map[string][]amsvc.AgentResponse{
			"alpha": {
				{Name: "bot-b", DisplayName: ""},
				{Name: "bot-a", DisplayName: "Bot A"},
			},
		},
	}
	clientFn, closeFn := srv.start(t)
	defer closeFn()

	ios, _, _, errOut := iostreams.Test()
	ios.SetTerminal(true, true, true)
	sel := &fakeSelector{choices: []int{0, 1}}

	err := runLink(context.Background(), &LinkOptions{
		IO:       ios,
		Config:   cfgFn,
		Client:   clientFn,
		Selector: sel,
		Org:      "acme",
		Scope:    render.Scope{Instance: "prod", Org: "acme"},
	})
	if err != nil {
		t.Fatalf("runLink: %v\nstderr=%s", err, errOut.String())
	}

	if len(sel.calls) != 2 {
		t.Fatalf("selector calls = %d, want 2", len(sel.calls))
	}
	wantProjectOpts := []string{"alpha (Alpha Project)", "zebra"}
	if !reflect.DeepEqual(sel.calls[0].options, wantProjectOpts) {
		t.Errorf("project options = %v, want %v", sel.calls[0].options, wantProjectOpts)
	}
	if sel.calls[0].defaultIndex != 0 {
		t.Errorf("project defaultIndex = %d, want 0", sel.calls[0].defaultIndex)
	}
	wantAgentOpts := []string{noAgentLabel, "bot-a (Bot A)", "bot-b"}
	if !reflect.DeepEqual(sel.calls[1].options, wantAgentOpts) {
		t.Errorf("agent options = %v, want %v", sel.calls[1].options, wantAgentOpts)
	}
	if sel.calls[1].defaultIndex != 0 {
		t.Errorf("agent defaultIndex = %d, want 0", sel.calls[1].defaultIndex)
	}

	for _, req := range srv.requests {
		if req == "GET /orgs/acme/projects/alpha" {
			t.Errorf("unexpected redundant GetProject request: %v", srv.requests)
		}
		if req == "GET /orgs/acme/projects/alpha/agents/bot-a" {
			t.Errorf("unexpected redundant GetAgent request: %v", srv.requests)
		}
	}

	lp := mustLoadLinked(t, cfgPath, workDir)
	if lp == nil {
		t.Fatalf("expected linked project for %s", workDir)
	}
	if lp.Org != "acme" || lp.Project != "alpha" || lp.Environment != defaultEnvironment || lp.Agent != "bot-a" {
		t.Errorf("linked project = %+v, want org=acme project=alpha env=default agent=bot-a", lp)
	}
	if !strings.Contains(errOut.String(), "alpha") || !strings.Contains(errOut.String(), "bot-a") {
		t.Errorf("stderr = %q, want project and agent names", errOut.String())
	}
}

func TestLink_InteractivePicksProjectAndNoAgent(t *testing.T) {
	workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

	srv := &mockLinkServer{
		projects: []amsvc.ProjectListItem{
			{Name: "alpha", DisplayName: "Alpha"},
		},
		agentsByProject: map[string][]amsvc.AgentResponse{
			"alpha": {{Name: "bot-a", DisplayName: "Bot A"}},
		},
	}
	clientFn, closeFn := srv.start(t)
	defer closeFn()

	ios, _, _, errOut := iostreams.Test()
	ios.SetTerminal(true, true, true)
	sel := &fakeSelector{choices: []int{0, 0}}

	err := runLink(context.Background(), &LinkOptions{
		IO:       ios,
		Config:   cfgFn,
		Client:   clientFn,
		Selector: sel,
		Org:      "acme",
		Scope:    render.Scope{Instance: "prod", Org: "acme"},
	})
	if err != nil {
		t.Fatalf("runLink: %v", err)
	}

	lp := mustLoadLinked(t, cfgPath, workDir)
	if lp == nil || lp.Project != "alpha" || lp.Agent != "" {
		t.Errorf("linked project = %+v, want project=alpha agent=''", lp)
	}
	if strings.Contains(errOut.String(), "agent:") {
		t.Errorf("stderr = %q, should not include agent suffix", errOut.String())
	}
}

func TestLink_InteractiveSkipsAgentPromptWhenNoAgents(t *testing.T) {
	workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

	srv := &mockLinkServer{
		projects: []amsvc.ProjectListItem{{Name: "alpha"}},
	}
	clientFn, closeFn := srv.start(t)
	defer closeFn()

	ios, _, _, _ := iostreams.Test()
	ios.SetTerminal(true, true, true)
	sel := &fakeSelector{choices: []int{0}}

	err := runLink(context.Background(), &LinkOptions{
		IO:       ios,
		Config:   cfgFn,
		Client:   clientFn,
		Selector: sel,
		Org:      "acme",
		Scope:    render.Scope{Instance: "prod", Org: "acme"},
	})
	if err != nil {
		t.Fatalf("runLink: %v", err)
	}
	if len(sel.calls) != 1 {
		t.Errorf("selector calls = %d, want 1 (agent prompt skipped when no agents)", len(sel.calls))
	}
	lp := mustLoadLinked(t, cfgPath, workDir)
	if lp == nil || lp.Project != "alpha" || lp.Agent != "" {
		t.Errorf("linked project = %+v, want project=alpha agent=''", lp)
	}
}

func TestLink_InteractiveRealPrompterTwoStep(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		wantProj  string
		wantAgent string
	}{
		{name: "select second project and first agent", input: "2\n2\n", wantProj: "beta", wantAgent: "bot-a"},
		{name: "press enter for defaults", input: "\n\n", wantProj: "alpha", wantAgent: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

			srv := &mockLinkServer{
				projects: []amsvc.ProjectListItem{
					{Name: "alpha", DisplayName: "Alpha"},
					{Name: "beta", DisplayName: "Beta"},
				},
				agentsByProject: map[string][]amsvc.AgentResponse{
					"alpha": {{Name: "alpha-bot"}},
					"beta":  {{Name: "bot-a", DisplayName: "Bot A"}},
				},
			}
			clientFn, closeFn := srv.start(t)
			defer closeFn()

			ios, in, _, errOut := iostreams.Test()
			ios.SetTerminal(true, true, true)
			in.WriteString(tc.input)

			err := runLink(context.Background(), &LinkOptions{
				IO:       ios,
				Config:   cfgFn,
				Client:   clientFn,
				Selector: prompter.NewSelector(ios.In, ios.ErrOut),
				Org:      "acme",
				Scope:    render.Scope{Instance: "prod", Org: "acme"},
			})
			if err != nil {
				t.Fatalf("runLink: %v\nstderr=%s", err, errOut.String())
			}

			lp := mustLoadLinked(t, cfgPath, workDir)
			if lp == nil || lp.Project != tc.wantProj || lp.Agent != tc.wantAgent {
				t.Errorf("linked = %+v, want project=%q agent=%q", lp, tc.wantProj, tc.wantAgent)
			}
			if !strings.Contains(errOut.String(), "Select a project:") || !strings.Contains(errOut.String(), "Select an agent (optional):") {
				t.Errorf("stderr = %q, want both selection prompts", errOut.String())
			}
		})
	}
}

func TestLink_InteractiveDefaultsToCurrentLink(t *testing.T) {
	cases := []struct {
		name             string
		linkedOrg        string
		linkedProject    string
		linkedAgent      string
		projectChoice    int
		wantProjDefault  int
		wantAgentDefault int
	}{
		{
			name:             "same org and same project preselects both",
			linkedOrg:        "acme",
			linkedProject:    "beta",
			linkedAgent:      "bot-b",
			projectChoice:    1,
			wantProjDefault:  1,
			wantAgentDefault: 2,
		},
		{
			name:             "switching project resets agent default to none",
			linkedOrg:        "acme",
			linkedProject:    "beta",
			linkedAgent:      "bot-b",
			projectChoice:    0,
			wantProjDefault:  1,
			wantAgentDefault: 0,
		},
		{
			name:             "different org ignores previous link defaults",
			linkedOrg:        "other-org",
			linkedProject:    "beta",
			linkedAgent:      "bot-b",
			projectChoice:    1,
			wantProjDefault:  0,
			wantAgentDefault: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, cfgFn, _ := setupLinkTest(t, &config.LinkedProject{
				Org:         tc.linkedOrg,
				Project:     tc.linkedProject,
				Environment: defaultEnvironment,
				Agent:       tc.linkedAgent,
			})
			srv := &mockLinkServer{
				projects: []amsvc.ProjectListItem{
					{Name: "alpha"},
					{Name: "beta"},
				},
				agentsByProject: map[string][]amsvc.AgentResponse{
					"alpha": {{Name: "bot-a"}, {Name: "bot-b"}},
					"beta":  {{Name: "bot-a"}, {Name: "bot-b"}},
				},
			}
			clientFn, closeFn := srv.start(t)
			defer closeFn()

			ios, _, _, _ := iostreams.Test()
			ios.SetTerminal(true, true, true)
			sel := &fakeSelector{choices: []int{tc.projectChoice, 0}}

			err := runLink(context.Background(), &LinkOptions{
				IO:       ios,
				Config:   cfgFn,
				Client:   clientFn,
				Selector: sel,
				Org:      "acme",
				Scope:    render.Scope{Instance: "prod", Org: "acme"},
			})
			if err != nil {
				t.Fatalf("runLink: %v", err)
			}
			if len(sel.calls) != 2 {
				t.Fatalf("selector calls = %d, want 2", len(sel.calls))
			}
			if sel.calls[0].defaultIndex != tc.wantProjDefault {
				t.Errorf("project defaultIndex = %d, want %d", sel.calls[0].defaultIndex, tc.wantProjDefault)
			}
			if sel.calls[1].defaultIndex != tc.wantAgentDefault {
				t.Errorf("agent defaultIndex = %d, want %d", sel.calls[1].defaultIndex, tc.wantAgentDefault)
			}
		})
	}
}

func TestLink_InteractiveWithAgentFlagSkipsAgentPrompt(t *testing.T) {
	workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

	srv := &mockLinkServer{
		projects: []amsvc.ProjectListItem{{Name: "alpha"}},
		agentsByProject: map[string][]amsvc.AgentResponse{
			"alpha": {{Name: "bot-a"}},
		},
	}
	clientFn, closeFn := srv.start(t)
	defer closeFn()

	ios, _, _, _ := iostreams.Test()
	ios.SetTerminal(true, true, true)
	sel := &fakeSelector{choices: []int{0}}

	err := runLink(context.Background(), &LinkOptions{
		IO:       ios,
		Config:   cfgFn,
		Client:   clientFn,
		Selector: sel,
		Org:      "acme",
		Agent:    "bot-a",
		Scope:    render.Scope{Instance: "prod", Org: "acme"},
	})
	if err != nil {
		t.Fatalf("runLink: %v", err)
	}
	if len(sel.calls) != 1 {
		t.Errorf("selector calls = %d, want 1 (agent flag already provided)", len(sel.calls))
	}
	lp := mustLoadLinked(t, cfgPath, workDir)
	if lp == nil || lp.Project != "alpha" || lp.Agent != "bot-a" {
		t.Errorf("linked project = %+v, want project=alpha agent=bot-a", lp)
	}
}

func TestLink_InteractiveWithInvalidAgentFlagReturnsNotFound(t *testing.T) {
	workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

	srv := &mockLinkServer{
		projects: []amsvc.ProjectListItem{{Name: "alpha"}},
		agentsByProject: map[string][]amsvc.AgentResponse{
			"alpha": {{Name: "bot-a"}},
		},
	}
	clientFn, closeFn := srv.start(t)
	defer closeFn()

	ios, _, _, errOut := iostreams.Test()
	ios.SetTerminal(true, true, true)
	sel := &fakeSelector{choices: []int{0}}

	err := runLink(context.Background(), &LinkOptions{
		IO:       ios,
		Config:   cfgFn,
		Client:   clientFn,
		Selector: sel,
		Org:      "acme",
		Agent:    "does-not-exist",
		Scope:    render.Scope{Instance: "prod", Org: "acme"},
	})
	if err == nil {
		t.Fatal("expected error for missing agent")
	}
	if !strings.Contains(errOut.String(), "agent not found") {
		t.Errorf("stderr = %q, want agent not found", errOut.String())
	}
	if lp := mustLoadLinked(t, cfgPath, workDir); lp != nil {
		t.Errorf("config should not be linked on error, got %+v", lp)
	}
}

func TestLink_ExplicitProjectFlagSkipsPrompt(t *testing.T) {
	workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

	srv := &mockLinkServer{
		projects: []amsvc.ProjectListItem{{Name: "alpha"}},
		agentsByProject: map[string][]amsvc.AgentResponse{
			"alpha": {{Name: "bot-a"}},
		},
	}
	clientFn, closeFn := srv.start(t)
	defer closeFn()

	ios, _, _, _ := iostreams.Test()
	ios.SetTerminal(true, true, true)
	sel := &fakeSelector{}

	err := runLink(context.Background(), &LinkOptions{
		IO:       ios,
		Config:   cfgFn,
		Client:   clientFn,
		Selector: sel,
		Org:      "acme",
		Project:  "alpha",
		Scope:    render.Scope{Instance: "prod", Org: "acme", Project: "alpha"},
	})
	if err != nil {
		t.Fatalf("runLink: %v", err)
	}
	if len(sel.calls) != 0 {
		t.Errorf("selector calls = %d, want 0 when --project is provided", len(sel.calls))
	}
	lp := mustLoadLinked(t, cfgPath, workDir)
	if lp == nil || lp.Project != "alpha" || lp.Agent != "" {
		t.Errorf("linked project = %+v, want project=alpha agent=''", lp)
	}
}

func TestLink_NonInteractiveNoProjectErrors(t *testing.T) {
	cases := []struct {
		name     string
		terminal bool
		jsonOut  bool
		nilSel   bool
	}{
		{name: "non-TTY text", terminal: false, jsonOut: false},
		{name: "TTY with --json", terminal: true, jsonOut: true},
		{name: "non-TTY with --json", terminal: false, jsonOut: true},
		{name: "TTY with nil selector", terminal: true, jsonOut: false, nilSel: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, cfgFn, _ := setupLinkTest(t, nil)
			ios, _, out, errOut := iostreams.Test()
			ios.SetTerminal(tc.terminal, tc.terminal, tc.terminal)
			ios.JSON = tc.jsonOut

			var sel prompter.Selector
			fake := &fakeSelector{}
			if !tc.nilSel {
				sel = fake
			}

			err := runLink(context.Background(), &LinkOptions{
				IO:       ios,
				Config:   cfgFn,
				Client:   unreachableLinkClient,
				Selector: sel,
				Org:      "acme",
				Scope:    render.Scope{Instance: "prod", Org: "acme"},
			})
			if err == nil {
				t.Fatal("expected error when no project can be resolved non-interactively")
			}
			if len(fake.calls) != 0 {
				t.Errorf("selector calls = %d, want 0", len(fake.calls))
			}
			if tc.jsonOut {
				env := decodeEnvelope(t, out.String())
				errBody := env["error"].(map[string]any)
				if errBody["code"] != clierr.NoProject {
					t.Errorf("code = %v, want %s", errBody["code"], clierr.NoProject)
				}
			} else if !strings.Contains(errOut.String(), "no project") {
				t.Errorf("stderr = %q, want no project error", errOut.String())
			}
		})
	}
}

func TestLink_NonInteractiveUsesLinkedProject(t *testing.T) {
	_, cfgFn, _ := setupLinkTest(t, &config.LinkedProject{
		Org:         "acme",
		Project:     "alpha",
		Environment: defaultEnvironment,
	})
	srv := &mockLinkServer{
		projects: []amsvc.ProjectListItem{{Name: "alpha"}},
	}
	clientFn, closeFn := srv.start(t)
	defer closeFn()

	ios, _, out, _ := iostreams.Test()
	ios.SetTerminal(true, true, true)
	ios.JSON = true
	sel := &fakeSelector{}

	err := runLink(context.Background(), &LinkOptions{
		IO:       ios,
		Config:   cfgFn,
		Client:   clientFn,
		Selector: sel,
		Org:      "acme",
		Scope:    render.Scope{Instance: "prod", Org: "acme"},
	})
	if err != nil {
		t.Fatalf("runLink: %v", err)
	}
	if len(sel.calls) != 0 {
		t.Errorf("selector calls = %d, want 0 in --json mode", len(sel.calls))
	}
	env := decodeEnvelope(t, out.String())
	if env["project"] != "alpha" {
		t.Errorf("envelope scope project = %v, want alpha", env["project"])
	}
	data := env["data"].(map[string]any)
	if data["project"] != "alpha" || data["environment"] != defaultEnvironment {
		t.Errorf("data = %v, want project=alpha environment=default", data)
	}
}

func TestLink_NonInteractiveDifferentOrgDoesNotReuseOldProject(t *testing.T) {
	_, cfgFn, _ := setupLinkTest(t, &config.LinkedProject{
		Org:         "acme",
		Project:     "alpha",
		Environment: defaultEnvironment,
	})
	ios, _, out, _ := iostreams.Test()
	ios.JSON = true

	err := runLink(context.Background(), &LinkOptions{
		IO:     ios,
		Config: cfgFn,
		Client: unreachableLinkClient,
		Org:    "other-org",
		Scope:  render.Scope{Instance: "prod", Org: "other-org"},
	})
	if err == nil {
		t.Fatal("expected NoProject error when target org differs from linked org")
	}
	env := decodeEnvelope(t, out.String())
	errBody := env["error"].(map[string]any)
	if errBody["code"] != clierr.NoProject {
		t.Errorf("code = %v, want %s", errBody["code"], clierr.NoProject)
	}
}

func TestLink_InteractiveEmptyProjectsReturnsNoProject(t *testing.T) {
	workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

	srv := &mockLinkServer{}
	clientFn, closeFn := srv.start(t)
	defer closeFn()

	ios, _, _, errOut := iostreams.Test()
	ios.SetTerminal(true, true, true)
	sel := &fakeSelector{}

	err := runLink(context.Background(), &LinkOptions{
		IO:       ios,
		Config:   cfgFn,
		Client:   clientFn,
		Selector: sel,
		Org:      "acme",
		Scope:    render.Scope{Instance: "prod", Org: "acme"},
	})
	if err == nil {
		t.Fatal("expected error when org has no projects")
	}
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.NoProject {
		t.Errorf("error = %v, want code %s", err, clierr.NoProject)
	}
	if len(sel.calls) != 0 {
		t.Errorf("selector calls = %d, want 0", len(sel.calls))
	}
	if !strings.Contains(errOut.String(), "no projects found") {
		t.Errorf("stderr = %q, want no projects found message", errOut.String())
	}
	if lp := mustLoadLinked(t, cfgPath, workDir); lp != nil {
		t.Errorf("config should remain unlinked, got %+v", lp)
	}
}

func TestLink_InteractivePaginatesProjectsAndAgents(t *testing.T) {
	workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

	projects := make([]amsvc.ProjectListItem, 55)
	for i := range projects {
		projects[i] = amsvc.ProjectListItem{Name: fmt.Sprintf("proj-%02d", i)}
	}
	agents := make([]amsvc.AgentResponse, 52)
	for i := range agents {
		agents[i] = amsvc.AgentResponse{Name: fmt.Sprintf("agent-%02d", i)}
	}
	srv := &mockLinkServer{
		projects:        projects,
		agentsByProject: map[string][]amsvc.AgentResponse{"proj-54": agents},
	}
	clientFn, closeFn := srv.start(t)
	defer closeFn()

	ios, _, _, _ := iostreams.Test()
	ios.SetTerminal(true, true, true)
	sel := &fakeSelector{choices: []int{54, 52}}

	err := runLink(context.Background(), &LinkOptions{
		IO:       ios,
		Config:   cfgFn,
		Client:   clientFn,
		Selector: sel,
		Org:      "acme",
		Scope:    render.Scope{Instance: "prod", Org: "acme"},
	})
	if err != nil {
		t.Fatalf("runLink: %v", err)
	}
	if len(sel.calls) != 2 {
		t.Fatalf("selector calls = %d, want 2", len(sel.calls))
	}
	if len(sel.calls[0].options) != 55 {
		t.Errorf("project options len = %d, want 55", len(sel.calls[0].options))
	}
	if len(sel.calls[1].options) != 53 {
		t.Errorf("agent options len = %d, want 53 (No agent + 52 agents)", len(sel.calls[1].options))
	}
	lp := mustLoadLinked(t, cfgPath, workDir)
	if lp == nil || lp.Project != "proj-54" || lp.Agent != "agent-51" {
		t.Errorf("linked = %+v, want project=proj-54 agent=agent-51", lp)
	}
}

func TestLink_InteractivePromptError(t *testing.T) {
	cases := []struct {
		name    string
		errs    []error
		wantMsg string
	}{
		{
			name:    "project prompt fails",
			errs:    []error{errors.New("no valid choice")},
			wantMsg: "choose a project: no valid choice; or pass --project <name>",
		},
		{
			name:    "agent prompt fails",
			errs:    []error{nil, errors.New("no valid choice")},
			wantMsg: "choose an agent: no valid choice; or pass --agent <name>",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

			srv := &mockLinkServer{
				projects: []amsvc.ProjectListItem{{Name: "alpha"}},
				agentsByProject: map[string][]amsvc.AgentResponse{
					"alpha": {{Name: "bot-a"}},
				},
			}
			clientFn, closeFn := srv.start(t)
			defer closeFn()

			ios, _, _, errOut := iostreams.Test()
			ios.SetTerminal(true, true, true)
			sel := &fakeSelector{choices: []int{0, 0}, errs: tc.errs}

			err := runLink(context.Background(), &LinkOptions{
				IO:       ios,
				Config:   cfgFn,
				Client:   clientFn,
				Selector: sel,
				Org:      "acme",
				Scope:    render.Scope{Instance: "prod", Org: "acme"},
			})
			if err == nil {
				t.Fatal("expected error from selector failure")
			}
			var fe *cmdutil.FlagError
			if !errors.As(err, &fe) {
				t.Errorf("error = %T, want *cmdutil.FlagError", err)
			}
			if !strings.Contains(errOut.String(), tc.wantMsg) {
				t.Errorf("stderr = %q, want it to contain %q", errOut.String(), tc.wantMsg)
			}
			if lp := mustLoadLinked(t, cfgPath, workDir); lp != nil {
				t.Errorf("config should not be saved on prompt error, got %+v", lp)
			}
		})
	}
}

func TestLink_InteractiveListAPIError(t *testing.T) {
	cases := []struct {
		name      string
		projErr   int
		agentErr  int
		wantCalls int
		wantMsg   string
	}{
		{
			name:      "list projects server error",
			projErr:   http.StatusInternalServerError,
			wantCalls: 0,
			wantMsg:   "projects failed",
		},
		{
			name:      "list agents server error",
			agentErr:  http.StatusInternalServerError,
			wantCalls: 1,
			wantMsg:   "agents failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workDir, cfgFn, cfgPath := setupLinkTest(t, nil)

			srv := &mockLinkServer{
				projects:        []amsvc.ProjectListItem{{Name: "alpha"}},
				listProjectsErr: tc.projErr,
				listAgentsErr:   tc.agentErr,
			}
			clientFn, closeFn := srv.start(t)
			defer closeFn()

			ios, _, _, errOut := iostreams.Test()
			ios.SetTerminal(true, true, true)
			sel := &fakeSelector{choices: []int{0}}

			err := runLink(context.Background(), &LinkOptions{
				IO:       ios,
				Config:   cfgFn,
				Client:   clientFn,
				Selector: sel,
				Org:      "acme",
				Scope:    render.Scope{Instance: "prod", Org: "acme"},
			})
			if err == nil {
				t.Fatal("expected error from server failure")
			}
			if len(sel.calls) != tc.wantCalls {
				t.Errorf("selector calls = %d, want %d", len(sel.calls), tc.wantCalls)
			}
			if !strings.Contains(errOut.String(), tc.wantMsg) {
				t.Errorf("stderr = %q, want %q", errOut.String(), tc.wantMsg)
			}
			if lp := mustLoadLinked(t, cfgPath, workDir); lp != nil {
				t.Errorf("config should not be saved on API error, got %+v", lp)
			}
		})
	}
}

func TestLink_InvalidAgentPathParamRejectedBeforePrompt(t *testing.T) {
	_, cfgFn, _ := setupLinkTest(t, nil)

	ios, _, _, _ := iostreams.Test()
	ios.SetTerminal(true, true, true)
	sel := &fakeSelector{}

	err := runLink(context.Background(), &LinkOptions{
		IO:       ios,
		Config:   cfgFn,
		Client:   unreachableLinkClient,
		Selector: sel,
		Org:      "acme",
		Agent:    "bad/name",
		Scope:    render.Scope{Instance: "prod", Org: "acme"},
	})
	if err == nil {
		t.Fatal("expected error for invalid agent path param")
	}
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.InvalidFlag {
		t.Errorf("error = %v, want code %s", err, clierr.InvalidFlag)
	}
	if len(sel.calls) != 0 {
		t.Errorf("selector calls = %d, want 0", len(sel.calls))
	}
}

func TestNewLinkCmd_Wiring(t *testing.T) {
	t.Run("interactive without --project uses factory selector", func(t *testing.T) {
		workDir, cfgFn, cfgPath := setupLinkTest(t, nil)
		srv := &mockLinkServer{
			projects: []amsvc.ProjectListItem{{Name: "alpha"}, {Name: "beta"}},
			agentsByProject: map[string][]amsvc.AgentResponse{
				"beta": {{Name: "bot-a"}},
			},
		}
		clientFn, closeFn := srv.start(t)
		defer closeFn()

		ios, in, _, _ := iostreams.Test()
		ios.SetTerminal(true, true, true)
		in.WriteString("2\n2\n")

		cfg, err := cfgFn()
		if err != nil {
			t.Fatalf("load config: %v", err)
		}
		f := cmdutil.NewFactory(cfg, ios)
		f.AgentManager = clientFn

		cmd := NewLinkCmd(f)
		cmd.SetArgs([]string{})
		if err := cmd.ExecuteContext(context.Background()); err != nil {
			t.Fatalf("ExecuteContext: %v", err)
		}

		lp := mustLoadLinked(t, cfgPath, workDir)
		if lp == nil || lp.Org != "acme" || lp.Project != "beta" || lp.Agent != "bot-a" {
			t.Errorf("linked = %+v, want org=acme project=beta agent=bot-a", lp)
		}
	})

	t.Run("explicit --project flag skips selector", func(t *testing.T) {
		workDir, cfgFn, cfgPath := setupLinkTest(t, nil)
		srv := &mockLinkServer{
			projects: []amsvc.ProjectListItem{{Name: "alpha"}},
			agentsByProject: map[string][]amsvc.AgentResponse{
				"alpha": {{Name: "bot-a"}},
			},
		}
		clientFn, closeFn := srv.start(t)
		defer closeFn()

		ios, _, _, _ := iostreams.Test()
		ios.SetTerminal(true, true, true)
		sel := &fakeSelector{}

		cfg, err := cfgFn()
		if err != nil {
			t.Fatalf("load config: %v", err)
		}
		f := cmdutil.NewFactory(cfg, ios)
		f.AgentManager = clientFn
		f.Selector = sel

		cmd := NewLinkCmd(f)
		cmd.SetArgs([]string{"--project", "alpha"})
		if err := cmd.ExecuteContext(context.Background()); err != nil {
			t.Fatalf("ExecuteContext: %v", err)
		}
		if len(sel.calls) != 0 {
			t.Errorf("selector calls = %d, want 0", len(sel.calls))
		}
		lp := mustLoadLinked(t, cfgPath, workDir)
		if lp == nil || lp.Project != "alpha" || lp.Agent != "" {
			t.Errorf("linked = %+v, want project=alpha agent=''", lp)
		}
	})
}
