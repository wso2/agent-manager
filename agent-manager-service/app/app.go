// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

// Package app provides shared application startup logic that can be used by both
// open-source and cloud deployments. The Run function handles all common setup
// including configuration, logging, database connections, and server lifecycle,
// while accepting an injectable AuthProvider for deployment-specific authentication.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/api"
	"github.com/wso2/agent-manager/agent-manager-service/audit"
	occlient "github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/clients/secretmanagersvc"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	dbmigrations "github.com/wso2/agent-manager/agent-manager-service/db_migrations"
	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/resources"
	"github.com/wso2/agent-manager/agent-manager-service/server"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/signals"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
	"github.com/wso2/agent-manager/agent-manager-service/workloadpolicy"

	"go.uber.org/automaxprocs/maxprocs"
	"gorm.io/gorm"
)

// The migration job usually finishes within a minute of the pod starting; the
// timeout only stops a wait that can never succeed from hanging forever.
const (
	migrationWaitTimeout  = 10 * time.Minute
	migrationWaitInterval = 2 * time.Second
)

// Options holds the configuration options for running the application.
// These are typically parsed from command-line flags in main.
type Options struct {
	// WorkloadGuard is inherited by authenticated requests and background workers.
	WorkloadGuard workloadpolicy.Guard
	// APIMiddleware wraps the authenticated API mux before dispatch.
	APIMiddleware func(*http.ServeMux) http.Handler
	// StartBackground starts deployment-specific workers before the scheduler.
	// The returned cleanup runs during shutdown.
	StartBackground func(context.Context, *wiring.AppParams) (func(), error)

	// Server indicates whether to start the HTTP server
	Server bool
	// Migrate indicates whether to run database migrations before starting
	Migrate bool
	// WaitForMigrations blocks until another process has applied this build's
	// migrations, for an init container that runs ahead of the server
	WaitForMigrations bool
	// ExtraAPIRoutes registers additional routes onto the authenticated /api/v1 sub-mux.
	// Use this to inject deployment-specific routes without modifying the core handler.
	ExtraAPIRoutes func(mux *http.ServeMux, params *wiring.AppParams)
	// ExtraAuthorizedAPIRoutes registers additional /api/v1 routes through the core
	// route registrar, so they carry a permission check, audit policy and event
	// publishing exactly like core routes. Prefer it over ExtraAPIRoutes for any
	// route that reads or changes an organization's resources.
	ExtraAuthorizedAPIRoutes api.AuthorizedAPIRoutes
	// GatewayConfigApplier patches the gateway runtime config when an identity provider
	// changes, keeping the gateway and the AMS mirror in sync. nil (the open-source
	// default) preserves the script-driven behavior; cloud deployments inject an
	// implementation. See services.GatewayConfigApplier.
	GatewayConfigApplier services.GatewayConfigApplier
	// EnvThunderEndpointResolver optionally separates environment-Thunder
	// management and OAuth endpoints. nil preserves on-premises behavior. Run
	// automatically applies it to endpoint-aware provisioning implementations.
	EnvThunderEndpointResolver thundersvc.EnvThunderEndpointResolver
	// ProjectAgentIdentityProvider enables project-scoped AgentID creation in
	// CP_MANAGED mode. nil is the safe default for LEGACY_DIRECT deployments.
	ProjectAgentIdentityProvider services.ProjectAgentIdentityProvider
	// MCPResourceServerProvider registers MCP resource servers through an identity
	// control plane. It is used only when IDENTITY_MANAGEMENT_MODE is CP_MANAGED; in
	// LEGACY_DIRECT mode (the default) MCP resource servers are registered in each
	// environment's own Thunder and this is ignored. CP_MANAGED without it reports
	// MCP resource servers as unavailable and never uses the per-environment Thunder.
	MCPResourceServerProvider services.MCPResourceServerProvider
	// IdentityRoleProvider keeps agent identity roles, and the MCP scopes assigned to them, on an
	// identity control plane. It is used only when IDENTITY_MANAGEMENT_MODE is CP_MANAGED; in
	// LEGACY_DIRECT mode (the default) roles are in each environment's own Thunder and this is
	// ignored. CP_MANAGED without it reports role listing and scope assignment as unavailable and
	// never uses the per-environment Thunder.
	IdentityRoleProvider services.IdentityRoleProvider
	// IdentityGroupProvider manages the groups of an environment, their members and the roles
	// they hold through an identity control plane. It is used only when IDENTITY_MANAGEMENT_MODE
	// is CP_MANAGED; in LEGACY_DIRECT mode (the default) groups are in each environment's own
	// Thunder and this is ignored. CP_MANAGED without it reports group management as unavailable
	// and never uses the per-environment Thunder.
	IdentityGroupProvider services.IdentityGroupProvider
	// BackgroundContextDecorator optionally marks contexts created for trusted
	// background workers. Request contexts never pass through this hook.
	BackgroundContextDecorator func(context.Context) context.Context
	// OrgClientAuthProvider builds the token source of each organization's own
	// OpenChoreo client (amp-scheduler-<ouId>), which the monitor scheduler uses to
	// create and track runs and monitor deletion uses to expire them. nil (the
	// open-source default) runs a plain client_credentials grant.
	OrgClientAuthProvider services.OrgClientAuthProviderFactory
	// AgentThunderProvisioning is the deployment-specific AgentID provisioning
	// implementation. A factory because the open-source impl is DB-backed and the
	// DB is initialized inside Run. nil disables provisioning (identity endpoints
	// report it unavailable, reconciler not started, no secret backend required).
	// secretMgmtClient is built by Run itself (see the call site) and handed in —
	// the same secret backend seam LLM/MCP/publisher secrets use (for per-agent
	// credentials). encryptionKey is the platform ENCRYPTION_KEY, used to decrypt
	// the env-Thunder system-client credential from AMS's own Postgres — that one
	// is not read back from a key vault.
	AgentThunderProvisioning func(db *gorm.DB, secretMgmtClient secretmanagersvc.SecretManagementClient, ocClient occlient.OpenChoreoClient, encryptionKey []byte) services.AgentThunderProvisioningService
	// BuildSecretProvisioner provisions the per-run git clone secret before a source
	// build's WorkflowRun is created. nil (the open-source default) is a no-op: private
	// repos are cloned via the PAT-backed git secret the user created (or public repos
	// anonymously). A deployment can inject an implementation that mints a short-lived
	// token from a platform GitHub App. See services.BuildSecretProvisioner.
	BuildSecretProvisioner services.BuildSecretProvisioner
	// RepositoryCommitProvider optionally resolves commit history from a
	// deployment-specific component source binding. nil preserves the standard
	// anonymous/static-token and PAT-backed repository behavior.
	RepositoryCommitProvider services.RepositoryCommitProvider
	// EntitlementChecker asks whether the organization's subscription allows an
	// agent create. nil (the open-source default) allows every create; cloud
	// deployments inject a check against their billing system. See
	// services.EntitlementChecker.
	EntitlementChecker services.EntitlementChecker
	// ComponentImageCleaner deletes a deleted agent's build images from the image
	// registry. nil (the open-source default) leaves them in the registry. See
	// services.ComponentImageCleaner.
	ComponentImageCleaner services.ComponentImageCleaner
	// ResourceLabels are stamped on every Component and ReleaseBinding Agent
	// Manager writes to OpenChoreo. nil (the open-source default) stamps none;
	// cloud deployments inject their own, e.g. the product label WSO2 Cloud's
	// product-scoped suspension selects ReleaseBindings by.
	ResourceLabels map[string]string
	// OrgOverrideResolver lets a deployment's control plane act on a tenant's
	// behalf on the few routes it drives (gateway listing, environment Thunder
	// registration, gateway identity providers), typically by trusting an
	// X-Impersonate-Org header from its own service token. nil (the open-source
	// default) ignores any such header: the token is the sole source of org
	// identity. See middleware.OrgOverrideResolver.
	OrgOverrideResolver middleware.OrgOverrideResolver
}

// Run starts the application with the provided providers and options.
// This is the main entry point that both open-source and cloud main.go will call.
// The authProvider parameter allows different deployments to inject their own
// authentication mechanism (e.g., OAuth2 for open-source, workload identity for cloud).
// The secretProvider parameter allows different deployments to inject their own
// secret management backend (e.g., the OpenChoreo secret API for open-source, cloud-specific for cloud).
func Run(authProvider occlient.AuthProvider, secretProvider secretmanagersvc.Provider, opts Options) {
	cfg := config.GetConfig()
	// Set before anything builds an OpenChoreo client, which all read it from config.
	cfg.OpenChoreo.ResourceLabels = maps.Clone(opts.ResourceLabels)
	// Installed before the HTTP server starts, so no request sees it change.
	middleware.SetOrgOverrideResolver(opts.OrgOverrideResolver)

	setupLogger(cfg)

	if cfg.AutoMaxProcsEnabled {
		if _, err := maxprocs.Set(maxprocs.Logger(func(format string, args ...any) {
			// Convert printf-style format string to plain message for structured logging
			slog.Info(fmt.Sprintf(format, args...))
		})); err != nil {
			slog.Error("Failed to set maxprocs", "error", err)
			os.Exit(1)
		}
	}

	if opts.Migrate {
		if err := dbmigrations.Migrate(); err != nil {
			slog.Error("error occurred while migrating", "error", err)
			os.Exit(1)
		}
	}

	if opts.WaitForMigrations {
		ctx, cancel := context.WithTimeout(context.Background(), migrationWaitTimeout)
		err := dbmigrations.WaitForLatest(ctx, migrationWaitInterval)
		cancel()
		if err != nil {
			slog.Error("database migrations did not complete; check that the migration job runs the same image version as this server",
				"error", err)
			os.Exit(1)
		}
	}

	if !opts.Server {
		return
	}
	if cfg.IdentityManagementMode == string(thundersvc.IdentityManagementCPManaged) && opts.AgentThunderProvisioning == nil {
		slog.Error("CP_MANAGED identity mode requires an AgentID provisioning implementation")
		os.Exit(1)
	}

	services.SetMCPResourceServerProvider(thundersvc.IdentityManagementMode(cfg.IdentityManagementMode), opts.MCPResourceServerProvider)
	services.SetIdentityRoleProvider(thundersvc.IdentityManagementMode(cfg.IdentityManagementMode), opts.IdentityRoleProvider)
	services.SetIdentityGroupProvider(thundersvc.IdentityManagementMode(cfg.IdentityManagementMode), opts.IdentityGroupProvider)
	services.SetOrgClientAuthProviderFactory(opts.OrgClientAuthProvider)

	// Get the raw DB instance without context - repositories will add context per-operation
	database := db.GetDB()
	// Open the advisory lock pool now, so an unreachable database fails startup
	// rather than the first lock (see db.GetLockDB).
	db.GetLockDB()

	// Select the gateway-manifest cache backend before anything reads or writes it —
	// see services.SetGatewayManifestCacheBackend's doc comment for why this is a
	// direct call rather than part of the wire dependency graph below.
	manifestCacheBackend, err := wiring.ProvideGatewayManifestCacheBackend(*cfg)
	if err != nil {
		slog.Error("failed to initialize gateway manifest cache backend", "error", err)
		os.Exit(1)
	}
	services.SetGatewayManifestCacheBackend(manifestCacheBackend)

	// Deployment-specific AgentID provisioning; nil disables it.
	var agentThunderProvisioning services.AgentThunderProvisioningService
	if opts.AgentThunderProvisioning != nil {
		// Built once here (not inside wiring.InitializeAppParams, which builds
		// its own separate instance below for every other secret-backed
		// service) because agentThunderProvisioning must exist before
		// InitializeAppParams runs — see SetWorkloadInjector's doc comment for
		// why. Both instances point at the same secret backend, so this
		// duplication is harmless (occlient/secretmanagersvc clients are
		// stateless wrappers, not connections).
		ocClientForProvisioning, err := wiring.ProvideOCClient(*cfg, authProvider)
		if err != nil {
			slog.Error("failed to create OpenChoreo client for AgentID provisioning", "error", err)
			os.Exit(1)
		}
		secretMgmtClientForProvisioning, err := wiring.ProvideSecretManagementClient(*cfg, secretProvider, ocClientForProvisioning)
		if err != nil {
			slog.Error("failed to create secret management client for AgentID provisioning", "error", err)
			os.Exit(1)
		}
		encryptionKey, err := wiring.ProvideEncryptionKey(*cfg)
		if err != nil {
			slog.Error("failed to load encryption key for AgentID provisioning", "error", err)
			os.Exit(1)
		}
		agentThunderProvisioning = opts.AgentThunderProvisioning(database, secretMgmtClientForProvisioning, ocClientForProvisioning, encryptionKey)
		if setter, ok := agentThunderProvisioning.(services.ProjectAgentIdentityProviderSetter); ok {
			if err := setter.SetProjectAgentIdentityProvider(
				thundersvc.IdentityManagementMode(cfg.IdentityManagementMode), opts.ProjectAgentIdentityProvider,
			); err != nil {
				slog.Error("failed to configure project AgentID provisioning", "error", err)
				os.Exit(1)
			}
		} else if cfg.IdentityManagementMode == string(thundersvc.IdentityManagementCPManaged) {
			slog.Error("AgentID provisioning implementation does not support CP_MANAGED mode")
			os.Exit(1)
		}
		if setter, ok := agentThunderProvisioning.(services.EnvThunderEndpointResolverSetter); ok {
			setter.SetEnvThunderEndpointResolver(opts.EnvThunderEndpointResolver)
		}
	}

	dependencies, err := wiring.InitializeAppParamsWithEnvThunderEndpoints(cfg, database, authProvider, secretProvider, opts.GatewayConfigApplier, agentThunderProvisioning, opts.BuildSecretProvisioner, opts.EnvThunderEndpointResolver)
	if err != nil {
		slog.Error("failed to initialize app dependencies", "error", err)
		os.Exit(1)
	}

	// Backfill the real AgentIdentityInjectionService into agentThunderProvisioning
	// now that it exists (agentThunderProvisioning is built above, before
	// InitializeAppParams constructs the OpenChoreo client this service depends
	// on). Must happen before the reconciler and HTTP server start below — see
	// services.WorkloadInjectorSetter's doc comment for why that ordering makes
	// this race-free. Type-asserted rather than a method on
	// AgentThunderProvisioningService itself: an alternative deployment's
	// provisioning implementation that does no workload injection simply
	// doesn't implement this optional interface.
	if setter, ok := agentThunderProvisioning.(services.WorkloadInjectorSetter); ok {
		setter.SetWorkloadInjector(dependencies.AgentIdentityInjectionService)
	}
	dependencies.RepositoryService.SetCommitProvider(opts.RepositoryCommitProvider)
	dependencies.AgentManagerService.SetEntitlementChecker(opts.EntitlementChecker)
	dependencies.AgentManagerService.SetComponentImageCleaner(opts.ComponentImageCleaner)

	// Background workers have no request behind them, so nothing installs a
	// recorder on their contexts the way the HTTP middleware does. Install one
	// here, or their audit emits would reach the "not installed" fallback and
	// be lost — silently, which is the failure mode a context-carried recorder
	// is most prone to.
	backgroundCtx := audit.WithRecorder(context.Background(), dependencies.AuditRecorder)
	if opts.BackgroundContextDecorator != nil {
		backgroundCtx = opts.BackgroundContextDecorator(backgroundCtx)
	}
	// The workload guard goes on the background context before anything takes
	// it: the build publisher's OpenChoreo calls are derived from this context,
	// so a guard installed later would let a build of a suspended organization
	// publish.
	backgroundCtx = workloadpolicy.WithGuard(backgroundCtx, opts.WorkloadGuard)
	// The build publisher acts for a build token's organization with this
	// service's own credential, which only the background context may use; it
	// derives each request's OpenChoreo calls from this context. The build token
	// issuer stores each token with that credential too. Both are installed before
	// the HTTP server starts below, so no request sees them change.
	if setter, ok := dependencies.BuildPublisherService.(services.BuildPublisherBackgroundContextSetter); ok {
		setter.SetBackgroundContext(backgroundCtx)
	}
	if setter, ok := dependencies.BuildTokenIssuer.(services.BuildTokenIssuerBackgroundContextSetter); ok {
		setter.SetBackgroundContext(backgroundCtx)
	}

	stopBackground := func() {}
	if opts.StartBackground != nil {
		var err error
		stopBackground, err = opts.StartBackground(backgroundCtx, dependencies)
		if err != nil {
			slog.Error("failed to start deployment workers", "error", err)
			os.Exit(1)
		}
	}

	// So a rotated agent's deferred pod rollout (see RefreshAfterRotation)
	// stops waiting, or aborts an in-flight roll, once shutdown starts below
	// instead of firing an outbound update afterward.
	agentIdentityRolloutCtx, agentIdentityRolloutCancel := context.WithCancel(backgroundCtx)
	if setter, ok := dependencies.AgentIdentityInjectionService.(services.AgentIdentityShutdownContextSetter); ok {
		setter.SetShutdownContext(agentIdentityRolloutCtx)
	}

	// Start monitor scheduler with background context
	schedulerCtx, schedulerCancel := context.WithCancel(backgroundCtx)
	if err := dependencies.MonitorScheduler.Start(schedulerCtx); err != nil {
		slog.Error("failed to start monitor scheduler", "error", err)
		os.Exit(1)
	}

	// Start the AgentID provisioning retry reconciler, but only when provisioning
	// is enabled — otherwise there is nothing to reconcile.
	agentThunderReconcilerCtx, agentThunderReconcilerCancel := context.WithCancel(backgroundCtx)
	if agentThunderProvisioning != nil {
		if err := dependencies.AgentThunderReconciler.Start(agentThunderReconcilerCtx); err != nil {
			slog.Error("failed to start agent thunder provisioning reconciler", "error", err)
			os.Exit(1)
		}
	}

	// Started unconditionally: it is a no-op for an org with no A2A agents.
	a2aCardReconcilerCtx, a2aCardReconcilerCancel := context.WithCancel(backgroundCtx)
	if err := dependencies.A2ACardReconciler.Start(a2aCardReconcilerCtx); err != nil {
		slog.Error("failed to start A2A card reconciler", "error", err)
		os.Exit(1)
	}

	// Started unconditionally: it is a no-op for an org with no project MCP proxies.
	mcpCapabilityDiscoveryCtx, mcpCapabilityDiscoveryCancel := context.WithCancel(backgroundCtx)
	if err := dependencies.MCPCapabilityDiscovery.Start(mcpCapabilityDiscoveryCtx); err != nil {
		slog.Error("failed to start MCP capability discovery", "error", err)
		os.Exit(1)
	}

	// Runs only scans an org admin queued, and only while Shadow Agent
	// Discovery is on (SHADOW_AGENTS_ENABLED): off, nothing polls the shadow
	// tables, which a database that never ran their migration lacks.
	stopShadowAgentScanner, err := startShadowAgentScanner(backgroundCtx, cfg.ShadowAgentsEnabled,
		dependencies.ShadowAgentScanner)
	if err != nil {
		slog.Error("failed to start the shadow agent scanner", "error", err)
		os.Exit(1)
	}

	deploymentTimeoutSweeperCtx, deploymentTimeoutSweeperCancel := context.WithCancel(backgroundCtx)
	if err := dependencies.DeploymentTimeoutSweeper.Start(deploymentTimeoutSweeperCtx); err != nil {
		slog.Error("failed to start deployment timeout sweeper", "error", err)
		os.Exit(1)
	}

	// Writes the spend and cost totals gateways report. Started unconditionally: it holds nothing
	// until a gateway reports.
	budgetUsageCtx, budgetUsageCancel := context.WithCancel(backgroundCtx)
	if err := dependencies.BudgetUsage.Start(budgetUsageCtx); err != nil {
		slog.Error("failed to start budget usage writer", "error", err)
		os.Exit(1)
	}
	if err := dependencies.CostReports.Start(budgetUsageCtx); err != nil {
		slog.Error("failed to start cost usage writer", "error", err)
		os.Exit(1)
	}

	reconcileWorkerCtx, reconcileWorkerCancel := context.WithCancel(backgroundCtx)
	if err := dependencies.ReconcileWorker.Start(reconcileWorkerCtx); err != nil {
		slog.Error("failed to start reconcile worker", "error", err)
		os.Exit(1)
	}
	// Start publishing events. The bus is set up in the background, so a NATS
	// server that is still starting does not hold up the API; events raised
	// meanwhile wait in the durable outbox.
	eventsCtx, eventsCancel := context.WithCancel(backgroundCtx)
	eventsStarted := startEvents(eventsCtx, dependencies)

	// Load built-in LLM provider templates into memory
	if err := loadBuiltInLLMTemplates(dependencies); err != nil {
		slog.Error("Failed to load built-in LLM provider templates", "error", err)
		// Don't exit - templates can still be created via API
	}

	recordStartupPosture(dependencies.AuditRecorder)

	// Create main API server handler
	handler := api.MakeHTTPHandlerWithPolicy(dependencies, opts.ExtraAPIRoutes, opts.APIMiddleware, opts.WorkloadGuard, opts.ExtraAuthorizedAPIRoutes)
	mainServer := &http.Server{
		Addr:           fmt.Sprintf("%s:%d", cfg.ServerHost, cfg.ServerPort),
		Handler:        handler,
		ReadTimeout:    time.Duration(cfg.ReadTimeoutSeconds) * time.Second,
		WriteTimeout:   time.Duration(cfg.WriteTimeoutSeconds) * time.Second,
		IdleTimeout:    time.Duration(cfg.IdleTimeoutSeconds) * time.Second,
		MaxHeaderBytes: cfg.MaxHeaderBytes,
	}

	// Create internal HTTPS server for WebSocket and gateway internal APIs
	internalHandler := api.MakeInternalHTTPHandler(dependencies)
	internalServer := server.NewInternalServer(&cfg.InternalServer, internalHandler)

	stopCh := signals.SetupSignalHandler()

	// Setup graceful shutdown
	var wg sync.WaitGroup

	wg.Go(func() {
		<-stopCh
		slog.Info("Shutdown signal received, stopping services...")

		// Abort any AgentID pod rollout still waiting or in flight first —
		// this is a plain context.CancelFunc, so there is no reason to run
		// it after any of the synchronous shutdown steps below, some of
		// which could otherwise delay it long enough for a still-waiting
		// rollout to fire in the meantime.
		agentIdentityRolloutCancel()

		// Single timeout context for the entire shutdown sequence
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer shutdownCancel()

		// Drain both servers before stopping anything an in-flight request
		// calls into: the reconcile worker (nudges, placement requests), the
		// EventHub, the audit recorder.
		// Gateway WebSockets are hijacked connections, which Shutdown neither
		// waits for nor closes; the WebSocket manager closes them below.
		if err := mainServer.Shutdown(shutdownCtx); err != nil {
			slog.Error("Main server forced shutdown after timeout", "error", err)
		}

		if err := internalServer.Shutdown(shutdownCtx); err != nil {
			slog.Error("Internal server forced shutdown after timeout", "error", err)
		}

		stopBackground()
		schedulerCancel()
		if err := dependencies.MonitorScheduler.Stop(); err != nil {
			slog.Error("error stopping monitor scheduler", "error", err)
		}

		agentThunderReconcilerCancel()
		if agentThunderProvisioning != nil {
			if err := dependencies.AgentThunderReconciler.Stop(); err != nil {
				slog.Error("error stopping agent thunder provisioning reconciler", "error", err)
			}
		}

		a2aCardReconcilerCancel()
		if err := dependencies.A2ACardReconciler.Stop(); err != nil {
			slog.Error("error stopping A2A card reconciler", "error", err)
		}

		mcpCapabilityDiscoveryCancel()
		if err := dependencies.MCPCapabilityDiscovery.Stop(); err != nil {
			slog.Error("error stopping MCP capability discovery", "error", err)
		}

		stopShadowAgentScanner()

		deploymentTimeoutSweeperCancel()
		if err := dependencies.DeploymentTimeoutSweeper.Stop(); err != nil {
			slog.Error("error stopping deployment timeout sweeper", "error", err)
		}

		// Writes the totals it holds before the database goes away.
		budgetUsageCancel()
		if err := dependencies.BudgetUsage.Stop(); err != nil {
			slog.Error("error stopping budget usage writer", "error", err)
		}
		if err := dependencies.CostReports.Stop(); err != nil {
			slog.Error("error stopping cost usage writer", "error", err)
		}

		reconcileWorkerCancel()
		if err := dependencies.ReconcileWorker.Stop(); err != nil {
			slog.Error("error stopping reconcile worker", "error", err)
		}

		// Shutdown WebSocket manager in a goroutine since it blocks
		wsDone := make(chan struct{})
		if dependencies.WebSocketManager != nil {
			go func() {
				slog.Info("Shutting down WebSocket manager")
				dependencies.WebSocketManager.Shutdown()
				close(wsDone)
			}()
		} else {
			close(wsDone)
		}

		// Wait for WebSocket shutdown or timeout
		select {
		case <-wsDone:
			slog.Info("WebSocket manager shutdown complete")
		case <-shutdownCtx.Done():
			slog.Warn("WebSocket manager shutdown timed out")
		}

		// Close EventHub after the servers drain, so events published by
		// draining requests are still polled and delivered and the gateway
		// registration prepared statement stays open, and after the WebSocket
		// manager, so in-flight events are not dropped.
		if dependencies.EventHub != nil {
			if err := dependencies.EventHub.Close(); err != nil {
				slog.Error("error closing EventHub", "error", err)
			}
		}

		eventsCancel()
		<-eventsStarted
		stopEvents(dependencies)

		// Flush the audit buffer last. The servers have drained and the
		// background workers have stopped, so no further events can be
		// produced and every in-flight request has finished recording.
		// Draining any earlier would discard the audit records of the requests
		// still being served.
		if dependencies.AuditRecorder != nil {
			if err := dependencies.AuditRecorder.Close(shutdownCtx); err != nil {
				slog.Error("error flushing audit recorder; some events may be lost", "error", err)
			}
		}
	})

	// Start internal server in a goroutine
	go func() {
		scheme := "https"
		if !cfg.InternalServer.TLSEnabled {
			scheme = "http"
		}
		slog.Info("Internal server is running",
			"address", fmt.Sprintf("%s://localhost:%d", scheme, cfg.InternalServer.Port),
			"tlsEnabled", cfg.InternalServer.TLSEnabled,
			"maxWebSocketConnections", cfg.WebSocket.MaxConnections,
			"heartbeatTimeout", fmt.Sprintf("%ds", cfg.WebSocket.ConnectionTimeout),
			"rateLimitPerMin", cfg.WebSocket.RateLimitPerMin)
		if err := internalServer.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("Failed to start internal server", "error", err)
			os.Exit(1)
		}
	}()

	// Start main server (blocking)
	slog.Info("Main API server is running", "address", mainServer.Addr)
	if err := mainServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("Failed to start main server", "error", err)
		os.Exit(1)
	}

	// Wait for graceful shutdown to complete
	wg.Wait()
	slog.Info("All servers shut down successfully")
}

// recordStartupPosture writes the audit trail's own opening bookend. The record
// bounds any gap in the trail to a restart: a reader can tell "nothing happened"
// apart from "the service was not running".
func recordStartupPosture(recorder audit.Recorder) {
	if recorder == nil {
		return
	}
	ctx := audit.WithRecorder(context.Background(), recorder)

	audit.RecordAncillary(
		ctx, audit.ActionSystemStartup,
		audit.Actor(audit.ActorSystem, "system:agent-manager-service", ""),
		audit.SurfaceOpt(audit.SurfaceSystem),
		audit.Detail("sinks", []string{"stdout"}),
	)
}

func setupLogger(cfg *config.Config) {
	var level slog.Level
	switch cfg.LogLevel {
	case "DEBUG":
		level = slog.LevelDebug
	case "INFO":
		level = slog.LevelInfo
	case "WARN":
		level = slog.LevelWarn
	case "ERROR":
		level = slog.LevelError
	default:
		level = slog.LevelInfo // default to INFO
	}

	// Create handler options
	opts := &slog.HandlerOptions{
		Level: level,
	}
	handler := slog.NewJSONHandler(os.Stdout, opts)
	logger := slog.New(handler)
	slog.SetDefault(logger)

	slog.Info("Logger configured",
		"level", level.String())
}

// loadBuiltInLLMTemplates loads built-in LLM provider templates into in-memory store
func loadBuiltInLLMTemplates(dependencies *wiring.AppParams) error {
	// Get built-in templates from Go structs
	templates := resources.BuiltInLLMProviderTemplates

	if len(templates) == 0 {
		slog.Warn("No built-in LLM templates defined")
		return nil
	}

	// Load into in-memory store
	dependencies.LLMTemplateStore.Load(templates)

	slog.Info("Loaded built-in LLM provider templates into memory", "count", len(templates))
	return nil
}

// startShadowAgentScanner starts the shadow agent scanner when enabled
// (SHADOW_AGENTS_ENABLED) and returns the function that stops it. When not
// enabled it starts nothing, and the returned function does nothing.
func startShadowAgentScanner(ctx context.Context, enabled bool, scanner services.ShadowAgentScanner) (func(), error) {
	if !enabled {
		return func() {}, nil
	}
	scannerCtx, cancel := context.WithCancel(ctx)
	if err := scanner.Start(scannerCtx); err != nil {
		cancel()
		return nil, err
	}
	return func() {
		cancel()
		if err := scanner.Stop(); err != nil {
			slog.Error("error stopping the shadow agent scanner", "error", err)
		}
	}, nil
}

// startEvents sets up the event bus, retrying until it answers, then starts
// the publisher, the event dispatcher and the monitor alerting. A no-op
// with events off.
func startEvents(ctx context.Context, deps *wiring.AppParams) <-chan struct{} {
	done := make(chan struct{})
	if deps.EventBus == nil {
		close(done)
		return done
	}
	go func() {
		defer close(done)
		// Setup provisions durable consumers as well as streams. Each step retries
		// independently, so a transient consumer-creation failure cannot disable
		// alerting until the next process restart.
		steps := []struct {
			name  string
			start func(context.Context) error
		}{
			{"event bus", deps.EventBus.Setup},
			{"event dispatcher", deps.EventDispatcher.Start},
			{"monitor alerting", deps.MonitorAlerts.Start},
		}
		for _, step := range steps {
			for {
				if ctx.Err() != nil {
					return
				}
				// The setup timeout must not become a worker's lifetime context.
				var err error
				if step.name == "event bus" {
					setupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
					err = step.start(setupCtx)
					cancel()
				} else {
					err = step.start(ctx)
				}
				if err == nil {
					break
				}
				slog.Warn("Event component not ready; retrying", "component", step.name, "error", err)
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Second):
				}
			}
		}
		if ctx.Err() == nil {
			if publisher, ok := deps.EventPublisher.(*events.AsyncPublisher); ok {
				publisher.Start()
			}
		}
	}()
	return done
}

// stopEvents stops the event dispatcher and the monitor alerting, flushes
// queued events and closes the bus.
func stopEvents(deps *wiring.AppParams) {
	if deps.EventBus == nil {
		return
	}
	if err := deps.EventDispatcher.Stop(); err != nil {
		slog.Error("Failed to stop the event dispatcher", "error", err)
	}
	if err := deps.MonitorAlerts.Stop(); err != nil {
		slog.Error("Failed to stop the monitor alerting", "error", err)
	}
	if publisher, ok := deps.EventPublisher.(*events.AsyncPublisher); ok {
		publisher.Stop()
	}
	deps.EventBus.Close()
}
