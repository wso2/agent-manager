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

	"github.com/google/uuid"
)

// LLMProxy represents an LLM proxy entity
type LLMProxy struct {
	UUID          uuid.UUID      `gorm:"column:id;primaryKey" json:"uuid"`
	OrgID         string         `gorm:"column:org_id" json:"-"`
	ProjectUUID   uuid.UUID      `gorm:"column:project_id" json:"projectId"`
	Description   string         `gorm:"column:description" json:"description,omitempty"`
	CreatedBy     string         `gorm:"column:created_by" json:"createdBy,omitempty"`
	ProviderUUID  uuid.UUID      `gorm:"column:provider_id" json:"providerUuid"`
	OpenAPISpec   string         `gorm:"column:openapi_spec" json:"openapi,omitempty"`
	Status        string         `gorm:"column:status" json:"status"`
	Configuration LLMProxyConfig `gorm:"column:configuration;serializer:json" json:"configuration"`

	// Computed/derived fields from Artifact table (populated via joins, not stored in llm_proxies table)
	OrganizationName string    `gorm:"-" json:"organizationName,omitempty"`
	ID               string    `gorm:"-" json:"id,omitempty"`
	Name             string    `gorm:"-" json:"name,omitempty"`
	Handle           string    `gorm:"-" json:"handle,omitempty"`
	Version          string    `gorm:"-" json:"version,omitempty"`
	CreatedAt        time.Time `gorm:"-" json:"createdAt,omitempty"`
	UpdatedAt        time.Time `gorm:"-" json:"updatedAt,omitempty"`
}

// TableName returns the table name for the LLMProxy model
func (LLMProxy) TableName() string {
	return "mod_ai_gateway_llm_proxies"
}

// LLMProxyConfig represents the LLM proxy configuration
type LLMProxyConfig struct {
	Name         string          `json:"name,omitempty"`
	Version      string          `json:"version,omitempty"`
	Context      *string         `json:"context,omitempty"`
	Vhost        *string         `json:"vhost,omitempty"`
	Provider     string          `json:"provider,omitempty"`
	UpstreamAuth *UpstreamAuth   `json:"upstreamAuth,omitempty"`
	Resilience   *Resilience     `json:"resilience,omitempty"`
	Policies     []LLMPolicy     `json:"policies,omitempty"`
	Security     *SecurityConfig `json:"security,omitempty"`
	// Annotations are set on the proxy's gateway deployment. An agent's hidden proxy carries
	// its project and agent, which the gateway's budget policy matches budgets by.
	Annotations map[string]string `json:"annotations,omitempty"`
	// AdditionalProviders are the providers besides Provider that Routing sends requests to.
	AdditionalProviders []LLMProxyAdditionalProvider `json:"additionalProviders,omitempty"`
	// Routing spreads requests across models of Provider and AdditionalProviders.
	Routing *LLMProxyRouting `json:"routing,omitempty"`

	// AuthRolloutPendingGateways names gateways for which no deployment of the config
	// above was recorded. A gateway that is merely unreachable is not one of them:
	// DeployLLMProxy persists the deployment and publishes a durable event, which the
	// EventHub replays on reconnect. This covers the case that leaves nothing to replay
	// — the deployment row itself failed to be created — where the gateway would
	// otherwise keep serving the previous auth config with nothing to correct it.
	// Empty means every deployed gateway has a deployment of the config above.
	AuthRolloutPendingGateways []string `json:"authRolloutPendingGateways,omitempty"`
}

// LLMProxyAdditionalProvider is a provider a multi-provider proxy routes to besides its primary one.
type LLMProxyAdditionalProvider struct {
	// ProviderUUID is the core provider's id.
	ProviderUUID string `json:"providerUuid"`
	// Handle is the provider's handle: the gateway's LlmProvider id, which routing targets name.
	Handle string `json:"handle"`
	// Auth is the proxy's key for the provider's own route, stored as a secretRef.
	Auth *UpstreamAuth `json:"auth,omitempty"`
	// KeyName names the key Auth holds on the provider. Each key minted gets a name of its own, so revoking a
	// replaced key never removes one a later update minted. Empty on keys named after the proxy handle.
	KeyName string `json:"keyName,omitempty"`
	// Transformer converts the OpenAI request the agent sends into the provider's own API, when it differs.
	Transformer *LLMProxyTransformer `json:"transformer,omitempty"`
}

// LLMProxyTransformer is the gateway transformer an additional provider is called through.
type LLMProxyTransformer struct {
	Type    string         `json:"type" yaml:"type"`
	Version string         `json:"version" yaml:"version"`
	Params  map[string]any `json:"params,omitempty" yaml:"params,omitempty"`
}

// LLMProxyRouting is a proxy's routing across providers, with providers named by id.
type LLMProxyRouting struct {
	Strategy        string                  `json:"strategy"`
	SuspendDuration *int                    `json:"suspendDuration,omitempty"`
	Targets         []LLMProxyRoutingTarget `json:"targets"`
}

// LLMProxyRoutingTarget is one routed model. ProviderUUID is the primary provider's or an additional provider's.
type LLMProxyRoutingTarget struct {
	ProviderUUID string `json:"providerUuid"`
	Model        string `json:"model"`
	Weight       int    `json:"weight,omitempty"`
}

// LLMProxyProvider records an additional provider of a proxy, so the provider's delete hook sees it in use.
type LLMProxyProvider struct {
	OrgID        string    `gorm:"column:org_id"`
	ProxyUUID    uuid.UUID `gorm:"column:proxy_id;primaryKey"`
	ProviderUUID uuid.UUID `gorm:"column:provider_id;primaryKey"`
	// KeyName names the proxy's key on the provider, so the key can be revoked once the configuration no longer
	// names the provider. Empty for a provider that is not secured, or whose key is named after the proxy handle.
	KeyName string `gorm:"column:key_name"`
	// Releasing marks a provider the proxy no longer routes to, whose key is being revoked. The record stays until
	// the key is gone, so a failed revocation is retried.
	Releasing bool `gorm:"column:releasing"`
}

// TableName returns the table name for LLMProxyProvider.
func (LLMProxyProvider) TableName() string {
	return "mod_ai_gateway_llm_proxy_providers"
}

// PendingKeyRevocation is a key a deleted proxy held on an additional provider, still to be revoked.
type PendingKeyRevocation struct {
	OrgID        string    `gorm:"column:org_id"`
	ProviderUUID uuid.UUID `gorm:"column:provider_id;primaryKey"`
	KeyName      string    `gorm:"column:key_name;primaryKey"`
	CreatedAt    time.Time `gorm:"column:created_at"`
}

// LLMProxyRetirement is a proxy an agent configuration stopped using, still to be undeployed and deleted.
type LLMProxyRetirement struct {
	ProxyUUID   uuid.UUID `gorm:"column:proxy_id;primaryKey"`
	OrgID       string    `gorm:"column:org_id"`
	ProxyHandle string    `gorm:"column:proxy_handle"`
	CreatedAt   time.Time `gorm:"column:created_at"`
}

// TableName returns the table name for LLMProxyRetirement.
func (LLMProxyRetirement) TableName() string {
	return "mod_ai_gateway_llm_proxy_retirements"
}

// TableName returns the table name for PendingKeyRevocation.
func (PendingKeyRevocation) TableName() string {
	return "mod_ai_gateway_llm_provider_key_revocations"
}
