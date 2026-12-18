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

// Package modkit is the contract between the Agent Manager core and a module.
//
// A module is a Go package compiled into the amp binary. It registers itself
// from init(), like a database/sql driver. The modules that are on are listed
// in amp.yaml (or AMP_MODULES); the server reads that list once at boot and
// starts each of them once. Changing the list takes a restart. Module tables
// are created with the core's schema, for every compiled-in module, whether
// it is on or off: by `amp serve` on SQLite, and from the shipped schema file
// on PostgreSQL.
//
// Modules talk to the core only through this package. They never import core
// packages, never query core tables (they use Runtime.Core), and never query
// another module's tables (they use capabilities).
package modkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// CoreAPIVersion is the version of this contract. A module declares the
// version it was written against; the core refuses modules built for another.
const CoreAPIVersion = 1

// ErrNotImplemented is returned by Runtime methods this core does not
// implement yet.
var ErrNotImplemented = errors.New("modkit: not implemented by this core")

// Manifest describes a module: what it needs and what it declares to the core
// (permissions, events, audit actions, workloads and settings).
type Manifest struct {
	Name string `json:"name"`
	// DisplayName names the module to people, such as its permissions'
	// resource in the identity provider; empty means Name.
	DisplayName string `json:"displayName,omitempty"`
	Description string `json:"description,omitempty"`
	CoreAPI     int    `json:"coreApi"`

	// Permissions are namespaced by the core as "<namespace>:<name>" and
	// carried in tokens as the scope "amp:<namespace>:<name>", where the
	// namespace is the module name in snake_case (PermissionNamespace). A name
	// is an action ("read") or a resource and an action ("widget:read"), each
	// of lowercase letters, digits and underscores. A resource's handle must
	// be unique across the core and every module: the identity provider
	// rejects one handle under two parents.
	Permissions []Permission `json:"permissions,omitempty"`
	// RoleGrants gives the module's permissions (by the names in Permissions)
	// to the predefined roles.
	RoleGrants map[string][]string `json:"roleGrants,omitempty"`

	// Events lists the event types this module publishes.
	Events []EventType `json:"events,omitempty"`
	// Subscribes lists the event types this module handles (Runtime.Subscribe
	// may name only these). Deliveries are queued for every compiled-in
	// module that lists a type, on or off, so an event raised while a module
	// is off is handled once it is on again (within the delivery retention).
	Subscribes []string `json:"subscribes,omitempty"`
	// AuditActions lists the audit actions the module's routes and tools
	// name with Audit, and classifies any of its permissions that name one.
	AuditActions []AuditAction `json:"auditActions,omitempty"`

	// Workloads are the parts of the module that run outside the core
	// binary, such as a gateway runtime or a worker pool. They talk to the
	// module only over its internal routes (HandleInternal), with tokens
	// the core issues.
	Workloads []WorkloadSpec `json:"workloads,omitempty"`
	// Settings document the settings the module reads with Runtime.Config
	// (and InitRequest.Config), for the configuration reference.
	Settings []Setting `json:"settings,omitempty"`
	// Manages lists the kinds of core resource the module keeps in sync with an outside system and writes
	// through CoreAPI.Managed, such as "llm_provider/v1" (see modkit/contracts/managedv1). It is read for every
	// compiled-in module, on or off, so the core can name a row's manager while the module is off.
	Manages []string `json:"manages,omitempty"`
}

// Setting documents one module setting: Key as the module reads it
// ("DEFAULT_GATEWAY_NAME"), set as MODULE_<NAME>_<KEY> or in the config:
// block of the module's modules: entry in amp.yaml.
type Setting struct {
	Key         string `json:"key"`
	Default     string `json:"default,omitempty"`
	Description string `json:"description"`
	Secret      bool   `json:"secret,omitempty"`
	// Advanced marks settings most deployments leave at their default.
	Advanced bool `json:"advanced,omitempty"`
}

// WorkloadKind says how a workload runs.
type WorkloadKind string

const (
	// WorkloadService is long-running. Its instances heartbeat to the core,
	// which records them for module health and hands each a fresh token.
	WorkloadService WorkloadKind = "service"
	// WorkloadJob runs once per unit of work, started by the module or
	// another workload. Jobs get tokens from IssueToken, not credentials.
	WorkloadJob WorkloadKind = "job"
)

// WorkloadSpec declares one of the module's workloads. (Workload is the
// caller of an internal route.)
type WorkloadSpec struct {
	// Name is lowercase letters, digits and dashes ("gateway-controller").
	Name string       `json:"name"`
	Kind WorkloadKind `json:"kind"`
	// Trusted workloads run first-party code only; untrusted ones run user
	// code and must be isolated by the platform.
	Trusted bool `json:"trusted"`
	// Image is the image this module version expects, if it ships one.
	Image string `json:"image,omitempty"`
	// Scopes are the module-local scopes the workload's tokens carry.
	Scopes []string `json:"scopes"`
	// Protocols this module version accepts in the workload's heartbeats,
	// newest first. A service names at least one.
	Protocols []string `json:"protocols,omitempty"`
	// Required services make the module "degraded" while no instance is
	// connected.
	Required bool `json:"required,omitempty"`
	// Endpoints are internal routes of the module the workload uses, besides
	// "rest", the module's internal root, which is reported whenever the
	// module has internal routes. The heartbeat response gives each as an
	// absolute URL, so a workload is configured with only the heartbeat URL
	// and its credential.
	Endpoints   []Endpoint `json:"endpoints,omitempty"`
	Description string     `json:"description,omitempty"`
}

// Endpoint is a named internal route of the module.
type Endpoint struct {
	// Name is lowercase letters, digits and dashes; "rest" is reserved.
	Name string `json:"name"`
	// Path is a route path the module registers with HandleInternal
	// ("/ws/gateways/connect").
	Path string `json:"path"`
	// WebSocket endpoints are reported with a ws or wss scheme.
	WebSocket bool `json:"websocket,omitempty"`
}

// PermissionNamespace is the first segment of the module's permissions: its
// name in snake_case ("ai-gateway" gives "ai_gateway"), so scopes keep one
// word style while module names, routes and events keep theirs.
func (m Manifest) PermissionNamespace() string {
	return PermissionNamespace(m.Name)
}

// PermissionNamespace is the permission namespace of the module named name.
func PermissionNamespace(name string) string {
	return strings.ReplaceAll(name, "-", "_")
}

// PermissionName is the full name of one of the module's permissions:
// "<namespace>:<name>".
func (m Manifest) PermissionName(name string) string {
	return m.PermissionNamespace() + ":" + name
}

// Event returns the manifest's event type named name.
func (m Manifest) Event(name string) (EventType, bool) {
	for _, e := range m.Events {
		if e.Name == name {
			return e, true
		}
	}
	return EventType{}, false
}

// Permission is a module-defined permission.
type Permission struct {
	Name string `json:"name"`
	// DisplayName names the permission to people, such as its action in the
	// identity provider; empty means Name.
	DisplayName string `json:"displayName,omitempty"`
	Description string `json:"description"`
}

// Module is implemented by every module.
type Module interface {
	Manifest() Manifest
	// Migrations returns the module's rendered migrations, one directory per
	// database ("sqlite/001_x.sql", "postgres/001_x.sql"), or nil. They are
	// rendered from the module's schema YAML by `make schema`.
	Migrations() fs.FS
	// DeleteHooks registers the module's delete hooks. The core calls it once,
	// at boot, for every compiled-in module, on or off: delete hooks need only
	// the database, so turning a module off never skips its "in use" check or
	// leaves its rows behind.
	DeleteHooks(h Hooks)
	// Start registers routes, event handlers, workers and capabilities. The
	// core calls it once, at boot, on every replica, for a module that is on.
	// It may seed small idempotent rows; work that must run once across
	// replicas belongs in a worker (Runtime.Go) under a lease. An error stops
	// the server.
	Start(ctx context.Context, rt Runtime) error
}

// InitComponent is a Module that writes files of its own when an installation
// is set up: "amp init <module> DIR" calls Init, before any server runs, so
// it has no Runtime and no database. Init reads the module's settings
// through req.Config and writes only into req.Dir; it runs on every
// "amp init" and must keep what an earlier run generated.
type InitComponent interface {
	Init(ctx context.Context, req InitRequest) error
}

// InitRequest is what "amp init" gives an InitComponent.
type InitRequest struct {
	// Dir is the directory the module's files go into.
	Dir string
	// Config reads the module's settings, as Runtime.Config does.
	Config func(key string) string
	// CoreOwner is the "uid:gid" the core's processes run as, for files the
	// module reads back when it serves; "" leaves files as created.
	CoreOwner string
}

// HealthReporter is implemented by modules that report their own health.
type HealthReporter interface {
	Health(ctx context.Context, rt Runtime) map[string]any
}

// Phase of a delete hook.
type Phase string

// The hooks of one delete see the same set of modules and share one deadline,
// OperationTimeout; each hook also has at most HookTimeout. Inside a
// transaction each hook runs in its own savepoint: if it fails or runs out of
// time its writes are undone and the core's transaction carries on. A hook
// that runs out of time is abandoned, not stopped: its goroutine runs until it
// returns, but the transaction handle it was given stops working.
const (
	// Validate runs in module name order and may refuse the delete: an error fails
	// the request (a modkit.Error carries its status and message to the
	// caller; any other error is a 500). It runs before the core tears
	// anything down, outside any transaction (Tx is nil), so it must only
	// read: Publish and IssueCredential called with its ctx are refused.
	Validate Phase = "validate"
	// Finalize runs inside the core transaction that deletes a resource, in
	// reverse module name order, to clean up the module's own rows. On agents
	// and environments it cannot refuse the delete: an error is logged, and
	// a delete is refused in Validate. On projects, which take no other hook,
	// it is how a module refuses: an error rolls the delete back, as a
	// foreign key from the module's rows would. On LLM provider templates,
	// LLM providers and MCP servers an error rolls the delete back too, so a
	// resource recreated under the handle never inherits rows the cleanup
	// left.
	Finalize Phase = "finalize"
)

// Resources that take delete hooks, and the action they report. Projects take
// only Finalize.
const (
	ResourceAgent       = "agent"
	ResourceEnvironment = "environment"
	ResourceProject     = "project"
	// ResourceLLMProviderTemplate is an organization's own LLM provider
	// template; its ID is the template's id and Object carries its handle.
	ResourceLLMProviderTemplate = "llm_provider_template"
	// ResourceLLMProvider is an LLM provider; its ID is the provider's id
	// and Object carries its handle and template.
	ResourceLLMProvider = "llm_provider"
	// ResourceMCPServer is an MCP server; its ID is the server's id and
	// Object carries its handle.
	ResourceMCPServer = "mcp_server"
	// ResourceModel is a Model; its ID is the Model's id and Object is the
	// Model as CoreAPI returns it.
	ResourceModel = "model"
	// ResourceModelEndpoint is a model endpoint; its ID is the endpoint's id
	// and Object is the endpoint as CoreAPI returns it.
	ResourceModelEndpoint = "model_endpoint"
	// ResourceEventDestination is a notification channel; its ID is the
	// channel's id and Object carries its "handle" and "name". A module that names channels
	// may refuse its delete in Validate.
	ResourceEventDestination = "event_destination"
	// ResourceSubscriptionPlan is a subscription plan. It takes only
	// Validate, and not on a delete (a plan is deprecated, never deleted):
	// on an update that changes what the plan's subscribers get, its name,
	// conditions or expiry (Action is ActionUpdate). ID is the plan's id and
	// Object carries its "handle" and "name". A module that keeps
	// subscriptions refuses with a 409 *Error while any are on the plan. The
	// core asks only while no module that is on provides
	// subplanv1.Subscriptions, which then counts inside the update's
	// transaction instead.
	ResourceSubscriptionPlan = "subscription_plan"

	ActionDelete = "delete"
	ActionUpdate = "update"
)

// HookTimeout bounds every hook call.
const HookTimeout = 5 * time.Second

// OperationTimeout bounds all the hooks of one operation together.
const OperationTimeout = 10 * time.Second

// HookRequest is passed to a hook.
type HookRequest struct {
	Resource string `json:"resource"` // one of the Resource constants
	Action   string `json:"action"`   // ActionDelete
	OrgID    string `json:"orgId,omitempty"`
	// ID is the resource id.
	ID string `json:"id,omitempty"`
	// Object is the resource as stored.
	Object map[string]any `json:"object,omitempty"`
	// Tx is the core transaction (nil in the validate phase). A
	// hook writes its own tables through it, so its rows commit or roll back
	// with the resource; Publish and IssueCredential called with the hook's
	// ctx write through it too. Never use DB() inside a hook: on SQLite it
	// waits for the core's transaction, and on PostgreSQL its writes escape
	// a rollback. Tx stops working when the hook returns.
	Tx *gorm.DB `json:"-"`
}

// Error is an error a hook or handler returns to reject a request with a
// status and a message the caller may see.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// PermissionDenied is a tool's refusal for a permission the caller lacks besides the one the tool was registered
// with, found with Runtime.Can because it depends on the arguments, as a route's AlsoRequires would check it. The
// core answers it as it answers a missing scope, and records it as an authorization denial, not as a failed call.
type PermissionDenied struct {
	// Permission is the permission missing, named as Runtime.Can takes it.
	Permission string
	// Message is what the caller sees.
	Message string
}

func (e *PermissionDenied) Error() string { return e.Message }

// Reject returns an Error with status 400.
func Reject(format string, args ...any) error {
	return &Error{Status: http.StatusBadRequest, Message: fmt.Sprintf(format, args...)}
}

// HookFunc handles a resource hook.
type HookFunc func(ctx context.Context, req HookRequest) error

// Core event types. A module subscribes to them by these names; the events a
// module publishes are named "<module>.<event>".
const (
	EventAgentCreated = "agent.created"
	// EventAgentUpdated carries the agent as it is after the update, with
	// identityChanged set when its identity was set, changed or removed.
	EventAgentUpdated       = "agent.updated"
	EventAgentDeleted       = "agent.deleted"
	EventEnvironmentCreated = "environment.created"
	// The LLM provider and MCP server events carry the resource as
	// CoreAPI returns it (without credentials). They are raised in the
	// transaction of the change. The created and updated events of a
	// managed row add "managed": {"manager", "sourceLabel"}, so a module
	// can skip the events of rows it manages itself.
	EventLLMProviderCreated = "llm_provider.created"
	EventLLMProviderUpdated = "llm_provider.updated"
	EventLLMProviderDeleted = "llm_provider.deleted"
	EventMCPServerCreated   = "mcp_server.created"
	EventMCPServerUpdated   = "mcp_server.updated"
	EventMCPServerDeleted   = "mcp_server.deleted"
	// The Model and model endpoint events carry the resource as CoreAPI
	// returns it. They are raised in the transaction of the change.
	EventModelCreated         = "model.created"
	EventModelUpdated         = "model.updated"
	EventModelDeleted         = "model.deleted"
	EventModelEndpointCreated = "model_endpoint.created"
	EventModelEndpointUpdated = "model_endpoint.updated"
	EventModelEndpointDeleted = "model_endpoint.deleted"

	// The LLM provider template events carry the organization's own template
	// as CoreAPI returns it, with "managed" as for an LLM provider; the
	// deleted event carries its id, handle and display name. They are raised
	// in the transaction of the change. Built-in templates never change.
	EventLLMProviderTemplateCreated = "llm_provider_template.created"
	EventLLMProviderTemplateUpdated = "llm_provider_template.updated"
	EventLLMProviderTemplateDeleted = "llm_provider_template.deleted"
	// The subscription plan events carry the plan as CoreAPI returns it.
	// They are raised in the transaction of the change; a deprecation is
	// an update. A plan is deleted only while nothing uses it.
	EventSubscriptionPlanCreated = "subscription_plan.created"
	EventSubscriptionPlanUpdated = "subscription_plan.updated"
	EventSubscriptionPlanDeleted = "subscription_plan.deleted"
)

// Event is an asynchronous notification.
type Event struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Source  string          `json:"source"`
	OrgID   string          `json:"orgId"`
	Subject string          `json:"subject,omitempty"`
	Time    time.Time       `json:"time"`
	Data    json.RawMessage `json:"data"`
}

// EventHandler handles an event. Handlers run in the background, after the
// change that raised the event has committed, on one replica. A module's
// handlers for one event share one deadline. Each subscribing module gets the
// event at least once: a handler that fails is retried with backoff, and one
// that overruns its deadline is abandoned, not stopped, so it may still be
// running when the retry starts on this or another replica. Handlers must be
// idempotent and tolerate running concurrently. Undelivered events expire
// after a retention period.
type EventHandler func(ctx context.Context, e Event) error

// ErrNotFound is returned by the read API for a resource that does not exist
// in the organization.
var ErrNotFound = errors.New("modkit: not found")

// ErrSubscriptionPlanDeprecated refuses changing a deprecated subscription
// plan, offering it or subscribing to it, and the creation at a source of a
// plan with the handle of one deprecated since.
var ErrSubscriptionPlanDeprecated = errors.New("the subscription plan is deprecated")

// ErrSubscriptionPlanOriginConflict refuses a plan created at a source with
// the handle of a plan made elsewhere.
var ErrSubscriptionPlanOriginConflict = errors.New("a subscription plan with this handle was made elsewhere")

// Org is an organization: its id and handle, as the request's token names it. The core keeps no other record of it.
type Org struct {
	ID string `json:"id"`
	// Handle is the organization's handle as the request's token names it. Outside a request (a worker, or a
	// hook or event with no request behind it) the core knows it only for the configured file sign-in
	// organization; for any other it is the organization's id. A caller that looks something up by handle,
	// such as traces, should do so from a request.
	Handle string `json:"handle"`
}

// Project is a project in an organization.
type Project struct {
	ID          string    `json:"id"`
	OrgID       string    `json:"orgId"`
	Name        string    `json:"name"`
	DisplayName string    `json:"displayName"`
	CreatedAt   time.Time `json:"createdAt"`
}

// Agent is the core resource modules most often attach data to.
type Agent struct {
	ID          string `json:"id"`
	OrgID       string `json:"orgId"`
	ProjectID   string `json:"projectId"`
	ProjectName string `json:"projectName"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	// Provisioning is "external" or "internal".
	Provisioning string    `json:"provisioning"`
	CreatedAt    time.Time `json:"createdAt"`
	// Identity is the identity the agent carries from a trusted identity
	// provider, or nil when it has none.
	Identity *AgentIdentity `json:"identity,omitempty"`
}

// AgentIdentity is the identity an agent carries from a trusted identity
// provider: the exact issuer (iss) of its tokens and the claims that name it
// there, sorted by claim, then value.
type AgentIdentity struct {
	// Source is "trusted_idp".
	Source string               `json:"source"`
	Issuer string               `json:"issuer"`
	Claims []AgentIdentityClaim `json:"claims"`
}

// AgentIdentityClaim is one claim, with the value it must have.
type AgentIdentityClaim struct {
	Claim string `json:"claim"`
	Value string `json:"value"`
}

// TrustedIssuer is an organization's identity provider whose tokens a gateway may trust.
type TrustedIssuer struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Issuer      string `json:"issuer"`
	Platform    bool   `json:"platform,omitempty"`
	// AgentIDClaims are the claim names agents are identified by, set when agents take their identity
	// from this identity provider.
	AgentIDClaims []string `json:"agentIdClaims,omitempty"`
}

// Environment is an environment of an organization.
type Environment struct {
	ID           string    `json:"id"`
	OrgID        string    `json:"orgId"`
	Name         string    `json:"name"`
	DisplayName  string    `json:"displayName"`
	IsProduction bool      `json:"isProduction"`
	CreatedAt    time.Time `json:"createdAt"`
}

// LLMProviderTemplate is an LLM provider template: one of the built-in ones
// every organization has, or the organization's own. A provider on it starts
// with its upstream URL and authentication.
type LLMProviderTemplate struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"displayName"`
	Description string `json:"description,omitempty"`
	// BuiltIn templates ship with the server and are read-only.
	BuiltIn         bool   `json:"builtIn"`
	EndpointURL     string `json:"endpointUrl,omitempty"`
	AuthType        string `json:"authType,omitempty"`
	AuthHeader      string `json:"authHeader,omitempty"`
	AuthValuePrefix string `json:"authValuePrefix,omitempty"`
	LogoURL         string `json:"logoUrl,omitempty"`
	OpenAPISpecURL  string `json:"openapiSpecUrl,omitempty"`
}

// LLMProvider is an LLM provider: the upstream a gateway or any other module
// sends its requests to, and the models it serves.
type LLMProvider struct {
	ID          string `json:"id"`
	Handle      string `json:"handle"`
	DisplayName string `json:"displayName"`
	Description string `json:"description,omitempty"`
	// Template is the handle of the provider's template.
	Template string    `json:"template"`
	Main     *Upstream `json:"main,omitempty"`
	Sandbox  *Upstream `json:"sandbox,omitempty"`
	// ModelProviders is the provider's model list, as the API documents it.
	ModelProviders json.RawMessage `json:"modelProviders,omitempty"`
	// OpenAPI is the provider's own OpenAPI document, if it has one.
	OpenAPI   string    `json:"openapi,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// MCPServer is an MCP server: the upstream a gateway or any other module
// sends MCP requests to, and what it offers, as fetch-server-info found it.
type MCPServer struct {
	ID          string   `json:"id"`
	Handle      string   `json:"handle"`
	DisplayName string   `json:"displayName"`
	Description string   `json:"description,omitempty"`
	Upstream    Upstream `json:"upstream"`
	// ProjectID is the project the server lives in; empty for an organization-level server.
	ProjectID string `json:"projectId,omitempty"`
	// SpecVersions are the MCP specification versions the server supports.
	SpecVersions []string `json:"specVersions,omitempty"`
	// Tools, Prompts and Resources are the server's lists, as its tools/list,
	// prompts/list and resources/list returned them.
	Tools     json.RawMessage `json:"tools,omitempty"`
	Prompts   json.RawMessage `json:"prompts,omitempty"`
	Resources json.RawMessage `json:"resources,omitempty"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

// Upstream is one endpoint of a provider or server: its URL (or a reference
// to one) and how to authenticate to it. The credential itself stays in the
// core; CoreAPI.ReadCredential reads it.
type Upstream struct {
	URL        string `json:"url,omitempty"`
	Ref        string `json:"ref,omitempty"`
	AuthType   string `json:"authType,omitempty"`
	AuthHeader string `json:"authHeader,omitempty"`
	// APIVersion is the provider API version a request sends, such as Azure
	// OpenAI's api-version; empty when the provider takes none.
	APIVersion string `json:"apiVersion,omitempty"`
	// Credential is the zero CredentialRef when the endpoint has none.
	Credential CredentialRef `json:"credential"`
}

// Model is the name clients send in a request's `model`, served by one or
// more LLM provider targets through the model endpoints it names.
type Model struct {
	ID          string `json:"id"`
	Handle      string `json:"handle"`
	DisplayName string `json:"displayName"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version"`
	// ModelName is what clients send in `model`; unique in the organization.
	ModelName string `json:"modelName"`
	// Endpoints are the handles of the model endpoints that serve the Model.
	Endpoints []string      `json:"endpoints"`
	Targets   []ModelTarget `json:"targets"`
	// Routing picks a target per request; nil with a single target.
	Routing   *ModelRouting `json:"routing,omitempty"`
	UpdatedAt time.Time     `json:"updatedAt"`
}

// ModelTarget is one LLM provider of a Model, with the model name it knows.
type ModelTarget struct {
	// ProviderID and Provider are the LLM provider's id and handle.
	ProviderID string `json:"providerId"`
	Provider   string `json:"provider"`
	Name       string `json:"name"`
	Alias      string `json:"alias,omitempty"`
}

// RoutingName is how routing parameters name the target: its alias, or its name.
func (t ModelTarget) RoutingName() string {
	if t.Alias != "" {
		return t.Alias
	}
	return t.Name
}

// ModelRouting names a routing policy and its parameters.
type ModelRouting struct {
	Policy  string         `json:"policy"`
	Version string         `json:"version"`
	Params  map[string]any `json:"params,omitempty"`
}

// ModelEndpoint is an API clients call to reach Models. BuiltIn marks
// `openai`, which every gateway that serves Models provisions itself.
type ModelEndpoint struct {
	ID            string    `json:"id"`
	Handle        string    `json:"handle"`
	DisplayName   string    `json:"displayName"`
	Description   string    `json:"description,omitempty"`
	Version       string    `json:"version"`
	Context       string    `json:"context"`
	InboundFormat string    `json:"inboundFormat"`
	BuiltIn       bool      `json:"builtIn,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// CredentialRef names a credential the core keeps for one endpoint of a
// resource.
type CredentialRef struct {
	OrgID string `json:"orgId,omitempty"`
	// Kind is the resource: ResourceLLMProvider or ResourceMCPServer.
	Kind string `json:"kind,omitempty"`
	// ID is the resource's id.
	ID string `json:"id,omitempty"`
	// Endpoint is the provider's endpoint, "main" or "sandbox"; empty for an
	// MCP server, which has one.
	Endpoint string `json:"endpoint,omitempty"`
}

// SubscriptionPlan is a subscription plan: the conditions (request, tool-call,
// token and custom) a subscriber on it is held to. Plans belong to the
// organization; MCP proxies offer them and subscriptions are on them.
type SubscriptionPlan struct {
	ID          string `json:"id"`
	Handle      string `json:"handle"`
	DisplayName string `json:"displayName"`
	Description string `json:"description,omitempty"`
	// Status is ACTIVE or INACTIVE.
	Status     string                      `json:"status"`
	ExpiryTime *time.Time                  `json:"expiryTime,omitempty"`
	Conditions []SubscriptionPlanCondition `json:"conditions"`
	// Origin is where the plan was made: ai-control-plane, or the developer
	// portal that copied it in.
	Origin string `json:"origin"`
	// SourceChangedAt is when the plan last changed at the developer portal
	// it was copied from, by the portal's clock; nil for a plan made here.
	SourceChangedAt *time.Time `json:"sourceChangedAt,omitempty"`
	// DeprecatedAt is when the plan was deprecated: it is kept for the
	// subscriptions on it, but can't be changed, offered or subscribed to
	// again. Nil while the plan is current.
	DeprecatedAt *time.Time `json:"deprecatedAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

// SubscriptionPlanCondition is one condition of a plan. A built-in
// condition (request-count, tool-call-count, token-count) has a fixed id; a
// custom condition has its own.
type SubscriptionPlanCondition struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Params json.RawMessage `json:"params"`
}

// SubscriptionPlanWindow allows Count units per TimeAmount TimeUnit (MINUTE,
// HOUR, DAY or MONTH).
type SubscriptionPlanWindow struct {
	Count      int    `json:"count"`
	TimeAmount int    `json:"timeAmount"`
	TimeUnit   string `json:"timeUnit"`
}

// SubscriptionPlanSourceChange is a plan created or changed where it was
// made (a developer portal), for a module that copies such plans in.
type SubscriptionPlanSourceChange struct {
	OrgID string
	// Origin is the source's name.
	Origin      string
	Handle      string
	DisplayName string
	Description string
	// Conditions are the plan's conditions; nil from a sender that predates
	// them, which sends RequestWindows for the request-count condition only.
	Conditions     *[]SubscriptionPlanCondition
	RequestWindows []SubscriptionPlanWindow
	// Paid marks a priced plan: it is stored without its price.
	Paid bool
	// Created marks the plan's creation at the source, rather than a change.
	Created bool
	// OccurredAt is when the change was made at the source, by its clock.
	OccurredAt time.Time
}

// IsZero reports whether ref names no credential.
func (ref CredentialRef) IsZero() bool { return ref == CredentialRef{} }

// CoreAPI is the read API the core offers to modules. Every call is scoped to
// one organization, by its id; a resource of another organization is
// reported as ErrNotFound. Called with the ctx of a request, hook or event,
// it answers only for that ctx's organization (OrgID).
type CoreAPI interface {
	GetOrg(ctx context.Context, orgID string) (Org, error)
	ListProjects(ctx context.Context, orgID string) ([]Project, error)
	GetProject(ctx context.Context, orgID, projectID string) (Project, error)
	// ListAgents lists the agents of an organization; projectID, when not
	// empty, narrows it to one project.
	ListAgents(ctx context.Context, orgID, projectID string) ([]Agent, error)
	GetAgent(ctx context.Context, orgID, agentID string) (Agent, error)
	ListEnvironments(ctx context.Context, orgID string) ([]Environment, error)

	// GetProjectByName, GetAgentByName and GetEnvironmentByName look a
	// resource up by the name the API addresses it with.
	GetProjectByName(ctx context.Context, orgID, name string) (Project, error)
	GetAgentByName(ctx context.Context, orgID, projectName, name string) (Agent, error)
	GetEnvironmentByName(ctx context.Context, orgID, name string) (Environment, error)
	// LockAgent locks an agent's row inside tx, a hook's Tx or the module's
	// own transaction, until tx ends, so that changes to the agent made
	// meanwhile wait; it returns the agent, or ErrNotFound.
	LockAgent(ctx context.Context, tx *gorm.DB, orgID, agentID string) (Agent, error)
	// LockSubscriptionPlan locks a subscription plan's row, by its handle,
	// inside tx until tx ends, and returns the plan, or ErrNotFound;
	// LockSubscriptionPlanByID locks the plan with the id, never another
	// with its handle. A write that starts using a plan (a subscription on
	// it, an MCP proxy offering it) takes this lock, so it either lands
	// before a deletion of the plan counts what uses it, or finds the plan
	// gone.
	LockSubscriptionPlan(ctx context.Context, tx *gorm.DB, orgID, handle string) (SubscriptionPlan, error)
	LockSubscriptionPlanByID(ctx context.Context, tx *gorm.DB, orgID, planID string) (SubscriptionPlan, error)
	// GetLLMProviderTemplate is the built-in or organization template with
	// the handle; ListLLMProviderTemplates lists them, the built-in ones first.
	GetLLMProviderTemplate(ctx context.Context, orgID, handle string) (LLMProviderTemplate, error)
	ListLLMProviderTemplates(ctx context.Context, orgID string) ([]LLMProviderTemplate, error)
	// GetLLMProvider and GetLLMProviderByID are the provider with the handle
	// or the id; ListLLMProviders lists the organization's, oldest first.
	GetLLMProvider(ctx context.Context, orgID, handle string) (LLMProvider, error)
	GetLLMProviderByID(ctx context.Context, orgID, id string) (LLMProvider, error)
	ListLLMProviders(ctx context.Context, orgID string) ([]LLMProvider, error)
	// GetMCPServer and GetMCPServerByID are the MCP server with the handle or
	// the id; ListMCPServers lists the organization's, oldest first.
	GetMCPServer(ctx context.Context, orgID, handle string) (MCPServer, error)
	GetMCPServerByID(ctx context.Context, orgID, id string) (MCPServer, error)
	ListMCPServers(ctx context.Context, orgID string) ([]MCPServer, error)
	// GetModel and GetModelByID are the Model with the handle or the id;
	// ListModels lists the organization's, oldest first.
	GetModel(ctx context.Context, orgID, handle string) (Model, error)
	GetModelByID(ctx context.Context, orgID, id string) (Model, error)
	ListModels(ctx context.Context, orgID string) ([]Model, error)
	// ListModelsTargeting lists the organization's Models with a target on the LLM provider with the id, oldest
	// first.
	ListModelsTargeting(ctx context.Context, orgID, providerID string) ([]Model, error)
	// GetModelEndpoint is the endpoint with the handle, the built-in `openai`
	// included; ListModelEndpoints lists them, the built-in one first.
	GetModelEndpoint(ctx context.Context, orgID, handle string) (ModelEndpoint, error)
	GetModelEndpointByID(ctx context.Context, orgID, id string) (ModelEndpoint, error)
	ListModelEndpoints(ctx context.Context, orgID string) ([]ModelEndpoint, error)
	// ListTrustedIssuers lists the organization's identity providers with issuers.
	ListTrustedIssuers(ctx context.Context, orgID string) ([]TrustedIssuer, error)
	// GetSubscriptionPlan and GetSubscriptionPlanByID are the plan with the
	// handle or the id; ListSubscriptionPlans lists the organization's,
	// deprecated ones included.
	GetSubscriptionPlan(ctx context.Context, orgID, handle string) (SubscriptionPlan, error)
	GetSubscriptionPlanByID(ctx context.Context, orgID, id string) (SubscriptionPlan, error)
	ListSubscriptionPlans(ctx context.Context, orgID string) ([]SubscriptionPlan, error)
	// ApplySubscriptionPlanSourceChange copies in a plan created or changed
	// at its source, as of OccurredAt there: an older change than the plan's
	// last one there changes nothing, a creation with the handle of a plan
	// made elsewhere is refused with ErrSubscriptionPlanOriginConflict, and a
	// creation after the plan was deprecated with ErrSubscriptionPlanDeprecated.
	// Invalid conditions are refused with an error that says why
	// (subscriptionplan.ValidationError).
	ApplySubscriptionPlanSourceChange(ctx context.Context, change SubscriptionPlanSourceChange) error
	// DeprecateSubscriptionPlanFromSource follows a plan deprecated at its
	// source (origin), at occurredAt there, by deprecating it. A plan that is
	// gone or deprecated, created after occurredAt, or made elsewhere (another
	// origin), is left as it is.
	DeprecateSubscriptionPlanFromSource(ctx context.Context, orgID, origin, handle string, occurredAt time.Time) error
	// DeleteSubscriptionPlanFromSource follows a plan deleted at its source
	// (origin), at occurredAt there, by deleting it here too. A plan that is
	// gone, created after occurredAt, or made elsewhere (another origin), is
	// left as it is; a plan that has subscriptions here, or that a listing
	// (draft or published) or an MCP proxy here offers, is deprecated instead,
	// so nothing is left offering a plan that is gone.
	DeleteSubscriptionPlanFromSource(ctx context.Context, orgID, origin, handle string, occurredAt time.Time) error
	// ReadCredential returns the value of a credential an Upstream names.
	// Every read is recorded in the audit trail as a credential read by the
	// calling module, so a module reads it only when it needs the value, and
	// never keeps it. A zero ref, or one whose resource or endpoint has no
	// credential, is ErrNotFound.
	ReadCredential(ctx context.Context, ref CredentialRef) (string, error)
	// EnsureOrg returns the organization, creating it, with its default
	// environment, if it does not exist yet. An organization exists in the
	// core from its first request; a module's route that writes rows of an
	// organization before any core route ran calls it first.
	EnsureOrg(ctx context.Context, orgID string) (Org, error)
	// DefaultOrgID is the core's default organization (default.org_ou_id):
	// the trial organization file sign-in names, or the identity provider's
	// organization a deployment sets it to.
	DefaultOrgID(ctx context.Context) string
	// Managed writes the calling module's managed resources (see ManagedResources). The core's own, unbound
	// value answers ErrNotImplemented; the host binds it to the module.
	Managed() ManagedResources
}

// CredentialVersioner is implemented by a CoreAPI that can say which version of a credential is stored without
// reading its value. CredentialVersion returns a tag that changes whenever the credential is written, and
// ErrNotFound for a ref ReadCredential would refuse. It reads SQL only: it neither opens the vault nor records a
// credential read.
type CredentialVersioner interface {
	CredentialVersion(ctx context.Context, ref CredentialRef) (string, error)
}

// OrgID is the organization of the request ctx belongs to, set on every module
// route; empty outside a request.
func OrgID(ctx context.Context) string {
	s, _ := ctx.Value(orgKey{}).(string)
	return s
}

type orgKey struct{}

// WithOrgID returns ctx carrying orgID, for the core to set on module requests.
func WithOrgID(ctx context.Context, orgID string) context.Context {
	return context.WithValue(ctx, orgKey{}, orgID)
}

// Principal is the caller of an API request or MCP tool call.
type Principal struct {
	// User is the subject of the caller's token: the signed-in user, or the
	// client of a client-credentials token.
	User string `json:"user"`
	// ClientID is the OAuth client the token was issued to.
	ClientID string `json:"clientId,omitempty"`
}

type principalKey struct{}

// WithPrincipal returns ctx carrying p, for the core to set on module
// requests and tool calls.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the caller of the current request or tool call; the
// zero Principal outside one.
func PrincipalFrom(ctx context.Context) Principal {
	p, _ := ctx.Value(principalKey{}).(Principal)
	return p
}

// Runtime is what the core gives a module when it starts it.
type Runtime interface {
	Name() string
	// DB is the database handle. A module reads and writes only its own
	// tables, named mod_<name>_<table>.
	DB() *gorm.DB
	Core() CoreAPI
	Logger() *slog.Logger
	// Config returns key of the module's own configuration: the module's
	// config block in amp.yaml (modules: [{name, config: {...}}]), or the
	// environment variable MODULE_<NAME>_<KEY>, which wins. Nested keys are
	// joined with "." ("limits.max"); "" when unset.
	Config(key string) string

	// Handle mounts an API route at /api/v1<path> on the API port, beside the
	// core's, behind the same sign-in, permission check and audit trail. The
	// route must be an operation of the API spec tagged with the module
	// (x-amp-module); while the module is off the core answers it with 501. path is a net/http pattern path
	// ("/widgets/{id}"); paths under /internal are the workload routes'. perm
	// is one of the module's permissions (as named in its manifest) or a core
	// permission; "" means any signed-in user of the organization, which only
	// reads may use. Every route that changes state is audited, under the
	// permission's name unless an Audit option names the action.
	Handle(method, path, perm string, h http.HandlerFunc, opts ...RouteOption)
	// HandleInternal mounts a route for the module's workloads at
	// /m/<module>/internal<path> on the internal server. Callers present a
	// token from IssueToken or from a heartbeat that carries scope. While
	// the module is inactive they answer 401.
	HandleInternal(method, path, scope string, h http.HandlerFunc, opts ...RouteOption)
	// HandleInternalAt mounts a route at a fixed path under /api/internal/v1
	// on the internal server ("/api/internal/v1/things"), served only while
	// the module is on. The core does not authenticate its callers: the
	// handler does. A route that changes state names its audit action with
	// Audit. The AI Gateway uses it to keep the paths its released
	// controllers call until they can register as workloads
	// (wso2/agent-manager#2493), and the observability module for the
	// WebSocket its data plane keeps open; other routes use HandleInternal.
	HandleInternalAt(method, absPath string, h http.HandlerFunc, opts ...RouteOption)
	// HandleWebhook mounts a route at /m/<module>/webhooks<path> on the
	// internal server for a sender outside the installation that signs each
	// delivery (a developer portal's webhook) rather than presenting a
	// workload token. The core does not authenticate its callers: the handler
	// verifies the signature and names the sender with AuditInternalCaller. A
	// route that changes state names its audit action with Audit. While the
	// module is inactive it answers 401 module_inactive, as HandleInternal
	// does.
	HandleWebhook(method, path string, h http.HandlerFunc, opts ...RouteOption)
	// MCPTool adds a tool to the core's MCP server at /mcp while the module
	// is on. perm is the permission a caller needs, as for Handle; the
	// call is audited under its name unless an Audit option names the action.
	MCPTool(tool MCPTool, perm string, h MCPToolHandler, opts ...RouteOption)
	// Subscribe registers an asynchronous event handler for an event type:
	// a core event, or one a module declares in its manifest.
	Subscribe(eventType string, h EventHandler)
	// Publish records an event declared in the manifest for the organization
	// of ctx, or of data's "orgId" when ctx has none.
	Publish(ctx context.Context, eventType string, data any) error
	// PublishTx records an event declared in the manifest inside tx, so it
	// is delivered only if tx commits.
	PublishTx(ctx context.Context, tx *gorm.DB, eventType string, data any) error

	// Can reports whether the caller of the current request holds perm.
	Can(ctx context.Context, perm string) bool
	// Track reports the current API request as feature usage named event,
	// with props as its dimensions, once the response is written. A second
	// call in the same request adds to props, later values winning. It does
	// nothing outside a request to one of the module's routes, or when the
	// installation does not report feature usage.
	Track(ctx context.Context, event string, props map[string]any)
	// IssueToken mints a short-lived token for one of the module's workloads,
	// signed with the core's key and verifiable with its JWKS.
	IssueToken(ctx context.Context, req TokenRequest) (string, error)
	// IssueCredential creates a credential for one of the module's service
	// workloads, which presents it in its heartbeats to
	// POST /api/internal/v1/workloads/heartbeat. The secret is returned only
	// here.
	IssueCredential(ctx context.Context, req CredentialRequest) (Credential, error)
	// RevokeCredential revokes one of the module's credentials.
	RevokeCredential(ctx context.Context, id string) error
	// CheckIn checks the credential a service workload presents on a
	// connection the module keeps open and records its instance as seen now.
	CheckIn(ctx context.Context, in CheckIn) (Workload, error)

	// Go runs fn in the background on this replica, from when every module
	// has started until the server stops. Then fn's ctx is cancelled and fn
	// must return; a worker that does not return in time is abandoned.
	// Workers start after every module's Start has returned, so a worker
	// finds the capabilities of modules that start after its own. Workers
	// run on every replica, so work that must happen once needs its own claim
	// (a row lock or a lease). A worker that returns an error or panics is
	// restarted with backoff; one that returns nil is done. name identifies
	// it in logs and is unique within the module.
	Go(name string, fn func(ctx context.Context) error)
	// Secrets is the core's secret store, limited to the module's own paths.
	Secrets() Secrets

	// Provide registers the implementation of a capability, from Start. Use
	// the typed modkit.Provide.
	Provide(capability string, impl any)
	// Capability resolves a capability when it is called. ok is false when no
	// module that is on provides it. Use the typed modkit.Lookup.
	Capability(name string) (impl any, ok bool)
}

// TokenRequest describes a workload token to mint.
type TokenRequest struct {
	Subject string            // e.g. "run:<id>"
	OrgID   string            // the organization the workload acts for; defaults to the request's
	Scopes  []string          // module-local scope names
	TTL     time.Duration     // capped by the core; zero means the default
	Claims  map[string]string // extra string claims
}

// CredentialRequest describes a workload credential. Tokens issued on its
// heartbeats carry its subject and organization, and the scopes the
// workload declares.
type CredentialRequest struct {
	// Workload is a service workload the manifest declares.
	Workload string
	Subject  string
	OrgID    string
}

// Credential is a workload credential.
type Credential struct {
	ID string `json:"id"`
	// Secret is what the workload presents as "credential" in its
	// heartbeats. Only a hash of it is stored.
	Secret string `json:"secret"`
}

// CheckIn is what a service workload presents on a connection its module keeps open.
type CheckIn struct {
	Credential string
	// Instance names the process; "default" when empty.
	Instance string
	Protocol string
	Version  string
}

// Errors of Runtime.CheckIn.
var (
	ErrInvalidCredential   = errors.New("modkit: unknown or revoked workload credential")
	ErrUnsupportedProtocol = errors.New("modkit: the workload doesn't speak this protocol")
	ErrInvalidCheckIn      = errors.New("modkit: a check-in needs a credential and a protocol; instance, protocol and version hold no spaces")
)

// Workload is the caller of an internal route, from its verified token, or a
// workload that checked in.
type Workload struct {
	Module string
	// Name and Instance are the declared workload and the instance that
	// heartbeated; both are empty in a token from IssueToken.
	Name     string
	Instance string
	Subject  string
	OrgID    string
	Scopes   []string
	Claims   map[string]string
}

type workloadKey struct{}

// WithWorkload returns ctx carrying w, for the core to set on internal requests.
func WithWorkload(ctx context.Context, w Workload) context.Context {
	return context.WithValue(ctx, workloadKey{}, w)
}

// WorkloadFrom returns the workload calling an internal route.
func WorkloadFrom(ctx context.Context) (Workload, bool) {
	w, ok := ctx.Value(workloadKey{}).(Workload)
	return w, ok
}

var (
	regMu    sync.Mutex
	registry = map[string]Module{}
)

// maxNameLength keeps a module's table prefix short enough to leave room for
// table names within the 63-character limit every database shares.
const maxNameLength = 24

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// tablePrefix is the prefix of a module's tables: mod_<name>_, with "-" written as "_".
func tablePrefix(name string) string {
	return "mod_" + strings.ReplaceAll(name, "-", "_") + "_"
}

// CheckName reports whether name is a valid module name next to the modules
// already named in others. Names are lowercase letters, digits and dashes.
// No two modules may share a table prefix (a-b and a_b would), and no prefix
// may start another (t and t-x would: mod_t_ starts mod_t_x_), so a module's
// tables can never be mistaken for another's.
func CheckName(name string, others []string) error {
	if !namePattern.MatchString(name) || len(name) > maxNameLength {
		return fmt.Errorf("modkit: module name %q must be lowercase letters, digits and dashes, starting with a letter, at most %d characters", name, maxNameLength)
	}
	p := tablePrefix(name)
	for _, o := range others {
		q := tablePrefix(o)
		if strings.HasPrefix(p, q) || strings.HasPrefix(q, p) {
			return fmt.Errorf("modkit: module names %q and %q give overlapping table prefixes %s and %s", name, o, p, q)
		}
	}
	return nil
}

// Register makes a module available in this binary. Call it from init().
// Being registered does not turn the module on.
func Register(m Module) {
	regMu.Lock()
	defer regMu.Unlock()
	name := m.Manifest().Name
	others := make([]string, 0, len(registry))
	for n := range registry {
		others = append(others, n)
	}
	if err := CheckName(name, others); err != nil {
		panic(err.Error())
	}
	registry[name] = m
}

// Registered returns the modules compiled into this binary, sorted by name.
func Registered() []Module {
	regMu.Lock()
	defer regMu.Unlock()
	out := make([]Module, 0, len(registry))
	for _, m := range registry {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest().Name < out[j].Manifest().Name })
	return out
}
