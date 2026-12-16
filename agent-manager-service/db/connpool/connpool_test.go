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

package connpool

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// A statement skipped because its context ended reports that, rather than a nil result and no error.
func TestCancelledContextIsAnError(t *testing.T) {
	sqlDB, err := sql.Open(sqlitedialect.DriverName, "file:"+filepath.Join(t.TempDir(), "c.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	pool := New(sqlDB, RetryParams{MaxRetries: 1}).(*connPool)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err = pool.ExecContext(ctx, "SELECT 1")
	assert.ErrorIs(t, err, context.Canceled)
	_, err = pool.QueryContext(ctx, "SELECT 1")
	assert.ErrorIs(t, err, context.Canceled)
	row := pool.QueryRowContext(ctx, "SELECT 1")
	require.NotNil(t, row)
	assert.ErrorIs(t, row.Err(), context.Canceled)
	_, err = pool.BeginTx(ctx, nil)
	assert.ErrorIs(t, err, context.Canceled)
}

// Times are sent in UTC; on SQL Server they are also truncated to the microsecond, as PostgreSQL's driver does,
// rather than left for the server to round up.
func TestNormalizeTimes(t *testing.T) {
	at := time.Date(2026, 12, 15, 17, 29, 34, 812345999, time.FixedZone("IST", 19800))
	got := normalize([]interface{}{at, &at}, argConv{})
	assert.Equal(t, at.UTC(), got[0])
	assert.Equal(t, 812345999, got[0].(time.Time).Nanosecond(), "kept as is")
	got = normalize([]interface{}{at, &at}, argConv{microseconds: true})
	want := time.Date(2026, 12, 15, 11, 59, 34, 812345000, time.UTC)
	assert.Equal(t, want, got[0])
	assert.Equal(t, want, *got[1].(*time.Time))
	assert.Equal(t, 812345999, at.Nanosecond(), "the caller's time is unchanged")
}
