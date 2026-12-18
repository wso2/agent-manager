// Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

package utils

import "errors"

var (
	// Resource not found errors
	ErrProjectNotFound             = errors.New("project not found")
	ErrAgentAlreadyExists          = errors.New("agent already exists")
	ErrAgentNotFound               = errors.New("agent not found")
	ErrOrganizationNotFound        = errors.New("organization not found")
	ErrEnvironmentNotFound         = errors.New("environment not found")
	ErrAgentIdentityNotProvisioned = errors.New("agent identity not yet provisioned for this environment")
	// ErrAgentIdentityRetryNotAllowed is returned when a retry is requested for
	// a binding whose current status is not failed. Maps to 409.
	ErrAgentIdentityRetryNotAllowed = errors.New("agent identity binding is not in a failed state and cannot be retried")
	ErrOrganizationAlreadyExists    = errors.New("organization already exists")
	ErrProjectAlreadyExists         = errors.New("project already exists")
	ErrProjectHasAssociatedAgents   = errors.New("project has associated agents")
	ErrEventDestinationNotFound     = errors.New("event destination not found")
	ErrEventDestinationInUse        = errors.New("event destination is used by one or more subscriptions")
	ErrEventDestinationNameTaken    = errors.New("an event destination with this name already exists")
	ErrEventDestinationHandleTaken  = errors.New("an event destination with this handle already exists")
	ErrEventSubscriptionNotFound    = errors.New("event subscription not found")
	ErrImmutableFieldChange         = errors.New("cannot change immutable field")
	ErrLLMProviderTemplateNotFound  = errors.New("LLM provider template not found")
	ErrLLMProviderTemplateExists    = errors.New("an LLM provider template with this handle already exists")
	// ErrLLMProviderTemplateReadOnly: built-in templates ship with the server and cannot be changed, deleted or shadowed.
	ErrLLMProviderTemplateReadOnly = errors.New("built-in LLM provider templates are read-only")
	// ErrLLMProviderTemplateInUse: a template LLM providers use cannot be deleted.
	ErrLLMProviderTemplateInUse = errors.New("the LLM provider template is in use")
	ErrLLMProviderNotFound      = errors.New("LLM provider not found")
	ErrLLMProviderExists        = errors.New("an LLM provider with this handle already exists")
	ErrMCPServerNotFound        = errors.New("MCP server not found")
	ErrMCPServerExists          = errors.New("an MCP server with this handle already exists")
	// ErrLLMProviderUsedByModels: a provider a Model targets cannot be deleted.
	ErrLLMProviderUsedByModels = errors.New("the LLM provider is a target of Models")
	ErrModelNotFound           = errors.New("model not found")
	ErrModelExists             = errors.New("a model with this handle already exists")
	// ErrModelNameInUse: another Model of the organization already has the modelName clients send.
	ErrModelNameInUse        = errors.New("another model has this modelName")
	ErrModelEndpointNotFound = errors.New("model endpoint not found")
	ErrModelEndpointExists   = errors.New("a model endpoint with this handle already exists")
	// ErrModelEndpointContextTaken: another endpoint of the organization serves at the context.
	ErrModelEndpointContextTaken = errors.New("another model endpoint has this context")
	// ErrModelEndpointBuiltIn: the built-in `openai` endpoint cannot be created, changed or deleted.
	ErrModelEndpointBuiltIn = errors.New("the built-in model endpoint openai is read-only")
	// ErrModelEndpointInUse: an endpoint Models name cannot be deleted.
	ErrModelEndpointInUse    = errors.New("the model endpoint is used by Models")
	ErrMCPServerProjectFixed = errors.New("an MCP server's project-id annotation cannot change")
	// ErrStaleUpdate means the resource changed after the caller read it, so an update built from that read was
	// not applied. Only callers that send the revision they read get it; read again and retry.
	ErrStaleUpdate = errors.New("the resource changed since it was read")
	// The answers of an MCP server probe that are the server's, or the probe limit's, not the caller's input.
	ErrMCPServerUnreachable   = errors.New("MCP server URL is unreachable")
	ErrMCPServerUnauthorized  = errors.New("MCP server unauthorized")
	ErrMCPResponseTooLarge    = errors.New("MCP response body too large")
	ErrTooManyMCPServerProbes = errors.New("too many MCP server probes in progress")

	// ErrResourceBeingDeleted is returned when a create collides with a same-named
	// resource that has been deleted but is still waiting on its cleanup finalizer.
	// It deliberately does not wrap ErrConflict: callers that recover from a conflict
	// by updating the existing object must not do so against one that is going away.
	ErrResourceBeingDeleted = errors.New("a resource with this name is still being deleted")

	// ErrAgentIdentityConflict is returned when another agent of the organization
	// has an identity from the same issuer that one token could also match: two
	// agents' identities from the same issuer conflict when their values agree on
	// every claim both name; identities with no claim in common always conflict.
	// Maps to 409.
	ErrAgentIdentityConflict = errors.New("another agent already uses this identity")
	// ErrAgentAccessDecidedByIdP is returned when the control plane is asked to issue or
	// retry credentials for an agent whose identity source is trusted_idp: its
	// identity provider decides its access. Maps to 409.
	ErrAgentAccessDecidedByIdP = errors.New("the agent's access is decided by its identity provider; the control plane issues no credentials for it")
	// ErrAgentHasACPCredentials is returned when an identity from a trusted
	// identity provider is set on an agent with control-plane-issued
	// identities whose clients and secrets would otherwise stay live. Maps to 409.
	ErrAgentHasACPCredentials = errors.New("this agent has a control-plane identity; create a new agent with a trusted identity provider instead")
	// ErrAgentIDProviderChanged is returned when an agent identity is saved and, in the same transaction,
	// no identity provider enabled for AgentID matches it any more: its issuer or claims changed, or it was
	// turned off or deleted, after the request was checked. Maps to 409.
	ErrAgentIDProviderChanged = errors.New("the identity provider for AgentID changed; reload and try again")

	ErrInvalidAdapterType   = errors.New("invalid adapter type")
	ErrGatewayUnreachable   = errors.New("gateway unreachable")
	ErrInvalidGatewayConfig = errors.New("invalid gateway configuration")

	// Identity provider errors
	ErrIdentityProviderNotFound    = errors.New("identity provider not found")                                            // 404
	ErrIdentityProviderHandleTaken = errors.New("an identity provider with that name already exists in the organization") // 409
	// ErrIdentityProviderImmutable classifies a change to something fixed when the identity provider was created
	// (its type). Maps to 409.
	ErrIdentityProviderImmutable = errors.New("identity provider property is fixed at creation")
	// ErrIdentityProviderHasOAuth2Keys refuses deleting an identity provider that OAuth2 keys still belong to. Maps to 409.
	ErrIdentityProviderHasOAuth2Keys = errors.New("identity provider has OAuth2 keys")
	// ErrIdentityProviderRegistrationInUse refuses moving the registration endpoint of an identity provider
	// OAuth2 keys belong to: their clients are addressed through it. Maps to 409.
	ErrIdentityProviderRegistrationInUse = errors.New("identity provider registration endpoint is in use")

	// OAuth2 key errors
	ErrOAuth2KeyNotFound    = errors.New("OAuth2 key not found")                                            // 404
	ErrOAuth2KeyHandleTaken = errors.New("an OAuth2 key with that name already exists in the organization") // 409
	// ErrOAuth2KeyImmutable refuses changing what is fixed when a key is created: its identity provider,
	// or a recorded client's consumer key. Maps to 409.
	ErrOAuth2KeyImmutable   = errors.New("OAuth2 key property is fixed at creation")
	ErrOAuth2KeyClientTaken = errors.New("an OAuth2 key for that client already exists for the identity provider") // 409
	// ErrOAuth2KeyCannotGetToken classifies a key whose client cannot get a usable token here; the
	// error's message says why. Maps to 409.
	ErrOAuth2KeyCannotGetToken = errors.New("the OAuth2 key cannot get a token here")

	// ErrEnvironmentHasNoGateway is returned when an API agent would be created, built, deployed or
	// promoted into an environment with no ingress gateway. Maps to 409.
	ErrEnvironmentHasNoGateway = errors.New("environment has no ingress gateway")

	// LLM Provider-related errors
	ErrProviderNotFound       = errors.New("provider not found")
	ErrProviderAlreadyExists  = errors.New("provider already exists")
	ErrProviderHasDeployments = errors.New("provider has active deployments")
	ErrDeploymentFailed       = errors.New("deployment failed")
	ErrPolicyNotSupported     = errors.New("policy not supported by gateway")
	ErrInvalidProviderConfig  = errors.New("invalid provider configuration")

	// API Platform integration errors
	ErrHandleExists             = errors.New("handle already exists")
	ErrGatewayHasAssociatedAPIs = errors.New("gateway has associated APIs")
	ErrDevPortalNotFound        = errors.New("devportal not found")
	ErrAPIAlreadyPublished      = errors.New("api is already published to devportal")
	ErrAPIPublicationNotFound   = errors.New("api publication not found")

	// ErrOrphanedAgentConfigsExist is returned when an agent is created with the name of a
	// previously deleted agent whose configuration rows survived, because revoking their LLM
	// proxy credentials failed. Configurations are keyed by agent name, so letting the create
	// through would silently hand the new agent the old agent's un-rotated credential. Maps to 409.
	ErrOrphanedAgentConfigsExist = errors.New("configurations from a previously deleted agent with this name have not been fully revoked")

	ErrSecretPathConflict = errors.New("secret path is owned by another system")
)

// Project-scoped MCP proxy errors.
var (
	// ErrMCPProxyCreateNotPermitted means the caller may update project proxies but not
	// create one, and the upsert would have created it (403 on the project routes).
	ErrMCPProxyCreateNotPermitted = errors.New("not permitted to create MCP proxies")
	// ErrMCPUpstreamNotReady means the proxy's source component has no reachable endpoint in the
	// environment yet (409 UPSTREAM_NOT_READY); nothing was stored.
	ErrMCPUpstreamNotReady = errors.New("the source component is not deployed in this environment yet")
	// ErrMCPProxyEnvironmentNotBound means the proxy has no binding in the environment (404).
	ErrMCPProxyEnvironmentNotBound = errors.New("MCP proxy is not bound to this environment")
	// ErrMCPJWTSecurityNotAvailable is the phase-1 refusal of jwt security (400).
	ErrMCPJWTSecurityNotAvailable = errors.New("jwt security is not available yet")
	// ErrMCPAmbiguousGateway means the binding's environment has more than one egress gateway and the
	// request named none (400 AMBIGUOUS_GATEWAY on the project binding routes).
	ErrMCPAmbiguousGateway = errors.New("the environment has more than one egress gateway; specify gatewayId")
)

// RefusalError is a request refused because of the current state of a resource rather than its shape. Error is
// the message shown to the caller; errors.Is matches the classification.
type RefusalError struct {
	Sentinel error
	Message  string
}

func (e *RefusalError) Error() string { return e.Message }
func (e *RefusalError) Unwrap() error { return e.Sentinel }

// AgentIDInUseMessage says why an identity provider's AgentID settings are locked.
const AgentIDInUseMessage = "Agents have an identity from this identity provider, so its issuer and " +
	"agent identity claims cannot change or be removed, and it cannot be deleted. Delete those agents first."

// AgentIDProviderTakenMessage says which identity provider already has AgentID.
func AgentIDProviderTakenMessage(name string) string {
	return name + " is already used for AgentID. Only one identity provider can be used for AgentID."
}
