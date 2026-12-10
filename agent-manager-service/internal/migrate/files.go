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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	dbmigrations "github.com/wso2/agent-manager/agent-manager-service/db_migrations"
	"github.com/wso2/agent-manager/agent-manager-service/db_migrations/schema"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// Core is the component name of the core's migrations.
const Core = "core"

// File is one numbered migration file of a component for a database.
type File struct {
	// Version is the file name without .sql: "001_baseline", "002_pins".
	Version    string
	Statements []string
	// Checksum is the hex sha256 of the statements joined by
	// schema.StatementSeparator.
	Checksum string
}

// Component is the core's or one module's migrations.
type Component struct {
	Name  string
	Files []File
}

// migrationFile is the name every migration has: a three-digit version, so
// versions sort and compare as strings, and a description.
var migrationFile = regexp.MustCompile(`^[0-9]{3}_[a-z0-9_]+\.sql$`)

// tableRefs find the tables a statement creates, changes, writes to or references.
//
// TODO: this is a guard rail for first-party modules, not a boundary: CREATE
// TRIGGER or VIEW over core tables, aliased UPDATEs, REPLACE INTO, multi-table
// DROP and keywords inside string literals slip past it. Replace it with a
// whitelist of statement kinds before modules come from anywhere else.
var tableRefs = func() []*regexp.Regexp {
	const ifExists = `(?:IF\s+(?:NOT\s+)?EXISTS\s+)?`
	const name = `"?([A-Za-z_][A-Za-z0-9_]*)`
	var out []*regexp.Regexp
	for _, p := range []string{
		`\b(?:CREATE|ALTER|DROP)\s+TABLE\s+` + ifExists + name,
		`\bCREATE\s+(?:UNIQUE\s+)?INDEX\s+` + ifExists + `\S+\s+ON\s+` + name,
		`\bINSERT\s+INTO\s+` + name,
		`\bDELETE\s+FROM\s+` + name,
		`\bUPDATE\s+` + name + `\s+SET\b`,
		`\bREFERENCES\s+` + name,
	} {
		out = append(out, regexp.MustCompile(`(?i)`+p))
	}
	return out
}()

func checksum(stmts []string) string {
	sum := sha256.Sum256([]byte(strings.Join(stmts, schema.StatementSeparator)))
	return hex.EncodeToString(sum[:])
}

// CoreFiles is the core's migrations for driver, from db_migrations/sql.
func CoreFiles(driver string) ([]File, error) {
	files, err := dbmigrations.Files(driver)
	if err != nil {
		return nil, err
	}
	out := make([]File, 0, len(files))
	for _, f := range files {
		out = append(out, File{Version: strings.TrimSuffix(f.Name, ".sql"), Statements: f.Statements, Checksum: checksum(f.Statements)})
	}
	return out, nil
}

// ModuleFiles is m's migrations for driver, read from its Migrations (one
// directory per database) in version order. It refuses a file named otherwise
// than NNN_description.sql, and a statement that touches a table outside the
// module's mod_<name>_ prefix.
func ModuleFiles(m modkit.Module, driver string) ([]File, error) {
	module := m.Manifest().Name
	fsys := m.Migrations()
	if fsys == nil {
		return nil, nil
	}
	entries, err := fs.ReadDir(fsys, driver)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("module %s migrations: %w", module, err)
	}
	prefix := schema.ModuleTablePrefix(module)
	var out []File
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		if !migrationFile.MatchString(e.Name()) {
			return nil, fmt.Errorf("module %s migration %s: migrations are named NNN_description.sql", module, e.Name())
		}
		body, err := fs.ReadFile(fsys, path.Join(driver, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("module %s migrations: %w", module, err)
		}
		stmts := schema.Statements(string(body))
		for _, s := range stmts {
			for _, re := range tableRefs {
				for _, match := range re.FindAllStringSubmatch(s, -1) {
					if !strings.HasPrefix(strings.ToLower(match[1]), prefix) {
						return nil, fmt.Errorf("module %s migration %s touches table %q; module tables are named %s<table>",
							module, e.Name(), match[1], prefix)
					}
				}
			}
		}
		out = append(out, File{Version: strings.TrimSuffix(e.Name(), ".sql"), Statements: stmts, Checksum: checksum(stmts)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// Components is the core's migrations, then each module's, in name order.
func Components(driver string, mods []modkit.Module) ([]Component, error) {
	core, err := CoreFiles(driver)
	if err != nil {
		return nil, err
	}
	out := []Component{{Name: Core, Files: core}}
	sorted := append([]modkit.Module(nil), mods...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Manifest().Name < sorted[j].Manifest().Name })
	for _, m := range sorted {
		files, err := ModuleFiles(m, driver)
		if err != nil {
			return nil, err
		}
		out = append(out, Component{Name: m.Manifest().Name, Files: files})
	}
	return out, nil
}
