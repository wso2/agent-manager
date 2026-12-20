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

// Package observersvc is a handwritten client for
// observability-controller's trace routes. Types mirror
// observability-controller's response shapes.
package observersvc

import (
	"fmt"
	"time"
)

// ErrorResponse is the error body observability-controller answers with, the core's.
type ErrorResponse struct {
	Message string `json:"message"`
	Code    string `json:"code"`
}

type HTTPError struct {
	StatusCode int
	Body       *ErrorResponse
	RawBody    []byte
}

// Error returns the status code and message.
func (e *HTTPError) Error() string {
	if e.Body != nil && e.Body.Message != "" {
		return fmt.Sprintf("observer: %d %s: %s", e.StatusCode, e.Body.Code, e.Body.Message)
	}
	return fmt.Sprintf("observer: %d", e.StatusCode)
}

type TokenUsage struct {
	InputTokens  int `json:"inputTokens"`
	OutputTokens int `json:"outputTokens"`
	TotalTokens  int `json:"totalTokens"`
}

type TraceStatus struct {
	ErrorCount int `json:"errorCount"`
}

type SpanStatus struct {
	Error     bool   `json:"error"`
	ErrorType string `json:"errorType,omitempty"`
}

type AmpAttributes struct {
	Kind   string      `json:"kind"`
	Input  any         `json:"input,omitempty"`
	Output any         `json:"output,omitempty"`
	Data   any         `json:"data,omitempty"`
	Status *SpanStatus `json:"status,omitempty"`
}

type TraceOverview struct {
	TraceID         string       `json:"traceId"`
	RootSpanID      string       `json:"rootSpanId"`
	RootSpanName    string       `json:"rootSpanName"`
	RootSpanKind    string       `json:"rootSpanKind"`
	StartTime       string       `json:"startTime"`
	EndTime         string       `json:"endTime"`
	DurationInNanos int64        `json:"durationInNanos"`
	SpanCount       int          `json:"spanCount"`
	TokenUsage      *TokenUsage  `json:"tokenUsage,omitempty"`
	Status          *TraceStatus `json:"status,omitempty"`
	Input           any          `json:"input,omitempty"`
	Output          any          `json:"output,omitempty"`
	Models          []string     `json:"models,omitempty"`
	ConversationID  string       `json:"conversationId,omitempty"`
	Tools           []string     `json:"tools,omitempty"`
	FailedTools     []string     `json:"failedTools,omitempty"`
	MCPServers      []string     `json:"mcpServers,omitempty"`
}

type TraceOverviewResponse struct {
	Traces     []TraceOverview `json:"traces"`
	TotalCount int             `json:"totalCount"`
	NextCursor string          `json:"nextCursor,omitempty"`
}

type Span struct {
	TraceID         string         `json:"traceId"`
	SpanID          string         `json:"spanId"`
	ParentSpanID    string         `json:"parentSpanId,omitempty"`
	Name            string         `json:"name"`
	Service         string         `json:"service"`
	StartTime       time.Time      `json:"startTime"`
	EndTime         time.Time      `json:"endTime"`
	DurationInNanos int64          `json:"durationInNanos"`
	Kind            string         `json:"kind"`
	Status          string         `json:"status"`
	Attributes      map[string]any `json:"attributes,omitempty"`
	Resource        map[string]any `json:"resource,omitempty"`
	AmpAttributes   *AmpAttributes `json:"ampAttributes,omitempty"`
}

type FullTrace struct {
	TraceOverview
	TaskId  string `json:"taskId,omitempty"`
	TrialId string `json:"trialId,omitempty"`
	Spans   []Span `json:"spans"`
}

type TraceExportResponse struct {
	Traces         []FullTrace `json:"traces"`
	TotalCount     int         `json:"totalCount"`
	SpansTruncated bool        `json:"spansTruncated"`
	FailedTraceIDs []string    `json:"failedTraceIds,omitempty"`
}

type SpanSummary struct {
	SpanID       string    `json:"spanId"`
	SpanName     string    `json:"spanName"`
	SpanKind     string    `json:"spanKind,omitempty"`
	ParentSpanID string    `json:"parentSpanId,omitempty"`
	StartTime    time.Time `json:"startTime"`
	EndTime      time.Time `json:"endTime"`
	DurationNs   int64     `json:"durationNs"`
}

type SpanListResponse struct {
	Spans      []SpanSummary `json:"spans"`
	TotalCount int           `json:"totalCount"`
}

type ListTracesParams struct {
	StartTime time.Time
	EndTime   time.Time
	Limit     *int
	SortOrder *string

	// Filters run server-side and AND together. Min* are pointers so an
	// explicit 0 still filters.
	Status         string
	MinDurationMs  *int64
	MinTokens      *int64
	MinSpanCount   *int64
	Model          string
	ConversationID string
	// Missing names fields a trace must lack, in the API's spelling (conversationId).
	Missing []string

	// Tool and MCPServer are substrings; with Tool set, ToolError needs that tool to fail.
	Tool      string
	ToolError bool
	MCPServer string

	// Cursor is an earlier page's nextCursor; only ListTraces sends it.
	Cursor string
}

type ExportTracesParams = ListTracesParams

type GetTraceSpansParams struct {
	StartTime time.Time
	EndTime   time.Time
	Limit     *int
	SortOrder *string
}
