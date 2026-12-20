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
	resp, err := client.ListProjectsWithResponse(ctx, &amsvc.ListProjectsParams{})
	if err != nil {
		logCompletionErr("CompleteProjects", map[string]string{"org": org}, err)
		return nil
	}
	if resp.JSON200 == nil {
		logCompletionErr("CompleteProjects", map[string]string{"org": org}, fmt.Errorf("status %d", resp.StatusCode()))
		return nil
	}
	out := make([]string, 0, len(resp.JSON200.List))
	for _, p := range resp.JSON200.List {
		out = append(out, p.Metadata.Name)
	}
	sort.Strings(out)
	return out
}

// IsRuntimeManaged returns true if the platform runs the agent, that is, the
// agent is internally provisioned.
func IsRuntimeManaged(agent amsvc.AgentDocument) bool {
	return string(agent.Spec.Provisioning.Type) == string(amsvc.Internal)
}

// CompleteAgents returns sorted agent names in the resolved (org, project).
// Both org and project must be resolvable; otherwise returns nil.
func CompleteAgents(cmd *cobra.Command, f *Factory) []string {
	const op = "CompleteAgents"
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
	resp, err := client.ListAgentsWithResponse(ctx, &amsvc.ListAgentsParams{Project: &proj})
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj}, err)
		return nil
	}
	if resp.JSON200 == nil {
		logCompletionErr(op, map[string]string{"org": org, "project": proj}, fmt.Errorf("status %d", resp.StatusCode()))
		return nil
	}
	out := make([]string, 0, len(resp.JSON200.List))
	for _, a := range resp.JSON200.List {
		out = append(out, a.Metadata.Name)
	}
	sort.Strings(out)
	return out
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

	client, err := f.AIGateway(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	resp, err := client.ListLLMProvidersWithResponse(ctx, &amsvc.ListLLMProvidersParams{})
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	if resp.JSON200 == nil {
		logCompletionErr(op, map[string]string{"org": org}, fmt.Errorf("status %d", resp.StatusCode()))
		return nil
	}
	out := make([]string, 0, len(resp.JSON200.List))
	for _, p := range resp.JSON200.List {
		out = append(out, p.Metadata.Name)
	}
	sort.Strings(out)
	return out
}

// CompleteMCPServers returns sorted MCP server names in the resolved org, from
// the first 100. Returns nil if org cannot be resolved or on any API error.
func CompleteMCPServers(cmd *cobra.Command, f *Factory) []string {
	return completeAIGatewayNames(cmd, f, "CompleteMCPServers", func(ctx context.Context, c *amsvc.ClientWithResponses) ([]string, error) {
		limit := int32(completionPageSize)
		resp, err := c.ListMCPServersWithResponse(ctx, &amsvc.ListMCPServersParams{Limit: &limit})
		if err != nil {
			return nil, err
		}
		if resp.JSON200 == nil {
			return nil, fmt.Errorf("status %d", resp.StatusCode())
		}
		out := make([]string, 0, len(resp.JSON200.List))
		for _, s := range resp.JSON200.List {
			out = append(out, s.Metadata.Name)
		}
		return out, nil
	})
}

// CompleteMCPProxies returns sorted MCP proxy names in the resolved org, from
// the first 100. Returns nil if org cannot be resolved or on any API error.
func CompleteMCPProxies(cmd *cobra.Command, f *Factory) []string {
	return completeAIGatewayNames(cmd, f, "CompleteMCPProxies", func(ctx context.Context, c *amsvc.ClientWithResponses) ([]string, error) {
		limit := int32(completionPageSize)
		// Handles are unique in the org, so every project's proxies complete too.
		all := true
		resp, err := c.ListMCPProxiesWithResponse(ctx, &amsvc.ListMCPProxiesParams{Limit: &limit, AllProjects: &all})
		if err != nil {
			return nil, err
		}
		if resp.JSON200 == nil {
			return nil, fmt.Errorf("status %d", resp.StatusCode())
		}
		out := make([]string, 0, len(resp.JSON200.List))
		for _, p := range resp.JSON200.List {
			out = append(out, p.Metadata.Name)
		}
		return out, nil
	})
}

// CompleteModels returns sorted Model handles in the resolved org, from the
// first 100. Returns nil if org cannot be resolved or on any API error.
func CompleteModels(cmd *cobra.Command, f *Factory) []string {
	return completeAIGatewayNames(cmd, f, "CompleteModels", func(ctx context.Context, c *amsvc.ClientWithResponses) ([]string, error) {
		limit := int32(completionPageSize)
		resp, err := c.ListModelsWithResponse(ctx, &amsvc.ListModelsParams{Limit: &limit})
		if err != nil {
			return nil, err
		}
		if resp.JSON200 == nil {
			return nil, fmt.Errorf("status %d", resp.StatusCode())
		}
		out := make([]string, 0, len(resp.JSON200.List))
		for _, m := range resp.JSON200.List {
			out = append(out, m.Metadata.Name)
		}
		return out, nil
	})
}

// CompleteModelEndpoints returns sorted model endpoint handles in the resolved
// org, the built-in openai included, from the first 100. Returns nil if org
// cannot be resolved or on any API error.
func CompleteModelEndpoints(cmd *cobra.Command, f *Factory) []string {
	return completeAIGatewayNames(cmd, f, "CompleteModelEndpoints", func(ctx context.Context, c *amsvc.ClientWithResponses) ([]string, error) {
		limit := int32(completionPageSize)
		resp, err := c.ListModelEndpointsWithResponse(ctx, &amsvc.ListModelEndpointsParams{Limit: &limit})
		if err != nil {
			return nil, err
		}
		if resp.JSON200 == nil {
			return nil, fmt.Errorf("status %d", resp.StatusCode())
		}
		out := make([]string, 0, len(resp.JSON200.List))
		for _, e := range resp.JSON200.List {
			out = append(out, e.Metadata.Name)
		}
		return out, nil
	})
}

// completionPageSize bounds how many names an MCP or Model completion asks for.
const completionPageSize = 100

// completeAIGatewayNames resolves the org, calls list with an AI Gateway
// client under the completion timeout, and returns the names sorted; any
// failure is logged and gives nil.
func completeAIGatewayNames(cmd *cobra.Command, f *Factory, op string,
	list func(context.Context, *amsvc.ClientWithResponses) ([]string, error)) []string {
	org, _, err := f.ResolveOrgProject(cmd, true, false)
	if err != nil {
		logCompletionErr(op, nil, err)
		return nil
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), completionTimeout)
	defer cancel()
	client, err := f.AIGateway(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	out, err := list(ctx, client)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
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

	client, err := f.AIGateway(ctx)
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	resp, err := client.ListLLMProviderTemplatesWithResponse(ctx, &amsvc.ListLLMProviderTemplatesParams{})
	if err != nil {
		logCompletionErr(op, map[string]string{"org": org}, err)
		return nil
	}
	if resp.JSON200 == nil {
		logCompletionErr(op, map[string]string{"org": org}, fmt.Errorf("status %d", resp.StatusCode()))
		return nil
	}
	out := make([]string, 0, len(resp.JSON200.List))
	for _, t := range resp.JSON200.List {
		out = append(out, t.Metadata.Name)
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

	client, err := f.AIGateway(ctx)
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
		gwType := ""
		if g.Spec.Type != nil {
			gwType = string(*g.Spec.Type)
		}
		out = append(out, fmt.Sprintf("%s\t%s (%s)", g.Metadata.Name, g.Spec.DisplayName, gwType))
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
