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

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/clients/secretmanagersvc"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"nonsense"},
		{"help"},
		{"serve", "extra"},
		{"serve", "--migrate"},
		{"migrate"},
		{"-migrate"},
		{"-server=false"},
		{"init"},
		{"init", "thunder"},
		{"module"},
		{"module", "list", "extra"},
		{"module", "install", "a"},
		{"module", "install", "a", "--with-deps"},
		{"module", "enable", "a"},
		{"module", "disable", "a"},
		{"module", "uninstall", "a", "--purge"},
		{"module", "credential", "a"},
		{"module", "credential", "a", "w", "x"},
		{"module", "credential", "a", "w", "--subject"},
		{"module", "credential", "a", "w", "--out", "--subject", "s"},
		{"module", "health", "a", "b"},
	} {
		assert.ErrorIs(t, run("amp", args), errUsage, "%v", args)
	}
}

// Components are written by amp init only; flags in its place are unknown.
func TestInitFlagsAreUnknown(t *testing.T) {
	for _, flag := range []string{"-init-thunder", "-init-gateway", "-init-fileauth"} {
		dir := filepath.Join(t.TempDir(), "out")
		assert.ErrorIs(t, run("amp", []string{flag + "=" + dir}), errUsage, flag)
		assert.NoDirExists(t, dir, flag)
	}
}

func TestModuleArgs(t *testing.T) {
	a, err := parseModuleArgs("credential", []string{"--subject", "default", "ai-gateway", "gateway-controller", "--out=/amp/gw/credential"})
	assert.NoError(t, err)
	assert.Equal(t, moduleArgs{pos: []string{"ai-gateway", "gateway-controller"}, subject: "default", out: "/amp/gw/credential"}, a)
	a, err = parseModuleArgs("health", nil)
	assert.NoError(t, err)
	assert.Empty(t, a.pos)
}

func TestWriteSecretIsOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credential")
	assert.NoError(t, writeSecret(path, "id.secret\n"))
	st, err := os.Stat(path)
	assert.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	got, err := os.ReadFile(path)
	assert.NoError(t, err)
	assert.Equal(t, "id.secret\n", string(got))
}

func TestInitRejectsUnknownComponent(t *testing.T) {
	err := run("amp", []string{"init", "thunder", "/tmp/a", "console", "/tmp/b"})
	assert.ErrorContains(t, err, `unknown component "console"`)
}

func TestList(t *testing.T) {
	var b bytes.Buffer
	err := list(&b, []modhost.ModuleInfo{
		{Manifest: modkit.Manifest{Name: "ai-gateway", Description: "AI gateways"}, On: true},
		{Manifest: modkit.Manifest{Name: "ai-hub", Description: "Subscription plans"}},
	})
	assert.NoError(t, err)
	assert.Equal(t, ""+
		"NAME        ON   DESCRIPTION\n"+
		"ai-gateway  on   AI gateways\n"+
		"ai-hub      off  Subscription plans\n"+
		"\nRead from amp.yaml (or AMP_MODULES) by this process; a running server may differ until it restarts.\n", b.String())
}

func TestConfigFlag(t *testing.T) {
	for _, c := range []struct {
		in, rest []string
		path     string
	}{
		{[]string{"--config", "a.yaml", "serve"}, []string{"serve"}, "a.yaml"},
		{[]string{"--config=b.yaml", "migrate"}, []string{"migrate"}, "b.yaml"},
		{[]string{"-config", "c.yaml"}, []string{}, "c.yaml"},
		{[]string{"-migrate"}, []string{"-migrate"}, ""},
		{nil, nil, ""},
	} {
		rest, path, err := configFlag(c.in)
		assert.NoError(t, err)
		assert.Equal(t, c.rest, rest)
		assert.Equal(t, c.path, path)
	}
	_, _, err := configFlag([]string{"--config"})
	assert.ErrorIs(t, err, errUsage)
}

func TestSecretProviderFollowsConfiguration(t *testing.T) {
	for _, name := range []string{"inhouse", "unsupported", " inhouse "} {
		p, err := secretProviderFor(name)
		if err != nil || p == nil {
			t.Fatalf("secretProviderFor(%q) = %v, %v; want a provider", name, p, err)
		}
	}
	if got, _ := secretProviderFor("unsupported"); got.Capabilities() != secretmanagersvc.StoreCapabilityReadOnly {
		t.Fatalf("unsupported must keep refusing secret writes, got capabilities %v", got.Capabilities())
	}
	for _, name := range []string{"", "vault", "Inhouse"} {
		if _, err := secretProviderFor(name); err == nil {
			t.Fatalf("secretProviderFor(%q) accepted an unknown provider", name)
		}
	}
}

func TestInitWritesSecrets(t *testing.T) {
	for _, k := range []string{"IDP_CLIENT_SECRET", "AMP_SECRETS_DIR", "AMP_DATA_DIR"} {
		t.Setenv(k, "")
		assert.NoError(t, os.Unsetenv(k))
	}
	dir := filepath.Join(t.TempDir(), "secrets")
	assert.NoError(t, run("amp", []string{"init", "secrets", dir}))
	assert.FileExists(t, filepath.Join(dir, "amp-api-client-secret"))
	assert.FileExists(t, filepath.Join(dir, "admin-password"))
}

func TestInitThunderImpliesSecrets(t *testing.T) {
	for k, v := range map[string]string{
		"THUNDER_BASE_URL": "http://thunder.example:8080", "SERVER_PUBLIC_URL": "http://localhost:9000",
		"CONSOLE_URL": "http://localhost:9000",
	} {
		t.Setenv(k, v)
	}
	for _, k := range []string{
		"IDP_CLIENT_SECRET", "AMP_CONSOLE_CLIENT_SECRET",
		"THUNDER_CLIENT_SECRET", "AMP_SECRETS_DIR",
	} {
		t.Setenv(k, "")
		assert.NoError(t, os.Unsetenv(k))
	}
	data := t.TempDir()
	t.Setenv("AMP_DATA_DIR", data)
	assert.NoError(t, run("amp", []string{"init", "thunder", filepath.Join(t.TempDir(), "thunder")}))
	assert.FileExists(t, filepath.Join(data, "secrets", "amp-system-client-secret"))
}

func secretsFixture(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AMP_SECRETS_DIR", dir)
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "admin-password"), []byte("pw-value"), 0o600))
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "encryption-key"), []byte("key-value"), 0o600))
	assert.NoError(t, os.MkdirAll(filepath.Join(dir, "jwt"), 0o700))
}

func TestSecretList(t *testing.T) {
	secretsFixture(t)
	var b bytes.Buffer
	assert.NoError(t, secretCmd([]string{"list"}, &b))
	assert.Equal(t, "admin-password\nencryption-key\n", b.String())
}

func TestSecretShow(t *testing.T) {
	secretsFixture(t)
	var b bytes.Buffer
	assert.NoError(t, secretCmd([]string{"show", "admin-password"}, &b))
	assert.Equal(t, "pw-value\n", b.String())
}

func TestSecretShowUnknown(t *testing.T) {
	secretsFixture(t)
	var b bytes.Buffer
	err := secretCmd([]string{"show", "../etc/passwd"}, &b)
	assert.ErrorContains(t, err, "admin-password")
	assert.Empty(t, b.String())
}

// The modules list is read at boot: the help must not promise live changes.
func TestUsageSaysModuleChangesNeedARestart(t *testing.T) {
	assert.NotContains(t, usage, "without a restart")
	assert.Contains(t, usage, "a change takes a restart")
}
