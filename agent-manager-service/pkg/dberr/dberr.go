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

// Package dberr classifies database errors the same way on every supported database. It inspects the driver's
// error without replacing it, so callers can still read driver detail when they need it.
package dberr

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// IsDuplicateKey reports a unique or primary key violation.
func IsDuplicateKey(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	if code, ok := postgresCode(err); ok {
		return code == "23505"
	}
	if code, ok := sqliteCode(err); ok {
		return code == sqlite3.SQLITE_CONSTRAINT_UNIQUE || code == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY
	}
	return false
}

// IsForeignKeyViolation reports a write or delete that breaks a foreign key.
func IsForeignKeyViolation(err error) bool {
	if errors.Is(err, gorm.ErrForeignKeyViolated) {
		return true
	}
	if code, ok := postgresCode(err); ok {
		return code == "23503"
	}
	if code, ok := sqliteCode(err); ok {
		return code == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY
	}
	return false
}

// IsInvalidData reports a write the database refuses for its data, which a retry never fixes: a value it
// cannot store (too long, out of range, text it cannot hold) or a broken constraint. Any other error, a
// connection or a busy database, is transient. It recognizes PostgreSQL errors only.
func IsInvalidData(err error) bool {
	code, ok := postgresCode(err)
	// Classes 22, data exception, and 23, integrity constraint violation.
	return ok && (strings.HasPrefix(code, "22") || strings.HasPrefix(code, "23"))
}

// Code is PostgreSQL's SQLSTATE of err, for a log that must not repeat the data; empty for any other error.
func Code(err error) string {
	code, _ := postgresCode(err)
	return code
}

// IsLockConflict reports a failure caused by another transaction holding a lock: a deadlock, a serialization
// failure or a lock wait that gave up on PostgreSQL, and a busy or locked database on SQLite. Re-running the whole
// transaction may succeed; re-running one statement inside it does not.
func IsLockConflict(err error) bool {
	if code, ok := postgresCode(err); ok {
		return code == "40P01" || code == "40001" || code == "55P03"
	}
	if code, ok := sqliteCode(err); ok {
		primary := code & 0xff
		return primary == sqlite3.SQLITE_BUSY || primary == sqlite3.SQLITE_LOCKED
	}
	return false
}

func postgresCode(err error) (string, bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code, true
	}
	return "", false
}

func sqliteCode(err error) (int, bool) {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		return sqliteErr.Code(), true
	}
	return 0, false
}
