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

package gwmodels

import (
	"time"

	"github.com/google/uuid"
)

// Artifact kinds of Models and model endpoints. They are also the gateway's kind names.
const (
	KindModel         = "Model"
	KindModelEndpoint = "ModelEndpoint"
)

// DefaultModelEndpointHandle is the endpoint every gateway that supports Models provisions itself. AMP reserves its
// handle and context and never stores or deploys it.
const (
	DefaultModelEndpointHandle  = "openai"
	DefaultModelEndpointContext = "/openai/v1"
	DefaultModelEndpointName    = "OpenAI Model Endpoint"
)

// Model endpoint inbound formats.
const (
	ModelInboundOpenAI    = "openai"
	ModelInboundAnthropic = "anthropic"
	ModelInboundGemini    = "gemini"
)

// Model status, summarised across the gateways it is deployed on.
const (
	ModelStatusPending  = "pending"
	ModelStatusDeployed = "deployed"
	ModelStatusFailed   = "failed"
)

// Model is the name clients send in `model`, served by one or more provider targets.
type Model struct {
	UUID          uuid.UUID   `gorm:"column:id;primaryKey"`
	OrgID         string      `gorm:"column:org_id"`
	Description   string      `gorm:"column:description"`
	ModelName     string      `gorm:"column:model_name"`
	Status        string      `gorm:"column:status"`
	Configuration ModelConfig `gorm:"column:configuration;serializer:json"`
	CreatedBy     string      `gorm:"column:created_by"`

	Artifact *Artifact     `gorm:"foreignKey:UUID;references:UUID"`
	Targets  []ModelTarget `gorm:"-"`
}

// TableName is the Model table.
func (Model) TableName() string { return "mod_ai_gateway_models" }

// Imported reports whether a gateway created the Model and pushed it to AMP; the gateway then owns it.
func (m *Model) Imported() bool { return m.Artifact != nil && m.Artifact.Imported() }

// Handle is the Model's handle, its gateway resource name.
func (m *Model) Handle() string { return m.Configuration.Handle }

// CreatedAt is when the Model was created; zero when the artifact was not loaded.
func (m *Model) CreatedAt() time.Time {
	if m.Artifact == nil {
		return time.Time{}
	}
	return m.Artifact.CreatedAt
}

// UpdatedAt is when the Model was last changed; zero when the artifact was not loaded.
func (m *Model) UpdatedAt() time.Time {
	if m.Artifact == nil {
		return time.Time{}
	}
	return m.Artifact.UpdatedAt
}

// ModelConfig is the part of a Model kept as JSON. Targets are rows (ModelTarget).
type ModelConfig struct {
	Name          string          `json:"name"`
	Handle        string          `json:"handle"`
	Version       string          `json:"version"`
	Endpoints     []string        `json:"endpoints"`
	Routing       *ModelRouting   `json:"routing,omitempty"`
	Policies      []GatewayPolicy `json:"policies,omitempty"`
	FaultPolicies []GatewayPolicy `json:"faultPolicies,omitempty"`
}

// ModelTarget is one provider and the model name it knows, in the Model's target order.
type ModelTarget struct {
	ModelID      uuid.UUID `gorm:"column:model_id;primaryKey"`
	Position     int       `gorm:"column:position;primaryKey"`
	OrgID        string    `gorm:"column:org_id"`
	ProviderID   uuid.UUID `gorm:"column:provider_id"`
	UpstreamName string    `gorm:"column:upstream_name"`
	Alias        *string   `gorm:"column:alias"`
}

// TableName is the Model target table.
func (ModelTarget) TableName() string { return "mod_ai_gateway_model_targets" }

// RoutingName is how routing policies name the target: its alias, or its upstream name.
func (t ModelTarget) RoutingName() string {
	if t.Alias != nil && *t.Alias != "" {
		return *t.Alias
	}
	return t.UpstreamName
}

// ModelRouting is the routing policy that picks a target per request.
type ModelRouting struct {
	Policy ModelRoutingPolicy     `json:"policy" yaml:"policy"`
	Params map[string]interface{} `json:"params,omitempty" yaml:"params,omitempty"`
}

// ModelRoutingPolicy names a routing policy and its major version.
type ModelRoutingPolicy struct {
	Name    string `json:"name" yaml:"name"`
	Version string `json:"version" yaml:"version"`
}

// GatewayPolicy is a gateway policy as the Model and ModelEndpoint kinds take it.
type GatewayPolicy struct {
	Name               string                 `json:"name" yaml:"name"`
	Version            string                 `json:"version" yaml:"version"`
	Params             map[string]interface{} `json:"params,omitempty" yaml:"params,omitempty"`
	ExecutionCondition *string                `json:"executionCondition,omitempty" yaml:"executionCondition,omitempty"`
}

// ModelEndpoint is an API clients call to reach Models.
type ModelEndpoint struct {
	UUID          uuid.UUID           `gorm:"column:id;primaryKey"`
	OrgID         string              `gorm:"column:org_id"`
	Description   string              `gorm:"column:description"`
	Status        string              `gorm:"column:status"`
	Configuration ModelEndpointConfig `gorm:"column:configuration;serializer:json"`
	CreatedBy     string              `gorm:"column:created_by"`

	Artifact *Artifact `gorm:"foreignKey:UUID;references:UUID"`
}

// TableName is the model endpoint table.
func (ModelEndpoint) TableName() string { return "mod_ai_gateway_model_endpoints" }

// Imported reports whether a gateway created the endpoint and pushed it to AMP; the gateway then owns it. Every
// stored default endpoint is one.
func (e *ModelEndpoint) Imported() bool { return e.Artifact != nil && e.Artifact.Imported() }

// Reserved reports whether it is the default endpoint each gateway provisions, which only a gateway changes.
func (e *ModelEndpoint) Reserved() bool { return e.Configuration.Handle == DefaultModelEndpointHandle }

// ModelEndpointConfig is a model endpoint's configuration.
type ModelEndpointConfig struct {
	Name          string                     `json:"name"`
	Handle        string                     `json:"handle"`
	Version       string                     `json:"version"`
	Context       string                     `json:"context"`
	InboundFormat string                     `json:"inboundFormat"`
	Security      ModelEndpointSecurity      `json:"security"`
	Transformers  []ModelEndpointTransformer `json:"transformers,omitempty"`
	Policies      []GatewayPolicy            `json:"policies,omitempty"`
}

// ModelEndpointSecurity says whether the endpoint checks API keys.
type ModelEndpointSecurity struct {
	Enabled bool `json:"enabled"`
}

// ModelEndpointTransformer converts the endpoint's inbound format to a provider's. Exactly one of ProviderID or
// Template is set.
type ModelEndpointTransformer struct {
	ProviderID *string                `json:"providerId,omitempty"`
	Template   *string                `json:"template,omitempty"`
	Type       string                 `json:"type"`
	Version    *string                `json:"version,omitempty"`
	Params     map[string]interface{} `json:"params,omitempty"`
}

// ModelListFilter narrows a Model list.
type ModelListFilter struct {
	ProviderID *uuid.UUID
	Endpoint   string
	// ModelIDs, when non-nil, keeps only these Models (e.g. those deployed in an environment).
	ModelIDs []uuid.UUID
	// Deployed, when set, keeps the Models deployed on at least one gateway (a deploy the gateway acked and that
	// is still meant to be there), or, when false, the others.
	Deployed *bool
}

// ModelProviderRef is a provider as a Model or a list item shows it.
type ModelProviderRef struct {
	UUID     uuid.UUID
	Handle   string
	Name     string
	Exposure string
	Template string
	// RouteClosed is true for a routed provider whose access control lets no request through; the gateway refuses
	// a Model that calls a target through such a route.
	RouteClosed bool
}
