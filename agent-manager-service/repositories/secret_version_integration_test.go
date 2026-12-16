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
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/vault"
)

// A module secret's version tag changes with each write and is gone once the secret is deleted. The gateway's secret
// handles are derived from it, so this is what makes a created, rotated or deleted credential reach the gateway.
func TestModuleSecretVersionTracksCreateRotateDeleteLocal(t *testing.T) {
	testModuleSecretVersions(t, testSecrets(t))
}

func TestModuleSecretVersionTracksCreateRotateDeleteOpenBao(t *testing.T) {
	k := openBaoServer
	k.skipUnlessConfigured(t)
	adminToken := k.env("TOKEN")
	fresh := "acp-version-" + NewID().String()
	k.adminCall(t, t.Context(), adminToken, http.MethodPost, "sys/mounts/"+fresh, map[string]any{"type": "kv", "options": map[string]string{"version": "2"}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), kvAdminClient.Timeout)
		defer cancel()
		k.adminCall(t, ctx, adminToken, http.MethodDelete, "sys/mounts/"+fresh, nil)
	})
	t.Setenv(k.key("KV_MOUNT"), fresh)
	t.Setenv(k.key("TOKEN"), k.tokenWithDocumentedPolicy(t))
	vaults, err := vault.Open(k.flavor.Provider, vault.Config{EncryptionKey: make([]byte, vault.KeySize)})
	require.NoError(t, err)
	testModuleSecretVersions(t, NewSecretStore(vaults))
}

func testModuleSecretVersions(t *testing.T, store *SecretStore) {
	t.Helper()
	ctx := context.Background()
	modules := NewModuleSecretStore(db.GetDB(), store)
	org, kind, owner := newOrg(t), "mod:t-version", uuid.New()

	_, found, err := modules.Version(ctx, nil, org, kind, owner)
	require.NoError(t, err)
	assert.False(t, found, "no version before the secret is created")

	require.NoError(t, modules.Put(ctx, nil, org, kind, owner, "first"))
	id := moduleSecretID(t, org, kind, owner)
	t.Cleanup(func() { _ = store.Delete(ctx, db.GetDB(), id) })
	created, found, err := modules.Version(ctx, nil, org, kind, owner)
	require.NoError(t, err)
	require.True(t, found)
	again, _, err := modules.Version(ctx, nil, org, kind, owner)
	require.NoError(t, err)
	assert.Equal(t, created, again, "reading does not change the version")

	// The tag comes from the row alone: a store with no vault behind it reads it, as a replica would while its
	// vault is unreachable.
	offline, found, err := (&SecretStore{}).VersionTag(ctx, db.GetDB(), id)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, created, offline)

	require.NoError(t, modules.Put(ctx, nil, org, kind, owner, "second"))
	rotated, found, err := modules.Version(ctx, nil, org, kind, owner)
	require.NoError(t, err)
	require.True(t, found)
	assert.NotEqual(t, created, rotated, "a rotation is a new version")
	value, _, err := modules.Get(ctx, nil, org, kind, owner)
	require.NoError(t, err)
	assert.Equal(t, "second", value)

	require.NoError(t, modules.Delete(ctx, nil, org, kind, owner))
	_, found, err = modules.Version(ctx, nil, org, kind, owner)
	require.NoError(t, err)
	assert.False(t, found, "a deleted secret has no version")
}
