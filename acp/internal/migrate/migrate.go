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

// Package migrate applies the core's and every compiled-in module's numbered
// SQL migrations, and records each applied file in one table,
// schema_migrations (component, version, checksum, applied_at). Each component
// keeps its own numbering. On SQLite the server applies them at start; on
// PostgreSQL the database administrator applies the generated schema.sql,
// which records the same rows, and the server only checks them.
package migrate

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"gorm.io/gorm"

	dbmigrations "github.com/wso2/agent-manager/acp/db_migrations"
	"github.com/wso2/agent-manager/acp/db_migrations/schema"
	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
)

// Table is the table that records the applied migrations.
const Table = "schema_migrations"

// portableTableDDL creates Table on SQLite and PostgreSQL.
const portableTableDDL = `CREATE TABLE IF NOT EXISTS schema_migrations (
    component VARCHAR(63) NOT NULL,
    version VARCHAR(255) NOT NULL,
    checksum VARCHAR(64) NOT NULL,
    applied_at TIMESTAMP NOT NULL,
    PRIMARY KEY (component, version)
)`

// sqlServerTableDDL creates Table on SQL Server, with the column types the schema renderer gives its other tables. Its
// key is named, as SQL Server would otherwise make up a different name in every database.
const sqlServerTableDDL = `CREATE TABLE schema_migrations (
    component NVARCHAR(63) COLLATE Latin1_General_100_BIN2 NOT NULL,
    version NVARCHAR(255) COLLATE Latin1_General_100_BIN2 NOT NULL,
    checksum NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    applied_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_schema_migrations PRIMARY KEY (component, version)
)`

// TableDDL creates Table on driver's database. On SQL Server it fails when the table exists; EnsureTableDDL doesn't.
func TableDDL(driver string) string {
	if driver == schema.DialectSQLServer {
		return sqlServerTableDDL
	}
	return portableTableDDL
}

// EnsureTableDDL creates Table on driver's database unless it exists. SQL Server has no CREATE TABLE IF NOT EXISTS.
func EnsureTableDDL(driver string) string {
	if driver == schema.DialectSQLServer {
		return "IF OBJECT_ID(N'" + Table + "', N'U') IS NULL " + sqlServerTableDDL
	}
	return portableTableDDL
}

// Result is what Apply did for one component.
type Result struct {
	Component string `json:"component"`
	Applied   int    `json:"applied"`
	Total     int    `json:"total"`
}

// ApplyAll applies the core's and mods' migrations: Components, then Apply.
func ApplyAll(ctx context.Context, db *gorm.DB, driver string, mods []modkit.Module) error {
	cs, err := Components(driver, mods)
	if err != nil {
		return err
	}
	_, err = Apply(ctx, db, driver, cs)
	return err
}

// Apply applies each component's files not yet recorded, in order, one
// transaction per component, and records them. It refuses a recorded file
// whose statements changed, a recorded file this build doesn't have (the
// database is newer than the build), and a new file that sorts before a
// recorded one. On SQLite, an immediate transaction lock serialises servers
// that start together.
func Apply(ctx context.Context, db *gorm.DB, driver string, cs []Component) ([]Result, error) {
	db = db.WithContext(ctx)
	if err := refuseEarlierBuild(db); err != nil {
		return nil, err
	}
	if err := db.Exec(EnsureTableDDL(driver)).Error; err != nil {
		return nil, fmt.Errorf("creating %s: %w", Table, err)
	}
	out := make([]Result, 0, len(cs))
	for _, c := range cs {
		res := Result{Component: c.Name, Total: len(c.Files)}
		err := db.Transaction(func(tx *gorm.DB) error {
			todo, err := pending(tx, c)
			if err != nil {
				return err
			}
			for _, f := range todo {
				for _, stmt := range f.Statements {
					if err := tx.Exec(stmt).Error; err != nil {
						return fmt.Errorf("%s migration %s: %w", c.Name, f.Version, err)
					}
				}
				if err := tx.Exec(`INSERT INTO schema_migrations (component, version, checksum, applied_at) VALUES (?, ?, ?, ?)`,
					c.Name, f.Version, f.Checksum, dbx.Now()).Error; err != nil {
					return fmt.Errorf("recording %s migration %s: %w", c.Name, f.Version, err)
				}
			}
			res.Applied = len(todo)
			return nil
		})
		if err != nil {
			return nil, err
		}
		out = append(out, res)
	}
	return out, nil
}

// BehindError means the database is not migrated for this build.
type BehindError struct {
	// Pending is the number of files not applied, by component; empty when
	// the table itself is missing.
	Pending map[string]int
	Driver  string
}

func (e *BehindError) Error() string {
	if len(e.Pending) == 0 {
		return fmt.Sprintf("the database has no %s table: %s", Table, dbmigrations.MissingSchemaHint(e.Driver))
	}
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(e.Pending)) {
		parts = append(parts, fmt.Sprintf("%s: %d", name, e.Pending[name]))
	}
	return fmt.Sprintf("the database schema is behind this build (%s pending): %s",
		strings.Join(parts, ", "), dbmigrations.SchemaHint(e.Driver))
}

// Check reports, without writing, whether every component's files are
// applied: a *BehindError when the table is missing or files are pending, and
// Apply's refusals otherwise. Once they are, a *TablesError when the core's
// tables differ from the core schema.
func Check(ctx context.Context, db *gorm.DB, driver string, cs []Component) error {
	db = db.WithContext(ctx)
	if err := dbmigrations.CheckDatabaseSettings(ctx, db); err != nil {
		return err
	}
	exists, err := dbmigrations.TableExists(db, Table)
	if err != nil {
		return err
	}
	if !exists {
		if err := refuseEarlierBuild(db); err != nil {
			return err
		}
		return &BehindError{Driver: driver}
	}
	behind := map[string]int{}
	for _, c := range cs {
		todo, err := pending(db, c)
		if err != nil {
			return err
		}
		if len(todo) > 0 {
			behind[c.Name] = len(todo)
		}
	}
	if len(behind) > 0 {
		return &BehindError{Pending: behind, Driver: driver}
	}
	return checkCoreTables(db, driver)
}

// pending returns the files of c not yet recorded, with Apply's refusals.
func pending(db *gorm.DB, c Component) ([]File, error) {
	var rows []struct {
		Version  string
		Checksum string
	}
	if err := db.Raw(`SELECT version, checksum FROM schema_migrations WHERE component = ?`, c.Name).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading %s: %w", Table, err)
	}
	applied := make(map[string]string, len(rows))
	last := ""
	for _, r := range rows {
		applied[r.Version] = r.Checksum
		last = max(last, r.Version)
	}
	what := c.Name + " migration"
	known := map[string]bool{}
	var out []File
	for _, f := range c.Files {
		known[f.Version] = true
		sum, ok := applied[f.Version]
		switch {
		case ok && sum != f.Checksum:
			return nil, fmt.Errorf("%s %s changed after it was applied; add a new migration instead, or reset a development database",
				what, f.Version)
		case ok:
		case f.Version < last:
			return nil, fmt.Errorf("%s %s sorts before the applied migration %s; give it a later number", what, f.Version, last)
		default:
			out = append(out, f)
		}
	}
	versions := slices.Collect(maps.Keys(applied))
	sort.Strings(versions)
	for _, v := range versions {
		if !known[v] {
			return nil, fmt.Errorf("%s %s is applied but not part of this build; the database is newer than this build", what, v)
		}
	}
	return out, nil
}

// legacyHistory is the table builds before schema_migrations recorded the
// core's migrations in.
const legacyHistory = "migration_history"

// refuseEarlierBuild refuses a database an earlier development build created:
// it has legacyHistory and no Table. Its schema can't be brought forward (ACP
// ACP is unreleased), so it must be reset.
func refuseEarlierBuild(db *gorm.DB) error {
	current, err := dbmigrations.TableExists(db, Table)
	if err != nil || current {
		return err
	}
	legacy, err := dbmigrations.TableExists(db, legacyHistory)
	if err != nil || !legacy {
		return err
	}
	return fmt.Errorf("an earlier build created this database (it has %s and no %s); "+
		"this build can't migrate it: reset the database", legacyHistory, Table)
}
