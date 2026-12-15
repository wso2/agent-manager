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

// Package memory is an in-process store.TraceStore.
package memory

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

type entry struct {
	scope store.Scope
	trace store.Trace
	spans []store.SpanDetails
}

// Store holds traces in memory and filters them on the Scope.
type Store struct {
	mu      sync.Mutex
	entries []entry
	// scores are the spans in store.ScoreScope, which no trace query reads.
	scores  []scoreEntry
	queries int
}

var (
	_ store.TraceStore       = (*Store)(nil)
	_ store.NewestSpanReader = (*Store)(nil)
)

// New returns an empty Store.
func New() *Store {
	return &Store{}
}

// Add stores trace and its spans under scope; its spans in store.ScoreScope are kept apart, as AddSpans keeps them.
func (m *Store) Add(scope store.Scope, trace store.Trace, spans ...store.SpanDetails) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.keepScores(scope, trace.TraceID, spans)
	if len(spans) > 0 && len(kept) == 0 {
		return
	}
	m.entries = append(m.entries, entry{scope: scope, trace: trace, spans: kept})
}

// AddSpans stores spans in store.ScoreScope under scope, for a trace it may already hold; other spans are dropped.
func (m *Store) AddSpans(scope store.Scope, traceID string, spans ...store.SpanDetails) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keepScores(scope, traceID, spans)
}

// keepScores stores the spans in store.ScoreScope apart and returns the others.
func (m *Store) keepScores(scope store.Scope, traceID string, spans []store.SpanDetails) []store.SpanDetails {
	var others []store.SpanDetails
	for _, d := range spans {
		if d.ScopeName == store.ScoreScope {
			m.scores = append(m.scores, scoreEntry{scope: scope, traceID: traceID, span: d})
			continue
		}
		others = append(others, d)
	}
	return others
}

// Queries counts the lookups the Store has run.
func (m *Store) Queries() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.queries
}

// DeleteAgent drops an agent's traces in an organization.
func (m *Store) DeleteAgent(_ context.Context, orgID, agentID string) error {
	if orgID == "" {
		return store.ErrMissingOrg
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.entries[:0]
	for _, e := range m.entries {
		if e.scope.OrgID != orgID || e.scope.AgentID != agentID {
			kept = append(kept, e)
		}
	}
	clear(m.entries[len(kept):])
	m.entries = kept
	m.scores = slices.DeleteFunc(m.scores, func(e scoreEntry) bool { return e.scope.OrgID == orgID && e.scope.AgentID == agentID })
	return nil
}

// NewestSpan returns the start of the newest stored span from from to to.
func (m *Store) NewestSpan(_ context.Context, from, to time.Time) (time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queries++

	var newest time.Time
	for _, e := range m.entries {
		for _, d := range e.spans {
			if inWindow(d.StartTime, from, to) && d.StartTime.After(newest) {
				newest = d.StartTime
			}
		}
	}
	return newest, nil
}

// cursorTag starts the memory store's cursors: the backend and the cursor version.
const cursorTag = "mem1"

// QueryTraces lists the Scope's traces in the window that pass the filters,
// one page at a time. A trace stored with spans is counted and filtered within
// store.TraceBounds of the window, as its span list is.
func (m *Store) QueryTraces(_ context.Context, s store.Scope, q store.TraceQuery) (*store.TracePage, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	order := "desc"
	if q.SortOrder == "asc" {
		order = "asc"
	}
	var after *store.CursorKey
	if q.Cursor != "" {
		k, err := store.DecodeCursor(cursorTag, s, q.Filters, q.Cursor, order)
		if err != nil {
			return nil, err
		}
		after = &k
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queries++

	from, to := store.TraceBounds(q.StartTime, q.EndTime)
	matched := []entry{}
	for _, e := range m.entries {
		if !inScope(e.scope, s) || !inWindow(e.trace.StartTime, q.StartTime, q.EndTime) {
			continue
		}
		if len(e.spans) > 0 {
			e.spans = spansIn(e.spans, from, to)
			e.trace.SpanCount = len(e.spans)
			e.trace = withSpanTimes(e.trace, e.spans)
		}
		if store.MatchTrace(q.Filters, e.trace, e.spans) && m.matchScore(s, q, e.trace.TraceID) {
			matched = append(matched, e)
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		a, b := matched[i].trace, matched[j].trace
		k := store.CursorKey{Order: order, StartNs: a.StartTime.UnixNano(), TraceID: a.TraceID}
		return k.After(b.StartTime.UnixNano(), b.TraceID)
	})
	total := len(matched)
	if after != nil {
		i := sort.Search(len(matched), func(i int) bool {
			return after.After(matched[i].trace.StartTime.UnixNano(), matched[i].trace.TraceID)
		})
		matched = matched[i:]
	}
	page := &store.TracePage{Total: &total}
	if q.Limit > 0 && len(matched) > q.Limit {
		matched = matched[:q.Limit]
		last := matched[q.Limit-1].trace
		page.NextCursor = store.EncodeCursor(cursorTag, s, q.Filters, store.CursorKey{
			Order: order, StartNs: last.StartTime.UnixNano(), TraceID: last.TraceID,
		})
	}
	// The overview is read for the page's traces only.
	page.Traces = make([]store.Trace, 0, len(matched))
	for _, e := range matched {
		page.Traces = append(page.Traces, store.Overview(e.trace, e.spans))
	}
	return page, nil
}

// QueryTraceSpans lists one of the Scope's traces' spans, within
// store.TraceBounds of the window.
func (m *Store) QueryTraceSpans(_ context.Context, s store.Scope, traceID string, q store.SpanQuery) (*store.SpanPage, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queries++

	e, ok := m.find(s, traceID)
	if !ok {
		return &store.SpanPage{Spans: []store.Span{}}, nil
	}
	return spansOf(m.withGatewaySpans(s, e, q.StartTime, q.EndTime), q), nil
}

// QuerySpansByTrace lists several of the Scope's traces' spans in one lookup.
func (m *Store) QuerySpansByTrace(_ context.Context, s store.Scope, traceIDs []string, q store.SpanQuery) (map[string]*store.SpanPage, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queries++

	pages := map[string]*store.SpanPage{}
	for _, id := range traceIDs {
		if e, ok := m.find(s, id); ok {
			if p := spansOf(m.withGatewaySpans(s, e, q.StartTime, q.EndTime), q); len(p.Spans) > 0 {
				pages[id] = p
			}
		}
	}
	return pages, nil
}

// spansIn is the spans that start between from and to.
func spansIn(spans []store.SpanDetails, from, to time.Time) []store.SpanDetails {
	out := make([]store.SpanDetails, 0, len(spans))
	for _, d := range spans {
		if inWindow(d.StartTime, from, to) {
			out = append(out, d)
		}
	}
	return out
}

// withSpanTimes is t timed by spans: the earliest start to the latest end.
func withSpanTimes(t store.Trace, spans []store.SpanDetails) store.Trace {
	if len(spans) == 0 {
		return t
	}
	t.StartTime, t.EndTime = spans[0].StartTime, spans[0].EndTime
	for _, d := range spans[1:] {
		if d.StartTime.Before(t.StartTime) {
			t.StartTime = d.StartTime
		}
		if d.EndTime.After(t.EndTime) {
			t.EndTime = d.EndTime
		}
	}
	t.DurationNs = t.EndTime.Sub(t.StartTime).Nanoseconds()
	return t
}

// spansOf is a trace's spans within store.TraceBounds of q's window.
func spansOf(e entry, q store.SpanQuery) *store.SpanPage {
	from, to := store.TraceBounds(q.StartTime, q.EndTime)
	spans := make([]store.Span, 0, len(e.spans))
	for _, d := range e.spans {
		if !inWindow(d.StartTime, from, to) {
			continue
		}
		sp := store.Span{
			SpanID: d.SpanID, SpanName: d.SpanName, ParentSpanID: d.ParentSpanID,
			StartTime: d.StartTime, EndTime: d.EndTime, DurationNs: d.DurationNs,
			Kind: d.Kind, Status: d.Status, Source: sourceOf(d),
		}
		attrs := store.StringAttrs(d.Attributes)
		sp.Tokens = store.SpanTokens(attrs.Usage())
		code := ""
		if d.Status != nil {
			code = d.Status.Code
		}
		sp.Failed = attrs.IsError(code)
		if q.IncludeAttributes {
			sp.Attributes, sp.ResourceAttributes = d.Attributes, d.ResourceAttributes
		}
		spans = append(spans, sp)
	}
	sort.SliceStable(spans, func(i, j int) bool {
		if q.SortOrder == "desc" {
			return spans[i].StartTime.After(spans[j].StartTime)
		}
		return spans[i].StartTime.Before(spans[j].StartTime)
	})
	total := len(spans)
	if q.Limit > 0 && len(spans) > q.Limit {
		spans = spans[:q.Limit]
	}
	return &store.SpanPage{Spans: spans, Total: total}
}

// GetSpanDetails reads one span of the Scope's trace.
func (m *Store) GetSpanDetails(_ context.Context, s store.Scope, traceID, spanID string) (*store.SpanDetails, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queries++

	e, ok := m.find(s, traceID)
	if !ok {
		return nil, store.ErrNotFound
	}
	for _, d := range m.withGatewaySpans(s, e, time.Time{}, time.Time{}).spans {
		if d.SpanID == spanID {
			d.Source = sourceOf(d)
			return &d, nil
		}
	}
	return nil, store.ErrNotFound
}

// withGatewaySpans is e with the organization's gateway spans of its trace
// that start within store.TraceBounds of the window and pass the parent check
// against e's spans there.
func (m *Store) withGatewaySpans(s store.Scope, e entry, from, to time.Time) entry {
	from, to = store.TraceBounds(from, to)
	inTrace := map[string]bool{}
	for _, d := range spansIn(e.spans, from, to) {
		inTrace[d.SpanID] = true
	}
	byID := map[string]store.SpanDetails{}
	var candidates []store.GatewaySpan
	for _, g := range m.entries {
		if g.trace.TraceID != e.trace.TraceID || g.scope.OrgID != s.OrgID || g.scope.AgentID != "" {
			continue
		}
		for _, d := range spansIn(g.spans, from, to) {
			if sourceOf(d) == store.SourceGateway {
				byID[d.SpanID] = d
				candidates = append(candidates, store.GatewaySpan{SpanID: d.SpanID, ParentSpanID: d.ParentSpanID})
			}
		}
	}
	kept := store.KeptGatewaySpans(inTrace, candidates)
	if len(kept) == 0 {
		return e
	}
	spans := append([]store.SpanDetails{}, e.spans...)
	for _, c := range candidates {
		if kept[c.SpanID] {
			spans = append(spans, byID[c.SpanID])
			delete(kept, c.SpanID)
		}
	}
	e.spans = spans
	return e
}

// sourceOf is a span's store.AttrSpanSource attribute, as the span table reads it.
func sourceOf(d store.SpanDetails) string {
	s, _ := d.Attributes[store.AttrSpanSource].(string)
	return s
}

// find returns the Scope's trace with traceID.
func (m *Store) find(s store.Scope, traceID string) (entry, bool) {
	for _, e := range m.entries {
		if e.trace.TraceID == traceID && inScope(e.scope, s) {
			return e, true
		}
	}
	return entry{}, false
}

// inScope reports whether a trace stored under have is visible to want; the
// org must match, and an empty one matches nothing. A set project and agent
// must match too.
func inScope(have, want store.Scope) bool {
	return have.OrgID != "" && have.OrgID == want.OrgID &&
		matches(have.ProjectID, want.ProjectID) &&
		matches(have.AgentID, want.AgentID)
}

// matches treats an empty filter as any value.
func matches(have, want string) bool {
	return want == "" || have == want
}

// inWindow reports whether at is within [from, to]; a zero bound is open.
func inWindow(at, from, to time.Time) bool {
	if !from.IsZero() && at.Before(from) {
		return false
	}
	return to.IsZero() || !at.After(to)
}
