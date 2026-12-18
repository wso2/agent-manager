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

package gwkey

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyIDReadsTheHeaderKid(t *testing.T) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"ES256","kid":"key-1"}`))
	kid, err := keyID(header + ".claims.signature")
	require.NoError(t, err)
	assert.Equal(t, "key-1", kid)

	for _, bad := range []string{"", "nodots", "!!!.x.y", base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"ES256"}`)) + ".x.y"} {
		_, err := keyID(bad)
		assert.Error(t, err, bad)
	}
}

func TestWriteFileReplacesTheFileWithItsMode(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "gateway-key")
	require.NoError(t, writeFile(file, []byte("one"), 0o600))
	require.NoError(t, writeFile(file, []byte("two"), keyFileMode))
	got, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "two", string(got))
	info, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), info.Mode().Perm())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temporary file is left behind")

	err = writeFile(filepath.Join(dir, "missing", "gateway-key"), []byte("x"), keyFileMode)
	assert.ErrorIs(t, err, errNoFolder)
}
