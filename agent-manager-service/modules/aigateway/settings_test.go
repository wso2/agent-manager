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
package aigateway

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwinit"
)

// TestEverySettingIsDocumented: the manifest's Settings are exactly the keys
// the module reads, so the configuration reference stays complete.
func TestEverySettingIsDocumented(t *testing.T) {
	read := map[string]bool{}
	get := func(key string) string { read[key] = true; return "" }
	_, _ = gwconfig.Load(get)
	_, _ = gwinit.LoadGatewayConfig(get)

	documented := map[string]bool{}
	for _, s := range (module{}).Manifest().Settings {
		documented[s.Key] = true
		assert.NotEmpty(t, s.Description, s.Key)
	}
	var missing, stale []string
	for k := range read {
		if !documented[k] {
			missing = append(missing, k)
		}
	}
	for k := range documented {
		if !read[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	assert.Empty(t, missing, "settings the module reads but does not document")
	assert.Empty(t, stale, "documented settings the module does not read")
}

// TestGatewayInitWritesNoGatewayConfig: "amp init ai-gateway" writes only what
// Agent Manager connects the gateway with, the registration token, and the
// gateways' public keys file until amp-api writes it; the gateway's own
// configuration, keys, certificate and admin password are the deployment's
// (deployments/compose/gateway), and so are its settings.
func TestGatewayInitWritesNoGatewayConfig(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, module{}.Init(context.Background(), modkit.InitRequest{
		Dir: dir, Config: func(string) string { return "" },
	}))
	var files []string
	require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			files = append(files, rel)
		}
		return err
	}))
	assert.Equal(t, []string{filepath.Join(gwinit.KeysDir, gwinit.KeysFile), gwinit.RegistrationTokenFile}, files)
	info, err := os.Stat(filepath.Join(dir, gwinit.RegistrationTokenFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	for _, s := range (module{}).Manifest().Settings {
		assert.NotContains(t, []string{
			"CONTROLPLANE_HOST", "ADMIN_PASSWORD", "AMP_JWKS_URL", "THUNDER_ISSUER",
			"THUNDER_JWKS_URL", "HOST", "LISTENER_PORT", "FILE_OWNER",
		}, s.Key, "a setting of the gateway's own")
	}
}
