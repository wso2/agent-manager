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

package db

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/microsoft/go-mssqldb/msdsn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/config"
)

func basePostgresConfig() config.DBServer {
	return config.DBServer{
		Host:     "db.example.com",
		Port:     5432,
		User:     "agentmanager",
		Password: "s3cr#t/pass",
		DBName:   "agentmanager",
	}
}

func TestMakeConnString(t *testing.T) {
	tests := []struct {
		name        string
		sslMode     string
		sslRootCert string
		want        string
	}{
		{
			name: "no TLS settings keeps the pre-existing DSN with no query string",
			want: "postgres://agentmanager:s3cr%23t%2Fpass@db.example.com:5432/agentmanager",
		},
		{
			name:    "sslmode is appended when set",
			sslMode: "require",
			want:    "postgres://agentmanager:s3cr%23t%2Fpass@db.example.com:5432/agentmanager?sslmode=require",
		},
		{
			name:        "sslrootcert is appended alongside the mode",
			sslMode:     "verify-full",
			sslRootCert: "/etc/amp/db-ca/ca.crt",
			want:        "postgres://agentmanager:s3cr%23t%2Fpass@db.example.com:5432/agentmanager?sslmode=verify-full&sslrootcert=%2Fetc%2Famp%2Fdb-ca%2Fca.crt",
		},
		{
			name:        "sslrootcert alone is appended",
			sslRootCert: "system",
			want:        "postgres://agentmanager:s3cr%23t%2Fpass@db.example.com:5432/agentmanager?sslrootcert=system",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := basePostgresConfig()
			cfg.SSLMode = tc.sslMode
			cfg.SSLRootCert = tc.sslRootCert

			if got := makeConnString(cfg); got != tc.want {
				t.Errorf("makeConnString() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestMakeConnStringIsParsedByDriver guards the contract that matters in
// production: whatever makeConnString emits must survive the pgx parser with the
// requested TLS mode intact. It also pins the fallback semantics that make the
// empty default safe — "prefer" keeps a plaintext fallback, "require" does not.
func TestMakeConnStringIsParsedByDriver(t *testing.T) {
	tests := []struct {
		name          string
		sslMode       string
		wantTLS       bool
		wantFallbacks int
	}{
		{
			name:          "empty mode yields the libpq prefer default with a plaintext fallback",
			sslMode:       "",
			wantTLS:       true,
			wantFallbacks: 1,
		},
		{
			name:          "require yields TLS with no plaintext fallback",
			sslMode:       "require",
			wantTLS:       true,
			wantFallbacks: 0,
		},
		{
			name:          "disable yields no TLS",
			sslMode:       "disable",
			wantTLS:       false,
			wantFallbacks: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// PGSSLMODE in the ambient environment would override the empty case.
			t.Setenv("PGSSLMODE", "")

			cfg := basePostgresConfig()
			cfg.SSLMode = tc.sslMode

			parsed, err := pgx.ParseConfig(makeConnString(cfg))
			if err != nil {
				t.Fatalf("pgx.ParseConfig() returned an unexpected error: %v", err)
			}
			if gotTLS := parsed.TLSConfig != nil; gotTLS != tc.wantTLS {
				t.Errorf("TLSConfig set = %t, want %t", gotTLS, tc.wantTLS)
			}
			if got := len(parsed.Fallbacks); got != tc.wantFallbacks {
				t.Errorf("len(Fallbacks) = %d, want %d", got, tc.wantFallbacks)
			}
		})
	}
}

// The URL is read back by go-mssqldb's own parser, so special characters in the password and every TLS mode land in
// the settings the driver uses.
func TestMakeSQLServerConnString(t *testing.T) {
	tests := []struct {
		sslMode, sslRootCert string
		encryption           msdsn.Encryption
		skipVerify           bool
	}{
		{encryption: msdsn.EncryptionOff},
		{sslMode: "disable", encryption: msdsn.EncryptionDisabled},
		{sslMode: "require", encryption: msdsn.EncryptionRequired, skipVerify: true},
		{sslMode: "verify-full", encryption: msdsn.EncryptionRequired},
		{sslMode: "strict", encryption: msdsn.EncryptionStrict},
	}
	for _, tc := range tests {
		t.Run(tc.sslMode, func(t *testing.T) {
			got, err := msdsn.Parse(makeSQLServerConnString(config.DBServer{
				Host: "db", Port: 1433, User: "u", Password: "p@ss;w=/?#", DBName: "amp", SSLMode: tc.sslMode,
			}))
			require.NoError(t, err)
			assert.Equal(t, "db", got.Host)
			assert.Equal(t, uint64(1433), got.Port)
			assert.Equal(t, "amp", got.Database)
			assert.Equal(t, "u", got.User)
			assert.Equal(t, "p@ss;w=/?#", got.Password)
			assert.Equal(t, tc.encryption, got.Encryption)
			if tc.encryption == msdsn.EncryptionRequired {
				require.NotNil(t, got.TLSConfig)
				assert.Equal(t, tc.skipVerify, got.TLSConfig.InsecureSkipVerify)
			}
		})
	}
	// An IPv6 host, bare or in brackets, reaches that host on the port.
	for _, host := range []string{"::1", "[::1]"} {
		got, err := msdsn.Parse(makeSQLServerConnString(config.DBServer{Host: host, Port: 1433, DBName: "amp"}))
		require.NoError(t, err, host)
		assert.Equal(t, "::1", got.Host, host)
		assert.Equal(t, uint64(1433), got.Port, host)
	}
	dsn := makeSQLServerConnString(config.DBServer{Host: "db", Port: 1433, DBName: "amp", SSLMode: "verify-full", SSLRootCert: "/ca.pem"})
	assert.Contains(t, dsn, "certificate=%2Fca.pem")
}

func TestNowFuncTruncatesToMicroseconds(t *testing.T) {
	g, err := Open(config.DatabaseConfig{Driver: config.DBDriverSQLite, SQLitePath: filepath.Join(t.TempDir(), "amp.db")}, config.DBServer{})
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if ns := g.NowFunc().Nanosecond(); ns%1000 != 0 {
			t.Fatalf("NowFunc kept nanoseconds: %d", ns)
		}
	}
}

// Every table's widest insert must fit SQL Server's 2,100 parameters a statement at the batch size Open sets.
func TestSQLServerBatchFitsParameterLimit(t *testing.T) {
	type doc struct {
		Tables []struct {
			Name    string `yaml:"name"`
			Columns []any  `yaml:"columns"`
		} `yaml:"tables"`
	}
	files, err := filepath.Glob(filepath.Join("..", "db_migrations", "schema", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	modules, err := filepath.Glob(filepath.Join("..", "modules", "*", "schema", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	widest, table := 0, ""
	for _, f := range append(files, modules...) {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var d doc
		if err := yaml.Unmarshal(body, &d); err != nil {
			t.Fatal(f, err)
		}
		for _, tbl := range d.Tables {
			if len(tbl.Columns) > widest {
				widest, table = len(tbl.Columns), tbl.Name
			}
		}
	}
	if widest == 0 {
		t.Fatal("no tables found")
	}
	if n := sqlServerCreateBatchSize * widest; n > 2000 {
		t.Errorf("a batch of %d rows of %s (%d columns) is %d parameters, over 2000", sqlServerCreateBatchSize, table, widest, n)
	}
}
