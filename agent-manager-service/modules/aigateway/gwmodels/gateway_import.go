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

import "github.com/google/uuid"

// Where an artifact or template was first created.
const (
	OriginControlPlane = "control_plane"
	OriginGateway      = "gateway"
)

// What a GatewayImport's TargetID names.
const (
	ImportTargetArtifact = "artifact"
	ImportTargetTemplate = "template"
)

// GatewayImport marks an artifact or template as created on a gateway. TargetID is the artifact or template id,
// as TargetKind says; kind and handle come from that row, state and the gateway's deployed time from the status row.
type GatewayImport struct {
	ID                 uuid.UUID  `gorm:"column:id;primaryKey"`
	OrgID              string     `gorm:"column:org_id"`
	TargetKind         string     `gorm:"column:target_kind"`
	TargetID           uuid.UUID  `gorm:"column:target_id"`
	DeployedArtifactID *uuid.UUID `gorm:"column:deployed_artifact_id"`
	GatewayID          uuid.UUID  `gorm:"column:gateway_id"`
	ConfigHash         string     `gorm:"column:config_hash"`
}

// TableName returns the table name.
func (GatewayImport) TableName() string { return "mod_ai_gateway_gateway_imports" }

// ImportOrigin is where an artifact or template was created and, for one a gateway created, that gateway. The name
// is empty when the gateway no longer exists.
type ImportOrigin struct {
	Origin, SourceGatewayID, SourceGatewayName string
}
