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

import "testing"

func FuzzScanAttributeIndex(f *testing.F) {
	for _, s := range []string{"0", "10000", "10001", "-1", "+5", " 5", "0x10", "9223372036854775808", "٣"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n := -42
		if err := scanAttributeIndex(s, &n); err != nil {
			if n != -42 {
				t.Fatalf("scanAttributeIndex(%q) wrote %d on error", s, n)
			}
			return
		}
		if n < 0 || n > maxAttributeIndex {
			t.Fatalf("scanAttributeIndex(%q) = %d, outside [0, %d]", s, n, maxAttributeIndex)
		}
	})
}

// The extractors must not panic, and never return more entries than attributes.
func FuzzExtractors(f *testing.F) {
	f.Add("gen_ai.prompt.0.role", "gen_ai.prompt.0.tool_calls.3.name", "llm.request.functions.0.name")
	f.Add("gen_ai.completion.9999999999.role", "gen_ai.completion.0.tool_calls.10000.name", "llm.request.functions.-1.name")
	f.Fuzz(func(t *testing.T, k1, k2, k3 string) {
		attrs := map[string]interface{}{k1: "a", k2: "b", k3: "c"}
		for name, n := range map[string]int{
			"prompt":     len(ExtractPromptMessages(attrs)),
			"completion": len(ExtractCompletionMessages(attrs)),
			"tools":      len(ExtractToolDefinitions(attrs)),
			"embeddings": len(ExtractEmbeddingDocuments(attrs)),
		} {
			if n > len(attrs) {
				t.Fatalf("%s: %d entries from %d attributes", name, n, len(attrs))
			}
		}
	})
}
