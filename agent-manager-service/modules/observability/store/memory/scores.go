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

package memory

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// scoreEntry is one span in store.ScoreScope, of a trace stored under scope.
type scoreEntry struct {
	scope   store.Scope
	traceID string
	span    store.SpanDetails
}

var _ store.ScoreReader = (*Store)(nil)

// newestScores is the newest score of each monitor, evaluator and scored span among the Scope's labelled score spans
// that keep passes and that start from from to to; the caller holds the lock.
func (m *Store) newestScores(s store.Scope, monitorIDs []string, from, to time.Time, keep func(traceID string) bool) []store.Score {
	var spans []store.ScoreSpan
	for _, e := range m.scores {
		if !inScope(e.scope, s) || !inWindow(e.span.StartTime, from, to) || !keep(e.traceID) {
			continue
		}
		if sp, ok := store.ScoreOf(e.traceID, e.span); ok && slices.Contains(monitorIDs, sp.MonitorID) {
			spans = append(spans, sp)
		}
	}
	return store.NewestScores(spans)
}

// matchScore reports whether the trace passes q's score filter, if it has one.
func (m *Store) matchScore(s store.Scope, q store.TraceQuery, traceID string) bool {
	if !q.Filters.HasScoreFilter() {
		return true
	}
	from, to := store.TraceBounds(q.StartTime, q.EndTime)
	scores := m.newestScores(s, q.ScoreMonitors, from, to, func(id string) bool { return id == traceID })
	return slices.ContainsFunc(scores, q.Filters.MatchScore)
}

// TraceScores lists the scores of q's traces in the Scope.
func (m *Store) TraceScores(_ context.Context, s store.Scope, q store.TraceScoreQuery) ([]store.Score, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queries++
	from, to := store.TraceBounds(q.StartTime, q.EndTime)
	return m.newestScores(s, q.MonitorIDs, from, to, func(id string) bool { return slices.Contains(q.TraceIDs, id) }), nil
}

// RunScores pages the scores of q's run that no later run replaced.
func (m *Store) RunScores(_ context.Context, s store.Scope, q store.RunScoreQuery) (*store.ScorePage, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queries++
	from, to := store.TraceBounds(q.StartTime, q.EndTime)
	scores := m.newestScores(s, []string{q.MonitorID}, from, to, func(string) bool { return true })
	scores = slices.DeleteFunc(scores, func(sc store.Score) bool { return sc.RunID != q.RunID })
	slices.SortFunc(scores, func(a, b store.Score) int {
		return cmp.Or(strings.Compare(a.Evaluator, b.Evaluator), strings.Compare(a.TraceID, b.TraceID), strings.Compare(a.SpanID, b.SpanID))
	})
	return store.RunScoresPage(scores, q)
}

// TraceSeries totals q's monitor's scores per trace and evaluator, for the Scope's traces that start in the window.
func (m *Store) TraceSeries(_ context.Context, s store.Scope, q store.MonitorScoreQuery, limit int) ([]store.TracePoint, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queries++
	starts := map[string]bool{}
	for _, e := range m.entries {
		if inScope(e.scope, s) && inWindow(e.trace.StartTime, q.StartTime, q.EndTime) {
			starts[e.trace.TraceID] = true
		}
	}
	from, to := store.TraceBounds(q.StartTime, q.EndTime)
	type key struct{ evaluator, trace string }
	points := map[key]*store.TracePoint{}
	for _, sc := range m.newestScores(s, []string{q.MonitorID}, from, to, func(id string) bool { return starts[id] }) {
		if q.Level != "" && sc.Level != q.Level || len(q.Evaluators) > 0 && !slices.Contains(q.Evaluators, sc.Evaluator) {
			continue
		}
		k := key{sc.Evaluator, sc.TraceID}
		p := points[k]
		if p == nil {
			p = &store.TracePoint{Evaluator: sc.Evaluator, TraceID: sc.TraceID, At: sc.At}
			points[k] = p
		}
		if sc.At.Before(p.At) {
			p.At = sc.At
		}
		p.Count++
		if sc.Value == nil {
			p.Skipped++
		} else {
			p.Sum += *sc.Value
		}
	}
	out := make([]store.TracePoint, 0, len(points))
	for _, p := range points {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b store.TracePoint) int {
		return cmp.Or(a.At.Compare(b.At), strings.Compare(a.TraceID, b.TraceID), strings.Compare(a.Evaluator, b.Evaluator))
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
