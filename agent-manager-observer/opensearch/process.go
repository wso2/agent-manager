// Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package opensearch

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ParseSpans converts OpenSearch response to Span structs
func ParseSpans(response *SearchResponse) []Span {
	spans := make([]Span, 0, len(response.Hits.Hits))
	seen := make(map[string]struct{}, len(response.Hits.Hits))

	for _, hit := range response.Hits.Hits {
		span := parseSpan(hit.Source)

		// Retry writes can duplicate the same span document. De-duplicate by
		// traceId + spanId while preserving first-seen order.
		if span.TraceID != "" && span.SpanID != "" {
			key := span.TraceID + ":" + span.SpanID
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
		}

		spans = append(spans, span)
	}

	return spans
}

// parseSpan extracts span information from a source document
func parseSpan(source map[string]interface{}) Span {
	span := Span{}

	// Try standard OTEL fields first
	if traceID, ok := source["traceId"].(string); ok {
		span.TraceID = traceID
	}
	if spanID, ok := source["spanId"].(string); ok {
		span.SpanID = spanID
	}
	if parentSpanID, ok := source["parentSpanId"].(string); ok {
		span.ParentSpanID = parentSpanID
	}
	if name, ok := source["name"].(string); ok {
		span.Name = name
	}
	if kind, ok := source["kind"].(string); ok {
		span.Kind = kind
	}

	// Extract component UID from resource
	if resource, ok := source["resource"].(map[string]interface{}); ok {
		if componentUid, ok := resource["openchoreo.dev/component-uid"].(string); ok {
			span.Service = componentUid
		}

		// Store the complete resource object
		span.Resource = resource
	}

	// Parse timestamps
	if startTime, ok := source["startTime"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, startTime); err == nil {
			span.StartTime = t
		}
	}
	if endTime, ok := source["endTime"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, endTime); err == nil {
			span.EndTime = t
		}
	}

	// Parse duration - try durationInNanos field first
	if duration, ok := source["durationInNanos"].(float64); ok {
		span.DurationInNanos = int64(duration)
	} else if !span.StartTime.IsZero() && !span.EndTime.IsZero() {
		// Fallback: calculate duration from timestamps if durationInNanos not present
		span.DurationInNanos = span.EndTime.Sub(span.StartTime).Nanoseconds()
	}

	// Parse status
	if status, ok := source["status"].(map[string]interface{}); ok {
		if code, ok := status["code"].(string); ok {
			span.Status = code
		} else if code, ok := status["code"].(float64); ok {
			span.Status = fmt.Sprintf("%d", int(code))
		}
		if message, ok := status["message"].(string); ok {
			span.StatusMessage = message
		}
	}

	// Parse attributes
	if attributes, ok := source["attributes"].(map[string]interface{}); ok {
		span.Attributes = attributes
	}

	// Determine and add the semantic span type to AmpAttributes
	spanType := DetermineSpanType(span)

	ampAttrs := &AmpAttributes{
		Kind: string(spanType),
	}

	// Populate span-type-specific attributes
	if span.Attributes != nil {
		switch spanType {
		case SpanTypeLLM:
			populateLLMAttributes(ampAttrs, span.Attributes)
		case SpanTypeTool:
			populateToolAttributes(ampAttrs, span.Attributes, span.Status)
		case SpanTypeEmbedding:
			populateEmbeddingAttributes(ampAttrs, span.Attributes)
		case SpanTypeRetriever:
			populateRetrieverAttributes(ampAttrs, span.Attributes)
		case SpanTypeAgent:
			// Check if this is a CrewAI workflow span and delegate to CrewAI processor
			if IsCrewAISpan(span.Attributes) {
				PopulateCrewAIAgentAttributes(ampAttrs, span.Attributes)
			} else {
				populateAgentAttributes(ampAttrs, span.Attributes)
			}
		case SpanTypeCrewAITask:
			populateCrewAITaskAttributes(ampAttrs, span.Attributes)
		case SpanTypeChain:
			populateChainAttributes(ampAttrs, span.Attributes)
		}

	}

	// Extract error status for all span types
	ampAttrs.Status = extractSpanStatus(span.Attributes, span.Status, span.StatusMessage)
	span.AmpAttributes = ampAttrs

	return span
}

// populateLLMAttributes extracts and populates LLM-specific attributes
func populateLLMAttributes(ampAttrs *AmpAttributes, attrs map[string]interface{}) {
	// Set common Input/Output fields
	ampAttrs.Input = ExtractPromptMessages(attrs)
	ampAttrs.Output = ExtractCompletionMessages(attrs)

	// Set LLM-specific data
	llmData := LLMData{
		Tools: ExtractToolDefinitions(attrs),
	}

	// Extract model information
	if responseModel, ok := attrs["gen_ai.response.model"].(string); ok {
		llmData.Model = responseModel
	} else if requestModel, ok := attrs["gen_ai.request.model"].(string); ok {
		llmData.Model = requestModel
	}

	// Extract vendor — gen_ai.system (legacy) or gen_ai.provider.name
	// (current OTel GenAI semconv; Traceloop 0.60+ emits this one).
	llmData.Vendor = extractVendor(attrs)

	// Extract temperature
	if tempRaw, ok := attrs["gen_ai.request.temperature"]; ok {
		if temp, tempOk := extractFloatValue(tempRaw); tempOk {
			llmData.Temperature = &temp
		}
	}

	// Extract token usage
	llmData.TokenUsage = extractTokenUsageFromAttributes(attrs)

	ampAttrs.Data = llmData
}

// populateToolAttributes extracts and populates tool-specific attributes
func populateToolAttributes(ampAttrs *AmpAttributes, attrs map[string]interface{}, spanStatus string) {
	name, toolInput, toolOutput, _ := ExtractToolExecutionDetails(attrs, spanStatus)

	// Set common Input/Output fields
	ampAttrs.Input = toolInput
	ampAttrs.Output = toolOutput

	// Set tool-specific data
	toolData := ToolData{
		Name: name,
	}

	ampAttrs.Data = toolData
}

// populateEmbeddingAttributes extracts and populates embedding-specific attributes
func populateEmbeddingAttributes(ampAttrs *AmpAttributes, attrs map[string]interface{}) {
	// Set common Input field (documents to embed)
	ampAttrs.Input = ExtractEmbeddingDocuments(attrs)

	// Set embedding-specific data
	embeddingData := EmbeddingData{}

	// Extract model information
	if responseModel, ok := attrs["gen_ai.response.model"].(string); ok {
		embeddingData.Model = responseModel
	} else if requestModel, ok := attrs["gen_ai.request.model"].(string); ok {
		embeddingData.Model = requestModel
	}

	// Extract vendor — see populateLLMAttributes for the fallback rationale.
	embeddingData.Vendor = extractVendor(attrs)

	// Extract token usage
	embeddingData.TokenUsage = extractTokenUsageFromAttributes(attrs)

	ampAttrs.Data = embeddingData
}

// populateRetrieverAttributes extracts and populates retriever/vector DB-specific attributes
func populateRetrieverAttributes(ampAttrs *AmpAttributes, attrs map[string]interface{}) {
	retrieverData := RetrieverData{}

	// Extract vector DB system — prefer the current OTel DB-semconv key
	// (db.system.name), fall back to the legacy db.system.
	if dbSystem, ok := attrs["db.system.name"].(string); ok && dbSystem != "" {
		retrieverData.VectorDB = dbSystem
	} else if dbSystem, ok := attrs["db.system"].(string); ok {
		retrieverData.VectorDB = dbSystem
	}

	// Extract collection / index name (OTel DB semconv)
	if collection, ok := attrs["db.collection.name"].(string); ok {
		retrieverData.Collection = collection
	}

	// Extract top_k parameter — accept int, float64, or string forms.
	if topKRaw, ok := attrs["db.vector.query.top_k"]; ok {
		if topK, topKOk := extractIntValue(topKRaw); topKOk {
			retrieverData.TopK = topK
		}
	}

	ampAttrs.Data = retrieverData
}

// populateAgentAttributes extracts and populates agent-specific attributes
func populateAgentAttributes(ampAttrs *AmpAttributes, attrs map[string]interface{}) {
	// OTel-native agent spans (e.g. Microsoft Agent Framework "invoke_agent")
	// carry gen_ai.input.messages / gen_ai.output.messages. Flatten them through
	// the same parts-aware extractors the LLM path uses, so agent-level
	// evaluators and the detail view receive structured messages instead of the
	// raw parts[] JSON string.
	if _, ok := attrs["gen_ai.input.messages"].(string); ok {
		if msgs := ExtractPromptMessages(attrs); len(msgs) > 0 {
			ampAttrs.Input = msgs
		}
	}
	if _, ok := attrs["gen_ai.output.messages"].(string); ok {
		if msgs := ExtractCompletionMessages(attrs); len(msgs) > 0 {
			ampAttrs.Output = msgs
		}
	}

	// For standard agent spans, use traceloop.entity attributes
	// Otel attributes take precedence
	if ampAttrs.Input == nil {
		if input, ok := attrs["traceloop.entity.input"].(string); ok {
			ampAttrs.Input = input
		}
	}
	if ampAttrs.Output == nil {
		if output, ok := attrs["traceloop.entity.output"].(string); ok {
			ampAttrs.Output = output
		}
	}
	// Set agent-specific data
	agentData := AgentData{}

	// Extract agent name from gen_ai.agent.name
	if name, ok := attrs["gen_ai.agent.name"].(string); ok {
		agentData.Name = name
	}

	// Extract agent tools from gen_ai.agent.tools
	agentData.Tools = extractAgentTools(attrs)

	// Extract model from gen_ai.request.model
	if model, ok := attrs["gen_ai.request.model"].(string); ok {
		agentData.Model = model
	}

	// Extract framework — see populateLLMAttributes for fallback rationale.
	agentData.Framework = extractVendor(attrs)

	// Extract conversation ID if present
	if convID, ok := attrs["gen_ai.conversation.id"].(string); ok {
		agentData.ConversationID = convID
	}

	// Extract system prompt
	agentData.SystemPrompt = extractAgentSystemPrompt(attrs)

	// Extract token usage
	agentData.TokenUsage = extractTokenUsageFromAttributes(attrs)

	ampAttrs.Data = agentData
}

// populateChainAttributes extracts and populates chain/task/workflow-specific attributes
func populateChainAttributes(ampAttrs *AmpAttributes, attrs map[string]interface{}) {
	// Check if this is a CrewAI chain/task span and delegate to CrewAI processor
	if IsCrewAISpan(attrs) {
		// Extract input and output using CrewAI extraction
		ampAttrs.Input, ampAttrs.Output = ExtractCrewAISpanInputOutput(attrs)
		return
	}

	// For standard chain/task spans, extract from traceloop.entity attributes
	ampAttrs.Input, ampAttrs.Output = extractSpanInputOutput(attrs)
}

// populateCrewAITaskAttributes extracts and populates CrewAI task-specific attributes
func populateCrewAITaskAttributes(ampAttrs *AmpAttributes, attrs map[string]interface{}) {
	// No input for CrewAI tasks
	ampAttrs.Input = nil

	// Extract output from traceloop.entity.output
	if output, ok := attrs["traceloop.entity.output"].(string); ok {
		ampAttrs.Output = output
	}

	// Set CrewAI task-specific data
	taskData := CrewAITaskData{}

	// Extract task name from crewai.task.name
	if name, ok := attrs["crewai.task.name"].(string); ok {
		taskData.Name = name
	}

	// Extract task description from crewai.task.description
	if description, ok := attrs["crewai.task.description"].(string); ok {
		taskData.Description = description
	}

	// Extract task tools from crewai.task.tools
	if toolsJSON, ok := attrs["crewai.task.tools"].(string); ok && toolsJSON != "" {
		taskData.Tools = parseToolsJSON(toolsJSON)
	}

	ampAttrs.Data = taskData
}

// parseToolsJSON is a common method to parse tools from JSON string
// Supports two formats:
// 1. Array of strings: ["tool1", "tool2"] -> creates ToolDefinition with just name
// 2. Array of tool objects: [{"name": "tool1", "description": "...", "parameters": "..."}]
// Returns array of ToolDefinition objects
func parseToolsJSON(toolsJSON string) []ToolDefinition {
	if toolsJSON == "" {
		return nil
	}

	// First, try to parse as array of ToolDefinition objects
	var toolDefs []ToolDefinition
	if err := json.Unmarshal([]byte(toolsJSON), &toolDefs); err == nil && len(toolDefs) > 0 {
		slog.Debug("parseToolsJSON: Successfully parsed as ToolDefinition array",
			"toolCount", len(toolDefs))
		return toolDefs
	}

	// If that fails, try to parse as array of strings
	var toolNames []string
	if err := json.Unmarshal([]byte(toolsJSON), &toolNames); err == nil {
		slog.Debug("parseToolsJSON: Successfully parsed as string array",
			"toolCount", len(toolNames))
		// Successfully parsed as string array, convert to ToolDefinition
		result := make([]ToolDefinition, len(toolNames))
		for i, name := range toolNames {
			result[i] = ToolDefinition{Name: name}
		}
		return result
	}

	// If both fail, return the raw string as a single ToolDefinition
	slog.Warn("parseToolsJSON: Failed to parse as JSON array, treating as raw string",
		"toolsJSON", toolsJSON)
	return []ToolDefinition{{Name: toolsJSON}}
}

// extractAgentTools extracts tool definitions from gen_ai.agent.tools attribute
// The attribute can contain:
// - JSON array of tool names: ["tool1", "tool2"]
// - JSON array of tool objects: [{"name": "tool1", "description": "...", "parameters": "..."}]
// Returns array of ToolDefinition objects
func extractAgentTools(attrs map[string]interface{}) []ToolDefinition {
	toolsJSON, ok := attrs["gen_ai.agent.tools"].(string)
	if !ok || toolsJSON == "" {
		return nil
	}

	return parseToolsJSON(toolsJSON)
}

// extractSystemPrompt extracts the system prompt for an agent
func extractAgentSystemPrompt(attrs map[string]interface{}) string {
	// Look for system prompt in various possible locations

	// First check gen_ai.system_instructions (OTEL format)
	// Can be a JSON array of instruction parts
	if systemInstructions, ok := attrs["gen_ai.system_instructions"].(string); ok && systemInstructions != "" {
		// Try to parse as JSON array first
		var instructions []map[string]interface{}
		if err := json.Unmarshal([]byte(systemInstructions), &instructions); err == nil {
			// Extract text content from parts
			var parts []string
			for _, instruction := range instructions {
				if partType, ok := instruction["type"].(string); ok && partType == "text" {
					if content, ok := instruction["content"].(string); ok && content != "" {
						parts = append(parts, content)
					}
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "\n")
			}
		}
		// If not JSON or parsing failed, return as-is
		return systemInstructions
	}

	// Check gen_ai.prompt.0.content with role=system (Traceloop format)
	if role, ok := attrs["gen_ai.prompt.0.role"].(string); ok && role == "system" {
		if content, ok := attrs["gen_ai.prompt.0.content"].(string); ok {
			return content
		}
	}

	// Check for a dedicated system_prompt attribute if it exists
	if systemPrompt, ok := attrs["system_prompt"].(string); ok {
		return systemPrompt
	}

	return ""
}

// extractSpanStatus determines the error status of a span. statusMessage is the
// developer-facing message from the span's OTel status (OpenChoreo 1.2.0+); it is
// carried through verbatim so the console can surface it (typically set on error).
func extractSpanStatus(attrs map[string]interface{}, spanStatus, statusMessage string) *SpanStatus {
	status := &SpanStatus{
		Error:   false,
		Message: statusMessage,
	}

	if attrs != nil {
		if errorType, ok := attrs["error.type"].(string); ok {
			status.Error = true
			status.ErrorType = errorType
			return status
		}

		if toolStatus, ok := attrs["gen_ai.tool.status"].(string); ok && isErrorStatus(toolStatus) {
			status.Error = true
			status.ErrorType = "ToolExecutionError"
			return status
		}

		if httpStatus, ok := attrs["http.status_code"].(float64); ok && int(httpStatus) >= 400 {
			status.Error = true
			status.ErrorType = fmt.Sprintf("%d", int(httpStatus))
			return status
		}
	}

	// Fallback to span status if no error attributes found
	if isErrorStatus(spanStatus) {
		status.Error = true
	}

	return status
}

// extractIntValue extracts an integer value from an interface{} that could be int, float64, or string
func extractIntValue(value interface{}) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case string:
		// Try to parse string as integer
		var parsed int
		if _, err := fmt.Sscanf(v, "%d", &parsed); err == nil {
			return parsed, true
		}
		return 0, false
	default:
		return 0, false
	}
}

// extractFloatValue extracts a float64 value from an interface{} that could be int, float64, or string
func extractFloatValue(value interface{}) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case string:
		// Try to parse string as float
		var parsed float64
		if _, err := fmt.Sscanf(v, "%f", &parsed); err == nil {
			return parsed, true
		}
		return 0, false
	default:
		return 0, false
	}
}

// extractVendor reads the GenAI vendor / provider name. The OTel GenAI semconv
// renamed gen_ai.system to gen_ai.provider.name in mid-2025; Traceloop 0.60+
// emits the new key, older instrumentation versions emit the legacy key.
// Prefer the legacy key so existing spans keep their vendor field populated,
// but fall back to the current key for newer instrumentation.
func extractVendor(attrs map[string]interface{}) string {
	if v, ok := attrs["gen_ai.system"].(string); ok && v != "" {
		return v
	}
	if v, ok := attrs["gen_ai.provider.name"].(string); ok {
		return v
	}
	return ""
}

// extractTokenUsageFromAttributes extracts token usage from span attributes
// Supports both standard gen_ai.usage.* and legacy prompt_tokens/completion_tokens attributes
// Handles int, float64, and string types for token values
func extractTokenUsageFromAttributes(attrs map[string]interface{}) *LLMTokenUsage {
	var inputTokensRaw, outputTokensRaw, cacheReadTokensRaw interface{}

	// Extract input tokens (gen_ai.usage.input_tokens or gen_ai.usage.prompt_tokens)
	if val, ok := attrs["gen_ai.usage.input_tokens"]; ok {
		inputTokensRaw = val
	} else if val, ok := attrs["gen_ai.usage.prompt_tokens"]; ok {
		inputTokensRaw = val
	}

	// Extract output tokens (gen_ai.usage.output_tokens or gen_ai.usage.completion_tokens)
	if val, ok := attrs["gen_ai.usage.output_tokens"]; ok {
		outputTokensRaw = val
	} else if val, ok := attrs["gen_ai.usage.completion_tokens"]; ok {
		outputTokensRaw = val
	}

	// Extract cache read tokens
	if val, ok := attrs["gen_ai.usage.cache_read_input_tokens"]; ok {
		cacheReadTokensRaw = val
	}

	// Convert all raw values to integers
	inputTokens, inputOk := extractIntValue(inputTokensRaw)
	outputTokens, outputOk := extractIntValue(outputTokensRaw)
	cacheReadTokens, cacheOk := extractIntValue(cacheReadTokensRaw)

	// Only return token usage if we found some tokens
	if (inputOk && inputTokens > 0) || (outputOk && outputTokens > 0) {
		tokenUsage := &LLMTokenUsage{
			InputTokens:  inputTokens,
			OutputTokens: outputTokens,
			TotalTokens:  inputTokens + outputTokens,
		}

		// Only include cache read tokens if successfully extracted
		if cacheOk && cacheReadTokens > 0 {
			tokenUsage.CacheReadInputTokens = cacheReadTokens
		}

		return tokenUsage
	}

	return nil
}

// ExtractTokenUsage aggregates token usage from GenAI spans in a trace
func ExtractTokenUsage(spans []Span) *TokenUsage {
	var inputTokens, outputTokens int

	// Count a span only when no ancestor reports usage. Frameworks report the same
	// tokens at several depths — Strands puts a turn's usage on its "chat" wrapper,
	// Traceloop repeats it on the "openai.chat" beneath, and Strands repeats the
	// turn total again on "invoke_agent" — so summing every reporting span trebles
	// the trace. Preferring the outermost report also keeps aggregates whose
	// children only partially report (streaming calls that carry no usage, or a
	// truncated span set) from being under-counted.
	reportsUsage := make(map[string]bool, len(spans))
	parentOf := make(map[string]string, len(spans))
	for i := range spans {
		if spans[i].Attributes != nil && extractTokenUsageFromAttributes(spans[i].Attributes) != nil {
			reportsUsage[spans[i].SpanID] = true
		}
		parentOf[spans[i].SpanID] = spans[i].ParentSpanID
	}

	// Walks up the parent chain; the seen set keeps malformed data (a parent cycle,
	// or a span parented to itself) from looping forever.
	hasReportingAncestor := func(id string) bool {
		seen := map[string]bool{id: true}
		for p := parentOf[id]; p != ""; p = parentOf[p] {
			if seen[p] {
				return false
			}
			seen[p] = true
			if reportsUsage[p] {
				return true
			}
		}
		return false
	}

	for _, span := range spans {
		// Check if this is a GenAI span by looking for gen_ai.* attributes
		if span.Attributes != nil {
			// Use the helper method to extract token usage from attributes
			if usage := extractTokenUsageFromAttributes(span.Attributes); usage != nil {
				if hasReportingAncestor(span.SpanID) {
					continue
				}
				inputTokens += usage.InputTokens
				outputTokens += usage.OutputTokens
			}
		}
	}

	// Only return token usage if we found some tokens
	if inputTokens > 0 || outputTokens > 0 {
		return &TokenUsage{
			InputTokens:  inputTokens,
			OutputTokens: outputTokens,
			TotalTokens:  inputTokens + outputTokens,
		}
	}

	return nil
}

// IsLLMLeafSpan reports whether a span name looks like a leaf LLM call.
// Matches the Traceloop ".chat" suffix (ChatOpenAI.chat, openai.chat,
// anthropic.chat, cohere.chat, etc.) and the OTel GenAI native "chat {model}"
// name (e.g. "chat gpt-4o-mini"), while avoiding chain / agent / tool spans
// whose names share the gen_ai surface.
func IsLLMLeafSpan(spanName string) bool {
	lower := strings.ToLower(strings.TrimSpace(spanName))
	return strings.HasSuffix(lower, ".chat") || lower == "chat" || strings.HasPrefix(lower, "chat ")
}

// conversationIDKeys name a span's conversation, in the order they're read.
// langsmith.trace.session_id is left out: it names a LangSmith project.
var conversationIDKeys = []string{
	"gen_ai.conversation.id",                           // OTel GenAI, Google ADK, Traceloop @conversation
	"session.id",                                       // OpenInference, Strands trace_attributes
	"langfuse.session.id",                              // Langfuse SDK
	"traceloop.association.properties.session_id",      // Traceloop associations, LangChain metadata
	"traceloop.association.properties.conversation_id", // LangChain metadata
	"traceloop.association.properties.thread_id",       // LangGraph thread via LangChain metadata
	"langsmith.metadata.session_id",                    // LangSmith threads
	"langsmith.metadata.thread_id",                     // LangSmith threads
}

// ExtractConversationID returns the first conversationIDKeys value on the
// span: a non-empty string, or a whole number such as an int thread_id.
// "" when absent.
func ExtractConversationID(span *Span) string {
	if span == nil {
		return ""
	}
	for _, key := range conversationIDKeys {
		switch v := span.Attributes[key].(type) {
		case string:
			if v != "" {
				return v
			}
		case float64:
			if v == math.Trunc(v) {
				return strconv.FormatFloat(v, 'f', -1, 64)
			}
		}
	}
	return ""
}

// ExtractModels returns the distinct LLMData.Model values across processed
// spans, in first-seen order. Nil when no span names a model.
func ExtractModels(spans []Span) []string {
	var models []string
	seen := make(map[string]struct{})
	for i := range spans {
		model := llmModel(&spans[i])
		if model == "" {
			continue
		}
		if _, dup := seen[model]; dup {
			continue
		}
		seen[model] = struct{}{}
		models = append(models, model)
	}
	return models
}

// llmModel returns the LLMData.Model of a processed span, or "".
func llmModel(span *Span) string {
	if span.AmpAttributes == nil {
		return ""
	}
	switch d := span.AmpAttributes.Data.(type) {
	case LLMData:
		return d.Model
	case *LLMData:
		if d != nil {
			return d.Model
		}
	}
	return ""
}

// ExtractInputPreviewFromLeaf returns a short preview of the user-facing
// input on a leaf LLM span. It prefers the first message with role "user"
// (since gen_ai.input.messages on a chat span typically carries the system
// prompt first followed by the user turn, and the system prompt is not a
// useful trace-list preview) and falls back to the first non-empty content
// when no user-role message is present.
//
// Used by the trace-list view to populate the Input column when neither
// the root span nor a child chain span carries it (OpenAI Agents SDK /
// pure-OTel agents). Returns nil when no usable content is present.
func ExtractInputPreviewFromLeaf(leaf *Span) interface{} {
	if leaf == nil || leaf.Attributes == nil {
		return nil
	}
	messagesJSON, ok := leaf.Attributes["gen_ai.input.messages"].(string)
	if !ok || messagesJSON == "" {
		return nil
	}
	messages := parseOTELMessages(messagesJSON)
	if len(messages) == 0 {
		return nil
	}
	for _, m := range messages {
		if roleEquals(m, "user") && m.Content != "" {
			return m.Content
		}
	}
	for _, m := range messages {
		if m.Content != "" {
			return m.Content
		}
	}
	return nil
}

// ExtractOutputPreviewFromLeaf returns a short preview of the assistant-
// facing output on a leaf LLM span. It prefers the last message with role
// "assistant" (since gen_ai.output.messages on an agent turn can include
// trailing tool-response messages, and the trace-list user wants the model's
// answer, not the tool's output) and falls back to the last non-empty
// content when no assistant-role message is present.
//
// Returns nil when no usable content is present.
func ExtractOutputPreviewFromLeaf(leaf *Span) interface{} {
	if leaf == nil || leaf.Attributes == nil {
		return nil
	}
	messagesJSON, ok := leaf.Attributes["gen_ai.output.messages"].(string)
	if !ok || messagesJSON == "" {
		return nil
	}
	messages := parseOTELMessages(messagesJSON)
	if len(messages) == 0 {
		return nil
	}
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if roleEquals(m, "assistant") && m.Content != "" {
			return m.Content
		}
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Content != "" {
			return messages[i].Content
		}
	}
	return nil
}

// ExtractTokenUsageFromEntityOutput extracts token usage from the traceloop.entity.output
// attribute of a root span. Token info is nested in the last AIMessage:
// outputs.messages[-1].kwargs.response_metadata.token_usage OR usage_metadata
func ExtractTokenUsageFromEntityOutput(rootSpan *Span) *TokenUsage {
	if rootSpan == nil || rootSpan.Attributes == nil {
		return nil
	}

	outputStr, ok := rootSpan.Attributes["traceloop.entity.output"].(string)
	if !ok || outputStr == "" {
		return nil
	}

	var outputMap map[string]interface{}
	if err := json.Unmarshal([]byte(outputStr), &outputMap); err != nil {
		return nil
	}

	// Navigate to outputs.messages
	outputs, ok := outputMap["outputs"].(map[string]interface{})
	if !ok {
		return nil
	}

	messages, ok := outputs["messages"].([]interface{})
	if !ok || len(messages) == 0 {
		return nil
	}

	// Get the last message (typically the AIMessage with token info)
	lastMsg, ok := messages[len(messages)-1].(map[string]interface{})
	if !ok {
		return nil
	}

	kwargs, ok := lastMsg["kwargs"].(map[string]interface{})
	if !ok {
		return nil
	}

	var inputTokens, outputTokens, totalTokens int
	found := false

	// Try response_metadata.token_usage first
	if respMeta, ok := kwargs["response_metadata"].(map[string]interface{}); ok {
		if tokenUsage, ok := respMeta["token_usage"].(map[string]interface{}); ok {
			if v, ok := extractIntValue(tokenUsage["prompt_tokens"]); ok {
				inputTokens = v
				found = true
			}
			if v, ok := extractIntValue(tokenUsage["completion_tokens"]); ok {
				outputTokens = v
				found = true
			}
			if v, ok := extractIntValue(tokenUsage["total_tokens"]); ok {
				totalTokens = v
			}
		}
	}

	// Fallback to usage_metadata
	if !found {
		if usageMeta, ok := kwargs["usage_metadata"].(map[string]interface{}); ok {
			if v, ok := extractIntValue(usageMeta["input_tokens"]); ok {
				inputTokens = v
				found = true
			}
			if v, ok := extractIntValue(usageMeta["output_tokens"]); ok {
				outputTokens = v
				found = true
			}
			if v, ok := extractIntValue(usageMeta["total_tokens"]); ok {
				totalTokens = v
			}
		}
	}

	if !found {
		return nil
	}

	if totalTokens == 0 {
		totalTokens = inputTokens + outputTokens
	}

	return &TokenUsage{
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
		TotalTokens:  totalTokens,
	}
}

// ExtractTraceStatus analyzes spans to determine trace status and error information
func ExtractTraceStatus(spans []Span) *TraceStatus {
	var errorCount int

	for _, span := range spans {
		// Use extractSpanStatus to check for errors
		spanStatus := extractSpanStatus(span.Attributes, span.Status, span.StatusMessage)
		if spanStatus.Error {
			errorCount++
		}
	}

	return &TraceStatus{
		ErrorCount: errorCount,
	}
}

// isErrorStatus checks if a status string indicates an error
func isErrorStatus(status string) bool {
	// Check for common error status values
	switch strings.ToLower(status) {
	case "error", "failed", "2":
		return true
	default:
		return false
	}
}

// extractSpanInputOutput extracts input and output from traceloop.entity.* attributes
// This is a generic method that works for any span with traceloop.entity.input and traceloop.entity.output
// Input path: traceloop.entity.input -> inputs (ensure it's JSON), also extracts metadata if present
// Output path: traceloop.entity.output -> outputs -> messages[-1] -> kwargs -> content
// Returns nil when attributes are not found
func extractSpanInputOutput(attrs map[string]interface{}) (input interface{}, output interface{}) {
	// Return nil if no attributes
	if attrs == nil {
		return nil, nil
	}

	// Extract input from traceloop.entity.input attribute
	// Path: input -> inputs (make sure it's JSON), also extract metadata
	if inputVal, ok := attrs["traceloop.entity.input"]; ok {
		if inputStr, ok := inputVal.(string); ok {
			// Try to parse as JSON
			var inputMap map[string]interface{}
			if err := json.Unmarshal([]byte(inputStr), &inputMap); err == nil {
				// Check if metadata exists
				metadata, hasMetadata := inputMap["metadata"]
				var nestedInputs string
				hasInputs := false
				if v, ok := inputMap["inputs"].(string); ok && v != "" {
					nestedInputs = v
					hasInputs = true
				} else if v, ok := inputMap["input_str"].(string); ok && v != "" {
					nestedInputs = v
					hasInputs = true
				}

				if hasMetadata && hasInputs {
					// Both inputs and metadata exist, create a combined structure
					combined := map[string]interface{}{
						"inputs":   nestedInputs,
						"metadata": metadata,
					}
					if combinedBytes, err := json.Marshal(combined); err == nil {
						input = string(combinedBytes)
					} else {
						slog.Warn("extractSpanInputOutput: Failed to marshal combined input/metadata",
							"error", err)
						input = inputStr // Fallback to original
					}
				} else if hasInputs {
					// Only inputs exist, convert to JSON string
					if nestedBytes, err := json.Marshal(nestedInputs); err == nil {
						input = string(nestedBytes)
					} else {
						slog.Warn("extractSpanInputOutput: Failed to marshal nested inputs",
							"error", err)
						input = inputStr // Fallback to original
					}
				} else {
					// No "inputs" field, return the whole JSON
					input = inputStr
				}
			} else {
				slog.Debug("extractSpanInputOutput: Input is not valid JSON, using as-is",
					"inputLength", len(inputStr))
				// Not valid JSON, return as-is
				input = inputStr
			}
		}
	}

	// Extract output from traceloop.entity.output attribute
	// Path: output -> outputs -> messages[-1] -> kwargs -> content
	if outputVal, ok := attrs["traceloop.entity.output"]; ok {
		if outputStr, ok := outputVal.(string); ok {
			// Try to parse as JSON
			var outputMap map[string]interface{}
			if err := json.Unmarshal([]byte(outputStr), &outputMap); err == nil {
				// Navigate to outputs field
				if outputs, ok := outputMap["outputs"]; ok {
					// Try to navigate to messages[-1] -> kwargs -> content
					if outputsMap, ok := outputs.(map[string]interface{}); ok {
						if messages, ok := outputsMap["messages"].([]interface{}); ok && len(messages) > 0 {
							// Get the last message
							lastMessage := messages[len(messages)-1]
							if lastMessageMap, ok := lastMessage.(map[string]interface{}); ok {
								if kwargs, ok := lastMessageMap["kwargs"].(map[string]interface{}); ok {
									if content, ok := kwargs["content"].(string); ok {
										output = content
									} else {
										// content is not a string, try to marshal it
										if contentBytes, err := json.Marshal(kwargs["content"]); err == nil {
											output = string(contentBytes)
										} else {
											slog.Warn("extractSpanInputOutput: Failed to marshal output content",
												"error", err)
										}
									}
								} else {
									// No kwargs, return the whole last message as JSON
									if msgBytes, err := json.Marshal(lastMessage); err == nil {
										output = string(msgBytes)
									} else {
										slog.Warn("extractSpanInputOutput: Failed to marshal last message",
											"error", err)
									}
								}
							}
						} else {
							// No messages array or empty, return outputs as JSON
							if outputsBytes, err := json.Marshal(outputs); err == nil {
								output = string(outputsBytes)
							} else {
								slog.Warn("extractSpanInputOutput: Failed to marshal outputs",
									"error", err)
							}
						}
					} else {
						// outputs is not a map, return it as JSON
						if outputsBytes, err := json.Marshal(outputs); err == nil {
							output = string(outputsBytes)
						} else {
							slog.Warn("extractSpanInputOutput: Failed to marshal outputs (non-map)",
								"error", err)
						}
					}
				} else {
					// No "outputs" field, return the whole JSON
					output = outputStr
				}
			} else {
				slog.Debug("extractSpanInputOutput: Output is not valid JSON, using as-is",
					"outputLength", len(outputStr))
				// Not valid JSON, return as-is
				output = outputStr
			}
		}
	}

	return input, output
}

// ExtractRootSpanInputOutput extracts input and output from the root span (parent node)
// by analyzing the "traceloop.entity.input" and "traceloop.entity.output" attributes
// Input path: traceloop.entity.input -> inputs (ensure it's JSON)
// Output path: traceloop.entity.output -> outputs -> messages[-1] -> kwargs -> content
// For CrewAI workflows: delegates to ExtractCrewAIRootSpanInputOutput
// Returns nil when attributes are not found
func ExtractRootSpanInputOutput(rootSpan *Span) (input interface{}, output interface{}) {
	if rootSpan == nil || rootSpan.Attributes == nil {
		return nil, nil
	}

	// Use the generic extraction method
	return extractSpanInputOutput(rootSpan.Attributes)
}

// ExtractTraceInputOutputWithFallback derives trace-level input/output from a
// fully-fetched span set, following the same root → child → leaf cascade as
// enrichTraceOverview:
//  1. the root span's own entity input/output
//  2. the earliest non-leaf direct child of the root (chain/agent wrapper,
//     e.g. LangGraph.workflow under an invoke_agent root)
//  3. first/last leaf-LLM (*.chat) span previews
//
// Unlike enrichTraceOverview, this runs entirely in memory (the export path
// already holds every span) and applies no leaf cap: the overview throttles
// leaf aggregation for trace-list latency, whereas export wants the true
// first/last leaf, so on very large traces the two can pick different leaves.
//
// Used by ExportTraces so agent-rooted traces — whose root wrapper carries no
// traceloop.entity.output — still export a usable response for downstream
// evaluation, instead of handing the LLM judge a blank response.
func ExtractTraceInputOutputWithFallback(rootSpan *Span, spans []Span) (input interface{}, output interface{}) {
	if rootSpan == nil {
		return nil, nil
	}

	// Step 1: the root span itself.
	if IsCrewAISpan(rootSpan.Attributes) {
		input, output = ExtractCrewAIRootSpanInputOutput(rootSpan)
	} else {
		input, output = ExtractRootSpanInputOutput(rootSpan)
	}
	if input != nil && output != nil {
		return input, output
	}

	// Step 2: earliest non-leaf direct child of the root.
	var child *Span
	for i := range spans {
		s := &spans[i]
		if s.ParentSpanID != rootSpan.SpanID || IsLLMLeafSpan(s.Name) {
			continue
		}
		if child == nil || s.StartTime.Before(child.StartTime) {
			child = s
		}
	}
	if child != nil {
		ci, co := ExtractRootSpanInputOutput(child)
		if input == nil {
			input = ci
		}
		if output == nil {
			output = co
		}
		if input != nil && output != nil {
			return input, output
		}
	}

	// Step 3: leaf-LLM spans — first leaf's input, last leaf's output.
	var leaves []*Span
	for i := range spans {
		if IsLLMLeafSpan(spans[i].Name) {
			leaves = append(leaves, &spans[i])
		}
	}
	if len(leaves) > 0 {
		slices.SortFunc(leaves, func(a, b *Span) int { return a.StartTime.Compare(b.StartTime) })
		// Scan outward past content-free leaves rather than giving up on the first
		// one. Frameworks that wrap the provider call in their own LLM span (Strands
		// opens "chat" around "openai.chat") would otherwise lose the trace preview
		// to the empty wrapper, which sorts first.
		if input == nil {
			for _, leaf := range leaves {
				if v := ExtractInputPreviewFromLeaf(leaf); v != nil {
					input = v
					break
				}
			}
		}
		// Not scanned backwards: the last leaf is the turn's final model call, and
		// falling back to an earlier one would export a previous turn's answer as
		// the trace response for evaluators to score.
		if output == nil {
			output = ExtractOutputPreviewFromLeaf(leaves[len(leaves)-1])
		}
	}
	return input, output
}

// ExtractPromptMessages extracts and orders prompt messages from LLM span attributes
// Handles two formats:
// 1. OTEL format: gen_ai.input.messages (JSON array)
// 2. Traceloop format: gen_ai.prompt.{index}.{field}
//
// The OTel GenAI semantic conventions surface the system prompt in a separate
// gen_ai.system_instructions attribute rather than as a message in
// gen_ai.input.messages (this is what LangGraph / OpenAI Agents SDK emit). If
// no system message is present in the extracted conversation, the system
// instructions are prepended as a synthetic system message so the Console's
// Input Messages panel renders it.
func ExtractPromptMessages(attrs map[string]interface{}) []PromptMessage {
	var messages []PromptMessage

	// First, try OTEL format (gen_ai.input.messages)
	if messagesJSON, ok := attrs["gen_ai.input.messages"].(string); ok && messagesJSON != "" {
		slog.Debug("ExtractPromptMessages: Found OTEL format input messages, parsing")
		messages = parseOTELMessages(messagesJSON)
		if len(messages) == 0 {
			slog.Warn("ExtractPromptMessages: OTEL format parsing returned no messages, falling back to Traceloop format")
		}
	}

	// Fallback to Traceloop format (gen_ai.prompt.*)
	if len(messages) == 0 {
		slog.Debug("ExtractPromptMessages: Using Traceloop format extraction")
		messages = extractTraceloopPromptMessages(attrs)
	}

	// Prepend system instructions from the dedicated attribute if the
	// conversation doesn't already carry a system message. extractAgentSystemPrompt
	// handles gen_ai.system_instructions (parts[] or string), the Traceloop
	// gen_ai.prompt.0.role=system path, and a plain system_prompt attribute.
	if !hasSystemMessage(messages) {
		if sys := extractAgentSystemPrompt(attrs); sys != "" {
			messages = append([]PromptMessage{{Role: "system", Content: sys}}, messages...)
		}
	}

	return messages
}

// roleEquals reports whether a PromptMessage's Role matches the given target.
// OTel GenAI / OpenLLMetry / Traceloop all spec lowercase role values, but we
// match defensively (case-insensitive, trimmed) so a malformed span carrying
// "User" or " system " doesn't slip past.
func roleEquals(m PromptMessage, role string) bool {
	return strings.EqualFold(strings.TrimSpace(m.Role), role)
}

// hasSystemMessage reports whether any message in the list carries role=system.
func hasSystemMessage(messages []PromptMessage) bool {
	for _, m := range messages {
		if roleEquals(m, "system") {
			return true
		}
	}
	return false
}

// RecursiveJSONParser recursively parses a potentially deeply stringified JSON string
func RecursiveJSONParser(jsonString string, maxDepth int) (interface{}, error) {
	if maxDepth <= 0 {
		slog.Warn("RecursiveJSONParser: Maximum recursion depth exceeded")
		return nil, errors.New("maximum recursion depth exceeded")
	}

	var result interface{}
	err := json.Unmarshal([]byte(jsonString), &result)
	if err != nil {
		slog.Error("RecursiveJSONParser: Failed to unmarshal JSON string",
			"length", len(jsonString),
			"error", err)
		return nil, fmt.Errorf("failed to parse JSON: %w", err)
	}

	if str, ok := result.(string); ok {
		trimmed := strings.TrimSpace(str)
		if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
			slog.Debug("RecursiveJSONParser: Detected nested stringified JSON, recursing",
				"depthRemaining", maxDepth-1)
			return RecursiveJSONParser(str, maxDepth-1)
		}
		return str, nil
	}

	return result, nil
}

// parseOTELMessage parses a single message object into a PromptMessage
// Returns the parsed message and a boolean indicating success
func parseOTELMessage(rawMsg map[string]interface{}, messageIndex int) (*PromptMessage, bool) {
	msg := PromptMessage{}

	// Extract role
	if role, ok := rawMsg["role"].(string); ok {
		msg.Role = role
	}

	// Extract content (optional, can be null)
	if content, ok := rawMsg["content"].(string); ok {
		msg.Content = content
	}

	// Newer OTel gen_ai semantic conventions wrap message bodies under
	// parts:[{type:"text"|"tool_call"|"tool_call_response", ...}] instead of
	// top-level content / toolCalls fields (emitted by
	// opentelemetry-instrumentation-openai 0.60.0 and
	// opentelemetry-instrumentation-openai-agents). Walk parts when present and
	// extract text into Content and tool_call parts into ToolCalls so the
	// Console's per-span Input/Output Messages panel renders the full
	// conversation, including tool calls and tool responses.
	if partsRaw, ok := rawMsg["parts"].([]interface{}); ok {
		var textBuilder strings.Builder
		for partIndex, p := range partsRaw {
			pm, ok := p.(map[string]interface{})
			if !ok {
				continue
			}
			partType, _ := pm["type"].(string)
			switch partType {
			case "", "text":
				if c, ok := pm["content"].(string); ok {
					textBuilder.WriteString(c)
				}
			case "tool_call":
				tc := ToolCall{}
				if id, ok := pm["id"].(string); ok {
					tc.ID = id
				}
				if name, ok := pm["name"].(string); ok {
					tc.Name = name
				}
				if args, ok := pm["arguments"]; ok && args != nil {
					if argsStr, ok := args.(string); ok {
						tc.Arguments = argsStr
					} else {
						argsBytes, err := json.Marshal(args)
						if err == nil {
							tc.Arguments = string(argsBytes)
						} else {
							slog.Warn("parseOTELMessage: Failed to marshal tool call arguments in parts[]",
								"messageIndex", messageIndex,
								"partIndex", partIndex,
								"toolCallName", tc.Name,
								"error", err)
						}
					}
				}
				if tc.Name != "" {
					msg.ToolCalls = append(msg.ToolCalls, tc)
				}
			case "tool_call_response":
				// Surface tool response text as Content for role="tool" messages.
				// Field name varies across OpenLLMetry versions: older builds used
				// "result"; current builds use "response". Accept either.
				var respText string
				if r, ok := pm["response"].(string); ok && r != "" {
					respText = r
				} else if r, ok := pm["result"].(string); ok && r != "" {
					respText = r
				}
				if respText != "" {
					if textBuilder.Len() > 0 {
						textBuilder.WriteString("\n")
					}
					textBuilder.WriteString(respText)
				}
				// Other types (image, audio, ...) are intentionally skipped.
			}
		}
		if msg.Content == "" && textBuilder.Len() > 0 {
			msg.Content = textBuilder.String()
		}
	}

	// Extract toolCalls (optional, can be null)
	if toolCallsRaw, ok := rawMsg["toolCalls"].([]interface{}); ok {
		msg.ToolCalls = make([]ToolCall, 0, len(toolCallsRaw))
		for _, tcRaw := range toolCallsRaw {
			if tcMap, ok := tcRaw.(map[string]interface{}); ok {
				tc := ToolCall{}

				// Extract ID (optional)
				if id, ok := tcMap["id"].(string); ok {
					tc.ID = id
				}

				// Extract Name (optional)
				if name, ok := tcMap["name"].(string); ok {
					tc.Name = name
				}

				// Extract Arguments - convert to string (optional)
				if args, ok := tcMap["arguments"]; ok && args != nil {
					if argsStr, ok := args.(string); ok {
						// Already a string
						tc.Arguments = argsStr
					} else {
						// Convert object to JSON string
						argsBytes, err := json.Marshal(args)
						if err == nil {
							tc.Arguments = string(argsBytes)
						} else {
							slog.Warn("parseOTELMessage: Failed to marshal tool call arguments",
								"messageIndex", messageIndex,
								"toolCallName", tc.Name,
								"error", err)
						}
					}
				}

				msg.ToolCalls = append(msg.ToolCalls, tc)
			} else {
				slog.Warn("parseOTELMessage: Invalid tool call format, expected map",
					"messageIndex", messageIndex)
			}
		}
	}

	return &msg, true
}

// parseOTELMessages parses a JSON string to []PromptMessage using recursive parsing
// Handles both array of messages and single message object
func parseOTELMessages(jsonString string) []PromptMessage {
	slog.Debug("parseOTELMessages: Parsing OTEL messages",
		"stringLength", len(jsonString))

	// First, recursively parse the JSON
	result, err := RecursiveJSONParser(jsonString, 10)
	if err != nil {
		slog.Error("parseOTELMessages: RecursiveJSONParser failed",
			"error", err)
		return nil
	}

	// Use type assertion to convert result to the format we need
	// RecursiveJSONParser returns interface{} which could be:
	// - []interface{} (array of messages)
	// - map[string]interface{} (single message object)
	var rawMessages []map[string]interface{}

	switch v := result.(type) {
	case []interface{}:
		// It's an array - convert each element to map[string]interface{}
		slog.Debug("parseOTELMessages: Result is an array",
			"length", len(v))
		rawMessages = make([]map[string]interface{}, 0, len(v))
		for i, item := range v {
			if msgMap, ok := item.(map[string]interface{}); ok {
				rawMessages = append(rawMessages, msgMap)
			} else {
				slog.Warn("parseOTELMessages: Array item is not a map",
					"index", i,
					"type", fmt.Sprintf("%T", item))
			}
		}

	case map[string]interface{}:
		// It's a single object - wrap it in an array
		slog.Debug("parseOTELMessages: Result is a single message object, wrapping in array")
		rawMessages = []map[string]interface{}{v}

	default:
		slog.Error("parseOTELMessages: Unexpected result type from RecursiveJSONParser",
			"type", fmt.Sprintf("%T", result),
			"value", result)
		return nil
	}

	slog.Debug("parseOTELMessages: Successfully extracted raw messages",
		"messageCount", len(rawMessages))

	// Parse each message using the single message parser
	messages := make([]PromptMessage, 0, len(rawMessages))
	skippedCount := 0
	for i, rawMsg := range rawMessages {
		if msg, ok := parseOTELMessage(rawMsg, i); ok {
			messages = append(messages, *msg)
		} else {
			skippedCount++
		}
	}

	if skippedCount > 0 {
		slog.Warn("parseOTELMessages: Some messages were skipped",
			"skippedCount", skippedCount,
			"totalMessages", len(rawMessages),
			"parsedMessages", len(messages))
	}

	slog.Debug("parseOTELMessages: Successfully converted to PromptMessage array",
		"messageCount", len(messages))

	return messages
}

// maxAttributeIndex caps the {index} in indexed span attribute keys. The
// extractors size slices from it and span attributes are agent-controlled.
const maxAttributeIndex = 10000

var errAttributeIndexOutOfRange = errors.New("attribute index out of range")

// sortedIndices returns m's keys in ascending order, so the extractors' output
// grows with the entries present rather than with the largest index.
func sortedIndices[V any](m map[int]V) []int {
	return slices.Sorted(maps.Keys(m))
}

// scanAttributeIndex parses an attribute key's {index} segment into dst,
// accepting only [0, maxAttributeIndex].
func scanAttributeIndex(s string, dst *int) error {
	n, err := strconv.Atoi(s)
	if err != nil {
		return fmt.Errorf("opensearch.scanAttributeIndex: %w", err)
	}
	if n < 0 || n > maxAttributeIndex {
		return fmt.Errorf("opensearch.scanAttributeIndex: %d: %w", n, errAttributeIndexOutOfRange)
	}
	*dst = n
	return nil
}

// extractTraceloopPromptMessages extracts prompt messages in Traceloop format
// Format: gen_ai.prompt.{index}.{field}
func extractTraceloopPromptMessages(attrs map[string]interface{}) []PromptMessage {
	// Map to store messages by index
	messageMap := make(map[int]*PromptMessage)
	// Map to store tool calls for each message: messageIndex -> toolCallIndex -> ToolCall
	toolCallsMap := make(map[int]map[int]*ToolCall)
	maxIndex := -1

	// Iterate through attributes to find prompt messages
	for key, value := range attrs {
		// Check if it's a gen_ai.prompt.* attribute
		if strings.HasPrefix(key, "gen_ai.prompt.") {
			// Parse the index and field name
			// Format: gen_ai.prompt.{index}.{field} or gen_ai.prompt.{index}.tool_calls.{tool_index}.{field}
			parts := strings.Split(key, ".")
			if len(parts) >= 4 {
				// Extract message index
				var msgIndex int
				if err := scanAttributeIndex(parts[2], &msgIndex); err == nil {
					// Initialize message if not exists
					if messageMap[msgIndex] == nil {
						messageMap[msgIndex] = &PromptMessage{}
					}

					// Update max index
					if msgIndex > maxIndex {
						maxIndex = msgIndex
					}

					fieldName := parts[3]

					// Handle regular fields
					if fieldName == "role" {
						if role, ok := value.(string); ok {
							messageMap[msgIndex].Role = role
						}
					} else if fieldName == "content" {
						if content, ok := value.(string); ok {
							// Only set content if it's not empty or just empty quotes
							if content != "" && content != "\"\"" {
								messageMap[msgIndex].Content = content
							}
						}
					} else if fieldName == "tool_calls" && len(parts) >= 6 {
						// Handle tool calls: gen_ai.prompt.{msgIndex}.tool_calls.{toolIndex}.{field}
						var toolIndex int
						if err := scanAttributeIndex(parts[4], &toolIndex); err == nil {
							toolField := parts[5]

							// Initialize tool calls map for this message if needed
							if toolCallsMap[msgIndex] == nil {
								toolCallsMap[msgIndex] = make(map[int]*ToolCall)
							}

							// Initialize tool call if not exists
							if toolCallsMap[msgIndex][toolIndex] == nil {
								toolCallsMap[msgIndex][toolIndex] = &ToolCall{}
							}

							// Set the appropriate tool call field
							switch toolField {
							case "id":
								if id, ok := value.(string); ok {
									toolCallsMap[msgIndex][toolIndex].ID = id
								}
							case "name":
								if name, ok := value.(string); ok {
									toolCallsMap[msgIndex][toolIndex].Name = name
								}
							case "arguments":
								if args, ok := value.(string); ok {
									toolCallsMap[msgIndex][toolIndex].Arguments = args
								}
							}
						}
					}
				}
			}
		}
	}

	// Attach tool calls to their respective messages
	for msgIndex, toolCalls := range toolCallsMap {
		if msg := messageMap[msgIndex]; msg != nil {
			msg.ToolCalls = make([]ToolCall, 0, len(toolCalls))
			for _, i := range sortedIndices(toolCalls) {
				if tc := toolCalls[i]; tc.Name != "" {
					msg.ToolCalls = append(msg.ToolCalls, *tc)
				}
			}
		}
	}

	// Convert map to ordered slice
	if maxIndex < 0 {
		return nil
	}

	messages := make([]PromptMessage, 0, len(messageMap))
	for _, i := range sortedIndices(messageMap) {
		if msg := messageMap[i]; msg.Role != "" {
			messages = append(messages, *msg)
		}
	}

	return messages
}

// ExtractCompletionMessages extracts and orders completion/output messages from LLM span attributes
// Handles two formats:
// 1. OTEL format: gen_ai.output.messages (JSON array)
// 2. Traceloop format: gen_ai.completion.{index}.{field}
func ExtractCompletionMessages(attrs map[string]interface{}) []PromptMessage {
	// First, try OTEL format (gen_ai.output.messages)
	if messagesJSON, ok := attrs["gen_ai.output.messages"].(string); ok && messagesJSON != "" {
		slog.Debug("ExtractCompletionMessages: Found OTEL format output messages, parsing",
			"messageLength", len(messagesJSON))
		messages := parseOTELMessages(messagesJSON)

		if len(messages) > 0 {
			slog.Debug("ExtractCompletionMessages: Successfully parsed OTEL format messages",
				"messageCount", len(messages))
			return messages
		}
		slog.Warn("ExtractCompletionMessages: OTEL format parsing returned no messages, falling back to Traceloop format")
	}

	// Fallback to Traceloop format (gen_ai.completion.*)
	slog.Debug("ExtractCompletionMessages: Using Traceloop format extraction")
	return extractTraceloopCompletionMessages(attrs)
}

// extractTraceloopCompletionMessages extracts completion messages in Traceloop format
// Format: gen_ai.completion.{index}.{field}
func extractTraceloopCompletionMessages(attrs map[string]interface{}) []PromptMessage {
	// Map to store messages by index
	messageMap := make(map[int]*PromptMessage)
	// Map to store tool calls for each message: messageIndex -> toolCallIndex -> ToolCall
	toolCallsMap := make(map[int]map[int]*ToolCall)
	maxIndex := -1

	// Iterate through attributes to find completion messages
	for key, value := range attrs {
		// Check if it's a gen_ai.completion.* attribute
		if strings.HasPrefix(key, "gen_ai.completion.") {
			// Parse the index and field name
			// Format: gen_ai.completion.{index}.{field} or gen_ai.completion.{index}.tool_calls.{tool_index}.{field}
			parts := strings.Split(key, ".")
			if len(parts) >= 4 {
				// Extract message index
				var msgIndex int
				if err := scanAttributeIndex(parts[2], &msgIndex); err == nil {
					// Initialize message if not exists
					if messageMap[msgIndex] == nil {
						messageMap[msgIndex] = &PromptMessage{}
					}

					// Update max index
					if msgIndex > maxIndex {
						maxIndex = msgIndex
					}

					fieldName := parts[3]

					// Handle regular fields
					if fieldName == "role" {
						if role, ok := value.(string); ok {
							messageMap[msgIndex].Role = role
						}
					} else if fieldName == "content" {
						if content, ok := value.(string); ok {
							// Only set content if it's not empty or just empty quotes
							if content != "" && content != "\"\"" {
								messageMap[msgIndex].Content = content
							}
						}
					} else if fieldName == "tool_calls" && len(parts) >= 6 {
						// Handle tool calls: gen_ai.completion.{msgIndex}.tool_calls.{toolIndex}.{field}
						var toolIndex int
						if err := scanAttributeIndex(parts[4], &toolIndex); err == nil {
							toolField := parts[5]

							// Initialize tool calls map for this message if needed
							if toolCallsMap[msgIndex] == nil {
								toolCallsMap[msgIndex] = make(map[int]*ToolCall)
							}

							// Initialize tool call if not exists
							if toolCallsMap[msgIndex][toolIndex] == nil {
								toolCallsMap[msgIndex][toolIndex] = &ToolCall{}
							}

							// Set the appropriate tool call field
							switch toolField {
							case "id":
								if id, ok := value.(string); ok {
									toolCallsMap[msgIndex][toolIndex].ID = id
								}
							case "name":
								if name, ok := value.(string); ok {
									toolCallsMap[msgIndex][toolIndex].Name = name
								}
							case "arguments":
								if args, ok := value.(string); ok {
									toolCallsMap[msgIndex][toolIndex].Arguments = args
								}
							}
						}
					}
				}
			}
		}
	}

	// Attach tool calls to their respective messages
	for msgIndex, toolCalls := range toolCallsMap {
		if msg := messageMap[msgIndex]; msg != nil {
			msg.ToolCalls = make([]ToolCall, 0, len(toolCalls))
			for _, i := range sortedIndices(toolCalls) {
				if tc := toolCalls[i]; tc.Name != "" {
					msg.ToolCalls = append(msg.ToolCalls, *tc)
				}
			}
		}
	}

	// Convert map to ordered slice
	if maxIndex < 0 {
		return nil
	}

	messages := make([]PromptMessage, 0, len(messageMap))
	for _, i := range sortedIndices(messageMap) {
		if msg := messageMap[i]; msg.Role != "" {
			messages = append(messages, *msg)
		}
	}

	return messages
}

// ExtractToolDefinitions extracts tool/function definitions from LLM span attributes
// Handles two formats:
// 1. OTEL format: gen_ai.tool.definitions (JSON array)
// 2. Traceloop format: llm.request.functions.{index}.{field}
// 3. Ballerina format: gen_ai.input.tools (JSON array)
func ExtractToolDefinitions(attrs map[string]interface{}) []ToolDefinition {
	// First, try OTEL format (gen_ai.tool.definitions)
	var toolsJSON string
	if tools, ok := attrs["gen_ai.input.tools"].(string); ok && tools != "" {
		toolsJSON = tools
	} else if tools, ok := attrs["gen_ai.tool.definitions"].(string); ok && tools != "" {
		toolsJSON = tools
	}
	if toolsJSON != "" {
		tools := parseOTELToolDefinitions(toolsJSON)
		if len(tools) > 0 {
			return tools
		}
	}
	// Fallback to Traceloop format (llm.request.functions.*)
	return extractTraceloopToolDefinitions(attrs)
}

// parseOTELToolDefinitions parses OTEL format tool definitions from JSON string
// Format: [{"type": "function", "name": "...", "description": "...", "parameters": {...}}]
func parseOTELToolDefinitions(toolsJSON string) []ToolDefinition {
	if toolsJSON == "" {
		return nil
	}

	// Parse JSON array
	var rawTools []map[string]interface{}
	if err := json.Unmarshal([]byte(toolsJSON), &rawTools); err != nil {
		slog.Error("parseOTELToolDefinitions: Failed to unmarshal tool definitions JSON",
			"error", err,
			"jsonLength", len(toolsJSON))
		return nil
	}

	tools := make([]ToolDefinition, 0, len(rawTools))
	for i, rawTool := range rawTools {
		tool := ToolDefinition{}

		// Extract name
		if name, ok := rawTool["name"].(string); ok {
			tool.Name = name
		} else {
			slog.Warn("parseOTELToolDefinitions: Tool definition missing name field",
				"toolIndex", i)
		}

		// Extract description
		if desc, ok := rawTool["description"].(string); ok {
			tool.Description = desc
		}

		// Extract parameters (convert to JSON string)
		if params, ok := rawTool["parameters"]; ok {
			if paramsStr, ok := params.(string); ok {
				tool.Parameters = paramsStr
			} else {
				// Convert to JSON string
				if paramsBytes, err := json.Marshal(params); err == nil {
					tool.Parameters = string(paramsBytes)
				} else {
					slog.Warn("parseOTELToolDefinitions: Failed to marshal tool parameters",
						"toolIndex", i,
						"toolName", tool.Name,
						"error", err)
				}
			}
		}

		// Only add tool if it has a name
		if tool.Name != "" {
			tools = append(tools, tool)
		}
	}

	return tools
}

// extractTraceloopToolDefinitions extracts tool definitions in Traceloop format
// Format: llm.request.functions.{index}.{field}
func extractTraceloopToolDefinitions(attrs map[string]interface{}) []ToolDefinition {
	// Map to store tools by index
	toolMap := make(map[int]*ToolDefinition)
	maxIndex := -1

	// Iterate through attributes to find tool definitions
	for key, value := range attrs {
		// Check if it's a llm.request.functions.* attribute
		if strings.HasPrefix(key, "llm.request.functions.") {
			// Parse the index and field name
			// Format: llm.request.functions.{index}.{field}
			parts := strings.Split(key, ".")
			if len(parts) >= 5 { // Need at least 5 parts to access parts[4]
				// Extract index
				var index int
				if err := scanAttributeIndex(parts[3], &index); err == nil {
					fieldName := parts[4]

					// Initialize tool if not exists
					if toolMap[index] == nil {
						toolMap[index] = &ToolDefinition{}
					}

					// Update max index
					if index > maxIndex {
						maxIndex = index
					}

					// Set the appropriate field
					switch fieldName {
					case "name":
						if name, ok := value.(string); ok {
							toolMap[index].Name = name
						}
					case "description":
						if desc, ok := value.(string); ok {
							toolMap[index].Description = desc
						}
					case "parameters":
						if params, ok := value.(string); ok {
							toolMap[index].Parameters = params
						}
					}
				}
			}
		}
	}

	// Convert map to ordered slice
	if maxIndex < 0 {
		return nil
	}

	tools := make([]ToolDefinition, 0, len(toolMap))
	for _, i := range sortedIndices(toolMap) {
		if tool := toolMap[i]; tool.Name != "" {
			tools = append(tools, *tool)
		}
	}

	return tools
}

// ExtractToolExecutionDetails extracts tool execution information from tool span attributes
// Returns: name, input, output, status
func ExtractToolExecutionDetails(attrs map[string]interface{}, spanStatus string) (string, string, string, string) {
	var name, input, output, status string

	// Extract tool name - prioritize traceloop.entity.name
	if entityName, ok := attrs["traceloop.entity.name"].(string); ok {
		name = entityName
	} else if toolName, ok := attrs["tool.name"].(string); ok {
		name = toolName
	} else if toolID, ok := attrs["tool_name"].(string); ok { // crewai legacy
		name = toolID
	} else if funcName, ok := attrs["function.name"].(string); ok {
		name = funcName
	} else if genAIName, ok := attrs["gen_ai.tool.name"].(string); ok {
		name = genAIName
	}

	// Extract tool input - prioritize traceloop.entity.input with "inputs" extraction
	if traceloopInput, ok := attrs["traceloop.entity.input"].(string); ok && traceloopInput != "" {
		// Try to parse as JSON and extract "inputs" field
		var inputMap map[string]interface{}
		if err := json.Unmarshal([]byte(traceloopInput), &inputMap); err == nil {
			if inputs, ok := inputMap["inputs"]; ok {
				// Convert inputs to JSON string
				if inputsJSON, err := json.Marshal(inputs); err == nil {
					input = string(inputsJSON)
				} else {
					input = traceloopInput // Fallback to original
				}
			} else {
				input = traceloopInput // No "inputs" field, use whole JSON
			}
		} else {
			input = traceloopInput // Not valid JSON, use as-is
		}
	} else if toolInput, ok := attrs["tool.input"].(string); ok {
		input = toolInput
	} else if toolArgs, ok := attrs["tool.arguments"].(string); ok {
		input = toolArgs
	} else if funcArgs, ok := attrs["function.arguments"].(string); ok {
		input = funcArgs
	} else if genAIArgs, ok := attrs["gen_ai.tool.arguments"].(string); ok { // OTEL-ish
		input = genAIArgs
	} else if genAICallArgs, ok := attrs["gen_ai.tool.call.arguments"].(string); ok { // OTel GenAI (Agent Framework)
		input = genAICallArgs
	} else if genAIInputMessages, ok := attrs["gen_ai.input.messages"].(string); ok && genAIInputMessages != "" {
		// OTel GenAI structured messages — last-resort tool-input fallback
		// (lower priority than the traceloop.entity.* / tool.* / function.* keys above).
		input = genAIInputMessages
	}

	// Extract tool output - prioritize traceloop.entity.output
	if entityOutput, ok := attrs["traceloop.entity.output"].(string); ok {
		output = entityOutput
	} else if toolOutput, ok := attrs["tool.output"].(string); ok {
		output = toolOutput
	} else if toolResult, ok := attrs["tool.result"].(string); ok {
		output = toolResult
	} else if funcResult, ok := attrs["function.result"].(string); ok {
		output = funcResult
	} else if genAIOutput, ok := attrs["gen_ai.tool.output"].(string); ok { // OTEL-ish
		output = genAIOutput
	} else if genAICallResult, ok := attrs["gen_ai.tool.call.result"].(string); ok { // OTel GenAI (Agent Framework)
		output = genAICallResult
	} else if genAIOutputMessages, ok := attrs["gen_ai.output.messages"].(string); ok && genAIOutputMessages != "" {
		// OTel GenAI structured messages — last-resort tool-output fallback.
		output = genAIOutputMessages
	}

	// Determine status
	// First check if there's an explicit tool status attribute
	if toolStatus, ok := attrs["tool.status"].(string); ok {
		status = toolStatus
	} else {
		// Fall back to span status
		if isErrorStatus(spanStatus) {
			status = "error"
		} else if spanStatus == "OK" || spanStatus == "1" {
			status = "success"
		} else {
			status = "success" // Default to success if status is unclear
		}
	}

	return name, input, output, status
}

// ExtractEmbeddingDocuments extracts documents from embedding span attributes
// Looks for gen_ai.prompt.N.content attributes and returns them as a slice
func ExtractEmbeddingDocuments(attrs map[string]interface{}) []string {
	// Map to store documents by index
	documentMap := make(map[int]string)
	maxIndex := -1

	// Iterate through attributes to find gen_ai.prompt.N.content
	for key, value := range attrs {
		// Check if it's a gen_ai.prompt.*.content attribute
		if strings.HasPrefix(key, "gen_ai.prompt.") && strings.HasSuffix(key, ".content") {
			// Parse the index
			// Format: gen_ai.prompt.{index}.content
			parts := strings.Split(key, ".")
			if len(parts) == 4 {
				var index int
				if err := scanAttributeIndex(parts[2], &index); err == nil {
					// Convert value to string using fmt.Sprint
					content := fmt.Sprint(value)
					if content != "" {
						documentMap[index] = content
						if index > maxIndex {
							maxIndex = index
						}
					}
				}
			}
		}
	}

	// Convert map to ordered slice
	if maxIndex < 0 {
		return nil
	}

	documents := make([]string, 0, len(documentMap))
	for _, i := range sortedIndices(documentMap) {
		documents = append(documents, documentMap[i])
	}

	return documents
}

// DetermineSpanType analyzes a span's attributes to determine its semantic type
func DetermineSpanType(span Span) SpanType {
	// Fall through to the name, not straight to unknown: a span can be
	// classifiable by name alone, and returning unknown here made this disagree
	// with DetermineSpanKindFromName, so the same span drew a different icon in
	// the trace list than in the detail view.
	if span.Attributes == nil {
		return determineSpanTypeFromName(span.Name)
	}

	// Check for CrewAI Task operations (must come before generic task check)
	if hasCrewAITaskAttributes(span.Attributes) {
		return SpanTypeCrewAITask
	}

	// First, check if Traceloop has already set the span kind
	if traceloopKind, ok := span.Attributes["traceloop.span.kind"].(string); ok {
		switch traceloopKind {
		case "llm":
			return SpanTypeLLM
		case "embedding":
			return SpanTypeEmbedding
		case "tool":
			return SpanTypeTool
		case "retriever":
			return SpanTypeRetriever
		case "rerank":
			return SpanTypeRerank
		case "agent":
			return SpanTypeAgent
		case "task", "workflow":
			return SpanTypeChain
		}
	}

	// Fallback to attribute-based detection if traceloop.span.kind is not present
	// Check embedding before LLM since both share gen_ai.prompt.* attributes
	if hasEmbeddingAttributes(span.Attributes) {
		return SpanTypeEmbedding
	}

	// Check for LLM operations
	if hasLLMAttributes(span.Attributes) {
		return SpanTypeLLM
	}

	// Check for Tool/Function calls
	if hasToolAttributes(span.Attributes) {
		return SpanTypeTool
	}

	// Check for Agent orchestration
	if hasAgentAttributes(span.Attributes) {
		return SpanTypeAgent
	}

	// Check for Retriever operations
	if hasRetrieverAttributes(span.Attributes) {
		return SpanTypeRetriever
	}

	// Check for Rerank operations
	if hasRerankAttributes(span.Attributes) {
		return SpanTypeRerank
	}

	// Check for Task/Workflow operations
	if hasTaskAttributes(span.Attributes, span.Name) {
		return SpanTypeChain
	}

	// Final fallback: check span name for hints
	// Names like "crewai.workflow", "LangGraph.task", "LangGraph.agent"
	if spanType := determineSpanTypeFromName(span.Name); spanType != SpanTypeUnknown {
		return spanType
	}

	return SpanTypeUnknown
}

// openClawSpanKinds maps OpenClaw diagnostics-otel span names, whose last segments match no generic rule.
var openClawSpanKinds = map[string]SpanType{
	"openclaw.harness.run":       SpanTypeAgent,
	"openclaw.run":               SpanTypeAgent,
	"openclaw.model.usage":       SpanTypeLLM,
	"openclaw.model.call":        SpanTypeLLM,
	"openclaw.tool.execution":    SpanTypeTool,
	"openclaw.context.assembled": SpanTypeChain,
}

// determineSpanTypeFromName infers span type from the span name
// Checks the last segment after splitting by "." for type hints
func determineSpanTypeFromName(name string) SpanType {
	if name == "" {
		return SpanTypeUnknown
	}

	if kind, ok := openClawSpanKinds[strings.ToLower(strings.TrimSpace(name))]; ok {
		return kind
	}

	// Strands opens one of these per agent reasoning iteration. Matched before the
	// "."-segment switch below, which would otherwise see the whole undotted name.
	if strings.HasPrefix(strings.ToLower(name), "execute_event_loop_cycle") {
		return SpanTypeChain
	}

	// Split by "." and get the last segment
	parts := strings.Split(name, ".")
	if len(parts) == 0 {
		return SpanTypeUnknown
	}

	lastSegment := strings.ToLower(parts[len(parts)-1])

	// Map common suffixes to span types
	switch lastSegment {
	case "llm", "chat", "completion":
		return SpanTypeLLM
	case "embedding", "embed":
		return SpanTypeEmbedding
	case "tool", "function":
		return SpanTypeTool
	case "retriever", "retrieve", "retrieval":
		return SpanTypeRetriever
	case "rerank", "reranker":
		return SpanTypeRerank
	case "agent":
		return SpanTypeAgent
	case "task", "workflow":
		return SpanTypeChain
	default:
		return SpanTypeUnknown
	}
}

// DetermineSpanKindFromName classifies a span by name only — used by the
// spans-list endpoint where attributes aren't fetched. Kept separate from
// determineSpanTypeFromName so DetermineSpanType / ProcessSpan stay unchanged
// on the full-attribute path.
func DetermineSpanKindFromName(name string) SpanType {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return SpanTypeUnknown
	}

	if kind, ok := openClawSpanKinds[lower]; ok {
		return kind
	}

	// Traceloop / LangGraph action prefixes (e.g. "invoke_agent LangGraph").
	switch {
	case strings.HasPrefix(lower, "invoke_agent"), strings.HasPrefix(lower, "execute_agent"),
		strings.HasPrefix(lower, "create_agent"):
		return SpanTypeAgent
	case strings.HasPrefix(lower, "execute_tool"):
		return SpanTypeTool
	case strings.HasPrefix(lower, "execute_task"):
		return SpanTypeChain
	// Strands opens one of these per agent reasoning iteration.
	case strings.HasPrefix(lower, "execute_event_loop_cycle"):
		return SpanTypeChain
	}

	// OTel GenAI native names are "{operation} {model}" with no "." separator
	// (e.g. "chat gpt-4o-mini", "embeddings text-embedding-3-small"). Classify
	// on the leading operation token. Traceloop instead names spans
	// "{vendor}.{operation}" (e.g. "openai.chat"), handled by the "."-segment
	// switch below.
	if i := strings.IndexByte(lower, ' '); i > 0 {
		switch lower[:i] {
		case "chat", "text_completion", "completion", "generate_content":
			return SpanTypeLLM
		case "embeddings", "embedding":
			return SpanTypeEmbedding
		}
	}

	// Last "."-segment (e.g. "openai.embeddings" → "embeddings").
	parts := strings.Split(lower, ".")
	switch parts[len(parts)-1] {
	case "llm", "chat", "chats", "completion", "completions":
		return SpanTypeLLM
	case "embedding", "embeddings", "embed":
		return SpanTypeEmbedding
	case "tool", "tools", "function", "functions":
		return SpanTypeTool
	case "retriever", "retrievers", "retrieve", "retrieval":
		return SpanTypeRetriever
	case "rerank", "reranker", "rerankers":
		return SpanTypeRerank
	case "agent", "agents":
		return SpanTypeAgent
	case "task", "tasks", "workflow", "workflows":
		return SpanTypeChain
	}
	return SpanTypeUnknown
}

// ToolNameFromSpanName returns the tool a tool span's name carries: the text
// after "execute_tool ", or the text before the last "."-segment. ok is true
// when DetermineSpanKindFromName calls the span a tool; tool may be empty.
func ToolNameFromSpanName(name string) (tool string, ok bool) {
	if DetermineSpanKindFromName(name) != SpanTypeTool {
		return "", false
	}
	trimmed := strings.TrimSpace(name)
	if _, fixed := openClawSpanKinds[strings.ToLower(trimmed)]; fixed {
		return "", true
	}
	const prefix = "execute_tool"
	if len(trimmed) >= len(prefix) && strings.EqualFold(trimmed[:len(prefix)], prefix) {
		rest := trimmed[len(prefix):]
		if !strings.HasPrefix(rest, " ") {
			return "", true
		}
		return strings.TrimSpace(rest), true
	}
	i := strings.LastIndexByte(trimmed, '.')
	if i < 0 {
		return "", true
	}
	return strings.TrimSpace(trimmed[:i]), true
}

// IsMCPHandshakeSpan reports whether a span is a Traceloop MCP initialize span.
func IsMCPHandshakeSpan(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "initialize.mcp")
}

// MCPServerFromHandshake returns the server an initialize span's
// traceloop.entity.output names: serverInfo.name, else serverInfo.title.
// It is empty when the output is missing, invalid or names no server.
func MCPServerFromHandshake(attrs map[string]interface{}) string {
	raw, ok := attrs["traceloop.entity.output"].(string)
	if !ok {
		return ""
	}
	// Only serverInfo is decoded; the icons and instructions are skipped.
	var result struct {
		ServerInfo struct {
			Name  string `json:"name"`
			Title string `json:"title"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return ""
	}
	if name := strings.TrimSpace(result.ServerInfo.Name); name != "" {
		return name
	}
	return strings.TrimSpace(result.ServerInfo.Title)
}

func hasLLMAttributes(attrs map[string]interface{}) bool {
	// Check for gen_ai.operation.name (as requested)
	if opName, ok := attrs["gen_ai.operation.name"].(string); ok {
		if opName == "chat" || opName == "completion" || opName == "text_completion" {
			return true
		}
	}

	// Check for gen_ai.prompt.* attributes (Starting with this as requested)
	for key := range attrs {
		if strings.HasPrefix(key, "gen_ai.prompt.") {
			return true
		}
	}

	// Check for response attributes specific to LLM (finish reasons, etc.)
	if _, ok := attrs["gen_ai.response.finish_reasons"]; ok {
		return true
	}

	// Traceloop / Legacy compatibility (excluding embeddings)
	if reqType, ok := attrs["llm.request.type"].(string); ok {
		return reqType != "embedding"
	}

	return false
}

// hasEmbeddingAttributes checks if span has embedding generation attributes
func hasEmbeddingAttributes(attrs map[string]interface{}) bool {
	// Check for gen_ai.operation.name = embedding
	if opName, ok := attrs["gen_ai.operation.name"].(string); ok {
		if opName == "embedding" || opName == "embeddings" {
			return true
		}
	}

	// Check for embedding-specific attributes
	if _, ok := attrs["gen_ai.embedding.dimension"].(float64); ok {
		return true
	}

	// Traceloop specific
	if reqType, ok := attrs["llm.request.type"].(string); ok {
		if reqType == "embedding" {
			return true
		}
	}

	return false
}

// hasToolAttributes checks if span has tool/function call attributes
func hasToolAttributes(attrs map[string]interface{}) bool {
	// OTel GenAI semconv: execute_tool operation
	if opName, ok := attrs["gen_ai.operation.name"].(string); ok && opName == "execute_tool" {
		return true
	}

	// Check for tool call attributes
	if _, ok := attrs["gen_ai.tool.name"].(string); ok {
		return true
	}

	// Check for function call attributes
	if _, ok := attrs["function.name"].(string); ok {
		return true
	}

	// Traceloop specific: tool.* namespace
	if _, ok := attrs["tool.name"].(string); ok {
		return true
	}

	// CrewAI specific: function.* namespace
	if _, ok := attrs["tool_name"].(string); ok {
		return true
	}

	// OpenAI specific function call
	if _, ok := attrs["llm.tool_calls"]; ok {
		return true
	}

	return false
}

// vectorDBSystems is the set of db.system / db.system.name values treated as a
// vector database (and therefore a retriever span).
var vectorDBSystems = []string{"pinecone", "weaviate", "qdrant", "milvus", "chroma", "chromadb", "pgvector"}

// hasRetrieverAttributes checks if span has retriever/vector DB attributes
func hasRetrieverAttributes(attrs map[string]interface{}) bool {
	// Check for Traceloop vector DB query attributes (db.query.*)
	for key := range attrs {
		if strings.HasPrefix(key, "db.query.") {
			return true
		}
	}

	// Check for vector database system — accept both the legacy db.system and
	// the current OTel DB-semconv db.system.name.
	for _, key := range []string{"db.system.name", "db.system"} {
		if dbSystem, ok := attrs[key].(string); ok && slices.Contains(vectorDBSystems, dbSystem) {
			return true
		}
	}

	// Check for retrieval-specific operations (legacy db.operation and current db.operation.name)
	for _, key := range []string{"db.operation.name", "db.operation"} {
		if opName, ok := attrs[key].(string); ok && (opName == "query" || opName == "search" || opName == "retrieve") {
			return true
		}
	}

	return false
}

// hasRerankAttributes checks if span has reranking attributes
func hasRerankAttributes(attrs map[string]interface{}) bool {
	// Check for rerank operation
	if opName, ok := attrs["gen_ai.operation.name"].(string); ok {
		if opName == "rerank" || opName == "reranking" {
			return true
		}
	}

	// Traceloop specific
	if _, ok := attrs["rerank.model"].(string); ok {
		return true
	}

	// Check for reranker model names
	if model, ok := attrs["gen_ai.request.model"].(string); ok {
		// Common reranker models - check if model name contains these patterns
		if strings.Contains(model, "rerank-english") || strings.Contains(model, "rerank-multilingual") {
			return true
		}
	}

	return false
}

// hasAgentAttributes checks if span has agent orchestration attributes
func hasAgentAttributes(attrs map[string]interface{}) bool {
	// OTel GenAI semconv: invoke_agent / create_agent operations
	if opName, ok := attrs["gen_ai.operation.name"].(string); ok {
		if opName == "invoke_agent" || opName == "create_agent" {
			return true
		}
	}

	val, ok := attrs["gen_ai.agent.name"]
	if !ok || val == nil {
		return false
	}

	// Type assert to string and check length
	strVal, isString := val.(string)
	return isString && len(strVal) > 0
}

// hasCrewAITaskAttributes checks if span has CrewAI task attributes
func hasCrewAITaskAttributes(attrs map[string]interface{}) bool {
	// Check if any attribute starts with "crewai.task"
	for key := range attrs {
		if strings.HasPrefix(key, "crewai.task") {
			if kind, ok := attrs["traceloop.span.kind"].(string); ok {
				if strings.ToLower(kind) == "task" {
					return true
				}
			}
		}
	}

	return false
}

// hasTaskAttributes checks if span has task/workflow attributes
func hasTaskAttributes(attrs map[string]interface{}, spanName string) bool {
	// Check traceloop.span.kind attribute
	if kind, ok := attrs["traceloop.span.kind"].(string); ok {
		kindLower := strings.ToLower(kind)
		if kindLower == "task" || kindLower == "workflow" {
			return true
		}
	}

	// Check the span name suffix (after the last dot)
	// Example: "tools_condition.task" -> "task"
	if spanName != "" {
		parts := strings.Split(spanName, ".")
		if len(parts) > 0 {
			lastPart := strings.ToLower(parts[len(parts)-1])
			if lastPart == "task" || lastPart == "workflow" {
				return true
			}
		}
	}

	// Check for workflow-related attributes as fallback
	if _, ok := attrs["workflow.name"].(string); ok {
		return true
	}

	return false
}

// ProcessSpan enriches a Span with AmpAttributes using type detection and
// attribute extraction. Used by the controller for observer-sourced spans.
func ProcessSpan(span Span) Span {
	spanType := DetermineSpanType(span)
	ampAttrs := &AmpAttributes{
		Kind: string(spanType),
	}
	if span.Attributes != nil {
		switch spanType {
		case SpanTypeLLM:
			populateLLMAttributes(ampAttrs, span.Attributes)
		case SpanTypeTool:
			populateToolAttributes(ampAttrs, span.Attributes, span.Status)
		case SpanTypeEmbedding:
			populateEmbeddingAttributes(ampAttrs, span.Attributes)
		case SpanTypeRetriever:
			populateRetrieverAttributes(ampAttrs, span.Attributes)
		case SpanTypeAgent:
			if IsCrewAISpan(span.Attributes) {
				PopulateCrewAIAgentAttributes(ampAttrs, span.Attributes)
			} else {
				populateAgentAttributes(ampAttrs, span.Attributes)
			}
		case SpanTypeCrewAITask:
			populateCrewAITaskAttributes(ampAttrs, span.Attributes)
		case SpanTypeChain:
			populateChainAttributes(ampAttrs, span.Attributes)
		}
	}
	ampAttrs.Status = extractSpanStatus(span.Attributes, span.Status, span.StatusMessage)
	span.AmpAttributes = ampAttrs
	return span
}
