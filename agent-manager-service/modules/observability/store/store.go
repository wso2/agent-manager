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

// Package store is the observability module's trace data access layer: one
// interface, many backends.
package store

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	// ErrMissingOrg is returned when a query's Scope names no organization.
	ErrMissingOrg = errors.New("store: scope has no organization")
	// ErrNotFound is returned when a trace or span is not in the Scope, or
	// the Scope's project, agent or environment does not exist.
	ErrNotFound = errors.New("store: not found")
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

// Cleaner deletes a deleted agent's spans; optional.
type Cleaner interface {
	// DeleteAgent deletes an agent's spans in an organization. Deleting spans
	// already gone succeeds, so a retry is safe.
	DeleteAgent(ctx context.Context, orgID, agentID string) error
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

// Names are the names a Scope's IDs resolve to.
type Names struct {
	Org         string
	Project     string
	Agent       string
	Environment string
}

// Scope is who a query is for: the IDs and the names they resolve to.
type Scope struct {
	OrgID         string
	ProjectID     string
	AgentID       string
	EnvironmentID string
	Names         Names
}

// Validate rejects a Scope with no organization ID or name.
func (s Scope) Validate() error {
	if strings.TrimSpace(s.OrgID) == "" || strings.TrimSpace(s.Names.Org) == "" {
		return ErrMissingOrg
	}
	return nil
}

// TraceQuery is the time window and paging of a trace list.
type TraceQuery struct {
	StartTime time.Time
	EndTime   time.Time
	Limit     int
	// SortOrder is "asc" or "desc" by start time.
	SortOrder string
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

// TracePage is one page of traces, with the window's total.
type TracePage struct {
	Traces []Trace
	Total  int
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
}

// SpanPage is one page of a trace's spans, with the trace's total.
type SpanPage struct {
	Spans []Span
	Total int
}

// Span is one span in a span list.
type Span struct {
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
}
