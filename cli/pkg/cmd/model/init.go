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

package model

import (
	"context"
	"regexp"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/apply/scaffold"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// placeholderTarget is the target a folder gets when init is given none.
var placeholderTarget = scaffold.ModelTarget{Provider: "openai-main", Name: "gpt-4o-mini"}

// InitOptions carries `model init`.
type InitOptions struct {
	IO      *iostreams.IOStreams
	Scope   render.Scope
	Name    string
	Targets []string
	Dir     string
}

// NewInitCmd builds "model init".
func NewInitCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &InitOptions{IO: f.IOStreams}
	cmd := &cobra.Command{
		Use:   "init <name>",
		Short: "Create a starter folder for a Model",
		Long: "Write a folder holding a Model file for 'amctl apply': its targets, the built-in openai endpoint " +
			"and a gateway to place it on. Two or more targets get round-robin routing, which they need.",
		Example: "  amctl model init chat --target openai-main:gpt-4o-mini\n" +
			"  amctl model init chat --target openai-main:gpt-4o --target azure-openai:gpt-4o",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.Scope = f.Scope("", "")
			return runInit(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringArrayVar(&opts.Targets, "target", nil,
		"LLM provider and the model name it knows, as <provider>:<model>; repeatable (default "+
			placeholderTarget.Provider+":"+placeholderTarget.Name+")")
	cmd.Flags().StringVar(&opts.Dir, "dir", "", "Folder to create (default ./<name>)")
	completeTargets(cmd, f)
	return cmd
}

func runInit(_ context.Context, o *InitOptions) error {
	if err := validateModelName(o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	parsed, v := parseTargets(o.Targets)
	if len(v) > 0 {
		return render.Error(o.IO, o.Scope, cmdutil.FlagErrors(v))
	}
	targets := []scaffold.ModelTarget{placeholderTarget}
	if len(parsed) > 0 {
		targets = make([]scaffold.ModelTarget, 0, len(parsed))
		for _, t := range parsed {
			targets = append(targets, scaffold.ModelTarget{Provider: t.Provider, Name: t.Name})
		}
	}
	return cmdutil.RunInit(o.IO, o.Scope, o.Name, o.Dir, scaffold.Model(o.Name, targets))
}

// modelNameRE is the server's rule for a Model's name: lowercase letters,
// digits and '-', starting and ending with a letter or digit, at most 63
// characters.
var modelNameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// validateModelName refuses a name the server would refuse, before any file
// is written.
func validateModelName(name string) error {
	if !modelNameRE.MatchString(name) {
		return cmdutil.FlagErrorf("invalid name %q: use lowercase letters, digits and '-', starting and ending with a letter or digit (1 to 63 characters)", name)
	}
	return nil
}
