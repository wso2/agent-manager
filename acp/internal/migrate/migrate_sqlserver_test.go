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

package migrate_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/acp/config"
	"github.com/wso2/agent-manager/acp/db/dbtest"
	"github.com/wso2/agent-manager/acp/internal/migrate"
	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/tests/modules/testmod"
)

func TestApplyOnSQLServer(t *testing.T) {
	g := dbtest.SQLServerAdmin(t, dbtest.ScratchSQLServer(t, "migrate"))
	mods := []modkit.Module{testmod.Module()}
	require.NoError(t, migrate.ApplyAll(context.Background(), g, config.DBDriverSQLServer, mods))
	require.NoError(t, migrate.ApplyAll(context.Background(), g, config.DBDriverSQLServer, mods), "a second run applies nothing")
	require.Len(t, recorded(t, g), 3)
}

// The startup check refuses a database without the row versioning ACP needs, naming the setting, then
// checks the schema as on PostgreSQL.
func TestSQLServerCheck(t *testing.T) {
	ctx := context.Background()
	name := dbtest.ScratchSQLServer(t, "migratecheck")
	g := dbtest.SQLServerAdmin(t, name)
	cs, err := migrate.Components(config.DBDriverSQLServer, nil)
	require.NoError(t, err)

	var behind *migrate.BehindError
	require.ErrorAs(t, migrate.Check(ctx, g, config.DBDriverSQLServer, cs), &behind, "an empty database")
	assert.Empty(t, behind.Pending)

	_, err = migrate.Apply(ctx, g, config.DBDriverSQLServer, cs)
	require.NoError(t, err)
	require.NoError(t, migrate.Check(ctx, g, config.DBDriverSQLServer, cs))

	// SQL Server won't drop a column a CHECK constraint reads, so the length check goes first and comes back with it.
	require.NoError(t, g.Exec(`ALTER TABLE projects DROP CONSTRAINT ck_projects_3`).Error)
	require.NoError(t, g.Exec(`ALTER TABLE projects DROP COLUMN description`).Error)
	var tables *migrate.TablesError
	require.ErrorAs(t, migrate.Check(ctx, g, config.DBDriverSQLServer, cs), &tables, "a changed core table")
	assert.Equal(t, []string{"projects.description is missing"}, tables.Differences)
	require.NoError(t, g.Exec(`ALTER TABLE projects ADD description NVARCHAR(2000) COLLATE Latin1_General_100_BIN2 NULL
		CONSTRAINT ck_projects_3 CHECK (description IS NULL OR
			LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1000)`).Error)
	require.NoError(t, migrate.Check(ctx, g, config.DBDriverSQLServer, cs), "restored")

	admin := dbtest.AdminDB(t)
	require.NoError(t, admin.Exec(`ALTER DATABASE `+name+` SET ALLOW_SNAPSHOT_ISOLATION OFF`).Error)
	assert.ErrorContains(t, migrate.Check(ctx, g, config.DBDriverSQLServer, cs), "ALLOW_SNAPSHOT_ISOLATION")
	require.NoError(t, admin.Exec(`ALTER DATABASE `+name+` SET READ_COMMITTED_SNAPSHOT OFF WITH ROLLBACK IMMEDIATE`).Error)
	// ROLLBACK IMMEDIATE ended g's connections, so the check runs on a new one.
	assert.ErrorContains(t, migrate.Check(ctx, dbtest.SQLServerAdmin(t, name), config.DBDriverSQLServer, cs), "READ_COMMITTED_SNAPSHOT")
}
