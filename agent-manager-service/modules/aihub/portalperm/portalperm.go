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

// Package portalperm holds the AI Hub's publishing permissions. The module
// declares them in its manifest as <resource>:<action>; the host names them
// ai_hub:<resource>:<action>, which ThunderID issues as the
// amp:ai_hub:<resource>:<action> scopes.
package portalperm

import "strings"

// Module is the name of the module that owns these permissions.
const Module = "ai-hub"

// Namespace is the module's permission namespace: its name with "-" as "_"
// (modkit.PermissionNamespace).
const Namespace = "ai_hub"

// The module's permissions, by their full names.
const (
	APIPortalRead   = "ai_hub:api_portal:read"
	APIPortalCreate = "ai_hub:api_portal:create"
	APIPortalUpdate = "ai_hub:api_portal:update"
	APIPortalDelete = "ai_hub:api_portal:delete"
)

// Short is a permission's name within the module, as the manifest and the
// module runtime take it.
func Short(p string) string { return strings.TrimPrefix(p, Namespace+":") }

// Action is a permission's name within the module, with its ThunderID
// display name and what it lets a caller do.
type Action struct{ Name, DisplayName, Description string }

// Actions are the module's permissions, in the order ThunderID lists them.
var Actions = []Action{
	{"api_portal:read", "View AI Hubs", "View the AI Hubs (API portals) the organization publishes to"},
	{"api_portal:create", "Add AI Hubs", "Add an AI Hub and the Portal Access Key it accepts"},
	{"api_portal:update", "Change AI Hubs", "Change an AI Hub or replace its Portal Access Key"},
	{"api_portal:delete", "Remove AI Hubs", "Remove an AI Hub"},
}

// The core's predefined roles, which RoleGrants gives the module's permissions to.
const (
	RoleAdmin            = "Agent Manager Admin"
	RoleAILead           = "AI Lead"
	RolePlatformEngineer = "Platform Engineer"
	RoleDeveloper        = "Developer"
)

// RoleGrants gives the module's permissions, by short name, to the predefined
// roles: admins and platform engineers manage AI Hubs, as Platform API's operator
// role manages API portals; AI leads and developers see them, as its publisher and
// viewer roles do.
var RoleGrants = map[string][]string{
	RoleAdmin:            {"api_portal:read", "api_portal:create", "api_portal:update", "api_portal:delete"},
	RoleAILead:           {"api_portal:read"},
	RolePlatformEngineer: {"api_portal:read", "api_portal:create", "api_portal:update", "api_portal:delete"},
	RoleDeveloper:        {"api_portal:read"},
}
