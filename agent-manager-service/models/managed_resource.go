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
	"time"

	"github.com/google/uuid"
)

// The kinds of core resource a module may manage, as managed_resources.kind names them.
const (
	ManagedKindLLMProviderTemplate = "llm_provider_template/v1"
	ManagedKindLLMProvider         = "llm_provider/v1"
	ManagedKindMCPServer           = "mcp_server/v1"
	ManagedKindModelEndpoint       = "model_endpoint/v1"
	ManagedKindModel               = "model/v1"
)

// ManagedResource records that a module manages a core row.
type ManagedResource struct {
	Kind        string    `gorm:"column:kind;primaryKey"`
	ResourceID  uuid.UUID `gorm:"column:resource_id;primaryKey"`
	OrgID       uuid.UUID `gorm:"column:org_id"`
	Manager     string    `gorm:"column:manager"`
	SourceLabel string    `gorm:"column:source_label"`
	Revision    int64     `gorm:"column:revision"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

func (ManagedResource) TableName() string { return "managed_resources" }

// ManagedStatus is how the API reports a managed row: which module manages it, from where, and what users may
// still change.
type ManagedStatus struct {
	Manager            string
	ManagerDisplayName string
	ManagerActive      bool
	SourceLabel        string
	EditableFields     []string
}

// ManagedEditableFields are the spec fields users may change on a managed row, of every kind.
var ManagedEditableFields = []string{"description"}
