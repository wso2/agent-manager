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

import (
	"errors"
	"fmt"
	"strings"
)

const (
	// ErrCodeProjectOwned: an org route tried to mutate a project-scoped MCP proxy.
	ErrCodeProjectOwned = "PROJECT_OWNED"
	// ErrCodeContextInUse: an artifact's gateway context overlaps another artifact's on that gateway.
	ErrCodeContextInUse            = "CONTEXT_IN_USE"
	ErrCodeGatewayEnvironmentFixed = "GATEWAY_ENVIRONMENT_FIXED"
	ErrCodeOrganizationNotFound    = "ORGANIZATION_NOT_FOUND"
	ErrCodeProjectNotFound         = "PROJECT_NOT_FOUND"
	ErrCodeAgentNotFound           = "AGENT_NOT_FOUND"
	ErrCodeEnvironmentNotFound     = "ENVIRONMENT_NOT_FOUND"
	// ErrCodeIdentityProviderUnsupported: a custom identity provider was added to a gateway
	// whose identityProviderMode is UNSUPPORTED.
	ErrCodeIdentityProviderUnsupported = "IDENTITY_PROVIDER_UNSUPPORTED"
	// ErrCodeArtifactReadOnly: a runtime operation was attempted on a gateway-created artifact.
	ErrCodeArtifactReadOnly = "ARTIFACT_READ_ONLY"
	// ErrCodeHandleReserved: an artifact other than the default model endpoint was given its name.
	ErrCodeHandleReserved = "HANDLE_RESERVED"
	// ErrCodeArtifactDeployed: a gateway-created artifact is still deployed on its gateway.
	ErrCodeArtifactDeployed = "ARTIFACT_DEPLOYED"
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
	ErrA2AProxyNeedsCardSource       = errors.New("register the agent's card URL for this environment before routing it through the gateway")
	ErrA2ACardURLNotProxyable        = errors.New("the card URL cannot be routed through the gateway")
	ErrInvalidUpstreamAuth           = errors.New("invalid upstream auth")
	// ErrA2AProxyUpstreamAuthNeedsHTTPS keeps a stored upstream credential off an origin that would receive it in cleartext. Maps to 400.
	ErrA2AProxyUpstreamAuthNeedsHTTPS = errors.New("the card URL must use https before an upstream credential can be stored, as the gateway would otherwise send it in cleartext")
	ErrScopeNotFound                  = errors.New("scope not found")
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
	// ErrGatewayIdentityProviderUnsupported is returned when a custom identity provider is
	// added to a gateway that nothing applies one to (identityProviderMode UNSUPPORTED):
	// recording it would let agent OAuth accept an issuer the gateway rejects. Maps to 409.
	ErrGatewayIdentityProviderUnsupported = errors.New("custom identity providers can't be added to this gateway: its configuration is managed outside Agent Manager")
	// ErrGatewayServesEnvironment is returned when unmapping a gateway from an environment whose
	// agents, MCP proxies or LLM proxies are still placed on it. Maps to 409.
	ErrGatewayServesEnvironment = errors.New("gateway still serves the environment's artifacts")
	// ErrArtifactReadOnly is returned for a runtime operation on an artifact a gateway created. Maps to 403.
	ErrArtifactReadOnly = errors.New("the artifact was created on a gateway, which manages its runtime configuration")
	// ErrHandleReserved: names in an organization are unique across kinds, and `openai` is the default model
	// endpoint's, which every gateway provisions.
	ErrHandleReserved = errors.New(`the name "openai" is reserved for the default model endpoint; choose another name, such as "openai-prod"`)
	// ErrArtifactDeployed is returned when deleting a gateway-created artifact that is still deployed. Maps to 409.
	ErrArtifactDeployed            = errors.New("the artifact is still deployed on the gateway that created it; remove it there first")
	ErrDeploymentNotFound          = errors.New("deployment not found")
	ErrSystemTemplateImmutable     = errors.New("system templates cannot be modified or deleted")
	ErrSystemTemplateOverride      = errors.New("cannot create user template with same handle as system template")
	ErrGatewayHasDeployments       = errors.New("cannot delete gateway: it has active API deployments. Please undeploy all APIs before deleting the gateway")
	ErrAPINotFound                 = errors.New("API not found")
	ErrDeploymentNotActive         = errors.New("deployment not active")
	ErrLLMProviderTemplateNotFound = errors.New("LLM provider template not found")
	ErrLLMProviderTemplateExists   = errors.New("LLM provider template already exists")
	ErrLLMProviderTemplateInUse    = errors.New("cannot delete LLM provider template: LLM providers use it. Switch those providers to another template or delete them first")
	ErrLLMProviderNotFound         = errors.New("LLM provider not found")
	ErrLLMProviderExists           = errors.New("LLM provider already exists")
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
	// Agent Configuration errors
	ErrAgentConfigNotFound      = errors.New("agent configuration not found")
	ErrAgentConfigAlreadyExists = errors.New("agent configuration already exists for this agent")
	// ErrAgentConfigNotExternal is returned when a user-managed API key action
	// (create/rotate/revoke) is attempted against a configuration whose agent is
	// managed/internal. Only external agents own their proxy API keys; managed
	// agents have the platform inject them, so user-managed actions are rejected.
	ErrAgentConfigNotExternal = errors.New("API key management is only available for external agents")
	// ErrMCPProxyHandleInUse means the handle belongs to an org-level proxy, another
	// project's proxy, or another artifact (409 HANDLE_IN_USE on the project routes).
	ErrMCPProxyHandleInUse = errors.New("MCP proxy handle already in use")
	// ErrMCPProxyProjectOwned means an org-level mutation targeted a project-scoped proxy
	// (409 PROJECT_OWNED on the org routes). Project proxies change only via the project routes.
	ErrMCPProxyProjectOwned = errors.New("MCP proxy belongs to a project and can only be changed through the project routes")
	// ErrContextInUse means an artifact's gateway context, of any kind, equals, contains or sits under another
	// artifact's context on the same vhost of the gateway (409 CONTEXT_IN_USE).
	ErrContextInUse = errors.New("the context is already in use on the gateway")
	// ErrMCPContextInUse is ErrContextInUse, under the name the MCP proxy routes have used for it.
	ErrMCPContextInUse = ErrContextInUse
)

// Models and model endpoints.
var (
	ErrModelNotFound = errors.New("model not found")
	ErrModelExists   = errors.New("a model, provider or other gateway artifact already uses this id, or this name and version")
	// ErrModelNameInUse means another Model of the organization has the modelName clients send.
	ErrModelNameInUse = errors.New("another model in the organization already uses this modelName")
	// ErrModelInUse means an agent model configuration still uses the Model.
	ErrModelInUse = errors.New("the model is used by agent model configurations")
	// ErrEndpointKeyUncheckable means the model endpoint doesn't check API keys, so a key on it would authenticate
	// nothing.
	ErrEndpointKeyUncheckable = errors.New("the model endpoint doesn't check API keys; turn on its security first")
	// ErrModelNotOnGateway means a Model's provider or endpoint is not deployed on the gateway it is sent to.
	ErrModelNotOnGateway = errors.New("the gateway lacks something the model needs")
	// ErrModelProviderRouteClosed means a target provider is reached through its own route, and that route's access
	// control lets no request through, so the gateway would refuse the Model.
	ErrModelProviderRouteClosed = errors.New("a target provider's route lets no request through")
	// ErrModelNotDeployed means the Model is not deployed in the environment an agent uses it in.
	ErrModelNotDeployed = errors.New("the model is not deployed in this environment")

	ErrModelEndpointNotFound = errors.New("model endpoint not found")
	ErrModelEndpointExists   = errors.New("a model endpoint or other gateway artifact already uses this id, or this name and version")
	// ErrModelEndpointReserved means the request touches the reserved, gateway-provisioned endpoint.
	ErrModelEndpointReserved = errors.New("the openai model endpoint and its /openai/v1 context are reserved")
	// ErrModelEndpointInUse means a Model names the endpoint, or a change would stop it serving one.
	ErrModelEndpointInUse = errors.New("the model endpoint is used by models")
	// ErrModelEndpointUnservable means an endpoint change would leave the endpoint unable to serve Models that name
	// it (a removed transformer, an inbound format their providers can't be reached from). It can't be forced: the
	// Models would fail on the gateway. Fix the endpoint, or change those Models' targets or endpoints first.
	ErrModelEndpointUnservable = errors.New("the change would leave the model endpoint unable to serve models that name it")
	// ErrModelKeyAgentManaged means the Model key belongs to an agent's model configuration: it is rotated, revoked
	// and reissued from that configuration, not from the Model.
	ErrModelKeyAgentManaged = errors.New("the API key is managed by an agent's model configuration")
)

// BoundAgentUse is one agent model configuration a Model or model endpoint change would break.
type BoundAgentUse struct {
	AgentName string `json:"agentName"`
	// ProjectName is the agent's project: the console's agent pages and the agent configuration routes need it.
	ProjectName       string `json:"projectName"`
	ConfigurationName string `json:"configurationName"`
	Model             string `json:"model"`
	Endpoint          string `json:"endpoint"`
}

// BoundAgentsError refuses a change that would break agents bound to a Model: their URL, model name or request
// format would change under them. It wraps ErrModelInUse or ErrModelEndpointInUse and lists the bindings, so a
// caller can show them and repeat the change with force.
type BoundAgentsError struct {
	Err    error
	Change string
	Uses   []BoundAgentUse
	// NoForce marks a change that would cut the agents off entirely (moving, undeploying or deleting the Model):
	// it can't be forced, and they must be deleted or switched to another Model first.
	NoForce bool
}

func (e *BoundAgentsError) Error() string {
	names := make([]string, 0, len(e.Uses))
	seen := map[string]bool{}
	for _, u := range e.Uses {
		n := u.AgentName + "/" + u.ConfigurationName
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	if e.NoForce {
		return fmt.Sprintf("%s: %s would cut off agent model configurations %s; delete them, or switch them to another Model, first",
			e.Err.Error(), e.Change, strings.Join(names, ", "))
	}
	return fmt.Sprintf("%s: %s would break agent model configurations %s; repeat with force=true to change it anyway",
		e.Err.Error(), e.Change, strings.Join(names, ", "))
}

func (e *BoundAgentsError) Unwrap() error { return e.Err }

// Provider rules the Model feature adds.
var (
	// ErrLLMProviderUsedByModels means Models target the provider, so it can't be deleted or undeployed.
	ErrLLMProviderUsedByModels = errors.New("the LLM provider is a target of models")
	// ErrLLMProviderModelsOnly means the provider has exposure none: it has no route, so proxies, agents and API
	// keys can't use it.
	ErrLLMProviderModelsOnly = errors.New("the LLM provider is models only (exposure none) and has no API route")
	// ErrLLMProviderExposureInUse means the provider can't become models only while proxies use its route.
	// ErrLLMProviderInvalidExposure means exposure is neither route nor none.
	ErrLLMProviderInvalidExposure = errors.New("exposure must be route or none")
	ErrLLMProviderExposureInUse   = errors.New("the LLM provider's route is used by LLM proxies; remove it from them before making it models only")
)

// EndpointModel is one Model an endpoint refusal is about, with why when there is something to say.
type EndpointModel struct {
	Model  string `json:"model"`
	Reason string `json:"reason,omitempty"`
}

// EndpointModelsError refuses an endpoint change, delete or undeploy because of the Models that use the endpoint,
// and lists them. It wraps ErrModelEndpointUnservable (the change would stop the endpoint serving them) or
// ErrModelEndpointInUse (they still name it, or are deployed with it); neither can be forced.
type EndpointModelsError struct {
	Err    error
	Detail string
	Models []EndpointModel
}

func (e *EndpointModelsError) Error() string {
	names := make([]string, 0, len(e.Models))
	for _, m := range e.Models {
		if m.Reason != "" {
			names = append(names, m.Model+" ("+m.Reason+")")
		} else {
			names = append(names, m.Model)
		}
	}
	return fmt.Sprintf("%s: %s %s", e.Err.Error(), e.Detail, strings.Join(names, ", "))
}

func (e *EndpointModelsError) Unwrap() error { return e.Err }
