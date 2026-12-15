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

package dbtest

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
)

// On PostgreSQL the integration tier connects as a role that reads and writes
// data but cannot create databases or tables, as Agent Manager does in
// production. TEST_DB_ADMIN_USER and TEST_DB_ADMIN_PASSWORD name the role that
// can; tests that need DDL use it. Without them the configured login is used.

// PostgresAdmin opens dbName on the configured server as the admin role. The
// connection closes when the test ends.
func PostgresAdmin(t *testing.T, dbName string) *gorm.DB {
	t.Helper()
	pg := config.GetConfig().DBServer
	pg.DBName = dbName
	if u := os.Getenv("TEST_DB_ADMIN_USER"); u != "" {
		pg.User, pg.Password = u, os.Getenv("TEST_DB_ADMIN_PASSWORD")
	}
	dbCfg := config.GetConfig().Database
	dbCfg.Driver = config.DBDriverPostgres
	g, err := db.Open(dbCfg, pg)
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := g.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return g
}

// AdminDB is the integration database as the admin role on PostgreSQL and SQL Server, and
// the configured connection on SQLite.
func AdminDB(t *testing.T) *gorm.DB {
	t.Helper()
	cfg := config.GetConfig()
	switch cfg.Database.Driver {
	case config.DBDriverPostgres:
		return PostgresAdmin(t, cfg.DBServer.DBName)
	case config.DBDriverSQLServer:
		return SQLServerAdmin(t, cfg.DBServer.DBName)
	}
	return db.DB(context.Background())
}

// ScratchPostgres creates an empty database on the configured server, dropped
// when the test ends, and returns its name; open it with PostgresAdmin. It
// skips the test unless the tier runs on PostgreSQL.
func ScratchPostgres(t *testing.T, prefix string) string {
	t.Helper()
	cfg := config.GetConfig()
	if cfg.Database.Driver != config.DBDriverPostgres {
		t.Skip("needs DB_DRIVER=postgres")
	}
	admin := PostgresAdmin(t, cfg.DBServer.DBName)
	name := prefix + "_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec(`CREATE DATABASE `+name).Error)
	// Registered after admin's close, so it runs first.
	t.Cleanup(func() {
		require.NoError(t, admin.Exec(`DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`).Error)
	})
	return name
}

// OneSession keeps g on a single connection that the pool never closes, so
// session state such as SET search_path, or BEGIN and COMMIT run as separate
// statements, holds across calls whatever the DB_MAX_* pool settings are.
func OneSession(t *testing.T, g *gorm.DB) {
	t.Helper()
	sqlDB, err := g.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(0)
	sqlDB.SetConnMaxIdleTime(0)
}
