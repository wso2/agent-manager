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
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

// Deprecate turns cmd, a fresh copy of a renamed command, into its old name:
// hidden from help, it prints a notice naming the replacement to stderr and
// then runs as before, so scripts and --json output keep working until the
// old name is removed.
func Deprecate(ios *iostreams.IOStreams, cmd *cobra.Command, old, replacement string) *cobra.Command {
	_, args, _ := strings.Cut(cmd.Use, " ")
	cmd.Use = strings.TrimSpace(old + " " + args)
	cmd.Hidden = true
	cmd.Aliases = nil
	cmd.Example = ""
	run := cmd.RunE
	cmd.RunE = func(c *cobra.Command, a []string) error {
		fmt.Fprintf(ios.ErrOut, "Warning: %q is deprecated; use %q instead.\n", c.CommandPath(), replacement)
		return run(c, a)
	}
	return cmd
}
