//go:build integration

// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// testEncryptionKey is the AES-256 key the repository tests store credentials with.
var testEncryptionKey = []byte("0123456789abcdef0123456789abcdef")

// brokenEncryptionKey is not a valid AES key, so nothing can be encrypted or decrypted with it.
var brokenEncryptionKey = []byte("short")

// testKeyConfig allows each organization more OAuth2 keys than any test creates.
var testKeyConfig = config.Config{OAuth2KeyMaxPerOrg: 100}

// newOrg returns an organization ID no other test uses.
func newOrg(t *testing.T) string {
	t.Helper()
	return "ou-" + uuid.NewString()
}

// thunderID is the provider of a registering key manager.
var thunderID = "thunderid"

func registeringKeyManager(ouID, handle string) *models.KeyManager {
	return &models.KeyManager{
		OUID: ouID, Handle: handle, DisplayName: "Registering " + handle, Type: thunderID,
		Config: models.KeyManagerConfig{
			TokenEndpoint:        "https://km.example.com/oauth2/token",
			RegistrationEndpoint: "https://km.example.com/oauth2/register",
			AuthMethod:           "client_credentials", ClientID: "admin", Scopes: []string{"dcr"},
		},
		Credential: "secret-1",
	}
}

func TestKeyManagerRepositoryLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	ouID := newOrg(t)

	km := registeringKeyManager(ouID, "thunder")
	require.NoError(t, repo.Create(ctx, km))
	require.True(t, km.HasCredential(), "the credential is stored encrypted")
	assert.NotContains(t, string(km.CredentialEncrypted), "secret-1")

	provision := &models.KeyManager{
		OUID: ouID, Handle: "imported", DisplayName: "Imported",
		Type: models.KeyManagerTypeProvision, Config: models.KeyManagerConfig{TokenEndpoint: "https://other.example.com/token"},
	}
	require.NoError(t, repo.Create(ctx, provision))
	assert.False(t, provision.HasCredential())

	// More than one per organization, and the handle is unique within it.
	list, total, err := repo.List(ctx, ouID, Page{})
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, int64(2), total)
	page, total, err := repo.List(ctx, ouID, Page{Limit: 1, Offset: 1})
	require.NoError(t, err)
	assert.Len(t, page, 1)
	assert.Equal(t, int64(2), total, "the total counts every key manager, not the page")
	assert.ErrorIs(t, repo.Create(ctx, registeringKeyManager(ouID, "thunder")), utils.ErrKeyManagerHandleTaken)
	// The same handle is free in another organization.
	other := registeringKeyManager(newOrg(t), "thunder")
	require.NoError(t, repo.Create(ctx, other))
	t.Cleanup(func() { assert.NoError(t, repo.Delete(ctx, other.OUID, other.ID)) })

	// Reads never carry the credential, except GetWithSecret.
	got, err := repo.GetByHandle(ctx, ouID, "thunder")
	require.NoError(t, err)
	assert.Empty(t, got.Credential)
	assert.Equal(t, km.Config, got.Config, "the configuration round-trips through the JSON column")
	withSecret, err := repo.GetWithSecret(ctx, ouID, "thunder")
	require.NoError(t, err)
	assert.Equal(t, "secret-1", withSecret.Credential)

	// An update without a new secret keeps it; one with a new secret replaces it in place.
	got.DisplayName = "Renamed"
	require.NoError(t, repo.Update(ctx, got))
	withSecret, err = repo.GetWithSecret(ctx, ouID, "thunder")
	require.NoError(t, err)
	assert.Equal(t, "Renamed", withSecret.DisplayName)
	assert.Equal(t, "secret-1", withSecret.Credential)
	sealed := withSecret.CredentialEncrypted

	withSecret.Credential = "secret-2"
	withSecret.Handle = "thunder-renamed"
	require.NoError(t, repo.Update(ctx, withSecret))
	rotated, err := repo.GetWithSecret(ctx, ouID, "thunder")
	require.NoError(t, err, "the handle is fixed at creation and not written")
	assert.Equal(t, "secret-2", rotated.Credential)
	assert.NotEqual(t, sealed, rotated.CredentialEncrypted, "the new credential replaces the stored one")

	// A write based on a stale read is refused rather than undoing the newer one.
	stale := *got
	stale.DisplayName = "Stale"
	assert.ErrorIs(t, repo.Update(ctx, &stale), utils.ErrConflict)

	// Delete removes the row, and the credential with it.
	require.NoError(t, repo.Delete(ctx, ouID, km.ID))
	assert.ErrorIs(t, repo.Delete(ctx, ouID, km.ID), utils.ErrKeyManagerNotFound)
	require.NoError(t, repo.Delete(ctx, ouID, provision.ID))
}

func TestKeyManagerRepositoryReportsWhatItCannotDo(t *testing.T) {
	ctx := context.Background()
	repo := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	ouID := newOrg(t)
	km := registeringKeyManager(ouID, "thunder")
	require.NoError(t, repo.Create(ctx, km))
	t.Cleanup(func() { assert.NoError(t, repo.Delete(ctx, ouID, km.ID)) })

	t.Run("a database that does not answer", func(t *testing.T) {
		done, cancel := context.WithCancel(ctx)
		cancel()
		_, _, err := repo.List(done, ouID, Page{})
		assert.ErrorContains(t, err, "failed to count key managers")
		_, err = repo.GetByHandle(done, ouID, "thunder")
		require.Error(t, err)
		assert.NotErrorIs(t, err, utils.ErrKeyManagerNotFound, "a failed read is not a missing row")
		assert.ErrorContains(t, repo.Create(done, registeringKeyManager(ouID, "other")), "failed to create key manager")
		assert.ErrorContains(t, repo.Update(done, km), "failed to update key manager")
		assert.Error(t, repo.Delete(done, ouID, km.ID))
	})

	t.Run("a credential that cannot be encrypted or decrypted", func(t *testing.T) {
		broken := NewKeyManagerRepository(db.GetDB(), brokenEncryptionKey)
		require.Error(t, broken.Create(ctx, registeringKeyManager(ouID, "unsealed")))
		_, err := broken.GetByHandle(ctx, ouID, "unsealed")
		assert.ErrorIs(t, err, utils.ErrKeyManagerNotFound, "nothing is stored")

		_, err = broken.GetWithSecret(ctx, ouID, "thunder")
		assert.ErrorContains(t, err, "read key manager credential")

		stored, err := repo.GetByHandle(ctx, ouID, "thunder")
		require.NoError(t, err)
		stored.Credential = "secret-2"
		require.Error(t, broken.Update(ctx, stored))
	})

	t.Run("an update of a row that is gone", func(t *testing.T) {
		gone := registeringKeyManager(ouID, "gone")
		gone.ID = uuid.New()
		assert.ErrorIs(t, repo.Update(ctx, gone), utils.ErrKeyManagerNotFound)
	})

	t.Run("two writes in one clock tick still advance the revision", func(t *testing.T) {
		ahead := time.Now().Add(time.Hour).UTC()
		require.NoError(t, db.GetDB().Model(&models.KeyManager{}).Where("id = ?", km.ID).Update("updated_at", ahead).Error)
		stored, err := repo.GetByHandle(ctx, ouID, "thunder")
		require.NoError(t, err)
		require.NoError(t, repo.Update(ctx, stored))
		assert.True(t, stored.UpdatedAt.After(ahead), "the revision moves past the stored one")
	})
}
