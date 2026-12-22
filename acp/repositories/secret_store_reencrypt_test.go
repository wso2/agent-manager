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
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/models"
	"github.com/wso2/agent-manager/acp/pkg/sqlitedialect"
	"github.com/wso2/agent-manager/acp/vault"
)

func TestReencryptLocalResealsBoundRowsWithCurrentKey(t *testing.T) {
	ctx := context.Background()
	gdb, err := gorm.Open(sqlitedialect.Open(filepath.Join(t.TempDir(), "secrets.db")), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() {
		db, err := gdb.DB()
		if err == nil {
			_ = db.Close()
		}
	})
	require.NoError(t, gdb.AutoMigrate(&models.Secret{}))

	oldKey := bytes.Repeat([]byte{1}, vault.KeySize)
	newKey := bytes.Repeat([]byte{2}, vault.KeySize)
	oldVault, err := vault.NewLocal(oldKey)
	require.NoError(t, err)
	id, legacyID, owner := uuid.New(), uuid.New(), uuid.New()
	oldStore := NewSecretStore(vault.Of(oldVault))
	require.NoError(t, oldStore.Write(ctx, gdb, uuid.NewString(), "test", owner, id, []byte("credential")))
	legacyVaults, err := vault.Open(vault.ProviderLocal, vault.Config{EncryptionKey: oldKey, LegacyLocalWrites: true})
	require.NoError(t, err)
	require.NoError(t, NewSecretStore(legacyVaults).Write(ctx, gdb, uuid.NewString(), "test", owner, legacyID, []byte("legacy credential")))

	vaults, err := vault.Open(vault.ProviderLocal, vault.Config{
		EncryptionKey: newKey, PreviousKeys: [][]byte{oldKey}, LegacyLocalWrites: false,
	})
	require.NoError(t, err)
	result, err := NewSecretStore(vaults).ReencryptLocal(ctx, gdb)
	require.NoError(t, err)
	require.Equal(t, 2, result.Reencrypted)

	var row models.Secret
	require.NoError(t, gdb.First(&row, "id = ?", id).Error)
	require.NotNil(t, row.KeyID)
	require.Equal(t, 1, row.Version)
	var legacyRow models.Secret
	require.NoError(t, gdb.First(&legacyRow, "id = ?", legacyID).Error)
	require.Nil(t, legacyRow.KeyID)
	// Read with the new key alone: a row still under the old key must fail here.
	newOnly, err := vault.NewLocal(newKey)
	require.NoError(t, err)
	value, found, err := NewSecretStore(vault.Of(newOnly)).Read(ctx, gdb, id)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, []byte("credential"), value)
	value, found, err = NewSecretStore(vault.Of(newOnly)).Read(ctx, gdb, legacyID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, []byte("legacy credential"), value)
}

// reencryptFixture is a database of three secrets sealed with an old key, and a store whose current key is new.
func reencryptFixture(t *testing.T) (*gorm.DB, *SecretStore, []uuid.UUID) {
	t.Helper()
	gdb, err := gorm.Open(sqlitedialect.Open(filepath.Join(t.TempDir(), "secrets.db")), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() {
		if db, err := gdb.DB(); err == nil {
			_ = db.Close()
		}
	})
	require.NoError(t, gdb.AutoMigrate(&models.Secret{}))
	oldKey, newKey := bytes.Repeat([]byte{1}, vault.KeySize), bytes.Repeat([]byte{2}, vault.KeySize)
	oldVault, err := vault.NewLocal(oldKey)
	require.NoError(t, err)
	var ids []uuid.UUID
	for range 3 {
		id := uuid.New()
		ids = append(ids, id)
		require.NoError(t, NewSecretStore(vault.Of(oldVault)).Write(t.Context(), gdb, uuid.NewString(), "test", uuid.New(), id, []byte("credential")))
	}
	newVault, err := vault.NewLocal(newKey, oldKey)
	require.NoError(t, err)
	return gdb, NewSecretStore(vault.Of(newVault)), ids
}

func TestReencryptLocalSkipsASecretDeletedMeanwhile(t *testing.T) {
	gdb, store, ids := reencryptFixture(t)
	deleted := false
	// The first query lists the ids: delete one of them right after it.
	require.NoError(t, gdb.Callback().Query().After("gorm:query").Register("test:delete", func(db *gorm.DB) {
		if !deleted {
			deleted = true
			require.NoError(t, db.Session(&gorm.Session{NewDB: true}).Exec("DELETE FROM secrets WHERE id = ?", ids[1]).Error)
		}
	}))

	result, err := store.ReencryptLocal(t.Context(), gdb)
	require.NoError(t, err)
	require.True(t, deleted)
	require.Equal(t, ReencryptResult{Reencrypted: 2, Skipped: 1}, result)
}

func TestReencryptLocalReportsEveryUnreadableSecretAndReencryptsTheRest(t *testing.T) {
	gdb, store, ids := reencryptFixture(t)
	require.NoError(t, gdb.Exec("UPDATE secrets SET key_id = 'lost' WHERE id IN ?", ids[:2]).Error)

	result, err := store.ReencryptLocal(t.Context(), gdb)
	require.ErrorIs(t, err, ErrSecretUnreadable)
	require.ErrorContains(t, err, ids[0].String())
	require.ErrorContains(t, err, ids[1].String())
	require.Equal(t, ReencryptResult{Reencrypted: 1, Skipped: 0}, result)

	newOnly, err := vault.NewLocal(bytes.Repeat([]byte{2}, vault.KeySize))
	require.NoError(t, err)
	value, found, err := NewSecretStore(vault.Of(newOnly)).Read(t.Context(), gdb, ids[2])
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, []byte("credential"), value)
}

func TestReencryptLocalSkipsASecretPromotedMeanwhile(t *testing.T) {
	gdb, store, ids := reencryptFixture(t)
	promoted := false
	// The first query lists the ids: move one of them to an external vault right after it.
	require.NoError(t, gdb.Callback().Query().After("gorm:query").Register("test:promote", func(db *gorm.DB) {
		if !promoted {
			promoted = true
			require.NoError(t, db.Session(&gorm.Session{NewDB: true}).Exec("UPDATE secrets SET provider = 'openbao', ciphertext = 'external' WHERE id = ?", ids[1]).Error)
		}
	}))

	result, err := store.ReencryptLocal(t.Context(), gdb)
	require.NoError(t, err)
	require.Equal(t, ReencryptResult{Reencrypted: 2, Skipped: 1}, result)
	var row models.Secret
	require.NoError(t, gdb.First(&row, "id = ?", ids[1]).Error)
	require.Equal(t, "external", string(row.Ciphertext))
}

func TestReencryptLocalStopsAtADatabaseError(t *testing.T) {
	for name, tc := range map[string]struct {
		breakDB func(t *testing.T, gdb *gorm.DB)
		want    string
	}{
		"list": {func(t *testing.T, gdb *gorm.DB) {
			t.Helper()
			require.NoError(t, gdb.Migrator().DropTable(&models.Secret{}))
		}, "list local secrets: "},
		"lock": {func(t *testing.T, gdb *gorm.DB) {
			t.Helper()
			require.NoError(t, gdb.Exec("CREATE TRIGGER fail BEFORE UPDATE OF version ON secrets BEGIN SELECT RAISE(ABORT, 'broken'); END").Error)
		}, "lock secret "},
		"read": {func(t *testing.T, gdb *gorm.DB) {
			t.Helper()
			queries := 0
			require.NoError(t, gdb.Callback().Query().Before("gorm:query").Register("test:fail", func(db *gorm.DB) {
				if queries++; queries > 1 { // the first query lists the ids
					_ = db.AddError(errors.New("broken"))
				}
			}))
		}, "read secret "},
		"save": {func(t *testing.T, gdb *gorm.DB) {
			t.Helper()
			require.NoError(t, gdb.Exec("CREATE TRIGGER fail BEFORE UPDATE OF ciphertext ON secrets BEGIN SELECT RAISE(ABORT, 'broken'); END").Error)
		}, "save secret "},
	} {
		t.Run(name, func(t *testing.T) {
			gdb, store, _ := reencryptFixture(t)
			tc.breakDB(t, gdb)

			result, err := store.ReencryptLocal(t.Context(), gdb)
			require.ErrorContains(t, err, tc.want)
			// Every row would fail, so one mention means the run stopped at the first.
			require.Equal(t, 1, strings.Count(err.Error(), tc.want))
			require.Equal(t, ReencryptResult{}, result)
		})
	}
}
