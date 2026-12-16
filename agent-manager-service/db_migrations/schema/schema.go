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

// Package schema holds the AMP 2.x database schema once, in logical types, and renders the baseline DDL for each
// supported database from it.
package schema

import (
	_ "embed"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlnames"
)

//go:embed 001_baseline.yaml
var coreYAML []byte

// Logical column types. Each database maps them to its own types (see the schema design's type table).
const (
	TypeID       = "id"
	TypeText     = "text"
	TypeLongText = "longtext"
	TypeJSON     = "json"
	TypeBool     = "bool"
	TypeInt      = "int"
	TypeBigInt   = "bigint"
	TypeTime     = "time"
	TypeBinary   = "binary"
)

// maxNameLength is the longest table, column, index or constraint name allowed on every database.
const maxNameLength = sqlnames.MaxLength

// maxSQLServerKeyBytes is the widest key SQL Server allows in a nonclustered index. It only warns when a variable-width
// key could exceed it, then fails the insert that does, so the schema is held to it up front.
const maxSQLServerKeyBytes = 1700

// SQLServerKeyBytes is the most bytes cols can take in a SQL Server key: text is NVARCHAR, two bytes a character.
func SQLServerKeyBytes(t *Table, cols []string) int {
	n := 0
	for _, name := range cols {
		c := t.column(name)
		if c == nil {
			continue
		}
		switch c.Type {
		case TypeID:
			n += 72
		case TypeText:
			n += 2 * c.Size
		case TypeBool:
			n++
		case TypeInt:
			n += 4
		case TypeBigInt:
			n += 8
		case TypeTime:
			n += 10
		}
	}
	return n
}

type Schema struct {
	// Module names the module a schema file belongs to; empty for the core schema.
	Module string `yaml:"module"`
	// Migrations lists the migrations after the baseline, in order. A table that names one is created by it rather
	// than by the baseline, so a database the baseline already ran on still gets it.
	Migrations []Migration `yaml:"migrations"`
	Tables     []Table     `yaml:"tables"`

	// source is the file the schema was read from, named in the rendered header.
	source string
	// prior are tables created by earlier migrations of the same module. Foreign keys may reference them; they
	// are not rendered again.
	prior []Table
}

// Migration is one numbered migration after the baseline, rendered to <ID>_<Name>.sql.
type Migration struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
}

// BaselineID is the migration every table belongs to unless it names a later one.
const BaselineID = "001"

type Table struct {
	Name string `yaml:"name"`
	// Migration is the id of the migration that creates the table; empty is the baseline.
	Migration   string       `yaml:"migration"`
	Columns     []Column     `yaml:"columns"`
	PrimaryKey  []string     `yaml:"primary_key"`
	Unique      [][]string   `yaml:"unique"`
	ForeignKeys []ForeignKey `yaml:"foreign_keys"`
	Checks      []string     `yaml:"checks"`
	Indexes     [][]string   `yaml:"indexes"`
	Seed        []Row        `yaml:"seed"`
}

type Column struct {
	Name     string `yaml:"name"`
	Type     string `yaml:"type"`
	Size     int    `yaml:"size"`
	Nullable bool   `yaml:"nullable"`
}

type ForeignKey struct {
	Columns    []string `yaml:"columns"`
	References string   `yaml:"references"`
	RefColumns []string `yaml:"ref_columns"`
	// OnDelete is "cascade" or empty (no action). Rule 7 allows one cascade path per table.
	OnDelete string `yaml:"on_delete"`
}

// Row is a seed row: column name to literal text value.
type Row map[string]string

// Core loads the core's schema.
func Core() (*Schema, error) {
	s, err := Parse(coreYAML)
	if err != nil {
		return nil, err
	}
	s.source = "db_migrations/schema/001_baseline.yaml"
	return s, nil
}

// Parse reads and validates a schema.
func Parse(data []byte) (*Schema, error) {
	s, err := decode(data)
	if err != nil {
		return nil, err
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	return s, nil
}

func decode(data []byte) (*Schema, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parsing schema: %w", err)
	}
	if err := rejectNullKeys(&root); err != nil {
		return nil, err
	}
	var s Schema
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("parsing schema: %w", err)
	}
	return &s, nil
}

// rejectNullKeys catches keys YAML reads as null rather than as a name (`null: true` is a null key), which the strict
// decoder otherwise skips without complaint.
func rejectNullKeys(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if k := n.Content[i]; k.Tag == "!!null" {
				return fmt.Errorf("parsing schema: line %d: key %q is read as null; did you mean nullable?", k.Line, k.Value)
			}
		}
	}
	for _, c := range n.Content {
		if err := rejectNullKeys(c); err != nil {
			return err
		}
	}
	return nil
}

var (
	namePattern    = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	integerPattern = regexp.MustCompile(`^-?[0-9]+$`)
)

// sqlServerReserved are Transact-SQL's reserved keywords, which SQL Server refuses as an unquoted table or column name.
var sqlServerReserved = func() map[string]bool {
	words := strings.Fields(`add all alter and any as asc authorization backup begin between break browse bulk by
		cascade case check checkpoint close clustered coalesce collate column commit compute constraint contains
		containstable continue convert create cross current current_date current_time current_timestamp current_user
		cursor database dbcc deallocate declare default delete deny desc disk distinct distributed double drop dump
		else end errlvl escape except exec execute exists exit external fetch file fillfactor for foreign freetext
		freetexttable from full function goto grant group having holdlock identity identity_insert identitycol if in
		index inner insert intersect into is join key kill left like lineno load merge national nocheck nonclustered
		not null nullif of off offsets on open opendatasource openquery openrowset openxml option or order outer over
		percent pivot plan precision primary print proc procedure public raiserror read readtext reconfigure
		references replication restore restrict return revert revoke right rollback rowcount rowguidcol rule save
		schema securityaudit select semantickeyphrasetable semanticsimilaritydetailstable semanticsimilaritytable
		session_user set setuser shutdown some statistics system_user table tablesample textsize then to top tran
		transaction trigger truncate try_convert tsequal union unique unpivot update updatetext use user values
		varying view waitfor when where while with writetext`)
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}()

func (s *Schema) table(name string) *Table {
	for i := range s.Tables {
		if s.Tables[i].Name == name {
			return &s.Tables[i]
		}
	}
	for i := range s.prior {
		if s.prior[i].Name == name {
			return &s.prior[i]
		}
	}
	return nil
}

func (t *Table) column(name string) *Column {
	for i := range t.Columns {
		if t.Columns[i].Name == name {
			return &t.Columns[i]
		}
	}
	return nil
}

// keyed reports whether cols are exactly the primary key or one of the unique keys, as a foreign key target needs.
func (t *Table) keyed(cols []string) bool {
	same := func(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }
	if same(t.PrimaryKey, cols) {
		return true
	}
	for _, u := range t.Unique {
		if same(u, cols) {
			return true
		}
	}
	return false
}

func (s *Schema) validate() error {
	errs := s.validateMigrations()
	fail := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }
	seen := map[string]bool{}
	for _, t := range s.prior {
		seen[t.Name] = true
	}
	for ti := range s.Tables {
		t := &s.Tables[ti]
		if !namePattern.MatchString(t.Name) || len(t.Name) > maxNameLength {
			fail("table %q: invalid name", t.Name)
		}
		if sqlServerReserved[t.Name] {
			fail("table %q: SQL Server reserves the name", t.Name)
		}
		if seen[t.Name] {
			fail("table %q: defined twice", t.Name)
		}
		if t.Migration != "" && s.migrationIndex(t.Migration) < 0 {
			fail("table %q: migration %q is not declared under migrations", t.Name, t.Migration)
		}
		if s.Module == "" && strings.HasPrefix(t.Name, modulePrefix) {
			fail("table %q: the %s prefix is reserved for module tables", t.Name, modulePrefix)
		}
		if s.Module != "" && !strings.HasPrefix(t.Name, ModuleTablePrefix(s.Module)) {
			fail("table %q: module %s tables must be named %s<table>", t.Name, s.Module, ModuleTablePrefix(s.Module))
		}
		seen[t.Name] = true
		cols := map[string]bool{}
		for _, c := range t.Columns {
			if !namePattern.MatchString(c.Name) || len(c.Name) > maxNameLength {
				fail("%s.%s: invalid name", t.Name, c.Name)
			}
			if sqlServerReserved[c.Name] {
				fail("%s.%s: SQL Server reserves the name", t.Name, c.Name)
			}
			if cols[c.Name] {
				fail("%s.%s: defined twice", t.Name, c.Name)
			}
			cols[c.Name] = true
			switch c.Type {
			case TypeText:
				if c.Size <= 0 || c.Size > 4000 {
					fail("%s.%s: text needs a size from 1 to 4000", t.Name, c.Name)
				}
			case TypeID, TypeLongText, TypeJSON, TypeBool, TypeInt, TypeBigInt, TypeTime, TypeBinary:
				if c.Size != 0 {
					fail("%s.%s: only text takes a size", t.Name, c.Name)
				}
			default:
				fail("%s.%s: unknown type %q", t.Name, c.Name, c.Type)
			}
		}
		checkCols := func(what string, list []string) {
			if len(list) == 0 {
				fail("%s: empty %s", t.Name, what)
			}
			for _, c := range list {
				col := t.column(c)
				if col == nil {
					fail("%s: %s names unknown column %q", t.Name, what, c)
					continue
				}
				if col.Type == TypeLongText || col.Type == TypeJSON || col.Type == TypeBinary {
					fail("%s: %s uses %s column %q (rule 5)", t.Name, what, col.Type, c)
				}
			}
		}
		checkWidth := func(what string, cols []string) {
			if n := SQLServerKeyBytes(t, cols); n > maxSQLServerKeyBytes {
				fail("%s: %s (%s) is %d bytes, over the SQL Server key limit of %d", t.Name, what, strings.Join(cols, ", "), n, maxSQLServerKeyBytes)
			}
		}
		if len(t.PrimaryKey) == 0 {
			fail("%s: no primary key", t.Name)
		}
		checkCols("primary key", t.PrimaryKey)
		checkWidth("primary key", t.PrimaryKey)
		for _, c := range t.PrimaryKey {
			if col := t.column(c); col != nil && col.Nullable {
				fail("%s: primary key column %q is nullable", t.Name, c)
			}
		}
		for _, u := range t.Unique {
			checkCols("unique key", u)
			checkWidth("unique key", u)
			for _, c := range u {
				if col := t.column(c); col != nil && col.Nullable {
					fail("%s: unique key column %q is nullable (rule 8)", t.Name, c)
				}
			}
		}
		for _, ix := range t.Indexes {
			checkCols("index", ix)
			checkWidth("index", ix)
		}
		cascades := 0
		for _, fk := range t.ForeignKeys {
			checkCols("foreign key", fk.Columns)
			switch fk.OnDelete {
			case "":
			case "cascade":
				cascades++
				if fk.References == t.Name {
					fail("%s: self-referencing cascade (SQL Server rejects it)", t.Name)
				}
			default:
				fail("%s: on_delete %q (use cascade or leave empty)", t.Name, fk.OnDelete)
			}
			ref := s.table(fk.References)
			if ref == nil {
				fail("%s: foreign key references unknown table %q", t.Name, fk.References)
				continue
			}
			if len(fk.RefColumns) != len(fk.Columns) {
				fail("%s: foreign key to %s has %d columns but %d referenced", t.Name, fk.References, len(fk.Columns), len(fk.RefColumns))
				continue
			}
			if s.migrationIndex(ref.Migration) > s.migrationIndex(t.Migration) {
				fail("%s: foreign key to %s, which a later migration creates", t.Name, fk.References)
			}
			if !ref.keyed(fk.RefColumns) {
				fail("%s: foreign key to %s(%s) needs a primary or unique key there", t.Name, fk.References, strings.Join(fk.RefColumns, ", "))
			}
			for i, c := range fk.Columns {
				col, rc := t.column(c), ref.column(fk.RefColumns[i])
				if col != nil && rc != nil && (col.Type != rc.Type || col.Size != rc.Size) {
					fail("%s.%s: type differs from %s.%s", t.Name, c, ref.Name, rc.Name)
				} else if col != nil && rc != nil && col.Type == TypeText && sqlServerNarrowText(t)[c] != sqlServerNarrowText(ref)[rc.Name] {
					// SQL Server needs a foreign key's columns as wide as those it references.
					fail("%s.%s: renders a different SQL Server width from %s.%s, as one is in a key too wide to widen", t.Name, c, ref.Name, rc.Name)
				}
			}
		}
		if cascades > 1 {
			fail("%s: %d cascading foreign keys (rule 7 allows one)", t.Name, cascades)
		}
		for _, row := range t.Seed {
			for c, v := range row {
				col := t.column(c)
				if col == nil {
					fail("%s: seed names unknown column %q", t.Name, c)
				} else if (col.Type == TypeInt || col.Type == TypeBigInt) && !integerPattern.MatchString(v) {
					fail("%s: seed value %q for %s is not an integer", t.Name, v, c)
				}
			}
		}
	}
	if _, err := s.ordered(); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid schema:\n  %s", strings.Join(errs, "\n  "))
	}
	return nil
}

// ordered returns the tables with every table after the tables it references, keeping file order otherwise.
// migrationIndex is where migration id comes in order: 0 for the baseline, -1 when it is not declared.
func (s *Schema) migrationIndex(id string) int {
	if id == "" || id == BaselineID {
		return 0
	}
	for i, m := range s.Migrations {
		if m.ID == id {
			return i + 1
		}
	}
	return -1
}

func (s *Schema) validateMigrations() []string {
	var errs []string
	previous := BaselineID
	for _, m := range s.Migrations {
		if !migrationIDPattern.MatchString(m.ID) || m.ID <= previous {
			errs = append(errs, fmt.Sprintf("migration %q: ids are three digits, increasing from %s", m.ID, BaselineID))
		}
		if !namePattern.MatchString(m.Name) {
			errs = append(errs, fmt.Sprintf("migration %q: invalid name %q", m.ID, m.Name))
		}
		previous = m.ID
	}
	return errs
}

var migrationIDPattern = regexp.MustCompile(`^[0-9]{3}$`)

func (s *Schema) ordered() ([]*Table, error) {
	done := map[string]bool{}
	for _, t := range s.prior {
		done[t.Name] = true
	}
	var out []*Table
	for len(out) < len(s.Tables) {
		progressed := false
		for i := range s.Tables {
			t := &s.Tables[i]
			if done[t.Name] {
				continue
			}
			ready := true
			for _, fk := range t.ForeignKeys {
				if fk.References != t.Name && !done[fk.References] {
					ready = false
					break
				}
			}
			if ready {
				done[t.Name] = true
				out = append(out, t)
				progressed = true
			}
		}
		if !progressed {
			var left []string
			for _, t := range s.Tables {
				if !done[t.Name] {
					left = append(left, t.Name)
				}
			}
			sort.Strings(left)
			return nil, fmt.Errorf("foreign key cycle among: %s", strings.Join(left, ", "))
		}
	}
	return out, nil
}

// ConstraintName is the name the schema gives a constraint or index (sqlnames.Constraint).
func ConstraintName(prefix, table string, cols []string) string {
	return sqlnames.Constraint(prefix, table, cols)
}
