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

package dbx_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db/connpool"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

func retryDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlitedialect.Open("file:"+filepath.Join(t.TempDir(), "amp.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec("CREATE TABLE t (id INTEGER)").Error)
	return db
}

func count(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Table("t").Count(&n).Error)
	return n
}

var deadlock = &pgconn.PgError{Code: "40P01"}

func TestRetryableMatchesLockConflicts(t *testing.T) {
	assert.True(t, dbx.Retryable(fmt.Errorf("tx: %w", deadlock)))
	assert.True(t, dbx.Retryable(fmt.Errorf("begin: %w", connpool.ErrWriterBusy)))
	assert.False(t, dbx.Retryable(errors.New("boom")))
	assert.False(t, dbx.Retryable(nil))
}

func TestRetryTxRerunsTheWholeTransaction(t *testing.T) {
	db := retryDB(t)
	calls := 0
	err := dbx.RetryTx(context.Background(), db, func(tx *gorm.DB) error {
		calls++
		if err := tx.Exec("INSERT INTO t (id) VALUES (?)", calls).Error; err != nil {
			return err
		}
		if calls < 3 {
			return deadlock
		}
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, 3, calls)
	assert.Equal(t, int64(1), count(t, db), "only the last run commits")
}

func TestRetryTxStopsAfterThreeAttempts(t *testing.T) {
	db := retryDB(t)
	calls := 0
	err := dbx.RetryTx(context.Background(), db, func(tx *gorm.DB) error {
		calls++
		return deadlock
	})
	require.ErrorIs(t, err, deadlock)
	assert.Equal(t, 3, calls)
}

func TestRetryTxDoesNotRetryOtherErrors(t *testing.T) {
	db := retryDB(t)
	boom := errors.New("boom")
	calls := 0
	err := dbx.RetryTx(context.Background(), db, func(tx *gorm.DB) error {
		calls++
		return boom
	})
	require.ErrorIs(t, err, boom)
	assert.Equal(t, 1, calls)
}

func TestRetryTxStopsWhenTheContextEnds(t *testing.T) {
	db := retryDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	err := dbx.RetryTx(ctx, db, func(tx *gorm.DB) error {
		calls++
		cancel()
		return deadlock
	})
	require.Error(t, err)
	assert.Equal(t, 1, calls)
}
