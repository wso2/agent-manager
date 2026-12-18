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

// LLMProvider is an organization's LLM provider as stored.
type LLMProvider struct {
	ID             uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID          uuid.UUID `gorm:"column:org_id"`
	Handle         string    `gorm:"column:handle"`
	DisplayName    string    `gorm:"column:display_name"`
	Description    *string   `gorm:"column:description"`
	TemplateHandle string    `gorm:"column:template_handle"`
	// Upstream is the stored LLMProviderUpstream: credentials by secret id only.
	Upstream json.RawMessage `gorm:"column:upstream;serializer:json"`
	// ModelProviders is the provider's model list as the API documents it, or nil.
	ModelProviders json.RawMessage `gorm:"column:model_providers;serializer:json"`
	OpenAPI        *string         `gorm:"column:openapi"`
	CreatedBy      *string         `gorm:"column:created_by"`
	CreatedAt      time.Time       `gorm:"column:created_at"`
	UpdatedAt      time.Time       `gorm:"column:updated_at"`
}

func (LLMProvider) TableName() string { return "llm_providers" }

// LLMProviderUpstream is a provider's endpoints.
type LLMProviderUpstream struct {
	Main    *LLMProviderEndpoint `json:"main,omitempty"`
	Sandbox *LLMProviderEndpoint `json:"sandbox,omitempty"`
}

// LLMProviderEndpoint is one endpoint of a provider.
type LLMProviderEndpoint struct {
	URL string `json:"url,omitempty"`
	Ref string `json:"ref,omitempty"`
	// APIVersion is the provider API version a request sends, such as Azure OpenAI's api-version.
	APIVersion string                   `json:"apiVersion,omitempty"`
	Auth       *LLMProviderEndpointAuth `json:"auth,omitempty"`
}

// LLMProviderEndpointAuth is how a provider authenticates to an endpoint. The
// credential is a secret: stored, it is named by SecretID; Value carries it only
// on its way in.
type LLMProviderEndpointAuth struct {
	Type     string     `json:"type"`
	Header   string     `json:"header,omitempty"`
	SecretID *uuid.UUID `json:"secretId,omitempty"`
	Value    *string    `json:"-"`
}

// LLMProviderResponse is a provider as the API and modules see it.
type LLMProviderResponse struct {
	UUID           string
	OrgID          string
	Handle         string
	DisplayName    string
	Description    string
	Template       string
	Upstream       LLMProviderUpstream
	ModelProviders json.RawMessage
	OpenAPI        string
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}
