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

package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// The built-in model endpoint: every gateway that serves Models provisions it itself, so it is never stored, and
// a Model that names no endpoint is served on it.
const (
	BuiltInModelEndpointHandle  = "openai"
	BuiltInModelEndpointContext = "/openai/v1"
	BuiltInModelEndpointName    = "OpenAI Model Endpoint"
)

// Model inbound formats: the wire format clients send to a model endpoint.
const (
	ModelInboundOpenAI    = "openai"
	ModelInboundAnthropic = "anthropic"
	ModelInboundGemini    = "gemini"
)

// Model is an organization's Model as stored: the name clients send in `model` and its routing. Its targets are
// ModelTarget rows, and the endpoints that serve it ModelEndpointRef rows.
type Model struct {
	ID          uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID       uuid.UUID `gorm:"column:org_id"`
	Handle      string    `gorm:"column:handle"`
	DisplayName string    `gorm:"column:display_name"`
	Description *string   `gorm:"column:description"`
	Version     string    `gorm:"column:version"`
	ModelName   string    `gorm:"column:model_name"`
	// Routing is the JSON ModelRouting, or nil.
	Routing   json.RawMessage `gorm:"column:routing;serializer:json"`
	CreatedBy *string         `gorm:"column:created_by"`
	CreatedAt time.Time       `gorm:"column:created_at"`
	UpdatedAt time.Time       `gorm:"column:updated_at"`
}

func (Model) TableName() string { return "models" }

// ModelTarget is one LLM provider of a Model, in the Model's target order.
type ModelTarget struct {
	ModelID      uuid.UUID `gorm:"column:model_id;primaryKey"`
	Position     int       `gorm:"column:position;primaryKey"`
	OrgID        uuid.UUID `gorm:"column:org_id"`
	ProviderID   uuid.UUID `gorm:"column:provider_id"`
	UpstreamName string    `gorm:"column:upstream_name"`
	Alias        *string   `gorm:"column:alias"`
}

func (ModelTarget) TableName() string { return "model_targets" }

// ModelEndpointRef is one endpoint that serves a Model, in the Model's endpoint order. It names the endpoint by
// handle, as the built-in endpoint has no row until a gateway pushes it.
type ModelEndpointRef struct {
	ModelID        uuid.UUID `gorm:"column:model_id;primaryKey"`
	Position       int       `gorm:"column:position;primaryKey"`
	OrgID          uuid.UUID `gorm:"column:org_id"`
	EndpointHandle string    `gorm:"column:endpoint_handle"`
}

func (ModelEndpointRef) TableName() string { return "model_endpoint_refs" }

// ModelRouting is the routing policy that picks a Model's target per request.
type ModelRouting struct {
	Policy ModelRoutingPolicy `json:"policy"`
	Params map[string]any     `json:"params,omitempty"`
}

// ModelRoutingPolicy names a routing policy and its version.
type ModelRoutingPolicy struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// ModelTargetResponse is one target as the API and modules see it.
type ModelTargetResponse struct {
	ProviderID string
	// Provider is the provider's handle.
	Provider string
	Name     string
	Alias    string
}

// RoutingName is how routing parameters name the target: its alias, or its name.
func (t ModelTargetResponse) RoutingName() string {
	if t.Alias != "" {
		return t.Alias
	}
	return t.Name
}

// ModelResponse is a Model as the API and modules see it.
type ModelResponse struct {
	UUID        string
	OrgID       string
	Handle      string
	DisplayName string
	Description string
	Version     string
	ModelName   string
	Endpoints   []string
	Targets     []ModelTargetResponse
	Routing     *ModelRouting
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ModelEndpoint is an organization's model endpoint as stored.
type ModelEndpoint struct {
	ID            uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID         uuid.UUID `gorm:"column:org_id"`
	Handle        string    `gorm:"column:handle"`
	DisplayName   string    `gorm:"column:display_name"`
	Description   *string   `gorm:"column:description"`
	Version       string    `gorm:"column:version"`
	Context       string    `gorm:"column:context"`
	InboundFormat string    `gorm:"column:inbound_format"`
	CreatedBy     *string   `gorm:"column:created_by"`
	CreatedAt     time.Time `gorm:"column:created_at"`
	UpdatedAt     time.Time `gorm:"column:updated_at"`
}

func (ModelEndpoint) TableName() string { return "model_endpoints" }

// ModelEndpointResponse is a model endpoint as the API and modules see it. BuiltIn marks `openai`, which has no
// id and no timestamps.
type ModelEndpointResponse struct {
	UUID          string
	OrgID         string
	Handle        string
	DisplayName   string
	Description   string
	Version       string
	Context       string
	InboundFormat string
	BuiltIn       bool
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	// ModelCount is how many of the organization's Models name the endpoint; set on reads the API answers.
	ModelCount int
}

// BuiltInModelEndpoint is the `openai` endpoint every organization has.
func BuiltInModelEndpoint(orgID string) ModelEndpointResponse {
	return ModelEndpointResponse{
		OrgID: orgID, Handle: BuiltInModelEndpointHandle, DisplayName: BuiltInModelEndpointName, Version: "v1.0",
		Context: BuiltInModelEndpointContext, InboundFormat: ModelInboundOpenAI, BuiltIn: true,
		Description: "Provisioned by every gateway that serves Models.",
	}
}
