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

package utils

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

func TestConvertToAgentResponse_ExternalNeverSurfacesSubType(t *testing.T) {
	got := ConvertToAgentResponse(&models.AgentResponse{
		Provisioning: models.Provisioning{Type: string(ExternalAgent)},
		Type:         models.AgentType{Type: "external-agent-api", SubType: "a2a-agent"},
	})
	assert.Nil(t, got.AgentType.SubType)
}

func TestConvertToAgentResponse_ExternalOmitsEmptySubType(t *testing.T) {
	got := ConvertToAgentResponse(&models.AgentResponse{
		Provisioning: models.Provisioning{Type: string(ExternalAgent)},
		Type:         models.AgentType{Type: "external-agent-api"},
	})
	assert.Nil(t, got.AgentType.SubType)
}
