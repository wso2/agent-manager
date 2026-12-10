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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/storetest"
)

func (e testEnv) cleanerStore(tb testing.TB) *Store {
	return e.store(tb, "amp_cleaner", os.Getenv("AMP_CLICKHOUSE_CLEANER_PASSWORD"))
}

// The score suite, writing and reading as the reader login and deleting as the cleaner.
func TestScoreStoreSuite(t *testing.T) {
	storetest.RunScores(t, func(t *testing.T) storetest.ScoreBackend {
		e := clickhouseEnv(t)
		return storetest.ScoreBackend{Scores: e.readerStore(t), Cleaner: e.cleanerStore(t)}
	})
}

func TestScoreFilterSuite(t *testing.T) {
	storetest.RunScoreFilter(t, func(t *testing.T, seeds []storetest.Seed) storetest.ScoredStore {
		e := clickhouseEnv(t)
		e.insert(t, records(seeds))
		r := e.readerStore(t)
		return storetest.ScoredStore{Traces: r, Scores: r}
	})
}

// countRows is the score table's rows as stored, replaced ones included.
func (e testEnv) countRows(t *testing.T, where string) int {
	t.Helper()
	n := -1
	err := e.admin.query(context.Background(), "SELECT toUInt32(count()) AS n FROM "+ScoresTable+" WHERE "+where, nil, func(line []byte) error {
		var r struct {
			N int `json:"n"`
		}
		err := json.Unmarshal(line, &r)
		n = r.N
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A rewritten score is a second row until a merge, and FINAL keeps reads to the newest.
func TestReplacedScoresStayUntilMerged(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	if err := e.admin.exec(ctx, "SYSTEM STOP MERGES "+ScoresTable, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.admin.exec(context.Background(), "SYSTEM START MERGES "+ScoresTable, nil) })
	s := e.readerStore(t)
	sc := store.Scope{OrgID: "org-a", ProjectID: "project-1", AgentID: "agent-1"}
	at := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	for i, v := range []float64{0.1, 0.9} {
		score := store.Score{MonitorID: "m1", RunID: fmt.Sprint("r", i), Evaluator: "Quality", Level: store.LevelTrace, TraceID: "t1", Value: &v, TraceStart: at}
		if err := s.WriteScores(ctx, sc, []store.Score{score}); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.countRows(t, "trace_id = 't1'"); n != 2 {
		t.Fatalf("the table holds %d rows of t1, want both writes until a merge", n)
	}
	got, err := s.TraceScores(ctx, sc, []string{"t1"})
	if err != nil || len(got) != 1 || *got[0].Value != 0.9 || got[0].RunID != "r1" {
		t.Errorf("TraceScores = %+v, %v; want only the newest score", got, err)
	}
	page, err := s.RunScores(ctx, sc, "m1", "r0", store.ScorePageQuery{})
	if err != nil || len(page.Scores) != 0 {
		t.Errorf("RunScores of the replaced run = %+v, %v; want none", page, err)
	}
}

// TestScoreGrants: the reader only reads and inserts scores, the cleaner only deletes them, and the other logins can't touch them.
func TestScoreGrants(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	e.insert(t, records([]storetest.Seed{seed("org-a", "agent-1", "trace-1")}))
	sc := store.Scope{OrgID: "org-a", ProjectID: "project-1", AgentID: "agent-1"}
	v := 0.5
	score := store.Score{
		MonitorID: "m1", RunID: "r1", Evaluator: "Quality", Level: store.LevelTrace, TraceID: "trace-1", Value: &v,
		TraceStart: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC),
	}
	reader := e.readerStore(t)
	if err := reader.WriteScores(ctx, sc, []store.Score{score}); err != nil {
		t.Fatalf("the reader inserts scores: %v", err)
	}
	if got, err := reader.TraceScores(ctx, sc, []string{"trace-1"}); err != nil || len(got) != 1 {
		t.Fatalf("the reader reads scores: %+v, %v", got, err)
	}

	refused := func(who string, c *client, sql string) {
		t.Helper()
		var ce *Error
		if err := c.exec(ctx, sql, nil); !errors.As(err, &ce) || !strings.Contains(ce.Message, "Not enough privileges") {
			t.Errorf("%s: %q = %v, want refused for privileges", who, sql, err)
		}
	}
	scoreInsert := "INSERT INTO " + ScoresTable + " (org_id, trace_id) VALUES ('x', 'y')"
	for _, sql := range []string{
		"ALTER TABLE " + ScoresTable + " ADD COLUMN x String",
		"ALTER TABLE " + ScoresTable + " DROP COLUMN explanation",
		"ALTER TABLE " + ScoresTable + " MODIFY TTL toDateTime(trace_start) + toIntervalDay(1)",
		"ALTER TABLE " + ScoresTable + " UPDATE score = 1 WHERE 1",
		"ALTER TABLE " + ScoresTable + " DELETE WHERE 1",
		"DELETE FROM " + ScoresTable + " WHERE 1",
		"TRUNCATE TABLE " + ScoresTable,
		"DROP TABLE " + ScoresTable,
		"RENAME TABLE " + ScoresTable + " TO old_scores",
		"OPTIMIZE TABLE " + ScoresTable + " FINAL",
		"GRANT ALTER DELETE ON otel." + ScoresTable + " TO amp_reader",
		"INSERT INTO " + Table + " (TraceId, SpanId) VALUES ('x', 'y')",
		"INSERT INTO " + Table + " (TraceId, SpanId) SELECT trace_id, span_id FROM " + ScoresTable,
		"DELETE FROM " + Table + " WHERE 1",
		"ALTER TABLE " + Table + " UPDATE SpanName = 'x' WHERE 1",
		"ALTER TABLE " + Table + " MODIFY TTL toDateTime(Timestamp) + toIntervalDay(1)",
		"DROP TABLE " + Table,
		"TRUNCATE TABLE " + Table,
		"CREATE TABLE reader_t (x String) ENGINE = Memory",
		"CREATE TEMPORARY TABLE reader_t (x String)",
	} {
		refused("reader", e.reader, sql)
	}
	for _, sql := range []string{
		"SELECT count() FROM " + ScoresTable,
		scoreInsert,
		"DROP TABLE " + ScoresTable,
		"TRUNCATE TABLE " + ScoresTable,
		"ALTER TABLE " + ScoresTable + " UPDATE score = 1 WHERE 1",
		"ALTER TABLE " + ScoresTable + " ADD COLUMN x String",
	} {
		refused("cleaner", e.cleaner, sql)
	}
	for _, sql := range []string{"SELECT count() FROM " + ScoresTable, scoreInsert, "DELETE FROM " + ScoresTable + " WHERE 1"} {
		refused("writer", e.writer, sql)
		refused("migrator", e.migrator, sql)
	}

	if err := e.cleanerStore(t).DeleteMonitor(ctx, "org-a", "agent-1", "m1"); err != nil {
		t.Fatalf("the cleaner deletes scores: %v", err)
	}
	if got, err := reader.TraceScores(ctx, sc, []string{"trace-1"}); err != nil || len(got) != 0 {
		t.Errorf("after the cleaner's delete: %+v, %v; want none", got, err)
	}
	if page, err := reader.QueryTraces(ctx, sc, store.TraceQuery{}); err != nil || totalOf(page) != 1 {
		t.Errorf("the reader's traces after the score grants checks = %+v, %v; want the one trace", page, err)
	}
}

// indexUse is how one index of a read narrowed it, from EXPLAIN json = 1, indexes = 1.
type indexUse struct {
	Type             string   `json:"Type"`
	Keys             []string `json:"Keys"`
	InitialParts     int      `json:"Initial Parts"`
	SelectedParts    int      `json:"Selected Parts"`
	InitialGranules  int      `json:"Initial Granules"`
	SelectedGranules int      `json:"Selected Granules"`
}

// TestScoreKeyNarrowsALookup: one agent's scores by one evaluator in a window read one day's partition and one key range.
func TestScoreKeyNarrowsALookup(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	fill := "INSERT INTO " + ScoresTable + ` (org_id, project_id, agent_id, monitor_id, run_id, evaluator, level, trace_id, span_id, score, trace_start)
SELECT {org:String}, 'project-1', {agent:String}, 'm1', 'r1', {evaluator:String}, 'trace', concat('t-', toString(number)), '',
  (number % 100) / 100, fromUnixTimestamp64Nano({day:Int64}) + toIntervalSecond(number % 80000)
FROM numbers(30000)`
	day := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	for _, p := range []struct {
		org, agent, evaluator string
		day                   int
	}{
		{"org-a", "agent-1", "Quality", 0},
		{"org-a", "agent-1", "Safety", 0},
		{"org-b", "agent-1", "Quality", 0},
		{"org-a", "agent-2", "Quality", 0},
		{"org-a", "agent-1", "Quality", 1},
	} {
		at := day.AddDate(0, 0, p.day)
		if err := e.admin.exec(ctx, fill, map[string]string{"org": p.org, "agent": p.agent, "evaluator": p.evaluator, "day": fmt.Sprint(at.UnixNano())}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.admin.exec(ctx, "OPTIMIZE TABLE "+ScoresTable+" FINAL", nil); err != nil {
		t.Fatal(err)
	}
	params := map[string]string{"org": "org-a", "agent": "agent-1", "evaluator": "Quality", "min": "0.5"}
	window, _ := timeFilter("trace_start", day, day.Add(24*time.Hour-time.Second), "from", "to", params)
	lookup := "SELECT trace_id FROM " + scoresFinal + " WHERE org_id = {org:String} AND agent_id = {agent:String}" +
		" AND evaluator = {evaluator:String} AND score >= {min:Float64}" + window
	var plan string
	if err := e.reader.query(ctx, "EXPLAIN json = 1, indexes = 1 "+lookup+" FORMAT TSVRaw", params, func(line []byte) error {
		plan += string(line)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var doc []struct {
		Plan json.RawMessage `json:"Plan"`
	}
	if err := json.Unmarshal([]byte(plan), &doc); err != nil || len(doc) != 1 {
		t.Fatalf("EXPLAIN = %s, %v", plan, err)
	}
	uses := map[string]indexUse{}
	var walk func(raw json.RawMessage)
	walk = func(raw json.RawMessage) {
		var node struct {
			Indexes []indexUse        `json:"Indexes"`
			Plans   []json.RawMessage `json:"Plans"`
		}
		_ = json.Unmarshal(raw, &node)
		for _, i := range node.Indexes {
			uses[i.Type] = i
		}
		for _, p := range node.Plans {
			walk(p)
		}
	}
	walk(doc[0].Plan)
	pk, part := uses["PrimaryKey"], uses["Partition"]
	if !slices.Equal(pk.Keys, []string{"org_id", "agent_id", "evaluator"}) || pk.SelectedGranules*3 > pk.InitialGranules {
		t.Errorf("primary key use = %+v; want org_id, agent_id and evaluator to select at most a third of the granules", pk)
	}
	if minmax := uses["MinMax"]; minmax.SelectedParts >= minmax.InitialParts || part.SelectedParts != 1 {
		t.Errorf("partition use = %+v, %+v; want the window to select its one day", minmax, part)
	}
}

// Settle gives the score table the span table's retention, from each score's trace start.
func TestSettleSetsTheScoreTTL(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	engine := func(table string) string {
		var out string
		if err := e.admin.query(ctx, "SELECT engine_full FROM system.tables WHERE database = 'otel' AND name = {t:String}", map[string]string{"t": table},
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
	// Far off, so the other tests' November 2026 scores never expire.
	for _, days := range []int{3651, 3650} {
		if err := e.migratorSchema(t, days).Settle(ctx); err != nil {
			t.Fatalf("Settle(%d): %v", days, err)
		}
		if want := fmt.Sprintf("TTL toDateTime(trace_start) + toIntervalDay(%d) ", days); !strings.Contains(engine(ScoresTable), want) {
			t.Errorf("after Settle(%d) the score table is %q, want %q", days, engine(ScoresTable), want)
		}
		if want := fmt.Sprintf("TTL toDateTime(Timestamp) + toIntervalDay(%d) ", days); !strings.Contains(engine(Table), want) {
			t.Errorf("after Settle(%d) the span table is %q, want %q", days, engine(Table), want)
		}
	}
}

// Without the score table the reader sees nothing applied, so migrate creates it again.
func TestAppliedWithoutTheScoreTable(t *testing.T) {
	e := clickhouseEnv(t)
	ctx := context.Background()
	t.Cleanup(func() { e.restoreSchema(t) })
	if err := e.admin.exec(ctx, "DROP TABLE "+ScoresTable, nil); err != nil {
		t.Fatal(err)
	}
	applied, err := e.schema(t, "amp_reader", os.Getenv("AMP_CLICKHOUSE_READER_PASSWORD"), 0).Applied(ctx)
	if err != nil || len(applied) != 0 {
		t.Errorf("reader Applied = %v, %v; want nothing applied", applied, err)
	}
	if _, err := store.Migrate(ctx, e.migratorSchema(t, 0)); err != nil {
		t.Fatal(err)
	}
	if n := e.countRows(t, "1"); n != 0 {
		t.Errorf("the recreated score table holds %d rows, want 0", n)
	}
}
