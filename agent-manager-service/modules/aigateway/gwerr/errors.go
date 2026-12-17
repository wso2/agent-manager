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

// Package gwerr holds the AI Gateway's error sentinels and error codes.
package gwerr

import "errors"

const (
	// ErrCodeProjectOwned: an org route tried to mutate a project-scoped MCP proxy.
	ErrCodeProjectOwned = "PROJECT_OWNED"
	// ErrCodeMCPServerOwned: a delete targeted an MCP server's proxy, which goes with its server.
	ErrCodeMCPServerOwned = "MCP_SERVER_OWNED"
	// ErrCodeContextInUse: an artifact's gateway context overlaps another artifact's on that gateway.
	ErrCodeContextInUse            = "CONTEXT_IN_USE"
	ErrCodeGatewayEnvironmentFixed = "GATEWAY_ENVIRONMENT_FIXED"
	ErrCodeOrganizationNotFound    = "ORGANIZATION_NOT_FOUND"
	ErrCodeProjectNotFound         = "PROJECT_NOT_FOUND"
	ErrCodeAgentNotFound           = "AGENT_NOT_FOUND"
	ErrCodeEnvironmentNotFound     = "ENVIRONMENT_NOT_FOUND"
	// ErrCodeTemplateReadOnly: a built-in LLM provider template's gateway settings cannot be changed.
	ErrCodeTemplateReadOnly = "TEMPLATE_READ_ONLY"
	// ErrCodeMCPProxyIssuerNotApplied: an issuer change was saved but the gateway has not applied it yet.
	ErrCodeMCPProxyIssuerNotApplied = "MCP_PROXY_ISSUER_NOT_APPLIED"
	// ErrCodeMCPProxyIssuerSaved: an issuer change was saved and applied, but the response could not be built.
	ErrCodeMCPProxyIssuerSaved = "MCP_PROXY_ISSUER_SAVED"
	// ErrCodeArtifactReadOnly: a runtime operation was attempted on a gateway-created artifact.
	ErrCodeArtifactReadOnly = "ARTIFACT_READ_ONLY"
	// ErrCodeArtifactDeployed: a gateway-created artifact is still deployed on its gateway.
	ErrCodeArtifactDeployed = "ARTIFACT_DEPLOYED"

	// Budget errors
	ErrCodeReferenceNotFound   = "REFERENCE_NOT_FOUND"
	ErrCodeUnsupportedConsumer = "UNSUPPORTED_CONSUMER"
	ErrCodeInvalidExpression   = "INVALID_EXPRESSION"
	ErrCodeBudgetAlreadyExists = "BUDGET_ALREADY_EXISTS"
	ErrCodeBudgetNameRepeated  = "BUDGET_NAME_REPEATED"
	ErrCodeBudgetNotFound      = "BUDGET_NOT_FOUND"
	ErrCodeInvalidCSV          = "INVALID_CSV"
	ErrCodeInvalidPricing      = "INVALID_PRICING"
	ErrCodeChannelNotAvailable = "CHANNEL_NOT_AVAILABLE"
)

// Budget errors. A refused budget request wraps one of them, which sets its status: 409
// for ErrBudgetConflict, 404 for ErrBudgetNotFound, 400 for ErrBudgetInvalid.
var (
	ErrBudgetAlreadyExists = errors.New("budget already exists")
	ErrBudgetNotFound      = errors.New("budget not found")
	ErrBudgetConflict      = errors.New("budget conflict")
	ErrBudgetInvalid       = errors.New("invalid budget")
)

// The core resources a gateway route addresses by name, when they do not
// exist.
var (
	ErrOrganizationNotFound = errors.New("organization not found")
	ErrProjectNotFound      = errors.New("project not found")
	ErrAgentNotFound        = errors.New("agent not found")
	ErrEnvironmentNotFound  = errors.New("environment not found")
)

var (
	ErrAgentCardNotFound             = errors.New("agent card not found")
	ErrAgentNotDeployedInEnvironment = errors.New("agent is not deployed in this environment")
	ErrAgentNotA2A                   = errors.New("agent is not an A2A agent")
	ErrAgentCardSourceNotExternal    = errors.New("a card source can be set only for external agents")
	ErrEnvironmentNotProxied         = errors.New("the environment does not route this agent through its gateway")
	ErrA2AProxyAgentNotExternal      = errors.New("only external agents can be routed through the gateway")
	// ErrA2AProxyExists refuses creating a proxy for an agent that already has one. Maps to 409.
	ErrA2AProxyExists          = errors.New("the agent already has an A2A proxy")
	ErrA2AProxyNeedsCardSource = errors.New("register the agent's card URL for this environment before routing it through the gateway")
	ErrA2ACardURLNotProxyable  = errors.New("the card URL cannot be routed through the gateway")
	ErrInvalidUpstreamAuth     = errors.New("invalid upstream auth")
	// ErrA2AProxyUpstreamAuthNeedsHTTPS keeps a stored upstream credential off an origin that would receive it in cleartext. Maps to 400.
	ErrA2AProxyUpstreamAuthNeedsHTTPS = errors.New("the card URL must use https before an upstream credential can be stored, as the gateway would otherwise send it in cleartext")
	ErrScopeNotFound                  = errors.New("scope not found")
	ErrMCPProxyIssuerNotFound         = errors.New("MCP proxy issuer not found")
	// ErrMCPProxyIssuerNotApplied wraps the failure to re-emit the proxy after an issuer change that committed. The
	// change is stored; redeploying the proxy applies it. Maps to 500 with its own code.
	ErrMCPProxyIssuerNotApplied = errors.New("the MCP proxy issuer change was saved but the gateway has not applied it yet")
	// ErrMCPProxyIssuerSaved wraps the failure to build the response of an issuer write that committed and was applied.
	// The change is stored; reading the issuer returns it. Maps to 500 with its own code.
	ErrMCPProxyIssuerSaved = errors.New("the MCP proxy issuer change was saved, but its response could not be built")
	// ErrAPIKeyNotFound means the owner has no API key of that name. Maps to 404.
	ErrAPIKeyNotFound = errors.New("API key not found")
	// ErrA2AProxyOriginChangeNeedsAuthReset keeps a stored upstream secret from following the card URL to another origin. Maps to 409.
	ErrA2AProxyOriginChangeNeedsAuthReset = errors.New(
		"the stored upstream credential would be sent to the new card URL's origin; clear the upstream auth before moving the card to another origin, then enter it again",
	)
	// Gateway-related errors
	ErrGatewayNotFound = errors.New("gateway not found")
	// ErrGatewayManaged is a change to a managed gateway, which the platform runs and the organization only reads.
	ErrGatewayManaged           = errors.New("a managed gateway is read-only")
	ErrGatewayTokenLimitReached = errors.New("maximum 2 active tokens allowed. Revoke old tokens before rotating") // 409: rotating would exceed two active tokens
	ErrGatewayTokenNotFound     = errors.New("gateway token not found")                                            // 404: an unknown token, or a token of another gateway
	ErrGatewayAlreadyExists     = errors.New("gateway already exists")
	// ErrGatewayIngressCapExceeded is returned when assigning an ingress-capable gateway to
	// an environment that already has one. Maps to 409.
	ErrGatewayIngressCapExceeded = errors.New("environment already has an ingress gateway")
	// ErrGatewayEnvironmentFixed is returned when registering or assigning a gateway would map it
	// to a second environment. Maps to 409.
	ErrGatewayEnvironmentFixed = errors.New("gateway already serves another environment")
	// ErrGatewayServesEnvironment is returned when unmapping a gateway from an environment whose
	// agents, MCP proxies or LLM proxies are still placed on it. Maps to 409.
	ErrGatewayServesEnvironment = errors.New("gateway still serves the environment's artifacts")
	ErrDeploymentNotFound       = errors.New("deployment not found")
	// ErrSystemTemplateImmutable: a built-in template's gateway settings ship with the module. Maps to 409.
	ErrSystemTemplateImmutable     = errors.New("built-in LLM provider templates' gateway settings cannot be changed")
	ErrGatewayHasDeployments       = errors.New("cannot delete gateway: it has active API deployments. Please undeploy all APIs before deleting the gateway")
	ErrAPINotFound                 = errors.New("API not found")
	ErrDeploymentNotActive         = errors.New("deployment not active")
	ErrLLMProviderTemplateNotFound = errors.New("LLM provider template not found")
	ErrLLMProviderNotFound         = errors.New("LLM provider not found")
	ErrLLMProviderExists           = errors.New("LLM provider already exists")
	ErrLLMProviderUsedByBudgets    = errors.New("cannot delete LLM provider: budgets limit spend on it")
	ErrLLMProxyNotFound            = errors.New("LLM proxy not found")
	ErrLLMProxyExists              = errors.New("LLM proxy already exists")
	ErrLLMProxyManagedByAMS        = errors.New("this LLM proxy is managed by an agent or monitor; change the agent's or monitor's LLM configuration instead")
	ErrMCPProxyNotFound            = errors.New("MCP proxy not found")
	// ErrAgentArtifactNotFound means no active Agent deployment exists for this
	// artifact on this gateway.
	ErrAgentArtifactNotFound = errors.New("agent artifact not found")
	// ErrGatewaySecretNotFound means no artifact deployed to the gateway refers to the secret handle it asked for,
	// or the gateway doesn't take secrets by reference.
	ErrGatewaySecretNotFound     = errors.New("secret not found for this gateway")
	ErrMCPProxyExists            = errors.New("MCP proxy already exists")
	ErrMCPProxyHasMappings       = errors.New("cannot delete MCP proxy: it has associated MCP proxy mappings. Please delete all mappings before deleting the proxy")
	ErrMCPEnvAlreadyBound        = errors.New("environment is already assigned to another endpoint in this MCP proxy")
	ErrDeploymentIsDeployed      = errors.New("deployment is currently deployed")
	ErrDeploymentAlreadyDeployed = errors.New("deployment already deployed")
	ErrGatewayIDMismatch         = errors.New("gateway ID mismatch")
	ErrDeploymentBaseNotCurrent  = errors.New(`base must be omitted or "current"; ` +
		"redeploy an earlier deployment with POST .../deployments/restore?deploymentId=<id>&gatewayId=<gatewayId>")
	ErrDeploymentGatewayIDRequired = errors.New("deployment gateway ID required")
	ErrInvalidDeploymentStatus     = errors.New("invalid deployment status")
	ErrArtifactNotFound            = errors.New("artifact not found")
	ErrArtifactExists              = errors.New("artifact already exists")
	// Agent Configuration errors
	ErrAgentConfigNotFound      = errors.New("agent configuration not found")
	ErrAgentConfigAlreadyExists = errors.New("agent configuration already exists for this agent")
	// ErrAgentConfigNotExternal is returned when a user-managed API key action
	// (create/rotate/revoke) is attempted against a configuration whose agent is
	// managed/internal. Only external agents own their proxy API keys; managed
	// agents have the platform inject them, so user-managed actions are rejected.
	ErrAgentConfigNotExternal = errors.New("API key management is only available for external agents")
	// ErrMCPProxyHandleInUse means the handle belongs to an org-level proxy, another
	// project's proxy, or another artifact (409 HANDLE_IN_USE).
	ErrMCPProxyHandleInUse = errors.New("MCP proxy handle already in use")
	// ErrMCPProxyProjectOwned means an update or scope change targeted a project's proxy
	// (409 PROJECT_OWNED). A project's proxy can be read, listed and deleted, but not changed.
	ErrMCPProxyProjectOwned = errors.New("a project's MCP proxy cannot be changed, only read or deleted")
	// ErrMCPProxyServerOwned means a delete targeted the proxy of an MCP server (409 MCP_SERVER_OWNED): it is
	// deleted with its server.
	ErrMCPProxyServerOwned = errors.New("the MCP proxy belongs to an MCP server and is deleted with it")
	// ErrMCPProbeBusy means the caller has too many MCP server reads in progress to fetch a URL proxy's tools (429).
	ErrMCPProbeBusy = errors.New("too many MCP server reads in progress; try again shortly")
	// ErrMCPProxySourceAgentExists means a delete targeted a project's proxy while the agent whose
	// MCP endpoint it exposes still exists (409): deleting it would take the agent's endpoint off
	// the gateways, and nothing would put it back.
	ErrMCPProxySourceAgentExists = errors.New("cannot delete the MCP proxy: it exposes the MCP endpoint of an agent that still exists. Delete the agent first")
	// ErrContextInUse means an artifact's gateway context, of any kind, equals, contains or sits under another
	// artifact's context on the same vhost of the gateway (409 CONTEXT_IN_USE).
	ErrContextInUse = errors.New("the context is already in use on the gateway")
	// ErrMCPContextInUse is ErrContextInUse, under the name the MCP proxy routes have used for it.
	ErrMCPContextInUse = ErrContextInUse
)

var (
	// ErrArtifactReadOnly is returned for a runtime change to an artifact a gateway created. Maps to 403.
	ErrArtifactReadOnly = errors.New("the artifact was created on a gateway, which manages its runtime configuration")
	// ErrArtifactDeployed is returned when deleting a gateway-created artifact that is still deployed. Maps to 409.
	ErrArtifactDeployed = errors.New("the artifact is still deployed on the gateway that created it; remove it there first")
)
