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
package configdocs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	_ "github.com/wso2/agent-manager/agent-manager-service/ampinit" // registers amp init's settings
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/all"
	_ "github.com/wso2/agent-manager/agent-manager-service/vault/hashicorp" // registers the HashiCorp Vault vault's settings
	_ "github.com/wso2/agent-manager/agent-manager-service/vault/openbao"   // registers the OpenBao vault's settings
)

// TestEverySettingIsDocumented: config.Settings documents exactly the
// settings the server and amp init read.
func TestEverySettingIsDocumented(t *testing.T) {
	t.Setenv(config.FileEnv, "")
	t.Chdir(t.TempDir())
	require.NoError(t, config.LoadUnchecked(""))
	known := config.KnownKeys()

	documented := map[string]bool{}
	for _, s := range config.Settings {
		assert.False(t, documented[s.Key], "documented twice: %s", s.Key)
		documented[s.Key] = true
		assert.NotEmpty(t, s.Description, s.Key)
		assert.NotEmpty(t, s.Group, s.Key)
	}
	var missing, stale []string
	for _, k := range known {
		if !documented[k] && !strings.HasPrefix(k, config.ModulePrefix) {
			missing = append(missing, k)
		}
	}
	for k := range documented {
		if !slices.Contains(known, k) && !strings.HasPrefix(k, config.ConsolePrefix) {
			stale = append(stale, k)
		}
	}
	slices.Sort(stale)
	assert.Empty(t, missing, "settings read but not in config.Settings")
	assert.Empty(t, stale, "config.Settings rows no setting reads")
}

// TestReferenceIsCurrent: docs/platform/configuration.md is what Render
// writes; run `make config-docs` after changing a setting.
func TestReferenceIsCurrent(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "platform", "configuration.md"))
	require.NoError(t, err)
	assert.Equal(t, string(want), Render(), "run make config-docs")
}

// TestReferenceSaysWhatGoesWhere: the reference tells the reader which
// workloads' settings are not in amp.yaml, and where they are.
func TestReferenceSaysWhatGoesWhere(t *testing.T) {
	got := Render()
	_, section, ok := strings.Cut(got, "## What goes in amp.yaml, and what doesn't")
	require.True(t, ok, "no \"What goes in amp.yaml, and what doesn't\" section")
	section, _, _ = strings.Cut(section, "\n## ")
	for _, want := range []string{
		"ThunderID", "THUNDER_PUBLIC_URL", "thunder/entrypoint.sh",
		"bundled gateway", "GATEWAY_", "gateway/render.sh", "config.toml",
		"observability data plane", "observability.yaml", "otlp_endpoint", "controller_url",
		"COMPOSE_PROFILES", "BUNDLED_GATEWAY", "BUNDLED_CLICKHOUSE",
		"AMP_CONFIG", "AMP_DATA_DIR", "AMP_MODULES", "STACK_",
	} {
		assert.Contains(t, section, want)
	}
}

// TestAdvancedSettingsAreMarked: a row is marked Advanced when its
// setting is, and only then.
func TestAdvancedSettingsAreMarked(t *testing.T) {
	rows := map[string]string{}
	for _, line := range strings.Split(Render(), "\n") {
		if strings.HasPrefix(line, "| `") {
			cell, _, _ := strings.Cut(strings.TrimPrefix(line, "| `"), "`")
			rows[cell] = line
		}
	}
	marked := func(line string) bool { return strings.Contains(line, "**Advanced.**") }
	advanced := 0
	for _, s := range config.Settings {
		line, ok := rows[s.Key]
		require.True(t, ok, s.Key)
		assert.Equal(t, s.Advanced, marked(line), s.Key)
		if s.Advanced {
			advanced++
		}
	}
	assert.NotZero(t, advanced)
	for _, m := range modkit.Registered() {
		man := m.Manifest()
		for _, s := range man.Settings {
			line, ok := rows[strings.ToLower(s.Key)]
			require.True(t, ok, s.Key)
			assert.Equal(t, s.Advanced, marked(line), man.Name+" "+s.Key)
		}
	}
}
