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
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply/scaffold"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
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
		{"proxy handle", ValidateProxyHandle, []string{"gh-mcp", "a1", "1a", strings.Repeat("a", 100)}, []string{"-x", "a--b", "x-", "My", "a_b", "", strings.Repeat("a", 101)}},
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

func TestShellArg(t *testing.T) {
	for in, want := range map[string]string{
		"plain-dir":     "plain-dir",
		"/tmp/a/b_c.d":  "/tmp/a/b_c.d",
		"my folder":     "'my folder'",
		"it's":          `'it'\''s'`,
		"/tmp/x y/it's": `'/tmp/x y/it'\''s'`,
		"$HOME":         "'$HOME'",
	} {
		if got := ShellArg(in); got != want {
			t.Errorf("ShellArg(%q) = %q, want %q", in, got, want)
		}
	}
}

// The hint quotes the whole path, so the expectation is built with ShellArg:
// the temporary directory's parent may itself hold a space or a quote.
func TestRunInitQuotesTheDirInTheHint(t *testing.T) {
	for _, base := range []string{"plain-dir", "my folder", "it's"} {
		ios, _, out, _ := iostreams.Test()
		dir := filepath.Join(t.TempDir(), base)
		if err := RunInit(ios, render.Scope{}, "x", dir, scaffold.McpServer("x")); err != nil {
			t.Fatal(err)
		}
		want := "amctl apply -f " + ShellArg(dir) + " --dry-run"
		if !strings.Contains(out.String(), want) {
			t.Errorf("%s: output %q lacks %q", base, out.String(), want)
		}
	}
}
