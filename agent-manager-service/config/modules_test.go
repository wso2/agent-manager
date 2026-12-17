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

package config

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var knownModules = []string{"ai-gateway", "ai-hub", "observability"}

// loadModules loads an amp.yaml holding doc, with AMP_MODULES unset.
func loadModules(t *testing.T, doc string) {
	t.Helper()
	t.Setenv(ModulesEnv, "")
	path := filepath.Join(t.TempDir(), "amp.yaml")
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
	require.NoError(t, Load(path))
}

func TestModulesOnUsesDeclaredList(t *testing.T) {
	loadModules(t, "modules:\n  - name: observability\n")
	on, err := ModulesOn([]string{"ai-gateway"}, knownModules)
	require.NoError(t, err)
	assert.Equal(t, []string{"observability"}, on)
}

func TestModulesOnFallsBackToDefaults(t *testing.T) {
	loadModules(t, "log:\n  level: INFO\n")
	on, err := ModulesOn([]string{"ai-gateway"}, knownModules)
	require.NoError(t, err)
	assert.Equal(t, []string{"ai-gateway"}, on)
}

func TestModulesOnEmptyListMeansNone(t *testing.T) {
	loadModules(t, "modules: []\n")
	on, err := ModulesOn([]string{"ai-gateway"}, knownModules)
	require.NoError(t, err)
	assert.Empty(t, on)

	t.Setenv(ModulesEnv, "none")
	on, err = ModulesOn([]string{"ai-gateway"}, knownModules)
	require.NoError(t, err)
	assert.Empty(t, on)
}

func TestModulesOnRejectsUnknown(t *testing.T) {
	loadModules(t, "modules: [ai-gatway]\n")
	_, err := ModulesOn(nil, knownModules)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown module "ai-gatway"`)
	assert.Contains(t, err.Error(), "known: ai-gateway, ai-hub, observability")
}

// captureLogs sends slog's default logger to a buffer for the test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// A product module this binary doesn't have (amp-core reading the full
// distribution's amp.yaml) is skipped with a warning; a typo is still an
// error.
func TestModulesOnSkipsModuleNotCompiledIn(t *testing.T) {
	logs := captureLogs(t)
	loadModules(t, "modules: [ai-gateway, observability]\n")
	on, err := ModulesOn(nil, nil)
	require.NoError(t, err)
	assert.Empty(t, on)
	assert.Contains(t, logs.String(), "ai-gateway")
	assert.Contains(t, logs.String(), "observability")

	loadModules(t, "modules: [ai-gateway, ai-gatway]\n")
	_, err = ModulesOn(nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown module "ai-gatway"`)
}

func TestModulesEnvOverridesFile(t *testing.T) {
	loadModules(t, "modules: [ai-gateway]\n")
	t.Setenv(ModulesEnv, "observability,ai-hub")
	on, err := ModulesOn(nil, knownModules)
	require.NoError(t, err)
	assert.Equal(t, []string{"ai-hub", "observability"}, on, "sorted")
}

func TestModuleEntryRejectsEnabledKey(t *testing.T) {
	_, _, err := parseConfigFile([]byte("modules:\n  - name: ai-gateway\n    enabled: false\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown key "enabled" (want name, config)`)
}

func TestModulesEnvRejectsState(t *testing.T) {
	_, err := parseModulesEnv("ai-gateway=off")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"ai-gateway=off"`)
}

// A module the modules list leaves off keeps its settings in amp.yaml unused:
// the Compose stack ships one file for every distribution and AMP_MODULES.
func TestOffModuleConfigIsIgnored(t *testing.T) {
	reloadAfter(t)
	loadModules(t, `modules:
  - name: ai-gateway
  - name: observability
    config:
      otlp-endpoint: http://localhost:4318
      query-url: http://localhost:9098
`)
	t.Setenv(ModulesEnv, "ai-gateway")
	on, err := ModulesOn(nil, knownModules)
	require.NoError(t, err)
	assert.Equal(t, []string{"ai-gateway"}, on, "observability is off")
	fileMu.RLock()
	defer fileMu.RUnlock()
	assert.Empty(t, unknownKeys(fileVars), "an off module's settings are not unknown keys")
}

// composeFile is the amp.yaml the Compose stack ships.
const composeFile = "../../deployments/compose/amp.yaml"

// composeStack is what docker-compose.yml works out from .env for amp-api,
// and the amp.yaml setting each one fills, with its default.
var composeStack = []struct{ env, key, def, set string }{
	{"STACK_THUNDER_PUBLIC_URL", "THUNDER_BASE_URL", "http://thunder.amp.localhost:8080", "http://idp.amp.localhost:8081"},
	{"STACK_THUNDER_DIAL", "THUNDER_RESOLVE_TO_HOST", "thunder:8080", "thunder:8081"},
	{"STACK_CONSOLE_ORIGIN", "CORS_ALLOWED_ORIGIN", "http://localhost:3000", "http://localhost:3001"},
	{"STACK_INTERNAL_URL", "CONSOLE_GATEWAY_CONTROL_PLANE_URL", "https://localhost:9243", "https://localhost:9244"},
	{"STACK_INTERNAL_URL", "CONSOLE_PORTAL_CONTROL_PLANE_URL", "https://localhost:9243", "https://localhost:9244"},
	{"STACK_GATEWAY_VHOST", ModuleConfigKey("ai-gateway", "default_gateway_vhost"), "http://default-default.gateway.localhost:19080", "http://gw.example.localhost:19081"},
	{"STACK_OTLP_URL", ModuleConfigKey("observability", "otlp-endpoint"), "http://localhost:4318", "http://localhost:4319"},
	{"STACK_QUERY_URL", ModuleConfigKey("observability", "query-url"), "http://localhost:9098", "http://localhost:9099"},
	{"STACK_GATEWAY_SPAN_KEYS_FILE", ModuleConfigKey("ai-gateway", "span_keys_file"), "", "/amp/gateway-keys/jwks.json"},
	{"STACK_GATEWAY_SPAN_KEY_FILE", ModuleConfigKey("ai-gateway", "default_gateway_span_key_file"), "", "/amp/gateway-span-key/span-key"},
	{"STACK_SHADOW_SCANNER_IMAGE", ModuleConfigKey("shadow-ai-discovery", "scanner_image"), "amp-agent-discovery-scanner:dev", "registry.example.com/scanner:1.0.0"},
}

// loadComposeFile loads the shipped amp.yaml with stack as the STACK_*
// variables and want's keys and AMP_MODULES unset.
func loadComposeFile(t *testing.T, want map[string]string, stack map[string]string) {
	t.Helper()
	for k := range want {
		t.Setenv(k, "")
		require.NoError(t, os.Unsetenv(k))
	}
	for _, s := range composeStack {
		t.Setenv(s.env, stack[s.env])
		if _, ok := stack[s.env]; !ok {
			require.NoError(t, os.Unsetenv(s.env))
		}
	}
	// Generated on first start; the test has no secrets volume.
	t.Setenv("THUNDER_CLIENT_SECRET", "x")
	t.Setenv(FileEnv, "")
	t.Setenv(ModulesEnv, "")
	require.NoError(t, os.Unsetenv(ModulesEnv))
	require.NoError(t, Load(composeFile))
}

// The Compose stack's amp-api is configured by its amp.yaml: it holds what
// the service's environment used to set, reading what Compose works out
// from .env from the STACK_* variables, and serves every distribution.
func TestComposeConfigFile(t *testing.T) {
	reloadAfter(t)
	want := map[string]string{
		"SERVER_PUBLIC_URL":    "http://localhost:9000",
		"INTERNAL_SERVER_PORT": "9243",
		"AUTH_MODE":            "file",
		"FILE_AUTH_USERS_PATH": "/amp/fileauth/users.yaml",
		"EVENTS_MODE":          "embedded",
		ModuleConfigKey("ai-gateway", "default_gateway_name"):     "default",
		ModuleConfigKey("ai-gateway", "a2a_card_fetch_dial_addr"): "gateway-runtime:19080",
	}
	for _, s := range composeStack {
		want[s.key] = s.def
	}
	loadComposeFile(t, want, nil)
	for k, v := range want {
		assert.Equal(t, v, Value(k), k)
	}
	on, err := ModulesOn(nil, knownModules)
	require.NoError(t, err)
	assert.Equal(t, []string{"ai-gateway", "ai-hub", "observability"}, on, "the file's list")

	// What Compose works out from .env wins over the defaults.
	stack := map[string]string{}
	for _, s := range composeStack {
		stack[s.env] = s.set
	}
	loadComposeFile(t, want, stack)
	for _, s := range composeStack {
		assert.Equal(t, stack[s.env], Value(s.key), s.key)
	}

	// docker-compose.yml turns on ai-gateway and the modules COMPOSE_PROFILES
	// names, a trailing comma when it names none; AMP_MODULES=none turns
	// everything off.
	t.Setenv(ModulesEnv, "ai-gateway,")
	on, err = ModulesOn(nil, knownModules)
	require.NoError(t, err)
	assert.Equal(t, []string{"ai-gateway"}, on, "no profiles")
	t.Setenv(ModulesEnv, "ai-gateway,observability,ai-hub")
	on, err = ModulesOn(nil, knownModules)
	require.NoError(t, err)
	assert.Equal(t, []string{"ai-gateway", "ai-hub", "observability"}, on, "both profiles")
	t.Setenv(ModulesEnv, "none")
	on, err = ModulesOn(nil, knownModules)
	require.NoError(t, err)
	assert.Empty(t, on, "amp-off")
}

// amp-core reads the same amp.yaml with no modules compiled in: it starts
// with none on and says which listed modules it doesn't have.
func TestComposeConfigFileOnCore(t *testing.T) {
	reloadAfter(t)
	logs := captureLogs(t)
	loadComposeFile(t, nil, nil)
	on, err := ModulesOn(nil, nil)
	require.NoError(t, err)
	assert.Empty(t, on)
	assert.Contains(t, logs.String(), "ai-gateway")
}
