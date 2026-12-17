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

package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

const (
	defaultLimit = 10
	maxLimit     = 1000
	// defaultExportLimit and maxExportSpans match the observer's export.
	defaultExportLimit = 100
	maxExportSpans     = 1000
	// exportBatch is how many traces' spans one export query reads: the
	// default export in one query, the largest in ten.
	exportBatch = 100
	// resourceAgent is the resource attribute naming a span's agent.
	resourceAgent = "agent-manager/agent"
)

type handlers struct {
	traces store.TraceStore
	// db is the plane's own database, which keeps the scores and says which monitors exist; nil serves no score.
	db  *gorm.DB
	log *slog.Logger
}

// statusError is a request error with its HTTP status.
type statusError struct {
	status int
	msg    string
}

func (e *statusError) Error() string { return e.msg }

func badRequest(format string, args ...any) error {
	return &statusError{status: http.StatusBadRequest, msg: fmt.Sprintf(format, args...)}
}

func notFound(what string) error {
	return &statusError{status: http.StatusNotFound, msg: what + " not found"}
}

// traceList is a trace list or export request: its token's scope, the
// window, the filters and paging as a store query, and the score filter.
type traceList struct {
	scope  store.Scope
	window window
	query  store.TraceQuery
	// scores is nil when the list has no score filter.
	scores *scoreFilter
}

// traceQuery parses a trace list or export request.
func (h handlers) traceQuery(r *http.Request, limit int) (traceList, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return traceList{}, badRequest("invalid query: %v", err)
	}
	win, err := parseWindow(query, "desc", limit)
	if err != nil {
		return traceList{}, err
	}
	filters, err := parseTraceFilters(query)
	if err != nil {
		return traceList{}, err
	}
	scores, err := parseScoreFilter(query)
	if err != nil {
		return traceList{}, err
	}
	// Which traces a score filter keeps says what their scores are.
	if scores != nil {
		if err := h.mayReadScores(r); err != nil {
			return traceList{}, err
		}
	}
	return traceList{
		scope: scopeFrom(r.Context()), window: win, scores: scores,
		query: store.TraceQuery{
			StartTime: win.start, EndTime: win.end, Limit: win.limit, SortOrder: win.sort,
			Filters: filters, Cursor: query.Get("cursor"),
		},
	}, nil
}

// page is the list's page of traces, read through the score table when it has a score filter.
func (h handlers) page(r *http.Request, l traceList) (*store.TracePage, error) {
	if l.scores == nil {
		return h.traces.QueryTraces(r.Context(), l.scope, l.query)
	}
	return h.scoredTraces(r, l)
}

// scoredTraces is the page of the list's traces that have a score its score filter keeps. It reads trace IDs from
// the score table, scoreFilterChunk at a time in the list's order, and those traces by ID from the trace store, where
// the list's other filters apply, until the page is full, the IDs run out or maxScoreFilterChunks were read. Its
// cursor is a place in the score table, so a page may be short and still go on, and no trace is listed twice or
// skipped. Its total is not known.
func (h handlers) scoredTraces(r *http.Request, l traceList) (*store.TracePage, error) {
	ctx, q, sc := r.Context(), l.query, l.scope
	monitors, err := h.monitorIDs(r)
	if err != nil {
		return nil, err
	}
	tag := l.scores.cursorTag()
	var after *listPos
	if q.Cursor != "" {
		k, err := store.DecodeCursor(tag, sc, q.Filters, q.Cursor, l.window.sort)
		if err != nil {
			return nil, err
		}
		after = &listPos{TraceStart: time.Unix(0, k.StartNs), TraceID: k.TraceID}
	}
	page := &store.TracePage{Traces: []store.Trace{}}
	// A trace's start is at most a clock skew before its root span's, which the window bounds.
	from, _ := store.TraceBounds(q.StartTime, time.Time{})
	for range maxScoreFilterChunks {
		ids, err := matchingTraces(ctx, h.db, sc, monitors, *l.scores, from, q.EndTime, l.window.sort, after, scoreFilterChunk)
		if err != nil || len(ids) == 0 {
			return page, err
		}
		byID, err := h.tracesByID(ctx, sc, q, ids)
		if err != nil {
			return nil, err
		}
		for i := range ids {
			after = &ids[i]
			t, ok := byID[ids[i].TraceID]
			if !ok {
				continue
			}
			page.Traces = append(page.Traces, t)
			if len(page.Traces) == q.Limit {
				if i < len(ids)-1 || len(ids) == scoreFilterChunk {
					page.NextCursor = scoreListCursor(tag, sc, l, *after)
				}
				return page, nil
			}
		}
		if len(ids) < scoreFilterChunk {
			return page, nil
		}
	}
	page.NextCursor = scoreListCursor(tag, sc, l, *after)
	return page, nil
}

// tracesByID reads the traces of ids that the query's window and filters keep, by trace ID.
func (h handlers) tracesByID(ctx context.Context, sc store.Scope, q store.TraceQuery, ids []listPos) (map[string]store.Trace, error) {
	q.Cursor, q.TraceIDs, q.Limit = "", make([]string, len(ids)), len(ids)
	for i, p := range ids {
		q.TraceIDs[i] = p.TraceID
	}
	found, err := h.traces.QueryTraces(ctx, sc, q)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]store.Trace, len(found.Traces))
	for _, t := range found.Traces {
		byID[t.TraceID] = t
	}
	return byID, nil
}

// scoreListCursor is the cursor of a score-filtered list that goes on after pos.
func scoreListCursor(tag string, sc store.Scope, l traceList, pos listPos) string {
	return store.EncodeCursor(tag, sc, l.query.Filters, store.CursorKey{
		Order: l.window.sort, StartNs: pos.TraceStart.UnixNano(), TraceID: pos.TraceID,
	})
}

// listTraces serves GET /traces; with includeScores, each trace has its scores.
func (h handlers) listTraces(w http.ResponseWriter, r *http.Request) {
	l, err := h.traceQuery(r, defaultLimit)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	window := l.window
	withScores, err := h.wantsScores(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	page, err := h.page(r, l)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	resp := TraceListResponse{
		Traces:     make([]TraceOverview, 0, len(page.Traces)),
		Pagination: tracePagination(window, page),
	}
	for _, t := range page.Traces {
		resp.Traces = append(resp.Traces, overview(t))
	}
	if withScores {
		ids := make([]string, len(page.Traces))
		for i, t := range page.Traces {
			ids[i] = t.TraceID
		}
		sums, err := h.traceSummaries(r, ids, window)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for i := range resp.Traces {
			resp.Traces[i].Scores = sums[resp.Traces[i].TraceID]
		}
	}
	h.ok(w, r, resp)
}

// exportTraces serves GET /traces/export: the window's traces, each
// with its spans and their attributes.
func (h handlers) exportTraces(w http.ResponseWriter, r *http.Request) {
	l, err := h.traceQuery(r, defaultExportLimit)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	s, window := l.scope, l.window
	if l.query.Cursor != "" {
		h.fail(w, r, badRequest("cursor is not supported by the trace export"))
		return
	}
	ctx := r.Context()
	page, err := h.page(r, l)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	resp := TraceExportResponse{
		Traces:     make([]FullTrace, 0, len(page.Traces)),
		Pagination: tracePagination(window, page),
	}
	// The export takes no cursor, so it offers none.
	resp.Pagination.NextCursor = ""
	// The spans are read as the list counted them, exportBatch traces a query.
	for batch := range slices.Chunk(page.Traces, exportBatch) {
		ids := make([]string, 0, len(batch))
		for _, t := range batch {
			ids = append(ids, t.TraceID)
		}
		pages, err := h.traces.QuerySpansByTrace(ctx, s, ids, store.SpanQuery{
			StartTime: window.start, EndTime: window.end, Limit: maxExportSpans, SortOrder: "asc", IncludeAttributes: true,
		})
		if err != nil {
			h.log.WarnContext(ctx, "observability-query: export left out traces",
				"org", s.OrgID, "agent", s.AgentID, "traces", len(ids), "error", err)
			resp.FailedTraceIDs = append(resp.FailedTraceIDs, ids...)
			continue
		}
		for _, t := range batch {
			spans := pages[t.TraceID]
			if spans == nil {
				spans = &store.SpanPage{}
			}
			full := FullTrace{TraceOverview: overview(t), Spans: make([]Span, 0, len(spans.Spans))}
			for _, sp := range spans.Spans {
				full.Spans = append(full.Spans, toSpan(t.TraceID, sp.Details()))
			}
			resp.SpansTruncated = resp.SpansTruncated || len(spans.Spans) < spans.Total
			resp.Traces = append(resp.Traces, full)
		}
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q",
		"traces-export-"+time.Now().UTC().Format("20060102-150405")+".json"))
	w.Header().Set("Cache-Control", "no-store")
	h.ok(w, r, resp)
}

// listSpans serves GET /traces/{traceId}/spans; with includeScores, the trace's scores come with them.
func (h handlers) listSpans(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		h.fail(w, r, badRequest("invalid query: %v", err))
		return
	}
	window, err := parseWindow(query, "asc", defaultLimit)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	withScores, err := h.wantsScores(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	page, err := h.traces.QueryTraceSpans(r.Context(), scopeFrom(r.Context()), r.PathValue("traceId"), store.SpanQuery{
		StartTime: window.start, EndTime: window.end, Limit: window.limit, SortOrder: window.sort,
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	resp := SpanListResponse{
		Spans:      make([]SpanSummary, 0, len(page.Spans)),
		Pagination: Pagination{Limit: window.limit, Total: page.Total},
	}
	for _, sp := range page.Spans {
		sum := SpanSummary{
			SpanID: sp.SpanID, SpanName: sp.SpanName, SpanKind: spanKind(sp.SpanName), ParentSpanID: sp.ParentSpanID,
			StartTime: sp.StartTime, EndTime: sp.EndTime, DurationNs: sp.DurationNs, Error: sp.Failed || isError(sp.Status),
			Source: spanSource(sp.Source),
		}
		if sp.Status != nil {
			sum.StatusMessage = sp.Status.Message
		}
		if sp.Tokens != nil {
			sum.TokenUsage = &LLMTokenUsage{
				InputTokens: sp.Tokens.InputTokens, OutputTokens: sp.Tokens.OutputTokens, TotalTokens: sp.Tokens.TotalTokens,
			}
		}
		resp.Spans = append(resp.Spans, sum)
	}
	if withScores {
		if resp.Scores, err = h.scoresOfTrace(r, r.PathValue("traceId"), window.start, window.end); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	h.ok(w, r, resp)
}

// getSpan serves GET /traces/{traceId}/spans/{spanId}.
func (h handlers) getSpan(w http.ResponseWriter, r *http.Request) {
	traceID := r.PathValue("traceId")
	d, err := h.traces.GetSpanDetails(r.Context(), scopeFrom(r.Context()), traceID, r.PathValue("spanId"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.ok(w, r, toSpan(traceID, *d))
}

// tracePagination is a trace page's paging state, as the store reports it.
func tracePagination(w window, page *store.TracePage) TracePagination {
	return TracePagination{Limit: w.limit, Total: page.Total, NextCursor: page.NextCursor}
}

// overview is a trace's list entry; a value the trace doesn't have is left out.
func overview(t store.Trace) TraceOverview {
	o := TraceOverview{
		TraceID: t.TraceID, RootSpanID: t.RootSpanID, RootSpanName: t.RootSpanName,
		RootSpanKind: spanKind(t.RootSpanName),
		StartTime:    formatTime(t.StartTime), EndTime: formatTime(t.EndTime),
		DurationInNanos: t.DurationNs, SpanCount: t.SpanCount,
		ConversationID: t.ConversationID,
		Models:         orEmpty(t.Models), Tools: orEmpty(t.Tools),
		FailedTools: orEmpty(t.FailedTools), MCPServers: orEmpty(t.MCPServers),
	}
	if t.Status != nil {
		o.Status = &TraceStatus{ErrorCount: t.Status.ErrorCount}
	}
	if t.Tokens != nil {
		o.TokenUsage = &TokenUsage{
			InputTokens: int(t.Tokens.InputTokens), OutputTokens: int(t.Tokens.OutputTokens),
			TotalTokens: int(t.Tokens.TotalTokens),
		}
	}
	if t.Input != "" {
		o.Input = t.Input
	}
	if t.Output != "" {
		o.Output = t.Output
	}
	return o
}

// orEmpty is names, or an empty list for none.
func orEmpty(names []string) []string {
	if names == nil {
		return []string{}
	}
	return names
}

// spanKind is the kind a span's name shows, ignoring white space around it;
// the filters trim only spaces, as the span table does.
func spanKind(name string) string {
	return store.SpanKind(strings.TrimSpace(name))
}

// A span's source in read responses.
const (
	sourceAgent   = "agent"
	sourceGateway = "gateway"
)

// spanSource is "gateway" for a span the gateway intake marked, else "agent".
func spanSource(mark string) string {
	if mark == sourceGateway {
		return sourceGateway
	}
	return sourceAgent
}

// toSpan is a span with its attributes, in the observer's shape.
func toSpan(traceID string, d store.SpanDetails) Span {
	span := Span{
		TraceID: traceID, SpanID: d.SpanID, ParentSpanID: d.ParentSpanID, Name: d.SpanName,
		StartTime: d.StartTime, EndTime: d.EndTime, DurationInNanos: d.DurationNs, Kind: d.Kind,
		Source:     spanSource(d.Source),
		Attributes: d.Attributes, Resource: d.ResourceAttributes, AmpAttributes: ampAttributes(d),
	}
	span.Service, _ = d.ResourceAttributes[resourceAgent].(string)
	if d.Status != nil {
		span.Status, span.StatusMessage = strings.ToLower(d.Status.Code), d.Status.Message
	}
	return span
}

// fail writes err with its status: a request error as is, a store error by kind.
func (h handlers) fail(w http.ResponseWriter, r *http.Request, err error) {
	var se *statusError
	switch {
	case errors.As(err, &se):
		if se.status == http.StatusForbidden {
			w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope"`)
		}
		writeError(w, se.status, se.msg)
	case errors.Is(err, store.ErrCursorFilters):
		writeError(w, http.StatusBadRequest, "this cursor was issued for other filters")
	case errors.Is(err, store.ErrInvalidCursor):
		writeError(w, http.StatusBadRequest, "invalid cursor")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "trace or span not found")
	case errors.Is(err, store.ErrMissingOrg):
		writeError(w, http.StatusUnauthorized, "the token names no organization")
	default:
		s := scopeFrom(r.Context())
		h.log.ErrorContext(r.Context(), "observability-query: read failed",
			"route", r.Pattern, "org", s.OrgID, "agent", s.AgentID, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to read traces or scores")
	}
}

// window is a request's time window, page size and order.
type window struct {
	start, end time.Time
	limit      int
	sort       string
}

func parseWindow(query url.Values, defaultSort string, defaultLimit int) (window, error) {
	var w window
	var err error
	if w.start, err = parseTime(query.Get("startTime")); err != nil {
		return w, badRequest("invalid startTime: %v", err)
	}
	if w.end, err = parseTime(query.Get("endTime")); err != nil {
		return w, badRequest("invalid endTime: %v", err)
	}
	w.limit = defaultLimit
	if s := query.Get("limit"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v <= 0 {
			return w, badRequest("limit must be a positive integer")
		}
		w.limit = min(v, maxLimit)
	}
	switch w.sort = query.Get("sortOrder"); w.sort {
	case "":
		w.sort = defaultSort
	case "asc", "desc":
	default:
		return w, badRequest("sortOrder must be 'asc' or 'desc'")
	}
	return w, nil
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, errors.New("value is required")
	}
	return time.Parse(time.RFC3339, s)
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func isError(s *store.SpanStatus) bool {
	return s != nil && strings.EqualFold(s.Code, "error")
}

// ok writes v as a 200 JSON response, or a 500 if v can't be encoded.
func (h handlers) ok(w http.ResponseWriter, r *http.Request, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		s := scopeFrom(r.Context())
		h.log.ErrorContext(r.Context(), "observability-query: encode response failed",
			"route", r.Pattern, "org", s.OrgID, "agent", s.AgentID, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to encode the response")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(b, '\n'))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, ErrorResponse{Error: "error", Message: msg})
}
