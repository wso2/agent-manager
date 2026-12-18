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

package controller

import (
	"time"
)

// A trace or span has the Agent Manager Observer's shape. A list is the
// core's: count, the items in list, and its paging state in pagination. An
// error is the core's too: message and code.

// Pagination is a span list page's size and total.
type Pagination struct {
	Limit int `json:"limit"`
	Total int `json:"total"`
}

// TracePagination is a trace page's size, total and cursor.
type TracePagination struct {
	Limit int `json:"limit"`
	// Total is absent when the server doesn't know it exactly.
	Total      *int   `json:"total,omitempty"`
	NextCursor string `json:"nextCursor,omitempty"`
}

// TraceListResponse is the body of the trace list.
type TraceListResponse struct {
	Count      int             `json:"count"`
	List       []TraceOverview `json:"list"`
	Pagination TracePagination `json:"pagination"`
}

// TraceOverview is one trace in the list.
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
	ConversationID  string       `json:"conversationId,omitempty"`
	// Models, Tools, FailedTools and MCPServers are sent on every trace, empty when it has none.
	Models      []string `json:"models"`
	Tools       []string `json:"tools"`
	FailedTools []string `json:"failedTools"`
	MCPServers  []string `json:"mcpServers"`
	// Scores are sent only when the list asks for them.
	Scores *TraceScoreSummary `json:"scores,omitempty"`
}

// TraceExportResponse is the body of the trace export.
type TraceExportResponse struct {
	Count          int             `json:"count"`
	List           []FullTrace     `json:"list"`
	Pagination     TracePagination `json:"pagination"`
	SpansTruncated bool            `json:"spansTruncated"`
	FailedTraceIDs []string        `json:"failedTraceIds,omitempty"`
}

// FullTrace is one exported trace with its spans.
type FullTrace struct {
	TraceOverview
	Spans []Span `json:"spans"`
}

// TokenUsage is a trace's token usage.
type TokenUsage struct {
	InputTokens  int  `json:"inputTokens"`
	OutputTokens int  `json:"outputTokens"`
	TotalTokens  int  `json:"totalTokens"`
	Partial      bool `json:"partial,omitempty"`
}

// TraceStatus is a trace's error count: 1 when its root span failed, else 0.
type TraceStatus struct {
	ErrorCount int `json:"errorCount"`
}

// SpanListResponse is the body of a trace's span list, with the trace's scores when asked for.
type SpanListResponse struct {
	Count      int                  `json:"count"`
	List       []SpanSummary        `json:"list"`
	Pagination Pagination           `json:"pagination"`
	Scores     *TraceScoresResponse `json:"scores,omitempty"`
}

// SpanSummary is one span in the span list, without attributes.
type SpanSummary struct {
	SpanID        string    `json:"spanId"`
	SpanName      string    `json:"spanName"`
	SpanKind      string    `json:"spanKind,omitempty"`
	ParentSpanID  string    `json:"parentSpanId,omitempty"`
	StartTime     time.Time `json:"startTime"`
	EndTime       time.Time `json:"endTime"`
	DurationNs    int64     `json:"durationNs"`
	Error         bool      `json:"error,omitempty"`
	StatusMessage string    `json:"statusMessage,omitempty"`
	// TokenUsage is the span's own token usage; left out when it reports none.
	TokenUsage *LLMTokenUsage `json:"tokenUsage,omitempty"`
	// Source is "gateway" for a gateway's span, else "agent".
	Source string `json:"source"`
}

// Span is one span with its attributes.
type Span struct {
	TraceID         string         `json:"traceId"`
	SpanID          string         `json:"spanId"`
	ParentSpanID    string         `json:"parentSpanId,omitempty"`
	Name            string         `json:"name"`
	Service         string         `json:"service"`
	StartTime       time.Time      `json:"startTime"`
	EndTime         time.Time      `json:"endTime"`
	DurationInNanos int64          `json:"durationInNanos"`
	Kind            string         `json:"kind,omitempty"`
	Status          string         `json:"status,omitempty"`
	StatusMessage   string         `json:"statusMessage,omitempty"`
	Attributes      map[string]any `json:"attributes,omitempty"`
	Resource        map[string]any `json:"resource,omitempty"`
	AmpAttributes   *AmpAttributes `json:"ampAttributes,omitempty"`
	// Source is "gateway" for a gateway's span, else "agent".
	Source string `json:"source"`
}

// AmpAttributes are the attributes Agent Manager derives for a span.
type AmpAttributes struct {
	Kind   string      `json:"kind"`
	Input  any         `json:"input,omitempty"`
	Output any         `json:"output,omitempty"`
	Status *SpanStatus `json:"status,omitempty"`
	// Data is the kind's: LLMData, ToolData, EmbeddingData, RetrieverData, AgentData or CrewAITaskData.
	Data any `json:"data,omitempty"`
}

// SpanStatus is a span's error state.
type SpanStatus struct {
	Error     bool   `json:"error"`
	ErrorType string `json:"errorType,omitempty"`
	Message   string `json:"message,omitempty"`
}

// LLMData is an LLM span's data.
type LLMData struct {
	Tools       []ToolDefinition `json:"tools,omitempty"`
	Model       string           `json:"model,omitempty"`
	Vendor      string           `json:"vendor,omitempty"`
	Temperature *float64         `json:"temperature,omitempty"`
	TokenUsage  *LLMTokenUsage   `json:"tokenUsage,omitempty"`
}

// ToolData is a tool span's data.
type ToolData struct {
	Name string `json:"name,omitempty"`
}

// EmbeddingData is an embedding span's data.
type EmbeddingData struct {
	Model      string         `json:"model,omitempty"`
	Vendor     string         `json:"vendor,omitempty"`
	TokenUsage *LLMTokenUsage `json:"tokenUsage,omitempty"`
}

// RetrieverData is a vector database retrieval span's data.
type RetrieverData struct {
	VectorDB   string `json:"vectorDB,omitempty"`
	Collection string `json:"collection,omitempty"`
	TopK       int64  `json:"topK,omitempty"`
}

// AgentData is an agent span's data.
type AgentData struct {
	Name           string           `json:"name,omitempty"`
	Tools          []ToolDefinition `json:"tools,omitempty"`
	Model          string           `json:"model,omitempty"`
	Framework      string           `json:"framework,omitempty"`
	SystemPrompt   string           `json:"systemPrompt,omitempty"`
	MaxIter        int64            `json:"maxIter,omitempty"`
	TokenUsage     *LLMTokenUsage   `json:"tokenUsage,omitempty"`
	ConversationID string           `json:"conversationId,omitempty"`
}

// CrewAITaskData is a CrewAI task span's data.
type CrewAITaskData struct {
	Name        string           `json:"name,omitempty"`
	Description string           `json:"description,omitempty"`
	Tools       []ToolDefinition `json:"tools,omitempty"`
}

// LLMTokenUsage is one span's token usage.
type LLMTokenUsage struct {
	InputTokens          int64 `json:"inputTokens"`
	OutputTokens         int64 `json:"outputTokens"`
	CacheReadInputTokens int64 `json:"cacheReadInputTokens,omitempty"`
	TotalTokens          int64 `json:"totalTokens"`
}

// PromptMessage is one message of an LLM call's input or output.
type PromptMessage struct {
	Role      string     `json:"role"`
	Content   string     `json:"content,omitempty"`
	ToolCalls []ToolCall `json:"toolCalls,omitempty"`
}

// ToolCall is a tool call an assistant message makes.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolDefinition is a tool offered to an LLM or agent.
type ToolDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  string `json:"parameters,omitempty"`
}
