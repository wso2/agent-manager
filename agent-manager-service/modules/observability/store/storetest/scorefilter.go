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

package storetest

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// ScoredStore is one backend's trace store and score store.
type ScoredStore struct {
	Traces store.TraceStore
	Scores store.ScoreStore
}

// NewScoredStore returns a backend holding exactly seeds and no scores.
type NewScoredStore func(t *testing.T, seeds []Seed) ScoredStore

// RunScoreFilter runs the score filter suite against the backend newStore builds.
func RunScoreFilter(t *testing.T, newStore NewScoredStore) {
	t.Run("ScoreFilter", func(t *testing.T) { testScoreFilter(t, newStore) })
	t.Run("ScoreFilterPaging", func(t *testing.T) { testScoreFilterPaging(t, newStore) })
}

// scoredTraces are five traces of org-a and one of org-b with t4's ID, and their scores:
// t1 trace 0.9, span 0.1, two spans; t2 trace 0.3, span 0.8; t3 skipped; t4 none in
// org-a, 0.99 in org-b; t5 rewritten from 0.2 to 0.95.
func scoredTraces(t *testing.T, newStore NewScoredStore) (ScoredStore, store.Scope) {
	t.Helper()
	orgA, orgB := scoreScope("org-a"), scoreScope("org-b")
	at := func(i int) time.Time { return windowStart.Add(time.Duration(i) * time.Minute) }
	root := func(d time.Duration) spanSpec { return spanSpec{id: "r", name: "invoke_agent bot", dur: d} }
	seeds := []Seed{
		traceSeed(orgA, "t1", at(1), root(2*time.Second), spanSpec{id: "c", parent: "r", name: "chat gpt-4o", dur: time.Second}),
		traceSeed(orgA, "t2", at(2), root(time.Second)),
		traceSeed(orgA, "t3", at(3), root(time.Second)),
		traceSeed(orgA, "t4", at(4), root(time.Second)),
		traceSeed(orgA, "t5", at(5), root(time.Second)),
		traceSeed(orgB, "t4", at(4), root(time.Second)),
	}
	b := newStore(t, seeds)
	writeScores := func(s store.Scope, scores ...store.Score) {
		t.Helper()
		if err := b.Scores.WriteScores(context.Background(), s, scores); err != nil {
			t.Fatalf("WriteScores: %v", err)
		}
	}
	writeScores(orgA,
		traceScore("m1", "r1", "correctness", "t1", at(1), val(0.9)),
		spanScore("m1", "r1", "helpfulness", store.LevelAgent, "t1", "t1/r", "bot", at(1), val(0.1)),
		traceScore("m1", "r1", "correctness", "t2", at(2), val(0.3)),
		spanScore("m1", "r1", "helpfulness", store.LevelAgent, "t2", "t2/r", "bot", at(2), val(0.8)),
		traceScore("m1", "r1", "correctness", "t3", at(3), nil),
		traceScore("m1", "r1", "correctness", "t5", at(5), val(0.2)),
	)
	writeScores(orgA, traceScore("m1", "r2", "correctness", "t5", at(5), val(0.95)))
	writeScores(orgB, traceScore("m1", "r1", "correctness", "t4", at(4), val(0.99)))
	return b, orgA
}

func f64(v float64) *float64 { return &v }

// testScoreFilter: each field alone and with two other filters; skipped and
// missing scores, another org's and replaced ones never match.
func testScoreFilter(t *testing.T, newStore NewScoredStore) {
	b, orgA := scoredTraces(t, newStore)
	for _, tc := range []struct {
		name string
		f    store.TraceFilters
		want []string
	}{
		{"min", store.TraceFilters{MinScore: f64(0.5)}, []string{"t1", "t5"}},
		{"max counts the newest score", store.TraceFilters{MaxScore: f64(0.5)}, []string{"t2"}},
		{"min and max", store.TraceFilters{MinScore: f64(0.2), MaxScore: f64(0.5)}, []string{"t2"}},
		{"evaluator", store.TraceFilters{Evaluator: "correctness"}, []string{"t1", "t2", "t5"}},
		{"evaluator at trace level has no span scores", store.TraceFilters{Evaluator: "helpfulness"}, nil},
		{"span level", store.TraceFilters{ScoreLevel: store.ScoreLevelSpan, MinScore: f64(0.5)}, []string{"t2"}},
		{"trace level", store.TraceFilters{ScoreLevel: store.ScoreLevelTrace, MinScore: f64(0.5)}, []string{"t1", "t5"}},
		{"span level and evaluator", store.TraceFilters{
			ScoreLevel: store.ScoreLevelSpan, Evaluator: "helpfulness", MaxScore: f64(0.5),
		}, []string{"t1"}},
		{"with two other filters", store.TraceFilters{
			MinScore: f64(0.5), MinSpanCount: i64(2), MinDurationMs: i64(1500),
		}, []string{"t1"}},
		{"evaluator is text", store.TraceFilters{Evaluator: "x' OR 1=1 --"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := b.Traces.QueryTraces(context.Background(), orgA, store.TraceQuery{
				StartTime: windowStart, EndTime: windowEnd, Limit: 100, SortOrder: "asc", Filters: tc.f,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := ids(page); !slices.Equal(got, tc.want) {
				t.Errorf("traces = %v, want %v", got, tc.want)
			}
		})
	}
}

// testScoreFilterPaging: one trace a page, every match once, in order.
func testScoreFilterPaging(t *testing.T, newStore NewScoredStore) {
	b, orgA := scoredTraces(t, newStore)
	for order, want := range map[string][]string{"asc": {"t1", "t2", "t5"}, "desc": {"t5", "t2", "t1"}} {
		pages := pageAll(t, b.Traces, orgA, store.TraceQuery{
			StartTime: windowStart, EndTime: windowEnd, Limit: 1, SortOrder: order,
			Filters: store.TraceFilters{MinScore: f64(0)},
		})
		var got []string
		for _, p := range pages {
			got = append(got, ids(p)...)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: traces = %v, want %v", order, got, want)
		}
	}
}
