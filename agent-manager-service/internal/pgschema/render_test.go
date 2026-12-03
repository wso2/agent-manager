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

package pgschema_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	dbmigrations "github.com/wso2/agent-manager/agent-manager-service/db_migrations"
	"github.com/wso2/agent-manager/agent-manager-service/db_migrations/schema"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/internal/pgschema"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/all"
)

func render(t *testing.T, mods []modkit.Module) string {
	t.Helper()
	core, err := dbmigrations.Files(pgschema.Driver)
	require.NoError(t, err)
	out, err := pgschema.Render(core, mods)
	require.NoError(t, err)
	return out
}

// The committed file must match the migrations. On failure, run `make schema`.
func TestSchemaSQLIsGenerated(t *testing.T) {
	got, err := os.ReadFile(filepath.Join("..", "..", "..", pgschema.Path))
	require.NoError(t, err)
	assert.Equal(t, render(t, modkit.Registered()), string(got), "%s is stale: run `make schema`", pgschema.Path)
}

func TestRenderWrapsInOneTransaction(t *testing.T) {
	stmts := schema.Statements(render(t, modkit.Registered()))
	require.NotEmpty(t, stmts)
	assert.Equal(t, "BEGIN", stmts[0])
	assert.Equal(t, "COMMIT", stmts[len(stmts)-1])
	count := func(s string) int {
		return len(slices.DeleteFunc(slices.Clone(stmts), func(x string) bool { return x != s }))
	}
	assert.Equal(t, 1, count("BEGIN"))
	assert.Equal(t, 1, count("COMMIT"))
	// Nothing in between may end the transaction or start another, in any
	// of PostgreSQL's spellings, or a failed apply would leave tables behind.
	txControl := regexp.MustCompile(`(?i)^(BEGIN|START\s+TRANSACTION|COMMIT|END|ROLLBACK|ABORT|PREPARE\s+TRANSACTION|SAVEPOINT|RELEASE)\b`)
	comment := regexp.MustCompile(`(?m)^\s*--.*$`)
	for _, s := range stmts[1 : len(stmts)-1] {
		assert.NotRegexp(t, txControl, strings.TrimSpace(comment.ReplaceAllString(s, "")))
	}
}

func TestRenderRecordsEveryMigration(t *testing.T) {
	out := render(t, modkit.Registered())
	core, err := dbmigrations.Files(pgschema.Driver)
	require.NoError(t, err)
	for _, f := range core {
		assert.Contains(t, out, "INSERT INTO migration_history (id) VALUES ('"+f.ID+"');\n")
	}
	assert.Equal(t, len(core), strings.Count(out, "INSERT INTO migration_history"))
	n := 0
	for _, m := range modkit.Registered() {
		ms, err := modhost.ModuleMigrations(m, pgschema.Driver)
		require.NoError(t, err)
		for _, mig := range ms {
			n++
			assert.Contains(t, out, "VALUES ('"+m.Manifest().Name+"', '"+mig.Version+"', '"+mig.Checksum+"', CURRENT_TIMESTAMP);\n")
		}
	}
	require.NotZero(t, n, "the full distribution has module migrations")
	assert.Equal(t, n, strings.Count(out, "INSERT INTO module_migrations"))
}

func TestRenderOrdersModulesByName(t *testing.T) {
	mods := slices.Clone(modkit.Registered())
	slices.Reverse(mods)
	var got []string
	for _, m := range regexp.MustCompile(`(?m)^-- module (\S+) `).FindAllStringSubmatch(render(t, mods), -1) {
		if len(got) == 0 || got[len(got)-1] != m[1] {
			got = append(got, m[1])
		}
	}
	require.NotEmpty(t, got)
	assert.True(t, slices.IsSorted(got), "modules in name order: %v", got)
}
