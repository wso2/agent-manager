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

package snapshot

import "testing"

// Captured from chrome-devtools-mcp 1.13.0 against https://example.com.
const sample = `## Latest page snapshot
uid=1_0 RootWebArea "Example Domain" url="https://example.com/"
  uid=1_1 "This domain is for use in documentation examples."
  uid=1_7 link "Learn more" url="https://iana.org/help/example-domains"
  uid=1_8 button "Say \"hi\""
`

func TestParse(t *testing.T) {
	s := Parse(sample)
	if s.PageURL != "https://example.com/" {
		t.Fatalf("PageURL = %q", s.PageURL)
	}
	link, ok := s.Get("1_7")
	if !ok || link.Role != "link" || link.Name != "Learn more" || link.URL != "https://iana.org/help/example-domains" {
		t.Fatalf("link = %+v, %v", link, ok)
	}
	text, _ := s.Get("1_1")
	if text.Role != "" || text.Name == "" {
		t.Fatalf("text node = %+v", text)
	}
	btn, _ := s.Get("1_8")
	if btn.Name != `Say "hi"` {
		t.Fatalf("escaped name = %q", btn.Name)
	}
}

func TestRelocate(t *testing.T) {
	old := Parse(sample)
	link, _ := old.Get("1_7")

	// Same uid, same element.
	if got, ok := Parse(sample).Relocate(link); !ok || got.UID != "1_7" {
		t.Fatalf("same uid: %+v %v", got, ok)
	}

	// The page re-rendered and the link got a new uid.
	moved := Parse(`uid=2_0 RootWebArea "Example Domain" url="https://example.com/"
  uid=2_3 link "Learn more" url="https://iana.org/help/example-domains"`)
	if got, ok := moved.Relocate(link); !ok || got.UID != "2_3" {
		t.Fatalf("moved: %+v %v", got, ok)
	}

	// The uid now points at a different control: must not match.
	swapped := Parse(`uid=1_7 button "Delete project"`)
	if _, ok := swapped.Relocate(link); ok {
		t.Fatal("swapped element must not relocate")
	}

	// Two identical candidates: ambiguous, refuse.
	twice := Parse(`uid=3_1 link "Learn more" url="https://iana.org/help/example-domains"
uid=3_2 link "Learn more" url="https://iana.org/help/example-domains"`)
	if _, ok := twice.Relocate(link); ok {
		t.Fatal("ambiguous element must not relocate")
	}
}
