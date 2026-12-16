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
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db_migrations/schema"
	"github.com/wso2/agent-manager/agent-manager-service/internal/dbschema"
	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/all"
)

func render(t *testing.T, driver string, mods []modkit.Module) string {
	t.Helper()
	cs, err := migrate.Components(driver, mods)
	require.NoError(t, err)
	out, err := dbschema.Render(driver, cs)
	require.NoError(t, err)
	return out
}

func TestSchemaSQLIsGenerated(t *testing.T) {
	for _, d := range dbschema.Drivers {
		got, err := os.ReadFile(filepath.Join("..", "..", "..", dbschema.Path(d)))
		require.NoError(t, err)
		assert.Equal(t, render(t, d, modkit.Registered()), string(got), "%s is stale: run `make schema`", dbschema.Path(d))
	}
}

func TestRenderWrapsInOneTransaction(t *testing.T) {
	tests := map[string]struct {
		begin, end []string
		// txControl is any statement that would end the transaction or start another, in the database's spellings,
		// so a failed apply would leave tables behind.
		txControl *regexp.Regexp
	}{
		"postgres": {
			begin:     []string{"BEGIN"},
			end:       []string{"COMMIT"},
			txControl: regexp.MustCompile(`(?i)^(BEGIN|START\s+TRANSACTION|COMMIT|END|ROLLBACK|ABORT|PREPARE\s+TRANSACTION|SAVEPOINT|RELEASE)\b`),
		},
		"sqlserver": {
			begin:     []string{"SET XACT_ABORT ON", "BEGIN TRANSACTION"},
			end:       []string{"COMMIT TRANSACTION"},
			txControl: regexp.MustCompile(`(?i)^((BEGIN|COMMIT|ROLLBACK|SAVE)\s+TRAN|COMMIT|ROLLBACK|GO$)`),
		},
	}
	comment := regexp.MustCompile(`(?m)^\s*--.*$`)
	for _, d := range dbschema.Drivers {
		tc, ok := tests[d]
		require.True(t, ok, d)
		t.Run(d, func(t *testing.T) {
			stmts := schema.Statements(render(t, d, modkit.Registered()))
			require.Greater(t, len(stmts), len(tc.begin)+len(tc.end))
			assert.Equal(t, tc.begin, stmts[:len(tc.begin)])
			assert.Equal(t, tc.end, stmts[len(stmts)-len(tc.end):])
			for _, s := range stmts[len(tc.begin) : len(stmts)-len(tc.end)] {
				assert.NotRegexp(t, tc.txControl, strings.TrimSpace(comment.ReplaceAllString(s, "")))
			}
		})
	}
}

func TestRenderRecordsEveryMigration(t *testing.T) {
	values := map[string]func(c, v, sum string) string{
		"postgres": func(c, v, sum string) string {
			return "VALUES ('" + c + "', '" + v + "', '" + sum + "', CURRENT_TIMESTAMP);\n"
		},
		"sqlserver": func(c, v, sum string) string {
			return "VALUES (N'" + c + "', N'" + v + "', N'" + sum + "', SYSUTCDATETIME());\n"
		},
	}
	for _, d := range dbschema.Drivers {
		t.Run(d, func(t *testing.T) {
			out := render(t, d, modkit.Registered())
			cs, err := migrate.Components(d, modkit.Registered())
			require.NoError(t, err)
			n := 0
			for _, c := range cs {
				for _, f := range c.Files {
					n++
					assert.Len(t, f.Checksum, 64)
					assert.Contains(t, out, values[d](c.Name, f.Version, f.Checksum))
				}
			}
			require.Greater(t, n, 1, "the core and the full distribution's modules")
			assert.Equal(t, n, strings.Count(out, "INSERT INTO schema_migrations"))
			assert.NotContains(t, out, "migration_history")
			assert.NotContains(t, out, "module_migrations")
		})
	}
}

func TestRenderOrdersModulesByName(t *testing.T) {
	mods := slices.Clone(modkit.Registered())
	slices.Reverse(mods)
	for _, d := range dbschema.Drivers {
		var got []string
		for _, m := range regexp.MustCompile(`(?m)^-- module (\S+) `).FindAllStringSubmatch(render(t, d, mods), -1) {
			if len(got) == 0 || got[len(got)-1] != m[1] {
				got = append(got, m[1])
			}
		}
		require.NotEmpty(t, got)
		assert.True(t, slices.IsSorted(got), "%s: modules in name order: %v", d, got)
	}
}

func TestSchemaMigrationsDDL(t *testing.T) {
	ddl := migrate.TableDDL("sqlserver")
	assert.Contains(t, ddl, "applied_at DATETIMEOFFSET(6) NOT NULL")
	assert.Contains(t, ddl, "component NVARCHAR(63) COLLATE Latin1_General_100_BIN2 NOT NULL")
	assert.NotContains(t, ddl, "IF NOT EXISTS")
	assert.True(t, strings.HasPrefix(migrate.EnsureTableDDL("sqlserver"), "IF OBJECT_ID(N'schema_migrations', N'U') IS NULL"))
	assert.True(t, strings.HasPrefix(migrate.EnsureTableDDL("postgres"), "CREATE TABLE IF NOT EXISTS schema_migrations"))
	assert.Equal(t, migrate.TableDDL("postgres"), migrate.TableDDL("sqlite"))
}
