// Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

var WaitFunc = func(d time.Duration) {
	<-time.After(d)
}

type BackoffFunc func(failedCount int) time.Duration

type RetryParams struct {
	MaxRetries  int
	BackoffFunc BackoffFunc
}

// a wrapper to add a retry mechanism to sql.DB methods
type connPool struct {
	*sql.DB
	retryParams RetryParams
	// gate, when set, lets one writer run at a time, in the order they came (see WithWriterGate).
	gate *writerGate
	// conv is how arguments are converted for the driver (see normalize).
	conv argConv
}

// argConv is how normalize converts arguments for the database.
type argConv struct {
	// jsonText sends json.RawMessage arguments as text (see WithJSONAsText).
	jsonText bool
	// microseconds truncates times to the microsecond (see WithMicrosecondTimes).
	microseconds bool
}

// ErrWriterBusy means a transaction waited longer than the writer gate allows for the one before it to end.
var ErrWriterBusy = errors.New("database is locked: another transaction held the write lock too long")

// Option configures the pool.
type Option func(*connPool)

// WithWriterGate lets one transaction run at a time and hands the turn to waiting transactions in the order they
// began, each waiting at most wait. SQLite has one writer and every transaction here takes the write lock when it
// begins, so this changes nothing but the order: SQLite's own busy handler polls without a queue, and a loop of
// short transactions can keep winning the lock until another writer's busy timeout runs out.
func WithWriterGate(wait time.Duration) Option {
	return func(c *connPool) {
		c.gate = &writerGate{wait: wait}
	}
}

// WithJSONAsText sends json.RawMessage arguments as text. They are bytes in Go, which SQL Server takes as binary and
// converts to text as UTF-16, so a JSON column refuses them.
func WithJSONAsText() Option {
	return func(c *connPool) {
		c.conv.jsonText = true
	}
}

// WithMicrosecondTimes truncates time arguments to the microsecond, the precision the schema stores. SQL Server rounds
// a more precise time to its column's precision, so a time stored and then compared with the one it came from could
// read as later than it; PostgreSQL's driver truncates, and this does the same.
func WithMicrosecondTimes() Option {
	return func(c *connPool) {
		c.conv.microseconds = true
	}
}

var (
	_ gorm.ConnPool         = &connPool{}
	_ gorm.GetDBConnector   = &connPool{}
	_ gorm.ConnPoolBeginner = &connPool{}
	_ gorm.TxCommitter      = &txPool{}
)

func New(db *sql.DB, retryParams RetryParams, opts ...Option) gorm.ConnPool {
	if retryParams.BackoffFunc == nil {
		slog.Info("setting default backoff function", "log_type", "connPool")
		retryParams.BackoffFunc = func(failedCount int) time.Duration {
			return time.Millisecond * 200
		}
	}
	c := &connPool{DB: db, retryParams: retryParams}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func (c *connPool) GetDBConn() (*sql.DB, error) {
	return c.DB, nil
}

func (c *connPool) Conn(ctx context.Context) (*sql.Conn, error) {
	slog.Debug("connPool:Conn", "log_type", "connPool")
	return c.DB.Conn(ctx)
}

// BeginTx returns the transaction wrapped, so its statements get the same argument handling as the pool's.
func (c *connPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	slog.Debug("connPool:BeginTx", "log_type", "connPool", "opts", opts)
	release, err := c.takeTurn(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := c.beginTx(ctx, opts)
	if err != nil {
		release()
		return nil, err
	}
	return &txPool{Tx: tx, db: c.DB, release: release, conv: c.conv}, nil
}

// isWrite reports a statement that writes, which waits for the writer gate like a transaction does. Reads run
// alongside a writer under WAL and never wait.
func isWrite(query string) bool {
	q := strings.TrimSpace(query)
	for _, verb := range []string{"INSERT", "UPDATE", "DELETE", "REPLACE"} {
		if len(q) >= len(verb) && strings.EqualFold(q[:len(verb)], verb) {
			return true
		}
	}
	return false
}

// takeTurn waits for the writer gate, when there is one, and returns the function that hands the turn on.
func (c *connPool) takeTurn(ctx context.Context) (func(), error) {
	if c.gate == nil {
		return func() {}, nil
	}
	return c.gate.take(ctx)
}

// Test hooks: queued runs once a writer has its place in the queue, admitted once it holds the turn.
var (
	testHookQueued   func(ctx context.Context)
	testHookAdmitted func(ctx context.Context)
)

// writerGate hands one turn at a time to writers in the order they came: a writer that finds the turn taken
// joins the queue, and the writer ending its turn hands it to the head of the queue.
type writerGate struct {
	mu    sync.Mutex
	held  bool
	queue []chan struct{}
	wait  time.Duration
}

func (g *writerGate) take(ctx context.Context) (func(), error) {
	g.mu.Lock()
	if !g.held && len(g.queue) == 0 {
		g.held = true
		g.mu.Unlock()
		return g.admitted(ctx), nil
	}
	turn := make(chan struct{})
	g.queue = append(g.queue, turn)
	g.mu.Unlock()
	if testHookQueued != nil {
		testHookQueued(ctx)
	}

	timer := time.NewTimer(g.wait)
	defer timer.Stop()
	var err error
	select {
	case <-turn:
		return g.admitted(ctx), nil
	case <-timer.C:
		err = ErrWriterBusy
	case <-ctx.Done():
		err = fmt.Errorf("%w: %w", ErrWriterBusy, ctx.Err())
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for i, t := range g.queue {
		if t == turn {
			g.queue = append(g.queue[:i], g.queue[i+1:]...)
			return nil, err
		}
	}
	// The turn was handed to this writer as it gave up: hand it on.
	g.passLocked()
	return nil, err
}

// admitted returns the function that ends the turn, once.
func (g *writerGate) admitted(ctx context.Context) func() {
	if testHookAdmitted != nil {
		testHookAdmitted(ctx)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.passLocked()
		})
	}
}

// passLocked hands the turn to the head of the queue, or frees it.
func (g *writerGate) passLocked() {
	if len(g.queue) == 0 {
		g.held = false
		return
	}
	next := g.queue[0]
	g.queue = g.queue[1:]
	close(next)
}

func (c *connPool) beginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	var tx *sql.Tx
	var err error
	retryErr := c.retry(ctx, "BeginTx", func() error {
		// `tx` contains *sql.DB, retries won't work for queries run on `tx`
		tx, err = c.DB.BeginTx(ctx, opts)
		return err
	})
	if err == nil {
		err = retryErr
	}
	if err != nil {
		return nil, err
	}
	return tx, nil
}

func (c *connPool) PrepareContext(ctx context.Context, query string) (stmt *sql.Stmt, err error) {
	slog.Debug("connPool:PrepareContext", "log_type", "connPool", "query", query)
	retryErr := c.retry(ctx, "PrepareContext", func() error {
		// `stmt` contains *sql.DB, retries won't work for queries run on `stmt`
		stmt, err = c.DB.PrepareContext(ctx, query)
		return err
	})
	if err == nil {
		err = retryErr
	}
	return stmt, err
}

func (c *connPool) ExecContext(ctx context.Context, query string, args ...interface{}) (result sql.Result, err error) {
	slog.Debug("connPool:ExecContext", "log_type", "connPool", "query", query)
	release, err := c.takeTurn(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	retryErr := c.retry(ctx, "ExecContext", func() error {
		result, err = c.DB.ExecContext(ctx, query, normalize(args, c.conv)...)
		return err
	})
	if err == nil {
		err = retryErr
	}
	return result, err
}

func (c *connPool) QueryContext(ctx context.Context, query string, args ...interface{}) (rows *sql.Rows, err error) {
	slog.Debug("connPool:QueryContext", "log_type", "connPool", "query", query)
	if isWrite(query) {
		release, err := c.takeTurn(ctx)
		if err != nil {
			return nil, err
		}
		// The statement has run once its rows are read; a write's RETURNING rows are few and read at once.
		defer release()
	}
	retryErr := c.retry(ctx, "QueryContext", func() error {
		rows, err = c.DB.QueryContext(ctx, query, normalize(args, c.conv)...)
		return err
	})
	if err == nil {
		err = retryErr
	}
	return rows, err
}

func (c *connPool) QueryRowContext(ctx context.Context, query string, args ...interface{}) (val *sql.Row) {
	slog.Debug("connPool:QueryRowContext", "log_type", "connPool", "query", query)
	if isWrite(query) {
		release, err := c.takeTurn(ctx)
		if err == nil {
			defer release()
		} else {
			// A sql.Row can carry only the error of its own query, so a write that did not get its turn runs
			// anyway, and SQLite's busy handler reports the conflict as a lock error, as it did before the gate.
			// It waits at most twice the gate's wait in all: SQLite's busy timeout, which the gate's wait
			// matches, reports the conflict first whenever a connection is free.
			bounded, cancel := context.WithTimeout(ctx, 2*c.gate.wait)
			time.AfterFunc(2*c.gate.wait, cancel)
			ctx = bounded
		}
	}
	_ = c.retry(ctx, "QueryRowContext", func() error {
		val = c.DB.QueryRowContext(ctx, query, normalize(args, c.conv)...)
		return val.Err()
	})
	if val == nil {
		// Never run because ctx ended: the row carries ctx's error.
		val = c.DB.QueryRowContext(ctx, query, normalize(args, c.conv)...)
	}
	return val
}

// retry runs op until it succeeds, fails for good or the retries run out. It returns ctx's error when ctx ends before
// op ran, so a caller never mistakes a skipped operation for one that succeeded with no result.
func (c *connPool) retry(ctx context.Context, fn string, op func() error) error {
	var err error
	maxAttempts := c.retryParams.MaxRetries + 1
	for attempts := 1; attempts <= maxAttempts; attempts++ {
		// Check context before attempting operation
		select {
		// Context was cancelled (timeout/user cancellation)
		case <-ctx.Done():
			slog.Warn("connPool operation canceled",
				"log_type", "connPool",
				"fn", fn,
				"context_error", ctx.Err())
			if err == nil {
				err = ctx.Err()
			}
			return err
		default:
		}

		err = op()
		if err == nil || !isRetryableError(err) {
			return err
		}

		slog.Error("connPool operation failed",
			"log_type", "connPool",
			"error", err,
			"attempt", attempts,
			"fn", fn)

		if attempts < maxAttempts {
			backoffDuration := c.retryParams.BackoffFunc(attempts)

			select {
			case <-time.After(backoffDuration):
				// Wait completed, continue to next retry
			case <-ctx.Done():
				slog.Warn("connPool operation canceled during backoff",
					"log_type", "connPool",
					"fn", fn,
					"context_error", ctx.Err())
				return err
			}
		}
	}
	return err
}

func isRetryableError(err error) bool {
	msg := err.Error()
	// read tcp 172.17.1.242:33978->172.17.64.21:1433: i/o timeout
	if strings.Contains(msg, "read tcp") && strings.Contains(msg, "i/o timeout") {
		return true
	}
	for _, s := range []string{dbIsTimeout, dbIsClosed, dbIsFailedRPC} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// https://github.com/wso2-enterprise/choreo-connect-global-adapter/pull/201/files
const (
	dbIsClosed    = "is closed"
	dbIsTimeout   = "timed out"
	dbIsFailedRPC = "failed to send RPC"
)

// txPool is a transaction begun on the pool.
type txPool struct {
	*sql.Tx
	db      *sql.DB
	release func()
	conv    argConv
}

// Commit ends the transaction and hands the writer turn on.
func (t *txPool) Commit() error {
	defer t.release()
	return t.Tx.Commit()
}

// Rollback ends the transaction and hands the writer turn on.
func (t *txPool) Rollback() error {
	defer t.release()
	return t.Tx.Rollback()
}

func (t *txPool) GetDBConn() (*sql.DB, error) { return t.db, nil }

func (t *txPool) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	return t.Tx.ExecContext(ctx, query, normalize(args, t.conv)...)
}

func (t *txPool) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	return t.Tx.QueryContext(ctx, query, normalize(args, t.conv)...)
}

func (t *txPool) QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row {
	return t.Tx.QueryRowContext(ctx, query, normalize(args, t.conv)...)
}

// normalize converts arguments before they reach the driver. Times become UTC: every database stores the same instant
// either way, but SQLite keeps times as text with their offset and compares them as text, which orders correctly only
// when every value is in one zone. conv may also truncate times to the microsecond (WithMicrosecondTimes) and turn
// json.RawMessage into text (WithJSONAsText); a nil one stays NULL.
func normalize(args []interface{}, conv argConv) []interface{} {
	out := args
	for i, arg := range args {
		var norm interface{}
		switch v := arg.(type) {
		case time.Time:
			norm = conv.time(v)
		case *time.Time:
			if v == nil {
				continue
			}
			u := conv.time(*v)
			norm = &u
		case json.RawMessage:
			if !conv.jsonText {
				continue
			}
			if v != nil {
				norm = string(v)
			}
		default:
			continue
		}
		if &out[0] == &args[0] {
			out = append([]interface{}(nil), args...)
		}
		out[i] = norm
	}
	return out
}

func (c argConv) time(t time.Time) time.Time {
	t = t.UTC()
	if c.microseconds {
		t = t.Truncate(time.Microsecond)
	}
	return t
}
