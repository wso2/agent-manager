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

	// Where it was created; filled on reads, an empty Origin means the control plane.
	Origin            string `gorm:"-" json:"origin"`
	SourceGatewayID   string `gorm:"-" json:"sourceGatewayId,omitempty"`
	SourceGatewayName string `gorm:"-" json:"sourceGatewayName,omitempty"`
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

	// AuthRolloutPendingGateways names gateways for which no deployment of the config
	// above was recorded. A gateway that is merely unreachable is not one of them:
	// DeployLLMProxy persists the deployment and publishes a durable event, which the
	// EventHub replays on reconnect. This covers the case that leaves nothing to replay
	// — the deployment row itself failed to be created — where the gateway would
	// otherwise keep serving the previous auth config with nothing to correct it.
	// Empty means every deployed gateway has a deployment of the config above.
	AuthRolloutPendingGateways []string `json:"authRolloutPendingGateways,omitempty"`
}
