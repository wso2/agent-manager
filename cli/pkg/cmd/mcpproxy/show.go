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
	"fmt"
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

// pageSize is how many proxies each list request asks for.
const pageSize = 100

// Options carries the list and show commands' dependencies.
type Options struct {
	IO     *iostreams.IOStreams
	Client func(context.Context) (*amsvc.ClientWithResponses, error)
	Scope  render.Scope
	Name   string
	// Project and AllProjects choose the list: the org's proxies alone, with
	// one project's, or with every project's.
	Project     string
	AllProjects bool
}

// NewListCmd builds "mcp-proxy list".
func NewListCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &Options{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the organization's MCP proxies",
		Long: "List the organization's MCP proxies. With --project, that project's proxies are listed too; " +
			"with --all-projects, every project's.",
		Example: "  amctl mcp-proxy list\n  amctl mcp-proxy list --project shop\n  amctl mcp-proxy list --all-projects",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The org comes from the token, so --org is ignored.
			opts.Scope = f.Scope("", opts.Project)
			return runList(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Project, "project", "", "Also list this project's proxies")
	cmd.Flags().BoolVar(&opts.AllProjects, "all-projects", false, "Also list every project's proxies")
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
		return render.JSONSuccess(o.IO, o.Scope, amsvc.MCPProxyListResponse{Count: &n, List: all,
			Pagination: &amsvc.Pagination{Limit: &n, Offset: &zero, Total: &n}})
	}
	if len(all) == 0 {
		return render.EmptyList(o.IO, "No MCP proxies found.")
	}
	cs := o.IO.ColorScheme()
	tp := tableprinter.New(o.IO, "NAME", "DISPLAY NAME", "PROJECT", "SOURCE", "CONTEXT", "CREATED")
	for _, p := range all {
		tp.AddField(p.Metadata.Name, tableprinter.WithColor(cs.Bold))
		tp.AddField(p.Spec.DisplayName)
		tp.AddField(orDash(projectOf(p.Metadata.Annotations)))
		tp.AddField(sourceOf(p.Spec))
		tp.AddField(contextOf(p.Spec.Context))
		tp.AddField(cmdutil.DateOf(p.Metadata.CreationTimestamp), tableprinter.WithColor(cs.Gray))
		tp.EndRow()
	}
	return tp.Render()
}

// listAll reads every page of the org's MCP proxies, with project's or, with
// allProjects, every project's.
func listAll(ctx context.Context, c *amsvc.ClientWithResponses, project string, allProjects bool) ([]amsvc.McpProxyDocument, error) {
	all := []amsvc.McpProxyDocument{}
	limit := int32(pageSize)
	for offset := int32(0); ; offset += limit {
		off := offset
		params := &amsvc.ListMCPProxiesParams{Limit: &limit, Offset: &off}
		if project != "" {
			params.Project = &project
		}
		if allProjects {
			params.AllProjects = &allProjects
		}
		resp, err := c.ListMCPProxiesWithResponse(ctx, params)
		if err != nil {
			return nil, clierr.Newf(clierr.Transport, "%v", err)
		}
		if resp.JSON200 == nil {
			return nil, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500))
		}
		all = append(all, resp.JSON200.List...)
		if int32(len(resp.JSON200.List)) < limit {
			return all, nil
		}
	}
}

// ShowResult is the --json payload of show.
type ShowResult struct {
	Proxy  *amsvc.McpProxyDocument       `json:"proxy"`
	Scopes []amsvc.McpProxyScopeDocument `json:"scopes"`
}

// NewShowCmd builds "mcp-proxy show".
func NewShowCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &Options{IO: f.IOStreams, Client: f.AIGateway}
	return &cobra.Command{
		Use:     "show <name>",
		Short:   "Show an MCP proxy, where it is deployed and its scopes",
		Example: "  amctl mcp-proxy show github-proxy",
		Args:    cobra.ExactArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return cmdutil.CompleteMCPProxies(cmd, f), cobra.ShellCompDirectiveNoFileComp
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
	resp, err := client.GetMCPProxyWithResponse(ctx, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
	}
	if resp.JSON200 == nil {
		return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500)))
	}
	sc, err := client.ListMCPProxyScopesWithResponse(ctx, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
	}
	if sc.JSON200 == nil {
		return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(sc.HTTPResponse, cmdutil.FirstNonNil(sc.JSON404)))
	}
	res := ShowResult{Proxy: resp.JSON200, Scopes: sc.JSON200.List}
	if res.Scopes == nil {
		res.Scopes = []amsvc.McpProxyScopeDocument{}
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, res)
	}
	return printShow(o.IO, res)
}

func printShow(ios *iostreams.IOStreams, r ShowResult) error {
	w, cs := ios.Out, ios.ColorScheme()
	p := r.Proxy
	fmt.Fprintf(w, "name:          %s\n", cs.Bold(p.Metadata.Name))
	fmt.Fprintf(w, "display name:  %s\n", p.Spec.DisplayName)
	if p.Spec.Description != nil && *p.Spec.Description != "" {
		fmt.Fprintf(w, "description:   %s\n", *p.Spec.Description)
	}
	project := projectOf(p.Metadata.Annotations)
	fmt.Fprintf(w, "project:       %s\n", orDash(project))
	if p.Spec.McpServer != nil && *p.Spec.McpServer != "" {
		fmt.Fprintf(w, "mcp server:    %s\n", *p.Spec.McpServer)
	} else if p.Spec.Upstream != nil {
		fmt.Fprintf(w, "url:           %s\n", p.Spec.Upstream.Url)
		fmt.Fprintf(w, "auth:          %s\n", cmdutil.AuthSummary(p.Spec.Upstream.Auth))
	}
	fmt.Fprintf(w, "context:       %s\n", contextOf(p.Spec.Context))
	fmt.Fprintf(w, "version:       %s\n", p.Spec.Version)
	fmt.Fprintf(w, "in catalog:    %s\n", cmdutil.YesNo(p.Spec.InCatalog, true))
	fmt.Fprintf(w, "created:       %s\n", cs.Gray(cmdutil.DateOf(p.Metadata.CreationTimestamp)))
	fmt.Fprintf(w, "scopes:        %s\n", scopeNames(r.Scopes))
	var gws []amsvc.DeploymentSummary
	if p.Status != nil && p.Status.Gateways != nil {
		gws = *p.Status.Gateways
	}
	if len(gws) == 0 {
		fmt.Fprintln(w, "gateways:      none")
		return nil
	}
	fmt.Fprintln(w)
	tp := tableprinter.New(ios, "GATEWAY", "STATUS", "URL")
	for _, g := range gws {
		tp.AddField(g.GatewayName)
		tp.AddField(string(g.Status))
		tp.AddField(invokeURL(p.Spec.Vhost, g.Vhost, project, p.Spec.Context))
		tp.EndRow()
	}
	return tp.Render()
}

// invokeURL is the address clients call the proxy at on a gateway, built the
// way the server builds it for agents: the proxy's own vhost if set, else the
// gateway's, with https added when there is no scheme, then the project's
// handle for a project proxy, the context and the "/mcp" route. It is "-" when
// neither vhost is known.
func invokeURL(proxyVhost, gatewayVhost *string, project string, ctx *string) string {
	base := trimmed(gatewayVhost)
	if v := trimmed(proxyVhost); v != "" {
		base = v
	}
	if base == "" {
		return "-"
	}
	if !strings.Contains(base, "://") {
		base = "https://" + base
	}
	path := "/mcp"
	if c := strings.Trim(trimmed(ctx), "/"); c != "" {
		path = "/" + c + "/mcp"
	}
	if project != "" {
		path = "/" + project + path
	}
	return strings.TrimRight(base, "/") + path
}

// projectOf is the project a proxy's project-id annotation names, or "" for an
// org proxy.
func projectOf(ann *map[string]string) string {
	if ann == nil {
		return ""
	}
	return (*ann)[apply.AnnotationProject]
}

// sourceOf is what a proxy calls: its MCP server, its URL, or "-" for one an
// agent published.
func sourceOf(s amsvc.McpProxySpec) string {
	switch {
	case s.McpServer != nil && *s.McpServer != "":
		return "server " + *s.McpServer
	case s.Upstream != nil:
		return s.Upstream.Url
	}
	return "-"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func trimmed(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

// contextOf prints a proxy context; an absent one is "/".
func contextOf(c *string) string {
	if c == nil || *c == "" {
		return "/"
	}
	return *c
}

// scopeNames lists each scope with the tools it covers, or "none".
func scopeNames(scopes []amsvc.McpProxyScopeDocument) string {
	if len(scopes) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(scopes))
	for _, s := range scopes {
		name := s.Metadata.Name
		if s.Spec.Scope != nil && *s.Spec.Scope != "" {
			name = *s.Spec.Scope
		}
		if s.Spec.Tools != nil && len(*s.Spec.Tools) > 0 {
			name += " (" + strings.Join(*s.Spec.Tools, ", ") + ")"
		}
		parts = append(parts, name)
	}
	return strings.Join(parts, "; ")
}
