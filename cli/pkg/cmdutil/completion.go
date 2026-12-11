// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

const completionTimeout = 2 * time.Second

// userCacheDir is overridable in tests. Defaults to os.UserCacheDir which
// returns the platform-native cache dir (~/.cache on Linux, ~/Library/Caches
// on macOS).
var userCacheDir = os.UserCacheDir

// CompleteInstances returns sorted instance names from local config.
// Returns nil if config can't be loaded. No API calls.
func CompleteInstances(f *Factory) []string {
	cfg, err := f.Config()
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(cfg.Instances))
	for name := range cfg.Instances {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// logCompletionErr appends one line to <userCacheDir>/amctl/completion.log
// when AMCTL_COMPLETION_DEBUG=1. Silent and best-effort: any IO error is
// ignored so a broken log path never disrupts a TAB completion.
func logCompletionErr(op string, kv map[string]string, err error) {
	if err == nil || os.Getenv("AMCTL_COMPLETION_DEBUG") != "1" {
		return
	}
	cacheDir, cerr := userCacheDir()
	if cerr != nil {
		return
	}
	dir := filepath.Join(cacheDir, "amctl")
	if mkerr := os.MkdirAll(dir, 0o700); mkerr != nil {
		return
	}
	logPath := filepath.Join(dir, "completion.log")
	f, oerr := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if oerr != nil {
		return
	}
	defer f.Close()

	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+kv[k])
	}
	pairs := strings.Join(parts, " ")
	if pairs != "" {
		pairs = " " + pairs
	}
	fmt.Fprintf(f, "%s %s%s err=%v\n", time.Now().UTC().Format(time.RFC3339), op, pairs, err)
}

// CompleteProjects returns sorted project names in the resolved org.
// Org resolution follows ResolveOrgProject(cmd, true, false): --org flag,
// then instance.CurrentOrg. Returns nil if org cannot be resolved or on
// any API error.
func CompleteProjects(cmd *cobra.Command, f *Factory) []string {
	org, _, err := f.ResolveOrgProject(cmd, true, false)
	if err != nil {
		logCompletionErr("CompleteProjects", nil, err)
		return nil
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr("CompleteProjects", map[string]string{"org": org}, err)
		return nil
	}
	resp, err := client.ListProjectsWithResponse(ctx, org, &amsvc.ListProjectsParams{})
	if err != nil {
		logCompletionErr("CompleteProjects", map[string]string{"org": org}, err)
		return nil
	}
	if resp.JSON200 == nil {
		logCompletionErr("CompleteProjects", map[string]string{"org": org}, fmt.Errorf("status %d", resp.StatusCode()))
		return nil
	}
	out := make([]string, 0, len(resp.JSON200.Projects))
	for _, p := range resp.JSON200.Projects {
		out = append(out, p.Name)
	}
	sort.Strings(out)
	return out
}

// CompleteAgents returns sorted agent names in the resolved (org, project).
// Both org and project must be resolvable; otherwise returns nil.
func CompleteAgents(cmd *cobra.Command, f *Factory) []string {
	return completeAgentsFiltered(cmd, f, nil)
}

// IsBuildable returns true if the agent supports build operations.
// Only internally-provisioned agents can be built.
func IsBuildable(agent amsvc.AgentResponse) bool {
	return agent.Provisioning.Type == amsvc.ProvisioningTypeInternal
}

// CompleteBuildableAgents returns sorted names of agents that support builds
// (provisioning type "internal"). Used by build subcommands for tab-complete.
func CompleteBuildableAgents(cmd *cobra.Command, f *Factory) []string {
	return completeAgentsFiltered(cmd, f, IsBuildable)
}

func completeAgentsFiltered(cmd *cobra.Command, f *Factory, filter func(amsvc.AgentResponse) bool) []string {
	const op = "completeAgentsFiltered"
	org, proj, err := f.ResolveOrgProject(cmd, true, true)
	if err != nil {
		logCompletionErr(op, nil, err)
		return nil
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj}, err)
		return nil
	}
	resp, err := client.ListAgentsWithResponse(ctx, org, proj, &amsvc.ListAgentsParams{})
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj}, err)
		return nil
	}
	if resp.JSON200 == nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj}, fmt.Errorf("status %d", resp.StatusCode()))
		return nil
	}
	out := make([]string, 0, len(resp.JSON200.Agents))
	for _, a := range resp.JSON200.Agents {
		if filter == nil || filter(a) {
			out = append(out, a.Name)
		}
	}
	sort.Strings(out)
	return out
}

// CompleteBuilds returns build names for the given agent in the resolved
// (org, project). The API addresses builds by BuildName (the optional
// BuildId UUID is not a routable handle), so completion returns BuildName.
// Returns nil on any error or if scope can't be resolved. Capped at 50
// results to keep tab completion snappy.
func CompleteBuilds(cmd *cobra.Command, f *Factory, agentName string) []string {
	if agentName == "" {
		return nil
	}
	org, proj, err := f.ResolveOrgProject(cmd, true, true)
	if err != nil {
		logCompletionErr("CompleteBuilds", map[string]string{"agent": agentName}, err)
		return nil
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr("CompleteBuilds", map[string]string{"org": org, "project": proj, "agent": agentName}, err)
		return nil
	}
	limit := 50
	resp, err := client.GetAgentBuildsWithResponse(ctx, org, proj, agentName, &amsvc.GetAgentBuildsParams{Limit: &limit})
	if err != nil {
		logCompletionErr("CompleteBuilds", map[string]string{"org": org, "project": proj, "agent": agentName}, err)
		return nil
	}
	if resp.JSON200 == nil {
		logCompletionErr("CompleteBuilds", map[string]string{"org": org, "project": proj, "agent": agentName}, fmt.Errorf("status %d", resp.StatusCode()))
		return nil
	}
	out := make([]string, 0, len(resp.JSON200.Builds))
	for _, b := range resp.JSON200.Builds {
		out = append(out, b.BuildName)
	}
	sort.Strings(out)
	return out
}

// CompleteBuildWithAgentContext provides tab-completions for commands that take
// an optional [agent] followed by a <build-name>. When a linked-context agent
// exists, positional args shift: arg0 becomes the build name instead of the
// agent.
func CompleteBuildWithAgentContext(cmd *cobra.Command, f *Factory, args []string) ([]string, cobra.ShellCompDirective) {
	switch len(args) {
	case 0:
		agent, _, err := f.ResolveAgent(nil)
		if err == nil {
			return CompleteBuilds(cmd, f, agent), cobra.ShellCompDirectiveNoFileComp
		}
		return CompleteBuildableAgents(cmd, f), cobra.ShellCompDirectiveNoFileComp
	case 1:
		if _, _, err := f.ResolveAgent(nil); err == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return CompleteBuilds(cmd, f, args[0]), cobra.ShellCompDirectiveNoFileComp
	}
	return nil, cobra.ShellCompDirectiveNoFileComp
}

// CompleteLLMProviders returns sorted LLM provider handles in the resolved org.
// Org resolution follows ResolveOrgProject(cmd, true, false). Returns nil if org
// cannot be resolved or on any API error.
func CompleteLLMProviders(cmd *cobra.Command, f *Factory) []string {
	const op = "CompleteLLMProviders"
	org, _, err := f.ResolveOrgProject(cmd, true, false)
	if err != nil {
		logCompletionErr(op, nil, err)
		return nil
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	resp, err := client.ListLLMProvidersWithResponse(ctx, org, &amsvc.ListLLMProvidersParams{})
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	if resp.JSON200 == nil {
		logCompletionErr(op, map[string]string{"org": org}, fmt.Errorf("status %d", resp.StatusCode()))
		return nil
	}
	out := make([]string, 0, len(resp.JSON200.Providers))
	for _, p := range resp.JSON200.Providers {
		out = append(out, p.Id)
	}
	sort.Strings(out)
	return out
}

// CompleteLLMProviderTemplates returns sorted LLM provider template handles in
// the resolved org (including built-in system templates). Returns nil if org
// cannot be resolved or on any API error.
func CompleteLLMProviderTemplates(cmd *cobra.Command, f *Factory) []string {
	const op = "CompleteLLMProviderTemplates"
	org, _, err := f.ResolveOrgProject(cmd, true, false)
	if err != nil {
		logCompletionErr(op, nil, err)
		return nil
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	resp, err := client.ListLLMProviderTemplatesWithResponse(ctx, org, &amsvc.ListLLMProviderTemplatesParams{})
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	if resp.JSON200 == nil {
		logCompletionErr(op, map[string]string{"org": org}, fmt.Errorf("status %d", resp.StatusCode()))
		return nil
	}
	out := make([]string, 0, len(resp.JSON200.Templates))
	for _, t := range resp.JSON200.Templates {
		out = append(out, t.Id)
	}
	sort.Strings(out)
	return out
}

// CompleteGateways returns sorted gateway names in the resolved org, each
// annotated with its UUID and placement role. Org resolution follows
// ResolveOrgProject(cmd, true, false). Returns nil if org cannot be resolved or on
// any API error.
//
// Status is not filtered: the server's placement candidate set is not
// liveness-filtered, so completing only ACTIVE gateways would hide values the
// server accepts.
func CompleteGateways(cmd *cobra.Command, f *Factory) []string {
	const op = "CompleteGateways"
	org, _, err := f.ResolveOrgProject(cmd, true, false)
	if err != nil {
		logCompletionErr(op, nil, err)
		return nil
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	// A partial result is kept: paging the whole org can outrun completionTimeout,
	// and the gateways already gathered complete better than an empty list.
	gateways, err := ListAllGateways(ctx, client, org)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		if len(gateways) == 0 {
			return nil
		}
	}
	out := make([]string, 0, len(gateways))
	for _, g := range gateways {
		out = append(out, fmt.Sprintf("%s\t%s (%s)", g.Name, g.Uuid, g.GatewayType))
	}
	sort.Strings(out)
	return out
}

// CompleteOrgs returns sorted organization names. Returns nil on any error
// (no instance, network, server). Times out at 2s.
func CompleteOrgs(cmd *cobra.Command, f *Factory) []string {
	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr("CompleteOrgs", nil, err)
		return nil
	}
	resp, err := client.ListOrganizationsWithResponse(ctx, &amsvc.ListOrganizationsParams{})
	if err != nil {
		logCompletionErr("CompleteOrgs", nil, err)
		return nil
	}
	if resp.JSON200 == nil {
		logCompletionErr("CompleteOrgs", nil, fmt.Errorf("status %d", resp.StatusCode()))
		return nil
	}
	out := make([]string, 0, len(resp.JSON200.Organizations))
	for _, org := range resp.JSON200.Organizations {
		out = append(out, org.Name)
	}
	sort.Strings(out)
	return out
}

// CompleteAgentArg completes an optional [agent] positional with the project's
// agents. Once an agent has been typed it suggests nothing, so the completion
// does not repeat itself for the arguments that follow.
func CompleteAgentArg(f *Factory) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return CompleteAgents(cmd, f), cobra.ShellCompDirectiveNoFileComp
	}
}

const (
	// completionPageLimit is the page size used when collecting completion
	// values. The API caps a page at 100 and defaults to 20, so the default
	// would silently hide every value past the first page.
	completionPageLimit = 100
	// completionMaxItems bounds how many values one completion collects, so a
	// huge org cannot make tab completion crawl.
	completionMaxItems = 500
)

// collectPages walks offset-paged list endpoints until a short page comes back
// or completionMaxItems is reached. page returns the items of one page; the
// caller turns them into the values it completes.
func collectPages[T any](fetch func(offset, limit int) ([]T, error)) ([]T, error) {
	var out []T
	for offset := 0; len(out) < completionMaxItems; {
		page, err := fetch(offset, completionPageLimit)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		offset += len(page)
		if len(page) < completionPageLimit {
			break
		}
	}
	return out, nil
}

// CompleteMCPProxies returns sorted MCP proxy handles available in the resolved
// (org, project), including the project's own read-only proxies, matching what
// the proxy binding commands accept. Returns nil if the scope cannot be
// resolved or on any API error.
func CompleteMCPProxies(cmd *cobra.Command, f *Factory) []string {
	const op = "CompleteMCPProxies"
	org, proj, err := f.ResolveOrgProject(cmd, true, true)
	if err != nil {
		logCompletionErr(op, nil, err)
		return nil
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj}, err)
		return nil
	}
	proxies, err := collectPages(func(offset, limit int) ([]amsvc.MCPProxyListItem, error) {
		pageLimit, pageOffset := int32(limit), int32(offset)
		resp, err := client.ListMCPProxiesWithResponse(ctx, org, &amsvc.ListMCPProxiesParams{
			Project: &proj,
			Limit:   &pageLimit,
			Offset:  &pageOffset,
		})
		if err != nil {
			return nil, err
		}
		if resp.JSON200 == nil {
			return nil, fmt.Errorf("status %d", resp.StatusCode())
		}
		return resp.JSON200.List, nil
	})
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj}, err)
		return nil
	}
	out := make([]string, 0, len(proxies))
	for _, p := range proxies {
		// id is the proxy's unique handle; name is the human-readable label and
		// the binding commands resolve the proxy by handle only.
		if p.Id != nil && *p.Id != "" {
			out = append(out, *p.Id)
		}
	}
	sort.Strings(out)
	return out
}

// CompleteEnvironments returns sorted environment names in the resolved org.
// Returns nil if the org cannot be resolved or on any API error.
func CompleteEnvironments(cmd *cobra.Command, f *Factory) []string {
	const op = "CompleteEnvironments"
	org, _, err := f.ResolveOrgProject(cmd, true, false)
	if err != nil {
		logCompletionErr(op, nil, err)
		return nil
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	envs, err := collectPages(func(offset, limit int) ([]amsvc.Environment, error) {
		pageLimit, pageOffset := int32(limit), int32(offset)
		resp, err := client.ListEnvironmentsWithResponse(ctx, org, &amsvc.ListEnvironmentsParams{
			Limit:  &pageLimit,
			Offset: &pageOffset,
		})
		if err != nil {
			return nil, err
		}
		if resp.JSON200 == nil {
			return nil, fmt.Errorf("status %d", resp.StatusCode())
		}
		return *resp.JSON200, nil
	})
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	out := make([]string, 0, len(envs))
	for _, e := range envs {
		if e.Name != "" {
			out = append(out, e.Name)
		}
	}
	sort.Strings(out)
	return out
}

// CompleteAgentMCPConfigs returns sorted names of the resolved agent's MCP
// configurations, for the --name flag of the commands that act on one. The
// agent comes from args[0] when present, otherwise from the linked context,
// matching the commands that take an optional [agent] positional.
func CompleteAgentMCPConfigs(cmd *cobra.Command, f *Factory, args []string) []string {
	return completeAgentConfigs(cmd, f, args, func(ctx context.Context, client *amsvc.ClientWithResponses, org, proj, agent string) ([]string, error) {
		configs, err := collectPages(func(offset, limit int) ([]amsvc.AgentModelConfigListItem, error) {
			resp, err := client.ListAgentMCPConfigsWithResponse(ctx, org, proj, agent, &amsvc.ListAgentMCPConfigsParams{
				Limit:  &limit,
				Offset: &offset,
			})
			if err != nil {
				return nil, err
			}
			if resp.JSON200 == nil {
				return nil, fmt.Errorf("status %d", resp.StatusCode())
			}
			return resp.JSON200.Configs, nil
		})
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(configs))
		for _, c := range configs {
			if c.Type == "mcp" && c.Name != "" {
				names = append(names, c.Name)
			}
		}
		return names, nil
	})
}

// CompleteAgentLLMConfigs returns sorted names of the resolved agent's LLM
// configurations. It reads the model-configs endpoint, which returns only
// LLM-typed configurations. Agent resolution matches CompleteAgentMCPConfigs.
func CompleteAgentLLMConfigs(cmd *cobra.Command, f *Factory, args []string) []string {
	return completeAgentConfigs(cmd, f, args, func(ctx context.Context, client *amsvc.ClientWithResponses, org, proj, agent string) ([]string, error) {
		configs, err := collectPages(func(offset, limit int) ([]amsvc.AgentModelConfigListItem, error) {
			resp, err := client.ListAgentModelConfigsWithResponse(ctx, org, proj, agent, &amsvc.ListAgentModelConfigsParams{
				Limit:  &limit,
				Offset: &offset,
			})
			if err != nil {
				return nil, err
			}
			if resp.JSON200 == nil {
				return nil, fmt.Errorf("status %d", resp.StatusCode())
			}
			return resp.JSON200.Configs, nil
		})
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(configs))
		for _, c := range configs {
			if c.Name != "" {
				names = append(names, c.Name)
			}
		}
		return names, nil
	})
}

// completeAgentConfigs resolves the agent the command will act on and returns
// the sorted configuration names that fetch supplies. The two list endpoints
// are typed server-side, so each caller picks its own.
func completeAgentConfigs(
	cmd *cobra.Command,
	f *Factory,
	args []string,
	fetch func(context.Context, *amsvc.ClientWithResponses, string, string, string) ([]string, error),
) []string {
	const op = "completeAgentConfigs"
	org, proj, err := f.ResolveOrgProject(cmd, true, true)
	if err != nil {
		logCompletionErr(op, nil, err)
		return nil
	}
	agent, _, err := f.ResolveAgent(args)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj}, err)
		return nil
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj, "agent": agent}, err)
		return nil
	}
	names, err := fetch(ctx, client, org, proj, agent)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj, "agent": agent}, err)
		return nil
	}
	sort.Strings(names)
	return names
}
