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
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"strings"

	"github.com/google/uuid"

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

// Audit actions, by their short names: the host records them as shadow_ai_discovery:<name>. They are main's
// shadow agent actions, so each record says what was done, not only which permission allowed it.
const (
	ActionConnectionCreate = "connection:create"
	ActionConnectionUpdate = "connection:update"
	ActionConnectionDelete = "connection:delete"
	ActionConnectionTest   = "connection:test"
	ActionScanCreate       = "scan:create"
	ActionScanCancel       = "scan:cancel"
	ActionScanDelete       = "scan:delete"
	ActionScanClear        = "scan:clear"
	ActionFindingOnboard   = "finding:onboard"
	ActionFindingDelete    = "finding:delete"
	ActionFindingClear     = "finding:clear"
	ActionInventoryUpload  = "inventory:upload"
	// ActionScanResultsUpload is the upload of a source code scan's results file from the console.
	ActionScanResultsUpload = "scan_result:upload"
)

// connectionDetails are what a connection change records: its platform, the scheme and host of its main endpoint, and
// whether its credential changed. The credential never reaches the record.
var connectionDetails = map[string]string{
	services.AuditDetailProvider:      "enum",
	services.AuditDetailEndpoint:      "url",
	services.AuditDetailSecretChanged: "flag",
}

// auditActions are the module's audit actions. A connection holds an AI platform's credential, so its changes are
// credential actions; the rest change the organization's configuration.
func auditActions() []modkit.AuditAction {
	updateDetails := maps.Clone(connectionDetails)
	// An endpoint moved to another origin, so the stored credential was discarded and entered again.
	updateDetails[services.AuditDetailEndpointsChanged] = "flag"
	notice := func(name, description string, details map[string]string) modkit.AuditAction {
		return modkit.AuditAction{Name: name, Class: "config", Severity: "notice", Description: description, Details: details}
	}
	return []modkit.AuditAction{
		{Name: ActionConnectionCreate, Class: "credential", Description: "Add an AI platform connection", Details: connectionDetails},
		{Name: ActionConnectionUpdate, Class: "credential", Description: "Change an AI platform connection", Details: updateDetails},
		{Name: ActionConnectionDelete, Class: "credential", Description: "Delete an AI platform connection", Details: connectionDetails},
		// A test reads the platform with the stored credential.
		notice(ActionConnectionTest, "Test an AI platform connection", nil),
		// A source code scan command records its connection and the pending scan; a cloud scan records nothing more.
		notice(ActionScanCreate, "Start a scan, or create a source code scan command", map[string]string{
			services.AuditDetailProvider: "enum",
			services.AuditDetailScanID:   "identifier",
		}),
		notice(ActionScanCancel, "Cancel a scan", nil),
		notice(ActionScanDelete, "Delete a scan", nil),
		notice(ActionScanClear, "Delete the finished scans", nil),
		notice(ActionFindingOnboard, "Onboard an unmanaged agent as an Agent Manager agent",
			map[string]string{services.AuditDetailAgentID: "identifier"}),
		notice(ActionFindingDelete, "Delete an unmanaged agent", nil),
		notice(ActionFindingClear, "Delete every unmanaged agent", nil),
		// The file's agents are counted, never named.
		notice(ActionInventoryUpload, "Upload an agent inventory file", map[string]string{
			services.AuditDetailProvider:       "enum",
			services.AuditDetailScanID:         "identifier",
			services.AuditDetailFormat:         "enum",
			services.AuditDetailAgentsRead:     "count",
			services.AuditDetailAgents:         "count",
			services.AuditDetailLeftOut:        "count",
			services.AuditDetailIgnoredColumns: "count",
		}),
		// The results' agents and repositories are counted, never named.
		notice(ActionScanResultsUpload, "Upload the results file of a source code scan", map[string]string{
			services.AuditDetailProvider:            "enum",
			services.AuditDetailScanID:              "identifier",
			services.AuditDetailAgents:              "count",
			services.AuditDetailScannedRepositories: "count",
			services.AuditDetailFailedRepositories:  "count",
			services.AuditDetailComplete:            "flag",
		}),
	}
}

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
		AuditActions: auditActions(),
		Settings: []modkit.Setting{
			{Key: settingAllowPrivateEndpoints, Default: "false", Description: "true lets AI platform connections reach private, loopback or link-local addresses and use plain http://. Leave it off unless the platforms run on this network.", Advanced: true},
			{Key: services.SettingScannerImage, Description: "The container image of the source code scan command (GitHub), which runs on the customer's machine; for example, an image built from shadow-agent-runner. Unset, source code scans are refused."},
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

// DeleteHooks unlinks a deleted agent's unmanaged agents, in the delete's transaction, whether the module is on or
// off: they are listed as unmanaged again. A project that has agents cannot be deleted, so no other delete is hooked.
func (module) DeleteHooks(h modkit.Hooks) {
	h.OnDelete(modkit.ResourceAgent, modkit.Finalize, func(ctx context.Context, req modkit.HookRequest) error {
		agentID, err := uuid.Parse(req.ID)
		if err != nil {
			return fmt.Errorf("the deleted agent's id %q is not a UUID: %w", req.ID, err)
		}
		_, err = repositories.NewShadowAgentRepository(req.Tx).UnlinkAgent(ctx, req.Tx, req.OrgID, agentID)
		return err
	})
}

// Start mounts the module's routes (platform connections, scans and the agents they found) and starts the scan
// worker.
func (module) Start(_ context.Context, rt modkit.Runtime) error {
	allowPrivate, err := allowPrivateEndpoints(rt.Config(settingAllowPrivateEndpoints))
	if err != nil {
		return err
	}
	log := rt.Logger()
	repo := repositories.NewShadowAgentRepository(rt.DB())
	connectors := newConnectors(allowPrivate, log)
	svc := services.NewShadowAgentService(repo, connectors, rt.Core(), rt.Secrets(), allowPrivate,
		strings.TrimSpace(rt.Config(services.SettingScannerImage)), log)
	// The scan worker runs the queued scans. It runs on every replica; each scan is claimed with a lease, so one
	// worker runs it, and another takes it over if that worker dies.
	scanner := services.NewShadowAgentScanner(repo, connectors, rt.Secrets(), log)
	rt.Go("scanner", scanner.Run)
	// A connection is an organization's first row here: the core creates the organization first, if no core route
	// has yet.
	ensureOrg := func(r *http.Request, orgID string) error {
		_, err := rt.Core().EnsureOrg(r.Context(), orgID)
		return err
	}
	registerRoutes(rt, controllers.NewShadowAgentController(svc, ensureOrg, log))
	return nil
}
