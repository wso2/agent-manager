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
	Database            DatabaseConfig
	DBServer            DBServer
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

	// ConsoleEnabled serves the embedded console from the API port (CONSOLE_ENABLED).
	ConsoleEnabled bool

	// LogRouteHits logs the route pattern and status of every API request
	// (LOG_ROUTE_HITS).
	LogRouteHits bool

	IsLocalDevEnv bool

	// Default Chat API configuration
	// DefaultOrg is the organization created at startup, so a fresh install
	// lists one before anything has been written to it.
	DefaultOrg DefaultOrgConfig

	// DefaultSubscriptionPlansEnabled gives every new organization the default subscription plans (tool-call and
	// token limits, repositories.DefaultSubscriptionPlans). Existing organizations never get them.
	DefaultSubscriptionPlansEnabled bool

	// JWT Signing configuration for agent API tokens
	JWTSigning JWTSigningConfig

	KeyManagerConfigurations KeyManagerConfigurations
	IsOnPremDeployment       bool
	ServerPublicURL          string
	// InternalServerPublicURL is the origin module workloads reach the
	// internal server at, used for the endpoints a heartbeat returns. Empty
	// means the origin of each heartbeat request.
	InternalServerPublicURL string

	// FileAuth configures the file-based login mode used by on-prem
	// deployments that run without an identity provider. Inert unless
	// AuthMode is AuthModeFile.
	AuthMode string
	FileAuth FileAuthConfig

	// GrowthAnalytics configures feature-usage telemetry export. A no-op
	// unless GrowthAnalytics.Enabled is true and MoesifCollectorBaseURL is
	// set (both off by default); IsOnPremDeployment isn't consulted.
	GrowthAnalytics GrowthAnalyticsConfig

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

	// OrgNamespace names the org the ThunderID instances are addressed by
	// (release name, namespace, host). The deployment runs a single one.
	OrgNamespace string

	// Internal Server configuration (for WebSocket and gateway internal APIs)
	InternalServer InternalServerConfig

	// EncryptionKey is a hex-encoded 32-byte key used for AES-256-GCM encryption
	// of secrets at rest (e.g., LLM provider API keys in monitor configs).
	EncryptionKey string `json:"-"`

	// PreviousEncryptionKeys is a comma-separated list of hex-encoded keys the
	// secret vault still opens values with after EncryptionKey was rotated.
	PreviousEncryptionKeys string `json:"-"`

	// Secret Manager configuration
	SecretManager SecretManagerConfig

	// Thunder admin API configuration for provisioning OAuth apps
	Thunder ThunderConfig

	// IdentityProvider is the identity provider operators sign in through.
	IdentityProvider IdentityProviderConfig

	// IdentityProviderAllowPrivateEndpoints lets identity provider endpoints resolve to private or
	// loopback addresses, for an identity server inside the network the platform runs in.
	IdentityProviderAllowPrivateEndpoints bool

	// IdentityProviderAllowHTTPEndpoints allows identity provider endpoints over plain http, which
	// sends credentials in the clear. Local development only.
	IdentityProviderAllowHTTPEndpoints bool

	// PlatformAdminOUID is the Thunder OU ID (claims.ouId) of the single
	// organization allowed to call the cross-organization platform routes —
	// today only the gateway failure summary. Empty denies every request to
	// them; there is deliberately no "unset means allow all" reading, because
	// these routes read every tenant's data and the check below is the only
	// thing standing in front of them.
	//
	// Matched on the OU ID rather than the handle because a handle is a
	// renameable, re-claimable label: if an org handle is ever released and
	// re-registered, a handle-based allowlist would silently hand
	// platform-admin access to whoever claims it next. The OU ID does not move.
	PlatformAdminOUID string

	// Audit configures the audit trail.
	Audit AuditConfig

	// Events configures the platform event bus and the delivery of events to
	// event destinations.
	Events EventsConfig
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

// SecretManagerConfig holds secret manager client configuration
type SecretManagerConfig struct {
	// Provider is the secret store provider name (e.g., "inhouse")
	Provider string

	// VaultProvider names the vault that protects values kept in the secrets
	// table: "local" encrypts them into the database; a deployment that
	// registers an external vault names it here.
	VaultProvider string
	// VaultReaders lists external backends retained for reads and cleanup.
	VaultReaders string
	// VaultBindLocalRows enables row binding after the mixed-version and rollback window.
	VaultBindLocalRows bool
}

type IDPConfig struct {
	ClientID     string
	ClientSecret string `json:"-"`
}

type KeyManagerConfigurations struct {
	Issuer   []string
	Audience []string
	JWKSUrl  string
	// DiscoveryIssuer is the identity provider whose OpenID Connect discovery
	// document names the key set, used when JWKSUrl is empty: the key set URL
	// is looked up on the first token to check, not at startup, so the API
	// starts while the identity provider is still coming up.
	DiscoveryIssuer string
}

// IdentityProviderConfig is the identity provider operators sign in through
// when AuthMode is idp.
type IdentityProviderConfig struct {
	// Issuer is the identity provider's issuer URL (IDP_ISSUER, else the
	// bundled ThunderID's THUNDER_BASE_URL). The token check, the console's
	// sign-in and the MCP authorization server default from it.
	Issuer string
	// Bundled reports that the identity provider is the ThunderID AMP sets
	// up itself, whose clients, organization unit and key set path AMP knows.
	Bundled bool
	// Provider is the kind of identity provider (IDP_PROVIDER): thunderid,
	// whose admin API holds users, groups, roles and agent identities, or
	// oidc, any OpenID Connect provider, with those features off.
	Provider string
}

// Identity provider kinds for IdentityProviderConfig.Provider.
const (
	IdentityProviderThunderID = "thunderid"
	IdentityProviderOIDC      = "oidc"
)

// ThunderIDAdmin reports whether ThunderID's admin API is there: idp sign-in
// through a ThunderID. Users, groups, roles, profiles and ThunderID agent
// identities need it.
func (c *Config) ThunderIDAdmin() bool {
	return c.AuthMode == AuthModeIDP && c.IdentityProvider.Provider == IdentityProviderThunderID
}

// Authentication modes for AuthMode.
const (
	// AuthModeIDP validates tokens issued by an external identity provider
	// (Thunder). This is the default and the only mode cloud uses.
	AuthModeIDP = "idp"
	// AuthModeFile authenticates users against a YAML file of bcrypt hashes
	// and mints tokens locally. For on-prem deployments with no IdP.
	AuthModeFile = "file"
)

// FileAuthConfig configures AuthModeFile.
//
// Only settings live here; the user list itself is data and is read from
// UsersPath, following the same env-var-names-a-YAML-file convention as
// INSTRUMENTATION_EXTENSION_PATH and the LLM provider templates.
type FileAuthConfig struct {
	// UsersPath is the on-disk YAML file holding the organization block and
	// the users with their bcrypt password hashes.
	UsersPath string
	// Issuer is the "iss" claim stamped on login tokens. It MUST differ from
	// JWTSigning.Issuer: the API gateway binds a key manager to an issuer, so
	// sharing one would let the gateway accept a login token.
	Issuer string
	// Audience is the "aud" claim stamped on login tokens.
	Audience string
	// TokenTTL is how long a login token stays valid. File mode issues no
	// refresh token, so this is the whole session.
	TokenTTL time.Duration
}

// GrowthAnalyticsConfig configures feature-usage telemetry export to Moesif.
// Two ways to authenticate:
//   - MoesifApplicationID set: events go to MoesifCollectorBaseURL (default
//     https://api.moesif.net) with the X-Moesif-Application-Id header. This is
//     how a deployment reports to its own Moesif account or proxy.
//   - MoesifApplicationID empty: events go to a collector proxy that accepts
//     the caller's own bearer JWT (the one already on the tracked request) and
//     injects the Application ID server-side, as Choreo Cloud's proxy does.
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

// Database drivers selectable through DB_DRIVER.
const (
	DBDriverPostgres  = "postgres"
	DBDriverSQLite    = "sqlite"
	DBDriverSQLServer = "sqlserver"
)

// DatabaseConfig picks the database. DBServer holds the server settings, and its pool settings apply to every driver.
type DatabaseConfig struct {
	Driver string
	// SQLitePath is the database file used when Driver is sqlite.
	SQLitePath string
}

// DBServer is the database server's settings, for PostgreSQL and SQL Server.
type DBServer struct {
	Host     string
	Port     int
	User     string
	DBName   string
	Password string `json:"-"`
	// SSLMode is, on PostgreSQL, the libpq/pgx "sslmode" connection parameter
	// (disable|allow|prefer|require|verify-ca|verify-full); on SQL Server one of
	// disable|require|verify-full|strict, mapped onto the driver's encrypt
	// settings. Empty means the parameter is omitted from the connection
	// string, which leaves the driver default in effect (on PostgreSQL
	// "prefer", and any PGSSLMODE in the environment).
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

// JWTSigningConfig holds configuration for JWT token generation
type JWTSigningConfig struct {
	// PrivateKeyPath is the path to the RSA private key file (PEM format)
	PrivateKeyPath string
	// PublicKeysConfigPath is the path to the JSON file containing multiple public keys (required)
	PublicKeysConfigPath string
	// ActiveKeyID is the key ID (kid) to use for signing tokens
	ActiveKeyID string
	// Issuer is the issuer the API gateway trusts this key under; login tokens
	// must use another.
	Issuer string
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
	// server. This is intended for deployments such as Choreo Cloud where the platform
	// Thunder does not register its own <issuer>/mcp System resource server.
	UseDefaultResourceServer bool
	// SystemResourceIdentifier overrides the System resource server identifier used for
	// administrative token requests. When empty and UseDefaultResourceServer is false,
	// the identifier defaults to <BaseURL>/mcp for backward compatibility.
	SystemResourceIdentifier string
	// JWKSURL is ThunderID's key set as this server dials it (ResolveToHost,
	// else BaseURL); empty without a BaseURL.
	JWKSURL string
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

// DefaultOrgConfig names the organization created at startup, with its default environment. An empty
// OUID turns it off.
type DefaultOrgConfig struct {
	// OUID and Handle are the Thunder OU the organization stands for.
	OUID   string
	Handle string
}
