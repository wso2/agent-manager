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
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
)

// SQLServerAdmin opens dbName on the configured SQL Server as the admin login (TEST_DB_ADMIN_USER, or the configured
// user when unset). The connection is closed when the test ends.
func SQLServerAdmin(t *testing.T, dbName string) *gorm.DB {
	t.Helper()
	s := config.GetConfig().DBServer
	s.DBName = dbName
	if u := os.Getenv("TEST_DB_ADMIN_USER"); u != "" {
		s.User, s.Password = u, os.Getenv("TEST_DB_ADMIN_PASSWORD")
	}
	dbCfg := config.GetConfig().Database
	dbCfg.Driver = config.DBDriverSQLServer
	g, err := db.Open(dbCfg, s)
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := g.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return g
}

// ScratchSQLServer creates an empty database on the configured SQL Server, with the row versioning Agent Manager
// needs, dropped when the test ends, and returns its name; open it with SQLServerAdmin. It skips the test unless
// DB_DRIVER=sqlserver.
func ScratchSQLServer(t *testing.T, prefix string) string {
	t.Helper()
	cfg := config.GetConfig()
	if cfg.Database.Driver != config.DBDriverSQLServer {
		t.Skip("needs DB_DRIVER=sqlserver")
	}
	admin := SQLServerAdmin(t, cfg.DBServer.DBName)
	name := prefix + "_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec(`CREATE DATABASE `+name).Error)
	// Registered after admin's close, so it runs first; and before the settings, so a database whose settings
	// failed is dropped too.
	t.Cleanup(func() {
		require.NoError(t, admin.Exec(`ALTER DATABASE `+name+` SET SINGLE_USER WITH ROLLBACK IMMEDIATE`).Error)
		require.NoError(t, admin.Exec(`DROP DATABASE `+name).Error)
	})
	require.NoError(t, admin.Exec(`ALTER DATABASE `+name+` SET READ_COMMITTED_SNAPSHOT ON WITH ROLLBACK IMMEDIATE`).Error)
	require.NoError(t, admin.Exec(`ALTER DATABASE `+name+` SET ALLOW_SNAPSHOT_ISOLATION ON`).Error)
	return name
}
