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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// statement is one request the store sent: its SQL and its org parameter.
type statement struct {
	sql, org string
}

// recordingStore is a Store whose server records each statement and answers no rows.
func recordingStore(t *testing.T) (*Store, func() []statement) {
	t.Helper()
	var mu sync.Mutex
	var got []statement
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		got = append(got, statement{sql: string(body), org: r.URL.Query().Get("param_org")})
	}))
	t.Cleanup(srv.Close)
	s, err := New(Config{URL: srv.URL, User: "amp_reader"})
	if err != nil {
		t.Fatal(err)
	}
	return s, func() []statement {
		mu.Lock()
		defer mu.Unlock()
		return append([]statement(nil), got...)
	}
}

// Every score read goes through FINAL and filters on the Scope's org first; every delete filters on the org first.
func TestScoreStatementsFilterOnTheOrgFirst(t *testing.T) {
	s, sent := recordingStore(t)
	ctx := context.Background()
	sc := store.Scope{OrgID: "org-a", ProjectID: "project-1", AgentID: "agent-1"}
	q := store.MonitorScoreQuery{MonitorID: "m1", StartTime: time.Unix(0, 0), EndTime: time.Now(), Evaluators: []string{"Quality"}, Level: store.LevelTrace}
	reads := map[string]func() error{
		"TraceScores": func() error { _, err := s.TraceScores(ctx, sc, []string{"t1"}); return err },
		"RunScores": func() error {
			_, err := s.RunScores(ctx, sc, "m1", "r1", store.ScorePageQuery{Limit: 1})
			return err
		},
		"MonitorSummary":   func() error { _, err := s.MonitorSummary(ctx, sc, q); return err },
		"MonitorBreakdown": func() error { _, err := s.MonitorBreakdown(ctx, sc, q); return err },
	}
	for _, g := range []store.Granularity{store.GranularityTrace, store.GranularityMinute, store.GranularityHour, store.GranularityDay, store.GranularityWeek} {
		reads["MonitorSeries by "+string(g)] = func() error { _, err := s.MonitorSeries(ctx, sc, q, g, 10); return err }
	}
	for name, read := range reads {
		before := len(sent())
		if err := read(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := sent()[before:]
		if len(got) != 1 || !strings.Contains(got[0].sql, "FROM "+ScoresTable+" FINAL WHERE org_id = {org:String} AND ") ||
			strings.Count(got[0].sql, ScoresTable) != 1 || got[0].org != "org-a" {
			t.Errorf("%s sent %+v; want one read FROM %s FINAL WHERE org_id = {org:String} first, with the Scope's org", name, got, ScoresTable)
		}
	}
	for name, del := range map[string]func() error{
		"DeleteMonitor": func() error { return s.DeleteMonitor(ctx, "org-a", "agent-1", "m1") },
		"DeleteAgent":   func() error { return s.DeleteAgent(ctx, "org-a", "agent-1") },
	} {
		before := len(sent())
		if err := del(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, st := range sent()[before:] {
			if !strings.Contains(st.sql, " WHERE org_id = {org:String} AND agent_id = {agent:String}") || st.org != "org-a" {
				t.Errorf("%s sent %+v; want each delete to filter on the org first", name, st)
			}
		}
	}
	if got := sent(); !strings.HasPrefix(got[len(got)-1].sql, "DELETE FROM "+ScoresTable+" ") {
		t.Errorf("DeleteAgent's last statement = %q, want the score delete after the span delete", got[len(got)-1].sql)
	}
}

// WriteScores sends one INSERT, each row stamped with the Scope, only the last of each key.
func TestWriteScoresStampsTheScope(t *testing.T) {
	s, sent := recordingStore(t)
	sc := store.Scope{OrgID: "org-a", ProjectID: "project-1", AgentID: "agent-1"}
	at := time.Date(2026, 11, 2, 10, 0, 0, 5, time.UTC)
	one, two := 0.1, 0.9
	scores := []store.Score{
		{MonitorID: "m1", RunID: "r1", Evaluator: "Quality", Level: store.LevelTrace, TraceID: "t1", Value: &one, TraceStart: at},
		{MonitorID: "m1", RunID: "r1", Evaluator: "Safety", Level: store.LevelTrace, TraceID: "t1", SkipReason: "no input", TraceStart: at},
		{MonitorID: "m1", RunID: "r1", Evaluator: "Quality", Level: store.LevelTrace, TraceID: "t1", Value: &two, TraceStart: at},
	}
	if err := s.WriteScores(context.Background(), sc, scores); err != nil {
		t.Fatal(err)
	}
	got := sent()
	if len(got) != 1 {
		t.Fatalf("WriteScores sent %d statements, want 1", len(got))
	}
	head, rows, _ := strings.Cut(got[0].sql, "FORMAT JSONEachRow\n")
	if !strings.HasPrefix(head, "INSERT INTO "+ScoresTable+" (") {
		t.Fatalf("WriteScores sent %q", got[0].sql)
	}
	var records []scoreRecord
	for _, line := range strings.Split(strings.TrimSpace(rows), "\n") {
		var r scoreRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		records = append(records, r)
	}
	if len(records) != 2 || records[0].Evaluator != "Safety" || records[0].Score != nil ||
		records[1].Evaluator != "Quality" || *records[1].Score != 0.9 || records[1].TraceStart != "2026-11-02 10:00:00.000000005" {
		t.Errorf("rows = %+v; want Safety skipped, then the last Quality score, to the nanosecond", records)
	}
	for _, r := range records {
		if r.OrgID != "org-a" || r.ProjectID != "project-1" || r.AgentID != "agent-1" {
			t.Errorf("row %+v is not stamped with the Scope", r)
		}
	}
}

// A refused write, read or delete sends nothing.
func TestRefusedScoreCallsSendNothing(t *testing.T) {
	s, sent := recordingStore(t)
	ctx := context.Background()
	v := 0.5
	good := store.Score{MonitorID: "m1", RunID: "r1", Evaluator: "Quality", Level: store.LevelTrace, TraceID: "t1", Value: &v, TraceStart: time.Now()}
	bad := good
	bad.SkipReason = "both"
	for name, err := range map[string]error{
		"a bad score":         s.WriteScores(ctx, store.Scope{OrgID: "org-a", ProjectID: "p", AgentID: "a"}, []store.Score{good, bad}),
		"a write with no org": s.WriteScores(ctx, store.Scope{ProjectID: "p", AgentID: "a"}, []store.Score{good}),
		"no monitor": func() error {
			_, err := s.MonitorSummary(ctx, store.Scope{OrgID: "org-a"}, store.MonitorScoreQuery{})
			return err
		}(),
		"no org": func() error {
			_, err := s.TraceScores(ctx, store.Scope{AgentID: "a"}, []string{"t1"})
			return err
		}(),
		"a bad granularity": func() error {
			_, err := s.MonitorSeries(ctx, store.Scope{OrgID: "org-a"}, store.MonitorScoreQuery{MonitorID: "m1"}, "year", 0)
			return err
		}(),
		"a bad cursor": func() error {
			_, err := s.RunScores(ctx, store.Scope{OrgID: "org-a"}, "m1", "r1", store.ScorePageQuery{Cursor: "x"})
			return err
		}(),
		"a monitor delete with no monitor": s.DeleteMonitor(ctx, "org-a", "agent-1", " "),
		"a monitor delete with no agent":   s.DeleteMonitor(ctx, "org-a", "", "m1"),
	} {
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if err := s.DeleteMonitor(ctx, "", "agent-1", "m1"); !errors.Is(err, store.ErrMissingOrg) {
		t.Errorf("DeleteMonitor with no org = %v, want ErrMissingOrg", err)
	}
	if got := sent(); len(got) != 0 {
		t.Errorf("refused calls sent %+v", got)
	}
}
