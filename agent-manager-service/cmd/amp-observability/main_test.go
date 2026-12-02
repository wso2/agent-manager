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

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/backends"
)

// clearSettings unsets every data-plane variable for the test.
func clearSettings(t *testing.T) {
	t.Helper()
	for _, s := range settings() {
		t.Setenv(backends.EnvName(s.Key), "")
		t.Setenv(backends.EnvName(s.Key)+"_FILE", "")
	}
}

func writeFile(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSettingsPrecedence(t *testing.T) {
	clearSettings(t)
	file := writeFile(t, "settings.yaml", "clickhouse.url: http://file:8123\nclickhouse.database: fromfile\nclickhouse.ttl-days: 7\n")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE", "fromenv")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_PASSWORD_FILE", writeFile(t, "pw", "s3cret\n"))
	config, err := loadSettings(file, settings())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"clickhouse.url":               "http://file:8123",
		"clickhouse.database":          "fromenv",
		"clickhouse.ttl-days":          "7",
		"clickhouse.migrator-password": "s3cret",
		"clickhouse.migrator-user":     "",
	} {
		if got := config(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestSettingsRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		file, env, envValue, want string
	}{
		"unknown key":      {file: "clickhouse.urll: x\n", want: `unknown setting "clickhouse.urll"`},
		"secret in a file": {file: "clickhouse.migrator-password: x\n", want: "set it through MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_PASSWORD_FILE"},
		"not a mapping":    {file: "- a\n- b\n", want: "not a YAML mapping"},
		"nested value":     {file: "clickhouse.url:\n  a: b\n", want: "clickhouse.url must be a single value"},
		"unreadable _FILE": {env: "MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_PASSWORD_FILE", envValue: "/nonexistent/pw", want: "MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_PASSWORD_FILE"},
	} {
		t.Run(name, func(t *testing.T) {
			clearSettings(t)
			path := ""
			if tc.file != "" {
				path = writeFile(t, "settings.yaml", tc.file)
			}
			if tc.env != "" {
				t.Setenv(tc.env, tc.envValue)
			}
			if _, err := loadSettings(path, settings()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("loadSettings = %v, want an error with %q", err, tc.want)
			}
		})
	}
}

func TestSettingsErrorsHoldNoValue(t *testing.T) {
	clearSettings(t)
	path := writeFile(t, "settings.yaml", "clickhouse.migrator-password: hunter2-secret\n")
	_, err := loadSettings(path, settings())
	if err == nil || strings.Contains(err.Error(), "hunter2-secret") {
		t.Fatalf("loadSettings = %v, want a refusal that doesn't print the value", err)
	}
}

// TestFlagsGoEitherSideOfTheDir: init takes --config before or after DIR.
func TestFlagsGoEitherSideOfTheDir(t *testing.T) {
	clearSettings(t)
	t.Setenv("MODULE_OBSERVABILITY_REFRESHER_JWKS_URL", "http://amp-api:8080/auth/external/jwks.json")
	file := writeFile(t, "settings.yaml", "clickhouse.url: http://clickhouse:8123\n")
	for _, args := range [][]string{{"init", "--config", file, "DIR"}, {"init", "DIR", "--config", file}, {"init", "DIR", "--config=" + file}} {
		dir := t.TempDir()
		for i, a := range args {
			if a == "DIR" {
				args[i] = dir
			}
		}
		if err := run(context.Background(), args, &bytes.Buffer{}); err != nil {
			t.Errorf("run(%q) = %v", args, err)
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, "migrate", "settings.yaml")); err != nil || !bytes.Contains(b, []byte("http://clickhouse:8123")) {
			t.Errorf("run(%q) wrote no settings from --config: %v", args, err)
		}
	}
}

func TestRunUsage(t *testing.T) {
	clearSettings(t)
	for _, args := range [][]string{nil, {"nosuch"}, {"migrate", "extra"}, {"migrate", "--nosuch"}} {
		if err := run(context.Background(), args, &bytes.Buffer{}); !errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want usage", args, err)
		}
	}
}

func TestMigrateNeedsAStore(t *testing.T) {
	clearSettings(t)
	err := run(context.Background(), []string{"migrate"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "MODULE_OBSERVABILITY_CLICKHOUSE_URL") {
		t.Fatalf("migrate with no store = %v, want an error naming the store setting", err)
	}
}

// captureStderr collects the commands' warnings for the test.
func captureStderr(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := stderr
	stderr = &buf
	t.Cleanup(func() { stderr = old })
	return &buf
}

// unencryptedStore is the warning for an http store URL.
const unencryptedStore = "observability: warning: the store's passwords are sent unencrypted; use https beyond the bundled ClickHouse\n"

func TestMigrateWarnsOnceOfAnHTTPStore(t *testing.T) {
	for url, want := range map[string]string{"http://127.0.0.1:1": unencryptedStore, "https://127.0.0.1:1": ""} {
		clearSettings(t)
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", url)
		warnings := captureStderr(t)
		_ = run(context.Background(), []string{"migrate"}, &bytes.Buffer{})
		if warnings.String() != want {
			t.Errorf("migrate with %s warned %q, want %q", url, warnings.String(), want)
		}
	}
}

func TestInitWarnsOnceOfAnHTTPStore(t *testing.T) {
	for url, want := range map[string]int{"http://clickhouse:8123": 1, "https://clickhouse:8443": 0} {
		clearSettings(t)
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", url)
		warnings := captureStderr(t)
		if err := run(context.Background(), []string{"init", t.TempDir()}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(warnings.String(), unencryptedStore); n != want {
			t.Errorf("init with %s warned of it %d times, want %d:\n%s", url, n, want, warnings.String())
		}
	}
}

func TestMigrateNeedsTheMigratorLogin(t *testing.T) {
	clearSettings(t)
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", "http://127.0.0.1:1")
	err := run(context.Background(), []string{"migrate"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_USER") {
		t.Fatalf("migrate with no migrator login = %v, want an error naming its setting", err)
	}
}

func TestInitWritesClickHousesLoginsAndTheSchemaStepsSettings(t *testing.T) {
	clearSettings(t)
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", "http://clickhouse:8123")
	dir := t.TempDir()
	if err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	users, err := os.ReadFile(filepath.Join(dir, "store", "users.xml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"query/reader-password", "query/cleaner-password", "migrate/migrator-password", "collector/writer-password"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil || len(b) != 64 {
			t.Fatalf("%s: %d bytes, %v; want a generated password", f, len(b), err)
		}
		login := strings.TrimSuffix(filepath.Base(f), "-password")
		sum := sha256.Sum256(b)
		if !regexp.MustCompile(`<amp_` + login + `>\s*<password_sha256_hex>` + hex.EncodeToString(sum[:]) + `</password_sha256_hex>`).Match(users) {
			t.Errorf("users.xml has no hash of %s", f)
		}
		if bytes.Contains(users, b) {
			t.Errorf("users.xml holds %s", f)
		}
	}
	// The schema step reads its folder's settings as they are.
	config, err := loadSettings(filepath.Join(dir, "migrate", "settings.yaml"), settings())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"clickhouse.url":           "http://clickhouse:8123",
		"clickhouse.database":      "otel",
		"clickhouse.ttl-days":      "30",
		"clickhouse.migrator-user": "amp_migrator",
	} {
		if got := config(key); got != want {
			t.Errorf("schema step's %s = %q, want %q", key, got, want)
		}
	}
}

// TestInitGrantsOnTheConfiguredDatabase: the users file's grants name
// clickhouse.database, and an invalid name is refused before any file is
// written.
func TestInitGrantsOnTheConfiguredDatabase(t *testing.T) {
	clearSettings(t)
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", "http://clickhouse:8123")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE", "traces")
	dir := t.TempDir()
	if err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	users, err := os.ReadFile(filepath.Join(dir, "store", "users.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(users, []byte("GRANT INSERT ON traces.otel_traces")) || bytes.Contains(users, []byte("otel.")) {
		t.Errorf("users.xml's grants are not all on traces:\n%s", users)
	}
	for _, db := range []string{"otel; DROP TABLE x", "system"} {
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE", db)
		dir := t.TempDir()
		err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE") {
			t.Errorf("init with database %q = %v, want a refusal", db, err)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("init with database %q wrote files", db)
		}
	}
}

func TestInitRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		env  map[string]string
		args []string
		want string
	}{
		"no store":     {want: "MODULE_OBSERVABILITY_CLICKHOUSE_URL"},
		"bad owner":    {env: map[string]string{"MODULE_OBSERVABILITY_CLICKHOUSE_URL": "http://c:8123", "MODULE_OBSERVABILITY_QUERY_FILE_OWNER": "10002"}, want: "MODULE_OBSERVABILITY_QUERY_FILE_OWNER"},
		"bad ttl-days": {env: map[string]string{"MODULE_OBSERVABILITY_CLICKHOUSE_URL": "http://c:8123", "MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS": "0"}, want: "MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS"},
	} {
		t.Run(name, func(t *testing.T) {
			clearSettings(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			err := run(context.Background(), []string{"init", t.TempDir()}, &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("init = %v, want an error naming %s", err, tc.want)
			}
		})
	}
	clearSettings(t)
	for _, args := range [][]string{{"init"}, {"init", "a", "b"}, {"init", ""}} {
		if err := run(context.Background(), args, &bytes.Buffer{}); !errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want usage", args, err)
		}
	}
}
