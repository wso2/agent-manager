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

package api

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwwire"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/tests/modules/testmod"
)

// mountedModule activates m on a scratch database and registers its routes
// through the registrars the server uses, returning the audit ledgers of its
// public routes and of its fixed internal routes.
func mountedModule(t *testing.T, m modkit.Module) (*modhost.Host, []audit.RouteMeta, []audit.RouteMeta) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	t.Cleanup(func() {
		rbac.SetCurrent(rbac.NewRegistry())
		audit.SetModuleActions(nil)
	})
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate&_time_format=sqlite"
	g, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	require.NoError(t, migrate.ApplyAll(context.Background(), g, "sqlite", []modkit.Module{m}))
	host := modhost.NewWith(g, "sqlite", slog.New(slog.DiscardHandler), []modkit.Module{m})
	// Every activation (the trial one included) mounts afresh, as the host
	// does; the ledgers keep each pattern's last registration. The host's
	// follow loop can re-mount while Install does, so the ledgers are locked.
	var mu sync.Mutex
	public, internal := map[string]audit.RouteMeta{}, map[string]audit.RouteMeta{}
	host.Attach(modhost.Deps{
		Mount: func(mux *http.ServeMux, r modhost.Route) {
			rr := middleware.NewRouteRegistrar(mux, nil, nil)
			mountModuleRoute(rr, r, func(context.Context, string) (string, error) { return "", nil })
			mu.Lock()
			defer mu.Unlock()
			for _, meta := range rr.Routes() {
				public[meta.Pattern] = meta
			}
		},
		MountInternal: func(mux *http.ServeMux, r modhost.Route) {
			rr := middleware.NewInternalRouteRegistrar(mux, nil)
			rr.HandleModuleInternalRoute(r.Pattern(), modulePolicy(r), r.Handler)
			mu.Lock()
			defer mu.Unlock()
			for _, meta := range rr.Routes() {
				internal[meta.Pattern] = meta
			}
		},
	})
	require.NoError(t, host.Boot(ctx, []string{m.Manifest().Name}))
	require.Equal(t, []string{m.Manifest().Name}, host.Active())
	values := func(m map[string]audit.RouteMeta) []audit.RouteMeta {
		mu.Lock()
		defer mu.Unlock()
		out := make([]audit.RouteMeta, 0, len(m))
		for _, v := range m {
			out = append(out, v)
		}
		return out
	}
	return host, values(public), values(internal)
}

// TestModuleRoutesAreAudited holds module routes to the core's audit
// invariant: every route that changes state is recorded under an action, and
// that action is one of the module's permissions or declared audit actions.
func TestModuleRoutesAreAudited(t *testing.T) {
	m := testmod.Module()
	_, public, internal := mountedModule(t, m)
	checkModuleAudited(t, m.Manifest(), public, internal)
	byPattern := map[string]audit.RouteMeta{}
	for _, meta := range public {
		byPattern[meta.Pattern] = meta
	}
	archive := byPattern["POST /widgets/{name}/archive"]
	assert.Equal(t, audit.Action("testmod:widget:archive"), archive.Action, "Audit names the action instead of the permission")
	read := byPattern["GET /secrets/{name}"]
	assert.True(t, read.Audited, "Audit on a read records it")
	assert.Equal(t, audit.ClassCredential, read.Action.Class(), "the manifest classifies its actions")
	assert.False(t, byPattern["GET /tags"].Audited, "other reads are not recorded")
}

// TestGatewayRoutesAreAudited holds the AI Gateway's routes to the same
// invariant, on the API port and on the internal server.
func TestGatewayRoutesAreAudited(t *testing.T) {
	host, public, internal := mountedGateway(t)
	var mf modkit.Manifest
	for _, m := range modkit.Registered() {
		if m.Manifest().Name == gwperm.Module {
			mf = m.Manifest()
		}
	}
	checkModuleAudited(t, mf, public, internal)
	require.NotEmpty(t, host.Routes(gwperm.Module))
	for _, meta := range public {
		assert.Contains(t, specOperations(gwperm.Module), meta.Pattern, "%s is not an ai-gateway operation of the API spec", meta.Pattern)
	}
	for _, meta := range internal {
		// Below /api/internal/v1, where the released controllers call them.
		assert.False(t, strings.HasPrefix(meta.Path, "/m/"), "%s is a workload route", meta.Pattern)
	}
}

// TestAIHubRoutesAreAudited holds the AI Hub's routes to the same invariant: its plans API under /api/v1,
// and the developer portal's plan webhook on the internal server, recorded as ai_hub:portal:sync.
func TestAIHubRoutesAreAudited(t *testing.T) {
	m := aihub.Module()
	_, public, internal := mountedModule(t, m)
	checkModuleAudited(t, m.Manifest(), public, internal)
	byPattern := map[string]audit.RouteMeta{}
	for _, meta := range public {
		assert.Contains(t, specOperations(aihub.Name), meta.Pattern, "%s is not an ai-hub operation of the API spec", meta.Pattern)
		byPattern[meta.Pattern] = meta
	}
	// Publishing: a portal registration holds its access key, and a listing's
	// status changes are recorded under one action, with the action as a detail.
	create := byPattern["POST /ai-hubs"]
	assert.Equal(t, audit.Action("ai_hub:api_portal:create"), create.Action)
	assert.Equal(t, audit.ClassCredential, create.Action.Class())
	assert.Equal(t, audit.Action("ai_hub:publication:change_status"),
		byPattern["POST /ai-hubs/{portalHandle}/mcp-proxies/{proxyId}/change-status"].Action)
	// Agents are recorded under the same publishing actions, and gated by their own publish permission.
	assert.Equal(t, audit.Action("ai_hub:publication:change_status"),
		byPattern["POST /ai-hubs/{portalHandle}/agents/{agentName}/change-status"].Action)
	assert.Equal(t, audit.Action("ai_hub:publication:replace_definition"),
		byPattern["PUT /ai-hubs/{portalHandle}/agents/{agentName}/draft/definition"].Action)
	assert.Contains(t, byPattern, "GET /agents/{agentName}/publications")
	require.Len(t, internal, 1)
	// The webhook is the module's own (HandleWebhook), not one at a fixed core path.
	assert.Equal(t, "POST "+aihub.WebhookRoutePath, internal[0].Pattern)
	assert.Equal(t, "POST /m/ai-hub/webhooks/events", internal[0].Pattern)
	assert.Equal(t, audit.Action("ai_hub:portal:sync"), internal[0].Action)
}

// TestAIHubPermissionsGateRoutes checks that every plans route names one of the module's permissions and that
// each permission gates a route, so none is declared, granted to roles, and never checked.
func TestAIHubPermissionsGateRoutes(t *testing.T) {
	m := aihub.Module()
	host, _, _ := mountedModule(t, m)
	routes := host.Routes(aihub.Name)
	require.NotEmpty(t, routes)
	used := map[string]bool{}
	for _, r := range routes {
		require.NotEmpty(t, r.Permission, "%s names no permission", r.Pattern())
		used[string(r.Permission)] = true
	}
	mf := m.Manifest()
	for _, p := range mf.Permissions {
		assert.True(t, used[mf.PermissionName(p.Name)], "%s gates no route", mf.PermissionName(p.Name))
	}
}

// TestShadowAIDiscoveryRoutesAreAudited holds Shadow AI Discovery's routes to the same invariant. Each changing route
// records one of the module's audit actions, which says what it did, not the permission that allowed it. A route that
// adds, changes or deletes a platform connection changes the credential it stores, and an inventory upload changes
// the organization's agents, so these refuse to run unrecorded.
func TestShadowAIDiscoveryRoutesAreAudited(t *testing.T) {
	m := shadowaidiscovery.Module()
	_, public, internal := mountedModule(t, m)
	require.NotEmpty(t, public)
	// checkModuleAudited also wants internal routes; the module has none, so its checks are made here.
	assert.Empty(t, internal, "the module has no workload or webhook route")
	mf := m.Manifest()
	declared := map[audit.Action]bool{}
	for _, a := range mf.AuditActions {
		declared[audit.Action(mf.PermissionName(a.Name))] = true
	}
	byPattern := map[string]audit.RouteMeta{}
	for _, meta := range public {
		assert.Contains(t, specOperations(shadowaidiscovery.Name), meta.Pattern,
			"%s is not a shadow-ai-discovery operation of the API spec", meta.Pattern)
		if meta.Method != http.MethodGet {
			assert.True(t, meta.Audited, "%s changes state but is not audited", meta.Pattern)
		}
		if meta.Audited {
			assert.True(t, declared[meta.Action], "%s is audited as %q, which the manifest does not declare",
				meta.Pattern, meta.Action)
		}
		byPattern[meta.Pattern] = meta
	}
	for _, pattern := range []string{
		"POST /shadow-ai-discovery/connections",
		"PUT /shadow-ai-discovery/connections/{connectionId}",
		"DELETE /shadow-ai-discovery/connections/{connectionId}",
		"POST /shadow-ai-discovery/connections/{connectionId}/inventory",
		"POST /shadow-ai-discovery/scans/{scanId}/results",
	} {
		require.Contains(t, byPattern, pattern)
		assert.True(t, byPattern[pattern].FailClosed, "%s must refuse to run unrecorded", pattern)
	}
}

// TestShadowAIDiscoveryPermissionsGateRoutes checks that every route names one of the module's permissions and that
// each permission gates a route, so none is declared, granted to roles, and never checked.
func TestShadowAIDiscoveryPermissionsGateRoutes(t *testing.T) {
	m := shadowaidiscovery.Module()
	host, _, _ := mountedModule(t, m)
	routes := host.Routes(shadowaidiscovery.Name)
	require.NotEmpty(t, routes)
	used := map[string]bool{}
	for _, r := range routes {
		require.NotEmpty(t, r.Permission, "%s names no permission", r.Pattern())
		used[string(r.Permission)] = true
	}
	mf := m.Manifest()
	for _, p := range mf.Permissions {
		assert.True(t, used[mf.PermissionName(p.Name)], "%s gates no route", mf.PermissionName(p.Name))
	}
}

// checkModuleAudited checks that every route of mf that changes state is
// recorded, under an action the manifest declares.
func checkModuleAudited(t *testing.T, mf modkit.Manifest, public, internal []audit.RouteMeta) {
	t.Helper()
	declared := map[audit.Action]bool{}
	for _, p := range mf.Permissions {
		declared[audit.Action(mf.PermissionName(p.Name))] = true
	}
	for _, a := range mf.AuditActions {
		declared[audit.Action(mf.PermissionName(a.Name))] = true
	}
	require.NotEmpty(t, public)
	require.NotEmpty(t, internal)
	for _, meta := range append(slices.Clone(public), internal...) {
		if meta.Method != http.MethodGet {
			assert.True(t, meta.Audited, "%s changes state but is not audited", meta.Pattern)
		}
		if meta.Audited {
			assert.True(t, declared[meta.Action], "%s is audited as %q, which the manifest does not declare", meta.Pattern, meta.Action)
		}
	}
}

// moduleSpec is the part of a module's OpenAPI document the invariant reads.
type moduleSpec struct {
	Info struct {
		Module string `yaml:"x-amp-module"`
	} `yaml:"info"`
	Servers []struct {
		URL string `yaml:"url"`
	} `yaml:"servers"`
	Paths map[string]map[string]any `yaml:"paths"`
}

// checkRoutesDocumented checks that the documented operations of a module
// ("GET /tags") are exactly the routes it mounts with Handle.
func checkRoutesDocumented(t *testing.T, name string, documented []string, routes []modhost.Route) {
	t.Helper()
	var mounted []string
	for _, r := range routes {
		mounted = append(mounted, r.Method+" "+r.Path)
	}
	sort.Strings(documented)
	sort.Strings(mounted)
	assert.Equal(t, mounted, documented, "the API spec must describe exactly the routes %s mounts", name)
}

// specOperations lists the API spec's operations tagged with module.
func specOperations(module string) []string {
	var out []string
	for _, op := range apiv1.Operations {
		if op.Module == module {
			out = append(out, op.Method+" "+op.Path)
		}
	}
	return out
}

// testmod is compiled only into tests, so its operations are described in its
// own document, not the API spec.
func TestModuleSpecMatchesRoutes(t *testing.T) {
	var spec moduleSpec
	require.NoError(t, yaml.Unmarshal(testmod.OpenAPI(), &spec))
	assert.Equal(t, testmod.Name, spec.Info.Module, "info.x-amp-module")
	var documented []string
	for path, item := range spec.Paths {
		for method := range item {
			switch method {
			case "get", "put", "post", "delete", "patch":
				documented = append(documented, strings.ToUpper(method)+" "+path)
			}
		}
	}
	host, _, _ := mountedModule(t, testmod.Module())
	checkRoutesDocumented(t, testmod.Name, documented, host.Routes(testmod.Name))
}

func TestAIHubSpecMatchesRoutes(t *testing.T) {
	host, _, _ := mountedModule(t, aihub.Module())
	checkRoutesDocumented(t, aihub.Name, specOperations(aihub.Name), host.Routes(aihub.Name))
}

func TestShadowAIDiscoverySpecMatchesRoutes(t *testing.T) {
	host, _, _ := mountedModule(t, shadowaidiscovery.Module())
	checkRoutesDocumented(t, shadowaidiscovery.Name, specOperations(shadowaidiscovery.Name),
		host.Routes(shadowaidiscovery.Name))
}

func TestGatewaySpecMatchesRoutes(t *testing.T) {
	host, _, _ := mountedGateway(t)
	checkRoutesDocumented(t, gwperm.Module, specOperations(gwperm.Module), host.Routes(gwperm.Module))
}

// TestObservabilityRoutesAreAuthorized: setup is for any signed-in user, a span key needs the core's agent key permission, each evaluation route needs its own, and every plane route needs the plane permission.
func TestObservabilityRoutesAreAuthorized(t *testing.T) {
	_, public, _ := mountedModule(t, observability.New())
	perms := map[string][]rbac.Permission{}
	for _, meta := range public {
		perms[meta.Pattern] = meta.Perms
	}
	perm := func(full string) []rbac.Permission { return []rbac.Permission{rbac.Permission(full)} }
	const monitors = "/observability/agents/{agentName}/monitors"
	const monitor = monitors + "/{monitorName}"
	assert.Equal(t, map[string][]rbac.Permission{
		"GET /observability/setup":                          nil,
		"POST /observability/agents/{agentName}/span-key":   {rbac.AgentTokenManage},
		"GET /observability/evaluators":                     perm(observability.EvaluatorRead),
		"POST /observability/evaluators":                    perm(observability.EvaluatorCreate),
		"GET /observability/evaluators/{identifier}":        perm(observability.EvaluatorRead),
		"PUT /observability/evaluators/{identifier}":        perm(observability.EvaluatorUpdate),
		"DELETE /observability/evaluators/{identifier}":     perm(observability.EvaluatorDelete),
		"GET " + monitors:                                   perm(observability.MonitorRead),
		"POST " + monitors:                                  perm(observability.MonitorCreate),
		"GET " + monitor:                                    perm(observability.MonitorRead),
		"PUT " + monitor:                                    perm(observability.MonitorUpdate),
		"DELETE " + monitor:                                 perm(observability.MonitorDelete),
		"POST " + monitor + "/start":                        perm(observability.MonitorExecute),
		"POST " + monitor + "/stop":                         perm(observability.MonitorExecute),
		"POST " + monitor + "/runs/{runId}/rerun":           perm(observability.MonitorExecute),
		"GET /observability/judge-connection":               perm(observability.JudgeManage),
		"PUT /observability/judge-connection":               perm(observability.JudgeManage),
		"GET /observability/plane":                          perm(observability.PlaneManage),
		"POST /observability/plane":                         perm(observability.PlaneManage),
		"DELETE /observability/plane":                       perm(observability.PlaneManage),
		"POST /observability/plane/credential":              perm(observability.PlaneManage),
		"POST /observability/plane/join-codes":              perm(observability.PlaneManage),
		"POST /observability/plane/join":                    perm(observability.PlaneManage),
		"DELETE /observability/plane/organizations/{orgId}": perm(observability.PlaneManage),
	}, perms)
}

// TestObservabilityRoutesAreAudited: the module's routes meet the audit invariant; start, stop and rerun are their own
// actions.
func TestObservabilityRoutesAreAudited(t *testing.T) {
	m := observability.New()
	_, public, _ := mountedModule(t, m)
	mf := m.Manifest()
	declared := map[audit.Action]bool{}
	for _, p := range mf.Permissions {
		declared[audit.Action(mf.PermissionName(p.Name))] = true
	}
	for _, a := range mf.AuditActions {
		declared[audit.Action(mf.PermissionName(a.Name))] = true
	}
	for _, meta := range public {
		if meta.Method != http.MethodGet {
			assert.True(t, meta.Audited, "%s changes state but is not audited", meta.Pattern)
		}
		if meta.Audited {
			assert.True(t, declared[meta.Action], "%s is audited as %q, which the manifest does not declare", meta.Pattern, meta.Action)
		}
	}
	actions := map[string]audit.Action{}
	failClosed := map[string]bool{}
	for _, meta := range public {
		actions[meta.Pattern], failClosed[meta.Pattern] = meta.Action, meta.FailClosed
	}
	const monitor = "/observability/agents/{agentName}/monitors/{monitorName}"
	assert.Equal(t, audit.Action("observability:monitor:start"), actions["POST "+monitor+"/start"])
	assert.Equal(t, audit.Action("observability:monitor:stop"), actions["POST "+monitor+"/stop"])
	assert.Equal(t, audit.Action("observability:monitor:rerun"), actions["POST "+monitor+"/runs/{runId}/rerun"])
	for _, pattern := range []string{"POST /observability/evaluators", "PUT /observability/evaluators/{identifier}", "DELETE /observability/evaluators/{identifier}"} {
		assert.True(t, failClosed[pattern], "%s changes a custom evaluator, so it refuses to run unrecorded", pattern)
	}
	assert.Equal(t, audit.Action("observability:judge:set"), actions["PUT /observability/judge-connection"])
	assert.True(t, failClosed["PUT /observability/judge-connection"], "setting the judge key refuses to run unrecorded")
	for pattern, action := range map[string]audit.Action{
		"POST /observability/plane":                         "observability:plane:connect",
		"DELETE /observability/plane":                       "observability:plane:disconnect",
		"POST /observability/plane/credential":              "observability:plane:new_credential",
		"POST /observability/plane/join-codes":              "observability:plane:make_join_code",
		"POST /observability/plane/join":                    "observability:plane:join",
		"DELETE /observability/plane/organizations/{orgId}": "observability:plane:remove_organization",
	} {
		assert.Equal(t, action, actions[pattern], pattern)
		assert.True(t, failClosed[pattern], "%s moves an organization or makes a credential, so it refuses to run unrecorded", pattern)
	}
}

func TestObservabilitySpecMatchesRoutes(t *testing.T) {
	host, _, _ := mountedModule(t, observability.New())
	checkRoutesDocumented(t, observability.Name, specOperations(observability.Name), host.Routes(observability.Name))
}

// TestObservabilityServesNoTraces keeps span content out of amp: the
// observability module mounts no trace route; observability-controller
// serves them.
func TestObservabilityServesNoTraces(t *testing.T) {
	_, public, internal := mountedModule(t, observability.New())
	for _, meta := range slices.Concat(public, internal) {
		assert.NotContains(t, meta.Path, "/traces", "%s serves traces in amp", meta.Pattern)
	}
}

// TestSpecTagsOnlyKnownModules: every x-amp-module in the API spec names a
// module the server is built with.
func TestSpecTagsOnlyKnownModules(t *testing.T) {
	known := []string{"", aigateway.Name, aihub.Name, observability.Name, shadowaidiscovery.Name}
	require.NotEmpty(t, apiv1.Operations)
	for _, op := range apiv1.Operations {
		assert.Contains(t, known, op.Module, "%s %s", op.Method, op.Path)
	}
}

// TestNoCoreRouteIsTagged: an operation the core serves itself is not tagged
// with a module, or it would answer 501 while the module is off.
func TestNoCoreRouteIsTagged(t *testing.T) {
	tagged := map[string]string{}
	for _, op := range apiv1.Operations {
		if op.Module != "" {
			tagged[op.Method+" "+op.Path] = op.Module
		}
	}
	routes := registerAllRoutesForAudit(t).Routes()
	require.NotEmpty(t, routes)
	for _, r := range routes {
		assert.NotContains(t, tagged, r.Pattern, "a core route is tagged x-amp-module: %s", tagged[r.Pattern])
	}
}

// mountedGateway activates the AI Gateway module, with controllers that are
// never called, and returns its ledgers.
func mountedGateway(t *testing.T) (*modhost.Host, []audit.RouteMeta, []audit.RouteMeta) {
	t.Helper()
	gw := &gwwire.Gateway{IdentityDirectory: gwsvc.NewIdentityDirectory(), SubscriptionPlans: gwsvc.NewSubscriptionPlans(), Permissions: gwsvc.NewPermissions(), Secrets: gwsecret.NewStore()}
	fillControllers(t, reflect.ValueOf(gw).Elem(), gatewayControllerConstructors)
	prev := aigateway.Current()
	aigateway.SetCurrent(gw)
	t.Cleanup(func() { aigateway.SetCurrent(prev) })
	for _, m := range modkit.Registered() {
		if m.Manifest().Name == gwperm.Module {
			return mountedModule(t, m)
		}
	}
	t.Fatal("the AI Gateway module is not linked")
	return nil, nil, nil
}
