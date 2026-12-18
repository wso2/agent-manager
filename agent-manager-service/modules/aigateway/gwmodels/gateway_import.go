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

// Core kinds an import can mirror. A template is only ever claimed, never marked.
const (
	CoreKindTemplate      = "llm_provider_template"
	CoreKindProvider      = "llm_provider"
	CoreKindMCPServer     = "mcp_server"
	CoreKindModelEndpoint = "model_endpoint"
	CoreKindModel         = "model"
)

// ImportedArtifact marks a module artifact that a gateway push created. CoreKind and CoreID name the core row it
// mirrors, when it has one.
type ImportedArtifact struct {
	ArtifactUUID uuid.UUID `gorm:"column:artifact_id;primaryKey"`
	OUID         string    `gorm:"column:org_id"`
	CoreKind     *string   `gorm:"column:core_kind"`
	CoreID       *string   `gorm:"column:core_id"`
	SourceLabel  string    `gorm:"column:source_label"`
	CreatedAt    time.Time `gorm:"column:created_at"`
	UpdatedAt    time.Time `gorm:"column:updated_at"`
}

// TableName returns the table name for the ImportedArtifact model
func (ImportedArtifact) TableName() string { return "mod_ai_gateway_imported_artifacts" }

// ImportClaim records a core row the module applied for a handle. Detached keeps later pushes answering "detached".
type ImportClaim struct {
	OUID      string    `gorm:"column:org_id;primaryKey"`
	Kind      string    `gorm:"column:kind;primaryKey"`
	Handle    string    `gorm:"column:handle;primaryKey"`
	CoreID    string    `gorm:"column:core_id"`
	Detached  bool      `gorm:"column:detached"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName returns the table name for the ImportClaim model
func (ImportClaim) TableName() string { return "mod_ai_gateway_import_claims" }

// RefusedTemplate is a template a gateway pushed that a user's template of the same handle refused.
type RefusedTemplate struct {
	OUID           string    `gorm:"column:org_id;primaryKey"`
	GatewayUUID    uuid.UUID `gorm:"column:gateway_id;primaryKey"`
	TemplateHandle string    `gorm:"column:template_handle;primaryKey"`
	CreatedAt      time.Time `gorm:"column:created_at"`
}

// TableName returns the table name for the RefusedTemplate model
func (RefusedTemplate) TableName() string { return "mod_ai_gateway_import_refused_templates" }
