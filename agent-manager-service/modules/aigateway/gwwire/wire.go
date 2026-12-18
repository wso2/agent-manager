//go:build wireinject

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

package gwwire

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/google/wire"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwctl"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspankey"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/websocket"
)

var repositoryProviderSet = wire.NewSet(
	ProvideGatewayRepository,
	gwrepo.NewLLMProviderTemplateConfigRepo,
	ProvideLLMProviderRepository,
	ProvideLLMProxyRepository,
	ProvideMCPProxyRepository,
	gwrepo.NewMCPProxyEndpointRepository,
	ProvideDeploymentRepository,
	ProvidePlatformAgentExposureRepository,
	ProvideA2AAgentCardRepository,
	ProvideA2AProxyRepository,
	ProvideArtifactRepository,
	ProvideCatalogRepository,
	ProvideAPIKeyRepository,
	gwrepo.NewAgentConfigurationRepository,
	gwrepo.NewAgentConfigRepo,
	gwrepo.NewEnvAgentModelMappingRepository,
	gwrepo.NewEnvAgentMCPMappingRepository,
	gwrepo.NewAgentEnvConfigVariableRepository,
	ProvideAIApplicationRepository,
	gwrepo.NewMCPProxyScopeRepository,
	gwrepo.NewGatewayImportRepo,
	ProvideBudgetRepository,
	gwrepo.NewBudgetUsageRepository,
	gwrepo.NewCostUsageRepository,
	gwrepo.NewModelPriceRepository,
)

var serviceProviderSet = wire.NewSet(
	gwsvc.NewA2ACardFetcher,
	gwsvc.NewA2ACardReconcilerService,
	gwsvc.NewConfiguredDeploymentTimeoutSweeper,
	gwsvc.NewA2AAgentCardService,
	ProvideTxRunner,
	gwsvc.NewAgentExposurePublisher,
	gwsvc.NewA2APublisher,
	gwsvc.NewA2AProxyService,
	ProvideA2AProxyHooks,
	ProvidePlatformGatewayService,
	ProvideImportGuard,
	ProvideLLMProviderTemplateConfigService,
	gwsvc.NewLLMProviderTemplateNotifier,
	ProvideLLMProviderService,
	ProvideLLMProxyService,
	ProvideLLMProviderDeploymentService,
	gwsvc.NewLLMProviderAPIKeyService,
	gwsvc.NewLLMProxyAPIKeyService,
	gwsvc.NewAgentAPIKeyService,
	ProvideLLMProxyDeploymentService,
	gwsvc.NewProjectNamer,
	ProvideMCPProxyService,
	gwsvc.NewAgentCatalog,
	ProvidePolicyHubClient,
	gwsvc.NewIdentityDirectory,
	gwsvc.NewSubscriptionPlans,
	gwsvc.NewSubscriptionArtifacts,
	gwsvc.NewPermissions,
	gwsecret.NewStore,
	wire.Bind(new(identityv1.Directory), new(*gwsvc.IdentityDirectory)),
	gwsvc.NewNotifications,
	gwsvc.NewMCPProbe,
	wire.Bind(new(notifyv1.Notifier), new(*gwsvc.Notifications)),
	wire.Bind(new(modkit.Secrets), new(*gwsecret.Store)),
	gwsvc.NewMCPProxyScopeService,
	gwsvc.NewMCPProxyIssuerService,
	wire.Bind(new(gwsvc.MCPProxyIssuerProxies), new(*gwsvc.MCPProxyService)),
	gwrepo.NewMCPProxyIssuerRepository,
	// MCPProxyScopeService only needs the narrow redeploy surface; bind it to
	// the concrete service so scope mutations can re-emit gateway policies.
	wire.Bind(new(gwsvc.MCPProxyRedeployer), new(*gwsvc.MCPProxyService)),
	// The agent-identity controller needs only the identifier-derivation surface.
	wire.Bind(new(gwctl.MCPResourceServerIdentifierResolver), new(*gwsvc.MCPProxyService)),
	gwsvc.NewGatewayInternalAPIService,
	gwsvc.NewCatalogService,
	gwsvc.NewAgentConfigurationService,
	gwsvc.NewAIApplicationService,
	gwsvc.NewAgentGatewayService,
	ProvideManagedResources,
	ProvideArtifactImportService,
	gwsvc.NewBudgetService,
	gwsvc.NewBudgetGateways,
	wire.Bind(new(gwsvc.BudgetGatewaySender), new(*gwsvc.BudgetGateways)),
	gwsvc.NewBudgetWarningService,
	gwsvc.NewCostService,
	wire.Bind(new(gwsvc.CostRecorder), new(gwsvc.CostService)),
	gwsvc.NewPricingService,
	gwrepo.NewModelRepo,
	gwsvc.NewModelDeploymentService,
	ProvideModelGatewayService,
	gwsvc.NewModelEndpointAPIKeyService,
	gwsvc.NewModelChecker,
	ProvideModelTargetKeys,
)

var controllerProviderSet = wire.NewSet(
	gwctl.NewGatewayController,
	gwctl.NewLLMController,
	gwctl.NewLLMDeploymentController,
	gwctl.NewLLMProviderAPIKeyController,
	gwctl.NewLLMProxyAPIKeyController,
	gwctl.NewAgentAPIKeyController,
	gwctl.NewA2AAgentCardController,
	gwctl.NewA2AProxyController,
	gwctl.NewLLMProxyDeploymentController,
	gwctl.NewMCPProxyController,
	ProvideWebSocketController,
	gwctl.NewGatewayInternalController,
	gwctl.NewCatalogController,
	gwctl.NewAgentConfigurationController,
	gwctl.NewMCPProxyScopeController,
	gwctl.NewMCPProxyIssuerController,
	gwctl.NewAgentIdentityController,
	gwctl.NewAgentGatewayController,
	gwctl.NewBudgetController,
	gwctl.NewCostController,
	gwctl.NewPricingController,
	gwctl.NewGatewaySpanKeyController,
	gwctl.NewModelController,
	ProvideSpanKeys,
	wire.Bind(new(gwctl.GatewaySpanKeyService), new(*gwspankey.Service)),
)

// ProvideSpanKeys builds the gateway key service of the module's settings.
func ProvideSpanKeys(db *gorm.DB, s gwconfig.Settings, core modkit.CoreAPI, logger *slog.Logger) *gwspankey.Service {
	return gwspankey.NewService(db, s, core, logger)
}

// Initialize builds the gateway on the module's database handle and logger,
// reading core resources through coreAPI.
func Initialize(db *gorm.DB, logger *slog.Logger, coreAPI modkit.CoreAPI, settings gwconfig.Settings) (*Gateway, error) {
	wire.Build(
		repositoryProviderSet,
		websocketProviderSet,
		reconcileProviderSet,
		serviceProviderSet,
		controllerProviderSet,
		wire.Struct(new(Gateway), "*"),
	)
	return &Gateway{}, nil
}

// ProvideManagedResources is the module's managed-resources API, which the core binds to the module.
func ProvideManagedResources(core modkit.CoreAPI) modkit.ManagedResources { return core.Managed() }

// ProvidePolicyHubClient builds the cached public policy hub client. An empty
// base URL (POLICY_HUB_BASE_URL=none) disables the hub.
func ProvidePolicyHubClient(s gwconfig.Settings) gwsvc.PolicyHubClient {
	return gwsvc.NewPolicyHubClient(s.PolicyHub.BaseURL, 10*time.Minute, 3*time.Second, &http.Client{})
}

// ProvideGatewayManifestCacheBackend builds the gateway-manifest cache backend the settings select (gwconfig.Load
// has refused any other). Not part of the wire provider sets: the cache is a package-level backend (see
// gwsvc.SetGatewayManifestCacheBackend), selected before the rest of the gateway is built.
func ProvideGatewayManifestCacheBackend(s gwconfig.Settings) gwsvc.GatewayManifestCacheBackend {
	if s.ManifestCache.Backend == "redis" {
		return gwsvc.NewRedisGatewayManifestCache(s.ManifestCache.Redis)
	}
	return gwsvc.NewInMemoryGatewayManifestCache()
}

var reconcileProviderSet = wire.NewSet(
	gwsvc.NewLLMProviderKind,
	gwsvc.NewLLMProxyKind,
	gwsvc.NewMCPProxyKind,
	gwsvc.NewPlatformAgentExposures,
	gwsvc.NewA2AAgentKind,
	gwsvc.NewModelKind,
	gwsvc.NewModelEndpointKind,
	ProvideDefaultGatewaySeeder,
	ProvideReconcileKinds,
	ProvideReconcileCore,
	wire.Bind(new(gwsvc.GatewayArtifacts), new(*reconcile.Core)),
	reconcile.NewWorker,
)

var websocketProviderSet = wire.NewSet(
	ProvideEventHub,
	ProvideWebSocketManager,
	ProvideGatewayConnectionChecker,
	gwsvc.NewGatewayEventsService,
	ProvideDeploymentAckHandler,
)

// ProvideGatewayConnectionChecker exposes the websocket manager through the
// narrow connectivity interface consumed by gwsvc.
func ProvideGatewayConnectionChecker(m *websocket.Manager) gwsvc.GatewayConnectionChecker {
	return m
}

// ProvideEventHub creates and initializes the EventHub backed by PostgreSQL.
func ProvideEventHub(db *gorm.DB, logger *slog.Logger) (eventhub.EventHub, error) {
	hub, err := eventhub.NewSQLBackend(db, logger, eventhub.DefaultSQLBackendConfig())
	if err != nil {
		return nil, err
	}
	if err := hub.Initialize(); err != nil {
		return nil, err
	}
	return hub, nil
}

// ProvideWebSocketManager creates a new WebSocket manager with config
func ProvideWebSocketManager(s gwconfig.Settings, hub eventhub.EventHub) *websocket.Manager {
	wsConfig := websocket.ManagerConfig{
		MaxConnections:    s.WebSocket.MaxConnections,
		HeartbeatInterval: 20 * time.Second,
		HeartbeatTimeout:  time.Duration(s.WebSocket.ConnectionTimeoutSeconds) * time.Second,
	}
	return websocket.NewManager(wsConfig, hub)
}

// ProvideWebSocketController creates a new WebSocket controller with rate limiting
func ProvideWebSocketController(
	manager *websocket.Manager,
	hub eventhub.EventHub,
	gatewayService *gwsvc.PlatformGatewayService,
	ackHandler *gwsvc.DeploymentAckHandler,
	s gwconfig.Settings,
) gwctl.WebSocketController {
	return gwctl.NewWebSocketController(manager, hub, gatewayService, ackHandler, s.WebSocket.RateLimitPerMin)
}

// ProvideDefaultGatewaySeeder registers the gateway named in configuration.
func ProvideDefaultGatewaySeeder(
	s gwconfig.Settings, gateways *gwsvc.PlatformGatewayService, repo gwrepo.GatewayRepository,
	platform modkit.CoreAPI, logger *slog.Logger,
) *gwsvc.DefaultGatewaySeeder {
	return gwsvc.NewDefaultGatewaySeeder(s.DefaultGateway, gateways, repo, platform, logger)
}

// ProvideDeploymentAckHandler creates a new deployment ack handler that runs the reconcile kinds' after-live hooks.
// Usage messages go to the budget warning service.
func ProvideDeploymentAckHandler(
	deploymentRepo gwrepo.DeploymentRepository, core *reconcile.Core, warnings *gwsvc.BudgetWarningService,
) *gwsvc.DeploymentAckHandler {
	return gwsvc.NewDeploymentAckHandler(deploymentRepo, core.AfterLive(), warnings)
}

// ProvideBudgetRepository stores budgets, with their owners' handles from the core.
func ProvideBudgetRepository(db *gorm.DB, core modkit.CoreAPI) gwrepo.BudgetRepository {
	return gwrepo.NewBudgetRepository(db, core)
}

// ProvideReconcileKinds lists the gateway artifact kinds the reconcile core deploys.
func ProvideReconcileKinds(
	llmProvider *gwsvc.LLMProviderKind, llmProxy *gwsvc.LLMProxyKind, mcp *gwsvc.MCPProxyKind,
	agent *gwsvc.A2AAgentKind, model *gwsvc.ModelKind, endpoint *gwsvc.ModelEndpointKind,
) reconcile.Kinds {
	return reconcile.Kinds{llmProvider, llmProxy, mcp, agent, model, endpoint}
}

// ProvideReconcileCore builds the reconcile core with the worker's intervals, lease and attempt budget from cfg, and
// the gateways it locks and checks contexts on.
func ProvideReconcileCore(
	db *gorm.DB, deploymentRepo gwrepo.DeploymentRepository, gatewayRepo gwrepo.GatewayRepository,
	imports gwrepo.GatewayImportRepository, hub eventhub.EventHub, kinds reconcile.Kinds, s gwconfig.Settings,
	logger *slog.Logger,
) *reconcile.Core {
	return reconcile.NewCore(db, deploymentRepo, hub, kinds, reconcile.Config{
		RenderInterval: s.Reconcile.RenderInterval,
		PlaceInterval:  s.Reconcile.PlaceInterval,
		DriftInterval:  s.Reconcile.DriftInterval,
		Lease:          s.Reconcile.RenderLease,
		AttemptBudget:  s.Reconcile.RenderAttemptBudget,
	}, logger).WithGateways(gatewayRepo).WithImports(imports)
}

// ProvideImportGuard builds the guard that keeps the module's pages from changing what a gateway manages.
func ProvideImportGuard(
	db *gorm.DB, imports gwrepo.GatewayImportRepository, deployments gwrepo.DeploymentRepository,
	managed modkit.ManagedResources,
) *gwsvc.ImportGuard {
	return gwsvc.NewImportGuard(db, imports, deployments, managed)
}

// ProvideLLMProviderTemplateConfigService builds the template settings service behind the import guard.
func ProvideLLMProviderTemplateConfigService(
	repo gwrepo.LLMProviderTemplateConfigRepository, core modkit.CoreAPI, guard *gwsvc.ImportGuard,
	notifier *gwsvc.LLMProviderTemplateNotifier,
) *gwsvc.LLMProviderTemplateConfigService {
	return gwsvc.NewLLMProviderTemplateConfigService(repo, core).WithImportGuard(guard).WithNotifier(notifier)
}

// ProvideLLMProviderService builds the provider service behind the import guard.
func ProvideLLMProviderService(
	db *gorm.DB, providerRepo gwrepo.LLMProviderRepository, proxyRepo gwrepo.LLMProxyRepository,
	artifactRepo gwrepo.ArtifactRepository, gatewayRepo gwrepo.GatewayRepository,
	deploymentRepo gwrepo.DeploymentRepository, agentMappingRepo gwrepo.EnvAgentModelMappingRepository,
	apiKeyService *gwsvc.LLMProviderAPIKeyService, policyHub gwsvc.PolicyHubClient, guard *gwsvc.ImportGuard,
) *gwsvc.LLMProviderService {
	return gwsvc.NewLLMProviderService(db, providerRepo, proxyRepo, artifactRepo, gatewayRepo, deploymentRepo,
		agentMappingRepo, apiKeyService, policyHub).WithImportGuard(guard)
}

// ProvideArtifactImportService builds the import service, which syncs the proxies over a provider an import changes.
func ProvideArtifactImportService(
	db *gorm.DB, managed modkit.ManagedResources, deployments gwrepo.DeploymentRepository,
	imports gwrepo.GatewayImportRepository, templateConfigs gwrepo.LLMProviderTemplateConfigRepository,
	providers gwrepo.LLMProviderRepository, proxies gwrepo.LLMProxyRepository, budgets gwrepo.BudgetRepository,
	gateways *gwsvc.PlatformGatewayService, mcp *gwsvc.MCPProxyService, core modkit.CoreAPI, secrets modkit.Secrets,
	logger *slog.Logger, providerService *gwsvc.LLMProviderService, proxyService *gwsvc.LLMProxyService,
	proxyDeployments *gwsvc.LLMProxyDeploymentService, agents gwsvc.AgentConfigurationService, probe *gwsvc.MCPProbe,
) *gwsvc.ArtifactImportService {
	return gwsvc.NewArtifactImportService(
		db, managed, deployments, imports, templateConfigs, providers, proxies, budgets, gateways, mcp, core, secrets,
		logger,
	).WithProxySync(providerService, proxyService, proxyDeployments).WithBindingRepair(agents).
		WithMCPProbe(probe)
}

// ProvideLLMProviderDeploymentService builds the provider deployment service behind the import guard.
func ProvideLLMProviderDeploymentService(
	tx gwsvc.TxRunner, deploymentRepo gwrepo.DeploymentRepository, providerRepo gwrepo.LLMProviderRepository,
	gatewayRepo gwrepo.GatewayRepository, events *gwsvc.GatewayEventsService, core *reconcile.Core,
	guard *gwsvc.ImportGuard,
) *gwsvc.LLMProviderDeploymentService {
	return gwsvc.NewLLMProviderDeploymentService(tx, deploymentRepo, providerRepo, gatewayRepo, events, core).
		WithImportGuard(guard)
}

// ProvideLLMProxyService builds the LLM proxy service behind the import guard.
func ProvideLLMProxyService(
	proxyRepo gwrepo.LLMProxyRepository, providerRepo gwrepo.LLMProviderRepository, guard *gwsvc.ImportGuard,
) *gwsvc.LLMProxyService {
	return gwsvc.NewLLMProxyService(proxyRepo, providerRepo).WithImportGuard(guard)
}

// ProvideLLMProxyDeploymentService builds the LLM proxy deployment service behind the import guard.
func ProvideLLMProxyDeploymentService(
	tx gwsvc.TxRunner, deploymentRepo gwrepo.DeploymentRepository, proxyRepo gwrepo.LLMProxyRepository,
	providerRepo gwrepo.LLMProviderRepository, gatewayRepo gwrepo.GatewayRepository, events *gwsvc.GatewayEventsService,
	core *reconcile.Core, kind *gwsvc.LLMProxyKind, projectName gwsvc.ProjectNamer, guard *gwsvc.ImportGuard,
) *gwsvc.LLMProxyDeploymentService {
	return gwsvc.NewLLMProxyDeploymentService(tx, deploymentRepo, proxyRepo, providerRepo, gatewayRepo, events, core, kind, projectName).
		WithImportGuard(guard)
}

// ProvideMCPProxyService builds the MCP proxy service behind the import guard.
func ProvideMCPProxyService(
	db *gorm.DB, repo gwrepo.MCPProxyRepository, endpointRepo gwrepo.MCPProxyEndpointRepository,
	deploymentRepo gwrepo.DeploymentRepository, gatewayRepo gwrepo.GatewayRepository,
	envMCPMappingRepo gwrepo.EnvAgentMCPMappingRepository, agentConfigRepo gwrepo.AgentConfigurationRepository,
	events *gwsvc.GatewayEventsService, apiKeyRepo gwrepo.APIKeyRepository, logger *slog.Logger, secrets modkit.Secrets,
	scopeRepo gwrepo.MCPProxyScopeRepository, resolver identityv1.Directory, core *reconcile.Core,
	kind *gwsvc.MCPProxyKind, ocClient modkit.CoreAPI, plans *gwsvc.SubscriptionPlans,
	policyHub gwsvc.PolicyHubClient, guard *gwsvc.ImportGuard,
) *gwsvc.MCPProxyService {
	return gwsvc.NewMCPProxyService(db, repo, endpointRepo, deploymentRepo, gatewayRepo, envMCPMappingRepo,
		agentConfigRepo, events, apiKeyRepo, logger, secrets, scopeRepo, resolver, core, kind, ocClient, plans,
		policyHub).WithImportGuard(guard)
}

// ProvidePlatformGatewayService makes each new gateway-environment mapping place the environment's artifacts, and
// refuses to remove a mapping while the gateway serves the environment's artifacts.
func ProvidePlatformGatewayService(
	gatewayRepo gwrepo.GatewayRepository, worker *reconcile.Worker, core *reconcile.Core, s gwconfig.Settings,
	events *gwsvc.GatewayEventsService,
) *gwsvc.PlatformGatewayService {
	return gwsvc.NewPlatformGatewayService(gatewayRepo).WithTokenEvents(events).WithEnvironmentPlacer(worker).
		WithEnvironmentGuard(core).WithFailureSettings(s.Failure)
}

func ProvideGatewayRepository(db *gorm.DB) gwrepo.GatewayRepository {
	return gwrepo.NewGatewayRepo(db)
}

func ProvideLLMProviderRepository(db *gorm.DB, core modkit.CoreAPI) gwrepo.LLMProviderRepository {
	return gwrepo.NewLLMProviderRepo(db, core)
}

func ProvideLLMProxyRepository(db *gorm.DB, secrets modkit.Secrets) gwrepo.LLMProxyRepository {
	return gwrepo.NewLLMProxyRepo(db, secrets)
}

func ProvideMCPProxyRepository(db *gorm.DB, core modkit.CoreAPI) gwrepo.MCPProxyRepository {
	return gwrepo.NewMCPProxyRepo(db, core)
}

func ProvideDeploymentRepository(db *gorm.DB) gwrepo.DeploymentRepository {
	return gwrepo.NewDeploymentRepo(db)
}

func ProvideA2AAgentCardRepository(db *gorm.DB) gwrepo.A2AAgentCardRepository {
	return gwrepo.NewA2AAgentCardRepository(db)
}

func ProvideA2AProxyRepository(db *gorm.DB, core modkit.CoreAPI, secrets modkit.Secrets) gwrepo.A2AProxyRepository {
	return gwrepo.NewA2AProxyRepository(db, core, secrets)
}

// ProvideA2AProxyHooks gives the card service the proxy hooks only, not the whole proxy service.
func ProvideA2AProxyHooks(svc gwsvc.A2AProxyService) gwsvc.A2AProxyHooks {
	return svc
}

// ProvideTxRunner opens database transactions for the services that hold no *gorm.DB.
// ProvideModelTargetKeys builds the keys Models present to the providers they target, and hands them to the Model
// kind and services, which the reconcile core needs before the provider key service exists.
func ProvideModelTargetKeys(
	db *gorm.DB, core modkit.CoreAPI, providerKeys *gwsvc.LLMProviderAPIKeyService, secrets modkit.Secrets,
	kind *gwsvc.ModelKind, deployments *gwsvc.ModelDeploymentService, models *gwsvc.ModelGatewayService,
) *gwsvc.ModelTargetKeys {
	keys := gwsvc.NewModelTargetKeys(db, core, providerKeys, secrets)
	kind.SetTargetCredentials(keys.Credentials)
	deployments.SetTargetKeys(keys)
	models.SetTargetKeys(keys)
	return keys
}

func ProvideTxRunner(db *gorm.DB) gwsvc.TxRunner {
	return gwsvc.NewTxRunner(db)
}

func ProvidePlatformAgentExposureRepository(db *gorm.DB) gwrepo.PlatformAgentExposureRepository {
	return gwrepo.NewPlatformAgentExposureRepository(db)
}

func ProvideArtifactRepository(db *gorm.DB, secrets modkit.Secrets) gwrepo.ArtifactRepository {
	return gwrepo.NewArtifactRepo(db, secrets)
}

func ProvideAPIKeyRepository(db *gorm.DB) gwrepo.APIKeyRepository {
	return gwrepo.NewAPIKeyRepo(db)
}

func ProvideCatalogRepository(db *gorm.DB) gwrepo.CatalogRepository {
	return gwrepo.NewCatalogRepo(db)
}

func ProvideAIApplicationRepository(db *gorm.DB) gwrepo.AIApplicationRepository {
	return gwrepo.NewAIApplicationRepository(db)
}

// ProvideModelGatewayService builds the Model gateway config service behind the import guard.
func ProvideModelGatewayService(
	repo *gwrepo.ModelRepo, deployments *gwsvc.ModelDeploymentService, gatewayRepo gwrepo.GatewayRepository,
	statusRepo gwrepo.DeploymentRepository, core *reconcile.Core, tx gwsvc.TxRunner, guard *gwsvc.ImportGuard,
) *gwsvc.ModelGatewayService {
	return gwsvc.NewModelGatewayService(repo, deployments, gatewayRepo, statusRepo, core, tx).WithImportGuard(guard)
}
