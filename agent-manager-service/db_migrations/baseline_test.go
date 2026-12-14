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

package dbmigrations

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db_migrations/schema"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

func TestSplitStatements(t *testing.T) {
	body := "-- header\n\nCREATE TABLE a (\n    id TEXT\n);\nCREATE INDEX i ON a (id);\n-- trailing comment\n"
	assert.Equal(t, []string{"CREATE TABLE a (\n    id TEXT\n)", "CREATE INDEX i ON a (id)"}, splitStatements(body))
}

func TestFilesListsTheBaselineFirst(t *testing.T) {
	for _, dialect := range schema.Dialects {
		files, err := Files(dialect)
		require.NoError(t, err)
		require.NotEmpty(t, files)
		assert.Equal(t, "001", files[0].ID)
		assert.Equal(t, "001_baseline.sql", files[0].Name)
		assert.NotEmpty(t, files[0].Statements)
	}
	_, err := Files("mysql")
	assert.Error(t, err)
}

func TestEveryDialectHasTheSameMigrations(t *testing.T) {
	var ids [][]string
	for _, dialect := range schema.Dialects {
		list, err := Files(dialect)
		require.NoError(t, err)
		var got []string
		for _, m := range list {
			got = append(got, m.ID)
		}
		ids = append(ids, got)
	}
	for _, got := range ids[1:] {
		assert.Equal(t, ids[0], got, "schema rule 11: same versions on every database")
	}
	assert.Equal(t, []string{"001"}, ids[0], "the unreleased core schema has one baseline migration")
}

func openMigratedSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_txlock=immediate"
	gormDB, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	applyBaseline(t, gormDB, config.DBDriverSQLite)
	return gormDB
}

// applyBaseline runs the core's SQL files on g; internal/migrate applies them
// (and records them) in the server.
func applyBaseline(t *testing.T, g *gorm.DB, driver string) {
	t.Helper()
	files, err := Files(driver)
	require.NoError(t, err)
	for _, f := range files {
		for _, stmt := range f.Statements {
			require.NoError(t, g.Exec(stmt).Error, f.Name)
		}
	}
}

func TestSQLiteBaselineAppliesOnce(t *testing.T) {
	gormDB := openMigratedSQLite(t)

	var tables int64
	require.NoError(t, gormDB.Raw("SELECT count(*) FROM sqlite_master WHERE type = 'table'").Scan(&tables).Error)
	s, err := schema.Core()
	require.NoError(t, err)
	assert.EqualValues(t, len(s.Tables), tables)
	assert.True(t, gormDB.Migrator().HasTable("agent_external_identities"))
	assert.True(t, gormDB.Migrator().HasTable("agent_external_identity_issuers"))

	var locks []string
	require.NoError(t, gormDB.Raw("SELECT name FROM locks ORDER BY name").Scan(&locks).Error)
	assert.Equal(t, []string{"agent_identity.reconciler"}, locks)
}

func TestSQLiteAgentIdentityKeysAndCascade(t *testing.T) {
	g := openMigratedSQLite(t)
	now := time.Now().UTC()
	org, otherOrg, project := uuid.NewString(), uuid.NewString(), uuid.NewString()
	agent, otherAgent := uuid.NewString(), uuid.NewString()
	require.NoError(t, g.Exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, 'p', 'P', ?, ?)", project, org, now, now).Error)
	for _, row := range []struct{ id, name string }{{agent, "a"}, {otherAgent, "b"}} {
		require.NoError(t, g.Exec(`INSERT INTO agents (id, org_id, project_id, name, display_name, provisioning_type, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'A', 'external', ?, ?)`, row.id, org, project, row.name, now, now).Error)
	}
	insert := func(id, orgID, agentID, hash, source string) error {
		return g.Exec(`INSERT INTO agent_external_identities
			(id, org_id, agent_id, source, issuer, claims, claims_hash, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'https://idp.example.com', '[{"claim":"sub","value":"a"}]', ?, ?, ?)`,
			id, orgID, agentID, source, hash, now, now).Error
	}
	require.NoError(t, insert(uuid.NewString(), org, agent, "hash-a", "trusted_idp"))
	assert.True(t, dberr.IsDuplicateKey(insert(uuid.NewString(), org, agent, "hash-b", "trusted_idp")), "one identity per agent")
	assert.True(t, dberr.IsDuplicateKey(insert(uuid.NewString(), org, otherAgent, "hash-a", "trusted_idp")), "one owner per identity hash in an org")
	assert.True(t, dberr.IsForeignKeyViolation(insert(uuid.NewString(), otherOrg, otherAgent, "hash-c", "trusted_idp")), "identity cannot point at another org's agent")
	assert.Error(t, insert(uuid.NewString(), org, otherAgent, "hash-d", "unknown"), "unknown sources are refused")
	require.NoError(t, g.Exec("DELETE FROM agents WHERE id = ? AND org_id = ?", agent, org).Error)
	var count int64
	require.NoError(t, g.Table("agent_external_identities").Count(&count).Error)
	assert.Zero(t, count, "agent deletion cascades to its identity")
}

// The organization is the token's: the schema keeps no table of them, and everything is in the one baseline.
func TestSQLiteBaselineHasNoOrganizationsTable(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_txlock=immediate"
	gormDB, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	list, err := Files(config.DBDriverSQLite)
	require.NoError(t, err)
	require.Len(t, list, 1, "the baseline is the only migration")

	applyBaseline(t, gormDB, config.DBDriverSQLite)
	assert.False(t, gormDB.Migrator().HasTable("organizations"))
	assert.True(t, gormDB.Migrator().HasTable("secret_jobs"))
}

func TestSQLiteBaselineEnforcesKeys(t *testing.T) {
	assertBaselineKeys(t, openMigratedSQLite(t))
}

// assertBaselineKeys checks the keys behave as the schema design says on any database: cascades follow
// org › project › agent, and a child can never point at another org's parent.
func assertBaselineKeys(t *testing.T, gormDB *gorm.DB) {
	t.Helper()
	now := time.Now().UTC()
	id := func() string { return uuid.Must(uuid.NewV7()).String() }
	exec := func(sql string, args ...any) error { return gormDB.Exec(sql, args...).Error }

	orgA, orgB, project, agent := id(), id(), id(), id()
	require.NoError(t, exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, 'p', 'P', ?, ?)", project, orgA, now, now))
	insertAgent := func(agentID, orgID, name string) error {
		return exec(`INSERT INTO agents (id, org_id, project_id, name, display_name, provisioning_type, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'A', 'external', ?, ?)`, agentID, orgID, project, name, now, now)
	}
	require.NoError(t, insertAgent(agent, orgA, "a"))

	assert.True(t, dberr.IsForeignKeyViolation(insertAgent(id(), orgB, "b")), "an agent cannot sit in another org's project")
	assert.True(t, dberr.IsDuplicateKey(insertAgent(id(), orgA, "a")), "agent names are unique per org")
	assert.Error(t, exec("INSERT INTO agents (id, org_id, project_id, name, display_name, provisioning_type, created_at, updated_at) VALUES (?, ?, ?, 'c', 'C', 'hosted', ?, ?)", id(), orgA, project, now, now), "check constraint")

	require.NoError(t, exec("INSERT INTO agent_labels (agent_id, org_id, label_key, label_value) VALUES (?, ?, 'team', 'core')", agent, orgA))
	assert.True(t, dberr.IsForeignKeyViolation(exec("DELETE FROM projects WHERE id = ?", project)), "a project with agents cannot be deleted")
	require.NoError(t, exec("DELETE FROM agents WHERE id = ?", agent))
	var labels int64
	require.NoError(t, gormDB.Raw("SELECT count(*) FROM agent_labels").Scan(&labels).Error)
	assert.Zero(t, labels, "labels cascade from the agent")

	insertUsage := func(dimensions string) error {
		return exec(`INSERT INTO usage_events (id, org_id, occurred_at, source, feature_code, product_version, dimensions)
			VALUES (?, ?, ?, 'api', 'f', 'v', ?)`, id(), orgA, now, dimensions)
	}
	require.NoError(t, insertUsage(`{"replicas": 1}`))
	assert.Error(t, insertUsage("not json"), "JSON is validated")
}

// insertEnvironment stores the row every organization gets before anything
// else, the data an encryption key could have encrypted.
func insertEnvironment(t *testing.T, g *gorm.DB) {
	t.Helper()
	require.NoError(t, g.Exec(`INSERT INTO environments (id, org_id, name, display_name, is_production, created_at, updated_at)
		VALUES (?, ?, 'default', 'Default', ?, ?, ?)`, uuid.New(), uuid.New(), false, time.Now(), time.Now()).Error)
}

func TestHasData(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_txlock=immediate"
	gormDB, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	ctx := context.Background()

	has, err := HasData(ctx, gormDB)
	require.NoError(t, err)
	assert.False(t, has, "a file with no tables, such as one a crashed first start left, holds no data")

	applyBaseline(t, gormDB, config.DBDriverSQLite)
	has, err = HasData(ctx, gormDB)
	require.NoError(t, err)
	assert.False(t, has, "a migrated database that has served nobody holds no data")

	insertEnvironment(t, gormDB)
	has, err = HasData(ctx, gormDB)
	require.NoError(t, err)
	assert.True(t, has)
}

// A failed catalog query is an error, never "no data": the server would
// otherwise generate a new key for an existing install.
func TestHasDataReportsCatalogErrors(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_txlock=immediate"
	gormDB, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	applyBaseline(t, gormDB, config.DBDriverSQLite)
	failCatalog := func(db *gorm.DB) {
		if strings.Contains(db.Statement.SQL.String(), "sqlite_master") {
			_ = db.AddError(errors.New("catalog unavailable"))
		}
	}
	require.NoError(t, gormDB.Callback().Row().Before("gorm:row").Register("test:fail_catalog_row", failCatalog))
	require.NoError(t, gormDB.Callback().Raw().Before("gorm:raw").Register("test:fail_catalog_raw", failCatalog))
	require.NoError(t, gormDB.Callback().Query().Before("gorm:query").Register("test:fail_catalog_query", failCatalog))

	_, err = HasData(context.Background(), gormDB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "catalog unavailable")
}

// Which modules are on comes from amp.yaml, and the applied migrations are in
// schema_migrations, which the runner creates: the baseline keeps neither.
func TestBaselineHasNoModuleStateTables(t *testing.T) {
	g := openMigratedSQLite(t)
	for _, table := range []string{"modules", "module_generation", "module_migrations", "migration_history"} {
		assert.False(t, g.Migrator().HasTable(table), table)
	}
}

func TestSchemaHintsByDriver(t *testing.T) {
	assert.Contains(t, SchemaHint(config.DBDriverSQLite), "amp serve")
	assert.Contains(t, SchemaHint(config.DBDriverPostgres), "deployments/compose/db/postgres/README.md")
	assert.NotContains(t, SchemaHint(config.DBDriverPostgres), "amp migrate")
}
