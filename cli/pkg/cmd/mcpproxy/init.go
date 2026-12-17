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
	"net/url"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/apply/scaffold"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// InitOptions carries the init command's flags and output.
type InitOptions struct {
	IO      *iostreams.IOStreams
	Scope   render.Scope
	Name    string
	URL     string
	Project string
	Dir     string
}

// NewInitCmd builds "mcp-proxy init", which writes a starter folder for
// `amctl apply -f`. It is offline: no login and no request.
func NewInitCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &InitOptions{IO: f.IOStreams}
	cmd := &cobra.Command{
		Use:   "init <name>",
		Short: "Create a starter folder for an MCP proxy that calls a URL",
		Long: "Create a starter folder for an MCP proxy that calls an MCP server's URL. " +
			"To front an MCP server you manage, add spec.mcpProxy to its McpServer file instead (amctl mcp-server init).",
		Example: "  amctl mcp-proxy init weather --url https://mcp.example.com/mcp\n  amctl mcp-proxy init weather --url https://mcp.example.com/mcp --project shop",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.Scope = f.Scope("", "")
			return runInit(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.URL, "url", "", "URL of the MCP server the proxy calls (required)")
	cmd.Flags().StringVar(&opts.Project, "project", "", "Project the proxy belongs to (default: the organization)")
	cmd.Flags().StringVar(&opts.Dir, "dir", "", "Folder to create (default ./<name>)")
	_ = cmd.MarkFlagRequired("url")
	return cmd
}

// runInit takes ctx like every runX, though init makes no request.
func runInit(_ context.Context, o *InitOptions) error {
	if err := cmdutil.ValidateProxyHandle("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if u, err := url.Parse(o.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Validation, "--url must be an http or https URL, got %q", o.URL))
	}
	return cmdutil.RunInit(o.IO, o.Scope, o.Name, o.Dir, scaffold.McpProxy(o.Name, o.URL, o.Project))
}
