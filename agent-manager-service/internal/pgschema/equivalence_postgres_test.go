//go:build integration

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

package pgschema_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	dbmigrations "github.com/wso2/agent-manager/agent-manager-service/db_migrations"
	"github.com/wso2/agent-manager/agent-manager-service/db_migrations/schema"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/internal/pgschema"
)

// adminDSN connects as TEST_DB_ADMIN_USER when set (CI's tests otherwise run
// as a role that cannot create databases), else as the configured user.
func adminDSN(dbName string) string {
	cfg := config.GetConfig().POSTGRESQL
	user, password := cfg.User, cfg.Password
	if u := os.Getenv("TEST_DB_ADMIN_USER"); u != "" {
		user, password = u, os.Getenv("TEST_DB_ADMIN_PASSWORD")
	}
	params := url.Values{}
	if cfg.SSLMode != "" {
		params.Set("sslmode", cfg.SSLMode)
	}
	return (&url.URL{
		Scheme: "postgres", User: url.UserPassword(user, password),
		Host: fmt.Sprintf("%s:%d", cfg.Host, cfg.Port), Path: "/" + dbName, RawQuery: params.Encode(),
	}).String()
}

func open(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	g, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	sqlDB, err := g.DB()
	require.NoError(t, err)
	// One connection, so BEGIN and COMMIT in the file bracket the statements between them.
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return g
}

// scratch creates an empty database and drops it when the test ends.
func scratch(t *testing.T) *gorm.DB {
	t.Helper()
	if config.GetConfig().Database.Driver != config.DBDriverPostgres {
		t.Skip("needs DB_DRIVER=postgres")
	}
	admin := open(t, adminDSN(config.GetConfig().POSTGRESQL.DBName))
	name := "pgschema_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec(`CREATE DATABASE `+name).Error)
	g := open(t, adminDSN(name))
	t.Cleanup(func() {
		if sqlDB, err := g.DB(); err == nil {
			_ = sqlDB.Close()
		}
		require.NoError(t, admin.Exec(`DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`).Error)
	})
	return g
}

// apply runs the committed schema file as psql -v ON_ERROR_STOP=1 does:
// statement by statement, stopping at the first error, whose session ends.
func apply(g *gorm.DB) error {
	body, err := os.ReadFile(filepath.Join("..", "..", "..", pgschema.Path))
	if err != nil {
		return err
	}
	for _, s := range schema.Statements(string(body)) {
		if err := g.Exec(s).Error; err != nil {
			_ = g.Exec("ROLLBACK").Error
			return err
		}
	}
	return nil
}

// shape is everything a schema comparison looks at, each as a sorted set.
func shape(t *testing.T, g *gorm.DB) map[string][]string {
	t.Helper()
	queries := map[string]string{
		"columns": `SELECT table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable || ' ' ||
			COALESCE(character_maximum_length::text, '') || ' ' || COALESCE(column_default, '')
			FROM information_schema.columns WHERE table_schema = 'public'`,
		"indexes": `SELECT indexname || ' ' || indexdef FROM pg_indexes WHERE schemaname = 'public'`,
		"constraints": `SELECT c.conrelid::regclass::text || ' ' || c.conname || ' ' || pg_get_constraintdef(c.oid)
			FROM pg_constraint c JOIN pg_namespace n ON n.oid = c.connamespace WHERE n.nspname = 'public'`,
		"history":           `SELECT id FROM migration_history`,
		"module_migrations": `SELECT module || ' ' || version || ' ' || checksum FROM module_migrations`,
	}
	out := map[string][]string{}
	for k, q := range queries {
		var rows []string
		require.NoError(t, g.Raw(q+` ORDER BY 1`).Scan(&rows).Error, k)
		out[k] = rows
	}
	var tables []string
	require.NoError(t, g.Raw(`SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' ORDER BY 1`).
		Scan(&tables).Error)
	for _, tbl := range tables {
		var n int64
		require.NoError(t, g.Table(tbl).Count(&n).Error)
		out["rows"] = append(out["rows"], fmt.Sprintf("%s %d", tbl, n))
	}
	return out
}

func TestSchemaSQLMatchesMigrations(t *testing.T) {
	fromFile := scratch(t)
	require.NoError(t, apply(fromFile))

	migrated := scratch(t)
	require.NoError(t, dbmigrations.MigrateBaseline(migrated, config.DBDriverPostgres))
	_, err := modhost.New(migrated, config.DBDriverPostgres, slog.New(slog.DiscardHandler)).Migrate(context.Background())
	require.NoError(t, err)

	want, got := shape(t, migrated), shape(t, fromFile)
	require.NotEmpty(t, want["module_migrations"], "the full distribution's modules are linked")
	for k := range want {
		assert.Equal(t, want[k], got[k], k)
	}
}

func TestSchemaSQLLeavesANonEmptyDatabaseAlone(t *testing.T) {
	g := scratch(t)
	require.NoError(t, apply(g))
	before := shape(t, g)
	require.Error(t, apply(g), "applying the file to a database that has the tables fails")
	assert.Equal(t, before, shape(t, g), "and changes nothing")
}

// One file serves both distributions: amp-core links no modules and ignores
// their tables and history rows.
func TestSchemaSQLServesEveryDistribution(t *testing.T) {
	g := scratch(t)
	require.NoError(t, apply(g))
	ctx := context.Background()
	quiet := slog.New(slog.DiscardHandler)
	require.NoError(t, modhost.NewWith(g, config.DBDriverPostgres, quiet, nil).CheckSchema(ctx), "amp-core")
	require.NoError(t, modhost.New(g, config.DBDriverPostgres, quiet).CheckSchema(ctx), "amp")
}

// The first start against a freshly provisioned database generates the
// encryption key: the history rows the file records are not data.
func TestSchemaSQLDatabaseHoldsNoData(t *testing.T) {
	g := scratch(t)
	require.NoError(t, apply(g))
	has, err := dbmigrations.HasData(context.Background(), g)
	require.NoError(t, err)
	assert.False(t, has)
}
