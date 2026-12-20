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
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// apiPrefix is where observability-controller serves its trace routes, under its URL.
const apiPrefix = "/api/v1"

type RequestEditorFn func(ctx context.Context, req *http.Request) error

type Client struct {
	baseURL    string
	httpClient *http.Client
	editor     RequestEditorFn
	projectID  string
	agentID    string
}

type Option func(*Client)

// WithHTTPClient sets the HTTP client the Client uses.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) {
		if h != nil {
			c.httpClient = h
		}
	}
}

// WithRequestEditor adds fn to edit each request before it's sent.
func WithRequestEditor(fn RequestEditorFn) Option {
	return func(c *Client) { c.editor = fn }
}

// WithAgent names the project and agent every request reads, by ID, as
// observability-controller needs.
func WithAgent(projectID, agentID string) Option {
	return func(c *Client) { c.projectID, c.agentID = projectID, agentID }
}

// NewClient returns a Client for the observer at baseURL.
func NewClient(baseURL string, opts ...Option) (*Client, error) {
	if baseURL == "" {
		return nil, fmt.Errorf("observersvc: baseURL is required")
	}
	c := &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: http.DefaultClient,
	}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

// URL returns the observer's base URL.
func (c *Client) URL() string { return c.baseURL }

// do sends a request and decodes the JSON response into out.
func (c *Client) do(ctx context.Context, method, path string, q url.Values, out any) error {
	if c.agentID != "" {
		if q == nil {
			q = url.Values{}
		}
		q.Set("projectId", c.projectID)
		q.Set("agentId", c.agentID)
	}
	u := c.baseURL + apiPrefix + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	if c.editor != nil {
		if err := c.editor(ctx, req); err != nil {
			return err
		}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		herr := &HTTPError{StatusCode: resp.StatusCode, RawBody: body}
		if ct := resp.Header.Get("Content-Type"); strings.Contains(ct, "application/json") {
			var er ErrorResponse
			if jerr := json.Unmarshal(body, &er); jerr == nil {
				herr.Body = &er
			}
		}
		return herr
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("observersvc: decode response: %w", err)
	}
	return nil
}

// setCommonParams sets the window, paging and filter params ListTraces and ExportTraces share.
func setCommonParams(q url.Values, p *ListTracesParams) {
	setTimeRange(q, p.StartTime, p.EndTime)
	if p.Limit != nil {
		q.Set("limit", strconv.Itoa(*p.Limit))
	}
	if p.SortOrder != nil && *p.SortOrder != "" {
		q.Set("sortOrder", *p.SortOrder)
	}
	if p.Status != "" {
		q.Set("status", p.Status)
	}
	setOptionalInt64(q, "minDurationMs", p.MinDurationMs)
	setOptionalInt64(q, "minTokens", p.MinTokens)
	setOptionalInt64(q, "minSpanCount", p.MinSpanCount)
	if p.Model != "" {
		q.Set("model", p.Model)
	}
	if p.ConversationID != "" {
		q.Set("conversationId", p.ConversationID)
	}
	if len(p.Missing) > 0 {
		q.Set("missing", strings.Join(p.Missing, ","))
	}
	if p.Tool != "" {
		q.Set("tool", p.Tool)
	}
	if p.ToolError {
		q.Set("toolError", "true")
	}
	if p.MCPServer != "" {
		q.Set("mcpServer", p.MCPServer)
	}
}

// setOptionalInt64 sets key only when val is non-nil.
func setOptionalInt64(q url.Values, key string, val *int64) {
	if val != nil {
		q.Set(key, strconv.FormatInt(*val, 10))
	}
}

// setTimeRange sets startTime and endTime on q when they're set.
func setTimeRange(q url.Values, start, end time.Time) {
	if !start.IsZero() {
		q.Set("startTime", start.Format(time.RFC3339))
	}
	if !end.IsZero() {
		q.Set("endTime", end.Format(time.RFC3339))
	}
}

// ListTraces lists trace overviews for p.
func (c *Client) ListTraces(ctx context.Context, p *ListTracesParams) (*TraceOverviewResponse, error) {
	q := url.Values{}
	setCommonParams(q, p)
	if p.Cursor != "" {
		q.Set("cursor", p.Cursor)
	}
	var out struct {
		List       []TraceOverview   `json:"list"`
		Pagination *controllerPaging `json:"pagination"`
	}
	if err := c.do(ctx, http.MethodGet, "/traces", q, &out); err != nil {
		return nil, err
	}
	res := &TraceOverviewResponse{Traces: out.List, TotalCount: len(out.List)}
	if pg := out.Pagination; pg != nil {
		res.TotalCount, res.NextCursor = pg.totalCount(len(out.List)), pg.NextCursor
	}
	return res, nil
}

// controllerPaging is the pagination object of an observability-controller list.
type controllerPaging struct {
	Total      *int   `json:"total"`
	NextCursor string `json:"nextCursor"`
}

// totalCount is the total sent, or the page's count when the server doesn't know it.
func (p *controllerPaging) totalCount(page int) int {
	if p.Total == nil {
		return page
	}
	return *p.Total
}

// ExportTraces exports full traces for p.
func (c *Client) ExportTraces(ctx context.Context, p *ExportTracesParams) (*TraceExportResponse, error) {
	q := url.Values{}
	setCommonParams(q, p)
	var out struct {
		List           []FullTrace       `json:"list"`
		Pagination     *controllerPaging `json:"pagination"`
		SpansTruncated bool              `json:"spansTruncated"`
		FailedTraceIDs []string          `json:"failedTraceIds"`
	}
	if err := c.do(ctx, http.MethodGet, "/traces/export", q, &out); err != nil {
		return nil, err
	}
	res := &TraceExportResponse{
		Traces: out.List, TotalCount: len(out.List), SpansTruncated: out.SpansTruncated, FailedTraceIDs: out.FailedTraceIDs,
	}
	if pg := out.Pagination; pg != nil {
		res.TotalCount = pg.totalCount(len(out.List))
	}
	return res, nil
}

// GetTraceSpans lists a trace's spans.
func (c *Client) GetTraceSpans(ctx context.Context, traceID string, p *GetTraceSpansParams) (*SpanListResponse, error) {
	q := url.Values{}
	setTimeRange(q, p.StartTime, p.EndTime)
	if p.Limit != nil {
		q.Set("limit", strconv.Itoa(*p.Limit))
	}
	setOptionalString(q, "sortOrder", p.SortOrder)
	var out struct {
		List       []SpanSummary     `json:"list"`
		Pagination *controllerPaging `json:"pagination"`
	}
	if err := c.do(ctx, http.MethodGet, "/traces/"+url.PathEscape(traceID)+"/spans", q, &out); err != nil {
		return nil, err
	}
	res := &SpanListResponse{Spans: out.List, TotalCount: len(out.List)}
	if pg := out.Pagination; pg != nil {
		res.TotalCount = pg.totalCount(len(out.List))
	}
	return res, nil
}

// GetSpanDetail returns one span of a trace.
func (c *Client) GetSpanDetail(ctx context.Context, traceID, spanID string) (*Span, error) {
	var out Span
	path := "/traces/" + url.PathEscape(traceID) + "/spans/" + url.PathEscape(spanID)
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// setOptionalString sets key on q when val is set.
func setOptionalString(q url.Values, key string, val *string) {
	if val != nil && *val != "" {
		q.Set(key, *val)
	}
}
