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
	dbmigrations "github.com/wso2/agent-manager/acp/db_migrations"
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
		found, err := dbmigrations.TableColumns(db, t.Name)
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
