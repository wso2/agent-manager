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
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

var (
	cursorScope = Scope{
		OrgID: "org-a", ProjectID: "p1", AgentID: "a1",
		Names: Names{Org: "acme", Project: "shop", Agent: "bot"},
	}
	cursorKey = CursorKey{Order: "desc", StartNs: 1_700_000_000_000_000_000, TraceID: "t1"}
)

// cursorFilters are a list's filters, with a value that ignores case.
var cursorFilters = TraceFilters{Status: "error", Tool: "Search", MinTokens: ptr(int64(0))}

func ptr[T any](v T) *T { return &v }

func TestCursorRoundTrip(t *testing.T) {
	c := EncodeCursor("x1", cursorScope, cursorFilters, cursorKey)
	if !strings.HasPrefix(c, "x1.") {
		t.Errorf("cursor %q doesn't start with its tag", c)
	}
	for _, id := range []string{"org-a", "p1", "a1", "acme", "shop", "bot", "Search", "error"} {
		if raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(c, "x1.")); strings.Contains(string(raw), id) {
			t.Errorf("cursor %s shows the scope's or filters' %q", raw, id)
		}
	}
	got, err := DecodeCursor("x1", cursorScope, cursorFilters, c, "desc")
	if err != nil || got != cursorKey {
		t.Errorf("DecodeCursor = %+v, %v; want %+v", got, err, cursorKey)
	}
	// The same filters in another case match the same traces.
	sameFilters := cursorFilters
	sameFilters.Tool = "SEARCH"
	if got, err := DecodeCursor("x1", cursorScope, sameFilters, c, "desc"); err != nil || got != cursorKey {
		t.Errorf("DecodeCursor with %+v = %+v, %v; want %+v", sameFilters, got, err, cursorKey)
	}
}

// A cursor sent with other filters is ErrCursorFilters.
func TestDecodeCursorRefusesOtherFilters(t *testing.T) {
	c := EncodeCursor("x1", cursorScope, cursorFilters, cursorKey)
	for name, f := range map[string]TraceFilters{
		"none":             {},
		"another status":   {Status: "ok", Tool: "Search", MinTokens: ptr(int64(0))},
		"no minimum":       {Status: "error", Tool: "Search"},
		"another minimum":  {Status: "error", Tool: "Search", MinTokens: ptr(int64(1))},
		"another tool":     {Status: "error", Tool: "Search ", MinTokens: ptr(int64(0))},
		"one filter added": {Status: "error", Tool: "Search", MinTokens: ptr(int64(0)), ToolError: true},
	} {
		_, err := DecodeCursor("x1", cursorScope, f, c, "desc")
		if !errors.Is(err, ErrCursorFilters) || !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("%s: DecodeCursor error = %v, want ErrCursorFilters", name, err)
		}
	}
}

// A cursor issued for another scope, order or backend, or not issued at all, is refused.
func TestDecodeCursorRefuses(t *testing.T) {
	c := EncodeCursor("x1", cursorScope, TraceFilters{}, cursorKey)
	otherOrg := cursorScope
	otherOrg.OrgID, otherOrg.Names.Org = "org-b", "other"
	otherAgent := cursorScope
	otherAgent.AgentID = "a2"
	payload := func(s string) string { return "x1." + base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for name, tc := range map[string]struct {
		tag, raw, order string
		scope           Scope
	}{
		"another org":       {"x1", c, "desc", otherOrg},
		"another agent":     {"x1", c, "desc", otherAgent},
		"another order":     {"x1", c, "asc", cursorScope},
		"another backend":   {"y1", c, "desc", cursorScope},
		"no tag":            {"x1", strings.TrimPrefix(c, "x1."), "desc", cursorScope},
		"not base64":        {"x1", "x1.***", "desc", cursorScope},
		"not JSON":          {"x1", payload("{"), "desc", cursorScope},
		"no trace ID":       {"x1", payload(`{"o":"desc","s":1}`), "desc", cursorScope},
		"no scope":          {"x1", payload(`{"o":"desc","s":1,"t":"t1"}`), "desc", cursorScope},
		"too long":          {"x1", c + strings.Repeat("A", maxCursorLen), "desc", cursorScope},
		"empty":             {"x1", "", "desc", cursorScope},
		"only the tag":      {"x1", "x1.", "desc", cursorScope},
		"another tag's dot": {"x1", "x10." + strings.TrimPrefix(c, "x1."), "desc", cursorScope},
	} {
		// Other filters too: the scope, order and payload are checked first.
		for _, f := range []TraceFilters{{}, cursorFilters} {
			if _, err := DecodeCursor(tc.tag, tc.scope, f, tc.raw, tc.order); !errors.Is(err, ErrInvalidCursor) || errors.Is(err, ErrCursorFilters) {
				t.Errorf("%s: DecodeCursor error = %v, want ErrInvalidCursor", name, err)
			}
		}
	}
}

func TestCursorKeyAfter(t *testing.T) {
	desc := CursorKey{Order: "desc", StartNs: 10, TraceID: "m"}
	asc := CursorKey{Order: "asc", StartNs: 10, TraceID: "m"}
	for _, tc := range []struct {
		k       CursorKey
		startNs int64
		traceID string
		want    bool
	}{
		{desc, 9, "z", true},
		{desc, 10, "a", true},
		{desc, 10, "m", false},
		{desc, 10, "z", false},
		{desc, 11, "a", false},
		{asc, 11, "a", true},
		{asc, 10, "z", true},
		{asc, 10, "m", false},
		{asc, 10, "a", false},
		{asc, 9, "z", false},
	} {
		if got := tc.k.After(tc.startNs, tc.traceID); got != tc.want {
			t.Errorf("%+v.After(%d, %q) = %v, want %v", tc.k, tc.startNs, tc.traceID, got, tc.want)
		}
	}
}
