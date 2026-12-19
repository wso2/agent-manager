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

package storetest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/acp/modules/observability/store"
)

// overview is what a listed trace should show.
type overview struct {
	errorCount   int
	tokens       *store.TokenUsage
	conversation string
	input        string
	output       string
	models       []string
	tools        []string
	failedTools  []string
	mcpServers   []string
}

func tokens(in, out int64) *store.TokenUsage {
	return &store.TokenUsage{InputTokens: in, OutputTokens: out, TotalTokens: in + out}
}

// overviewTraces are traces that tell each overview rule apart, with what each should show.
func overviewTraces(sc store.Scope) ([]Seed, map[string]overview) {
	at := func(m int) time.Time { return windowStart.Add(time.Duration(m) * time.Minute) }
	sec := time.Second
	seeds := []Seed{
		traceSeed(sc, "status-code", at(1),
			spanSpec{id: "r", name: "invoke_agent bot", dur: sec, status: "Error"}),
		traceSeed(sc, "http-status", at(2),
			spanSpec{id: "r", name: "invoke_agent bot", dur: sec, status: "Unset", attrs: map[string]any{"http.status_code": 500}}),
		traceSeed(sc, "error-type", at(3),
			spanSpec{id: "r", name: "invoke_agent bot", dur: sec, attrs: map[string]any{"error.type": "ValueError"}}),
		traceSeed(sc, "child-error", at(4),
			spanSpec{id: "r", name: "invoke_agent bot", dur: 2 * sec, status: "Ok"},
			spanSpec{id: "t", parent: "r", name: "execute_tool search", at: sec, dur: sec, status: "Error"}),
		// Strands: the agent and its chat wrapper both report the turn's usage, and the inner call repeats it.
		traceSeed(sc, "strands", at(5),
			spanSpec{id: "r", name: "invoke_agent strands", dur: 3 * sec, attrs: with(usage(600, 400), "session.id", "conv-root")},
			spanSpec{id: "c", parent: "r", name: "chat", at: sec, dur: sec, attrs: usage(300, 200)},
			spanSpec{id: "o", parent: "c", name: "openai.chat", at: sec, dur: sec, attrs: usage(300, 200)}),
		traceSeed(sc, "root-tokens", at(6),
			spanSpec{
				id: "r", name: "invoke_agent bot", dur: sec,
				attrs: map[string]any{"gen_ai.usage.prompt_tokens": "40", "gen_ai.usage.completion_tokens": 2},
			}),
		traceSeed(sc, "conv-child", at(7),
			spanSpec{id: "r", name: "invoke_agent bot", dur: 3 * sec},
			spanSpec{id: "w", parent: "r", name: "LangGraph.workflow", at: sec, dur: sec, attrs: map[string]any{"langfuse.session.id": "conv-child"}},
			spanSpec{id: "c", parent: "w", name: "openai.chat", at: 2 * sec, dur: sec, attrs: map[string]any{"gen_ai.conversation.id": "conv-other"}}),
		traceSeed(sc, "conv-leaf", at(8),
			spanSpec{id: "r", name: "invoke_agent bot", dur: 3 * sec},
			spanSpec{
				id: "c", parent: "r", name: "chat gpt-4o", at: sec, dur: sec,
				attrs: map[string]any{"traceloop.association.properties.thread_id": "conv-leaf"},
			}),
		traceSeed(sc, "root-io", at(9),
			spanSpec{
				id: "r", name: "LangGraph.workflow", dur: sec,
				attrs: map[string]any{
					"traceloop.entity.input":  `{"inputs":"hi there","metadata":{"user":"u1"}}`,
					"traceloop.entity.output": `{"outputs":{"messages":[{"kwargs":{"content":"first"}},{"kwargs":{"content":"hello back"}}]}}`,
				},
			}),
		traceSeed(sc, "child-io", at(10),
			spanSpec{id: "r", name: "invoke_agent bot", dur: 3 * sec},
			spanSpec{
				id: "w", parent: "r", name: "LangGraph.workflow", at: sec, dur: sec,
				attrs: map[string]any{"traceloop.entity.input": `{"inputs":"question"}`, "traceloop.entity.output": "plain answer"},
			}),
		// An agent root of the manual instrumentation contract carries its own messages:
		// they come before a tool child's entity and the LLM leaves'.
		traceSeed(sc, "agent-root-io", at(0).Add(40*sec),
			spanSpec{
				id: "r", name: "invoke_agent bot", dur: 3 * sec,
				attrs: map[string]any{
					"gen_ai.input.messages":  `[{"role":"system","content":"be helpful"},{"role":"user","content":"can I get a refund?"}]`,
					"gen_ai.output.messages": `[{"role":"assistant","content":"yes, it has started"}]`,
				},
			},
			spanSpec{
				id: "c", parent: "r", name: "chat gpt-4o", at: sec, dur: sec,
				attrs: map[string]any{"gen_ai.output.messages": `[{"role":"assistant","content":"calling lookup"}]`},
			},
			spanSpec{
				id: "t", parent: "r", name: "execute_tool lookup", at: 2 * sec, dur: sec,
				attrs: map[string]any{"traceloop.entity.input": `{"query":"refund"}`, "traceloop.entity.output": `{"result":"eligible"}`},
			}),
		// A failed agent run's empty answer stays empty: the tool's output isn't shown as the trace's.
		traceSeed(sc, "agent-root-failed", at(0).Add(45*sec),
			spanSpec{
				id: "r", name: "invoke_agent bot", dur: 3 * sec, status: "Error",
				attrs: map[string]any{
					"gen_ai.input.messages":  `[{"role":"user","content":"can I get a refund?"}]`,
					"gen_ai.output.messages": `[{"role":"assistant","content":""}]`,
				},
			},
			spanSpec{
				id: "t", parent: "r", name: "execute_tool lookup", at: sec, dur: sec,
				attrs: map[string]any{"traceloop.entity.output": `{"result":"eligible"}`},
			}),
		// An agent root's messages over the cap read as empty in every store: the chain child's
		// entity isn't read in their place.
		traceSeed(sc, "agent-root-large", at(0).Add(50*sec),
			spanSpec{
				id: "r", name: "invoke_agent bot", dur: 3 * sec,
				attrs: map[string]any{
					"gen_ai.input.messages":  `[{"role":"user","content":"` + strings.Repeat("q", store.MaxIOValueBytes) + `"}]`,
					"gen_ai.output.messages": `[{"role":"assistant","content":"` + strings.Repeat("a", store.MaxIOValueBytes) + `"}]`,
				},
			},
			spanSpec{
				id: "w", parent: "r", name: "LangGraph.workflow", at: sec, dur: sec,
				attrs: map[string]any{"traceloop.entity.input": `{"inputs":"child q"}`, "traceloop.entity.output": "child a"},
			}),
		// The wrapping chat leaf carries no messages; the output is the last leaf's answer.
		traceSeed(sc, "leaf-io", at(11),
			spanSpec{id: "r", name: "invoke_agent bot", dur: 4 * sec},
			spanSpec{id: "c", parent: "r", name: "chat", at: sec, dur: sec},
			spanSpec{
				id: "o", parent: "c", name: "openai.chat", at: sec + time.Millisecond, dur: sec,
				attrs: map[string]any{
					"gen_ai.input.messages":  `[{"role":"system","content":"be brief"},{"role":"user","content":"what is 2+2"}]`,
					"gen_ai.output.messages": `[{"role":"assistant","parts":[{"type":"text","content":"4"}]}]`,
				},
			},
			spanSpec{
				id: "l", parent: "r", name: "chat gpt-4o", at: 3 * sec, dur: sec,
				attrs: map[string]any{"gen_ai.output.messages": `[{"role":"assistant","content":"final answer"},{"role":"tool","content":"tool output"}]`},
			}),
		// The first leaf with input messages gives the input, though it has no text.
		traceSeed(sc, "first-input", at(0),
			spanSpec{id: "r", name: "invoke_agent bot", dur: 4 * sec},
			spanSpec{id: "a", parent: "r", name: "chat", at: sec, dur: sec},
			spanSpec{
				id: "b", parent: "r", name: "chat gpt-4o", at: 2 * sec, dur: sec,
				attrs: map[string]any{"gen_ai.input.messages": `[{"role":"user","content":""}]`},
			},
			spanSpec{
				id: "c", parent: "r", name: "chat gpt-4o", at: 3 * sec, dur: sec,
				attrs: map[string]any{
					"gen_ai.input.messages":  `[{"role":"user","content":"not read"}]`,
					"gen_ai.output.messages": `[{"role":"assistant","content":"done"}]`,
				},
			}),
		traceSeed(sc, "crewai", at(12),
			spanSpec{
				id: "r", name: "Crew_research.workflow", dur: sec,
				attrs: map[string]any{
					"crewai.crew.tasks_output": "research tasks", "crewai.crew.result": "report",
					"traceloop.entity.input": "not read",
				},
			}),
		traceSeed(sc, "none", at(13),
			spanSpec{id: "r", name: "invoke_agent bot", dur: sec}),
		// OpenClaw's model call is an LLM leaf: its model is listed and its usage counted.
		traceSeed(sc, "openclaw", at(0).Add(10*sec),
			spanSpec{id: "r", name: "invoke_agent bot", dur: 2 * sec},
			spanSpec{
				id: "m", parent: "r", name: "openclaw.model.call", at: sec, dur: sec,
				attrs: with(usage(7, 3), "gen_ai.request.model", "claw-1"),
			}),
		// A tool span fails by its attributes too, not only its status.
		traceSeed(sc, "attr-failed", at(0).Add(15*sec),
			spanSpec{id: "r", name: "invoke_agent bot", dur: 2 * sec},
			spanSpec{id: "a", parent: "r", name: "execute_tool flaky", at: sec, dur: sec, status: "Ok", attrs: map[string]any{"gen_ai.tool.status": "FAILED"}},
			spanSpec{id: "b", parent: "r", name: "execute_tool broken", at: sec, dur: sec, attrs: map[string]any{"error.type": "Timeout"}},
			spanSpec{id: "c", parent: "r", name: "execute_tool fine", at: sec, dur: sec, status: "Ok"}),
		// A value over the cap reads as empty, so the leaf's input isn't read in its place.
		traceSeed(sc, "large-io", at(0).Add(30*sec),
			spanSpec{
				id: "r", name: "invoke_agent bot", dur: 2 * sec,
				attrs: map[string]any{
					"traceloop.entity.input":  strings.Repeat("i", store.MaxIOValueBytes+1),
					"traceloop.entity.output": strings.Repeat("o", store.MaxIOValueBytes),
				},
			},
			spanSpec{
				id: "c", parent: "r", name: "chat gpt-4o", at: sec, dur: sec,
				attrs: map[string]any{"gen_ai.input.messages": `[{"role":"user","content":"not read"}]`},
			}),
		manySpans(sc, "many-spans", at(14)),
		// A model off an LLM leaf isn't listed; a tool failed in any of its spans is.
		traceSeed(sc, "names", at(0).Add(20*sec),
			spanSpec{id: "r", name: "invoke_agent bot", dur: 3 * sec, attrs: map[string]any{"gen_ai.request.model": "agent-model"}},
			spanSpec{id: "a", parent: "r", name: "chat gpt-4o", at: sec, dur: sec, attrs: map[string]any{"gen_ai.response.model": "gpt-4o"}},
			spanSpec{id: "b", parent: "r", name: "openai.chat", at: sec, dur: sec, attrs: map[string]any{"gen_ai.request.model": "claude-3-haiku"}},
			spanSpec{id: "c", parent: "r", name: "chat", at: sec, dur: sec, attrs: map[string]any{"gen_ai.response.model": "gpt-4o"}},
			spanSpec{id: "s", parent: "r", name: "execute_tool search", at: sec, dur: sec, status: "Ok"},
			spanSpec{id: "t", parent: "r", name: "execute_tool search", at: 2 * sec, dur: sec, status: "Error"},
			spanSpec{id: "w", parent: "r", name: "get_weather.tool", at: 2 * sec, dur: sec, status: "Ok"},
			spanSpec{id: "x", parent: "r", name: "execute_tool", at: 2 * sec, dur: sec, attrs: map[string]any{"gen_ai.tool.name": "lookup_order"}},
			spanSpec{
				id: "g", parent: "r", name: "initialize.mcp", at: sec, dur: sec,
				attrs: map[string]any{"traceloop.entity.output": `{"serverInfo":{"name":"github-mcp-server"}}`},
			},
			spanSpec{
				id: "d", parent: "r", name: "initialize.mcp", at: sec, dur: sec,
				attrs: map[string]any{"traceloop.entity.output": `{"serverInfo":{"title":"Docs"}}`},
			}),
		manyNames(sc, "many-names", at(0).Add(40*sec)),
		failedLast(sc, "failed-last", at(0).Add(50*sec)),
	}
	want := map[string]overview{
		"status-code": {errorCount: 1},
		"http-status": {errorCount: 1},
		"error-type":  {errorCount: 1},
		"child-error": {tools: []string{"search"}, failedTools: []string{"search"}},
		"names": {
			models: []string{"claude-3-haiku", "gpt-4o"}, tools: []string{"get_weather", "lookup_order", "search"},
			failedTools: []string{"search"}, mcpServers: []string{"Docs", "github-mcp-server"},
		},
		"many-names": {
			models: numbered("m-", store.MaxTraceNames), tools: numbered("tool-", store.MaxTraceNames),
			failedTools: numbered("tool-", store.MaxTraceNames), mcpServers: numbered("srv-", store.MaxTraceNames),
		},
		"failed-last": {
			tools: append(numbered("tool-", store.MaxTraceNames-1), "zz-failed"), failedTools: []string{"zz-failed"},
		},
		"strands":     {tokens: tokens(300, 200), conversation: "conv-root"},
		"root-tokens": {tokens: tokens(40, 2)},
		"conv-child":  {conversation: "conv-child"},
		"conv-leaf":   {conversation: "conv-leaf"},
		"root-io":     {input: `{"inputs":"hi there","metadata":{"user":"u1"}}`, output: "hello back"},
		"child-io":    {input: `"question"`, output: "plain answer"},
		"leaf-io":     {input: "what is 2+2", output: "final answer"},
		"agent-root-io": {
			input: "can I get a refund?", output: "yes, it has started", tools: []string{"lookup"},
		},
		"agent-root-failed": {errorCount: 1, input: "can I get a refund?", tools: []string{"lookup"}},
		"agent-root-large":  {},
		"first-input":       {output: "done"},
		"crewai":            {input: "research tasks", output: "report"},
		"none":              {},
		"openclaw":          {models: []string{"claw-1"}, tokens: tokens(7, 3)},
		"attr-failed":       {tools: []string{"broken", "fine", "flaky"}, failedTools: []string{"broken", "flaky"}},
		"large-io":          {output: strings.Repeat("o", store.MaxIOValueBytes)},
		"many-spans":        {},
	}
	return seeds, want
}

// manySpans is a trace past the span count whose LLM leaves are read for input and output.
func manySpans(sc store.Scope, traceID string, start time.Time) Seed {
	specs := []spanSpec{{id: "r", name: "invoke_agent bot", dur: time.Minute}}
	for i := range store.MaxIOSpanCount - 1 {
		specs = append(specs, spanSpec{id: fmt.Sprint("s", i), parent: "r", name: "step.task", at: time.Second, dur: time.Second})
	}
	specs = append(specs, spanSpec{
		id: "c", parent: "r", name: "chat gpt-4o", at: 2 * time.Second, dur: time.Second,
		attrs: map[string]any{"gen_ai.input.messages": `[{"role":"user","content":"unread"}]`},
	})
	return traceSeed(sc, traceID, start, specs...)
}

// manyNames is a trace with two more models, failed tools and MCP servers
// than a list holds, started in reverse name order.
func manyNames(sc store.Scope, traceID string, start time.Time) Seed {
	specs := []spanSpec{{id: "r", name: "invoke_agent bot", dur: time.Minute}}
	for i := store.MaxTraceNames + 1; i >= 0; i-- {
		at := time.Duration(store.MaxTraceNames+2-i) * time.Second
		specs = append(specs,
			spanSpec{
				id: fmt.Sprint("m", i), parent: "r", name: "chat", at: at, dur: time.Second,
				attrs: map[string]any{"gen_ai.response.model": fmt.Sprintf("m-%02d", i)},
			},
			spanSpec{id: fmt.Sprint("t", i), parent: "r", name: fmt.Sprintf("execute_tool tool-%02d", i), at: at, dur: time.Second, status: "Error"},
			spanSpec{
				id: fmt.Sprint("s", i), parent: "r", name: "initialize.mcp", at: at, dur: time.Second,
				attrs: map[string]any{"traceloop.entity.output": fmt.Sprintf(`{"serverInfo":{"name":"srv-%02d"}}`, i)},
			})
	}
	return traceSeed(sc, traceID, start, specs...)
}

// failedLast is a trace with more tools than a list holds, whose only failed
// tool sorts last; the tools list keeps it.
func failedLast(sc store.Scope, traceID string, start time.Time) Seed {
	specs := []spanSpec{{id: "r", name: "invoke_agent bot", dur: time.Minute}}
	for i := range store.MaxTraceNames + 1 {
		specs = append(specs, spanSpec{
			id: fmt.Sprint("t", i), parent: "r", name: fmt.Sprintf("execute_tool tool-%02d", i),
			at: time.Second, dur: time.Second, status: "Ok",
		})
	}
	specs = append(specs, spanSpec{id: "z", parent: "r", name: "execute_tool zz-failed", at: 2 * time.Second, dur: time.Second, status: "Error"})
	return traceSeed(sc, traceID, start, specs...)
}

// numbered is prefix followed by 00 up to n-1.
func numbered(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s%02d", prefix, i)
	}
	return out
}

// testOverview lists each trace's status, tokens, conversation, input,
// output and names, and checks that the filters agree with what the list shows.
func testOverview(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	orgA := scopeFor("org-a")
	seeds, want := overviewTraces(orgA)
	// Another org's trace with a colliding ID has its own overview.
	orgB := scopeFor("org-b")
	seeds = append(seeds, traceSeed(orgB, "none", windowStart.Add(13*time.Minute),
		spanSpec{
			id: "r", name: "invoke_agent bot", dur: time.Second, status: "Error",
			attrs: with(usage(1, 1), "session.id", "conv-b", "traceloop.entity.input", "b"),
		}))
	s := newStore(t, seeds)

	list := func(f store.TraceFilters) []store.Trace {
		t.Helper()
		page, err := s.QueryTraces(ctx, orgA, store.TraceQuery{
			StartTime: windowStart, EndTime: windowEnd, Limit: 100, SortOrder: "asc", Filters: f,
		})
		if err != nil {
			t.Fatalf("QueryTraces(%+v): %v", f, err)
		}
		return page.Traces
	}

	listed := list(store.TraceFilters{})
	if len(listed) != len(want) {
		t.Fatalf("listed %d traces, want %d", len(listed), len(want))
	}
	seen := map[string]bool{}
	for _, tr := range listed {
		w, ok := want[tr.TraceID]
		if !ok || seen[tr.TraceID] {
			t.Fatalf("listed %s unexpectedly or twice", tr.TraceID)
		}
		seen[tr.TraceID] = true
		if tr.Status == nil {
			t.Fatalf("%s: no status", tr.TraceID)
		}
		if tr.Status.ErrorCount != w.errorCount {
			t.Errorf("%s: status = %+v, want errorCount %d", tr.TraceID, tr.Status, w.errorCount)
		}
		if !equalTokens(tr.Tokens, w.tokens) {
			t.Errorf("%s: tokens = %+v, want %+v", tr.TraceID, tr.Tokens, w.tokens)
		}
		if tr.ConversationID != w.conversation {
			t.Errorf("%s: conversation = %q, want %q", tr.TraceID, tr.ConversationID, w.conversation)
		}
		if tr.Input != w.input || tr.Output != w.output {
			t.Errorf("%s: input, output = %q, %q; want %q, %q", tr.TraceID, tr.Input, tr.Output, w.input, w.output)
		}
		if !slices.Equal(tr.Models, w.models) || !slices.Equal(tr.Tools, w.tools) ||
			!slices.Equal(tr.FailedTools, w.failedTools) || !slices.Equal(tr.MCPServers, w.mcpServers) {
			t.Errorf("%s: models, tools, failed tools, MCP servers = %q, %q, %q, %q; want %q, %q, %q, %q", tr.TraceID,
				tr.Models, tr.Tools, tr.FailedTools, tr.MCPServers, w.models, w.tools, w.failedTools, w.mcpServers)
		}
	}

	// The filters keep exactly the traces whose overview matches them.
	where := func(keep func(store.Trace) bool) []string {
		var out []string
		for _, tr := range listed {
			if keep(tr) {
				out = append(out, tr.TraceID)
			}
		}
		return out
	}
	for name, tc := range map[string]struct {
		f    store.TraceFilters
		want []string
	}{
		"status error": {store.TraceFilters{Status: "error"}, where(func(tr store.Trace) bool { return tr.Status.ErrorCount > 0 })},
		"status ok":    {store.TraceFilters{Status: "ok"}, where(func(tr store.Trace) bool { return tr.Status.ErrorCount == 0 })},
		"min tokens 0": {store.TraceFilters{MinTokens: i64(0)}, where(func(tr store.Trace) bool { return tr.Tokens != nil })},
		"missing conversation": {
			store.TraceFilters{MissingConversationID: true}, where(func(tr store.Trace) bool { return tr.ConversationID == "" }),
		},
		"tool error": {store.TraceFilters{ToolError: true}, where(func(tr store.Trace) bool { return len(tr.FailedTools) > 0 })},
	} {
		if got := ids(&store.TracePage{Traces: list(tc.f)}); !slices.Equal(got, tc.want) {
			t.Errorf("%s: traces = %v, want %v", name, got, tc.want)
		}
	}
	for _, tr := range listed {
		if tr.Tokens != nil {
			if got := ids(&store.TracePage{Traces: list(store.TraceFilters{MinTokens: i64(tr.Tokens.TotalTokens)})}); !slices.Contains(got, tr.TraceID) {
				t.Errorf("%s: minTokens=%d leaves it out", tr.TraceID, tr.Tokens.TotalTokens)
			}
			if got := ids(&store.TracePage{Traces: list(store.TraceFilters{MinTokens: i64(tr.Tokens.TotalTokens + 1)})}); slices.Contains(got, tr.TraceID) {
				t.Errorf("%s: minTokens=%d keeps it", tr.TraceID, tr.Tokens.TotalTokens+1)
			}
		}
		if tr.ConversationID != "" {
			if got := ids(&store.TracePage{Traces: list(store.TraceFilters{ConversationID: tr.ConversationID})}); !slices.Contains(got, tr.TraceID) {
				t.Errorf("%s: conversationId=%s leaves it out", tr.TraceID, tr.ConversationID)
			}
		}
		// Each listed name finds its trace.
		var named []store.TraceFilters
		for _, m := range tr.Models {
			named = append(named, store.TraceFilters{Model: m})
		}
		for _, tool := range tr.Tools {
			named = append(named, store.TraceFilters{Tool: tool})
		}
		for _, tool := range tr.FailedTools {
			named = append(named, store.TraceFilters{Tool: tool, ToolError: true})
		}
		for _, server := range tr.MCPServers {
			named = append(named, store.TraceFilters{MCPServer: server})
		}
		for _, f := range named {
			if got := ids(&store.TracePage{Traces: list(f)}); !slices.Contains(got, tr.TraceID) {
				t.Errorf("%s: %+v leaves it out", tr.TraceID, f)
			}
		}
	}

	// A later page has its overview too.
	page, err := s.QueryTraces(ctx, orgA, store.TraceQuery{StartTime: windowStart, EndTime: windowEnd, Limit: 1, SortOrder: "desc"})
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.QueryTraces(ctx, orgA, store.TraceQuery{
		StartTime: windowStart, EndTime: windowEnd, Limit: 1, SortOrder: "desc", Cursor: page.NextCursor,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Traces) != 1 || next.Traces[0].TraceID != "none" || next.Traces[0].Status == nil ||
		next.Traces[0].Status.ErrorCount != 0 || next.Traces[0].ConversationID != "" {
		t.Errorf("second page = %+v, want org-a's trace none with its own overview", next.Traces)
	}
}

func equalTokens(a, b *store.TokenUsage) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
