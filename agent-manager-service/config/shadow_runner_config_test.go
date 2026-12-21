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

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestValidateShadowRunnerConfig(t *testing.T) {
	tests := []struct {
		name        string
		runner      ShadowRunnerConfig
		audience    []string
		errContains string
	}{
		{name: "an image and no resource is valid", runner: ShadowRunnerConfig{Image: "img"}},
		{
			name:     "a resource the audience admits is valid",
			runner:   ShadowRunnerConfig{Image: "img", Resource: "urn:wso2:cloud"},
			audience: []string{"urn:wso2:cloud"},
		},
		{
			name:        "a relative resource is refused",
			runner:      ShadowRunnerConfig{Image: "img", Resource: "cloud"},
			audience:    []string{"cloud"},
			errContains: "absolute URI",
		},
		{
			name:        "a resource the audience does not admit is refused",
			runner:      ShadowRunnerConfig{Image: "img", Resource: "urn:wso2:cloud"},
			audience:    []string{"amp-api-client"},
			errContains: "KEY_MANAGER_AUDIENCE",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{ShadowRunner: tc.runner, KeyManagerConfigurations: KeyManagerConfigurations{Audience: tc.audience}}
			r := &configReader{}
			validateShadowRunnerConfig(&cfg, r)
			if tc.errContains == "" {
				if len(r.errors) != 0 {
					t.Fatalf("expected no errors, got %v", r.errors)
				}
				return
			}
			if len(r.errors) != 1 || !strings.Contains(r.errors[0].Error(), tc.errContains) {
				t.Fatalf("expected one error containing %q, got %v", tc.errContains, r.errors)
			}
		})
	}
}

// A scan client that is unset, the service's own client, or not admitted by
// KEY_MANAGER_AUDIENCE never stops the service: scan commands stay off with
// the reason (see services.NewShadowScanRunner).
func TestValidateShadowRunnerConfig_ScanClientNeverFailsStartup(t *testing.T) {
	for name, runner := range map[string]ShadowRunnerConfig{
		"no scan client":            {Enabled: true, Image: "img"},
		"scan client is IDP client": {Enabled: true, Image: "img", ClientID: "amp-api-client", ClientSecret: "s"},
		"audience does not admit":   {Enabled: true, Image: "img", ClientID: "amp-shadow-scan-client", ClientSecret: "s"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := Config{
				IDP:                      IDPConfig{ClientID: "amp-api-client"},
				ShadowRunner:             runner,
				KeyManagerConfigurations: KeyManagerConfigurations{Audience: []string{"amp-api-client"}},
			}
			r := &configReader{}
			validateShadowRunnerConfig(&cfg, r)
			if len(r.errors) != 0 {
				t.Fatalf("expected no errors, got %v", r.errors)
			}
		})
	}
}

func TestShadowRunnerClientConflicts(t *testing.T) {
	const scanClient = "amp-shadow-scan-client"
	tests := []struct {
		name     string
		runner   ShadowRunnerConfig
		idp      string
		audience []string
		want     []string
	}{
		{
			name:     "a scan client of its own the audience admits",
			runner:   ShadowRunnerConfig{ClientID: scanClient},
			idp:      "amp-api-client",
			audience: []string{"amp-api-client", scanClient},
		},
		{
			name:     "an audience prefix admits it",
			runner:   ShadowRunnerConfig{ClientID: scanClient},
			idp:      "amp-api-client",
			audience: []string{"amp-shadow-*"},
		},
		{
			name:     "no scan client is not a conflict",
			idp:      "amp-api-client",
			audience: []string{"amp-api-client"},
		},
		{
			name:     "the service's own client",
			runner:   ShadowRunnerConfig{ClientID: " amp-api-client "},
			idp:      "amp-api-client",
			audience: []string{"amp-api-client"},
			want:     []string{"not IDP_CLIENT_ID"},
		},
		{
			name:     "an audience that does not admit it",
			runner:   ShadowRunnerConfig{ClientID: scanClient},
			idp:      "amp-api-client",
			audience: []string{"amp-api-client"},
			want:     []string{"KEY_MANAGER_AUDIENCE must admit AMP_SHADOW_RUNNER_CLIENT_ID"},
		},
		{
			name:     "a resource is the audience instead",
			runner:   ShadowRunnerConfig{ClientID: scanClient, Resource: "urn:wso2:cloud"},
			idp:      "amp-api-client",
			audience: []string{"urn:wso2:cloud"},
		},
		{
			name:     "a bare wildcard admits nothing",
			runner:   ShadowRunnerConfig{ClientID: scanClient},
			idp:      "amp-api-client",
			audience: []string{"*", scanClient},
			want:     []string{"KEY_MANAGER_AUDIENCE"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{
				IDP:                      IDPConfig{ClientID: tc.idp},
				ShadowRunner:             tc.runner,
				KeyManagerConfigurations: KeyManagerConfigurations{Audience: tc.audience},
			}
			got := cfg.ShadowRunnerClientConflicts()
			if len(got) != len(tc.want) {
				t.Fatalf("ShadowRunnerClientConflicts() = %q, want %d entries containing %q", got, len(tc.want), tc.want)
			}
			for i, w := range tc.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("conflict %d = %q, want it to contain %q", i, got[i], w)
				}
			}
		})
	}
}

func TestShadowRunnerImage(t *testing.T) {
	// Published builds get the runner's own version and its digest, never their own tag.
	pinned := "ghcr.io/wso2/amp-agent-discovery-scanner:" + shadowRunnerVersion + "@" + shadowRunnerDigest
	tests := []struct {
		name    string
		env     string
		version string
		want    string
	}{
		{name: "the env wins, trimmed", env: " registry.example/r:1 ", version: "v1.1.0", want: "registry.example/r:1"},
		{name: "the env wins on a source build", env: "amp-agent-discovery-scanner:dev", version: "dev", want: "amp-agent-discovery-scanner:dev"},
		{name: "release", version: "v1.1.0", want: pinned},
		{name: "release candidate", version: "v1.1.0-rc1", want: pinned},
		{name: "calendar release", env: "   ", version: "v2026.11.0", want: pinned},
		{name: "nightly", version: "0.0.0-dev-20261201", want: pinned},
		{name: "nightly dry run", version: "0.0.0-dryrun-20261201-12345678", want: pinned},
		{name: "dev build", version: "0.0.0-snapshot-20261201-f9f5fc0", want: pinned},
		{name: "source build", version: "dev", want: ""},
		{name: "no version", version: "", want: ""},
		{name: "branch build", version: "main-abc1234", want: ""},
		{name: "no v prefix", version: "1.2.3", want: ""},
		{name: "two-part version", version: "v1.2", want: ""},
		{name: "unknown 0.0.0 kind", version: "0.0.0-local-20261201", want: ""},
		{name: "trailing text", version: "v1.2.3 latest", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shadowRunnerImage(tc.env, tc.version); got != tc.want {
				t.Errorf("shadowRunnerImage(%q, %q) = %q, want %q", tc.env, tc.version, got, tc.want)
			}
		})
	}
}

// The pinned version must be one agent_discovery_scanner_image_release.yaml
// publishes: the version in release-config.json, or an earlier one (including
// a pre-release of it) while the next runner is released. The workflow builds a version only once
// release-config.json names it on main, and its digest is known only after
// that, so release-config.json moves first and the pin follows.
func TestShadowRunnerVersionNotNewerThanReleaseConfig(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "release-config.json"))
	if err != nil {
		t.Fatalf("read release-config.json: %v", err)
	}
	var cfg struct {
		ShadowRunner struct {
			Version string `json:"version"`
		} `json:"agent-discovery-scanner"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse release-config.json: %v", err)
	}
	released, ok := runnerVersionCore(cfg.ShadowRunner.Version)
	if !ok {
		t.Fatalf("release-config.json \"agent-discovery-scanner\".version = %q is not X.Y.Z or X.Y.Z-<pre>",
			cfg.ShadowRunner.Version)
	}
	pinned, ok := runnerVersionCore(shadowRunnerVersion)
	if !ok {
		t.Fatalf("shadowRunnerVersion = %q is not X.Y.Z or X.Y.Z-<pre>", shadowRunnerVersion)
	}
	switch c := slices.Compare(pinned[:], released[:]); {
	case c > 0:
		t.Errorf("shadowRunnerVersion = %q is newer than release-config.json \"agent-discovery-scanner\".version = %q",
			shadowRunnerVersion, cfg.ShadowRunner.Version)
	case c == 0 && shadowRunnerVersion != cfg.ShadowRunner.Version && strings.Contains(cfg.ShadowRunner.Version, "-"):
		// The same X.Y.Z: a pre-release pin may move to its release, never the other way.
		t.Errorf("shadowRunnerVersion = %q is newer than release-config.json \"agent-discovery-scanner\".version = %q",
			shadowRunnerVersion, cfg.ShadowRunner.Version)
	}
}

// runnerVersionCore returns the X.Y.Z of a runner version, X.Y.Z or X.Y.Z-<pre>.
func runnerVersionCore(v string) ([3]int, bool) {
	var core [3]int
	m := regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.]+)?$`).FindStringSubmatch(v)
	if m == nil {
		return core, false
	}
	for i := range core {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return core, false
		}
		core[i] = n
	}
	return core, true
}

func TestLoadEnvs_ShadowRunnerEnabled(t *testing.T) {
	// loadEnvs replaces the package-level config; put it back afterwards.
	prevConfig, prevWorkload := config, agentWorkloadConfig
	t.Cleanup(func() { config, agentWorkloadConfig = prevConfig, prevWorkload })

	for k, v := range map[string]string{
		"OPEN_CHOREO_BASE_URL": "http://localhost/api/v1",
		"DB_HOST":              "localhost",
		"DB_USER":              "unit",
		"DB_PASSWORD":          "unit",
		"DB_NAME":              "unit",
	} {
		t.Setenv(k, v)
	}
	t.Setenv("AMP_SHADOW_RUNNER_ENABLED", "")
	t.Setenv("AMP_SHADOW_RUNNER_CLIENT_ID", "")
	t.Setenv("AMP_SHADOW_RUNNER_CLIENT_SECRET", "")
	loadEnvs()
	if config.ShadowRunner.Enabled {
		t.Errorf("ShadowRunner.Enabled = true, want false by default")
	}

	t.Setenv("AMP_SHADOW_RUNNER_ENABLED", "true")
	loadEnvs()
	if !config.ShadowRunner.Enabled {
		t.Errorf("ShadowRunner.Enabled = false, want true with AMP_SHADOW_RUNNER_ENABLED=true")
	}
	if config.ShadowRunner.ClientID != "" || config.ShadowRunner.ClientSecret != "" {
		t.Errorf("the scan client has a default; want none, and no fallback to IDP_CLIENT_ID")
	}

	t.Setenv("AMP_SHADOW_RUNNER_CLIENT_ID", " amp-shadow-scan-client ")
	t.Setenv("AMP_SHADOW_RUNNER_CLIENT_SECRET", "scan-secret")
	loadEnvs()
	if got := config.ShadowRunner.ClientID; got != "amp-shadow-scan-client" {
		t.Errorf("ShadowRunner.ClientID = %q, want %q", got, "amp-shadow-scan-client")
	}
	if config.ShadowRunner.ClientSecret != "scan-secret" {
		t.Errorf("ShadowRunner.ClientSecret was not read from AMP_SHADOW_RUNNER_CLIENT_SECRET")
	}
}

func TestLoadEnvs_ShadowAgentsEnabled(t *testing.T) {
	// loadEnvs replaces the package-level config; put it back afterwards.
	prevConfig, prevWorkload := config, agentWorkloadConfig
	t.Cleanup(func() { config, agentWorkloadConfig = prevConfig, prevWorkload })

	for k, v := range map[string]string{
		"OPEN_CHOREO_BASE_URL": "http://localhost/api/v1",
		"DB_HOST":              "localhost",
		"DB_USER":              "unit",
		"DB_PASSWORD":          "unit",
		"DB_NAME":              "unit",
	} {
		t.Setenv(k, v)
	}
	t.Setenv("SHADOW_AGENTS_ENABLED", "")
	// Scan command settings the checks would refuse: while the features are
	// off they are not checked, so loading the config does not exit.
	t.Setenv("AMP_SHADOW_RUNNER_RESOURCE", "not-a-uri")
	t.Setenv("AMP_SHADOW_RUNNER_AMP_URL", "ftp://scanner.example.com")
	loadEnvs()
	if config.ShadowAgentsEnabled {
		t.Errorf("ShadowAgentsEnabled = true, want false by default")
	}

	t.Setenv("AMP_SHADOW_RUNNER_RESOURCE", "")
	t.Setenv("AMP_SHADOW_RUNNER_AMP_URL", "")
	t.Setenv("SHADOW_AGENTS_ENABLED", "true")
	loadEnvs()
	if !config.ShadowAgentsEnabled {
		t.Errorf("ShadowAgentsEnabled = false, want true with SHADOW_AGENTS_ENABLED=true")
	}
}

func TestLoadEnvs_ShadowAgentsAllowPrivateEndpoints(t *testing.T) {
	// loadEnvs replaces the package-level config; put it back afterwards.
	prevConfig, prevWorkload := config, agentWorkloadConfig
	t.Cleanup(func() { config, agentWorkloadConfig = prevConfig, prevWorkload })

	for k, v := range map[string]string{
		"OPEN_CHOREO_BASE_URL": "http://localhost/api/v1",
		"DB_HOST":              "localhost",
		"DB_USER":              "unit",
		"DB_PASSWORD":          "unit",
		"DB_NAME":              "unit",
	} {
		t.Setenv(k, v)
	}
	t.Setenv("SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS", "")
	loadEnvs()
	if config.ShadowAgentsAllowPrivateEndpoints {
		t.Errorf("ShadowAgentsAllowPrivateEndpoints = true, want false by default")
	}

	t.Setenv("SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS", "true")
	loadEnvs()
	if !config.ShadowAgentsAllowPrivateEndpoints {
		t.Errorf("ShadowAgentsAllowPrivateEndpoints = false, want true with SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS=true")
	}
}

func TestLoadEnvs_ShadowRunnerOrgTokenEndpointEnabled(t *testing.T) {
	// loadEnvs replaces the package-level config; put it back afterwards.
	prevConfig, prevWorkload := config, agentWorkloadConfig
	t.Cleanup(func() { config, agentWorkloadConfig = prevConfig, prevWorkload })

	for k, v := range map[string]string{
		"OPEN_CHOREO_BASE_URL": "http://localhost/api/v1",
		"DB_HOST":              "localhost",
		"DB_USER":              "unit",
		"DB_PASSWORD":          "unit",
		"DB_NAME":              "unit",
	} {
		t.Setenv(k, v)
	}
	t.Setenv("AMP_SHADOW_RUNNER_ORG_TOKEN_ENDPOINT_ENABLED", "")
	loadEnvs()
	if !config.ShadowRunner.OrgTokenEndpointEnabled {
		t.Errorf("ShadowRunner.OrgTokenEndpointEnabled = false, want true by default")
	}

	t.Setenv("AMP_SHADOW_RUNNER_ORG_TOKEN_ENDPOINT_ENABLED", "false")
	loadEnvs()
	if config.ShadowRunner.OrgTokenEndpointEnabled {
		t.Errorf("ShadowRunner.OrgTokenEndpointEnabled = true, " +
			"want false with AMP_SHADOW_RUNNER_ORG_TOKEN_ENDPOINT_ENABLED=false")
	}
}

func TestLoadEnvs_ShadowAgentsMaxConcurrentUploads(t *testing.T) {
	// loadEnvs replaces the package-level config; put it back afterwards.
	prevConfig, prevWorkload := config, agentWorkloadConfig
	t.Cleanup(func() { config, agentWorkloadConfig = prevConfig, prevWorkload })

	for k, v := range map[string]string{
		"OPEN_CHOREO_BASE_URL": "http://localhost/api/v1",
		"DB_HOST":              "localhost",
		"DB_USER":              "unit",
		"DB_PASSWORD":          "unit",
		"DB_NAME":              "unit",
	} {
		t.Setenv(k, v)
	}
	t.Setenv("SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS", "")
	loadEnvs()
	if config.ShadowAgentsMaxConcurrentUploads != 2 {
		t.Errorf("ShadowAgentsMaxConcurrentUploads = %d, want 2 by default", config.ShadowAgentsMaxConcurrentUploads)
	}

	t.Setenv("SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS", "5")
	loadEnvs()
	if config.ShadowAgentsMaxConcurrentUploads != 5 {
		t.Errorf("ShadowAgentsMaxConcurrentUploads = %d, want 5", config.ShadowAgentsMaxConcurrentUploads)
	}
}

func TestValidateShadowAgentsMaxConcurrentUploads(t *testing.T) {
	for n, wantErr := range map[int]bool{-1: true, 0: true, 1: false, 2: false} {
		r := &configReader{}
		validateShadowAgentsMaxConcurrentUploads(&Config{ShadowAgentsMaxConcurrentUploads: n}, r)
		if gotErr := len(r.errors) > 0; gotErr != wantErr {
			t.Errorf("%d: errors = %v, want an error: %t", n, r.errors, wantErr)
		}
	}
}

func TestLoadEnvs_ShadowAgentsUploadLimits(t *testing.T) {
	// loadEnvs replaces the package-level config; put it back afterwards.
	prevConfig, prevWorkload := config, agentWorkloadConfig
	t.Cleanup(func() { config, agentWorkloadConfig = prevConfig, prevWorkload })

	for k, v := range map[string]string{
		"OPEN_CHOREO_BASE_URL": "http://localhost/api/v1",
		"DB_HOST":              "localhost",
		"DB_USER":              "unit",
		"DB_PASSWORD":          "unit",
		"DB_NAME":              "unit",
	} {
		t.Setenv(k, v)
	}
	t.Setenv("SHADOW_AGENTS_INVENTORY_UPLOADS_PER_HOUR", "")
	t.Setenv("SHADOW_AGENTS_RESULT_UPLOADS_PER_HOUR", "")
	t.Setenv("SHADOW_AGENTS_MAX_STORED_AGENTS", "")
	t.Setenv("SHADOW_AGENTS_SCANS_PER_HOUR", "")
	t.Setenv("SHADOW_AGENTS_SCANS_KEPT_PER_SOURCE", "")
	loadEnvs()
	if config.ShadowAgentsScansKeptPerSource != 50 {
		t.Errorf("ShadowAgentsScansKeptPerSource = %d, want 50 by default", config.ShadowAgentsScansKeptPerSource)
	}
	if config.ShadowAgentsScansPerHour != 10 {
		t.Errorf("ShadowAgentsScansPerHour = %d, want 10 by default", config.ShadowAgentsScansPerHour)
	}
	if config.ShadowAgentsMaxStoredAgents != 50000 {
		t.Errorf("ShadowAgentsMaxStoredAgents = %d, want 50000 by default", config.ShadowAgentsMaxStoredAgents)
	}
	if config.ShadowAgentsInventoryUploadsPerHour != 10 {
		t.Errorf("ShadowAgentsInventoryUploadsPerHour = %d, want 10 by default", config.ShadowAgentsInventoryUploadsPerHour)
	}
	if config.ShadowAgentsResultUploadsPerHour != 30 {
		t.Errorf("ShadowAgentsResultUploadsPerHour = %d, want 30 by default", config.ShadowAgentsResultUploadsPerHour)
	}

	t.Setenv("SHADOW_AGENTS_INVENTORY_UPLOADS_PER_HOUR", "4")
	t.Setenv("SHADOW_AGENTS_RESULT_UPLOADS_PER_HOUR", "50")
	t.Setenv("SHADOW_AGENTS_MAX_STORED_AGENTS", "1000")
	t.Setenv("SHADOW_AGENTS_SCANS_PER_HOUR", "25")
	t.Setenv("SHADOW_AGENTS_SCANS_KEPT_PER_SOURCE", "5")
	loadEnvs()
	if config.ShadowAgentsScansKeptPerSource != 5 {
		t.Errorf("ShadowAgentsScansKeptPerSource = %d, want 5", config.ShadowAgentsScansKeptPerSource)
	}
	if config.ShadowAgentsScansPerHour != 25 {
		t.Errorf("ShadowAgentsScansPerHour = %d, want 25", config.ShadowAgentsScansPerHour)
	}
	if config.ShadowAgentsMaxStoredAgents != 1000 {
		t.Errorf("ShadowAgentsMaxStoredAgents = %d, want 1000", config.ShadowAgentsMaxStoredAgents)
	}
	if config.ShadowAgentsInventoryUploadsPerHour != 4 {
		t.Errorf("ShadowAgentsInventoryUploadsPerHour = %d, want 4", config.ShadowAgentsInventoryUploadsPerHour)
	}
	if config.ShadowAgentsResultUploadsPerHour != 50 {
		t.Errorf("ShadowAgentsResultUploadsPerHour = %d, want 50", config.ShadowAgentsResultUploadsPerHour)
	}
}

func TestValidateShadowAgentsUploadLimits(t *testing.T) {
	for _, tc := range []struct {
		inventory, results, stored, scans, kept int
		wantErrs                                int
	}{
		{10, 30, 50000, 10, 50, 0},
		{1, 1, 1, 1, 1, 0},
		{0, 30, 50000, 10, 50, 1},
		{10, 0, 50000, 10, 50, 1},
		{10, 30, 0, 10, 50, 1},
		{10, 30, 50000, 0, 50, 1},
		{10, 30, 50000, 10, 0, 1},
		{-1, -1, -1, -1, -1, 5},
	} {
		r := &configReader{}
		validateShadowAgentsUploadLimits(&Config{
			ShadowAgentsInventoryUploadsPerHour: tc.inventory, ShadowAgentsResultUploadsPerHour: tc.results,
			ShadowAgentsMaxStoredAgents: tc.stored, ShadowAgentsScansPerHour: tc.scans,
			ShadowAgentsScansKeptPerSource: tc.kept,
		}, r)
		if len(r.errors) != tc.wantErrs {
			t.Errorf("inventory %d, results %d, stored %d, scans %d, kept %d: errors = %v, want %d",
				tc.inventory, tc.results, tc.stored, tc.scans, tc.kept, r.errors, tc.wantErrs)
		}
	}
}

func TestImagePinnedByDigest(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	tests := map[string]bool{
		"ghcr.io/wso2/amp-agent-discovery-scanner:0.1.1@" + digest: true,
		"registry.example/r@" + digest:                             true,
		"amp-agent-discovery-scanner:dev":                          false,
		"registry.example/r:1":                                     false,
		"registry.example/r:1@sha256:abc":                          false,
		"registry.example/r:1@sha256:" + strings.Repeat("A", 64):   false,
		"registry.example/r:1@" + digest + "x":                     false,
		"":                                                         false,
	}
	for image, want := range tests {
		if got := imagePinnedByDigest(image); got != want {
			t.Errorf("imagePinnedByDigest(%q) = %v, want %v", image, got, want)
		}
	}
	if !imagePinnedByDigest(shadowRunnerImage("", "v1.1.0")) {
		t.Errorf("the default image of a published build is not pinned by digest")
	}
}

// The Helm chart pins the same image as a published build, or an install by
// Helm and one without it run different scanners.
func TestShadowRunnerImageMatchesHelmChart(t *testing.T) {
	chart := filepath.Join("..", "..", "deployments", "helm-charts", "wso2-agent-manager")

	data, err := os.ReadFile(filepath.Join(chart, "values.yaml"))
	if err != nil {
		t.Fatalf("read values.yaml: %v", err)
	}
	var values struct {
		AgentManagerService struct {
			Config struct {
				ShadowRunner struct {
					Image struct {
						Repository string `yaml:"repository"`
						Tag        string `yaml:"tag"`
						Digest     string `yaml:"digest"`
					} `yaml:"image"`
				} `yaml:"shadowRunner"`
			} `yaml:"config"`
		} `yaml:"agentManagerService"`
	}
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatalf("parse values.yaml: %v", err)
	}
	img := values.AgentManagerService.Config.ShadowRunner.Image
	if img.Repository != shadowRunnerRepository || img.Tag != shadowRunnerVersion || img.Digest != shadowRunnerDigest {
		t.Errorf("values.yaml shadowRunner.image = %s:%s@%s, want %s:%s@%s; bump them together",
			img.Repository, img.Tag, img.Digest, shadowRunnerRepository, shadowRunnerVersion, shadowRunnerDigest)
	}

	data, err = os.ReadFile(filepath.Join(chart, "values.schema.json"))
	if err != nil {
		t.Fatalf("read values.schema.json: %v", err)
	}
	type defaultOnly struct {
		Default string `json:"default"`
	}
	var schema struct {
		Properties struct {
			AgentManagerService struct {
				Properties struct {
					Config struct {
						Properties struct {
							ShadowRunner struct {
								Properties struct {
									Image struct {
										Properties struct {
											Repository defaultOnly `json:"repository"`
											Tag        defaultOnly `json:"tag"`
											Digest     defaultOnly `json:"digest"`
										} `json:"properties"`
									} `json:"image"`
								} `json:"properties"`
							} `json:"shadowRunner"`
						} `json:"properties"`
					} `json:"config"`
				} `json:"properties"`
			} `json:"agentManagerService"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatalf("parse values.schema.json: %v", err)
	}
	def := schema.Properties.AgentManagerService.Properties.Config.Properties.ShadowRunner.Properties.Image.Properties
	if def.Repository.Default != shadowRunnerRepository || def.Tag.Default != shadowRunnerVersion || def.Digest.Default != shadowRunnerDigest {
		t.Errorf("values.schema.json shadowRunner.image defaults = %s:%s@%s, want %s:%s@%s; bump them together",
			def.Repository.Default, def.Tag.Default, def.Digest.Default,
			shadowRunnerRepository, shadowRunnerVersion, shadowRunnerDigest)
	}
}

func TestLoadEnvs_ShadowAgentsScanLimits(t *testing.T) {
	// loadEnvs replaces the package-level config; put it back afterwards.
	prevConfig, prevWorkload := config, agentWorkloadConfig
	t.Cleanup(func() { config, agentWorkloadConfig = prevConfig, prevWorkload })

	for k, v := range map[string]string{
		"OPEN_CHOREO_BASE_URL": "http://localhost/api/v1",
		"DB_HOST":              "localhost",
		"DB_USER":              "unit",
		"DB_PASSWORD":          "unit",
		"DB_NAME":              "unit",
	} {
		t.Setenv(k, v)
	}
	t.Setenv("AGENT_DISCOVERY_AI_PLATFORM_SCAN_SLOTS", "")
	t.Setenv("AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG", "")
	t.Setenv("AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG_BUSY", "")
	loadEnvs()
	if config.AgentDiscoveryAIPlatformScanSlots != 4 || config.AgentDiscoveryAIPlatformScanSourcesPerOrg != 2 ||
		config.AgentDiscoveryAIPlatformScanSourcesPerOrgBusy != 1 {
		t.Errorf("scan slots, org limit, busy limit = %d, %d, %d, want 4, 2, 1 by default", config.AgentDiscoveryAIPlatformScanSlots,
			config.AgentDiscoveryAIPlatformScanSourcesPerOrg, config.AgentDiscoveryAIPlatformScanSourcesPerOrgBusy)
	}

	t.Setenv("AGENT_DISCOVERY_AI_PLATFORM_SCAN_SLOTS", "3")
	t.Setenv("AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG", "4")
	t.Setenv("AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG_BUSY", "2")
	loadEnvs()
	if config.AgentDiscoveryAIPlatformScanSlots != 3 || config.AgentDiscoveryAIPlatformScanSourcesPerOrg != 4 ||
		config.AgentDiscoveryAIPlatformScanSourcesPerOrgBusy != 2 {
		t.Errorf("scan slots, org limit, busy limit = %d, %d, %d, want 3, 4, 2", config.AgentDiscoveryAIPlatformScanSlots,
			config.AgentDiscoveryAIPlatformScanSourcesPerOrg, config.AgentDiscoveryAIPlatformScanSourcesPerOrgBusy)
	}
}

func TestValidateShadowAgentsScanLimits(t *testing.T) {
	for _, tc := range []struct {
		slots, limit, busy int
		wantErrs           int
	}{
		{8, 2, 1, 0},
		{1, 1, 1, 0},
		{0, 2, 1, 1},
		{8, 0, 1, 2}, // the busy limit is also above the usual one
		{8, 2, 0, 1},
		{8, 2, 3, 1},
		{-1, -1, -1, 3},
	} {
		r := &configReader{}
		validateShadowAgentsScanLimits(&Config{
			AgentDiscoveryAIPlatformScanSlots: tc.slots, AgentDiscoveryAIPlatformScanSourcesPerOrg: tc.limit,
			AgentDiscoveryAIPlatformScanSourcesPerOrgBusy: tc.busy,
		}, r)
		if len(r.errors) != tc.wantErrs {
			t.Errorf("slots %d, limit %d, busy %d: errors = %v, want %d", tc.slots, tc.limit, tc.busy, r.errors, tc.wantErrs)
		}
	}
}

func TestLoadEnvs_ShadowAgentsTimeLimits(t *testing.T) {
	// loadEnvs replaces the package-level config; put it back afterwards.
	prevConfig, prevWorkload := config, agentWorkloadConfig
	t.Cleanup(func() { config, agentWorkloadConfig = prevConfig, prevWorkload })

	for k, v := range map[string]string{
		"OPEN_CHOREO_BASE_URL": "http://localhost/api/v1",
		"DB_HOST":              "localhost",
		"DB_USER":              "unit",
		"DB_PASSWORD":          "unit",
		"DB_NAME":              "unit",
	} {
		t.Setenv(k, v)
	}
	names := []string{
		"AGENT_DISCOVERY_AI_PLATFORM_API_CALL_TIMEOUT", "AGENT_DISCOVERY_AI_PLATFORM_SOURCE_TIME_LIMIT",
		"AGENT_DISCOVERY_AI_PLATFORM_GOOGLE_SOURCE_TIME_LIMIT", "AGENT_DISCOVERY_AI_PLATFORM_BEDROCK_SOURCE_TIME_LIMIT",
		"AGENT_DISCOVERY_AI_PLATFORM_SCAN_TIME_LIMIT",
	}
	got := func() []time.Duration {
		return []time.Duration{
			config.AgentDiscoveryAIPlatformAPICallTimeout, config.AgentDiscoveryAIPlatformSourceTimeLimit,
			config.AgentDiscoveryAIPlatformGoogleSourceTimeLimit, config.AgentDiscoveryAIPlatformBedrockSourceTimeLimit,
			config.AgentDiscoveryAIPlatformScanTimeLimit,
		}
	}
	for _, n := range names {
		t.Setenv(n, "")
	}
	loadEnvs()
	want := []time.Duration{30 * time.Second, 10 * time.Minute, 15 * time.Minute, 20 * time.Minute, time.Hour}
	if !slices.Equal(got(), want) {
		t.Errorf("time limits = %v, want %v by default", got(), want)
	}

	for i, v := range []string{"45s", "5m", "7m30s", "1h", "2h"} {
		t.Setenv(names[i], v)
	}
	loadEnvs()
	want = []time.Duration{45 * time.Second, 5 * time.Minute, 7*time.Minute + 30*time.Second, time.Hour, 2 * time.Hour}
	if !slices.Equal(got(), want) {
		t.Errorf("time limits = %v, want %v", got(), want)
	}
}

func TestReadShadowCount(t *testing.T) {
	for _, tc := range []struct {
		value   string
		enabled bool
		want    int
		wantErr bool
	}{
		{"", true, 4, false},
		{"3", true, 3, false},
		{"abc", true, 0, true},
		{"", false, 4, false},
		{"3", false, 3, false},
		{"abc", false, 4, false},
	} {
		t.Setenv("AGENT_DISCOVERY_TEST_COUNT", tc.value)
		r := &configReader{}
		got := readShadowCount(r, tc.enabled, "AGENT_DISCOVERY_TEST_COUNT", 4)
		if got != tc.want || (len(r.errors) > 0) != tc.wantErr {
			t.Errorf("%q (enabled %v) = %v, errors %v; want %v, error %v", tc.value, tc.enabled, got, r.errors, tc.want, tc.wantErr)
		}
	}
}

func TestReadShadowDuration(t *testing.T) {
	for _, tc := range []struct {
		value   string
		enabled bool
		want    time.Duration
		wantErr bool
	}{
		{"", true, time.Minute, false},
		{"90s", true, 90 * time.Second, false},
		{"0s", true, time.Minute, true},
		{"-5m", true, time.Minute, true},
		{"10", true, time.Minute, true},
		{"soon", true, time.Minute, true},
		{"soon", false, time.Minute, false},
	} {
		t.Setenv("SHADOW_AGENTS_TEST_TIME_LIMIT", tc.value)
		r := &configReader{}
		got := readShadowDuration(r, tc.enabled, "SHADOW_AGENTS_TEST_TIME_LIMIT", time.Minute)
		if got != tc.want || (len(r.errors) > 0) != tc.wantErr {
			t.Errorf("%q (enabled %v) = %v, errors %v; want %v, error %v", tc.value, tc.enabled, got, r.errors, tc.want, tc.wantErr)
		}
	}
}
