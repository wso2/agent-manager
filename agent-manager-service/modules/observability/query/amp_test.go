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
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// amp is the ampAttributes of a span named name with attrs and status code.
func amp(name, code string, attrs map[string]any) *AmpAttributes {
	d := store.SpanDetails{SpanName: name, Attributes: attrs}
	if code != "" {
		d.Status = &store.SpanStatus{Code: code}
	}
	return ampAttributes(d)
}

// checkAmp fails t when got isn't want, showing both as JSON.
func checkAmp(t *testing.T, got, want *AmpAttributes) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Errorf("ampAttributes =\n %s\nwant\n %s", g, w)
	}
}

func ok() *SpanStatus { return &SpanStatus{} }

// A span's kind is read from its attributes first, then from its name as the span list reads it.
func TestSemanticKind(t *testing.T) {
	for _, tc := range []struct {
		name, span string
		attrs      map[string]any
		want       string
	}{
		{"no attributes: the name", "openai.chat", nil, store.KindLLM},
		{"no attributes: the list's name rule", "execute_tool lookup", nil, store.KindTool},
		{"traceloop kind", "anything", map[string]any{"traceloop.span.kind": "retriever"}, store.KindRetriever},
		{"traceloop workflow", "anything", map[string]any{"traceloop.span.kind": "workflow"}, store.KindChain},
		{"traceloop kind beats the name", "openai.chat", map[string]any{"traceloop.span.kind": "tool"}, store.KindTool},
		{"crewai task", "x", map[string]any{"traceloop.span.kind": "Task", "crewai.task.name": "T"}, kindCrewAITask},
		{"embedding before llm", "x", map[string]any{"llm.request.type": "embedding", "gen_ai.prompt.0.content": "d"}, store.KindEmbedding},
		{"embedding dimension", "x", map[string]any{"gen_ai.embedding.dimension": "1536"}, store.KindEmbedding},
		{"llm operation", "x", map[string]any{"gen_ai.operation.name": "text_completion"}, store.KindLLM},
		{"llm prompt", "x", map[string]any{"gen_ai.prompt.0.role": "user"}, store.KindLLM},
		{"llm finish reasons", "x", map[string]any{"gen_ai.response.finish_reasons": "[]"}, store.KindLLM},
		{"tool operation", "x", map[string]any{"gen_ai.operation.name": "execute_tool"}, store.KindTool},
		{"crewai tool", "x", map[string]any{"tool_name": "t"}, store.KindTool},
		{"agent operation", "x", map[string]any{"gen_ai.operation.name": "invoke_agent"}, store.KindAgent},
		{"agent name", "x", map[string]any{"gen_ai.agent.name": "bot"}, store.KindAgent},
		{"empty agent name", "x", map[string]any{"gen_ai.agent.name": ""}, store.KindUnknown},
		{"vector db", "x", map[string]any{"db.system.name": "qdrant"}, store.KindRetriever},
		{"db query", "x", map[string]any{"db.query.text": "q"}, store.KindRetriever},
		{"db search", "x", map[string]any{"db.operation": "search"}, store.KindRetriever},
		{"rerank model", "x", map[string]any{"gen_ai.request.model": "rerank-english-v3.0"}, store.KindRerank},
		{"task name suffix", "tools_condition.task", map[string]any{"other": "1"}, store.KindChain},
		{"workflow name", "x", map[string]any{"workflow.name": "w"}, store.KindChain},
		{"matching no rule: the name", "invoke_agent Bot", map[string]any{"other": "1"}, store.KindAgent},
		{"unknown", "something", map[string]any{"other": "1"}, store.KindUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := amp(tc.span, "", tc.attrs).Kind; got != tc.want {
				t.Errorf("kind = %q, want %q", got, tc.want)
			}
		})
	}
}

// A span fails by its error type, tool status or HTTP status, else its status code.
func TestSpanStatus(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		attrs      map[string]any
		want       SpanStatus
	}{
		{
			"error type", "Ok",
			map[string]any{"error.type": "TimeoutError", "http.status_code": "500"},
			SpanStatus{Error: true, ErrorType: "TimeoutError"},
		},
		{"tool status", "", map[string]any{"gen_ai.tool.status": "FAILED"}, SpanStatus{Error: true, ErrorType: "ToolExecutionError"}},
		{"http status", "", map[string]any{"http.status_code": "503"}, SpanStatus{Error: true, ErrorType: "503"}},
		{"http status number", "", map[string]any{"http.status_code": 404}, SpanStatus{Error: true, ErrorType: "404"}},
		{"http ok", "", map[string]any{"http.status_code": "200"}, SpanStatus{}},
		{"status code", "Error", nil, SpanStatus{Error: true}},
		{"no error", "Unset", map[string]any{"gen_ai.tool.status": "success"}, SpanStatus{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := amp("x", tc.code, tc.attrs).Status; *got != tc.want {
				t.Errorf("status = %+v, want %+v", *got, tc.want)
			}
		})
	}
	d := store.SpanDetails{SpanName: "x", Status: &store.SpanStatus{Code: "Error", Message: "boom"}}
	if got := ampAttributes(d).Status; got.Message != "boom" {
		t.Errorf("status message = %q, want boom", got.Message)
	}
}

// An LLM span in Traceloop's indexed attributes: messages and tool calls in
// index order, nameless and roleless entries left out.
func TestLLMSpanIndexedAttributes(t *testing.T) {
	got := amp("openai.chat", "Ok", map[string]any{
		"llm.request.type": "chat", "gen_ai.system": "OpenAI",
		"gen_ai.request.model": "gpt-4o", "gen_ai.response.model": "gpt-4o-2024-08-06",
		"gen_ai.request.temperature": "0.2",
		"gen_ai.usage.prompt_tokens": "100", "gen_ai.usage.completion_tokens": "20",
		"gen_ai.usage.cache_read_input_tokens": "50",
		"gen_ai.prompt.0.role":                 "system", "gen_ai.prompt.0.content": "Be helpful",
		"gen_ai.prompt.1.role": "user", "gen_ai.prompt.1.content": "hi",
		"gen_ai.prompt.3.role": "assistant", "gen_ai.prompt.3.content": `""`,
		"gen_ai.prompt.3.tool_calls.1.name": "b", "gen_ai.prompt.3.tool_calls.1.id": "c2",
		"gen_ai.prompt.3.tool_calls.0.name": "a", "gen_ai.prompt.3.tool_calls.0.arguments": `{"x":1}`,
		"gen_ai.prompt.3.tool_calls.2.id": "nameless",
		"gen_ai.prompt.4.content":         "roleless",
		"gen_ai.completion.0.role":        "assistant", "gen_ai.completion.0.content": "hello",
		"llm.request.functions.1.name": "b", "llm.request.functions.0.name": "a",
		"llm.request.functions.0.description": "does a", "llm.request.functions.0.parameters": "{}",
		"llm.request.functions.2.description": "nameless",
	})
	temp := 0.2
	checkAmp(t, got, &AmpAttributes{
		Kind: store.KindLLM,
		Input: []PromptMessage{
			{Role: "system", Content: "Be helpful"},
			{Role: "user", Content: "hi"},
			{Role: "assistant", ToolCalls: []ToolCall{{Name: "a", Arguments: `{"x":1}`}, {ID: "c2", Name: "b"}}},
		},
		Output: []PromptMessage{{Role: "assistant", Content: "hello"}},
		Status: ok(),
		Data: LLMData{
			Tools: []ToolDefinition{{Name: "a", Description: "does a", Parameters: "{}"}, {Name: "b"}},
			Model: "gpt-4o-2024-08-06", Vendor: "OpenAI", Temperature: &temp,
			TokenUsage: &LLMTokenUsage{InputTokens: 100, OutputTokens: 20, CacheReadInputTokens: 50, TotalTokens: 120},
		},
	})
}

// An LLM span in OTel GenAI JSON: parts, tool calls and tool replies, JSON
// held in a string, and the system instructions put first.
func TestLLMSpanOTelMessages(t *testing.T) {
	input, _ := json.Marshal([]map[string]any{
		{"role": "user", "parts": []any{map[string]any{"type": "text", "content": "weather?"}}},
		{"role": "assistant", "parts": []any{
			map[string]any{"type": "tool_call", "id": "t1", "name": "weather", "arguments": map[string]any{"city": "Paris"}},
			map[string]any{"type": "tool_call", "id": "t2"},
		}},
		{"role": "tool", "parts": []any{
			map[string]any{"type": "tool_call_response", "result": "sunny"},
			map[string]any{"type": "tool_call_response", "response": "warm"},
		}},
	})
	nested, _ := json.Marshal(string(input))
	got := amp("chat gpt-4o", "", map[string]any{
		"gen_ai.operation.name": "chat", "gen_ai.provider.name": "openai", "gen_ai.request.model": "gpt-4o",
		"gen_ai.system_instructions": `[{"type":"text","content":"Be brief"},{"type":"text","content":"Be kind"}]`,
		"gen_ai.input.messages":      string(nested),
		"gen_ai.output.messages":     `{"role":"assistant","content":"Sunny","toolCalls":[{"id":"z","name":"n","arguments":{"k":1}}]}`,
		"gen_ai.input.tools":         `[{"name":"weather","parameters":{"type":"object"}},{"description":"nameless"}]`,
		"gen_ai.usage.input_tokens":  "30", "gen_ai.usage.output_tokens": "5",
	})
	checkAmp(t, got, &AmpAttributes{
		Kind: store.KindLLM,
		Input: []PromptMessage{
			{Role: "system", Content: "Be brief\nBe kind"},
			{Role: "user", Content: "weather?"},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "t1", Name: "weather", Arguments: `{"city":"Paris"}`}}},
			{Role: "tool", Content: "sunny\nwarm"},
		},
		Output: []PromptMessage{{Role: "assistant", Content: "Sunny", ToolCalls: []ToolCall{{ID: "z", Name: "n", Arguments: `{"k":1}`}}}},
		Status: ok(),
		Data: LLMData{
			Tools: []ToolDefinition{{Name: "weather", Parameters: `{"type":"object"}`}},
			Model: "gpt-4o", Vendor: "openai",
			TokenUsage: &LLMTokenUsage{InputTokens: 30, OutputTokens: 5, TotalTokens: 35},
		},
	})
}

// The system prompt isn't added when the messages carry one, and an LLM span
// without messages sends no input or output.
func TestLLMSpanSystemPrompt(t *testing.T) {
	got := amp("x", "", map[string]any{
		"gen_ai.operation.name":      "chat",
		"gen_ai.system_instructions": "ignored",
		"gen_ai.input.messages":      `[{"role":" System ","content":"own"}]`,
	})
	if in := got.Input.([]PromptMessage); len(in) != 1 || in[0].Content != "own" {
		t.Errorf("input = %+v, want only the span's own system message", in)
	}
	got = amp("x", "", map[string]any{"gen_ai.operation.name": "chat", "system_prompt": "plain"})
	if in := got.Input.([]PromptMessage); !reflect.DeepEqual(in, []PromptMessage{{Role: "system", Content: "plain"}}) {
		t.Errorf("input = %+v, want the system_prompt attribute", in)
	}
	if got.Output != nil {
		t.Errorf("output = %#v, want none", got.Output)
	}
	got = amp("x", "", map[string]any{"gen_ai.operation.name": "chat"})
	if got.Input != nil || got.Output != nil {
		t.Errorf("input, output = %#v, %#v, want none", got.Input, got.Output)
	}
}

// A tool span's input and output are always strings, empty when absent, as
// the evaluation library reads them.
func TestToolSpan(t *testing.T) {
	for _, tc := range []struct {
		name  string
		attrs map[string]any
		want  *AmpAttributes
	}{
		{"traceloop", map[string]any{
			"traceloop.span.kind": "tool", "traceloop.entity.name": "get_weather", "gen_ai.tool.name": "other",
			"traceloop.entity.input": `{"inputs":{"city":"Paris"},"tags":[]}`, "traceloop.entity.output": "sunny",
		}, &AmpAttributes{Kind: store.KindTool, Input: `{"city":"Paris"}`, Output: "sunny", Status: ok(), Data: ToolData{Name: "get_weather"}}},
		{"otel", map[string]any{
			"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "calc",
			"gen_ai.tool.call.arguments": `{"a":1}`, "gen_ai.tool.call.result": "2",
		}, &AmpAttributes{Kind: store.KindTool, Input: `{"a":1}`, Output: "2", Status: ok(), Data: ToolData{Name: "calc"}}},
		{"messages last", map[string]any{
			"gen_ai.tool.name": "m", "gen_ai.input.messages": "in", "gen_ai.output.messages": "out", "tool.output": "first",
		}, &AmpAttributes{Kind: store.KindTool, Input: "in", Output: "first", Status: ok(), Data: ToolData{Name: "m"}}},
		{"empty entity input", map[string]any{
			"traceloop.span.kind": "tool", "traceloop.entity.input": "", "tool.input": "ti",
		}, &AmpAttributes{Kind: store.KindTool, Input: "ti", Output: "", Status: ok(), Data: ToolData{}}},
		{
			"no input",
			map[string]any{"tool_name": "legacy"},
			&AmpAttributes{Kind: store.KindTool, Input: "", Output: "", Status: ok(), Data: ToolData{Name: "legacy"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkAmp(t, amp("x.tool", "", tc.attrs), tc.want)
		})
	}
}

// An agent span reads its messages, else its entity input and output.
func TestAgentSpan(t *testing.T) {
	got := amp("invoke_agent Bot", "", map[string]any{
		"gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": "Bot",
		"gen_ai.input.messages":     `[{"role":"user","content":"hi"}]`,
		"gen_ai.output.messages":    `[{"role":"assistant","content":"yo"}]`,
		"traceloop.entity.input":    "ignored",
		"gen_ai.agent.tools":        `["search","calc"]`,
		"gen_ai.request.model":      "gpt-4o",
		"gen_ai.system":             "strands-agents",
		"gen_ai.conversation.id":    "conv-1",
		"gen_ai.usage.input_tokens": "7", "gen_ai.usage.output_tokens": "3",
	})
	checkAmp(t, got, &AmpAttributes{
		Kind:   store.KindAgent,
		Input:  []PromptMessage{{Role: "user", Content: "hi"}},
		Output: []PromptMessage{{Role: "assistant", Content: "yo"}},
		Status: ok(),
		Data: AgentData{
			Name: "Bot", Tools: []ToolDefinition{{Name: "search"}, {Name: "calc"}}, Model: "gpt-4o",
			Framework: "strands-agents", ConversationID: "conv-1",
			TokenUsage: &LLMTokenUsage{InputTokens: 7, OutputTokens: 3, TotalTokens: 10},
		},
	})
	got = amp("x.agent", "", map[string]any{
		"traceloop.span.kind": "agent", "traceloop.entity.input": `{"inputs":"q"}`, "traceloop.entity.output": "a",
		"gen_ai.agent.tools":   `[{"name":"s","description":"d"}]`,
		"gen_ai.prompt.0.role": "system", "gen_ai.prompt.0.content": "sys",
	})
	checkAmp(t, got, &AmpAttributes{
		Kind: store.KindAgent, Input: `{"inputs":"q"}`, Output: "a", Status: ok(),
		Data: AgentData{Tools: []ToolDefinition{{Name: "s", Description: "d"}}, SystemPrompt: "sys"},
	})
	if tools := amp("x", "", map[string]any{"gen_ai.agent.name": "A", "gen_ai.agent.tools": "not json"}).Data.(AgentData).Tools; !reflect.DeepEqual(tools, []ToolDefinition{{Name: "not json"}}) {
		t.Errorf("tools = %+v, want the value as one tool's name", tools)
	}
}

// CrewAI's agent, task and chain spans.
func TestCrewAISpans(t *testing.T) {
	got := amp("Researcher.agent", "", map[string]any{
		"gen_ai.agent.name": "x", "gen_ai.system": "crewai",
		"crewai.agent.role": "  Researcher ", "crewai.agent.goal": "find", "crewai.agent.backstory": "curious",
		"crewai.agent.tools": `[{"name":"search"}]`, "crewai.agent.max_iter": "25",
		"crewai.crew.token_usage":  "total_tokens=57 prompt_tokens=46 cached_prompt_tokens=3 completion_tokens=11 successful_requests=10",
		"crewai.crew.tasks_output": "tasks", "crewai.crew.result": "result",
	})
	checkAmp(t, got, &AmpAttributes{
		Kind: store.KindAgent, Input: "tasks", Output: "result", Status: ok(),
		Data: AgentData{
			Name: "Researcher", Tools: []ToolDefinition{{Name: "search"}}, Framework: "crewai",
			SystemPrompt: "role: >\n  Researcher\ngoal: >\n  find\nbackstory: >\n  curious", MaxIter: 25,
			TokenUsage: &LLMTokenUsage{InputTokens: 46, OutputTokens: 11, CacheReadInputTokens: 3, TotalTokens: 57},
		},
	})
	got = amp("crewai.workflow", "", map[string]any{"traceloop.span.kind": "agent", "crewai.crew.name": "Trip", "crewai.crew.result": "r"})
	checkAmp(t, got, &AmpAttributes{
		Kind: store.KindAgent, Output: "r", Status: ok(), Data: AgentData{Name: "Trip", Framework: "crewai"},
	})
	got = amp("t.task", "", map[string]any{
		"traceloop.span.kind": "task", "crewai.task.name": "T", "crewai.task.description": "D",
		"crewai.task.tools": `["a"]`, "traceloop.entity.input": "ignored", "traceloop.entity.output": "o",
	})
	checkAmp(t, got, &AmpAttributes{
		Kind: kindCrewAITask, Output: "o", Status: ok(),
		Data: CrewAITaskData{Name: "T", Description: "D", Tools: []ToolDefinition{{Name: "a"}}},
	})
	got = amp("x.task", "", map[string]any{"traceloop.span.kind": "task", "gen_ai.provider.name": "CrewAI", "crewai.crew.tasks_output": "t"})
	checkAmp(t, got, &AmpAttributes{Kind: store.KindChain, Input: "t", Status: ok()})
}

// A chain span reads its entity input and output as the trace list reads a root's.
func TestChainSpan(t *testing.T) {
	got := amp("LangGraph.workflow", "", map[string]any{
		"traceloop.span.kind":     "workflow",
		"traceloop.entity.input":  `{"inputs":"hi","metadata":{"a":1}}`,
		"traceloop.entity.output": `{"outputs":{"messages":[{"kwargs":{"content":"first"}},{"kwargs":{"content":"last"}}]}}`,
	})
	checkAmp(t, got, &AmpAttributes{Kind: store.KindChain, Input: `{"inputs":"hi","metadata":{"a":1}}`, Output: "last", Status: ok()})
	got = amp("x.task", "", map[string]any{"traceloop.entity.output": `{"outputs":{"messages":["not an object"]}}`})
	checkAmp(t, got, &AmpAttributes{Kind: store.KindChain, Status: ok()})
}

func TestEmbeddingAndRetrieverSpans(t *testing.T) {
	got := amp("openai.embeddings", "", map[string]any{
		"llm.request.type": "embedding", "gen_ai.prompt.2.content": "doc c", "gen_ai.prompt.0.content": "doc a",
		"gen_ai.prompt.1.role": "user", "gen_ai.request.model": "text-embedding-3-small", "gen_ai.provider.name": "openai",
		"gen_ai.usage.input_tokens": "12",
	})
	checkAmp(t, got, &AmpAttributes{
		Kind: store.KindEmbedding, Input: []string{"doc a", "doc c"}, Status: ok(),
		Data: EmbeddingData{
			Model: "text-embedding-3-small", Vendor: "openai",
			TokenUsage: &LLMTokenUsage{InputTokens: 12, TotalTokens: 12},
		},
	})
	got = amp("chroma.query", "", map[string]any{
		"db.system.name": "chroma", "db.system": "other", "db.collection.name": "docs", "db.vector.query.top_k": "5",
	})
	checkAmp(t, got, &AmpAttributes{
		Kind: store.KindRetriever, Status: ok(), Data: RetrieverData{VectorDB: "chroma", Collection: "docs", TopK: 5},
	})
}

// Typed attribute values, as the memory store holds them, give what their
// strings, as the span table holds them, give.
func TestTypedAndStringAttributesAgree(t *testing.T) {
	typed := map[string]any{
		"llm.request.type": "chat", "gen_ai.request.temperature": 0.7, "gen_ai.usage.input_tokens": 10,
		"gen_ai.usage.output_tokens": int64(4), "http.status_code": 502, "gen_ai.prompt.0.role": "user",
	}
	strs := map[string]any{}
	for k, v := range typed {
		strs[k] = fmt.Sprint(v)
	}
	checkAmp(t, amp("x", "", typed), amp("x", "", strs))
}

// A span's indexed attributes cost what the span holds, whatever index they name.
func TestHugeIndicesCostNothing(t *testing.T) {
	attrs := map[string]any{
		"llm.request.type":                        "chat",
		"gen_ai.prompt.10000000.role":             "user",
		"gen_ai.prompt.10000000.content":          "last",
		"gen_ai.prompt.0.role":                    "user",
		"gen_ai.prompt.0.tool_calls.9999999.name": "t",
		"gen_ai.completion.99999999.role":         "assistant",
		"llm.request.functions.99999999.name":     "f",
		"gen_ai.prompt.-1.role":                   "user",
		"gen_ai.prompt.99999999999999999999.role": "user",
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := amp("x", "", attrs)
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Errorf("reading the span allocated %d bytes, want under 1 MiB", n)
	}
	want := []PromptMessage{{Role: "user", ToolCalls: []ToolCall{{Name: "t"}}}, {Role: "user", Content: "last"}}
	if !reflect.DeepEqual(got.Input, want) {
		t.Errorf("input = %+v, want %+v", got.Input, want)
	}
	if tools := got.Data.(LLMData).Tools; len(tools) != 1 || tools[0].Name != "f" {
		t.Errorf("tools = %+v, want f", tools)
	}
}

// A number that isn't finite or doesn't fit is left out, so the span still encodes.
func TestBadNumbersAreLeftOut(t *testing.T) {
	huge := "99999999999999999999"
	got := amp("x", "", map[string]any{"db.system": "chroma", "db.vector.query.top_k": huge})
	if topK := got.Data.(RetrieverData).TopK; topK != 0 {
		t.Errorf("topK %s = %d, want none", huge, topK)
	}
	got = amp("x", "", map[string]any{
		"llm.request.type": "chat", "gen_ai.usage.input_tokens": "5", "gen_ai.usage.cache_read_input_tokens": huge,
	})
	if u := got.Data.(LLMData).TokenUsage; u == nil || u.CacheReadInputTokens != 0 {
		t.Errorf("token usage = %+v, want no cache read tokens", u)
	}
	for _, v := range []string{"NaN", "+Inf", "-Inf", "warm"} {
		got := amp("openai.chat", "", map[string]any{"llm.request.type": "chat", "gen_ai.request.temperature": v})
		if temp := got.Data.(LLMData).Temperature; temp != nil {
			t.Errorf("temperature %q = %v, want none", v, *temp)
		}
		if _, err := json.Marshal(got); err != nil {
			t.Errorf("temperature %q: %v", v, err)
		}
	}
	if _, ok := floatValue(fmt.Sprint(math.Inf(1))); ok {
		t.Error("floatValue(+Inf) is a number")
	}
}

// The span route and the export send each span's full ampAttributes.
func TestSpanRoutesSendAmpAttributes(t *testing.T) {
	traces := memory.New()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	traces.Add(botScope, store.Trace{TraceID: "t", StartTime: at}, store.SpanDetails{
		SpanID: "s", SpanName: "execute_tool lookup", StartTime: at,
		Status:     &store.SpanStatus{Code: "Ok"},
		Attributes: map[string]any{"gen_ai.tool.name": "lookup", "gen_ai.tool.status": "error", "gen_ai.tool.call.arguments": `{"q":1}`},
	})
	h := handlers{traces: traces, log: slog.New(slog.DiscardHandler)}
	want := `{"kind":"tool","input":"{\"q\":1}","output":"","status":{"error":true,"errorType":"ToolExecutionError"},"data":{"name":"lookup"}}`

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetPathValue("traceId", "t")
	req.SetPathValue("spanId", "s")
	r := httptest.NewRecorder()
	h.getSpan(r, req.WithContext(context.WithValue(req.Context(), scopeKey{}, botScope)))
	var span struct{ AmpAttributes json.RawMessage }
	if err := json.Unmarshal(r.Body.Bytes(), &span); r.Code != http.StatusOK || err != nil {
		t.Fatalf("getSpan = %d %s", r.Code, r.Body.String())
	}
	if string(span.AmpAttributes) != want {
		t.Errorf("span ampAttributes = %s, want %s", span.AmpAttributes, want)
	}

	w := serve(h.exportTraces, botScope, "/?"+testWindow)
	var export struct {
		Traces []struct {
			Spans []struct{ AmpAttributes json.RawMessage }
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &export); w.Code != http.StatusOK || err != nil || len(export.Traces) != 1 {
		t.Fatalf("exportTraces = %d %s", w.Code, w.Body.String())
	}
	if got := string(export.Traces[0].Spans[0].AmpAttributes); got != want {
		t.Errorf("exported ampAttributes = %s, want %s", got, want)
	}
}
