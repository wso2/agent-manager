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
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestThunderConfigResolvedSystemResourceIdentifier(t *testing.T) {
	tests := []struct {
		name string
		cfg  ThunderConfig
		want string
	}{
		{
			name: "derives mcp identifier by default",
			cfg:  ThunderConfig{BaseURL: "https://idp.example.com"},
			want: "https://idp.example.com/mcp",
		},
		{
			name: "trims trailing slash before deriving identifier",
			cfg:  ThunderConfig{BaseURL: "https://idp.example.com/"},
			want: "https://idp.example.com/mcp",
		},
		{
			name: "uses explicit identifier",
			cfg: ThunderConfig{
				BaseURL:                  "https://idp.example.com",
				SystemResourceIdentifier: "urn:example:thunder-system",
			},
			want: "urn:example:thunder-system",
		},
		{
			name: "omits resource for Thunder default",
			cfg: ThunderConfig{
				BaseURL:                  "https://idp.example.com",
				UseDefaultResourceServer: true,
			},
			want: "",
		},
		{
			name: "disabled Thunder has no identifier",
			cfg:  ThunderConfig{},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.ResolvedSystemResourceIdentifier(); got != tc.want {
				t.Errorf("ResolvedSystemResourceIdentifier() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateThunderConfig(t *testing.T) {
	tests := []struct {
		name        string
		cfg         ThunderConfig
		wantErrors  int
		errContains string
	}{
		{
			name:       "derived system resource is valid",
			cfg:        ThunderConfig{BaseURL: "https://idp.example.com"},
			wantErrors: 0,
		},
		{
			name: "configured default resource server is valid",
			cfg: ThunderConfig{
				BaseURL:                  "https://idp.example.com",
				UseDefaultResourceServer: true,
			},
			wantErrors: 0,
		},
		{
			name: "absolute URN override is valid",
			cfg: ThunderConfig{
				BaseURL:                  "https://idp.example.com",
				SystemResourceIdentifier: "urn:example:thunder-system",
			},
			wantErrors: 0,
		},
		{
			name: "default and explicit identifier conflict",
			cfg: ThunderConfig{
				BaseURL:                  "https://idp.example.com",
				UseDefaultResourceServer: true,
				SystemResourceIdentifier: "https://idp.example.com/mcp",
			},
			wantErrors:  1,
			errContains: "cannot be true",
		},
		{
			name: "default requires Thunder base URL",
			cfg: ThunderConfig{
				UseDefaultResourceServer: true,
			},
			wantErrors:  1,
			errContains: "require THUNDER_BASE_URL",
		},
		{
			name: "relative identifier is rejected",
			cfg: ThunderConfig{
				BaseURL:                  "https://idp.example.com",
				SystemResourceIdentifier: "/mcp",
			},
			wantErrors:  1,
			errContains: "absolute URI",
		},
		{
			name: "identifier fragment is rejected",
			cfg: ThunderConfig{
				BaseURL:                  "https://idp.example.com",
				SystemResourceIdentifier: "https://idp.example.com/mcp#fragment",
			},
			wantErrors:  1,
			errContains: "must not contain a fragment",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{Thunder: tc.cfg}
			r := &configReader{}
			validateThunderConfig(cfg, r)

			if len(r.errors) != tc.wantErrors {
				t.Fatalf("expected %d errors, got %d: %v", tc.wantErrors, len(r.errors), r.errors)
			}
			if tc.errContains == "" {
				return
			}
			for _, err := range r.errors {
				if strings.Contains(err.Error(), tc.errContains) {
					return
				}
			}
			t.Errorf("expected an error containing %q, got %v", tc.errContains, r.errors)
		})
	}
}

func TestLoadEnvs_ThunderResourceServerSelection(t *testing.T) {
	requiredEnv := map[string]string{
		"DB_HOST":               "localhost",
		"DB_USER":               "unit",
		"DB_PASSWORD":           "unit",
		"DB_NAME":               "unit",
		"THUNDER_BASE_URL":      "https://idp.example.com",
		"THUNDER_CLIENT_ID":     "system-client",
		"THUNDER_CLIENT_SECRET": "system-secret",
	}

	setBaseEnv := func(t *testing.T) {
		t.Helper()
		for key, value := range requiredEnv {
			t.Setenv(key, value)
		}
		t.Setenv("ACP_USE_THUNDER_DEFAULT_RESOURCE_SERVER", "")
		t.Setenv("ACP_THUNDER_SYSTEM_RESOURCE_IDENTIFIER", "")
	}

	t.Run("defaults to derived mcp resource", func(t *testing.T) {
		setBaseEnv(t)
		loadEnvs()

		if got := config.Thunder.ResolvedSystemResourceIdentifier(); got != "https://idp.example.com/mcp" {
			t.Errorf("resolved system resource = %q, want derived /mcp resource", got)
		}
	})

	t.Run("ACP flag selects Thunder default resource server", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("ACP_USE_THUNDER_DEFAULT_RESOURCE_SERVER", "true")
		loadEnvs()

		if got := config.Thunder.ResolvedSystemResourceIdentifier(); got != "" {
			t.Errorf("resolved system resource = %q, want empty", got)
		}
	})

	t.Run("ACP resource identifier overrides derived resource", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("ACP_THUNDER_SYSTEM_RESOURCE_IDENTIFIER", "urn:example:thunder-system")
		loadEnvs()

		if got := config.Thunder.ResolvedSystemResourceIdentifier(); got != "urn:example:thunder-system" {
			t.Errorf("resolved system resource = %q, want custom URN", got)
		}
	})
}

func TestValidateOAuthAuthorizationServers(t *testing.T) {
	tests := []struct {
		name        string
		servers     []string
		wantErrors  int
		errContains string
	}{
		{
			name:       "empty list is allowed at config-load time",
			servers:    nil,
			wantErrors: 0,
		},
		{
			name:       "valid https URL",
			servers:    []string{"https://idp.example.com"},
			wantErrors: 0,
		},
		{
			name:       "valid http URL (dev)",
			servers:    []string{"http://thunder.acp.localhost:8080"},
			wantErrors: 0,
		},
		{
			name:       "multiple valid URLs",
			servers:    []string{"https://idp1.example.com", "https://idp2.example.com/path"},
			wantErrors: 0,
		},
		{
			name:        "non-http(s) scheme rejected",
			servers:     []string{"ftp://idp.example.com"},
			wantErrors:  1,
			errContains: "must use http or https",
		},
		{
			name:        "missing host rejected",
			servers:     []string{"https://"},
			wantErrors:  1,
			errContains: "must have a non-empty host",
		},
		{
			name:        "non-URL string rejected",
			servers:     []string{"not-a-url"},
			wantErrors:  2, // missing scheme + missing host
			errContains: "OAUTH_AUTHORIZATION_SERVERS",
		},
		{
			name:        "one good one bad accumulates only the bad",
			servers:     []string{"https://idp.example.com", "ftp://nope.example.com"},
			wantErrors:  1,
			errContains: "ftp://nope.example.com",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{OAuthAuthorizationServers: tc.servers}
			r := &configReader{}
			validateOAuthAuthorizationServers(cfg, r)

			if len(r.errors) != tc.wantErrors {
				t.Fatalf("expected %d errors, got %d: %v", tc.wantErrors, len(r.errors), r.errors)
			}
			if tc.errContains != "" {
				found := false
				for _, e := range r.errors {
					if strings.Contains(e.Error(), tc.errContains) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("expected an error containing %q, got %v", tc.errContains, r.errors)
				}
			}
		})
	}
}

func TestValidateServerPublicURL(t *testing.T) {
	tests := []struct {
		name        string
		url         string
		wantErrors  int
		errContains string
	}{
		{
			name:       "empty is allowed",
			url:        "",
			wantErrors: 0,
		},
		{
			name:       "valid https URL",
			url:        "https://api.example.com",
			wantErrors: 0,
		},
		{
			name:       "valid http URL with port",
			url:        "http://localhost:8080",
			wantErrors: 0,
		},
		{
			name:       "valid https URL with path",
			url:        "https://api.example.com/v1",
			wantErrors: 0,
		},
		{
			name:        "non-http(s) scheme rejected",
			url:         "ftp://api.example.com",
			wantErrors:  1,
			errContains: "must use http or https",
		},
		{
			name:        "missing host rejected",
			url:         "https://",
			wantErrors:  1,
			errContains: "must have a non-empty host",
		},
		{
			name:        "bare string rejected",
			url:         "not-a-url",
			wantErrors:  2,
			errContains: "SERVER_PUBLIC_URL",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{ServerPublicURL: tc.url}
			r := &configReader{}
			validateServerPublicURL(cfg, r)

			if len(r.errors) != tc.wantErrors {
				t.Fatalf("expected %d errors, got %d: %v", tc.wantErrors, len(r.errors), r.errors)
			}
			if tc.errContains != "" {
				found := false
				for _, e := range r.errors {
					if strings.Contains(e.Error(), tc.errContains) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("expected an error containing %q, got %v", tc.errContains, r.errors)
				}
			}
		})
	}
}

func TestValidatePostgresTLSConfig(t *testing.T) {
	tests := []struct {
		name        string
		sslMode     string
		wantErrors  int
		errContains string
	}{
		{
			name:       "empty is allowed and leaves the driver default in place",
			sslMode:    "",
			wantErrors: 0,
		},
		{
			name:       "whitespace-only is treated as unset",
			sslMode:    "   ",
			wantErrors: 0,
		},
		{
			name:       "require accepted",
			sslMode:    "require",
			wantErrors: 0,
		},
		{
			name:       "disable accepted",
			sslMode:    "disable",
			wantErrors: 0,
		},
		{
			name:       "verify-full accepted",
			sslMode:    "verify-full",
			wantErrors: 0,
		},
		{
			name:        "typo rejected",
			sslMode:     "requrie",
			wantErrors:  1,
			errContains: "DB_SSL_MODE",
		},
		{
			name:        "uppercase rejected because libpq is case sensitive",
			sslMode:     "REQUIRE",
			wantErrors:  1,
			errContains: "is not a valid PostgreSQL sslmode",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{DBServer: DBServer{SSLMode: tc.sslMode}}
			r := &configReader{}
			validatePostgresTLSConfig(cfg, r)

			if len(r.errors) != tc.wantErrors {
				t.Fatalf("expected %d errors, got %d: %v", tc.wantErrors, len(r.errors), r.errors)
			}
			if tc.errContains != "" {
				found := false
				for _, e := range r.errors {
					if strings.Contains(e.Error(), tc.errContains) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("expected an error containing %q, got %v", tc.errContains, r.errors)
				}
			}
		})
	}
}

func TestValidateAuditConfig(t *testing.T) {
	valid := AuditConfig{Enabled: true, BufferSize: 4096, BatchSize: 200, FlushIntervalMs: 1000}

	tests := []struct {
		name        string
		mutate      func(*AuditConfig)
		wantErrors  int
		errContains string
	}{
		{
			name:       "defaults are valid",
			mutate:     func(*AuditConfig) {},
			wantErrors: 0,
		},
		{
			name:        "zero buffer size is rejected rather than defaulted",
			mutate:      func(c *AuditConfig) { c.BufferSize = 0 },
			wantErrors:  1,
			errContains: "AUDIT_BUFFER_SIZE",
		},
		{
			name:        "negative flush interval is rejected",
			mutate:      func(c *AuditConfig) { c.FlushIntervalMs = -1 },
			wantErrors:  1,
			errContains: "AUDIT_FLUSH_INTERVAL_MS",
		},
		{
			// A batch that cannot fill would make every flush wait for the
			// timer, silently disabling the batching the values describe.
			name:        "batch larger than the buffer is rejected",
			mutate:      func(c *AuditConfig) { c.BatchSize = 8192 },
			wantErrors:  1,
			errContains: "must not exceed",
		},
		{
			name:       "each malformed value is reported separately",
			mutate:     func(c *AuditConfig) { c.BufferSize = 0; c.BatchSize = 0; c.FlushIntervalMs = 0 },
			wantErrors: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid
			tt.mutate(&cfg)

			errs := validateAuditConfig(cfg)
			if len(errs) != tt.wantErrors {
				t.Fatalf("got %d errors %v, want %d", len(errs), errs, tt.wantErrors)
			}
			if tt.errContains != "" && !strings.Contains(errs[0].Error(), tt.errContains) {
				t.Errorf("error %q does not mention %q", errs[0], tt.errContains)
			}
		})
	}
}

// TestValidateGrowthAnalyticsConfig covers the deliberate asymmetry of this
// validator: it never contributes a config-load error, because telemetry is
// non-essential and must not stop the service from starting. A bad value
// disables tracking (the collector URL is cleared, which is what makes Track
// no-op) and the process carries on.
func TestValidateGrowthAnalyticsConfig(t *testing.T) {
	const vhost = "moesif-collector.example.internal"

	tests := []struct {
		name        string
		baseURL     string
		hostHeader  string
		appID       string
		wantBaseURL string // "" means tracking ends up disabled
	}{
		{
			name:        "both empty is the normal disabled state",
			wantBaseURL: "",
		},
		{
			name:        "in-cluster URL is kept",
			baseURL:     "http://" + vhost + ":8080/moesif-collector",
			wantBaseURL: "http://" + vhost + ":8080/moesif-collector",
		},
		{
			name:        "local-dev port-forward URL with host header is kept",
			baseURL:     "http://localhost:18080/moesif-collector",
			hostHeader:  vhost,
			wantBaseURL: "http://localhost:18080/moesif-collector",
		},
		{
			name:        "host header without a base URL disables tracking",
			hostHeader:  vhost,
			wantBaseURL: "",
		},
		{
			name:        "non-http(s) scheme disables tracking",
			baseURL:     "ftp://collector.example.com",
			wantBaseURL: "",
		},
		{
			name:        "missing host disables tracking",
			baseURL:     "https://",
			wantBaseURL: "",
		},
		{
			name:        "unparseable URL disables tracking",
			baseURL:     "http://[::1",
			wantBaseURL: "",
		},
		{
			name:        "application ID without a URL defaults to the Moesif API",
			appID:       "app-id",
			wantBaseURL: "https://api.moesif.net",
		},
		{
			name:        "application ID with a customer https proxy is kept",
			baseURL:     "https://moesif-proxy.example.com",
			appID:       "app-id",
			wantBaseURL: "https://moesif-proxy.example.com",
		},
		{
			name:        "application ID over plain http to a remote host disables tracking",
			baseURL:     "http://moesif-proxy.example.com",
			appID:       "app-id",
			wantBaseURL: "",
		},
		{
			name:        "application ID over plain http to localhost is kept",
			baseURL:     "http://localhost:9090",
			appID:       "app-id",
			wantBaseURL: "http://localhost:9090",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{GrowthAnalytics: GrowthAnalyticsConfig{
				MoesifCollectorBaseURL:    tc.baseURL,
				MoesifCollectorHostHeader: tc.hostHeader,
				MoesifApplicationID:       tc.appID,
			}}

			validateGrowthAnalyticsConfig(cfg, &configReader{})

			if got := cfg.GrowthAnalytics.MoesifCollectorBaseURL; got != tc.wantBaseURL {
				t.Errorf("MoesifCollectorBaseURL = %q, want %q", got, tc.wantBaseURL)
			}
		})
	}
}

// TestValidateGrowthAnalyticsConfig_NeverFailsConfigLoad is the guarantee the
// rest of the service depends on: no MOESIF_* value, however malformed, may
// stop acp from starting.
func TestValidateGrowthAnalyticsConfig_NeverFailsConfigLoad(t *testing.T) {
	for _, bad := range []struct{ baseURL, hostHeader string }{
		{baseURL: "ftp://collector.example.com"},
		{baseURL: "https://"},
		{baseURL: "http://[::1"},
		{baseURL: "not-a-url"},
		{hostHeader: "some-vhost"},
	} {
		cfg := &Config{GrowthAnalytics: GrowthAnalyticsConfig{
			MoesifCollectorBaseURL:    bad.baseURL,
			MoesifCollectorHostHeader: bad.hostHeader,
		}}
		r := &configReader{}

		validateGrowthAnalyticsConfig(cfg, r)

		if len(r.errors) != 0 {
			t.Errorf("baseURL=%q hostHeader=%q produced config errors %v, want none — "+
				"telemetry misconfiguration must not stop the service", bad.baseURL, bad.hostHeader, r.errors)
		}
		if cfg.GrowthAnalytics.MoesifCollectorBaseURL != "" {
			t.Errorf("baseURL=%q hostHeader=%q left the collector URL set, want tracking disabled",
				bad.baseURL, bad.hostHeader)
		}
	}
}

// TestLogGrowthAnalyticsState covers the startup line that makes the on/off
// state visible. Tracking being off produces no events and no logs at
// runtime, so this is the only thing that distinguishes "disabled" from
// "broken" without reading the pod's environment.
func TestLogGrowthAnalyticsState(t *testing.T) {
	tests := []struct {
		name          string
		ga            GrowthAnalyticsConfig
		alreadyWarned bool
		wantLevel     slog.Level
		wantContains  string
	}{
		{
			name:         "enabled reports the collector and environment",
			ga:           GrowthAnalyticsConfig{Enabled: true, MoesifCollectorBaseURL: "http://collector:8080/moesif-collector", Environment: "development", DeploymentModel: "saas"},
			wantLevel:    slog.LevelInfo,
			wantContains: "tracking enabled",
		},
		{
			name:         "no collector URL names that reason",
			ga:           GrowthAnalyticsConfig{Enabled: true},
			wantLevel:    slog.LevelInfo,
			wantContains: "neither MOESIF_APPLICATION_ID nor MOESIF_COLLECTOR_BASE_URL is set",
		},
		{
			name:         "kill switch names that reason instead",
			ga:           GrowthAnalyticsConfig{Enabled: false, MoesifCollectorBaseURL: "http://collector:8080/moesif-collector"},
			wantLevel:    slog.LevelInfo,
			wantContains: "MOESIF_ENABLED is false",
		},
		{
			name:          "stays quiet when a WARN already explained why",
			ga:            GrowthAnalyticsConfig{Enabled: true},
			alreadyWarned: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			orig := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(orig) })

			logGrowthAnalyticsState(tc.ga, tc.alreadyWarned)

			got := buf.String()
			if tc.wantContains == "" {
				if got != "" {
					t.Errorf("expected no log output, got %q", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantContains) {
				t.Errorf("log %q does not contain %q", got, tc.wantContains)
			}
			if !strings.Contains(got, tc.wantLevel.String()) {
				t.Errorf("log %q is not at level %s", got, tc.wantLevel)
			}
		})
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost":          true,
		"LOCALHOST":          true,
		"127.0.0.1":          true,
		"127.5.5.5":          true,
		"::1":                true,
		"localhost.evil.com": false,
		"127.0.0.1.nip.io":   false,
		"10.0.0.1":           false,
		"":                   false,
	} {
		if got := isLoopbackHost(host); got != want {
			t.Errorf("isLoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}

// TestLoadEnvs_MoesifApplicationID: the ID is read from the environment,
// trimmed, and on its own points tracking at Moesif's API. A whitespace-only
// value must not switch on Application ID mode with a blank credential.
func TestLoadEnvs_MoesifApplicationID(t *testing.T) {
	for k, v := range map[string]string{
		"DB_HOST":        "localhost",
		"DB_USER":        "unit",
		"DB_PASSWORD":    "unit",
		"DB_NAME":        "unit",
		"MOESIF_ENABLED": "true",
	} {
		t.Setenv(k, v)
	}
	t.Setenv("MOESIF_COLLECTOR_BASE_URL", "")

	t.Run("trimmed and defaults the URL", func(t *testing.T) {
		t.Setenv("MOESIF_APPLICATION_ID", "  app-id \n")
		loadEnvs()
		if got := config.GrowthAnalytics.MoesifApplicationID; got != "app-id" {
			t.Errorf("MoesifApplicationID = %q, want %q", got, "app-id")
		}
		if got := config.GrowthAnalytics.MoesifCollectorBaseURL; got != "https://api.moesif.net" {
			t.Errorf("MoesifCollectorBaseURL = %q, want https://api.moesif.net", got)
		}
	})

	t.Run("whitespace-only is unset", func(t *testing.T) {
		t.Setenv("MOESIF_APPLICATION_ID", "   ")
		loadEnvs()
		if got := config.GrowthAnalytics.MoesifApplicationID; got != "" {
			t.Errorf("MoesifApplicationID = %q, want empty", got)
		}
		if got := config.GrowthAnalytics.MoesifCollectorBaseURL; got != "" {
			t.Errorf("MoesifCollectorBaseURL = %q, want empty (tracking off)", got)
		}
	})
}

func TestGrowthAnalyticsAuthMode(t *testing.T) {
	if got := growthAnalyticsAuthMode(GrowthAnalyticsConfig{MoesifApplicationID: "secret"}); got != "moesif-application-id" {
		t.Errorf("with ID = %q, want moesif-application-id", got)
	}
	if got := growthAnalyticsAuthMode(GrowthAnalyticsConfig{}); got != "caller-jwt" {
		t.Errorf("without ID = %q, want caller-jwt", got)
	}
}

func TestRequirePositiveReportsEachNonPositiveField(t *testing.T) {
	r := &configReader{}
	requirePositive(r, positiveField{"A", 1}, positiveField{"B", 0}, positiveField{"C", -2})

	want := []string{"B must be greater than 0, got 0", "C must be greater than 0, got -2"}
	if len(r.errors) != len(want) {
		t.Fatalf("got %v, want %v", r.errors, want)
	}
	for i, msg := range want {
		if r.errors[i].Error() != msg {
			t.Errorf("error %d = %q, want %q", i, r.errors[i], msg)
		}
	}
}

func TestValidateDatabaseConfig(t *testing.T) {
	tests := []struct {
		name       string
		cfg        DatabaseConfig
		wantErrors int
	}{
		{name: "postgres", cfg: DatabaseConfig{Driver: DBDriverPostgres}},
		{name: "sqlite with a path", cfg: DatabaseConfig{Driver: DBDriverSQLite, SQLitePath: "data/acp.db"}},
		{name: "sqlite without a path", cfg: DatabaseConfig{Driver: DBDriverSQLite}, wantErrors: 1},
		{name: "unknown driver", cfg: DatabaseConfig{Driver: "mysql"}, wantErrors: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &configReader{}
			validateDatabaseConfig(&Config{Database: tc.cfg}, r)
			if len(r.errors) != tc.wantErrors {
				t.Fatalf("got errors %v, want %d", r.errors, tc.wantErrors)
			}
		})
	}
}

func TestLoadEnvs_DatabaseDriver(t *testing.T) {
	setEnv := func(t *testing.T, vars map[string]string) {
		t.Helper()
		for k, v := range vars {
			t.Setenv(k, v)
		}
	}
	thunderEnv := map[string]string{
		"THUNDER_BASE_URL":      "https://idp.example.com",
		"THUNDER_CLIENT_ID":     "system-client",
		"THUNDER_CLIENT_SECRET": "system-secret",
	}

	t.Run("defaults to postgres", func(t *testing.T) {
		setEnv(t, thunderEnv)
		setEnv(t, map[string]string{"DB_HOST": "localhost", "DB_USER": "unit", "DB_PASSWORD": "unit", "DB_NAME": "unit"})
		t.Setenv("DB_DRIVER", "")
		loadEnvs()
		if config.Database.Driver != DBDriverPostgres {
			t.Errorf("driver = %q, want %q", config.Database.Driver, DBDriverPostgres)
		}
	})

	t.Run("sqlite needs no server settings", func(t *testing.T) {
		setEnv(t, thunderEnv)
		setEnv(t, map[string]string{"DB_HOST": "", "DB_USER": "", "DB_PASSWORD": "", "DB_NAME": ""})
		t.Setenv("DB_DRIVER", " SQLite ")
		t.Setenv("DB_PATH", "/var/lib/acp/acp.db")
		loadEnvs()
		if config.Database.Driver != DBDriverSQLite {
			t.Errorf("driver = %q, want %q", config.Database.Driver, DBDriverSQLite)
		}
		if config.Database.SQLitePath != "/var/lib/acp/acp.db" {
			t.Errorf("path = %q", config.Database.SQLitePath)
		}
	})
}

// TestFileModeAdvertisesNoAuthorizationServer pins the discovery half of file
// mode. The protected-resource metadata is what amctl and MCP clients read to
// decide where to sign in, and in file mode this service issues the tokens it
// accepts — there is nowhere to send them. Advertising an identity provider
// anyway sends them through a sign-in whose token is then refused, and the 401
// names none of that.
func TestFileModeAdvertisesNoAuthorizationServer(t *testing.T) {
	base := map[string]string{
		"DB_HOST": "localhost", "DB_USER": "unit", "DB_PASSWORD": "unit", "DB_NAME": "unit",
		"OAUTH_AUTHORIZATION_SERVERS": "https://idp.example.com",
	}
	setBase := func(t *testing.T) {
		t.Helper()
		for k, v := range base {
			t.Setenv(k, v)
		}
	}

	captureLogs := func(t *testing.T) *bytes.Buffer {
		t.Helper()
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		t.Cleanup(func() { slog.SetDefault(orig) })
		return &buf
	}

	t.Run("file mode drops it and says so", func(t *testing.T) {
		setBase(t)
		t.Setenv("AUTH_MODE", "file")
		t.Setenv("FILE_AUTH_USERS_PATH", "/etc/acp/users.yaml")
		logs := captureLogs(t)
		loadEnvs()
		if got := GetConfig().OAuthAuthorizationServers; len(got) != 0 {
			t.Errorf("file mode advertises %v, want none: a client following it gets a token this service refuses", got)
		}
		if !strings.Contains(logs.String(), "OAUTH_AUTHORIZATION_SERVERS is ignored") {
			t.Errorf("no warning that the set value is ignored; logs:\n%s", logs)
		}
	})

	t.Run("file mode without it set stays quiet", func(t *testing.T) {
		setBase(t)
		t.Setenv("OAUTH_AUTHORIZATION_SERVERS", "")
		t.Setenv("AUTH_MODE", "file")
		t.Setenv("FILE_AUTH_USERS_PATH", "/etc/acp/users.yaml")
		logs := captureLogs(t)
		loadEnvs()
		if strings.Contains(logs.String(), "OAUTH_AUTHORIZATION_SERVERS is ignored") {
			t.Errorf("warned about a value the operator did not set; logs:\n%s", logs)
		}
	})

	t.Run("idp mode keeps it", func(t *testing.T) {
		setBase(t)
		t.Setenv("AUTH_MODE", "idp")
		loadEnvs()
		got := GetConfig().OAuthAuthorizationServers
		if len(got) != 1 || got[0] != "https://idp.example.com" {
			t.Errorf("idp mode advertises %v, want the configured server", got)
		}
	})
}

// The settings load once before the configuration file is read (init), and again once it is.
// Only the second load's warnings describe the configuration, so only it logs them.
func TestEarlyLoadKeepsWarningsBack(t *testing.T) {
	t.Setenv("AUTH_MODE", "idp")
	t.Setenv("IDP_ISSUER", "")
	t.Setenv("THUNDER_BASE_URL", "")
	t.Setenv("KEY_MANAGER_JWKS_URL", "")
	// Set alone, the host header is a growth-analytics misconfiguration, which warns too.
	t.Setenv("MOESIF_COLLECTOR_HOST_HEADER", "collector.example")
	t.Setenv("MOESIF_COLLECTOR_BASE_URL", "")
	t.Setenv("MOESIF_APPLICATION_ID", "")
	var logs bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(orig) })
	warnings := []string{"AUTH_MODE is idp but none of IDP_ISSUER", "MOESIF_COLLECTOR_HOST_HEADER is set"}

	earlyLoad = true
	loadSettings(false)
	earlyLoad = false
	if logs.Len() > 0 {
		t.Fatalf("the early load logged about a configuration not read yet; logs:\n%s", logs.String())
	}

	loadSettings(false)
	for _, w := range warnings {
		if !strings.Contains(logs.String(), w) {
			t.Errorf("the load that reads the configuration did not warn %q; logs:\n%s", w, logs.String())
		}
	}
}
