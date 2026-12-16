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
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/controllers"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/services"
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

// Start mounts the module's routes: platform connections, scans and the agents they found.
func (module) Start(_ context.Context, rt modkit.Runtime) error {
	allowPrivate, err := allowPrivateEndpoints(rt.Config(settingAllowPrivateEndpoints))
	if err != nil {
		return err
	}
	log := rt.Logger()
	svc := services.NewShadowAgentService(repositories.NewShadowAgentRepository(rt.DB()), newConnectors(allowPrivate, log),
		rt.Secrets(), allowPrivate, log)
	// A connection is an organization's first row here: the core creates the organization first, if no core route
	// has yet.
	ensureOrg := func(r *http.Request, orgID string) error {
		_, err := rt.Core().EnsureOrg(r.Context(), orgID)
		return err
	}
	registerRoutes(rt, controllers.NewShadowAgentController(svc, ensureOrg, log))
	return nil
}
