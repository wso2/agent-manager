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
	"strings"
	"testing"
)

func TestTraceIO(t *testing.T) {
	leaf := func(in, out string) Attrs {
		a := Attrs{}
		if in != "" {
			a[AttrInputMessages] = `[{"role":"user","content":"` + in + `"}]`
		}
		if out != "" {
			a[AttrOutputMessages] = `[{"role":"assistant","content":"` + out + `"}]`
		}
		return a
	}
	pastCap := make([]Attrs, MaxIOLeaves+1)
	for i := range pastCap {
		pastCap[i] = Attrs{}
	}
	pastCap[MaxIOLeaves-1] = leaf("", "last read")
	pastCap[MaxIOLeaves] = leaf("unread", "unread")

	for _, tc := range []struct {
		name          string
		root, child   Attrs
		leaves        []Attrs
		spanCount     int
		input, output string
	}{
		{name: "none"},
		{
			name: "root fills both; leaves unread",
			root: Attrs{AttrEntityInput: "q", AttrEntityOutput: "a"}, leaves: []Attrs{leaf("x", "y")}, spanCount: 2,
			input: "q", output: "a",
		},
		{
			name: "child fills what the root lacks",
			root: Attrs{AttrEntityInput: "q"}, child: Attrs{AttrEntityInput: "child q", AttrEntityOutput: "child a"},
			input: "q", output: "child a",
		},
		{
			name: "the root's own messages before its chain child's entity",
			root: Attrs{
				AttrInputMessages:  `[{"role":"system","content":"s"},{"role":"user","content":"root q"}]`,
				AttrOutputMessages: `[{"role":"assistant","content":"root a"}]`,
			},
			child:  Attrs{AttrEntityInput: `{"query":"tool q"}`, AttrEntityOutput: `{"result":"tool a"}`},
			leaves: []Attrs{leaf("leaf q", "leaf a")}, spanCount: 4,
			input: "root q", output: "root a",
		},
		{
			name: "a root's empty answer is not replaced by its child's",
			root: Attrs{
				AttrInputMessages:  `[{"role":"user","content":"root q"}]`,
				AttrOutputMessages: `[{"role":"assistant","content":""}]`,
			},
			child:  Attrs{AttrEntityOutput: `{"result":"tool a"}`},
			leaves: []Attrs{leaf("", "leaf a")}, spanCount: 3,
			input: "root q",
		},
		{
			name: "the root's last answer is read even when empty, not an earlier draft",
			root: Attrs{
				AttrInputMessages:  `[{"role":"user","content":"root q"}]`,
				AttrOutputMessages: `[{"role":"assistant","content":"draft"},{"role":"assistant","content":""}]`,
			},
			child: Attrs{AttrEntityOutput: "child a"},
			input: "root q",
		},
		{
			name: "an empty root answer beside a tool message stays empty",
			root: Attrs{
				AttrInputMessages:  `[{"role":"user","content":"root q"}]`,
				AttrOutputMessages: `[{"role":"assistant","content":""},{"role":"tool","content":"tool result"}]`,
			},
			input: "root q",
		},
		{
			name: "the root's first user message is read even when empty",
			root: Attrs{
				AttrInputMessages:  `[{"role":"system","content":"s"},{"role":"user","content":""},{"role":"user","content":"later"}]`,
				AttrOutputMessages: `[{"role":"assistant","content":"root a"}]`,
			},
			child:  Attrs{AttrEntityInput: "child q"},
			output: "root a",
		},
		{
			name:   "a root without a message of the role reads the one with text",
			root:   Attrs{AttrInputMessages: `[{"role":"system","content":"s"}]`, AttrOutputMessages: `[{"role":"tool","content":"t"}]`},
			input:  "s",
			output: "t",
		},
		{
			name:   "root messages that aren't a message list read as absent",
			root:   Attrs{AttrInputMessages: "not json", AttrOutputMessages: `{"oops"`},
			child:  Attrs{AttrEntityInput: "child q", AttrEntityOutput: "child a"},
			input:  "child q",
			output: "child a",
		},
		{
			name:   "root values that aren't lists of messages with roles read as absent",
			root:   Attrs{AttrInputMessages: `[42]`, AttrOutputMessages: `{"oops":true}`},
			child:  Attrs{AttrEntityInput: "child q", AttrEntityOutput: "child a"},
			input:  "child q",
			output: "child a",
		},
		{
			name:  "an empty root message list is an empty answer",
			root:  Attrs{AttrInputMessages: `[{"role":"user","content":"root q"}]`, AttrOutputMessages: `[]`},
			child: Attrs{AttrEntityOutput: "child a"},
			input: "root q",
		},
		{
			// The ClickHouse store hands TraceIO a value over the cap as "".
			name:  "an empty root message value reads as empty, as a capped one does",
			root:  Attrs{AttrInputMessages: "", AttrOutputMessages: ""},
			child: Attrs{AttrEntityInput: "child q", AttrEntityOutput: "child a"},
		},
		{
			name: "root messages over the cap read as empty, with nothing read in their place",
			root: Attrs{
				AttrInputMessages:  `[{"role":"user","content":"` + strings.Repeat("q", MaxIOValueBytes) + `"}]`,
				AttrOutputMessages: `[]`,
			},
			child: Attrs{AttrEntityInput: "child q", AttrEntityOutput: "child a"},
		},
		{
			name:  "the root's entity before its messages",
			root:  Attrs{AttrEntityInput: "entity q", AttrInputMessages: `[{"role":"user","content":"root q"}]`},
			child: Attrs{AttrEntityOutput: "child a"},
			input: "entity q", output: "child a",
		},
		{
			name:  "input_str with no metadata",
			root:  Attrs{AttrEntityInput: `{"input_str":"hey"}`, AttrEntityOutput: `{"outputs":{"answer":"42"}}`},
			input: `"hey"`, output: `{"answer":"42"}`,
		},
		{
			name:  "outputs with no messages, and JSON that is not an object",
			root:  Attrs{AttrEntityInput: `["a"]`, AttrEntityOutput: `{"outputs":"done"}`},
			input: `["a"]`, output: `"done"`,
		},
		{
			name:      "stringified messages, a user message past the system prompt",
			leaves:    []Attrs{{AttrInputMessages: `"[{\"role\":\"system\",\"content\":\"s\"},{\"role\":\" User \",\"content\":\"u\"}]"`}},
			spanCount: 2, input: "u",
		},
		{
			name:      "no user message reads the first with text",
			leaves:    []Attrs{{AttrInputMessages: `[{"role":"system","content":""},{"role":"system","content":"s"}]`}},
			spanCount: 2, input: "s",
		},
		{
			name:      "tool replies in parts",
			leaves:    []Attrs{{AttrOutputMessages: `[{"role":"tool","parts":[{"type":"tool_call_response","result":"r1"},{"type":"tool_call_response","response":"r2"}]}]`}},
			spanCount: 2, output: "r1\nr2",
		},
		{
			name:      "the first leaf with input messages is read, even with no text",
			leaves:    []Attrs{{}, {AttrInputMessages: `[{"role":"user","content":""}]`}, leaf("later", "")},
			spanCount: 4,
		},
		{name: "only the first leaves are read", leaves: pastCap, spanCount: MaxIOLeaves + 2, output: "last read"},
		{name: "no leaf past the span count", leaves: []Attrs{leaf("x", "y")}, spanCount: MaxIOSpanCount + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, out := TraceIO(tc.root, tc.child, tc.leaves, tc.spanCount)
			if in != tc.input || out != tc.output {
				t.Errorf("TraceIO = %q, %q; want %q, %q", in, out, tc.input, tc.output)
			}
		})
	}
}
