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

package observersvc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func intPtr(i int) *int { return &i }

func TestListTraces_BuildsQueryAndDecodes(t *testing.T) {
	start := time.Date(2026, 5, 12, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 5, 13, 0, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/traces" {
			t.Errorf("path = %q", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("projectId") != "p-1" || q.Get("agentId") != "a-1" {
			t.Errorf("missing project and agent IDs: %v", q)
		}
		if q.Get("startTime") != start.Format(time.RFC3339) {
			t.Errorf("startTime = %q", q.Get("startTime"))
		}
		if q.Get("endTime") != end.Format(time.RFC3339) {
			t.Errorf("endTime = %q", q.Get("endTime"))
		}
		if q.Get("limit") != "10" || q.Get("sortOrder") != "desc" {
			t.Errorf("missing limit/sortOrder: %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire(TraceOverviewResponse{
			Traces:     []TraceOverview{{TraceID: "abc"}},
			TotalCount: 1,
		}))
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, WithAgent("p-1", "a-1"))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	sort := "desc"
	resp, err := c.ListTraces(context.Background(), &ListTracesParams{
		StartTime: start,
		EndTime:   end,
		Limit:     intPtr(10),
		SortOrder: &sort,
	})
	if err != nil {
		t.Fatalf("ListTraces: %v", err)
	}
	if resp.TotalCount != 1 || len(resp.Traces) != 1 || resp.Traces[0].TraceID != "abc" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
}

// wire is body as observability-controller sends it: a trace or span list as {count, list, pagination}.
func wire(body any) any {
	switch b := body.(type) {
	case TraceOverviewResponse:
		return map[string]any{"count": len(b.Traces), "list": b.Traces, "pagination": map[string]any{"total": b.TotalCount, "nextCursor": b.NextCursor}}
	case TraceExportResponse:
		return map[string]any{
			"count": len(b.Traces), "list": b.Traces, "pagination": map[string]any{"total": b.TotalCount},
			"spansTruncated": b.SpansTruncated, "failedTraceIds": b.FailedTraceIDs,
		}
	case SpanListResponse:
		return map[string]any{"count": len(b.Spans), "list": b.Spans, "pagination": map[string]any{"total": b.TotalCount}}
	}
	return body
}

func int64Ptr(i int64) *int64 { return &i }

func TestListTraces_SendsFiltersAndDecodesSearchFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for key, want := range map[string]string{
			"status": "error", "minDurationMs": "1500", "minTokens": "0", "minSpanCount": "4",
			"model": "gpt-4o", "conversationId": "c-1",
		} {
			if q.Get(key) != want {
				t.Errorf("%s = %q, want %q", key, q.Get(key), want)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"count":0,"list":[],"pagination":{"limit":10,"total":0,"nextCursor":"abc"}}`))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	resp, err := c.ListTraces(context.Background(), &ListTracesParams{
		Status: "error", MinDurationMs: int64Ptr(1500), MinTokens: int64Ptr(0), MinSpanCount: int64Ptr(4),
		Model: "gpt-4o", ConversationID: "c-1",
	})
	if err != nil {
		t.Fatalf("ListTraces: %v", err)
	}
	if resp.NextCursor != "abc" {
		t.Errorf("unexpected resp: %+v", resp)
	}
}

func TestListTraces_OmitsUnsetFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for _, key := range []string{"status", "minDurationMs", "minTokens", "minSpanCount", "model", "conversationId"} {
			if q.Has(key) {
				t.Errorf("%s = %q, want unset", key, q.Get(key))
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire(TraceOverviewResponse{}))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.ListTraces(context.Background(), &ListTracesParams{}); err != nil {
		t.Fatalf("ListTraces: %v", err)
	}
}

func TestExportTraces_SendsFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("status") != "ok" || q.Get("model") != "claude" {
			t.Errorf("filters missing: %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire(TraceExportResponse{}))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.ExportTraces(context.Background(), &ExportTracesParams{
		Status: "ok", Model: "claude",
	}); err != nil {
		t.Fatalf("ExportTraces: %v", err)
	}
}

func TestListTraces_SendsToolAndMCPFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for key, want := range map[string]string{
			"tool": "search_web", "toolError": "true", "mcpServer": "github",
		} {
			if q.Get(key) != want {
				t.Errorf("%s = %q, want %q", key, q.Get(key), want)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"count":1,"list":[{"traceId":"t1","tools":["search_web"],"failedTools":["search_web"],"mcpServers":["github-mcp-server"]}],"pagination":{"limit":100,"total":1}}`))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	resp, err := c.ListTraces(context.Background(), &ListTracesParams{
		Tool: "search_web", ToolError: true, MCPServer: "github",
	})
	if err != nil {
		t.Fatalf("ListTraces: %v", err)
	}
	tr := resp.Traces[0]
	if len(tr.Tools) != 1 || len(tr.FailedTools) != 1 || len(tr.MCPServers) != 1 {
		t.Errorf("tools, failedTools and mcpServers should decode, got %+v", tr)
	}
}

func TestListTraces_OmitsUnsetToolAndMCPFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for _, key := range []string{"tool", "toolError", "mcpServer"} {
			if q.Has(key) {
				t.Errorf("%s = %q, want unset", key, q.Get(key))
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire(TraceOverviewResponse{}))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.ListTraces(context.Background(), &ListTracesParams{}); err != nil {
		t.Fatalf("ListTraces: %v", err)
	}
}

func TestExportTraces_SendsToolFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("tool") != "search" || q.Get("toolError") != "true" || q.Get("mcpServer") != "github" {
			t.Errorf("filters missing: %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire(TraceExportResponse{}))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.ExportTraces(context.Background(), &ExportTracesParams{
		Tool: "search", ToolError: true, MCPServer: "github",
	}); err != nil {
		t.Fatalf("ExportTraces: %v", err)
	}
}

func TestExportTraces_DecodesFullTrace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/traces/export" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire(TraceExportResponse{
			Traces: []FullTrace{
				{TraceOverview: TraceOverview{TraceID: "t1"}, Spans: []Span{{SpanID: "s1"}}},
			},
			TotalCount: 1,
		}))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	resp, err := c.ExportTraces(context.Background(), &ExportTracesParams{
		StartTime: time.Now().Add(-time.Hour), EndTime: time.Now(),
	})
	if err != nil {
		t.Fatalf("ExportTraces: %v", err)
	}
	if len(resp.Traces) != 1 || resp.Traces[0].TraceID != "t1" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
	if len(resp.Traces[0].Spans) != 1 || resp.Traces[0].Spans[0].SpanID != "s1" {
		t.Fatalf("spans missing: %+v", resp.Traces[0].Spans)
	}
}

func TestGetTraceSpans_PathAndOptionalParams(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/traces/trace-xyz/spans" {
			t.Errorf("path = %q", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("projectId") != "p-1" || q.Get("agentId") != "a-1" {
			t.Errorf("missing project and agent IDs: %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire(SpanListResponse{
			Spans: []SpanSummary{
				{SpanID: "s1", SpanName: "root"},
				{SpanID: "s2", ParentSpanID: "s1", SpanName: "child"},
			},
			TotalCount: 2,
		}))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL, WithAgent("p-1", "a-1"))
	resp, err := c.GetTraceSpans(context.Background(), "trace-xyz", &GetTraceSpansParams{
		StartTime: time.Now().Add(-time.Hour),
		EndTime:   time.Now(),
	})
	if err != nil {
		t.Fatalf("GetTraceSpans: %v", err)
	}
	if len(resp.Spans) != 2 || resp.Spans[0].SpanID != "s1" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
}

func TestGetSpanDetail_404ReturnsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/traces/t/spans/s" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if q := r.URL.Query(); q.Get("projectId") != "p-1" || q.Get("agentId") != "a-1" {
			t.Errorf("missing project and agent IDs: %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(ErrorResponse{Code: "NOT_FOUND", Message: "no such span"})
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL, WithAgent("p-1", "a-1"))
	_, err := c.GetSpanDetail(context.Background(), "t", "s")
	if err == nil {
		t.Fatal("expected error")
	}
	var herr *HTTPError
	if !errors.As(err, &herr) {
		t.Fatalf("expected *HTTPError, got %T: %v", err, err)
	}
	if herr.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d", herr.StatusCode)
	}
	if herr.Body == nil || herr.Body.Code != "NOT_FOUND" {
		t.Errorf("body = %+v", herr.Body)
	}
}

func TestListTraces_SendsMissingAndCursor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("missing") != "conversationId" || q.Get("cursor") != "abc" {
			t.Errorf("missing = %q, cursor = %q; want conversationId and abc", q.Get("missing"), q.Get("cursor"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire(TraceOverviewResponse{}))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.ListTraces(context.Background(), &ListTracesParams{
		Missing: []string{"conversationId"}, Cursor: "abc",
	}); err != nil {
		t.Fatalf("ListTraces: %v", err)
	}
}

func TestExportTraces_SendsMissingButNoCursor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("missing") != "conversationId" {
			t.Errorf("missing = %q, want conversationId", q.Get("missing"))
		}
		if q.Has("cursor") {
			t.Errorf("export sent cursor %q", q.Get("cursor"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire(TraceExportResponse{}))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.ExportTraces(context.Background(), &ExportTracesParams{
		Missing: []string{"conversationId"}, Cursor: "abc",
	}); err != nil {
		t.Fatalf("ExportTraces: %v", err)
	}
}

func TestListTraces_OmitsUnsetMissingAndCursor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Has("missing") || q.Has("cursor") {
			t.Errorf("unset params sent: %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wire(TraceOverviewResponse{}))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	if _, err := c.ListTraces(context.Background(), &ListTracesParams{}); err != nil {
		t.Fatalf("ListTraces: %v", err)
	}
}

// observability-controller sends its paging in a pagination object; the client
// reads it into the observer's fields, counting the page when no total is sent.
func TestTraceResponses_ReadTheControllersPagination(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/traces":
			if r.URL.Query().Get("cursor") == "c2" {
				_, _ = w.Write([]byte(`{"list":[{"traceId":"b"}],"pagination":{"limit":1}}`))
				return
			}
			_, _ = w.Write([]byte(`{"list":[{"traceId":"a"}],"pagination":{"limit":1,"total":2,"nextCursor":"c2"}}`))
		case "/api/v1/traces/export":
			_, _ = w.Write([]byte(`{"list":[],"pagination":{"limit":100,"total":3}}`))
		case "/api/v1/traces/a/spans":
			_, _ = w.Write([]byte(`{"list":[],"pagination":{"limit":10,"total":4}}`))
		default:
			t.Errorf("path = %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx := context.Background()
	list, err := c.ListTraces(ctx, &ListTracesParams{})
	if err != nil || len(list.Traces) != 1 || list.TotalCount != 2 || list.NextCursor != "c2" {
		t.Errorf("ListTraces = %+v, %v", list, err)
	}
	next, err := c.ListTraces(ctx, &ListTracesParams{Cursor: list.NextCursor})
	if err != nil || len(next.Traces) != 1 || next.TotalCount != 1 || next.NextCursor != "" {
		t.Errorf("ListTraces(cursor) = %+v, %v; want the last page, counted", next, err)
	}
	export, err := c.ExportTraces(ctx, &ExportTracesParams{})
	if err != nil || export.TotalCount != 3 {
		t.Errorf("ExportTraces = %+v, %v; want total 3", export, err)
	}
	spans, err := c.GetTraceSpans(ctx, "a", &GetTraceSpansParams{})
	if err != nil || spans.TotalCount != 4 {
		t.Errorf("GetTraceSpans = %+v, %v; want total 4", spans, err)
	}
}
