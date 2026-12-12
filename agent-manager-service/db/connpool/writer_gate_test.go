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
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

func gatedPool(t *testing.T, wait time.Duration) (*connPool, string) {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "g.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	sqlDB, err := sql.Open(sqlitedialect.DriverName, dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	_, err = sqlDB.Exec("CREATE TABLE t (id INTEGER)")
	require.NoError(t, err)
	return New(sqlDB, RetryParams{MaxRetries: 0}, WithWriterGate(wait)).(*connPool), dsn
}

func begin(t *testing.T, p *connPool) gorm.TxCommitter {
	t.Helper()
	tx, err := p.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	return tx.(gorm.TxCommitter)
}

func TestWriterGateIsFIFO(t *testing.T) {
	p, _ := gatedPool(t, 5*time.Second)
	first := begin(t, p)

	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	for _, name := range []string{"second", "third"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tx := begin(t, p)
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			require.NoError(t, tx.Commit())
		}()
		time.Sleep(50 * time.Millisecond) // second queues before third
	}
	require.NoError(t, first.Commit())
	wg.Wait()
	assert.Equal(t, []string{"second", "third"}, order)
}

func TestWriterGateReleasesOnRollback(t *testing.T) {
	p, _ := gatedPool(t, time.Second)
	require.NoError(t, begin(t, p).Rollback())
	require.NoError(t, begin(t, p).Commit())
}

func TestWriterGateTimesOut(t *testing.T) {
	p, _ := gatedPool(t, 50*time.Millisecond)
	held := begin(t, p)
	_, err := p.BeginTx(context.Background(), nil)
	require.ErrorIs(t, err, ErrWriterBusy)
	require.NoError(t, held.Commit())
}

func TestWriterGateStopsWhenTheContextEnds(t *testing.T) {
	p, _ := gatedPool(t, 5*time.Second)
	held := begin(t, p)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := p.BeginTx(ctx, nil)
	require.True(t, errors.Is(err, ErrWriterBusy) || errors.Is(err, context.DeadlineExceeded), err)
	require.NoError(t, held.Commit())
}

// A user's save completes while an import runs a long series of short write transactions.
func TestUserSaveCompletesDuringLongImport(t *testing.T) {
	p, dsn := gatedPool(t, 5*time.Second)
	db, err := gorm.Open(&sqlitedialect.Dialector{DSN: dsn, Conn: p}, &gorm.Config{ConnPool: p})
	require.NoError(t, err)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 500 {
			_ = db.Transaction(func(tx *gorm.DB) error { return tx.Exec("INSERT INTO t (id) VALUES (?)", i).Error })
		}
	}()
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	err = db.Transaction(func(tx *gorm.DB) error { return tx.Exec("INSERT INTO t (id) VALUES (-1)").Error })
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 5*time.Second)
	<-done
}
