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

	"github.com/wso2/agent-manager/agent-manager-service/config"
)

// SchemaHint says how a database on driver reaches this build's schema: SQLite
// is migrated by the server, PostgreSQL by its operator.
func SchemaHint(driver string) string {
	if driver == config.DBDriverPostgres {
		return "apply this release's schema changes as the database owner (see deployments/standalone/db/postgres/README.md)"
	}
	return "restart `amp serve`, which migrates SQLite on start"
}

// MissingSchemaHint is SchemaHint for a database without Agent Manager's tables.
func MissingSchemaHint(driver string) string {
	if driver == config.DBDriverPostgres {
		return "apply deployments/standalone/db/postgres/schema.sql to an empty database as its owner; " +
			"if it was applied, this login's search_path must resolve to the schema it was applied in"
	}
	return SchemaHint(driver)
}

// HasData reports whether dbConn holds data an encryption key could have
// encrypted: any environment. Every organization gets its default environment
// before it can store anything, so an install that has served nobody has none,
// even once its schema exists (a provisioned PostgreSQL database records its
// migrations before Agent Manager first starts).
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
	// to_regclass resolves the name through search_path, as every other query does.
	query := "SELECT CASE WHEN to_regclass(?) IS NULL THEN 0 ELSE 1 END"
	if conn.Name() == "sqlite" {
		query = "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?"
	}
	var count int64
	if err := conn.Raw(query, table).Scan(&count).Error; err != nil {
		return false, fmt.Errorf("checking for table %s: %w", table, err)
	}
	return count > 0, nil
}
