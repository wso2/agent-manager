// Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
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

package utils

import (
	"errors"
	"fmt"
	"time"
)

// ValidationError represents a validation error with both user-friendly message and technical details.
// Use this when you need to communicate errors to both end-users (via Message) and developers (via Reason).
type ValidationError struct {
	// Message is a user-friendly error message suitable for display in UI.
	// Should be clear, non-technical, and actionable.
	// Example: "Please provide a valid schema path starting with /"
	Message string

	// Reason contains technical details for debugging.
	// Can include field names, specific validation rules, etc.
	// Example: "inputInterface.schema.path is required and must start with /"
	Reason string

	// sentinel, when set, is the classification error this failure also matches
	// under errors.Is — so a check like errors.Is(err, ErrInvalidInput) still
	// recognises a ValidationError raised in place of a wrapped sentinel.
	// Unexported so a constructor is the only way to set it.
	sentinel error
}

// Error implements the error interface, returning the technical reason for logging.
func (e *ValidationError) Error() string {
	return e.Reason
}

// Unwrap exposes the classification sentinel to errors.Is/errors.As.
func (e *ValidationError) Unwrap() error {
	return e.sentinel
}

// NewValidationError creates a new ValidationError with user-friendly message and technical reason.
func NewValidationError(message, reason string) *ValidationError {
	return &ValidationError{Message: message, Reason: reason, sentinel: nil}
}

// NewInvalidInputError is NewValidationError for a failure that must also keep
// matching ErrInvalidInput under errors.Is, so callers that route on the
// sentinel keep working while the UI gets the short Message instead of the
// whole technical string.
//
// The sentinel is fixed rather than a parameter because every ValidationError
// is rendered as 400 by WriteValidationErrorResponse — pairing one with a
// not-found or conflict sentinel would still answer 400.
func NewInvalidInputError(message, reason string) *ValidationError {
	return &ValidationError{Message: message, Reason: reason, sentinel: ErrInvalidInput}
}

// NewValidationErrorf creates a new ValidationError with formatted reason string.
// The message should be user-friendly, while reasonFmt is for technical details.
func NewValidationErrorf(message, reasonFmt string, args ...interface{}) *ValidationError {
	return NewValidationError(message, fmt.Sprintf(reasonFmt, args...))
}

// IsValidationError checks if an error is a ValidationError and returns it.
// Returns nil if the error is not a ValidationError.
func IsValidationError(err error) *ValidationError {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve
	}
	return nil
}

// ErrEntitlementDenied is returned when the organization's subscription does
// not allow a create. Maps to 402.
var ErrEntitlementDenied = errors.New("not allowed by the organization's subscription")

// EntitlementDeniedError carries the user-facing reason a subscription refused
// a create, and matches ErrEntitlementDenied under errors.Is.
type EntitlementDeniedError struct {
	// Message is shown to the user, e.g. which limit was reached and how to raise it.
	Message string
}

// Error implements the error interface, returning the user-facing message.
func (e *EntitlementDeniedError) Error() string {
	return e.Message
}

// Unwrap exposes ErrEntitlementDenied to errors.Is.
func (e *EntitlementDeniedError) Unwrap() error {
	return ErrEntitlementDenied
}

// ShadowScanPartError is a refused part of a scan's results, with a plain
// message for the user. It matches ErrShadowScanPartMismatch or
// ErrShadowScanPartConflict under errors.Is.
type ShadowScanPartError struct {
	Sentinel error
	Message  string
}

// Error returns the message for the user.
func (e *ShadowScanPartError) Error() string { return e.Message }

// Unwrap exposes the sentinel to errors.Is.
func (e *ShadowScanPartError) Unwrap() error { return e.Sentinel }

// ShadowLimitError is a Shadow Agent Discovery request refused by a limit of
// its organization, with a plain message for the user that names the limit.
// It matches its sentinel under errors.Is.
type ShadowLimitError struct {
	Sentinel error
	Message  string
	// RetryAfter is how long until the limit lets the request through, for a
	// limit that waiting lifts; zero otherwise.
	RetryAfter time.Duration
}

// Error returns the message for the user.
func (e *ShadowLimitError) Error() string { return e.Message }

// Unwrap exposes the sentinel to errors.Is.
func (e *ShadowLimitError) Unwrap() error { return e.Sentinel }

var (
	// Resource not found errors
	ErrProjectNotFound               = errors.New("project not found")
	ErrAgentAlreadyExists            = errors.New("agent already exists")
	ErrAgentNotFound                 = errors.New("agent not found")
	ErrAgentCardNotFound             = errors.New("agent card not found")
	ErrAgentNotDeployedInEnvironment = errors.New("agent is not deployed in this environment")
	ErrAgentNotA2A                   = errors.New("agent is not an A2A agent")
	ErrAgentCardSourceNotExternal    = errors.New("a card source can be set only for external agents")
	ErrEnvironmentNotProxied         = errors.New("the environment does not route this agent through its gateway")
	ErrA2AProxyAgentNotExternal      = errors.New("only external agents can be routed through the gateway")
	ErrA2AProxyNeedsCardSource       = errors.New("register the agent's card URL for this environment before routing it through the gateway")
	ErrA2ACardURLNotProxyable        = errors.New("the card URL cannot be routed through the gateway")
	ErrInvalidUpstreamAuth           = errors.New("invalid upstream auth")
	// ErrA2AProxyUpstreamAuthNeedsHTTPS keeps a stored upstream credential off an origin that would receive it in cleartext. Maps to 400.
	ErrA2AProxyUpstreamAuthNeedsHTTPS = errors.New("the card URL must use https before an upstream credential can be stored, as the gateway would otherwise send it in cleartext")
	ErrTraitNotFound                  = errors.New("trait not found")
	ErrOrganizationNotFound           = errors.New("organization not found")
	ErrBuildNotFound                  = errors.New("build not found")
	ErrEnvironmentNotFound            = errors.New("environment not found")
	ErrAgentIdentityNotProvisioned    = errors.New("agent identity not yet provisioned for this environment")
	// ErrAgentIdentityRetryNotAllowed is returned when a retry is requested for
	// a binding whose current status is not failed. Maps to 409.
	ErrAgentIdentityRetryNotAllowed    = errors.New("agent identity binding is not in a failed state and cannot be retried")
	ErrOrganizationAlreadyExists       = errors.New("organization already exists")
	ErrProjectAlreadyExists            = errors.New("project already exists")
	ErrDeploymentPipelineAlreadyExists = errors.New("deployment pipeline already exists")
	ErrDeploymentPipelineNotFound      = errors.New("deployment pipeline not found")
	ErrDeploymentPipelineInUse         = errors.New("deployment pipeline is referenced by one or more projects")
	ErrDeploymentInProgress            = errors.New("a deployment is already in progress")
	// ErrPromotionNeedsRedeploy reports that the source environment's release was built before
	// the agent API key moved to env vars and the target has no key path of its own. Promoting
	// it would give the target the first environment's key, so the agent has to be deployed
	// again and promoted through to the source first. Maps to 409.
	ErrPromotionNeedsRedeploy = errors.New("the agent must be deployed again before this promotion")
	// ErrBuildInProgress is returned when agent configuration is created/updated
	// while a build is running. Argo Workflows resolves workflow.parameters once
	// at WorkflowRun submission, so a config change written to the Component CR
	// after that point is never picked up by the in-flight build. Maps to 409.
	ErrBuildInProgress            = errors.New("a build is already in progress for this agent")
	ErrProjectHasAssociatedAgents = errors.New("project has associated agents")
	// ErrComponentNotReconcilable reports that OpenChoreo cannot reconcile the agent's Component,
	// so a deploy or promote would be silently discarded: the writes land on the Component and
	// Workload, but no new ComponentRelease is cut, so the pods restart on the previous snapshot
	// with the old image and env. Both operations are refused up front rather than reporting a
	// success that did nothing. The wording says "deployed" for both, since a promote is the
	// deploy of an existing release into the next environment.
	ErrComponentNotReconcilable       = errors.New("agent cannot be deployed in its current state")
	ErrMonitorNotFound                = errors.New("monitor not found")
	ErrMonitorAlreadyExists           = errors.New("monitor already exists")
	ErrMonitorRunNotFound             = errors.New("monitor run not found")
	ErrMonitorAlreadyStopped          = errors.New("monitor already stopped")
	ErrMonitorAlreadyActive           = errors.New("monitor already active")
	ErrEventDestinationNotFound       = errors.New("event destination not found")
	ErrEventDestinationInUse          = errors.New("event destination is used by one or more subscriptions")
	ErrEventDestinationNameTaken      = errors.New("an event destination with this name already exists")
	ErrEventDestinationLimitReached   = errors.New("event destination limit reached")
	ErrEventSubscriptionNotFound      = errors.New("event subscription not found")
	ErrEvaluatorNotFound              = errors.New("evaluator not found")
	ErrCustomEvaluatorNotFound        = errors.New("custom evaluator not found")
	ErrCustomEvaluatorAlreadyExists   = errors.New("custom evaluator already exists")
	ErrCustomEvaluatorIdentifierTaken = errors.New("evaluator identifier conflicts with a built-in evaluator")
	ErrCustomEvaluatorInUse           = errors.New("custom evaluator is referenced by one or more active monitors")
	ErrInvalidInput                   = errors.New("invalid input")
	ErrImmutableFieldChange           = errors.New("cannot change immutable field")
	ErrScopeNotFound                  = errors.New("scope not found")

	ErrShadowConnectionNotFound     = errors.New("shadow agent discovery connection not found")
	ErrShadowConnectionNameTaken    = errors.New("a connection with this name already exists")
	ErrShadowScanNotFound           = errors.New("shadow agent discovery scan not found")
	ErrShadowScanInProgress         = errors.New("a scan is already queued or running for this organization")
	ErrShadowNoConnections          = errors.New("no platform connection to scan")
	ErrShadowFindingNotFound        = errors.New("shadow agent finding not found")
	ErrShadowScanCommandUnavailable = errors.New("source code scans are not set up on this server")
	// ErrShadowScanCommandLimit is a scan command refused because its source,
	// or its organization, generated as many as it may this minute.
	ErrShadowScanCommandLimit = errors.New("too many scan commands")
	// ErrShadowSourceTestLimit is a connection test refused because its
	// source, or its organization, ran as many as it may this minute.
	ErrShadowSourceTestLimit = errors.New("too many source tests")
	// ErrShadowSourceTestBusy is a connection test refused because this
	// server process is running as many source tests as it may at once.
	// Maps to 503.
	ErrShadowSourceTestBusy   = errors.New("busy testing other sources")
	ErrShadowAlreadyOnboarded = errors.New("the agent is already onboarded")
	// ErrShadowInventoryUploadLimit is an inventory upload refused because its
	// organization uploaded as many as it may this hour. Maps to 429.
	ErrShadowInventoryUploadLimit = errors.New("too many inventory uploads")
	// ErrShadowResultUploadLimit is a scan results upload, or a publish,
	// refused because its organization made as many as it may this hour.
	// Maps to 429.
	ErrShadowResultUploadLimit = errors.New("too many scan result uploads")
	// ErrShadowScanLimit is a platform scan (Scan now) refused because its
	// organization started as many as it may this hour. Maps to 429.
	ErrShadowScanLimit = errors.New("too many scans")
	// ErrShadowStoredAgentsLimit is an inventory upload, or a scan results
	// upload or publish, refused because its organization stores as many
	// discovered agents as it may. Waiting does not help, so it maps to 409.
	ErrShadowStoredAgentsLimit = errors.New("too many stored discovered agents")
	// ErrShadowScanNotPending is a publish to, or a cancel of, a source code
	// scan that is no longer waiting for results: it was published already,
	// cancelled, or it expired (before pending scans stopped expiring).
	ErrShadowScanNotPending = errors.New("the scan is not waiting for results")
	// ErrShadowScanFinished is a cancel of a scan that has already finished:
	// it succeeded, was partial, or failed.
	ErrShadowScanFinished = errors.New("the scan has already finished")
	// ErrShadowScanActive is a delete of a scan that is pending, queued or
	// running: it must be cancelled first.
	ErrShadowScanActive = errors.New("the scan is still pending, queued or running; cancel it before deleting it")
	// ErrShadowConnectionScanActive is a delete of a connection that a queued
	// or running scan includes: the worker may hold its credential, so the
	// scan must be cancelled first. Maps to 409.
	ErrShadowConnectionScanActive = errors.New(
		"a scan that includes this source is queued or running; cancel the scan before deleting the source")
	// ErrShadowConnectionCredentialScanActive is an update of the credential
	// or endpoints of a connection that a queued or running scan includes: the
	// worker may hold the old ones, so the scan must be cancelled first. Maps
	// to 409.
	ErrShadowConnectionCredentialScanActive = errors.New(
		"a scan that includes this source is queued or running; cancel the scan before changing its credentials or endpoints")
	// ErrShadowScanNotRunning is a cloud scan's connection result saved after
	// the scan stopped running: the user cancelled it, or another worker took
	// it over.
	ErrShadowScanNotRunning = errors.New("the scan is no longer running")
	// ErrShadowScanTokenExpired is a publish with a scan token to a scan
	// created longer ago than a scan token lives: its own token has expired,
	// so its results file must be uploaded from the console.
	ErrShadowScanTokenExpired = errors.New(
		"the scan token of this scan has expired; upload the results file from the console")
	// ErrShadowScanSuperseded is a publish to a source code scan after a
	// newer scan of the same connection published its results.
	ErrShadowScanSuperseded = errors.New("a newer scan of this platform has already published results")
	// ErrShadowScanTokenNotForScan is a publish with a scan token that was
	// not issued for the scan it publishes to. Maps to 403.
	ErrShadowScanTokenNotForScan = errors.New("the scan token was not issued for this scan")
	// ErrShadowScanPartMismatch is a part of a scan's results that does not
	// match the parts received before: from another run, with another number
	// of parts, or listing other repositories. Maps to 400.
	ErrShadowScanPartMismatch = errors.New("the results do not match the parts of this scan received before")
	// ErrShadowScanPartConflict is a part of a scan's results received before
	// with a different body. Maps to 409.
	ErrShadowScanPartConflict = errors.New("this part of the scan was already uploaded with different results")
	// ErrA2AProxyOriginChangeNeedsAuthReset keeps a stored upstream secret from following the card URL to another origin. Maps to 409.
	ErrA2AProxyOriginChangeNeedsAuthReset = errors.New(
		"the stored upstream credential would be sent to the new card URL's origin; clear the upstream auth before moving the card to another origin, then enter it again",
	)

	// HTTP errors
	ErrBadRequest   = errors.New("bad request")
	ErrUnauthorized = errors.New("unauthorized")
	ErrForbidden    = errors.New("forbidden")
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")

	// Key manager errors
	ErrKeyManagerNotFound    = errors.New("key manager not found")                                           // 404
	ErrKeyManagerHandleTaken = errors.New("a key manager with that name already exists in the organization") // 409
	// ErrKeyManagerImmutable classifies a change to something fixed when the key manager was created
	// (its type). Maps to 409.
	ErrKeyManagerImmutable = errors.New("key manager property is fixed at creation")
	// ErrKeyManagerHasOAuth2Keys refuses deleting a key manager that OAuth2 keys still belong to. Maps to 409.
	ErrKeyManagerHasOAuth2Keys = errors.New("key manager has OAuth2 keys")
	// ErrKeyManagerRegistrationInUse refuses moving the registration endpoint of a key manager
	// OAuth2 keys belong to: their clients are addressed through it. Maps to 409.
	ErrKeyManagerRegistrationInUse = errors.New("key manager registration endpoint is in use")
	// ErrKeyManagerTokenEndpointInUse refuses moving the token endpoint of a key manager OAuth2 keys
	// belong to: developers send those clients' consumer secrets there. Maps to 409.
	ErrKeyManagerTokenEndpointInUse = errors.New("key manager token endpoint is in use")

	// OAuth2 key errors
	ErrOAuth2KeyNotFound    = errors.New("OAuth2 key not found")                                            // 404
	ErrOAuth2KeyHandleTaken = errors.New("an OAuth2 key with that name already exists in the organization") // 409
	// ErrOAuth2KeyImmutable refuses changing what is fixed when a key is created: its key manager,
	// or a recorded client's consumer key. Maps to 409.
	ErrOAuth2KeyImmutable   = errors.New("OAuth2 key property is fixed at creation")
	ErrOAuth2KeyClientTaken = errors.New("an OAuth2 key for that client already exists for the key manager") // 409
	// ErrOAuth2KeyCannotGetToken classifies a key whose client cannot get a usable token here; the
	// error's message says why. Maps to 409.
	ErrOAuth2KeyCannotGetToken = errors.New("the OAuth2 key cannot get a token here")
	// ErrOAuth2KeyLimitReached refuses a new OAuth2 key when the organization already has the most
	// it may have. Maps to 409.
	ErrOAuth2KeyLimitReached = errors.New("the organization has reached its OAuth2 key limit")
	// ErrResourceBeingDeleted is returned when a create collides with a same-named
	// resource that has been deleted but is still waiting on its cleanup finalizer.
	// It deliberately does not wrap ErrConflict: callers that recover from a conflict
	// by updating the existing object must not do so against one that is going away.
	ErrResourceBeingDeleted = errors.New("a resource with this name is still being deleted")

	// Server errors
	ErrInternalServerError = errors.New("internal server error")
	ErrServiceUnavailable  = errors.New("service unavailable")

	// Gateway-related errors
	ErrGatewayNotFound          = errors.New("gateway not found")
	ErrGatewayTokenLimitReached = errors.New("maximum 2 active tokens allowed. Revoke old tokens before rotating") // 409: rotating would exceed two active tokens
	ErrGatewayTokenNotFound     = errors.New("gateway token not found")                                            // 404: an unknown token, or a token of another gateway
	ErrGatewayAlreadyExists     = errors.New("gateway already exists")
	ErrInvalidAdapterType       = errors.New("invalid adapter type")
	ErrGatewayUnreachable       = errors.New("gateway unreachable")
	ErrInvalidGatewayConfig     = errors.New("invalid gateway configuration")
	ErrEnvironmentAlreadyExists = errors.New("environment already exists")
	ErrEnvironmentHasGateways   = errors.New("environment has associated gateways")
	ErrEnvironmentInUse         = errors.New("environment is referenced by one or more deployment pipelines")
	// ErrThunderHandleTaken is returned when a user-supplied env-Thunder URL handle
	// is already registered to a different (org, env) pair. Maps to 409.
	ErrThunderHandleTaken = errors.New("thunder url handle is already in use")
	// ErrInvalidThunderHandle is returned when a user-supplied env-Thunder URL
	// handle fails format validation. Maps to 400.
	ErrInvalidThunderHandle = errors.New("invalid thunder url handle")
	// ErrThunderHandleNotFound is returned when no env-Thunder URL handle has been
	// registered for an environment. Maps to 404.
	ErrThunderHandleNotFound = errors.New("thunder url handle not found")
	// ErrInvalidThunderURL is returned when a caller-supplied full env-Thunder
	// URL (the url registration path) fails shape or SSRF validation. Maps to 400.
	ErrInvalidThunderURL = errors.New("invalid thunder url")
	// ErrThunderURLTaken is returned when a caller-supplied full env-Thunder URL
	// is already registered to a different (org, env) pair. Maps to 409.
	ErrThunderURLTaken = errors.New("thunder url is already in use")
	// ErrThunderHandleAndURLBothSet is returned when a SetThunderURL request
	// supplies both handle and url — the two registration paths are mutually
	// exclusive. Maps to 400.
	ErrThunderHandleAndURLBothSet = errors.New("thunder url request must not set both handle and url")
	// ErrEnvThunderURLAlreadyClaimed is returned by EnvThunderURLRepository.Insert
	// when a DIFFERENT concurrent request already claimed the SAME (ouID, envName)
	// first — i.e. the (ou_id, env_name) unique constraint was violated, not the
	// thunder_handle one. Internal-only signal between the repository and
	// EnvironmentService.SetThunderURL: the service reacts by reading back the
	// row that won and adopting/rejecting it, exactly as it would for an
	// already-existing row seen up front — this never reaches a controller.
	ErrEnvThunderURLAlreadyClaimed = errors.New("env-thunder url already claimed by a concurrent request")

	// ErrGatewayIngressCapExceeded is returned when assigning an ingress-capable gateway to
	// an environment that already has one. Maps to 409.
	ErrGatewayIngressCapExceeded = errors.New("environment already has an ingress gateway")

	// ErrGatewayEnvironmentFixed is returned when registering or assigning a gateway would map it
	// to a second environment. Maps to 409.
	ErrGatewayEnvironmentFixed = errors.New("gateway already serves another environment")

	// ErrEnvironmentHasNoGateway is returned when an API agent would be created, built, deployed or
	// promoted into an environment with no ingress gateway. Maps to 409.
	ErrEnvironmentHasNoGateway = errors.New("environment has no ingress gateway")

	// ErrDeployEnvironmentMismatch is returned when a deploy expects another environment than the
	// deployment pipeline's first, the one it would land in. Maps to 409.
	ErrDeployEnvironmentMismatch = errors.New("the deployment pipeline's first environment is not the one expected")

	// ErrGatewayServesEnvironment is returned when unmapping a gateway from an environment whose
	// agents, MCP proxies or LLM proxies are still placed on it. Maps to 409.
	ErrGatewayServesEnvironment = errors.New("gateway still serves the environment's artifacts")

	// LLM Provider-related errors
	ErrProviderNotFound        = errors.New("provider not found")
	ErrProviderAlreadyExists   = errors.New("provider already exists")
	ErrProviderHasDeployments  = errors.New("provider has active deployments")
	ErrDeploymentNotFound      = errors.New("deployment not found")
	ErrDeploymentFailed        = errors.New("deployment failed")
	ErrPolicyNotSupported      = errors.New("policy not supported by gateway")
	ErrInvalidProviderConfig   = errors.New("invalid provider configuration")
	ErrSystemTemplateImmutable = errors.New("system templates cannot be modified or deleted")
	ErrSystemTemplateOverride  = errors.New("cannot create user template with same handle as system template")

	// API Platform integration errors
	ErrHandleExists                = errors.New("handle already exists")
	ErrGatewayHasAssociatedAPIs    = errors.New("gateway has associated APIs")
	ErrGatewayHasDeployments       = errors.New("cannot delete gateway: it has active API deployments. Please undeploy all APIs before deleting the gateway")
	ErrAPINotFound                 = errors.New("API not found")
	ErrDeploymentNotActive         = errors.New("deployment not active")
	ErrLLMProviderTemplateNotFound = errors.New("LLM provider template not found")
	ErrLLMProviderTemplateExists   = errors.New("LLM provider template already exists")
	ErrLLMProviderNotFound         = errors.New("LLM provider not found")
	ErrLLMProviderExists           = errors.New("LLM provider already exists")
	ErrLLMIdentityUnsupported      = errors.New("agent identity authentication is unavailable for LLM providers and proxies")
	ErrLLMProviderHasProxies       = errors.New("cannot delete LLM provider: it has associated LLM proxies. Please delete all proxies before deleting the provider")
	ErrLLMProviderUndeployFailed   = errors.New("cannot delete LLM provider: undeploying it from its gateways failed. Retry, or undeploy manually before deleting")
	ErrLLMProviderDeleteInProgress = errors.New("cannot delete LLM provider: a delete is already in progress for it")
	ErrLLMProviderBeingDeleted     = errors.New("cannot create LLM proxy: the LLM provider is being deleted")
	ErrLLMProxyNotFound            = errors.New("LLM proxy not found")
	ErrLLMProxyExists              = errors.New("LLM proxy already exists")
	ErrLLMProxyManagedByAMS        = errors.New("this LLM proxy is managed by an agent or monitor; change the agent's or monitor's LLM configuration instead")
	ErrMCPProxyNotFound            = errors.New("MCP proxy not found")
	// ErrAgentArtifactNotFound means no active Agent deployment exists for this
	// artifact on this gateway.
	ErrAgentArtifactNotFound     = errors.New("agent artifact not found")
	ErrMCPProxyExists            = errors.New("MCP proxy already exists")
	ErrMCPProxyHasMappings       = errors.New("cannot delete MCP proxy: it has associated MCP proxy mappings. Please delete all mappings before deleting the proxy")
	ErrMCPEnvAlreadyBound        = errors.New("environment is already assigned to another endpoint in this MCP proxy")
	ErrInvalidURL                = errors.New("invalid URL")
	ErrURLUnreachable            = errors.New("URL unreachable")
	ErrMCPServerUnauthorized     = errors.New("MCP server unauthorized")
	ErrMCPResponseTooLarge       = errors.New("MCP response body too large")
	ErrTooManyRequests           = errors.New("too many requests")
	ErrDeploymentIsDeployed      = errors.New("deployment is currently deployed")
	ErrDeploymentAlreadyDeployed = errors.New("deployment already deployed")
	ErrGatewayIDMismatch         = errors.New("gateway ID mismatch")
	ErrDeploymentBaseNotCurrent  = errors.New(`base must be omitted or "current"; ` +
		"redeploy an earlier deployment with POST .../deployments/restore?deploymentId=<id>&gatewayId=<gatewayId>")
	ErrDeploymentGatewayIDRequired = errors.New("deployment gateway ID required")
	ErrInvalidDeploymentStatus     = errors.New("invalid deployment status")
	ErrArtifactNotFound            = errors.New("artifact not found")
	ErrArtifactExists              = errors.New("artifact already exists")
	ErrDevPortalNotFound           = errors.New("devportal not found")
	ErrAPIAlreadyPublished         = errors.New("api is already published to devportal")
	ErrAPIPublicationNotFound      = errors.New("api publication not found")

	// Implementation status errors
	ErrNotImplemented = errors.New("not implemented")

	// Agent Configuration errors
	ErrAgentConfigNotFound      = errors.New("agent configuration not found")
	ErrAgentConfigAlreadyExists = errors.New("agent configuration already exists for this agent")
	// ErrOrphanedAgentConfigsExist is returned when an agent is created with the name of a
	// previously deleted agent whose configuration rows survived, because revoking their LLM
	// proxy credentials failed. Configurations are keyed by agent name, so letting the create
	// through would silently hand the new agent the old agent's un-rotated credential. Maps to 409.
	ErrOrphanedAgentConfigsExist = errors.New("configurations from a previously deleted agent with this name have not been fully revoked")
	// ErrAgentConfigNotExternal is returned when a user-managed API key action
	// (create/rotate/revoke) is attempted against a configuration whose agent is
	// managed/internal. Only external agents own their proxy API keys; managed
	// agents have the platform inject them, so user-managed actions are rejected.
	ErrAgentConfigNotExternal = errors.New("API key management is only available for external agents")

	// Secret management errors
	ErrWorkloadSecretSyncUnconfirmed = errors.New("workload secret sync could not be confirmed")
	ErrSecretPathConflict            = errors.New("secret path is owned by another system")

	// Git secret errors
	ErrGitSecretNotFound      = errors.New("git secret not found")
	ErrGitSecretAlreadyExists = errors.New("git secret already exists")
	ErrGitSecretInvalidType   = errors.New("invalid git secret type")

	// Agent Kind errors
	ErrAgentKindNotFound         = errors.New("agent kind not found")
	ErrAgentKindAlreadyExists    = errors.New("agent kind already exists")
	ErrAgentKindHasInstances     = errors.New("agent kind cannot be deleted while agents are instantiated from it")
	ErrAgentIsKindSource         = errors.New("agent cannot be deleted while it is the source of an agent kind")
	ErrKindVersionNotFound       = errors.New("agent kind version not found")
	ErrKindVersionAlreadyExists  = errors.New("agent kind version already exists")
	ErrBuildNotComplete          = errors.New("build must be completed before publishing as a kind")
	ErrMissingKindConfigValue    = errors.New("missing required configuration value for agent kind")
	ErrKindImageAlreadyPublished = errors.New("this build image is already published as a kind version")
	ErrSourceAgentNotFound       = errors.New("source agent not found; cannot publish a kind from a deleted agent")
)

// Project-scoped MCP proxy errors.
var (
	// ErrMCPProxyHandleInUse means the handle belongs to an org-level proxy, another
	// project's proxy, or another artifact (409 HANDLE_IN_USE on the project routes).
	ErrMCPProxyHandleInUse = errors.New("MCP proxy handle already in use")
	// ErrMCPProxyCreateNotPermitted means the caller may update project proxies but not
	// create one, and the upsert would have created it (403 on the project routes).
	ErrMCPProxyCreateNotPermitted = errors.New("not permitted to create MCP proxies")
	// ErrMCPProxyProjectOwned means an org-level mutation targeted a project-scoped proxy
	// (409 PROJECT_OWNED on the org routes). Project proxies change only via the project routes.
	ErrMCPProxyProjectOwned = errors.New("MCP proxy belongs to a project and can only be changed through the project routes")
	// ErrMCPUpstreamNotReady means the proxy's source component has no reachable endpoint in the
	// environment yet (409 UPSTREAM_NOT_READY); nothing was stored.
	ErrMCPUpstreamNotReady = errors.New("the source component is not deployed in this environment yet")
	// ErrMCPSourceComponentNotFound: a project MCP proxy's source component is not in the project, deleted
	// after the proxy was created for example. It wraps ErrInvalidInput, so it is a 400.
	ErrMCPSourceComponentNotFound = fmt.Errorf("%w: source component not found", ErrInvalidInput)
	// ErrContextInUse means an artifact's gateway context, of any kind, equals, contains or sits under another
	// artifact's context on the same vhost of the gateway (409 CONTEXT_IN_USE).
	ErrContextInUse = errors.New("the context is already in use on the gateway")
	// ErrMCPContextInUse is ErrContextInUse, under the name the MCP proxy routes have used for it.
	ErrMCPContextInUse = ErrContextInUse
	// ErrMCPProxyEnvironmentNotBound means the proxy has no binding in the environment (404).
	ErrMCPProxyEnvironmentNotBound = errors.New("MCP proxy is not bound to this environment")
	// ErrMCPJWTSecurityNotAvailable is the phase-1 refusal of jwt security (400).
	ErrMCPJWTSecurityNotAvailable = errors.New("jwt security is not available yet")
	// ErrMCPAmbiguousGateway means the binding's environment has more than one egress gateway and the
	// request named none (400 AMBIGUOUS_GATEWAY on the project binding routes).
	ErrMCPAmbiguousGateway = errors.New("the environment has more than one egress gateway; specify gatewayId")
	// ErrMCPAPIKeySecurityDisabled means a key was asked for on a project MCP proxy binding that is not secured with
	// an API key, so the gateway would never check it (409 API_KEY_SECURITY_DISABLED).
	ErrMCPAPIKeySecurityDisabled = errors.New("API key security is not enabled on this binding")
	// ErrMCPCapabilitiesGivenByCaller means discovery was asked for on a project MCP proxy binding whose caller gave
	// its capabilities, which AMS leaves alone (409 CAPABILITIES_GIVEN_BY_CALLER).
	ErrMCPCapabilitiesGivenByCaller = errors.New("the binding's capabilities were given by its caller")
	// ErrMCPAPIKeyNotFound means the binding has no API key of that name (404).
	ErrMCPAPIKeyNotFound = errors.New("API key not found")
	// ErrMCPAPIKeyExists means the binding already has an API key of that name (409 CONFLICT).
	ErrMCPAPIKeyExists = errors.New("an API key with this name already exists on the binding")
	// ErrAPIKeyNameTaken means an insert found the artifact already has an API key of that name: another request
	// claimed it between the caller's read and its write.
	ErrAPIKeyNameTaken = errors.New("API key name is already taken")
	// ErrAPIKeyChanged means a conditional replace found the API key changed or removed by another request since it
	// was read (409 CONFLICT).
	ErrAPIKeyChanged = errors.New("the API key was changed by another request; retry")
	// ErrMCPProxyURLChanged means a project MCP proxy's URL moved to another origin while a binding carrying an
	// upstream credential was being saved: the credential was given for the old origin (409 CONFLICT).
	// ErrMCPProxyBindingsChanged means a project MCP proxy's move to another origin found a binding with a stored
	// upstream credential that the request's resetBindingAuthFor does not name: the caller's view of the proxy's
	// bindings is out of date (409 CONFLICT).
	ErrMCPProxyBindingsChanged = errors.New("the MCP proxy has a binding this request does not cover; read it again and retry")
	ErrMCPProxyURLChanged      = errors.New("the MCP proxy's URL moved to another host while this binding was saved; read it again and retry")
)

// ErrAgentRegistryRequestLimit is an Agent Registry request refused because its
// organization made as many as it may this minute.
var ErrAgentRegistryRequestLimit = errors.New("too many agent registry requests")
