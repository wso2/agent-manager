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

// Package gwperm holds the AI Gateway module's permissions. The module
// declares them in its manifest as <resource>:<action>; the host names them
// ai_gateway:<resource>:<action>, which ThunderID issues as the
// amp:ai_gateway:<resource>:<action> scopes. Every segment is snake_case.
package gwperm

// Module is the name of the module that owns these permissions.
const Module = "ai-gateway"

// Namespace is the scope segment the host derives from Module: the module
// name with hyphens turned into underscores.
const Namespace = "ai_gateway"

// Scope is the ThunderID scope that grants permission p.
func Scope(p string) string { return "amp:" + p }

// The core's permissions the gateway's routes and tools also require.
const (
	AgentRead       = "agent:read"
	AgentUpdate     = "agent:update"
	AgentDelete     = "agent:delete"
	EnvironmentRead = "environment:read"
)

// The core's predefined roles, which RoleGrants gives the module's permissions to.
const (
	RoleAdmin            = "Agent Manager Admin"
	RoleDeveloper        = "Developer"
	RoleAILead           = "AI Lead"
	RolePlatformEngineer = "Platform Engineer"
)

// The module's permissions, by their full names.
const (
	Create      = "ai_gateway:gateway:create"
	Read        = "ai_gateway:gateway:read"
	Update      = "ai_gateway:gateway:update"
	Delete      = "ai_gateway:gateway:delete"
	TokenManage = "ai_gateway:gateway:token_manage"

	LLMProviderCreate             = "ai_gateway:llm_provider:create"
	LLMProviderRead               = "ai_gateway:llm_provider:read"
	LLMProviderUpdate             = "ai_gateway:llm_provider:update"
	LLMProviderDelete             = "ai_gateway:llm_provider:delete"
	LLMProviderConfigureGuardrail = "ai_gateway:llm_provider:configure_guardrail"
	LLMProviderConnect            = "ai_gateway:llm_provider:connect"
	LLMProviderDeploy             = "ai_gateway:llm_provider:deploy"
	LLMProviderAPIKeyManage       = "ai_gateway:llm_provider:api_key_manage"

	LLMProviderTemplateCreate = "ai_gateway:llm_provider_template:create"
	LLMProviderTemplateRead   = "ai_gateway:llm_provider_template:read"
	LLMProviderTemplateUpdate = "ai_gateway:llm_provider_template:update"
	LLMProviderTemplateDelete = "ai_gateway:llm_provider_template:delete"

	LLMProxyCreate       = "ai_gateway:llm_proxy:create"
	LLMProxyRead         = "ai_gateway:llm_proxy:read"
	LLMProxyUpdate       = "ai_gateway:llm_proxy:update"
	LLMProxyDelete       = "ai_gateway:llm_proxy:delete"
	LLMProxyDeploy       = "ai_gateway:llm_proxy:deploy"
	LLMProxyAPIKeyManage = "ai_gateway:llm_proxy:api_key_manage"

	MCPServerCreate             = "ai_gateway:mcp_server:create"
	MCPServerRead               = "ai_gateway:mcp_server:read"
	MCPServerUpdate             = "ai_gateway:mcp_server:update"
	MCPServerDelete             = "ai_gateway:mcp_server:delete"
	MCPServerConfigureGuardrail = "ai_gateway:mcp_server:configure_guardrail"
	MCPServerConnect            = "ai_gateway:mcp_server:connect"
	MCPServerAPIKeyManage       = "ai_gateway:mcp_server:api_key_manage"

	ModelCreate       = "ai_gateway:model:create"
	ModelRead         = "ai_gateway:model:read"
	ModelUpdate       = "ai_gateway:model:update"
	ModelDelete       = "ai_gateway:model:delete"
	ModelDeploy       = "ai_gateway:model:deploy"
	ModelAPIKeyManage = "ai_gateway:model:api_key_manage"

	ScopeCreate = "ai_gateway:scope:create"
	ScopeRead   = "ai_gateway:scope:read"
	ScopeUpdate = "ai_gateway:scope:update"
	ScopeDelete = "ai_gateway:scope:delete"

	CatalogRead = "ai_gateway:catalog:read"

	AgentIdentityCreate = "ai_gateway:agent_identity:create"
	AgentIdentityRead   = "ai_gateway:agent_identity:read"
	AgentIdentityUpdate = "ai_gateway:agent_identity:update"
	AgentIdentityDelete = "ai_gateway:agent_identity:delete"

	AgentAPIKeyManage = "ai_gateway:agent_api_key:manage"

	// The environment tier is an authorization axis of its own, about where
	// an action lands rather than what it is. DeployNonProduction is the
	// floor ("may act on environments at all") and DeployProduction is held
	// in addition to it to reach environments flagged isProduction.
	DeployNonProduction = "ai_gateway:deploy:non_production"
	DeployProduction    = "ai_gateway:deploy:production"
)

// Action is a permission's name within the module, with its ThunderID
// display name and what it lets a caller do.
type Action struct{ Name, DisplayName, Description string }

// Actions are the module's permissions, in the order ThunderID lists them.
var Actions = []Action{
	{"gateway:create", "Create Gateways", "Register a gateway"},
	{"gateway:read", "Read Gateways", "View gateway details and status"},
	{"gateway:update", "Update Gateways", "Update gateway configuration and environments"},
	{"gateway:delete", "Delete Gateways", "Delete a gateway"},
	{"gateway:token_manage", "Manage Gateway Tokens", "Create, list, and delete gateway tokens"},
	{"llm_provider:create", "Create LLM Providers", "Create an LLM provider"},
	{"llm_provider:read", "Read LLM Providers", "View LLM providers and deployments"},
	{"llm_provider:update", "Update LLM Providers", "Update an LLM provider"},
	{"llm_provider:delete", "Delete LLM Providers", "Delete an LLM provider"},
	{"llm_provider:configure_guardrail", "Configure LLM Provider Guardrails", "Configure guardrails, rate limits, and budgets"},
	{"llm_provider:connect", "Connect LLM Providers", "Connect an agent to an LLM provider"},
	{"llm_provider:deploy", "Deploy LLM Providers", "Restore an LLM provider to an earlier deployment"},
	{"llm_provider:api_key_manage", "Manage LLM Provider API Keys", "Create, update, and delete LLM provider API keys"},
	{"llm_provider_template:create", "Create LLM Provider Templates", "Create a provider template"},
	{"llm_provider_template:read", "Read LLM Provider Templates", "View provider templates"},
	{"llm_provider_template:update", "Update LLM Provider Templates", "Update a provider template"},
	{"llm_provider_template:delete", "Delete LLM Provider Templates", "Delete a provider template"},
	{"llm_proxy:create", "Create LLM Proxies", "Create an LLM proxy"},
	{"llm_proxy:read", "Read LLM Proxies", "View LLM proxies and deployments"},
	{"llm_proxy:update", "Update LLM Proxies", "Update an LLM proxy"},
	{"llm_proxy:delete", "Delete LLM Proxies", "Delete an LLM proxy"},
	{"llm_proxy:deploy", "Deploy LLM Proxies", "Deploy, undeploy, and restore an LLM proxy"},
	{"llm_proxy:api_key_manage", "Manage LLM Proxy API Keys", "Create, update, and delete LLM proxy API keys"},
	{"mcp_server:create", "Create MCP Servers", "Create an MCP server"},
	{"mcp_server:read", "Read MCP Servers", "View MCP servers"},
	{"mcp_server:update", "Update MCP Servers", "Update an MCP server"},
	{"mcp_server:delete", "Delete MCP Servers", "Delete an MCP server"},
	{"mcp_server:configure_guardrail", "Configure MCP Server Guardrails", "Configure guardrails on an MCP server"},
	{"mcp_server:connect", "Connect MCP Servers", "Connect an agent to an MCP server"},
	{"mcp_server:api_key_manage", "Manage MCP Server API Keys", "Create, update, and delete MCP server API keys"},
	{"model:create", "Create Models", "Create a model or model endpoint"},
	{"model:read", "Read Models", "View models, model endpoints and their deployments"},
	{"model:update", "Update Models", "Update a model or model endpoint"},
	{"model:delete", "Delete Models", "Delete a model or model endpoint"},
	{"model:deploy", "Deploy Models", "Deploy and undeploy a model or model endpoint"},
	{"model:api_key_manage", "Manage Model Endpoint API Keys", "Create, rotate, and revoke model endpoint API keys"},
	{"scope:create", "Create Scopes", "Create a scope"},
	{"scope:read", "Read Scopes", "View scopes"},
	{"scope:update", "Update Scopes", "Update a scope"},
	{"scope:delete", "Delete Scopes", "Delete a scope"},
	{"catalog:read", "Read Catalog", "View the resource catalog"},
	{"agent_identity:create", "Create Agent Identities", "Create an agent identity"},
	{"agent_identity:read", "Read Agent Identities", "View agent identities"},
	{"agent_identity:update", "Update Agent Identities", "Update an agent identity"},
	{"agent_identity:delete", "Delete Agent Identities", "Delete an agent identity"},
	{"agent_api_key:manage", "Manage Agent API Keys", "Create, update, and delete agent API keys"},
	{"deploy:non_production", "Deploy to Non-Production Environments", "Deploy, promote, or suspend an agent in a non-production environment"},
	{"deploy:production", "Deploy to Production Environments", "Deploy, promote, or suspend an agent in an environment flagged isProduction (with deploy:non_production)"},
}

var (
	templateAll = []string{"llm_provider_template:create", "llm_provider_template:read", "llm_provider_template:update", "llm_provider_template:delete"}
	providerAll = []string{
		"llm_provider:create", "llm_provider:read", "llm_provider:update", "llm_provider:delete",
		"llm_provider:configure_guardrail", "llm_provider:connect", "llm_provider:deploy", "llm_provider:api_key_manage",
	}
	mcpAll = []string{
		"mcp_server:create", "mcp_server:read", "mcp_server:update", "mcp_server:delete",
		"mcp_server:configure_guardrail", "mcp_server:connect", "mcp_server:api_key_manage",
	}
	scopeAll    = []string{"scope:create", "scope:read", "scope:update", "scope:delete"}
	proxyAll    = []string{"llm_proxy:create", "llm_proxy:read", "llm_proxy:update", "llm_proxy:delete", "llm_proxy:deploy", "llm_proxy:api_key_manage"}
	identityAll = []string{"agent_identity:create", "agent_identity:read", "agent_identity:update", "agent_identity:delete"}
	gatewayAll  = []string{"gateway:create", "gateway:read", "gateway:update", "gateway:delete", "gateway:token_manage"}
	modelAll    = []string{"model:create", "model:read", "model:update", "model:delete", "model:deploy", "model:api_key_manage"}
)

func join(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

// RoleGrants is what each predefined role holds, by action name: what the
// roles held of these permissions under their former names.
var RoleGrants = map[string][]string{
	RoleAdmin: join(gatewayAll, providerAll, templateAll, proxyAll, mcpAll, scopeAll, identityAll, modelAll,
		[]string{"catalog:read", "agent_api_key:manage", "deploy:non_production", "deploy:production"}),
	RoleDeveloper: join([]string{
		"gateway:read", "llm_provider_template:read",
		"llm_provider:read", "llm_provider:configure_guardrail", "llm_provider:connect",
		"mcp_server:read", "mcp_server:configure_guardrail", "mcp_server:connect", "mcp_server:api_key_manage",
		"scope:read", "model:read", "model:api_key_manage",
	}, proxyAll, []string{"agent_identity:read", "catalog:read", "agent_api_key:manage", "deploy:non_production"}),
	RoleAILead: join(providerAll, templateAll, mcpAll, scopeAll, modelAll,
		[]string{"catalog:read", "agent_api_key:manage", "deploy:non_production"}),
	RolePlatformEngineer: join(gatewayAll, providerAll, templateAll, mcpAll, scopeAll, identityAll, modelAll,
		[]string{"catalog:read", "agent_api_key:manage", "deploy:non_production", "deploy:production"}),
}
