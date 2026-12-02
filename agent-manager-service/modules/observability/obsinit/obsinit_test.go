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

package obsinit

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/initfiles"
)

// logins are two logins observability-query reads, one the schema step
// reads and one the collector reads.
var logins = []Login{
	{Name: "migrator", Dir: MigrateDir},
	{Name: "reader", Dir: QueryDir},
	{Name: "cleaner", Dir: QueryDir},
	{Name: "writer", Dir: CollectorDir},
}

// usersFile renders a line per login with its password's SHA-256 hash.
func usersFile() *UsersFile {
	return &UsersFile{Name: "users", Render: func(pw map[string]string) ([]byte, error) {
		var b strings.Builder
		for _, l := range logins {
			fmt.Fprintf(&b, "%s %x\n", l.Name, sha256.Sum256([]byte(pw[l.Name])))
		}
		return []byte(b.String()), nil
	}}
}

// testStore is the logins, the users file and the schema step's settings.
func testStore() Store {
	return Store{Logins: logins, UsersFile: usersFile(), Settings: map[string]map[string]string{
		MigrateDir: {"store.url": "http://store:8123", "store.migrator-user": "amp_migrator"},
	}}
}

// readFile reads a file under dir.
func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return string(b)
}

// readPasswords reads each login's password by name.
func readPasswords(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, l := range logins {
		out[l.Name] = readFile(t, dir, filepath.Join(l.Dir, passwordFile(l.Name)))
	}
	return out
}

func TestWriteKeepsPasswords(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Store: testStore()}
	require.NoError(t, Write(cfg, dir))
	first := readPasswords(t, dir)
	seen := map[string]bool{}
	for name, p := range first {
		assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]{64}$`), p, name)
		assert.False(t, seen[p], "%s's password is another login's", name)
		seen[p] = true
	}
	users := readFile(t, dir, filepath.Join(StoreDir, "users"))
	for name, p := range first {
		assert.Contains(t, users, fmt.Sprintf("%s %x", name, sha256.Sum256([]byte(p))))
	}
	require.NoError(t, Write(cfg, dir))
	assert.Equal(t, first, readPasswords(t, dir), "a rerun replaced a password")
	assert.Equal(t, users, readFile(t, dir, filepath.Join(StoreDir, "users")), "a rerun changed the users file")
}

func TestWriteWritesEachFoldersSettings(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Store: testStore()}
	require.NoError(t, Write(cfg, dir))
	var got map[string]string
	require.NoError(t, yaml.Unmarshal([]byte(readFile(t, dir, filepath.Join(MigrateDir, SettingsFile))), &got))
	assert.Equal(t, cfg.Store.Settings[MigrateDir], got)
	_, err := os.Stat(filepath.Join(dir, QueryDir, SettingsFile))
	assert.ErrorIs(t, err, fs.ErrNotExist, "a folder with no settings got a settings file")

	// A rerun with other settings rewrites them and keeps the passwords.
	pw := readPasswords(t, dir)
	cfg.Store.Settings[MigrateDir]["store.url"] = "http://other:8123"
	require.NoError(t, Write(cfg, dir))
	assert.Contains(t, readFile(t, dir, filepath.Join(MigrateDir, SettingsFile)), "http://other:8123")
	assert.Equal(t, pw, readPasswords(t, dir))
}

// distinctOwners gives each private folder the current user and a group of
// its own, so a file's group shows whose owner it got; nil when the user is
// in too few groups.
func distinctOwners(t *testing.T) (map[string]*initfiles.Owner, map[string]uint32) {
	t.Helper()
	groups, err := os.Getgroups()
	require.NoError(t, err)
	slices.Sort(groups)
	groups = slices.Compact(groups)
	if len(groups) < len(privateDirs) {
		return nil, nil
	}
	owners, gids := map[string]*initfiles.Owner{}, map[string]uint32{}
	for i, d := range privateDirs {
		o, err := initfiles.ParseOwner(fmt.Sprintf("%d:%d", os.Getuid(), groups[i]))
		require.NoError(t, err)
		owners[d], gids[d] = o, uint32(groups[i])
	}
	return owners, gids
}

// gidOf is a file's group.
func gidOf(t *testing.T, path string) uint32 {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Sys().(*syscall.Stat_t).Gid
}

// TestEachPasswordOnlyInItsReadersFolder: a password is in one file, in its
// reader's folder, mode 0600 and given to that reader's owner; every folder
// opens only to its owner.
func TestEachPasswordOnlyInItsReadersFolder(t *testing.T) {
	owners, gids := distinctOwners(t)
	if owners == nil {
		t.Log("the user is in too few groups: owners are not checked")
	}
	dir := t.TempDir()
	require.NoError(t, Write(Config{Store: testStore(), Owners: owners}, dir))

	pw := readPasswords(t, dir)
	for _, l := range logins {
		var holders []string
		require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			if err == nil && bytes.Contains(b, []byte(pw[l.Name])) {
				rel, _ := filepath.Rel(dir, path)
				holders = append(holders, rel)
			}
			return err
		}))
		want := filepath.Join(l.Dir, passwordFile(l.Name))
		assert.Equal(t, []string{want}, holders, "files holding the %s password", l.Name)
		info, err := os.Stat(filepath.Join(dir, want))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), want)
		if owners != nil {
			assert.Equal(t, gids[l.Dir], gidOf(t, filepath.Join(dir, want)), "%s's group", want)
		}
	}
	for f, d := range map[string]string{filepath.Join(MigrateDir, SettingsFile): MigrateDir, filepath.Join(StoreDir, "users"): StoreDir} {
		info, err := os.Stat(filepath.Join(dir, f))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), f)
		if owners != nil {
			assert.Equal(t, gids[d], gidOf(t, filepath.Join(dir, f)), "%s's group", f)
		}
	}
	for _, d := range privateDirs {
		info, err := os.Stat(filepath.Join(dir, d))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "folder %s", d)
		if owners != nil {
			assert.Equal(t, gids[d], gidOf(t, filepath.Join(dir, d)), "folder %s's group", d)
		}
	}
}

func TestWriteRefusesAPasswordTheStoreWouldRead(t *testing.T) {
	dir := t.TempDir()
	err := Write(Config{Store: Store{Logins: []Login{{Name: "writer", Dir: StoreDir}}}}, dir)
	require.ErrorContains(t, err, "writer login")
	entries, err := os.ReadDir(filepath.Join(dir, StoreDir))
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestWriteRefusesSettingsOutsideTheCommandsFolders(t *testing.T) {
	for _, d := range []string{StoreDir, CollectorDir, "elsewhere"} {
		err := Write(Config{Store: Store{Settings: map[string]map[string]string{d: {"a": "b"}}}}, t.TempDir())
		require.ErrorContains(t, err, "is not observability-query's or the schema step's folder", d)
	}
}

func TestWriteRefusesABlankPassword(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, QueryDir), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, QueryDir, passwordFile("reader")), []byte("\n"), 0o600))
	err := Write(Config{Store: Store{Logins: logins}}, dir)
	require.ErrorContains(t, err, "query/reader-password is blank; delete it")
}

func TestWriteRefusesAUsersFileHoldingAPassword(t *testing.T) {
	dir := t.TempDir()
	leaky := &UsersFile{Name: "users", Render: func(pw map[string]string) ([]byte, error) {
		return []byte("reader " + pw["reader"]), nil
	}}
	err := Write(Config{Store: Store{Logins: logins, UsersFile: leaky}}, dir)
	require.ErrorContains(t, err, "holds the reader password")
	assert.NotContains(t, err.Error(), readPasswords(t, dir)["reader"])
	_, err = os.Stat(filepath.Join(dir, StoreDir, "users"))
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestWriteRefusesSettingsHoldingAPassword(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, Write(Config{Store: Store{Logins: logins}}, dir))
	pw := readPasswords(t, dir)
	leaky := Store{Logins: logins, Settings: map[string]map[string]string{MigrateDir: {"note": pw["reader"]}}}
	err := Write(Config{Store: leaky}, dir)
	require.ErrorContains(t, err, "holds the reader password")
	assert.NotContains(t, err.Error(), pw["reader"])
	_, err = os.Stat(filepath.Join(dir, MigrateDir, SettingsFile))
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

// TestWriteErrorsHoldNoPassword: a run that fails after writing passwords
// does not report them.
func TestWriteErrorsHoldNoPassword(t *testing.T) {
	dir := t.TempDir()
	// The collector's password path is a directory, so its login fails last.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, CollectorDir, passwordFile("writer")), 0o700))
	err := Write(Config{Store: Store{Logins: logins}}, dir)
	require.ErrorContains(t, err, "writer password")
	for _, l := range logins[:3] {
		assert.NotContains(t, err.Error(), readFile(t, dir, filepath.Join(l.Dir, passwordFile(l.Name))))
	}
}
