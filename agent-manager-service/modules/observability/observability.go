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
// traces and evaluation settings. Trace content is served by observability-controller, outside amp.
package observability

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"slices"
	"time"

	"gorm.io/gorm"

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
			{
				Name: PermPlaneManage, DisplayName: "Manage Observability Plane",
				Description: "Connect, read, join, leave and disconnect the observability plane the organization uses, and make its credential and join codes",
			},
		}, evaluationPermissions...),
		Events: []modkit.EventType{
			{Name: spankeyv1.PlaneChanged.Name(), Description: "An organization moved to another observability plane."},
		},
		Subscribes:   []string{modkit.EventAgentDeleted},
		RoleGrants:   roleGrants(),
		Workloads:    workloads,
		Settings:     controlSettings,
		AuditActions: slices.Concat(auditActions, planeAuditActions, evaluationAuditActions),
	}
}

// auditActions are the module's audit actions beside its permissions and the evaluation ones.
var auditActions = []modkit.AuditAction{
	{
		Name: auditSpanKeyCreate, Class: "credential", Severity: "critical", Description: "Create (span keys)",
		Details: map[string]string{"agentName": "name", "expiresIn": "count"},
	},
}

// roleGrants gives every role trace:read and its evaluation permissions; only the admin manages the plane.
func roleGrants() map[string][]string {
	grants := map[string][]string{}
	for role, perms := range evaluationGrants {
		grants[role] = append([]string{PermTracesRead}, perms...)
	}
	grants["Agent Manager Admin"] = append(grants["Agent Manager Admin"], PermPlaneManage)
	return grants
}

// ControllerWorkload is observability-controller, the observability module's
// container that runs outside Agent Manager.
const ControllerWorkload = "observability-controller"

// workloads are observability-controller of the shared plane and of a connected plane: the same program, told apart by the
// credential. Neither is required, so an install with no shared plane is not degraded; the channel line shows whether
// the shared plane is connected.
var workloads = []modkit.WorkloadSpec{
	{
		Name: ControllerWorkload, Kind: modkit.WorkloadService, Trusted: true,
		Scopes:      []string{obsproto.ScopeChannel},
		Protocols:   []string{obsproto.Protocol},
		Description: "The shared plane's observability-controller: serves traces, deletes a deleted agent's spans and scores, reports the trace store's health and signs the span keys and gateway keys amp-api asks for, over the one WebSocket it opens to amp-api, and serves the public keys the collector checks them with; schedules, keeps and serves monitor runs from its copy of the evaluation settings, in a database of its own, and keeps their scores beside the spans; the only holder of the store's reader, cleaner and scorer logins and of the signing key",
	},
	{
		Name: PlaneWorkload, Kind: modkit.WorkloadService, Trusted: true,
		Scopes:      []string{obsproto.ScopeChannel},
		Protocols:   []string{obsproto.Protocol},
		Description: "observability-controller of a plane an organization's admin connected from the console, with a credential the console made: it does for the organizations on that plane what the shared plane's does for the rest",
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
	shared, err := agentSetup(rt.Config)
	if err != nil {
		return err
	}
	h := newHub(rt.DB, rt.Logger(), rt.CheckIn)
	h.shared = shared.Plane == setupShared
	setup := setupRoute{shared: shared, db: rt.DB, hub: h, log: rt.Logger()}
	keys := keyRequests{db: rt.DB, core: rt.Core(), hub: h, log: rt.Logger(), wait: keyWait, poll: keyPoll}
	observabilityControlRoutes(rt, setup, keys)
	settings := settingsCopy{db: rt.DB, secrets: rt.Secrets, hub: h}
	h.moved = func(ctx context.Context, tx *gorm.DB, org, from string) error {
		if err := settings.moved(ctx, tx, org, from); err != nil {
			return err
		}
		return modkit.PublishTx(rt, ctx, tx, spankeyv1.PlaneChanged, spankeyv1.PlaneChange{OrgID: org})
	}
	planeRoutes(rt, planes{db: rt.DB, host: rt, core: rt.Core, hub: h, log: rt.Logger()})
	evaluationRoutes(rt, settings)
	evaluationTools(rt, newEvaluation(rt, settings))
	h.addCopy(obsproto.CopySettings, settings.full)
	h.completeOnSend(obsproto.KindSettingChanged, settings.current)
	h.on(obsproto.KindHealthReport, reports{db: rt.DB, log: rt.Logger()}.report)
	h.on(obsproto.KindKeySigned, keys.signed)
	alerts := monitorAlerts{core: rt.Core, notify: notifierOf(rt)}
	h.on(obsproto.KindRunReport, lastRuns{db: rt.DB, hub: h, log: rt.Logger(), alerts: alerts}.report)
	h.on(obsproto.KindNamesLookup, newNames(rt.Core(), h, rt.Logger()).lookup)
	rt.HandleInternalAt(http.MethodGet, obsproto.PathChannel, h.serveChannel)
	rt.Go("plane-channel", h.run)
	rt.Subscribe(modkit.EventAgentDeleted, deletes{db: rt.DB, copy: settings, log: rt.Logger()}.agentDeleted)
	modkit.Provide(rt, spankeyv1.ID, spankeyv1.Issuer(keys))
	modkit.Provide(rt, spankeyv1.GatewayKeys, spankeyv1.GatewayIssuer(gatewayKeys{keyRequests: keys, setup: setup}))
	return nil
}

var _ modkit.HealthReporter = module{}

// Health is the shared plane's: its observability-controller's newest report of the trace store, and whether its channel is
// open. A connected plane's shows on its page.
func (module) Health(ctx context.Context, rt modkit.Runtime) map[string]any {
	if shared, err := agentSetup(rt.Config); err == nil && shared.Plane == setupNone {
		return map[string]any{channelLine: noSharedPlane}
	}
	now := time.Now()
	detail := reports{db: rt.DB, log: rt.Logger()}.health(ctx, now)
	detail[channelLine] = channelHealth(ctx, rt.DB(), now)
	return detail
}

// noSharedPlane is Health's channel line with no shared plane.
const noSharedPlane = "no shared plane: otlp_endpoint and controller_url are unset, so only planes organizations connect serve traces"
