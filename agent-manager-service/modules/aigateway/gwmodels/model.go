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

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// Artifact kinds of Models and model endpoints. They are also the gateway's kind names.
const (
	KindModel         = "Model"
	KindModelEndpoint = "ModelEndpoint"
)

// The built-in model endpoint every gateway that serves Models provisions itself. The core lists it; the module
// never stores or deploys it.
const (
	DefaultModelEndpointHandle  = "openai"
	DefaultModelEndpointContext = "/openai/v1"
)

// Model endpoint inbound formats.
const (
	ModelInboundOpenAI    = "openai"
	ModelInboundAnthropic = "anthropic"
	ModelInboundGemini    = "gemini"
)

// GatewayPolicy is a gateway policy as the Model and ModelEndpoint kinds take it.
type GatewayPolicy struct {
	Name               string                 `json:"name" yaml:"name"`
	Version            string                 `json:"version" yaml:"version"`
	Params             map[string]interface{} `json:"params,omitempty" yaml:"params,omitempty"`
	ExecutionCondition *string                `json:"executionCondition,omitempty" yaml:"executionCondition,omitempty"`
}

// ModelGateway is a row of mod_ai_gateway_models: the gateway config of a core Model, keyed by the Model's id,
// which its artifact shares. The targets, routing and endpoints stay in the core.
type ModelGateway struct {
	ModelID       uuid.UUID       `gorm:"column:model_id;primaryKey"`
	OrgID         string          `gorm:"column:org_id"`
	Policies      []GatewayPolicy `gorm:"column:policies;serializer:json"`
	FaultPolicies []GatewayPolicy `gorm:"column:fault_policies;serializer:json"`
	CreatedBy     string          `gorm:"column:created_by"`
	CreatedAt     time.Time       `gorm:"column:created_at"`
	UpdatedAt     time.Time       `gorm:"column:updated_at"`
}

// TableName is the module's table.
func (ModelGateway) TableName() string { return "mod_ai_gateway_models" }

// ModelEndpointSecurity says whether the endpoint checks API keys.
type ModelEndpointSecurity struct {
	Enabled bool `json:"enabled"`
}

// ModelEndpointTransformer converts the endpoint's inbound format to a provider's. Exactly one of ProviderID (a core
// LLM provider's id) or Template is set.
type ModelEndpointTransformer struct {
	ProviderID *string                `json:"providerId,omitempty"`
	Template   *string                `json:"template,omitempty"`
	Type       string                 `json:"type"`
	Version    *string                `json:"version,omitempty"`
	Params     map[string]interface{} `json:"params,omitempty"`
}

// ModelEndpointGateway is a row of mod_ai_gateway_model_endpoints: the gateway config of a core model endpoint, keyed
// by the endpoint's id, which its artifact shares.
type ModelEndpointGateway struct {
	EndpointID   uuid.UUID                  `gorm:"column:endpoint_id;primaryKey"`
	OrgID        string                     `gorm:"column:org_id"`
	Security     ModelEndpointSecurity      `gorm:"column:security;serializer:json"`
	Transformers []ModelEndpointTransformer `gorm:"column:transformers;serializer:json"`
	Policies     []GatewayPolicy            `gorm:"column:policies;serializer:json"`
	CreatedBy    string                     `gorm:"column:created_by"`
	CreatedAt    time.Time                  `gorm:"column:created_at"`
	UpdatedAt    time.Time                  `gorm:"column:updated_at"`
}

// TableName is the module's table.
func (ModelEndpointGateway) TableName() string { return "mod_ai_gateway_model_endpoints" }

// ModelTeardown is a row of mod_ai_gateway_model_teardowns: a deleted Model or model endpoint whose gateways may
// still hold it, until the delete events are sent.
type ModelTeardown struct {
	ArtifactID uuid.UUID `gorm:"column:artifact_id;primaryKey"`
	OrgID      string    `gorm:"column:org_id"`
	Kind       string    `gorm:"column:kind"`
	Gateways   []string  `gorm:"column:gateways;serializer:json"`
	LastError  *string   `gorm:"column:last_error"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`
}

// TableName is the module's table.
func (ModelTeardown) TableName() string { return "mod_ai_gateway_model_teardowns" }

// Model is a core Model with its gateway config, when it has one.
type Model struct {
	UUID    uuid.UUID
	OrgID   string
	Core    modkit.Model
	Gateway *ModelGateway
	// Artifact is set once the Model has a gateway config.
	Artifact *Artifact
}

// Handle is the Model's handle, its gateway resource name.
func (m *Model) Handle() string { return m.Core.Handle }

// Endpoints are the handles of the endpoints that serve the Model.
func (m *Model) Endpoints() []string {
	if len(m.Core.Endpoints) == 0 {
		return []string{DefaultModelEndpointHandle}
	}
	return m.Core.Endpoints
}

// HasGatewayConfig reports whether the Model has a gateway config, and so can be deployed.
func (m *Model) HasGatewayConfig() bool { return m.Gateway != nil && m.Artifact != nil }

// ProviderIDs are the target providers' ids, each once, in target order.
func (m *Model) ProviderIDs() []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for _, t := range m.Core.Targets {
		id, err := uuid.Parse(t.ProviderID)
		if err != nil || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

// ModelEndpoint is a core model endpoint with its gateway config, when it has one.
type ModelEndpoint struct {
	// UUID is Nil for the built-in endpoint.
	UUID     uuid.UUID
	OrgID    string
	Core     modkit.ModelEndpoint
	Gateway  *ModelEndpointGateway
	Artifact *Artifact
}

// Handle is the endpoint's handle, its gateway resource name.
func (e *ModelEndpoint) Handle() string { return e.Core.Handle }

// Reserved reports whether it is the built-in endpoint each gateway provisions, which only a gateway changes.
func (e *ModelEndpoint) Reserved() bool {
	return e.Core.BuiltIn || e.Core.Handle == DefaultModelEndpointHandle
}

// HasGatewayConfig reports whether the endpoint has a gateway config, and so can be deployed.
func (e *ModelEndpoint) HasGatewayConfig() bool { return e.Gateway != nil && e.Artifact != nil }

// ModelProviderRef is a provider as a Model's placement checks see it.
type ModelProviderRef struct {
	UUID     uuid.UUID
	Handle   string
	Exposure string
	Template string
	// Deployable is false for a provider with no gateway config: it cannot be put on a gateway.
	Deployable bool
	// RouteClosed is true for a routed provider whose access control lets no request through; the gateway refuses
	// a Model that calls a target through such a route.
	RouteClosed bool
}
