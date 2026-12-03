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
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"sort"
	"strings"

	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db_migrations/schema"
)

// sqlMigrations holds one folder of numbered SQL migrations per database, starting with the generated baseline.
//
//go:embed sql
var sqlMigrations embed.FS

// File is one numbered SQL migration: its version (the NNN prefix), its file name and its statements.
type File struct {
	ID         string
	Name       string
	Statements []string
}

// Files lists a database's migrations in version order. Each file is named NNN_description.sql and its version is
// the NNN prefix; every database uses the same versions (schema rule 11).
func Files(driver string) ([]File, error) {
	dir := path.Join("sql", driver)
	entries, err := fs.ReadDir(sqlMigrations, dir)
	if err != nil {
		return nil, fmt.Errorf("no SQL migrations for %s: %w", driver, err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	files := make([]File, 0, len(names))
	for _, name := range names {
		id, _, ok := strings.Cut(name, "_")
		if !ok || id == "" {
			return nil, fmt.Errorf("migration %s/%s is not named NNN_description.sql", dir, name)
		}
		body, err := fs.ReadFile(sqlMigrations, path.Join(dir, name))
		if err != nil {
			return nil, err
		}
		files = append(files, File{ID: id, Name: name, Statements: splitStatements(string(body))})
	}
	return files, nil
}

// sqlMigrationsFor lists a database's migrations, in version order, as gormigrate migrations.
func sqlMigrationsFor(driver string) ([]*gormigrate.Migration, error) {
	files, err := Files(driver)
	if err != nil {
		return nil, err
	}
	list := make([]*gormigrate.Migration, 0, len(files))
	for _, f := range files {
		list = append(list, &gormigrate.Migration{
			ID: f.ID,
			Migrate: func(tx *gorm.DB) error {
				slog.Info("dbmigrations:applying migration", "id", f.ID, "file", f.Name)
				for _, stmt := range f.Statements {
					if err := tx.Exec(stmt).Error; err != nil {
						return fmt.Errorf("%s: %w", f.Name, err)
					}
				}
				return nil
			},
		})
	}
	return list, nil
}

// splitStatements splits a migration file on the statement separator the generator writes, dropping comment-only
// chunks. Hand-written migrations follow the same layout: each statement ends with ";" at the end of a line.
func splitStatements(body string) []string {
	return schema.Statements(body)
}

// MigrateBaseline applies a database's SQL migrations, starting from the baseline.
func MigrateBaseline(dbConn *gorm.DB, driver string) error {
	list, err := sqlMigrationsFor(driver)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return fmt.Errorf("no SQL migrations for %s", driver)
	}
	// The baseline is edited in place while AMP Lite is in development, so a database created before
	// organizations left the schema is never migrated to the current one: it keeps the organizations table
	// and its foreign keys, and every new organization's first write would fail on them.
	if dbConn.Migrator().HasTable("organizations") {
		return fmt.Errorf("this database was created by an earlier AMP Lite build (it has an organizations table) " +
			"and cannot be migrated; reset it (with Compose, docker compose down -v) and start again")
	}
	latest := list[len(list)-1].ID
	slog.Info("dbmigrations:starting migration", "driver", driver, "latest", latest)
	if err := gormigrate.New(dbConn, migrateOptions, list).Migrate(); err != nil {
		return err
	}
	slog.Info("dbmigrations:migration completed", "driver", driver, "latest", latest)
	return nil
}
