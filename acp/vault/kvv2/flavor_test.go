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

package kvv2

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/acp/vault"
)

// forEachFlavor runs fn once for each server the vault supports, so every
// behavior is checked for OpenBao and HashiCorp Vault alike.
func forEachFlavor(t *testing.T, fn func(t *testing.T, flavor Flavor)) {
	t.Helper()
	for _, flavor := range []Flavor{OpenBao, HashiCorpVault} {
		t.Run(flavor.Provider, func(t *testing.T) { fn(t, flavor) })
	}
}

func TestFlavorsFitTheProviderColumn(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		assert.LessOrEqual(t, len(flavor.Provider), vault.MaxProviderNameLen)
		assert.NotEmpty(t, flavor.Product)
		assert.NotEmpty(t, flavor.PolicyFile)
	})
	assert.NotEqual(t, OpenBao.Provider, HashiCorpVault.Provider, "secrets.provider must tell the two apart")
	assert.NotEqual(t, OpenBao.EnvPrefix, HashiCorpVault.EnvPrefix)
}

func TestKeysFollowTheFlavor(t *testing.T) {
	assert.Equal(t, []string{
		"OPENBAO_ADDR", "OPENBAO_AUTH_METHOD", "OPENBAO_TOKEN", "OPENBAO_APPROLE_MOUNT",
		"OPENBAO_APPROLE_ROLE_ID", "OPENBAO_APPROLE_SECRET_ID_FILE", "OPENBAO_KV_MOUNT", "OPENBAO_ALLOW_INSECURE_HTTP",
		"OPENBAO_NAMESPACE",
	}, OpenBao.Keys())
	assert.Equal(t, []string{
		"HCVAULT_ADDR", "HCVAULT_AUTH_METHOD", "HCVAULT_TOKEN", "HCVAULT_APPROLE_MOUNT",
		"HCVAULT_APPROLE_ROLE_ID", "HCVAULT_APPROLE_SECRET_ID_FILE", "HCVAULT_KV_MOUNT", "HCVAULT_ALLOW_INSECURE_HTTP",
		"HCVAULT_NAMESPACE",
	}, HashiCorpVault.Keys())
}

func TestErrorsNameTheFlavor(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		_, err := New(flavor, "ftp://x", staticToken("token"), "")
		require.ErrorContains(t, err, flavor.EnvPrefix+"_ADDR")
		_, err = New(flavor, "http://10.0.0.1:8200", staticToken("token"), "")
		require.ErrorContains(t, err, flavor.EnvPrefix+"_ALLOW_INSECURE_HTTP")
		_, err = New(flavor, "http://127.0.0.1:8200", staticToken("token"), "a/b")
		require.ErrorContains(t, err, flavor.EnvPrefix+"_KV_MOUNT")
		_, err = New(flavor, "http://127.0.0.1:8200", nil, "")
		require.ErrorContains(t, err, flavor.Product)

		v, _ := newTestVault(t, flavor, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
		require.ErrorContains(t, v.Check(t.Context()), flavor.Product+" GET returned HTTP 503")
		_, err = v.Reserve(vault.Ref{})
		require.ErrorContains(t, err, flavor.Product)
	})
}

// A namespace goes on every request, the AppRole login included, and paths stay relative to it.
func TestNamespaceIsSentWithEveryRequest(t *testing.T) {
	f := newFakeBao()
	var mu sync.Mutex
	namespaces := map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		namespaces[r.URL.Path] = r.Header.Get(namespaceHeader)
		mu.Unlock()
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	secretFile := filepath.Join(t.TempDir(), "secret-id")
	writeSecretID(t, secretFile, "s1")
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		auth, err := AppRole(flavor, AppRoleConfig{RoleID: "role", SecretIDFile: secretFile})
		require.NoError(t, err)
		v, err := New(flavor, server.URL, auth, "", Namespace("/admin/team.prod/"))
		require.NoError(t, err)
		require.NoError(t, v.Check(t.Context()))
		assert.Equal(t, map[string]string{"/v1/auth/approle/login": "admin/team.prod", "/v1/secret/data/acp/healthz": "admin/team.prod"}, namespaces)
		namespaces = map[string]string{}
	})

	v, err := New(HashiCorpVault, server.URL, staticToken("t1"), "")
	require.NoError(t, err)
	namespaces = map[string]string{}
	require.NoError(t, v.Check(t.Context()))
	assert.Equal(t, map[string]string{"/v1/secret/data/acp/healthz": ""}, namespaces, "no header without a namespace")

	for _, bad := range []string{"admin team", "admin//team", "admin/..", "/", "a\nb"} {
		_, err := New(HashiCorpVault, server.URL, staticToken("t1"), "", Namespace(bad))
		require.ErrorContains(t, err, "HCVAULT_NAMESPACE", bad)
	}
}

func TestFromConfig(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		for _, k := range flavor.Keys() {
			t.Setenv(k, "")
		}
		t.Setenv(flavor.key("ADDR"), "http://10.0.0.1:8200")
		t.Setenv(flavor.key("TOKEN"), "tok")
		_, err := FromConfig(flavor)
		require.ErrorContains(t, err, "must use HTTPS", "plain HTTP off loopback needs the opt-in")

		t.Setenv(flavor.key("ALLOW_INSECURE_HTTP"), "maybe")
		_, err = FromConfig(flavor)
		require.ErrorContains(t, err, flavor.key("ALLOW_INSECURE_HTTP")+" must be true or false")

		t.Setenv(flavor.key("ALLOW_INSECURE_HTTP"), "true")
		t.Setenv(flavor.key("KV_MOUNT"), "kv")
		v, err := FromConfig(flavor)
		require.NoError(t, err)
		assert.Equal(t, flavor.Provider, v.Provider())
		assert.Equal(t, "kv", v.mount)
		assert.Empty(t, v.namespace)

		t.Setenv(flavor.key("TOKEN"), "")
		_, err = FromConfig(flavor)
		require.ErrorContains(t, err, flavor.key("TOKEN"))
	})
}

func TestFromConfigReadsNamespaces(t *testing.T) {
	for _, flavor := range []Flavor{OpenBao, HashiCorpVault} {
		for _, k := range flavor.Keys() {
			t.Setenv(k, "")
		}
		t.Setenv(flavor.key("ADDR"), "https://vault.example.com")
		t.Setenv(flavor.key("TOKEN"), "tok")
		t.Setenv(flavor.key("NAMESPACE"), "admin")
	}
	v, err := FromConfig(HashiCorpVault)
	require.NoError(t, err)
	assert.Equal(t, "admin", v.namespace)
	v, err = FromConfig(OpenBao)
	require.NoError(t, err)
	assert.Equal(t, "admin", v.namespace)
}

var registerTestProvider sync.Once

func TestRegisterAddsTheProvider(t *testing.T) {
	flavor := Flavor{Provider: "kvv2-test", Product: "Test KV", EnvPrefix: "KVV2_TEST", PolicyFile: "policy.hcl", Namespaces: true}
	registerTestProvider.Do(func() { Register(flavor) })
	assert.Contains(t, vault.Providers(), "kvv2-test")
	t.Setenv("KVV2_TEST_ADDR", "https://kv.example.com")
	t.Setenv("KVV2_TEST_TOKEN", "tok")
	t.Setenv("KVV2_TEST_NAMESPACE", "")
	vaults, err := vault.Open("kvv2-test", vault.Config{EncryptionKey: make([]byte, vault.KeySize), PreviousKeys: nil, LegacyLocalWrites: false})
	require.NoError(t, err)
	assert.Equal(t, "kvv2-test", vaults.Writer().Provider())

	t.Setenv("KVV2_TEST_AUTH_METHOD", "kubernetes")
	_, err = vault.Open("kvv2-test", vault.Config{EncryptionKey: make([]byte, vault.KeySize), PreviousKeys: nil, LegacyLocalWrites: false})
	require.ErrorContains(t, err, "KVV2_TEST_AUTH_METHOD must be token or approle")
}
