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

// Package gwaudit holds the AI Gateway module's audit actions and webhook
// event types. Actions are recorded as ai_gateway:<resource>:<action>; the
// manifest declares them with their class, severity and the detail keys
// their records may carry.
package gwaudit

import (
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
)

// Action is the full name of one of the module's audit actions.
type Action string

// Resource kinds the module's records name with modkit.AuditResource. Kept as
// constants so a query written against one route matches every other.
const (
	ResourceAPIKey         = "api-key"
	ResourceGateway        = "gateway"
	ResourceAgent          = "agent"
	ResourceBudget         = "budget"
	ResourceMCPProxyIssuer = "mcp-proxy-issuer"
)

// APIKeyOwner names the kind of resource an API key belongs to. Every API-key
// route shares one action, so without it the trail cannot tell an agent key
// from an LLM-provider key.
const (
	APIKeyOwnerAgent       = "agent"
	APIKeyOwnerLLMProvider = "llm-provider"
	APIKeyOwnerLLMProxy    = "llm-proxy"
	APIKeyOwnerModelConfig = "model-config"
	APIKeyOwnerMCPConfig   = "mcp-config"
	// APIKeyOwnerModelEndpoint is a key clients call a model endpoint with.
	APIKeyOwnerModelEndpoint = "model-endpoint"
)

// Actions are the module's audit actions, by their manifest names.
var Actions = withDetails([]modkit.AuditAction{
	{Name: "a2a_proxy:create", Class: "credential", Severity: "critical", Description: "Create (a2a proxies)"},
	{Name: "a2a_proxy:delete", Class: "credential", Severity: "critical", Description: "Delete (a2a proxies)"},
	{Name: "a2a_proxy:refresh", Class: "config", Severity: "info", Description: "Refresh (a2a proxies)"},
	{Name: "a2a_proxy:update", Class: "credential", Severity: "critical", Description: "Update (a2a proxies)"},
	{Name: "agent_config:delete", Class: "config", Severity: "notice", Description: "Delete (agent configs)"},
	{Name: "agent_config:update", Class: "config", Severity: "info", Description: "Update (agent configs)"},
	{Name: "agent_identity:add_group_member", Class: "credential", Severity: "critical", Description: "Add group member (agent identities)"},
	{Name: "agent_identity:assign_role", Class: "credential", Severity: "critical", Description: "Assign role (agent identities)"},
	{Name: "agent_identity:create", Class: "credential", Severity: "critical", Description: "Create (agent identities)"},
	{Name: "agent_identity:delete", Class: "credential", Severity: "critical", Description: "Delete (agent identities)"},
	{Name: "agent_identity:remove_group_member", Class: "credential", Severity: "critical", Description: "Remove group member (agent identities)"},
	{Name: "agent_identity:unassign_role", Class: "credential", Severity: "critical", Description: "Unassign role (agent identities)"},
	{Name: "agent_identity:update", Class: "credential", Severity: "critical", Description: "Update (agent identities)"},
	{Name: "agent:refresh_card", Class: "config", Severity: "info", Description: "Refresh card (agents)"},
	{Name: "agent:remove_card_source", Class: "config", Severity: "notice", Description: "Remove card source (agents)"},
	{Name: "agent:set_card_source", Class: "config", Severity: "info", Description: "Set card source (agents)"},
	{Name: "agent:update_deploy_settings", Class: "config", Severity: "info", Description: "Update deploy settings (agents)"},
	{Name: "api_key:create", Class: "credential", Severity: "critical", Description: "Create (api keys)"},
	{Name: "api_key:issue_test", Class: "credential", Severity: "notice", Description: "Issue test (api keys)"},
	{Name: "api_key:list", Class: "read", Severity: "notice", Description: "List (api keys)"},
	{Name: "api_key:revoke", Class: "credential", Severity: "critical", Description: "Revoke (api keys)"},
	{Name: "api_key:rotate", Class: "credential", Severity: "critical", Description: "Rotate (api keys)"},
	{Name: "api_key:sync", Class: "read", Severity: "notice", Description: "Sync (api keys)"},
	{Name: "artifact:check_exists", Class: "read", Severity: "info", Description: "Check exists (artifacts)"},
	{Name: "artifact:import", Class: "config", Severity: "notice", Description: "Import (artifacts)"},
	{Name: "budget:create", Class: "config", Severity: "info", Description: "Create (budgets)"},
	{Name: "budget:delete", Class: "config", Severity: "notice", Description: "Delete (budgets)"},
	{Name: "budget:import", Class: "config", Severity: "notice", Description: "Import (budgets)"},
	{Name: "budget:update", Class: "config", Severity: "info", Description: "Update (budgets)"},
	{Name: "deployment:read", Class: "read", Severity: "info", Description: "Read (deployments)"},
	{Name: "deployment:sync", Class: "read", Severity: "notice", Description: "Sync (deployments)"},
	{Name: "gateway_span_key:cancel", Class: "credential", Severity: "critical", Description: "Cancel (gateway keys)"},
	{Name: "gateway_span_key:create", Class: "credential", Severity: "critical", Description: "Create (gateway keys)"},
	{Name: "gateway_span_key:list", Class: "read", Severity: "notice", Description: "List (gateway keys)"},
	{Name: "gateway_token:list", Class: "read", Severity: "notice", Description: "List (gateway tokens)"},
	{Name: "gateway_token:revoke", Class: "credential", Severity: "critical", Description: "Revoke (gateway tokens)"},
	{Name: "gateway_token:rotate", Class: "credential", Severity: "critical", Description: "Rotate (gateway tokens)"},
	{Name: "gateway:create", Class: "config", Severity: "notice", Description: "Create (gateways)"},
	{Name: "gateway:delete", Class: "config", Severity: "warning", Description: "Delete (gateways)"},
	{Name: "gateway:push_manifest", Class: "config", Severity: "info", Description: "Push manifest (gateways)"},
	{Name: "gateway:push_pricing", Class: "config", Severity: "info", Description: "Push pricing (gateways)"},
	{Name: "gateway:read", Class: "read", Severity: "info", Description: "Read (gateways)"},
	{Name: "gateway:update", Class: "config", Severity: "notice", Description: "Update (gateways)"},
	{Name: "llm_provider_gateway:read", Class: "read", Severity: "info", Description: "Read the gateway settings of LLM providers"},
	{Name: "llm_provider_gateway:restore", Class: "deployment", Severity: "notice", Description: "Restore an LLM provider's earlier deployment"},
	{Name: "llm_provider_gateway:update", Class: "config", Severity: "info", Description: "Update the gateway settings of an LLM provider"},
	{Name: "llm_provider_gateway:update_template", Class: "config", Severity: "info", Description: "Update the gateway settings of an LLM provider template"},
	{Name: "llm_proxy:create", Class: "config", Severity: "info", Description: "Create (llm proxies)"},
	{Name: "llm_proxy:delete", Class: "config", Severity: "notice", Description: "Delete (llm proxies)"},
	{Name: "llm_proxy:restore", Class: "deployment", Severity: "notice", Description: "Restore (llm proxies)"},
	{Name: "llm_proxy:update", Class: "config", Severity: "info", Description: "Update (llm proxies)"},
	{Name: "model_gateway:update", Class: "config", Severity: "info", Description: "Update the gateway settings of a Model"},
	{Name: "model_gateway:update_endpoint", Class: "config", Severity: "info", Description: "Update the gateway settings of a model endpoint"},
	{Name: "mcp_proxy:create", Class: "config", Severity: "info", Description: "Create (mcp proxies)"},
	{Name: "mcp_proxy:delete", Class: "config", Severity: "notice", Description: "Delete (mcp proxies)"},
	{Name: "mcp_proxy:read", Class: "read", Severity: "info", Description: "Read (mcp proxies)"},
	{Name: "mcp_proxy:update", Class: "config", Severity: "info", Description: "Update (mcp proxies)"},
	{Name: "mcp_proxy_issuer:create", Class: "identity", Severity: "critical", Description: "Accept a token issuer (mcp proxy issuers)"},
	{Name: "mcp_proxy_issuer:delete", Class: "identity", Severity: "critical", Description: "Stop accepting a token issuer (mcp proxy issuers)"},
	{Name: "mcp_proxy_issuer:update", Class: "identity", Severity: "critical", Description: "Update the rules of a token issuer (mcp proxy issuers)"},
	{Name: "scope:create", Class: "identity", Severity: "critical", Description: "Create (scopes)"},
	{Name: "scope:delete", Class: "identity", Severity: "critical", Description: "Delete (scopes)"},
	{Name: "scope:update", Class: "identity", Severity: "critical", Description: "Update (scopes)"},
	{Name: "secret:read", Class: "read", Severity: "notice", Description: "Read (secrets)"},
	{Name: "secret:sync", Class: "read", Severity: "notice", Description: "Sync (secrets)"},
})

// action is the full name of one of Actions.
func action(name string) Action { return Action(gwperm.Namespace + ":" + name) }

// The actions the gateway's MCP tools are recorded under. Each is also the
// action of the REST route for the same operation.
var (
	// DeploymentRead is listing an agent's gateway deployments.
	DeploymentRead    = action("deployment:read")
	LLMProviderRead   = action("llm_provider_gateway:read")
	LLMProviderUpdate = action("llm_provider_gateway:update")
	MCPProxyRead      = action("mcp_proxy:read")
	// AgentConfigUpdate is a model or MCP configuration attached to an agent.
	AgentConfigUpdate = action("agent_config:update")
)

// Event is a webhook event type of the module, with the response body left
// out (WithoutData) for routes that return a credential.
type Event struct {
	Type        modkit.EventType
	WithoutData bool
}

// The module's webhook event types, named ai-gateway.<type>.
const (
	MCPProxyCreated       = "ai-gateway.mcp_proxy.created"
	MCPProxyUpdated       = "ai-gateway.mcp_proxy.updated"
	MCPProxyDeleted       = "ai-gateway.mcp_proxy.deleted"
	LLMProviderDeployed   = "ai-gateway.llm_provider.deployed"
	LLMProviderUndeployed = "ai-gateway.llm_provider.undeployed"
	GatewayCreated        = "ai-gateway.gateway.created"
	GatewayUpdated        = "ai-gateway.gateway.updated"
	GatewayDeleted        = "ai-gateway.gateway.deleted"
	AgentConfigurationSet = "ai-gateway.agent.configuration_updated"
	AgentAPIKeyCreated    = "ai-gateway.agent.api_key_created"
	AgentAPIKeyRotated    = "ai-gateway.agent.api_key_rotated"
	AgentAPIKeyRevoked    = "ai-gateway.agent.api_key_revoked"
	BudgetCreated         = "ai-gateway.budget.created"
	BudgetUpdated         = "ai-gateway.budget.updated"
	BudgetDeleted         = "ai-gateway.budget.deleted"
)

// withDetails gives each action the detail keys its records may carry.
func withDetails(actions []modkit.AuditAction) []modkit.AuditAction {
	keyFields := map[string]string{
		"ownerType": "enum", "ownerName": "name", "keyName": "name",
		"gatewayCount": "count", "gatewayConnected": "flag", "expiresAt": "name",
	}
	gatewayFields := map[string]string{
		"gatewayName": "name", "gatewayType": "enum", "vhost": "name", "environment": "name",
		// A refused request whose body named another organization.
		"requestedOrgId": "identifier",
	}
	// Names only: tools with rules and the claim keys they use, never claim values or audiences.
	issuerFields := map[string]string{
		"toolRuleCount": "count", "toolNames": "name-list", "claimKeys": "name-list", "audienceOverridden": "flag",
	}
	issuerUpdateFields := map[string]string{
		"toolRuleCount": "count", "toolNames": "name-list", "claimKeys": "name-list", "audienceOverridden": "flag", "audienceChanged": "flag",
		"removedToolNames": "name-list", "removedClaimKeys": "name-list",
	}
	a2aProxyFields := map[string]string{
		"agentName": "name", "upstreamAuthHeader": "name", "upstreamAuthChanged": "flag",
	}
	details := map[string]map[string]string{
		"api_key:create": keyFields,
		"api_key:rotate": keyFields,
		"api_key:revoke": {"ownerType": "enum", "ownerName": "name", "keyName": "name", "gatewayCount": "count"},
		"api_key:issue_test": {
			"ownerType": "enum", "ownerName": "name", "keyName": "name", "expiresAt": "name", "rotated": "flag",
		},
		"api_key:sync": {"keyCount": "count"},
		"secret:sync":  {"secretCount": "count", "includeValues": "flag"},
		"secret:read":  {"secretId": "identifier", "secretVersion": "identifier"},
		"gateway_token:rotate": {
			"gatewayName": "name", "tokenId": "identifier", "expiresAt": "name", "requestedOrgId": "identifier",
		},
		"gateway_token:revoke":    {"gatewayName": "name", "tokenId": "identifier"},
		"gateway_span_key:create": {"gatewayName": "name", "keyId": "identifier"},
		"gateway_span_key:cancel": {"gatewayName": "name", "keyId": "identifier"},

		"gateway:create":        gatewayFields,
		"gateway:update":        gatewayFields,
		"gateway:delete":        gatewayFields,
		"gateway:push_manifest": {"policyCount": "count"},
		// A gateway sending its model price file: the models it listed and the ones added.
		"gateway:push_pricing": {"modelCount": "count", "addedCount": "count", "updatedCount": "count"},
		"budget:delete":        {"budgetName": "name"},
		// A Model's or model endpoint's gateway settings: the placement it changed, and an endpoint's API-key check.
		"model_gateway:update": {"gateways": "name-list", "placedGateways": "name-list", "removedGateways": "name-list"},
		"model_gateway:update_endpoint": {
			"gateways": "name-list", "placedGateways": "name-list", "removedGateways": "name-list",
			"apiKeyCheck": "flag", "apiKeyCheckChanged": "flag",
		},
		// An import: the budgets it created and the ones it updated.
		"budget:import": {
			"createdCount": "count", "updatedCount": "count", "createdNames": "name-list", "updatedNames": "name-list",
		},
		"mcp_proxy_issuer:create": issuerFields,
		"mcp_proxy_issuer:update": issuerUpdateFields,
		"mcp_proxy_issuer:delete": issuerFields,
		// A gateway pushing the artifacts it created: the items it sent and the ones that failed.
		"artifact:import": {"artifactCount": "count", "failedCount": "count"},

		"agent_config:update": {
			"configName": "name", "configType": "enum", "agentName": "name", "updatedFields": "name-list",
		},
		"agent_config:delete": {
			"configName": "name", "configType": "enum", "agentName": "name", "environmentCount": "count",
		},
		// Set when a write changes catalog membership, which v1 audited as its own update-catalog action.
		"llm_provider_gateway:update": {"inCatalog": "flag"},

		"agent:set_card_source": {"agentName": "name", "sourceUrl": "url"},
		// Removing the source of a proxied environment removes the proxy too.
		"agent:remove_card_source": a2aProxyFields,
		"a2a_proxy:create":         a2aProxyFields,
		"a2a_proxy:update":         a2aProxyFields,
		"a2a_proxy:delete":         a2aProxyFields,
	}
	for i := range actions {
		actions[i].Details = details[actions[i].Name]
	}
	return actions
}
