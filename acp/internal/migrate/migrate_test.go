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

package migrate_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	dbmigrations "github.com/wso2/agent-manager/acp/db_migrations"
	"github.com/wso2/agent-manager/acp/internal/migrate"
	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/pkg/sqlitedialect"
	"github.com/wso2/agent-manager/acp/tests/modules/testmod"
)

// sqlitePath is a fresh SQLite file for one test.
func sqlitePath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "migrate-test-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "acp.db")
}

func openSQLite(t *testing.T, path string) *gorm.DB {
	t.Helper()
	g, err := gorm.Open(sqlitedialect.Open("file:"+path+
		"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_txlock=immediate&_time_format=sqlite"),
		&gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	sqlDB, err := g.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return g
}

type rawModule struct {
	name  string
	files fs.FS
}

func (m rawModule) Manifest() modkit.Manifest { return modkit.Manifest{Name: m.name} }
func (m rawModule) Migrations() fs.FS         { return m.files }
func (rawModule) DeleteHooks(modkit.Hooks)    {}
func (rawModule) Start(context.Context, modkit.Runtime) error {
	return nil
}

func sqliteFiles(files map[string]string) fs.FS {
	out := fstest.MapFS{}
	for name, body := range files {
		out["sqlite/"+name] = &fstest.MapFile{Data: []byte(body)}
	}
	return out
}

type row struct{ Component, Version, Checksum string }

func recorded(t *testing.T, g *gorm.DB) []row {
	t.Helper()
	var rows []row
	require.NoError(t, g.Raw(`SELECT component, version, checksum FROM schema_migrations ORDER BY component, version`).Scan(&rows).Error)
	return rows
}

func TestApplyRecordsEveryFile(t *testing.T) {
	ctx := context.Background()
	g := openSQLite(t, sqlitePath(t))
	require.NoError(t, migrate.ApplyAll(ctx, g, "sqlite", []modkit.Module{testmod.Module()}))
	rows := recorded(t, g)
	var got []string
	for _, r := range rows {
		got = append(got, r.Component+"/"+r.Version)
		assert.Len(t, r.Checksum, 64)
	}
	assert.Equal(t, []string{"core/001_baseline", "testmod/001_tags", "testmod/002_pins"}, got)
}

func TestApplyIsIdempotent(t *testing.T) {
	ctx := context.Background()
	g := openSQLite(t, sqlitePath(t))
	cs, err := migrate.Components("sqlite", []modkit.Module{testmod.Module()})
	require.NoError(t, err)
	_, err = migrate.Apply(ctx, g, "sqlite", cs)
	require.NoError(t, err)
	res, err := migrate.Apply(ctx, g, "sqlite", cs)
	require.NoError(t, err)
	for _, r := range res {
		assert.Zero(t, r.Applied, r.Component)
	}
}

func TestApplyRefusesChangedChecksum(t *testing.T) {
	ctx := context.Background()
	g := openSQLite(t, sqlitePath(t))
	require.NoError(t, migrate.ApplyAll(ctx, g, "sqlite", nil))
	require.NoError(t, g.Exec(`UPDATE schema_migrations SET checksum = 'x' WHERE component = 'core'`).Error)
	err := migrate.ApplyAll(ctx, g, "sqlite", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "core migration 001_baseline changed after it was applied")
}

func TestApplyRefusesUnknownAppliedVersion(t *testing.T) {
	ctx := context.Background()
	g := openSQLite(t, sqlitePath(t))
	require.NoError(t, migrate.ApplyAll(ctx, g, "sqlite", nil))
	require.NoError(t, g.Exec(`INSERT INTO schema_migrations (component, version, checksum, applied_at) VALUES ('core', '002_x', 'x', CURRENT_TIMESTAMP)`).Error)
	err := migrate.ApplyAll(ctx, g, "sqlite", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the database is newer than this build")
}

func TestApplyRollsBackAFailingFile(t *testing.T) {
	ctx := context.Background()
	g := openSQLite(t, sqlitePath(t))
	broken := rawModule{name: "t-broken", files: sqliteFiles(map[string]string{
		"001_ok.sql":   "CREATE TABLE mod_t_broken_ok (id INTEGER PRIMARY KEY);\n",
		"002_oops.sql": "CREATE TABLE mod_t_broken_oops (id INTEGER);\nINSERT INTO mod_t_broken_oops (id) VALUES ('x', 'y');\n",
	})}
	err := migrate.ApplyAll(ctx, g, "sqlite", []modkit.Module{broken})
	require.Error(t, err)
	assert.False(t, g.Migrator().HasTable("mod_t_broken_ok"), "a component whose migration failed leaves nothing behind")
	assert.False(t, g.Migrator().HasTable("mod_t_broken_oops"))
	for _, r := range recorded(t, g) {
		assert.NotEqual(t, "t-broken", r.Component)
	}
}

// Two replicas starting together on an empty SQLite database apply each file
// once, and both start.
func TestApplyConcurrentStartsApplyOnce(t *testing.T) {
	ctx := context.Background()
	path := sqlitePath(t)
	mods := []modkit.Module{testmod.Module()}
	conns := []*gorm.DB{openSQLite(t, path), openSQLite(t, path)}
	var wg sync.WaitGroup
	errs := make([]error, len(conns))
	for i, g := range conns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = migrate.ApplyAll(ctx, g, "sqlite", mods)
		}()
	}
	wg.Wait()
	require.NoError(t, errors.Join(errs...))
	assert.Len(t, recorded(t, conns[0]), 3, "one row per file")
}

func TestModuleFilesStayInsideThePrefix(t *testing.T) {
	for name, sql := range map[string]string{
		"create":     "CREATE TABLE agents (id INTEGER);\n",
		"references": "CREATE TABLE mod_t_prefix_x (id INTEGER REFERENCES agents (id));\n",
		"insert":     "INSERT INTO agents (id) VALUES (1);\n",
	} {
		t.Run(name, func(t *testing.T) {
			m := rawModule{name: "t-prefix", files: sqliteFiles(map[string]string{"001_x.sql": sql})}
			_, err := migrate.ModuleFiles(m, "sqlite")
			assert.ErrorContains(t, err, "module tables are named mod_t_prefix_")
		})
	}
}

func TestModuleFilesNeedAVersion(t *testing.T) {
	for _, name := range []string{"1_x.sql", "x.sql", "0010_x.sql", "001-x.sql", "001_X.sql"} {
		m := rawModule{name: "t-named", files: sqliteFiles(map[string]string{name: "CREATE TABLE mod_t_named_x (id INTEGER);\n"})}
		_, err := migrate.ModuleFiles(m, "sqlite")
		assert.ErrorContains(t, err, "NNN_description.sql", name)
	}
}

func TestCheckReportsPending(t *testing.T) {
	ctx := context.Background()
	g := openSQLite(t, sqlitePath(t))
	cs, err := migrate.Components("sqlite", []modkit.Module{testmod.Module()})
	require.NoError(t, err)
	err = migrate.Check(ctx, g, "sqlite", cs)
	var behind *migrate.BehindError
	require.ErrorAs(t, err, &behind)
	assert.Contains(t, err.Error(), dbmigrations.MissingSchemaHint("sqlite"))

	_, err = migrate.Apply(ctx, g, "sqlite", cs)
	require.NoError(t, err)
	assert.NoError(t, migrate.Check(ctx, g, "sqlite", cs))

	more, err := migrate.Components("sqlite", []modkit.Module{
		testmod.Module(),
		rawModule{name: "t-new", files: sqliteFiles(map[string]string{"001_x.sql": "CREATE TABLE mod_t_new_x (id INTEGER);\n"})},
	})
	require.NoError(t, err)
	err = migrate.Check(ctx, g, "sqlite", more)
	require.ErrorAs(t, err, &behind)
	assert.Equal(t, map[string]int{"t-new": 1}, behind.Pending)
	assert.Contains(t, err.Error(), dbmigrations.SchemaHint("sqlite"))
}

// A database an earlier build created records its migrations in
// migration_history; this build refuses it with a plain reset message instead
// of failing on its existing tables.
func TestOldDatabaseIsRefused(t *testing.T) {
	ctx := context.Background()
	g := openSQLite(t, sqlitePath(t))
	require.NoError(t, g.Exec(`CREATE TABLE migration_history (id VARCHAR(255) NOT NULL PRIMARY KEY)`).Error)
	require.NoError(t, g.Exec(`CREATE TABLE environments (id TEXT)`).Error)
	err := migrate.ApplyAll(ctx, g, "sqlite", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "an earlier build created this database")
	assert.False(t, g.Migrator().HasTable("schema_migrations"), "nothing is changed")
	cs, err := migrate.Components("sqlite", nil)
	require.NoError(t, err)
	assert.ErrorContains(t, migrate.Check(ctx, g, "sqlite", cs), "reset the database", "so does the check PostgreSQL boots with")
}

// A core table changed by hand is refused, though every migration is recorded.
func TestCheckRefusesChangedCoreTables(t *testing.T) {
	ctx := context.Background()
	g := openSQLite(t, sqlitePath(t))
	cs, err := migrate.Components("sqlite", nil)
	require.NoError(t, err)
	_, err = migrate.Apply(ctx, g, "sqlite", cs)
	require.NoError(t, err)
	require.NoError(t, migrate.Check(ctx, g, "sqlite", cs))

	require.NoError(t, g.Exec(`ALTER TABLE projects DROP COLUMN description`).Error)
	require.NoError(t, g.Exec(`ALTER TABLE projects ADD COLUMN rt_drift TEXT`).Error)
	require.NoError(t, g.Exec(`ALTER TABLE projects ADD COLUMN rt_generated TEXT GENERATED ALWAYS AS (name) VIRTUAL`).Error)
	err = migrate.Check(ctx, g, "sqlite", cs)
	var tables *migrate.TablesError
	require.ErrorAs(t, err, &tables)
	assert.Equal(t, []string{
		"projects.description is missing",
		"projects.rt_drift is not in the schema",
		"projects.rt_generated is not in the schema",
	}, tables.Differences)
	assert.Contains(t, err.Error(), "reset the database")
}
