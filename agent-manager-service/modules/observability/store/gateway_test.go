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
	"maps"
	"slices"
	"testing"
)

func TestKeptGatewaySpans(t *testing.T) {
	trace := map[string]bool{"root": true, "llm": true}
	for _, tc := range []struct {
		name    string
		gateway []GatewaySpan
		want    []string
	}{
		{"parent in the trace", []GatewaySpan{{"g1", "llm"}}, []string{"g1"}},
		{"parent not in the trace", []GatewaySpan{{"x", "z9"}}, nil},
		{"no parent", []GatewaySpan{{"x", ""}}, nil},
		{"chained through a kept gateway span", []GatewaySpan{{"g2", "g1"}, {"g1", "llm"}}, []string{"g1", "g2"}},
		{"chained through a dropped gateway span", []GatewaySpan{{"y", "x"}, {"x", "z9"}}, nil},
		{"a loop outside the trace", []GatewaySpan{{"a", "b"}, {"b", "a"}}, nil},
		{"own parent", []GatewaySpan{{"a", "a"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := slices.Sorted(maps.Keys(KeptGatewaySpans(trace, tc.gateway)))
			if !slices.Equal(got, tc.want) {
				t.Errorf("KeptGatewaySpans = %v, want %v", got, tc.want)
			}
		})
	}
}
