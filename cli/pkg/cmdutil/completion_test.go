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

package cmdutil

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/config"
)

func TestCompleteInstances_SortedNames(t *testing.T) {
	cfg := &config.Config{
		Instances: map[string]config.Instance{
			"prod":    {URL: "https://prod"},
			"dev":     {URL: "https://dev"},
			"staging": {URL: "https://staging"},
		},
	}
	f := &Factory{Config: func() (*config.Config, error) { return cfg, nil }}

	got := CompleteInstances(f)
	want := []string{"dev", "prod", "staging"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteInstances = %v, want %v", got, want)
	}
}

func TestCompleteInstances_EmptyConfig(t *testing.T) {
	cfg := &config.Config{Instances: map[string]config.Instance{}}
	f := &Factory{Config: func() (*config.Config, error) { return cfg, nil }}

	got := CompleteInstances(f)
	if len(got) != 0 {
		t.Errorf("CompleteInstances = %v, want empty slice", got)
	}
}

func TestCompleteInstances_ConfigError(t *testing.T) {
	f := &Factory{Config: func() (*config.Config, error) { return nil, errors.New("boom") }}

	got := CompleteInstances(f)
	if got != nil {
		t.Errorf("CompleteInstances = %v, want nil on config error", got)
	}
}

// Helper that swaps out userCacheDir for the duration of the test, restoring
// it on cleanup. Returns the temp cache dir to assert against.
func withTempCacheDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	prev := userCacheDir
	userCacheDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { userCacheDir = prev })
	return dir
}

func TestLogCompletionErr_DisabledByDefault(t *testing.T) {
	t.Setenv("AMCTL_COMPLETION_DEBUG", "")
	cacheDir := withTempCacheDir(t)

	logCompletionErr("CompleteOrgs", map[string]string{"org": "x"}, errors.New("boom"))

	logPath := filepath.Join(cacheDir, "amctl", "completion.log")
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("log file exists when AMCTL_COMPLETION_DEBUG unset: err=%v", err)
	}
}

func TestLogCompletionErr_EnabledWritesLine(t *testing.T) {
	t.Setenv("AMCTL_COMPLETION_DEBUG", "1")
	cacheDir := withTempCacheDir(t)

	logCompletionErr("CompleteProjects", map[string]string{"org": "acme"}, errors.New("transport: nope"))

	logPath := filepath.Join(cacheDir, "amctl", "completion.log")
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	line := string(data)
	if !strings.Contains(line, "CompleteProjects") {
		t.Errorf("log line missing op: %q", line)
	}
	if !strings.Contains(line, "org=acme") {
		t.Errorf("log line missing kv: %q", line)
	}
	if !strings.Contains(line, "transport: nope") {
		t.Errorf("log line missing err: %q", line)
	}
}

func TestLogCompletionErr_NilErrIsNoop(t *testing.T) {
	t.Setenv("AMCTL_COMPLETION_DEBUG", "1")
	cacheDir := withTempCacheDir(t)

	logCompletionErr("CompleteOrgs", nil, nil)

	logPath := filepath.Join(cacheDir, "amctl", "completion.log")
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("log file exists when err is nil: err=%v", err)
	}
}

func newOrgServer(t *testing.T, status int, names []string) (*Factory, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			items := make([]amsvc.OrganizationListItem, 0, len(names))
			for _, n := range names {
				items = append(items, amsvc.OrganizationListItem{Name: n, CreatedAt: time.Now().UTC()})
			}
			_ = json.NewEncoder(w).Encode(amsvc.OrganizationListResponse{
				Organizations: items, Limit: 20, Offset: 0, Total: len(items),
			})
		}
	}))
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		server.Close()
		t.Fatalf("new client: %v", err)
	}
	f := &Factory{
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) {
			return client, nil
		},
	}
	return f, server.Close
}

func newCmdWithCtx(ctx context.Context) *cobra.Command {
	cmd := &cobra.Command{Use: "test"}
	cmd.SetContext(ctx)
	return cmd
}

func TestCompleteOrgs_ReturnsSortedNames(t *testing.T) {
	f, cleanup := newOrgServer(t, http.StatusOK, []string{"prod", "acme", "labs"})
	defer cleanup()

	got := CompleteOrgs(newCmdWithCtx(context.Background()), f)
	want := []string{"acme", "labs", "prod"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteOrgs = %v, want %v", got, want)
	}
}

func TestCompleteOrgs_ServerErrorReturnsNil(t *testing.T) {
	f, cleanup := newOrgServer(t, http.StatusInternalServerError, nil)
	defer cleanup()

	got := CompleteOrgs(newCmdWithCtx(context.Background()), f)
	if got != nil {
		t.Errorf("CompleteOrgs on 500 = %v, want nil", got)
	}
}

func TestCompleteOrgs_ClientFactoryErrorReturnsNil(t *testing.T) {
	f := &Factory{
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) {
			return nil, errors.New("no instance")
		},
	}
	got := CompleteOrgs(newCmdWithCtx(context.Background()), f)
	if got != nil {
		t.Errorf("CompleteOrgs with bad factory = %v, want nil", got)
	}
}

func newProjectServer(t *testing.T, expectedOrg string, status int, names []string) (*Factory, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// generated client builds paths like /orgs/<org>/projects — assert the org is present.
		if !strings.Contains(r.URL.Path, expectedOrg) {
			t.Errorf("path = %q, want to contain org %q", r.URL.Path, expectedOrg)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			items := make([]amsvc.ProjectListItem, 0, len(names))
			for _, n := range names {
				items = append(items, amsvc.ProjectListItem{Name: n, DisplayName: n, CreatedAt: time.Now().UTC()})
			}
			_ = json.NewEncoder(w).Encode(amsvc.ProjectListResponse{
				Projects: items, Limit: 20, Offset: 0, Total: len(items),
			})
		}
	}))
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		server.Close()
		t.Fatalf("new client: %v", err)
	}
	cfg := &config.Config{
		CurrentInstance: "default",
		Instances: map[string]config.Instance{
			"default": {URL: server.URL, CurrentOrg: expectedOrg},
		},
	}
	f := &Factory{
		Config: func() (*config.Config, error) { return cfg, nil },
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) {
			return client, nil
		},
	}
	return f, server.Close
}

func TestCompleteProjects_UsesCurrentOrg(t *testing.T) {
	f, cleanup := newProjectServer(t, "acme", http.StatusOK, []string{"triage", "billing", "ops"})
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	got := CompleteProjects(cmd, f)
	want := []string{"billing", "ops", "triage"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteProjects = %v, want %v", got, want)
	}
}

func TestCompleteProjects_OrgFlagOverridesCurrentOrg(t *testing.T) {
	f, cleanup := newProjectServer(t, "labs", http.StatusOK, []string{"x", "y"})
	defer cleanup()

	// Override CurrentOrg to "acme"; --org=labs should win.
	cfg, _ := f.Config()
	inst := cfg.Instances["default"]
	inst.CurrentOrg = "acme"
	cfg.Instances["default"] = inst

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("org", "labs"); err != nil {
		t.Fatalf("set org flag: %v", err)
	}

	got := CompleteProjects(cmd, f)
	want := []string{"x", "y"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteProjects = %v, want %v", got, want)
	}
}

func TestCompleteProjects_NoOrgReturnsNil(t *testing.T) {
	f := &Factory{
		Config: func() (*config.Config, error) {
			return &config.Config{Instances: map[string]config.Instance{}}, nil
		},
	}
	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	got := CompleteProjects(cmd, f)
	if got != nil {
		t.Errorf("CompleteProjects with no org = %v, want nil", got)
	}
}

func newAgentServer(t *testing.T, expectedOrg, expectedProj string, status int, names []string) (*Factory, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, expectedOrg) || !strings.Contains(r.URL.Path, expectedProj) {
			t.Errorf("path = %q, want to contain org %q and proj %q", r.URL.Path, expectedOrg, expectedProj)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			agents := make([]amsvc.AgentResponse, 0, len(names))
			for _, n := range names {
				agents = append(agents, amsvc.AgentResponse{Name: n, DisplayName: n, ProjectName: expectedProj, CreatedAt: time.Now().UTC()})
			}
			_ = json.NewEncoder(w).Encode(amsvc.AgentListResponse{
				Agents: agents, Limit: 20, Offset: 0, Total: len(agents),
			})
		}
	}))
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		server.Close()
		t.Fatalf("new client: %v", err)
	}
	cfg := &config.Config{
		CurrentInstance: "default",
		Instances: map[string]config.Instance{
			"default": {URL: server.URL, CurrentOrg: expectedOrg},
		},
	}
	f := &Factory{
		Config: func() (*config.Config, error) { return cfg, nil },
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) {
			return client, nil
		},
	}
	return f, server.Close
}

func TestCompleteAgents_UsesResolvedOrgAndProject(t *testing.T) {
	f, cleanup := newAgentServer(t, "acme", "triage", http.StatusOK, []string{"order-bot", "alpha-bot"})
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteAgents(cmd, f)
	want := []string{"alpha-bot", "order-bot"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteAgents = %v, want %v", got, want)
	}
}

func TestCompleteAgents_MissingProjectReturnsNil(t *testing.T) {
	f, cleanup := newAgentServer(t, "acme", "triage", http.StatusOK, []string{"x"})
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	// no project flag set

	got := CompleteAgents(cmd, f)
	if got != nil {
		t.Errorf("CompleteAgents without project = %v, want nil", got)
	}
}

// builds is a slice of {buildName, buildId} pairs. Pass an empty buildId to
// simulate a build whose BuildId is nil; CompleteBuilds returns BuildName
// in either case.
func newBuildServer(t *testing.T, expectedOrg, expectedProj, expectedAgent string, status int, builds [][2]string) (*Factory, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, expectedOrg) || !strings.Contains(r.URL.Path, expectedProj) || !strings.Contains(r.URL.Path, expectedAgent) {
			t.Errorf("path = %q, want to contain org %q, proj %q, agent %q", r.URL.Path, expectedOrg, expectedProj, expectedAgent)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			items := make([]amsvc.BuildResponse, 0, len(builds))
			for _, b := range builds {
				resp := amsvc.BuildResponse{
					AgentName:   expectedAgent,
					BuildName:   b[0],
					ProjectName: expectedProj,
					StartedAt:   time.Now().UTC(),
				}
				if b[1] != "" {
					id := b[1]
					resp.BuildId = &id
				}
				items = append(items, resp)
			}
			_ = json.NewEncoder(w).Encode(amsvc.BuildsListResponse{
				Builds: items, Limit: 50, Offset: 0, Total: len(items),
			})
		}
	}))
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		server.Close()
		t.Fatalf("new client: %v", err)
	}
	cfg := &config.Config{
		CurrentInstance: "default",
		Instances: map[string]config.Instance{
			"default": {URL: server.URL, CurrentOrg: expectedOrg},
		},
	}
	f := &Factory{
		Config: func() (*config.Config, error) { return cfg, nil },
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) {
			return client, nil
		},
	}
	return f, server.Close
}

func TestCompleteBuilds_ReturnsBuildNamesIgnoringBuildId(t *testing.T) {
	// The API addresses builds by BuildName; the optional BuildId UUID is
	// not routable, so completion must always return BuildName regardless
	// of whether BuildId is set.
	f, cleanup := newBuildServer(t, "acme", "triage", "order-bot", http.StatusOK, [][2]string{
		{"build-zeta", "9afa955a-1d9b-4d99-86ed-44fe08929f30"},
		{"build-alpha", ""},
		{"build-mu", "deadbeef-dead-beef-dead-beefdeadbeef"},
	})
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteBuilds(cmd, f, "order-bot")
	want := []string{"build-alpha", "build-mu", "build-zeta"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteBuilds = %v, want %v", got, want)
	}
}

func TestCompleteBuilds_EmptyAgentReturnsNil(t *testing.T) {
	got := CompleteBuilds(newCmdWithCtx(context.Background()), &Factory{}, "")
	if got != nil {
		t.Errorf("CompleteBuilds with empty agent = %v, want nil", got)
	}
}

func TestCompleteBuilds_ServerErrorReturnsNil(t *testing.T) {
	f, cleanup := newBuildServer(t, "acme", "triage", "order-bot", http.StatusInternalServerError, nil)
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteBuilds(cmd, f, "order-bot")
	if got != nil {
		t.Errorf("CompleteBuilds on 500 = %v, want nil", got)
	}
}

func TestIsBuildable_InternalIsTrue(t *testing.T) {
	agent := amsvc.AgentResponse{
		Name:         "my-agent",
		Provisioning: amsvc.Provisioning{Type: amsvc.ProvisioningTypeInternal},
	}
	if !IsBuildable(agent) {
		t.Error("IsBuildable = false for internal agent, want true")
	}
}

func TestIsBuildable_ExternalIsFalse(t *testing.T) {
	agent := amsvc.AgentResponse{
		Name:         "ext-agent",
		Provisioning: amsvc.Provisioning{Type: "external"},
	}
	if IsBuildable(agent) {
		t.Error("IsBuildable = true for external agent, want false")
	}
}

func newMixedAgentServer(t *testing.T, expectedOrg, expectedProj string, agents []amsvc.AgentResponse) (*Factory, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, expectedOrg) || !strings.Contains(r.URL.Path, expectedProj) {
			t.Errorf("path = %q, want to contain org %q and proj %q", r.URL.Path, expectedOrg, expectedProj)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(amsvc.AgentListResponse{
			Agents: agents, Limit: 20, Offset: 0, Total: len(agents),
		})
	}))
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		server.Close()
		t.Fatalf("new client: %v", err)
	}
	cfg := &config.Config{
		CurrentInstance: "default",
		Instances: map[string]config.Instance{
			"default": {URL: server.URL, CurrentOrg: expectedOrg},
		},
	}
	f := &Factory{
		Config: func() (*config.Config, error) { return cfg, nil },
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) {
			return client, nil
		},
	}
	return f, server.Close
}

func TestCompleteBuildableAgents_FiltersExternalAgents(t *testing.T) {
	agents := []amsvc.AgentResponse{
		{Name: "internal-bot", DisplayName: "Internal", ProjectName: "proj", Provisioning: amsvc.Provisioning{Type: amsvc.ProvisioningTypeInternal}, CreatedAt: time.Now().UTC()},
		{Name: "external-bot", DisplayName: "External", ProjectName: "proj", Provisioning: amsvc.Provisioning{Type: "external"}, CreatedAt: time.Now().UTC()},
		{Name: "another-internal", DisplayName: "Another", ProjectName: "proj", Provisioning: amsvc.Provisioning{Type: amsvc.ProvisioningTypeInternal}, CreatedAt: time.Now().UTC()},
	}
	f, cleanup := newMixedAgentServer(t, "acme", "proj", agents)
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "proj"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteBuildableAgents(cmd, f)
	want := []string{"another-internal", "internal-bot"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteBuildableAgents = %v, want %v", got, want)
	}
}

func TestCompleteBuildableAgents_AllExternalReturnsEmpty(t *testing.T) {
	agents := []amsvc.AgentResponse{
		{Name: "ext1", DisplayName: "E1", ProjectName: "proj", Provisioning: amsvc.Provisioning{Type: "external"}, CreatedAt: time.Now().UTC()},
	}
	f, cleanup := newMixedAgentServer(t, "acme", "proj", agents)
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "proj"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteBuildableAgents(cmd, f)
	if len(got) != 0 {
		t.Errorf("CompleteBuildableAgents = %v, want empty", got)
	}
}

func newTestFactory(t *testing.T, serverURL, org string) *Factory {
	t.Helper()
	client, err := amsvc.NewClientWithResponses(serverURL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	cfg := &config.Config{
		CurrentInstance: "default",
		Instances: map[string]config.Instance{
			"default": {URL: serverURL, CurrentOrg: org},
		},
	}
	return &Factory{
		Config:       func() (*config.Config, error) { return cfg, nil },
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) { return client, nil },
	}
}

func newEnvironmentServer(t *testing.T, expectedOrg string, status int, names []string) (*Factory, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, expectedOrg) {
			t.Errorf("path = %q, want to contain org %q", r.URL.Path, expectedOrg)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			envs := make([]amsvc.Environment, 0, len(names))
			for _, n := range names {
				envs = append(envs, amsvc.Environment{Name: n, CreatedAt: time.Now().UTC()})
			}
			_ = json.NewEncoder(w).Encode(envs)
		}
	}))
	return newTestFactory(t, server.URL, expectedOrg), server.Close
}

func TestCompleteEnvironments_ReturnsSortedNames(t *testing.T) {
	f, cleanup := newEnvironmentServer(t, "acme", http.StatusOK, []string{"prod", "dev", "staging"})
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	got := CompleteEnvironments(cmd, f)
	want := []string{"dev", "prod", "staging"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteEnvironments = %v, want %v", got, want)
	}
}

func TestCompleteEnvironments_FollowsPagination(t *testing.T) {
	total := completionPageLimit + 2
	all := make([]amsvc.Environment, total)
	for i := range all {
		all[i] = amsvc.Environment{Name: fmt.Sprintf("env-%03d", total-i), CreatedAt: time.Now().UTC()}
	}
	var pages int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages++
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		end := offset + limit
		if end > len(all) {
			end = len(all)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(all[offset:end])
	}))
	defer server.Close()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	got := CompleteEnvironments(cmd, newTestFactory(t, server.URL, "acme"))
	if pages != 2 {
		t.Errorf("pages fetched = %d, want 2", pages)
	}
	if len(got) != total || got[0] != "env-001" || got[total-1] != fmt.Sprintf("env-%03d", total) {
		t.Errorf("CompleteEnvironments len=%d first=%q last=%q, want %d items env-001..env-%03d",
			len(got), got[0], got[len(got)-1], total, total)
	}
}

func TestCompleteEnvironments_NoOrgReturnsNil(t *testing.T) {
	f := &Factory{
		Config: func() (*config.Config, error) {
			return &config.Config{Instances: map[string]config.Instance{}}, nil
		},
	}
	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	if got := CompleteEnvironments(cmd, f); got != nil {
		t.Errorf("CompleteEnvironments with no org = %v, want nil", got)
	}
}

func TestCompleteEnvironments_ServerErrorReturnsNil(t *testing.T) {
	f, cleanup := newEnvironmentServer(t, "acme", http.StatusInternalServerError, nil)
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	if got := CompleteEnvironments(cmd, f); got != nil {
		t.Errorf("CompleteEnvironments on 500 = %v, want nil", got)
	}
}

func newMCPProxyServer(t *testing.T, expectedOrg, expectedProj string, status int, handles []*string) (*Factory, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, expectedOrg) {
			t.Errorf("path = %q, want to contain org %q", r.URL.Path, expectedOrg)
		}
		if gotProj := r.URL.Query().Get("project"); gotProj != expectedProj {
			t.Errorf("query project = %q, want %q", gotProj, expectedProj)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			items := make([]amsvc.MCPProxyListItem, 0, len(handles))
			for _, h := range handles {
				items = append(items, amsvc.MCPProxyListItem{Id: h})
			}
			_ = json.NewEncoder(w).Encode(amsvc.MCPProxyListResponse{
				Count:      int32(len(items)),
				List:       items,
				Pagination: amsvc.PaginationInfo{Count: len(items), Limit: completionPageLimit, Offset: 0},
			})
		}
	}))
	return newTestFactory(t, server.URL, expectedOrg), server.Close
}

func strPtr(s string) *string { return &s }

func TestCompleteMCPProxies_ReturnsSortedHandles(t *testing.T) {
	f, cleanup := newMCPProxyServer(t, "acme", "", http.StatusOK, []*string{
		strPtr("weather-mcp"),
		nil,
		strPtr(""),
		strPtr("billing-mcp"),
	})
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	got := CompleteMCPProxies(cmd, f)
	want := []string{"billing-mcp", "weather-mcp"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteMCPProxies = %v, want %v", got, want)
	}
}

func TestCompleteMCPProxies_IncludesProjectParamWhenResolved(t *testing.T) {
	f, cleanup := newMCPProxyServer(t, "acme", "triage", http.StatusOK, []*string{
		strPtr("proj-mcp"),
		strPtr("org-mcp"),
	})
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteMCPProxies(cmd, f)
	want := []string{"org-mcp", "proj-mcp"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteMCPProxies = %v, want %v", got, want)
	}
}

func TestCompleteMCPProxies_FollowsPagination(t *testing.T) {
	pages := [][]amsvc.MCPProxyListItem{
		{{Id: strPtr("zeta-mcp")}, {Id: strPtr("mid-mcp")}},
		{{Id: strPtr("alpha-mcp")}},
	}
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gotProj := r.URL.Query().Get("project"); gotProj != "triage" {
			t.Errorf("query project = %q, want triage", gotProj)
		}
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		var page []amsvc.MCPProxyListItem
		switch offset {
		case 0:
			page = pages[0]
		case 2:
			page = pages[1]
		default:
			t.Errorf("unexpected offset %d", offset)
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(amsvc.MCPProxyListResponse{
			Count:      int32(len(page)),
			List:       page,
			Pagination: amsvc.PaginationInfo{Count: 3, Limit: 2, Offset: offset},
		})
	}))
	defer server.Close()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteMCPProxies(cmd, newTestFactory(t, server.URL, "acme"))
	want := []string{"alpha-mcp", "mid-mcp", "zeta-mcp"}
	if calls != 2 || !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteMCPProxies = %v (calls=%d), want %v (calls=2)", got, calls, want)
	}
}

func TestCompleteMCPProxies_ServerErrorReturnsNil(t *testing.T) {
	f, cleanup := newMCPProxyServer(t, "acme", "", http.StatusInternalServerError, nil)
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	if got := CompleteMCPProxies(cmd, f); got != nil {
		t.Errorf("CompleteMCPProxies on 500 = %v, want nil", got)
	}
}

func newAgentConfigServer(t *testing.T, expectedOrg, expectedProj, expectedAgent, expectedPathSuffix string, status int, configs []amsvc.AgentModelConfigListItem) (*Factory, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, expectedOrg) || !strings.Contains(r.URL.Path, expectedProj) || !strings.Contains(r.URL.Path, expectedAgent) {
			t.Errorf("path = %q, want to contain org %q, proj %q, agent %q", r.URL.Path, expectedOrg, expectedProj, expectedAgent)
		}
		if !strings.HasSuffix(r.URL.Path, expectedPathSuffix) {
			t.Errorf("path = %q, want suffix %q", r.URL.Path, expectedPathSuffix)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			_ = json.NewEncoder(w).Encode(amsvc.AgentModelConfigListResponse{
				Configs:    configs,
				Pagination: amsvc.PaginationInfo{Count: len(configs), Limit: completionPageLimit, Offset: 0},
			})
		}
	}))
	return newTestFactory(t, server.URL, expectedOrg), server.Close
}

func TestCompleteAgentMCPConfigs_FiltersTypeAndSorts(t *testing.T) {
	items := []amsvc.AgentModelConfigListItem{
		{Name: "tools-zeta", Type: "mcp"},
		{Name: "openai-main", Type: "llm"},
		{Name: "tools-alpha", Type: "mcp"},
	}
	f, cleanup := newAgentConfigServer(t, "acme", "triage", "order-bot", "/mcp-configs", http.StatusOK, items)
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteAgentMCPConfigs(cmd, f, []string{"order-bot"})
	want := []string{"tools-alpha", "tools-zeta"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteAgentMCPConfigs = %v, want %v", got, want)
	}
}

func TestCompleteAgentMCPConfigs_FollowsPaginationWithMixedTypes(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		var page []amsvc.AgentModelConfigListItem
		switch offset {
		case 0:
			// Mixed types verify offset advances by raw page length (2), not filtered count (1).
			page = []amsvc.AgentModelConfigListItem{
				{Name: "tools-zeta", Type: "mcp"},
				{Name: "openai-main", Type: "llm"},
			}
		case 2:
			page = []amsvc.AgentModelConfigListItem{
				{Name: "tools-alpha", Type: "mcp"},
			}
		default:
			t.Errorf("unexpected offset %d", offset)
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(amsvc.AgentModelConfigListResponse{
			Configs:    page,
			Pagination: amsvc.PaginationInfo{Count: 3, Limit: 2, Offset: offset},
		})
	}))
	defer server.Close()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteAgentMCPConfigs(cmd, newTestFactory(t, server.URL, "acme"), []string{"order-bot"})
	want := []string{"tools-alpha", "tools-zeta"}
	if calls != 2 || !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteAgentMCPConfigs = %v (calls=%d), want %v (calls=2)", got, calls, want)
	}
}

func TestCompleteAgentMCPConfigs_UsesLinkedAgentWhenNoArg(t *testing.T) {
	items := []amsvc.AgentModelConfigListItem{
		{Name: "crm-tools", Type: "mcp"},
	}
	f, cleanup := newAgentConfigServer(t, "acme", "triage", "linked-bot", "/mcp-configs", http.StatusOK, items)
	defer cleanup()

	dir := t.TempDir()
	t.Chdir(dir)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	cfg, _ := f.Config()
	cfg.LinkedProjects = map[string]config.LinkedProject{
		wd: {Org: "acme", Project: "triage", Agent: "linked-bot"},
	}

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	got := CompleteAgentMCPConfigs(cmd, f, nil)
	want := []string{"crm-tools"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteAgentMCPConfigs with linked agent = %v, want %v", got, want)
	}
}

func TestCompleteAgentMCPConfigs_MissingAgentReturnsNil(t *testing.T) {
	f, cleanup := newAgentConfigServer(t, "acme", "triage", "order-bot", "/mcp-configs", http.StatusOK, nil)
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	if got := CompleteAgentMCPConfigs(cmd, f, nil); got != nil {
		t.Errorf("CompleteAgentMCPConfigs without agent = %v, want nil", got)
	}
}

func TestCompleteAgentMCPConfigs_InvalidAgentReturnsNil(t *testing.T) {
	cfg := &config.Config{
		CurrentInstance: "default",
		Instances: map[string]config.Instance{
			"default": {URL: "http://example.invalid", CurrentOrg: "acme"},
		},
	}
	f := &Factory{
		Config: func() (*config.Config, error) { return cfg, nil },
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) {
			t.Fatal("AgentManager should not be called for invalid agent name")
			return nil, nil
		},
	}
	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	if got := CompleteAgentMCPConfigs(cmd, f, []string{"../escape"}); got != nil {
		t.Errorf("CompleteAgentMCPConfigs with invalid agent = %v, want nil", got)
	}
}

func TestCompleteAgentMCPConfigs_ServerErrorReturnsNil(t *testing.T) {
	f, cleanup := newAgentConfigServer(t, "acme", "triage", "order-bot", "/mcp-configs", http.StatusInternalServerError, nil)
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	if got := CompleteAgentMCPConfigs(cmd, f, []string{"order-bot"}); got != nil {
		t.Errorf("CompleteAgentMCPConfigs on 500 = %v, want nil", got)
	}
}

func TestCompleteAgentLLMConfigs_FiltersTypeAndSorts(t *testing.T) {
	items := []amsvc.AgentModelConfigListItem{
		{Name: "primary-llm", Type: "llm"},
		{Name: "tools-mcp", Type: "mcp"},
		{Name: "fallback-llm", Type: "llm"},
	}
	f, cleanup := newAgentConfigServer(t, "acme", "triage", "order-bot", "/model-configs", http.StatusOK, items)
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteAgentLLMConfigs(cmd, f, []string{"order-bot"})
	want := []string{"fallback-llm", "primary-llm"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteAgentLLMConfigs = %v, want %v", got, want)
	}
}

func TestCompleteAgentLLMConfigs_KeepsPartialResultsOnLaterPageError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		w.Header().Set("Content-Type", "application/json")
		if offset == 0 {
			_ = json.NewEncoder(w).Encode(amsvc.AgentModelConfigListResponse{
				Configs:    []amsvc.AgentModelConfigListItem{{Name: "primary-llm", Type: "llm"}},
				Pagination: amsvc.PaginationInfo{Count: 2, Limit: 1, Offset: 0},
			})
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	got := CompleteAgentLLMConfigs(cmd, newTestFactory(t, server.URL, "acme"), []string{"order-bot"})
	want := []string{"primary-llm"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteAgentLLMConfigs partial = %v, want %v", got, want)
	}
}

func TestCompleteAgentLLMConfigs_MissingScopeReturnsNil(t *testing.T) {
	f := &Factory{
		Config: func() (*config.Config, error) {
			return &config.Config{Instances: map[string]config.Instance{}}, nil
		},
	}
	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")

	if got := CompleteAgentLLMConfigs(cmd, f, []string{"order-bot"}); got != nil {
		t.Errorf("CompleteAgentLLMConfigs without scope = %v, want nil", got)
	}
}

func TestCompleteAgentLLMConfigs_ServerErrorReturnsNil(t *testing.T) {
	f, cleanup := newAgentConfigServer(t, "acme", "triage", "order-bot", "/model-configs", http.StatusInternalServerError, nil)
	defer cleanup()

	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	if err := cmd.Flags().Set("project", "triage"); err != nil {
		t.Fatalf("set project flag: %v", err)
	}

	if got := CompleteAgentLLMConfigs(cmd, f, []string{"order-bot"}); got != nil {
		t.Errorf("CompleteAgentLLMConfigs on 500 = %v, want nil", got)
	}
}
