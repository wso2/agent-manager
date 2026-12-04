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
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// An LLM call's messages and tools, in OTel GenAI JSON or in Traceloop's
// indexed attributes (gen_ai.prompt.{i}.role and the like). Indexed entries
// are read in index order, skipping missing indices.

const (
	promptPrefix     = "gen_ai.prompt."
	completionPrefix = "gen_ai.completion."
	functionsPrefix  = "llm.request.functions."
)

// promptMessages are an LLM call's input messages, led by its system prompt when they carry none.
func promptMessages(a store.Attrs) []PromptMessage {
	var msgs []PromptMessage
	if v := a[store.AttrInputMessages]; v != "" {
		msgs = otelMessages(v)
	}
	if len(msgs) == 0 {
		msgs = indexedMessages(a, promptPrefix)
	}
	if !slices.ContainsFunc(msgs, isSystem) {
		if sys := systemPrompt(a); sys != "" {
			msgs = slices.Insert(msgs, 0, PromptMessage{Role: "system", Content: sys})
		}
	}
	return msgs
}

// completionMessages are an LLM call's output messages.
func completionMessages(a store.Attrs) []PromptMessage {
	if v := a[store.AttrOutputMessages]; v != "" {
		if msgs := otelMessages(v); len(msgs) > 0 {
			return msgs
		}
	}
	return indexedMessages(a, completionPrefix)
}

// messagesOrNil is msgs, or nil when there are none, so the field is left out.
func messagesOrNil(msgs []PromptMessage) any {
	if len(msgs) == 0 {
		return nil
	}
	return msgs
}

func isSystem(m PromptMessage) bool {
	return strings.EqualFold(strings.TrimSpace(m.Role), "system")
}

// systemPrompt is gen_ai.system_instructions (the text of its parts when it
// has any), else a first prompt message with role system, else system_prompt.
func systemPrompt(a store.Attrs) string {
	if v := a["gen_ai.system_instructions"]; v != "" {
		var parts []map[string]any
		if json.Unmarshal([]byte(v), &parts) == nil {
			var texts []string
			for _, p := range parts {
				if kind, _ := p["type"].(string); kind == "text" {
					if c, _ := p["content"].(string); c != "" {
						texts = append(texts, c)
					}
				}
			}
			if len(texts) > 0 {
				return strings.Join(texts, "\n")
			}
		}
		return v
	}
	if a[promptPrefix+"0.role"] == "system" {
		if c, ok := a[promptPrefix+"0.content"]; ok {
			return c
		}
	}
	return a["system_prompt"]
}

// otelMessages reads an OTel GenAI message list or single message, unwrapping JSON held in strings.
func otelMessages(v string) []PromptMessage {
	var items []any
	switch r := store.DecodeJSON(v).(type) {
	case []any:
		items = r
	case map[string]any:
		items = []any{r}
	default:
		return nil
	}
	msgs := make([]PromptMessage, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			msgs = append(msgs, otelMessage(m))
		}
	}
	return msgs
}

// otelMessage is a message's role, content and tool calls, from its own
// fields or its parts: text parts and tool replies join into the content.
func otelMessage(m map[string]any) PromptMessage {
	var msg PromptMessage
	msg.Role, _ = m["role"].(string)
	msg.Content, _ = m["content"].(string)
	if parts, ok := m["parts"].([]any); ok {
		var text strings.Builder
		for _, p := range parts {
			pm, ok := p.(map[string]any)
			if !ok {
				continue
			}
			switch kind, _ := pm["type"].(string); kind {
			case "", "text":
				if c, ok := pm["content"].(string); ok {
					text.WriteString(c)
				}
			case "tool_call":
				if tc := toolCall(pm); tc.Name != "" {
					msg.ToolCalls = append(msg.ToolCalls, tc)
				}
			case "tool_call_response":
				reply, _ := pm["response"].(string)
				if reply == "" {
					reply, _ = pm["result"].(string)
				}
				if reply != "" {
					if text.Len() > 0 {
						text.WriteString("\n")
					}
					text.WriteString(reply)
				}
			}
		}
		if msg.Content == "" {
			msg.Content = text.String()
		}
	}
	if calls, ok := m["toolCalls"].([]any); ok {
		msg.ToolCalls = make([]ToolCall, 0, len(calls))
		for _, c := range calls {
			if cm, ok := c.(map[string]any); ok {
				msg.ToolCalls = append(msg.ToolCalls, toolCall(cm))
			}
		}
	}
	return msg
}

// toolCall is a tool call's ID, name and arguments, the arguments as JSON unless they are a string.
func toolCall(m map[string]any) ToolCall {
	var tc ToolCall
	tc.ID, _ = m["id"].(string)
	tc.Name, _ = m["name"].(string)
	switch args := m["arguments"].(type) {
	case nil:
	case string:
		tc.Arguments = args
	default:
		if b, err := json.Marshal(args); err == nil {
			tc.Arguments = string(b)
		}
	}
	return tc
}

// indexedMessages reads prefix{i}.role, .content and .tool_calls.{j}.{id,name,arguments};
// a message without a role and a tool call without a name are left out.
func indexedMessages(a store.Attrs, prefix string) []PromptMessage {
	byIndex := map[int]*PromptMessage{}
	calls := map[int]map[int]*ToolCall{}
	for key, value := range a {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		parts := strings.Split(key, ".")
		if len(parts) < 4 {
			continue
		}
		i, ok := index(parts[2])
		if !ok {
			continue
		}
		msg := byIndex[i]
		if msg == nil {
			msg = &PromptMessage{}
			byIndex[i] = msg
		}
		switch parts[3] {
		case "role":
			msg.Role = value
		case "content":
			if value != "" && value != `""` {
				msg.Content = value
			}
		case "tool_calls":
			j, ok := 0, false
			if len(parts) >= 6 {
				j, ok = index(parts[4])
			}
			if !ok {
				continue
			}
			if calls[i] == nil {
				calls[i] = map[int]*ToolCall{}
			}
			tc := calls[i][j]
			if tc == nil {
				tc = &ToolCall{}
				calls[i][j] = tc
			}
			switch parts[5] {
			case "id":
				tc.ID = value
			case "name":
				tc.Name = value
			case "arguments":
				tc.Arguments = value
			}
		}
	}
	var msgs []PromptMessage
	for _, i := range slices.Sorted(maps.Keys(byIndex)) {
		msg := byIndex[i]
		if msg.Role == "" {
			continue
		}
		for _, j := range slices.Sorted(maps.Keys(calls[i])) {
			if tc := calls[i][j]; tc.Name != "" {
				msg.ToolCalls = append(msg.ToolCalls, *tc)
			}
		}
		msgs = append(msgs, *msg)
	}
	return msgs
}

// toolDefinitions are the tools offered to an LLM call: its OTel GenAI tool
// list, else Traceloop's llm.request.functions.{i}.{name,description,parameters}.
func toolDefinitions(a store.Attrs) []ToolDefinition {
	v := a["gen_ai.input.tools"]
	if v == "" {
		v = a["gen_ai.tool.definitions"]
	}
	if v != "" {
		if defs := otelToolDefinitions(v); len(defs) > 0 {
			return defs
		}
	}
	byIndex := map[int]*ToolDefinition{}
	for key, value := range a {
		if !strings.HasPrefix(key, functionsPrefix) {
			continue
		}
		parts := strings.Split(key, ".")
		if len(parts) < 5 {
			continue
		}
		i, ok := index(parts[3])
		if !ok {
			continue
		}
		d := byIndex[i]
		if d == nil {
			d = &ToolDefinition{}
			byIndex[i] = d
		}
		switch parts[4] {
		case "name":
			d.Name = value
		case "description":
			d.Description = value
		case "parameters":
			d.Parameters = value
		}
	}
	var defs []ToolDefinition
	for _, i := range slices.Sorted(maps.Keys(byIndex)) {
		if d := byIndex[i]; d.Name != "" {
			defs = append(defs, *d)
		}
	}
	return defs
}

// otelToolDefinitions reads a JSON tool list, its parameters as JSON; tools without a name are left out.
func otelToolDefinitions(v string) []ToolDefinition {
	var raw []map[string]any
	if json.Unmarshal([]byte(v), &raw) != nil {
		return nil
	}
	var defs []ToolDefinition
	for _, t := range raw {
		var d ToolDefinition
		d.Name, _ = t["name"].(string)
		d.Description, _ = t["description"].(string)
		if p, ok := t["parameters"]; ok {
			if s, isString := p.(string); isString {
				d.Parameters = s
			} else if b, err := json.Marshal(p); err == nil {
				d.Parameters = string(b)
			}
		}
		if d.Name != "" {
			defs = append(defs, d)
		}
	}
	return defs
}

// parseTools reads a JSON list of tools or of tool names; any other value is one tool's name.
func parseTools(v string) []ToolDefinition {
	if v == "" {
		return nil
	}
	var defs []ToolDefinition
	if json.Unmarshal([]byte(v), &defs) == nil && len(defs) > 0 {
		return defs
	}
	var names []string
	if json.Unmarshal([]byte(v), &names) == nil {
		defs = make([]ToolDefinition, 0, len(names))
		for _, n := range names {
			defs = append(defs, ToolDefinition{Name: n})
		}
		return defs
	}
	return []ToolDefinition{{Name: v}}
}

// embeddingDocuments are an embedding call's gen_ai.prompt.{i}.content values.
func embeddingDocuments(a store.Attrs) []string {
	byIndex := map[int]string{}
	for key, value := range a {
		if !strings.HasPrefix(key, promptPrefix) || value == "" {
			continue
		}
		parts := strings.Split(key, ".")
		if len(parts) != 4 || parts[3] != "content" {
			continue
		}
		if i, ok := index(parts[2]); ok {
			byIndex[i] = value
		}
	}
	var docs []string
	for _, i := range slices.Sorted(maps.Keys(byIndex)) {
		docs = append(docs, byIndex[i])
	}
	return docs
}

// index is s as a non-negative index.
func index(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0
}
