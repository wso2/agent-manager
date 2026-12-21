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
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/acp/modules/observability/controller"
)

// TestInitWritesTheControllersSettings: observability-controller's folder gets
// the reader login, the store, and its own settings, which load as they are.
func TestInitWritesTheControllersSettings(t *testing.T) {
	clearSettings(t)
	setClickHouse(t)
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_ALLOWED_ORIGINS", "http://localhost:9000,http://localhost:3000")
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL", "wss://acp:9243/api/internal/v1/ws/observability/connect")
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL", "http://acp:8080/auth/external/jwks.json")
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_CREDENTIAL_FILE", "/acp/credential/credential")
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_CORE_INSECURE_SKIP_VERIFY", "true")
	dir := t.TempDir()
	if err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	config, err := loadSettings(filepath.Join(dir, "controller", "settings.yaml"), settings())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"clickhouse.url":                       "http://clickhouse:8123",
		"clickhouse.database":                  "otel",
		"clickhouse.reader_user":               "acp_reader",
		"controller.listen":                    ":8080",
		"controller.runner_listen":             ":8081",
		"controller.runner_token_file":         "/acp/controller/runner-token",
		"clickhouse.ttl_days":                  "30",
		"controller.runner_batch_traces":       "20",
		"controller.runner_batch_mb":           "8",
		"controller.signing_key_file":          "/acp/signing/signing-key.pem",
		"controller.encryption_key_file":       "/acp/signing/encryption-key",
		"controller.database_file":             "/acp/data/observability.db",
		"controller.database_password":         "",
		"controller.allowed_origins":           "http://localhost:9000,http://localhost:3000",
		"controller.channel_url":               "wss://acp:9243/api/internal/v1/ws/observability/connect",
		"controller.keys_url":                  "http://acp:8080/auth/external/jwks.json",
		"controller.credential_file":           "/acp/credential/credential",
		"controller.core_insecure_skip_verify": "true",
		"clickhouse.cleaner_user":              "acp_cleaner",
		"clickhouse.scorer_user":               "acp_scorer",
	} {
		if got := config(key); got != want {
			t.Errorf("controller's %s = %q, want %q", key, got, want)
		}
	}
}

// TestUserTokens: file login needs no setting; an identity provider's
// issuers and audiences replace file login's, and its keys are at the address
// set, else where its issuer's discovery document says.
func TestUserTokens(t *testing.T) {
	config := func(values map[string]string) func(string) string { return func(k string) string { return values[k] } }
	users, idp, err := userTokens(config(nil))
	if err != nil || idp != (identityProvider{}) || !slices.Equal(users.Issuers, []string{"acp-file-auth"}) || !slices.Equal(users.Audiences, []string{"urn:wso2:acp"}) {
		t.Errorf("no settings: %+v, %+v, %v; want file login's", users, idp, err)
	}
	users, idp, err = userTokens(config(map[string]string{"controller.key_manager_issuer": "my-file-auth", "controller.key_manager_audience": "urn:mine"}))
	if err != nil || idp != (identityProvider{}) || !slices.Equal(users.Issuers, []string{"my-file-auth"}) || !slices.Equal(users.Audiences, []string{"urn:mine"}) {
		t.Errorf("file login under another name: %+v, %+v, %v", users, idp, err)
	}
	users, idp, err = userTokens(config(map[string]string{
		"controller.key_manager_jwks_url": "http://idp.internal:8080/oauth2/jwks", "controller.key_manager_issuer": "https://idp.example.com",
		"controller.key_manager_audience": "urn:wso2:acp, amctl",
	}))
	if err != nil || idp != (identityProvider{keysURL: "http://idp.internal:8080/oauth2/jwks"}) || !slices.Equal(users.Issuers, []string{"https://idp.example.com"}) ||
		!slices.Equal(users.Audiences, []string{"urn:wso2:acp", "amctl"}) {
		t.Errorf("an identity provider with a keys address: %+v, %+v, %v", users, idp, err)
	}
	users, idp, err = userTokens(config(map[string]string{"controller.key_manager_issuer": "https://idp.example.com", "controller.key_manager_audience": "acp"}))
	if err != nil || idp != (identityProvider{issuer: "https://idp.example.com"}) || !slices.Equal(users.Issuers, []string{"https://idp.example.com"}) {
		t.Errorf("an identity provider with no keys address: %+v, %+v, %v; want its issuer, for discovery", users, idp, err)
	}
	users, idp, err = userTokens(config(map[string]string{"controller.key_manager_issuer": "local, acp"}))
	if err != nil || idp != (identityProvider{}) || !slices.Equal(users.Issuers, []string{"local", "acp"}) {
		t.Errorf("file login's issuers renamed: %+v, %+v, %v; want no identity provider", users, idp, err)
	}
	for _, issuers := range []string{"https://a.example.com,https://b.example.com", "acp-file-auth,https://idp.example.com"} {
		if _, _, err := userTokens(config(map[string]string{"controller.key_manager_issuer": issuers})); err == nil ||
			!strings.Contains(err.Error(), "MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_ISSUER names an identity provider and other issuers, so set MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_JWKS_URL") {
			t.Errorf("issuers %q and no keys address: err = %v", issuers, err)
		}
	}
	if _, _, err := userTokens(config(map[string]string{"controller.key_manager_jwks_url": "http://idp.internal/jwks"})); err == nil ||
		!strings.Contains(err.Error(), "set MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_ISSUER to the identity provider's issuer too") {
		t.Errorf("a keys address with file login's issuer: err = %v", err)
	}
	for key, env := range map[string]string{
		"controller.key_manager_issuer": "MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_ISSUER", "controller.key_manager_audience": "MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_AUDIENCE",
	} {
		if _, _, err := userTokens(config(map[string]string{key: " , "})); err == nil || !strings.Contains(err.Error(), env+" names none") {
			t.Errorf("%s with no names: err = %v", env, err)
		}
	}
	if _, _, err := userTokens(config(map[string]string{"controller.key_manager_audience": "urn:wso2:acp, *"})); err == nil ||
		!strings.Contains(err.Error(), "MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_AUDIENCE may not be a bare *") {
		t.Errorf("a bare * audience: err = %v", err)
	}
}

// TestCoreHostDefaults: controller.core_host stands for the three addresses where
// they are unset, and changes nothing else.
func TestCoreHostDefaults(t *testing.T) {
	const host = "controller.core_host"
	derived := map[string]string{
		"controller.channel_url":     "wss://acp.example.com:9243/api/internal/v1/ws/observability/connect",
		"controller.keys_url":        "https://acp.example.com/auth/external/jwks.json",
		"controller.allowed_origins": "https://acp.example.com",
	}
	explicit := map[string]string{
		"controller.channel_url":     "wss://acp-internal.example.com:8443/api/internal/v1/ws/observability/connect",
		"controller.keys_url":        "http://acp:8080/auth/external/jwks.json",
		"controller.allowed_origins": "https://console.example.com,http://localhost:3000",
	}
	type testCase struct{ set, want map[string]string }
	cases := map[string]testCase{
		"the host alone":           {set: map[string]string{host: "acp.example.com"}, want: derived},
		"nothing set":              {want: map[string]string{"controller.channel_url": "", "controller.keys_url": "", "controller.allowed_origins": ""}},
		"all three and no host":    {set: explicit, want: explicit},
		"all three and the host":   {set: merged(explicit, map[string]string{host: "acp.example.com"}), want: explicit},
		"another setting is as is": {set: map[string]string{host: "acp.example.com", "controller.listen": ":9000"}, want: map[string]string{"controller.listen": ":9000", host: "acp.example.com", "controller.signing_key_file": ""}},
	}
	for key, value := range explicit {
		cases["an explicit "+key] = testCase{
			set:  map[string]string{host: "acp.example.com", key: value},
			want: merged(derived, map[string]string{key: value}),
		}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			config, err := coreHostDefaults(func(k string) string { return tc.set[k] })
			if err != nil {
				t.Fatal(err)
			}
			for key, want := range tc.want {
				if got := config(key); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
		})
	}
	for _, good := range []string{"localhost", "acp", "ACP-1.example.com", "10.0.0.5"} {
		config, err := coreHostDefaults(func(k string) string { return map[string]string{host: good}[k] })
		if err != nil {
			t.Errorf("%q: %v", good, err)
			continue
		}
		if got, want := config("controller.allowed_origins"), "https://"+strings.ToLower(good); got != want {
			t.Errorf("%q: the origin = %q, want %q", good, got, want)
		}
	}
	for _, bad := range []string{
		"https://acp.example.com", "acp.example.com:9243", "acp.example.com/", "acp.example.com/auth", "acp.example.com?x=1",
		"user@acp.example.com", "acp example.com", "acp..example.com", ".acp.example.com", "acp.example.com.", "-acp.example.com",
		"acp-.example.com", "[::1]", "ämp.example.com", "acp_api",
	} {
		_, err := coreHostDefaults(func(k string) string { return map[string]string{host: bad}[k] })
		if err == nil || !strings.Contains(err.Error(), "MODULE_OBSERVABILITY_CONTROLLER_CORE_HOST must be a host name alone, with no scheme, port or path") {
			t.Errorf("%q: err = %v, want it refused", bad, err)
		} else if strings.Contains(err.Error(), bad) {
			t.Errorf("%q: the error holds the value: %v", bad, err)
		}
	}
}

// merged is a's entries with b's over them.
func merged(a, b map[string]string) map[string]string {
	out := maps.Clone(a)
	maps.Copy(out, b)
	return out
}

func TestServeRefusals(t *testing.T) {
	dir := t.TempDir()
	credential := writeFile(t, "credential", "cred-id.secret\n")
	empty := writeFile(t, "empty", "\n")
	shared := writeFile(t, "shared-key.pem", "a key others may read\n")
	if err := os.Chmod(shared, 0o644); err != nil {
		t.Fatal(err)
	}
	base := map[string]string{
		"MODULE_OBSERVABILITY_CLICKHOUSE_URL": "http://127.0.0.1:1", "MODULE_OBSERVABILITY_CLICKHOUSE_READER_USER": "acp_reader",
		"MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_USER":         "acp_scorer",
		"MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_PASSWORD":     "scorer-password",
		"MODULE_OBSERVABILITY_CONTROLLER_SIGNING_KEY_FILE":    filepath.Join(dir, "signing-key.pem"),
		"MODULE_OBSERVABILITY_CONTROLLER_ENCRYPTION_KEY_FILE": filepath.Join(dir, "encryption-key"),
		"MODULE_OBSERVABILITY_CONTROLLER_DATABASE_FILE":       filepath.Join(dir, "data", "observability.db"),
		"MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL":            "http://127.0.0.1:1/jwks.json",
		"MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL":         "wss://127.0.0.1:1/api/internal/v1/ws/observability/connect",
		"MODULE_OBSERVABILITY_CONTROLLER_CREDENTIAL_FILE":     credential,
	}
	for name, tc := range map[string]struct {
		env  map[string]string
		want string
	}{
		"no store":          {env: map[string]string{"MODULE_OBSERVABILITY_CLICKHOUSE_URL": ""}, want: "MODULE_OBSERVABILITY_CLICKHOUSE_URL"},
		"no reader login":   {env: map[string]string{"MODULE_OBSERVABILITY_CLICKHOUSE_READER_USER": ""}, want: "MODULE_OBSERVABILITY_CLICKHOUSE_READER_USER"},
		"half a cleaner":    {env: map[string]string{"MODULE_OBSERVABILITY_CLICKHOUSE_CLEANER_USER": "acp_cleaner"}, want: "MODULE_OBSERVABILITY_CLICKHOUSE_CLEANER_PASSWORD"},
		"no scorer login":   {env: map[string]string{"MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_USER": ""}, want: "MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_USER"},
		"half a scorer":     {env: map[string]string{"MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_PASSWORD": ""}, want: "MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_PASSWORD"},
		"a wildcard origin": {env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_ALLOWED_ORIGINS": "*"}, want: "MODULE_OBSERVABILITY_CONTROLLER_ALLOWED_ORIGINS"},
		"no channel URL": {
			env:  map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL": ""},
			want: "MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL is not set: set it, or MODULE_OBSERVABILITY_CONTROLLER_CORE_HOST to ACP's host name",
		},
		"a ws channel URL": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL": "ws://acp:9243/api/internal/v1/ws/observability/connect"}, want: "wss",
		},
		"an https channel URL": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL": "https://acp:9243/api/internal/v1/ws/observability/connect"}, want: "wss",
		},
		"no keys URL": {
			env:  map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL": ""},
			want: "MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL is not set: set it, or MODULE_OBSERVABILITY_CONTROLLER_CORE_HOST to ACP's host name",
		},
		"a core host with a port": {
			env:  map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_CORE_HOST": "acp.example.com:9243"},
			want: "MODULE_OBSERVABILITY_CONTROLLER_CORE_HOST must be a host name alone",
		},
		// The store is unreachable, so serve stops after the addresses are checked.
		"a core host for both addresses": {
			env: map[string]string{
				"MODULE_OBSERVABILITY_CONTROLLER_CORE_HOST": "acp.example.com", "MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL": "", "MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL": "",
			}, want: "clickhouse schema",
		},
		"a ws channel URL beside a core host": {
			env: map[string]string{
				"MODULE_OBSERVABILITY_CONTROLLER_CORE_HOST":   "acp.example.com",
				"MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL": "ws://acp:9243/api/internal/v1/ws/observability/connect",
			}, want: "MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL: acp's channel URL must be wss",
		},
		"a keys URL with a login": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL": "https://u:p@acp.example.com/jwks.json"}, want: "MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL must be an http or https URL with no login",
		},
		"a keys file for a URL": {env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL": "file:///jwks.json"}, want: "MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL must be"},
		"an identity provider's keys with file login's issuer": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_JWKS_URL": "https://idp.example.com/jwks"}, want: "set MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_ISSUER",
		},
		"an identity provider's keys in a file": {
			env: map[string]string{
				"MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_JWKS_URL": "/etc/jwks.json",
				"MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_ISSUER":   "https://idp.example.com",
			}, want: "MODULE_OBSERVABILITY_CONTROLLER_KEY_MANAGER_JWKS_URL must be an http or https URL",
		},
		"a signing key others may read": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_SIGNING_KEY_FILE": shared}, want: "MODULE_OBSERVABILITY_CONTROLLER_SIGNING_KEY_FILE",
		},
		"a signing key folder that is missing": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_SIGNING_KEY_FILE": filepath.Join(dir, "missing", "signing-key.pem")}, want: "saving the signing key",
		},
		"an encryption key others may read": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_ENCRYPTION_KEY_FILE": shared}, want: "MODULE_OBSERVABILITY_CONTROLLER_ENCRYPTION_KEY_FILE",
		},
		"a database URL with a login": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_DATABASE_URL": "postgres://plane:cred-id.secret@db:5432/plane"}, want: "MODULE_OBSERVABILITY_CONTROLLER_DATABASE_URL",
		},
		"a database URL without its user": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_DATABASE_URL": "postgres://db:5432/plane"}, want: "the database user is not set",
		},
		"no credential file":  {env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_CREDENTIAL_FILE": filepath.Join(dir, "missing")}, want: "MODULE_OBSERVABILITY_CONTROLLER_CREDENTIAL_FILE"},
		"an empty credential": {env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_CREDENTIAL_FILE": empty}, want: "is empty"},
		"a channel URL with a login": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL": "wss://u:p@acp:9243/api/internal/v1/ws/observability/connect"}, want: "no login",
		},
		"a skip setting that is not true or false": {
			env: map[string]string{"MODULE_OBSERVABILITY_CONTROLLER_CORE_INSECURE_SKIP_VERIFY": "yes"}, want: "MODULE_OBSERVABILITY_CONTROLLER_CORE_INSECURE_SKIP_VERIFY must be true or false",
		},
		"an unreachable store": {want: "clickhouse schema"},
	} {
		t.Run(name, func(t *testing.T) {
			clearSettings(t)
			for k, v := range base {
				t.Setenv(k, v)
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			var out bytes.Buffer
			err := run(context.Background(), []string{"serve"}, &out)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("serve = %v, want an error with %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "cred-id.secret") || strings.Contains(out.String(), "cred-id.secret") {
				t.Error("serve printed the credential")
			}
		})
	}
}

// TestServeWarnsOnceWhenSkippingTheCoresCertificate: the skip setting logs
// its warning once at start; unset or false, nothing.
func TestServeWarnsOnceWhenSkippingTheCoresCertificate(t *testing.T) {
	signingKey := filepath.Join(t.TempDir(), "signing-key.pem")
	const warning = "not checking acp's certificate (MODULE_OBSERVABILITY_CONTROLLER_CORE_INSECURE_SKIP_VERIFY); give acp a real certificate in production"
	for value, want := range map[string]int{"true": 1, "false": 0, "": 0} {
		clearSettings(t)
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", "http://127.0.0.1:1")
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_READER_USER", "acp_reader")
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_USER", "acp_scorer")
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_SCORER_PASSWORD", "scorer-password")
		t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_SIGNING_KEY_FILE", signingKey)
		t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_ENCRYPTION_KEY_FILE", filepath.Join(filepath.Dir(signingKey), "encryption-key"))
		t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_DATABASE_FILE", filepath.Join(filepath.Dir(signingKey), "observability.db"))
		t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_KEYS_URL", "http://127.0.0.1:1/jwks.json")
		t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_CHANNEL_URL", "wss://127.0.0.1:1/api/internal/v1/ws/observability/connect")
		t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_CREDENTIAL_FILE", writeFile(t, "credential", "cred-id.secret\n"))
		t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_CORE_INSECURE_SKIP_VERIFY", value)
		var out bytes.Buffer
		// The store is unreachable, so serve stops after its channel is made.
		if err := run(context.Background(), []string{"serve"}, &out); err == nil || !strings.Contains(err.Error(), "clickhouse schema") {
			t.Fatalf("%q: serve = %v, want the store's schema check to fail", value, err)
		}
		if got := strings.Count(out.String(), warning); got != want {
			t.Errorf("%q: the warning was logged %d times, want %d:\n%s", value, got, want, out.String())
		}
	}
}

func TestSplitList(t *testing.T) {
	if got := splitList(" a, ,b ,"); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("splitList = %q", got)
	}
}

// TestServeWarnsOnceOfAnHTTPStore: an http store URL logs one warning at
// start; an https one, none.
func TestServeWarnsOnceOfAnHTTPStore(t *testing.T) {
	const warning = "observability-controller: the store's passwords are sent unencrypted; use https beyond the bundled ClickHouse"
	for url, want := range map[string]int{"http://127.0.0.1:1": 1, "https://127.0.0.1:1": 0} {
		clearSettings(t)
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", url)
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_READER_USER", "acp_reader")
		var out bytes.Buffer
		if err := run(context.Background(), []string{"serve"}, &out); err == nil {
			t.Fatalf("%s: serve with no channel URL started", url)
		}
		if got := strings.Count(out.String(), warning); got != want {
			t.Errorf("%s: the warning was logged %d times, want %d:\n%s", url, got, want, out.String())
		}
	}
}

// newRunnerToken is a runner token made when the test runs.
func newRunnerToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// TestRunnerSettings: serve reads the runner token from its file and refuses one that is missing, blank or short
// without printing it; the batch limits are numbers within their range.
func TestRunnerSettings(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	config := func(values map[string]string) func(string) string { return func(k string) string { return values[k] } }
	token := newRunnerToken(t)
	dir := t.TempDir()
	good, blank, short := filepath.Join(dir, "good"), filepath.Join(dir, "blank"), filepath.Join(dir, "short")
	for path, content := range map[string]string{good: token + "\n", blank: "\n", short: token[:16]} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := newRunners(config(map[string]string{"controller.runner_token_file": good}), log); err != nil {
		t.Errorf("a runner token file was refused: %v", err)
	}
	for _, path := range []string{blank, short, filepath.Join(dir, "missing")} {
		_, err := newRunners(config(map[string]string{"controller.runner_token_file": path}), log)
		if err == nil {
			t.Errorf("the runner token file %s was accepted", filepath.Base(path))
		} else if strings.Contains(err.Error(), token[:16]) {
			t.Errorf("the error holds the token: %v", err)
		}
	}
	if _, err := newRunners(config(nil), log); err == nil || !strings.Contains(err.Error(), "MODULE_OBSERVABILITY_CONTROLLER_RUNNER_TOKEN_FILE") {
		t.Errorf("no runner token file: %v, want an error naming the setting", err)
	}

	cfg, err := workerSettings(config(nil))
	if err != nil || cfg.BatchTraces != controller.DefaultRunnerBatchTraces || cfg.BatchBytes != controller.DefaultRunnerBatchBytes {
		t.Errorf("batch settings = %+v, %v; want the defaults", cfg, err)
	}
	cfg, err = workerSettings(config(map[string]string{"controller.runner_batch_traces": "5", "controller.runner_batch_mb": "2"}))
	if err != nil || cfg.BatchTraces != 5 || cfg.BatchBytes != 2<<20 {
		t.Errorf("batch settings = %+v, %v; want 5 traces and 2 MiB", cfg, err)
	}
	for _, bad := range []map[string]string{{"controller.runner_batch_traces": "0"}, {"controller.runner_batch_traces": "many"}, {"controller.runner_batch_mb": "65"}} {
		if _, err := workerSettings(config(bad)); err == nil {
			t.Errorf("batch settings %v were accepted", bad)
		}
	}
	if cfg.JudgeHosts.Allows("gateway.example.com:443") || cfg.JudgeHosts.All() {
		t.Errorf("judge hosts = %+v; want none when unset", cfg.JudgeHosts)
	}
	cfg, err = workerSettings(config(map[string]string{"controller.judge_hosts": "Gateway.Example.com:443, [::1]:19080, *.openai.com:443"}))
	if err != nil {
		t.Fatalf("judge hosts: %v", err)
	}
	for hostPort, want := range map[string]bool{"gateway.example.com:443": true, "[::1]:19080": true, "api.openai.com:443": true, "openai.com:443": false} {
		if cfg.JudgeHosts.Allows(hostPort) != want {
			t.Errorf("judge hosts allow %s = %v; want %v", hostPort, !want, want)
		}
	}
	for _, bad := range []string{"gateway.example.com", "https://gateway.example.com:443", ":443", "gateway.example.com:0", "gateway.example.com:http", "a.*.com:443", "*:443"} {
		if _, err := workerSettings(config(map[string]string{"controller.judge_hosts": bad})); err == nil || !strings.Contains(err.Error(), "MODULE_OBSERVABILITY_CONTROLLER_JUDGE_HOSTS") {
			t.Errorf("judge hosts %q: %v, want an error naming the setting", bad, err)
		}
	}
}
