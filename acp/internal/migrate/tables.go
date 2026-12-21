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

package migrate

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/config"
	"github.com/wso2/agent-manager/acp/db_migrations/schema"
)

// TablesError means the core's tables differ from the core schema this build was made from.
type TablesError struct {
	// Differences are sorted, one per table or column, e.g. "projects.description is missing".
	Differences []string
	Driver      string
}

func (e *TablesError) Error() string {
	return fmt.Sprintf("the database's tables don't match this build's schema (%s): %s",
		strings.Join(e.Differences, "; "), tablesHint(e.Driver))
}

func tablesHint(driver string) string {
	if driver == config.DBDriverSQLite {
		return "reset the database"
	}
	return "undo the change as the database owner, or create the database again from this release's schema.sql " +
		"(see deployments/compose/db/" + driver + "/README.md)"
}

// checkCoreTables compares the core's tables with the core schema: each table and its columns by name and
// nullability. Module tables are checked only through their recorded migrations, as modules ship SQL, not a schema.
func checkCoreTables(db *gorm.DB, driver string) error {
	core, err := schema.Core()
	if err != nil {
		return err
	}
	var diffs []string
	for _, t := range core.Tables {
		found, err := tableColumns(db, t.Name)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			diffs = append(diffs, "table "+t.Name+" is missing")
			continue
		}
		for _, c := range t.Columns {
			nullable, ok := found[c.Name]
			delete(found, c.Name)
			switch {
			case !ok:
				diffs = append(diffs, t.Name+"."+c.Name+" is missing")
			case nullable && !c.Nullable:
				diffs = append(diffs, t.Name+"."+c.Name+" allows NULL")
			case !nullable && c.Nullable:
				diffs = append(diffs, t.Name+"."+c.Name+" is NOT NULL")
			}
		}
		for _, extra := range slices.Sorted(maps.Keys(found)) {
			diffs = append(diffs, t.Name+"."+extra+" is not in the schema")
		}
	}
	if len(diffs) > 0 {
		slices.Sort(diffs)
		return &TablesError{Differences: diffs, Driver: driver}
	}
	return nil
}

// tableColumns maps table's columns to whether they allow NULL; empty when there is no such table. It resolves the
// table as dbmigrations.TableExists does.
func tableColumns(db *gorm.DB, table string) (map[string]bool, error) {
	query := `SELECT attname AS name, NOT attnotnull AS nullable FROM pg_attribute
		WHERE attrelid = to_regclass(?) AND attnum > 0 AND NOT attisdropped`
	switch db.Name() {
	case config.DBDriverSQLite:
		query = `SELECT name, "notnull" = 0 AS nullable FROM pragma_table_info(?)`
	case config.DBDriverSQLServer:
		query = `SELECT name, is_nullable AS nullable FROM sys.columns WHERE object_id = OBJECT_ID(?, 'U')`
	}
	var rows []struct {
		Name     string
		Nullable bool
	}
	if err := db.Raw(query, table).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading the columns of %s: %w", table, err)
	}
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[strings.ToLower(r.Name)] = r.Nullable
	}
	return out, nil
}
