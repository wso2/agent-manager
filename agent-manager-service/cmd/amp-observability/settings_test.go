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

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/backends"
)

// docRow is a setting's row in the settings table of
// docs/platform/observability.md.
func docRow(s backends.Setting) string {
	def := ""
	if s.Default != "" {
		def = "`" + s.Default + "`"
	}
	desc := strings.ReplaceAll(s.Description, "|", `\|`)
	if s.Secret {
		desc += " **Secret.**"
	}
	return fmt.Sprintf("| `%s` | `%s` | %s | %s |", s.Key, backends.EnvName(s.Key), def, desc)
}

// TestDocListsEverySetting: the data-plane settings table in
// docs/platform/observability.md is the binary's list, row for row.
func TestDocListsEverySetting(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "platform", "observability.md"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		switch {
		case line == "| Key | Environment | Default | Description |":
			in = true
		case in && strings.HasPrefix(line, "|---"):
		case in && strings.HasPrefix(line, "| `"):
			got = append(got, line)
		case in:
			in = false
		}
	}
	want := make([]string, 0, len(settings()))
	for _, s := range settings() {
		want = append(want, docRow(s))
	}
	if len(got) != len(want) {
		t.Errorf("the doc's table has %d rows, the binary %d settings", len(got), len(want))
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Errorf("row %d:\n doc:    %s\n binary: %s", i+1, got[i], want[i])
		}
	}
}

// shippedSettings is the observability.yaml both Compose files hand to
// observability-init.
var shippedSettings = filepath.Join("..", "..", "..", "deployments", "compose", "observability.yaml")

// TestShippedSettingsFileLoads: the shipped observability.yaml loads with the
// binary's loader, so it holds only known keys and no password, and its
// commented-out keys are known too. It sets no one-machine value, which
// hybrid mode would inherit.
func TestShippedSettingsFileLoads(t *testing.T) {
	clearSettings(t)
	config, err := loadSettings(shippedSettings, settings())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"clickhouse.url":                       "http://clickhouse:8123",
		"controller.allowed_origins":           "",
		"controller.core_insecure_skip_verify": "",
	} {
		if got := config(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	b, err := os.ReadFile(shippedSettings)
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, s := range settings() {
		known[s.Key] = !s.Secret
	}
	// Each commented-out key, uncommented in place, loads: it is known and
	// no secret, and sits under its section.
	uncommented := filepath.Join(t.TempDir(), "observability.yaml")
	if err := os.WriteFile(uncommented, regexp.MustCompile(`(?m)^( *)#([a-z_]+:)`).ReplaceAll(b, []byte("$1$2")), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := readSettingsFile(uncommented, settings())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 8 {
		t.Errorf("uncommented, the file sets %d keys, want its commented-out ones too", len(all))
	}
	for key := range all {
		if !known[key] {
			t.Errorf("a comment names %s, which the file may not hold", key)
		}
	}
}

// TestInitWithTheShippedSettingsFile: init with the shipped file gives
// observability-controller the file's values. Beside amp-api the Compose file's
// variables set the one-machine values; in hybrid mode, with controller.core_host
// uncommented, it stands for the addresses and the certificate is checked.
func TestInitWithTheShippedSettingsFile(t *testing.T) {
	b, err := os.ReadFile(shippedSettings)
	if err != nil {
		t.Fatal(err)
	}
	hybrid := filepath.Join(t.TempDir(), "observability.yaml")
	edited := regexp.MustCompile(`(?m)^( *)#(core_host:)`).ReplaceAll(b, []byte("$1$2"))
	if err := os.WriteFile(hybrid, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, file string
		env, want  map[string]string
	}{
		{"beside amp-api", shippedSettings, map[string]string{
			"MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL":               "wss://amp-api:9243/api/internal/v1/ws/observability/connect",
			"MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL":                  "http://amp-api:8080/auth/external/jwks.json",
			"MODULE_OBSERVABILITY_CONTROLLER_CREDENTIAL_FILE":           "/amp/credential/observability-controller",
			"MODULE_OBSERVABILITY_CONTROLLER_ALLOWED_ORIGINS":           "http://localhost:9000,http://localhost:3000",
			"MODULE_OBSERVABILITY_CONTROLLER_CORE_INSECURE_SKIP_VERIFY": "true",
		}, map[string]string{
			"controller.core_host":                 "",
			"controller.channel_url":               "wss://amp-api:9243/api/internal/v1/ws/observability/connect",
			"controller.keys_url":                  "http://amp-api:8080/auth/external/jwks.json",
			"controller.credential_file":           "/amp/credential/observability-controller",
			"controller.allowed_origins":           "http://localhost:9000,http://localhost:3000",
			"controller.core_insecure_skip_verify": "true",
		}},
		{"hybrid mode", hybrid, map[string]string{
			"MODULE_OBSERVABILITY_CONTROLLER_CREDENTIAL_FILE": "/run/secrets/observability-controller-credential",
		}, map[string]string{
			"controller.core_host":                 "amp.example.com",
			"controller.channel_url":               "wss://amp.example.com:9243/api/internal/v1/ws/observability/connect",
			"controller.keys_url":                  "https://amp.example.com/auth/external/jwks.json",
			"controller.credential_file":           "/run/secrets/observability-controller-credential",
			"controller.allowed_origins":           "https://amp.example.com",
			"controller.core_insecure_skip_verify": "false",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearSettings(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			dir := t.TempDir()
			if err := run(context.Background(), []string{"init", dir, "--config", tc.file}, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
			clearSettings(t)
			file, err := loadSettings(filepath.Join(dir, "controller", "settings.yaml"), settings())
			if err != nil {
				t.Fatal(err)
			}
			// As serve reads them.
			config, err := coreHostDefaults(file)
			if err != nil {
				t.Fatal(err)
			}
			tc.want["clickhouse.url"] = "http://clickhouse:8123"
			for key, want := range tc.want {
				if got := config(key); got != want {
					t.Errorf("controller's %s = %q, want %q", key, got, want)
				}
			}
		})
	}
}
