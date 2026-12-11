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

	"github.com/wso2/agent-manager/cli/pkg/apply/scaffold"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

var handleRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// ValidateHandle checks a resource handle given to an init command. Handles
// become folder names, URL contexts and variable names, so they are held to
// lowercase letters, digits and "-" before anything is written.
func ValidateHandle(label, value string) error {
	if !handleRE.MatchString(value) {
		return clierr.Newf(clierr.Validation, "%s %q must be lowercase letters, digits and '-', starting and ending with a letter or digit", label, value)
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
	fmt.Fprintf(io.Out, "\nEdit the files, then check the plan with:\n  amctl apply -f %s --dry-run\n", dir)
	return nil
}
