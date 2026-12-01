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

// Package snapshot parses the accessibility snapshot text that
// chrome-devtools-mcp's take_snapshot returns, so the harness can turn a
// model-chosen uid into a concrete element (role, name, link target).
package snapshot

import (
	"regexp"
	"strings"
)

// Marker is the heading chrome-devtools-mcp puts in front of a snapshot.
const Marker = "## Latest page snapshot"

// Element is one node of the snapshot.
type Element struct {
	UID  string
	Role string // empty for plain text nodes
	Name string // accessible name, or the text of a text node
	URL  string // link target, or the document URL for RootWebArea
}

// Snapshot is a parsed take_snapshot result.
type Snapshot struct {
	PageURL  string
	Elements map[string]Element
	order    []string
}

// Lines look like:
//
//	uid=1_7 link "Learn more" url="https://iana.org/help/example-domains"
//	uid=1_1 "Some text"
var (
	lineRe = regexp.MustCompile(`^\s*uid=(\S+)(?:\s+([A-Za-z][A-Za-z0-9]*))?(?:\s+"((?:[^"\\]|\\.)*)")?(.*)$`)
	urlRe  = regexp.MustCompile(`\burl="((?:[^"\\]|\\.)*)"`)
)

// Contains reports whether text holds a snapshot.
func Contains(text string) bool { return strings.Contains(text, Marker) }

// Parse extracts every element from a take_snapshot result. Lines that are
// not element lines are ignored.
func Parse(text string) *Snapshot {
	s := &Snapshot{Elements: map[string]Element{}}
	for _, line := range strings.Split(text, "\n") {
		m := lineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		el := Element{UID: m[1], Role: m[2], Name: unescape(m[3])}
		if u := urlRe.FindStringSubmatch(m[4]); u != nil {
			el.URL = unescape(u[1])
		}
		if el.Role == "RootWebArea" && s.PageURL == "" {
			s.PageURL = el.URL
		}
		if _, dup := s.Elements[el.UID]; !dup {
			s.order = append(s.order, el.UID)
		}
		s.Elements[el.UID] = el
	}
	return s
}

// Get returns the element with the given uid.
func (s *Snapshot) Get(uid string) (Element, bool) {
	if s == nil {
		return Element{}, false
	}
	el, ok := s.Elements[uid]
	return el, ok
}

// Same reports whether two elements describe the same control: same role,
// name and link target. The uid is deliberately not compared.
func Same(a, b Element) bool {
	return a.Role == b.Role && a.Name == b.Name && a.URL == b.URL
}

// Relocate finds el in s. It returns the element under the same uid if that
// still matches, otherwise the single element that matches by role, name and
// URL. ok is false when el is gone or ambiguous.
func (s *Snapshot) Relocate(el Element) (Element, bool) {
	if cur, ok := s.Get(el.UID); ok && Same(cur, el) {
		return cur, true
	}
	var found Element
	n := 0
	for _, uid := range s.order {
		if Same(s.Elements[uid], el) {
			found = s.Elements[uid]
			n++
		}
	}
	return found, n == 1
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(s)
}
