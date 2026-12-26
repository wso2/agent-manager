// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

const (
	completionTimeout   = 2 * time.Second
	completionPageLimit = 100
)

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

// CompleteEnvironments returns sorted environment names in the resolved org,
// paging through all results within completionTimeout. If a later page fails,
// names already gathered are still returned. Org resolution follows
// ResolveOrgProject(cmd, true, false). Returns nil if org cannot be resolved
// or the first request fails.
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

	var out []string
	limit := int32(completionPageLimit)
	for offset := int32(0); ; {
		resp, err := client.ListEnvironmentsWithResponse(ctx, org, &amsvc.ListEnvironmentsParams{
			Limit:  &limit,
			Offset: &offset,
		})
		if err != nil {
			logCompletionErr(op, map[string]string{"org": org}, err)
			if len(out) == 0 {
				return nil
			}
			break
		}
		if resp.JSON200 == nil {
			logCompletionErr(op, map[string]string{"org": org}, fmt.Errorf("status %d", resp.StatusCode()))
			if len(out) == 0 {
				return nil
			}
			break
		}
		envs := *resp.JSON200
		for _, e := range envs {
			out = append(out, e.Name)
		}
		offset += int32(len(envs))
		if len(envs) < int(limit) {
			break
		}
	}
	sort.Strings(out)
	return out
}

// CompleteMCPProxies returns sorted MCP proxy handles available in the resolved
// org, paging through all results within completionTimeout. When a project can
// also be resolved (via --project or linked context), project-owned proxies are
// included alongside org-level proxies. Partial results are kept if a later
// page fails. Returns nil if org cannot be resolved or the first request fails.
func CompleteMCPProxies(cmd *cobra.Command, f *Factory) []string {
	const op = "CompleteMCPProxies"
	org, proj, err := f.ResolveOrgProject(cmd, true, false)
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

	var out []string
	limit := int32(completionPageLimit)
	for offset := int32(0); ; {
		params := &amsvc.ListMCPProxiesParams{
			Limit:  &limit,
			Offset: &offset,
		}
		if proj != "" {
			params.Project = &proj
		}
		resp, err := client.ListMCPProxiesWithResponse(ctx, org, params)
		if err != nil {
			logCompletionErr(op, map[string]string{"org": org}, err)
			if len(out) == 0 {
				return nil
			}
			break
		}
		if resp.JSON200 == nil {
			logCompletionErr(op, map[string]string{"org": org}, fmt.Errorf("status %d", resp.StatusCode()))
			if len(out) == 0 {
				return nil
			}
			break
		}
		page := resp.JSON200.List
		for _, p := range page {
			if p.Id != nil && *p.Id != "" {
				out = append(out, *p.Id)
			}
		}
		offset += int32(len(page))
		total := resp.JSON200.Pagination.Count
		if len(page) == 0 || (total > 0 && int(offset) >= total) || (total == 0 && len(page) < int(limit)) {
			break
		}
	}
	sort.Strings(out)
	return out
}

type agentConfigPage struct {
	items []amsvc.AgentModelConfigListItem
	total int
}

// completeAgentConfigs pages through an agent's model/MCP configs, filters to
// configType, and returns sorted names. Partial results are kept if a later
// page fails within completionTimeout.
func completeAgentConfigs(
	cmd *cobra.Command,
	f *Factory,
	args []string,
	op, configType string,
	fetch func(ctx context.Context, client *amsvc.ClientWithResponses, org, proj, agent string, limit, offset int) (agentConfigPage, error),
) []string {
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
	if err := ValidatePathParam("agent name", agent); err != nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj, "agent": agent}, err)
		return nil
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()

	client, err := f.AgentManager(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj, "agent": agent}, err)
		return nil
	}

	var out []string
	limit := completionPageLimit
	for offset := 0; ; {
		page, err := fetch(ctx, client, org, proj, agent, limit, offset)
		if err != nil {
			logCompletionErr(op, map[string]string{"org": org, "project": proj, "agent": agent}, err)
			if len(out) == 0 {
				return nil
			}
			break
		}
		for _, c := range page.items {
			if c.Type == configType {
				out = append(out, c.Name)
			}
		}
		offset += len(page.items)
		if len(page.items) == 0 || (page.total > 0 && offset >= page.total) || (page.total == 0 && len(page.items) < limit) {
			break
		}
	}
	sort.Strings(out)
	return out
}

// CompleteAgentMCPConfigs returns sorted MCP configuration names for the
// resolved agent (from positional args or linked context). Filters to "mcp"
// configs because the underlying endpoint is shared across config types.
// Returns nil if scope or agent cannot be resolved or on any API error.
func CompleteAgentMCPConfigs(cmd *cobra.Command, f *Factory, args []string) []string {
	return completeAgentConfigs(cmd, f, args, "CompleteAgentMCPConfigs", "mcp",
		func(ctx context.Context, client *amsvc.ClientWithResponses, org, proj, agent string, limit, offset int) (agentConfigPage, error) {
			resp, err := client.ListAgentMCPConfigsWithResponse(ctx, org, proj, agent, &amsvc.ListAgentMCPConfigsParams{
				Limit:  &limit,
				Offset: &offset,
			})
			if err != nil {
				return agentConfigPage{}, err
			}
			if resp.JSON200 == nil {
				return agentConfigPage{}, fmt.Errorf("status %d", resp.StatusCode())
			}
			return agentConfigPage{items: resp.JSON200.Configs, total: resp.JSON200.Pagination.Count}, nil
		})
}

// CompleteAgentLLMConfigs returns sorted LLM configuration names for the
// resolved agent (from positional args or linked context). Filters to "llm"
// configs because the underlying endpoint is shared across config types.
// Returns nil if scope or agent cannot be resolved or on any API error.
func CompleteAgentLLMConfigs(cmd *cobra.Command, f *Factory, args []string) []string {
	return completeAgentConfigs(cmd, f, args, "CompleteAgentLLMConfigs", "llm",
		func(ctx context.Context, client *amsvc.ClientWithResponses, org, proj, agent string, limit, offset int) (agentConfigPage, error) {
			resp, err := client.ListAgentModelConfigsWithResponse(ctx, org, proj, agent, &amsvc.ListAgentModelConfigsParams{
				Limit:  &limit,
				Offset: &offset,
			})
			if err != nil {
				return agentConfigPage{}, err
			}
			if resp.JSON200 == nil {
				return agentConfigPage{}, fmt.Errorf("status %d", resp.StatusCode())
			}
			return agentConfigPage{items: resp.JSON200.Configs, total: resp.JSON200.Pagination.Count}, nil
		})
}
