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
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"k8s.io/apimachinery/pkg/api/resource"
)

var (
	config              *Config
	agentWorkloadConfig *AgentWorkload
)

func GetConfig() *Config {
	return config
}

// normalizeCommaSeparatedList trims each entry of a comma-separated config value
// and drops the empty ones, so "a, b" and "a,b" load as the same list.
//
// The agent workload CORS values are split on "," by the services that build the
// gateway policy config, and the gateway compiles each origin into an anchored
// matcher. An entry that keeps the space after the comma therefore matches
// nothing: the browser refuses the request and no error is reported anywhere.
func normalizeCommaSeparatedList(value string) string {
	entries := strings.Split(value, ",")
	trimmed := entries[:0]
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		trimmed = append(trimmed, entry)
	}
	return strings.Join(trimmed, ",")
}

func GetAgentWorkloadConfig() *AgentWorkload {
	return agentWorkloadConfig
}

func init() {
	loadEnvs()
}

func loadEnvs() {
	config = &Config{}
	agentWorkloadConfig = &AgentWorkload{}

	envFilePath := os.Getenv("ENV_FILE_PATH")
	if envFilePath != "" {
		err := godotenv.Load(envFilePath)
		if err != nil {
			panic(err)
		}
	}

	r := &configReader{}
	config.ServerHost = r.readOptionalString("SERVER_HOST", "")
	config.ServerPort = int(r.readOptionalInt64("SERVER_PORT", 8080))
	config.AuthHeader = r.readOptionalString("AUTH_HEADER", "Authorization")
	config.AutoMaxProcsEnabled = r.readOptionalBool("AUTO_MAX_PROCS_ENABLED", true)
	config.CORSAllowedOrigin = r.readOptionalString("CORS_ALLOWED_ORIGIN", "http://localhost:3000")

	agentWorkloadConfig.CORS = CORSConfig{
		AllowOrigin:      normalizeCommaSeparatedList(r.readOptionalString("AGENT_WORKLOAD_CORS_ALLOWED_ORIGIN", "*")),
		AllowMethods:     normalizeCommaSeparatedList(r.readOptionalString("AGENT_WORKLOAD_CORS_ALLOWED_METHODS", "GET,POST,PUT,DELETE,PATCH,OPTIONS")),
		AllowHeaders:     normalizeCommaSeparatedList(r.readOptionalString("AGENT_WORKLOAD_CORS_ALLOWED_HEADERS", "authorization,Content-Type,Origin,X-API-Key")),
		AllowCredentials: r.readOptionalBool("AGENT_WORKLOAD_CORS_ALLOW_CREDENTIALS", false),
	}

	// Logging configuration
	config.LogLevel = r.readOptionalString("LOG_LEVEL", "INFO")

	// read database configs
	config.POSTGRESQL = POSTGRESQL{
		Host:     r.readRequiredString("DB_HOST"),
		Port:     int(r.readOptionalInt64("DB_PORT", 5432)),
		User:     r.readRequiredString("DB_USER"),
		Password: r.readRequiredString("DB_PASSWORD"),
		DBName:   r.readRequiredString("DB_NAME"),
		// Left empty by default so the connection string stays byte-identical to
		// pre-DB_SSL_MODE builds: pgx applies its libpq-compatible "prefer"
		// default and still honours PGSSLMODE/PGSSLROOTCERT from the environment.
		SSLMode:     strings.TrimSpace(r.readOptionalString("DB_SSL_MODE", "")),
		SSLRootCert: strings.TrimSpace(r.readOptionalString("DB_SSL_ROOT_CERT", "")),
	}
	config.POSTGRESQL.DbConfigs = DbConfigs{
		// gorm configs
		SkipDefaultTransaction:    r.readOptionalBool("GORM_SKIP_DEFAULT_TRANSACTION", true),
		SlowThresholdMilliseconds: r.readOptionalInt64("GORM_SLOW_THRESHOLD_MILLISECONDS", 200),

		// sql.DB configs
		MaxIdleCount:       r.readNullableInt64("DB_MAX_IDLE_COUNT"),
		MaxOpenCount:       r.readNullableInt64("DB_MAX_OPEN_COUNT"),
		MaxIdleTimeSeconds: r.readNullableInt64("DB_MAX_IDLE_TIME_SECONDS"),
		MaxLifetimeSeconds: r.readNullableInt64("DB_MAX_LIFETIME_SECONDS"),
	}
	// HTTP Server timeout configurations
	config.ReadTimeoutSeconds = int(r.readOptionalInt64("HTTP_READ_TIMEOUT_SECONDS", 10))
	config.WriteTimeoutSeconds = int(r.readOptionalInt64("HTTP_WRITE_TIMEOUT_SECONDS", 90))
	config.IdleTimeoutSeconds = int(r.readOptionalInt64("HTTP_IDLE_TIMEOUT_SECONDS", 60))
	config.MaxHeaderBytes = int(r.readOptionalInt64("HTTP_MAX_HEADER_BYTES", 65536)) // 1024 * 64

	// Database operation timeout configuration
	config.DbOperationTimeoutSeconds = int(r.readOptionalInt64("DB_OPERATION_TIMEOUT_SECONDS", 10))
	config.HealthCheckTimeoutSeconds = int(r.readOptionalInt64("HEALTH_CHECK_TIMEOUT_SECONDS", 5))

	config.DefaultChatAPI = DefaultChatAPIConfig{
		DefaultHTTPPort: int32(r.readOptionalInt64("DEFAULT_CHAT_API_HTTP_PORT", 8000)),
		DefaultBasePath: r.readOptionalString("DEFAULT_CHAT_API_BASE_PATH", "/"),
	}

	// OpenTelemetry configuration
	// Use Version from ldflags or environment variable override
	config.PackageVersion = r.readOptionalString("AMP_VERSION", Version)

	config.OTEL = OTELConfig{
		SDKVolumeName: r.readOptionalString("OTEL_SDK_VOLUME_NAME", "otel-tracing-sdk-volume"),
		SDKMountPath:  r.readOptionalString("OTEL_SDK_MOUNT_PATH", "/otel-tracing-sdk"),

		DefaultInstrumentationVersion: r.readOptionalString("OTEL_DEFAULT_INSTRUMENTATION_VERSION", "0.5.1"),

		InstrumentationExtensionPath: r.readOptionalString("INSTRUMENTATION_EXTENSION_PATH", "/etc/amp/instrumentation-extension.yaml"),

		// Tracing configuration
		IsTraceContentEnabled: r.readOptionalBool("OTEL_TRACELOOP_TRACE_CONTENT", true),

		// OTLP Exporter configuration. Routed through kgateway by hostname
		// ("<env>-<org>.gateway.localhost") like agent trace exports, so the
		// endpoint stays independent of the gateway runtime's namespace.
		ExporterEndpoint: r.readOptionalString("OTEL_EXPORTER_OTLP_ENDPOINT", "http://default-default.gateway.localhost:19080/otel"),
	}

	config.IsLocalDevEnv = r.readOptionalBool("IS_LOCAL_DEV_ENV", false)

	// Observer service configuration. URL is used server-side (in-cluster) for
	// monitor-run log fetches. PublicURL is handed to out-of-cluster clients
	// (console, CLI) via GET /api/v1/config. It has NO internal-URL fallback:
	// empty means "observer not configured" and clients surface that loudly.
	publicURLDefault := ""
	if config.IsLocalDevEnv {
		publicURLDefault = "http://localhost:9098"
	}
	config.Observer = ObserverConfig{
		URL:       r.readOptionalString("AM_OBSERVER_URL", "http://localhost:9098"),
		PublicURL: r.readOptionalString("AM_OBSERVER_PUBLIC_URL", publicURLDefault),
	}

	config.InstrumentationURL = r.readOptionalString("INSTRUMENTATION_URL", "http://default-default.gateway.localhost:19080/otel")
	config.DefaultGatewayPort = int(r.readOptionalInt64("DEFAULT_GATEWAY_PORT", 19080))
	config.A2ACardFetchDialAddr = r.readOptionalString("A2A_CARD_FETCH_DIAL_ADDR", "")
	if addr := config.A2ACardFetchDialAddr; addr != "" {
		if host, port, err := net.SplitHostPort(addr); err != nil {
			r.errors = append(r.errors, fmt.Errorf("A2A_CARD_FETCH_DIAL_ADDR must be host:port: %w", err))
		} else if host == "" || port == "" {
			r.errors = append(r.errors, fmt.Errorf("A2A_CARD_FETCH_DIAL_ADDR must contain a non-empty host and port"))
		}
	}
	config.A2ACardTestUpstreamHosts = r.readOptionalStringList("A2A_CARD_TEST_UPSTREAM_HOSTS", "")
	if len(config.A2ACardTestUpstreamHosts) > 0 {
		slog.Warn(fmt.Sprintf(
			"A2A_CARD_TEST_UPSTREAM_HOSTS is set: A2A card URLs on %s skip the public-host check and may carry an "+
				"upstream credential over http. This is a test-only setting.",
			strings.Join(config.A2ACardTestUpstreamHosts, ", ")))
	}
	config.KeyManagerConfigurations = KeyManagerConfigurations{
		// Comma-separated list of allowed issuers and audiences
		Issuer:   r.readOptionalStringList("KEY_MANAGER_ISSUER", "Agent Management Platform Local"),
		Audience: r.readOptionalStringList("KEY_MANAGER_AUDIENCE", "localhost"),
		JWKSUrl:  r.readOptionalString("KEY_MANAGER_JWKS_URL", ""),
	}
	config.IsOnPremDeployment = r.readOptionalBool("IS_ON_PREM_DEPLOYMENT", true)
	config.ServerPublicURL = r.readOptionalString("SERVER_PUBLIC_URL", "")
	config.GrowthAnalytics = GrowthAnalyticsConfig{
		Enabled:                   r.readOptionalBool("MOESIF_ENABLED", false),
		ConsoleEnabled:            r.readOptionalBool("CONSOLE_ANALYTICS_ENABLED", false),
		MoesifCollectorBaseURL:    r.readOptionalString("MOESIF_COLLECTOR_BASE_URL", ""),
		MoesifCollectorHostHeader: r.readOptionalString("MOESIF_COLLECTOR_HOST_HEADER", ""),
		MoesifApplicationID:       strings.TrimSpace(r.readOptionalString("MOESIF_APPLICATION_ID", "")),
		DeploymentModel:           r.readOptionalString("AMP_DEPLOYMENT_MODEL", "on-prem"),
		Environment:               r.readOptionalString("AMP_ENVIRONMENT", ""),
	}
	config.ThunderHostBaseDomain = r.readOptionalString("IDP_HOST_BASE_DOMAIN", "amp.localhost")
	config.ThunderAskSecret = r.readOptionalString("THUNDER_ASK_SECRET", "")
	config.TrustedProxyHops = int(r.readOptionalInt64("TRUSTED_PROXY_HOPS", 1))
	config.OAuthAuthorizationServers = r.readOptionalStringList("OAUTH_AUTHORIZATION_SERVERS", "")
	config.OAuthScopesSupported = r.readOptionalStringList("OAUTH_SCOPES_SUPPORTED", "")

	// IDP OAuth2 client credentials for service-to-service auth
	config.IDP = IDPConfig{
		TokenURL:     r.readOptionalString("IDP_TOKEN_URL", "http://thunder.amp.localhost:8080/oauth2/token"),
		ClientID:     r.readOptionalString("IDP_CLIENT_ID", "amp-api-client"),
		ClientSecret: r.readOptionalString("IDP_CLIENT_SECRET", "amp-api-client-secret"),
	}

	// JWT Signing configuration for agent API tokens
	config.JWTSigning = JWTSigningConfig{
		PrivateKeyPath:        r.readOptionalString("JWT_SIGNING_PRIVATE_KEY_PATH", "keys/private.pem"),
		PublicKeysConfigPath:  r.readOptionalString("JWT_SIGNING_PUBLIC_KEYS_CONFIG", "keys/public-keys-config.json"),
		ActiveKeyID:           r.readOptionalString("JWT_SIGNING_ACTIVE_KEY_ID", "key-1"),
		DefaultExpiryDuration: r.readOptionalString("JWT_SIGNING_DEFAULT_EXPIRY", "2160h"), // 90 days default
		Issuer:                r.readOptionalString("JWT_SIGNING_ISSUER", "agent-manager-service"),
		DefaultEnvironment:    r.readOptionalString("JWT_SIGNING_DEFAULT_ENVIRONMENT", "default"),
	}

	// GitHub configuration for repository API access
	config.GitHub = GitHubConfig{
		Token: r.readOptionalString("GITHUB_TOKEN", ""),
	}

	config.GatewayPublicVhostFallback = r.readOptionalBool("GATEWAY_PUBLIC_VHOST_FALLBACK", false)
	config.EvalJobsUsePublicGatewayURL = r.readOptionalBool("EVAL_JOBS_USE_PUBLIC_GATEWAY_URL", false)

	config.PolicyHub = PolicyHubConfig{
		BaseURL: readPolicyHubBaseURL(),
	}

	// Gateway manifest cache backend. "memory" (default) is process-local and only
	// safe for a single replica; HA deployments must set this to "redis" so every
	// replica reads and writes the same per-gateway cached manifests.
	config.GatewayManifestCache = GatewayManifestCacheConfig{
		Backend: r.readOptionalString("GATEWAY_MANIFEST_CACHE_BACKEND", "memory"),
		Redis: GatewayManifestCacheRedisConfig{
			Host:       r.readOptionalString("GATEWAY_MANIFEST_CACHE_REDIS_HOST", ""),
			Port:       int(r.readOptionalInt64("GATEWAY_MANIFEST_CACHE_REDIS_PORT", 6379)),
			Password:   r.readOptionalString("GATEWAY_MANIFEST_CACHE_REDIS_PASSWORD", ""),
			DB:         int(r.readOptionalInt64("GATEWAY_MANIFEST_CACHE_REDIS_DB", 0)),
			TLSEnabled: r.readOptionalBool("GATEWAY_MANIFEST_CACHE_REDIS_TLS_ENABLED", false),
		},
	}
	config.OpenChoreo = OpenChoreoConfig{
		BaseURL:          r.readRequiredString("OPEN_CHOREO_BASE_URL"),
		DefaultNamespace: r.readOptionalString("OPEN_CHOREO_DEFAULT_NAMESPACE", "default"),
		SystemLabelKeyPrefixes: r.readOptionalStringList(
			"OPEN_CHOREO_SYSTEM_LABEL_KEY_PREFIXES", "openchoreo.dev/",
		),
		BuildWorkflowKind: strings.TrimSpace(r.readOptionalString("OPEN_CHOREO_BUILD_WORKFLOW_KIND", "")),
	}
	validateOpenChoreoBuildWorkflowKind(config, r)

	// Internal Server configuration (for WebSocket and gateway internal APIs)
	config.InternalServer = InternalServerConfig{
		Host:                r.readOptionalString("INTERNAL_SERVER_HOST", ""),
		Port:                int(r.readOptionalInt64("INTERNAL_SERVER_PORT", 9243)),
		TLSEnabled:          r.readOptionalBool("INTERNAL_SERVER_TLS_ENABLED", true),
		CertDir:             r.readOptionalString("INTERNAL_SERVER_CERT_DIR", "./data/certs"),
		ReadTimeoutSeconds:  int(r.readOptionalInt64("INTERNAL_SERVER_READ_TIMEOUT_SECONDS", 10)),
		WriteTimeoutSeconds: int(r.readOptionalInt64("INTERNAL_SERVER_WRITE_TIMEOUT_SECONDS", 90)),
		IdleTimeoutSeconds:  int(r.readOptionalInt64("INTERNAL_SERVER_IDLE_TIMEOUT_SECONDS", 60)),
		MaxHeaderBytes:      int(r.readOptionalInt64("INTERNAL_SERVER_MAX_HEADER_BYTES", 65536)),
	}

	// WebSocket configuration
	config.WebSocket = WebSocketConfig{
		MaxConnections:    int(r.readOptionalInt64("WEBSOCKET_MAX_CONNECTIONS", 1000)),
		ConnectionTimeout: int(r.readOptionalInt64("WEBSOCKET_CONNECTION_TIMEOUT", 30)),
		RateLimitPerMin:   int(r.readOptionalInt64("WEBSOCKET_RATE_LIMIT_PER_MIN", 10)),
	}

	config.SecretManager = SecretManagerConfig{
		Provider:                           r.readOptionalString("SECRET_MANAGER_PROVIDER", "openchoreo"),
		TargetPlaneKind:                    r.readOptionalString("SECRET_MANAGER_TARGET_PLANE_KIND", "ClusterDataPlane"),
		TargetPlaneName:                    r.readOptionalString("SECRET_MANAGER_TARGET_PLANE_NAME", "default"),
		RefreshInterval:                    r.readOptionalString("SECRET_MANAGER_REFRESH_INTERVAL", "1h"),
		AgentIdentityRefreshInterval:       r.readOptionalString("AGENT_IDENTITY_REFRESH_INTERVAL", "10m"),
		AgentIdentityForceSyncWait:         r.readOptionalString("AGENT_IDENTITY_FORCE_SYNC_WAIT", "20s"),
		AgentIdentityForceSyncApplyTimeout: r.readOptionalString("AGENT_IDENTITY_FORCE_SYNC_APPLY_TIMEOUT", "2m"),
	}

	// OpenBao KV store configuration (data plane - for deployment secrets)
	config.OpenBao = OpenBaoConfig{
		URL:   r.readOptionalString("OPENBAO_URL", "http://localhost:8200"),
		Token: r.readOptionalString("OPENBAO_TOKEN", ""),
		Path:  r.readOptionalString("OPENBAO_PATH", "secret"),
	}

	// Workflow plane OpenBao KV store configuration (for git secrets)
	config.WorkflowPlaneOpenBao = OpenBaoConfig{
		URL:   r.readOptionalString("WORKFLOW_PLANE_OPENBAO_URL", "http://localhost:8200"),
		Token: r.readOptionalString("WORKFLOW_PLANE_OPENBAO_TOKEN", ""),
	}

	// Thunder admin API configuration for provisioning per-org OAuth apps
	config.Thunder = ThunderConfig{
		BaseURL:                  r.readOptionalString("THUNDER_BASE_URL", ""),
		ClientID:                 r.readOptionalString("THUNDER_CLIENT_ID", ""),
		ClientSecret:             r.readOptionalString("THUNDER_CLIENT_SECRET", ""),
		ResolveToHost:            r.readOptionalString("THUNDER_RESOLVE_TO_HOST", ""),
		UseDefaultResourceServer: r.readOptionalBool("AMP_USE_THUNDER_DEFAULT_RESOURCE_SERVER", false),
		SystemResourceIdentifier: r.readOptionalString("AMP_THUNDER_SYSTEM_RESOURCE_IDENTIFIER", ""),
	}
	config.IdentityManagementMode = r.readOptionalString("IDENTITY_MANAGEMENT_MODE", "LEGACY_DIRECT")
	config.MCPAudienceValidationEnabled = r.readStrictOptionalBool("MCP_AUDIENCE_VALIDATION_ENABLED", false)
	validateIdentityManagementMode(config, r)
	if config.Thunder.BaseURL != "" && (config.Thunder.ClientID == "" || config.Thunder.ClientSecret == "") {
		r.errors = append(r.errors, fmt.Errorf("THUNDER_BASE_URL is set but THUNDER_CLIENT_ID and/or THUNDER_CLIENT_SECRET are missing"))
	}
	if config.Thunder.ResolveToHost != "" {
		if config.Thunder.BaseURL == "" {
			r.errors = append(r.errors, fmt.Errorf("THUNDER_RESOLVE_TO_HOST requires THUNDER_BASE_URL"))
		}
		if host, port, err := net.SplitHostPort(config.Thunder.ResolveToHost); err != nil {
			r.errors = append(r.errors, fmt.Errorf("THUNDER_RESOLVE_TO_HOST must be host:port: %w", err))
		} else if host == "" || port == "" {
			r.errors = append(r.errors, fmt.Errorf("THUNDER_RESOLVE_TO_HOST must contain a non-empty host and port"))
		}
	}
	validateThunderConfig(config, r)

	config.BuildClient = BuildClientConfig{
		Enabled: r.readOptionalBool("AMP_BUILD_CLIENT_ENABLED", false),
		Workflows: r.readOptionalStringList("AMP_BUILD_CLIENT_WORKFLOWS",
			"amp-docker,amp-ballerina-buildpack,amp-google-cloud-buildpacks"),
		SecretStore: strings.TrimSpace(r.readOptionalString("AMP_BUILD_CLIENT_SECRET_STORE", "")),
		Resource:    strings.TrimSpace(r.readOptionalString("AMP_BUILD_CLIENT_RESOURCE", "")),
	}
	validateBuildClientConfig(config, r)

	config.ShadowRunner = ShadowRunnerConfig{
		Enabled:      r.readOptionalBool("AMP_SHADOW_RUNNER_ENABLED", false),
		Image:        shadowRunnerImage(r.readOptionalString("AMP_SHADOW_RUNNER_IMAGE", ""), Version),
		AMPURL:       strings.TrimSpace(r.readOptionalString("AMP_SHADOW_RUNNER_AMP_URL", "")),
		Resource:     strings.TrimSpace(r.readOptionalString("AMP_SHADOW_RUNNER_RESOURCE", "")),
		ClientID:     strings.TrimSpace(r.readOptionalString("AMP_SHADOW_RUNNER_CLIENT_ID", "")),
		ClientSecret: r.readOptionalString("AMP_SHADOW_RUNNER_CLIENT_SECRET", ""),
		// See ShadowRunnerConfig.OrgTokenEndpointEnabled: true (the default) for
		// multi-org deployments whose identity provider serves
		// /ou/<ouId>/oauth2/token; single-org on-prem installs set false.
		OrgTokenEndpointEnabled: r.readOptionalBool("AMP_SHADOW_RUNNER_ORG_TOKEN_ENDPOINT_ENABLED", true),
	}
	config.ShadowAgentsEnabled = r.readOptionalBool("SHADOW_AGENTS_ENABLED", false)
	// The scan command settings matter only while the features are on, so a
	// value meant for them cannot stop a deployment that has them off.
	if config.ShadowAgentsEnabled {
		validateShadowRunnerConfig(config, r)
	}
	config.ShadowAgentsAllowPrivateEndpoints = r.readOptionalBool("SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS", false)
	config.ShadowAgentsMaxConcurrentUploads = int(r.readOptionalInt64("SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS", 2))
	config.ShadowAgentsInventoryUploadsPerHour = int(r.readOptionalInt64("SHADOW_AGENTS_INVENTORY_UPLOADS_PER_HOUR", 10))
	config.ShadowAgentsResultUploadsPerHour = int(r.readOptionalInt64("SHADOW_AGENTS_RESULT_UPLOADS_PER_HOUR", 30))
	config.ShadowAgentsScansPerHour = int(r.readOptionalInt64("SHADOW_AGENTS_SCANS_PER_HOUR", 10))
	config.ShadowAgentsScansKeptPerSource = int(r.readOptionalInt64("SHADOW_AGENTS_SCANS_KEPT_PER_SOURCE", 50))
	config.ShadowAgentsMaxStoredAgents = int(r.readOptionalInt64("SHADOW_AGENTS_MAX_STORED_AGENTS", 50000))
	config.AgentDiscoveryAIPlatformScanSlots = readShadowCount(r, config.ShadowAgentsEnabled,
		"AGENT_DISCOVERY_AI_PLATFORM_SCAN_SLOTS", 4)
	config.AgentDiscoveryAIPlatformScanSourcesPerOrg = readShadowCount(r, config.ShadowAgentsEnabled,
		"AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG", 2)
	config.AgentDiscoveryAIPlatformScanSourcesPerOrgBusy = readShadowCount(r, config.ShadowAgentsEnabled,
		"AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG_BUSY", 1)
	config.AgentDiscoveryAIPlatformAPICallTimeout = readShadowDuration(r, config.ShadowAgentsEnabled,
		"AGENT_DISCOVERY_AI_PLATFORM_API_CALL_TIMEOUT", 30*time.Second)
	config.AgentDiscoveryAIPlatformSourceTimeLimit = readShadowDuration(r, config.ShadowAgentsEnabled,
		"AGENT_DISCOVERY_AI_PLATFORM_SOURCE_TIME_LIMIT", 10*time.Minute)
	config.AgentDiscoveryAIPlatformGoogleSourceTimeLimit = readShadowDuration(r, config.ShadowAgentsEnabled,
		"AGENT_DISCOVERY_AI_PLATFORM_GOOGLE_SOURCE_TIME_LIMIT", 15*time.Minute)
	config.AgentDiscoveryAIPlatformBedrockSourceTimeLimit = readShadowDuration(r, config.ShadowAgentsEnabled,
		"AGENT_DISCOVERY_AI_PLATFORM_BEDROCK_SOURCE_TIME_LIMIT", 20*time.Minute)
	config.AgentDiscoveryAIPlatformScanTimeLimit = readShadowDuration(r, config.ShadowAgentsEnabled,
		"AGENT_DISCOVERY_AI_PLATFORM_SCAN_TIME_LIMIT", 60*time.Minute)
	if config.ShadowAgentsEnabled {
		validateShadowAgentsMaxConcurrentUploads(config, r)
		validateShadowAgentsUploadLimits(config, r)
		validateShadowAgentsScanLimits(config, r)
	}

	config.TLSConfig = TLSConfig{
		EnableTLS: r.readOptionalBool("TLS_ENABLED", false),
	}

	config.RootOUHandle = r.readOptionalString("ROOT_OU_HANDLE", "admin")

	// Cross-organization platform routes. Deliberately no default: an unset
	// PLATFORM_ADMIN_OU_ID leaves the routes registered but refusing every
	// caller, which is the safe end of the failure mode. Warned about rather
	// than fatal so open-source and local-dev deployments — which have no
	// platform-admin org at all — still start.
	config.PlatformAdminOUID = strings.TrimSpace(r.readOptionalString("PLATFORM_ADMIN_OU_ID", ""))
	if config.PlatformAdminOUID == "" {
		slog.Warn("PLATFORM_ADMIN_OU_ID is not set; cross-organization platform routes will deny every request")
	}
	config.DeploymentTimeout = DeploymentTimeoutConfig{
		SweepIntervalSeconds: int(r.readOptionalInt64("DEPLOYMENT_TIMEOUT_SWEEP_INTERVAL_SECONDS", 60)),
		TimeoutSeconds:       int(r.readOptionalInt64("DEPLOYMENT_TIMEOUT_SECONDS", 300)),
	}
	validateDeploymentTimeoutConfig(config, r)
	config.Reconcile = ReconcileConfig{
		RenderIntervalSeconds: int(r.readOptionalInt64("RECONCILE_RENDER_INTERVAL_SECONDS", 5)),
		PlaceIntervalSeconds:  int(r.readOptionalInt64("RECONCILE_PLACE_INTERVAL_SECONDS", 600)),
		DriftIntervalSeconds:  int(r.readOptionalInt64("RECONCILE_DRIFT_INTERVAL_SECONDS", 300)),
		RenderLeaseSeconds:    int(r.readOptionalInt64("RECONCILE_RENDER_LEASE_SECONDS", 120)),
		RenderAttemptBudget:   int(r.readOptionalInt64("RECONCILE_RENDER_ATTEMPT_BUDGET", 30)),
	}
	validateReconcileConfig(config, r)
	config.GatewayFailureThresholdSeconds = int(r.readOptionalInt64("GATEWAY_FAILURE_THRESHOLD_SECONDS", 300))
	if config.GatewayFailureThresholdSeconds <= 0 {
		r.errors = append(r.errors, fmt.Errorf(
			"GATEWAY_FAILURE_THRESHOLD_SECONDS must be greater than 0, got %d", config.GatewayFailureThresholdSeconds))
	}
	// 604800 = 7 days. Checked against the staleness threshold rather than only
	// on its own: co-dependent values are validated together, and an upper bound
	// at or below the lower one leaves an empty window that reports every fleet
	// healthy — a failure mode with no symptom.
	config.GatewayFailureMaxAgeSeconds = int(r.readOptionalInt64("GATEWAY_FAILURE_MAX_AGE_SECONDS", 604800))
	if config.GatewayFailureMaxAgeSeconds <= config.GatewayFailureThresholdSeconds {
		r.errors = append(r.errors, fmt.Errorf(
			"GATEWAY_FAILURE_MAX_AGE_SECONDS (%d) must be greater than GATEWAY_FAILURE_THRESHOLD_SECONDS (%d), "+
				"or no gateway can ever be reported as failed",
			config.GatewayFailureMaxAgeSeconds, config.GatewayFailureThresholdSeconds))
	}
	// Both ends are rejected rather than clamped, because either would make the
	// health verdict a constant: at 0 an empty fleet already reports unhealthy,
	// and above 100 no fleet ever can.
	//
	// NaN is checked explicitly because it slips through a range test: every
	// comparison against NaN is false, so `<= 0` and `> 100` both say "in
	// range". ParseFloat accepts the literal "NaN", and the verdict downstream
	// is `percentage < threshold`, also false — so an operator typo would boot
	// a service that reports the fleet unhealthy on every single request.
	// +Inf/-Inf need no special case; the range test already catches them.
	config.GatewayFailurePercentageThreshold = r.readOptionalFloat64("GATEWAY_FAILURE_PERCENTAGE_THRESHOLD", 10)
	if math.IsNaN(config.GatewayFailurePercentageThreshold) ||
		config.GatewayFailurePercentageThreshold <= 0 ||
		config.GatewayFailurePercentageThreshold > 100 {
		r.errors = append(r.errors, fmt.Errorf(
			"GATEWAY_FAILURE_PERCENTAGE_THRESHOLD must be greater than 0 and at most 100, got %v",
			config.GatewayFailurePercentageThreshold))
	}

	// Audit defaults to on. A deployment that wants no audit trail has to say
	// so explicitly, rather than acquiring one by omission.
	config.Audit = AuditConfig{
		Enabled:         r.readOptionalBool("AUDIT_ENABLED", true),
		BufferSize:      int(r.readOptionalInt64("AUDIT_BUFFER_SIZE", 4096)),
		BatchSize:       int(r.readOptionalInt64("AUDIT_BATCH_SIZE", 200)),
		FlushIntervalMs: int(r.readOptionalInt64("AUDIT_FLUSH_INTERVAL_MS", 1000)),
	}
	r.errors = append(r.errors, validateAuditConfig(config.Audit)...)

	// Events default to off, so an install without a bus behaves as before.
	config.Events = EventsConfig{
		Mode:                     r.readOptionalString("EVENTS_MODE", ""),
		NATSURL:                  r.readOptionalString("EVENTS_NATS_URL", ""),
		NATSToken:                r.readOptionalString("EVENTS_NATS_TOKEN", ""),
		AllowPrivateDestinations: r.readOptionalBool("EVENTS_ALLOW_PRIVATE_DESTINATIONS", false),
		DeliveryMaxAttempts:      int(r.readOptionalInt64("EVENTS_DELIVERY_MAX_ATTEMPTS", 6)),
		DeliveryRetentionDays:    int(r.readOptionalInt64("EVENTS_DELIVERY_RETENTION_DAYS", 14)),
	}
	if config.Events.Mode == "" {
		config.Events.Mode = EventsModeOff
		if config.Events.NATSURL != "" {
			config.Events.Mode = EventsModeNATS
		}
	}
	r.errors = append(r.errors, validateEventsConfig(config.Events)...)

	// Resource limits for agent resource configurations (operator-controlled ceilings)
	config.PerAgentResourceLimits = ResourceLimitsConfig{
		MaxReplicas: int(r.readOptionalInt64("RESOURCE_MAX_REPLICAS", 10)),
		MaxCPU:      r.readOptionalString("RESOURCE_MAX_CPU", "500m"),
		MaxMemory:   r.readOptionalString("RESOURCE_MAX_MEMORY", "1Gi"),
	}

	// File mount size caps. The defaults are 1 MB (decimal) rather than 1 MiB so
	// a mount at the per-file cap still leaves room for the ConfigMap/Secret's
	// own metadata under Kubernetes' 1 MiB object limit.
	config.FileMountLimits = FileMountLimitsConfig{
		MaxFileBytes:  int(r.readOptionalInt64("FILE_MOUNT_MAX_FILE_BYTES", 1000000)),
		MaxTotalBytes: int(r.readOptionalInt64("FILE_MOUNT_MAX_TOTAL_BYTES", 1000000)),
	}

	// Encryption key for secrets at rest (hex-encoded 32-byte AES-256 key)
	// Encryption key for secrets at rest (hex-encoded 32-byte AES-256 key).
	// Validated at runtime in wiring.ProvideEncryptionKey() so that
	// non-server commands (e.g. --migrate) can run without the key.
	config.EncryptionKey = r.readOptionalString("ENCRYPTION_KEY", "")

	// Validate HTTP server configurations
	validateHTTPServerConfigs(config, r)

	// Validate Internal server configurations
	validateInternalServerConfigs(config, r)

	validateOAuthAuthorizationServers(config, r)
	validateServerPublicURL(config, r)
	if config.ShadowAgentsEnabled {
		validateShadowRunnerAMPURL(config, r)
	}
	validateInstrumentationURL(config, r)
	validateObserverURLs(config, r)
	validatePolicyHubBaseURL(config, r)
	validateGrowthAnalyticsConfig(config)
	validateResourceLimitsConfig(config, r)
	validateFileMountLimitsConfig(config, r)
	validatePostgresTLSConfig(config, r)
	validateSecretManagerConfig(config, r)
	validateAgentWorkloadCORSConfig(agentWorkloadConfig, r)
	validateGatewayManifestCacheConfig(config, r)

	r.logAndExitIfErrorsFound()

	slog.Info("configReader: configs loaded")
}

func validateIdentityManagementMode(cfg *Config, r *configReader) {
	switch cfg.IdentityManagementMode {
	case "LEGACY_DIRECT", "CP_MANAGED":
	default:
		r.errors = append(r.errors, fmt.Errorf("IDENTITY_MANAGEMENT_MODE must be LEGACY_DIRECT or CP_MANAGED"))
	}
}

// validPostgresSSLModes is the set of libpq sslmode values pgx accepts. Kept as
// an explicit allowlist so a typo fails config load with a clear message instead
// of surfacing as an opaque driver parse error at first connect.
var validPostgresSSLModes = map[string]struct{}{
	"disable":     {},
	"allow":       {},
	"prefer":      {},
	"require":     {},
	"verify-ca":   {},
	"verify-full": {},
}

// validateSecretManagerConfig fails config load on a malformed or nonpositive
// AGENT_IDENTITY_REFRESH_INTERVAL, instead of silently falling back to
// agentIdentityInjectionService's own default at first use (see
// secretSyncWaitDuration's doc comment).
func validateSecretManagerConfig(cfg *Config, r *configReader) {
	validatePositiveDuration(r, "AGENT_IDENTITY_REFRESH_INTERVAL", cfg.SecretManager.AgentIdentityRefreshInterval)
	validatePositiveDuration(r, "AGENT_IDENTITY_FORCE_SYNC_WAIT", cfg.SecretManager.AgentIdentityForceSyncWait)
	validatePositiveDuration(r, "AGENT_IDENTITY_FORCE_SYNC_APPLY_TIMEOUT", cfg.SecretManager.AgentIdentityForceSyncApplyTimeout)
}

func validatePositiveDuration(r *configReader, name, value string) {
	d, err := time.ParseDuration(value)
	switch {
	case err != nil:
		r.errors = append(r.errors, fmt.Errorf("%s %q is not a valid duration: %w", name, value, err))
	case d <= 0:
		r.errors = append(r.errors, fmt.Errorf("%s must be a positive duration, got %q", name, value))
	}
}

type positiveField struct {
	name  string
	value int
}

func requirePositive(r *configReader, fields ...positiveField) {
	for _, field := range fields {
		if field.value <= 0 {
			r.errors = append(r.errors, fmt.Errorf("%s must be greater than 0, got %d", field.name, field.value))
		}
	}
}

func validateDeploymentTimeoutConfig(cfg *Config, r *configReader) {
	requirePositive(r,
		positiveField{"DEPLOYMENT_TIMEOUT_SWEEP_INTERVAL_SECONDS", cfg.DeploymentTimeout.SweepIntervalSeconds},
		positiveField{"DEPLOYMENT_TIMEOUT_SECONDS", cfg.DeploymentTimeout.TimeoutSeconds},
	)
}

func validateReconcileConfig(cfg *Config, r *configReader) {
	requirePositive(r,
		positiveField{"RECONCILE_RENDER_INTERVAL_SECONDS", cfg.Reconcile.RenderIntervalSeconds},
		positiveField{"RECONCILE_PLACE_INTERVAL_SECONDS", cfg.Reconcile.PlaceIntervalSeconds},
		positiveField{"RECONCILE_DRIFT_INTERVAL_SECONDS", cfg.Reconcile.DriftIntervalSeconds},
		positiveField{"RECONCILE_RENDER_LEASE_SECONDS", cfg.Reconcile.RenderLeaseSeconds},
		positiveField{"RECONCILE_RENDER_ATTEMPT_BUDGET", cfg.Reconcile.RenderAttemptBudget},
	)
}

// validGatewayManifestCacheBackends is the set of backends services.ProvideGatewayManifestCacheBackend
// (wiring) knows how to construct. Kept as an explicit allowlist so a typo fails config
// load with a clear message instead of silently falling back to "memory" in an HA
// deployment that meant to opt into "redis".
var validGatewayManifestCacheBackends = map[string]bool{
	"memory": true,
	"redis":  true,
}

func validateGatewayManifestCacheConfig(cfg *Config, r *configReader) {
	backend := strings.TrimSpace(cfg.GatewayManifestCache.Backend)
	if !validGatewayManifestCacheBackends[backend] {
		r.errors = append(r.errors, fmt.Errorf(
			"GATEWAY_MANIFEST_CACHE_BACKEND %q is not valid (must be \"memory\" or \"redis\")", cfg.GatewayManifestCache.Backend,
		))
		return
	}
	if backend != "redis" {
		return
	}
	// Only the host is mandatory: port/DB/TLS all have workable zero-value defaults,
	// and an empty password is a legitimate (if unusual) Redis deployment.
	if strings.TrimSpace(cfg.GatewayManifestCache.Redis.Host) == "" {
		r.errors = append(r.errors, fmt.Errorf(
			"GATEWAY_MANIFEST_CACHE_REDIS_HOST is required when GATEWAY_MANIFEST_CACHE_BACKEND=redis",
		))
	}
}

func validatePostgresTLSConfig(cfg *Config, r *configReader) {
	// loadEnvs already trims, so in the real flow this value is exactly what
	// makeConnString puts in the DSN. Trimmed again here so the check holds for
	// callers that build a Config directly rather than from the environment.
	mode := strings.TrimSpace(cfg.POSTGRESQL.SSLMode)
	if mode == "" {
		return
	}
	if _, ok := validPostgresSSLModes[mode]; !ok {
		r.errors = append(r.errors, fmt.Errorf(
			"DB_SSL_MODE %q is not a valid PostgreSQL sslmode (disable, allow, prefer, require, verify-ca, verify-full)", mode,
		))
	}
}

func validateHTTPServerConfigs(cfg *Config, r *configReader) {
	if cfg.ServerPort < 1 || cfg.ServerPort > 65535 {
		r.errors = append(r.errors, fmt.Errorf("SERVER_PORT must be between 1 and 65535, got %d", cfg.ServerPort))
	}
	if cfg.ReadTimeoutSeconds <= 0 {
		r.errors = append(r.errors, fmt.Errorf("HTTP_READ_TIMEOUT_SECONDS must be greater than 0, got %d", cfg.ReadTimeoutSeconds))
	}
	if cfg.WriteTimeoutSeconds <= 0 {
		r.errors = append(r.errors, fmt.Errorf("HTTP_WRITE_TIMEOUT_SECONDS must be greater than 0, got %d", cfg.WriteTimeoutSeconds))
	}
	if cfg.ReadTimeoutSeconds >= cfg.WriteTimeoutSeconds {
		r.errors = append(r.errors, fmt.Errorf("HTTP_READ_TIMEOUT_SECONDS (%d) must be < HTTP_WRITE_TIMEOUT_SECONDS (%d)",
			cfg.ReadTimeoutSeconds, cfg.WriteTimeoutSeconds))
	}
	if cfg.IdleTimeoutSeconds <= 0 {
		r.errors = append(r.errors, fmt.Errorf("HTTP_IDLE_TIMEOUT_SECONDS must be greater than 0, got %d", cfg.IdleTimeoutSeconds))
	}
	if cfg.MaxHeaderBytes < 1024 || cfg.MaxHeaderBytes > 1048576 { // 1KB to 1MB
		r.errors = append(r.errors, fmt.Errorf("HTTP_MAX_HEADER_BYTES must be between 1024 and 1048576, got %d", cfg.MaxHeaderBytes))
	}
}

func validateOAuthAuthorizationServers(cfg *Config, r *configReader) {
	for _, raw := range cfg.OAuthAuthorizationServers {
		u, err := url.Parse(raw)
		if err != nil {
			r.errors = append(r.errors, fmt.Errorf("OAUTH_AUTHORIZATION_SERVERS entry %q is not a valid URL: %w", raw, err))
			continue
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			r.errors = append(r.errors, fmt.Errorf("OAUTH_AUTHORIZATION_SERVERS entry %q must use http or https scheme", raw))
		}
		if u.Host == "" {
			r.errors = append(r.errors, fmt.Errorf("OAUTH_AUTHORIZATION_SERVERS entry %q must have a non-empty host", raw))
		}
	}
}

func validateThunderConfig(cfg *Config, r *configReader) {
	thunder := cfg.Thunder
	if thunder.UseDefaultResourceServer && thunder.SystemResourceIdentifier != "" {
		r.errors = append(r.errors, fmt.Errorf(
			"AMP_USE_THUNDER_DEFAULT_RESOURCE_SERVER cannot be true when AMP_THUNDER_SYSTEM_RESOURCE_IDENTIFIER is set",
		))
	}
	if (thunder.UseDefaultResourceServer || thunder.SystemResourceIdentifier != "") && thunder.BaseURL == "" {
		r.errors = append(r.errors, fmt.Errorf(
			"AMP_USE_THUNDER_DEFAULT_RESOURCE_SERVER and AMP_THUNDER_SYSTEM_RESOURCE_IDENTIFIER require THUNDER_BASE_URL",
		))
	}
	if thunder.SystemResourceIdentifier == "" {
		return
	}
	u, err := url.Parse(thunder.SystemResourceIdentifier)
	if err != nil || !u.IsAbs() {
		r.errors = append(r.errors, fmt.Errorf(
			"AMP_THUNDER_SYSTEM_RESOURCE_IDENTIFIER %q must be an absolute URI", thunder.SystemResourceIdentifier,
		))
		return
	}
	if u.Fragment != "" {
		r.errors = append(r.errors, fmt.Errorf(
			"AMP_THUNDER_SYSTEM_RESOURCE_IDENTIFIER %q must not contain a fragment", thunder.SystemResourceIdentifier,
		))
	}
	if (u.Scheme == "http" || u.Scheme == "https") && u.Host == "" {
		r.errors = append(r.errors, fmt.Errorf(
			"AMP_THUNDER_SYSTEM_RESOURCE_IDENTIFIER %q must have a non-empty host", thunder.SystemResourceIdentifier,
		))
	}
}

// validateBuildClientConfig checks the build-token settings together. A build
// token is minted with this service's own identity provider client on the
// organization token endpoint derived from IDP_TOKEN_URL, so enabling it without
// that client, or with a token URL the endpoint cannot be derived from, would make
// every build that takes the token fail rather than the service fail at startup;
// and an empty workflow list would leave the flag on with nothing it could ever
// apply to.
func validateBuildClientConfig(cfg *Config, r *configReader) {
	if !cfg.BuildClient.Enabled {
		return
	}
	if _, err := OrganizationTokenURL(cfg.IDP.TokenURL, "ou"); err != nil {
		r.errors = append(r.errors, fmt.Errorf("AMP_BUILD_CLIENT_ENABLED requires a usable IDP_TOKEN_URL: %w", err))
	}
	if strings.TrimSpace(cfg.IDP.ClientID) == "" || cfg.IDP.ClientSecret == "" {
		r.errors = append(r.errors, fmt.Errorf("AMP_BUILD_CLIENT_ENABLED requires IDP_CLIENT_ID and IDP_CLIENT_SECRET"))
	}
	if len(cfg.BuildClient.Workflows) == 0 {
		r.errors = append(r.errors, fmt.Errorf("AMP_BUILD_CLIENT_ENABLED requires at least one AMP_BUILD_CLIENT_WORKFLOWS entry"))
	}
	if store := cfg.BuildClient.SecretStore; store != "" && !secretStoreNamePattern.MatchString(store) {
		r.errors = append(r.errors, fmt.Errorf("AMP_BUILD_CLIENT_SECRET_STORE %q is not a valid ClusterSecretStore name", store))
	}
	// RFC 8707: a resource indicator is an absolute URI without a fragment. It
	// becomes every build token's audience, so KEY_MANAGER_AUDIENCE must admit it,
	// or every publish would be refused with 401 and nothing would say why until a
	// build ran.
	if res := cfg.BuildClient.Resource; res != "" {
		if parsed, err := url.Parse(res); err != nil || parsed.Scheme == "" || !resourceIndicatorPattern.MatchString(res) {
			r.errors = append(r.errors, fmt.Errorf("AMP_BUILD_CLIENT_RESOURCE %q must be an absolute URI without a fragment", res))
		} else if !audienceAdmits(cfg.KeyManagerConfigurations.Audience, res) {
			r.errors = append(r.errors, fmt.Errorf("AMP_BUILD_CLIENT_RESOURCE %q must also be admitted by KEY_MANAGER_AUDIENCE: it is the build tokens' audience", res))
		}
	}
}

// shadowRunnerRepository is where agent_discovery_scanner_image_release.yaml publishes the
// runner image, always on the public registry.
const shadowRunnerRepository = "ghcr.io/wso2/amp-agent-discovery-scanner"

// shadowRunnerVersion is the runner's own version, "agent-discovery-scanner".version in
// .github/release-config.json, which the Helm chart pins too. While the next
// runner is released, release-config.json names it first and this keeps the
// published version until its digest is known (a test checks this is never
// newer). It is not this service's version: the runner is released on
// its own, so every Agent Manager release can use the same image.
const shadowRunnerVersion = "0.1.1"

// shadowRunnerDigest is the digest shadowRunnerVersion was published with,
// which the Helm chart pins too. The command names the image by tag and
// digest, so a tag pushed again later is never run. Bump it with
// shadowRunnerVersion.
const shadowRunnerDigest = "sha256:c72f6734ac5d23d76b1d950f57f93f8e7c5251009e9e95e276c38e2b0edeb7ae"

// publishedVersionPattern matches the versions the workflows push images
// under: a release (v1.1.0, v1.1.0-rc1), a nightly (0.0.0-dev-20261201), a
// nightly dry run (0.0.0-dryrun-20261201-<run id>) and a dev build
// (0.0.0-snapshot-20261201-<sha>).
var publishedVersionPattern = regexp.MustCompile(
	`^(v\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?|0\.0\.0-(dev|snapshot|dryrun)-[0-9A-Za-z-]+)$`)

// shadowRunnerImage trims AMP_SHADOW_RUNNER_IMAGE. A value without a digest is
// accepted (validateShadowRunnerConfig warns about it). When nothing is left, a
// published build (version is config.Version) gives the runner version and
// digest this code pins, or empty for any other build, such as a source build ("dev"),
// whose runner may differ from any published one: scan commands then stay off
// until AMP_SHADOW_RUNNER_IMAGE is set.
func shadowRunnerImage(v, version string) string {
	if v = strings.TrimSpace(v); v != "" {
		return v
	}
	if publishedVersionPattern.MatchString(version) {
		return shadowRunnerRepository + ":" + shadowRunnerVersion + "@" + shadowRunnerDigest
	}
	return ""
}

// digestPinnedImagePattern matches an image reference that ends in a sha256
// digest, such as repo:tag@sha256:<64 hex>.
var digestPinnedImagePattern = regexp.MustCompile(`@sha256:[a-f0-9]{64}$`)

// imagePinnedByDigest tells whether an image reference names its image by a
// sha256 digest, so a tag pushed again later cannot change what runs.
func imagePinnedByDigest(image string) bool {
	return digestPinnedImagePattern.MatchString(image)
}

// validateShadowRunnerConfig checks the scan token's resource indicator the
// way validateBuildClientConfig checks the build token's: it becomes every scan
// token's audience, so a value KEY_MANAGER_AUDIENCE does not admit would make
// every publish of a scan command fail with 401. While source code scans are
// on, it also warns about a scan client that cannot be used (see
// ShadowRunnerClientConflicts); scan commands then stay off, and the service
// starts.
func validateShadowRunnerConfig(cfg *Config, r *configReader) {
	if res := cfg.ShadowRunner.Resource; res != "" {
		if parsed, err := url.Parse(res); err != nil || parsed.Scheme == "" || !resourceIndicatorPattern.MatchString(res) {
			r.errors = append(r.errors, fmt.Errorf("AMP_SHADOW_RUNNER_RESOURCE %q must be an absolute URI without a fragment", res))
		} else if !audienceAdmits(cfg.KeyManagerConfigurations.Audience, res) {
			r.errors = append(r.errors, fmt.Errorf("AMP_SHADOW_RUNNER_RESOURCE %q must also be admitted by KEY_MANAGER_AUDIENCE: it is the scan tokens' audience", res))
		}
	}
	if cfg.ShadowRunner.Enabled {
		if conflicts := cfg.ShadowRunnerClientConflicts(); len(conflicts) > 0 {
			slog.Warn("Source code scan commands stay off", "reason", strings.Join(conflicts, "; "))
		}
		// A local build such as amp-agent-discovery-scanner:dev has no registry
		// digest, so an override without one is allowed, with a warning.
		if img := cfg.ShadowRunner.Image; img != "" && !imagePinnedByDigest(img) {
			slog.Warn("AMP_SHADOW_RUNNER_IMAGE is not pinned by digest: the scan command runs whatever image the tag points to when the customer runs it",
				"image", img)
		}
	}
}

// validateShadowAgentsMaxConcurrentUploads refuses a
// SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS below 1, which would answer every
// publish and upload with 503.
func validateShadowAgentsMaxConcurrentUploads(cfg *Config, r *configReader) {
	if n := cfg.ShadowAgentsMaxConcurrentUploads; n < 1 {
		r.errors = append(r.errors, fmt.Errorf("SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS must be at least 1, got %d", n))
	}
}

// validateShadowAgentsUploadLimits refuses an organization upload or scan
// limit below 1, which would refuse every upload or scan of its kind, and a
// count of kept scans below 1, which would keep none.
func validateShadowAgentsUploadLimits(cfg *Config, r *configReader) {
	for _, l := range []struct {
		name string
		n    int
	}{
		{"SHADOW_AGENTS_INVENTORY_UPLOADS_PER_HOUR", cfg.ShadowAgentsInventoryUploadsPerHour},
		{"SHADOW_AGENTS_RESULT_UPLOADS_PER_HOUR", cfg.ShadowAgentsResultUploadsPerHour},
		{"SHADOW_AGENTS_SCANS_PER_HOUR", cfg.ShadowAgentsScansPerHour},
		{"SHADOW_AGENTS_SCANS_KEPT_PER_SOURCE", cfg.ShadowAgentsScansKeptPerSource},
		{"SHADOW_AGENTS_MAX_STORED_AGENTS", cfg.ShadowAgentsMaxStoredAgents},
	} {
		if l.n < 1 {
			r.errors = append(r.errors, fmt.Errorf("%s must be at least 1, got %d", l.name, l.n))
		}
	}
}

// validateShadowAgentsScanLimits refuses a platform scan limit below 1, which
// would scan nothing, and a busy organization limit above the usual one.
func validateShadowAgentsScanLimits(cfg *Config, r *configReader) {
	for _, l := range []struct {
		name string
		n    int
	}{
		{"AGENT_DISCOVERY_AI_PLATFORM_SCAN_SLOTS", cfg.AgentDiscoveryAIPlatformScanSlots},
		{"AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG", cfg.AgentDiscoveryAIPlatformScanSourcesPerOrg},
		{"AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG_BUSY", cfg.AgentDiscoveryAIPlatformScanSourcesPerOrgBusy},
	} {
		if l.n < 1 {
			r.errors = append(r.errors, fmt.Errorf("%s must be at least 1, got %d", l.name, l.n))
		}
	}
	if cfg.AgentDiscoveryAIPlatformScanSourcesPerOrgBusy > cfg.AgentDiscoveryAIPlatformScanSourcesPerOrg {
		r.errors = append(r.errors, fmt.Errorf(
			"AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG_BUSY (%d) must not be above AGENT_DISCOVERY_AI_PLATFORM_SCAN_SOURCES_PER_ORG (%d)",
			cfg.AgentDiscoveryAIPlatformScanSourcesPerOrgBusy, cfg.AgentDiscoveryAIPlatformScanSourcesPerOrg))
	}
}

// readShadowCount reads a Shadow Agent Discovery count. A value that is not
// a whole number is a startup error while the features are on; otherwise it
// falls back to def.
func readShadowCount(r *configReader, enabled bool, name string, def int) int {
	if enabled {
		return int(r.readOptionalInt64(name, int64(def)))
	}
	if n, err := strconv.Atoi(strings.TrimSpace(r.readOptionalString(name, ""))); err == nil {
		return n
	}
	return def
}

// readShadowDuration reads a Shadow Agent Discovery time limit as a Go
// duration ("30s", "10m"). A value that is not a positive duration is a
// startup error while the features are on; otherwise it falls back to def.
func readShadowDuration(r *configReader, enabled bool, name string, def time.Duration) time.Duration {
	value := strings.TrimSpace(r.readOptionalString(name, def.String()))
	if d, err := time.ParseDuration(value); err == nil && d > 0 {
		return d
	}
	if enabled {
		validatePositiveDuration(r, name, value)
	}
	return def
}

// ShadowRunnerClientConflicts lists why the scan client
// (AMP_SHADOW_RUNNER_CLIENT_ID) may not issue scan tokens although it is set,
// or nil when it may. It does not report a client that is not set.
//   - It is IDP_CLIENT_ID, a client other services trust by client ID: a token
//     of it shown to a customer would carry that trust.
//   - Without AMP_SHADOW_RUNNER_RESOURCE, it is the scan tokens' audience, and
//     KEY_MANAGER_AUDIENCE does not admit it, so every publish would fail with
//     401.
func (c *Config) ShadowRunnerClientConflicts() []string {
	clientID := strings.TrimSpace(c.ShadowRunner.ClientID)
	if clientID == "" {
		return nil
	}
	var conflicts []string
	if clientID == strings.TrimSpace(c.IDP.ClientID) {
		conflicts = append(conflicts,
			"AMP_SHADOW_RUNNER_CLIENT_ID must be a client of its own, not IDP_CLIENT_ID")
	}
	if c.ShadowRunner.Resource == "" && !audienceAdmits(c.KeyManagerConfigurations.Audience, clientID) {
		conflicts = append(conflicts, fmt.Sprintf(
			"KEY_MANAGER_AUDIENCE must admit AMP_SHADOW_RUNNER_CLIENT_ID %q: it is the scan tokens' audience", clientID))
	}
	return conflicts
}

// resourceIndicatorPattern is the characters a URI may contain (RFC 3986
// unreserved, reserved and '%' for percent-encoding) other than '#', which would
// start a fragment, even an empty one. url.Parse accepts an opaque URI with a
// space ("urn:a b") or a trailing '#', so it is not enough on its own.
var resourceIndicatorPattern = regexp.MustCompile(`^[A-Za-z0-9\-._~:/?\[\]@!$&'()*+,;=%]+$`)

// audienceAdmits reports whether an audience list (KEY_MANAGER_AUDIENCE) accepts
// aud under the rules jwtassertion's validateAudience applies to a token: an
// exact entry, or an entry ending in '*' that aud starts with. A list holding a
// bare '*' anywhere admits nothing, as validateAudience refuses the whole list
// then, whatever else it holds. config cannot import jwtassertion, which imports
// config, so the rules are repeated here.
func audienceAdmits(allowed []string, aud string) bool {
	for _, entry := range allowed {
		if strings.TrimSpace(entry) == "*" {
			return false
		}
	}
	for _, entry := range allowed {
		a := strings.TrimSpace(entry)
		if prefix, wildcard := strings.CutSuffix(a, "*"); wildcard {
			if strings.HasPrefix(aud, prefix) {
				return true
			}
			continue
		}
		if a == aud {
			return true
		}
	}
	return false
}

// secretStoreNamePattern is a Kubernetes object name (RFC 1123 subdomain): what a
// ClusterSecretStore may be called.
var secretStoreNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

// organizationTokenPathSuffix is the token endpoint path an organization token
// endpoint is derived from.
const organizationTokenPathSuffix = "/oauth2/token"

// organizationIDPattern is what an organization (organization unit) ID may look
// like in an organization token endpoint path: one path segment of letters,
// digits, '.', '_' and '-' (identity provider OU IDs are UUIDs), so it never needs
// escaping and can never add or climb a path segment.
var organizationIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// OrganizationTokenURL returns the identity provider's token endpoint for one
// organization: tokenURL, an absolute http(s) URL whose path ends in
// /oauth2/token, with /ou/<ouID> inserted before that suffix. A token issued there
// is scoped to that organization (its ouId claim names it).
func OrganizationTokenURL(tokenURL, ouID string) (string, error) {
	if !organizationIDPattern.MatchString(ouID) || ouID == "." || ouID == ".." {
		return "", fmt.Errorf("invalid organization ID %q", ouID)
	}
	parsed, err := url.Parse(strings.TrimSpace(tokenURL))
	if err != nil {
		return "", fmt.Errorf("invalid token URL: %w", err)
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return "", fmt.Errorf("token URL must be an absolute http(s) URL")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("token URL must not carry a query or fragment")
	}
	prefix, ok := strings.CutSuffix(parsed.Path, organizationTokenPathSuffix)
	if !ok {
		return "", fmt.Errorf("token URL path must end with %s", organizationTokenPathSuffix)
	}
	if strings.Contains(prefix+"/", "/ou/") {
		return "", fmt.Errorf("token URL must be the identity provider's own token endpoint, not an organization's")
	}
	parsed.Path = prefix + "/ou/" + ouID + organizationTokenPathSuffix
	parsed.RawPath = ""
	return parsed.String(), nil
}

// validateOpenChoreoBuildWorkflowKind accepts only the kinds OpenChoreo knows, or
// empty for "record none". A typo would otherwise reach every new Component's
// workflow reference and fail its builds rather than the service's startup.
func validateOpenChoreoBuildWorkflowKind(cfg *Config, r *configReader) {
	switch cfg.OpenChoreo.BuildWorkflowKind {
	case "", "Workflow", "ClusterWorkflow":
	default:
		r.errors = append(r.errors, fmt.Errorf(
			"OPEN_CHOREO_BUILD_WORKFLOW_KIND must be empty, \"Workflow\" or \"ClusterWorkflow\", got %q",
			cfg.OpenChoreo.BuildWorkflowKind,
		))
	}
}

func validateServerPublicURL(cfg *Config, r *configReader) {
	if cfg.ServerPublicURL == "" {
		return
	}
	u, err := url.Parse(cfg.ServerPublicURL)
	if err != nil {
		r.errors = append(r.errors, fmt.Errorf("SERVER_PUBLIC_URL %q is not a valid URL: %w", cfg.ServerPublicURL, err))
		return
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		r.errors = append(r.errors, fmt.Errorf("SERVER_PUBLIC_URL %q must use http or https scheme", cfg.ServerPublicURL))
	}
	if u.Host == "" {
		r.errors = append(r.errors, fmt.Errorf("SERVER_PUBLIC_URL %q must have a non-empty host", cfg.ServerPublicURL))
	}
}

// validateShadowRunnerAMPURL checks AMP_SHADOW_RUNNER_AMP_URL, the address a
// scan command publishes its results to, the way validateServerPublicURL
// checks SERVER_PUBLIC_URL. An empty value is not checked.
func validateShadowRunnerAMPURL(cfg *Config, r *configReader) {
	ampURL := cfg.ShadowRunner.AMPURL
	if ampURL == "" {
		return
	}
	u, err := url.Parse(ampURL)
	if err != nil {
		r.errors = append(r.errors, fmt.Errorf("AMP_SHADOW_RUNNER_AMP_URL %q is not a valid URL: %w", ampURL, err))
		return
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		r.errors = append(r.errors, fmt.Errorf("AMP_SHADOW_RUNNER_AMP_URL %q must use http or https scheme", ampURL))
	}
	if u.Host == "" {
		r.errors = append(r.errors, fmt.Errorf("AMP_SHADOW_RUNNER_AMP_URL %q must have a non-empty host", ampURL))
	}
}

func validateInstrumentationURL(cfg *Config, r *configReader) {
	if cfg.InstrumentationURL == "" {
		return
	}
	u, err := url.Parse(cfg.InstrumentationURL)
	if err != nil {
		r.errors = append(r.errors, fmt.Errorf("INSTRUMENTATION_URL %q is not a valid URL: %w", cfg.InstrumentationURL, err))
		return
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		r.errors = append(r.errors, fmt.Errorf("INSTRUMENTATION_URL %q must use http or https scheme", cfg.InstrumentationURL))
	}
	if u.Host == "" {
		r.errors = append(r.errors, fmt.Errorf("INSTRUMENTATION_URL %q must have a non-empty host", cfg.InstrumentationURL))
	}
}

// validatePolicyHubBaseURL rejects a malformed POLICY_HUB_BASE_URL at startup. Empty is valid: it disables the hub.
func validatePolicyHubBaseURL(cfg *Config, r *configReader) {
	raw := strings.TrimSpace(cfg.PolicyHub.BaseURL)
	if raw == "" {
		return
	}
	u, err := url.Parse(raw)
	if err != nil {
		r.errors = append(r.errors, fmt.Errorf("POLICY_HUB_BASE_URL %q is not a valid URL: %w", raw, err))
		return
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		r.errors = append(r.errors, fmt.Errorf("POLICY_HUB_BASE_URL %q must be an absolute http or https URL with a host", raw))
	}
}

func validateObserverURLs(cfg *Config, r *configReader) {
	validate := func(envVar, raw string) {
		if raw == "" {
			return
		}
		u, err := url.Parse(raw)
		if err != nil {
			r.errors = append(r.errors, fmt.Errorf("%s %q is not a valid URL: %w", envVar, raw, err))
			return
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			r.errors = append(r.errors, fmt.Errorf("%s %q must use http or https scheme", envVar, raw))
		}
		if u.Host == "" {
			r.errors = append(r.errors, fmt.Errorf("%s %q must have a non-empty host", envVar, raw))
		}
	}
	validate("AM_OBSERVER_URL", cfg.Observer.URL)
	validate("AM_OBSERVER_PUBLIC_URL", cfg.Observer.PublicURL)
}

// validateGrowthAnalyticsConfig checks the feature-usage telemetry settings.
//
// Unlike every other validator here it never fails config load. Telemetry is
// non-essential: a bad MOESIF_* value must not hold the whole API hostage, so
// a misconfiguration disables only the tracking and the service starts
// normally. Each problem is logged at WARN — loud enough to find, since the
// alternative symptom is events silently never arriving — and the collector
// URL is then cleared, which is what makes middleware/growthanalytics no-op.
//
// Clearing rather than merely warning matters for a malformed URL: leaving it
// in place would let Track install its wrapper and fail per request, turning
// one startup warning into an error line on every tracked call.
//
// MOESIF_COLLECTOR_HOST_HEADER only ever applies to a configured collector
// URL, so setting it alone is a misconfiguration worth naming rather than
// ignoring.
//
// It also reports the resolved on/off state once at startup. Without that
// line, tracking being off is indistinguishable from tracking being broken:
// Track no-ops at route-registration time, so a disabled deployment produces
// no events and no log entries at all, and "why is Moesif empty" can only be
// answered by reading the pod's environment. One INFO line at boot answers it
// from the logs instead.
func validateGrowthAnalyticsConfig(cfg *Config) {
	warned := false
	disable := func(msg string, args ...any) {
		slog.Warn("configReader: "+msg+"; feature-usage tracking is disabled, the service is unaffected", args...)
		cfg.GrowthAnalytics.MoesifCollectorBaseURL = ""
		warned = true
	}

	// With an Application ID the obvious target is Moesif itself, so an
	// unset URL means "send straight to Moesif" rather than "disabled".
	if cfg.GrowthAnalytics.MoesifApplicationID != "" && cfg.GrowthAnalytics.MoesifCollectorBaseURL == "" {
		cfg.GrowthAnalytics.MoesifCollectorBaseURL = defaultMoesifAPIBaseURL
	}

	switch cfg.GrowthAnalytics.MoesifCollectorBaseURL {
	case "":
		if cfg.GrowthAnalytics.MoesifCollectorHostHeader != "" {
			disable("MOESIF_COLLECTOR_HOST_HEADER is set but MOESIF_COLLECTOR_BASE_URL is empty, "+
				"and the host header only applies to a configured collector URL",
				"hostHeader", cfg.GrowthAnalytics.MoesifCollectorHostHeader)
		}
	default:
		u, err := url.Parse(cfg.GrowthAnalytics.MoesifCollectorBaseURL)
		switch {
		case err != nil:
			disable("MOESIF_COLLECTOR_BASE_URL is not a valid URL",
				"url", cfg.GrowthAnalytics.MoesifCollectorBaseURL, "error", err)
		case u.Scheme != "http" && u.Scheme != "https":
			disable("MOESIF_COLLECTOR_BASE_URL must use the http or https scheme",
				"url", cfg.GrowthAnalytics.MoesifCollectorBaseURL, "scheme", u.Scheme)
		case u.Host == "":
			disable("MOESIF_COLLECTOR_BASE_URL must have a non-empty host",
				"url", cfg.GrowthAnalytics.MoesifCollectorBaseURL)
		case cfg.GrowthAnalytics.MoesifApplicationID != "" && u.Scheme != "https" && !isLoopbackHost(u.Hostname()):
			// The Application ID is a credential; never send it in cleartext
			// beyond this machine.
			disable("MOESIF_COLLECTOR_BASE_URL must use https when MOESIF_APPLICATION_ID is set",
				"url", cfg.GrowthAnalytics.MoesifCollectorBaseURL)
		}
	}

	logGrowthAnalyticsState(cfg.GrowthAnalytics, warned)
}

// defaultMoesifAPIBaseURL is Moesif's public collection API, used when an
// Application ID is configured without a collector URL.
const defaultMoesifAPIBaseURL = "https://api.moesif.net"

// isLoopbackHost reports whether host is localhost or a loopback IP, the only
// places an Application ID may be sent over plain http (local proxies, tests).
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// logGrowthAnalyticsState records, once at startup, whether feature-usage
// tracking will actually report anything — the two conditions Track checks
// before it wraps a route. alreadyWarned suppresses the redundant "disabled"
// line when a WARN above has already said so and given the real reason.
func logGrowthAnalyticsState(ga GrowthAnalyticsConfig, alreadyWarned bool) {
	if alreadyWarned {
		return
	}
	switch {
	case !ga.Enabled:
		slog.Info("growthanalytics: feature-usage tracking disabled (MOESIF_ENABLED is false)")
	case ga.MoesifCollectorBaseURL == "":
		slog.Info("growthanalytics: feature-usage tracking disabled (neither MOESIF_APPLICATION_ID nor MOESIF_COLLECTOR_BASE_URL is set)")
	default:
		slog.Info("growthanalytics: feature-usage tracking enabled",
			"collector", ga.MoesifCollectorBaseURL,
			"auth", growthAnalyticsAuthMode(ga),
			"environment", ga.Environment,
			"deploymentModel", ga.DeploymentModel,
			"consoleActions", ga.ConsoleEnabled)
		if !ga.ConsoleEnabled {
			slog.Info("growthanalytics: console action tracking disabled (CONSOLE_ANALYTICS_ENABLED is false); " +
				"endpoint feature-usage events are unaffected")
		}
	}
}

// growthAnalyticsAuthMode names the credential in use without revealing it.
func growthAnalyticsAuthMode(ga GrowthAnalyticsConfig) string {
	if ga.MoesifApplicationID != "" {
		return "moesif-application-id"
	}
	return "caller-jwt"
}

func validateInternalServerConfigs(cfg *Config, r *configReader) {
	if cfg.InternalServer.Port < 1 || cfg.InternalServer.Port > 65535 {
		r.errors = append(r.errors, fmt.Errorf("INTERNAL_SERVER_PORT must be between 1 and 65535, got %d", cfg.InternalServer.Port))
	}
	if cfg.InternalServer.ReadTimeoutSeconds <= 0 {
		r.errors = append(r.errors, fmt.Errorf("INTERNAL_SERVER_READ_TIMEOUT_SECONDS must be greater than 0, got %d", cfg.InternalServer.ReadTimeoutSeconds))
	}
	if cfg.InternalServer.WriteTimeoutSeconds <= 0 {
		r.errors = append(r.errors, fmt.Errorf("INTERNAL_SERVER_WRITE_TIMEOUT_SECONDS must be greater than 0, got %d", cfg.InternalServer.WriteTimeoutSeconds))
	}
	if cfg.InternalServer.CertDir == "" {
		r.errors = append(r.errors, fmt.Errorf("INTERNAL_SERVER_CERT_DIR must be non-empty"))
	}
}

func validateAgentWorkloadCORSConfig(cfg *AgentWorkload, r *configReader) {
	if cfg.CORS.AllowCredentials && slices.Contains(strings.Split(cfg.CORS.AllowOrigin, ","), "*") {
		r.errors = append(r.errors, fmt.Errorf("AGENT_WORKLOAD_CORS_ALLOW_CREDENTIALS cannot be true when AGENT_WORKLOAD_CORS_ALLOWED_ORIGIN includes \"*\""))
	}
}

func validateResourceLimitsConfig(cfg *Config, r *configReader) {
	if cfg.PerAgentResourceLimits.MaxReplicas < 1 {
		r.errors = append(r.errors, fmt.Errorf("RESOURCE_MAX_REPLICAS must be at least 1, got %d", cfg.PerAgentResourceLimits.MaxReplicas))
	}
	if _, err := resource.ParseQuantity(cfg.PerAgentResourceLimits.MaxCPU); err != nil {
		r.errors = append(r.errors, fmt.Errorf("RESOURCE_MAX_CPU %q is not a valid Kubernetes resource quantity: %w", cfg.PerAgentResourceLimits.MaxCPU, err))
	}
	if _, err := resource.ParseQuantity(cfg.PerAgentResourceLimits.MaxMemory); err != nil {
		r.errors = append(r.errors, fmt.Errorf("RESOURCE_MAX_MEMORY %q is not a valid Kubernetes resource quantity: %w", cfg.PerAgentResourceLimits.MaxMemory, err))
	}
}

// kubernetesObjectMaxBytes is Kubernetes' size limit for a single ConfigMap or
// Secret. All of an agent's file mounts render into one such object.
const kubernetesObjectMaxBytes = 1 << 20

func validateFileMountLimitsConfig(cfg *Config, r *configReader) {
	limits := cfg.FileMountLimits
	if limits.MaxFileBytes < 1 {
		r.errors = append(r.errors, fmt.Errorf("FILE_MOUNT_MAX_FILE_BYTES must be at least 1, got %d", limits.MaxFileBytes))
	}
	if limits.MaxTotalBytes < 1 {
		r.errors = append(r.errors, fmt.Errorf("FILE_MOUNT_MAX_TOTAL_BYTES must be at least 1, got %d", limits.MaxTotalBytes))
	}
	// A per-file cap above the total could never be reached, which would make
	// the per-file setting look like it works when it does not.
	if limits.MaxFileBytes > limits.MaxTotalBytes {
		r.errors = append(r.errors, fmt.Errorf("FILE_MOUNT_MAX_FILE_BYTES (%d) must not exceed FILE_MOUNT_MAX_TOTAL_BYTES (%d)", limits.MaxFileBytes, limits.MaxTotalBytes))
	}
	// Above this the rendered object is rejected by Kubernetes at deploy time,
	// after the request has already been accepted.
	if limits.MaxTotalBytes > kubernetesObjectMaxBytes {
		r.errors = append(r.errors, fmt.Errorf("FILE_MOUNT_MAX_TOTAL_BYTES must not exceed %d (the Kubernetes ConfigMap/Secret limit), got %d", kubernetesObjectMaxBytes, limits.MaxTotalBytes))
	}
}

// validateAuditConfig rejects malformed audit tuning at startup.
//
// The recorder silently substitutes a default for any non-positive value, so a
// typo in a deployment would quietly change how much of the trail is buffered
// and how long a record waits, with nothing to show it had happened.
func validateAuditConfig(cfg AuditConfig) []error {
	var errs []error

	for _, field := range []struct {
		name  string
		value int
	}{
		{"AUDIT_BUFFER_SIZE", cfg.BufferSize},
		{"AUDIT_BATCH_SIZE", cfg.BatchSize},
		{"AUDIT_FLUSH_INTERVAL_MS", cfg.FlushIntervalMs},
	} {
		if field.value <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive integer, got %d", field.name, field.value))
		}
	}

	// A batch larger than the buffer can never fill, so every flush would wait
	// for the timer instead — the batching would silently stop working.
	if cfg.BatchSize > 0 && cfg.BufferSize > 0 && cfg.BatchSize > cfg.BufferSize {
		errs = append(errs, fmt.Errorf(
			"AUDIT_BATCH_SIZE (%d) must not exceed AUDIT_BUFFER_SIZE (%d)",
			cfg.BatchSize, cfg.BufferSize,
		))
	}
	return errs
}

// validateEventsConfig checks the event bus settings.
func validateEventsConfig(cfg EventsConfig) []error {
	var errs []error
	switch cfg.Mode {
	case EventsModeOff:
		return nil
	case EventsModeEmbedded:
	case EventsModeNATS:
		if cfg.NATSURL == "" {
			errs = append(errs, fmt.Errorf("EVENTS_NATS_URL is required when EVENTS_MODE is nats"))
		}
	default:
		return []error{fmt.Errorf("EVENTS_MODE must be nats, embedded or off, got %q", cfg.Mode)}
	}
	if cfg.DeliveryMaxAttempts <= 0 {
		errs = append(errs, fmt.Errorf("EVENTS_DELIVERY_MAX_ATTEMPTS must be positive, got %d", cfg.DeliveryMaxAttempts))
	}
	if cfg.DeliveryRetentionDays <= 0 {
		errs = append(errs, fmt.Errorf("EVENTS_DELIVERY_RETENTION_DAYS must be positive, got %d", cfg.DeliveryRetentionDays))
	}
	return errs
}

// defaultPolicyHubBaseURL is the public WSO2 policy hub endpoint.
const defaultPolicyHubBaseURL = "https://db720294-98fd-40f4-85a1-cc6a3b65bc9a-prod.e1-us-east-azure.choreoapis.dev/api-platform/policy-hub-api/policy-hub-public/v1.0/policies"

// readPolicyHubBaseURL distinguishes unset (use the public default) from set to
// empty (hub disabled), which readOptionalString cannot express.
func readPolicyHubBaseURL() string {
	if v, ok := os.LookupEnv("POLICY_HUB_BASE_URL"); ok {
		return v
	}
	return defaultPolicyHubBaseURL
}
