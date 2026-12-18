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

// Package aigateway is the AI Gateway module: gateways, the gateway config of
// LLM providers, LLM and MCP proxies, A2A, agent API keys and agent
// identities, with their routes, workers and delete hooks. It provides the
// capability subscription.plan-offers/v1 and looks up subscription.plans/v1
// and the core's identity.directory/v1. It runs on modkit.Runtime alone;
// cmd/amp turns it on by default, and a binary that does not link it
// (cmd/amp-core) has no gateway.
package aigateway

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/agentcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpprobev1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/modelv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/subplanv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwapi"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwinit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmcp"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtracing"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwwire"
)

// Name is the module's name. It is also the resource of its permissions.
const Name = gwperm.Module

type module struct{}

func init() { modkit.Register(module{}) }

func (module) Manifest() modkit.Manifest {
	perms := make([]modkit.Permission, 0, len(gwperm.Actions))
	for _, a := range gwperm.Actions {
		perms = append(perms, modkit.Permission{Name: a.Name, DisplayName: a.DisplayName, Description: a.Description})
	}
	return modkit.Manifest{
		Name:        Name,
		DisplayName: "AI Gateway",
		Description: "AI Gateway: gateways, LLM providers and proxies, MCP proxies, A2A and agent identities",
		CoreAPI:     modkit.CoreAPIVersion,
		Permissions: perms,
		RoleGrants:  gwperm.RoleGrants,
		Events: []modkit.EventType{
			{Name: mcpcatalogv1.ProxyDeleted.Name(), Description: "An organization's MCP proxy was deleted."},
		},
		Subscribes: []string{
			modkit.EventAgentDeleted, modkit.EventAgentUpdated, modkit.EventLLMProviderUpdated, modkit.EventLLMProviderDeleted,
			modkit.EventLLMProviderTemplateCreated, modkit.EventLLMProviderTemplateUpdated,
			modkit.EventLLMProviderTemplateDeleted, modkit.EventMCPServerUpdated, modkit.EventMCPServerDeleted,
			modkit.EventSubscriptionPlanDeleted,
			subplanv1.SubscriptionChanged.Name(), spankeyv1.PlaneChanged.Name(),
			modkit.EventModelUpdated, modkit.EventModelDeleted, modkit.EventModelEndpointUpdated, modkit.EventModelEndpointDeleted,
		},
		AuditActions: gwaudit.Actions,
		Manages: []string{
			string(managedv1.LLMProviderTemplate), string(managedv1.LLMProvider), string(managedv1.MCPServer),
			string(managedv1.ModelEndpoint), string(managedv1.Model),
		},
		Workloads: workloads,
		Settings:  settings,
	}
}

// workloads declares the gateway controllers. Released controllers still
// authenticate with a gateway token at the fixed internal paths and send no
// heartbeat (#2493), so nothing uses the protocol yet; declaring them shows
// the workload in amp module health, where Health reports their connections.
var workloads = []modkit.WorkloadSpec{{
	Name:        "gateway-controller",
	Kind:        modkit.WorkloadService,
	Trusted:     true,
	Scopes:      []string{"gateways.connect"},
	Protocols:   []string{"amp-gateway/v1"},
	Description: "An AI Gateway controller, which syncs a gateway's configuration over a WebSocket",
}}

//go:embed migrations
var migrations embed.FS

// Migrations creates the module's tables (mod_ai_gateway_*), rendered from
// schema/ by make schema.
func (module) Migrations() fs.FS {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}

// Init writes the gateway's registration token at "amp init ai-gateway DIR".
func (module) Init(_ context.Context, req modkit.InitRequest) error {
	cfg, err := gwinit.LoadGatewayConfig(req.Config)
	if err != nil {
		return err
	}
	cfg.CoreOwner = req.CoreOwner
	return gwinit.WriteGateway(cfg, req.Dir)
}

// current is the gateway the module runs. Start builds it, unless a test set
// one with SetCurrent first.
var current atomic.Pointer[gwwire.Gateway]

func (module) Start(_ context.Context, rt modkit.Runtime) error {
	gw := current.Load()
	if gw == nil {
		built, err := build(rt)
		if err != nil {
			return err
		}
		current.Store(built)
		gw = built
	}
	// Capabilities of other modules and the core are looked up when they are needed: a module that is off,
	// or starts after this one, is simply not found yet.
	gw.IdentityDirectory.Use(func() (identityv1.Directory, bool) { return modkit.Lookup(rt, identityv1.ID) })
	gw.Permissions.Use(rt.Can)
	gw.Secrets.Use(rt.Secrets())
	if gw.Notifications != nil {
		gw.Notifications.Use(func() (notifyv1.Notifier, bool) { return modkit.Lookup(rt, notifyv1.ID) })
	}
	gw.SubscriptionPlans.Use(func() (subplanv1.Source, bool) { return modkit.Lookup(rt, subplanv1.ID) })
	// Gateway keys are signed and cancelled by the observability module: with it off there are none to make.
	if gw.GatewayKeys != nil {
		gw.GatewayKeys.Use(func() (spankeyv1.GatewayIssuer, bool) { return modkit.Lookup(rt, spankeyv1.GatewayKeys) })
		// A controller that accepts it is sent where to send its spans, with a key for its connection, when it
		// connects and when that key is cancelled; a cancel made on any replica reaches the one holding the connection.
		if gw.EventHub != nil {
			gw.GatewayKeys.UseChanged(gwsvc.NewGatewayEventsService(gw.EventHub).PublishTracingChanged)
		}
		if gw.WebSocketController != nil {
			gw.WebSocketController.UseTracing(gwtracing.New(gw.GatewayKeys, rt.Logger()))
		}
	}
	if gw.MCPProbe != nil {
		gw.MCPProbe.Use(func() (mcpprobev1.Prober, bool) { return modkit.Lookup(rt, mcpprobev1.ID) })
		if gw.MCPProxyService != nil {
			gw.MCPProxyService.UseProbe(gw.MCPProbe)
		}
	}
	// An organization that moved to another observability plane has its old gateway keys dropped and its gateways
	// sent the new plane's address, with a key that plane signed.
	var planeKeys gwsvc.PlaneKeys
	var tracingChanged func(ctx context.Context, tx *gorm.DB, gatewayID string) error
	if gw.GatewayKeys != nil {
		planeKeys = gw.GatewayKeys
	}
	if gw.EventHub != nil {
		tracingChanged = gwsvc.NewGatewayEventsService(gw.EventHub).PublishTracingChanged
	}
	modkit.On(rt, spankeyv1.PlaneChanged, gwsvc.PlaneChangeHandler(planeKeys, gwrepo.NewGatewayRepo(rt.DB()), tracingChanged))
	// The core reports how many MCP proxies offer a plan (offering doesn't lock it): it asks this module.
	modkit.Provide(rt, subplanv1.Offers, gwsvc.NewPlanOffers(rt.DB()).ProxiesOffering)
	// The same count in the caller's transaction, for a plan being deleted under its lock.
	modkit.Provide(rt, subplanv1.OffersInTx, gwsvc.NewPlanOffers(rt.DB()).ProxiesOfferingInTx)
	// Each subscription change is pushed to the organization's gateways, for the MCP proxy it is to, after its
	// plan, while the AI Hub (which keeps the subscriptions) is on; gateways also pull when they reconnect. A plan made or changed here is
	// not pushed: plans are subscribed to in the developer portal, so a plan reaches the gateways with its
	// subscriptions.
	broadcaster := gwsvc.NewSubscriptionPlanBroadcaster(gwrepo.NewGatewayRepo(rt.DB()),
		gwsvc.NewGatewayEventsService(gw.EventHub))
	modkit.On(rt, subplanv1.SubscriptionChanged, gwsvc.SubscriptionChangeHandler(gw.SubscriptionPlans.Source,
		gwsvc.NewSubscriptionArtifacts(rt.DB()), broadcaster, broadcaster))
	subscribeAgentTeardown(rt, gw.AgentGateway)
	subscribePlanDeletions(rt, broadcaster)
	subscribeLLMProviders(rt, gw.LLMProviderDeploymentService, gw.ModelGatewayService)
	gw.MCPProxyService.UseIdentityDirectory(gw.IdentityDirectory)
	subscribeLLMProviderTemplates(rt, gwsvc.NewLLMProviderTemplateNotifier(gwrepo.NewGatewayRepo(rt.DB()),
		gwsvc.NewGatewayEventsService(gw.EventHub)))
	subscribeModels(rt, gw.ModelGatewayService)
	// A provider can't be taken off a gateway where a Model that targets it is deployed.
	if gw.LLMProviderDeploymentService != nil {
		gw.LLMProviderDeploymentService.SetModelLookup(rt.Core())
	}
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// connectModelBindings(rt, gw)
	// The core asks this module before it saves a Model or model endpoint change the gateways could not serve.
	modkit.Provide(rt, modelv1.Check, modelv1.Checker(gw.ModelChecker))
	subscribeMCPServers(rt, gw.MCPProxyService, gw.MCPProxyIssuerRepository)
	// Another module can list the organization's MCP proxies elsewhere (the AI Hub, on API portals): it reads them
	// from this module, and is told when one is deleted, in the delete's transaction.
	modkit.Provide(rt, mcpcatalogv1.ID, mcpcatalogv1.Catalog(gwsvc.NewMCPCatalog(gw.MCPProxyService)))
	if gw.MCPProxyService != nil {
		gw.MCPProxyService.UseDeletePublisher(func(ctx context.Context, tx *gorm.DB, d mcpcatalogv1.ProxyDeletion) error {
			return modkit.PublishTx(rt, ctx, tx, mcpcatalogv1.ProxyDeleted, d)
		})
	}
	// The AI Hub lists A2A agents on API portals as the gateway serves them: it reads them from this module.
	modkit.Provide(rt, agentcatalogv1.ID, agentcatalogv1.Catalog(gw.AgentCatalog))
	subscribeAgentIdentity(rt, gw.MCPProxyService)
	gwapi.RegisterRoutes(gwapi.NewModuleRouter(rt), gw)
	gwapi.RegisterInternalRoutes(gwapi.NewModuleInternalRouter(rt), gw)
	tools := &gwmcp.Tools{
		Deployments:  gwmcp.NewDeploymentHandler(gw.AgentGateway),
		LLMProviders: gwmcp.NewLLMProviderHandler(gw.LLMProviderService, gw.LLMProviderDeploymentService),
		MCPProxies: gwmcp.NewMCPProxyHandler(gw.MCPProxyService, gw.MCPProxyScopeService, gw.MCPProxyIssuerService,
			gw.AgentConfigurationService),
		AgentConfigs:  gwmcp.NewAgentConfigHandler(gw.AgentConfigurationService),
		Gateways:      gwmcp.NewGatewayHandler(gw.PlatformGatewayService),
		AgentSettings: gwmcp.NewAgentSettingsHandler(gw.AgentGateway, gw.A2AAgentCardService),
		LLMProxies: gwmcp.NewLLMProxyHandler(rt.Core(), gw.LLMProxyService, gw.LLMProviderService,
			gw.LLMProxyDeploymentService),
		Catalog:    gwmcp.NewCatalogHandler(gw.CatalogService),
		A2AProxies: gwmcp.NewA2AProxyHandler(gw.A2AProxyService),
		Core:       rt.Core(),
		Can:        rt.Can,
	}
	// The cost tools follow the cost routes, which are off while cost management is.
	if !gw.CostManagementDisabled {
		tools.Costs = gwmcp.NewCostHandler(gw.CostService, gw.BudgetService, gw.PricingService, rt.Core())
	}
	tools.Register(rt)
	rt.Go("gateway", func(ctx context.Context) error { return run(ctx, gw) })
	return nil
}

// Current is the gateway the module runs, or nil.
func Current() *gwwire.Gateway { return current.Load() }

// SetCurrent sets the gateway Start mounts instead of building one, for
// tests.
func SetCurrent(gw *gwwire.Gateway) { current.Store(gw) }

// build builds the gateway on the module's runtime. It writes nothing: the
// gateway's writes happen in its worker (run), once every module has started.
func build(rt modkit.Runtime) (*gwwire.Gateway, error) {
	settings, err := gwconfig.Load(rt.Config)
	if err != nil {
		return nil, fmt.Errorf("ai-gateway settings: %w", err)
	}
	// The manifest cache and the agent CORS defaults are package-level, selected
	// before anything reads them (see gwsvc.SetGatewayManifestCacheBackend).
	gwsvc.SetGatewayManifestCacheBackend(gwwire.ProvideGatewayManifestCacheBackend(settings))
	gwsvc.SetAgentCORSDefaults(settings.AgentCORS)
	// The rows' hooks translate between stored ids and the names services use through the core.
	gwmodels.UseCore(rt.DB(), rt.Core())
	gw, err := gwwire.Initialize(rt.DB(), rt.Logger(), rt.Core(), settings)
	if err != nil {
		return nil, err
	}
	gw.CostManagementDisabled = settings.CostManagementDisabled
	return gw, nil
}

// run registers the gateway named in the module's settings, then runs the
// gateway's workers until ctx ends, when the server stops (after its servers
// have drained), and closes the gateway's connections. The worker starts once
// every module has started, before the server listens; a controller that
// connects before the seed is done is refused and retries. A failed seed
// restarts the worker with backoff.
func run(ctx context.Context, gw *gwwire.Gateway) error {
	seedCtx, cancel := context.WithTimeout(ctx, time.Minute)
	err := gw.DefaultGatewaySeeder.Seed(seedCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("failed to register the default gateway: %w", err)
	}
	type worker struct {
		name  string
		start func(context.Context) error
		stop  func() error
	}
	workers := []worker{
		{"A2A card reconciler", gw.A2ACardReconciler.Start, gw.A2ACardReconciler.Stop},
		{"deployment timeout sweeper", gw.DeploymentTimeoutSweeper.Start, gw.DeploymentTimeoutSweeper.Stop},
		{"reconcile worker", gw.ReconcileWorker.Start, gw.ReconcileWorker.Stop},
		{"gateway keys", gw.GatewayKeys.Start, gw.GatewayKeys.Stop},
	}
	if gw.BudgetWarnings != nil {
		// A worker because it writes the usage and cost totals gateways report every BUDGET_USAGE_FLUSH_SECONDS.
		workers = append(workers, worker{"budget usage recording", gw.BudgetWarnings.Start, gw.BudgetWarnings.Stop})
	}
	for i, w := range workers {
		if err := w.start(ctx); err != nil {
			for _, started := range workers[:i] {
				_ = started.stop()
			}
			return fmt.Errorf("failed to start %s: %w", w.name, err)
		}
	}
	<-ctx.Done()
	for _, w := range workers {
		if err := w.stop(); err != nil {
			slog.Error("error stopping "+w.name, "error", err)
		}
	}
	gw.Close()
	current.CompareAndSwap(gw, nil)
	return nil
}

// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
// // connectModelBindings gives agents Models: the agent configurations that bind a Model, and the lookups the Model
// // services use to list, guard and name those bindings.
// func connectModelBindings(rt modkit.Runtime, gw *gwwire.Gateway) {
// 	if gw.ModelGatewayService == nil {
// 		return // a gateway built without its Model services (tests)
// 	}
// 	uses := gwsvc.ModelBindingUses(rt.DB(), rt.Core())
// 	gw.ModelGatewayService.SetBindingLookup(uses)
// 	gw.ModelEndpointAPIKeyService.SetBindingLookup(uses)
// 	gw.ModelDeploymentService.SetBindingCheck(gwsvc.ModelBindingsOnGateway(rt.DB(), rt.Core()))
// 	if binder, ok := gw.AgentConfigurationService.(gwsvc.ModelBinder); ok {
// 		binder.SetModelBinding(gw.ModelRepo, gw.ModelEndpointAPIKeyService, gw.ModelDeploymentService)
// 	}
// }
