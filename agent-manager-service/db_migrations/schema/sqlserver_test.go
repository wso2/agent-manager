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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func renderSQLServer(t *testing.T, doc string) string {
	t.Helper()
	s, err := Parse([]byte(doc))
	require.NoError(t, err)
	ddl, err := s.Render(DialectSQLServer)
	require.NoError(t, err)
	return ddl
}

func TestSQLServerColumnTypes(t *testing.T) {
	ddl := renderSQLServer(t, `
tables:
  - name: t
    columns:
      - {name: id, type: id}
      - {name: label, type: text, size: 40}
      - {name: notes, type: longtext}
      - {name: body, type: json}
      - {name: doc, type: json, nullable: true}
      - {name: enabled, type: bool}
      - {name: rank, type: int}
      - {name: total, type: bigint}
      - {name: created_at, type: time}
      - {name: blob, type: binary}
    primary_key: [id]`)
	for _, want := range []string{
		"    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,\n",
		"    label NVARCHAR(80) COLLATE Latin1_General_100_BIN2 NOT NULL,\n",
		"CHECK (LEN(CONCAT(CAST(label AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 40)",
		"    notes NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,\n",
		"    body NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,\n",
		"    doc NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,\n",
		"    enabled BIT NOT NULL,\n",
		"    rank INT NOT NULL,\n",
		"    total BIGINT NOT NULL,\n",
		"    created_at DATETIMEOFFSET(6) NOT NULL,\n",
		"    blob VARBINARY(MAX) NOT NULL,\n",
		"CHECK (ISJSON(body, VALUE) = 1)",
		"CHECK (doc IS NULL OR ISJSON(doc, VALUE) = 1)",
	} {
		assert.Contains(t, ddl, want)
	}
	assert.NotContains(t, ddl, "enabled IN")
}

func TestSQLServerSeedLiterals(t *testing.T) {
	ddl := renderSQLServer(t, `
tables:
  - name: t
    columns: [{name: id, type: id}, {name: label, type: text, size: 10}, {name: flag, type: bool}]
    primary_key: [id]
    seed: [{id: 01900000-0000-7000-8000-000000000001, label: "it's", flag: "true"}]`)
	assert.Contains(t, ddl, "INSERT INTO t (flag, id, label) VALUES (1, N'01900000-0000-7000-8000-000000000001', N'it''s');\n")
}

func TestSQLServerPrimaryKeyWidth(t *testing.T) {
	doc := func(size int) string {
		return fmt.Sprintf(`
tables:
  - name: t
    columns: [{name: id, type: id}, {name: k, type: text, size: %d}]
    primary_key: [id, k]`, size)
	}
	assert.Contains(t, renderSQLServer(t, doc(414)), "CONSTRAINT pk_t PRIMARY KEY (id, k)")
	assert.Contains(t, renderSQLServer(t, doc(415)), "CONSTRAINT pk_t PRIMARY KEY NONCLUSTERED (id, k)")
	s, err := Parse([]byte(doc(415)))
	require.NoError(t, err)
	for _, d := range []string{DialectSQLite, DialectPostgres} {
		ddl, err := s.Render(d)
		require.NoError(t, err)
		assert.NotContains(t, ddl, "NONCLUSTERED")
	}
}

func TestValidateRejectsSQLServerRuleBreaks(t *testing.T) {
	tests := map[string]struct{ doc, want string }{
		"wide unique key": {`
tables:
  - name: t
    columns: [{name: id, type: id}, {name: k, type: text, size: 851}]
    primary_key: [id]
    unique: [[id, k]]`, "over the SQL Server key limit of 1700"},
		"wide primary key": {`
tables:
  - name: t
    columns: [{name: id, type: id}, {name: k, type: text, size: 851}]
    primary_key: [id, k]`, "over the SQL Server key limit of 1700"},
		"wide index": {`
tables:
  - name: t
    columns: [{name: id, type: id}, {name: k, type: text, size: 851}]
    primary_key: [id]
    indexes: [[id, k]]`, "over the SQL Server key limit of 1700"},
		"self-referencing cascade": {`
tables:
  - name: t
    columns: [{name: id, type: id}, {name: parent_id, type: id, nullable: true}]
    primary_key: [id]
    foreign_keys: [{columns: [parent_id], references: t, ref_columns: [id], on_delete: cascade}]`, "self-referencing cascade"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.doc))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestAgentExternalIdentityIssuersPKIsNonclustered(t *testing.T) {
	s, err := Core()
	require.NoError(t, err)
	ddl, err := s.Render(DialectSQLServer)
	require.NoError(t, err)
	assert.Contains(t, ddl, "PRIMARY KEY NONCLUSTERED (org_id, issuer)")
}

// A text column's limit is in characters, as on PostgreSQL: NVARCHAR counts UTF-16 units, so a column has room for
// two units a character, with a check on its length in characters (trailing spaces included, which LEN leaves out).
// A key column too, when every key it is in still fits SQL Server's 1,700-byte limit that way; otherwise it keeps its
// size, as the limit needs. A primary key over 900 bytes once widened is nonclustered.
func TestSQLServerTextHoldsItsCharacters(t *testing.T) {
	ddl := renderSQLServer(t, `
tables:
  - name: t
    columns:
      - {name: id, type: id}
      - {name: handle, type: text, size: 100}
      - {name: url, type: text, size: 500}
      - {name: note, type: text, size: 50, nullable: true}
      - {name: big, type: text, size: 3000}
      - {name: edge, type: text, size: 2000}
    primary_key: [id]
    unique: [[handle], [id, url]]
  - name: prices
    columns:
      - {name: org_id, type: id}
      - {name: model, type: text, size: 255}
    primary_key: [org_id, model]`)
	assert.Contains(t, ddl, "    handle NVARCHAR(200) COLLATE Latin1_General_100_BIN2 NOT NULL,\n", "a key that fits widened")
	assert.Contains(t, ddl, "CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 100)")
	assert.Contains(t, ddl, "    url NVARCHAR(500) COLLATE Latin1_General_100_BIN2 NOT NULL,\n", "72 + 4 x 500 bytes would not fit")
	assert.NotContains(t, ddl, "CAST(url AS")
	assert.Contains(t, ddl, "    note NVARCHAR(100) COLLATE Latin1_General_100_BIN2 NULL,\n")
	assert.Contains(t, ddl, "CHECK (note IS NULL OR LEN(CONCAT(CAST(note AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 50)")
	assert.Contains(t, ddl, "    big NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,\n")
	assert.Contains(t, ddl, "    edge NVARCHAR(4000) COLLATE Latin1_General_100_BIN2 NOT NULL,\n")
	assert.Contains(t, ddl, "CHECK (LEN(CONCAT(CAST(edge AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2000)",
		"CONCAT of a full NVARCHAR(4000) would drop the sentinel without the MAX cast")
	assert.Contains(t, ddl, "    model NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,\n")
	assert.Contains(t, ddl, "CONSTRAINT pk_prices PRIMARY KEY NONCLUSTERED (org_id, model)", "72 + 1,020 bytes")
}

// A nullable column says NULL on SQL Server, where a session's ANSI_NULL_DFLT_OFF would otherwise make it NOT NULL.
func TestSQLServerDeclaresNullableColumns(t *testing.T) {
	doc := `
tables:
  - name: t
    columns:
      - {name: id, type: id}
      - {name: note, type: text, size: 50, nullable: true}
    primary_key: [id]`
	ddl := renderSQLServer(t, doc)
	assert.Contains(t, ddl, "    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,\n")
	assert.Contains(t, ddl, "    note NVARCHAR(100) COLLATE Latin1_General_100_BIN2 NULL,\n")
	s, err := Parse([]byte(doc))
	require.NoError(t, err)
	pg, err := s.Render(DialectPostgres)
	require.NoError(t, err)
	assert.Contains(t, pg, "    note VARCHAR(50),\n", "PostgreSQL keeps its default")
}

// SQL Server refuses a reserved word as an unquoted name, so the validator does too.
func TestSQLServerReservedNamesAreRefused(t *testing.T) {
	_, err := Parse([]byte(`
tables:
  - name: t
    columns:
      - {name: id, type: id}
      - {name: key, type: text, size: 50}
    primary_key: [id]`))
	require.ErrorContains(t, err, "t.key: SQL Server reserves the name")
	_, err = Parse([]byte(`
tables:
  - name: plan
    columns: [{name: id, type: id}]
    primary_key: [id]`))
	require.ErrorContains(t, err, `table "plan": SQL Server reserves the name`)
}

// SQL Server needs a foreign key's columns as wide as those it references: a text column narrowed by a wide key on
// one side only is refused.
func TestSQLServerForeignKeyWidthsMustMatch(t *testing.T) {
	_, err := Parse([]byte(`
tables:
  - name: parent
    columns: [{name: code, type: text, size: 426}]
    primary_key: [code]
  - name: child
    columns:
      - {name: id, type: id}
      - {name: code, type: text, size: 426}
    primary_key: [id]
    foreign_keys: [{columns: [code], references: parent, ref_columns: [code]}]`))
	require.ErrorContains(t, err, "child.code: renders a different SQL Server width from parent.code")
	_, err = Parse([]byte(`
tables:
  - name: parent
    columns: [{name: code, type: text, size: 100}]
    primary_key: [code]
  - name: child
    columns:
      - {name: id, type: id}
      - {name: code, type: text, size: 100}
    primary_key: [id]
    foreign_keys: [{columns: [code], references: parent, ref_columns: [code]}]`))
	require.NoError(t, err, "both widen")
}

// A foreign key naming a column its table lacks is a validation error, not a panic.
func TestForeignKeyToAMissingColumnIsRefused(t *testing.T) {
	_, err := Parse([]byte(`
tables:
  - name: parent
    columns: [{name: code, type: text, size: 10}]
    primary_key: [code]
  - name: child
    columns:
      - {name: id, type: id}
      - {name: code, type: text, size: 10}
    primary_key: [id]
    foreign_keys: [{columns: [code], references: parent, ref_columns: [missing]}]`))
	require.ErrorContains(t, err, "child: foreign key to parent(missing) needs a primary or unique key there")
}

// A file checked out with CRLF line endings splits into the same statements, so its checksum matches.
func TestStatementsIgnoreCRLF(t *testing.T) {
	lf := "-- header\nCREATE TABLE a (\n    id INT\n);\nCREATE TABLE b (\n    id INT\n);\n"
	assert.Equal(t, Statements(lf), Statements(strings.ReplaceAll(lf, "\n", "\r\n")))
	assert.Len(t, Statements(lf), 2)
}
