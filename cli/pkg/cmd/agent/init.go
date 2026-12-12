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

package agent

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/apply/scaffold"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// InitOptions carries the init command's flags and output.
type InitOptions struct {
	IO           *iostreams.IOStreams
	ResolveScope func(*cobra.Command, bool, bool) (string, string, error)
	MakeScope    func(org, project string) render.Scope

	Name         string
	Project      string
	Dir          string
	LlmProviders []string
	McpProxies   []string
	Scope        render.Scope
}

// NewInitCmd builds "agent init", which writes a starter folder for
// `amctl apply -f`. It is offline: the project comes from --project or the
// linked project in local config, never from a request.
func NewInitCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &InitOptions{IO: f.IOStreams, ResolveScope: f.ResolveOrgProject, MakeScope: f.Scope}
	cmd := &cobra.Command{
		Use:     "init <name>",
		Short:   "Create a starter folder for an agent",
		Example: "  amctl agent init triage-bot --project support --llm-provider openai-main --mcp-proxy github-mcp",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			org, project, err := opts.ResolveScope(cmd, false, false)
			opts.Scope = opts.MakeScope(org, project)
			if err != nil {
				return render.Error(opts.IO, opts.Scope, err)
			}
			opts.Name, opts.Project = args[0], project
			return runInit(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Dir, "dir", "", "Folder to create (default ./<name>)")
	cmd.Flags().StringSliceVar(&opts.LlmProviders, "llm-provider", nil, "LLM provider handle to bind as a model config (repeatable)")
	cmd.Flags().StringSliceVar(&opts.McpProxies, "mcp-proxy", nil, "MCP proxy handle to bind as an MCP config (repeatable)")
	return cmd
}

// runInit takes ctx like every runX, though init makes no request.
func runInit(_ context.Context, o *InitOptions) error {
	if err := cmdutil.ValidateResourceName("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if o.Project == "" {
		return render.Error(o.IO, o.Scope, clierr.New(clierr.Validation, "no project (set --project or run `amctl link`)"))
	}
	if err := cmdutil.ValidateResourceName("--project", o.Project); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	for _, p := range o.LlmProviders {
		if err := cmdutil.ValidateServerHandle("--llm-provider", p); err != nil {
			return render.Error(o.IO, o.Scope, err)
		}
	}
	for _, p := range o.McpProxies {
		if err := cmdutil.ValidateProxyHandle("--mcp-proxy", p); err != nil {
			return render.Error(o.IO, o.Scope, err)
		}
	}
	// A handle given twice would write two configs with one name, which
	// apply refuses as duplicates.
	for flag, list := range map[string][]string{"--llm-provider": o.LlmProviders, "--mcp-proxy": o.McpProxies} {
		if dup := firstRepeat(list); dup != "" {
			return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Validation, "%s %q is given more than once", flag, dup))
		}
	}
	// The variable names are derived from the handles; the server refuses
	// one over its limit, so a long handle is refused here, before writing.
	// Distinct handles can derive one name (a-b and a_b, or an LLM provider
	// x-mcp and an MCP proxy x), which would make two configs read the same
	// URL and key, so that is refused too.
	boundBy := map[string]string{}
	for _, b := range []struct {
		flag    string
		handles []string
		names   func(string) []string
	}{{"--llm-provider", o.LlmProviders, scaffold.LlmBindingNames}, {"--mcp-proxy", o.McpProxies, scaffold.McpBindingNames}} {
		for _, h := range b.handles {
			by := fmt.Sprintf("%s %q", b.flag, h)
			for _, n := range b.names(h) {
				if len(n) > scaffold.MaxEnvNameLength {
					return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Validation,
						"%s is too long: its binding variable name would be %d characters, over the %d-character limit",
						by, len(n), scaffold.MaxEnvNameLength))
				}
				if prev, ok := boundBy[n]; ok {
					return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Validation,
						"%s and %s would both bind the variable %s; rename one of them",
						prev, by, n))
				}
				boundBy[n] = by
			}
		}
	}
	return cmdutil.RunInit(o.IO, o.Scope, o.Name, o.Dir, scaffold.Agent(o.Name, o.Project, o.LlmProviders, o.McpProxies))
}

// firstRepeat returns the first value that occurs twice in list, or "".
func firstRepeat(list []string) string {
	seen := map[string]bool{}
	for _, v := range list {
		if seen[v] {
			return v
		}
		seen[v] = true
	}
	return ""
}
