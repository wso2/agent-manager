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

package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/acp/config"
	"github.com/wso2/agent-manager/acp/db"
	"github.com/wso2/agent-manager/acp/models"
	"github.com/wso2/agent-manager/acp/repositories"
	"github.com/wso2/agent-manager/acp/vault"
)

func TestSecretReencryptCommand(t *testing.T) {
	// Local rows outlive a move to an external vault, which the command neither needs nor opens.
	for _, provider := range []string{"local", "openbao"} {
		t.Run(provider, func(t *testing.T) { testSecretReencryptCommand(t, provider) })
	}
}

func testSecretReencryptCommand(t *testing.T, provider string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secrets.db")
	oldKey := bytes.Repeat([]byte{1}, vault.KeySize)
	newKey := bytes.Repeat([]byte{2}, vault.KeySize)
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("DB_PATH", path)
	t.Setenv("SECRET_VAULT_PROVIDER", provider)
	t.Setenv("ENCRYPTION_KEY", hex.EncodeToString(newKey))
	t.Setenv("ENCRYPTION_KEY_PREVIOUS", hex.EncodeToString(oldKey))
	require.NoError(t, config.Load(""))

	gdb, err := db.Open(config.DatabaseConfig{Driver: config.DBDriverSQLite, SQLitePath: path}, config.DBServer{})
	require.NoError(t, err)
	t.Cleanup(func() {
		sqlDB, closeErr := gdb.DB()
		if closeErr == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, gdb.AutoMigrate(&models.Secret{}))
	oldVault, err := vault.NewLocal(oldKey)
	require.NoError(t, err)
	store := repositories.NewSecretStore(vault.Of(oldVault))
	id := uuid.New()
	require.NoError(t, store.Write(context.Background(), gdb, uuid.NewString(), "test", uuid.New(), id, []byte("credential")))

	var out bytes.Buffer
	require.NoError(t, secretCmd([]string{"reencrypt"}, &out))
	assert.Equal(t, "reencrypted 1 local secrets\n", out.String())

	// A secret no configured key opens fails the command, so an operator keeps the previous key.
	require.NoError(t, gdb.Exec("UPDATE secrets SET key_id = 'lost' WHERE id = ?", id).Error)
	out.Reset()
	err = secretCmd([]string{"reencrypt"}, &out)
	require.ErrorIs(t, err, repositories.ErrSecretUnreadable)
	require.ErrorContains(t, err, "reencrypted 0 local secrets, but not all")
	require.ErrorContains(t, err, id.String())
	assert.Empty(t, out.String())
}

func TestSecretReencryptCommandReportsBadSettings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	key := hex.EncodeToString(bytes.Repeat([]byte{1}, vault.KeySize))
	for name, tc := range map[string]struct{ env, value, want string }{
		"current key":  {"ENCRYPTION_KEY", "not-hex", "failed to decode ENCRYPTION_KEY:"},
		"previous key": {"ENCRYPTION_KEY_PREVIOUS", "abcd", "ENCRYPTION_KEY_PREVIOUS must decode to exactly"},
		"database":     {"DB_PATH", filepath.Join(file, "secrets.db"), "open database:"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("DB_DRIVER", "sqlite")
			t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "secrets.db"))
			t.Setenv("SECRET_VAULT_PROVIDER", "local")
			t.Setenv("ENCRYPTION_KEY", key)
			t.Setenv("ENCRYPTION_KEY_PREVIOUS", "")
			t.Setenv(tc.env, tc.value)
			require.NoError(t, config.Load(""))

			var out bytes.Buffer
			require.ErrorContains(t, secretCmd([]string{"reencrypt"}, &out), tc.want)
			assert.Empty(t, out.String())
		})
	}
}
