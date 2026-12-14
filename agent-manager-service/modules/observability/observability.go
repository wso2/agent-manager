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
// traces and their evaluation. Trace content is served by
// observability-query, outside amp.
package observability

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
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
		Description: "Traces of the organization's agents, and monitors that score them",
		CoreAPI:     modkit.CoreAPIVersion,
		Permissions: append([]modkit.Permission{
			{Name: PermTracesRead, DisplayName: "Read Traces", Description: "Read the organization's traces"},
		}, evaluationPermissions...),
		Subscribes:   []string{modkit.EventAgentDeleted},
		RoleGrants:   roleGrants(),
		AuditActions: evaluationAuditActions,
		Workloads:    workloads,
		Settings:     controlSettings,
	}
}

// roleGrants gives every role trace:read, and evaluation's permissions as on main.
func roleGrants() map[string][]string {
	grants := map[string][]string{}
	for role, perms := range evaluationGrants {
		grants[role] = append([]string{PermTracesRead}, perms...)
	}
	return grants
}

// QueryWorkload is observability-query, the data plane's query service.
const QueryWorkload = "observability-query"

// workloads is observability-query, the only data-plane container that
// heartbeats. It is required: the module is degraded while none is connected.
// The collector sends no heartbeat, so it isn't a workload.
var workloads = []modkit.WorkloadSpec{
	{
		Name: QueryWorkload, Kind: modkit.WorkloadService, Trusted: true, Required: true,
		Scopes:    []string{obsproto.ScopeTracesDelete, obsproto.ScopeHealthReport, obsproto.ScopeRunsExecute},
		Protocols: []string{obsproto.Protocol},
		Endpoints: []modkit.Endpoint{
			{Name: obsproto.EndpointLease, Path: obsproto.PathLease},
			{Name: obsproto.EndpointDone, Path: obsproto.PathDone},
			{Name: obsproto.EndpointReport, Path: obsproto.PathReport},
			{Name: obsproto.EndpointRunsLease, Path: obsproto.PathRunsLease},
			{Name: obsproto.EndpointRunsReport, Path: obsproto.PathRunsReport},
		},
		Description: "Serves traces, deletes a deleted agent's spans and scores and a deleted monitor's scores, runs monitors, reports the trace store's health and keeps the keys file the collector reads; the only holder of the store's reader and cleaner logins",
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
	observabilityControlRoutes(rt, setup)
	evaluationRoutes(rt)
	d := deletes{db: rt.DB, log: rt.Logger()}
	rt.Subscribe(modkit.EventAgentDeleted, d.agentDeleted)
	rt.HandleInternal(http.MethodPost, obsproto.PathLease, obsproto.ScopeTracesDelete, d.lease)
	rt.HandleInternal(http.MethodPost, obsproto.PathDone, obsproto.ScopeTracesDelete, d.done)
	rt.HandleInternal(http.MethodPost, obsproto.PathReport, obsproto.ScopeHealthReport, reports{db: rt.DB, log: rt.Logger()}.report)
	q := runQueue{db: rt.DB, secrets: rt.Secrets, log: rt.Logger(), now: dbx.Now}
	rt.HandleInternal(http.MethodPost, obsproto.PathRunsLease, obsproto.ScopeRunsExecute, q.lease)
	rt.HandleInternal(http.MethodPost, obsproto.PathRunsReport, obsproto.ScopeRunsExecute, q.report)
	rt.Go("scheduler", newScheduler(rt.DB, rt.Logger()).run)
	return nil
}

var _ modkit.HealthReporter = module{}

// Health is observability-query's newest report of the trace store; amp
// itself never reads the store.
func (module) Health(ctx context.Context, rt modkit.Runtime) map[string]any {
	return reports{db: rt.DB, log: rt.Logger()}.health(ctx, time.Now())
}
