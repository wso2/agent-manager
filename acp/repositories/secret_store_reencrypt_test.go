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
	"path/filepath"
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
	value, found, err := NewSecretStore(vaults).Read(ctx, gdb, id)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, []byte("credential"), value)
	value, found, err = NewSecretStore(vaults).Read(ctx, gdb, legacyID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, []byte("legacy credential"), value)
}
