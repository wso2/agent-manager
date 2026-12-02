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
// declares them in its manifest as <resource>.<action>; the host names them
// ai-hub:<resource>.<action>, which ThunderID issues as the
// amp:ai-hub:<resource>.<action> scopes.
package portalperm

import "strings"

// Module is the name of the module that owns these permissions.
const Module = "ai-hub"

// The module's permissions, by their full names.
const (
	PortalsRead   = "ai-hub:portals.read"
	PortalsCreate = "ai-hub:portals.create"
	PortalsUpdate = "ai-hub:portals.update"
	PortalsDelete = "ai-hub:portals.delete"
)

// Short is a permission's name within the module, as the manifest and the
// module runtime take it.
func Short(p string) string { return strings.TrimPrefix(p, Module+":") }

// Action is a permission's name within the module, with its ThunderID
// display name and what it lets a caller do.
type Action struct{ Name, DisplayName, Description string }

// Actions are the module's permissions, in the order ThunderID lists them.
var Actions = []Action{
	{"portals.read", "Read API Portals", "View the API portals the organization publishes to"},
	{"portals.create", "Register API Portals", "Register an API portal and the shared key it accepts"},
	{"portals.update", "Update API Portals", "Change an API portal's registration or rotate its shared key"},
	{"portals.delete", "Remove API Portals", "Remove an API portal registration"},
}

// The core's predefined roles, which RoleGrants gives the module's permissions to.
const (
	RoleAdmin            = "Agent Manager Admin"
	RoleAILead           = "AI Lead"
	RolePlatformEngineer = "Platform Engineer"
)

// RoleGrants gives the module's permissions, by short name, to the predefined
// roles: admins manage portals; AI leads and platform engineers see them.
var RoleGrants = map[string][]string{
	RoleAdmin:            {"portals.read", "portals.create", "portals.update", "portals.delete"},
	RoleAILead:           {"portals.read"},
	RolePlatformEngineer: {"portals.read"},
}
