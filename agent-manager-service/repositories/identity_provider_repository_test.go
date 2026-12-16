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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/connpool"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"github.com/wso2/agent-manager/agent-manager-service/vault"
	"github.com/wso2/agent-manager/agent-manager-service/vault/vaulttest"
)

// thunderID is the provider of a registering identity provider.
var thunderID = "thunderid"

func registeringIdentityProvider(ouID, handle string) *models.IdentityProvider {
	return &models.IdentityProvider{
		OUID: ouID, Handle: handle, DisplayName: "Registering " + handle, Type: thunderID,
		Config: models.IdentityProviderConfig{
			TokenEndpoint:        "https://idp.example.com/oauth2/token",
			RegistrationEndpoint: "https://idp.example.com/oauth2/register",
			AuthMethod:           "client_credentials", ClientID: "admin", Scopes: []string{"dcr"},
		},
		Credential: "secret-1",
	}
}

func TestIdentityProviderRepositoryLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := NewIdentityProviderRepository(db.GetDB(), testSecrets(t))
	ouID := newOrg(t)

	idp := registeringIdentityProvider(ouID, "thunder")
	require.NoError(t, repo.Create(ctx, idp))
	require.NotNil(t, idp.CredentialRef, "the credential is kept in the secrets table")

	provision := &models.IdentityProvider{
		OUID: ouID, Handle: "imported", DisplayName: "Imported",
		Type: models.IdentityProviderTypeProvision, Config: models.IdentityProviderConfig{TokenEndpoint: "https://other.example.com/token"},
	}
	require.NoError(t, repo.Create(ctx, provision))
	assert.Nil(t, provision.CredentialRef)

	// More than one per organization, and the handle is unique within it.
	list, total, err := repo.List(ctx, ouID, Page{})
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, int64(2), total)
	page, total, err := repo.List(ctx, ouID, Page{Limit: 1, Offset: 1})
	require.NoError(t, err)
	assert.Len(t, page, 1)
	assert.Equal(t, int64(2), total, "the total counts every identity provider, not the page")
	assert.ErrorIs(t, repo.Create(ctx, registeringIdentityProvider(ouID, "thunder")), utils.ErrIdentityProviderHandleTaken)
	// The same handle is free in another organization.
	other := registeringIdentityProvider(newOrg(t), "thunder")
	require.NoError(t, repo.Create(ctx, other))
	t.Cleanup(func() { assert.NoError(t, repo.Delete(ctx, other.OUID, other.ID)) })

	// Reads never carry the credential, except GetWithSecret.
	got, err := repo.GetByHandle(ctx, ouID, "thunder")
	require.NoError(t, err)
	assert.Empty(t, got.Credential)
	assert.Equal(t, idp.Config, got.Config, "the configuration round-trips through the JSON column")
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
	secretID := *withSecret.CredentialRef

	withSecret.Credential = "secret-2"
	withSecret.Handle = "thunder-renamed"
	require.NoError(t, repo.Update(ctx, withSecret))
	rotated, err := repo.GetWithSecret(ctx, ouID, "thunder")
	require.NoError(t, err, "the handle is fixed at creation and not written")
	assert.Equal(t, "secret-2", rotated.Credential)
	assert.Equal(t, secretID, *rotated.CredentialRef, "the secret row is rewritten, not replaced")

	// A write based on a stale read is refused rather than undoing the newer one.
	stale := *got
	stale.DisplayName = "Stale"
	assert.ErrorIs(t, repo.Update(ctx, &stale), httpx.ErrConflict)

	// Delete removes the row and its credential.
	require.NoError(t, repo.Delete(ctx, ouID, idp.ID))
	var secrets int64
	require.NoError(t, db.GetDB().Model(&models.Secret{}).Where("id = ?", secretID).Count(&secrets).Error)
	assert.Zero(t, secrets)
	assert.ErrorIs(t, repo.Delete(ctx, ouID, idp.ID), utils.ErrIdentityProviderNotFound)
	require.NoError(t, repo.Delete(ctx, ouID, provision.ID))
}

func TestIdentityProviderRepositoryReadsTheCredentialOfTheRevisionItReturns(t *testing.T) {
	ctx := context.Background()
	repo := NewIdentityProviderRepository(db.GetDB(), testSecrets(t))
	ouID := newOrg(t)
	idp := registeringIdentityProvider(ouID, "racing")
	require.NoError(t, repo.Create(ctx, idp))
	t.Cleanup(func() { _ = repo.Delete(ctx, ouID, idp.ID) })

	// The first time the credential is read, another request commits a rotation that also moves the
	// token endpoint: the read in progress must not pair the old endpoint with the new credential.
	armed := true
	const callback = "test:rotate-between-reads"
	require.NoError(t, db.GetDB().Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if !armed || tx.Statement.Table != "secrets" {
			return
		}
		armed = false
		current, err := repo.GetByHandle(ctx, ouID, "racing")
		require.NoError(t, err)
		current.Credential = "secret-2"
		current.Config.TokenEndpoint = "https://moved.example.com/oauth2/token"
		require.NoError(t, repo.Update(ctx, current))
	}))
	t.Cleanup(func() { _ = db.GetDB().Callback().Query().Remove(callback) })

	got, err := repo.GetWithSecret(ctx, ouID, "racing")
	require.NoError(t, err)
	assert.False(t, armed, "the rotation ran between the two reads")
	assert.Equal(t, "https://moved.example.com/oauth2/token", got.Config.TokenEndpoint)
	assert.Equal(t, "secret-2", got.Credential, "the endpoint and the credential are from the same revision")
}

func TestIdentityProviderRepositoryDeleteOfARowAnotherRequestDeletedIsNotFound(t *testing.T) {
	ctx := context.Background()
	repo := NewIdentityProviderRepository(db.GetDB(), testSecrets(t))
	ouID := newOrg(t)
	idp := registeringIdentityProvider(ouID, "racing-delete")
	require.NoError(t, repo.Create(ctx, idp))
	t.Cleanup(func() { _ = repo.Delete(ctx, ouID, idp.ID) })

	// Once the delete has read the row, another request deletes it. Done in the same transaction, which
	// is what that request's committed delete looks like to this one by the time it deletes.
	armed := true
	const callback = "test:delete-between-read-and-delete"
	require.NoError(t, db.GetDB().Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if !armed || tx.Statement.Table != "identity_providers" {
			return
		}
		armed = false
		require.NoError(t, tx.Session(&gorm.Session{NewDB: true}).Exec("DELETE FROM identity_providers WHERE id = ?", idp.ID).Error)
	}))
	t.Cleanup(func() { _ = db.GetDB().Callback().Query().Remove(callback) })

	err := repo.Delete(ctx, ouID, idp.ID)
	assert.False(t, armed, "the other delete ran between the read and the delete")
	assert.ErrorIs(t, err, utils.ErrIdentityProviderNotFound, "only one of two deletes succeeds")
}

// noLocalVault is a secret store that can neither seal nor open a value: the local vault is missing.
func noLocalVault() *SecretStore {
	return NewSecretStore(vault.Of(vaulttest.NewExternal()))
}

func TestIdentityProviderRepositoryReportsWhatItCannotDo(t *testing.T) {
	ctx := context.Background()
	repo := NewIdentityProviderRepository(db.GetDB(), testSecrets(t))
	ouID := newOrg(t)
	idp := registeringIdentityProvider(ouID, "thunder")
	require.NoError(t, repo.Create(ctx, idp))
	t.Cleanup(func() { assert.NoError(t, repo.Delete(ctx, ouID, idp.ID)) })

	t.Run("a database that does not answer", func(t *testing.T) {
		done, cancel := context.WithCancel(ctx)
		cancel()
		_, _, err := repo.List(done, ouID, Page{})
		assert.ErrorContains(t, err, "failed to count identity providers")
		_, err = repo.GetByHandle(done, ouID, "thunder")
		require.Error(t, err)
		assert.NotErrorIs(t, err, utils.ErrIdentityProviderNotFound, "a failed read is not a missing row")
		assert.ErrorContains(t, repo.Create(done, registeringIdentityProvider(ouID, "other")), "failed to create identity provider")
		assert.ErrorContains(t, repo.Update(done, idp), "failed to update identity provider")
		assert.Error(t, repo.Delete(done, ouID, idp.ID))
	})

	t.Run("a credential the secret store cannot seal or open", func(t *testing.T) {
		broken := NewIdentityProviderRepository(db.GetDB(), noLocalVault())
		require.Error(t, broken.Create(ctx, registeringIdentityProvider(ouID, "unsealed")))
		_, err := broken.GetByHandle(ctx, ouID, "unsealed")
		assert.ErrorIs(t, err, utils.ErrIdentityProviderNotFound, "nothing is stored")

		_, err = broken.GetWithSecret(ctx, ouID, "thunder")
		assert.ErrorContains(t, err, "read identity provider credential")

		stored, err := repo.GetByHandle(ctx, ouID, "thunder")
		require.NoError(t, err)
		stored.Credential = "secret-2"
		require.Error(t, broken.Update(ctx, stored))
	})

	t.Run("an update of a row that is gone", func(t *testing.T) {
		gone := registeringIdentityProvider(ouID, "gone")
		gone.ID = NewID()
		assert.ErrorIs(t, repo.Update(ctx, gone), utils.ErrIdentityProviderNotFound)
	})

	t.Run("two writes in one clock tick still advance the revision", func(t *testing.T) {
		ahead := time.Now().Add(time.Hour).UTC()
		require.NoError(t, db.GetDB().Model(&models.IdentityProvider{}).Where("id = ?", idp.ID).Update("updated_at", ahead).Error)
		stored, err := repo.GetByHandle(ctx, ouID, "thunder")
		require.NoError(t, err)
		require.NoError(t, repo.Update(ctx, stored))
		assert.True(t, stored.UpdatedAt.After(ahead), "the revision moves past the stored one")
	})
}

// referenceWriter exercises the synchronous staging path with an in-memory vault.
type referenceWriter struct{ *vaulttest.External }

func (w referenceWriter) Reserve(ref vault.Ref) (string, error) { return w.PromotionReference(ref) }
func (w referenceWriter) Abandon(ctx context.Context, ref vault.Ref, path string) error {
	return w.Destroy(ctx, ref, vault.Sealed{ExternalRef: path})
}

func TestIdentityProviderStagesRegistrationCredentials(t *testing.T) {
	ctx := t.Context()
	writer := referenceWriter{vaulttest.NewExternal()}
	store := NewSecretStore(vault.Of(writer))
	gdb := db.GetDB()
	org := newOrg(t)
	_, err := store.PrepareWrite(ctx, gdb, org, identityProviderSecretOwner, NewID(), nil)
	require.ErrorContains(t, err, "empty")
	require.Zero(t, writer.Len())
	providers := NewIdentityProviderRepository(gdb, store)
	keys := NewOAuth2KeyRepository(gdb, store)
	idp := registeringIdentityProvider(org, "example")
	require.NoError(t, providers.Create(ctx, idp))
	got, err := providers.GetWithSecret(ctx, org, idp.Handle)
	require.NoError(t, err)
	require.Equal(t, "secret-1", got.Credential)
	got.Credential = "secret-2"
	require.NoError(t, providers.Update(ctx, got))
	updated, err := providers.GetWithSecret(ctx, org, idp.Handle)
	require.NoError(t, err)
	require.Equal(t, "secret-2", updated.Credential)
	key := &models.OAuth2Key{OUID: org, Handle: "orders", IdentityProviderID: idp.ID, RegisteredAt: idp.Config.RegistrationEndpoint, DisplayName: "Orders", ConsumerKey: "client", RegistrationToken: "first"}
	require.NoError(t, keys.Create(ctx, key))
	saved, err := keys.GetWithSecret(ctx, org, key.Handle)
	require.NoError(t, err)
	require.Equal(t, "first", saved.RegistrationToken)
	saved.RegistrationToken = "second"
	require.NoError(t, keys.SetRegistration(ctx, saved))
	rotated, err := keys.GetWithSecret(ctx, org, key.Handle)
	require.NoError(t, err)
	require.Equal(t, "second", rotated.RegistrationToken)
	require.Equal(t, key.RegistrationTokenRef, rotated.RegistrationTokenRef)
}

func TestIdentityProviderUpdateRetriesFromOriginalRevision(t *testing.T) {
	gdb := db.GetDB()
	repo := NewIdentityProviderRepository(gdb, testSecrets(t))
	idp := registeringIdentityProvider(newOrg(t), "retry-update")
	require.NoError(t, repo.Create(t.Context(), idp))
	t.Cleanup(func() { assert.NoError(t, repo.Delete(context.Background(), idp.OUID, idp.ID)) })
	original := idp.UpdatedAt
	idp.Credential = ""
	idp.DisplayName = "Retried"
	type retryKey struct{}
	ctx := context.WithValue(t.Context(), retryKey{}, true)
	attempts := 0
	const callback = "test:retry_identity_provider_update"
	require.NoError(t, gdb.Callback().Update().After("gorm:update").Register(callback, func(tx *gorm.DB) {
		if _, saving := tx.Statement.Dest.(*models.IdentityProvider); saving && tx.Statement.Context.Value(retryKey{}) == true {
			attempts++
			if attempts == 1 {
				tx.AddError(connpool.ErrWriterBusy)
			}
		}
	}))
	t.Cleanup(func() { assert.NoError(t, gdb.Callback().Update().Remove(callback)) })
	require.NoError(t, repo.Update(ctx, idp))
	assert.Equal(t, 2, attempts)
	assert.True(t, idp.UpdatedAt.After(original))
}
