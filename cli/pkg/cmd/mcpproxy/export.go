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

package mcpproxy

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
	IO     *iostreams.IOStreams
	Client func(context.Context) (*amsvc.ClientWithResponses, error)
	Scope  render.Scope
	Name   string
}

// NewExportCmd builds "mcp-proxy export", which prints MCP proxy as a document
// `amctl apply -f` reads.
func NewExportCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ExportOptions{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "export <name>",
		Short: "Export MCP proxy as an apply document",
		Long: "Print an MCP proxy that calls a URL as an McpProxy document followed by one McpProxyScope document per scope. " +
			"The proxy of an MCP server is exported with its server (amctl mcp-server export)." + cmdutil.ExportNotes,
		Example: "  amctl mcp-proxy export github-mcp > github-mcp.yaml",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The org comes from the token, so --org is ignored.
			opts.Scope = f.Scope("", "")
			opts.Name = args[0]
			return runExport(cmd.Context(), opts)
		},
	}
	return cmd
}

func runExport(ctx context.Context, o *ExportOptions) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	return cmdutil.RunExport(ctx, o.IO, o.Scope, o.Client, "MCP proxy", o.Name,
		func(ctx context.Context, c *amsvc.ClientWithResponses) (export.Result, error) {
			return export.McpProxy(ctx, c, o.Name)
		})
}
