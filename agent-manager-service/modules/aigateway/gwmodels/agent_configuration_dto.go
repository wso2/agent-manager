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

package gwmodels

import (
	"time"
)

// CreateAgentModelConfigRequest represents the request to create an agent model configuration
type CreateAgentModelConfigRequest struct {
	Name                 string                           `json:"name" binding:"required,max=255"`
	Description          string                           `json:"description,omitempty"`
	Type                 string                           `json:"type" binding:"required,oneof=llm mcp other"`
	EnvMappings          map[string]EnvModelConfigRequest `json:"envMappings" binding:"required,min=1"`
	EnvironmentVariables []EnvironmentVariableConfig      `json:"environmentVariables,omitempty"`

	// DeferUnbindableMCPEnvs lets an MCP create record a non-entry environment as
	// configured-but-unbound when its gateway lookup fails, instead of failing the create.
	// Server-internal (json:"-"), so API clients cannot set it: only agent creation, which
	// configures every pipeline environment at once, opts in. A direct create names the
	// environments it wants and must hear about a gateway it cannot use.
	DeferUnbindableMCPEnvs bool `json:"-"`
}

// EnvModelConfigRequest represents per-environment configuration
type EnvModelConfigRequest struct {
	ProviderName  string                   `json:"providerName" binding:"required"`
	Configuration EnvProviderConfiguration `json:"configuration,omitempty"`
	// ModelID and EndpointID bind a Model (type model); EndpointID defaults to the reserved `openai` endpoint.
	ModelID    string `json:"modelId,omitempty"`
	EndpointID string `json:"endpointId,omitempty"`
}

// EnvProviderConfiguration contains provider-specific policies
type EnvProviderConfiguration struct {
	Policies []LLMPolicy `json:"policies,omitempty"`
	// Resilience overrides the proxy's request/idle timeout for this environment.
	// When nil, the gateway's own default timeout applies.
	Resilience *Resilience `json:"resilience,omitempty"`
}

// UpdateAgentModelConfigRequest represents the request to update an agent model configuration
type UpdateAgentModelConfigRequest struct {
	Name                 string                           `json:"name,omitempty" binding:"omitempty,max=255"`
	Description          string                           `json:"description,omitempty"`
	EnvMappings          map[string]EnvModelConfigRequest `json:"envMappings,omitempty"`
	EnvironmentVariables []EnvironmentVariableConfig      `json:"environmentVariables,omitempty"`
}

// AgentModelConfigResponse represents the full configuration response
type AgentModelConfigResponse struct {
	UUID                 string                            `json:"uuid"`
	Name                 string                            `json:"name"`
	Description          string                            `json:"description,omitempty"`
	AgentID              string                            `json:"agentId"`
	Type                 string                            `json:"type"`
	ProjectName          string                            `json:"projectName"`
	EnvModelConfig       map[string]EnvModelConfigResponse `json:"envModelConfig"`
	EnvironmentVariables []EnvironmentVariableConfig       `json:"environmentVariables"`
	CreatedAt            time.Time                         `json:"createdAt"`
	UpdatedAt            time.Time                         `json:"updatedAt"`
}

// EnvModelConfigResponse represents environment-specific config in response
type EnvModelConfigResponse struct {
	EnvironmentName string        `json:"environmentName"`
	LLMProxy        *LLMProxyInfo `json:"llmProxy,omitempty"`
}

// LLMProxyInfo contains proxy details exposed in response
type LLMProxyInfo struct {
	URL            *string `json:"proxyUrl,omitempty"` // Included for external agents
	APIKey         *string `json:"apiKey,omitempty"`   // Only during creation for external agents
	AuthHeaderName *string `json:"authHeaderName,omitempty"`
	// AuthIn is where AuthHeaderName's credential is carried: "header" or "query".
	// Reported alongside the name rather than assumed, since a proxy's api-key
	// security can be configured either way.
	AuthIn    *string `json:"authIn,omitempty"`
	ProxyUUID *string `json:"proxyUuid"`
	ProxyName *string `json:"proxyName,omitempty"` // Handle of the LLM proxy (used to manage proxy API keys)
	// ModelID and ModelName describe the bound Model of a type `model` configuration.
	ModelID   *string `json:"modelId,omitempty"`
	ModelName *string `json:"modelName,omitempty"`
	// EndpointName is the model endpoint a type `model` configuration calls.
	EndpointName *string     `json:"endpointName,omitempty"`
	ProviderUUID *string     `json:"providerUuid,omitempty"`
	ProviderName *string     `json:"providerName"` // Handle/name of the provider
	Policies     []LLMPolicy `json:"policies,omitempty"`
	// ProviderPolicies are the guardrails configured on the org-level LLM
	// provider itself, applied in addition to Policies.
	ProviderPolicies []LLMPolicy `json:"providerPolicies,omitempty"`
	// Resilience is the explicitly stored override, if any. Nil means the
	// gateway's own default timeout applies.
	Resilience *Resilience `json:"resilience,omitempty"`
}

// EnvironmentVariableConfig represents the variable name exposed to agent
type EnvironmentVariableConfig struct {
	Name string `json:"name"` // e.g., "MY_OPENAI_CONFIG_URL"
	Key  string `json:"key"`  // e.g., "url"
}

// AgentModelConfigListResponse represents paginated list
type AgentModelConfigListResponse struct {
	Configs    []AgentModelConfigListItem `json:"configs"`
	Pagination PaginationInfo             `json:"pagination"`
}

// AgentModelConfigListItem represents summary in list
type AgentModelConfigListItem struct {
	UUID        string    `json:"uuid"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	AgentID     string    `json:"agentId"`
	Type        string    `json:"type"`
	ProjectName string    `json:"projectName"`
	CreatedAt   time.Time `json:"createdAt"`
}

// PaginationInfo contains pagination metadata
type PaginationInfo struct {
	Count  int `json:"count"`
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}
