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

// Artifact represents an API Platform artifact (API, LLM Provider, LLM Proxy)
type Artifact struct {
	UUID      uuid.UUID `gorm:"column:id;primaryKey" json:"uuid"`
	Handle    string    `gorm:"column:handle" json:"handle"`
	Name      string    `gorm:"column:name" json:"name"`
	Version   string    `gorm:"column:version" json:"version"`
	Kind      string    `gorm:"column:kind" json:"kind"`
	OUID      string    `gorm:"column:org_id" json:"-"`
	InCatalog bool      `gorm:"column:in_catalog" json:"inCatalog"`
	Origin    string    `gorm:"column:origin" json:"-"`
	CreatedAt time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updated_at"`
}

// TableName returns the table name for the Artifact model
func (Artifact) TableName() string {
	return "mod_ai_gateway_artifacts"
}

// Artifact origins: who created the artifact. An imported artifact is read-only in Agent Manager.
const (
	OriginControlPlane = "control_plane"
	OriginGatewayAPI   = "gateway_api"
)

// Imported reports whether the artifact was created by a gateway rather than in Agent Manager.
func (a *Artifact) Imported() bool {
	return a.Origin == OriginGatewayAPI
}

// Artifact Kind constants
const (
	KindRestAPI     = "RestApi"
	KindWebSubAPI   = "WebSubAPI"
	KindLLMProvider = "LlmProvider"
	KindLLMProxy    = "LlmProxy"
	KindAgent       = "Agent"
	KindMCPProxy    = "McpProxy"
	KindMCPMapping  = "McpProxyMapping"
)

// AgentArtifactKinds are the artifact kinds a platform-hosted agent's per-environment artifact can have.
var AgentArtifactKinds = []string{KindAgent, KindRestAPI}
