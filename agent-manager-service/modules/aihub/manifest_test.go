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

package aihub

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalperm"
)

// The short names the routes use are the manifest's permissions: the webhook secrets' and publishing's. Plans are
// core resources (subscription_plan:*), not the module's.
func TestPermissionNamesMatchManifest(t *testing.T) {
	mf := Module().Manifest()
	var names []string
	for _, p := range mf.Permissions {
		names = append(names, p.Name)
	}
	assert.Equal(t, Name, mf.Name)
	want := []string{
		PermWebhookSecretRead, PermWebhookSecretCreate, PermWebhookSecretRotate, PermWebhookSecretDelete,
	}
	for _, a := range portalperm.Actions {
		want = append(want, a.Name)
	}
	assert.ElementsMatch(t, want, names)
}

// As in Platform API, platform engineers manage AI Hubs with admins (its operator role); AI leads and developers see them.
func TestPortalRoleGrants(t *testing.T) {
	grants := Module().Manifest().RoleGrants
	manage := []string{"api_portal:read", "api_portal:create", "api_portal:update", "api_portal:delete"}
	assert.Subset(t, grants[portalperm.RoleAdmin], manage)
	assert.Subset(t, grants[portalperm.RolePlatformEngineer], manage)
	assert.Contains(t, grants[portalperm.RoleAILead], "api_portal:read")
	assert.NotContains(t, grants[portalperm.RoleAILead], "api_portal:create")
	assert.Contains(t, grants[portalperm.RoleDeveloper], "api_portal:read")
	assert.NotContains(t, grants[portalperm.RoleDeveloper], "api_portal:create")
}

// Publishing permissions follow the API Control Plane's roles: admins and publishers (AI Lead)
// read, edit and publish; operators (Platform Engineer) and viewers (Developer) only read drafts
// and listings.
func TestPublicationRoleGrants(t *testing.T) {
	grants := Module().Manifest().RoleGrants
	read := []string{"publication:read", "publication:draft_read"}
	change := []string{"publication:draft_update", "publication:mcp_proxy_publish", "publication:agent_publish"}
	for _, role := range []string{portalperm.RoleAdmin, portalperm.RoleAILead} {
		assert.Subset(t, grants[role], append(read, change...), role)
	}
	for _, role := range []string{portalperm.RolePlatformEngineer, portalperm.RoleDeveloper} {
		assert.Subset(t, grants[role], read, role)
		for _, p := range change {
			assert.NotContains(t, grants[role], p, role)
		}
	}
}

// Publishing agents is its own permission, declared and granted as publishing MCP servers is.
func TestAgentPublishPermission(t *testing.T) {
	assert.Equal(t, "ai_hub:publication:agent_publish", portalperm.PublicationAgentPublish)
	assert.Equal(t, "publication:agent_publish", portalperm.Short(portalperm.PublicationAgentPublish))
	mf := Module().Manifest()
	declared := false
	for _, p := range mf.Permissions {
		if p.Name == "publication:agent_publish" {
			declared = true
			assert.NotEmpty(t, p.DisplayName)
		}
	}
	assert.True(t, declared)
	grants := mf.RoleGrants
	assert.Contains(t, grants[portalperm.RoleAdmin], "publication:agent_publish")
	assert.Contains(t, grants[portalperm.RoleAILead], "publication:agent_publish")
	assert.NotContains(t, grants[portalperm.RolePlatformEngineer], "publication:agent_publish")
	assert.NotContains(t, grants[portalperm.RoleDeveloper], "publication:agent_publish")
}

// The module ships its migrations, rendered from schema/.
func TestModuleFiles(t *testing.T) {
	assert.NotNil(t, Module().Migrations())
}

// Webhook secrets follow the API Control Plane's roles, except that platform engineers, who
// add AI Hubs, also issue and rotate a hub's secret: here the person adding a hub does that
// step, which the API Control Plane does itself. Developers read them, as its viewers.
func TestWebhookSecretRoleGrants(t *testing.T) {
	grants := Module().Manifest().RoleGrants
	assert.Subset(t, grants["Platform Engineer"], []string{PermWebhookSecretRead, PermWebhookSecretCreate, PermWebhookSecretRotate})
	assert.NotContains(t, grants["Platform Engineer"], PermWebhookSecretDelete)
	assert.Contains(t, grants["Developer"], PermWebhookSecretRead)
	assert.NotContains(t, grants["Developer"], PermWebhookSecretCreate)
	assert.NotContains(t, grants["AI Lead"], PermWebhookSecretRead)
}
