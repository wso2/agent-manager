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

package controller

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newSealer makes an encryption key in a new folder.
func newSealer(t *testing.T) (*Sealer, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "encryption-key")
	s, err := LoadSealer(path)
	require.NoError(t, err)
	return s, path
}

// TestSealerMakesItsKeyOnceAndKeepsIt: the first start makes the key file, mode 0600 and alone in its folder; a restart, and a second copy starting beside it, read the same key.
func TestSealerMakesItsKeyOnceAndKeepsIt(t *testing.T) {
	first, path := newSealer(t)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "only the key is left in its folder")

	secret := "judge-key-" + t.Name()
	sealed, err := first.Seal(secret)
	require.NoError(t, err)
	assert.NotContains(t, sealed, secret)
	raw, err := base64.StdEncoding.DecodeString(sealed)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), secret)
	again, err := first.Seal(secret)
	require.NoError(t, err)
	assert.NotEqual(t, sealed, again, "the same secret never seals to the same text")

	restarted, err := LoadSealer(path)
	require.NoError(t, err)
	opened, err := restarted.Open(sealed)
	require.NoError(t, err)
	assert.Equal(t, secret, opened)
	beside, err := createSealKey(path)
	require.NoError(t, err)
	assert.Equal(t, first.key, beside, "a second copy starting together keeps the first's key")
}

// TestSealedSecretOpensOnlyWithItsKey: another plane's key, or a changed text, opens nothing, and no error holds the secret.
func TestSealedSecretOpensOnlyWithItsKey(t *testing.T) {
	mine, _ := newSealer(t)
	other, _ := newSealer(t)
	secret := "judge-key-" + t.Name()
	sealed, err := mine.Seal(secret)
	require.NoError(t, err)
	for name, text := range map[string]string{"another key": sealed, "not base64": "%%%", "cut short": sealed[:len(sealed)/2]} {
		s := other
		if name != "another key" {
			s = mine
		}
		got, err := s.Open(text)
		require.Error(t, err, name)
		assert.Empty(t, got, name)
		assert.NotContains(t, err.Error(), secret, name)
	}
}

// TestSealerRefusesAKeyFileOthersMayRead: a key file others may read or its group may change, or one that is not a
// key, stops the start without printing the file. One its group may only read, as a Kubernetes Secret is mounted, loads.
func TestSealerRefusesAKeyFileOthersMayRead(t *testing.T) {
	first, path := newSealer(t)
	for _, mode := range []os.FileMode{0o644, 0o604, 0o660, 0o620} {
		require.NoError(t, os.Chmod(path, mode))
		_, err := LoadSealer(path)
		require.Error(t, err, "mode %v", mode)
		assert.Contains(t, err.Error(), "0440", "mode %v", mode)
	}
	require.NoError(t, os.Chmod(path, 0o440))
	again, err := LoadSealer(path)
	require.NoError(t, err, "mode 0440")
	assert.Equal(t, first.key, again.key)

	bad := filepath.Join(t.TempDir(), "encryption-key")
	body := "not-a-key-" + strings.Repeat("x", 8)
	require.NoError(t, os.WriteFile(bad, []byte(body), 0o600))
	_, err = LoadSealer(bad)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), body)
	_, err = LoadSealer(filepath.Join(t.TempDir(), "missing", "encryption-key"))
	require.Error(t, err, "a folder that is not there")
}
