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

package dbschema_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	dbmigrations "github.com/wso2/agent-manager/agent-manager-service/db_migrations"
	"github.com/wso2/agent-manager/agent-manager-service/internal/dbschema"
	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

func sqlServerScratch(t *testing.T) *gorm.DB {
	t.Helper()
	return dbtest.SQLServerAdmin(t, dbtest.ScratchSQLServer(t, "dbschema"))
}

// applySQLServer runs the file as sqlcmd does: one batch. Statement by statement on a pooled connection would not
// do, as the driver resets the session (and rolls back its transaction) each time it reuses the connection.
func applySQLServer(g *gorm.DB) error {
	body, err := os.ReadFile(filepath.Join("..", "..", "..", dbschema.Path(config.DBDriverSQLServer)))
	if err != nil {
		return err
	}
	return g.Exec(string(body)).Error
}

// sqlServerShape is everything a schema comparison looks at, each as a sorted set.
func sqlServerShape(t *testing.T, g *gorm.DB) map[string][]string {
	t.Helper()
	// Each query's columns are joined in Go: catalog views mix collations, which SQL Server won't concatenate.
	queries := map[string]string{
		"columns": `SELECT TABLE_NAME, COLUMN_NAME, DATA_TYPE, IS_NULLABLE, CHARACTER_MAXIMUM_LENGTH, DATETIME_PRECISION,
			COLLATION_NAME, COLUMN_DEFAULT FROM INFORMATION_SCHEMA.COLUMNS`,
		"indexes": `SELECT OBJECT_NAME(i.object_id), i.name, i.type_desc, i.is_unique, i.is_primary_key, c.name, ic.key_ordinal
			FROM sys.indexes i JOIN sys.index_columns ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id
			JOIN sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id
			WHERE OBJECTPROPERTY(i.object_id, 'IsUserTable') = 1`,
		"checks": `SELECT OBJECT_NAME(parent_object_id), name, definition FROM sys.check_constraints`,
		"foreign_keys": `SELECT OBJECT_NAME(fk.parent_object_id), fk.name, OBJECT_NAME(fk.referenced_object_id),
			fk.delete_referential_action_desc, fkc.constraint_column_id, pc.name, rc.name
			FROM sys.foreign_keys fk JOIN sys.foreign_key_columns fkc ON fkc.constraint_object_id = fk.object_id
			JOIN sys.columns pc ON pc.object_id = fkc.parent_object_id AND pc.column_id = fkc.parent_column_id
			JOIN sys.columns rc ON rc.object_id = fkc.referenced_object_id AND rc.column_id = fkc.referenced_column_id`,
		"migrations": `SELECT component, version, checksum FROM schema_migrations`,
	}
	out := map[string][]string{}
	for k, q := range queries {
		rows, err := g.Raw(q).Rows()
		require.NoError(t, err, k)
		cols, err := rows.Columns()
		require.NoError(t, err)
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			require.NoError(t, rows.Scan(ptrs...))
			out[k] = append(out[k], strings.TrimSpace(fmt.Sprintln(vals...)))
		}
		require.NoError(t, rows.Err(), k)
		require.NoError(t, rows.Close())
		sort.Strings(out[k])
	}
	var tables []string
	require.NoError(t, g.Raw(`SELECT name FROM sys.tables ORDER BY 1`).Scan(&tables).Error)
	for _, tbl := range tables {
		var n int64
		require.NoError(t, g.Table(tbl).Count(&n).Error)
		out["rows"] = append(out["rows"], fmt.Sprintf("%s %d", tbl, n))
	}
	return out
}

func TestSQLServerSchemaSQLMatchesMigrations(t *testing.T) {
	fromFile := sqlServerScratch(t)
	require.NoError(t, applySQLServer(fromFile))

	migrated := sqlServerScratch(t)
	require.NoError(t, migrate.ApplyAll(context.Background(), migrated, config.DBDriverSQLServer, modkit.Registered()))

	want, got := sqlServerShape(t, migrated), sqlServerShape(t, fromFile)
	require.Greater(t, len(want["migrations"]), 1, "the full distribution's modules are linked")
	for k := range want {
		assert.Equal(t, want[k], got[k], k)
	}
	assert.Contains(t, got["indexes"], "agent_external_identity_issuers pk_agent_external_identity_issuers NONCLUSTERED true true issuer 2")
}

func TestSQLServerSchemaSQLLeavesANonEmptyDatabaseAlone(t *testing.T) {
	g := sqlServerScratch(t)
	require.NoError(t, applySQLServer(g))
	before := sqlServerShape(t, g)
	require.Error(t, applySQLServer(g), "applying the file to a database that has the tables fails")
	assert.Equal(t, before, sqlServerShape(t, g), "and changes nothing")
}

// One file serves both distributions, and a freshly provisioned database holds no data.
func TestSQLServerSchemaSQLServesEveryDistribution(t *testing.T) {
	g := sqlServerScratch(t)
	require.NoError(t, applySQLServer(g))
	ctx := context.Background()
	quiet := slog.New(slog.DiscardHandler)
	require.NoError(t, modhost.NewWith(g, config.DBDriverSQLServer, quiet, nil).CheckSchema(ctx), "amp-core")
	require.NoError(t, modhost.New(g, config.DBDriverSQLServer, quiet).CheckSchema(ctx), "amp")
	has, err := dbmigrations.HasData(ctx, g)
	require.NoError(t, err)
	assert.False(t, has)
}

// A failed apply leaves nothing behind: the file, failing on purpose just before it commits, after every table and
// row was created, leaves the database empty.
func TestSQLServerSchemaSQLFailingLateRollsBack(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", "..", dbschema.Path(config.DBDriverSQLServer)))
	require.NoError(t, err)
	const commit = "COMMIT TRANSACTION;"
	require.Equal(t, 1, strings.Count(string(body), commit))
	failing := strings.Replace(string(body), commit, "THROW 50000, 'failing before the commit', 1;\n"+commit, 1)

	name := dbtest.ScratchSQLServer(t, "dbschema")
	err = dbtest.SQLServerAdmin(t, name).Exec(failing).Error
	require.ErrorContains(t, err, "failing before the commit", "the batch reached the end")

	// A session of its own, so nothing left of the failed batch's session could hide a table.
	var tables []string
	require.NoError(t, dbtest.SQLServerAdmin(t, name).Raw(`SELECT name FROM sys.tables ORDER BY name`).Scan(&tables).Error)
	assert.Empty(t, tables)
}
