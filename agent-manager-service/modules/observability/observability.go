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

// Package observability is an installable module that serves an
// organization's traces: the observer's trace routes under /m/observability.
package observability

import (
	"context"
	_ "embed"
	"errors"
	"io/fs"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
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

// New returns the module serving traces from traces; nil picks the store from
// config each time the module activates.
func New(traces store.TraceStore) modkit.Module {
	return module{traces: traces}
}

type module struct {
	traces store.TraceStore
}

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
		UI: &modkit.UI{Pages: []modkit.Page{
			{ID: "ai-observability/traces", Permission: PermTracesRead},
		}},
		Settings: settings,
	}
}

// settings are the keys openStores and ExternalSchema read.
var settings = []modkit.Setting{
	{Key: "clickhouse.url", Description: "ClickHouse HTTP URL traces are read from; unset, traces come from an empty in-memory store."},
	{Key: "clickhouse.database", Default: clickhouse.DefaultDatabase, Description: "The database the span table is in. users.xml grants on otel; edit its grants for another name."},
	{Key: "clickhouse.user", Description: "The reader login; required with url."},
	{Key: "clickhouse.password", Description: "The reader login's password.", Secret: true},
	{Key: "clickhouse.cleaner-user", Description: "The login that deletes a deleted agent's spans; unset, they are kept until the TTL."},
	{Key: "clickhouse.cleaner-password", Description: "The cleaner login's password.", Secret: true},
	{Key: "clickhouse.migrator-user", Description: "The login that applies the schema; used only by `amp migrate`."},
	{Key: "clickhouse.migrator-password", Description: "The migrator login's password.", Secret: true},
	{Key: "clickhouse.ttl-days", Default: "30", Description: "Days ClickHouse keeps spans; applied by `amp migrate`. A change applies only to spans written or merged after the next `amp migrate`."},
}

func (module) Migrations() fs.FS { return nil }
func (module) UI() fs.FS         { return nil }

// OpenAPI describes the routes the module mounts.
func (module) OpenAPI() []byte { return openAPI }

func (m module) Activate(_ context.Context, rt modkit.Runtime) error {
	traces, cleaner := m.traces, agentCleaner(nil)
	if traces == nil {
		var err error
		if traces, cleaner, err = openStores(rt); err != nil {
			return err
		}
	} else if c, ok := traces.(agentCleaner); ok {
		cleaner = c
	}
	rt.Subscribe(modkit.EventAgentDeleted, cleanup{cleaner: cleaner, log: rt.Logger()}.agentDeleted)
	h := handlers{core: rt.Core(), traces: guarded{traces: traces}, log: rt.Logger()}
	rt.Handle(http.MethodGet, "/traces", PermTracesRead, h.listTraces)
	rt.Handle(http.MethodGet, "/traces/export", PermTracesRead, h.exportTraces)
	rt.Handle(http.MethodGet, "/traces/{traceId}/spans", PermTracesRead, h.listSpans)
	rt.Handle(http.MethodGet, "/traces/{traceId}/spans/{spanId}", PermTracesRead, h.getSpan)
	return nil
}

// errForeignOrg refuses a Scope of another organization than the caller's.
var errForeignOrg = errors.New("observability: scope is not the caller's organization")

// guarded is the store behind the routes: it refuses a Scope of another
// organization than the caller's.
type guarded struct {
	traces store.TraceStore
}

var _ store.TraceStore = guarded{}

func (g guarded) check(ctx context.Context, s store.Scope) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if s.OrgID != modkit.OrgID(ctx) {
		return errForeignOrg
	}
	return nil
}

func (g guarded) QueryTraces(ctx context.Context, s store.Scope, q store.TraceQuery) (*store.TracePage, error) {
	if err := g.check(ctx, s); err != nil {
		return nil, err
	}
	return g.traces.QueryTraces(ctx, s, q)
}

func (g guarded) QueryTraceSpans(ctx context.Context, s store.Scope, traceID string, q store.SpanQuery) (*store.SpanPage, error) {
	if err := g.check(ctx, s); err != nil {
		return nil, err
	}
	return g.traces.QueryTraceSpans(ctx, s, traceID, q)
}

func (g guarded) QuerySpansByTrace(ctx context.Context, s store.Scope, traceIDs []string, q store.SpanQuery) (map[string]*store.SpanPage, error) {
	if err := g.check(ctx, s); err != nil {
		return nil, err
	}
	return g.traces.QuerySpansByTrace(ctx, s, traceIDs, q)
}

func (g guarded) GetSpanDetails(ctx context.Context, s store.Scope, traceID, spanID string) (*store.SpanDetails, error) {
	if err := g.check(ctx, s); err != nil {
		return nil, err
	}
	return g.traces.GetSpanDetails(ctx, s, traceID, spanID)
}
