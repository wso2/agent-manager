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
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// Every statement a Store method sends says, right after each read of the span table, that it leaves score spans out
// or reads only them; a method this test doesn't call fails it, so a new query can't forget.
func TestEveryReadOfTheSpanTableSkipsOrSelectsScoreSpans(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	// One row that every query's reader takes: a trace, a span of it and a gateway span under a span of the agent.
	const row = `{"trace_id":"t","span_count":1,"root_span_id":"r","start_ns":1,"end_ns":2,"total":1,"TraceId":"t","SpanId":"s","ParentSpanId":"p","agent_parent":1}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		bodies = append(bodies, string(body))
		_, _ = io.WriteString(w, row+"\n")
	}))
	defer srv.Close()
	s, err := New(Config{URL: srv.URL, User: "amp_reader"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sc := store.Scope{OrgID: "org-a", ProjectID: "project-1", AgentID: "agent-1"}
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	half := 0.5
	monitors := []string{"mon-1"}
	calls := map[string]func() error{
		"QueryTraces": func() error {
			if _, err := s.QueryTraces(ctx, sc, store.TraceQuery{StartTime: from, EndTime: to, Limit: 10}); err != nil {
				return err
			}
			_, err := s.QueryTraces(ctx, sc, store.TraceQuery{
				StartTime: from, EndTime: to, Limit: 10, ScoreMonitors: monitors,
				Filters: store.TraceFilters{MinScore: &half, MaxScore: &half, Evaluator: "Helpful", ScoreLevel: store.ScoreLevelSpan},
			})
			return err
		},
		"QueryTraceSpans": func() error {
			_, err := s.QueryTraceSpans(ctx, sc, "t", store.SpanQuery{StartTime: from, EndTime: to, IncludeAttributes: true})
			return err
		},
		"QuerySpansByTrace": func() error {
			_, err := s.QuerySpansByTrace(ctx, sc, []string{"t"}, store.SpanQuery{StartTime: from, EndTime: to, Limit: 5})
			return err
		},
		"GetSpanDetails": func() error {
			if _, err := s.GetSpanDetails(ctx, sc, "t", "s"); err != nil {
				return err
			}
			// A span the agent doesn't have is looked for among the gateway's.
			_, err := s.spanDetails(ctx, gatewayFilter(sc, map[string]string{}), map[string]string{"trace": "t", "span": "s"})
			return err
		},
		"NewestSpan":  func() error { _, err := s.NewestSpan(ctx, from, to); return err },
		"DeleteAgent": func() error { return s.DeleteAgent(ctx, sc.OrgID, sc.AgentID) },
		"TraceScores": func() error {
			_, err := s.TraceScores(ctx, sc, store.TraceScoreQuery{TraceIDs: []string{"t"}, MonitorIDs: monitors, StartTime: from, EndTime: to})
			return err
		},
		"RunScores": func() error {
			_, err := s.RunScores(ctx, sc, store.RunScoreQuery{MonitorID: "mon-1", RunID: "run-1", StartTime: from, EndTime: to, Limit: 10})
			return err
		},
		"TraceSeries": func() error {
			q := store.MonitorScoreQuery{MonitorID: "mon-1", StartTime: from, EndTime: to, Evaluators: []string{"Helpful"}, Level: store.LevelTrace}
			_, err := s.TraceSeries(ctx, sc, q, 10)
			return err
		},
	}
	typ := reflect.TypeOf(s)
	for i := range typ.NumMethod() {
		name := typ.Method(i).Name
		call, ok := calls[name]
		if !ok {
			t.Errorf("Store.%s is not called here: add it, so its statements are checked", name)
			continue
		}
		mu.Lock()
		before := len(bodies)
		mu.Unlock()
		if err := call(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		mu.Lock()
		sent := bodies[before:]
		mu.Unlock()
		if len(sent) == 0 {
			t.Errorf("%s sent no statement", name)
		}
		for _, sql := range sent {
			if strings.HasPrefix(sql, "DELETE FROM "+Table) {
				continue
			}
			// What follows each read, up to the next, starts with that read's WHERE.
			reads := strings.Split(sql, "FROM "+Table)[1:]
			if len(reads) == 0 {
				t.Errorf("%s sent a statement that reads no span table:\n%s", name, sql)
			}
			for i, read := range reads {
				if !strings.Contains(read, noScores) && !strings.Contains(read, onlyScores) {
					t.Errorf("%s: read %d of the span table doesn't say whether score spans are read:\n%s", name, i+1, sql)
				}
			}
		}
	}
	if len(calls) != typ.NumMethod() {
		t.Errorf("%d calls for %d Store methods: drop the ones that are gone", len(calls), typ.NumMethod())
	}
}

// A score read with nothing to read, and a score filter with no monitor, send no statement.
func TestScoreReadsOfNothingRunNoQuery(t *testing.T) {
	s, err := New(Config{URL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sc := store.Scope{OrgID: "org-a"}
	if got, err := s.TraceScores(ctx, sc, store.TraceScoreQuery{TraceIDs: []string{"t"}}); err != nil || len(got) != 0 {
		t.Errorf("TraceScores with no monitor = %v, %v; want none", got, err)
	}
	if got, err := s.TraceScores(ctx, sc, store.TraceScoreQuery{MonitorIDs: []string{"m"}}); err != nil || len(got) != 0 {
		t.Errorf("TraceScores with no trace = %v, %v; want none", got, err)
	}
	zero := 0.0
	page, err := s.QueryTraces(ctx, sc, store.TraceQuery{Filters: store.TraceFilters{MinScore: &zero}})
	if err != nil || len(page.Traces) != 0 || page.Total == nil || *page.Total != 0 {
		t.Errorf("a score filter with no monitor = %+v, %v; want an empty page", page, err)
	}
}

// A stored score is read as the run sent it; a row no run could have sent is dropped.
func TestScoreRow(t *testing.T) {
	good := scoreRow{
		TraceID: "t", MonitorID: "m", Evaluator: "Helpful", SpanID: "s", ScoredAt: "2026-11-01T10:00:00.000000001Z", RunID: "r",
		Level: store.LevelLLM, Value: "0.25", Explanation: "why", SpanLabel: "gpt-4o", AtNs: 5,
	}
	sc, ok := good.score()
	if !ok || sc.Value == nil || *sc.Value != 0.25 || sc.ScoredAt.Nanosecond() != 1 || !sc.At.Equal(time.Unix(0, 5)) || sc.SpanID != "s" {
		t.Errorf("score() = %+v, %v; want the row's score", sc, ok)
	}
	skipped := good
	skipped.Value, skipped.SkipReason = "", "no output"
	if sc, ok := skipped.score(); !ok || sc.Value != nil || sc.SkipReason != "no output" {
		t.Errorf("a skipped row = %+v, %v; want no value and its reason", sc, ok)
	}
	for name, change := range map[string]func(*scoreRow){
		"no monitor":        func(r *scoreRow) { r.MonitorID = "" },
		"no run":            func(r *scoreRow) { r.RunID = "" },
		"no evaluator":      func(r *scoreRow) { r.Evaluator = "" },
		"unknown level":     func(r *scoreRow) { r.Level = "span" },
		"no scored time":    func(r *scoreRow) { r.ScoredAt = "" },
		"a value no number": func(r *scoreRow) { r.Value = "high" },
	} {
		bad := good
		change(&bad)
		if sc, ok := bad.score(); ok {
			t.Errorf("%s: score() = %+v, want it dropped", name, sc)
		}
	}
}
