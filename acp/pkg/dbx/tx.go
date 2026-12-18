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

package dbx

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// The transaction steps that differ by database (schema rule 10). Each branches on the GORM dialect's name.
const (
	postgres  = "postgres"
	sqlServer = "sqlserver"
)

// ErrTxEnded is a transaction the database ended on its own, after an error inside it: SQL Server rolls back the
// whole transaction for a deadlock victim, a cancelled statement and some other errors. Nothing of it is left to
// undo, and no statement may run on it again; the caller fails with the error that ended it.
var ErrTxEnded = errors.New("the database ended the transaction")

// BoundStatements limits each of tx's statements to the time left before deadline. A cancelled statement loses the
// transaction on PostgreSQL (it closes the connection) and on SQL Server (the driver marks the connection bad), so
// each database bounds them itself as far as it can:
//   - PostgreSQL's statement_timeout bounds any statement, and cancelStatements is false: the caller must not cancel
//     their context.
//   - SQL Server has no statement timeout, only LOCK_TIMEOUT, which bounds the wait for a lock, the usual way a
//     statement hangs. The statement then fails and the transaction stays usable. cancelStatements is true, as the
//     backstop for any other hang, which then ends the whole transaction.
//   - SQLite has no server-side limit; cancelStatements is true, and cancelling only interrupts the statement.
func BoundStatements(tx *gorm.DB, deadline time.Time) (cancelStatements bool, err error) {
	ms := max(time.Until(deadline).Milliseconds(), 1)
	switch tx.Name() {
	case postgres:
		return false, tx.Exec(fmt.Sprintf("SET LOCAL statement_timeout = %d", ms)).Error
	case sqlServer:
		return true, tx.Exec(fmt.Sprintf("SET LOCK_TIMEOUT %d", ms)).Error
	}
	return true, nil
}

// UnboundStatements clears what BoundStatements set, for the rest of the transaction.
func UnboundStatements(tx *gorm.DB) error {
	switch tx.Name() {
	case postgres:
		return tx.Exec("SET LOCAL statement_timeout TO DEFAULT").Error
	case sqlServer:
		return tx.Exec("SET LOCK_TIMEOUT -1").Error
	}
	return nil
}

// ReleaseSavepoint keeps the writes made since the savepoint and forgets it. SQL Server has no release: its
// savepoints end with the transaction.
func ReleaseSavepoint(tx *gorm.DB, name string) error {
	if tx.Name() == sqlServer {
		return nil
	}
	return tx.Exec("RELEASE SAVEPOINT " + name).Error
}

// RollbackToSavepoint undoes the writes made since the savepoint, after an error, and leaves the transaction usable.
// On SQL Server it first checks that the transaction is still open and committable: when the error ended it, it
// returns ErrTxEnded and runs nothing more on it.
func RollbackToSavepoint(tx *gorm.DB, name string) error {
	if tx.Name() == sqlServer {
		var state int
		if err := tx.Raw("SELECT XACT_STATE()").Scan(&state).Error; err != nil {
			return fmt.Errorf("%w: %w", ErrTxEnded, err)
		}
		if state != 1 {
			return fmt.Errorf("%w (XACT_STATE %d)", ErrTxEnded, state)
		}
	}
	return tx.RollbackTo(name).Error
}

// ReadSnapshot runs fn, which only reads, in a transaction whose reads all see one snapshot: REPEATABLE READ,
// read-only, on PostgreSQL; SNAPSHOT on SQL Server (whose driver has no read-only transactions; the database must
// allow snapshot isolation). SQL Server keeps a session's isolation level after its transaction ends, so the
// transaction runs on a connection of its own, set back to READ COMMITTED before the pool reuses it. On SQLite a
// transaction already reads one snapshot, but the configured ones take the writer's turn, so fn runs in a plain
// BEGIN on a connection of its own and never holds up a writer.
func ReadSnapshot(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	switch db.Name() {
	case postgres:
		return db.Transaction(fn, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	case sqlServer:
		return onOwnConn(db, func(ctx context.Context, conn *sql.Conn) error {
			defer resetIsolation(conn)
			tx, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSnapshot})
			if err != nil {
				return fmt.Errorf("beginning a read snapshot: %w", err)
			}
			defer func() { _ = tx.Rollback() }()
			if err := fn(reader(ctx, db, tx)); err != nil {
				return err
			}
			return tx.Commit()
		})
	}
	return onOwnConn(db, func(ctx context.Context, conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, "BEGIN DEFERRED"); err != nil {
			return fmt.Errorf("beginning a read snapshot: %w", err)
		}
		defer func() { _, _ = conn.ExecContext(context.Background(), "ROLLBACK") }()
		return fn(reader(ctx, db, conn))
	})
}

// isolationResetTimeout bounds setting a connection back to READ COMMITTED after a snapshot read. It runs after the
// caller's context may have ended, so it has a deadline of its own.
const isolationResetTimeout = 5 * time.Second

// resetIsolation sets conn back to READ COMMITTED before the pool reuses it, or, when that fails, has the pool discard
// it instead of handing out a connection still in SNAPSHOT.
func resetIsolation(conn *sql.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), isolationResetTimeout)
	defer cancel()
	if _, err := conn.ExecContext(ctx, "SET TRANSACTION ISOLATION LEVEL READ COMMITTED"); err != nil {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	}
}

// onOwnConn runs fn on a connection of db's pool that nothing else uses meanwhile.
func onOwnConn(db *gorm.DB, fn func(ctx context.Context, conn *sql.Conn) error) error {
	ctx := db.Statement.Context
	pool, err := db.DB()
	if err != nil {
		return fmt.Errorf("opening a read snapshot: %w", err)
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		return fmt.Errorf("opening a read connection: %w", err)
	}
	defer func() { _ = conn.Close() }()
	return fn(ctx, conn)
}

// reader is db running its statements on conn.
func reader(ctx context.Context, db *gorm.DB, conn gorm.ConnPool) *gorm.DB {
	r := db.Session(&gorm.Session{NewDB: true, Context: ctx})
	r.Statement.ConnPool = conn
	return r
}
