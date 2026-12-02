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

package store

import (
	"testing"
	"time"
)

// filterTrace is a failed run: a root, an LLM call with usage, a failed tool
// call and an MCP handshake, in conversation conv-1.
func filterTrace() (Trace, []SpanDetails) {
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	t := Trace{TraceID: "t", SpanCount: 4, DurationNs: int64(2500 * time.Millisecond)}
	return t, []SpanDetails{
		{
			SpanID: "mcp", ParentSpanID: "root", SpanName: "initialize.mcp", StartTime: at.Add(3 * time.Second),
			Attributes: map[string]any{AttrEntityOutput: `{"serverInfo":{"name":"GitHub"}}`},
		},
		{
			SpanID: "root", SpanName: "invoke_agent support", StartTime: at, Status: &SpanStatus{Code: "Error"},
			Attributes: map[string]any{"gen_ai.conversation.id": "conv-1"},
		},
		{
			SpanID: "llm", ParentSpanID: "root", SpanName: "chat gpt-4o", StartTime: at.Add(time.Second),
			Attributes: map[string]any{"gen_ai.request.model": "gpt-4o-mini", "gen_ai.usage.input_tokens": 30, "gen_ai.usage.output_tokens": 12},
		},
		{
			SpanID: "tool", ParentSpanID: "root", SpanName: "execute_tool search_issues", StartTime: at.Add(2 * time.Second),
			Status: &SpanStatus{Code: "Error"},
		},
	}
}

func TestMatchTrace(t *testing.T) {
	tr, spans := filterTrace()
	n := func(v int64) *int64 { return &v }
	for _, tc := range []struct {
		name string
		f    TraceFilters
		want bool
	}{
		{"no filter", TraceFilters{}, true},
		{"status error", TraceFilters{Status: "error"}, true},
		{"status ok", TraceFilters{Status: "ok"}, false},
		{"duration at the bound", TraceFilters{MinDurationMs: n(2500)}, true},
		{"duration above", TraceFilters{MinDurationMs: n(2501)}, false},
		{"span count", TraceFilters{MinSpanCount: n(4)}, true},
		{"span count above", TraceFilters{MinSpanCount: n(5)}, false},
		{"tokens at the bound", TraceFilters{MinTokens: n(42)}, true},
		{"tokens above", TraceFilters{MinTokens: n(43)}, false},
		{"model substring, any case", TraceFilters{Model: "GPT-4O"}, true},
		{"another model", TraceFilters{Model: "claude"}, false},
		{"conversation", TraceFilters{ConversationID: "conv-1"}, true},
		{"conversation is exact", TraceFilters{ConversationID: "conv"}, false},
		{"missing conversation", TraceFilters{MissingConversationID: true}, false},
		{"tool substring", TraceFilters{Tool: "ISSUES"}, true},
		{"another tool", TraceFilters{Tool: "weather"}, false},
		{"tool error", TraceFilters{ToolError: true}, true},
		{"tool error of that tool", TraceFilters{Tool: "search", ToolError: true}, true},
		{"MCP server", TraceFilters{MCPServer: "git"}, true},
		{"another MCP server", TraceFilters{MCPServer: "jira"}, false},
		{"all together", TraceFilters{Status: "error", MinTokens: n(1), Model: "gpt", Tool: "search", ToolError: true, MCPServer: "hub"}, true},
		{"one fails, all fail", TraceFilters{Status: "error", Model: "claude"}, false},
	} {
		if got := MatchTrace(tc.f, tr, spans); got != tc.want {
			t.Errorf("%s: MatchTrace = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A trace without spans has no status, so neither status filter keeps it.
func TestStatusFilterNeedsARootSpan(t *testing.T) {
	for _, status := range []string{"ok", "error"} {
		if MatchTrace(TraceFilters{Status: status}, Trace{TraceID: "t"}, nil) {
			t.Errorf("status=%s kept a trace without spans", status)
		}
	}
	if Overview(Trace{TraceID: "t"}, nil).Status != nil {
		t.Error("Overview gave a trace without spans a status")
	}
}

// A conversation with no ID matches missing; tokens of none never match minTokens, even 0.
func TestMatchTraceWithoutUsageOrConversation(t *testing.T) {
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	spans := []SpanDetails{{SpanID: "root", SpanName: "invoke_agent support", StartTime: at}}
	zero := int64(0)
	if !MatchTrace(TraceFilters{MissingConversationID: true}, Trace{}, spans) {
		t.Error("missing=conversationId dropped a trace without a conversation")
	}
	if MatchTrace(TraceFilters{MinTokens: &zero}, Trace{}, spans) {
		t.Error("minTokens=0 kept a trace without usage")
	}
	if MatchTrace(TraceFilters{ToolError: true}, Trace{}, spans) {
		t.Error("toolError kept a trace without a tool")
	}
}
