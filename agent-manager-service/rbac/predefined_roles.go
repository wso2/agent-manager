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

const (
	RoleAdmin            = "Agent Manager Admin"
	RoleDeveloper        = "Developer"
	RoleAILead           = "AI Lead"
	RolePlatformEngineer = "Platform Engineer"
)

// PredefinedRolePermissions maps each predefined role name to its set of permissions.
// Used at bootstrap time to register role→scope bindings on the Thunder resource server.
var PredefinedRolePermissions = map[string][]Permission{
	RoleAdmin: {
		OrgRead, OrgModifySettings, OrgInviteMember, OrgRemoveMember,
		OrgAssignRole, OrgManageIDP, OrgManageServiceAccount,
		ProjectCreate, ProjectRead, ProjectUpdate, ProjectDelete,
		EnvironmentCreate, EnvironmentRead, EnvironmentUpdate, EnvironmentDelete,
		IdentityProviderCreate, IdentityProviderRead, IdentityProviderUpdate, IdentityProviderDelete,
		OAuth2KeyCreate, OAuth2KeyRead, OAuth2KeyUpdate, OAuth2KeyDelete, OAuth2KeyTokenManage,
		AgentCreate, AgentRead, AgentUpdate, AgentDelete, AgentBuild,
		AgentSuspend, AgentTokenManage,
		LLMProviderTemplateCreate, LLMProviderTemplateRead, LLMProviderTemplateUpdate, LLMProviderTemplateDelete,
		LLMProviderCreate, LLMProviderRead, LLMProviderUpdate, LLMProviderDelete,
		MCPServerCreate, MCPServerRead, MCPServerUpdate, MCPServerDelete,
		ModelCreate, ModelRead, ModelUpdate, ModelDelete,
		ModelEndpointCreate, ModelEndpointRead, ModelEndpointUpdate, ModelEndpointDelete,
		CatalogItemRead,
		SubscriptionPlanCreate, SubscriptionPlanRead, SubscriptionPlanUpdate, SubscriptionPlanDelete,
		EventsRead, EventsManage,
		RoleCreate, RoleRead, RoleUpdate, RoleDelete,
		GroupCreate, GroupRead, GroupUpdate, GroupDelete,
		ProfileRead, ProfileUpdateAttributes,
	},

	RoleDeveloper: {
		OrgRead,
		ProjectCreate, ProjectRead, ProjectUpdate, ProjectDelete,
		EnvironmentRead,
		IdentityProviderRead,
		OAuth2KeyCreate, OAuth2KeyRead, OAuth2KeyUpdate, OAuth2KeyDelete, OAuth2KeyTokenManage,
		AgentCreate, AgentRead, AgentUpdate, AgentDelete, AgentBuild,
		AgentSuspend, AgentTokenManage,
		LLMProviderTemplateRead, LLMProviderRead, MCPServerRead, ModelRead, ModelEndpointRead,
		SubscriptionPlanRead,
		CatalogItemRead,
		ProfileRead, ProfileUpdateAttributes,
	},

	RoleAILead: {
		OrgRead,
		ProjectRead,
		EnvironmentRead,
		IdentityProviderRead,
		OAuth2KeyCreate, OAuth2KeyRead, OAuth2KeyUpdate, OAuth2KeyDelete, OAuth2KeyTokenManage,
		AgentRead, AgentBuild, AgentSuspend,
		LLMProviderTemplateCreate, LLMProviderTemplateRead, LLMProviderTemplateUpdate, LLMProviderTemplateDelete,
		LLMProviderCreate, LLMProviderRead, LLMProviderUpdate, LLMProviderDelete,
		MCPServerCreate, MCPServerRead, MCPServerUpdate, MCPServerDelete,
		ModelCreate, ModelRead, ModelUpdate, ModelDelete,
		ModelEndpointCreate, ModelEndpointRead, ModelEndpointUpdate, ModelEndpointDelete,
		SubscriptionPlanRead,
		ProfileRead, ProfileUpdateAttributes,
	},

	RolePlatformEngineer: {
		OrgRead,
		ProjectCreate, ProjectRead, ProjectUpdate, ProjectDelete,
		EnvironmentCreate, EnvironmentRead, EnvironmentUpdate, EnvironmentDelete,
		IdentityProviderCreate, IdentityProviderRead, IdentityProviderUpdate, IdentityProviderDelete,
		OAuth2KeyCreate, OAuth2KeyRead, OAuth2KeyUpdate, OAuth2KeyDelete, OAuth2KeyTokenManage,
		AgentRead, AgentBuild, AgentSuspend,
		LLMProviderTemplateCreate, LLMProviderTemplateRead, LLMProviderTemplateUpdate, LLMProviderTemplateDelete,
		LLMProviderCreate, LLMProviderRead, LLMProviderUpdate, LLMProviderDelete,
		MCPServerCreate, MCPServerRead, MCPServerUpdate, MCPServerDelete,
		ModelCreate, ModelRead, ModelUpdate, ModelDelete,
		ModelEndpointCreate, ModelEndpointRead, ModelEndpointUpdate, ModelEndpointDelete,
		SubscriptionPlanCreate, SubscriptionPlanRead, SubscriptionPlanUpdate, SubscriptionPlanDelete,
		ProfileRead, ProfileUpdateAttributes,
	},
}
