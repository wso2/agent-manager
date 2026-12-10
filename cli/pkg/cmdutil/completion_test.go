// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// Licensed under the Apache License, Version 2.0.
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

func newMCPProxyServer(t *testing.T, expectedOrg, expectedProj string, status int, handles []*string) (*Factory, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, expectedOrg) {
			t.Errorf("path = %q, want to contain org %q", r.URL.Path, expectedOrg)
		}
		if got := r.URL.Query().Get("project"); got != expectedProj {
			t.Errorf("project query = %q, want %q", got, expectedProj)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			offset, limit := pageParams(t, r)
			page := pageOf(handles, offset, limit)
			items := make([]amsvc.MCPProxyListItem, 0, len(page))
			for _, h := range page {
				// Name is the display label; the handle lives in Id, so a fixture
				// that set both would hide a regression that completes the label.
				item := amsvc.MCPProxyListItem{Name: strPtr("Display " + derefOr(h, "nil"))}
				item.Id = h
				items = append(items, item)
			}
			_ = json.NewEncoder(w).Encode(amsvc.MCPProxyListResponse{
				Count:      int32(len(items)),
				List:       items,
				Pagination: amsvc.PaginationInfo{Count: len(items), Limit: limit, Offset: offset},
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

// pageParams reads the limit and offset a completion sent, failing when the
// page size is the API default (20) rather than the one that avoids truncation.
func pageParams(t *testing.T, r *http.Request) (offset, limit int) {
	t.Helper()
	offset, _ = strconv.Atoi(r.URL.Query().Get("offset"))
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit != completionPageLimit {
		t.Errorf("limit = %q, want %d", r.URL.Query().Get("limit"), completionPageLimit)
	}
	return offset, limit
}

// pageOf returns the slice of handles a paged request should see.
func pageOf[T any](items []T, offset, limit int) []T {
	if offset >= len(items) {
		return nil
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	return items[offset:end]
}

func newProjectCmd(t *testing.T, org, project string) *cobra.Command {
	t.Helper()
	cmd := newCmdWithCtx(context.Background())
	cmd.Flags().String("org", "", "")
	cmd.Flags().String("project", "", "")
	for name, value := range map[string]string{"org": org, "project": project} {
		if value == "" {
			continue
		}
		if err := cmd.Flags().Set(name, value); err != nil {
			t.Fatalf("set %s flag: %v", name, err)
		}
	}
	return cmd
}

func strPtr(s string) *string { return &s }

func derefOr(p *string, fallback string) string {
	if p == nil {
		return fallback
	}
	return *p
}

func TestCompleteMCPProxies_ReturnsSortedHandles(t *testing.T) {
	f, cleanup := newMCPProxyServer(t, "acme", "triage", http.StatusOK,
		[]*string{strPtr("orders-proxy"), strPtr("billing-proxy"), strPtr(""), nil})
	defer cleanup()

	got := CompleteMCPProxies(newProjectCmd(t, "", "triage"), f)
	want := []string{"billing-proxy", "orders-proxy"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteMCPProxies = %v, want %v", got, want)
	}
}

func TestCompleteMCPProxies_ServerErrorReturnsNil(t *testing.T) {
	f, cleanup := newMCPProxyServer(t, "acme", "triage", http.StatusInternalServerError, nil)
	defer cleanup()

	if got := CompleteMCPProxies(newProjectCmd(t, "", "triage"), f); got != nil {
		t.Errorf("CompleteMCPProxies on 500 = %v, want nil", got)
	}
}

func TestCompleteMCPProxies_MissingProjectReturnsNil(t *testing.T) {
	f, cleanup := newMCPProxyServer(t, "acme", "triage", http.StatusOK, []*string{strPtr("x")})
	defer cleanup()

	if got := CompleteMCPProxies(newProjectCmd(t, "", ""), f); got != nil {
		t.Errorf("CompleteMCPProxies without project = %v, want nil", got)
	}
}

func TestCompleteEnvironments_ReturnsSortedNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(amsvc.EnvironmentListResponse{
			{Name: "production"}, {Name: "development"}, {Name: ""},
		})
	}))
	defer server.Close()
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	f := &Factory{
		Config: func() (*config.Config, error) { return &config.Config{}, nil },
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) {
			return client, nil
		},
	}

	got := CompleteEnvironments(newProjectCmd(t, "acme", ""), f)
	want := []string{"development", "production"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteEnvironments = %v, want %v", got, want)
	}
}

func newModelConfigServer(t *testing.T, wantPath, expectedAgent string, configs []amsvc.AgentModelConfigListItem) (*Factory, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, expectedAgent) {
			t.Errorf("path = %q, want to contain agent %q", r.URL.Path, expectedAgent)
		}
		if !strings.HasSuffix(r.URL.Path, wantPath) {
			t.Errorf("path = %q, want suffix %q", r.URL.Path, wantPath)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		offset, limit := pageParams(t, r)
		page := pageOf(configs, offset, limit)
		_ = json.NewEncoder(w).Encode(amsvc.AgentModelConfigListResponse{
			Configs:    page,
			Pagination: amsvc.PaginationInfo{Count: len(page), Limit: limit, Offset: offset},
		})
	}))
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		server.Close()
		t.Fatalf("new client: %v", err)
	}
	f := &Factory{
		Config: func() (*config.Config, error) { return &config.Config{}, nil },
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) {
			return client, nil
		},
	}
	return f, server.Close
}

func TestCompleteAgentMCPConfigs_ReturnsMCPConfigNames(t *testing.T) {
	f, cleanup := newModelConfigServer(t, "/mcp-configs", "order-bot", []amsvc.AgentModelConfigListItem{
		{Name: "z-mcp", Type: "mcp"},
		{Name: "a-mcp", Type: "mcp"},
		{Name: "llm-only", Type: "llm"},
	})
	defer cleanup()

	got := CompleteAgentMCPConfigs(newProjectCmd(t, "acme", "triage"), f, []string{"order-bot"})
	want := []string{"a-mcp", "z-mcp"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteAgentMCPConfigs = %v, want %v", got, want)
	}
}

func TestCompleteAgentLLMConfigs_ReturnsLLMConfigNames(t *testing.T) {
	f, cleanup := newModelConfigServer(t, "/model-configs", "order-bot", []amsvc.AgentModelConfigListItem{
		{Name: "primary", Type: "llm"},
		{Name: "backup", Type: "llm"},
	})
	defer cleanup()

	got := CompleteAgentLLMConfigs(newProjectCmd(t, "acme", "triage"), f, []string{"order-bot"})
	want := []string{"backup", "primary"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompleteAgentLLMConfigs = %v, want %v", got, want)
	}
}

func TestCompleteAgentMCPConfigs_NoAgentReturnsNil(t *testing.T) {
	f, cleanup := newModelConfigServer(t, "/mcp-configs", "order-bot", nil)
	defer cleanup()

	if got := CompleteAgentMCPConfigs(newProjectCmd(t, "acme", "triage"), f, nil); got != nil {
		t.Errorf("CompleteAgentMCPConfigs without an agent = %v, want nil", got)
	}
}

func TestCompleteAgentMCPConfigs_CollectsEveryPage(t *testing.T) {
	configs := make([]amsvc.AgentModelConfigListItem, 0, 150)
	for i := 0; i < 150; i++ {
		configs = append(configs, amsvc.AgentModelConfigListItem{
			Name: fmt.Sprintf("config-%03d", i),
			Type: "mcp",
		})
	}
	f, cleanup := newModelConfigServer(t, "/mcp-configs", "order-bot", configs)
	defer cleanup()

	got := CompleteAgentMCPConfigs(newProjectCmd(t, "acme", "triage"), f, []string{"order-bot"})
	if len(got) != len(configs) {
		t.Fatalf("CompleteAgentMCPConfigs returned %d names, want %d (only the first page?)", len(got), len(configs))
	}
	if got[0] != "config-000" || got[len(got)-1] != "config-149" {
		t.Errorf("names not complete: first %q last %q", got[0], got[len(got)-1])
	}
}

func TestCompleteMCPProxies_CollectsEveryPage(t *testing.T) {
	handles := make([]*string, 0, 120)
	for i := 0; i < 120; i++ {
		handles = append(handles, strPtr(fmt.Sprintf("proxy-%03d", i)))
	}
	f, cleanup := newMCPProxyServer(t, "acme", "triage", http.StatusOK, handles)
	defer cleanup()

	got := CompleteMCPProxies(newProjectCmd(t, "", "triage"), f)
	if len(got) != len(handles) {
		t.Fatalf("CompleteMCPProxies returned %d handles, want %d (only the first page?)", len(got), len(handles))
	}
}

func TestCompleteAgentArg_StopsAfterFirstArg(t *testing.T) {
	f, cleanup := newAgentServer(t, "acme", "triage", http.StatusOK, []string{"order-bot"})
	defer cleanup()
	cmd := newProjectCmd(t, "", "triage")

	fn := CompleteAgentArg(f)
	got, directive := fn(cmd, nil, "")
	if !reflect.DeepEqual(got, []string{"order-bot"}) || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("CompleteAgentArg on empty args = %v, %v", got, directive)
	}
	got, directive = fn(cmd, []string{"order-bot"}, "")
	if got != nil || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("CompleteAgentArg with an agent already typed = %v, %v", got, directive)
	}
}
