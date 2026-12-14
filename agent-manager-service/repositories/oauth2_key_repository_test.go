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
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestOAuth2KeyRepositoryLifecycle(t *testing.T) {
	ctx := context.Background()
	idps := NewIdentityProviderRepository(db.GetDB(), testSecrets(t))
	repo := NewOAuth2KeyRepository(db.GetDB(), testSecrets(t))
	ouID := newOrg(t)
	idp := registeringIdentityProvider(ouID, "thunder")
	require.NoError(t, idps.Create(ctx, idp))

	key := &models.OAuth2Key{
		OUID: ouID, Handle: "orders", IdentityProviderID: idp.ID, RegisteredAt: idp.Config.RegistrationEndpoint, DisplayName: "Orders", ConsumerKey: "client-1",
		Config:            models.OAuth2KeyConfig{RegistrationClientURI: "https://idp.example.com/oauth2/register/client-1"},
		RegistrationToken: "registration-token-1",
	}
	require.NoError(t, repo.Create(ctx, key))
	require.NotNil(t, key.RegistrationTokenRef, "the registration token is kept in the secrets table")
	assert.ErrorIs(t, repo.Create(ctx, &models.OAuth2Key{OUID: ouID, Handle: "again", IdentityProviderID: idp.ID, RegisteredAt: idp.Config.RegistrationEndpoint, DisplayName: "Again", ConsumerKey: "client-1"}),
		utils.ErrOAuth2KeyClientTaken, "a client is recorded once per identity provider")
	assert.ErrorIs(t, repo.Create(ctx, &models.OAuth2Key{OUID: ouID, Handle: "orders", IdentityProviderID: idp.ID, RegisteredAt: idp.Config.RegistrationEndpoint, DisplayName: "Orders 2", ConsumerKey: "client-2"}),
		utils.ErrOAuth2KeyHandleTaken, "a name is used once per organization")

	// Reads carry the identity provider, and no token except GetWithSecret.
	list, total, err := repo.List(ctx, ouID, "", Page{})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, int64(1), total)
	assert.Equal(t, "thunder", list[0].IdentityProviderHandle)
	none, total, err := repo.List(ctx, ouID, "another", Page{})
	require.NoError(t, err)
	assert.Empty(t, none, "filtered by identity provider")
	assert.Zero(t, total)
	assert.Equal(t, idp.DisplayName, list[0].IdentityProviderName)
	assert.Equal(t, key.Config, list[0].Config)
	assert.Empty(t, list[0].RegistrationToken)
	got, err := repo.GetWithSecret(ctx, ouID, key.Handle)
	require.NoError(t, err)
	assert.Equal(t, "registration-token-1", got.RegistrationToken)
	_, err = repo.Get(ctx, newOrg(t), key.Handle)
	assert.ErrorIs(t, err, utils.ErrOAuth2KeyNotFound, "another organization cannot read it")

	// An identity provider with keys cannot be deleted.
	assert.ErrorIs(t, idps.Delete(ctx, ouID, idp.ID), utils.ErrIdentityProviderHasOAuth2Keys)

	// A rotated token is rewritten; an empty one removes the secret.
	got.RegistrationToken = "registration-token-2"
	require.NoError(t, repo.SetRegistration(ctx, got))
	rotated, err := repo.GetWithSecret(ctx, ouID, key.Handle)
	require.NoError(t, err)
	assert.Equal(t, "registration-token-2", rotated.RegistrationToken)
	assert.Equal(t, *key.RegistrationTokenRef, *rotated.RegistrationTokenRef)
	rotated.RegistrationToken = ""
	require.NoError(t, repo.SetRegistration(ctx, rotated))
	cleared, err := repo.GetWithSecret(ctx, ouID, key.Handle)
	require.NoError(t, err)
	assert.Nil(t, cleared.RegistrationTokenRef)
	var secrets int64
	require.NoError(t, db.GetDB().Model(&models.Secret{}).Where("id = ?", *key.RegistrationTokenRef).Count(&secrets).Error)
	assert.Zero(t, secrets)

	require.NoError(t, repo.Delete(ctx, ouID, key.ID))
	assert.ErrorIs(t, repo.Delete(ctx, ouID, key.ID), utils.ErrOAuth2KeyNotFound)
	require.NoError(t, idps.Delete(ctx, ouID, idp.ID), "free to delete once its keys are gone")
}

func TestOAuth2KeyRepositoryReportsWhatItCannotDo(t *testing.T) {
	ctx := context.Background()
	idps := NewIdentityProviderRepository(db.GetDB(), testSecrets(t))
	repo := NewOAuth2KeyRepository(db.GetDB(), testSecrets(t))
	ouID := newOrg(t)
	idp := registeringIdentityProvider(ouID, "thunder")
	require.NoError(t, idps.Create(ctx, idp))
	key := &models.OAuth2Key{
		OUID: ouID, Handle: "orders", DisplayName: "Orders", IdentityProviderID: idp.ID, RegisteredAt: idp.Config.RegistrationEndpoint,
		ConsumerKey: "client-1", RegistrationToken: "rat-1",
	}
	require.NoError(t, repo.Create(ctx, key))
	t.Cleanup(func() {
		assert.NoError(t, repo.Delete(ctx, ouID, key.ID))
		assert.NoError(t, idps.Delete(ctx, ouID, idp.ID))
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
		assert.ErrorContains(t, repo.SetRegistration(done, key), "failed to update the registration")
		_, _, err = repo.ClearRegistration(done, key, "rat-1")
		assert.ErrorContains(t, err, "failed to clear the registration")
		assert.ErrorContains(t, repo.Delete(done, ouID, key.ID), "failed to delete OAuth2 key")
	})

	t.Run("a registration token the secret store cannot seal or open", func(t *testing.T) {
		broken := NewOAuth2KeyRepository(db.GetDB(), noLocalVault())
		unsealed := &models.OAuth2Key{
			OUID: ouID, Handle: "unsealed", DisplayName: "Unsealed", IdentityProviderID: idp.ID, RegisteredAt: idp.Config.RegistrationEndpoint,
			ConsumerKey: "client-2", RegistrationToken: "rat-2",
		}
		assert.ErrorContains(t, broken.Create(ctx, unsealed), "failed to create OAuth2 key")

		_, err := broken.GetWithSecret(ctx, ouID, "orders")
		assert.ErrorContains(t, err, "read OAuth2 key registration token")

		rotated := *key
		rotated.RegistrationToken = "rat-3"
		assert.Error(t, broken.SetRegistration(ctx, &rotated))
		_, _, err = broken.ClearRegistration(ctx, &rotated, "rat-1")
		assert.Error(t, err)
	})

	t.Run("a key that is gone", func(t *testing.T) {
		gone := *key
		gone.ID = NewID()
		assert.ErrorIs(t, repo.SetRegistration(ctx, &gone), utils.ErrOAuth2KeyNotFound)
		assert.ErrorIs(t, repo.Update(ctx, &gone), utils.ErrOAuth2KeyNotFound)
		_, _, err := repo.ClearRegistration(ctx, &gone, "rat-1")
		assert.ErrorIs(t, err, utils.ErrOAuth2KeyNotFound)
		assert.ErrorIs(t, repo.Delete(ctx, ouID, gone.ID), utils.ErrOAuth2KeyNotFound)
	})
}

func TestOAuth2KeyRepositoryClearsOnlyTheRejectedRegistrationToken(t *testing.T) {
	ctx := context.Background()
	idps := NewIdentityProviderRepository(db.GetDB(), testSecrets(t))
	repo := NewOAuth2KeyRepository(db.GetDB(), testSecrets(t))
	ouID := newOrg(t)
	idp := registeringIdentityProvider(ouID, "thunder")
	require.NoError(t, idps.Create(ctx, idp))
	key := &models.OAuth2Key{
		OUID: ouID, Handle: "orders", DisplayName: "Orders", IdentityProviderID: idp.ID, RegisteredAt: idp.Config.RegistrationEndpoint,
		ConsumerKey: "client-1", RegistrationToken: "rat-1",
	}
	require.NoError(t, repo.Create(ctx, key))
	t.Cleanup(func() {
		assert.NoError(t, repo.Delete(ctx, ouID, key.ID))
		assert.NoError(t, idps.Delete(ctx, ouID, idp.ID))
	})

	// Another request stored rat-2 after this one sent rat-1: rat-2 stays, and is handed back.
	newer := *key
	newer.RegistrationToken = "rat-2"
	require.NoError(t, repo.SetRegistration(ctx, &newer))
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
	assert.Nil(t, after.RegistrationTokenRef, "its secret is released")

	// Already cleared by another request: nothing more to remove, and this call says so.
	current, cleared, err = repo.ClearRegistration(ctx, stored, "rat-2")
	require.NoError(t, err)
	assert.Empty(t, current)
	assert.False(t, cleared)
}

// A read running alongside registration changes always gets one registration's URI and token.
func TestOAuth2KeyRegistrationIsReadAsOneRegistration(t *testing.T) {
	ctx := context.Background()
	idps := NewIdentityProviderRepository(db.GetDB(), testSecrets(t))
	repo := NewOAuth2KeyRepository(db.GetDB(), testSecrets(t))
	ouID := newOrg(t)
	idp := registeringIdentityProvider(ouID, "consistent")
	require.NoError(t, idps.Create(ctx, idp))
	uri := func(i int) string { return fmt.Sprintf("https://idp.example.com/oauth2/register/client-%d", i) }
	key := &models.OAuth2Key{
		OUID: ouID, Handle: "consistent", DisplayName: "Consistent", IdentityProviderID: idp.ID, RegisteredAt: idp.Config.RegistrationEndpoint,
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
			assert.NoError(t, repo.SetRegistration(ctx, &next))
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

func TestIdentityProviderRegistrationEndpointStaysWhileKeysUseIt(t *testing.T) {
	ctx := context.Background()
	idps := NewIdentityProviderRepository(db.GetDB(), testSecrets(t))
	repo := NewOAuth2KeyRepository(db.GetDB(), testSecrets(t))
	ouID := newOrg(t)
	idp := registeringIdentityProvider(ouID, "moving")
	require.NoError(t, idps.Create(ctx, idp))
	key := &models.OAuth2Key{OUID: ouID, Handle: "on-moving", IdentityProviderID: idp.ID, RegisteredAt: idp.Config.RegistrationEndpoint, DisplayName: "On moving", ConsumerKey: "client-m"}
	require.NoError(t, repo.Create(ctx, key))

	stored, err := idps.GetByHandle(ctx, ouID, "moving")
	require.NoError(t, err)
	stored.Config.RegistrationEndpoint = "https://elsewhere.example.com/oauth2/register"
	assert.ErrorIs(t, idps.Update(ctx, stored), utils.ErrIdentityProviderRegistrationInUse,
		"the key's client is reached through the registration endpoint")

	// Anything else may still change, and once the keys are gone, so may the endpoint.
	stored, err = idps.GetByHandle(ctx, ouID, "moving")
	require.NoError(t, err)
	stored.DisplayName = "Renamed"
	require.NoError(t, idps.Update(ctx, stored))
	require.NoError(t, repo.Delete(ctx, ouID, key.ID))
	stored.Config.RegistrationEndpoint = "https://elsewhere.example.com/oauth2/register"
	require.NoError(t, idps.Update(ctx, stored))
	require.NoError(t, idps.Delete(ctx, ouID, idp.ID))
}

// A client registered while the identity provider had no keys can race an update that moves its
// registration endpoint: the key is then refused, so the caller deletes the client where it made it.
func TestOAuth2KeyRefusedWhenItsIdentityProviderMovedDuringRegistration(t *testing.T) {
	ctx := context.Background()
	idps := NewIdentityProviderRepository(db.GetDB(), testSecrets(t))
	repo := NewOAuth2KeyRepository(db.GetDB(), testSecrets(t))
	ouID := newOrg(t)
	idp := registeringIdentityProvider(ouID, "racing")
	require.NoError(t, idps.Create(ctx, idp))
	registeredAt := idp.Config.RegistrationEndpoint

	stored, err := idps.GetByHandle(ctx, ouID, "racing")
	require.NoError(t, err)
	stored.Config.RegistrationEndpoint = "https://elsewhere.example.com/oauth2/register"
	require.NoError(t, idps.Update(ctx, stored), "no key uses it yet")

	key := &models.OAuth2Key{OUID: ouID, Handle: "raced", IdentityProviderID: idp.ID, RegisteredAt: registeredAt, DisplayName: "Raced", ConsumerKey: "client-r"}
	require.ErrorIs(t, repo.Create(ctx, key), httpx.ErrConflict)
	_, err = repo.Get(ctx, ouID, "raced")
	require.ErrorIs(t, err, utils.ErrOAuth2KeyNotFound, "nothing was recorded")

	key.RegisteredAt = stored.Config.RegistrationEndpoint
	require.NoError(t, repo.Create(ctx, key), "a client registered at the current endpoint is recorded")
}
