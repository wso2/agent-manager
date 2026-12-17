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

func TestDiffEqualValueTypes(t *testing.T) {
	cases := []struct {
		name       string
		want, have any
		differs    bool
	}{
		{"int vs float", 3, 3.0, false},
		{"int64 vs float", int64(3), 3.0, false},
		{"float32 vs float", float32(1.5), 1.5, false},
		{"uint64 vs float", uint64(7), 7.0, false},
		{"number vs string", 3, "3", true},
		{"number vs different number", 3, 4.0, true},
		{"nested list of maps", []any{map[string]any{"a": 1}}, []any{map[string]any{"a": 1.0}}, false},
		{"list element differs", []any{1, 2}, []any{1, 3}, true},
		{"list length differs", []any{1}, []any{1, 2}, true},
		{"list vs scalar", []any{1}, "x", true},
		{"map inside list differs", []any{map[string]any{"a": 1}}, []any{map[string]any{"a": 2}}, true},
		{"map inside list lacks key", []any{map[string]any{"a": 1}}, []any{map[string]any{"b": 1}}, true},
		{"map inside list extra key", []any{map[string]any{"a": 1}}, []any{map[string]any{"a": 1, "b": 2}}, true},
		{"map vs scalar inside list", []any{map[string]any{"a": 1}}, []any{"x"}, true},
		{"equal strings", "a", "a", false},
		{"equal bools", true, true, false},
		{"bool differs", true, false, true},
		{"nil equal", nil, nil, false},
	}
	for _, tc := range cases {
		got := Diff(map[string]any{"k": tc.want}, map[string]any{"k": tc.have})
		if (len(got) > 0) != tc.differs {
			t.Errorf("%s: Diff = %v, differs want %v", tc.name, got, tc.differs)
		}
	}
}

func TestDiffRootAndMissing(t *testing.T) {
	if got := Diff(map[string]any{"a": 1}, "not a map"); !reflect.DeepEqual(got, []string{"(root)"}) {
		t.Fatalf("got %v", got)
	}
	if got := Diff(map[string]any{"a": map[string]any{"b": 1}}, map[string]any{"a": "scalar"}); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("got %v", got)
	}
	if got := Diff(map[string]any{"a": 1}, map[string]any{}); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("missing key: got %v", got)
	}
}

func TestHasWriteOnlySecret(t *testing.T) {
	cases := []struct {
		body map[string]any
		want bool
	}{
		{map[string]any{"spec": map[string]any{"upstream": map[string]any{"main": map[string]any{"auth": map[string]any{"value": "Bearer x"}}}}}, true},
		{map[string]any{"spec": map[string]any{"proxy": map[string]any{"upstream": map[string]any{"auth": map[string]any{"header": "X", "value": "k"}}}}}, true},
		{map[string]any{"spec": map[string]any{"proxy": map[string]any{"upstream": map[string]any{"auth": map[string]any{"header": "X"}}}}}, false},
		{map[string]any{"spec": map[string]any{"auth": map[string]any{"value": ""}}}, false},
		{map[string]any{"spec": map[string]any{"value": "plain"}}, false},
		{map[string]any{"spec": map[string]any{"list": []any{map[string]any{"auth": map[string]any{"value": "k"}}}}}, false},
	}
	for i, c := range cases {
		if got := HasWriteOnlySecret(c.body); got != c.want {
			t.Errorf("case %d: got %v, want %v", i, got, c.want)
		}
	}
}
