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

package config

import (
	"strings"
	"time"
)

// Config holds all configuration for the application
type Config struct {
	PackageVersion      string
	ServerHost          string
	ServerPort          int
	AuthHeader          string
	AutoMaxProcsEnabled bool
	LogLevel            string
	POSTGRESQL          POSTGRESQL
	// HTTP Server timeout configurations
	ReadTimeoutSeconds  int
	WriteTimeoutSeconds int
	IdleTimeoutSeconds  int
	MaxHeaderBytes      int
	// Database operation timeout configuration
	DbOperationTimeoutSeconds int
	HealthCheckTimeoutSeconds int

	// CORSAllowedOrigin is the single allowed origin for CORS; use "*" to allow all
	CORSAllowedOrigin string

	// OpenTelemetry configuration
	OTEL OTELConfig

	// Observer service configuration (agent-manager-observer: build logs,
	// trace tools in MCP, and the console/CLI discovery endpoint)
	Observer ObserverConfig

	// Instrumentation url for MCP
	InstrumentationURL string

	IsLocalDevEnv bool

	// Default Chat API configuration
	DefaultChatAPI     DefaultChatAPIConfig
	DefaultGatewayPort int
	// A2ACardFetchDialAddr, when set, is the host:port every platform card fetch dials instead of its URL host.
	// It also applies to fetches of the hosts in A2ACardTestUpstreamHosts.
	A2ACardFetchDialAddr string
	// A2ACardTestUpstreamHosts is a test-only list of exact hostnames the A2A card paths accept despite resolving
	// to a private address. Entries are kept as written; the services package matches them case-insensitively,
	// ignoring a trailing dot. Empty by default.
	A2ACardTestUpstreamHosts []string

	// JWT Signing configuration for agent API tokens
	JWTSigning JWTSigningConfig

	KeyManagerConfigurations KeyManagerConfigurations
	IsOnPremDeployment       bool
	ServerPublicURL          string

	// GrowthAnalytics configures feature-usage telemetry export. A no-op
	// unless GrowthAnalytics.Enabled is true and MoesifCollectorBaseURL is
	// set (both off by default); IsOnPremDeployment isn't consulted.
	GrowthAnalytics GrowthAnalyticsConfig

	// ThunderHostBaseDomain is the domain suffix env-Thunder's developer-facing
	// hostnames are built from: "<handle>.<ThunderHostBaseDomain>".
	// Default "amp.localhost" matches local dev (k3d + the *.amp.localhost wildcard
	// cert). VM/production deployments set this to their own base domain (e.g. a
	// sslip.io address) — see deployments/vm/lib-vm.sh, which sets the identical
	// value when provisioning env-Thunder so the Go-reported URLs and the actually
	// deployed Thunder instance's own self-configured issuer never diverge.
	ThunderHostBaseDomain string

	// ThunderAskSecret, when set, is the shared secret Caddy's on-demand-TLS ask
	// call presents (header X-Thunder-Ask-Secret) to /internal/thunder-ask so
	// that call can be told apart from the public internet, which reaches the
	// same path through the api host's own catch-all route — see
	// api/thunder_ask_routes.go. Empty by default: a deployment that hasn't set
	// this (e.g. one upgrading without regenerating its Caddyfile) keeps today's
	// single shared rate limit rather than breaking.
	ThunderAskSecret string

	// TrustedProxyHops is how many proxies in front of the service each append the
	// address they received a request from to X-Forwarded-For; the OpenChoreo
	// ingress the gateways connect through is one. The client's address is the
	// entry that many from the right, and the entries further left are set by
	// the caller. 0 trusts no entry and takes the connection's peer address.
	TrustedProxyHops int

	// OAuthAuthorizationServers is the list of OAuth 2.0 authorization server URLs
	// advertised in the RFC 9728 protected resource metadata document. Each entry
	// MUST be an absolute http/https URL (validated at config load). Required for
	// the /.well-known/oauth-protected-resource endpoint to serve.
	OAuthAuthorizationServers []string

	// OAuthScopesSupported is the list of OAuth 2.0 scopes supported by this resource.
	// Advertised in the RFC 9728 protected resource metadata document.
	OAuthScopesSupported []string

	// IDP OAuth2 client credentials for service-to-service auth
	IDP IDPConfig

	// GitHub configuration for repository API access
	GitHub GitHubConfig

	// OpenChoreo API configuration
	OpenChoreo OpenChoreoConfig

	// Internal Server configuration (for WebSocket and gateway internal APIs)
	InternalServer InternalServerConfig

	// WebSocket configuration
	WebSocket WebSocketConfig

	// EncryptionKey is a hex-encoded 32-byte key used for AES-256-GCM encryption
	// of secrets at rest (e.g., LLM provider API keys in monitor configs).
	EncryptionKey string `json:"-"`

	// Secret Manager configuration
	SecretManager SecretManagerConfig

	// OpenBao KV store configuration (data plane - for deployment secrets)
	OpenBao OpenBaoConfig

	// WorkflowPlaneOpenBao KV store configuration (workflow plane - for git secrets)
	WorkflowPlaneOpenBao OpenBaoConfig

	// Thunder admin API configuration for provisioning OAuth apps
	Thunder ThunderConfig
	// BuildClient configures the organization-scoped token a source build's
	// workload step uses to call this service's build publisher endpoint instead
	// of the OpenChoreo API. See BuildClientConfig.
	BuildClient BuildClientConfig
	// ShadowAgentsEnabled turns on Shadow Agent Discovery and the Agent
	// Registry (SHADOW_AGENTS_ENABLED). Off by default: the service then serves
	// neither API, starts no shadow scanner, never reads the shadow tables (an
	// agent delete only clears its discovered-agent link), the Thunder sync adds
	// none of their resources, scopes or scan client, and GET /api/v1/config
	// tells the console to hide both. ShadowRunner and
	// ShadowAgentsAllowPrivateEndpoints take effect only while it is on.
	ShadowAgentsEnabled bool
	// ShadowRunner configures the source code scan command of Shadow Agent
	// Discovery. See ShadowRunnerConfig.
	ShadowRunner ShadowRunnerConfig
	// ShadowAgentsAllowPrivateEndpoints lets Shadow Agent Discovery's platform
	// connections reach private, loopback or link-local addresses
	// (SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS). Off by default so an org admin
	// cannot point a connection at this service's own network; turn it on only
	// where a platform is reached through a private gateway or proxy, or for
	// local development.
	ShadowAgentsAllowPrivateEndpoints bool
	// ShadowAgentsMaxConcurrentUploads is how many source code scan
	// publishes, results uploads and inventory uploads one server process
	// reads and saves at once (SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS, default
	// 2). Each holds its decoded agents in memory until they are saved; one
	// more is answered 503 with Retry-After. An organization has at most one
	// in flight, on top of these slots.
	ShadowAgentsMaxConcurrentUploads int
	// ShadowAgentsInventoryUploadsPerHour is how many inventory file uploads
	// an organization may make in an hour, in one server process
	// (SHADOW_AGENTS_INVENTORY_UPLOADS_PER_HOUR, default 10). One more is
	// answered 429; its body is read past, up to the route's limit, and
	// discarded. An upload answered 503 as busy does not count.
	ShadowAgentsInventoryUploadsPerHour int
	// ShadowAgentsResultUploadsPerHour is how many source code scan results
	// an organization may upload from the console or publish with a scan
	// token in an hour, counted together, in one server process
	// (SHADOW_AGENTS_RESULT_UPLOADS_PER_HOUR, default 30: a scan can publish
	// in up to 8 parts). One more is answered 429; its body is read past, up
	// to the route's limit, and discarded. An upload answered 503 as busy
	// does not count.
	ShadowAgentsResultUploadsPerHour int
	// ShadowAgentsScansPerHour is how many platform scans (Scan now) an
	// organization may start in an hour, in one server process
	// (SHADOW_AGENTS_SCANS_PER_HOUR, default 10). One more is answered 429.
	ShadowAgentsScansPerHour int
	// ShadowAgentsScansKeptPerSource is how many finished scans of each
	// source are kept (SHADOW_AGENTS_SCANS_KEPT_PER_SOURCE, default 50). When
	// a scan of a source finishes, its older finished scans past this many
	// are deleted, except those that still say something about its agents.
	ShadowAgentsScansKeptPerSource int
	// ShadowAgentsMaxStoredAgents is how many discovered agents (finding
	// rows, one for each source that found an agent, present or not) an
	// organization may store before an inventory upload or a scan results
	// upload or publish is refused with 409
	// (SHADOW_AGENTS_MAX_STORED_AGENTS, default 50000). An upload, or several
	// running at once, may take the organization past it; platform scans are
	// never refused.
	ShadowAgentsMaxStoredAgents int
	// AgentDiscoveryAIPlatformScanSlots is how many AI platform sources one
	// server process scans at once in platform scans, across organizations
	// (AGENT_DISCOVERY_AI_PLATFORM_SCAN_SLOTS, default 4). Each holds what its
	// platform returns in memory until it is saved, an estimated 128 MiB for
	// a large source (not a hard limit).
	AgentDiscoveryAIPlatformScanSlots int
	// AgentDiscoveryAIPlatformScanSourcesPerOrg is how many sources of one
	// organization's platform scan are scanned at once, on all server
	// processes together (AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG,
	// default 2).
	AgentDiscoveryAIPlatformScanSourcesPerOrg int
	// AgentDiscoveryAIPlatformScanSourcesPerOrgBusy replaces
	// AgentDiscoveryAIPlatformScanSourcesPerOrg for an organization while another
	// organization's scan waits with none of its sources being scanned
	// (AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG_BUSY, default 1). Sources
	// already being scanned are never stopped. At most
	// AgentDiscoveryAIPlatformScanSourcesPerOrg.
	AgentDiscoveryAIPlatformScanSourcesPerOrgBusy int
	// AgentDiscoveryAIPlatformAPICallTimeout bounds one HTTP attempt of a call to
	// an AI platform's API, in a platform scan or a source test
	// (AGENT_DISCOVERY_AI_PLATFORM_API_CALL_TIMEOUT, default 30s).
	AgentDiscoveryAIPlatformAPICallTimeout time.Duration
	// AgentDiscoveryAIPlatformSourceTimeLimit bounds the scan of one OpenAI,
	// Anthropic or Microsoft Foundry source
	// (AGENT_DISCOVERY_AI_PLATFORM_SOURCE_TIME_LIMIT, default 10m);
	// AgentDiscoveryAIPlatformGoogleSourceTimeLimit (default 15m) and
	// AgentDiscoveryAIPlatformBedrockSourceTimeLimit (default 20m) bound a Google Agent
	// Platform and an AWS Bedrock source.
	AgentDiscoveryAIPlatformSourceTimeLimit        time.Duration
	AgentDiscoveryAIPlatformGoogleSourceTimeLimit  time.Duration
	AgentDiscoveryAIPlatformBedrockSourceTimeLimit time.Duration
	// AgentDiscoveryAIPlatformScanTimeLimit bounds a whole platform scan, from
	// when it started (AGENT_DISCOVERY_AI_PLATFORM_SCAN_TIME_LIMIT, default 60m). A
	// source not started by then is not scanned.
	AgentDiscoveryAIPlatformScanTimeLimit time.Duration
	// KeyManagerAllowPrivateEndpoints lets key manager endpoints resolve to private or
	// loopback addresses, for an identity server inside the network the platform runs in.
	KeyManagerAllowPrivateEndpoints bool
	// KeyManagerAllowHTTPEndpoints allows key manager endpoints, and OAuth2 client URLs such as
	// callbacks, over plain http, which sends credentials in the clear. Local development only.
	KeyManagerAllowHTTPEndpoints bool
	// OAuth2KeyMaxPerOrg is the most OAuth2 keys an organization may have (OAUTH2_KEY_MAX_PER_ORG). Each
	// key is a client registered at an identity server with the organization's credential, so the limit
	// bounds how many one member can create there.
	OAuth2KeyMaxPerOrg int
	// IdentityManagementMode controls project AgentID creation. Existing
	// installations remain on direct environment-Thunder management.
	IdentityManagementMode string
	// MCPAudienceValidationEnabled makes the gateway check the token audience on
	// Agent Identity MCP proxies (mcp-auth "audiences" = the proxy's public URL).
	// Off by default so released behaviour is unchanged; only takes effect on
	// gateways that report mcp-auth v1.3.0 or newer.
	MCPAudienceValidationEnabled bool

	// RootOUHandle identifies the root/admin Organization Unit in Thunder.
	// Client-credentials tokens issued to this OU are allowed to access any
	// org's gateway-registration route (see RequireOrgMatchAllowRootOU /
	// RequirePermissionAllowRootOU in middleware/authorization.go), since
	// system clients always carry the root OU rather than a specific tenant's OU.
	RootOUHandle string

	// PlatformAdminOUID is the Thunder OU ID (claims.ouId) of the single
	// organization allowed to call the cross-organization platform routes —
	// today only the gateway failure summary. Empty denies every request to
	// them; there is deliberately no "unset means allow all" reading, because
	// these routes read every tenant's data and the check below is the only
	// thing standing in front of them.
	//
	// Matched on the OU ID rather than the handle (unlike RootOUHandle above)
	// because a handle is a renameable, re-claimable label: if an org handle is
	// ever released and re-registered, a handle-based allowlist would silently
	// hand platform-admin access to whoever claims it next. The OU ID does not
	// move.
	PlatformAdminOUID string

	// DeploymentTimeout configures the sweeper that fails gateway deploys and undeploys the gateway never acked.
	DeploymentTimeout DeploymentTimeoutConfig

	// Reconcile configures the gateway reconcile worker: rendering owed deploys, placing environment-addressed
	// artifacts on their gateways, and checking deployed artifacts for drift.
	Reconcile ReconcileConfig

	// GatewayFailureThresholdSeconds is how long a gateway must have been
	// disconnected (is_active false) before it counts as failed. Configurable
	// rather than a constant because the SLO differs per deployment shape, and
	// it is read once per request so a change needs no code release.
	GatewayFailureThresholdSeconds int

	// GatewayFailureMaxAgeSeconds is the far edge of the failure window: a
	// disconnected gateway whose last update is older than this is no longer
	// reported as failed.
	//
	// Without an upper bound, a gateway that was decommissioned — or simply
	// abandoned — counts as a fresh failure forever, and enough of them push the
	// fleet permanently over its percentage threshold, which makes the whole
	// signal useless. Must exceed GatewayFailureThresholdSeconds, or the window
	// is empty and nothing can ever be reported failed.
	//
	// In seconds, matching its sibling above rather than being friendlier to read
	// as days, so the two can be compared directly at startup — and so
	// mistakenly setting "7" instead of 604800 is caught there rather than
	// silently narrowing the window to seven seconds.
	GatewayFailureMaxAgeSeconds int

	// GatewayFailurePercentageThreshold is the share of failed gateways, as a
	// percentage of the whole fleet, at or above which the fleet is reported
	// unhealthy — the summary route answers with 503 rather than 200.
	//
	// A float, not an int, because a large fleet's SLO lives below one percent:
	// with whole numbers the strictest expressible threshold is 1%, which is
	// 4 dead gateways out of 400 before anything is reported wrong.
	GatewayFailurePercentageThreshold float64

	// TLS Configurations
	TLSConfig TLSConfig

	// PerAgentResourceLimits defines the operator-configured maximum values for agent resource configs
	PerAgentResourceLimits ResourceLimitsConfig

	// FileMountLimits bounds the inline content of agent file mounts
	FileMountLimits FileMountLimitsConfig

	// Audit configures the audit trail.
	Audit AuditConfig

	// Events configures the platform event bus and the delivery of events to
	// event destinations.
	Events EventsConfig

	// GatewayManifestCache configures where the gateway-reported policy manifest
	// cache lives. The default in-memory backend is process-local and therefore
	// inconsistent across replicas — set Backend to "redis" in HA deployments.
	GatewayManifestCache GatewayManifestCacheConfig

	// PolicyHub configures the public WSO2 policy hub the policy catalog reads.
	PolicyHub PolicyHubConfig

	// GatewayPublicVhostFallback hands a platform-hosted agent the gateway's
	// public vhost for its LLM proxy URL when the gateway registered no
	// in-cluster runtimeUrl. Off by default: on-premises gateways always
	// register one, and an in-cluster caller sent out through the public
	// ingress is usually blocked by its NetworkPolicy, so a missing runtimeUrl
	// fails closed. Deployments whose gateways register only a vhost (WSO2
	// Cloud) turn it on. GATEWAY_PUBLIC_VHOST_FALLBACK.
	GatewayPublicVhostFallback bool

	// EvalJobsUsePublicGatewayURL points scheduled evaluation jobs at the LLM
	// proxy's public gateway vhost instead of the gateway's in-cluster address.
	// Off by default: on-premises evaluation jobs run in the same cluster as the
	// gateway, and the public vhost may not be trusted there (self-signed TLS).
	// Deployments that run evaluation jobs in a separate workflow-plane cluster
	// (WSO2 Cloud) turn it on. EVAL_JOBS_USE_PUBLIC_GATEWAY_URL.
	EvalJobsUsePublicGatewayURL bool
}

// DeploymentTimeoutConfig sets how often the timeout sweeper runs and how long a DEPLOYING or UNDEPLOYING row may
// wait for the gateway's ack before it is FAILED with DEPLOYMENT_TIMEOUT.
type DeploymentTimeoutConfig struct {
	SweepIntervalSeconds int
	TimeoutSeconds       int
}

// ReconcileConfig sets the reconcile worker's intervals, the render claim's lease and the render attempt budget.
type ReconcileConfig struct {
	// RenderIntervalSeconds is how often due renders are claimed; a save also nudges the worker.
	RenderIntervalSeconds int
	// PlaceIntervalSeconds is how often the fleet-wide placement pass runs; mapping a gateway places at once.
	PlaceIntervalSeconds int
	// DriftIntervalSeconds is how often one replica checks deployed artifacts for drift.
	DriftIntervalSeconds int
	// RenderLeaseSeconds is how long a claimed render is held before another replica may claim it again.
	RenderLeaseSeconds int
	// RenderAttemptBudget is how many failed renders give up a deploy. Waiting for an input never counts.
	RenderAttemptBudget int
}

// PolicyHubConfig configures the public policy hub client.
type PolicyHubConfig struct {
	// BaseURL is the hub's policies endpoint. Empty disables the hub.
	BaseURL string
}

// GatewayManifestCacheConfig selects and configures the backend for the
// gateway-manifest cache (see services.GatewayManifestCacheBackend).
type GatewayManifestCacheConfig struct {
	// Backend is "memory" (default, single-replica only) or "redis" (required for
	// HA — a per-replica in-memory cache would leave replicas disagreeing on which
	// policies gateways report, since each only sees the manifest pushes routed to it).
	Backend string
	Redis   GatewayManifestCacheRedisConfig
}

// GatewayManifestCacheRedisConfig configures the Redis backend. Only read/validated
// when GatewayManifestCacheConfig.Backend == "redis".
type GatewayManifestCacheRedisConfig struct {
	Host       string
	Port       int
	Password   string `json:"-"`
	DB         int
	TLSEnabled bool
}

// Event bus modes.
const (
	// EventsModeNATS connects to a NATS server (EVENTS_NATS_URL), with
	// JetStream streams on disk.
	EventsModeNATS = "nats"
	// EventsModeEmbedded runs NATS inside the process with JetStream in
	// memory: no server to run, but queued events are lost on restart and it
	// supports one replica only. For quick-start installs.
	EventsModeEmbedded = "embedded"
	// EventsModeOff runs no event bus and publishes no events.
	EventsModeOff = "off"
)

// EventsConfig configures the platform event bus and the delivery of events
// to event destinations.
type EventsConfig struct {
	// Mode is nats, embedded or off. When unset it is nats if NATSURL is set,
	// off otherwise.
	Mode string
	// NATSURL is the NATS server for nats mode, e.g. nats://nats:4222.
	NATSURL string
	// NATSToken authenticates to the NATS server, when it requires a token.
	// The bus carries every org's events, so a shared server must not be
	// open to whoever can reach it.
	NATSToken string `json:"-"`
	// AllowPrivateDestinations lets destination URLs resolve to private,
	// loopback or link-local addresses, and allows plain http. Off by default
	// so an admin cannot point the service at internal infrastructure; enable
	// only for local development.
	AllowPrivateDestinations bool
	// DeliveryMaxAttempts is how many times a delivery is tried before it is
	// marked failed.
	DeliveryMaxAttempts int
	// DeliveryRetentionDays is how long the delivery log is kept.
	DeliveryRetentionDays int
}

// AuditConfig controls the audit trail.
//
// Records are written to stdout as structured JSON and collected by the
// platform's log pipeline. Retention and immutability are therefore properties
// of that pipeline, not of this service — see docs/audit-logging.md, which
// documents the retention the deployment must provide.
type AuditConfig struct {
	// Enabled turns audit recording on. Disabling it leaves the platform with
	// no record of who changed what, so it should only be off for local
	// development.
	Enabled bool

	// BufferSize bounds queued events. When the buffer is full, events are
	// dropped and counted rather than blocking the request that produced them:
	// a slow sink must not become an outage.
	BufferSize int

	// BatchSize is the maximum number of events written to the sink at once.
	BatchSize int

	// FlushIntervalMs bounds how long an event waits before being written, so a
	// quiet service still emits promptly.
	FlushIntervalMs int
}

type TLSConfig struct {
	// EnableTLS indicates whether TLS is enabled for the server
	EnableTLS bool
}

// SecretManagerConfig holds secret manager client configuration
type SecretManagerConfig struct {
	// Provider is the secret store provider name (e.g., "openchoreo")
	Provider string
	// TargetPlaneKind is the kind of the plane hosting secret data
	// (e.g. "ClusterDataPlane")
	TargetPlaneKind string
	// TargetPlaneName is the name of the plane hosting secret data
	TargetPlaneName string
	// RefreshInterval is how often SecretReference CRs should refresh from the
	// secret store (default: "1h")
	RefreshInterval string
	// AgentIdentityRefreshInterval is the fallback wait after rotating an
	// Agent ID credential when force-sync could not be confirmed (default: "10m").
	// It must cover the workload's secret-env ExternalSecret refresh interval.
	AgentIdentityRefreshInterval string
	// AgentIdentityForceSyncWait is how long to wait after forcing the workload's
	// secret-env ExternalSecret to re-sync on rotation, before rolling the pod
	// (default: "20s"). Used instead of AgentIdentityRefreshInterval whenever
	// the force-sync write succeeds.
	AgentIdentityForceSyncWait string
	// AgentIdentityForceSyncApplyTimeout bounds how long to wait, before the
	// AgentIdentityForceSyncWait above, for the new force-sync revision to show
	// up on the live ExternalSecret (default: "2m"). On timeout a warning is
	// logged and the pod is rolled after AgentIdentityRefreshInterval, not the
	// short force-sync wait, because the force-sync was not confirmed.
	AgentIdentityForceSyncApplyTimeout string
}

// OpenBaoConfig holds OpenBao KV store configuration.
// Only KV v2 secrets engine is supported.
type OpenBaoConfig struct {
	// URL is the OpenBao server URL (e.g., http://openbao.openbao.svc:8200)
	URL string
	// Token is the authentication token
	Token string `json:"-"`
	// Path is the KV secrets engine mount path (default: "secret")
	Path string
}

// OpenChoreoConfig holds OpenChoreo API configuration
type OpenChoreoConfig struct {
	// BaseURL is the OpenChoreo API base URL
	BaseURL string
	// DefaultNamespace is the OpenChoreo namespace (organization) all API
	// calls are scoped to. The deployment runs single-namespace.
	DefaultNamespace string
	// SystemLabelKeyPrefixes lists component label-key prefixes that are
	// reserved for internal use and never surfaced as user labels in agent
	// API responses.
	SystemLabelKeyPrefixes []string
	// ResourceLabels are stamped on every Component and ReleaseBinding Agent
	// Manager writes. Not read from the environment: a deployment injects them
	// through app.Options.ResourceLabels. Their keys are treated as system
	// labels, so they are never surfaced or replaced as user labels.
	ResourceLabels map[string]string
	// BuildWorkflowKind is the kind recorded on a new source-built agent's
	// Component workflow reference: "Workflow" (namespaced, resolves the
	// WorkflowPlane in the organization's own namespace) or "ClusterWorkflow".
	// Empty (the default) records no kind, which OpenChoreo and builds.go both
	// treat as ClusterWorkflow — the single cluster-wide workflow plane every
	// on-premises install uses. Existing agents keep the kind they were created
	// with.
	BuildWorkflowKind string
}

// GitHubConfig holds GitHub API configuration
type GitHubConfig struct {
	// Token is a GitHub Personal Access Token for API authentication (optional but recommended)
	// Without a token, rate limit is 60 requests/hour; with token, 5000 requests/hour
	Token string `json:"-"`
}

type IDPConfig struct {
	TokenURL     string
	ClientID     string
	ClientSecret string `json:"-"`
}

type KeyManagerConfigurations struct {
	Issuer   []string
	Audience []string
	JWKSUrl  string
}

type AgentWorkload struct {
	CORS CORSConfig
}

type CORSConfig struct {
	AllowOrigin      string
	AllowMethods     string
	AllowHeaders     string
	AllowCredentials bool
}

// OTELConfig holds all OpenTelemetry related configuration
type OTELConfig struct {
	// Instrumentation configuration
	SDKVolumeName string
	SDKMountPath  string

	// DefaultInstrumentationVersion is the AMP instrumentation version used for an
	// agent that has not selected one; it resolves to the pre-built
	// amp-python-instrumentation-provider:<version>-python<X.Y> init-container image.
	// Validated at app startup against the assembled instrumentation catalog.
	DefaultInstrumentationVersion string

	// InstrumentationExtensionPath is the on-disk YAML file holding
	// operator-supplied catalog extension entries; consumed by
	// instrumentation.Load. An empty value or missing file is treated as
	// no extension (baseline-only catalog).
	InstrumentationExtensionPath string

	// Tracing configuration
	IsTraceContentEnabled bool

	// OTLP Exporter configuration
	ExporterEndpoint string
}

type ObserverConfig struct {
	// URL is the observer service URL the agent-manager-service itself
	// uses (server-side, in-cluster) for monitor-run log fetches and trace
	// data queries.
	URL string
	// PublicURL is the externally reachable observer URL handed to
	// out-of-cluster clients (console, CLI) via the GET /api/v1/config endpoint.
	// It has NO fallback to URL: empty means "observer not configured" and
	// clients surface that loudly.
	PublicURL string
}

// GrowthAnalyticsConfig configures feature-usage telemetry export to Moesif.
// Two ways to authenticate:
//   - MoesifApplicationID set: events go to MoesifCollectorBaseURL (default
//     https://api.moesif.net) with the X-Moesif-Application-Id header. This is
//     how a deployment reports to its own Moesif account or proxy.
//   - MoesifApplicationID empty: events go to a collector proxy that accepts
//     the caller's own bearer JWT (the one already on the tracked request) and
//     injects the Application ID server-side, as WSO2 Cloud's proxy does.
type GrowthAnalyticsConfig struct {
	// Enabled is the operational on/off switch for telemetry export, held
	// separately from MoesifCollectorBaseURL so reporting can be turned off
	// in an environment without deleting the rest of the configuration. The
	// URL always resolves once deployed, so its presence cannot signal
	// intent — this does. Both must be set for anything to be exported.
	// Mirrors MOESIF_ENABLED on billing-service and platform-api-service.
	Enabled bool
	// ConsoleEnabled is a second, narrower switch covering only the console
	// action stream (POST /telemetry/console-actions → Moesif's Actions API),
	// held separately from Enabled because the two streams have wildly
	// different volumes: console actions include page views and are driven by
	// UI interaction, so they can arrive orders of magnitude more often than
	// the endpoint events Enabled governs. Turning the noisy stream off must
	// not also blind the feature-usage tracking that Track produces.
	//
	// It is an AND, not an override: console reporting needs Enabled,
	// ConsoleEnabled and MoesifCollectorBaseURL all set. MOESIF_ENABLED=false
	// still means "this deployment reports nothing to Moesif".
	ConsoleEnabled bool
	// MoesifCollectorBaseURL is where events are POSTed: a collector proxy
	// (e.g. "http://<collector-host>:<port>/<collector-path>", or
	// "http://localhost:18080/moesif-collector" through a port-forward) or
	// Moesif itself. When MoesifApplicationID is set and this is empty, the
	// loader defaults it to https://api.moesif.net. Empty after loading
	// disables telemetry export; middleware/growthanalytics no-ops.
	MoesifCollectorBaseURL string
	// MoesifCollectorHostHeader overrides the outgoing Host header sent to
	// the proxy. Required only for local dev through a port-forward, where
	// the gateway routes purely on Host and localhost doesn't match the
	// real virtual-host name. Leave empty when MoesifCollectorBaseURL's own
	// host is already the real vhost (i.e. reached directly in-cluster).
	MoesifCollectorHostHeader string
	// MoesifApplicationID is the Moesif Application ID (MOESIF_APPLICATION_ID).
	// When set, it replaces the caller's JWT as the credential on every send.
	// A secret: supply it from a secret store and never log it.
	MoesifApplicationID string
	// DeploymentModel is reported as every event's "deployment_model"
	// metadata field. Defaults to "on-prem"; the cloud deployment sets
	// AMP_DEPLOYMENT_MODEL=saas so its events are labelled accordingly.
	DeploymentModel string
	// Environment names the deployment environment (e.g. "development",
	// "production") this instance runs in, reported as every event's
	// "environment" metadata field. All environments report into one Moesif
	// application, so without this their usage is only separable by
	// string-parsing the host out of each event's request URI. Empty — the
	// local-dev default — omits the field rather than reporting a blank
	// environment, so local traffic does not create an empty bucket.
	Environment string
}

type POSTGRESQL struct {
	Host     string
	Port     int
	User     string
	DBName   string
	Password string `json:"-"`
	// SSLMode is the libpq/pgx "sslmode" connection parameter
	// (disable|allow|prefer|require|verify-ca|verify-full). Empty means the
	// parameter is omitted from the connection string, which leaves the driver
	// default ("prefer") — and any PGSSLMODE in the environment — in effect.
	SSLMode string
	// SSLRootCert is the libpq/pgx "sslrootcert" connection parameter: a path to
	// a PEM CA bundle, or the literal "system" to use the image trust store.
	// Empty omits the parameter, so verification falls back to the system pool.
	SSLRootCert string
	DbConfigs
}

type DbConfigs struct {
	// gorm configs
	SlowThresholdMilliseconds int64
	SkipDefaultTransaction    bool

	// go sql configs
	MaxIdleCount       *int64 // zero means defaultMaxIdleConns (2); negative means 0
	MaxOpenCount       *int64 // <= 0 means unlimited
	MaxLifetimeSeconds *int64 // maximum amount of time a connection may be reused
	MaxIdleTimeSeconds *int64
}

type DefaultChatAPIConfig struct {
	DefaultHTTPPort int32
	DefaultBasePath string
}

// JWTSigningConfig holds configuration for JWT token generation
type JWTSigningConfig struct {
	// PrivateKeyPath is the path to the RSA private key file (PEM format)
	PrivateKeyPath string
	// PublicKeysConfigPath is the path to the JSON file containing multiple public keys (required)
	PublicKeysConfigPath string
	// ActiveKeyID is the key ID (kid) to use for signing tokens
	ActiveKeyID string
	// DefaultExpiryDuration is the default token expiry duration (e.g., "8760h" for 1 year)
	DefaultExpiryDuration string
	// Issuer is the issuer claim for the JWT
	Issuer string
	// DefaultEnvironment is the default environment to use for token claims
	DefaultEnvironment string
}

// PublicKeyConfig represents a single public key configuration in the JSON file
type PublicKeyConfig struct {
	Kid           string `json:"kid"`
	Algorithm     string `json:"algorithm"`
	PublicKeyPath string `json:"publicKeyPath"`
	Description   string `json:"description,omitempty"`
	CreatedAt     string `json:"createdAt,omitempty"`
}

// PublicKeysConfig represents the structure of the public keys JSON configuration file
type PublicKeysConfig struct {
	Keys []PublicKeyConfig `json:"keys"`
}

// APIPlatformConfig holds API Platform client configuration
type APIPlatformConfig struct {
	BaseURL string // Base URL for API Platform
	Enable  bool
}

// InternalServerConfig holds configuration for the internal server
// This server hosts WebSocket connections and gateway internal APIs
type InternalServerConfig struct {
	Host       string // Server host (default: "")
	Port       int    // Server port (default: 9243)
	TLSEnabled bool   // Enable TLS (default: true). When false, serves plain HTTP.
	CertDir    string // Directory for TLS certificates (default: "./data/certs")
	// HTTP Server timeout configurations
	ReadTimeoutSeconds  int
	WriteTimeoutSeconds int
	IdleTimeoutSeconds  int
	MaxHeaderBytes      int
}

// BuildClientConfig controls the organization-scoped build token.
//
// When Enabled, every source build of an agent whose build workflow is listed in
// Workflows carries an access token for its organization. This service obtains it
// from the identity provider's organization token endpoint
// (<IDP_TOKEN_URL without /oauth2/token>/ou/<ouId>/oauth2/token) with its own
// client (IDP_CLIENT_ID / IDP_CLIENT_SECRET), stores it in the secret store and
// passes the run only the name of the SecretReference holding it, as the run's
// ampBuild parameter. The build's workload step hands the generated Workload,
// with that token, to this service's build publisher endpoint, which performs the
// OpenChoreo writes for that organization only. The build never holds a client
// secret and needs no OpenChoreo credential of its own.
//
// Off by default: the build workflows and their workload step must declare the
// ampBuild parameter before it is enabled. A namespaced Workflow that does not
// declare it is not given the parameter, and its build keeps its previous path. A
// ClusterWorkflow is not read: listing it in Workflows is taken to mean it
// declares ampBuild (and ampBuild.secretStore when SecretStore is set), so list
// only ClusterWorkflows that are installed that way. The identity provider must
// support the organization token endpoint, and KEY_MANAGER_AUDIENCE must admit
// IDP_CLIENT_ID, the audience of the tokens it issues.
type BuildClientConfig struct {
	// Enabled turns on build tokens and the build publisher endpoint
	// (AMP_BUILD_CLIENT_ENABLED). Requires IDP_TOKEN_URL (ending in /oauth2/token),
	// IDP_CLIENT_ID and IDP_CLIENT_SECRET.
	Enabled bool
	// Workflows names the build workflows (Workflow or ClusterWorkflow names)
	// whose runs receive a build token (AMP_BUILD_CLIENT_WORKFLOWS). Only list
	// workflows that wire parameters.ampBuild through to their workload step. A
	// listed ClusterWorkflow is given the token without its schema being read.
	Workflows []string
	// SecretStore names the ClusterSecretStore a build run reads its token through
	// (AMP_BUILD_CLIENT_SECRET_STORE), passed as parameters.ampBuild.secretStore.
	// Empty passes none, and the workflow reads the token through its workflow
	// plane's store. Set it where the token is stored somewhere that store cannot
	// read; a run then gets the token only if its workflow declares
	// ampBuild.secretStore.
	SecretStore string
	// Resource is the RFC 8707 resource indicator the build token is requested
	// for (AMP_BUILD_CLIENT_RESOURCE): the identifier of the resource server that
	// defines amp:agent:build, for an identity provider whose default resource
	// server does not (it drops a scope it does not define, so the token would
	// carry none and every build would fail). It becomes the token's audience, so
	// KEY_MANAGER_AUDIENCE must admit it, which startup checks. Empty requests none,
	// and the token's audience is IDP_CLIENT_ID.
	Resource string
}

// ShadowRunnerConfig controls the source code scan command of Shadow Agent
// Discovery, which a customer runs on their own machine for a GitHub or Azure
// DevOps connection. The command publishes its results to SERVER_PUBLIC_URL with
// an organization-scoped scan token this service obtains from the identity
// provider at IDP_TOKEN_URL (see OrgTokenEndpointEnabled) with a client of its
// own (AMP_SHADOW_RUNNER_CLIENT_ID and AMP_SHADOW_RUNNER_CLIENT_SECRET), never
// IDP_CLIENT_ID. While it is off, or without SERVER_PUBLIC_URL or that client,
// creating a scan command is refused (503); the rest of the service is
// unaffected.
type ShadowRunnerConfig struct {
	// Enabled turns on source code scan commands: issuing scan tokens and
	// accepting their results (AMP_SHADOW_RUNNER_ENABLED). Off by default.
	// Requires IDP_TOKEN_URL, AMP_SHADOW_RUNNER_CLIENT_ID,
	// AMP_SHADOW_RUNNER_CLIENT_SECRET and SERVER_PUBLIC_URL.
	Enabled bool
	// ClientID is the identity provider client the scan token is issued to
	// (AMP_SHADOW_RUNNER_CLIENT_ID). The token is shown to the customer for an
	// hour, so the client must hold amp:shadow-agent:publish and nothing else,
	// and no other service may trust it. It must not be IDP_CLIENT_ID, which
	// other services trust by client ID: scan commands stay off while it is,
	// and the scan publisher endpoint admits only this client's tokens. Empty
	// keeps scan commands off; there is no fallback to IDP_CLIENT_ID.
	ClientID string
	// ClientSecret is that client's secret (AMP_SHADOW_RUNNER_CLIENT_SECRET).
	ClientSecret string `json:"-"`
	// Image is the scan command's container image (AMP_SHADOW_RUNNER_IMAGE).
	// Unset, a published build gives ghcr.io/wso2/amp-agent-discovery-scanner tagged with
	// the runner's own pinned version; any other build gives empty, which keeps
	// scan commands off.
	Image string
	// AMPURL is the Agent Manager address the scan command publishes its
	// results to (AMP_SHADOW_RUNNER_AMP_URL). Empty uses SERVER_PUBLIC_URL. Set
	// it only where the command's container reaches this service at another
	// address, such as local development, where localhost inside the container
	// is not this machine (http://host.docker.internal:9000).
	AMPURL string
	// Resource is the RFC 8707 resource indicator the scan token is requested
	// for (AMP_SHADOW_RUNNER_RESOURCE): the identifier of the resource server
	// that defines amp:shadow-agent:publish, for an identity provider whose
	// default resource server does not (it drops a scope it does not define, so
	// the token would carry none and no scan command could be created). It
	// becomes the token's audience, so KEY_MANAGER_AUDIENCE must admit it, which
	// startup checks. Empty requests none, and the token's audience is
	// AMP_SHADOW_RUNNER_CLIENT_ID, which KEY_MANAGER_AUDIENCE must then admit
	// (scan commands stay off while it does not).
	Resource string
	// OrgTokenEndpointEnabled (AMP_SHADOW_RUNNER_ORG_TOKEN_ENDPOINT_ENABLED)
	// says where the scan token is requested. True (the default) requests it
	// from the organization token endpoint
	// <IDP_TOKEN_URL without /oauth2/token>/ou/<ouId>/oauth2/token, for
	// multi-org deployments such as WSO2 Cloud; the identity provider must serve
	// that route. False requests it from IDP_TOKEN_URL itself, where the token
	// names the scan client's own organization, so only that organization can be
	// issued scan tokens. Single-org on-prem installs set it to false. It applies
	// to the scan token only.
	OrgTokenEndpointEnabled bool
}

// ThunderConfig holds Thunder admin API configuration for provisioning OAuth apps
type ThunderConfig struct {
	// BaseURL is the Thunder API base URL (if empty, provisioner uses static defaults).
	// Must be Thunder's public/issuer URL. Unless UseDefaultResourceServer is true or
	// SystemResourceIdentifier overrides it, this also derives the System resource
	// server identifier (RFC 8707) admin API tokens are scoped to. It does NOT need
	// to be directly dialable from this process; see ResolveToHost below.
	BaseURL string
	// ClientID is the OAuth2 client ID of the system app (with Administrator role)
	ClientID string
	// ClientSecret is the OAuth2 client secret of the system app
	ClientSecret string `json:"-"`
	// ResolveToHost, if set, is the host:port this process actually dials for every
	// Thunder request, while requests still carry BaseURL's host as the HTTP Host
	// header and BaseURL still identifies the public Thunder instance. Set this when
	// BaseURL isn't directly dialable from here — e.g. agent-manager-service
	// running in-cluster while Thunder's public URL only resolves via the host
	// machine's own DNS/hosts setup (typically the in-cluster Thunder service's own
	// cluster-DNS address). Leave empty when BaseURL is already directly dialable.
	ResolveToHost string
	// UseDefaultResourceServer omits the RFC 8707 resource parameter from system-token
	// requests, allowing Thunder to resolve the deployment's configured default resource
	// server. This is intended for deployments such as WSO2 Cloud where the platform
	// Thunder does not register its own <issuer>/mcp System resource server.
	UseDefaultResourceServer bool
	// SystemResourceIdentifier overrides the System resource server identifier used for
	// administrative token requests. When empty and UseDefaultResourceServer is false,
	// the identifier defaults to <BaseURL>/mcp for backward compatibility.
	SystemResourceIdentifier string
}

// ResolvedSystemResourceIdentifier returns the RFC 8707 resource parameter for
// platform-Thunder administrative token requests. An empty result deliberately means
// "omit resource and let Thunder use its configured default resource server".
func (c ThunderConfig) ResolvedSystemResourceIdentifier() string {
	if c.UseDefaultResourceServer {
		return ""
	}
	if c.SystemResourceIdentifier != "" {
		return c.SystemResourceIdentifier
	}
	if c.BaseURL == "" {
		return ""
	}
	return strings.TrimRight(c.BaseURL, "/") + "/mcp"
}

// WebSocketConfig holds WebSocket-specific configuration
type WebSocketConfig struct {
	MaxConnections    int // Maximum number of concurrent WebSocket connections (default: 1000)
	ConnectionTimeout int // Connection timeout in seconds (default: 30)
	RateLimitPerMin   int // Rate limit per gateway per minute (default: 10)
}

// FileMountLimitsConfig holds the operator-configured size caps for agent file mounts.
// Sizes are in bytes of inline file content; secret-reference mounts carry no
// inline content and do not count.
type FileMountLimitsConfig struct {
	// MaxFileBytes is the largest inline content a single file mount may carry.
	MaxFileBytes int
	// MaxTotalBytes caps the combined inline content of all file mounts in one
	// request. The mounts render into a single ConfigMap/Secret, which Kubernetes
	// limits to 1 MiB including metadata, so this cannot usefully exceed that.
	MaxTotalBytes int
}

// ResourceLimitsConfig holds the operator-configured upper bounds for agent resource configs.
// All user-submitted values are validated against these limits and rejected with 400 if exceeded.
type ResourceLimitsConfig struct {
	// MaxReplicas is the maximum replica count (static and autoscaling maxReplicas)
	MaxReplicas int
	// MaxCPU is the maximum CPU value (Kubernetes quantity string) applied to both requests and limits
	MaxCPU string
	// MaxMemory is the maximum memory value (Kubernetes quantity string) applied to both requests and limits
	MaxMemory string
}
