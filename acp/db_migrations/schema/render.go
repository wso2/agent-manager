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

package schema

import (
	"fmt"
	"sort"
	"strings"
)

// Dialects the baseline is rendered for.
const (
	DialectSQLite    = "sqlite"
	DialectPostgres  = "postgres"
	DialectSQLServer = "sqlserver"
)

// Dialects lists every dialect with a rendered baseline.
var Dialects = []string{DialectSQLite, DialectPostgres, DialectSQLServer}

// sqlServerCollation is set on every SQL Server text column: case-sensitive and exact, as rule 9 asks, whatever the
// database's default collation is.
const sqlServerCollation = "COLLATE Latin1_General_100_BIN2"

// sqlServerCharCollation counts a character outside the Basic Multilingual Plane as one character, for the checks
// that hold text to its size in characters.
const sqlServerCharCollation = "Latin1_General_100_CI_AS_SC"

// maxSQLServerNVarChar is the largest NVARCHAR size short of NVARCHAR(MAX).
const maxSQLServerNVarChar = 4000

// sqlServerNarrowText are the text columns of t that keep NVARCHAR(n) rather than room for two UTF-16 units a
// character: those in a key or index that would pass SQL Server's 1,700-byte limit with its text widened. A key whose
// text all widens fits by that test; one that keeps a column narrow fits as the validator checked it.
func sqlServerNarrowText(t *Table) map[string]bool {
	narrow := map[string]bool{}
	keys := append([][]string{t.PrimaryKey}, t.Unique...)
	keys = append(keys, t.Indexes...)
	for _, k := range keys {
		if 2*SQLServerKeyBytes(t, k)-sqlServerFixedKeyBytes(t, k) <= maxSQLServerKeyBytes {
			continue
		}
		for _, name := range k {
			if c := t.column(name); c != nil && c.Type == TypeText {
				narrow[name] = true
			}
		}
	}
	return narrow
}

// sqlServerFixedKeyBytes is the part of SQLServerKeyBytes that is not text.
func sqlServerFixedKeyBytes(t *Table, cols []string) int {
	n := SQLServerKeyBytes(t, cols)
	for _, name := range cols {
		if c := t.column(name); c != nil && c.Type == TypeText {
			n -= 2 * c.Size
		}
	}
	return n
}

// sqlServerRenderedKeyBytes is SQLServerKeyBytes for the columns as rendered: a widened text column takes four bytes
// a character.
func sqlServerRenderedKeyBytes(t *Table, cols []string) int {
	narrow := sqlServerNarrowText(t)
	n := SQLServerKeyBytes(t, cols)
	for _, name := range cols {
		if c := t.column(name); c != nil && c.Type == TypeText && !narrow[name] {
			n += 2 * c.Size
		}
	}
	return n
}

// sqlServerClusteredKeyLimit is the widest key SQL Server allows in a clustered index; a wider primary key is
// rendered nonclustered (see maxSQLServerKeyBytes).
const sqlServerClusteredKeyLimit = 900

// StatementSeparator ends every statement in rendered DDL, so a runner can split a file without parsing SQL.
const StatementSeparator = ";\n"

// header starts every rendered file.
func header(source string) string {
	return "-- Code generated from " + source + " by `make schema`. DO NOT EDIT.\n"
}

type dialect struct {
	// columnType is the column's type; narrow says a text column must keep its size (sqlServerNarrowText).
	columnType func(c Column, narrow bool) string
	// columnChecks are checks the column type needs on this database, e.g. JSON validity on SQLite.
	columnChecks func(c Column, narrow bool) []string
	boolLiteral  func(v string) string
	// stringLiteral quotes a text seed value.
	stringLiteral func(v string) string
	// primaryKey is the PRIMARY KEY keyword for the table, for SQL Server's nonclustered wide keys.
	primaryKey func(t *Table) string
	// explicitNull writes NULL on a nullable column: SQL Server otherwise takes the session's default, which
	// ANSI_NULL_DFLT_OFF turns to NOT NULL.
	explicitNull bool
}

func quoteString(v string) string { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }

func plainPrimaryKey(*Table) string { return "PRIMARY KEY" }

var dialects = map[string]dialect{
	DialectSQLite: {
		columnType: func(c Column, narrow bool) string {
			switch c.Type {
			case TypeInt, TypeBigInt, TypeBool:
				return "INTEGER"
			case TypeTime:
				// Rule 12: the driver parses stored text back into a time only for TIMESTAMP-like declared types.
				return "TIMESTAMP"
			case TypeBinary:
				return "BLOB"
			default:
				return "TEXT"
			}
		},
		columnChecks: func(c Column, narrow bool) []string {
			var check string
			switch c.Type {
			case TypeJSON:
				check = "json_valid(" + c.Name + ")"
			case TypeBool:
				check = c.Name + " IN (0, 1)"
			default:
				return nil
			}
			// json_valid(NULL) is 0 on SQLite, so a nullable column says NULL is fine.
			if c.Nullable {
				check = c.Name + " IS NULL OR " + check
			}
			return []string{check}
		},
		boolLiteral:   bitLiteral,
		stringLiteral: quoteString,
		primaryKey:    plainPrimaryKey,
	},
	DialectPostgres: {
		columnType: func(c Column, narrow bool) string {
			switch c.Type {
			case TypeID:
				return "UUID"
			case TypeText:
				return fmt.Sprintf("VARCHAR(%d)", c.Size)
			case TypeLongText:
				return "TEXT"
			case TypeJSON:
				return "JSONB"
			case TypeBool:
				return "BOOLEAN"
			case TypeInt:
				return "INTEGER"
			case TypeBigInt:
				return "BIGINT"
			case TypeTime:
				return "TIMESTAMPTZ"
			case TypeBinary:
				return "BYTEA"
			}
			return ""
		},
		columnChecks:  func(Column, bool) []string { return nil },
		boolLiteral:   func(v string) string { return strings.ToUpper(v) },
		stringLiteral: quoteString,
		primaryKey:    plainPrimaryKey,
	},
	DialectSQLServer: {
		explicitNull: true,
		columnType: func(c Column, narrow bool) string {
			switch c.Type {
			case TypeID:
				return "NCHAR(36) " + sqlServerCollation
			case TypeText:
				// NVARCHAR(n) holds n UTF-16 units, and a character outside the Basic Multilingual Plane takes two,
				// so a column has room for two a character (columnChecks bounds the characters), unless a key it is
				// in would not fit SQL Server's limit that way (sqlServerNarrowText).
				if narrow {
					return fmt.Sprintf("NVARCHAR(%d) %s", c.Size, sqlServerCollation)
				}
				if 2*c.Size > maxSQLServerNVarChar {
					return "NVARCHAR(MAX) " + sqlServerCollation
				}
				return fmt.Sprintf("NVARCHAR(%d) %s", 2*c.Size, sqlServerCollation)
			case TypeLongText, TypeJSON:
				return "NVARCHAR(MAX) " + sqlServerCollation
			case TypeBool:
				return "BIT"
			case TypeInt:
				return "INT"
			case TypeBigInt:
				return "BIGINT"
			case TypeTime:
				// The driver sends time.Time as DATETIMEOFFSET; a DATETIME2 column would be converted to compare.
				return "DATETIMEOFFSET(6)"
			case TypeBinary:
				return "VARBINARY(MAX)"
			}
			return ""
		},
		columnChecks: func(c Column, narrow bool) []string {
			var check string
			switch {
			case c.Type == TypeJSON:
				// VALUE accepts any JSON value, scalars included (SQL Server 2022 on), as PostgreSQL's JSONB does;
				// plain ISJSON refuses a JSON null or string.
				check = "ISJSON(" + c.Name + ", VALUE) = 1"
			case c.Type == TypeText && !narrow:
				// LEN counts a character outside the Basic Multilingual Plane as one only under an _SC collation,
				// and leaves out trailing spaces, so it counts the text with one more character after it. CONCAT
				// returns at most NVARCHAR(4000) unless an argument is MAX, which would cut that character off a
				// full NVARCHAR(4000) column.
				check = fmt.Sprintf("LEN(CONCAT(CAST(%s AS NVARCHAR(MAX)), N'.') COLLATE %s) - 1 <= %d", c.Name, sqlServerCharCollation, c.Size)
			default:
				return nil
			}
			if c.Nullable {
				check = c.Name + " IS NULL OR " + check
			}
			return []string{check}
		},
		boolLiteral:   bitLiteral,
		stringLiteral: func(v string) string { return "N" + quoteString(v) },
		primaryKey: func(t *Table) string {
			if sqlServerRenderedKeyBytes(t, t.PrimaryKey) > sqlServerClusteredKeyLimit {
				return "PRIMARY KEY NONCLUSTERED"
			}
			return "PRIMARY KEY"
		},
	},
}

func bitLiteral(v string) string {
	if v == "true" {
		return "1"
	}
	return "0"
}

// Render returns the baseline DDL for one dialect: every table no later migration creates.
func (s *Schema) Render(dialectName string) (string, error) {
	return s.RenderMigration(dialectName, BaselineID)
}

// RenderMigration returns the DDL of one migration for one dialect: the tables it creates.
func (s *Schema) RenderMigration(dialectName, id string) (string, error) {
	d, ok := dialects[dialectName]
	if !ok {
		return "", fmt.Errorf("unknown dialect %q", dialectName)
	}
	if s.migrationIndex(id) < 0 {
		return "", fmt.Errorf("unknown migration %q", id)
	}
	tables, err := s.ordered()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(header(s.source))
	for _, t := range tables {
		if s.migrationIndex(t.Migration) != s.migrationIndex(id) {
			continue
		}
		b.WriteString("\n")
		renderTable(&b, d, t)
		for _, ix := range t.Indexes {
			fmt.Fprintf(&b, "CREATE INDEX %s ON %s (%s)%s",
				ConstraintName("idx", t.Name, ix), t.Name, strings.Join(ix, ", "), StatementSeparator)
		}
		for _, row := range t.Seed {
			renderSeed(&b, d, t, row)
		}
	}
	return b.String(), nil
}

func renderTable(b *strings.Builder, d dialect, t *Table) {
	narrow := sqlServerNarrowText(t)
	var lines []string
	var checks []string
	for _, c := range t.Columns {
		line := "    " + c.Name + " " + d.columnType(c, narrow[c.Name])
		if !c.Nullable {
			line += " NOT NULL"
		} else if d.explicitNull {
			line += " NULL"
		}
		lines = append(lines, line)
		checks = append(checks, d.columnChecks(c, narrow[c.Name])...)
	}
	lines = append(lines, fmt.Sprintf("    CONSTRAINT %s %s (%s)",
		ConstraintName("pk", t.Name, nil), d.primaryKey(t), strings.Join(t.PrimaryKey, ", ")))
	for _, u := range t.Unique {
		lines = append(lines, fmt.Sprintf("    CONSTRAINT %s UNIQUE (%s)",
			ConstraintName("uq", t.Name, u), strings.Join(u, ", ")))
	}
	for _, fk := range t.ForeignKeys {
		line := fmt.Sprintf("    CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)",
			ConstraintName("fk", t.Name, fk.Columns), strings.Join(fk.Columns, ", "),
			fk.References, strings.Join(fk.RefColumns, ", "))
		if fk.OnDelete == "cascade" {
			line += " ON DELETE CASCADE"
		}
		lines = append(lines, line)
	}
	checks = append(checks, t.Checks...)
	for i, c := range checks {
		lines = append(lines, fmt.Sprintf("    CONSTRAINT %s CHECK (%s)",
			ConstraintName("ck", t.Name, []string{fmt.Sprint(i + 1)}), c))
	}
	fmt.Fprintf(b, "CREATE TABLE %s (\n%s\n)%s", t.Name, strings.Join(lines, ",\n"), StatementSeparator)
}

func renderSeed(b *strings.Builder, d dialect, t *Table, row Row) {
	cols := make([]string, 0, len(row))
	for c := range row {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	vals := make([]string, len(cols))
	for i, c := range cols {
		v := row[c]
		switch t.column(c).Type {
		case TypeBool:
			vals[i] = d.boolLiteral(v)
		case TypeInt, TypeBigInt:
			vals[i] = v
		default:
			vals[i] = d.stringLiteral(v)
		}
	}
	fmt.Fprintf(b, "INSERT INTO %s (%s) VALUES (%s)%s", t.Name, strings.Join(cols, ", "), strings.Join(vals, ", "), StatementSeparator)
}

// Statements splits rendered DDL on StatementSeparator, dropping comment lines and empty chunks. Hand-written
// migrations follow the same layout: each statement ends with ";" at the end of a line.
func Statements(body string) []string {
	// A CRLF checkout would otherwise read as one statement, with a checksum the database doesn't have.
	body = strings.ReplaceAll(body, "\r\n", "\n")
	var out []string
	for _, chunk := range strings.Split(body, StatementSeparator) {
		var lines []string
		for _, line := range strings.Split(chunk, "\n") {
			if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "--") {
				lines = append(lines, line)
			}
		}
		if len(lines) > 0 {
			out = append(out, strings.Join(lines, "\n"))
		}
	}
	return out
}

// BaselinePath is where the rendered baseline for a dialect lives, relative to the module root.
func BaselinePath(dialect string) string {
	return MigrationPath(dialect, Migration{ID: BaselineID, Name: "baseline"})
}

// MigrationPath is where a rendered migration for a dialect lives, relative to the module root.
func MigrationPath(dialect string, m Migration) string {
	return "db_migrations/sql/" + dialect + "/" + m.ID + "_" + m.Name + ".sql"
}

// Files lists every migration the schema renders, the baseline first.
func (s *Schema) Files() []Migration {
	return append([]Migration{{ID: BaselineID, Name: "baseline"}}, s.Migrations...)
}
