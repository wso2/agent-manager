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
	"sort"
	"strings"
)

// Redacted is the placeholder the API returns in place of a stored secret.
// Diff treats it as equal to whatever the document sets so a re-apply of an
// unchanged secret is not reported as a change.
const Redacted = "***REDACTED***"

// Diff returns the dotted paths of fields that want sets and have does not
// match. Fields only in have are ignored, so server-populated values never
// look like drift. Lists are compared whole because element identity is
// unknown. A secret `value` under auth/upstreamAuth that the server redacts
// or omits counts as equal, since it can never be read back.
func Diff(want, have any) []string {
	var out []string
	diffInto(&out, "", want, have, true)
	return out
}

func diffInto(out *[]string, path string, want, have any, present bool) {
	if wm, ok := want.(map[string]any); ok {
		hm, hok := have.(map[string]any)
		if !hok {
			if path == "" {
				path = "(root)"
			}
			*out = append(*out, path)
			return
		}
		keys := make([]string, 0, len(wm))
		for k := range wm {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			hv, ok := hm[k]
			p := k
			if path != "" && path != "(root)" {
				p = path + "." + k
			}
			diffInto(out, p, wm[k], hv, ok)
		}
		return
	}
	if s, ok := have.(string); ok && s == Redacted {
		return
	}
	if !present {
		if isSecretValue(path) {
			return
		}
		*out = append(*out, path)
		return
	}
	if !equalValue(want, have) {
		*out = append(*out, path)
	}
}

// isSecretValue reports whether path is the write-only value of an auth block.
func isSecretValue(path string) bool {
	return path == "auth.value" || path == "upstreamAuth.value" ||
		strings.HasSuffix(path, ".auth.value") || strings.HasSuffix(path, ".upstreamAuth.value")
}

// HasWriteOnlySecret reports whether body sets a non-empty auth or
// upstreamAuth value: a field the server never returns, so Diff cannot tell
// whether it changed. Lists are not searched, matching Diff, which compares
// them whole.
func HasWriteOnlySecret(body map[string]any) bool {
	return hasSecret("", body)
}

func hasSecret(path string, v any) bool {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			p := k
			if path != "" {
				p = path + "." + k
			}
			if hasSecret(p, e) {
				return true
			}
		}
	case string:
		return t != "" && isSecretValue(path)
	}
	return false
}

// equalValue compares decoded YAML/JSON values, treating numbers of different
// Go types as equal because documents decode to int and the API to float64.
func equalValue(a, b any) bool {
	if fa, ok := toFloat(a); ok {
		fb, ok := toFloat(b)
		return ok && fa == fb
	}
	switch av := a.(type) {
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !equalValue(av[i], bv[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, x := range av {
			y, ok := bv[k]
			if !ok || !equalValue(x, y) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case uint64:
		return float64(n), true
	}
	return 0, false
}
