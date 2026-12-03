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
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// maxCursorLen is longer than any cursor EncodeCursor makes.
const maxCursorLen = 512

// CursorKey is the last trace of a page sorted by start time, then trace ID.
type CursorKey struct {
	Order   string
	StartNs int64
	TraceID string
}

// cursor is a CursorKey as sent, with the Scope and filters it was issued for.
type cursor struct {
	Scope   string `json:"k"`
	Filters string `json:"f"`
	Order   string `json:"o"`
	StartNs int64  `json:"s"`
	TraceID string `json:"t"`
}

// EncodeCursor is k as an opaque cursor for s's list with filters f that
// starts with tag, the backend and its cursor version.
func EncodeCursor(tag string, s Scope, f TraceFilters, k CursorKey) string {
	b, _ := json.Marshal(cursor{Scope: scopeHash(s), Filters: filtersHash(f), Order: k.Order, StartNs: k.StartNs, TraceID: k.TraceID})
	return tag + "." + base64.RawURLEncoding.EncodeToString(b)
}

// DecodeCursor reads a cursor EncodeCursor made with tag for s's list in
// order with filters f. One issued for other filters is ErrCursorFilters;
// any other is ErrInvalidCursor.
func DecodeCursor(tag string, s Scope, f TraceFilters, raw, order string) (CursorKey, error) {
	payload, ok := strings.CutPrefix(raw, tag+".")
	if !ok || len(raw) > maxCursorLen {
		return CursorKey{}, ErrInvalidCursor
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return CursorKey{}, ErrInvalidCursor
	}
	var c cursor
	if json.Unmarshal(b, &c) != nil || c.TraceID == "" || c.Order != order || c.Scope != scopeHash(s) {
		return CursorKey{}, ErrInvalidCursor
	}
	if c.Filters != filtersHash(f) {
		return CursorKey{}, ErrCursorFilters
	}
	return CursorKey{Order: c.Order, StartNs: c.StartNs, TraceID: c.TraceID}, nil
}

// filtersHash names f without showing it; the filters that ignore case are lowercased.
func filtersHash(f TraceFilters) string {
	f.Model, f.Tool, f.MCPServer = strings.ToLower(f.Model), strings.ToLower(f.Tool), strings.ToLower(f.MCPServer)
	b, _ := json.Marshal(f)
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(sum[:12])
}

// scopeHash names s's IDs and names without showing them.
func scopeHash(s Scope) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		s.OrgID, s.ProjectID, s.AgentID, s.EnvironmentID,
		s.Names.Org, s.Names.Project, s.Names.Agent, s.Names.Environment,
	}, "\x00")))
	return base64.RawURLEncoding.EncodeToString(sum[:12])
}

// After reports whether a trace starting at startNs with traceID comes after k in k's order.
func (k CursorKey) After(startNs int64, traceID string) bool {
	if k.Order == "asc" {
		return startNs > k.StartNs || startNs == k.StartNs && traceID > k.TraceID
	}
	return startNs < k.StartNs || startNs == k.StartNs && traceID < k.TraceID
}
