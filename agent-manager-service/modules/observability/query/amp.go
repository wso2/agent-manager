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
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// A span's ampAttributes are read from its attributes as the observer read
// them, with every value read as a string, as the span table stores it.

// kindCrewAITask is a CrewAI task span's kind; only its attributes tell it.
const kindCrewAITask = "crewaitask"

const (
	attrTraceloopKind = "traceloop.span.kind"
	attrOperation     = "gen_ai.operation.name"
	attrAgentName     = "gen_ai.agent.name"
	attrRequestModel  = "gen_ai.request.model"
	crewAIFramework   = "crewai"
)

// vectorDBs are the db.system values of vector databases.
var vectorDBs = []string{"pinecone", "weaviate", "qdrant", "milvus", "chroma", "chromadb", "pgvector"}

var leadingInt = regexp.MustCompile(store.LeadingIntPattern)

// ampAttributes are a span's kind, the kind's input, output and data, and its status.
func ampAttributes(d store.SpanDetails) *AmpAttributes {
	a := store.StringAttrs(d.Attributes)
	amp := &AmpAttributes{Kind: semanticKind(d.SpanName, a)}
	if d.Attributes != nil {
		switch amp.Kind {
		case store.KindLLM:
			setLLM(amp, a)
		case store.KindTool:
			setTool(amp, a)
		case store.KindEmbedding:
			setEmbedding(amp, a)
		case store.KindRetriever:
			amp.Data = retrieverData(a)
		case store.KindAgent:
			if a.IsCrewAI() {
				setCrewAIAgent(amp, a)
			} else {
				setAgent(amp, a)
			}
		case kindCrewAITask:
			setCrewAITask(amp, a)
		case store.KindChain:
			setChain(amp, a)
		}
	}
	amp.Status = spanStatus(a, d.Status)
	return amp
}

// semanticKind is a span's kind by its attributes, else by its name.
func semanticKind(name string, a store.Attrs) string {
	if len(a) == 0 {
		return spanKind(name)
	}
	if isCrewAITask(a) {
		return kindCrewAITask
	}
	switch k := a[attrTraceloopKind]; k {
	case store.KindLLM, store.KindEmbedding, store.KindTool, store.KindRetriever, store.KindRerank, store.KindAgent:
		return k
	case "task", "workflow":
		return store.KindChain
	}
	switch {
	case isEmbedding(a):
		return store.KindEmbedding
	case isLLM(a):
		return store.KindLLM
	case isTool(a):
		return store.KindTool
	case isAgent(a):
		return store.KindAgent
	case isRetriever(a):
		return store.KindRetriever
	case isRerank(a):
		return store.KindRerank
	case isTask(a, name):
		return store.KindChain
	}
	return spanKind(name)
}

func isLLM(a store.Attrs) bool {
	switch a[attrOperation] {
	case "chat", "completion", "text_completion":
		return true
	}
	if hasKeyPrefix(a, "gen_ai.prompt.") {
		return true
	}
	if _, ok := a["gen_ai.response.finish_reasons"]; ok {
		return true
	}
	if t, ok := a["llm.request.type"]; ok {
		return t != "embedding"
	}
	return false
}

func isEmbedding(a store.Attrs) bool {
	switch a[attrOperation] {
	case "embedding", "embeddings":
		return true
	}
	if _, ok := a["gen_ai.embedding.dimension"]; ok {
		return true
	}
	return a["llm.request.type"] == "embedding"
}

func isTool(a store.Attrs) bool {
	if a[attrOperation] == "execute_tool" {
		return true
	}
	_, ok := first(a, store.AttrToolName, "function.name", "tool.name", "tool_name", "llm.tool_calls")
	return ok
}

func isAgent(a store.Attrs) bool {
	switch a[attrOperation] {
	case "invoke_agent", "create_agent":
		return true
	}
	return a[attrAgentName] != ""
}

func isRetriever(a store.Attrs) bool {
	if hasKeyPrefix(a, "db.query.") ||
		slices.Contains(vectorDBs, a["db.system.name"]) || slices.Contains(vectorDBs, a["db.system"]) {
		return true
	}
	for _, k := range []string{"db.operation.name", "db.operation"} {
		switch a[k] {
		case "query", "search", "retrieve":
			return true
		}
	}
	return false
}

func isRerank(a store.Attrs) bool {
	switch a[attrOperation] {
	case "rerank", "reranking":
		return true
	}
	if _, ok := a["rerank.model"]; ok {
		return true
	}
	model := a[attrRequestModel]
	return strings.Contains(model, "rerank-english") || strings.Contains(model, "rerank-multilingual")
}

func isCrewAITask(a store.Attrs) bool {
	return strings.EqualFold(a[attrTraceloopKind], "task") && hasKeyPrefix(a, "crewai.task")
}

// isTask reports a task or workflow span: by its Traceloop kind, its name's last segment, or a workflow name.
func isTask(a store.Attrs, name string) bool {
	parts := strings.Split(name, ".")
	for _, v := range []string{a[attrTraceloopKind], parts[len(parts)-1]} {
		switch strings.ToLower(v) {
		case "task", "workflow":
			return true
		}
	}
	_, ok := a["workflow.name"]
	return ok
}

// spanStatus is a span's error state: by its error, tool or HTTP status attribute, else its status code.
func spanStatus(a store.Attrs, s *store.SpanStatus) *SpanStatus {
	st := &SpanStatus{}
	var code string
	if s != nil {
		code, st.Message = s.Code, s.Message
	}
	if t, ok := a[store.AttrErrorType]; ok {
		st.Error, st.ErrorType = true, t
	} else if slices.Contains(store.ErrorStatuses, strings.ToLower(a[store.AttrToolStatus])) {
		st.Error, st.ErrorType = true, "ToolExecutionError"
	} else if v, err := strconv.ParseFloat(a[store.AttrHTTPStatus], 64); err == nil && v >= 400 {
		st.Error, st.ErrorType = true, strconv.FormatFloat(math.Trunc(v), 'f', -1, 64)
	} else {
		st.Error = slices.Contains(store.ErrorStatuses, strings.ToLower(code))
	}
	return st
}

func setLLM(amp *AmpAttributes, a store.Attrs) {
	amp.Input, amp.Output = messagesOrNil(promptMessages(a)), messagesOrNil(completionMessages(a))
	data := LLMData{Tools: toolDefinitions(a), Model: a.Model(), Vendor: vendor(a), TokenUsage: tokenUsage(a)}
	if t, ok := floatValue(a["gen_ai.request.temperature"]); ok {
		data.Temperature = &t
	}
	amp.Data = data
}

// setTool sets a tool span's name, input and output; the input and output are strings, empty when absent.
func setTool(amp *AmpAttributes, a store.Attrs) {
	name, _ := first(a, "traceloop.entity.name", "tool.name", "tool_name", "function.name", store.AttrToolName)
	amp.Input, amp.Output = toolInput(a), toolOutput(a)
	amp.Data = ToolData{Name: name}
}

// toolInput is a tool call's arguments: the inputs of its entity input, else the first argument attribute.
func toolInput(a store.Attrs) string {
	if v := a[store.AttrEntityInput]; v != "" {
		var m map[string]any
		if json.Unmarshal([]byte(v), &m) == nil {
			if inputs, ok := m["inputs"]; ok {
				if b, err := json.Marshal(inputs); err == nil {
					return string(b)
				}
			}
		}
		return v
	}
	if v, ok := first(a, "tool.input", "tool.arguments", "function.arguments", "gen_ai.tool.arguments",
		"gen_ai.tool.call.arguments"); ok {
		return v
	}
	return a[store.AttrInputMessages]
}

// toolOutput is a tool call's result, from the first result attribute.
func toolOutput(a store.Attrs) string {
	if v, ok := first(a, store.AttrEntityOutput, "tool.output", "tool.result", "function.result",
		"gen_ai.tool.output", "gen_ai.tool.call.result"); ok {
		return v
	}
	return a[store.AttrOutputMessages]
}

func setEmbedding(amp *AmpAttributes, a store.Attrs) {
	if docs := embeddingDocuments(a); len(docs) > 0 {
		amp.Input = docs
	}
	amp.Data = EmbeddingData{Model: a.Model(), Vendor: vendor(a), TokenUsage: tokenUsage(a)}
}

func retrieverData(a store.Attrs) RetrieverData {
	d := RetrieverData{VectorDB: a["db.system.name"], Collection: a["db.collection.name"]}
	if d.VectorDB == "" {
		d.VectorDB = a["db.system"]
	}
	d.TopK, _ = intValue(a["db.vector.query.top_k"])
	return d
}

// setAgent reads an agent span's messages, else its entity input and output.
func setAgent(amp *AmpAttributes, a store.Attrs) {
	if _, ok := a[store.AttrInputMessages]; ok {
		amp.Input = messagesOrNil(promptMessages(a))
	}
	if _, ok := a[store.AttrOutputMessages]; ok {
		amp.Output = messagesOrNil(completionMessages(a))
	}
	if v, ok := a[store.AttrEntityInput]; ok && amp.Input == nil {
		amp.Input = v
	}
	if v, ok := a[store.AttrEntityOutput]; ok && amp.Output == nil {
		amp.Output = v
	}
	amp.Data = AgentData{
		Name: a[attrAgentName], Tools: parseTools(a["gen_ai.agent.tools"]), Model: a[attrRequestModel],
		Framework: vendor(a), SystemPrompt: systemPrompt(a), TokenUsage: tokenUsage(a),
		ConversationID: a["gen_ai.conversation.id"],
	}
}

func setCrewAIAgent(amp *AmpAttributes, a store.Attrs) {
	amp.Input, amp.Output = crewAIIO(a)
	data := AgentData{
		Framework: crewAIFramework, Tools: parseTools(a["crewai.agent.tools"]), SystemPrompt: crewAISystemPrompt(a),
		TokenUsage: crewAITokenUsage(a["crewai.crew.token_usage"]),
	}
	if role, ok := a["crewai.agent.role"]; ok {
		data.Name = strings.TrimSpace(role)
	} else {
		data.Name = a["crewai.crew.name"]
	}
	data.MaxIter, _ = intValue(a["crewai.agent.max_iter"])
	amp.Data = data
}

func setCrewAITask(amp *AmpAttributes, a store.Attrs) {
	if v, ok := a[store.AttrEntityOutput]; ok {
		amp.Output = v
	}
	amp.Data = CrewAITaskData{
		Name: a["crewai.task.name"], Description: a["crewai.task.description"], Tools: parseTools(a["crewai.task.tools"]),
	}
}

// setChain reads a chain span's input and output as the trace list reads a root's.
func setChain(amp *AmpAttributes, a store.Attrs) {
	if a.IsCrewAI() {
		amp.Input, amp.Output = crewAIIO(a)
		return
	}
	if v, ok := a[store.AttrEntityInput]; ok {
		amp.Input = store.EntityInput(v)
	}
	if v, ok := a[store.AttrEntityOutput]; ok {
		if out := store.EntityOutput(v); out != nil {
			amp.Output = *out
		}
	}
}

// crewAIIO is a CrewAI span's tasks output and result, each nil when absent.
func crewAIIO(a store.Attrs) (input, output any) {
	if v, ok := a[store.AttrCrewTasksOutput]; ok {
		input = v
	}
	if v, ok := a[store.AttrCrewResult]; ok {
		output = v
	}
	return input, output
}

// crewAISystemPrompt is a CrewAI agent's role, goal and backstory.
func crewAISystemPrompt(a store.Attrs) string {
	var b strings.Builder
	for _, f := range []struct{ label, key string }{
		{"role", "crewai.agent.role"}, {"goal", "crewai.agent.goal"}, {"backstory", "crewai.agent.backstory"},
	} {
		if v := strings.TrimSpace(a[f.key]); v != "" {
			b.WriteString(f.label + ": >\n  " + v + "\n")
		}
	}
	return strings.TrimSpace(b.String())
}

// crewAITokenUsage reads CrewAI's "total_tokens=… prompt_tokens=… …"; nil when it counts none.
func crewAITokenUsage(v string) *LLMTokenUsage {
	u := &LLMTokenUsage{}
	for _, pair := range strings.Fields(v) {
		key, value, ok := strings.Cut(pair, "=")
		n, isInt := intValue(value)
		if !ok || !isInt {
			continue
		}
		switch key {
		case "total_tokens":
			u.TotalTokens = n
		case "prompt_tokens":
			u.InputTokens = n
		case "completion_tokens":
			u.OutputTokens = n
		case "cached_prompt_tokens":
			u.CacheReadInputTokens = n
		}
	}
	if u.TotalTokens <= 0 && u.InputTokens <= 0 && u.OutputTokens <= 0 {
		return nil
	}
	return u
}

// tokenUsage is a span's token usage, as the trace list counts it; nil when it reports none.
func tokenUsage(a store.Attrs) *LLMTokenUsage {
	in, out := a.Usage()
	if in <= 0 && out <= 0 {
		return nil
	}
	u := &LLMTokenUsage{InputTokens: in, OutputTokens: out, TotalTokens: in + out}
	if n, _ := intValue(a["gen_ai.usage.cache_read_input_tokens"]); n > 0 {
		u.CacheReadInputTokens = n
	}
	return u
}

// vendor is a GenAI span's vendor: gen_ai.system, else gen_ai.provider.name.
func vendor(a store.Attrs) string {
	if v := a[store.AttrGenAISystem]; v != "" {
		return v
	}
	return a[store.AttrGenAIProvider]
}

// first is the value of the first key present.
func first(a store.Attrs, keys ...string) (string, bool) {
	for _, k := range keys {
		if v, ok := a[k]; ok {
			return v, true
		}
	}
	return "", false
}

func hasKeyPrefix(a store.Attrs, prefix string) bool {
	for k := range a {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// intValue is the integer v starts with.
func intValue(v string) (int64, bool) {
	m := leadingInt.FindStringSubmatch(v)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	return n, err == nil
}

// floatValue is v as a finite number.
func floatValue(v string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}
