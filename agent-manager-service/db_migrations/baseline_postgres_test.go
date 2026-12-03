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

package dbmigrations

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
)

// scratchDatabase creates an empty database next to the test database and drops it when the test ends.
func scratchDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	return dbtest.PostgresAdmin(t, dbtest.ScratchPostgres(t, "baseline"))
}

func TestPostgresBaselineAppliesAndEnforcesKeys(t *testing.T) {
	scratch := scratchDatabase(t)
	require.NoError(t, MigrateBaseline(scratch, config.DBDriverPostgres))
	require.NoError(t, MigrateBaseline(scratch, config.DBDriverPostgres), "a second run must be a no-op")

	var locks []string
	require.NoError(t, scratch.Raw("SELECT name FROM locks ORDER BY name").Scan(&locks).Error)
	require.Equal(t, []string{"agent_identity.reconciler"}, locks)

	assertBaselineKeys(t, scratch)
}

// A provisioned database already records its migrations, so only stored
// rows tell an install apart from a new one. The environments table is found
// through search_path, as every query finds it, not only in the current schema.
func TestPostgresHasDataFollowsSearchPath(t *testing.T) {
	scratch := scratchDatabase(t)
	sqlDB, err := scratch.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, scratch.Exec(`CREATE SCHEMA first_schema`).Error)
	require.NoError(t, scratch.Exec(`CREATE SCHEMA amp`).Error)
	require.NoError(t, scratch.Exec(`SET search_path = amp`).Error)
	require.NoError(t, MigrateBaseline(scratch, config.DBDriverPostgres))
	require.NoError(t, scratch.Exec(`SET search_path = first_schema, amp`).Error)

	has, err := HasData(context.Background(), scratch)
	require.NoError(t, err)
	require.False(t, has, "migrated, but has served nobody")

	insertEnvironment(t, scratch)
	has, err = HasData(context.Background(), scratch)
	require.NoError(t, err)
	require.True(t, has)
}

// Tables applied into one schema are invisible to a login whose search_path
// names another; the error says so rather than calling the database empty.
func TestPostgresCheckCoreNamesSearchPath(t *testing.T) {
	scratch := scratchDatabase(t)
	sqlDB, err := scratch.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, scratch.Exec(`CREATE SCHEMA amp`).Error)
	require.NoError(t, scratch.Exec(`SET search_path = amp`).Error)
	require.NoError(t, MigrateBaseline(scratch, config.DBDriverPostgres))
	require.NoError(t, CheckCore(context.Background(), scratch, config.DBDriverPostgres))

	require.NoError(t, scratch.Exec(`SET search_path = public`).Error)
	err = CheckCore(context.Background(), scratch, config.DBDriverPostgres)
	require.Error(t, err)
	require.Contains(t, err.Error(), "search_path")
	require.Contains(t, err.Error(), "schema.sql")
}
