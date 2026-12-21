// Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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
	"fmt"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/config"
)

// SchemaHint says how a database on driver reaches this build's schema: SQLite
// is migrated by the server, PostgreSQL and SQL Server by their operator.
func SchemaHint(driver string) string {
	switch driver {
	case config.DBDriverPostgres, config.DBDriverSQLServer:
		return "apply this release's schema changes as the database owner (see deployments/compose/db/" + driver + "/README.md)"
	}
	return "restart `acp serve`, which migrates SQLite on start"
}

// MissingSchemaHint is SchemaHint for a database without ACP's tables.
func MissingSchemaHint(driver string) string {
	if driver == config.DBDriverPostgres {
		return "apply deployments/compose/db/postgres/schema.sql to an empty database as its owner; " +
			"if it was applied, this login's search_path must resolve to the schema it was applied in"
	}
	if driver == config.DBDriverSQLServer {
		return "apply deployments/compose/db/sqlserver/schema.sql to an empty database as its owner; " +
			"if it was applied, this login's default schema must be the one it was applied in"
	}
	return SchemaHint(driver)
}

// CheckDatabaseSettings refuses a SQL Server database without the row versioning ACP relies on:
// READ_COMMITTED_SNAPSHOT, so readers don't wait on writers (or deadlock with them), and ALLOW_SNAPSHOT_ISOLATION,
// for reads that must see one snapshot. Other databases have nothing to check.
func CheckDatabaseSettings(ctx context.Context, conn *gorm.DB) error {
	if conn.Name() != config.DBDriverSQLServer {
		return nil
	}
	conn = conn.WithContext(ctx)
	var row struct {
		ReadCommittedSnapshot bool  `gorm:"column:is_read_committed_snapshot_on"`
		SnapshotIsolation     uint8 `gorm:"column:snapshot_isolation_state"`
	}
	if err := conn.Raw(`SELECT is_read_committed_snapshot_on, snapshot_isolation_state FROM sys.databases WHERE name = DB_NAME()`).
		Scan(&row).Error; err != nil {
		return fmt.Errorf("reading the database settings: %w", err)
	}
	const readme = "see deployments/compose/db/sqlserver/README.md"
	if !row.ReadCommittedSnapshot {
		return fmt.Errorf("the database has READ_COMMITTED_SNAPSHOT off: turn it on (%s)", readme)
	}
	// 1 is ON; 0 is OFF, and 2 and 3 are on their way between the two.
	if row.SnapshotIsolation != 1 {
		return fmt.Errorf("the database has ALLOW_SNAPSHOT_ISOLATION off: turn it on (%s)", readme)
	}
	return nil
}

// HasData reports whether dbConn holds data an encryption key could have
// encrypted: any environment. Every organization gets its default environment
// before it can store anything, so an install that has served nobody has none,
// even once its schema exists (a provisioned PostgreSQL database records its
// migrations before ACP first starts).
func HasData(ctx context.Context, dbConn *gorm.DB) (bool, error) {
	conn := dbConn.WithContext(ctx)
	exists, err := TableExists(conn, "environments")
	if err != nil || !exists {
		return false, err
	}
	var ids []string
	if err := conn.Table("environments").Limit(1).Pluck("id", &ids).Error; err != nil {
		return false, fmt.Errorf("reading environments: %w", err)
	}
	return len(ids) > 0, nil
}

// TableExists asks the catalog directly: Migrator().HasTable returns false for a failed query, which would make a
// database error look like a schema that has not been migrated yet.
func TableExists(conn *gorm.DB, table string) (bool, error) {
	// to_regclass resolves the name through search_path, as every other query does; OBJECT_ID resolves it through the
	// login's default schema.
	query := "SELECT CASE WHEN to_regclass(?) IS NULL THEN 0 ELSE 1 END"
	switch conn.Name() {
	case config.DBDriverSQLite:
		query = "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?"
	case config.DBDriverSQLServer:
		query = "SELECT CASE WHEN OBJECT_ID(?, 'U') IS NULL THEN 0 ELSE 1 END"
	}
	var count int64
	if err := conn.Raw(query, table).Scan(&count).Error; err != nil {
		return false, fmt.Errorf("checking for table %s: %w", table, err)
	}
	return count > 0, nil
}

// TableColumns maps table's columns to whether they allow NULL; empty when there is no such table. It resolves the
// table as TableExists does. Names are kept as the catalog spells them: schema.sql creates them in lower case, and
// PostgreSQL, or SQL Server under a case-sensitive collation, treats another spelling as another column.
func TableColumns(conn *gorm.DB, table string) (map[string]bool, error) {
	query := `SELECT attname AS name, NOT attnotnull AS nullable FROM pg_attribute
		WHERE attrelid = to_regclass(?) AND attnum > 0 AND NOT attisdropped`
	switch conn.Name() {
	case config.DBDriverSQLite:
		// table_xinfo, unlike table_info, also lists generated columns.
		query = `SELECT name, "notnull" = 0 AS nullable FROM pragma_table_xinfo(?)`
	case config.DBDriverSQLServer:
		query = `SELECT name, is_nullable AS nullable FROM sys.columns WHERE object_id = OBJECT_ID(?, 'U')`
	}
	var rows []struct {
		Name     string
		Nullable bool
	}
	if err := conn.Raw(query, table).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading the columns of %s: %w", table, err)
	}
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r.Name] = r.Nullable
	}
	return out, nil
}
