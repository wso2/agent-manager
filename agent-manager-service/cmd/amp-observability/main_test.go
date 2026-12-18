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
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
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

// setClickHouse sets what init needs for ClickHouse.
func setClickHouse(t *testing.T) {
	t.Helper()
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", "http://clickhouse:8123")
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
	file := writeFile(t, "settings.yaml", "clickhouse:\n  url: http://file:8123\n  database: fromfile\n  ttl_days: 7\n")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE", "fromenv")
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_PASSWORD_FILE", writeFile(t, "pw", "s3cret\n"))
	config, err := loadSettings(file, settings())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"clickhouse.url":               "http://file:8123",
		"clickhouse.database":          "fromenv",
		"clickhouse.ttl_days":          "7",
		"clickhouse.migrator_password": "s3cret",
		"clickhouse.migrator_user":     "",
	} {
		if got := config(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

// TestEveryKeyReadsNested: every key is read from its section in a nested
// file, and its environment variable, named as before, still wins.
func TestEveryKeyReadsNested(t *testing.T) {
	var file strings.Builder
	sections := map[string][]string{}
	for _, s := range settings() {
		if !s.Secret {
			section, name, _ := strings.Cut(s.Key, ".")
			sections[section] = append(sections[section], fmt.Sprintf("  %s: file-%s\n", name, s.Key))
		}
	}
	for _, section := range slices.Sorted(maps.Keys(sections)) {
		file.WriteString(section + ":\n" + strings.Join(sections[section], ""))
	}
	path := writeFile(t, "settings.yaml", file.String())

	clearSettings(t)
	config, err := loadSettings(path, settings())
	require.NoError(t, err)
	for _, s := range settings() {
		if !s.Secret {
			assert.Equal(t, "file-"+s.Key, config(s.Key), "%s from the file", s.Key)
		}
	}

	clearSettings(t)
	for _, s := range settings() {
		t.Setenv(backends.EnvName(s.Key), "env-"+s.Key)
	}
	config, err = loadSettings(path, settings())
	require.NoError(t, err)
	for _, s := range settings() {
		assert.Equal(t, "env-"+s.Key, config(s.Key), "%s from %s", s.Key, backends.EnvName(s.Key))
	}
}

// TestEnvNamesKeepTheirNames: the nested snake_case keys give each variable
// the name it had.
func TestEnvNamesKeepTheirNames(t *testing.T) {
	var got []string
	for _, s := range settings() {
		got = append(got, strings.TrimPrefix(backends.EnvName(s.Key), "MODULE_OBSERVABILITY_"))
	}
	assert.ElementsMatch(t, []string{
		"CLICKHOUSE_URL", "CLICKHOUSE_DATABASE", "CLICKHOUSE_READER_USER", "CLICKHOUSE_READER_PASSWORD",
		"CLICKHOUSE_CLEANER_USER", "CLICKHOUSE_CLEANER_PASSWORD", "CLICKHOUSE_SCORER_USER", "CLICKHOUSE_SCORER_PASSWORD",
		"CLICKHOUSE_MIGRATOR_USER", "CLICKHOUSE_MIGRATOR_PASSWORD", "CLICKHOUSE_TTL_DAYS",
		"CONTROLLER_CORE_INSECURE_SKIP_VERIFY",
		"CONTROLLER_FILE_OWNER", "MIGRATE_FILE_OWNER", "STORE_FILE_OWNER", "COLLECTOR_FILE_OWNER", "RUNNER_FILE_OWNER",
		"COLLECTOR_KEYS_URL",
		"CONTROLLER_LISTEN", "CONTROLLER_RUNNER_LISTEN", "CONTROLLER_RUNNER_TOKEN_FILE", "CONTROLLER_RUNNER_BATCH_TRACES", "CONTROLLER_RUNNER_BATCH_MB",
		"CONTROLLER_JUDGE_HOSTS", "CONTROLLER_CORE_HOST", "CONTROLLER_ALLOWED_ORIGINS", "CONTROLLER_SIGNING_KEY_FILE", "CONTROLLER_ORGS_FILE",
		"CONTROLLER_ENCRYPTION_KEY_FILE", "CONTROLLER_DATABASE_FILE", "CONTROLLER_DATABASE_URL", "CONTROLLER_DATABASE_USER", "CONTROLLER_DATABASE_PASSWORD",
		"CONTROLLER_KEYS_URL", "CONTROLLER_KEY_MANAGER_JWKS_URL", "CONTROLLER_KEY_MANAGER_ISSUER", "CONTROLLER_KEY_MANAGER_AUDIENCE",
		"CONTROLLER_PUBLIC_URL", "CONTROLLER_MCP_AUTHORIZATION_SERVER", "CONTROLLER_CHANNEL_URL", "CONTROLLER_CREDENTIAL_FILE",
	}, got)
}

func TestSettingsRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		file, env, envValue, want string
	}{
		"flat dotted key":  {file: "clickhouse.url: hunter2-value\n", want: `unknown setting "clickhouse.url"`},
		"unknown key":      {file: "clickhouse:\n  urll: hunter2-value\n", want: `unknown setting "clickhouse.urll"`},
		"unknown section":  {file: "clickhous:\n  url: hunter2-value\n", want: `unknown setting "clickhous.url"`},
		"value as section": {file: "clickhouse: hunter2-value\n", want: `unknown setting "clickhouse"`},
		"secret in a file": {file: "clickhouse:\n  migrator_password: hunter2-value\n", want: "clickhouse.migrator_password is a secret; set it through MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_PASSWORD_FILE"},
		"not a mapping":    {file: "- a\n- b\n", want: "not a YAML mapping"},
		"nested value":     {file: "clickhouse:\n  url:\n    a: hunter2-value\n", want: "clickhouse.url must be a single value"},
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
			_, err := loadSettings(path, settings())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("loadSettings = %v, want an error with %q", err, tc.want)
			}
			assert.NotContains(t, err.Error(), "hunter2-value", "the error holds the value")
		})
	}
}

func TestSettingsErrorsHoldNoValue(t *testing.T) {
	clearSettings(t)
	path := writeFile(t, "settings.yaml", "clickhouse:\n  migrator_password: hunter2-secret\n")
	_, err := loadSettings(path, settings())
	if err == nil || strings.Contains(err.Error(), "hunter2-secret") {
		t.Fatalf("loadSettings = %v, want a refusal that doesn't print the value", err)
	}
}

// TestFlagsGoEitherSideOfTheDir: init takes --config before or after DIR.
func TestFlagsGoEitherSideOfTheDir(t *testing.T) {
	clearSettings(t)
	file := writeFile(t, "settings.yaml", "clickhouse:\n  url: http://clickhouse:8123\n")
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
		setClickHouse(t)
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
	setClickHouse(t)
	dir := t.TempDir()
	if err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	users, err := os.ReadFile(filepath.Join(dir, "store", "users.xml"))
	if err != nil {
		t.Fatal(err)
	}
	setup, err := os.ReadFile(filepath.Join(dir, "store", "setup.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"controller/reader-password", "controller/cleaner-password", "controller/scorer-password", "migrate/migrator-password", "collector/writer-password"} {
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
		if !bytes.Contains(setup, []byte("CREATE USER OR REPLACE amp_"+login+" IDENTIFIED WITH sha256_hash BY '"+hex.EncodeToString(sum[:])+"'")) || bytes.Contains(setup, b) {
			t.Errorf("setup.sql doesn't create amp_%s by its hash alone", login)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "store", "setup.sql")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("setup.sql: %v, %v; want mode 0600", info, err)
	}
	if err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(filepath.Join(dir, "store", "setup.sql")); !bytes.Equal(again, setup) {
		t.Error("a rerun changed the setup SQL")
	}
	// The schema step reads its folder's settings as they are.
	config, err := loadSettings(filepath.Join(dir, "migrate", "settings.yaml"), settings())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"clickhouse.url":           "http://clickhouse:8123",
		"clickhouse.database":      "otel",
		"clickhouse.ttl_days":      "30",
		"clickhouse.migrator_user": "amp_migrator",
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
	setClickHouse(t)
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
		"bad owner":    {env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_FILE_OWNER": "10002"}, want: "MODULE_OBSERVABILITY_CONTROLLER_FILE_OWNER"},
		"bad ttl-days": {env: map[string]string{"MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS": "0"}, want: "MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS"},
	} {
		t.Run(name, func(t *testing.T) {
			clearSettings(t)
			if name != "no store" {
				setClickHouse(t)
			}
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

// collectorConfig parses the collector's config init wrote into dir.
func collectorConfig(t *testing.T, dir string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "collector", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if err := yaml.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// oidcProvider is the collector's one agent key provider.
func oidcProvider(t *testing.T, c map[string]any) map[string]any {
	t.Helper()
	providers := c["extensions"].(map[string]any)["oidc"].(map[string]any)["providers"].([]any)
	if len(providers) != 1 {
		t.Fatalf("providers = %v, want one", providers)
	}
	return providers[0].(map[string]any)
}

// TestInitRendersTheCollectorConfigFromSettings: the exporter writes to the
// configured ClickHouse and database as the writer login, reading the password
// init wrote for it, and the collector accepts observability-controller's agent
// keys from the configured keys URL, with no keys file.
func TestInitRendersTheCollectorConfigFromSettings(t *testing.T) {
	clearSettings(t)
	setClickHouse(t)
	t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE", "traces")
	t.Setenv("MODULE_OBSERVABILITY_COLLECTOR_KEYS_URL", "https://controller.example.com/keys")
	dir := t.TempDir()
	if err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	c := collectorConfig(t, dir)
	want := map[string]any{
		"endpoint": "http://clickhouse:8123", "database": "traces", "username": "amp_writer",
		"password": "${file:/etc/otelcol-contrib/writer-password}", "create_schema": false, "traces_table_name": "otel_traces",
	}
	if got := c["exporters"].(map[string]any)["clickhouse"]; !reflect.DeepEqual(got, want) {
		t.Errorf("exporter = %v, want %v", got, want)
	}
	p := oidcProvider(t, c)
	if p["issuer_url"] != obsproto.KeyIssuer || p["audience"] != obsproto.AgentKeyAudience ||
		p["jwks_url"] != "https://controller.example.com/keys" || p["public_keys_file"] != nil || len(p) != 3 {
		t.Errorf("provider = %v, want observability-controller's issuer and audience and the configured keys URL only", p)
	}
	conf, err := os.ReadFile(filepath.Join(dir, "collector", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"migrate/migrator-password", "controller/reader-password", "controller/cleaner-password", "controller/scorer-password", "collector/writer-password"} {
		if b, _ := os.ReadFile(filepath.Join(dir, f)); bytes.Contains(conf, b) {
			t.Errorf("the collector's config holds %s", f)
		}
	}

	// Unset, the keys URL is observability-controller's in Compose.
	t.Setenv("MODULE_OBSERVABILITY_COLLECTOR_KEYS_URL", "")
	dir = t.TempDir()
	if err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if got := oidcProvider(t, collectorConfig(t, dir))["jwks_url"]; got != "http://observability-controller:8080/keys" {
		t.Errorf("default keys URL = %v, want observability-controller's in Compose", got)
	}
}

// TestInitAlwaysTakesGatewaySpans: the collector checks gateway keys on port
// 4319 against the same keys URL as agent keys, with the gateway issuer and
// audience.
func TestInitAlwaysTakesGatewaySpans(t *testing.T) {
	clearSettings(t)
	setClickHouse(t)
	t.Setenv("MODULE_OBSERVABILITY_COLLECTOR_KEYS_URL", "https://controller.example/keys")
	dir := t.TempDir()
	if err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	c := collectorConfig(t, dir)
	providers := c["extensions"].(map[string]any)["oidc/gateway"].(map[string]any)["providers"].([]any)
	want := map[string]any{"issuer_url": obsproto.KeyIssuer, "audience": obsproto.GatewayKeyAudience, "jwks_url": "https://controller.example/keys"}
	if len(providers) != 1 || !reflect.DeepEqual(providers[0], want) {
		t.Errorf("gateway key providers = %v, want %v", providers, want)
	}
	if _, ok := c["receivers"].(map[string]any)["otlp/gateway"]; !ok {
		t.Error("the collector takes no gateway spans")
	}
}

// TestInitGivesEachReaderOnlyItsPasswords: observability-controller's
// folder holds the reader, cleaner and scorer passwords, the schema step's
// only the migrator's, the collector's only the writer's, and the store's
// none. Init makes no signing folder: observability-controller's image
// does.
func TestInitGivesEachReaderOnlyItsPasswords(t *testing.T) {
	clearSettings(t)
	setClickHouse(t)
	dir := t.TempDir()
	if err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	for folder, want := range map[string][]string{
		"controller": {"cleaner-password", "reader-password", "scorer-password"},
		"migrate":    {"migrator-password"},
		"collector":  {"writer-password"},
		"store":      nil,
	} {
		entries, err := os.ReadDir(filepath.Join(dir, folder))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), "-password") {
				got = append(got, e.Name())
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s holds %v, want %v", folder, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "signing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("init made a signing folder: %v", err)
	}
}

// TestInitRefusesURLsBeforeWriting: a ClickHouse URL with a login, query or
// fragment is refused before any file is written, and the error holds no
// secret.
func TestInitRefusesURLsBeforeWriting(t *testing.T) {
	for env, values := range map[string][]string{
		"MODULE_OBSERVABILITY_CLICKHOUSE_URL": {
			"http://amp_writer:s3cret@clickhouse:8123", "http://clickhouse:8123/?password=s3cret", "http://clickhouse:8123/#s3cret",
		},
	} {
		for _, v := range values {
			clearSettings(t)
			setClickHouse(t)
			t.Setenv(env, v)
			dir := t.TempDir()
			err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), env) || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("init with %s=%q = %v, want a refusal naming it without the secret", env, v, err)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("init with %s=%q wrote files", env, v)
			}
		}
	}
}
