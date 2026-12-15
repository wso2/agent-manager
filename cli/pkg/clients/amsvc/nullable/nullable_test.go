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

package nullable

import (
	"encoding/json"
	"testing"
)

func TestNullableJSONStates(t *testing.T) {
	type document struct {
		Identity Nullable[string] `json:"identity,omitempty"`
	}
	for _, tc := range []struct {
		name, input, output string
		specified, null     bool
	}{
		{"absent", `{}`, `{}`, false, false},
		{"null", `{"identity":null}`, `{"identity":null}`, true, true},
		{"value", `{"identity":"agent"}`, `{"identity":"agent"}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var doc document
			if err := json.Unmarshal([]byte(tc.input), &doc); err != nil {
				t.Fatal(err)
			}
			if doc.Identity.IsSpecified() != tc.specified || doc.Identity.IsNull() != tc.null {
				t.Fatalf("state: specified=%v null=%v", doc.Identity.IsSpecified(), doc.Identity.IsNull())
			}
			got, err := json.Marshal(doc)
			if err != nil || string(got) != tc.output {
				t.Fatalf("marshal: %s, %v; want %s", got, err, tc.output)
			}
			value, getErr := doc.Identity.Get()
			if tc.name == "value" {
				if getErr != nil || value != "agent" || doc.Identity.GetOrEmpty() != "agent" {
					t.Fatalf("value: %q, %v", value, getErr)
				}
			} else if getErr == nil || doc.Identity.GetOrEmpty() != "" {
				t.Fatalf("expected empty value and error, got %q, %v", value, getErr)
			}
		})
	}
}

func TestNullableSettersAndInvalidJSON(t *testing.T) {
	var value Nullable[string]
	value.Set("agent")
	if !value.IsSpecified() || value.IsNull() {
		t.Fatal("Set should specify a value")
	}
	value.SetNull()
	if !value.IsSpecified() || !value.IsNull() {
		t.Fatal("SetNull should specify null")
	}
	encoded, err := json.Marshal(value)
	if err != nil || string(encoded) != "null" {
		t.Fatalf("null: %s, %v", encoded, err)
	}
	value.SetUnspecified()
	if value.IsSpecified() || value.IsNull() {
		t.Fatal("SetUnspecified should clear the field")
	}
	if err := json.Unmarshal([]byte("123"), &value); err == nil {
		t.Fatal("an invalid value must be rejected")
	}
	if err := json.Unmarshal([]byte(`"agent"`), &value); err != nil {
		t.Fatal(err)
	}
	encoded, err = json.Marshal(value)
	if err != nil || string(encoded) != `"agent"` {
		t.Fatalf("value: %s, %v", encoded, err)
	}
}
