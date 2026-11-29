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

// AgentModelBinding is a type `model` agent configuration in one environment: the Model the agent calls, the
// endpoint it calls it on, and the Model key it was issued.
type AgentModelBinding struct {
	ConfigUUID      uuid.UUID `gorm:"column:config_id;primaryKey"`
	EnvironmentUUID uuid.UUID `gorm:"column:environment_id;primaryKey"`
	OrgID           string    `gorm:"column:org_id"`
	ModelUUID       uuid.UUID `gorm:"column:model_id"`
	EndpointHandle  string    `gorm:"column:endpoint_handle"`
	GatewayUUID     uuid.UUID `gorm:"column:gateway_id"`
	KeyName         string    `gorm:"column:key_name"`
	CreatedAt       time.Time `gorm:"column:created_at"`
}

// TableName is the agent Model binding table.
func (AgentModelBinding) TableName() string { return "mod_ai_gateway_agent_model_config_model" }
