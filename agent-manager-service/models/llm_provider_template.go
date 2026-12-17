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

// LLMProviderTemplate is an organization's own LLM provider template: the
// defaults a provider created from it starts with. Built-in templates
// (BuiltInLLMProviderTemplates) are not stored.
type LLMProviderTemplate struct {
	ID          uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID       uuid.UUID `gorm:"column:org_id"`
	Handle      string    `gorm:"column:handle"`
	DisplayName string    `gorm:"column:display_name"`
	Description *string   `gorm:"column:description"`
	// Metadata is the stored LLMProviderTemplateMetadata, or nil.
	Metadata  json.RawMessage `gorm:"column:metadata;serializer:json"`
	CreatedBy *string         `gorm:"column:created_by"`
	CreatedAt time.Time       `gorm:"column:created_at"`
	UpdatedAt time.Time       `gorm:"column:updated_at"`
}

func (LLMProviderTemplate) TableName() string { return "llm_provider_templates" }

// LLMProviderTemplateResponse is a template as the API and modules see it,
// built-in or the organization's.
type LLMProviderTemplateResponse struct {
	UUID        string
	Handle      string
	DisplayName string
	Description string
	BuiltIn     bool
	Metadata    *LLMProviderTemplateMetadata
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// LLMProviderTemplateMetadata is the upstream a provider on the template
// starts with.
type LLMProviderTemplateMetadata struct {
	EndpointURL    string                   `json:"endpointUrl,omitempty"`
	Auth           *LLMProviderTemplateAuth `json:"auth,omitempty"`
	LogoURL        string                   `json:"logoUrl,omitempty"`
	OpenapiSpecURL string                   `json:"openapiSpecUrl,omitempty"`
	// OpenAPISpec is the provider API's OpenAPI document (YAML or JSON), stored inline so a template made from an
	// uploaded file can hand its spec to the providers created from it. Authoring data only: never sent to gateways.
	OpenAPISpec string `json:"openapi,omitempty"`
}

// LLMProviderTemplateAuth is how a provider on the template authenticates to
// its upstream.
type LLMProviderTemplateAuth struct {
	Type        string `json:"type,omitempty"`
	Header      string `json:"header,omitempty"`
	ValuePrefix string `json:"valuePrefix,omitempty"`
}
