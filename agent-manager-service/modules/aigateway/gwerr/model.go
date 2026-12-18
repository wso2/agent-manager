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

package gwerr

import (
	"errors"
	"fmt"
	"strings"
)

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
	// ErrModelEndpointNotImported means no gateway has pushed the built-in endpoint yet, so AMP has nothing to
	// issue its keys on.
	ErrModelEndpointNotImported = errors.New("no gateway has reported the openai model endpoint yet; connect a gateway that serves Models first")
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

// PrerequisiteError is an ErrModelNotOnGateway that names what the gateway lacks: the providers, or the endpoint, a
// Model needs deployed on it before the Model can be. Clients read Data to say what to deploy where.
type PrerequisiteError struct {
	// Providers are the handles of the target providers not deployed on Gateway.
	Providers []string
	// Endpoints are the handles of the model endpoints not deployed on Gateway.
	Endpoints []string
	// Gateway is the gateway's name.
	Gateway string
}

func (e *PrerequisiteError) Error() string {
	if len(e.Endpoints) > 0 {
		return fmt.Sprintf("%s: endpoint %s is not deployed on gateway %s; deploy it there first",
			ErrModelNotOnGateway, strings.Join(e.Endpoints, ", "), e.Gateway)
	}
	return fmt.Sprintf("%s: providers %s are not deployed on gateway %s; deploy them first",
		ErrModelNotOnGateway, strings.Join(e.Providers, ", "), e.Gateway)
}

func (e *PrerequisiteError) Unwrap() error { return ErrModelNotOnGateway }

// Data is the refusal's additionalData: the gateway, and the providers or endpoints to deploy on it.
func (e *PrerequisiteError) Data() map[string]any {
	data := map[string]any{"gateway": e.Gateway}
	if len(e.Providers) > 0 {
		data["providers"] = e.Providers
	}
	if len(e.Endpoints) > 0 {
		data["endpoints"] = e.Endpoints
	}
	return data
}
