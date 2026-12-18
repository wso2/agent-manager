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

package gwmcp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
)

// The REST routes of an agent's model and MCP configurations read under agent:read without a record, write under
// agent:update as agent_config:update and delete under agent:delete as agent_config:delete.
var (
	agentConfigDeleteAction = auditAction("agent_config:delete")
)

type agentConfigRefInput struct {
	ProjectName string `json:"project_name"`
	AgentName   string `json:"agent_name"`
	ConfigID    string `json:"config_id"`
}

type listAgentConfigsInput struct {
	ProjectName string `json:"project_name"`
	AgentName   string `json:"agent_name"`
	Limit       *int   `json:"limit,omitempty"`
	Offset      *int   `json:"offset,omitempty"`
}

type updateAgentLLMConfigInput struct {
	ProjectName  string            `json:"project_name"`
	AgentName    string            `json:"agent_name"`
	ConfigID     string            `json:"config_id"`
	Description  *string           `json:"description,omitempty"`
	ProviderID   string            `json:"provider_id,omitempty"`
	Environments []string          `json:"environments,omitempty"`
	Guardrails   *[]guardrailInput `json:"guardrails,omitempty"`
}

type updateAgentMCPConfigInput struct {
	ProjectName  string   `json:"project_name"`
	AgentName    string   `json:"agent_name"`
	ConfigID     string   `json:"config_id"`
	Description  *string  `json:"description,omitempty"`
	ProxyID      string   `json:"proxy_id,omitempty"`
	Environments []string `json:"environments,omitempty"`
}

// agentConfigEnvItem is a configuration in one environment, without its key.
type agentConfigEnvItem struct {
	Environment string `json:"environment"`
	// Target is the LLM provider or MCP proxy the environment uses, by handle.
	Target             string   `json:"target,omitempty"`
	ProxyID            string   `json:"proxy_id,omitempty"`
	ProxyURL           string   `json:"proxy_url,omitempty"`
	Guardrails         []string `json:"guardrails,omitempty"`
	ProviderGuardrails []string `json:"provider_guardrails,omitempty"`
}

type agentConfigItem struct {
	ConfigID             string               `json:"config_id"`
	ConfigName           string               `json:"config_name"`
	Description          string               `json:"description,omitempty"`
	Type                 string               `json:"type"`
	Environments         []agentConfigEnvItem `json:"environments"`
	EnvironmentVariables []envVarItem         `json:"environment_variables"`
	CreatedAt            time.Time            `json:"created_at"`
	UpdatedAt            time.Time            `json:"updated_at"`
}

type listAgentConfigsOutput struct {
	ProjectName string            `json:"project_name"`
	AgentName   string            `json:"agent_name"`
	Configs     []agentConfigItem `json:"configs"`
	Count       int               `json:"count"`
	Limit       int               `json:"limit"`
	Offset      int               `json:"offset"`
}

type detachConfigOutput struct {
	ConfigID   string `json:"config_id"`
	ConfigName string `json:"config_name"`
	Detached   bool   `json:"detached"`
	Note       string `json:"note"`
}

const agentConfigListMaxLimit = 100

func agentConfigProps(extra map[string]any) map[string]any {
	props := map[string]any{
		"project_name": stringProperty("Required. Project the agent belongs to."),
		"agent_name":   stringProperty("Required. Name of the agent."),
	}
	for k, v := range extra {
		props[k] = v
	}
	return props
}

func (t *Tools) registerAgentConfigManageTools(reg Registrar) {
	for _, k := range []struct {
		typ, label, plural, target, targetArg, listTool, targetList string
	}{
		{gwmodels.AgentConfigTypeLLM, "llm", "LLM provider", "provider", "provider_id", "list_agent_llm_configs", "list_llm_providers"},
		{gwmodels.AgentConfigTypeMCP, "mcp", "MCP proxy", "proxy", "proxy_id", "list_agent_mcp_configs", "list_mcp_proxies"},
	} {
		addTool(reg, toolDef{
			Name: k.listTool,
			Description: fmt.Sprintf("List an agent's %s configurations: per environment, the %s it uses, its proxy, its guardrails, and the environment variable names the agent reads. "+
				"Keys are never returned. Use `config_id` with get_agent_%s_config, update_agent_%s_config and the detach tool.", k.plural, k.plural, k.label, k.label),
			InputSchema: createSchema(agentConfigProps(map[string]any{
				"limit":  intProperty(fmt.Sprintf("Optional. Page size, 1 to %d. Default 20.", agentConfigListMaxLimit)),
				"offset": intProperty("Optional. Number of configurations to skip. Default 0."),
			}), []string{"project_name", "agent_name"}),
		}, "", listAgentConfigs(t, k.listTool, k.typ), gwperm.AgentRead)

		getTool := "get_agent_" + k.label + "_config"
		addTool(reg, toolDef{
			Name:        getTool,
			Description: fmt.Sprintf("Get one of an agent's %s configurations by `config_id` from %s. Keys are never returned.", k.plural, k.listTool),
			InputSchema: createSchema(agentConfigProps(map[string]any{
				"config_id": stringProperty("Required. Configuration `config_id` from " + k.listTool + "."),
			}), []string{"project_name", "agent_name", "config_id"}),
		}, "", getAgentConfig(t, getTool, k.typ), gwperm.AgentRead)
	}

	addTool(reg, toolDef{
		Name: "update_agent_llm_config",
		Description: "Change an agent's LLM provider configuration: its description, the provider it uses, or its agent-level guardrails, in some or all of its environments. " +
			"Environments not changed keep their settings. The per-agent proxy is redeployed. Call list_agent_llm_configs for `config_id`, list_llm_providers for `provider_id` " +
			"and list_llm_guardrails for `guardrails`. Only agents that run outside the platform (external agents) can be updated this way.",
		InputSchema: createSchema(agentConfigProps(map[string]any{
			"config_id":   stringProperty("Required. Configuration `config_id` from list_agent_llm_configs."),
			"description": stringProperty("Optional. New description. Omit to keep the current one."),
			"provider_id": stringProperty("Optional. LLM provider `id` to switch to. Omit to keep each environment's provider."),
			"environments": arrayProperty("Optional. Environment names to change. Defaults to every environment of the configuration. "+
				productionEnvironmentsNote, map[string]any{"type": "string"}),
			"guardrails": arrayProperty("Optional. The agent's guardrails, replacing the current ones; an empty list removes them. Omit to keep them.", guardrailSchema()),
		}), []string{"project_name", "agent_name", "config_id"}),
	}, gwaudit.AgentConfigUpdate, updateAgentLLMConfig(t), gwperm.AgentUpdate)

	addTool(reg, toolDef{
		Name: "update_agent_mcp_config",
		Description: "Change an agent's MCP proxy configuration: its description or the MCP proxy it uses, in some or all of its environments. " +
			"Environments not changed keep their settings. Call list_agent_mcp_configs for `config_id` and list_mcp_proxies for `proxy_id`. " +
			"Only agents that run outside the platform (external agents) can be updated this way.",
		InputSchema: createSchema(agentConfigProps(map[string]any{
			"config_id":   stringProperty("Required. Configuration `config_id` from list_agent_mcp_configs."),
			"description": stringProperty("Optional. New description. Omit to keep the current one."),
			"proxy_id":    stringProperty("Optional. MCP proxy `id` to switch to. Omit to keep each environment's proxy."),
			"environments": arrayProperty("Optional. Environment names to change. Defaults to every environment of the configuration. "+
				productionEnvironmentsNote, map[string]any{"type": "string"}),
		}), []string{"project_name", "agent_name", "config_id"}),
	}, gwaudit.AgentConfigUpdate, updateAgentMCPConfig(t), gwperm.AgentUpdate)

	addTool(reg, toolDef{
		Name: "detach_llm_provider_from_agent",
		Description: "Remove an LLM provider configuration from an agent, in every environment: its per-agent proxies are undeployed and their API keys revoked, " +
			"so the agent loses access to the provider. This cannot be undone; attach_llm_provider_to_agent makes a new one. Call list_agent_llm_configs for `config_id`.",
		InputSchema: createSchema(agentConfigProps(map[string]any{
			"config_id": stringProperty("Required. Configuration `config_id` from list_agent_llm_configs."),
		}), []string{"project_name", "agent_name", "config_id"}),
		Destructive: true,
	}, agentConfigDeleteAction, detachAgentConfig(t, "detach_llm_provider_from_agent", gwmodels.AgentConfigTypeLLM), gwperm.AgentDelete)

	addTool(reg, toolDef{
		Name: "detach_mcp_proxy_from_agent",
		Description: "Remove an MCP proxy configuration from an agent, in every environment: its bindings are removed and their API keys revoked, " +
			"so the agent loses access to the proxy's tools. This cannot be undone; attach_mcp_proxy_to_agent makes a new one. Call list_agent_mcp_configs for `config_id`.",
		InputSchema: createSchema(agentConfigProps(map[string]any{
			"config_id": stringProperty("Required. Configuration `config_id` from list_agent_mcp_configs."),
		}), []string{"project_name", "agent_name", "config_id"}),
		Destructive: true,
	}, agentConfigDeleteAction, detachAgentConfig(t, "detach_mcp_proxy_from_agent", gwmodels.AgentConfigTypeMCP), gwperm.AgentDelete)
}

func requireProjectAgent(projectName, agentName string) (string, string, error) {
	projectName, agentName = strings.TrimSpace(projectName), strings.TrimSpace(agentName)
	if projectName == "" {
		return "", "", errors.New("project_name is required. Call list_projects to see valid projects")
	}
	if agentName == "" {
		return "", "", errors.New("agent_name is required. Call list_agents to see valid agents")
	}
	return projectName, agentName, nil
}

func requireConfigRef(in agentConfigRefInput, listTool string) (agentConfigRefInput, error) {
	project, agent, err := requireProjectAgent(in.ProjectName, in.AgentName)
	if err != nil {
		return in, err
	}
	in.ProjectName, in.AgentName, in.ConfigID = project, agent, strings.TrimSpace(in.ConfigID)
	if in.ConfigID == "" {
		return in, fmt.Errorf("config_id is required. Call %s to see the agent's configurations", listTool)
	}
	return in, nil
}

func listToolOf(configType string) string {
	if configType == gwmodels.AgentConfigTypeMCP {
		return "list_agent_mcp_configs"
	}
	return "list_agent_llm_configs"
}

func listAgentConfigs(t *Tools, toolName, configType string) func(context.Context, listAgentConfigsInput) (any, error) {
	return func(ctx context.Context, in listAgentConfigsInput) (any, error) {
		project, agent, err := requireProjectAgent(in.ProjectName, in.AgentName)
		if err != nil {
			return nil, err
		}
		limit, offset := 20, 0
		if in.Limit != nil {
			limit = *in.Limit
		}
		if in.Offset != nil {
			offset = *in.Offset
		}
		if limit < 1 || limit > agentConfigListMaxLimit {
			return nil, fmt.Errorf("limit must be between 1 and %d", agentConfigListMaxLimit)
		}
		if offset < 0 {
			return nil, errors.New("offset must not be negative")
		}
		items, page, err := t.AgentConfigs.ListAgentConfigs(ctx, modkit.OrgID(ctx), project, agent, configType, limit, offset)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		out := listAgentConfigsOutput{ProjectName: project, AgentName: agent, Configs: []agentConfigItem{}, Count: page.Count, Limit: limit, Offset: offset}
		for _, item := range items {
			out.Configs = append(out.Configs, toAgentConfigItem(item))
		}
		return out, nil
	}
}

func getAgentConfig(t *Tools, toolName, configType string) func(context.Context, agentConfigRefInput) (any, error) {
	return func(ctx context.Context, in agentConfigRefInput) (any, error) {
		in, err := requireConfigRef(in, listToolOf(configType))
		if err != nil {
			return nil, err
		}
		cfg, err := t.AgentConfigs.GetAgentConfig(ctx, modkit.OrgID(ctx), in.ProjectName, in.AgentName, configType, in.ConfigID)
		if err != nil {
			return nil, wrapConfigError(toolName, configType, err)
		}
		return toAgentConfigItem(cfg), nil
	}
}

func updateAgentLLMConfig(t *Tools) func(context.Context, updateAgentLLMConfigInput) (any, error) {
	return func(ctx context.Context, in updateAgentLLMConfigInput) (any, error) {
		const toolName = "update_agent_llm_config"
		var policies *[]gwmodels.LLMPolicy
		if in.Guardrails != nil {
			p, err := toModelGuardrails(*in.Guardrails)
			if err != nil {
				return nil, err
			}
			policies = &p
		}
		ref := agentConfigRefInput{ProjectName: in.ProjectName, AgentName: in.AgentName, ConfigID: in.ConfigID}
		return updateAgentConfig(ctx, t, toolName, gwmodels.AgentConfigTypeLLM, ref, in.Description, in.ProviderID, in.Environments, policies)
	}
}

func updateAgentMCPConfig(t *Tools) func(context.Context, updateAgentMCPConfigInput) (any, error) {
	return func(ctx context.Context, in updateAgentMCPConfigInput) (any, error) {
		ref := agentConfigRefInput{ProjectName: in.ProjectName, AgentName: in.AgentName, ConfigID: in.ConfigID}
		return updateAgentConfig(ctx, t, "update_agent_mcp_config", gwmodels.AgentConfigTypeMCP, ref, in.Description, in.ProxyID, in.Environments, nil)
	}
}

// updateAgentConfig builds the update the REST PUT builds from a document, for each environment changed: the given
// target, or the stored one, with the given guardrails, or the stored guardrails and resilience. The stored name is
// kept, and environments left out are left alone.
func updateAgentConfig(
	ctx context.Context, t *Tools, toolName, configType string, ref agentConfigRefInput,
	description *string, target string, environments []string, policies *[]gwmodels.LLMPolicy,
) (any, error) {
	ref, err := requireConfigRef(ref, listToolOf(configType))
	if err != nil {
		return nil, err
	}
	ouID := modkit.OrgID(ctx)
	stored, err := t.AgentConfigs.GetAgentConfig(ctx, ouID, ref.ProjectName, ref.AgentName, configType, ref.ConfigID)
	if err != nil {
		return nil, wrapConfigError(toolName, configType, err)
	}
	named := hasEnvironmentNames(environments)
	var envNames []string
	if named {
		for _, e := range environments {
			if e = strings.TrimSpace(e); e != "" {
				envNames = append(envNames, e)
			}
		}
	} else {
		for env := range stored.EnvModelConfig {
			envNames = append(envNames, env)
		}
		sort.Strings(envNames)
	}
	if len(envNames) == 0 {
		return nil, fmt.Errorf("%s: the configuration has no environments; pass environments", toolName)
	}
	envNames, skipped, err := requireProductionTier(ctx, toolName, t, ouID, envNames, named)
	if err != nil {
		return nil, err
	}
	target = strings.TrimSpace(target)
	if target != "" && policies != nil && configType == gwmodels.AgentConfigTypeLLM {
		if err := requireAvailableGuardrails(ctx, toolName, t.LLMProviders, ouID, target, *policies); err != nil {
			return nil, err
		}
	}
	mappings := make(map[string]gwmodels.EnvModelConfigRequest, len(envNames))
	for _, env := range envNames {
		var current *gwmodels.LLMProxyInfo
		if e, ok := stored.EnvModelConfig[env]; ok {
			current = e.LLMProxy
		}
		envTarget := target
		cfg := gwmodels.EnvProviderConfiguration{}
		if current != nil {
			if envTarget == "" && current.ProviderName != nil {
				envTarget = *current.ProviderName
			}
			cfg = gwmodels.EnvProviderConfiguration{Policies: current.Policies, Resilience: current.Resilience}
		}
		if envTarget == "" {
			arg := "provider_id"
			if configType == gwmodels.AgentConfigTypeMCP {
				arg = "proxy_id"
			}
			return nil, fmt.Errorf("%s: environment %q is not configured yet; pass %s to set what it uses", toolName, env, arg)
		}
		if policies != nil {
			if target == "" && len(*policies) > 0 {
				if err := requireAvailableGuardrails(ctx, toolName, t.LLMProviders, ouID, envTarget, *policies); err != nil {
					return nil, err
				}
			}
			cfg.Policies = *policies
		}
		mappings[env] = gwmodels.EnvModelConfigRequest{ProviderName: envTarget, Configuration: cfg}
	}
	req := gwmodels.UpdateAgentModelConfigRequest{Name: stored.Name, Description: stored.Description, EnvMappings: mappings}
	if description != nil {
		req.Description = *description
	}
	updated, err := t.AgentConfigs.UpdateAgentConfig(ctx, ouID, ref.ProjectName, ref.AgentName, ref.ConfigID, req)
	if err != nil {
		return nil, wrapConfigError(toolName, configType, err)
	}
	if updated == nil {
		return nil, fmt.Errorf("%s: configuration service returned an empty response", toolName)
	}
	out := struct {
		agentConfigItem
		UpdatedEnvironments           []string `json:"updated_environments"`
		SkippedProductionEnvironments []string `json:"skipped_production_environments,omitempty"`
	}{toAgentConfigItem(updated), envNames, skipped}
	return out, nil
}

func detachAgentConfig(t *Tools, toolName, configType string) func(context.Context, agentConfigRefInput) (any, error) {
	return func(ctx context.Context, in agentConfigRefInput) (any, error) {
		in, err := requireConfigRef(in, listToolOf(configType))
		if err != nil {
			return nil, err
		}
		ouID := modkit.OrgID(ctx)
		stored, err := t.AgentConfigs.GetAgentConfig(ctx, ouID, in.ProjectName, in.AgentName, configType, in.ConfigID)
		if err != nil {
			return nil, wrapConfigError(toolName, configType, err)
		}
		if err := t.AgentConfigs.DeleteAgentConfig(ctx, ouID, in.ProjectName, in.AgentName, configType, in.ConfigID); err != nil {
			return nil, wrapConfigError(toolName, configType, err)
		}
		return detachConfigOutput{
			ConfigID: in.ConfigID, ConfigName: stored.Name, Detached: true,
			Note: "The configuration's API keys were revoked and its gateway resources removed. " +
				"The agent's environment variables for it are no longer filled; restart or redeploy the agent to drop them.",
		}, nil
	}
}

// wrapConfigError is wrapToolError with a config_id that is not a UUID explained.
func wrapConfigError(toolName, configType string, err error) error {
	if errors.Is(err, errInvalidConfigID) {
		return fmt.Errorf("%s: %w. Call %s to see the agent's configurations", toolName, err, listToolOf(configType))
	}
	return wrapToolError(toolName, err)
}

// toAgentConfigItem renders a configuration without any key it carries.
func toAgentConfigItem(cfg *gwmodels.AgentModelConfigResponse) agentConfigItem {
	item := agentConfigItem{
		ConfigID: cfg.UUID, ConfigName: cfg.Name, Description: cfg.Description, Type: cfg.Type,
		Environments: []agentConfigEnvItem{}, EnvironmentVariables: []envVarItem{},
		CreatedAt: cfg.CreatedAt, UpdatedAt: cfg.UpdatedAt,
	}
	envs := make([]string, 0, len(cfg.EnvModelConfig))
	for env := range cfg.EnvModelConfig {
		envs = append(envs, env)
	}
	sort.Strings(envs)
	for _, env := range envs {
		e := agentConfigEnvItem{Environment: env}
		if p := cfg.EnvModelConfig[env].LLMProxy; p != nil {
			e.Target = deref(p.ProviderName)
			e.ProxyID = deref(p.ProxyName)
			e.ProxyURL = deref(p.URL)
			e.Guardrails = policyNames(p.Policies)
			e.ProviderGuardrails = policyNames(p.ProviderPolicies)
		}
		item.Environments = append(item.Environments, e)
	}
	for _, v := range cfg.EnvironmentVariables {
		item.EnvironmentVariables = append(item.EnvironmentVariables, envVarItem{Name: v.Name, Key: v.Key})
	}
	return item
}

func policyNames(policies []gwmodels.LLMPolicy) []string {
	var names []string
	for _, p := range policies {
		names = append(names, p.Name)
	}
	return names
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
