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

package rbac

// Permission is a typed string representing an OAuth2 scope (without the resource server prefix).
type Permission string

// ResourceServer is the amp resource server's Thunder resource HANDLE — the prefix Thunder
// composes every scope string from (handle + delimiter, never the resource server's identifier),
// so this must stay "amp" regardless of what ResourceServerIdentifier is set to.
const ResourceServer = "amp"

// ResourceServerIdentifier is the amp resource server's Thunder IDENTIFIER (RFC 8707 resource
// indicator / the token's aud claim) — a SEPARATE field from ResourceServer above, because Thunder
// requires resource identifiers to be absolute URIs while ResourceServer stays the bare handle
// "amp". Must be kept in sync with 60-amp-resource-server.yaml's `identifier` in the Thunder
// extension chart. findResourceServerID must look this value up specifically, or it silently
// finds no match and every permission list comes back empty.
const ResourceServerIdentifier = "urn:wso2:amp"

// Scope returns the OAuth2 scope string for this permission as Thunder issues it (e.g. "amp:org:read").
// Thunder builds permissions as <resource-server-handle>:<resource>:<action>.
func (p Permission) Scope() string {
	return ResourceServer + ":" + string(p)
}

// MainMCPScopes returns exactly the permission scopes required by the tools
// the core registers on the Agent Manager MCP endpoint. The tools of active
// modules add their own.
func MainMCPScopes() []string {
	permissions := []Permission{
		ProjectRead,
		ProjectCreate,
		ProjectUpdate,
		ProjectDelete,
		AgentRead,
		AgentCreate,
		AgentTokenManage,
		AgentBuild,
		AgentSuspend,
		AgentUpdate,
		AgentDelete,
		EnvironmentRead,
		LLMProviderRead,
		LLMProviderCreate,
		LLMProviderUpdate,
		LLMProviderDelete,
		LLMProviderTemplateRead,
		MCPServerRead,
		MCPServerCreate,
		MCPServerUpdate,
		MCPServerDelete,
		SubscriptionPlanRead,
	}
	scopes := make([]string, 0, len(permissions))
	for _, permission := range permissions {
		scopes = append(scopes, permission.Scope())
	}
	return scopes
}

// Org permissions
const (
	OrgRead                 Permission = "org:read"
	OrgModifySettings       Permission = "org:modify_settings"
	OrgInviteMember         Permission = "org:invite_member"
	OrgRemoveMember         Permission = "org:remove_member"
	OrgAssignRole           Permission = "org:assign_role"
	OrgManageIDP            Permission = "org:manage_idp"
	OrgManageServiceAccount Permission = "org:manage_service_account"
)

// Project permissions
const (
	ProjectCreate Permission = "project:create"
	ProjectRead   Permission = "project:read"
	ProjectUpdate Permission = "project:update"
	ProjectDelete Permission = "project:delete"
)

// Environment permissions
const (
	EnvironmentCreate Permission = "environment:create"
	EnvironmentRead   Permission = "environment:read"
	EnvironmentUpdate Permission = "environment:update"
	EnvironmentDelete Permission = "environment:delete"
)

// Identity provider permissions: the OAuth2 authorization servers registered for an organization.
const (
	IdentityProviderCreate Permission = "identity_provider:create"
	IdentityProviderRead   Permission = "identity_provider:read"
	IdentityProviderUpdate Permission = "identity_provider:update"
	IdentityProviderDelete Permission = "identity_provider:delete"
)

// OAuth2 key permissions: OAuth2 clients on the organization's identity providers. Token manage gets an
// access token with a client, which also takes its consumer secret.
const (
	OAuth2KeyCreate      Permission = "oauth2_key:create"
	OAuth2KeyRead        Permission = "oauth2_key:read"
	OAuth2KeyUpdate      Permission = "oauth2_key:update"
	OAuth2KeyDelete      Permission = "oauth2_key:delete"
	OAuth2KeyTokenManage Permission = "oauth2_key:token_manage"
)

// Agent permissions
const (
	AgentCreate      Permission = "agent:create"
	AgentRead        Permission = "agent:read"
	AgentUpdate      Permission = "agent:update"
	AgentDelete      Permission = "agent:delete"
	AgentBuild       Permission = "agent:build"
	AgentSuspend     Permission = "agent:suspend"
	AgentTokenManage Permission = "agent:token_manage"
)

// LLM provider template permissions
const (
	LLMProviderTemplateCreate Permission = "llm_provider_template:create"
	LLMProviderTemplateRead   Permission = "llm_provider_template:read"
	LLMProviderTemplateUpdate Permission = "llm_provider_template:update"
	LLMProviderTemplateDelete Permission = "llm_provider_template:delete"

	LLMProviderCreate Permission = "llm_provider:create"
	LLMProviderRead   Permission = "llm_provider:read"
	LLMProviderUpdate Permission = "llm_provider:update"
	LLMProviderDelete Permission = "llm_provider:delete"

	MCPServerCreate Permission = "mcp_server:create"
	MCPServerRead   Permission = "mcp_server:read"
	MCPServerUpdate Permission = "mcp_server:update"
	MCPServerDelete Permission = "mcp_server:delete"

	ModelCreate Permission = "model:create"
	ModelRead   Permission = "model:read"
	ModelUpdate Permission = "model:update"
	ModelDelete Permission = "model:delete"

	ModelEndpointCreate Permission = "model_endpoint:create"
	ModelEndpointRead   Permission = "model_endpoint:read"
	ModelEndpointUpdate Permission = "model_endpoint:update"
	ModelEndpointDelete Permission = "model_endpoint:delete"
)

// Catalog permissions. The catalog is the organization's view of its agents
// across every project. Agent Manager Admin and Developer have it by default.
const (
	CatalogItemRead Permission = "catalog_item:read"
)

// Subscription plan permissions. subscription_plan:delete deletes a plan nothing uses, and deprecates one.
const (
	SubscriptionPlanCreate Permission = "subscription_plan:create"
	SubscriptionPlanRead   Permission = "subscription_plan:read"
	SubscriptionPlanUpdate Permission = "subscription_plan:update"
	SubscriptionPlanDelete Permission = "subscription_plan:delete"
)

// Events permissions — event destinations, org subscriptions and the org's
// delivery log, granted to Admin only. Project and agent subscriptions are
// part of the project or agent and use their read and update permissions.
const (
	EventsRead   Permission = "events:read"
	EventsManage Permission = "events:manage"
)

// Role management permissions
const (
	RoleCreate Permission = "role:create"
	RoleRead   Permission = "role:read"
	RoleUpdate Permission = "role:update"
	RoleDelete Permission = "role:delete"
)

// Group management permissions
const (
	GroupCreate Permission = "group:create"
	GroupRead   Permission = "group:read"
	GroupUpdate Permission = "group:update"
	GroupDelete Permission = "group:delete"
)

// Profile permissions
const (
	ProfileRead             Permission = "profile:read"
	ProfileUpdateAttributes Permission = "profile:update_attributes"
)
