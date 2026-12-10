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

// Package store is the observability module's trace and score data access layer: one interface each, many backends.
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrMissingOrg is returned when a query's Scope names no organization.
	ErrMissingOrg = errors.New("store: scope has no organization")
	// ErrNotFound is returned when a trace or span is not in the Scope, or
	// the Scope's project or agent does not exist.
	ErrNotFound = errors.New("store: not found")
	// ErrInvalidCursor is returned for a cursor the store did not issue for
	// the Scope and sort order.
	ErrInvalidCursor = errors.New("store: invalid cursor")
	// ErrCursorFilters is the ErrInvalidCursor for a cursor issued for other filters.
	ErrCursorFilters = fmt.Errorf("%w: issued for other filters", ErrInvalidCursor)
	// ErrNothingToDelete is returned by a Cleaner not given the agent or monitor it deletes for.
	ErrNothingToDelete = errors.New("store: no agent or monitor to delete")
)

// TraceStore reads traces for one Scope at a time. A trace list's span counts
// and a span list's spans are both read within TraceBounds of the window, so
// a trace shows the same spans in both.
type TraceStore interface {
	// QueryTraces lists the traces whose root span starts in the window.
	QueryTraces(ctx context.Context, s Scope, q TraceQuery) (*TracePage, error)
	// QueryTraceSpans lists one trace's spans in the Scope.
	QueryTraceSpans(ctx context.Context, s Scope, traceID string, q SpanQuery) (*SpanPage, error)
	// QuerySpansByTrace lists the spans of several traces, at most q.Limit
	// each, by trace ID; a trace with no spans is left out.
	QuerySpansByTrace(ctx context.Context, s Scope, traceIDs []string, q SpanQuery) (map[string]*SpanPage, error)
	// GetSpanDetails reads one span with its attributes.
	GetSpanDetails(ctx context.Context, s Scope, traceID, spanID string) (*SpanDetails, error)
}

// Cleaner deletes deleted agents' spans and scores and deleted monitors' scores; optional, and a repeated delete succeeds.
type Cleaner interface {
	// DeleteAgent deletes an agent's spans and scores in an organization.
	DeleteAgent(ctx context.Context, orgID, agentID string) error
	// DeleteMonitor deletes the scores of an agent's monitor in an organization.
	DeleteMonitor(ctx context.Context, orgID, agentID, monitorID string) error
}

// CheckDelete refuses a delete with no organization, or a blank agent or monitor ID.
func CheckDelete(orgID string, ids ...string) error {
	if strings.TrimSpace(orgID) == "" {
		return ErrMissingOrg
	}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return ErrNothingToDelete
		}
	}
	return nil
}

// NewestSpanReader is a TraceStore that can report its newest span; optional.
type NewestSpanReader interface {
	// NewestSpan returns the start of the newest span, of any organization,
	// from from to to; zero when there is none.
	NewestSpan(ctx context.Context, from, to time.Time) (time.Time, error)
}

// ClockSkew is how far before its root a child span may be stamped.
const ClockSkew = time.Minute

// TraceSpread is how long after the window a listed trace's spans are read.
const TraceSpread = 24 * time.Hour

// TraceBounds widens a window to where its traces' spans are read: ClockSkew
// before it and TraceSpread after it. A zero bound stays open.
func TraceBounds(from, to time.Time) (time.Time, time.Time) {
	if !from.IsZero() {
		from = from.Add(-ClockSkew)
	}
	if !to.IsZero() {
		to = to.Add(TraceSpread)
	}
	return from, to
}

// Scope is who a query is for.
type Scope struct {
	OrgID     string
	ProjectID string
	AgentID   string
}

// Validate rejects a Scope with no organization ID.
func (s Scope) Validate() error {
	if strings.TrimSpace(s.OrgID) == "" {
		return ErrMissingOrg
	}
	return nil
}

// TraceQuery is the time window, filters and paging of a trace list.
type TraceQuery struct {
	StartTime time.Time
	EndTime   time.Time
	Limit     int
	// SortOrder is "asc" or "desc" by start time.
	SortOrder string
	Filters   TraceFilters
	// Cursor is an earlier page's NextCursor for the same query; empty starts at the first page.
	Cursor string
}

// TraceFilters narrow a trace list; set fields combine with AND. Min* are
// pointers so an explicit 0 still filters.
type TraceFilters struct {
	// Status is "error" or "ok", by the root span; empty matches any.
	Status        string
	MinDurationMs *int64
	MinTokens     *int64
	MinSpanCount  *int64
	// Model, Tool and MCPServer match a substring, ignoring case.
	Model string
	// ConversationID matches exactly.
	ConversationID string
	Tool           string
	MCPServer      string
	// ToolError keeps traces with a failed tool, one whose span Attrs.IsError
	// reports; with Tool, a failed tool that matches it.
	ToolError bool
	// MissingConversationID keeps traces with no conversation ID.
	MissingConversationID bool
	// MinScore and MaxScore bound a score, each from 0 to 1 and either open; a skipped score never matches.
	MinScore *float64
	MaxScore *float64
	// Evaluator applies the score bounds to that evaluator only; empty means any evaluator.
	Evaluator string
	// ScoreLevel is ScoreLevelTrace (the trace's own scores) or ScoreLevelSpan (any span's); empty means ScoreLevelTrace.
	ScoreLevel string
}

// Score filter levels: which scores the bounds apply to.
const (
	ScoreLevelTrace = "trace"
	ScoreLevelSpan  = "span"
)

// HasScoreFilter reports whether f keeps only traces with a matching score.
func (f TraceFilters) HasScoreFilter() bool {
	return f.MinScore != nil || f.MaxScore != nil || f.Evaluator != "" || f.ScoreLevel != ""
}

// MatchScore reports whether score sc, of the filtered trace, meets f's score filter.
func (f TraceFilters) MatchScore(sc Score) bool {
	if sc.Value == nil {
		return false
	}
	if f.Evaluator != "" && sc.Evaluator != f.Evaluator {
		return false
	}
	if (f.ScoreLevel == ScoreLevelSpan) != (sc.Level != LevelTrace) {
		return false
	}
	v := *sc.Value
	return (f.MinScore == nil || v >= *f.MinScore) && (f.MaxScore == nil || v <= *f.MaxScore)
}

// SpanQuery is the time window and paging of a span list. The window is the
// trace list's: a trace's spans are read as that list counts them. A zero
// StartTime or EndTime leaves that side open.
type SpanQuery struct {
	StartTime time.Time
	EndTime   time.Time
	Limit     int
	// SortOrder is "asc" or "desc"; empty leaves the backend's order.
	SortOrder string
	// IncludeAttributes fills each span's Attributes and ResourceAttributes.
	IncludeAttributes bool
}

// TracePage is one page of traces and where the list continues.
type TracePage struct {
	Traces []Trace
	// Total is the matching traces in the window, or nil when the store doesn't know it exactly.
	Total *int
	// NextCursor continues the list; empty when it has no more traces.
	NextCursor string
}

// Trace is one trace in a list.
type Trace struct {
	TraceID      string
	TraceName    string
	SpanCount    int
	RootSpanID   string
	RootSpanName string
	RootSpanKind string
	StartTime    time.Time
	EndTime      time.Time
	DurationNs   int64
	// Status is nil when the store has no span to tell it from.
	Status *TraceStatus
	// Tokens is nil when no span reports token usage.
	Tokens *TokenUsage
	// ConversationID, Input and Output are empty when the trace has none.
	ConversationID string
	Input          string
	Output         string
	// Models, Tools, FailedTools and MCPServers are the names the filters
	// match, sorted, at most MaxTraceNames each; empty when there are none.
	// Tools holds every tool in FailedTools.
	Models      []string
	Tools       []string
	FailedTools []string
	MCPServers  []string
}

// MaxTraceNames caps each of a trace's name lists.
const MaxTraceNames = 10

// TraceStatus is a trace's error count: 1 when its root span failed, else 0.
type TraceStatus struct {
	ErrorCount int
}

// TokenUsage is a trace's token usage, as the minTokens filter counts it.
type TokenUsage struct {
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
}

// SpanTokens is a span's token usage from its counts, a negative count read as 0;
// nil when it reports none.
func SpanTokens(in, out int64) *TokenUsage {
	in, out = max(in, 0), max(out, 0)
	if in+out == 0 {
		return nil
	}
	return &TokenUsage{InputTokens: in, OutputTokens: out, TotalTokens: in + out}
}

// SpanPage is one page of a trace's spans, with the trace's total.
type SpanPage struct {
	Spans []Span
	Total int
}

// AttrSpanSource is the span attribute the gateway intake sets to "gateway"; the agent intake deletes it.
const AttrSpanSource = "amp.span.source"

// Span is one span in a span list.
type Span struct {
	SpanID       string
	SpanName     string
	ParentSpanID string
	StartTime    time.Time
	EndTime      time.Time
	DurationNs   int64
	Kind         string
	Status       *SpanStatus
	// Tokens is the span's own token usage, as the trace list counts it; nil when it reports none.
	Tokens *TokenUsage
	// Failed is whether the span failed, by its attributes or its status code
	// (Attrs.IsError), as its details report it.
	Failed             bool
	Attributes         map[string]any
	ResourceAttributes map[string]any
	// Source is the span's AttrSpanSource attribute, read even without its other attributes.
	Source string
}

// Details is the span without its list-only fields.
func (s Span) Details() SpanDetails {
	return SpanDetails{
		SpanID: s.SpanID, SpanName: s.SpanName, ParentSpanID: s.ParentSpanID,
		StartTime: s.StartTime, EndTime: s.EndTime, DurationNs: s.DurationNs,
		Kind: s.Kind, Status: s.Status, Attributes: s.Attributes, ResourceAttributes: s.ResourceAttributes,
		Source: s.Source,
	}
}

// SpanStatus is a span's OTel status.
type SpanStatus struct {
	Code    string
	Message string
}

// SpanDetails is one span with its attributes.
type SpanDetails struct {
	SpanID             string
	SpanName           string
	ParentSpanID       string
	StartTime          time.Time
	EndTime            time.Time
	DurationNs         int64
	Kind               string
	Status             *SpanStatus
	Attributes         map[string]any
	ResourceAttributes map[string]any
	// Source is the span's AttrSpanSource attribute.
	Source string
}
