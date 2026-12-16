//go:build integration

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
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/db_migrations/schema"
	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// sqlserverBaseline is a fresh database next to the test database, holding the SQL Server baseline.
func sqlserverBaseline(t *testing.T) *gorm.DB {
	t.Helper()
	scratch := dbtest.SQLServerAdmin(t, dbtest.ScratchSQLServer(t, "dbx"))
	require.NoError(t, migrate.ApplyAll(context.Background(), scratch, config.DBDriverSQLServer, nil))
	return scratch
}

func TestSQLServer(t *testing.T) {
	cases := map[string]func(*testing.T, *gorm.DB){
		"insert if absent and upsert": runInsertIfAbsentAndUpsert,
		"concurrent claims":           runConcurrentClaims,
		"composite key claim":         runCompositeKeyClaim,
		"locks":                       runLocks,
		"lock row and keyset":         runLockRowAndKeyset,
		"savepoints":                  runSavepoints,
		"read snapshot":               runReadSnapshot,
		"deadlock retries":            runDeadlockRetries,
		"like pattern":                runLikePatternMatchesLiterally,
		"time round trip":             runTimeRoundTrip,
		"unicode at full size":        runUnicodeAtFullSize,
		"raw JSON stores as text":     runRawJSONStoresAsText,
		"bound statement gives up":    runBoundStatementGivesUpOnALock,
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) { run(t, sqlserverBaseline(t)) })
	}
}

// A snapshot read leaves its connection at READ COMMITTED: SQL Server keeps a session's isolation level after the
// transaction ends, so the next transaction on the pooled connection would otherwise run in SNAPSHOT too, and fail
// its updates with update conflicts (3960).
func TestSQLServerSnapshotReadDoesNotLeak(t *testing.T) {
	g := sqlserverBaseline(t)
	dbtest.OneSession(t, g)
	require.NoError(t, dbx.ReadSnapshot(g, func(tx *gorm.DB) error {
		var level int
		require.NoError(t, tx.Raw("SELECT transaction_isolation_level FROM sys.dm_exec_sessions WHERE session_id = @@SPID").Scan(&level).Error)
		assert.Equal(t, 5, level, "SNAPSHOT inside")
		return nil
	}))
	for _, run := range []func(fn func(*gorm.DB) error) error{
		func(fn func(*gorm.DB) error) error { return fn(g) },
		func(fn func(*gorm.DB) error) error { return g.Transaction(fn) },
	} {
		require.NoError(t, run(func(tx *gorm.DB) error {
			var level int
			require.NoError(t, tx.Raw("SELECT transaction_isolation_level FROM sys.dm_exec_sessions WHERE session_id = @@SPID").Scan(&level).Error)
			assert.Equal(t, 2, level, "READ COMMITTED after")
			return nil
		}))
	}
}

// A transaction's session settings don't follow its connection back to the pool: a module unit that set
// LOCK_TIMEOUT (dbx.BoundStatements) and ended without clearing it, as when SQL Server ends the transaction for it,
// leaves the next transaction on the connection with no lock timeout.
func TestSQLServerLockTimeoutDoesNotOutliveItsTransaction(t *testing.T) {
	g := sqlserverBaseline(t)
	dbtest.OneSession(t, g)
	_ = g.Transaction(func(tx *gorm.DB) error {
		_, err := dbx.BoundStatements(tx, time.Now().Add(time.Millisecond))
		require.NoError(t, err)
		return errors.New("the unit failed without clearing its limit")
	})
	require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
		var timeout int
		require.NoError(t, tx.Raw("SELECT @@LOCK_TIMEOUT").Scan(&timeout).Error)
		assert.Equal(t, -1, timeout)
		return nil
	}))
}

// A text column's limit counts trailing spaces, which LEN leaves out: 255 letters fit projects.display_name, 255 and
// a space don't. (PostgreSQL drops excess trailing spaces rather than refusing them; the limit is the same.)
func TestSQLServerTextLimitCountsTrailingSpaces(t *testing.T) {
	g := sqlserverBaseline(t)
	insert := func(display string) error {
		now := dbx.Now()
		return g.Exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
			newID(), newID(), "p-"+newID()[:8], display, now, now).Error
	}
	require.NoError(t, insert(strings.Repeat("x", 255)))
	err := insert(strings.Repeat("x", 255) + " ")
	require.Error(t, err)
	assert.True(t, dberr.IsInvalidData(err), "refused by the length check: %v", err)
}

// A column of 2,000 characters is NVARCHAR(4000), the widest CONCAT returns without a MAX argument: its check must
// still see the character after a full column, so 4,000 spaces are refused and 2,000 emoji (4,000 units) fit.
func TestSQLServerTextLimitAtTheConcatBoundary(t *testing.T) {
	s, err := schema.Parse([]byte(`
tables:
  - name: edge
    columns:
      - {name: id, type: int}
      - {name: body, type: text, size: 2000}
    primary_key: [id]`))
	require.NoError(t, err)
	ddl, err := s.Render(schema.DialectSQLServer)
	require.NoError(t, err)
	g := dbtest.SQLServerAdmin(t, dbtest.ScratchSQLServer(t, "edge"))
	for _, stmt := range strings.Split(ddl, schema.StatementSeparator) {
		if strings.TrimSpace(stmt) != "" {
			require.NoError(t, g.Exec(stmt).Error)
		}
	}
	insert := func(id int, body string) error {
		return g.Exec("INSERT INTO edge (id, body) VALUES (?, ?)", id, body).Error
	}
	require.NoError(t, insert(1, strings.Repeat("😀", 2000)), "2,000 characters of 4,000 units fit")
	require.NoError(t, insert(2, strings.Repeat("x", 2000)))
	err = insert(3, strings.Repeat(" ", 4000))
	require.Error(t, err)
	assert.True(t, dberr.IsInvalidData(err), "refused by the length check: %v", err)
	err = insert(4, strings.Repeat("x", 2000)+" ")
	require.Error(t, err)
	assert.True(t, dberr.IsInvalidData(err), "refused by the length check: %v", err)
}
