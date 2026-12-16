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

package config

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

// loadDatabaseSettings reads the settings from env alone and returns what loading them reported.
func loadDatabaseSettings(t *testing.T, env map[string]string) error {
	t.Helper()
	t.Cleanup(func() { loadSettings(false) })
	for _, k := range []string{"DB_DRIVER", "DB_HOST", "DB_PORT", "DB_NAME", "DB_USER", "DB_PASSWORD", "DB_SSL_MODE", "DB_SSL_ROOT_CERT"} {
		t.Setenv(k, env[k])
	}
	t.Chdir(t.TempDir())
	t.Setenv(FileEnv, "")
	loadSettings(false)
	return errors.Join(pendingErrors...)
}

var sqlServerEnv = map[string]string{
	"DB_DRIVER": "sqlserver", "DB_HOST": "db", "DB_NAME": "amp", "DB_USER": "u", "DB_PASSWORD": "p",
}

func with(env map[string]string, k, v string) map[string]string {
	out := map[string]string{k: v}
	for key, val := range env {
		if key != k {
			out[key] = val
		}
	}
	return out
}

func TestSQLServerRequiresServerSettings(t *testing.T) {
	err := loadDatabaseSettings(t, map[string]string{"DB_DRIVER": "sqlserver"})
	for _, key := range []string{"DB_HOST", "DB_NAME", "DB_USER", "DB_PASSWORD"} {
		assert.ErrorContains(t, err, key)
	}
}

func TestDatabasePortDefaultsByDriver(t *testing.T) {
	assert.NoError(t, loadDatabaseSettings(t, sqlServerEnv))
	assert.Equal(t, DBDriverSQLServer, GetConfig().Database.Driver)
	assert.Equal(t, 1433, GetConfig().DBServer.Port)

	assert.NoError(t, loadDatabaseSettings(t, with(sqlServerEnv, "DB_DRIVER", "postgres")))
	assert.Equal(t, 5432, GetConfig().DBServer.Port)

	assert.NoError(t, loadDatabaseSettings(t, with(sqlServerEnv, "DB_PORT", "14330")))
	assert.Equal(t, 14330, GetConfig().DBServer.Port)
}

func TestBareHostStillMeansPostgres(t *testing.T) {
	assert.NoError(t, loadDatabaseSettings(t, with(sqlServerEnv, "DB_DRIVER", "")))
	assert.Equal(t, DBDriverPostgres, GetConfig().Database.Driver)
}

func TestSSLModeIsCheckedPerDriver(t *testing.T) {
	for _, mode := range []string{"", "disable", "require", "verify-full", "strict"} {
		assert.NoError(t, loadDatabaseSettings(t, with(sqlServerEnv, "DB_SSL_MODE", mode)), mode)
	}
	err := loadDatabaseSettings(t, with(sqlServerEnv, "DB_SSL_MODE", "verify-ca"))
	assert.ErrorContains(t, err, "disable, require, verify-full, strict")

	postgres := with(sqlServerEnv, "DB_DRIVER", "postgres")
	assert.ErrorContains(t, loadDatabaseSettings(t, with(postgres, "DB_SSL_MODE", "strict")), "is not a valid PostgreSQL sslmode")
	assert.NoError(t, loadDatabaseSettings(t, with(postgres, "DB_SSL_MODE", "verify-ca")))
}
