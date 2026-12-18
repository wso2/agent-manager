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
	EventsRead      = "events:read"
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

	// The gateway's parts of the core's LLM providers and their templates: their gateway settings,
	// deployments, API keys and consumers. The core owns the llm_provider resource itself.
	LLMProviderGatewayRead               = "ai_gateway:llm_provider_gateway:read"
	LLMProviderGatewayUpdate             = "ai_gateway:llm_provider_gateway:update"
	LLMProviderGatewayDeploy             = "ai_gateway:llm_provider_gateway:deploy"
	LLMProviderGatewayAPIKeyManage       = "ai_gateway:llm_provider_gateway:api_key_manage"
	LLMProviderGatewayConfigureGuardrail = "ai_gateway:llm_provider_gateway:configure_guardrail"
	LLMProviderGatewayConnect            = "ai_gateway:llm_provider_gateway:connect"

	// The gateway's parts of the core's Models and model endpoints: their gateway settings, deployments and API
	// keys. The core owns the model and model_endpoint resources themselves.
	ModelGatewayRead         = "ai_gateway:model_gateway:read"
	ModelGatewayUpdate       = "ai_gateway:model_gateway:update"
	ModelGatewayDeploy       = "ai_gateway:model_gateway:deploy"
	ModelGatewayAPIKeyManage = "ai_gateway:model_gateway:api_key_manage"

	LLMProxyCreate       = "ai_gateway:llm_proxy:create"
	LLMProxyRead         = "ai_gateway:llm_proxy:read"
	LLMProxyUpdate       = "ai_gateway:llm_proxy:update"
	LLMProxyDelete       = "ai_gateway:llm_proxy:delete"
	LLMProxyDeploy       = "ai_gateway:llm_proxy:deploy"
	LLMProxyAPIKeyManage = "ai_gateway:llm_proxy:api_key_manage"

	MCPProxyCreate             = "ai_gateway:mcp_proxy:create"
	MCPProxyRead               = "ai_gateway:mcp_proxy:read"
	MCPProxyUpdate             = "ai_gateway:mcp_proxy:update"
	MCPProxyDelete             = "ai_gateway:mcp_proxy:delete"
	MCPProxyConfigureGuardrail = "ai_gateway:mcp_proxy:configure_guardrail"
	MCPProxyConnect            = "ai_gateway:mcp_proxy:connect"
	MCPProxyAPIKeyManage       = "ai_gateway:mcp_proxy:api_key_manage"

	A2AProxyCreate = "ai_gateway:a2a_proxy:create"
	A2AProxyRead   = "ai_gateway:a2a_proxy:read"
	A2AProxyUpdate = "ai_gateway:a2a_proxy:update"
	A2AProxyDelete = "ai_gateway:a2a_proxy:delete"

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

	// Cost management: cost:read views costs, budgets with their spend and the price
	// list; budget:create, budget:update and budget:delete change budgets. Importing
	// budgets needs create and update, since an import can update a budget.
	CostRead     = "ai_gateway:cost:read"
	BudgetCreate = "ai_gateway:budget:create"
	BudgetUpdate = "ai_gateway:budget:update"
	BudgetDelete = "ai_gateway:budget:delete"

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
	{"llm_provider_gateway:read", "Read LLM Provider Gateway Settings", "View the gateway settings, deployments, consumers and policies of LLM providers and their templates"},
	{"llm_provider_gateway:update", "Update LLM Provider Gateway Settings", "Change the gateway settings of LLM providers and their templates"},
	{"llm_provider_gateway:deploy", "Deploy LLM Providers", "Deploy an LLM provider to gateways, or restore an earlier deployment"},
	{"llm_provider_gateway:api_key_manage", "Manage LLM Provider API Keys", "Create, update, and delete the gateway API keys of LLM providers"},
	{"llm_provider_gateway:configure_guardrail", "Configure LLM Provider Guardrails", "Configure the guardrails, rate limits, and budgets LLM providers have on gateways"},
	{"llm_provider_gateway:connect", "Connect LLM Providers", "Connect an agent to an LLM provider through a gateway"},
	{"model_gateway:read", "Read Model Gateway Settings", "View the gateway settings, deployments and API keys of Models and model endpoints"},
	{"model_gateway:update", "Update Model Gateway Settings", "Change the gateway policies of Models and the security, transformers and policies of model endpoints"},
	{"model_gateway:deploy", "Deploy Models", "Deploy Models and model endpoints to gateways, or take them off"},
	{"model_gateway:api_key_manage", "Manage Model Endpoint API Keys", "Create, rotate, and delete the API keys clients call model endpoints with"},
	{"llm_proxy:create", "Create LLM Proxies", "Create an LLM proxy"},
	{"llm_proxy:read", "Read LLM Proxies", "View LLM proxies and deployments"},
	{"llm_proxy:update", "Update LLM Proxies", "Update an LLM proxy"},
	{"llm_proxy:delete", "Delete LLM Proxies", "Delete an LLM proxy"},
	{"llm_proxy:deploy", "Deploy LLM Proxies", "Deploy, undeploy, and restore an LLM proxy"},
	{"llm_proxy:api_key_manage", "Manage LLM Proxy API Keys", "Create, update, and delete LLM proxy API keys"},
	{"mcp_proxy:create", "Create MCP Proxies", "Create an MCP proxy"},
	{"mcp_proxy:read", "Read MCP Proxies", "View MCP proxies"},
	{"mcp_proxy:update", "Update MCP Proxies", "Update an MCP proxy"},
	{"mcp_proxy:delete", "Delete MCP Proxies", "Delete an MCP proxy"},
	{"mcp_proxy:configure_guardrail", "Configure MCP Proxy Guardrails", "Configure guardrails on an MCP proxy"},
	{"mcp_proxy:connect", "Connect MCP Proxies", "Connect an agent to an MCP proxy"},
	{"mcp_proxy:api_key_manage", "Manage MCP Proxy API Keys", "Create, update, and delete MCP proxy API keys"},
	{"a2a_proxy:create", "Create A2A Proxies", "Route an external agent through the gateway"},
	{"a2a_proxy:read", "Read A2A Proxies", "View A2A proxies and their gateway status"},
	{"a2a_proxy:update", "Update A2A Proxies", "Change an A2A proxy's upstream auth, or republish it"},
	{"a2a_proxy:delete", "Delete A2A Proxies", "Stop routing an external agent through the gateway"},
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
	{"cost:read", "Read AI Costs and Budgets", "View costs, and budgets with their spend"},
	{"budget:create", "Create Budgets", "Create a budget; with budget:update, import budgets"},
	{"budget:update", "Update Budgets", "Update, enable and disable a budget"},
	{"budget:delete", "Delete Budgets", "Delete a budget"},
	{"deploy:non_production", "Deploy to Non-Production Environments", "Deploy, promote, or suspend an agent in a non-production environment"},
	{"deploy:production", "Deploy to Production Environments", "Deploy, promote, or suspend an agent in an environment flagged isProduction (with deploy:non_production)"},
}

var (
	providerGatewayAll = []string{
		"llm_provider_gateway:read", "llm_provider_gateway:update", "llm_provider_gateway:deploy",
		"llm_provider_gateway:api_key_manage", "llm_provider_gateway:configure_guardrail", "llm_provider_gateway:connect",
	}
	modelGatewayAll = []string{"model_gateway:read", "model_gateway:update", "model_gateway:deploy", "model_gateway:api_key_manage"}
	mcpAll          = []string{
		"mcp_proxy:create", "mcp_proxy:read", "mcp_proxy:update", "mcp_proxy:delete",
		"mcp_proxy:configure_guardrail", "mcp_proxy:connect", "mcp_proxy:api_key_manage",
	}
	a2aAll      = []string{"a2a_proxy:create", "a2a_proxy:read", "a2a_proxy:update", "a2a_proxy:delete"}
	scopeAll    = []string{"scope:create", "scope:read", "scope:update", "scope:delete"}
	proxyAll    = []string{"llm_proxy:create", "llm_proxy:read", "llm_proxy:update", "llm_proxy:delete", "llm_proxy:deploy", "llm_proxy:api_key_manage"}
	identityAll = []string{"agent_identity:create", "agent_identity:read", "agent_identity:update", "agent_identity:delete"}
	gatewayAll  = []string{"gateway:create", "gateway:read", "gateway:update", "gateway:delete", "gateway:token_manage"}
	costAll     = []string{"cost:read", "budget:create", "budget:update", "budget:delete"}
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
	RoleAdmin: join(gatewayAll, providerGatewayAll, modelGatewayAll, proxyAll, a2aAll, mcpAll, scopeAll, identityAll, costAll,
		[]string{"catalog:read", "agent_api_key:manage", "deploy:non_production", "deploy:production"}),
	// A Developer reads the organization's costs and budgets (cost:read) but cannot change them.
	RoleDeveloper: join([]string{
		"gateway:read",
		"llm_provider_gateway:read", "llm_provider_gateway:configure_guardrail", "llm_provider_gateway:connect",
		"model_gateway:read",
		"mcp_proxy:read", "mcp_proxy:configure_guardrail", "mcp_proxy:connect", "mcp_proxy:api_key_manage",
		"scope:read",
	}, proxyAll, a2aAll, []string{"agent_identity:read", "catalog:read", "agent_api_key:manage", "deploy:non_production", "cost:read"}),
	RoleAILead: join(providerGatewayAll, modelGatewayAll, mcpAll, scopeAll, costAll,
		[]string{"a2a_proxy:read", "catalog:read", "agent_api_key:manage", "deploy:non_production"}),
	RolePlatformEngineer: join(gatewayAll, providerGatewayAll, modelGatewayAll, mcpAll, scopeAll, identityAll, costAll,
		[]string{"a2a_proxy:read", "catalog:read", "agent_api_key:manage", "deploy:non_production", "deploy:production"}),
}
