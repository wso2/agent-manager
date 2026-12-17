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
// traces and evaluation settings. Trace content is served by observability-query, outside amp.
package observability

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"slices"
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
		Description: "Traces of the organization's agents, and the evaluators and monitors that score them",
		CoreAPI:     modkit.CoreAPIVersion,
		Permissions: append([]modkit.Permission{
			{Name: PermTracesRead, DisplayName: "Read Traces", Description: "Read the organization's traces"},
		}, evaluationPermissions...),
		Subscribes:   []string{modkit.EventAgentDeleted},
		RoleGrants:   roleGrants(),
		Workloads:    workloads,
		Settings:     controlSettings,
		AuditActions: append(slices.Clone(auditActions), evaluationAuditActions...),
	}
}

// auditActions are the module's audit actions beside its permissions and the evaluation ones.
var auditActions = []modkit.AuditAction{
	{
		Name: auditSpanKeyCreate, Class: "credential", Severity: "critical", Description: "Create (span keys)",
		Details: map[string]string{"agentName": "name", "expiresIn": "count"},
	},
}

// roleGrants gives every role trace:read and its evaluation permissions.
func roleGrants() map[string][]string {
	grants := map[string][]string{}
	for role, perms := range evaluationGrants {
		grants[role] = append([]string{PermTracesRead}, perms...)
	}
	return grants
}

// QueryWorkload is observability-query, the data plane's query service.
const QueryWorkload = "observability-query"

// workloads is observability-query, the plane's one workload: required, so the module is degraded while none is connected.
var workloads = []modkit.WorkloadSpec{
	{
		Name: QueryWorkload, Kind: modkit.WorkloadService, Trusted: true, Required: true,
		Scopes:      []string{obsproto.ScopeChannel},
		Protocols:   []string{obsproto.Protocol},
		Description: "Serves traces, deletes a deleted agent's spans and scores, reports the trace store's health and signs the span keys and gateway keys amp-api asks for, over the one WebSocket it opens to amp-api, and serves the public keys the collector checks them with; schedules, keeps and serves monitor runs from its copy of the evaluation settings, in a database of its own, and keeps their scores beside the spans; the only holder of the store's reader, cleaner and scorer logins and of the signing key",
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

// DeleteHooks deletes a deleted agent's monitors in the delete's transaction, with the module on or off.
func (module) DeleteHooks(h modkit.Hooks) {
	h.OnDelete(modkit.ResourceAgent, modkit.Finalize, deleteAgentMonitors)
}

func (module) Start(_ context.Context, rt modkit.Runtime) error {
	warnStoreSettings(rt.Config, rt.Logger())
	setup, err := agentSetup(rt.Config)
	if err != nil {
		return err
	}
	h := newHub(rt.DB, rt.Logger(), rt.CheckIn)
	keys := keyRequests{db: rt.DB, core: rt.Core(), hub: h, log: rt.Logger(), wait: keyWait, poll: keyPoll}
	observabilityControlRoutes(rt, setup, keys)
	settings := settingsCopy{db: rt.DB, secrets: rt.Secrets, hub: h}
	evaluationRoutes(rt, settings)
	h.addCopy(obsproto.CopySettings, settings.full)
	h.completeOnSend(obsproto.KindSettingChanged, settings.current)
	h.on(obsproto.KindHealthReport, reports{db: rt.DB, log: rt.Logger()}.report)
	h.on(obsproto.KindKeySigned, keys.signed)
	alerts := monitorAlerts{core: rt.Core, notify: notifierOf(rt)}
	h.on(obsproto.KindRunReport, lastRuns{db: rt.DB, log: rt.Logger(), alerts: alerts}.report)
	h.on(obsproto.KindNamesLookup, newNames(rt.Core(), rt.Logger()).lookup)
	rt.HandleInternalAt(http.MethodGet, obsproto.PathChannel, h.serveChannel)
	rt.Go("plane-channel", h.run)
	rt.Subscribe(modkit.EventAgentDeleted, deletes{db: rt.DB, copy: settings, log: rt.Logger()}.agentDeleted)
	modkit.Provide(rt, spankeyv1.ID, spankeyv1.Issuer(keys))
	modkit.Provide(rt, spankeyv1.GatewayKeys, spankeyv1.GatewayIssuer(gatewayKeys{keyRequests: keys, endpoint: setup.GatewayOTLPEndpoint}))
	return nil
}

var _ modkit.HealthReporter = module{}

// Health is observability-query's newest report of the trace store, and whether its channel is open.
func (module) Health(ctx context.Context, rt modkit.Runtime) map[string]any {
	now := time.Now()
	detail := reports{db: rt.DB, log: rt.Logger()}.health(ctx, now)
	detail[channelLine] = channelHealth(ctx, rt.DB(), now)
	return detail
}
