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
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// scoreEntry is a score as written under its Scope.
type scoreEntry struct {
	scope store.Scope
	score store.Score
}

// WriteScores stores scores under the Scope; a score with a stored key, or a later one in the call, replaces it.
func (m *Store) WriteScores(_ context.Context, s store.Scope, scores []store.Score) error {
	if err := store.CheckScores(s, scores); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	scope := store.Scope{OrgID: s.OrgID, ProjectID: s.ProjectID, AgentID: s.AgentID}
	for _, sc := range scores {
		sc = copyScore(sc)
		sc.CreatedAt = now
		k := store.KeyOf(scope, sc)
		i := slices.IndexFunc(m.scores, func(e scoreEntry) bool { return store.KeyOf(e.scope, e.score) == k })
		if i >= 0 {
			m.scores[i] = scoreEntry{scope: scope, score: sc}
		} else {
			m.scores = append(m.scores, scoreEntry{scope: scope, score: sc})
		}
	}
	return nil
}

// DeleteMonitor drops the scores of an agent's monitor in an organization.
func (m *Store) DeleteMonitor(_ context.Context, orgID, agentID, monitorID string) error {
	if err := store.CheckDelete(orgID, agentID, monitorID); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropScores(func(e scoreEntry) bool {
		return e.scope.OrgID == orgID && e.scope.AgentID == agentID && e.score.MonitorID == monitorID
	})
	return nil
}

// dropScores removes the scores drop reports, under the lock.
// matchScores reports whether trace e has a score of its own scope that meets f's score filter.
func (m *Store) matchScores(f store.TraceFilters, e entry) bool {
	if !f.HasScoreFilter() {
		return true
	}
	return slices.ContainsFunc(m.scores, func(se scoreEntry) bool {
		return se.scope == e.scope && se.score.TraceID == e.trace.TraceID && f.MatchScore(se.score)
	})
}

func (m *Store) dropScores(drop func(scoreEntry) bool) {
	m.scores = slices.DeleteFunc(m.scores, drop)
}

// scoresIn is the Scope's scores that keep passes, copied, under the lock.
func (m *Store) scoresIn(s store.Scope, keep func(store.Score) bool) []store.Score {
	m.queries++
	var out []store.Score
	for _, e := range m.scores {
		if inScope(e.scope, s) && keep(e.score) {
			out = append(out, copyScore(e.score))
		}
	}
	return out
}

// copyScore is sc with its own value.
func copyScore(sc store.Score) store.Score {
	if sc.Value != nil {
		v := *sc.Value
		sc.Value = &v
	}
	return sc
}

// TraceScores lists the Scope's scores of the given traces.
func (m *Store) TraceScores(_ context.Context, s store.Scope, traceIDs []string) ([]store.Score, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.scoresIn(s, func(sc store.Score) bool { return slices.Contains(traceIDs, sc.TraceID) })
	slices.SortFunc(out, func(a, b store.Score) int {
		return cmp.Or(cmp.Compare(a.TraceID, b.TraceID), cmp.Compare(a.MonitorID, b.MonitorID),
			cmp.Compare(a.Evaluator, b.Evaluator), cmp.Compare(a.SpanID, b.SpanID))
	})
	return orEmpty(out), nil
}

// RunScores lists one monitor run's scores in the Scope, a page at a time.
func (m *Store) RunScores(_ context.Context, s store.Scope, monitorID, runID string, q store.ScorePageQuery) (*store.ScorePage, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	var after *store.ScoreCursorKey
	if q.Cursor != "" {
		k, err := store.DecodeScoreCursor(q.Cursor)
		if err != nil {
			return nil, err
		}
		after = &k
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.scoresIn(s, func(sc store.Score) bool {
		return sc.MonitorID == monitorID && sc.RunID == runID && (after == nil || after.After(sc.Evaluator, sc.TraceID, sc.SpanID))
	})
	slices.SortFunc(out, func(a, b store.Score) int {
		return cmp.Or(cmp.Compare(a.Evaluator, b.Evaluator), cmp.Compare(a.TraceID, b.TraceID), cmp.Compare(a.SpanID, b.SpanID))
	})
	page := &store.ScorePage{Scores: orEmpty(out)}
	if q.Limit > 0 && len(out) > q.Limit {
		page.Scores = out[:q.Limit]
		last := out[q.Limit-1]
		page.NextCursor = store.EncodeScoreCursor(store.ScoreCursorKey{Evaluator: last.Evaluator, TraceID: last.TraceID, SpanID: last.SpanID})
	}
	return page, nil
}

// monitorScores is the Scope's scores q picks, under the lock.
func (m *Store) monitorScores(s store.Scope, q store.MonitorScoreQuery) []store.Score {
	return m.scoresIn(s, func(sc store.Score) bool {
		return sc.MonitorID == q.MonitorID && inWindow(sc.TraceStart, q.StartTime, q.EndTime) &&
			(len(q.Evaluators) == 0 || slices.Contains(q.Evaluators, sc.Evaluator)) &&
			(q.Level == "" || sc.Level == q.Level)
	})
}

// MonitorSummary totals each evaluator's scores of one monitor, by evaluator and level.
func (m *Store) MonitorSummary(_ context.Context, s store.Scope, q store.MonitorScoreQuery) ([]store.EvaluatorSummary, error) {
	if err := q.Check(s); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	type key struct{ evaluator, level string }
	groups := map[key]*tally{}
	for _, sc := range m.monitorScores(s, q) {
		groupOf(groups, key{sc.Evaluator, sc.Level}).add(sc.Value)
	}
	out := []store.EvaluatorSummary{}
	for k, t := range groups {
		out = append(out, store.EvaluatorSummary{Evaluator: k.evaluator, Level: k.level, Count: t.count, Skipped: t.skipped, Mean: t.mean()})
	}
	slices.SortFunc(out, func(a, b store.EvaluatorSummary) int {
		return cmp.Or(cmp.Compare(a.Evaluator, b.Evaluator), cmp.Compare(a.Level, b.Level))
	})
	return out, nil
}

// MonitorSeries is each evaluator's scores of one monitor by trace, or by time bucket of trace means.
func (m *Store) MonitorSeries(_ context.Context, s store.Scope, q store.MonitorScoreQuery, g store.Granularity, limit int) ([]store.SeriesPoint, error) {
	if err := q.Check(s); err != nil {
		return nil, err
	}
	if err := g.Check(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	type traceKey struct{ evaluator, traceID string }
	traces := map[traceKey]*tally{}
	starts := map[traceKey]time.Time{}
	for _, sc := range m.monitorScores(s, q) {
		k := traceKey{sc.Evaluator, sc.TraceID}
		groupOf(traces, k).add(sc.Value)
		if at, ok := starts[k]; !ok || sc.TraceStart.Before(at) {
			starts[k] = sc.TraceStart
		}
	}
	out := []store.SeriesPoint{}
	if g == store.GranularityTrace {
		for k, t := range traces {
			out = append(out, store.SeriesPoint{
				Evaluator: k.evaluator, Time: starts[k].UTC(), TraceID: k.traceID,
				Count: t.count, Skipped: t.skipped, Mean: t.mean(),
			})
		}
	} else {
		type bucketKey struct {
			evaluator string
			at        time.Time
		}
		buckets := map[bucketKey]*tally{}
		for k, t := range traces {
			groupOf(buckets, bucketKey{k.evaluator, g.BucketStart(starts[k])}).add(t.mean())
		}
		for k, t := range buckets {
			out = append(out, store.SeriesPoint{Evaluator: k.evaluator, Time: k.at, Count: t.count, Skipped: t.skipped, Mean: t.mean()})
		}
	}
	slices.SortFunc(out, func(a, b store.SeriesPoint) int {
		return cmp.Or(cmp.Compare(a.Evaluator, b.Evaluator), a.Time.Compare(b.Time), cmp.Compare(a.TraceID, b.TraceID))
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// MonitorBreakdown totals one monitor's span scores by span label and evaluator.
func (m *Store) MonitorBreakdown(_ context.Context, s store.Scope, q store.MonitorScoreQuery) ([]store.LabelSummary, error) {
	if err := q.Check(s); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	type key struct{ label, evaluator string }
	groups := map[key]*tally{}
	for _, sc := range m.monitorScores(s, q) {
		if sc.SpanID != "" {
			groupOf(groups, key{sc.SpanLabel, sc.Evaluator}).add(sc.Value)
		}
	}
	out := []store.LabelSummary{}
	for k, t := range groups {
		out = append(out, store.LabelSummary{Label: k.label, Evaluator: k.evaluator, Count: t.count, Skipped: t.skipped, Mean: t.mean()})
	}
	slices.SortFunc(out, func(a, b store.LabelSummary) int {
		return cmp.Or(cmp.Compare(a.Label, b.Label), cmp.Compare(a.Evaluator, b.Evaluator))
	})
	return out, nil
}

// tally counts values, nil ones as skipped, and sums the others.
type tally struct {
	count, skipped int
	sum            float64
}

func (t *tally) add(v *float64) {
	t.count++
	if v == nil {
		t.skipped++
		return
	}
	t.sum += *v
}

// mean is the mean of the values not skipped; nil when there are none.
func (t *tally) mean() *float64 {
	if t.count == t.skipped {
		return nil
	}
	v := t.sum / float64(t.count-t.skipped)
	return &v
}

// groupOf is groups[k], added when missing.
func groupOf[K comparable](groups map[K]*tally, k K) *tally {
	t, ok := groups[k]
	if !ok {
		t = &tally{}
		groups[k] = t
	}
	return t
}

// orEmpty is scores, or an empty list for none.
func orEmpty(scores []store.Score) []store.Score {
	if scores == nil {
		return []store.Score{}
	}
	return scores
}
