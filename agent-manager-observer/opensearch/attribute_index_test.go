// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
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
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"testing"
)

func TestScanAttributeIndex(t *testing.T) {
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{in: "0", want: 0},
		{in: "7", want: 7},
		{in: strconv.Itoa(maxAttributeIndex), want: maxAttributeIndex},
		{in: strconv.Itoa(maxAttributeIndex + 1), wantErr: true},
		{in: "-1", wantErr: true},
		{in: "9223372036854775807", wantErr: true},
		{in: "99999999999999999999", wantErr: true},
		{in: "3abc", wantErr: true},
		{in: "", wantErr: true},
		{in: "content", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got := -42
			err := scanAttributeIndex(tt.in, &got)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("scanAttributeIndex(%q) = %d, want error", tt.in, got)
				}
				if got != -42 {
					t.Errorf("scanAttributeIndex(%q) wrote %d on error, want dst unchanged", tt.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("scanAttributeIndex(%q) error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("scanAttributeIndex(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}

	var n int
	if err := scanAttributeIndex(strconv.Itoa(maxAttributeIndex+1), &n); !errors.Is(err, errAttributeIndexOutOfRange) {
		t.Errorf("out-of-range error = %v, want errAttributeIndexOutOfRange", err)
	}
}

// Out-of-range indices are ignored, and well-formed entries beside them are kept.
func TestExtractors_IgnoreOutOfRangeAttributeIndex(t *testing.T) {
	outOfRange := []string{"9223372036854775807", "2147483647", strconv.Itoa(maxAttributeIndex + 1)}

	for _, idx := range outOfRange {
		t.Run("prompt messages/"+idx, func(t *testing.T) {
			attrs := map[string]interface{}{
				"gen_ai.prompt.0.role":                        "user",
				"gen_ai.prompt.0.content":                     "hi",
				"gen_ai.prompt." + idx + ".role":              "user",
				"gen_ai.prompt.0.tool_calls." + idx + ".name": "ignored",
				"gen_ai.prompt.0.tool_calls." + idx + ".id":   "x",
				"gen_ai.prompt." + idx + ".tool_calls.0.name": "ignored",
			}
			msgs := ExtractPromptMessages(attrs)
			if len(msgs) != 1 || msgs[0].Content != "hi" {
				t.Fatalf("ExtractPromptMessages = %+v, want the single well-formed message", msgs)
			}
			if len(msgs[0].ToolCalls) != 0 {
				t.Errorf("tool calls = %+v, want none", msgs[0].ToolCalls)
			}
		})

		t.Run("completion messages/"+idx, func(t *testing.T) {
			attrs := map[string]interface{}{
				"gen_ai.completion.0.role":                        "assistant",
				"gen_ai.completion.0.content":                     "ok",
				"gen_ai.completion." + idx + ".role":              "assistant",
				"gen_ai.completion.0.tool_calls." + idx + ".name": "ignored",
			}
			msgs := ExtractCompletionMessages(attrs)
			if len(msgs) != 1 || msgs[0].Content != "ok" {
				t.Fatalf("ExtractCompletionMessages = %+v, want the single well-formed message", msgs)
			}
			if len(msgs[0].ToolCalls) != 0 {
				t.Errorf("tool calls = %+v, want none", msgs[0].ToolCalls)
			}
		})

		t.Run("tool definitions/"+idx, func(t *testing.T) {
			attrs := map[string]interface{}{
				"llm.request.functions.0.name":           "search",
				"llm.request.functions." + idx + ".name": "ignored",
			}
			tools := ExtractToolDefinitions(attrs)
			if len(tools) != 1 || tools[0].Name != "search" {
				t.Fatalf("ExtractToolDefinitions = %+v, want only %q", tools, "search")
			}
		})

		t.Run("embedding documents/"+idx, func(t *testing.T) {
			attrs := map[string]interface{}{
				"gen_ai.prompt.0.content":           "doc",
				"gen_ai.prompt." + idx + ".content": "ignored",
			}
			docs := ExtractEmbeddingDocuments(attrs)
			if len(docs) != 1 || docs[0] != "doc" {
				t.Fatalf("ExtractEmbeddingDocuments = %v, want [doc]", docs)
			}
		})
	}
}

func TestExtractPromptMessages_AcceptsMaxAttributeIndex(t *testing.T) {
	attrs := map[string]interface{}{
		fmt.Sprintf("gen_ai.prompt.%d.role", maxAttributeIndex):    "user",
		fmt.Sprintf("gen_ai.prompt.%d.content", maxAttributeIndex): "last",
	}
	msgs := ExtractPromptMessages(attrs)
	if len(msgs) != 1 || msgs[0].Content != "last" {
		t.Fatalf("ExtractPromptMessages = %+v, want the message at index %d", msgs, maxAttributeIndex)
	}
}

// Many messages each naming a high tool-call index must not allocate per index.
func TestExtractPromptMessages_AllocationFollowsEntries(t *testing.T) {
	attrs := map[string]interface{}{}
	for i := range 1000 {
		attrs[fmt.Sprintf("gen_ai.prompt.%d.role", i)] = "user"
		attrs[fmt.Sprintf("gen_ai.prompt.%d.tool_calls.%d.name", i, maxAttributeIndex)] = "x"
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	msgs := ExtractPromptMessages(attrs)
	runtime.ReadMemStats(&after)

	if len(msgs) != 1000 || len(msgs[0].ToolCalls) != 1 {
		t.Fatalf("got %d messages, first with %d tool calls, want 1000 and 1", len(msgs), len(msgs[0].ToolCalls))
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 32<<20 {
		t.Errorf("allocated %d MiB, want under 32 MiB", allocated>>20)
	}
}
