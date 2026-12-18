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

package planedb

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// open opens the SQLite database at file, with its tables.
func open(t *testing.T, file string) *gorm.DB {
	t.Helper()
	db, err := Open(context.Background(), Config{File: file}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { Close(db) })
	return db
}

// TestOpenMakesTheTablesOnce: a first start makes the SQLite file, its folder and every table; a second applies nothing.
func TestOpenMakesTheTablesOnce(t *testing.T) {
	file := filepath.Join(t.TempDir(), "data", "observability.db")
	db := open(t, file)
	var tables []string
	require.NoError(t, db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' AND name LIKE 'mod_observability_%' ORDER BY name").Scan(&tables).Error)
	all, err := files(SQLite)
	require.NoError(t, err)
	require.NotEmpty(t, all)
	made := 0
	for _, m := range all {
		for _, stmt := range m.statements {
			if strings.HasPrefix(stmt, "CREATE TABLE") {
				made++
			}
		}
	}
	assert.Len(t, tables, made, "every table of every migration")
	assert.Contains(t, tables, "mod_observability_copy_monitors")
	var seq []int64
	require.NoError(t, db.Raw("SELECT seq FROM mod_observability_copy_state WHERE part = 'settings'").Scan(&seq).Error)
	assert.Equal(t, []int64{0}, seq, "the copy's lock row is seeded")

	applied, err := Migrate(context.Background(), db)
	require.NoError(t, err)
	assert.Zero(t, applied, "a second start applies nothing")
	again := open(t, file)
	var recorded int64
	require.NoError(t, again.Table(migrationsTable).Where("component = ?", component).Count(&recorded).Error)
	assert.Equal(t, int64(len(all)), recorded)
}

// TestCopiesStartingTogetherMigrateOnce: several observability-controller copies opening one new database all start.
func TestCopiesStartingTogetherMigrateOnce(t *testing.T) {
	file := filepath.Join(t.TempDir(), "observability.db")
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() {
			db, err := Open(context.Background(), Config{File: file}, slog.New(slog.DiscardHandler))
			if err == nil {
				Close(db)
			}
			errs[i] = err
		})
	}
	wg.Wait()
	for _, err := range errs {
		assert.NoError(t, err)
	}
}

// TestMigrateRefusesADatabaseThatIsNotItsOwn: Agent Manager's database, a migration changed after it was applied and
// a database newer than this build each stop the start.
func TestMigrateRefusesADatabaseThatIsNotItsOwn(t *testing.T) {
	ctx := context.Background()
	record := "INSERT INTO " + migrationsTable + " (component, version, checksum, applied_at) VALUES (?, ?, 'x', CURRENT_TIMESTAMP)"
	for name, tc := range map[string]struct {
		change string
		args   []any
		want   string
	}{
		"Agent Manager's": {record, []any{coreComponent, "001_baseline"}, "a database of its own"},
		"newer":           {record, []any{component, "999_later"}, "newer than this build"},
		"changed":         {"UPDATE " + migrationsTable + " SET checksum = 'x' WHERE component = ?", []any{component}, "changed after it was applied"},
	} {
		db := open(t, filepath.Join(t.TempDir(), "observability.db"))
		require.NoError(t, db.Exec(tc.change, tc.args...).Error, name)
		_, err := Migrate(ctx, db)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), tc.want, name)
	}
}

// TestConfigNamesOneDatabase: no URL means the SQLite file; a PostgreSQL URL carries no login, and in its query only
// TLS, timeout and application name settings. No error holds the password.
func TestConfigNamesOneDatabase(t *testing.T) {
	password := "database-password-" + t.Name()
	assert.Equal(t, SQLite, Config{File: "/amp/data/observability.db"}.Driver())
	assert.Equal(t, Postgres, Config{URL: "postgres://db:5432/plane"}.Driver())
	dsn, err := Config{URL: "postgres://db:5432/plane?sslmode=verify-full", User: "plane", Password: password}.dsn()
	require.NoError(t, err)
	assert.Equal(t, "postgres://plane:"+password+"@db:5432/plane?sslmode=verify-full", dsn)
	dsn, err = Config{URL: "postgres://db:5432/plane?sslmode=verify-full&sslrootcert=/x", User: "plane", Password: password}.dsn()
	require.NoError(t, err)
	assert.Equal(t, "postgres://plane:"+password+"@db:5432/plane?sslmode=verify-full&sslrootcert=/x", dsn)
	for _, query := range []string{"password=" + password, "user=admin", "host=elsewhere", "passfile=/x", "service=other", "sslmode=require&options=-csearch_path%3Dcore"} {
		_, err := Config{URL: "postgres://db:5432/plane?" + query, User: "plane", Password: password}.dsn()
		require.Error(t, err, query)
		assert.Contains(t, err.Error(), "sslmode, sslrootcert, sslcert, sslkey, connect_timeout, application_name", query)
		assert.NotContains(t, err.Error(), password, query)
	}
	for name, c := range map[string]Config{
		"no file":         {},
		"a login in URL":  {URL: "postgres://plane:" + password + "@db:5432/plane", User: "plane", Password: password},
		"no database":     {URL: "postgres://db:5432", User: "plane", Password: password},
		"another scheme":  {URL: "mysql://db:3306/plane", User: "plane", Password: password},
		"no user":         {URL: "postgres://db:5432/plane", Password: password},
		"not a URL":       {URL: "://", User: "plane", Password: password},
		"nothing listens": {URL: "postgres://127.0.0.1:1/plane?sslmode=disable&connect_timeout=1", User: "plane", Password: password},
	} {
		_, err := Open(context.Background(), c, slog.New(slog.DiscardHandler))
		require.Error(t, err, name)
		assert.NotContains(t, err.Error(), password, name)
	}
}
