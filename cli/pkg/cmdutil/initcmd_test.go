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

package cmdutil

import (
	"strings"
	"testing"
)

func TestInitNameRules(t *testing.T) {
	long := strings.Repeat("a", 26)
	cases := []struct {
		rule   string
		fn     func(string, string) error
		accept []string
		refuse []string
	}{
		{"server handle", ValidateServerHandle, []string{"my_provider", "OpenAI", "a", "x-1"}, []string{"", "a b", "a/b", "a.b", strings.Repeat("a", 256)}},
		{"resource name", ValidateResourceName, []string{"bot", "triage-bot", "a", strings.Repeat("a", 25)}, []string{"1bot", "-x", "bot-", "Bot", "my_bot", long, ""}},
		{"proxy handle", ValidateProxyHandle, []string{"gh-mcp", "a1", "1a"}, []string{"-x", "a--b", "x-", "My", "a_b", ""}},
	}
	for _, c := range cases {
		for _, v := range c.accept {
			if err := c.fn("n", v); err != nil {
				t.Errorf("%s: %q refused: %v", c.rule, v, err)
			}
		}
		for _, v := range c.refuse {
			if err := c.fn("n", v); err == nil {
				t.Errorf("%s: %q accepted", c.rule, v)
			}
		}
	}
}
