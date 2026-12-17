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

package mcpserver

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
	"github.com/wso2/agent-manager/cli/pkg/tableprinter"
)

// pageSize is how many items each list request asks for.
const pageSize = 100

// Options carries the list and show commands' dependencies.
type Options struct {
	IO     *iostreams.IOStreams
	Client func(context.Context) (*amsvc.ClientWithResponses, error)
	Scope  render.Scope
	Name   string
	// Project and AllProjects choose the list: the org's servers alone, with
	// one project's, or with every project's.
	Project     string
	AllProjects bool
}

// NewListCmd builds "mcp-server list".
func NewListCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &Options{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the MCP servers in your organization",
		Long: "List the organization's MCP servers. With --project, that project's servers are listed too; " +
			"with --all-projects, every project's.",
		Example: "  amctl mcp-server list\n  amctl mcp-server list --project shop\n  amctl mcp-server list --all-projects",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The org comes from the token, so --org is ignored.
			opts.Scope = f.Scope("", opts.Project)
			return runList(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Project, "project", "", "Also list this project's servers")
	cmd.Flags().BoolVar(&opts.AllProjects, "all-projects", false, "Also list every project's servers")
	cmd.MarkFlagsMutuallyExclusive("project", "all-projects")
	return cmd
}

func runList(ctx context.Context, o *Options) error {
	client, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	all, err := listAll(ctx, client, o.Project, o.AllProjects)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if o.IO.JSON {
		n := int32(len(all))
		zero := int32(0)
		return render.JSONSuccess(o.IO, o.Scope, amsvc.MCPServerListResponse{Count: &n, List: all,
			Pagination: &amsvc.Pagination{Limit: &n, Offset: &zero, Total: &n}})
	}
	if len(all) == 0 {
		return render.EmptyList(o.IO, "No MCP servers found.")
	}
	cs := o.IO.ColorScheme()
	tp := tableprinter.New(o.IO, "NAME", "DISPLAY NAME", "PROJECT", "URL", "CREATED")
	for _, s := range all {
		tp.AddField(s.Metadata.Name, tableprinter.WithColor(cs.Bold))
		tp.AddField(s.Spec.DisplayName)
		tp.AddField(orDash(projectOf(s.Metadata.Annotations)))
		tp.AddField(s.Spec.Upstream.Url)
		tp.AddField(cmdutil.DateOf(s.Metadata.CreationTimestamp), tableprinter.WithColor(cs.Gray))
		tp.EndRow()
	}
	return tp.Render()
}

// listAll reads every page of the org's MCP servers, with project's or, with
// allProjects, every project's.
func listAll(ctx context.Context, c *amsvc.ClientWithResponses, project string, allProjects bool) ([]amsvc.McpServerDocument, error) {
	all := []amsvc.McpServerDocument{}
	limit := int32(pageSize)
	for offset := int32(0); ; offset += limit {
		off := offset
		params := &amsvc.ListMCPServersParams{Limit: &limit, Offset: &off}
		if project != "" {
			params.Project = &project
		}
		if allProjects {
			params.AllProjects = &allProjects
		}
		resp, err := c.ListMCPServersWithResponse(ctx, params)
		if err != nil {
			return nil, clierr.Newf(clierr.Transport, "%v", err)
		}
		if resp.JSON200 == nil {
			return nil, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON500))
		}
		all = append(all, resp.JSON200.List...)
		if int32(len(resp.JSON200.List)) < limit {
			return all, nil
		}
	}
}

// ShowResult is the --json payload of show.
type ShowResult struct {
	Server *amsvc.McpServerDocument `json:"server"`
	// UsedBy names the MCP proxy that fronts the server: at most one, named
	// after the server.
	UsedBy []string `json:"usedBy"`
	// Warning says why UsedBy is missing (the AI Gateway is off).
	Warning string `json:"warning,omitempty"`
}

// NewShowCmd builds "mcp-server show".
func NewShowCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &Options{IO: f.IOStreams, Client: f.AIGateway}
	return &cobra.Command{
		Use:     "show <name>",
		Short:   "Show an MCP server and the proxies that use it",
		Example: "  amctl mcp-server show github",
		Args:    cobra.ExactArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return cmdutil.CompleteMCPServers(cmd, f), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Name = args[0]
			return runShow(cmd.Context(), opts)
		},
	}
}

func runShow(ctx context.Context, o *Options) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	client, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	resp, err := client.GetMCPServerWithResponse(ctx, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
	}
	if resp.JSON200 == nil {
		return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500)))
	}
	res := ShowResult{Server: resp.JSON200, UsedBy: []string{}}
	res.UsedBy, err = proxiesUsing(ctx, client, o.Name)
	if err != nil {
		if ce, ok := err.(clierr.CLIError); !ok || ce.Code != clierr.FeatureUnavailable {
			return render.Error(o.IO, o.Scope, err)
		}
		res.UsedBy = []string{}
		res.Warning = "AI Gateway is disabled; the proxies using this server are unavailable"
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, res)
	}
	printShow(o.IO, res)
	return nil
}

// proxiesUsing names the proxies that front the server. A server's proxy is named after it, so that name is read
// first; a proxy made before that rule has a name of its own, so when there is none by the server's name, every
// proxy is listed, across projects, and those fronting the server are kept, sorted.
func proxiesUsing(ctx context.Context, c *amsvc.ClientWithResponses, name string) ([]string, error) {
	resp, err := c.GetMCPProxyWithResponse(ctx, name)
	if err != nil {
		return nil, clierr.Newf(clierr.Transport, "%v", err)
	}
	if resp.JSON200 != nil {
		if s := resp.JSON200.Spec.McpServer; s != nil && *s == name {
			return []string{name}, nil
		}
	} else if resp.StatusCode() != http.StatusNotFound {
		return nil, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON500))
	}
	out := []string{}
	limit, all := int32(pageSize), true
	for offset := int32(0); ; offset += limit {
		off := offset
		list, err := c.ListMCPProxiesWithResponse(ctx, &amsvc.ListMCPProxiesParams{AllProjects: &all, Limit: &limit, Offset: &off})
		if err != nil {
			return nil, clierr.Newf(clierr.Transport, "%v", err)
		}
		if list.JSON200 == nil {
			return nil, cmdutil.ErrorFromServer(list.HTTPResponse, cmdutil.FirstNonNil(list.JSON400, list.JSON401, list.JSON404, list.JSON500))
		}
		for _, p := range list.JSON200.List {
			if p.Spec.McpServer != nil && *p.Spec.McpServer == name {
				out = append(out, p.Metadata.Name)
			}
		}
		if int32(len(list.JSON200.List)) < limit {
			break
		}
	}
	sort.Strings(out)
	return out, nil
}

func printShow(ios *iostreams.IOStreams, r ShowResult) {
	w, cs := ios.Out, ios.ColorScheme()
	s := r.Server
	fmt.Fprintf(w, "name:           %s\n", cs.Bold(s.Metadata.Name))
	fmt.Fprintf(w, "display name:   %s\n", s.Spec.DisplayName)
	if s.Spec.Description != nil && *s.Spec.Description != "" {
		fmt.Fprintf(w, "description:    %s\n", *s.Spec.Description)
	}
	fmt.Fprintf(w, "project:        %s\n", orDash(projectOf(s.Metadata.Annotations)))
	fmt.Fprintf(w, "url:            %s\n", s.Spec.Upstream.Url)
	fmt.Fprintf(w, "auth:           %s\n", cmdutil.AuthSummary(s.Spec.Upstream.Auth))
	versions := "-"
	if s.Spec.McpSpecVersions != nil && len(*s.Spec.McpSpecVersions) > 0 {
		versions = strings.Join(*s.Spec.McpSpecVersions, ", ")
	}
	fmt.Fprintf(w, "spec versions:  %s\n", versions)
	fmt.Fprintf(w, "tools:          %s\n", toolNames(s.Spec.Tools))
	fmt.Fprintf(w, "created:        %s\n", cs.Gray(cmdutil.DateOf(s.Metadata.CreationTimestamp)))
	if r.Warning != "" {
		fmt.Fprintf(ios.ErrOut, "! %s\n", r.Warning)
		return
	}
	used := "none"
	if len(r.UsedBy) > 0 {
		used = strings.Join(r.UsedBy, ", ")
	}
	fmt.Fprintf(w, "proxy:          %s\n", used)
}

// projectOf is the project a server's project-id annotation names, or "" for
// an org server.
func projectOf(ann *map[string]string) string {
	if ann == nil {
		return ""
	}
	return (*ann)[apply.AnnotationProject]
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// toolNames lists the tools' names, or "none".
func toolNames(tools *[]map[string]any) string {
	if tools == nil || len(*tools) == 0 {
		return "none"
	}
	var names []string
	for _, t := range *tools {
		if n, ok := t["name"].(string); ok && n != "" {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return fmt.Sprintf("%d (unnamed)", len(*tools))
	}
	return strings.Join(names, ", ")
}
