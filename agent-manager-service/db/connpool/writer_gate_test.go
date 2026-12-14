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
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

func gatedPool(t *testing.T, wait time.Duration) (*connPool, string) {
	t.Helper()
	return gatedPoolBusy(t, wait, 5000)
}

// gatedPoolBusy is gatedPool whose connections wait busyMS for SQLite's write lock.
func gatedPoolBusy(t *testing.T, wait time.Duration, busyMS int) (*connPool, string) {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "g.db") + fmt.Sprintf("?_pragma=busy_timeout(%d)", busyMS) +
		"&_pragma=journal_mode(WAL)&_txlock=immediate"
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

type labelKey struct{}

func labelled(name string) context.Context {
	return context.WithValue(context.Background(), labelKey{}, name)
}

// watchGate records the order writers are admitted in, while each holds the turn, and returns a function that
// waits until the named writer has its place in the queue.
func watchGate(t *testing.T) (admitted func() []string, queued func(name string)) {
	t.Helper()
	var mu sync.Mutex
	var order []string
	waiting := map[string]chan struct{}{}
	signal := func(name string) chan struct{} {
		mu.Lock()
		defer mu.Unlock()
		if waiting[name] == nil {
			waiting[name] = make(chan struct{})
		}
		return waiting[name]
	}
	testHookQueued = func(ctx context.Context) {
		if name, ok := ctx.Value(labelKey{}).(string); ok {
			close(signal(name))
		}
	}
	testHookAdmitted = func(ctx context.Context) {
		if name, ok := ctx.Value(labelKey{}).(string); ok {
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
		}
	}
	t.Cleanup(func() { testHookQueued, testHookAdmitted = nil, nil })
	return func() []string {
			mu.Lock()
			defer mu.Unlock()
			return append([]string(nil), order...)
		}, func(name string) {
			select {
			case <-signal(name):
			case <-time.After(5 * time.Second):
				t.Fatalf("%s never joined the queue", name)
			}
		}
}

func TestWriterGateIsFIFO(t *testing.T) {
	p, _ := gatedPool(t, 5*time.Second)
	admitted, queued := watchGate(t)
	first := begin(t, p)

	var wg sync.WaitGroup
	for _, name := range []string{"second", "third"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tx, err := p.BeginTx(labelled(name), nil)
			if assert.NoError(t, err) {
				assert.NoError(t, tx.(gorm.TxCommitter).Commit())
			}
		}()
		queued(name) // second has its place before third asks
	}
	require.NoError(t, first.Commit())
	wg.Wait()
	assert.Equal(t, []string{"second", "third"}, admitted())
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

// A write outside a transaction takes its turn too: most writes are single statements with no transaction.
func TestPlainWriteWaitsItsTurn(t *testing.T) {
	p, _ := gatedPool(t, 5*time.Second)
	held := begin(t, p)
	done := make(chan error, 1)
	go func() {
		_, err := p.ExecContext(context.Background(), "INSERT INTO t (id) VALUES (1)")
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the write ran while a transaction held the turn: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, held.Commit())
	require.NoError(t, <-done)
}

// A write returned through a query (INSERT ... RETURNING) waits as well; a read does not.
func TestQueriedWriteWaitsAndReadDoesNot(t *testing.T) {
	p, _ := gatedPool(t, 50*time.Millisecond)
	held := begin(t, p)
	rows, err := p.QueryContext(context.Background(), "SELECT count(*) FROM t")
	require.NoError(t, err, "a read never waits for the writer turn")
	require.NoError(t, rows.Close())
	_, err = p.QueryContext(context.Background(), "  insert INTO t (id) VALUES (2) RETURNING id")
	require.ErrorIs(t, err, ErrWriterBusy)
	require.NoError(t, held.Commit())
}

// A write through QueryRowContext that cannot get its turn reports the lock conflict, which callers retry, and
// not a cancellation, which they do not: a sql.Row cannot carry the writer gate's own error.
func TestQueriedRowWriteThatWaitsTooLongIsALockConflict(t *testing.T) {
	p, _ := gatedPoolBusy(t, 50*time.Millisecond, 50)
	held := begin(t, p)
	var id int
	err := p.QueryRowContext(context.Background(), "INSERT INTO t (id) VALUES (4) RETURNING id").Scan(&id)
	require.Error(t, err)
	assert.NotErrorIs(t, err, context.Canceled)
	assert.True(t, dberr.IsLockConflict(err), "a lock conflict, got %v", err)
	require.NoError(t, held.Commit())
}

// A row write that misses its turn does not wait without bound for a connection either: with one connection,
// held by the transaction ahead of it, it fails within the gate's wait.
func TestQueriedRowWriteDoesNotWaitForAConnectionForever(t *testing.T) {
	p, _ := gatedPoolBusy(t, 50*time.Millisecond, 50)
	p.SetMaxOpenConns(1)
	held := begin(t, p)
	done := make(chan error, 1)
	go func() {
		var id int
		done <- p.QueryRowContext(context.Background(), "INSERT INTO t (id) VALUES (5) RETURNING id").Scan(&id)
	}()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("the write waited for a connection without bound")
	}
	require.NoError(t, held.Commit())
}

// Plain writes and transactions share one queue, served in arrival order.
func TestWritesAndTransactionsShareOneQueue(t *testing.T) {
	p, _ := gatedPool(t, 5*time.Second)
	admitted, queued := watchGate(t)
	first := begin(t, p)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := p.ExecContext(labelled("plain write"), "INSERT INTO t (id) VALUES (3)")
		assert.NoError(t, err)
	}()
	queued("plain write")
	go func() {
		defer wg.Done()
		tx, err := p.BeginTx(labelled("transaction"), nil)
		if assert.NoError(t, err) {
			assert.NoError(t, tx.(gorm.TxCommitter).Commit())
		}
	}()
	queued("transaction")
	require.NoError(t, first.Commit())
	wg.Wait()
	assert.Equal(t, []string{"plain write", "transaction"}, admitted())
}

// A writer that gives up waiting leaves the queue, and the turn still reaches the one behind it.
func TestWriterGateSkipsAWriterThatGaveUp(t *testing.T) {
	p, _ := gatedPool(t, 5*time.Second)
	admitted, queued := watchGate(t)
	first := begin(t, p)

	ctx, cancel := context.WithCancel(labelled("impatient"))
	gaveUp := make(chan error, 1)
	go func() {
		_, err := p.BeginTx(ctx, nil)
		gaveUp <- err
	}()
	queued("impatient")
	done := make(chan error, 1)
	go func() {
		tx, err := p.BeginTx(labelled("patient"), nil)
		if err == nil {
			err = tx.(gorm.TxCommitter).Commit()
		}
		done <- err
	}()
	queued("patient")
	cancel()
	require.ErrorIs(t, <-gaveUp, ErrWriterBusy)
	require.NoError(t, first.Commit())
	require.NoError(t, <-done)
	assert.Equal(t, []string{"patient"}, admitted())
}
