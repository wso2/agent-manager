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

package gwapi

import (
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwctl"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
)

func registerAgentIdentityRoutes(rr Router, ctrl gwctl.AgentIdentityController) {
	// Groups
	rr.HandleFuncWithValidationAndAuthz("GET /agent-identities/groups", gwperm.AgentIdentityRead, inDefaultEnvironment(ctrl.ListGroups))
	rr.HandleFuncWithValidationAndAuthz("POST /agent-identities/groups", gwperm.AgentIdentityCreate,
		inDefaultEnvironment(rr.Track("amp.security-access.identity-group-role", identityGroupRoleDims("group", "created-agent-identity-group"), ctrl.CreateGroup)))
	rr.HandleFuncWithValidationAndAuthz("GET /agent-identities/groups/{groupID}", gwperm.AgentIdentityRead, inDefaultEnvironment(ctrl.GetGroup))
	rr.HandleFuncWithValidationAndAuthz("PUT /agent-identities/groups/{groupID}", gwperm.AgentIdentityUpdate,
		inDefaultEnvironment(rr.Track("amp.security-access.identity-group-role", identityGroupRoleDims("group", "updated-agent-identity-group"), ctrl.UpdateGroup)))
	rr.HandleFuncWithValidationAndAuthz("DELETE /agent-identities/groups/{groupID}", gwperm.AgentIdentityDelete,
		inDefaultEnvironment(rr.Track("amp.security-access.identity-group-role", identityGroupRoleDims("group", "deleted-agent-identity-group"), ctrl.DeleteGroup)))
	rr.HandleFuncWithValidationAndAuthz("GET /agent-identities/groups/{groupID}/members", gwperm.AgentIdentityRead, inDefaultEnvironment(ctrl.GetGroupMembers))
	rr.HandleFuncWithValidationAndAuthz("POST /agent-identities/groups/{groupID}/members/add", gwperm.AgentIdentityUpdate,
		inDefaultEnvironment(rr.Track("amp.security-access.identity-group-role", identityGroupRoleDims("group", "added-agent-identity-group-member"), ctrl.AddGroupMembers)))
	rr.HandleFuncWithValidationAndAuthz("POST /agent-identities/groups/{groupID}/members/remove", gwperm.AgentIdentityUpdate,
		inDefaultEnvironment(rr.Track("amp.security-access.identity-group-role", identityGroupRoleDims("group", "removed-agent-identity-group-member"), ctrl.RemoveGroupMembers)))
	rr.HandleFuncWithValidationAndAuthz("GET /agent-identities/groups/{groupID}/roles", gwperm.AgentIdentityRead, inDefaultEnvironment(ctrl.GetGroupRoles))

	// Roles
	rr.HandleFuncWithValidationAndAuthz("GET /agent-identities/roles", gwperm.AgentIdentityRead, inDefaultEnvironment(ctrl.ListRoles))
	rr.HandleFuncWithValidationAndAuthz("POST /agent-identities/roles", gwperm.AgentIdentityCreate,
		inDefaultEnvironment(rr.Track("amp.security-access.identity-group-role", identityGroupRoleDims("role", "created-agent-identity-role"), ctrl.CreateRole)))
	rr.HandleFuncWithValidationAndAuthz("GET /agent-identities/roles/{roleID}", gwperm.AgentIdentityRead, inDefaultEnvironment(ctrl.GetRole))
	rr.HandleFuncWithValidationAndAuthz("PUT /agent-identities/roles/{roleID}", gwperm.AgentIdentityUpdate,
		inDefaultEnvironment(rr.Track("amp.security-access.identity-group-role", identityGroupRoleDims("role", "updated-agent-identity-role"), ctrl.UpdateRole)))
	rr.HandleFuncWithValidationAndAuthz("DELETE /agent-identities/roles/{roleID}", gwperm.AgentIdentityDelete,
		inDefaultEnvironment(rr.Track("amp.security-access.identity-group-role", identityGroupRoleDims("role", "deleted-agent-identity-role"), ctrl.DeleteRole)))
	rr.HandleFuncWithValidationAndAuthz("GET /agent-identities/roles/{roleID}/assignments", gwperm.AgentIdentityRead, inDefaultEnvironment(ctrl.GetRoleAssignments))
	rr.HandleFuncWithValidationAndAuthz("POST /agent-identities/roles/{roleID}/assignments/add", gwperm.AgentIdentityUpdate,
		inDefaultEnvironment(rr.Track("amp.security-access.identity-group-role", identityGroupRoleDims("role", "added-agent-identity-role-assignee"), ctrl.AddRoleAssignees)))
	rr.HandleFuncWithValidationAndAuthz("POST /agent-identities/roles/{roleID}/assignments/remove", gwperm.AgentIdentityUpdate,
		inDefaultEnvironment(rr.Track("amp.security-access.identity-group-role", identityGroupRoleDims("role", "removed-agent-identity-role-assignee"), ctrl.RemoveRoleAssignees)))

	// Agents picker
	rr.HandleFuncWithValidationAndAuthz("GET /agent-identities/agents", gwperm.AgentIdentityRead, inDefaultEnvironment(ctrl.ListAgents))
}

// identityGroupRoleDims builds the growth-analytics dimensions for
// "amp.security-access.identity-group-role", tagging whether the route
// operates on a group or a role and which action it performs.
func identityGroupRoleDims(resourceType, action string) map[string]any {
	return map[string]any{"resource_type": resourceType, "action": action}
}
