//go:build integration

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

package repositories

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/vault"
	_ "github.com/wso2/agent-manager/agent-manager-service/vault/hashicorp" // registers the "hcvault" provider vault.Open builds
	"github.com/wso2/agent-manager/agent-manager-service/vault/kvv2"
	_ "github.com/wso2/agent-manager/agent-manager-service/vault/openbao" // registers the "openbao" provider vault.Open builds
)

// kvAdminClient bounds every policy, token and mount request the test
// sends, response body included: Client.Timeout covers reading the body.
var kvAdminClient = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// kvServer is one KV v2 server product the tests run against. Both share the
// Vault HTTP API, so each test below runs unchanged for each of them.
type kvServer struct {
	flavor kvv2.Flavor
	// policy is the policy file the provider ships, relative to this package.
	policy string
	// bundled is the standalone bundle's copy of policy, relative to this package.
	bundled string
}

var (
	openBaoServer = kvServer{flavor: kvv2.OpenBao, policy: "../vault/openbao/policy.hcl", bundled: "../../deployments/compose/openbao-policy.hcl"}
	hcVaultServer = kvServer{flavor: kvv2.HashiCorpVault, policy: "../vault/hashicorp/policy.hcl", bundled: "../../deployments/compose/hcvault-policy.hcl"}
)

// env reads the server's setting with suffix, such as OPENBAO_ADDR.
func (k kvServer) env(suffix string) string { return os.Getenv(k.key(suffix)) }

func (k kvServer) key(suffix string) string { return k.flavor.EnvPrefix + "_" + suffix }

// skipUnlessConfigured skips the test unless the server's address is set.
func (k kvServer) skipUnlessConfigured(t *testing.T) {
	t.Helper()
	if k.env("ADDR") == "" {
		t.Skipf("set %s and %s to test a standalone %s KV v2 server", k.key("ADDR"), k.key("TOKEN"), k.flavor.Product)
	}
}

// options mirrors the server's <prefix>_ALLOW_INSECURE_HTTP opt-in and namespace
// for the vaults the test builds directly, as CI reaches the server by a bridge IP.
func (k kvServer) options() []kvv2.Option {
	var opts []kvv2.Option
	if allow, _ := strconv.ParseBool(k.env("ALLOW_INSECURE_HTTP")); allow {
		opts = append(opts, kvv2.AllowInsecureHTTP())
	}
	if ns := k.env("NAMESPACE"); k.flavor.Namespaces && ns != "" {
		opts = append(opts, kvv2.Namespace(ns))
	}
	return opts
}

// newVault builds the server's vault on auth and mount.
func (k kvServer) newVault(t *testing.T, auth kvv2.Auth, mount string) *kvv2.Vault {
	t.Helper()
	v, err := kvv2.New(k.flavor, k.env("ADDR"), auth, mount, k.options()...)
	require.NoError(t, err)
	return v
}

func TestStandaloneOpenBaoReferenceOnly(t *testing.T) { testKVReferenceOnly(t, openBaoServer) }

func TestStandaloneHashiCorpVaultReferenceOnly(t *testing.T) { testKVReferenceOnly(t, hcVaultServer) }

func TestStandaloneOpenBaoAppRole(t *testing.T) { testKVAppRole(t, openBaoServer) }

func TestStandaloneHashiCorpVaultAppRole(t *testing.T) { testKVAppRole(t, hcVaultServer) }

func testKVReferenceOnly(t *testing.T, k kvServer) {
	k.skipUnlessConfigured(t)
	adminToken := k.env("TOKEN")
	k.newVault(t, k.staticToken(t, adminToken), k.env("KV_MOUNT")) // Validate transport before privileged setup.
	fresh := "amp-kv2-" + NewID().String()
	k.adminCall(t, t.Context(), adminToken, http.MethodPost, "sys/mounts/"+fresh, map[string]any{"type": "kv", "options": map[string]string{"version": "2"}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), kvAdminClient.Timeout)
		defer cancel()
		k.adminCall(t, ctx, adminToken, http.MethodDelete, "sys/mounts/"+fresh, nil)
	})
	t.Setenv(k.key("KV_MOUNT"), fresh)
	t.Setenv(k.key("TOKEN"), k.tokenWithDocumentedPolicy(t))
	ctx := t.Context()
	gdb := db.GetDB()
	org := newOrg(t)
	id := NewID()
	vaults, err := vault.Open(k.flavor.Provider, vault.Config{EncryptionKey: make([]byte, vault.KeySize)})
	require.NoError(t, err)
	store := NewSecretStore(vaults)
	runner := NewSecretJobRunner(gdb, vaults, slog.New(slog.DiscardHandler))
	runner.orgID = canonicalOrgID(org)
	writer := vaults.Writer()

	write := func(tx *gorm.DB, value string) error {
		return store.Write(ctx, tx, org, "test_owner", id, id, []byte(value))
	}
	checkValue := func(want string) models.Secret {
		t.Helper()
		row := secretRow(t, id)
		require.Equal(t, k.flavor.Provider, row.Provider)
		require.Nil(t, row.Ciphertext)
		require.Nil(t, row.KeyID)
		var referenceOnly int64
		require.NoError(t, gdb.Model(&models.Secret{}).Where("id = ? AND ciphertext IS NULL AND key_id IS NULL", id).Count(&referenceOnly).Error)
		require.EqualValues(t, 1, referenceOnly)
		require.NotNil(t, row.ExternalRef)
		got, found, err := store.Read(ctx, gdb, id)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, want, string(got))
		return row
	}

	local, err := vaults.For(vault.ProviderLocal)
	require.NoError(t, err)
	require.NoError(t, NewSecretStore(vault.Of(local)).Write(ctx, gdb, org, "test_owner", id, id, []byte("legacy")))
	require.NotEmpty(t, secretRow(t, id).Ciphertext)
	legacy, found, err := store.Read(ctx, gdb, id)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "legacy", string(legacy))

	// A scoped reader can check the mount before any writer has created the probe.
	readOnly := k.newVault(t, k.staticToken(t, k.tokenWithPolicy(t, adminToken, "amp-api-read-only-"+NewID().String(),
		`path "`+fresh+`/data/amp/*" { capabilities = ["read"] }
path "sys/capabilities-self" { capabilities = ["update"] }`)), fresh)
	require.NoError(t, readOnly.CheckRead(ctx))

	require.NoError(t, write(gdb, "first"))
	first := checkValue("first")
	n, err := PendingSecretJobs(ctx, gdb, id)
	require.NoError(t, err)
	require.Zero(t, n, "there is no SQL-staged promotion")
	rollback := errors.New("rollback")
	prepared, err := store.PrepareWrite(ctx, gdb, org, "test_owner", id, []byte("discarded"))
	require.NoError(t, err)
	var uncommitted models.Secret
	err = gdb.Transaction(func(tx *gorm.DB) error {
		if err := store.Write(prepared, tx, org, "test_owner", id, id, []byte("discarded")); err != nil {
			return err
		}
		if err := tx.Take(&uncommitted, "id = ?", id).Error; err != nil {
			return err
		}
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	require.Equal(t, first.ExternalRef, checkValue("first").ExternalRef)
	var abandoned models.SecretJob
	require.NoError(t, gdb.Take(&abandoned, "secret_id = ? AND action = ?", id, models.SecretJobAbandon).Error)
	_, failed, err := runner.RunOnce(ctx, abandoned.AvailableAt.Add(time.Second))
	require.NoError(t, err)
	require.Zero(t, failed)
	_, err = writer.Open(ctx, secretRef(&uncommitted), sealedOf(&uncommitted))
	require.ErrorContains(t, err, "HTTP 404")
	late := secretRef(&uncommitted)
	late.OperationID = abandoned.ID
	_, err = writer.Seal(ctx, late, []byte("too late"), nil)
	require.Error(t, err, "a late write cannot recreate an abandoned value")
	checkValue("first")
	require.ErrorContains(t, gdb.Transaction(func(tx *gorm.DB) error { return write(tx, "unstaged") }), "not staged")

	// A write publishes only the value it staged.
	staged, err := store.PrepareWrite(ctx, gdb, org, "test_owner", id, []byte("staged"))
	require.NoError(t, err)
	_, err = store.PrepareWrite(staged, gdb, org, "test_owner", id, []byte("restaged"))
	require.ErrorContains(t, err, "different value")
	require.ErrorContains(t, gdb.Transaction(func(tx *gorm.DB) error {
		return store.Write(staged, tx, org, "test_owner", id, id, []byte("different"))
	}), "different value")
	checkValue("first")

	// The health check passes on the configured mount and fails on one that does not exist, even for a token that
	// may read anywhere: the server answers 404 for both a missing key and a missing mount.
	require.NoError(t, writer.(vault.Checker).Check(ctx))
	require.NoError(t, writer.(vault.WriteChecker).CheckWrite(ctx), "the documented policy is enough to write and clean up")
	require.NoError(t, vaults.Check(ctx))

	require.NoError(t, readOnly.CheckRead(ctx))
	require.ErrorContains(t, readOnly.CheckWrite(ctx), "lacks create on data, update on destroy, delete on metadata")
	wrongMount := k.newVault(t, k.staticToken(t, adminToken), "amp-no-such-mount")
	require.ErrorContains(t, wrongMount.Check(ctx), "mount does not exist")

	bad := k.newVault(t, k.staticToken(t, "invalid-test-token"), k.env("KV_MOUNT"))
	badStore := NewSecretStore(vault.Of(bad))
	require.Error(t, badStore.Write(ctx, gdb, org, "test_owner", id, id, []byte("unavailable")))
	checkValue("first")

	require.NoError(t, write(gdb, "rotated"))
	current := checkValue("rotated")
	require.NotEqual(t, *first.ExternalRef, *current.ExternalRef)
	_, failed, err = runner.RunOnce(ctx, time.Now().UTC())
	require.NoError(t, err)
	require.Zero(t, failed)
	_, err = writer.Open(ctx, secretRef(&first), sealedOf(&first))
	require.ErrorContains(t, err, "HTTP 404")

	require.NoError(t, store.Delete(ctx, gdb, id))
	_, failed, err = runner.RunOnce(ctx, time.Now().UTC())
	require.NoError(t, err)
	require.Zero(t, failed)
	_, err = writer.Open(ctx, secretRef(&current), sealedOf(&current))
	require.ErrorContains(t, err, "HTTP 404")
	require.NoError(t, writer.Destroy(ctx, secretRef(&current), sealedOf(&current)), "destroy can be retried")

	// A KV v1 mount answers a missing key exactly as KV v2 does, and the documented policy lets the token create and
	// read there too, but it lacks the CAS and versioned cleanup this vault relies on.
	kv1 := "amp-kv1-" + NewID().String()
	k.adminCall(t, t.Context(), adminToken, http.MethodPost, "sys/mounts/"+kv1, map[string]any{"type": "kv", "options": map[string]string{"version": "1"}})
	// Cleanup runs after the test context is canceled, so it has its own bound.
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), kvAdminClient.Timeout)
		defer cancel()
		k.adminCall(t, cleanupCtx, adminToken, http.MethodDelete, "sys/mounts/"+kv1, nil)
	})
	// Scope a separate policy to the temporary KV v1 mount.
	t.Setenv(k.key("KV_MOUNT"), kv1)
	t.Setenv(k.key("TOKEN"), adminToken)
	kv1Vault := k.newVault(t, k.staticToken(t, k.tokenWithDocumentedPolicy(t)), kv1)
	require.ErrorContains(t, kv1Vault.Check(ctx), "not KV v2")
	require.ErrorContains(t, kv1Vault.Check(ctx), "not KV v2", "the probe an earlier check left changes nothing")
}

func (k kvServer) staticToken(t *testing.T, token string) kvv2.Auth {
	t.Helper()
	auth, err := kvv2.StaticToken(k.flavor, token)
	require.NoError(t, err)
	return auth
}

// tokenWithDocumentedPolicy installs the policy the deployment docs give the API
// and returns a token limited to it, so the test runs with the access a real
// deployment has rather than the admin token it was handed.
func (k kvServer) tokenWithDocumentedPolicy(t *testing.T) string {
	t.Helper()
	return k.tokenWithPolicyName(t, "amp-api-test-"+NewID().String())
}

func (k kvServer) tokenWithPolicyName(t *testing.T, policyName string) string {
	t.Helper()
	policy, err := os.ReadFile(k.policy)
	require.NoError(t, err)
	docs, err := os.ReadFile("../../docs/platform/database-schema.md")
	require.NoError(t, err)
	_, rules, hasHeader := strings.Cut(string(policy), "\n\n")
	require.True(t, hasHeader, "policy has a license header")
	require.Contains(t, string(docs), "```hcl\n"+rules+"```", "the documented %s policy must match %s", k.flavor.Product, k.policy)
	bundled, err := os.ReadFile(k.bundled)
	require.NoError(t, err)
	require.Equal(t, string(policy), string(bundled), "the standalone bundle's %s must match %s", k.bundled, k.policy)
	if mount := k.env("KV_MOUNT"); mount != "" && mount != "secret" {
		policy = []byte(strings.ReplaceAll(string(policy), `"secret/`, `"`+mount+`/`))
	}

	call := func(method, path string, body any, out any) {
		t.Helper()
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		req, err := k.adminRequest(t.Context(), k.env("TOKEN"), method, path, bytes.NewReader(encoded))
		require.NoError(t, err)
		res, err := kvAdminClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		require.Less(t, res.StatusCode, 300, "%s %s", method, path)
		if out != nil {
			require.NoError(t, json.NewDecoder(res.Body).Decode(out))
		}
	}
	policyPath := "sys/policies/acl/" + policyName
	adminToken := k.env("TOKEN")
	call(http.MethodPut, policyPath, map[string]string{"policy": string(policy)}, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), kvAdminClient.Timeout)
		defer cancel()
		k.adminCall(t, ctx, adminToken, http.MethodDelete, policyPath, nil)
	})
	var created struct {
		Auth struct {
			ClientToken string `json:"client_token"`
		} `json:"auth"`
	}
	call(http.MethodPost, "auth/token/create", map[string]any{"policies": []string{policyName}, "no_default_policy": true, "ttl": "15m"}, &created)
	require.NotEmpty(t, created.Auth.ClientToken)
	return created.Auth.ClientToken
}

// tokenWithPolicy installs policy as name and returns a short-lived token limited to it.
func (k kvServer) tokenWithPolicy(t *testing.T, adminToken, name, policy string) string {
	t.Helper()
	k.adminCall(t, t.Context(), adminToken, http.MethodPut, "sys/policies/acl/"+name, map[string]string{"policy": policy})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), kvAdminClient.Timeout)
		defer cancel()
		k.adminCall(t, ctx, adminToken, http.MethodDelete, "sys/policies/acl/"+name, nil)
	})
	req, err := k.adminRequest(t.Context(), adminToken, http.MethodPost, "auth/token/create",
		strings.NewReader(`{"policies":["`+name+`"],"no_default_policy":true,"ttl":"5m"}`))
	require.NoError(t, err)
	res, err := kvAdminClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	require.Less(t, res.StatusCode, 300)
	var created struct {
		Auth struct {
			ClientToken string `json:"client_token"`
		} `json:"auth"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&created))
	require.NotEmpty(t, created.Auth.ClientToken)
	return created.Auth.ClientToken
}

// adminRequest builds a request for path under /v1 on the server, with token
// and the configured namespace.
func (k kvServer) adminRequest(ctx context.Context, token, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(k.env("ADDR"), "/")+"/v1/"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Vault-Token", token)
	if ns := k.env("NAMESPACE"); k.flavor.Namespaces && ns != "" {
		req.Header.Set("X-Vault-Namespace", ns)
	}
	return req, nil
}

// adminCall sends an API request with token and requires it to succeed.
// It reports only the method, path and status, never the token or the body.
func (k kvServer) adminCall(t *testing.T, ctx context.Context, token, method, path string, body any) {
	t.Helper()
	var source io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		source = bytes.NewReader(encoded)
	}
	req, err := k.adminRequest(ctx, token, method, path, source)
	require.NoError(t, err)
	res, err := kvAdminClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, res.Body)
	require.Less(t, res.StatusCode, 300, "%s %s", method, path)
}

// testKVAppRole runs the vault on AppRole tokens that expire within seconds:
// it must renew them, log in again at their maximum TTL, pick up a rotated
// secret ID, and fail once no valid secret ID or token is left.
func testKVAppRole(t *testing.T, k kvServer) {
	k.skipUnlessConfigured(t)
	adminToken := k.env("TOKEN")
	k.newVault(t, k.staticToken(t, adminToken), k.env("KV_MOUNT")) // Validate transport before privileged setup.
	ctx := t.Context()
	policyName := "amp-api-test-" + NewID().String()
	k.tokenWithPolicyName(t, policyName)

	mount := "amp-approle-" + NewID().String()
	k.adminCall(t, ctx, adminToken, http.MethodPost, "sys/auth/"+mount, map[string]any{"type": "approle"})
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), kvAdminClient.Timeout)
		defer cancel()
		k.adminCall(t, cleanupCtx, adminToken, http.MethodDelete, "sys/auth/"+mount, nil)
	})
	role := "auth/" + mount + "/role/amp-api"
	k.adminCall(t, ctx, adminToken, http.MethodPost, role, map[string]any{
		"token_policies": []string{policyName}, "token_no_default_policy": true,
		"token_ttl": "6s", "token_max_ttl": "15s", "secret_id_num_uses": 0,
	})
	adminRead := func(method, path string) map[string]any {
		t.Helper()
		req, err := k.adminRequest(ctx, adminToken, method, path, strings.NewReader("{}"))
		require.NoError(t, err)
		res, err := kvAdminClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		require.Less(t, res.StatusCode, 300, "%s %s", method, path)
		var out struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.NewDecoder(res.Body).Decode(&out))
		return out.Data
	}
	roleID, _ := adminRead(http.MethodGet, role+"/role-id")["role_id"].(string)
	require.NotEmpty(t, roleID)
	newSecretID := func() string {
		id, _ := adminRead(http.MethodPost, role+"/secret-id")["secret_id"].(string)
		require.NotEmpty(t, id)
		return id
	}
	secretFile := filepath.Join(t.TempDir(), "secret-id")
	first := newSecretID()
	require.NoError(t, os.WriteFile(secretFile, []byte(first), 0o600))

	auth, err := kvv2.AppRole(k.flavor, kvv2.AppRoleConfig{Mount: mount, RoleID: roleID, SecretIDFile: secretFile})
	require.NoError(t, err)
	v := k.newVault(t, auth, k.env("KV_MOUNT"))

	org := NewID().String()
	roundTrip := func(value string) {
		t.Helper()
		ref := vault.Ref{OperationID: NewID(), OrgID: org, SecretID: NewID(), OwnerKind: "test_owner"}
		sealed, err := v.Seal(ctx, ref, []byte(value), nil)
		require.NoError(t, err)
		got, err := v.Open(ctx, ref, sealed)
		require.NoError(t, err)
		require.Equal(t, value, string(got))
		require.NoError(t, v.Destroy(ctx, ref, sealed))
	}

	// Run past twice the maximum TTL, rotating the secret ID part way.
	start := time.Now()
	rotated := false
	for i := 0; time.Since(start) < 35*time.Second; i++ {
		require.NoError(t, v.Check(ctx), "after %s", time.Since(start))
		roundTrip(fmt.Sprintf("value-%d", i))
		if !rotated && time.Since(start) > 10*time.Second {
			require.NoError(t, os.WriteFile(secretFile, []byte(newSecretID()), 0o600))
			k.adminCall(t, ctx, adminToken, http.MethodPost, role+"/secret-id/destroy", map[string]string{"secret_id": first})
			rotated = true
		}
		time.Sleep(1500 * time.Millisecond)
	}
	require.True(t, rotated)

	// With the secret ID gone, the vault keeps working until its token's lease ends, then fails.
	require.NoError(t, os.WriteFile(secretFile, []byte("not-a-secret-id"), 0o600))
	require.Eventually(t, func() bool { return v.Check(ctx) != nil }, 20*time.Second, time.Second)
	require.ErrorContains(t, v.Check(ctx), "AppRole login")
}
