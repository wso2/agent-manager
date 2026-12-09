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

package modhost_test

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	dbmigrations "github.com/wso2/agent-manager/agent-manager-service/db_migrations"
	"github.com/wso2/agent-manager/agent-manager-service/db_migrations/schema"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// testModule is a module that exists only in these tests.
type testModule struct {
	manifest   modkit.Manifest
	migrations fs.FS
	start      func(rt modkit.Runtime) error
}

func (m *testModule) Manifest() modkit.Manifest { return m.manifest }
func (m *testModule) Migrations() fs.FS         { return m.migrations }
func (m *testModule) UI() fs.FS                 { return nil }
func (m *testModule) DeleteHooks(modkit.Hooks)  {}

func (m *testModule) Start(_ context.Context, rt modkit.Runtime) error {
	if m.start != nil {
		return m.start(rt)
	}
	return nil
}

func manifest(name string) modkit.Manifest {
	return modkit.Manifest{Name: name, Version: "1.0.0", CoreAPI: modkit.CoreAPIVersion}
}

// rendered renders module schema files with the same generator `make schema` uses.
func rendered(t *testing.T, module string, files map[string]string) fs.FS {
	t.Helper()
	var in []schema.ModuleFile
	for name, body := range files {
		in = append(in, schema.ModuleFile{Path: "modules/test/schema/" + name, Data: []byte(body)})
	}
	migrations, err := schema.RenderModule(module, in)
	require.NoError(t, err)
	out := fstest.MapFS{}
	for _, m := range migrations {
		for dialect, sql := range m.SQL {
			out[dialect+"/"+m.Version+".sql"] = &fstest.MapFile{Data: []byte(sql)}
		}
	}
	return out
}

// rawSQL is a hand-written migration, the same on every database.
func rawSQL(files map[string]string) fs.FS {
	out := fstest.MapFS{}
	for name, body := range files {
		for _, d := range schema.Dialects {
			out[d+"/"+name] = &fstest.MapFile{Data: []byte(body)}
		}
	}
	return out
}

type database struct {
	driver string
	open   func(t *testing.T) *gorm.DB
}

// postgresDatabase is set by the integration tier, which runs the lifecycle on
// PostgreSQL too when the test environment points at one.
var postgresDatabase func(t *testing.T) (database, bool)

// databases are the databases the lifecycle runs on: SQLite always, and
// PostgreSQL in the integration tier.
func databases(t *testing.T) []database {
	dsn := "file:" + filepath.Join(sqliteDir(t), "amp.db") +
		"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate&_time_format=sqlite"
	out := []database{{driver: "sqlite", open: func(t *testing.T) *gorm.DB {
		g, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
		require.NoError(t, err)
		// Close before sqliteDir's cleanup: an open connection keeps
		// the WAL and shared-memory files, so removing the directory fails.
		sqlDB, err := g.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = sqlDB.Close() })
		return g
	}}}
	if postgresDatabase != nil {
		if d, ok := postgresDatabase(t); ok {
			out = append(out, d)
		}
	}
	return out
}

// sqliteDir is a directory for a test's SQLite file. Not t.TempDir, which fails the test when the
// directory cannot be removed: a host's workers stop asynchronously once the test's context is
// cancelled, and one still writing the WAL file as the test ends makes that removal fail.
func sqliteDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "modhost-test-")
	require.NoError(t, err)
	t.Cleanup(func() {
		var err error
		for range 50 {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Errorf("remove SQLite test directory %s: %v", dir, err)
	})
	return dir
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// migrate applies the core's and mods' migrations to g, as `amp serve` does
// on SQLite.
func migrate(t *testing.T, ctx context.Context, g *gorm.DB, driver string, mods []modkit.Module) {
	t.Helper()
	require.NoError(t, dbmigrations.MigrateBaseline(g, driver))
	_, err := modhost.NewWith(g, driver, quiet, mods).Migrate(ctx)
	require.NoError(t, err)
}

// replica opens its own connection, migrates and creates a host for mods,
// which the test boots (boot) once it has attached what it needs.
func replica(t *testing.T, ctx context.Context, d database, mods []modkit.Module) (*modhost.Host, *gorm.DB) {
	t.Helper()
	g := d.open(t)
	migrate(t, ctx, g, d.driver, mods)
	return modhost.NewWith(g, d.driver, quiet, mods), g
}

// boot boots h with the modules in on, for as long as the test runs.
func boot(t *testing.T, h *modhost.Host, on ...string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	require.NoError(t, h.Boot(ctx, on))
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func count(t *testing.T, g *gorm.DB, query string, args ...any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, g.Raw(query, args...).Scan(&n).Error)
	return n
}

func TestFailingMigrationAppliesNothing(t *testing.T) {
	for _, d := range databases(t) {
		t.Run(d.driver, func(t *testing.T) {
			ctx := context.Background()
			g := d.open(t)
			require.NoError(t, dbmigrations.MigrateBaseline(g, d.driver))
			broken := &testModule{
				manifest: manifest("t-broken"),
				migrations: rawSQL(map[string]string{
					"001_ok.sql":   "CREATE TABLE mod_t_broken_ok (id INTEGER PRIMARY KEY);\n",
					"002_oops.sql": "CREATE TABLE mod_t_broken_oops (id INTEGER REFERENCES mod_t_broken_nowhere (id));\nINSERT INTO mod_t_broken_oops (id) VALUES ('x', 'y');\n",
				}),
			}
			h := modhost.NewWith(g, d.driver, quiet, []modkit.Module{broken})
			_, err := h.Migrate(ctx)
			require.Error(t, err)
			assert.False(t, g.Migrator().HasTable("mod_t_broken_ok"), "a module whose migration failed must leave nothing behind")
			assert.EqualValues(t, 0, count(t, g, `SELECT count(*) FROM module_migrations WHERE module = 't-broken'`))
			// A binary whose modules are not migrated refuses to serve.
			err = h.Boot(ctx, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), dbmigrations.SchemaHint(d.driver))
		})
	}
}

func TestUpgradeOnMigrate(t *testing.T) {
	for _, d := range databases(t) {
		t.Run(d.driver, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			v1 := map[string]string{"001_notes.sql": "CREATE TABLE mod_t_upgrade_notes (body VARCHAR(32));\nINSERT INTO mod_t_upgrade_notes (body) VALUES ('kept');\n"}
			upgrade := &testModule{manifest: manifest("t-upgrade"), migrations: rawSQL(v1)}
			_, g := replica(t, ctx, d, []modkit.Module{upgrade})

			// The next release: same module, one more migration.
			v2 := map[string]string{
				"001_notes.sql":  v1["001_notes.sql"],
				"002_author.sql": "ALTER TABLE mod_t_upgrade_notes ADD COLUMN author VARCHAR(32) NOT NULL DEFAULT 'unknown';\n",
			}
			next := &testModule{manifest: manifest("t-upgrade"), migrations: rawSQL(v2)}
			next.manifest.Version = "1.1.0"
			stale := modhost.NewWith(g, d.driver, quiet, []modkit.Module{next})
			err := stale.Boot(ctx, []string{"t-upgrade"})
			require.Error(t, err, "a binary must not serve before its module migrations ran")
			assert.Contains(t, err.Error(), "t-upgrade: 1")

			res, err := stale.Migrate(ctx)
			require.NoError(t, err)
			assert.Equal(t, []modhost.MigrationResult{{Module: "t-upgrade", Applied: 1, Total: 2}}, res)
			require.NoError(t, modhost.NewWith(g, d.driver, quiet, []modkit.Module{next}).Boot(ctx, []string{"t-upgrade"}))
			var author string
			require.NoError(t, g.Raw(`SELECT author FROM mod_t_upgrade_notes WHERE body = 'kept'`).Scan(&author).Error)
			assert.Equal(t, "unknown", author)

			// Editing an applied migration is refused.
			edited := &testModule{manifest: next.manifest, migrations: rawSQL(map[string]string{
				"001_notes.sql":  "CREATE TABLE mod_t_upgrade_notes (body VARCHAR(64));\n",
				"002_author.sql": v2["002_author.sql"],
			})}
			err = modhost.NewWith(g, d.driver, quiet, []modkit.Module{edited}).CheckSchema(ctx)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "changed after it was applied")

			// So is an applied migration this binary does not know: the database is newer.
			older := &testModule{manifest: upgrade.manifest, migrations: rawSQL(v1)}
			err = modhost.NewWith(g, d.driver, quiet, []modkit.Module{older}).CheckSchema(ctx)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "newer than this build")

			// And a new migration that sorts before an applied one.
			early := &testModule{manifest: next.manifest, migrations: rawSQL(map[string]string{
				"000_early.sql":  "CREATE TABLE mod_t_upgrade_early (id INTEGER);\n",
				"001_notes.sql":  v1["001_notes.sql"],
				"002_author.sql": v2["002_author.sql"],
			})}
			err = modhost.NewWith(g, d.driver, quiet, []modkit.Module{early}).CheckSchema(ctx)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "sorts before the applied migration 002_author")

			// Migrate refuses all three as the server does, applying nothing.
			for name, m := range map[string]*testModule{"edited": edited, "newer": older, "early": early} {
				_, err := modhost.NewWith(g, d.driver, quiet, []modkit.Module{m}).Migrate(ctx)
				assert.Error(t, err, name)
			}
			assert.False(t, g.Migrator().HasTable("mod_t_upgrade_early"))
			assert.EqualValues(t, 2, count(t, g, `SELECT count(*) FROM module_migrations WHERE module = 't-upgrade'`))
		})
	}
}

func TestMigrationsStayInsideTheModulePrefix(t *testing.T) {
	g := databases(t)[0]
	db := g.open(t)
	require.NoError(t, dbmigrations.MigrateBaseline(db, g.driver))
	for name, sql := range map[string]string{
		"core table":      "CREATE TABLE agents_extra (id INTEGER);\n",
		"other module":    "CREATE TABLE mod_t_other_x (id INTEGER);\n",
		"index elsewhere": "CREATE TABLE mod_t_sneaky_x (id INTEGER);\nCREATE INDEX idx_x ON agents (name);\n",
		"write elsewhere": "INSERT INTO projects (id) VALUES ('x');\n",
	} {
		t.Run(name, func(t *testing.T) {
			m := &testModule{manifest: manifest("t-sneaky"), migrations: rawSQL(map[string]string{"001_x.sql": sql})}
			_, err := modhost.NewWith(db, g.driver, quiet, []modkit.Module{m}).Migrate(context.Background())
			require.Error(t, err)
			assert.Contains(t, err.Error(), "module tables are named mod_t_sneaky_")
		})
	}
}

func TestPassiveHostStartsNothingToList(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	m := &testModule{manifest: manifest("t-counted"), start: func(modkit.Runtime) error { calls.Add(1); return nil }}
	off := &testModule{manifest: manifest("t-off")}
	h, _ := replica(t, ctx, databases(t)[0], []modkit.Module{m, off})
	h.Passive = true
	require.NoError(t, h.Boot(ctx, []string{"t-counted"}))
	assert.Equal(t, []modhost.ModuleInfo{
		{Manifest: m.manifest, On: true},
		{Manifest: off.manifest, On: false},
	}, h.List())
	assert.EqualValues(t, 0, calls.Load(), "a passive host lists modules without starting them")
}

func TestMigrationNamesCarryAVersion(t *testing.T) {
	d := databases(t)[0]
	g := d.open(t)
	require.NoError(t, dbmigrations.MigrateBaseline(g, d.driver))
	for _, name := range []string{"1_x.sql", "x.sql", "0010_x.sql", "001-x.sql", "001_X.sql"} {
		t.Run(name, func(t *testing.T) {
			m := &testModule{manifest: manifest("t-named"), migrations: rawSQL(map[string]string{name: "CREATE TABLE mod_t_named_x (id INTEGER);\n"})}
			_, err := modhost.NewWith(g, d.driver, quiet, []modkit.Module{m}).Migrate(context.Background())
			assert.ErrorContains(t, err, "NNN_description.sql")
		})
	}
}

func TestModuleMigrationsMatchWhatMigrateRecords(t *testing.T) {
	files := map[string]string{
		"001_notes.sql":  "CREATE TABLE mod_t_sums_notes (body VARCHAR(32));\n",
		"002_author.sql": "ALTER TABLE mod_t_sums_notes ADD COLUMN author VARCHAR(32);\n",
	}
	for _, d := range databases(t) {
		t.Run(d.driver, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m := &testModule{manifest: manifest("t-sums"), migrations: rawSQL(files)}
			_, g := replica(t, ctx, d, []modkit.Module{m})

			got, err := modhost.ModuleMigrations(m, d.driver)
			require.NoError(t, err)
			var recorded []struct{ Version, Checksum string }
			require.NoError(t, g.Raw(`SELECT version, checksum FROM module_migrations WHERE module = 't-sums' ORDER BY version`).
				Scan(&recorded).Error)
			require.Len(t, got, 2)
			require.Len(t, recorded, 2)
			for i, mig := range got {
				assert.Equal(t, recorded[i].Version, mig.Version)
				assert.Equal(t, recorded[i].Checksum, mig.Checksum)
				assert.Len(t, mig.Checksum, 64)
				assert.NotEmpty(t, mig.Statements)
			}
		})
	}
}
