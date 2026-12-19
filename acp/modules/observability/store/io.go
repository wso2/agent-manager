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
	"encoding/json"
	"slices"
	"strings"
)

// The span attributes a trace's input and output are read from, as the
// observer's trace list reads them.
const (
	AttrEntityInput      = "traceloop.entity.input"
	AttrInputMessages    = "gen_ai.input.messages"
	AttrOutputMessages   = "gen_ai.output.messages"
	AttrCrewTasksOutput  = "crewai.crew.tasks_output"
	AttrCrewResult       = "crewai.crew.result"
	AttrGenAISystem      = "gen_ai.system"
	AttrGenAIProvider    = "gen_ai.provider.name"
	CrewAIPrefix         = "crewai."
	crewAIVendor         = "crewai"
	maxMessageJSONDepth  = 10
	messagePartText      = "text"
	messagePartToolReply = "tool_call_response"
)

// MaxIOLeaves and MaxIOSpanCount are the observer's caps: it reads the first
// 50 LLM leaves, and no leaf of a trace with more than 100 spans.
const (
	MaxIOLeaves    = 50
	MaxIOSpanCount = 100
)

// MaxIOValueBytes is the longest attribute value a trace's input or output is
// read from; a longer one reads as empty, so the trace list stays small.
const MaxIOValueBytes = 256 << 10

// IOKeys are the root's and chain child's attributes TraceIO reads besides CrewAIPrefix's.
var IOKeys = []string{
	AttrEntityInput, AttrEntityOutput, AttrCrewTasksOutput, AttrCrewResult, AttrGenAISystem, AttrGenAIProvider,
	AttrInputMessages, AttrOutputMessages,
}

// TraceIO is a trace's input and output: the root's (its Traceloop entity, then
// its own messages, as an agent span of the manual instrumentation contract
// carries them), then its chain child's, then, among the first MaxIOLeaves LLM
// leaves, the user message of the first with input messages and the last one's
// answer. Messages a span carries are read even when they have no text, so a
// failed run's empty answer isn't replaced by a later span's. leaves are the
// trace's LLM leaves in start order; only their AttrInputMessages and
// AttrOutputMessages are read. A value over MaxIOValueBytes reads as empty.
func TraceIO(root, child Attrs, leaves []Attrs, spanCount int) (input, output string) {
	var in, out *string
	if root.IsCrewAI() {
		in, out = root.str(AttrCrewTasksOutput), root.str(AttrCrewResult)
	} else {
		in, out = root.entityIO()
	}
	if in == nil {
		in = root.messages(AttrInputMessages, "user", false)
	}
	if out == nil {
		out = root.messages(AttrOutputMessages, "assistant", true)
	}
	if in == nil || out == nil {
		ci, co := child.entityIO()
		in, out = cmpOr(in, ci), cmpOr(out, co)
	}
	if (in == nil || out == nil) && spanCount <= MaxIOSpanCount && len(leaves) > 0 {
		leaves = leaves[:min(len(leaves), MaxIOLeaves)]
		if i := slices.IndexFunc(leaves, func(a Attrs) bool { return a[AttrInputMessages] != "" }); in == nil && i >= 0 {
			in = leaves[i].messagePreview(AttrInputMessages, "user", false)
		}
		out = cmpOr(out, leaves[len(leaves)-1].messagePreview(AttrOutputMessages, "assistant", true))
	}
	return deref(in), deref(out)
}

func cmpOr(a, b *string) *string {
	if a != nil {
		return a
	}
	return b
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// str is the value at key, or nil when it is absent.
func (a Attrs) str(key string) *string {
	if v, ok := a[key]; ok {
		v = ioValue(v)
		return &v
	}
	return nil
}

// ioValue is v, or "" when it is over MaxIOValueBytes.
func ioValue(v string) string {
	if len(v) > MaxIOValueBytes {
		return ""
	}
	return v
}

// IsCrewAI reports whether a span is CrewAI's, by its vendor or a crewai.* attribute.
func (a Attrs) IsCrewAI() bool {
	vendor := a[AttrGenAISystem]
	if vendor == "" {
		vendor = a[AttrGenAIProvider]
	}
	if strings.EqualFold(vendor, crewAIVendor) {
		return true
	}
	for k := range a {
		if strings.HasPrefix(k, CrewAIPrefix) {
			return true
		}
	}
	return false
}

// entityIO is a span's Traceloop entity input and output.
func (a Attrs) entityIO() (input, output *string) {
	if v := a.str(AttrEntityInput); v != nil {
		s := EntityInput(*v)
		input = &s
	}
	if v := a.str(AttrEntityOutput); v != nil {
		output = EntityOutput(*v)
	}
	return input, output
}

// EntityInput is the inputs (or input_str) of an entity input, with its metadata when it has one.
func EntityInput(v string) string {
	var m map[string]any
	if json.Unmarshal([]byte(v), &m) != nil {
		return v
	}
	nested, _ := m["inputs"].(string)
	if nested == "" {
		nested, _ = m["input_str"].(string)
	}
	if nested == "" {
		return v
	}
	var body any = nested
	if metadata, ok := m["metadata"]; ok {
		body = map[string]any{"inputs": nested, "metadata": metadata}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return v
	}
	return string(b)
}

// EntityOutput is the content of an entity output's last message, else its outputs.
func EntityOutput(v string) *string {
	var m map[string]any
	if json.Unmarshal([]byte(v), &m) != nil {
		return &v
	}
	outputs, ok := m["outputs"]
	if !ok {
		return &v
	}
	om, ok := outputs.(map[string]any)
	if !ok {
		return marshal(outputs)
	}
	messages, ok := om["messages"].([]any)
	if !ok || len(messages) == 0 {
		return marshal(outputs)
	}
	last, ok := messages[len(messages)-1].(map[string]any)
	if !ok {
		return nil
	}
	kwargs, ok := last["kwargs"].(map[string]any)
	if !ok {
		return marshal(last)
	}
	if content, ok := kwargs["content"].(string); ok {
		return &content
	}
	return marshal(kwargs["content"])
}

func marshal(v any) *string {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	s := string(b)
	return &s
}

// messages is the content of the span's first message of role in key (with last, its last
// one), even when empty; with no message of role, messagePreview of key, or "" when none of
// its messages has text. nil when the span doesn't carry key or its value isn't a list of
// messages; "" when the value is empty or over MaxIOValueBytes.
func (a Attrs) messages(key, role string, last bool) *string {
	raw, ok := a[key]
	if !ok {
		return nil
	}
	// An empty value reads as empty, as an empty entity value does, so nothing is read in
	// its place. That covers a value over MaxIOValueBytes: ioValue empties it here, and a
	// store that applies the cap in its query empties it before TraceIO sees it.
	empty := ""
	v := ioValue(raw)
	if v == "" {
		return &empty
	}
	if !isMessageList(v) {
		return nil
	}
	msgs := parseMessages(v)
	// The first message of role (or, with last, the last one) is the span's, even when it
	// has no text: a later draft or tool message doesn't stand in for an empty answer.
	if last {
		slices.Reverse(msgs)
	}
	for _, m := range msgs {
		if strings.EqualFold(strings.TrimSpace(m.role), role) {
			content := m.content
			return &content
		}
	}
	if v := a.messagePreview(key, role, last); v != nil {
		return v
	}
	return &empty
}

// isMessageList reports whether v decodes to a message, or a list of them, each an object
// with a role; an empty list is one.
func isMessageList(v string) bool {
	var items []any
	switch r := DecodeJSON(v).(type) {
	case []any:
		items = r
	case map[string]any:
		items = []any{r}
	default:
		return false
	}
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			return false
		}
		if role, ok := m["role"].(string); !ok || strings.TrimSpace(role) == "" {
			return false
		}
	}
	return true
}

// message is one OTel GenAI message's role and text.
type message struct {
	role, content string
}

// messagePreview is the text of the first (or, with last, the last) message
// in key with role, else of any message; nil when none has text.
func (a Attrs) messagePreview(key, role string, last bool) *string {
	messages := parseMessages(ioValue(a[key]))
	if last {
		slices.Reverse(messages)
	}
	for _, match := range []bool{true, false} {
		for _, m := range messages {
			if m.content != "" && (!match || strings.EqualFold(strings.TrimSpace(m.role), role)) {
				return &m.content
			}
		}
	}
	return nil
}

// DecodeJSON is v decoded, unwrapping JSON held in strings; nil when v isn't JSON.
func DecodeJSON(v string) any {
	var raw any
	for range maxMessageJSONDepth {
		if json.Unmarshal([]byte(v), &raw) != nil {
			return nil
		}
		s, ok := raw.(string)
		if !ok {
			return raw
		}
		if t := strings.TrimSpace(s); t == "" || (t[0] != '{' && t[0] != '[') {
			return nil
		}
		v, raw = s, nil
	}
	return nil
}

// parseMessages reads a JSON message list or single message, unwrapping JSON held in strings.
func parseMessages(v string) []message {
	var items []any
	switch r := DecodeJSON(v).(type) {
	case []any:
		items = r
	case map[string]any:
		items = []any{r}
	default:
		return nil
	}
	out := make([]message, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, toMessage(m))
		}
	}
	return out
}

// toMessage is a message's role and content, or the text of its parts.
func toMessage(m map[string]any) message {
	msg := message{}
	msg.role, _ = m["role"].(string)
	msg.content, _ = m["content"].(string)
	parts, ok := m["parts"].([]any)
	if !ok || msg.content != "" {
		return msg
	}
	var b strings.Builder
	for _, p := range parts {
		pm, ok := p.(map[string]any)
		if !ok {
			continue
		}
		switch kind, _ := pm["type"].(string); kind {
		case "", messagePartText:
			if c, ok := pm["content"].(string); ok {
				b.WriteString(c)
			}
		case messagePartToolReply:
			reply, _ := pm["response"].(string)
			if reply == "" {
				reply, _ = pm["result"].(string)
			}
			if reply != "" {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
				b.WriteString(reply)
			}
		}
	}
	msg.content = b.String()
	return msg
}
