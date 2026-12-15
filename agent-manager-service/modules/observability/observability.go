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

// Package observability is an installable module for an organization's
// traces. Their content is served by observability-query, outside amp.
package observability

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

const (
	// Name is the module's name.
	Name = "observability"
	// PermTracesRead lets a caller read the organization's traces.
	PermTracesRead = "trace:read"
	// TracesRead is PermTracesRead's full name, as the host names it.
	TracesRead = "observability:trace:read"
)

func init() {
	modkit.Register(module{})
}

// New returns the module.
func New() modkit.Module {
	return module{}
}

type module struct{}

func (module) Manifest() modkit.Manifest {
	return modkit.Manifest{
		Name:        Name,
		DisplayName: "Observability",
		Description: "Traces of the organization's agents",
		CoreAPI:     modkit.CoreAPIVersion,
		Permissions: []modkit.Permission{
			{Name: PermTracesRead, DisplayName: "Read Traces", Description: "Read the organization's traces"},
			{
				Name: PermPlaneManage, DisplayName: "Manage Observability Plane",
				Description: "Connect, read and disconnect the organization's own observability plane, and make its credential",
			},
		},
		Events: []modkit.EventType{
			{Name: spankeyv1.PlaneChanged.Name(), Description: "An organization's own observability plane first reported after its connect, or was disconnected."},
		},
		Subscribes: []string{modkit.EventAgentDeleted},
		// Only an organization's admin connects its own plane.
		RoleGrants: map[string][]string{
			"Agent Manager Admin": {PermTracesRead, PermPlaneManage},
			"Developer":           {PermTracesRead},
			"AI Lead":             {PermTracesRead},
			"Platform Engineer":   {PermTracesRead},
		},
		Workloads:    workloads,
		Settings:     controlSettings,
		AuditActions: auditActions,
	}
}

// auditActions are the module's audit actions beside its permissions.
var auditActions = []modkit.AuditAction{
	{
		Name: auditSpanKeyCreate, Class: "credential", Severity: "critical", Description: "Create (span keys)",
		Details: map[string]string{"agentName": "name", "expiresIn": "count"},
	},
	{
		Name: auditPlaneCreate, Class: "credential", Severity: "critical", Description: "Connect (own observability plane)",
		Details: map[string]string{
			"otlpEndpoint": "url", "gatewayOtlpEndpoint": "url", "queryUrl": "url", "credentialId": "identifier",
		},
	},
	{
		Name: auditPlaneRotate, Class: "credential", Severity: "critical", Description: "New credential (own observability plane)",
		Details: map[string]string{"credentialId": "identifier", "revokedCredentialId": "identifier"},
	},
	{
		Name: auditPlaneDelete, Class: "credential", Severity: "critical", Description: "Disconnect (own observability plane)",
		Details: map[string]string{"revokedCredentialId": "identifier"},
	},
}

// QueryWorkload is observability-query, the data plane's query service.
const QueryWorkload = "observability-query"

// workloads is observability-query, the only data-plane container that
// heartbeats. It is required: the module is degraded while none is connected.
// The collector sends no heartbeat, so it isn't a workload.
var workloads = []modkit.WorkloadSpec{
	{
		Name: QueryWorkload, Kind: modkit.WorkloadService, Trusted: true, Required: true,
		Scopes:    []string{obsproto.ScopeTracesDelete, obsproto.ScopeHealthReport, obsproto.ScopeKeysSign},
		Protocols: []string{obsproto.Protocol},
		Endpoints: []modkit.Endpoint{
			{Name: obsproto.EndpointLease, Path: obsproto.PathLease},
			{Name: obsproto.EndpointDone, Path: obsproto.PathDone},
			{Name: obsproto.EndpointReport, Path: obsproto.PathReport},
			{Name: obsproto.EndpointKeysLease, Path: obsproto.PathKeysLease},
			{Name: obsproto.EndpointKeysDone, Path: obsproto.PathKeysDone},
		},
		Description: "Serves traces, deletes a deleted agent's spans, reports the trace store's health and signs the span keys and gateway keys amp-api asks for, serving the public keys the collector checks them with; the only holder of the store's reader and cleaner logins and of the signing key. An organization's own plane heartbeats with a credential for that organization and gets only its work",
	},
}

//go:embed migrations
var migrations embed.FS

// Migrations creates the module's tables (mod_observability_*), rendered
// from schema/ by make schema.
func (module) Migrations() fs.FS {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}

// DeleteHooks registers none: an agent's queued span delete is raised on agent.deleted.
func (module) DeleteHooks(modkit.Hooks) {}

func (module) Start(_ context.Context, rt modkit.Runtime) error {
	warnStoreSettings(rt.Config, rt.Logger())
	setup, err := agentSetup(rt.Config)
	if err != nil {
		return err
	}
	keys := keyRequests{db: rt.DB, core: rt.Core(), log: rt.Logger(), wait: keyWait, poll: keyPoll}
	observabilityControlRoutes(rt, setupRoute{shared: setup, db: rt.DB, log: rt.Logger()}, keys,
		planes{db: rt.DB, host: rt, log: rt.Logger()})
	d := deletes{db: rt.DB, log: rt.Logger()}
	rt.Subscribe(modkit.EventAgentDeleted, d.agentDeleted)
	rt.HandleInternal(http.MethodPost, obsproto.PathLease, obsproto.ScopeTracesDelete, d.lease)
	rt.HandleInternal(http.MethodPost, obsproto.PathDone, obsproto.ScopeTracesDelete, d.done)
	rt.HandleInternal(http.MethodPost, obsproto.PathReport, obsproto.ScopeHealthReport, reports{db: rt.DB, events: rt, log: rt.Logger()}.report)
	rt.HandleInternal(http.MethodPost, obsproto.PathKeysLease, obsproto.ScopeKeysSign, keys.lease)
	rt.HandleInternal(http.MethodPost, obsproto.PathKeysDone, obsproto.ScopeKeysSign, keys.done)
	modkit.Provide(rt, spankeyv1.ID, spankeyv1.Issuer(keys))
	modkit.Provide(rt, spankeyv1.GatewayKeys, spankeyv1.GatewayIssuer(gatewayKeys{keyRequests: keys, endpoint: setup.GatewayOTLPEndpoint}))
	return nil
}

var _ modkit.HealthReporter = module{}

// Health is observability-query's newest report of the trace store; amp
// itself never reads the store.
func (module) Health(ctx context.Context, rt modkit.Runtime) map[string]any {
	return reports{db: rt.DB, log: rt.Logger()}.health(ctx, time.Now())
}
