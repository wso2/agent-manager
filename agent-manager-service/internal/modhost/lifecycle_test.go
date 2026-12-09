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

	"github.com/wso2/agent-manager/agent-manager-service/db_migrations/schema"
	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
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

// migrateDB applies the core's and mods' migrations to g, as `amp serve` does
// on SQLite.
func migrateDB(t *testing.T, ctx context.Context, g *gorm.DB, driver string, mods []modkit.Module) {
	t.Helper()
	require.NoError(t, migrate.ApplyAll(ctx, g, driver, mods))
}

// replica opens its own connection, migrates and creates a host for mods,
// which the test boots (boot) once it has attached what it needs.
func replica(t *testing.T, ctx context.Context, d database, mods []modkit.Module) (*modhost.Host, *gorm.DB) {
	t.Helper()
	g := d.open(t)
	migrateDB(t, ctx, g, d.driver, mods)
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
