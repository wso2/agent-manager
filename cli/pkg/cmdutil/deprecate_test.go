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

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func TestDeprecateWarnsOnStderrAndRuns(t *testing.T) {
	ios, _, out, errOut := iostreams.Test()
	ran := ""
	newShow := func() *cobra.Command {
		return &cobra.Command{Use: "show <name>", Example: "amctl x show a", RunE: func(c *cobra.Command, a []string) error {
			ran = a[0]
			_, err := c.OutOrStdout().Write([]byte("data\n"))
			return err
		}}
	}
	parent := &cobra.Command{Use: "x"}
	parent.AddCommand(newShow(), Deprecate(ios, newShow(), "get", "amctl x show"))
	parent.SetOut(out)
	parent.SetArgs([]string{"get", "a"})
	if err := parent.Execute(); err != nil {
		t.Fatal(err)
	}
	get, _, _ := parent.Find([]string{"get"})
	if ran != "a" || get.Use != "get <name>" || !get.Hidden || get.Example != "" {
		t.Fatalf("ran=%q use=%q hidden=%v example=%q", ran, get.Use, get.Hidden, get.Example)
	}
	if !strings.Contains(errOut.String(), `"x get" is deprecated; use "amctl x show" instead`) {
		t.Fatalf("stderr = %q", errOut.String())
	}
	if out.String() != "data\n" {
		t.Fatalf("stdout = %q, want only the command's output", out.String())
	}
}
