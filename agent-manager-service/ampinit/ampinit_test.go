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

package ampinit

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

func setThunderEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"THUNDER_BASE_URL":          "https://id.example.com",
		"SERVER_PUBLIC_URL":         "https://api.example.com/",
		"CONSOLE_URL":               "https://console.example.com",
		"IDP_CLIENT_SECRET":         "s1",
		"AMP_CONSOLE_CLIENT_SECRET": "s2",
		"THUNDER_CLIENT_SECRET":     "s4",
		"IDP_CLIENT_ID":             "custom-api",
		"AMP_DEFAULT_USERS":         "dev:pw1, ops:pw2:admin",
	} {
		t.Setenv(k, v)
	}
}

func TestLoadThunderConfigDerivesFromURLs(t *testing.T) {
	setThunderEnv(t)
	cfg, err := LoadThunderConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ThunderPublicURL != "https://id.example.com" {
		t.Errorf("ThunderPublicURL = %q", cfg.ThunderPublicURL)
	}
	if cfg.AMPPublicURL != "https://api.example.com" {
		t.Errorf("AMPPublicURL = %q, want the trailing slash trimmed", cfg.AMPPublicURL)
	}
	if !slices.Equal(cfg.ConsoleRedirectURIs, []string{"https://console.example.com/login"}) {
		t.Errorf("console redirects = %v", cfg.ConsoleRedirectURIs)
	}
	if cfg.APIClient.ID != "custom-api" || cfg.SystemClient.ID != "amp-system-client" {
		t.Errorf("client ids = %q %q", cfg.APIClient.ID, cfg.SystemClient.ID)
	}
	if len(cfg.Users) != 2 || cfg.Users[0].Admin || !cfg.Users[1].Admin || cfg.Users[1].Password != "pw2" {
		t.Errorf("users = %+v", cfg.Users)
	}
}

func TestLoadThunderConfigReportsEveryMissingValue(t *testing.T) {
	t.Setenv("THUNDER_BASE_URL", "not a url")
	_, err := LoadThunderConfig()
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"THUNDER_BASE_URL", "SERVER_PUBLIC_URL", "THUNDER_CLIENT_SECRET"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
}

func TestParseUsersRejectsBadEntries(t *testing.T) {
	for _, spec := range []string{"nopassword", "a:b:root", "a:b,a:c", ":pw"} {
		if _, err := parseUsers(spec); err == nil {
			t.Errorf("parseUsers(%q) accepted it", spec)
		}
	}
}

func TestRenderThunderUsesConfigAndCatalog(t *testing.T) {
	setThunderEnv(t)
	cfg, err := LoadThunderConfig()
	if err != nil {
		t.Fatal(err)
	}
	files, err := RenderThunder(cfg)
	if err != nil {
		t.Fatal(err)
	}

	var app struct {
		InboundAuthConfig []struct {
			Config struct {
				ClientID     string   `yaml:"clientId"`
				ClientSecret string   `yaml:"clientSecret"`
				Scopes       []string `yaml:"scopes"`
			} `yaml:"config"`
		} `yaml:"inboundAuthConfig"`
	}
	mustYAML(t, files["bootstrap/50-amp-api-client.yaml"], &app)
	got := app.InboundAuthConfig[0].Config
	if got.ClientID != "custom-api" || got.ClientSecret != "s1" {
		t.Errorf("api client = %q/%q", got.ClientID, got.ClientSecret)
	}
	// Every scope a role grants must be one the API client may request.
	for role, perms := range rbac.PredefinedRolePermissions {
		for _, p := range perms {
			if !slices.Contains(got.Scopes, p.Scope()) {
				t.Errorf("role %q grants %s, which the API client cannot request", role, p.Scope())
			}
		}
	}

	var role struct {
		Permissions []struct {
			ResourceServerID string   `yaml:"resourceServerId"`
			Permissions      []string `yaml:"permissions"`
		} `yaml:"permissions"`
	}
	mustYAML(t, files["bootstrap/63-amp-role-ai-lead.yaml"], &role)
	servers := make([]string, 0, len(role.Permissions))
	for _, block := range role.Permissions {
		servers = append(servers, block.ResourceServerID)
	}
	if want := []string{"amp-resource-server", "amp-agent-manager-mcp-resource-srv"}; !slices.Equal(servers, want) {
		t.Fatalf("AI Lead grants on resource servers %v, want %v", servers, want)
	}
	want := make([]string, 0)
	for _, p := range rbac.PredefinedRolePermissions[rbac.RoleAILead] {
		want = append(want, p.Scope())
	}
	if !slices.Equal(role.Permissions[0].Permissions, want) {
		t.Errorf("AI Lead grants %v, want %v", role.Permissions[0].Permissions, want)
	}

	for name, want := range map[string]string{
		"bootstrap/60-mcp-resource-servers.yaml":             `identifier: "https://api.example.com/mcp"`,
		"bootstrap/70-fix-thunder-system-rs-identifier.yaml": `identifier: "https://id.example.com/mcp"`,
		"users/67-amp-user-ops.yaml":                         `id: "amp-user-ops"`,
		"bootstrap/65-amp-group-admins.yaml":                 `id: "amp-user-ops"`,
	} {
		if !strings.Contains(string(files[name]), want) {
			t.Errorf("%s does not contain %q:\n%s", name, want, files[name])
		}
	}
	if strings.Contains(string(files["bootstrap/65-amp-group-admins.yaml"]), "amp-user-dev") {
		t.Error("a non-admin user joined the admins group")
	}
	if !strings.Contains(string(files["users/67-amp-user-dev.yaml"]), "password: \"pw1\"") {
		t.Errorf("user file lacks its credentials:\n%s", files["users/67-amp-user-dev.yaml"])
	}
	for name, content := range files {
		if strings.HasPrefix(name, "bootstrap/") && strings.Contains(string(content), "password: \"pw1\"") {
			t.Errorf("additional users must not be in the always-applied bootstrap (%s)", name)
		}
	}
}

// ThunderID's own configuration (its server file, its console and gate
// config.js, its CORS origins and its admin account) is rendered by its own
// deployment; amp init writes only Agent Manager's clients, users and
// resources, and reads none of ThunderID's settings.
func TestInitWritesNoThunderOwnSettings(t *testing.T) {
	files, err := RenderThunder(SampleThunderConfig())
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if !strings.HasPrefix(name, "bootstrap/") && !strings.HasPrefix(name, "users/") {
			t.Errorf("amp init renders %s, which is not a bootstrap document", name)
			continue
		}
		dec := yaml.NewDecoder(bytes.NewReader(content))
		for {
			var doc struct {
				ResourceType string `yaml:"resource_type"`
				ID           string `yaml:"id"`
				Name         string `yaml:"name"`
			}
			if err := dec.Decode(&doc); err != nil {
				if !errors.Is(err, io.EOF) {
					t.Fatalf("%s: %v", name, err)
				}
				break
			}
			if doc.ResourceType == "server_config" && doc.Name == "cors" {
				t.Errorf("%s sets ThunderID's CORS origins", name)
			}
			// ThunderID's built-in admin: amp init may name it as a member of
			// Agent Manager's admins group, but does not write the account.
			if doc.ResourceType == "user" && doc.ID == "01900000-0000-7000-8000-000000000030" {
				t.Errorf("%s writes ThunderID's own admin account", name)
			}
		}
	}
	removed := []string{
		"THUNDER_PORT", "THUNDER_CORS_ORIGINS", "THUNDER_ADMIN_USERNAME", "THUNDER_ADMIN_EMAIL",
		"THUNDER_ADMIN_GIVEN_NAME", "THUNDER_ADMIN_FAMILY_NAME", "THUNDER_FILE_OWNER",
	}
	for _, key := range removed {
		if slices.Contains(config.KnownKeys(), key) {
			t.Errorf("%s is still a setting amp init reads", key)
		}
		for _, s := range config.Settings {
			if s.Key == key {
				t.Errorf("%s is still documented as a setting", key)
			}
		}
	}
}

func TestWriteThunderStampFollowsBootstrap(t *testing.T) {
	dir := t.TempDir()
	cfg := SampleThunderConfig()
	if err := os.MkdirAll(filepath.Join(dir, "bootstrap"), 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "bootstrap", "99-removed.yaml")
	if err := os.WriteFile(stale, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteThunder(cfg, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("a bootstrap file this run did not write was kept")
	}
	first := readFile(t, filepath.Join(dir, BootstrapStamp))
	if err := WriteThunder(cfg, dir); err != nil {
		t.Fatal(err)
	}
	if again := readFile(t, filepath.Join(dir, BootstrapStamp)); again != first {
		t.Error("the stamp changed although the configuration did not")
	}
	cfg.ConsoleRedirectURIs = append(cfg.ConsoleRedirectURIs, "http://localhost:3001/login")
	if err := WriteThunder(cfg, dir); err != nil {
		t.Fatal(err)
	}
	if changed := readFile(t, filepath.Join(dir, BootstrapStamp)); changed == first {
		t.Error("the stamp did not change with the bootstrap")
	}
	if info, _ := os.Stat(filepath.Join(dir, "bootstrap", "50-amp-api-client.yaml")); info.Mode().Perm() != 0o600 {
		t.Errorf("bootstrap file mode = %v, want 0600", info.Mode().Perm())
	}
}

func mustYAML(t *testing.T, data []byte, out any) {
	t.Helper()
	if err := yaml.Unmarshal(data, out); err != nil {
		t.Fatalf("parse: %v\n%s", err, data)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestFileAuthUsersIncludeAdminAndExtras pins the thing that would otherwise be
// found only by failing to sign in: AMP_DEFAULT_USERS names the users *besides*
// admin, so a stack left on the defaults must still get an admin account.
func TestFileAuthUsersIncludeAdminAndExtras(t *testing.T) {
	for k, v := range map[string]string{
		"AMP_ADMIN_PASSWORD": "secret",
		"AMP_DEFAULT_USERS":  "dev:pw1, ops:pw2:admin",
	} {
		t.Setenv(k, v)
	}

	cfg, err := LoadFileAuthConfig()
	if err != nil {
		t.Fatalf("LoadFileAuthConfig: %v", err)
	}

	got := map[string]bool{}
	for _, u := range cfg.Users {
		got[u.Username] = u.Admin
	}
	for name, wantAdmin := range map[string]bool{"admin": true, "dev": false, "ops": true} {
		admin, present := got[name]
		if !present {
			t.Errorf("user %q missing; got %v", name, got)
			continue
		}
		if admin != wantAdmin {
			t.Errorf("user %q admin = %v, want %v", name, admin, wantAdmin)
		}
	}
}

// TestFileAuthRefusesWithNoAdminPassword keeps the failure at start-up rather
// than at the login nobody can complete.
func TestFileAuthRefusesWithNoAdminPassword(t *testing.T) {
	t.Setenv("AMP_ADMIN_PASSWORD", "")
	t.Setenv("AMP_DEFAULT_USERS", "")
	if _, err := LoadFileAuthConfig(); err == nil {
		t.Fatal("LoadFileAuthConfig succeeded with no admin password, want an error")
	}
}

// TestFileAuthExplicitAdminWins lets an operator override the mirrored account
// through AMP_DEFAULT_USERS instead of it being silently shadowed.
func TestFileAuthExplicitAdminWins(t *testing.T) {
	t.Setenv("AMP_ADMIN_PASSWORD", "mirrored")
	t.Setenv("AMP_DEFAULT_USERS", "admin:chosen")

	cfg, err := LoadFileAuthConfig()
	if err != nil {
		t.Fatalf("LoadFileAuthConfig: %v", err)
	}
	if n := len(cfg.Users); n != 1 {
		t.Fatalf("got %d users, want 1 (the explicit admin replaces the mirrored one)", n)
	}
	if cfg.Users[0].Password != "chosen" {
		t.Errorf("admin password = %q, want the explicit one", cfg.Users[0].Password)
	}
}

// In ThunderID mode the roles come from these files, so a module's
// permissions must reach the resource server, the API client and the roles
// its manifest grants them to, or its routes would refuse everyone.
func TestRenderThunderGrantsModulePermissions(t *testing.T) {
	setThunderEnv(t)
	cfg, err := LoadThunderConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Modules = append(cfg.Modules, modkit.Manifest{
		Name:        "widget-shop",
		DisplayName: "Widget Shop",
		Permissions: []modkit.Permission{
			{Name: "widget:read", DisplayName: "Read Widgets", Description: "Read widgets"},
			{Name: "widget:write"},
			{Name: "export"},
		},
		RoleGrants: map[string][]string{rbac.RoleDeveloper: {"widget:read"}},
	})
	files, err := RenderThunder(cfg)
	if err != nil {
		t.Fatal(err)
	}
	type resource struct {
		Name    string `yaml:"name"`
		Handle  string `yaml:"handle"`
		Parent  string `yaml:"parent"`
		Actions []struct {
			Name   string `yaml:"name"`
			Handle string `yaml:"handle"`
		} `yaml:"actions"`
	}
	var server struct {
		Resources []resource `yaml:"resources"`
	}
	mustYAML(t, files["bootstrap/60-amp-resource-server.yaml"], &server)
	byHandle := map[string]resource{}
	for _, r := range server.Resources {
		byHandle[r.Handle] = r
	}
	actions := func(r resource) map[string]string {
		out := map[string]string{}
		for _, a := range r.Actions {
			out[a.Handle] = a.Name
		}
		return out
	}
	// The namespace resource is the module name in snake_case, under amp.
	root, ok := byHandle["widget_shop"]
	if !ok {
		t.Fatal("the resource server has no namespace resource for the module")
	}
	if root.Name != "Widget Shop" || root.Parent != rbac.ResourceServer {
		t.Errorf("namespace resource = %+v, want the display name under %s", root, rbac.ResourceServer)
	}
	if got := actions(root); len(got) != 1 || got["export"] != "export" {
		t.Errorf("namespace resource actions = %v, want only the permission with no resource part", got)
	}
	// Each resource a permission names is a child of the namespace resource.
	child, ok := byHandle["widget"]
	if !ok || child.Parent != "widget_shop" {
		t.Fatalf("widget resource = %+v, want it under widget_shop", child)
	}
	if got := actions(child); got["read"] != "Read Widgets" || got["write"] != "write" {
		t.Errorf("actions are named %v: a display name, or the action handle when there is none", got)
	}
	var app struct {
		InboundAuthConfig []struct {
			Config struct {
				Scopes []string `yaml:"scopes"`
			} `yaml:"config"`
		} `yaml:"inboundAuthConfig"`
	}
	mustYAML(t, files["bootstrap/50-amp-api-client.yaml"], &app)
	for _, scope := range []string{"amp:widget_shop:widget:read", "amp:widget_shop:widget:write", "amp:widget_shop:export"} {
		if !slices.Contains(app.InboundAuthConfig[0].Config.Scopes, scope) {
			t.Errorf("the API client cannot request %s", scope)
		}
	}
	grants := func(file string) []string {
		var role struct {
			Permissions []struct {
				ResourceServerID string   `yaml:"resourceServerId"`
				Permissions      []string `yaml:"permissions"`
			} `yaml:"permissions"`
		}
		mustYAML(t, files[file], &role)
		return role.Permissions[0].Permissions
	}
	if !slices.Contains(grants("bootstrap/62-amp-role-developer.yaml"), "amp:widget_shop:widget:read") {
		t.Error("the Developer role does not hold the permission the module grants it")
	}
	if slices.Contains(grants("bootstrap/63-amp-role-ai-lead.yaml"), "amp:widget_shop:widget:read") {
		t.Error("the AI Lead role holds a permission the module does not grant it")
	}
}

// A module named after a core resource would add a second "agent" (or
// "events", ...) resource to the resource server; rendering refuses it.
func TestRenderThunderRefusesAModuleNamedAfterACoreResource(t *testing.T) {
	setThunderEnv(t)
	cfg, err := LoadThunderConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Modules = append(cfg.Modules, modkit.Manifest{Name: "events", Permissions: []modkit.Permission{{Name: "manage"}}})
	if _, err := RenderThunder(cfg); err == nil || !strings.Contains(err.Error(), "events") {
		t.Fatalf("RenderThunder = %v, want a refusal naming the module", err)
	}
}

// ThunderID's importer refuses a resource handle used twice in one resource
// server, so rendering refuses a module resource that repeats a core or
// another module's resource.
func TestRenderThunderRefusesARepeatedResourceHandle(t *testing.T) {
	for name, mods := range map[string][]modkit.Manifest{
		"core resource": {{Name: "widgets", Permissions: []modkit.Permission{{Name: "agent:read"}}}},
		"other module": {
			{Name: "widgets", Permissions: []modkit.Permission{{Name: "part:read"}}},
			{Name: "gadgets", Permissions: []modkit.Permission{{Name: "part:read"}}},
		},
		"other namespace": {
			{Name: "widgets", Permissions: []modkit.Permission{{Name: "read"}}},
			{Name: "gadgets", Permissions: []modkit.Permission{{Name: "widgets:read"}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			setThunderEnv(t)
			cfg, err := LoadThunderConfig()
			if err != nil {
				t.Fatal(err)
			}
			cfg.Modules = append(cfg.Modules, mods...)
			if _, err := RenderThunder(cfg); err == nil || !strings.Contains(err.Error(), "unique") {
				t.Fatalf("RenderThunder = %v, want a refusal of the repeated handle", err)
			}
		})
	}
}

// TestLoadThunderConfigReadsCanonicalNames reads the names amp serve reads, so
// one amp.yaml configures both.
func TestLoadThunderConfigReadsCanonicalNames(t *testing.T) {
	for k, v := range map[string]string{
		"THUNDER_BASE_URL":          "https://id.example.com",
		"SERVER_PUBLIC_URL":         "https://api.example.com",
		"CONSOLE_URL":               "https://console.example.com",
		"IDP_CLIENT_ID":             "my-api",
		"IDP_CLIENT_SECRET":         "s1",
		"AMP_CONSOLE_CLIENT_SECRET": "s2",
		"THUNDER_CLIENT_SECRET":     "s4",
	} {
		t.Setenv(k, v)
	}
	cfg, err := LoadThunderConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ThunderPublicURL != "https://id.example.com" || cfg.AMPPublicURL != "https://api.example.com" {
		t.Errorf("URLs = %q, %q", cfg.ThunderPublicURL, cfg.AMPPublicURL)
	}
	if cfg.APIClient.ID != "my-api" || cfg.APIClient.Secret != "s1" || cfg.SystemClient.Secret != "s4" {
		t.Errorf("clients = %+v, %+v", cfg.APIClient, cfg.SystemClient)
	}
}

// TestConsoleURLDefaultsToServer: the console is served by the API.
func TestConsoleURLDefaultsToServer(t *testing.T) {
	setThunderEnv(t)
	t.Setenv("CONSOLE_URL", "")
	cfg, err := LoadThunderConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConsoleURL != "https://api.example.com" {
		t.Errorf("ConsoleURL = %q", cfg.ConsoleURL)
	}
}

// Configured redirects add to the console's own, so a changed public URL
// keeps working alongside extra development entries.
func TestConsoleRedirectsKeepThePublicConsole(t *testing.T) {
	setThunderEnv(t)
	t.Setenv("CONSOLE_URL", "")
	t.Setenv("CONSOLE_REDIRECT_URIS", "http://localhost:3000/login")
	cfg, err := LoadThunderConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(cfg.ConsoleRedirectURIs, ","), "https://api.example.com/login,http://localhost:3000/login"; got != want {
		t.Errorf("ConsoleRedirectURIs = %q, want %q", got, want)
	}
}

func TestConsoleURLDefaultIsTrimmed(t *testing.T) {
	setThunderEnv(t)
	t.Setenv("CONSOLE_URL", "")
	t.Setenv("SERVER_PUBLIC_URL", " https://api.example.com/ ")
	cfg, err := LoadThunderConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConsoleURL != "https://api.example.com" {
		t.Errorf("ConsoleURL = %q", cfg.ConsoleURL)
	}
	if cfg.ConsoleRedirectURIs[0] != "https://api.example.com/login" {
		t.Errorf("ConsoleRedirectURIs = %q", cfg.ConsoleRedirectURIs)
	}
}

// File sign-in names the trial organization, not ThunderID's built-in one.
func TestLoadFileAuthConfigUsesTrialOrg(t *testing.T) {
	t.Setenv("AMP_ADMIN_PASSWORD", "secret")
	t.Setenv("DEFAULT_ORG_OU_ID", "")
	t.Setenv("DEFAULT_ORG_HANDLE", "")
	t.Setenv("PLATFORM_ADMIN_OU_ID", "0190a000-0000-7000-8000-0000000000cc")

	cfg, err := LoadFileAuthConfig()
	if err != nil {
		t.Fatalf("LoadFileAuthConfig: %v", err)
	}
	if cfg.OrgUUID != "00000000-0000-0000-0000-000000000001" || cfg.OrgHandle != "default" {
		t.Errorf("org = %q/%q, want the trial organization", cfg.OrgUUID, cfg.OrgHandle)
	}

	t.Setenv("DEFAULT_ORG_OU_ID", "0190a000-0000-7000-8000-0000000000bb")
	t.Setenv("DEFAULT_ORG_HANDLE", "Acme")
	if cfg, err = LoadFileAuthConfig(); err != nil {
		t.Fatalf("LoadFileAuthConfig: %v", err)
	}
	if cfg.OrgUUID != "0190a000-0000-7000-8000-0000000000bb" || cfg.OrgHandle != "acme" {
		t.Errorf("org = %q/%q, want the configured one", cfg.OrgUUID, cfg.OrgHandle)
	}
}
