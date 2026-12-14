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

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/apply/export"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// ExportOptions carries the export command's dependencies.
type ExportOptions struct {
	IO           *iostreams.IOStreams
	Client       func(context.Context) (*amsvc.ClientWithResponses, error)
	ResolveScope func(*cobra.Command, bool, bool) (string, string, error)
	MakeScope    func(org, project string) render.Scope

	Scope   render.Scope
	Name    string
	Project string
}

// NewExportCmd builds "agent export", which prints an agent, with its model
// configs, MCP configs, A2A settings and gateway settings, as one document
// that `amctl apply -f` reads.
func NewExportCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ExportOptions{IO: f.IOStreams, Client: f.AIGateway, ResolveScope: f.ResolveOrgProject, MakeScope: f.Scope}
	cmd := &cobra.Command{
		Use:   "export <name>",
		Short: "Export an agent as an apply document",
		Long: "Print an agent as an Agent document that `amctl apply -f` reads back unchanged. " +
			"Its model configs, MCP configs, A2A settings and gateway settings are in spec; a part the agent lacks is left out." +
			cmdutil.ExportNotes,
		Example: "  amctl agent export triage-bot --project support > triage-bot.yaml",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			org, project, err := opts.ResolveScope(cmd, false, true)
			opts.Scope = opts.MakeScope(org, project)
			if err != nil {
				return render.Error(opts.IO, opts.Scope, err)
			}
			opts.Name, opts.Project = args[0], project
			return runExport(cmd.Context(), opts)
		},
	}
	return cmd
}

func runExport(ctx context.Context, o *ExportOptions) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	return cmdutil.RunExport(ctx, o.IO, o.Scope, o.Client, "agent", o.Name,
		func(ctx context.Context, c *amsvc.ClientWithResponses) (export.Result, error) {
			return export.Agent(ctx, c, o.Project, o.Name)
		})
}
