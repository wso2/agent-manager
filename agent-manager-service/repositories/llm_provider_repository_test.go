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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
)

func TestLLMProviderRepo_Update_NameAndVersion(t *testing.T) {
	for _, tt := range []struct {
		name         string
		otherVersion string
		updateName   string
		wantConflict bool
	}{
		{name: "free target pair despite old version collision", otherVersion: "v1.0", updateName: "Provider A"},
		{name: "duplicate target pair rolls back", otherVersion: "v2.0", updateName: "Provider A", wantConflict: true},
		{name: "version only without a rename", otherVersion: "v1.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gdb := db.GetDB()
			repo := NewLLMProviderRepo(gdb)
			orgUUID := uuid.New().String()
			create := func(handle, name, version string) *models.LLMProvider {
				provider := &models.LLMProvider{
					Description:    "original description",
					TemplateHandle: "openai",
					Configuration: models.LLMProviderConfig{
						Name: name, Handle: handle, Version: version, Template: "openai",
					},
					Status: "CREATED",
				}
				require.NoError(t, repo.Create(gdb, provider, handle, name, version, orgUUID))
				t.Cleanup(func() {
					gdb.Exec("DELETE FROM llm_providers WHERE uuid = ?", provider.UUID)
					gdb.Exec("DELETE FROM artifacts WHERE uuid = ?", provider.UUID)
				})
				return provider
			}
			create("provider-a", "Provider A", tt.otherVersion)
			provider := create("provider-b", "Provider B", "v1.0")
			updates := &models.LLMProvider{
				Description:    "updated description",
				TemplateHandle: "openai",
				Configuration: models.LLMProviderConfig{
					Name: tt.updateName, Handle: "provider-b", Version: "v2.0", Template: "openai",
				},
			}

			err := repo.Update(context.Background(), updates, provider.UUID.String(), orgUUID)
			if tt.wantConflict {
				var pgErr *pgconn.PgError
				require.ErrorAs(t, err, &pgErr)
				require.Equal(t, "23505", pgErr.Code)
				require.Equal(t, "uq_artifact_name_version_ou_id", pgErr.ConstraintName)
			} else {
				require.NoError(t, err)
			}

			stored, err := repo.GetByUUID(provider.UUID.String(), orgUUID)
			require.NoError(t, err)
			require.Equal(t, "provider-b", stored.Artifact.Handle)
			if tt.wantConflict {
				require.Equal(t, "Provider B", stored.Artifact.Name)
				require.Equal(t, "v1.0", stored.Artifact.Version)
				require.Equal(t, provider.Configuration, stored.Configuration)
				require.Equal(t, provider.Description, stored.Description)
			} else {
				expectedName := tt.updateName
				if expectedName == "" {
					expectedName = "Provider B"
				}
				require.Equal(t, expectedName, stored.Artifact.Name)
				require.Equal(t, "v2.0", stored.Artifact.Version)
				require.Equal(t, updates.Configuration, stored.Configuration)
				require.Equal(t, updates.Description, stored.Description)
			}
		})
	}
}

// TestLLMProviderRepo_Update_SyncsArtifactName guards against a regression
// where renaming a provider updated configuration.name (an internal JSONB
// field) but left artifacts.name untouched. Every read path — both the list
// and detail LLM provider responses — serves the display name from
// artifacts.name (see utils.ConvertModelToSpecLLMProvider{ListItem}Response),
// so without this sync a rename silently never shows up anywhere in the API.
func TestLLMProviderRepo_Update_SyncsArtifactName(t *testing.T) {
	gdb := db.GetDB()
	repo := NewLLMProviderRepo(gdb)
	orgUUID := uuid.New().String()

	provider := &models.LLMProvider{
		TemplateHandle: "openai",
		Configuration: models.LLMProviderConfig{
			Name:     "Original Name",
			Handle:   "rename-sync-test-provider",
			Version:  "v1.0",
			Template: "openai",
		},
		Status: "CREATED",
	}
	require.NoError(t, repo.Create(gdb, provider, provider.Configuration.Handle,
		provider.Configuration.Name, provider.Configuration.Version, orgUUID))

	t.Cleanup(func() {
		gdb.Exec("DELETE FROM llm_providers WHERE uuid = ?", provider.UUID)
		gdb.Exec("DELETE FROM artifacts WHERE uuid = ?", provider.UUID)
	})

	updates := &models.LLMProvider{
		Configuration: models.LLMProviderConfig{
			Name:     "Renamed Provider",
			Handle:   provider.Configuration.Handle,
			Version:  provider.Configuration.Version,
			Template: provider.Configuration.Template,
		},
	}
	require.NoError(t, repo.Update(context.Background(), updates, provider.UUID.String(), orgUUID))

	var artifact models.Artifact
	require.NoError(t, gdb.First(&artifact, "uuid = ?", provider.UUID).Error)
	require.Equal(t, "Renamed Provider", artifact.Name,
		"Update must sync the new name into artifacts.name — that's what every read path serves as the provider's display name")
}

// TestLLMProviderRepo_Update_EmptyNameLeavesArtifactNameUnchanged confirms an
// update that carries no name (Configuration.Name == "") does not blank out
// the artifact's existing name — ArtifactRepo.Update conditionally applies
// each field, so this only holds if callers keep passing "" rather than a
// literal empty-string overwrite.
func TestLLMProviderRepo_Update_EmptyNameLeavesArtifactNameUnchanged(t *testing.T) {
	gdb := db.GetDB()
	repo := NewLLMProviderRepo(gdb)
	orgUUID := uuid.New().String()

	provider := &models.LLMProvider{
		TemplateHandle: "openai",
		Configuration: models.LLMProviderConfig{
			Name:     "Keep This Name",
			Handle:   "rename-sync-test-provider-2",
			Version:  "v1.0",
			Template: "openai",
		},
		Status: "CREATED",
	}
	require.NoError(t, repo.Create(gdb, provider, provider.Configuration.Handle,
		provider.Configuration.Name, provider.Configuration.Version, orgUUID))

	t.Cleanup(func() {
		gdb.Exec("DELETE FROM llm_providers WHERE uuid = ?", provider.UUID)
		gdb.Exec("DELETE FROM artifacts WHERE uuid = ?", provider.UUID)
	})

	updates := &models.LLMProvider{
		Description: "updated description only",
		Configuration: models.LLMProviderConfig{
			Handle:   provider.Configuration.Handle,
			Version:  provider.Configuration.Version,
			Template: provider.Configuration.Template,
		},
	}
	require.NoError(t, repo.Update(context.Background(), updates, provider.UUID.String(), orgUUID))

	var artifact models.Artifact
	require.NoError(t, gdb.First(&artifact, "uuid = ?", provider.UUID).Error)
	require.Equal(t, "Keep This Name", artifact.Name)
}

func newProviderSyncLocker(t *testing.T) LLMProviderSyncLocker {
	t.Helper()
	locker, ok := NewLLMProviderRepo(db.GetDB()).(LLMProviderSyncLocker)
	require.True(t, ok, "LLMProviderRepo must implement LLMProviderSyncLocker")
	return locker
}

// lockProviderSyncAsync calls LockProviderSync on its own goroutine and
// delivers the release func, or closes the channel on error.
func lockProviderSyncAsync(ctx context.Context, locker LLMProviderSyncLocker, providerUUID string) <-chan func() {
	acquired := make(chan func(), 1)
	go func() {
		release, err := locker.LockProviderSync(ctx, providerUUID)
		if err != nil {
			close(acquired)
			return
		}
		acquired <- release
	}()
	return acquired
}

func requireProviderSyncStillWaiting(t *testing.T, acquired <-chan func(), msg string) {
	t.Helper()
	select {
	case release, ok := <-acquired:
		if ok {
			release()
		}
		t.Fatal(msg)
	case <-time.After(300 * time.Millisecond):
	}
}

func requireProviderSyncAcquired(t *testing.T, acquired <-chan func(), msg string) func() {
	t.Helper()
	select {
	case release, ok := <-acquired:
		require.True(t, ok, msg)
		return release
	case <-time.After(5 * time.Second):
		t.Fatal(msg)
		return nil
	}
}

// TestLLMProviderRepo_LockProviderSync_SerializesSameProvider stands in for two
// replicas: each call runs on its own pooled connection, so only the database
// can make the second wait.
func TestLLMProviderRepo_LockProviderSync_SerializesSameProvider(t *testing.T) {
	locker := newProviderSyncLocker(t)
	providerUUID := uuid.NewString()

	release, err := locker.LockProviderSync(context.Background(), providerUUID)
	require.NoError(t, err)

	waiter := lockProviderSyncAsync(context.Background(), locker, providerUUID)
	requireProviderSyncStillWaiting(t, waiter, "a second sync of the same provider must wait for the first")

	release()
	requireProviderSyncAcquired(t, waiter, "the waiter must get the lock once the holder releases")()
}

func TestLLMProviderRepo_LockProviderSync_DifferentProvidersDoNotBlock(t *testing.T) {
	locker := newProviderSyncLocker(t)
	release, err := locker.LockProviderSync(context.Background(), uuid.NewString())
	require.NoError(t, err)
	defer release()

	other := lockProviderSyncAsync(context.Background(), locker, uuid.NewString())
	requireProviderSyncAcquired(t, other, "another provider's sync must not wait behind an unrelated one")()
}

func TestLLMProviderRepo_LockProviderSync_WaiterReturnsWhenCtxDone(t *testing.T) {
	locker := newProviderSyncLocker(t)
	providerUUID := uuid.NewString()
	release, err := locker.LockProviderSync(context.Background(), providerUUID)
	require.NoError(t, err)
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	waiterRelease, err := locker.LockProviderSync(ctx, providerUUID)
	require.Error(t, err, "a waiter whose context ends must give up instead of acquiring")
	require.Nil(t, waiterRelease)
	require.Less(t, time.Since(start), 5*time.Second, "the waiter must return promptly once its context ends")
}

// TestLLMProviderRepo_LockProviderSync_HeldPastHolderCtxCancel guards that the
// lock lives until release, not until the caller's context ends.
func TestLLMProviderRepo_LockProviderSync_HeldPastHolderCtxCancel(t *testing.T) {
	locker := newProviderSyncLocker(t)
	providerUUID := uuid.NewString()
	holderCtx, cancelHolder := context.WithCancel(context.Background())
	release, err := locker.LockProviderSync(holderCtx, providerUUID)
	require.NoError(t, err)
	cancelHolder()

	waiter := lockProviderSyncAsync(context.Background(), locker, providerUUID)
	requireProviderSyncStillWaiting(t, waiter, "the lock must stay held after the holder's context is cancelled")

	release()
	requireProviderSyncAcquired(t, waiter, "the waiter must get the lock once the holder releases")()
}

// TestLLMProviderRepo_LockProviderSync_HolderCanUseCappedPool is the review
// scenario from #2482 applied here: with DB_MAX_OPEN_COUNT=1, a held sync lock
// must not take the connection the sync needs to read its provider.
func TestLLMProviderRepo_LockProviderSync_HolderCanUseCappedPool(t *testing.T) {
	repo := NewLLMProviderRepo(cappedPool(t, 1))
	providerUUID := uuid.NewString()

	release, err := repo.(LLMProviderSyncLocker).LockProviderSync(context.Background(), providerUUID)
	require.NoError(t, err)
	defer release()

	// GetByUUID takes no context, so bound it from outside. A missing provider
	// is fine: the point is that the query reaches the database at all.
	done := make(chan struct{})
	go func() {
		_, _ = repo.GetByUUID(providerUUID, "org-"+uuid.NewString())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		release() // frees the capped pool's only connection so the goroutine can finish
		t.Fatal("the holder must still reach the database through a capped pool")
	}
}

// A page of an organization's providers that take API keys comes in name order, ignoring case, with
// every such provider counted; the API keys of chosen providers come only from that organization.
func TestLLMProviderRepo_ListTakingAPIKeysAndTheirKeys(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	providers, keys := NewLLMProviderRepo(gdb), NewAPIKeyRepo(gdb)
	orgUUID, otherOrg := uuid.New().String(), uuid.New().String()
	on, off := true, false
	takesKeys := &models.SecurityConfig{APIKey: &models.APIKeySecurity{Enabled: &on}}
	create := func(org, handle, name string, security *models.SecurityConfig) *models.LLMProvider {
		provider := &models.LLMProvider{
			TemplateHandle: "openai", Status: "CREATED",
			Configuration: models.LLMProviderConfig{Name: name, Handle: handle, Version: "v1.0", Template: "openai", Security: security},
		}
		require.NoError(t, providers.Create(gdb, provider, handle, name, "v1.0", org))
		t.Cleanup(func() {
			gdb.Exec("DELETE FROM api_keys WHERE artifact_uuid = ?", provider.UUID)
			gdb.Exec("DELETE FROM llm_providers WHERE uuid = ?", provider.UUID)
			gdb.Exec("DELETE FROM artifacts WHERE uuid = ?", provider.UUID)
		})
		return provider
	}
	zeta := create(orgUUID, "zeta", "Zeta", takesKeys)
	alpha := create(orgUUID, "alpha", "alpha", takesKeys)
	beta := create(orgUUID, "beta", "Beta", takesKeys)
	create(orgUUID, "no-keys", "Aaa no keys", &models.SecurityConfig{APIKey: &models.APIKeySecurity{Enabled: &off}})
	create(orgUUID, "security-off", "Aaa security off", &models.SecurityConfig{Enabled: &off, APIKey: &models.APIKeySecurity{Enabled: &on}})
	create(orgUUID, "unsecured", "Aaa unsecured", nil)
	foreign := create(otherOrg, "foreign", "Foreign", takesKeys)

	page, total, err := providers.ListTakingAPIKeys(ctx, orgUUID, 2, 0)
	require.NoError(t, err)
	require.Equal(t, int64(3), total, "only the organization's providers that take API keys")
	require.Equal(t, []string{"alpha", "Beta"}, []string{page[0].Artifact.Name, page[1].Artifact.Name})
	page, _, err = providers.ListTakingAPIKeys(ctx, orgUUID, 2, 2)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, zeta.UUID, page[0].UUID)

	require.NoError(t, keys.Upsert(newTestStoredKey(alpha.UUID, orgUUID, "hash-alpha")))
	require.NoError(t, keys.Upsert(newTestStoredKey(beta.UUID, orgUUID, "hash-beta")))
	require.NoError(t, keys.Upsert(newTestStoredKey(foreign.UUID, otherOrg, "hash-foreign")))
	test := newTestStoredKey(alpha.UUID, orgUUID, "hash-alpha-test")
	test.Name, test.Purpose = "try-it", models.APIKeyPurposeTest
	require.NoError(t, keys.Upsert(test))
	got, err := keys.ListByArtifacts(ctx, orgUUID, []uuid.UUID{alpha.UUID, foreign.UUID})
	require.NoError(t, err)
	require.Len(t, got, 1, "only the chosen providers' user-managed keys, and none of another organization")
	require.Equal(t, alpha.UUID, got[0].ArtifactUUID)
	none, err := keys.ListByArtifacts(ctx, orgUUID, nil)
	require.NoError(t, err)
	require.Empty(t, none)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, _, err = providers.ListTakingAPIKeys(cancelled, orgUUID, 2, 0)
	require.ErrorIs(t, err, context.Canceled)
}
