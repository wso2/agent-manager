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

package dberr_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

func TestClassifiesSQLiteErrors(t *testing.T) {
	gormDB, err := gorm.Open(sqlitedialect.Open("file:"+filepath.Join(t.TempDir(), "amp.db")+"?_pragma=foreign_keys(1)"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.Exec("CREATE TABLE parents (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE)").Error)
	require.NoError(t, gormDB.Exec("CREATE TABLE children (id TEXT PRIMARY KEY, parent_id TEXT NOT NULL REFERENCES parents(id))").Error)
	require.NoError(t, gormDB.Exec("INSERT INTO parents (id, name) VALUES ('p1', 'one')").Error)

	dupPK := gormDB.Exec("INSERT INTO parents (id, name) VALUES ('p1', 'two')").Error
	dupUnique := gormDB.Exec("INSERT INTO parents (id, name) VALUES ('p2', 'one')").Error
	missingParent := gormDB.Exec("INSERT INTO children (id, parent_id) VALUES ('c1', 'nope')").Error
	require.NoError(t, gormDB.Exec("INSERT INTO children (id, parent_id) VALUES ('c2', 'p1')").Error)
	parentInUse := gormDB.Exec("DELETE FROM parents WHERE id = 'p1'").Error

	assert.True(t, dberr.IsDuplicateKey(dupPK))
	assert.True(t, dberr.IsDuplicateKey(fmt.Errorf("wrapped: %w", dupUnique)))
	assert.False(t, dberr.IsForeignKeyViolation(dupUnique))
	assert.True(t, dberr.IsForeignKeyViolation(missingParent))
	assert.True(t, dberr.IsForeignKeyViolation(parentInUse))
	assert.False(t, dberr.IsDuplicateKey(parentInUse))
}

func TestClassifiesPostgresErrors(t *testing.T) {
	assert.True(t, dberr.IsDuplicateKey(fmt.Errorf("create: %w", &pgconn.PgError{Code: "23505"})))
	assert.True(t, dberr.IsForeignKeyViolation(&pgconn.PgError{Code: "23503"}))
	assert.False(t, dberr.IsDuplicateKey(&pgconn.PgError{Code: "23503"}))
	assert.True(t, dberr.IsInvalidData(&pgconn.PgError{Code: "22P05"}))
	assert.True(t, dberr.IsInvalidData(fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: "23503"})))
	assert.False(t, dberr.IsInvalidData(&pgconn.PgError{Code: "40P01"})) // deadlock
	assert.False(t, dberr.IsInvalidData(&pgconn.PgError{Code: "08006"})) // connection failure
	assert.False(t, dberr.IsInvalidData(fmt.Errorf("connection reset")))
	assert.False(t, dberr.IsInvalidData(nil))
	assert.Equal(t, "22001", dberr.Code(&pgconn.PgError{Code: "22001"}))
}

func TestClassifiesTranslatedErrors(t *testing.T) {
	assert.True(t, dberr.IsDuplicateKey(gorm.ErrDuplicatedKey))
	assert.True(t, dberr.IsForeignKeyViolation(gorm.ErrForeignKeyViolated))
	assert.False(t, dberr.IsDuplicateKey(nil))
	assert.False(t, dberr.IsForeignKeyViolation(fmt.Errorf("unrelated")))
}

func TestClassifiesLockConflicts(t *testing.T) {
	for _, code := range []string{"40P01", "40001", "55P03"} {
		assert.True(t, dberr.IsLockConflict(fmt.Errorf("tx: %w", &pgconn.PgError{Code: code})), code)
	}
	assert.False(t, dberr.IsLockConflict(&pgconn.PgError{Code: "23505"}))
	assert.False(t, dberr.IsLockConflict(nil))
	assert.False(t, dberr.IsLockConflict(fmt.Errorf("unrelated")))

	// A second writer with no busy timeout gets SQLITE_BUSY while the first holds the write lock.
	path := filepath.Join(t.TempDir(), "amp.db")
	first, err := gorm.Open(sqlitedialect.Open("file:"+path), &gorm.Config{})
	require.NoError(t, err)
	second, err := gorm.Open(sqlitedialect.Open("file:"+path+"?_pragma=busy_timeout(0)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := first.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1) // BEGIN and ROLLBACK must reach the same connection
	require.NoError(t, first.Exec("CREATE TABLE t (id INTEGER)").Error)
	require.NoError(t, first.Exec("BEGIN IMMEDIATE").Error)
	busy := second.Exec("INSERT INTO t (id) VALUES (1)").Error
	require.Error(t, busy)
	assert.True(t, dberr.IsLockConflict(fmt.Errorf("wrapped: %w", busy)))
	assert.False(t, dberr.IsDuplicateKey(busy))
	require.NoError(t, first.Exec("ROLLBACK").Error)
}
