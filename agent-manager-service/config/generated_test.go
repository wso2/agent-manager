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
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeneratedFallback(t *testing.T) {
	reloadAfter(t)
	dir := t.TempDir()
	t.Setenv("AMP_SECRETS_DIR", dir)
	unset(t, "IDP_CLIENT_SECRET", "AMP_API_CLIENT_SECRET", "LOG_LEVEL")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "amp-api-client-secret"), []byte("generated\n"), 0o600))
	require.NoError(t, loadWith(t, "server: {port: 8080}\n"))

	assert.Equal(t, "generated", Value("IDP_CLIENT_SECRET"), "an unset secret falls back to its generated file")
	assert.Equal(t, "generated", GetConfig().IDP.ClientSecret)

	t.Setenv("IDP_CLIENT_SECRET", "")
	assert.Equal(t, "generated", Value("IDP_CLIENT_SECRET"), "an empty secret counts as unset")

	t.Setenv("IDP_CLIENT_SECRET", "mine")
	assert.Equal(t, "mine", Value("IDP_CLIENT_SECRET"), "a set secret wins")

	t.Setenv("LOG_LEVEL", "")
	_, ok := Lookup("LOG_LEVEL")
	assert.True(t, ok, "an empty setting that is not a generated secret is still set")

	path, ok := GeneratedFile("IDP_CLIENT_SECRET")
	assert.True(t, ok)
	assert.Equal(t, filepath.Join(dir, "amp-api-client-secret"), path)
	_, ok = GeneratedFile("LOG_LEVEL")
	assert.False(t, ok)
}

func TestGeneratedMissingFile(t *testing.T) {
	reloadAfter(t)
	t.Setenv("AMP_SECRETS_DIR", t.TempDir())
	unset(t, "IDP_CLIENT_SECRET", "AMP_API_CLIENT_SECRET")
	require.NoError(t, loadWith(t, "server: {port: 8080}\n"))
	assert.Equal(t, "", Value("IDP_CLIENT_SECRET"), "no file and no value: unset, not the old literal default")
}

// An empty variable for a generated secret does not hide the value amp.yaml
// sets: an empty secret counts as unset.
func TestEmptyEnvDoesNotHideFileSecret(t *testing.T) {
	reloadAfter(t)
	t.Setenv("AMP_SECRETS_DIR", t.TempDir())
	unset(t, "AMP_API_CLIENT_SECRET", "IDP_CLIENT_SECRET_FILE")
	t.Setenv("IDP_CLIENT_SECRET", "")
	require.NoError(t, loadWith(t, "idp: {client_secret: from-yaml}\n"))
	assert.Equal(t, "from-yaml", Value("IDP_CLIENT_SECRET"))
	assert.Equal(t, "from-yaml", SetValue("IDP_CLIENT_SECRET"))
}

// An empty _FILE for a generated secret counts as unset too.
func TestEmptySecretFileDoesNotHideFileSecret(t *testing.T) {
	reloadAfter(t)
	t.Setenv("AMP_SECRETS_DIR", t.TempDir())
	unset(t, "AMP_API_CLIENT_SECRET", "IDP_CLIENT_SECRET")
	t.Setenv("IDP_CLIENT_SECRET_FILE", secretFile(t, "\n"))
	require.NoError(t, loadWith(t, "idp: {client_secret: from-yaml}\n"))
	assert.Equal(t, "from-yaml", Value("IDP_CLIENT_SECRET"))
}

// A generated secret's file that exists but cannot be read fails Load
// instead of leaving the secret empty.
func TestGeneratedUnreadableFileFailsLoad(t *testing.T) {
	reloadAfter(t)
	dir := t.TempDir()
	t.Setenv("AMP_SECRETS_DIR", dir)
	unset(t, "IDP_CLIENT_SECRET", "AMP_API_CLIENT_SECRET", "IDP_CLIENT_SECRET_FILE")
	require.NoError(t, os.Mkdir(filepath.Join(dir, "amp-api-client-secret"), 0o700))
	err := loadWith(t, "server: {port: 8080}\n")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "IDP_CLIENT_SECRET")
}

// A _FILE that cannot be read stops the lookup: the generated secret does
// not stand in for it, outside Load as well as in it.
func TestUnreadableSecretFileDoesNotFallBack(t *testing.T) {
	reloadAfter(t)
	dir := t.TempDir()
	t.Setenv("AMP_SECRETS_DIR", dir)
	unset(t, "IDP_CLIENT_SECRET", "AMP_API_CLIENT_SECRET", "IDP_CLIENT_SECRET_FILE")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "amp-api-client-secret"), []byte("generated"), 0o600))
	require.NoError(t, loadWith(t, "server: {port: 8080}\n"))

	t.Setenv("IDP_CLIENT_SECRET_FILE", filepath.Join(dir, "missing"))
	v, ok := Lookup("IDP_CLIENT_SECRET")
	assert.Equal(t, "", v)
	assert.False(t, ok)
}

// An external database's password is its operator's: a db-password file in
// the secrets directory is never read, so an unset password stays unset (and
// the server, which requires it on PostgreSQL, refuses to start).
func TestDBPasswordIsNotGenerated(t *testing.T) {
	reloadAfter(t)
	dir := t.TempDir()
	t.Setenv("AMP_SECRETS_DIR", dir)
	unset(t, "DB_PASSWORD", "DB_PASSWORD_FILE")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "db-password"), []byte("stale\n"), 0o600))
	_, ok := GeneratedFile("DB_PASSWORD")
	assert.False(t, ok)

	t.Setenv("ENV_FILE_PATH", "")
	t.Setenv(FileEnv, "")
	p := filepath.Join(t.TempDir(), "amp.yaml")
	require.NoError(t, os.WriteFile(p, []byte("db: {driver: postgres, host: db.example.com, user: amp_app, name: agent_manager}\n"), 0o600))
	require.NoError(t, LoadUnchecked(p))
	_, ok = Lookup("DB_PASSWORD")
	assert.False(t, ok)
	assert.Empty(t, Unchecked().POSTGRESQL.Password)
}
