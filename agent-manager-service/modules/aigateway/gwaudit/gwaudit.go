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
	ResourceAPIKey  = "api-key"
	ResourceGateway = "gateway"
	ResourceAgent   = "agent"
)

// APIKeyOwner names the kind of resource an API key belongs to. Every API-key
// route shares one action, so without it the trail cannot tell an agent key
// from an LLM-provider key.
const (
	APIKeyOwnerAgent         = "agent"
	APIKeyOwnerLLMProvider   = "llm-provider"
	APIKeyOwnerLLMProxy      = "llm-proxy"
	APIKeyOwnerModelConfig   = "model-config"
	APIKeyOwnerMCPConfig     = "mcp-config"
	APIKeyOwnerModelEndpoint = "model-endpoint"
)

// Actions are the module's audit actions, by their manifest names.
var Actions = withDetails([]modkit.AuditAction{
	{Name: "agent_config:delete", Class: "config", Severity: "notice", Description: "Delete (agent configs)"},
	{Name: "agent_config:update", Class: "config", Severity: "info", Description: "Update (agent configs)"},
	{Name: "agent_identity:add_group_member", Class: "credential", Severity: "critical", Description: "Add group member (agent identities)"},
	{Name: "agent_identity:assign_role", Class: "credential", Severity: "critical", Description: "Assign role (agent identities)"},
	{Name: "agent_identity:create", Class: "credential", Severity: "critical", Description: "Create (agent identities)"},
	{Name: "agent_identity:delete", Class: "credential", Severity: "critical", Description: "Delete (agent identities)"},
	{Name: "agent_identity:remove_group_member", Class: "credential", Severity: "critical", Description: "Remove group member (agent identities)"},
	{Name: "agent_identity:unassign_role", Class: "credential", Severity: "critical", Description: "Unassign role (agent identities)"},
	{Name: "agent_identity:update", Class: "credential", Severity: "critical", Description: "Update (agent identities)"},
	{Name: "agent:refresh_a2a_proxy", Class: "config", Severity: "info", Description: "Refresh a2a proxy (agents)"},
	{Name: "agent:refresh_card", Class: "config", Severity: "info", Description: "Refresh card (agents)"},
	{Name: "agent:remove_a2a_proxy", Class: "credential", Severity: "critical", Description: "Remove a2a proxy (agents)"},
	{Name: "agent:remove_card_source", Class: "config", Severity: "notice", Description: "Remove card source (agents)"},
	{Name: "agent:set_a2a_proxy", Class: "credential", Severity: "critical", Description: "Set a2a proxy (agents)"},
	{Name: "agent:set_card_source", Class: "config", Severity: "info", Description: "Set card source (agents)"},
	{Name: "agent:update_deploy_settings", Class: "config", Severity: "info", Description: "Update deploy settings (agents)"},
	{Name: "api_key:create", Class: "credential", Severity: "critical", Description: "Create (api keys)"},
	{Name: "api_key:issue_test", Class: "credential", Severity: "notice", Description: "Issue test (api keys)"},
	{Name: "api_key:list", Class: "read", Severity: "notice", Description: "List (api keys)"},
	{Name: "api_key:revoke", Class: "credential", Severity: "critical", Description: "Revoke (api keys)"},
	{Name: "api_key:rotate", Class: "credential", Severity: "critical", Description: "Rotate (api keys)"},
	{Name: "api_key:sync", Class: "read", Severity: "notice", Description: "Sync (api keys)"},
	{Name: "artifact:check_exists", Class: "read", Severity: "info", Description: "Check exists (artifacts)"},
	{Name: "artifact:import", Class: "config", Severity: "info", Description: "Import (artifacts)"},
	{Name: "deployment:read", Class: "read", Severity: "info", Description: "Read (deployments)"},
	{Name: "deployment:sync", Class: "read", Severity: "notice", Description: "Sync (deployments)"},
	{Name: "gateway_token:list", Class: "read", Severity: "notice", Description: "List (gateway tokens)"},
	{Name: "gateway_token:revoke", Class: "credential", Severity: "critical", Description: "Revoke (gateway tokens)"},
	{Name: "gateway_token:rotate", Class: "credential", Severity: "critical", Description: "Rotate (gateway tokens)"},
	{Name: "gateway:create", Class: "config", Severity: "notice", Description: "Create (gateways)"},
	{Name: "gateway:delete", Class: "config", Severity: "warning", Description: "Delete (gateways)"},
	{Name: "gateway:list_identity_providers", Class: "read", Severity: "info", Description: "List identity providers (gateways)"},
	{Name: "gateway:push_manifest", Class: "config", Severity: "info", Description: "Push manifest (gateways)"},
	{Name: "gateway:read", Class: "read", Severity: "info", Description: "Read (gateways)"},
	{Name: "gateway:remove_identity_provider", Class: "credential", Severity: "critical", Description: "Remove identity provider (gateways)"},
	{Name: "gateway:set_identity_provider", Class: "credential", Severity: "critical", Description: "Set identity provider (gateways)"},
	{Name: "gateway:update", Class: "config", Severity: "notice", Description: "Update (gateways)"},
	{Name: "llm_provider_template:create", Class: "config", Severity: "info", Description: "Create (llm provider templates)"},
	{Name: "llm_provider_template:delete", Class: "config", Severity: "notice", Description: "Delete (llm provider templates)"},
	{Name: "llm_provider_template:update", Class: "config", Severity: "info", Description: "Update (llm provider templates)"},
	{Name: "llm_provider:create", Class: "config", Severity: "info", Description: "Create (llm providers)"},
	{Name: "llm_provider:delete", Class: "config", Severity: "notice", Description: "Delete (llm providers)"},
	{Name: "llm_provider:read", Class: "read", Severity: "info", Description: "Read (llm providers)"},
	{Name: "llm_provider:restore", Class: "deployment", Severity: "notice", Description: "Restore (llm providers)"},
	{Name: "llm_provider:update", Class: "config", Severity: "info", Description: "Update (llm providers)"},
	{Name: "llm_proxy:create", Class: "config", Severity: "info", Description: "Create (llm proxies)"},
	{Name: "llm_proxy:delete", Class: "config", Severity: "notice", Description: "Delete (llm proxies)"},
	{Name: "llm_proxy:restore", Class: "deployment", Severity: "notice", Description: "Restore (llm proxies)"},
	{Name: "llm_proxy:update", Class: "config", Severity: "info", Description: "Update (llm proxies)"},
	{Name: "mcp_server:create", Class: "config", Severity: "info", Description: "Create (mcp servers)"},
	{Name: "mcp_server:delete", Class: "config", Severity: "notice", Description: "Delete (mcp servers)"},
	{Name: "mcp_server:fetch_server_info", Class: "read", Severity: "info", Description: "Fetch server info (mcp servers)"},
	{Name: "mcp_server:read", Class: "read", Severity: "info", Description: "Read (mcp servers)"},
	{Name: "mcp_server:update", Class: "config", Severity: "info", Description: "Update (mcp servers)"},
	{Name: "model:create", Class: "config", Severity: "info", Description: "Create (models)"},
	{Name: "model:delete", Class: "config", Severity: "notice", Description: "Delete (models)"},
	{Name: "model:update", Class: "config", Severity: "info", Description: "Update (models)"},
	{Name: "model_endpoint:create", Class: "config", Severity: "info", Description: "Create (model endpoints)"},
	{Name: "model_endpoint:delete", Class: "config", Severity: "notice", Description: "Delete (model endpoints)"},
	{Name: "model_endpoint:update", Class: "config", Severity: "info", Description: "Update (model endpoints)"},
	{Name: "scope:create", Class: "identity", Severity: "critical", Description: "Create (scopes)"},
	{Name: "scope:delete", Class: "identity", Severity: "critical", Description: "Delete (scopes)"},
	{Name: "scope:update", Class: "identity", Severity: "critical", Description: "Update (scopes)"},
})

// action is the full name of one of Actions.
func action(name string) Action { return Action(gwperm.Namespace + ":" + name) }

// The actions the gateway's MCP tools are recorded under. Each is also the
// action of the REST route for the same operation.
var (
	// DeploymentRead is listing an agent's gateway deployments.
	DeploymentRead    = action("deployment:read")
	LLMProviderRead   = action("llm_provider:read")
	LLMProviderUpdate = action("llm_provider:update")
	MCPServerRead     = action("mcp_server:read")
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
	MCPServerCreated      = "ai-gateway.mcp_server.created"
	MCPServerUpdated      = "ai-gateway.mcp_server.updated"
	MCPServerDeleted      = "ai-gateway.mcp_server.deleted"
	LLMProviderCreated    = "ai-gateway.llm_provider.created"
	LLMProviderUpdated    = "ai-gateway.llm_provider.updated"
	LLMProviderDeleted    = "ai-gateway.llm_provider.deleted"
	LLMProviderDeployed   = "ai-gateway.llm_provider.deployed"
	LLMProviderUndeployed = "ai-gateway.llm_provider.undeployed"
	GatewayCreated        = "ai-gateway.gateway.created"
	GatewayUpdated        = "ai-gateway.gateway.updated"
	GatewayDeleted        = "ai-gateway.gateway.deleted"
	AgentConfigurationSet = "ai-gateway.agent.configuration_updated"
	AgentAPIKeyCreated    = "ai-gateway.agent.api_key_created"
	AgentAPIKeyRotated    = "ai-gateway.agent.api_key_rotated"
	AgentAPIKeyRevoked    = "ai-gateway.agent.api_key_revoked"
	ModelCreated          = "ai-gateway.model.created"
	ModelUpdated          = "ai-gateway.model.updated"
	ModelDeleted          = "ai-gateway.model.deleted"
	ModelEndpointCreated  = "ai-gateway.model_endpoint.created"
	ModelEndpointUpdated  = "ai-gateway.model_endpoint.updated"
	ModelEndpointDeleted  = "ai-gateway.model_endpoint.deleted"
)

// AgentBindingsChanged is published when an agent update changes its
// bindings, for the module's own handler; it is not a webhook type.
const AgentBindingsChanged = "ai-gateway.agent.bindings_changed"

// Events are the module's event types: its webhook types and the ones only
// its own handlers receive.
var Events = []modkit.EventType{
	{Name: AgentBindingsChanged, Description: "An agent's LLM or MCP bindings changed."},
	{Name: MCPServerCreated, Scope: "org", Description: "An MCP server was added."},
	{Name: MCPServerUpdated, Scope: "org", Description: "An MCP server was updated."},
	{Name: MCPServerDeleted, Scope: "org", Description: "An MCP server was deleted."},
	{Name: LLMProviderCreated, Scope: "org", Description: "An LLM provider was added."},
	{Name: LLMProviderUpdated, Scope: "org", Description: "An LLM provider was updated."},
	{Name: LLMProviderDeleted, Scope: "org", Description: "An LLM provider was deleted."},
	{Name: LLMProviderDeployed, Scope: "org", Description: "An LLM provider was deployed to a gateway."},
	{Name: LLMProviderUndeployed, Scope: "org", Description: "An LLM provider was undeployed from a gateway."},
	{Name: GatewayCreated, Scope: "org", Description: "A gateway was registered."},
	{Name: GatewayUpdated, Scope: "org", Description: "A gateway was updated."},
	{Name: GatewayDeleted, Scope: "org", Description: "A gateway was deleted."},
	{Name: AgentConfigurationSet, Scope: "agent", Description: "The agent's gateway deploy settings changed."},
	{Name: AgentAPIKeyCreated, Scope: "agent", Description: "An API key was created for the agent."},
	{Name: AgentAPIKeyRotated, Scope: "agent", Description: "An API key was rotated."},
	{Name: AgentAPIKeyRevoked, Scope: "agent", Description: "An API key was revoked."},
	{Name: ModelCreated, Scope: "org", Description: "A Model was added."},
	{Name: ModelUpdated, Scope: "org", Description: "A Model was updated."},
	{Name: ModelDeleted, Scope: "org", Description: "A Model was deleted."},
	{Name: ModelEndpointCreated, Scope: "org", Description: "A model endpoint was added."},
	{Name: ModelEndpointUpdated, Scope: "org", Description: "A model endpoint was updated."},
	{Name: ModelEndpointDeleted, Scope: "org", Description: "A model endpoint was deleted."},
}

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
	// jwksUri and skipTlsVerify are the trust inputs themselves.
	idpFields := map[string]string{
		"gatewayName": "name", "identityProviderName": "name", "issuer": "name",
		"jwksUri": "url", "skipTlsVerify": "flag",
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
		"gateway_token:rotate": {
			"gatewayName": "name", "tokenId": "identifier", "expiresAt": "name", "requestedOrgId": "identifier",
		},
		"gateway_token:revoke": {"gatewayName": "name", "tokenId": "identifier"},

		"gateway:create":                   gatewayFields,
		"gateway:update":                   gatewayFields,
		"gateway:delete":                   gatewayFields,
		"gateway:set_identity_provider":    idpFields,
		"gateway:remove_identity_provider": idpFields,
		"gateway:push_manifest":            {"policyCount": "count"},
		"artifact:import":                  {"artifactCount": "count", "failedCount": "count"},

		"agent_config:update": {
			"configName": "name", "configType": "enum", "agentName": "name", "updatedFields": "name-list",
		},
		"agent_config:delete": {
			"configName": "name", "configType": "enum", "agentName": "name", "environmentCount": "count",
		},
		// Set when a write changes catalog membership, which v1 audited as its own update-catalog action.
		"llm_provider:create": {"inCatalog": "flag"},
		"llm_provider:update": {"inCatalog": "flag"},
		// Set when an update was forced over the agent model configurations it breaks.
		"model:update":          {"forced": "flag", "affectedBindings": "name-list"},
		"model_endpoint:update": {"forced": "flag", "affectedBindings": "name-list"},

		"agent:set_card_source": {"agentName": "name", "sourceUrl": "url"},
		// Removing the source of a proxied environment removes the proxy too.
		"agent:remove_card_source": a2aProxyFields,
		"agent:set_a2a_proxy":      a2aProxyFields,
		"agent:remove_a2a_proxy":   a2aProxyFields,
	}
	for i := range actions {
		actions[i].Details = details[actions[i].Name]
	}
	return actions
}
