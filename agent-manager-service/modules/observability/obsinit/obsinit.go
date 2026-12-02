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

// Package obsinit writes the observability data plane's files at
// "amp-observability init".
package obsinit

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/initfiles"
)

// The output directory has one folder per reader. Each holds only what that
// reader needs and is given to its uid, so each can be a volume of its own.
const (
	// QueryDir is observability-query's: the passwords of the store logins
	// it reads and deletes spans with, and its settings.
	QueryDir = "query"
	// MigrateDir is the schema step's: the password of the store login it
	// migrates with, and its settings.
	MigrateDir = "migrate"
	// StoreDir is the trace store's. It never holds a password.
	StoreDir = "store"
	// CollectorDir is the OTel collector's: the password of its login.
	CollectorDir = "collector"
)

// privateDirs are the folders only their owner may open.
var privateDirs = []string{QueryDir, MigrateDir, StoreDir, CollectorDir}

// SettingsFile is a command's settings in its folder, read with
// `amp-observability <command> --config <folder>/settings.yaml`.
const SettingsFile = "settings.yaml"

// Login is a store login whose password Write generates once and keeps.
type Login struct {
	// Name names the password's file, <Name>-password.
	Name string
	// Dir is the folder of the password's one reader: QueryDir, MigrateDir or CollectorDir.
	Dir string
}

// Store is what the trace store needs written; every part is optional.
type Store struct {
	Logins []Login
	// UsersFile is the store's own list of its logins.
	UsersFile *UsersFile
	// Settings are the settings files' values, by folder (QueryDir or
	// MigrateDir) and key. None may be a password.
	Settings map[string]map[string]string
}

// UsersFile is a store's users file, rendered from its logins' passwords.
type UsersFile struct {
	// Name is its file name in StoreDir.
	Name string
	// Render renders it from the passwords by login name; it must not hold
	// any of them.
	Render func(passwords map[string]string) ([]byte, error)
}

// Config is everything the files depend on.
type Config struct {
	Store Store
	// Owners are the owners of each folder and its files; a folder with none
	// is left as created.
	Owners map[string]*initfiles.Owner
}

// Write writes the files into dir, each mode 0600 in a folder only its owner
// may open: each login's password, generated on the first run and kept
// afterwards, only into its reader's folder, the store's users file, and the
// settings files.
func Write(cfg Config, dir string) error {
	for _, d := range privateDirs {
		if err := privateDir(filepath.Join(dir, d), cfg.Owners[d]); err != nil {
			return err
		}
	}
	passwords := map[string]string{}
	for _, l := range cfg.Store.Logins {
		if l.Dir != QueryDir && l.Dir != MigrateDir && l.Dir != CollectorDir {
			return fmt.Errorf("%s login: %q is not observability-query's, the schema step's or the collector's folder", l.Name, l.Dir)
		}
		p, err := initfiles.WriteOnce(filepath.Join(dir, l.Dir, passwordFile(l.Name)), 0o600, cfg.Owners[l.Dir], newPassword)
		if err != nil {
			return fmt.Errorf("%s password: %w", l.Name, err)
		}
		// As a _FILE setting is read.
		passwords[l.Name] = strings.TrimRight(string(p), "\r\n")
		if passwords[l.Name] == "" {
			return fmt.Errorf("%s password: %s is blank; delete it to have a new one generated", l.Name, filepath.Join(l.Dir, passwordFile(l.Name)))
		}
	}
	if u := cfg.Store.UsersFile; u != nil {
		content, err := u.Render(passwords)
		if err != nil {
			return fmt.Errorf("%s: %w", u.Name, err)
		}
		if err := holdsNone(content, passwords); err != nil {
			return fmt.Errorf("%s: %w", u.Name, err)
		}
		if err := initfiles.WriteFile(filepath.Join(dir, StoreDir, u.Name), content, 0o600, cfg.Owners[StoreDir]); err != nil {
			return err
		}
	}
	for _, d := range slices.Sorted(maps.Keys(cfg.Store.Settings)) {
		if d != QueryDir && d != MigrateDir {
			return fmt.Errorf("settings: %q is not observability-query's or the schema step's folder", d)
		}
		content, err := renderSettings(cfg.Store.Settings[d])
		if err != nil {
			return err
		}
		if err := holdsNone(content, passwords); err != nil {
			return fmt.Errorf("%s: %w", filepath.Join(d, SettingsFile), err)
		}
		if err := initfiles.WriteFile(filepath.Join(dir, d, SettingsFile), content, 0o600, cfg.Owners[d]); err != nil {
			return err
		}
	}
	return nil
}

// privateDir creates dir, gives it to the owner, and lets only the owner open it.
func privateDir(dir string, o *initfiles.Owner) error {
	if err := initfiles.ChownDir(dir, o); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// renderSettings writes a settings file: one key per setting.
func renderSettings(settings map[string]string) ([]byte, error) {
	body, err := yaml.Marshal(settings)
	if err != nil {
		return nil, err
	}
	return append([]byte("# Written by amp-observability init. No passwords.\n"), body...), nil
}

// holdsNone refuses content that holds one of the passwords.
func holdsNone(content []byte, passwords map[string]string) error {
	for name, p := range passwords {
		if bytes.Contains(content, []byte(p)) {
			return fmt.Errorf("holds the %s password", name)
		}
	}
	return nil
}

// passwordFile is the file name of a login's password.
func passwordFile(name string) string { return name + "-password" }

// newPassword is 32 random bytes, hex encoded.
func newPassword() ([]byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return []byte(hex.EncodeToString(b)), nil
}
