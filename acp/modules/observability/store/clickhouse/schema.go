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

package clickhouse

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Migrations returns the versioned schema files, NNN_description.sql, each
// statement ending in a semicolon at the end of a line. Add a new file; never
// edit one that has been released. A file may be applied again if recording
// it failed, so it must be safe to repeat (CREATE ... IF NOT EXISTS).
func Migrations() fs.FS {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}

// HistoryTable records the schema files applied to the database, next to the
// data they describe.
const HistoryTable = "acp_schema_migrations"

const createHistory = `CREATE TABLE IF NOT EXISTS ` + HistoryTable + ` (
    version String,
    checksum String,
    applied_at DateTime64(3) DEFAULT now64(3)
) ENGINE = ReplacingMergeTree(applied_at) ORDER BY version`

// SchemaConfig locates ClickHouse, the database and the login that applies or
// reads its schema.
type SchemaConfig struct {
	URL      string
	Database string // "" is DefaultDatabase
	User     string
	Password string
	// TTLDays is the span table's retention; zero leaves it as it is.
	TTLDays int
}

// Schema applies the schema files to ClickHouse and records them in
// HistoryTable. Applying needs the migrator login; reading what was applied
// needs only the reader's.
type Schema struct {
	cfg    SchemaConfig
	c      *client // in the database
	server *client // in no database, to create it
	files  fs.FS
}

// NewSchema returns the Schema of files for cfg. It does not connect.
func NewSchema(cfg SchemaConfig, files fs.FS) (*Schema, error) {
	if cfg.TTLDays < 0 {
		return nil, fmt.Errorf("clickhouse: clickhouse.ttl_days must not be negative")
	}
	cfg.Database = databaseOr(cfg.Database)
	c, err := newClient(cfg.URL, cfg.Database, cfg.User, cfg.Password)
	if err != nil {
		return nil, err
	}
	server, err := newClient(cfg.URL, "", cfg.User, cfg.Password)
	if err != nil {
		return nil, err
	}
	return &Schema{cfg: cfg, c: c, server: server, files: files}, nil
}

// Store names the store.
func (s *Schema) Store() string { return "clickhouse" }

// Files are the schema files.
func (s *Schema) Files() fs.FS { return s.files }

// exists reports whether the database holds table, as far as the login sees.
func (s *Schema) exists(ctx context.Context, table string) (bool, error) {
	n := 0
	err := s.server.query(ctx, "SELECT count() AS n FROM system.tables WHERE database = {db:String} AND name = {t:String}",
		map[string]string{"db": s.cfg.Database, "t": table}, func(line []byte) error {
			var r struct {
				N int `json:"n"`
			}
			err := json.Unmarshal(line, &r)
			n = r.N
			return err
		})
	return n > 0, err
}

// checkTable refuses a span table without the scope columns, such as one the
// collector's exporter created before observability-controller migrate ran: IF NOT EXISTS keeps it.
func (s *Schema) checkTable(ctx context.Context) error {
	n := 0
	err := s.server.query(ctx, "SELECT count() AS n FROM system.columns WHERE database = {db:String} AND table = {t:String} AND name IN ('org_id', 'project_id', 'agent_id')",
		map[string]string{"db": s.cfg.Database, "t": Table}, func(line []byte) error {
			var r struct {
				N int `json:"n"`
			}
			err := json.Unmarshal(line, &r)
			n = r.N
			return err
		})
	if err != nil {
		return err
	}
	if n < 3 {
		return fmt.Errorf("clickhouse: table %s.%s has no org_id, project_id and agent_id columns, so another writer created it; drop or rename that table, or point its writer elsewhere", s.cfg.Database, Table)
	}
	return nil
}

// Applied returns the version and checksum of every recorded file, or none
// when the span or score table is missing, so it is not ready and migrate
// recreates it.
func (s *Schema) Applied(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	for _, t := range []string{HistoryTable, Table, ScoresTable} {
		ok, err := s.exists(ctx, t)
		if err != nil || !ok {
			return out, err
		}
	}
	err := s.c.query(ctx, "SELECT version, argMax(checksum, applied_at) AS checksum FROM "+HistoryTable+" GROUP BY version", nil,
		func(line []byte) error {
			var r struct {
				Version  string `json:"version"`
				Checksum string `json:"checksum"`
			}
			if err := json.Unmarshal(line, &r); err != nil {
				return err
			}
			out[r.Version] = r.Checksum
			return nil
		})
	return out, err
}

// Apply runs one schema file's statements in order and records it.
func (s *Schema) Apply(ctx context.Context, version, checksum string, body []byte) error {
	if err := s.server.exec(ctx, "CREATE DATABASE IF NOT EXISTS "+s.cfg.Database, nil); err != nil {
		return err
	}
	if err := s.c.exec(ctx, createHistory, nil); err != nil {
		return err
	}
	for _, statement := range statements(string(body)) {
		if err := s.c.exec(ctx, statement, nil); err != nil {
			return err
		}
	}
	if err := s.checkTable(ctx); err != nil {
		return err
	}
	return s.c.exec(ctx, "INSERT INTO "+HistoryTable+" (version, checksum) SELECT {version:String}, {checksum:String}",
		map[string]string{"version": version, "checksum": checksum})
}

// statements are a schema file's statements: the text between semicolons
// that end a line, with blank ones left out.
func statements(body string) []string {
	var out []string
	for part := range strings.SplitSeq(strings.ReplaceAll(body, "\r\n", "\n"), ";\n") {
		if part = strings.TrimSuffix(strings.TrimSpace(part), ";"); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// Settle sets the span and score tables' TTL from config when it differs: the
// scores are kept as long as the spans, counted from their trace's start.
// Existing parts are not rewritten: a changed TTL applies to parts written or
// merged after it.
func (s *Schema) Settle(ctx context.Context) error {
	if s.cfg.TTLDays == 0 {
		return nil
	}
	days := strconv.Itoa(s.cfg.TTLDays)
	if err := s.settleTTL(ctx, Table, "toDateTime(Timestamp) + toIntervalDay("+days+")"); err != nil {
		return err
	}
	return s.settleTTL(ctx, ScoresTable, "toDateTime(trace_start) + toIntervalDay("+days+")")
}

// settleTTL sets table's TTL to ttl when it differs.
func (s *Schema) settleTTL(ctx context.Context, table, ttl string) error {
	var engine string
	err := s.server.query(ctx, "SELECT engine_full FROM system.tables WHERE database = {db:String} AND name = {t:String}",
		map[string]string{"db": s.cfg.Database, "t": table}, func(line []byte) error {
			var r struct {
				Engine string `json:"engine_full"`
			}
			err := json.Unmarshal(line, &r)
			engine = r.Engine
			return err
		})
	if err != nil {
		return err
	}
	if engine == "" {
		return fmt.Errorf("clickhouse: table %s.%s is missing", s.cfg.Database, table)
	}
	if strings.Contains(engine, "TTL "+ttl+" ") || strings.HasSuffix(engine, "TTL "+ttl) {
		return nil
	}
	return s.c.exec(ctx, "ALTER TABLE "+table+" MODIFY TTL "+ttl+" SETTINGS materialize_ttl_after_modify = 0", nil)
}
