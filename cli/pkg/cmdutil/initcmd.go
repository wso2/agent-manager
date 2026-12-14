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
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/wso2/agent-manager/cli/pkg/apply/scaffold"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// maxResourceNameLength mirrors utils.MaxResourceNameLength in the service.
const maxResourceNameLength = 25

// maxProxyHandleLength mirrors the MCP proxy handle limit in the service
// (gwsvc.MCPProxyService create).
const maxProxyHandleLength = 100

var (
	serverHandleRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)
	resourceNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]*[a-z0-9]$|^[a-z]$`)
	proxyHandleRE  = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
)

func badName(label, value, rule string) error {
	return clierr.Newf(clierr.Validation, "%s %q is not valid: %s", label, value, rule)
}

// ValidateServerHandle checks the handle rule the service applies to LLM
// providers, templates and MCP servers, so init refuses what the server would.
func ValidateServerHandle(label, value string) error {
	if !serverHandleRE.MatchString(value) {
		return badName(label, value, "use letters, digits, '_' and '-' (1 to 255 characters)")
	}
	return nil
}

// ValidateResourceName checks the rule for agent and project names
// (utils.ValidateResourceName in the service): lowercase letters, digits and
// '-', starting with a letter, ending with a letter or digit, at most 25 characters.
func ValidateResourceName(label, value string) error {
	if len(value) > maxResourceNameLength {
		return badName(label, value, fmt.Sprintf("at most %d characters", maxResourceNameLength))
	}
	if !resourceNameRE.MatchString(value) {
		return badName(label, value, "lowercase letters, digits and '-', starting with a letter and ending with a letter or digit")
	}
	return nil
}

// ValidateProxyHandle checks the MCP proxy handle rule: lowercase
// alphanumeric words joined by single '-', at most 100 characters.
func ValidateProxyHandle(label, value string) error {
	if len(value) > maxProxyHandleLength {
		return badName(label, value, fmt.Sprintf("at most %d characters", maxProxyHandleLength))
	}
	if !proxyHandleRE.MatchString(value) {
		return badName(label, value, "lowercase letters and digits, words joined by single '-'")
	}
	return nil
}

// InitResult is the JSON data of an init command.
type InitResult struct {
	Name  string   `json:"name"`
	Dir   string   `json:"dir"`
	Files []string `json:"files"`
}

// RunInit writes a scaffolded folder and reports it. Every init command ends
// here so they refuse a non-empty folder and print the next step the same way.
// dir defaults to ./<name>. It never makes a request.
func RunInit(io *iostreams.IOStreams, scope render.Scope, name, dir string, files scaffold.Files) error {
	if dir == "" {
		dir = name
	}
	if err := scaffold.Write(dir, files); err != nil {
		return render.Error(io, scope, err)
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	if io.JSON {
		return render.JSONSuccess(io, scope, InitResult{Name: name, Dir: dir, Files: names})
	}
	cs := io.ColorScheme()
	fmt.Fprintf(io.Out, "%s Created %s\n", cs.SuccessIcon(), dir)
	for _, n := range names {
		fmt.Fprintf(io.Out, "  %s\n", filepath.Join(dir, n))
	}
	fmt.Fprintf(io.Out, "\nEdit the files, then check the plan with:\n  amctl apply -f %s --dry-run\n", ShellArg(dir))
	return nil
}

// shellSafe matches an argument a POSIX shell passes through unchanged.
var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

// ShellArg returns s as one POSIX shell argument: unchanged when it needs no
// quoting, else single-quoted, each embedded quote closed, escaped and reopened.
// Init commands print their next step with it, so tests build the expected
// line with it too, whatever the temporary directory's path holds.
func ShellArg(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
