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

// Package clickhouse is a store.TraceStore over the span table the OTel
// collector's clickhouse exporter writes, read through ClickHouse's HTTP
// interface. Every query filters on the table's org_id column.
package clickhouse

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// Table is the span table, the exporter's default traces_table_name.
const Table = "otel_traces"

// DefaultDatabase is the database the table is in unless configured, the one users.xml grants on.
const DefaultDatabase = "otel"

// Resource attributes on each span; the table materializes org_id,
// project_id and agent_id from the agent-manager/* ones.
const (
	AttrOrgID     = "agent-manager/org-id"
	AttrProjectID = "agent-manager/project-uid"
	AttrAgentID   = "agent-manager/agent-uid"
)

// ErrMissingAgent is returned by DeleteAgent when it is not given an agent.
var ErrMissingAgent = errors.New("clickhouse: no agent to delete")

// Config locates ClickHouse and the user that reads the span table.
type Config struct {
	URL      string // HTTP interface, e.g. http://clickhouse:8123
	Database string // "" is DefaultDatabase
	User     string
	Password string
}

// Store reads, and deletes, spans of one organization at a time.
type Store struct {
	c *client
}

var _ store.TraceStore = (*Store)(nil)

// New returns a Store for cfg. It does not connect.
func New(cfg Config) (*Store, error) {
	c, err := newClient(cfg.URL, databaseOr(cfg.Database), cfg.User, cfg.Password)
	if err != nil {
		return nil, err
	}
	return &Store{c: c}, nil
}

// databaseOr is db, or DefaultDatabase when db is "".
func databaseOr(db string) string {
	if db == "" {
		return DefaultDatabase
	}
	return db
}

// noScores leaves score spans out; every read of the span table but a score read has it.
const noScores = "ScopeName != '" + store.ScoreScope + "'"

// scopeFilter is the WHERE clause for a Scope's spans, score spans left out:
// always the org, and the project and agent when set.
func scopeFilter(sc store.Scope, params map[string]string) string {
	return scopeIDs(sc, params) + " AND " + noScores
}

// scopeIDs narrows to a Scope: always the org, and the project and agent when set.
func scopeIDs(sc store.Scope, params map[string]string) string {
	params["org"] = strParam(sc.OrgID)
	where := "org_id = {org:String}"
	if sc.ProjectID != "" {
		params["project"] = strParam(sc.ProjectID)
		where += " AND project_id = {project:String}"
	}
	if sc.AgentID != "" {
		params["agent"] = strParam(sc.AgentID)
		where += " AND agent_id = {agent:String}"
	}
	return where
}

// The range of a stored Timestamp, nanoseconds since the epoch in an Int64.
var (
	minStored = time.Unix(0, math.MinInt64)
	maxStored = time.Unix(0, math.MaxInt64)
)

// windowFilter narrows to [from, to]. A zero bound, or one no stored span is
// outside of, is open; empty reports a window no stored span can be in.
func windowFilter(from, to time.Time, params map[string]string) (where string, empty bool) {
	return timeFilter(from, to, "from", "to", params)
}

// timeFilter is windowFilter with the bounds bound as fromKey and toKey.
func timeFilter(from, to time.Time, fromKey, toKey string, params map[string]string) (where string, empty bool) {
	if (!from.IsZero() && from.After(maxStored)) || (!to.IsZero() && to.Before(minStored)) {
		return "", true
	}
	if !from.IsZero() && from.After(minStored) {
		params[fromKey] = strconv.FormatInt(from.UnixNano(), 10)
		where += " AND Timestamp >= fromUnixTimestamp64Nano({" + fromKey + ":Int64})"
	}
	if !to.IsZero() && to.Before(maxStored) {
		params[toKey] = strconv.FormatInt(to.UnixNano(), 10)
		where += " AND Timestamp <= fromUnixTimestamp64Nano({" + toKey + ":Int64})"
	}
	return where, false
}

// spanWindow narrows to store.TraceBounds of a trace list's window, where the
// list counts its traces' spans; empty reports a window no trace is listed in.
func spanWindow(from, to time.Time, params map[string]string) (where string, empty bool) {
	if _, empty := windowFilter(from, to, map[string]string{}); empty {
		return "", true
	}
	// Widening a window that is not empty never empties it.
	from, to = store.TraceBounds(from, to)
	return windowFilter(from, to, params)
}

// paramEscaper escapes what ClickHouse's escaped format, in which it reads
// query parameters, would otherwise decode or refuse.
var paramEscaper = strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`)

// strParam is v as a String query parameter.
func strParam(v string) string {
	return paramEscaper.Replace(v)
}

// arrayParam is vs as an Array(String) query parameter.
func arrayParam(vs []string) string {
	quote := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	var b strings.Builder
	b.WriteByte('[')
	for i, v := range vs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("'" + quote.Replace(v) + "'")
	}
	b.WriteByte(']')
	return b.String()
}

// limitClause bounds a list; zero or less lists everything.
func limitClause(limit int, params map[string]string) string {
	if limit <= 0 {
		return ""
	}
	params["limit"] = strconv.Itoa(limit)
	return " LIMIT {limit:UInt32}"
}

func direction(sort, fallback string) string {
	if sort == "" {
		sort = fallback
	}
	if sort == "asc" {
		return "ASC"
	}
	return "DESC"
}

// cursorTag starts this store's cursors: the backend and the cursor version.
const cursorTag = "ch1"

// QueryTraces lists the Scope's traces whose root span starts in the window
// and that pass the filters, with each trace's root span, span count and
// overview, one page at a time. Each is summarised from its spans within
// store.TraceBounds of the window. The filters and the total run in one
// GROUP BY; the page starts after the cursor, and its overview is read for its
// traces alone.
func (s *Store) QueryTraces(ctx context.Context, sc store.Scope, q store.TraceQuery) (*store.TracePage, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	order := "desc"
	if q.SortOrder == "asc" {
		order = "asc"
	}
	params := map[string]string{}
	page := ""
	if q.Cursor != "" {
		k, err := store.DecodeCursor(cursorTag, sc, q.Filters, q.Cursor, order)
		if err != nil {
			return nil, err
		}
		params["after_ns"], params["after_id"] = strconv.FormatInt(k.StartNs, 10), strParam(k.TraceID)
		cmp := "<"
		if order == "asc" {
			cmp = ">"
		}
		page = "\nWHERE (start_ns, trace_id) " + cmp + " ({after_ns:Int64}, {after_id:String})"
	}
	scope := scopeFilter(sc, params)
	window, empty := windowFilter(q.StartTime, q.EndTime, params)
	if empty {
		return emptyTracePage(q), nil
	}
	// Widening a window that is not empty never empties it.
	traceFrom, traceTo := store.TraceBounds(q.StartTime, q.EndTime)
	spread, _ := timeFilter(traceFrom, traceTo, "trace_from", "trace_to", params)
	where := scope + spread + " AND TraceId IN (SELECT TraceId FROM " + Table + " WHERE " + scope +
		" AND ParentSpanId = ''" + window + ")"
	if q.Filters.HasScoreFilter() {
		if len(q.ScoreMonitors) == 0 {
			return emptyTracePage(q), nil
		}
		where += scoreFilter(sc, q.Filters, q.ScoreMonitors, spread, params)
	}
	columns, having := traceFilters(q.Filters, params)
	havingClause := ""
	if len(having) > 0 {
		havingClause = "\nHAVING " + strings.Join(having, "\n  AND ")
	}
	extra := columnList(columns)
	dir := direction(order, "desc")
	sql := `SELECT trace_id, span_count, root_span_id, root_span_name, root_span_kind, start_ns, end_ns, total
FROM (
SELECT
  TraceId AS trace_id,
  count() AS span_count,
` + columnList(rootColumns) + `  if(has_root, argMinIf(SpanName, Timestamp, ParentSpanId = ''), argMin(SpanName, Timestamp)) AS root_span_name,
  if(has_root, argMinIf(SpanKind, Timestamp, ParentSpanId = ''), argMin(SpanKind, Timestamp)) AS root_span_kind,
  toUnixTimestamp64Nano(min(Timestamp)) AS start_ns,
  max(toUnixTimestamp64Nano(Timestamp) + toInt64(Duration)) AS end_ns,
` + extra + `  count() OVER () AS total
FROM ` + Table + `
WHERE ` + where + `
GROUP BY TraceId` + havingClause + `
)` + page + `
ORDER BY start_ns ` + dir + `, trace_id ` + dir + limitClause(nextLimit(q.Limit), params)

	out := &store.TracePage{Traces: []store.Trace{}}
	var total *int
	err := s.c.query(ctx, sql, params, func(line []byte) error {
		var r struct {
			TraceID      string `json:"trace_id"`
			SpanCount    int    `json:"span_count"`
			RootSpanID   string `json:"root_span_id"`
			RootSpanName string `json:"root_span_name"`
			RootSpanKind string `json:"root_span_kind"`
			StartNs      int64  `json:"start_ns"`
			EndNs        int64  `json:"end_ns"`
			Total        int    `json:"total"`
		}
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		total = &r.Total
		out.Traces = append(out.Traces, store.Trace{
			TraceID: r.TraceID, TraceName: r.RootSpanName, SpanCount: r.SpanCount,
			RootSpanID: r.RootSpanID, RootSpanName: r.RootSpanName, RootSpanKind: r.RootSpanKind,
			StartTime: time.Unix(0, r.StartNs).UTC(), EndTime: time.Unix(0, r.EndNs).UTC(),
			DurationNs: r.EndNs - r.StartNs,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	// With no row, the total is known only on the first page.
	if total == nil && q.Cursor == "" {
		zero := 0
		total = &zero
	}
	out.Total = total
	if q.Limit > 0 && len(out.Traces) > q.Limit {
		out.Traces = out.Traces[:q.Limit]
		last := out.Traces[q.Limit-1]
		out.NextCursor = store.EncodeCursor(cursorTag, sc, q.Filters, store.CursorKey{
			Order: order, StartNs: last.StartTime.UnixNano(), TraceID: last.TraceID,
		})
	}
	if err := s.addOverviews(ctx, sc, q, out.Traces); err != nil {
		return nil, err
	}
	return out, nil
}

// emptyTracePage is a page of no trace, its total known on the first page only.
func emptyTracePage(q store.TraceQuery) *store.TracePage {
	out := &store.TracePage{Traces: []store.Trace{}}
	if q.Cursor == "" {
		zero := 0
		out.Total = &zero
	}
	return out
}

// columnList is columns as SELECT lines, each ending in a comma.
func columnList(columns []string) string {
	out := ""
	for _, c := range columns {
		out += "  " + c + ",\n"
	}
	return out
}

// addOverviews fills each trace's status, tokens, conversation, input,
// output and names from the window's spans of those traces alone.
func (s *Store) addOverviews(ctx context.Context, sc store.Scope, q store.TraceQuery, traces []store.Trace) error {
	if len(traces) == 0 {
		return nil
	}
	quoted := make([]string, len(traces))
	roots := make([]string, len(traces))
	for i, t := range traces {
		quoted[i] = lit(t.TraceID)
		roots[i] = "(" + lit(t.TraceID) + "," + lit(t.RootSpanID) + ")"
	}
	params := map[string]string{
		"trace_ids": "[" + strings.Join(quoted, ",") + "]",
		"root_ids":  "[" + strings.Join(roots, ",") + "]",
	}
	traceFrom, traceTo := store.TraceBounds(q.StartTime, q.EndTime)
	spread, _ := timeFilter(traceFrom, traceTo, "trace_from", "trace_to", params)
	where := scopeFilter(sc, params) + spread + " AND TraceId IN {trace_ids:Array(String)}"
	var columns []string
	for _, set := range [][]string{rootColumns, rootErrorColumns, tokenColumns, conversationColumns, ioColumns, nameColumns} {
		columns = append(columns, set...)
	}
	sql := `SELECT trace_id, toUInt8(root_error) AS failed, input_tokens, output_tokens, conversation, root_io, child_io, leaf_input, leaf_output,
  models, tools, failed_tools, mcp_servers
FROM (
SELECT
  TraceId AS trace_id,
` + columnList(columns) + `  count() AS span_count
FROM ` + Table + `
WHERE ` + where + `
GROUP BY TraceId
)`
	byID := make(map[string]int, len(traces))
	for i, t := range traces {
		byID[t.TraceID] = i
	}
	return s.c.query(ctx, sql, params, func(line []byte) error {
		var r struct {
			TraceID      string      `json:"trace_id"`
			Failed       uint8       `json:"failed"`
			InputTokens  int64       `json:"input_tokens"`
			OutputTokens int64       `json:"output_tokens"`
			Conversation string      `json:"conversation"`
			RootIO       store.Attrs `json:"root_io"`
			ChildIO      store.Attrs `json:"child_io"`
			LeafInput    string      `json:"leaf_input"`
			LeafOutput   string      `json:"leaf_output"`
			Models       []string    `json:"models"`
			Tools        []string    `json:"tools"`
			FailedTools  []string    `json:"failed_tools"`
			MCPServers   []string    `json:"mcp_servers"`
		}
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		i, ok := byID[r.TraceID]
		if !ok {
			return nil
		}
		t := &traces[i]
		t.Status = &store.TraceStatus{}
		if r.Failed != 0 {
			t.Status.ErrorCount = 1
		}
		if total := r.InputTokens + r.OutputTokens; total > 0 {
			t.Tokens = &store.TokenUsage{InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, TotalTokens: total}
		}
		t.ConversationID = r.Conversation
		var leaves []store.Attrs
		if r.LeafInput != "" || r.LeafOutput != "" {
			leaves = []store.Attrs{{store.AttrInputMessages: r.LeafInput}, {store.AttrOutputMessages: r.LeafOutput}}
		}
		t.Input, t.Output = store.TraceIO(r.RootIO, r.ChildIO, leaves, t.SpanCount)
		t.Models, t.Tools, t.FailedTools, t.MCPServers = r.Models, r.Tools, r.FailedTools, r.MCPServers
		return nil
	})
}

// nextLimit is one row past the page, to tell whether another page follows.
func nextLimit(limit int) int {
	if limit <= 0 {
		return 0
	}
	return limit + 1
}

// spanRow is one span as the queries below select it.
type spanRow struct {
	TraceID       string            `json:"TraceId"`
	SpanID        string            `json:"SpanId"`
	SpanName      string            `json:"SpanName"`
	ParentSpanID  string            `json:"ParentSpanId"`
	StartNs       int64             `json:"start_ns"`
	Duration      int64             `json:"Duration"`
	SpanKind      string            `json:"SpanKind"`
	StatusCode    string            `json:"StatusCode"`
	StatusMessage string            `json:"StatusMessage"`
	Source        string            `json:"source"`
	InputTokens   int64             `json:"input_tokens"`
	OutputTokens  int64             `json:"output_tokens"`
	Failed        uint8             `json:"failed"`
	SpanAttrs     map[string]string `json:"SpanAttributes"`
	ResourceAttrs map[string]string `json:"ResourceAttributes"`
	Total         int               `json:"total"`
}

func (r spanRow) details() store.SpanDetails {
	start := time.Unix(0, r.StartNs).UTC()
	d := store.SpanDetails{
		SpanID: r.SpanID, SpanName: r.SpanName, ParentSpanID: r.ParentSpanID,
		StartTime: start, EndTime: start.Add(time.Duration(r.Duration)), DurationNs: r.Duration,
		Kind: r.SpanKind, Source: r.Source,
	}
	if r.StatusCode != "" {
		d.Status = &store.SpanStatus{Code: r.StatusCode, Message: r.StatusMessage}
	}
	if r.SpanAttrs != nil {
		d.Attributes = toAny(r.SpanAttrs)
	}
	if r.ResourceAttrs != nil {
		d.ResourceAttributes = toAny(r.ResourceAttrs)
	}
	return d
}

const spanColumns = `SpanId, SpanName, ParentSpanId, toUnixTimestamp64Nano(Timestamp) AS start_ns,
  Duration, SpanKind, StatusCode, StatusMessage, SpanAttributes['` + store.AttrSpanSource + `'] AS source`

// gatewayFilter is the WHERE clause for the Scope organization's gateway spans,
// which name no agent.
func gatewayFilter(sc store.Scope, params map[string]string) string {
	params["org"] = strParam(sc.OrgID)
	return "org_id = {org:String} AND agent_id = '' AND " + attr(store.AttrSpanSource) + " = " + lit(store.SourceGateway) + " AND " + noScores
}

// keptGatewaySpans reads the organization's gateway spans in the traces that
// traces selects, within window, and returns per trace those that pass the
// parent check against the Scope's spans of that trace in the same window.
func (s *Store) keptGatewaySpans(ctx context.Context, sc store.Scope, traces, window string, params map[string]string) (gatewayJoin, error) {
	sql := "SELECT TraceId, SpanId, ParentSpanId, (TraceId, ParentSpanId) IN (SELECT TraceId, SpanId FROM " + Table +
		" WHERE " + scopeFilter(sc, params) + traces + window + ") AS agent_parent FROM " + Table +
		" WHERE " + gatewayFilter(sc, params) + traces + window
	candidates := map[string][]store.GatewaySpan{}
	parents := map[string]map[string]bool{}
	err := s.c.query(ctx, sql, params, func(line []byte) error {
		var r struct {
			TraceID      string `json:"TraceId"`
			SpanID       string `json:"SpanId"`
			ParentSpanID string `json:"ParentSpanId"`
			AgentParent  uint8  `json:"agent_parent"`
		}
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		candidates[r.TraceID] = append(candidates[r.TraceID], store.GatewaySpan{SpanID: r.SpanID, ParentSpanID: r.ParentSpanID})
		if r.AgentParent != 0 {
			if parents[r.TraceID] == nil {
				parents[r.TraceID] = map[string]bool{}
			}
			parents[r.TraceID][r.ParentSpanID] = true
		}
		return nil
	})
	if err != nil {
		return gatewayJoin{}, err
	}
	join := gatewayJoin{kept: map[string]map[string]bool{}, chained: map[string]map[string]bool{}}
	for traceID, gw := range candidates {
		k := store.KeptGatewaySpans(parents[traceID], gw)
		if len(k) == 0 {
			continue
		}
		join.kept[traceID] = k
		for _, g := range gw {
			if k[g.SpanID] && !parents[traceID][g.ParentSpanID] {
				if join.chained[traceID] == nil {
					join.chained[traceID] = map[string]bool{}
				}
				join.chained[traceID][g.SpanID] = true
			}
		}
	}
	return join, nil
}

// gatewayJoin is the kept gateway spans per trace, and among them those whose
// parent is another gateway span.
type gatewayJoin struct {
	kept, chained map[string]map[string]bool
}

// withGatewaySpans widens a Scope filter to the kept gateway spans in the traces
// sel selects: those under a Scope span by subquery, chained ones bound as
// gw_spans (trace, span) pairs.
func withGatewaySpans(sc store.Scope, scope, sel string, join gatewayJoin, params map[string]string) string {
	if len(join.kept) == 0 {
		return scope
	}
	parent := "(TraceId, ParentSpanId) IN (SELECT TraceId, SpanId FROM " + Table + " WHERE " + scope + sel + ")"
	if len(join.chained) > 0 {
		var pairs []string
		for traceID, spans := range join.chained {
			for spanID := range spans {
				pairs = append(pairs, "("+lit(traceID)+","+lit(spanID)+")")
			}
		}
		params["gw_spans"] = "[" + strings.Join(pairs, ",") + "]"
		parent = "(" + parent + " OR (TraceId, SpanId) IN {gw_spans:Array(Tuple(String, String))})"
	}
	return "((" + scope + ") OR (" + gatewayFilter(sc, params) + " AND " + parent + "))"
}

// spanListColumns are a span list's columns: spanColumns, the span's own token
// counts, and whether it failed (store.Attrs.IsError).
var spanListColumns = spanColumns + ", " + spanInputTokens + " AS input_tokens, " + spanOutputTokens +
	" AS output_tokens, toUInt8(" + spanError + ") AS failed"

// span is the row as a span list entry, with its tokens when it reports any.
func (r spanRow) span() store.Span {
	d := r.details()
	sp := store.Span{
		SpanID: d.SpanID, SpanName: d.SpanName, ParentSpanID: d.ParentSpanID,
		StartTime: d.StartTime, EndTime: d.EndTime, DurationNs: d.DurationNs,
		Kind: d.Kind, Status: d.Status, Attributes: d.Attributes, ResourceAttributes: d.ResourceAttributes,
		Source: d.Source,
	}
	sp.Tokens = store.SpanTokens(r.InputTokens, r.OutputTokens)
	sp.Failed = r.Failed == 1
	return sp
}

// QueryTraceSpans lists one of the Scope's traces' spans, within
// store.TraceBounds of the window as QueryTraces counts them.
func (s *Store) QueryTraceSpans(ctx context.Context, sc store.Scope, traceID string, q store.SpanQuery) (*store.SpanPage, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	params := map[string]string{"trace": strParam(traceID)}
	window, empty := spanWindow(q.StartTime, q.EndTime, params)
	if empty {
		return &store.SpanPage{Spans: []store.Span{}}, nil
	}
	join, err := s.keptGatewaySpans(ctx, sc, " AND TraceId = {trace:String}", window, params)
	if err != nil {
		return nil, err
	}
	where := withGatewaySpans(sc, scopeFilter(sc, params), " AND TraceId = {trace:String}"+window, join, params) + " AND TraceId = {trace:String}" + window
	cols := spanListColumns
	if q.IncludeAttributes {
		cols += ", SpanAttributes, ResourceAttributes"
	}
	dir := direction(q.SortOrder, "asc")
	sql := "SELECT " + cols + ", count() OVER () AS total FROM " + Table +
		" WHERE " + where + " ORDER BY Timestamp " + dir + ", SpanId " + dir + limitClause(q.Limit, params)

	page := &store.SpanPage{Spans: []store.Span{}}
	err = s.c.query(ctx, sql, params, func(line []byte) error {
		var r spanRow
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		page.Total = r.Total
		page.Spans = append(page.Spans, r.span())
		return nil
	})
	if err != nil {
		return nil, err
	}
	return page, nil
}

// QuerySpansByTrace lists several of the Scope's traces' spans in one query,
// at most q.Limit each, within store.TraceBounds of the window.
func (s *Store) QuerySpansByTrace(ctx context.Context, sc store.Scope, traceIDs []string, q store.SpanQuery) (map[string]*store.SpanPage, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	pages := map[string]*store.SpanPage{}
	if len(traceIDs) == 0 {
		return pages, nil
	}
	params := map[string]string{"traces": arrayParam(traceIDs)}
	window, empty := spanWindow(q.StartTime, q.EndTime, params)
	if empty {
		return pages, nil
	}
	join, err := s.keptGatewaySpans(ctx, sc, " AND TraceId IN {traces:Array(String)}", window, params)
	if err != nil {
		return nil, err
	}
	where := withGatewaySpans(sc, scopeFilter(sc, params), " AND TraceId IN {traces:Array(String)}"+window, join, params) + " AND TraceId IN {traces:Array(String)}" + window
	cols := "TraceId, " + spanListColumns
	if q.IncludeAttributes {
		cols += ", SpanAttributes, ResourceAttributes"
	}
	dir := direction(q.SortOrder, "asc")
	limit := ""
	if q.Limit > 0 {
		params["limit"] = strconv.Itoa(q.Limit)
		limit = " LIMIT {limit:UInt32} BY TraceId"
	}
	sql := "SELECT " + cols + ", count() OVER (PARTITION BY TraceId) AS total FROM " + Table +
		" WHERE " + where + " ORDER BY TraceId, Timestamp " + dir + ", SpanId " + dir + limit

	err = s.c.query(ctx, sql, params, func(line []byte) error {
		var r spanRow
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		page := pages[r.TraceID]
		if page == nil {
			page = &store.SpanPage{Spans: []store.Span{}, Total: r.Total}
			pages[r.TraceID] = page
		}
		page.Spans = append(page.Spans, r.span())
		return nil
	})
	if err != nil {
		return nil, err
	}
	return pages, nil
}

// GetSpanDetails reads one span of the Scope's trace, or one of the
// organization's gateway spans that passes the parent check against it.
func (s *Store) GetSpanDetails(ctx context.Context, sc store.Scope, traceID, spanID string) (*store.SpanDetails, error) {
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	params := map[string]string{"trace": strParam(traceID), "span": strParam(spanID)}
	found, err := s.spanDetails(ctx, scopeFilter(sc, params), params)
	if err != nil || found != nil {
		return found, err
	}
	join, err := s.keptGatewaySpans(ctx, sc, " AND TraceId = {trace:String}", "", params)
	if err != nil {
		return nil, err
	}
	if join.kept[traceID][spanID] {
		if found, err = s.spanDetails(ctx, gatewayFilter(sc, params), params); err != nil || found != nil {
			return found, err
		}
	}
	return nil, store.ErrNotFound
}

// spanDetails reads the span bound as trace and span that where selects; nil when there is none.
func (s *Store) spanDetails(ctx context.Context, where string, params map[string]string) (*store.SpanDetails, error) {
	sql := "SELECT " + spanColumns + ", SpanAttributes, ResourceAttributes FROM " + Table +
		" WHERE " + where + " AND TraceId = {trace:String} AND SpanId = {span:String} LIMIT 1"

	var found *store.SpanDetails
	err := s.c.query(ctx, sql, params, func(line []byte) error {
		var r spanRow
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		d := r.details()
		found = &d
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

var _ store.NewestSpanReader = (*Store)(nil)

// NewestSpan returns the start of the newest span from from to to, reading only those days.
func (s *Store) NewestSpan(ctx context.Context, from, to time.Time) (time.Time, error) {
	params := map[string]string{"from": strconv.FormatInt(from.UnixNano(), 10), "to": strconv.FormatInt(to.UnixNano(), 10)}
	sql := "SELECT toUnixTimestamp64Nano(maxOrNull(Timestamp)) AS newest_ns FROM " + Table +
		" WHERE Timestamp >= fromUnixTimestamp64Nano({from:Int64}) AND Timestamp <= fromUnixTimestamp64Nano({to:Int64}) AND " + noScores
	var newest *int64
	err := s.c.query(ctx, sql, params, func(line []byte) error {
		var r struct {
			NewestNs *int64 `json:"newest_ns"`
		}
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		newest = r.NewestNs
		return nil
	})
	if err != nil || newest == nil {
		return time.Time{}, err
	}
	return time.Unix(0, *newest).UTC(), nil
}

// DeleteAgent deletes an agent's spans in an organization. Deleting spans
// that are already gone is not an error, so it is safe to retry.
func (s *Store) DeleteAgent(ctx context.Context, orgID, agentID string) error {
	if strings.TrimSpace(orgID) == "" {
		return store.ErrMissingOrg
	}
	if strings.TrimSpace(agentID) == "" {
		return ErrMissingAgent
	}
	return s.c.exec(ctx, "DELETE FROM "+Table+" WHERE org_id = {org:String} AND agent_id = {agent:String}",
		map[string]string{"org": strParam(orgID), "agent": strParam(agentID)})
}

func toAny(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
