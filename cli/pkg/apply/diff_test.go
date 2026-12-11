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

package apply

import (
	"reflect"
	"testing"
)

func TestDiffOnlyFieldsWantSets(t *testing.T) {
	got := Diff(map[string]any{"a": 1}, map[string]any{"a": 1, "b": 2})
	if len(got) != 0 {
		t.Fatalf("got %v, want none", got)
	}
}

func TestDiffNested(t *testing.T) {
	want := map[string]any{"spec": map[string]any{"x": map[string]any{"y": 1}}}
	have := map[string]any{"spec": map[string]any{"x": map[string]any{"y": 2}}}
	if got := Diff(want, have); !reflect.DeepEqual(got, []string{"spec.x.y"}) {
		t.Fatalf("got %v", got)
	}
}

func TestDiffLists(t *testing.T) {
	want := map[string]any{"k": []any{1, 2}}
	if got := Diff(want, map[string]any{"k": []any{2, 1}}); !reflect.DeepEqual(got, []string{"k"}) {
		t.Fatalf("got %v", got)
	}
	// Numbers decoded from YAML (int) and JSON (float64) are the same value.
	if got := Diff(want, map[string]any{"k": []any{float64(1), float64(2)}}); len(got) != 0 {
		t.Fatalf("got %v, want none", got)
	}
}

func TestDiffTreatsRedactedAsEqual(t *testing.T) {
	want := map[string]any{"auth": map[string]any{"type": "api-key", "value": "sk"}}
	have := map[string]any{"auth": map[string]any{"type": "api-key", "value": Redacted}}
	if got := Diff(want, have); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	missing := map[string]any{"upstreamAuth": map[string]any{"type": "api-key"}}
	if got := Diff(map[string]any{"upstreamAuth": map[string]any{"type": "api-key", "value": "sk"}}, missing); len(got) != 0 {
		t.Fatalf("missing upstreamAuth.value should be equal, got %v", got)
	}
	// A missing value elsewhere is a real difference.
	if got := Diff(map[string]any{"x": map[string]any{"value": "v"}}, map[string]any{"x": map[string]any{}}); !reflect.DeepEqual(got, []string{"x.value"}) {
		t.Fatalf("got %v", got)
	}
}
