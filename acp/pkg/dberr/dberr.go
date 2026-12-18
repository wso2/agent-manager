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
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	mssql "github.com/microsoft/go-mssqldb"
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
	if e, ok := sqlserverError(err); ok {
		return e.Number == 2627 || e.Number == 2601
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
	if e, ok := sqlserverError(err); ok {
		// 547 is any of the three: an insert or update naming a missing parent (FOREIGN KEY), a delete of a parent
		// still referenced (REFERENCE), or a failed CHECK.
		return e.Number == 547 && (strings.Contains(e.Message, "FOREIGN KEY constraint") || strings.Contains(e.Message, "REFERENCE constraint"))
	}
	if code, ok := sqliteCode(err); ok {
		return code == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY
	}
	return false
}

// IsInvalidData reports a write the database refuses for its data, which a retry never fixes: a value it
// cannot store (too long, out of range, text it cannot hold) or a broken constraint. Any other error, a
// connection or a busy database, is transient. It recognizes PostgreSQL and SQL Server errors.
func IsInvalidData(err error) bool {
	if e, ok := sqlserverError(err); ok {
		switch e.Number {
		// Integrity: duplicate key, foreign key or CHECK, NULL into NOT NULL.
		case 2627, 2601, 547, 515:
			return true
		// Data: truncated string (2628, 8152), conversion failure (245), arithmetic overflow (8114).
		case 2628, 8152, 245, 8114:
			return true
		}
		return false
	}
	code, ok := postgresCode(err)
	// Classes 22, data exception, and 23, integrity constraint violation.
	return ok && (strings.HasPrefix(code, "22") || strings.HasPrefix(code, "23"))
}

// IsUntranslatableText reports PostgreSQL refusing text it cannot represent: a \u0000 escape or invalid UTF-8. SQL
// Server's NVARCHAR holds any Unicode text, so it never refuses text this way.
func IsUntranslatableText(err error) bool {
	code, ok := postgresCode(err)
	return ok && (code == "22P05" || code == "22021")
}

// Code is the database's code for err, for a log that must not repeat the data: PostgreSQL's SQLSTATE or SQL Server's
// error number; empty for any other error.
func Code(err error) string {
	if e, ok := sqlserverError(err); ok {
		return strconv.Itoa(int(e.Number))
	}
	code, _ := postgresCode(err)
	return code
}

// sqlServerConstraint finds the constraint or index a SQL Server message names: quoted with ' after "constraint" or
// "index" (2627, 2601), or with " (547).
var sqlServerConstraint = regexp.MustCompile(`(?:constraint|index) ['"]([^'"]+)['"]`)

// ConstraintName is the name of the constraint (or unique index) err violated, empty when the database doesn't say.
// PostgreSQL reports it; SQL Server names it only in the message. Names in the generated schema come from
// sqlnames.Constraint.
func ConstraintName(err error) string {
	if e, ok := postgresError(err); ok {
		return e.ConstraintName
	}
	if e, ok := sqlserverError(err); ok {
		if m := sqlServerConstraint.FindStringSubmatch(e.Message); m != nil {
			return m[1]
		}
	}
	return ""
}

// IsLockConflict reports a failure caused by another transaction holding a lock: a deadlock, a serialization
// failure or a lock wait that gave up on PostgreSQL, a deadlock (1205) or a snapshot update conflict (3960) on SQL
// Server, and a busy or locked database on SQLite. Re-running the whole transaction may succeed; re-running one
// statement inside it does not. SQL Server's lock timeout (1222) is not one: only dbx.BoundStatements sets one, so it
// is a statement out of time (IsLockTimeout), which running again would only repeat.
func IsLockConflict(err error) bool {
	if e, ok := sqlserverError(err); ok {
		return e.Number == 1205 || e.Number == 3960
	}
	if code, ok := postgresCode(err); ok {
		return code == "40P01" || code == "40001" || code == "55P03"
	}
	if code, ok := sqliteCode(err); ok {
		primary := code & 0xff
		return primary == sqlite3.SQLITE_BUSY || primary == sqlite3.SQLITE_LOCKED
	}
	return false
}

// IsLockTimeout reports a statement that gave up waiting for a lock: SQL Server's LOCK_TIMEOUT (1222) or
// PostgreSQL's lock_timeout (55P03).
func IsLockTimeout(err error) bool {
	if e, ok := sqlserverError(err); ok {
		return e.Number == 1222
	}
	code, ok := postgresCode(err)
	return ok && code == "55P03"
}

func postgresCode(err error) (string, bool) {
	if e, ok := postgresError(err); ok {
		return e.Code, true
	}
	return "", false
}

// postgresError finds a PostgreSQL error in err's chain.
func postgresError(err error) (e *pgconn.PgError, ok bool) {
	ok = errors.As(err, &e)
	return e, ok
}

// sqlserverError finds a SQL Server error in err's chain; the driver returns it as a value, so a pointer is checked
// too.
func sqlserverError(err error) (mssql.Error, bool) {
	var e mssql.Error
	if errors.As(err, &e) {
		return e, true
	}
	var p *mssql.Error
	if errors.As(err, &p) && p != nil {
		return *p, true
	}
	return mssql.Error{}, false
}

func sqliteCode(err error) (int, bool) {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		return sqliteErr.Code(), true
	}
	return 0, false
}
