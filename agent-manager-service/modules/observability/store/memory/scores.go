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

var _ store.ScoreStore = (*Store)(nil)

// scoreEntry is a stored score with the Scope it was written under.
type scoreEntry struct {
	scope store.Scope
	score store.Score
}

// WriteScores keeps each score unless a score of a later run holds its key.
func (m *Store) WriteScores(_ context.Context, s store.Scope, scores []store.Score) error {
	if err := store.CheckScores(s, scores); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.scores == nil {
		m.scores = map[store.ScoreKey]scoreEntry{}
	}
	for _, sc := range scores {
		key := store.KeyOf(s, sc)
		if old, ok := m.scores[key]; ok && old.score.RunCreatedAt.After(sc.RunCreatedAt) {
			continue
		}
		m.scores[key] = scoreEntry{scope: s, score: sc}
	}
	return nil
}

// matching are the Scope's scores of monitorIDs whose trace started from from to to that keep holds, unsorted.
func (m *Store) matching(s store.Scope, monitorIDs []string, from, to time.Time, keep func(store.Score) bool) []store.Score {
	var out []store.Score
	for _, e := range m.scores {
		if inScope(e.scope, s) && slices.Contains(monitorIDs, e.score.MonitorID) && inWindow(e.score.TraceStart, from, to) && keep(e.score) {
			out = append(out, e.score)
		}
	}
	return out
}

// TraceScores are the Scope's scores of monitorIDs for traceIDs that started from from to to.
func (m *Store) TraceScores(_ context.Context, s store.Scope, monitorIDs, traceIDs []string, from, to time.Time) ([]store.Score, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.matching(s, monitorIDs, from, to, func(sc store.Score) bool { return slices.Contains(traceIDs, sc.TraceID) })
	slices.SortFunc(out, func(a, b store.Score) int {
		return cmp.Or(strings.Compare(a.TraceID, b.TraceID), strings.Compare(a.MonitorID, b.MonitorID),
			strings.Compare(a.Evaluator, b.Evaluator), strings.Compare(a.SpanID, b.SpanID))
	})
	return append([]store.Score{}, out...), nil
}

// TraceTotals are each monitor's evaluator's totals over each of traceIDs and its spans.
func (m *Store) TraceTotals(ctx context.Context, s store.Scope, monitorIDs, traceIDs []string, from, to time.Time) ([]store.ScoreTotal, error) {
	scores, err := m.TraceScores(ctx, s, monitorIDs, traceIDs, from, to)
	if err != nil {
		return nil, err
	}
	out := []store.ScoreTotal{}
	for _, sc := range scores {
		n := len(out) - 1
		if n < 0 || out[n].TraceID != sc.TraceID || out[n].MonitorID != sc.MonitorID || out[n].Evaluator != sc.Evaluator {
			out = append(out, store.ScoreTotal{TraceID: sc.TraceID, MonitorID: sc.MonitorID, Evaluator: sc.Evaluator, Level: sc.Level})
			n++
		}
		add(&out[n].Count, &out[n].Skipped, &out[n].Sum, sc)
	}
	return out, nil
}

// add counts sc into a total.
func add(count, skipped *int, sum *float64, sc store.Score) {
	*count++
	if sc.Value == nil {
		*skipped++
		return
	}
	*sum += *sc.Value
}

// RunScores are up to limit of the run's scores in the Scope after after, the scores no later run replaced.
func (m *Store) RunScores(_ context.Context, s store.Scope, monitorID, runID string, after *store.ScorePosition, limit int) ([]store.Score, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.matching(s, []string{monitorID}, time.Time{}, time.Time{}, func(sc store.Score) bool {
		return sc.RunID == runID && (after == nil || after.Before(sc.Evaluator, sc.TraceID, sc.SpanID))
	})
	slices.SortFunc(out, func(a, b store.Score) int {
		return cmp.Or(strings.Compare(a.Evaluator, b.Evaluator), strings.Compare(a.TraceID, b.TraceID), strings.Compare(a.SpanID, b.SpanID))
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return append([]store.Score{}, out...), nil
}

// ScorePoints are a monitor's chart points by evaluator: each trace's scores, or each minute's traces', oldest first.
func (m *Store) ScorePoints(_ context.Context, s store.Scope, q store.PointQuery) ([]store.ScorePoint, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	scores := m.matching(s, []string{q.MonitorID}, q.From, q.To, func(sc store.Score) bool {
		return (len(q.Evaluators) == 0 || slices.Contains(q.Evaluators, sc.Evaluator)) && (q.Level == "" || sc.Level == q.Level)
	})
	type key struct{ evaluator, trace string }
	traces := map[key]*store.ScorePoint{}
	for _, sc := range scores {
		p := traces[key{sc.Evaluator, sc.TraceID}]
		if p == nil {
			p = &store.ScorePoint{Evaluator: sc.Evaluator, TraceID: sc.TraceID, At: sc.TraceStart}
			traces[key{sc.Evaluator, sc.TraceID}] = p
		}
		// A trace's point is at the earliest start a run saw for it.
		if sc.TraceStart.Before(p.At) {
			p.At = sc.TraceStart
		}
		add(&p.Count, &p.Skipped, &p.Sum, sc)
	}
	out := make([]store.ScorePoint, 0, len(traces))
	for _, p := range traces {
		out = append(out, *p)
	}
	if q.ByMinute {
		type minute struct {
			evaluator string
			at        time.Time
		}
		minutes := map[minute]*store.ScorePoint{}
		for _, p := range out {
			k := minute{p.Evaluator, p.At.UTC().Truncate(time.Minute)}
			if minutes[k] == nil {
				minutes[k] = &store.ScorePoint{Evaluator: k.evaluator, At: k.at}
			}
			minutes[k].Count, minutes[k].Skipped, minutes[k].Sum = minutes[k].Count+p.Count, minutes[k].Skipped+p.Skipped, minutes[k].Sum+p.Sum
		}
		out = out[:0]
		for _, p := range minutes {
			out = append(out, *p)
		}
	}
	slices.SortFunc(out, func(a, b store.ScorePoint) int {
		return cmp.Or(a.At.Compare(b.At), strings.Compare(a.TraceID, b.TraceID), strings.Compare(a.Evaluator, b.Evaluator))
	})
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

// DeleteAgentScores drops an agent's scores in an organization.
func (m *Store) DeleteAgentScores(_ context.Context, orgID, agentID string) error {
	if orgID == "" {
		return store.ErrMissingOrg
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, e := range m.scores {
		if e.scope.OrgID == orgID && e.scope.AgentID == agentID {
			delete(m.scores, key)
		}
	}
	return nil
}

// hasScore reports whether the trace e, listed in the Scope, has a score f keeps that started from from to to.
func (m *Store) hasScore(s store.Scope, e entry, f *store.ScoreFilter, from, to time.Time) bool {
	for _, se := range m.scores {
		if se.scope == e.scope && se.score.TraceID == e.trace.TraceID && inScope(se.scope, s) &&
			slices.Contains(f.Monitors, se.score.MonitorID) && inWindow(se.score.TraceStart, from, to) && f.Matches(se.score) {
			return true
		}
	}
	return false
}
