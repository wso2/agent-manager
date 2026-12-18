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

package db_test

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var updatePortability = flag.Bool("update-portability", false, "rewrite testdata/portability_baseline.txt from the code")

// nonPortable matches SQL and GORM clauses that do not run unchanged on every database (schema rule 10): PostgreSQL's
// own, and raw LIMIT/OFFSET, which SQL Server spells OFFSET … FETCH (GORM's Limit and Offset render it).
var nonPortable = regexp.MustCompile(strings.Join([]string{
	`\bNOW\(\)`, `CURRENT_TIMESTAMP`, `INTERVAL\b`, `::[a-z]`, `ON CONFLICT`, `\bRETURNING\b`, `FOR UPDATE`,
	`SKIP LOCKED`, `FOR SHARE`, `ILIKE`, `DISTINCT ON`, `\bpg_[a-z_]+\(`, `jsonb`, `->>`, `@>`, `gen_random_uuid`,
	`clause\.OnConflict`, `clause\.Locking`, `clause\.Returning`, `pgconn\.`, `GREATEST\(`, `date_trunc`, `EXTRACT\(`,
	`\bLIMIT (\?|[0-9])`, `\bOFFSET \?`,
}, "|"))

// dbName is a database handle's Name(): a receiver named as GORM handles are here (db, tx, conn, core, gdb, gormDB),
// or a call that returns one (GetDB(), DB()). Other types' Name methods are not database names.
const dbName = `(?:\b(?:db|tx|conn|core|gdb|gormDB)|\b[A-Za-z_]*DB\(\))\.Name\(\)`

// driverBranch matches code that branches on the database's name: a database handle's Name() compared with anything,
// or a switch on one. Only the packages that hold what differs by database may (driverBranchAllowed).
var driverBranch = regexp.MustCompile(dbName + `\s*(==|!=)|\bswitch\s+(?:[A-Za-z_][A-Za-z0-9_]*(?:\(\))?\.)*` + dbName + `\s*\{`)

var driverBranchAllowed = []string{
	"pkg/dbx/", "pkg/dberr/", "db_migrations/", "db/", "internal/dbschema/",
	// The test module's slow statement must hang on every database, which each spells differently.
	"tests/modules/testmod/",
}

const portabilityBaseline = "testdata/portability_baseline.txt"

// countPostgresOnly counts matching code lines (not comments) per Go file outside tests, generated code and the
// historical PostgreSQL migrations.
func countPostgresOnly(t *testing.T, root string) map[string]int {
	t.Helper()
	counts := map[string]int{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			switch rel {
			// pkg/sqlitedialect is the SQLite dialect itself: it names these clauses to translate them.
			case "tmp", "spec", "vendor", "clients/clientmocks", "pkg/sqlitedialect":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		// The numbered historical migrations are PostgreSQL-only by design; new schema changes are SQL files.
		if dir, name := filepath.Split(rel); dir == "db_migrations/" && name[0] >= '0' && name[0] <= '9' {
			return nil
		}
		// dbschema writes the server databases' schema files, so its SQL is theirs.
		if strings.HasPrefix(rel, "internal/dbschema/") {
			return nil
		}
		// The observability module's trace store is ClickHouse, not the control plane's database.
		if strings.HasPrefix(rel, "modules/observability/store/clickhouse/") {
			return nil
		}
		// observability-controller's own database is PostgreSQL or SQLite, never the control plane's: planedb opens and
		// migrates it, with a PostgreSQL lock while copies start together.
		if strings.HasPrefix(rel, "modules/observability/planedb/") {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(body), "\n") {
			code := strings.TrimSpace(line)
			if strings.HasPrefix(code, "//") {
				continue
			}
			if nonPortable.MatchString(code) {
				counts[rel]++
			}
			if driverBranch.MatchString(code) && !slices.ContainsFunc(driverBranchAllowed, func(p string) bool {
				return strings.HasPrefix(rel, p)
			}) {
				counts[rel]++
			}
		}
		return nil
	})
	require.NoError(t, err)
	return counts
}

// TestNoNewPostgresOnlySQL is a ratchet: a file may not gain PostgreSQL-only SQL, and a file that loses some must
// lower its recorded count (run with -update-portability) so it cannot come back.
func TestNoNewPostgresOnlySQL(t *testing.T) {
	got := countPostgresOnly(t, "..")

	if *updatePortability {
		var lines []string
		for f, n := range got {
			lines = append(lines, fmt.Sprintf("%s %d", f, n))
		}
		sort.Strings(lines)
		body := "# Non-portable lines per file (schema rule 10). Only ever lowered: go test ./db -run TestNoNewPostgresOnlySQL -update-portability\n" +
			strings.Join(lines, "\n") + "\n"
		require.NoError(t, os.WriteFile(portabilityBaseline, []byte(body), 0o600))
		return
	}

	want := map[string]int{}
	data, err := os.ReadFile(portabilityBaseline)
	require.NoError(t, err)
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		file, n, _ := strings.Cut(line, " ")
		want[file], err = strconv.Atoi(n)
		require.NoError(t, err, line)
	}

	for f, n := range got {
		if n > want[f] {
			t.Errorf("%s: %d non-portable lines, %d allowed. Use the portable patterns in pkg/dbx (schema rule 10).", f, n, want[f])
		}
	}
	for f, n := range want {
		if got[f] < n {
			t.Errorf("%s: down to %d PostgreSQL-only lines from %d; lower the record: go test ./db -run TestNoNewPostgresOnlySQL -update-portability", f, got[f], n)
		}
	}
}

// The driver-branch check catches a switch on the database's name and a comparison with a constant, not only with a
// literal, and leaves other uses of a Name method alone.
func TestDriverBranchMatches(t *testing.T) {
	for _, code := range []string{
		`switch db.Name() {`,
		`if db.Name() == config.DBDriverSQLServer {`,
		`if tx.Name() != "postgres" {`,
		`return conn.Name()=="sqlite"`,
		`if r.db.Name() == "postgres" {`,
		`switch db.GetDB().Name() {`,
	} {
		require.True(t, driverBranch.MatchString(code), code)
	}
	for _, code := range []string{
		`name := f.Name()`,
		`return db.Name()`,
		`log.Info("driver", "name", db.Name())`,
		`if file.Name() == "settings.json" {`,
		`switch entry.Name() {`,
	} {
		require.False(t, driverBranch.MatchString(code), code)
	}
}
