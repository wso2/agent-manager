//go:build integration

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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller/controllertest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/storetest"
)

// These tests run against the ClickHouse at CLICKHOUSE_TEST_URL, started
// with users.xml mounted and its passwords set (see the service's CI
// workflow), and skip when it is unset. They own its otel database.
type testEnv struct {
	url                                              string
	admin, migrator, writer, reader, cleaner, scorer *client
}

func clickhouseEnv(tb testing.TB) testEnv {
	tb.Helper()
	url := os.Getenv("CLICKHOUSE_TEST_URL")
	if url == "" {
		tb.Skip("CLICKHOUSE_TEST_URL is not set")
	}
	mk := func(user, password string) *client {
		c, err := newClient(url, DefaultDatabase, user, password)
		if err != nil {
			tb.Fatal(err)
		}
		return c
	}
	e := testEnv{
		url:      url,
		admin:    mk(os.Getenv("CLICKHOUSE_TEST_ADMIN_USER"), os.Getenv("CLICKHOUSE_TEST_ADMIN_PASSWORD")),
		migrator: mk("amp_migrator", os.Getenv("AMP_CLICKHOUSE_MIGRATOR_PASSWORD")),
		writer:   mk("amp_writer", os.Getenv("AMP_CLICKHOUSE_WRITER_PASSWORD")),
		reader:   mk("amp_reader", os.Getenv("AMP_CLICKHOUSE_READER_PASSWORD")),
		cleaner:  mk("amp_cleaner", os.Getenv("AMP_CLICKHOUSE_CLEANER_PASSWORD")),
		scorer:   mk("amp_scorer", os.Getenv("AMP_CLICKHOUSE_SCORER_PASSWORD")),
	}
	e.applySchema(tb)
	for _, table := range []string{Table, ScoresTable} {
		if err := e.admin.exec(context.Background(), "TRUNCATE TABLE "+table, nil); err != nil {
			tb.Fatal(err)
		}
	}
	return e
}

// schema returns the Schema as user logs in.
func (e testEnv) schema(tb testing.TB, user, password string, ttlDays int) *Schema {
	tb.Helper()
	s, err := NewSchema(SchemaConfig{URL: e.url, User: user, Password: password, TTLDays: ttlDays}, Migrations())
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

func (e testEnv) migratorSchema(tb testing.TB, ttlDays int) *Schema {
	return e.schema(tb, "amp_migrator", os.Getenv("AMP_CLICKHOUSE_MIGRATOR_PASSWORD"), ttlDays)
}

// applySchema applies the schema files not yet recorded, as
// amp-observability migrate does.
func (e testEnv) applySchema(tb testing.TB) {
	tb.Helper()
	if _, err := store.Migrate(context.Background(), e.migratorSchema(tb, 0)); err != nil {
		tb.Fatal(err)
	}
}

func (e testEnv) store(tb testing.TB, user, password string) *Store {
	tb.Helper()
	s, err := New(Config{URL: e.url, User: user, Password: password})
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

func (e testEnv) readerStore(tb testing.TB) *Store {
	return e.store(tb, "amp_reader", os.Getenv("AMP_CLICKHOUSE_READER_PASSWORD"))
}

// spanRecord is a row as the collector's exporter writes it.
type spanRecord struct {
	Timestamp          string            `json:"Timestamp"`
	TraceID            string            `json:"TraceId"`
	SpanID             string            `json:"SpanId"`
	ParentSpanID       string            `json:"ParentSpanId"`
	SpanName           string            `json:"SpanName"`
	SpanKind           string            `json:"SpanKind"`
	ServiceName        string            `json:"ServiceName"`
	ResourceAttributes map[string]string `json:"ResourceAttributes"`
	SpanAttributes     map[string]string `json:"SpanAttributes"`
	Duration           int64             `json:"Duration"`
	StatusCode         string            `json:"StatusCode"`
	StatusMessage      string            `json:"StatusMessage"`
	ScopeName          string            `json:"ScopeName,omitempty"`
}

func records(seeds []storetest.Seed) []spanRecord {
	var out []spanRecord
	for _, sd := range seeds {
		res := map[string]string{
			AttrOrgID: sd.Scope.OrgID, AttrProjectID: sd.Scope.ProjectID,
			AttrAgentID: sd.Scope.AgentID, "agent-manager/agent": sd.Scope.AgentID,
		}
		for _, d := range sd.Spans {
			r := spanRecord{
				Timestamp: d.StartTime.UTC().Format("2006-01-02 15:04:05.000000000"),
				TraceID:   sd.Trace.TraceID, SpanID: d.SpanID, ParentSpanID: d.ParentSpanID,
				SpanName: d.SpanName, SpanKind: d.Kind, ServiceName: sd.Scope.AgentID,
				ResourceAttributes: res, SpanAttributes: map[string]string{}, Duration: d.DurationNs,
			}
			for k, v := range d.Attributes {
				r.SpanAttributes[k] = fmt.Sprint(v)
			}
			if d.Status != nil {
				r.StatusCode, r.StatusMessage = d.Status.Code, d.Status.Message
			}
			out = append(out, r)
		}
	}
	return out
}

// insert writes rows as the collector's user.
func (e testEnv) insert(tb testing.TB, rows []spanRecord) {
	tb.Helper()
	var b strings.Builder
	b.WriteString("INSERT INTO " + Table + " FORMAT JSONEachRow\n")
	for _, r := range rows {
		line, err := json.Marshal(r)
		if err != nil {
			tb.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := e.writer.exec(context.Background(), b.String(), nil); err != nil {
		tb.Fatal(err)
	}
}

func TestStoreSuite(t *testing.T) {
	storetest.Run(t, func(t *testing.T, seeds []storetest.Seed) store.TraceStore {
		e := clickhouseEnv(t)
		e.insert(t, records(seeds))
		return e.readerStore(t)
	})
}

// TestScoreSuite runs the score suite with each login doing its own part: the
// reader reads, the scorer writes and the cleaner deletes.
func TestScoreSuite(t *testing.T) {
	storetest.RunScores(t, func(t *testing.T, seeds []storetest.Seed) storetest.ScoreBackend {
		e := clickhouseEnv(t)
		e.insert(t, records(seeds))
		reader := e.readerStore(t)
		return storetest.ScoreBackend{
			Traces: reader, Reads: reader,
			Writes:  e.store(t, "amp_scorer", os.Getenv("AMP_CLICKHOUSE_SCORER_PASSWORD")),
			Deletes: e.store(t, "amp_cleaner", os.Getenv("AMP_CLICKHOUSE_CLEANER_PASSWORD")),
		}
	})
}

func TestUserGrants(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	e.insert(t, records([]storetest.Seed{seed("org-a", "agent-1", "trace-1")}))

	refused := func(who string, c *client, sql string) {
		t.Helper()
		var ce *Error
		if err := c.exec(ctx, sql, nil); !errors.As(err, &ce) || !strings.Contains(ce.Message, "Not enough privileges") {
			t.Errorf("%s: %q = %v, want refused for privileges", who, sql, err)
		}
	}
	insert := "INSERT INTO " + Table + " (TraceId, SpanId) VALUES ('x', 'y')"
	for _, sql := range []string{
		insert,
		"DROP TABLE " + Table,
		"TRUNCATE TABLE " + Table,
		"DELETE FROM " + Table + " WHERE 1",
		"ALTER TABLE " + Table + " DELETE WHERE 1",
		"ALTER TABLE " + Table + " ADD COLUMN x String",
		"CREATE TABLE reader_t (x String) ENGINE = Memory",
		"GRANT INSERT ON otel.otel_traces TO amp_reader",
	} {
		refused("reader", e.reader, sql)
	}
	for _, sql := range []string{"SELECT count() FROM " + Table, "DROP TABLE " + Table, "DELETE FROM " + Table + " WHERE 1"} {
		refused("writer", e.writer, sql)
	}
	for _, sql := range []string{"SELECT count() FROM " + Table, insert, "DELETE FROM " + Table + " WHERE 1"} {
		refused("migrator", e.migrator, sql)
	}
	for _, sql := range []string{
		"SELECT count() FROM " + Table,
		insert,
		"DROP TABLE " + Table,
		"ALTER TABLE " + Table + " UPDATE SpanName = 'x' WHERE 1",
		"ALTER TABLE " + Table + " MODIFY TTL toDateTime(Timestamp) + toIntervalDay(1)",
	} {
		refused("cleaner", e.cleaner, sql)
	}
	historyInsert := "INSERT INTO " + HistoryTable + " (version, checksum) VALUES ('999_x', 'x')"
	refused("reader", e.reader, historyInsert)
	refused("reader", e.reader, "DROP TABLE "+HistoryTable)

	// Only the scorer inserts scores, and it may do nothing else.
	scoreInsert := "INSERT INTO " + ScoresTable + " (org_id, trace_id) VALUES ('org-a', 'x')"
	for who, c := range map[string]*client{"reader": e.reader, "writer": e.writer, "cleaner": e.cleaner, "migrator": e.migrator} {
		refused(who, c, scoreInsert)
	}
	for _, sql := range []string{
		"SELECT count() FROM " + ScoresTable,
		"SELECT count() FROM " + Table,
		"DELETE FROM " + ScoresTable + " WHERE 1",
		"ALTER TABLE " + ScoresTable + " DELETE WHERE 1",
		"ALTER TABLE " + ScoresTable + " UPDATE explanation = 'x' WHERE 1",
		"TRUNCATE TABLE " + ScoresTable,
		"DROP TABLE " + ScoresTable,
		insert,
		historyInsert,
	} {
		refused("scorer", e.scorer, sql)
	}
	for _, sql := range []string{"SELECT count() FROM " + ScoresTable, "DROP TABLE " + ScoresTable, "ALTER TABLE " + ScoresTable + " UPDATE explanation = 'x' WHERE 1"} {
		refused("cleaner", e.cleaner, sql)
	}
	for _, sql := range []string{"DELETE FROM " + ScoresTable + " WHERE 1", "TRUNCATE TABLE " + ScoresTable, "DROP TABLE " + ScoresTable} {
		refused("reader", e.reader, sql)
	}
	if err := e.scorer.exec(ctx, scoreInsert, nil); err != nil {
		t.Errorf("scorer: %q = %v, want it inserted", scoreInsert, err)
	}

	page, err := e.readerStore(t).QueryTraces(ctx, seed("org-a", "agent-1", "").Scope, store.TraceQuery{})
	if err != nil || totalOf(page) != 1 {
		t.Errorf("reader QueryTraces = %+v, %v; want the one trace", page, err)
	}
}

// The reader's profile bounds a read below the client's timeout and cancels
// it when the client disconnects.
func TestReaderProfile(t *testing.T) {
	e := clickhouseEnv(t)
	var got struct {
		MaxExecutionTime int `json:"max_execution_time"`
		CancelOnClose    int `json:"cancel_on_close"`
	}
	err := e.reader.query(context.Background(), "SELECT toUInt32(getSetting('max_execution_time')) AS max_execution_time, "+
		"toUInt8(getSetting('cancel_http_readonly_queries_on_client_close')) AS cancel_on_close", nil,
		func(line []byte) error { return json.Unmarshal(line, &got) })
	if err != nil || got.MaxExecutionTime != 25 || got.CancelOnClose != 1 {
		t.Errorf("reader settings = %+v, %v; want max_execution_time 25 and cancel_http_readonly_queries_on_client_close 1", got, err)
	}
}

// The reader can't lift its time limit, nor turn it off with 0.
func TestReaderCannotRaiseItsTimeLimit(t *testing.T) {
	e := clickhouseEnv(t)
	for _, v := range []string{"26", "0"} {
		var ce *Error
		err := e.reader.exec(context.Background(), "SELECT 1 SETTINGS max_execution_time = "+v, nil)
		if !errors.As(err, &ce) || !strings.Contains(ce.Message, "SETTING_CONSTRAINT_VIOLATION") {
			t.Errorf("reader max_execution_time = %s: %v, want refused by the profile's constraint", v, err)
		}
	}
}

func TestCrossOrgReadsSeeNothing(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	e.insert(t, records([]storetest.Seed{
		seed("org-a", "agent-1", "trace-a"),
		seed("org-b", "agent-1", "trace-b"),
	}))
	s := e.readerStore(t)
	other := seed("org-c", "agent-1", "").Scope

	if page, err := s.QueryTraces(ctx, other, store.TraceQuery{}); err != nil || totalOf(page) != 0 || len(page.Traces) != 0 {
		t.Errorf("QueryTraces(org-c) = %+v, %v; want nothing", page, err)
	}
	for _, tr := range []string{"trace-a", "trace-b"} {
		if page, err := s.QueryTraceSpans(ctx, other, tr, store.SpanQuery{}); err != nil || len(page.Spans) != 0 {
			t.Errorf("QueryTraceSpans(org-c, %s) = %+v, %v; want nothing", tr, page, err)
		}
		if d, err := s.GetSpanDetails(ctx, other, tr, "root"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("GetSpanDetails(org-c, %s) = %+v, %v; want ErrNotFound", tr, d, err)
		}
	}
	// An org-wide scope of org-a sees only org-a's trace.
	orgA := store.Scope{OrgID: "org-a"}
	if page, err := s.QueryTraces(ctx, orgA, store.TraceQuery{}); err != nil || totalOf(page) != 1 || page.Traces[0].TraceID != "trace-a" {
		t.Errorf("QueryTraces(org-a) = %+v, %v; want only trace-a", page, err)
	}
}

// A trace is listed when its root span starts in the window, and is
// summarised from its spans up to traceSpread after the window.
func TestQueryTracesSummarisesTheWholeTrace(t *testing.T) {
	e := clickhouseEnv(t)
	sd := seed("org-a", "agent-1", "trace-a")
	root := sd.Spans[0].StartTime
	childEnd := root.Add(time.Hour + time.Second)
	sd.Spans = append(sd.Spans, store.SpanDetails{
		SpanID: "child", ParentSpanID: "root", SpanName: "chat", StartTime: root.Add(time.Hour), DurationNs: int64(time.Second),
	}, store.SpanDetails{
		SpanID: "late", ParentSpanID: "root", SpanName: "chat", StartTime: root.Add(48 * time.Hour), DurationNs: int64(time.Second),
	})
	e.insert(t, records([]storetest.Seed{sd}))
	s := e.readerStore(t)
	ctx := context.Background()

	page, err := s.QueryTraces(ctx, sd.Scope, store.TraceQuery{StartTime: root.Add(30 * time.Minute), EndTime: root.Add(2 * time.Hour)})
	if err != nil || len(page.Traces) != 0 || page.Total == nil || *page.Total != 0 {
		t.Fatalf("QueryTraces over the child only = %+v, %v; want no trace", page, err)
	}

	page, err = s.QueryTraces(ctx, sd.Scope, store.TraceQuery{StartTime: root.Add(-time.Minute), EndTime: root.Add(time.Minute)})
	if err != nil || len(page.Traces) != 1 {
		t.Fatalf("QueryTraces over the root = %+v, %v; want trace-a", page, err)
	}
	if tr := page.Traces[0]; tr.SpanCount != 2 || tr.RootSpanID != "root" || !tr.StartTime.Equal(root) || !tr.EndTime.Equal(childEnd) {
		t.Errorf("trace = %+v; want 2 spans from root at %v to %v", tr, root, childEnd)
	}
}

// A span an agent sends with the evaluation library's scope name is an
// ordinary span: the list counts it and the span list holds it.
func TestASpanOfAnyScopeIsTheAgents(t *testing.T) {
	e := clickhouseEnv(t)
	sd := seed("org-a", "agent-1", "trace-a")
	root := sd.Spans[0].StartTime
	sd.Spans = append(sd.Spans, store.SpanDetails{
		SpanID: "judged", ParentSpanID: "root", SpanName: "gen_ai.evaluation.result", StartTime: root.Add(time.Millisecond), DurationNs: int64(time.Millisecond),
	})
	rows := records([]storetest.Seed{sd})
	rows[1].ScopeName = "amp.evaluation"
	e.insert(t, rows)
	s := e.readerStore(t)
	ctx := context.Background()

	page, err := s.QueryTraces(ctx, sd.Scope, store.TraceQuery{StartTime: root.Add(-time.Minute), EndTime: root.Add(time.Minute)})
	if err != nil || len(page.Traces) != 1 || page.Traces[0].SpanCount != 2 {
		t.Fatalf("QueryTraces = %+v, %v; want trace-a with both spans", page, err)
	}
	spans, err := s.QueryTraceSpans(ctx, sd.Scope, "trace-a", store.SpanQuery{SortOrder: "asc"})
	if err != nil || len(spans.Spans) != 2 || spans.Spans[1].SpanID != "judged" {
		t.Errorf("QueryTraceSpans = %+v, %v; want root and judged", spans, err)
	}
}

func TestDeleteAgent(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	e.insert(t, records([]storetest.Seed{
		seed("org-a", "agent-1", "trace-a1"),
		seed("org-a", "agent-2", "trace-a2"),
		seed("org-b", "agent-1", "trace-b1"),
	}))
	deleter := e.store(t, "amp_cleaner", os.Getenv("AMP_CLICKHOUSE_CLEANER_PASSWORD"))

	for range 2 { // the second delete finds nothing and succeeds
		if err := deleter.DeleteAgent(ctx, "org-a", "agent-1"); err != nil {
			t.Fatalf("DeleteAgent: %v", err)
		}
	}

	s := e.readerStore(t)
	for _, tc := range []struct {
		org, agent string
		want       int
	}{
		{"org-a", "agent-1", 0},
		{"org-a", "agent-2", 1},
		{"org-b", "agent-1", 1},
	} {
		page, err := s.QueryTraces(ctx, seed(tc.org, tc.agent, "").Scope, store.TraceQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if totalOf(page) != tc.want {
			t.Errorf("%s/%s: %d traces after deleting org-a/agent-1, want %d", tc.org, tc.agent, totalOf(page), tc.want)
		}
	}
}

func TestSchemaHistory(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()

	// The migrator recorded every file; the reader reads the same record.
	want, err := e.migratorSchema(t, 0).Applied(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := want["001_init"]; !ok {
		t.Fatalf("migrator Applied = %v, want 001_init recorded", want)
	}
	got, err := e.schema(t, "amp_reader", os.Getenv("AMP_CLICKHOUSE_READER_PASSWORD"), 0).Applied(ctx)
	if err != nil || len(got) != len(want) || got["001_init"] != want["001_init"] {
		t.Errorf("reader Applied = %v, %v; want %v", got, err, want)
	}

	// Applying a file again is safe, and its record is not duplicated.
	body, err := fs.ReadFile(Migrations(), "001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.migratorSchema(t, 0).Apply(ctx, "001_init", want["001_init"], body); err != nil {
		t.Fatalf("re-applying 001: %v", err)
	}
	again, err := e.migratorSchema(t, 0).Applied(ctx)
	if err != nil || len(again) != len(want) {
		t.Errorf("Applied after re-applying = %v, %v; want %v", again, err, want)
	}
}

// A second migration applies nothing, and a build whose applied file was
// edited is refused before anything is applied.
func TestMigrateTwiceThenAnEditedFile(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	files, err := fs.Glob(Migrations(), "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("schema files = %v, %v", files, err)
	}
	for run := 1; run <= 2; run++ {
		res, err := store.Migrate(ctx, e.migratorSchema(t, 0))
		if err != nil || res.Total != len(files) || res.Applied != 0 {
			t.Fatalf("run %d = %+v, %v; want %d files, none applied (the suite applied them)", run, res, err, len(files))
		}
	}
	edited := fstest.MapFS{}
	for _, f := range files {
		body, err := fs.ReadFile(Migrations(), f)
		if err != nil {
			t.Fatal(err)
		}
		edited[f] = &fstest.MapFile{Data: append(body, []byte("\n-- edited")...)}
	}
	s, err := NewSchema(SchemaConfig{URL: e.url, User: "amp_migrator", Password: os.Getenv("AMP_CLICKHOUSE_MIGRATOR_PASSWORD")}, edited)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, s); err == nil || !strings.Contains(err.Error(), "clickhouse schema 001_init changed after it was applied") {
		t.Fatalf("Migrate with an edited file = %v, want it refused", err)
	}
}

// Two migrate steps at once (amp-observability migrate takes no lock) may
// both apply every file: from an empty store, every file applied twice in
// order leaves one record per file and keeps the spans written in between.
func TestApplyingEveryFileTwice(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	t.Cleanup(func() { e.restoreSchema(t) })
	for _, q := range []string{"DROP TABLE IF EXISTS " + Table, "DROP TABLE IF EXISTS " + ScoresTable, "TRUNCATE TABLE " + HistoryTable} {
		if err := e.admin.exec(ctx, q, nil); err != nil {
			t.Fatal(err)
		}
	}
	files, err := fs.Glob(Migrations(), "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("schema files = %v, %v", files, err)
	}
	want := map[string]string{}
	for pass := 1; pass <= 2; pass++ {
		for _, f := range files {
			body, err := fs.ReadFile(Migrations(), f)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(body)
			version := strings.TrimSuffix(f, ".sql")
			want[version] = hex.EncodeToString(sum[:])
			if err := e.migratorSchema(t, 0).Apply(ctx, version, want[version], body); err != nil {
				t.Fatalf("pass %d, %s: %v", pass, f, err)
			}
		}
		if pass == 1 {
			e.insert(t, records([]storetest.Seed{seed("org-twice", "agent-twice", "trace-twice")}))
		}
	}
	got, err := e.migratorSchema(t, 0).Applied(ctx)
	if err != nil || len(got) != len(want) {
		t.Fatalf("Applied = %v, %v; want %v", got, err, want)
	}
	for v, sum := range want {
		if got[v] != sum {
			t.Errorf("Applied[%s] = %q, want %q", v, got[v], sum)
		}
	}
	var n string
	err = e.admin.query(ctx, "SELECT toString(count()) AS n FROM "+Table+" WHERE TraceId = 'trace-twice'", nil,
		func(line []byte) error {
			var r struct {
				N string `json:"n"`
			}
			err := json.Unmarshal(line, &r)
			n = r.N
			return err
		})
	if err != nil || n != "1" {
		t.Errorf("spans written between the passes = %q, %v; want 1", n, err)
	}
}

// A span table another writer created without the scope columns is refused,
// not recorded as migrated.
func TestApplyRefusesAForeignSpanTable(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	t.Cleanup(func() { e.restoreSchema(t) })
	for _, q := range []string{
		"DROP TABLE " + Table,
		"CREATE TABLE " + Table + " (Timestamp DateTime64(9), TraceId String) ENGINE = MergeTree ORDER BY Timestamp",
		"DELETE FROM " + HistoryTable + " WHERE version = '001_init'",
	} {
		if err := e.admin.exec(ctx, q, nil); err != nil {
			t.Fatal(err)
		}
	}
	body, err := fs.ReadFile(Migrations(), "001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	err = e.migratorSchema(t, 0).Apply(ctx, "001_init", "sum", body)
	if err == nil || !strings.Contains(err.Error(), "drop or rename that table") || strings.Contains(err.Error(), "clickhouse.database") {
		t.Fatalf("Apply over a foreign table = %v, want a refusal saying to drop or rename it", err)
	}
	applied, err := e.migratorSchema(t, 0).Applied(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := applied["001_init"]; ok {
		t.Errorf("Applied = %v, want 001_init not recorded", applied)
	}
}

// restoreSchema drops the span and score tables and their record, whatever
// state a test left them in, and applies the schema again.
func (e testEnv) restoreSchema(tb testing.TB) {
	tb.Helper()
	for _, q := range []string{
		"DROP TABLE IF EXISTS " + Table,
		"DROP TABLE IF EXISTS " + ScoresTable,
		"DELETE FROM " + HistoryTable + " WHERE version = '001_init'",
	} {
		if err := e.admin.exec(context.Background(), q, nil); err != nil {
			tb.Fatal(err)
		}
	}
	e.applySchema(tb)
}

// Without the span table or the score table the reader sees nothing
// applied, though the history still records it, so the module is not ready.
func TestAppliedWithoutTheSpanTable(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	t.Cleanup(func() { e.restoreSchema(t) })
	for _, table := range []string{Table, ScoresTable} {
		if err := e.admin.exec(ctx, "DROP TABLE "+table, nil); err != nil {
			t.Fatal(err)
		}
		applied, err := e.schema(t, "amp_reader", os.Getenv("AMP_CLICKHOUSE_READER_PASSWORD"), 0).Applied(ctx)
		if err != nil || len(applied) != 0 {
			t.Errorf("without %s, reader Applied = %v, %v; want nothing applied", table, applied, err)
		}
		e.restoreSchema(t)
	}
}

func TestSettleSetsTheTTL(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	engineOf := func(table string) string {
		var out string
		if err := e.admin.query(ctx, "SELECT engine_full FROM system.tables WHERE database = 'otel' AND name = '"+table+"'", nil,
			func(line []byte) error {
				var r struct {
					E string `json:"engine_full"`
				}
				err := json.Unmarshal(line, &r)
				out = r.E
				return err
			}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	engine := func() string { return engineOf(Table) }
	// Far-off TTLs, so the other tests' November 2026 spans and scores never expire.
	for _, days := range []int{3651, 3650, 3650} {
		if err := e.migratorSchema(t, days).Settle(ctx); err != nil {
			t.Fatalf("Settle(%d): %v", days, err)
		}
		if want := fmt.Sprintf("TTL toDateTime(Timestamp) + toIntervalDay(%d) ", days); !strings.Contains(engine(), want) {
			t.Errorf("after Settle(%d) the table is %q, want %q", days, engine(), want)
		}
		if want := fmt.Sprintf("TTL toDateTime(trace_start) + toIntervalDay(%d) ", days); !strings.Contains(engineOf(ScoresTable), want) {
			t.Errorf("after Settle(%d) the score table is %q, want %q", days, engineOf(ScoresTable), want)
		}
	}
	// Zero leaves it as it is.
	if err := e.migratorSchema(t, 0).Settle(ctx); err != nil || !strings.Contains(engine(), "toIntervalDay(3650)") {
		t.Errorf("Settle(0) = %v, table %q; want the TTL unchanged", err, engine())
	}
}

// seed is a one-span trace of agent in org; traceID may be empty for a Scope.
func seed(org, agent, traceID string) storetest.Seed {
	start := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC)
	return storetest.Seed{
		Scope: store.Scope{OrgID: org, ProjectID: "project-1", AgentID: agent},
		Trace: store.Trace{TraceID: traceID},
		Spans: []store.SpanDetails{{SpanID: "root", SpanName: "invoke_agent", StartTime: start, DurationNs: int64(time.Second)}},
	}
}

// BenchmarkQueryTracesOneAgentDay lists the first page of one agent's traces
// over a day holding a million of its spans, next to a million spans of
// other agents and orgs.
func BenchmarkQueryTracesOneAgentDay(b *testing.B) {
	e := clickhouseEnv(b)
	ctx := context.Background()
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	fill := `INSERT INTO ` + Table + ` (Timestamp, TraceId, SpanId, ParentSpanId, SpanName, SpanKind, ResourceAttributes, Duration)
SELECT
  fromUnixTimestamp64Nano(toInt64({start:Int64}) + intDiv(number, 10) * 860000000 + (number % 10) * 1000000),
  concat({prefix:String}, toString(intDiv(number, 10))),
  toString(number),
  if(number % 10 = 0, '', toString(number - number % 10)),
  'span', 'Internal',
  map('agent-manager/org-id', {org:String}, 'agent-manager/agent-uid', {agent:String}, 'agent-manager/project-uid', 'project-1'),
  1000000
FROM numbers(1000000)`
	for _, p := range []map[string]string{
		{"prefix": "t-", "org": "org-a", "agent": "agent-1"},
		{"prefix": "o-", "org": "org-a", "agent": "agent-2"},
		{"prefix": "x-", "org": "org-b", "agent": "agent-1"},
	} {
		p["start"] = fmt.Sprint(day.UnixNano())
		if err := e.admin.exec(ctx, fill, p); err != nil {
			b.Fatal(err)
		}
	}
	s := e.readerStore(b)
	sc := seed("org-a", "agent-1", "").Scope
	q := store.TraceQuery{StartTime: day, EndTime: day.Add(24 * time.Hour), Limit: 20, SortOrder: "desc"}
	b.Run("unfiltered", func(b *testing.B) {
		for range b.N {
			page, err := s.QueryTraces(ctx, sc, q)
			if err != nil {
				b.Fatal(err)
			}
			if totalOf(page) != 100000 || len(page.Traces) != 20 {
				b.Fatalf("got %d of %d traces, want 20 of 100000", len(page.Traces), totalOf(page))
			}
		}
	})
	minTokens := int64(1)
	for name, f := range map[string]store.TraceFilters{
		"status":       {Status: "error"},
		"minTokens":    {MinTokens: &minTokens},
		"conversation": {ConversationID: "c-1"},
		"toolError":    {ToolError: true},
		"every filter": {Status: "ok", MinTokens: &minTokens, Model: "gpt", ConversationID: "c-1", Tool: "search", ToolError: true, MCPServer: "github"},
	} {
		b.Run(name, func(b *testing.B) {
			fq := q
			fq.Filters = f
			for range b.N {
				if _, err := s.QueryTraces(ctx, sc, fq); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// TestControllerReadsOnlyTheTokensOrganization runs observability-controller
// over the reader login: two organizations whose project and agent share IDs,
// and a second agent, each read only with its own organization's token.
func TestControllerReadsOnlyTheTokensOrganization(t *testing.T) {
	e := clickhouseEnv(t)
	start := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC)
	mk := func(org, agent string) storetest.Seed {
		return storetest.Seed{
			Scope: store.Scope{OrgID: org + "-id", ProjectID: "shop-id", AgentID: agent + "-id"},
			Trace: store.Trace{TraceID: org + "-" + agent},
			Spans: []store.SpanDetails{{SpanID: "root", SpanName: "invoke_agent", StartTime: start, DurationNs: int64(time.Second)}},
		}
	}
	e.insert(t, records([]storetest.Seed{mk("qs-acme", "bot"), mk("qs-acme", "pal"), mk("qs-other", "bot")}))

	core, get := e.controllerService(t)
	const window = "startTime=2026-11-01T00:00:00Z&endTime=2026-11-02T00:00:00Z"
	now := time.Now()
	tokens := map[string]string{}
	for _, org := range []string{"qs-acme", "qs-other"} {
		tokens[org] = core.Sign(t, controllertest.User(org, now))
	}
	ids := func(agent string) string { return "projectId=shop-id&agentId=" + agent + "-id&" }
	for want, s := range map[string]struct{ org, agent string }{
		"qs-acme-bot": {"qs-acme", "bot"}, "qs-acme-pal": {"qs-acme", "pal"}, "qs-other-bot": {"qs-other", "bot"},
	} {
		code, body := get("/api/v1/traces?"+ids(s.agent)+window, tokens[s.org])
		var list struct {
			Traces []struct {
				TraceID string `json:"traceId"`
			} `json:"traces"`
		}
		if err := json.Unmarshal(body, &list); err != nil || code != http.StatusOK || len(list.Traces) != 1 || list.Traces[0].TraceID != want {
			t.Errorf("%s's %s listed %d %s, want only %s", s.org, s.agent, code, body, want)
		}
		if code, body := get("/api/v1/traces/"+want+"/spans/root?"+ids(s.agent), tokens[s.org]); code != http.StatusOK {
			t.Errorf("%s's own span: %d %s", want, code, body)
		}
	}
	for name, c := range map[string]struct{ path, token string }{
		"org A's token, org B's span": {"/api/v1/traces/qs-other-bot/spans/root?" + ids("bot"), tokens["qs-acme"]},
		"one agent, another's span":   {"/api/v1/traces/qs-acme-pal/spans/root?" + ids("bot"), tokens["qs-acme"]},
	} {
		if code, _ := get(c.path, c.token); code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", name, code)
		}
	}
	if code, body := get("/api/v1/traces?"+ids("pal")+window, tokens["qs-other"]); code != http.StatusOK || strings.Contains(string(body), "qs-") {
		t.Errorf("org B's token, org A's agent: %d %s, want no traces", code, body)
	}
	if code, _ := get("/api/v1/traces?"+ids("bot")+window, core.Sign(t, controllertest.Heartbeat("qs-acme", now))); code != http.StatusUnauthorized {
		t.Errorf("a heartbeat token: %d, want 401", code)
	}
}

// controllerService serves observability-controller over the reader login,
// trusting tokens the returned signer signs; get reads a route with a
// token.
func (e testEnv) controllerService(t *testing.T) (core controllertest.Signer, get func(path, token string) (int, []byte)) {
	t.Helper()
	core = controllertest.NewSigner(t, "k1")
	keys, err := controller.ParseKeys(controllertest.KeySet(t, core))
	if err != nil {
		t.Fatal(err)
	}
	users := controller.UserTokens{Keys: keys, Issuers: []string{controllertest.Issuer}, Audiences: []string{controllertest.Audience}}
	srv := httptest.NewServer(controller.NewServer(e.readerStore(t), users, nil, slog.New(slog.DiscardHandler)).Handler())
	t.Cleanup(srv.Close)
	return core, func(path, token string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, b
	}
}

// TestControllerFiltersAndPages runs a filter, cursor paging and a trace's
// status through observability-controller over the reader login; another
// organization's cursor is refused.
func TestControllerFiltersAndPages(t *testing.T) {
	e := clickhouseEnv(t)
	start := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC)
	var seeds []storetest.Seed
	for _, org := range []string{"qp-acme", "qp-other"} {
		for i, code := range []string{"Ok", "Error", "Ok"} {
			at := start.Add(time.Duration(i) * time.Minute)
			seeds = append(seeds, storetest.Seed{
				Scope: store.Scope{OrgID: org + "-id", ProjectID: "shop-id", AgentID: "bot-id"},
				Trace: store.Trace{TraceID: fmt.Sprintf("%s-%d", org, i)},
				Spans: []store.SpanDetails{{
					SpanID: "root", SpanName: "invoke_agent", StartTime: at, DurationNs: int64(time.Second),
					Status: &store.SpanStatus{Code: code},
				}},
			})
		}
	}
	e.insert(t, records(seeds))
	core, get := e.controllerService(t)
	now := time.Now()
	acme := core.Sign(t, controllertest.User("qp-acme", now))
	other := core.Sign(t, controllertest.User("qp-other", now))
	const window = "projectId=shop-id&agentId=bot-id&startTime=2026-11-01T00:00:00Z&endTime=2026-11-02T00:00:00Z"
	type page struct {
		Traces []struct {
			TraceID string `json:"traceId"`
			Status  *struct {
				ErrorCount int `json:"errorCount"`
			} `json:"status"`
		} `json:"traces"`
		Pagination struct {
			Total      *int   `json:"total"`
			NextCursor string `json:"nextCursor"`
		} `json:"pagination"`
	}
	list := func(query, token string) page {
		t.Helper()
		code, body := get("/api/v1/traces?"+window+"&"+query, token)
		var p page
		if err := json.Unmarshal(body, &p); err != nil || code != http.StatusOK {
			t.Fatalf("list %s = %d %s", query, code, body)
		}
		return p
	}
	ids := func(p page) []string {
		var out []string
		for _, tr := range p.Traces {
			out = append(out, tr.TraceID)
		}
		return out
	}

	failed := list("status=error", acme)
	if got := ids(failed); !slices.Equal(got, []string{"qp-acme-1"}) || failed.Traces[0].Status == nil || failed.Traces[0].Status.ErrorCount != 1 {
		t.Errorf("status=error listed %v, want qp-acme-1 with errorCount 1", got)
	}
	var all []string
	q := "limit=2"
	for range 3 {
		p := list(q, acme)
		if p.Pagination.Total == nil || *p.Pagination.Total != 3 {
			t.Errorf("page total = %v, want 3", p.Pagination.Total)
		}
		all = append(all, ids(p)...)
		if p.Pagination.NextCursor == "" {
			break
		}
		q = "limit=2&cursor=" + url.QueryEscape(p.Pagination.NextCursor)
	}
	if !slices.Equal(all, []string{"qp-acme-2", "qp-acme-1", "qp-acme-0"}) {
		t.Errorf("paged %v, want every trace once, newest first", all)
	}
	cursor := list("limit=1", acme).Pagination.NextCursor
	if code, body := get("/api/v1/traces?"+window+"&limit=1&cursor="+url.QueryEscape(cursor), other); code != http.StatusBadRequest ||
		!strings.Contains(string(body), "invalid cursor") {
		t.Errorf("org A's cursor with org B's token = %d %s, want 400 invalid cursor", code, body)
	}
}

// TestOverviewReadsOneLeafInputAndOutput lists a trace whose LLM leaves
// carry more message text than one row may hold: the overview reads only the
// first leaf's input and the last leaf's output.
func TestOverviewReadsOneLeafInputAndOutput(t *testing.T) {
	e := clickhouseEnv(t)
	start := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC)
	big := strings.Repeat("x", 600*1024)
	sd := storetest.Seed{
		Scope: store.Scope{OrgID: "big-org", ProjectID: "p", AgentID: "a"},
		Trace: store.Trace{TraceID: "big-trace"},
		Spans: []store.SpanDetails{{SpanID: "root", SpanName: "invoke_agent", StartTime: start, DurationNs: int64(time.Minute)}},
	}
	const leaves = 30
	for i := range leaves {
		in := fmt.Sprintf(`[{"role":"user","content":"question %d %s"}]`, i, big)
		if i == 0 {
			in = `[{"role":"user","content":"first question"}]`
		}
		sd.Spans = append(sd.Spans, store.SpanDetails{
			SpanID: fmt.Sprint("leaf-", i), ParentSpanID: "root", SpanName: "chat gpt-4o",
			StartTime: start.Add(time.Duration(i+1) * time.Second), DurationNs: int64(time.Second),
			Attributes: map[string]any{
				"gen_ai.input.messages":  in,
				"gen_ai.output.messages": fmt.Sprintf(`[{"role":"assistant","content":"answer %d %s"}]`, i, big[:1024]),
			},
		})
	}
	e.insert(t, records([]storetest.Seed{sd}))
	page, err := e.readerStore(t).QueryTraces(context.Background(), sd.Scope, store.TraceQuery{
		StartTime: start.Add(-time.Hour), EndTime: start.Add(time.Hour), Limit: 10,
	})
	if err != nil || len(page.Traces) != 1 {
		t.Fatalf("QueryTraces = %+v, %v; want the trace", page, err)
	}
	tr := page.Traces[0]
	if tr.Input != "first question" || !strings.HasPrefix(tr.Output, fmt.Sprintf("answer %d ", leaves-1)) {
		t.Errorf("input %q, output %.20q; want the first leaf's question and the last leaf's answer", tr.Input, tr.Output)
	}
}

// totalOf is a page's total, or -1 when it has none.
func totalOf(page *store.TracePage) int {
	if page == nil || page.Total == nil {
		return -1
	}
	return *page.Total
}
