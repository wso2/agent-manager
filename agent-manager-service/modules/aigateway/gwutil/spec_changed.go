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

package gwutil

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// SpecChanged reports whether incoming changes any field of current other than the ignored top-level keys. Both
// are marshalled to JSON, so the comparison is on what a document renders. A field incoming leaves out, or sets to
// null, [] or {}, is unchanged ("" is compared as a value); an object it gives partly is compared on the keys it names.
func SpecChanged(current, incoming any, ignore ...string) (bool, error) {
	cur, err := jsonValue(current)
	if err != nil {
		return false, err
	}
	inc, err := jsonValue(incoming)
	if err != nil {
		return false, err
	}
	curMap, _ := cur.(map[string]any)
	incMap, ok := inc.(map[string]any)
	if !ok {
		return false, fmt.Errorf("the incoming spec is not an object")
	}
	for _, key := range ignore {
		delete(incMap, key)
	}
	return differs(curMap, incMap), nil
}

func jsonValue(v any) (any, error) {
	raw, ok := v.(json.RawMessage)
	if !ok {
		var err error
		if raw, err = json.Marshal(v); err != nil {
			return nil, fmt.Errorf("marshal the spec: %w", err)
		}
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode the spec: %w", err)
	}
	return out, nil
}

// differs reports whether inc sets something cur does not hold.
func differs(cur, inc any) bool {
	if isEmptyJSON(inc) {
		return false
	}
	switch want := inc.(type) {
	case map[string]any:
		have, ok := cur.(map[string]any)
		if !ok {
			return true
		}
		for k, v := range want {
			if differs(have[k], v) {
				return true
			}
		}
		return false
	case []any:
		have, ok := cur.([]any)
		if !ok || len(have) != len(want) {
			return true
		}
		for i := range want {
			if differs(have[i], want[i]) {
				return true
			}
		}
		return false
	default:
		return !reflect.DeepEqual(cur, inc)
	}
}

func isEmptyJSON(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case map[string]any:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return false
}
