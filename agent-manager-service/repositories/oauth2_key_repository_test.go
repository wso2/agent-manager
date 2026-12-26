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
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestOAuth2KeyRepositoryLifecycle(t *testing.T) {
	ctx := context.Background()
	kms := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	repo := NewOAuth2KeyRepository(db.GetDB(), testEncryptionKey, testKeyConfig)
	ouID := newOrg(t)
	km := registeringKeyManager(ouID, "thunder")
	require.NoError(t, kms.Create(ctx, km))

	key := &models.OAuth2Key{
		OUID: ouID, Handle: "orders", KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint, TokenEndpointAt: km.Config.TokenEndpoint, DisplayName: "Orders", ConsumerKey: "client-1",
		Config:            models.OAuth2KeyConfig{RegistrationClientURI: "https://km.example.com/oauth2/register/client-1"},
		RegistrationToken: "registration-token-1",
	}
	require.NoError(t, repo.Create(ctx, key))
	require.NotEmpty(t, key.RegistrationTokenEncrypted, "the registration token is stored encrypted")
	assert.ErrorIs(t, repo.Create(ctx, &models.OAuth2Key{OUID: ouID, Handle: "again", KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint, TokenEndpointAt: km.Config.TokenEndpoint, DisplayName: "Again", ConsumerKey: "client-1"}),
		utils.ErrOAuth2KeyClientTaken, "a client is recorded once per key manager")
	assert.ErrorIs(t, repo.Create(ctx, &models.OAuth2Key{OUID: ouID, Handle: "orders", KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint, TokenEndpointAt: km.Config.TokenEndpoint, DisplayName: "Orders 2", ConsumerKey: "client-2"}),
		utils.ErrOAuth2KeyHandleTaken, "a name is used once per organization")

	// Reads carry the key manager, and no token except GetWithSecret.
	list, total, err := repo.List(ctx, ouID, "", Page{})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, int64(1), total)
	assert.Equal(t, "thunder", list[0].KeyManagerHandle)
	none, total, err := repo.List(ctx, ouID, "another", Page{})
	require.NoError(t, err)
	assert.Empty(t, none, "filtered by key manager")
	assert.Zero(t, total)
	assert.Equal(t, km.DisplayName, list[0].KeyManagerName)
	assert.Equal(t, key.Config, list[0].Config)
	assert.Empty(t, list[0].RegistrationToken)
	got, err := repo.GetWithSecret(ctx, ouID, key.Handle)
	require.NoError(t, err)
	assert.Equal(t, "registration-token-1", got.RegistrationToken)
	_, err = repo.Get(ctx, newOrg(t), key.Handle)
	assert.ErrorIs(t, err, utils.ErrOAuth2KeyNotFound, "another organization cannot read it")

	// A key manager with keys cannot be deleted.
	assert.ErrorIs(t, kms.Delete(ctx, ouID, km.ID), utils.ErrKeyManagerHasOAuth2Keys)

	// A rotated token is rewritten; an empty one removes the secret.
	got.RegistrationToken = "registration-token-2"
	stored, err := repo.SetRegistration(ctx, got, "registration-token-1")
	require.NoError(t, err)
	assert.True(t, stored)
	rotated, err := repo.GetWithSecret(ctx, ouID, key.Handle)
	require.NoError(t, err)
	assert.Equal(t, "registration-token-2", rotated.RegistrationToken)
	assert.NotEqual(t, key.RegistrationTokenEncrypted, rotated.RegistrationTokenEncrypted)
	rotated.RegistrationToken = ""
	stored, err = repo.SetRegistration(ctx, rotated, "registration-token-2")
	require.NoError(t, err)
	assert.True(t, stored)
	cleared, err := repo.GetWithSecret(ctx, ouID, key.Handle)
	require.NoError(t, err)
	assert.Empty(t, cleared.RegistrationTokenEncrypted)

	require.NoError(t, repo.Delete(ctx, ouID, key.ID))
	assert.ErrorIs(t, repo.Delete(ctx, ouID, key.ID), utils.ErrOAuth2KeyNotFound)
	require.NoError(t, kms.Delete(ctx, ouID, km.ID), "free to delete once its keys are gone")
}

func TestOAuth2KeyRepositoryReportsWhatItCannotDo(t *testing.T) {
	ctx := context.Background()
	kms := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	repo := NewOAuth2KeyRepository(db.GetDB(), testEncryptionKey, testKeyConfig)
	ouID := newOrg(t)
	km := registeringKeyManager(ouID, "thunder")
	require.NoError(t, kms.Create(ctx, km))
	key := &models.OAuth2Key{
		OUID: ouID, Handle: "orders", DisplayName: "Orders", KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint, TokenEndpointAt: km.Config.TokenEndpoint,
		ConsumerKey: "client-1", RegistrationToken: "rat-1",
	}
	require.NoError(t, repo.Create(ctx, key))
	t.Cleanup(func() {
		assert.NoError(t, repo.Delete(ctx, ouID, key.ID))
		assert.NoError(t, kms.Delete(ctx, ouID, km.ID))
	})

	t.Run("a database that does not answer", func(t *testing.T) {
		done, cancel := context.WithCancel(ctx)
		cancel()
		_, _, err := repo.List(done, ouID, "", Page{})
		assert.ErrorContains(t, err, "failed to count OAuth2 keys")
		_, err = repo.Get(done, ouID, "orders")
		require.Error(t, err)
		assert.NotErrorIs(t, err, utils.ErrOAuth2KeyNotFound, "a failed read is not a missing row")
		assert.ErrorContains(t, repo.Update(done, key), "failed to update OAuth2 key")
		_, err = repo.SetRegistration(done, key, "rat-1")
		assert.ErrorContains(t, err, "failed to update the registration")
		_, _, err = repo.ClearRegistration(done, key, "rat-1")
		assert.ErrorContains(t, err, "failed to clear the registration")
		assert.ErrorContains(t, repo.Delete(done, ouID, key.ID), "failed to delete OAuth2 key")
	})

	t.Run("a registration token that cannot be encrypted or decrypted", func(t *testing.T) {
		broken := NewOAuth2KeyRepository(db.GetDB(), brokenEncryptionKey, testKeyConfig)
		unsealed := &models.OAuth2Key{
			OUID: ouID, Handle: "unsealed", DisplayName: "Unsealed", KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint, TokenEndpointAt: km.Config.TokenEndpoint,
			ConsumerKey: "client-2", RegistrationToken: "rat-2",
		}
		assert.ErrorContains(t, broken.Create(ctx, unsealed), "failed to create OAuth2 key")

		_, err := broken.GetWithSecret(ctx, ouID, "orders")
		assert.ErrorContains(t, err, "read OAuth2 key registration token")

		rotated := *key
		rotated.RegistrationToken = "rat-3"
		_, err = broken.SetRegistration(ctx, &rotated, "rat-1")
		assert.Error(t, err)
		_, _, err = broken.ClearRegistration(ctx, &rotated, "rat-1")
		assert.Error(t, err)
	})

	t.Run("a key that is gone", func(t *testing.T) {
		gone := *key
		gone.ID = uuid.New()
		_, err := repo.SetRegistration(ctx, &gone, "rat-1")
		assert.ErrorIs(t, err, utils.ErrOAuth2KeyNotFound)
		assert.ErrorIs(t, repo.Update(ctx, &gone), utils.ErrOAuth2KeyNotFound)
		_, _, err = repo.ClearRegistration(ctx, &gone, "rat-1")
		assert.ErrorIs(t, err, utils.ErrOAuth2KeyNotFound)
		assert.ErrorIs(t, repo.Delete(ctx, ouID, gone.ID), utils.ErrOAuth2KeyNotFound)
	})
}

func TestOAuth2KeyRepositoryClearsOnlyTheRejectedRegistrationToken(t *testing.T) {
	ctx := context.Background()
	kms := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	repo := NewOAuth2KeyRepository(db.GetDB(), testEncryptionKey, testKeyConfig)
	ouID := newOrg(t)
	km := registeringKeyManager(ouID, "thunder")
	require.NoError(t, kms.Create(ctx, km))
	key := &models.OAuth2Key{
		OUID: ouID, Handle: "orders", DisplayName: "Orders", KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint, TokenEndpointAt: km.Config.TokenEndpoint,
		ConsumerKey: "client-1", RegistrationToken: "rat-1",
	}
	require.NoError(t, repo.Create(ctx, key))
	t.Cleanup(func() {
		assert.NoError(t, repo.Delete(ctx, ouID, key.ID))
		assert.NoError(t, kms.Delete(ctx, ouID, km.ID))
	})

	// Another request stored rat-2 after this one sent rat-1: rat-2 stays, and is handed back.
	newer := *key
	newer.RegistrationToken = "rat-2"
	_, err := repo.SetRegistration(ctx, &newer, "rat-1")
	require.NoError(t, err)
	current, cleared, err := repo.ClearRegistration(ctx, key, "rat-1")
	require.NoError(t, err)
	assert.Equal(t, "rat-2", current)
	assert.False(t, cleared, "this call removed nothing")
	stored, err := repo.GetWithSecret(ctx, ouID, key.Handle)
	require.NoError(t, err)
	assert.Equal(t, "rat-2", stored.RegistrationToken)

	// The token that was refused is the stored one: it is removed.
	current, cleared, err = repo.ClearRegistration(ctx, stored, "rat-2")
	require.NoError(t, err)
	assert.Empty(t, current)
	assert.True(t, cleared)
	after, err := repo.GetWithSecret(ctx, ouID, key.Handle)
	require.NoError(t, err)
	assert.Empty(t, after.RegistrationToken)
	assert.Empty(t, after.RegistrationTokenEncrypted, "the stored token is removed")

	// Already cleared by another request: nothing more to remove, and this call says so.
	current, cleared, err = repo.ClearRegistration(ctx, stored, "rat-2")
	require.NoError(t, err)
	assert.Empty(t, current)
	assert.False(t, cleared)
}

// Two requests sent rat-1 and each got a new token from the key manager: the one stored first stays,
// since the other may have been issued before it.
func TestOAuth2KeyRepositoryStoresARegistrationTokenOnlyOverTheOneUsed(t *testing.T) {
	ctx := context.Background()
	kms := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	repo := NewOAuth2KeyRepository(db.GetDB(), testEncryptionKey, testKeyConfig)
	ouID := newOrg(t)
	km := registeringKeyManager(ouID, "thunder")
	require.NoError(t, kms.Create(ctx, km))
	key := &models.OAuth2Key{
		OUID: ouID, Handle: "orders", DisplayName: "Orders", KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint, TokenEndpointAt: km.Config.TokenEndpoint,
		ConsumerKey: "client-1", RegistrationToken: "rat-1",
	}
	require.NoError(t, repo.Create(ctx, key))
	t.Cleanup(func() {
		assert.NoError(t, repo.Delete(ctx, ouID, key.ID))
		assert.NoError(t, kms.Delete(ctx, ouID, km.ID))
	})

	first := *key
	first.RegistrationToken = "rat-2"
	stored, err := repo.SetRegistration(ctx, &first, "rat-1")
	require.NoError(t, err)
	assert.True(t, stored)

	second := *key
	second.RegistrationToken = "rat-3"
	stored, err = repo.SetRegistration(ctx, &second, "rat-1")
	require.NoError(t, err)
	assert.False(t, stored, "rat-1 is no longer the stored token")
	got, err := repo.GetWithSecret(ctx, ouID, key.Handle)
	require.NoError(t, err)
	assert.Equal(t, "rat-2", got.RegistrationToken)
}

// A read running alongside registration changes always gets one registration's URI and token.
func TestOAuth2KeyRegistrationIsReadAsOneRegistration(t *testing.T) {
	ctx := context.Background()
	kms := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	repo := NewOAuth2KeyRepository(db.GetDB(), testEncryptionKey, testKeyConfig)
	ouID := newOrg(t)
	km := registeringKeyManager(ouID, "consistent")
	require.NoError(t, kms.Create(ctx, km))
	uri := func(i int) string { return fmt.Sprintf("https://km.example.com/oauth2/register/client-%d", i) }
	key := &models.OAuth2Key{
		OUID: ouID, Handle: "consistent", DisplayName: "Consistent", KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint, TokenEndpointAt: km.Config.TokenEndpoint,
		ConsumerKey: "client-c", Config: models.OAuth2KeyConfig{RegistrationClientURI: uri(0)}, RegistrationToken: "rat-0",
	}
	require.NoError(t, repo.Create(ctx, key))

	const writes = 30
	done := make(chan struct{})
	// A failed read ends the test early; the writer is waited for, so it never reports to a finished test.
	t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		for i := 1; i <= writes; i++ {
			next := *key
			next.Config.RegistrationClientURI, next.RegistrationToken = uri(i), fmt.Sprintf("rat-%d", i)
			stored, err := repo.SetRegistration(ctx, &next, fmt.Sprintf("rat-%d", i-1))
			assert.NoError(t, err)
			assert.True(t, stored)
		}
	}()
	for reading := true; reading; {
		select {
		case <-done:
			reading = false
		default:
		}
		got, err := repo.GetWithSecret(ctx, ouID, "consistent")
		require.NoError(t, err)
		var i int
		_, scanErr := fmt.Sscanf(got.RegistrationToken, "rat-%d", &i)
		require.NoError(t, scanErr)
		require.Equal(t, uri(i), got.Config.RegistrationClientURI, "the URI and the token come from the same write")
	}
}

func TestKeyManagerRegistrationEndpointStaysWhileKeysUseIt(t *testing.T) {
	ctx := context.Background()
	kms := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	repo := NewOAuth2KeyRepository(db.GetDB(), testEncryptionKey, testKeyConfig)
	ouID := newOrg(t)
	km := registeringKeyManager(ouID, "moving")
	require.NoError(t, kms.Create(ctx, km))
	key := &models.OAuth2Key{OUID: ouID, Handle: "on-moving", KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint, TokenEndpointAt: km.Config.TokenEndpoint, DisplayName: "On moving", ConsumerKey: "client-m"}
	require.NoError(t, repo.Create(ctx, key))

	stored, err := kms.GetByHandle(ctx, ouID, "moving")
	require.NoError(t, err)
	stored.Config.RegistrationEndpoint = "https://elsewhere.example.com/oauth2/register"
	assert.ErrorIs(t, kms.Update(ctx, stored), utils.ErrKeyManagerRegistrationInUse,
		"the key's client is reached through the registration endpoint")

	// Anything else may still change, and once the keys are gone, so may the endpoint.
	stored, err = kms.GetByHandle(ctx, ouID, "moving")
	require.NoError(t, err)
	stored.DisplayName = "Renamed"
	require.NoError(t, kms.Update(ctx, stored))
	require.NoError(t, repo.Delete(ctx, ouID, key.ID))
	stored.Config.RegistrationEndpoint = "https://elsewhere.example.com/oauth2/register"
	require.NoError(t, kms.Update(ctx, stored))
	require.NoError(t, kms.Delete(ctx, ouID, km.ID))
}

// Developers send each key's consumer secret to the key manager's token endpoint, so it does not move
// while keys exist, for a key manager that registers clients and one whose clients were made at the
// identity server alike.
func TestKeyManagerTokenEndpointStaysWhileKeysUseIt(t *testing.T) {
	ctx := context.Background()
	kms := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	repo := NewOAuth2KeyRepository(db.GetDB(), testEncryptionKey, testKeyConfig)
	ouID := newOrg(t)
	provision := &models.KeyManager{
		OUID: ouID, Handle: "made-there", DisplayName: "Made there", Type: models.KeyManagerTypeProvision,
		Config: models.KeyManagerConfig{TokenEndpoint: "https://km.example.com/oauth2/token"},
	}
	for _, km := range []*models.KeyManager{registeringKeyManager(ouID, "registering"), provision} {
		require.NoError(t, kms.Create(ctx, km))
		key := &models.OAuth2Key{
			OUID: ouID, Handle: "on-" + km.Handle, KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint,
			TokenEndpointAt: km.Config.TokenEndpoint, DisplayName: "On " + km.Handle, ConsumerKey: "client-" + km.Handle,
		}
		require.NoError(t, repo.Create(ctx, key))

		stored, err := kms.GetByHandle(ctx, ouID, km.Handle)
		require.NoError(t, err)
		stored.Config.TokenEndpoint = "https://km.example.com/t/other-tenant/oauth2/token"
		assert.ErrorIs(t, kms.Update(ctx, stored), utils.ErrKeyManagerTokenEndpointInUse,
			"%s: a path change on the same origin can still reach another tenant", km.Handle)

		require.NoError(t, repo.Delete(ctx, ouID, key.ID))
		stored, err = kms.GetByHandle(ctx, ouID, km.Handle)
		require.NoError(t, err)
		stored.Config.TokenEndpoint = "https://km.example.com/t/other-tenant/oauth2/token"
		require.NoError(t, kms.Update(ctx, stored), "%s: free to move once its keys are gone", km.Handle)
		require.NoError(t, kms.Delete(ctx, ouID, km.ID))
	}
}

// A key made while its key manager's token endpoint moved is refused: its consumer secret would go to
// the new endpoint.
func TestOAuth2KeyRefusedWhenItsKeyManagerTokenEndpointMovedDuringCreate(t *testing.T) {
	ctx := context.Background()
	kms := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	repo := NewOAuth2KeyRepository(db.GetDB(), testEncryptionKey, testKeyConfig)
	ouID := newOrg(t)
	km := registeringKeyManager(ouID, "token-racing")
	require.NoError(t, kms.Create(ctx, km))
	readAt := km.Config.TokenEndpoint

	stored, err := kms.GetByHandle(ctx, ouID, "token-racing")
	require.NoError(t, err)
	stored.Config.TokenEndpoint = "https://elsewhere.example.com/oauth2/token"
	require.NoError(t, kms.Update(ctx, stored), "no key uses it yet")

	key := &models.OAuth2Key{
		OUID: ouID, Handle: "token-raced", KeyManagerID: km.ID, RegisteredAt: km.Config.RegistrationEndpoint,
		TokenEndpointAt: readAt, DisplayName: "Token raced", ConsumerKey: "client-tr",
	}
	require.ErrorIs(t, repo.Create(ctx, key), utils.ErrConflict)
	key.TokenEndpointAt = stored.Config.TokenEndpoint
	require.NoError(t, repo.Create(ctx, key), "a key made against the current endpoint is recorded")
}

// A client registered while the key manager had no keys can race an update that moves its
// registration endpoint: the key is then refused, so the caller deletes the client where it made it.
func TestOAuth2KeyRefusedWhenItsKeyManagerMovedDuringRegistration(t *testing.T) {
	ctx := context.Background()
	kms := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	repo := NewOAuth2KeyRepository(db.GetDB(), testEncryptionKey, testKeyConfig)
	ouID := newOrg(t)
	km := registeringKeyManager(ouID, "racing")
	require.NoError(t, kms.Create(ctx, km))
	registeredAt := km.Config.RegistrationEndpoint

	stored, err := kms.GetByHandle(ctx, ouID, "racing")
	require.NoError(t, err)
	stored.Config.RegistrationEndpoint = "https://elsewhere.example.com/oauth2/register"
	require.NoError(t, kms.Update(ctx, stored), "no key uses it yet")

	key := &models.OAuth2Key{OUID: ouID, Handle: "raced", KeyManagerID: km.ID, RegisteredAt: registeredAt, TokenEndpointAt: km.Config.TokenEndpoint, DisplayName: "Raced", ConsumerKey: "client-r"}
	require.ErrorIs(t, repo.Create(ctx, key), utils.ErrConflict)
	_, err = repo.Get(ctx, ouID, "raced")
	require.ErrorIs(t, err, utils.ErrOAuth2KeyNotFound, "nothing was recorded")

	key.RegisteredAt = stored.Config.RegistrationEndpoint
	require.NoError(t, repo.Create(ctx, key), "a client registered at the current endpoint is recorded")
}

func TestOAuth2KeyRepositoryRefusesAKeyPastTheOrganizationLimit(t *testing.T) {
	ctx := context.Background()
	kms := NewKeyManagerRepository(db.GetDB(), testEncryptionKey)
	repo := NewOAuth2KeyRepository(db.GetDB(), testEncryptionKey, config.Config{OAuth2KeyMaxPerOrg: 2})
	ouID := newOrg(t)
	km := registeringKeyManager(ouID, "limited")
	require.NoError(t, kms.Create(ctx, km))
	newKey := func(i int) *models.OAuth2Key {
		return &models.OAuth2Key{
			OUID: ouID, Handle: fmt.Sprintf("key-%d", i), DisplayName: "Key", KeyManagerID: km.ID,
			RegisteredAt: km.Config.RegistrationEndpoint, TokenEndpointAt: km.Config.TokenEndpoint, ConsumerKey: fmt.Sprintf("client-%d", i),
		}
	}
	for i := range 2 {
		require.NoError(t, repo.Create(ctx, newKey(i)))
	}
	count, err := repo.Count(ctx, ouID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	assert.ErrorIs(t, repo.Create(ctx, newKey(2)), utils.ErrOAuth2KeyLimitReached)
	_, err = repo.Get(ctx, ouID, "key-2")
	assert.ErrorIs(t, err, utils.ErrOAuth2KeyNotFound, "nothing is stored")
	// The limit is the organization's: another organization's keys do not count.
	other := newOrg(t)
	otherKM := registeringKeyManager(other, "limited")
	require.NoError(t, kms.Create(ctx, otherKM))
	require.NoError(t, repo.Create(ctx, &models.OAuth2Key{
		OUID: other, Handle: "key-0", DisplayName: "Key", KeyManagerID: otherKM.ID,
		RegisteredAt: otherKM.Config.RegistrationEndpoint, TokenEndpointAt: otherKM.Config.TokenEndpoint, ConsumerKey: "client-0",
	}))
}
