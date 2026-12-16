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

// Package shadowaidiscovery is the Shadow AI Discovery module: it finds the agents an organization runs outside
// Agent Manager (unregistered agents), on AI platforms it connects to and in source code a scan command reads.
//
// It is an optional module: the amp distribution links it, and an operator turns it on by listing it under
// `modules:` in amp.yaml.
package shadowaidiscovery

import (
	"context"
	"embed"
	"io/fs"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// Name is the module's name: its tables are mod_shadow_ai_discovery_* and its permissions are
// shadow_ai_discovery:<resource>:<action>.
const Name = "shadow-ai-discovery"

// Permissions, by their short names: the host names them shadow_ai_discovery:<name>.
const (
	PermFindingRead   = "finding:read"
	PermFindingCreate = "finding:create"
	PermFindingUpdate = "finding:update"
	PermFindingDelete = "finding:delete"
)

// roleAdmin is the predefined role the permissions are granted to. Only admins get them, as on main: a connection
// holds an AI platform's credential, and whoever can change a connection can send that credential to an endpoint of
// their choice.
const roleAdmin = "Agent Manager Admin"

func init() { modkit.Register(Module()) }

// Module returns the module, for tests that build their own host.
func Module() modkit.Module { return module{} }

type module struct{}

func (module) Manifest() modkit.Manifest {
	return modkit.Manifest{
		Name:        Name,
		DisplayName: "Shadow AI Discovery",
		Description: "Shadow AI Discovery: finds the agents an organization runs outside Agent Manager",
		CoreAPI:     modkit.CoreAPIVersion,
		Permissions: []modkit.Permission{
			{Name: PermFindingRead, DisplayName: "View Shadow AI Discovery", Description: "View AI platform connections, scans and the unregistered agents they found"},
			{Name: PermFindingCreate, DisplayName: "Add Shadow AI Discovery", Description: "Add AI platform connections and start scans"},
			{Name: PermFindingUpdate, DisplayName: "Change Shadow AI Discovery", Description: "Change and test AI platform connections, upload inventories and scan results, cancel scans and onboard unregistered agents"},
			{Name: PermFindingDelete, DisplayName: "Delete Shadow AI Discovery", Description: "Delete AI platform connections, scans and unregistered agents"},
		},
		RoleGrants: map[string][]string{
			roleAdmin: {PermFindingRead, PermFindingCreate, PermFindingUpdate, PermFindingDelete},
		},
	}
}

//go:embed migrations
var migrations embed.FS

// Migrations creates the module's tables (mod_shadow_ai_discovery_*), rendered from schema/ by make schema.
func (module) Migrations() fs.FS {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}

// DeleteHooks registers nothing yet.
func (module) DeleteHooks(modkit.Hooks) {}

// Start registers nothing yet.
func (module) Start(context.Context, modkit.Runtime) error { return nil }
