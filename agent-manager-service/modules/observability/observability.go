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
	"slices"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/clickhouse"
)

const (
	// Name is the module's name.
	Name = "observability"
	// PermTracesRead lets a caller read the organization's traces.
	PermTracesRead = "traces-read"
	// TracesRead is PermTracesRead's full name, as the host names it.
	TracesRead = "observability:traces-read"
)

func init() {
	modkit.Register(module{})
}

//go:embed api/openapi.yaml
var openAPI []byte

// New returns the module.
func New() modkit.Module {
	return module{}
}

type module struct{}

var _ modkit.ExternalMigrator = module{}

func (module) Manifest() modkit.Manifest {
	return modkit.Manifest{
		Name:        Name,
		DisplayName: "Observability",
		Version:     "1.0.0",
		Description: "Traces of the organization's agents",
		CoreAPI:     modkit.CoreAPIVersion,
		Permissions: []modkit.Permission{
			{Name: PermTracesRead, DisplayName: "Read Traces", Description: "Read the organization's traces"},
		},
		RoleGrants: map[string][]string{
			"Agent Manager Admin": {PermTracesRead},
			"Developer":           {PermTracesRead},
			"AI Lead":             {PermTracesRead},
			"Platform Engineer":   {PermTracesRead},
		},
		AuditActions: auditActions,
		UI: &modkit.UI{Pages: []modkit.Page{
			{ID: "ai-observability/traces", Permission: PermTracesRead},
		}},
		Workloads: workloads,
		Settings:  slices.Concat(controlSettings, storeSettings),
	}
}

// QueryWorkload is observability-query, the data plane's query service.
const QueryWorkload = "observability-query"

// workloads is observability-query, the only data-plane container that
// heartbeats. It is required: the module is degraded while none is connected.
// The collector and the key refresher send no heartbeat, so they aren't
// workloads.
var workloads = []modkit.WorkloadSpec{
	{
		Name: QueryWorkload, Kind: modkit.WorkloadService, Trusted: true, Required: true,
		Scopes:    []string{obsproto.ScopeTracesDelete, obsproto.ScopeHealthReport},
		Protocols: []string{obsproto.Protocol},
		Endpoints: []modkit.Endpoint{
			{Name: obsproto.EndpointLease, Path: obsproto.PathLease},
			{Name: obsproto.EndpointDone, Path: obsproto.PathDone},
			{Name: obsproto.EndpointReport, Path: obsproto.PathReport},
		},
		Description: "Serves trace content to read tokens, deletes a deleted agent's spans and reports the trace store's health; the only holder of the store's reader and cleaner logins",
	},
}

// storeSettings are the trace store's settings.
var storeSettings = []modkit.Setting{
	{Key: "clickhouse.url", Description: "ClickHouse HTTP URL traces are read from; unset, traces come from an empty in-memory store."},
	{Key: "clickhouse.database", Default: clickhouse.DefaultDatabase, Description: "The database the span table is in. users.xml grants on otel; edit its grants for another name."},
	{Key: "clickhouse.user", Description: "The reader login; required with url."},
	{Key: "clickhouse.password", Description: "The reader login's password.", Secret: true},
	{Key: "clickhouse.migrator-user", Description: "The login that applies the schema; used only by `amp migrate`."},
	{Key: "clickhouse.migrator-password", Description: "The migrator login's password.", Secret: true},
	{Key: "clickhouse.ttl-days", Default: "30", Description: "Days ClickHouse keeps spans; applied by `amp migrate`. A change applies only to spans written or merged after the next `amp migrate`."},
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

func (module) UI() fs.FS { return nil }

// OpenAPI describes the routes the module mounts.
func (module) OpenAPI() []byte { return openAPI }

func (module) Activate(_ context.Context, rt modkit.Runtime) error {
	setup, err := agentSetup(rt.Config)
	if err != nil {
		return err
	}
	observabilityControlRoutes(rt, setup)
	d := deletes{db: rt.DB, log: rt.Logger()}
	rt.Subscribe(modkit.EventAgentDeleted, d.agentDeleted)
	rt.HandleInternal(http.MethodPost, obsproto.PathLease, obsproto.ScopeTracesDelete, d.lease)
	rt.HandleInternal(http.MethodPost, obsproto.PathDone, obsproto.ScopeTracesDelete, d.done)
	rt.HandleInternal(http.MethodPost, obsproto.PathReport, obsproto.ScopeHealthReport, reports{db: rt.DB, log: rt.Logger()}.report)
	return nil
}

var _ modkit.HealthReporter = module{}

// Health is observability-query's newest report of the trace store; amp
// itself never reads the store.
func (module) Health(ctx context.Context, rt modkit.Runtime) map[string]any {
	return reports{db: rt.DB, log: rt.Logger()}.health(ctx, time.Now())
}
