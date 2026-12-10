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
