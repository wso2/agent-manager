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
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

func TestValidateAgentTypeAcceptsA2A(t *testing.T) {
	subType := "a2a-agent"
	err := validateAgentType(apiv1.AgentType{Type: string(AgentTypeAPI), SubType: &subType}, string(InternalAgent))
	assert.NoError(t, err)
}

// The agent type is derived from provisioning on reads, so a create that names
// the other one is refused rather than silently reported back differently.
func TestValidateAgentCreatePayloadRejectsMismatchedAgentType(t *testing.T) {
	request := externalAgentRequest("")
	request.AgentType.Type = string(AgentTypeAPI)
	err := ValidateAgentCreatePayload(request)
	require.Error(t, err)
	assert.ErrorContains(t, err, `agentType.type must be "external-agent-api"`)
}

func externalAgentRequest(subType string) apiv1.CreateAgentRequest {
	return apiv1.CreateAgentRequest{
		Name:         "trip-planner",
		DisplayName:  "Trip Planner",
		Provisioning: apiv1.Provisioning{Type: string(ExternalAgent)},
		AgentType:    &apiv1.AgentType{Type: string(AgentTypeExternalAPI), SubType: &subType},
	}
}

// The service ignores an external subtype, so none is worth rejecting.
func TestValidateAgentCreatePayloadKeepsExternalSubTypesFreeForm(t *testing.T) {
	for _, subType := range []string{"a2a-agent", "A2A-Agent", "custom-api", "My Custom Agent!"} {
		assert.NoError(t, ValidateAgentCreatePayload(externalAgentRequest(subType)), subType)
	}
}

func TestCreateRejectsHealthChecksForExternalAgents(t *testing.T) {
	tcp := "TCP"
	request := externalAgentRequest("")
	require.NoError(t, ValidateAgentCreatePayload(request))
	request.HealthChecks = &apiv1.HealthChecks{Readiness: &apiv1.HealthCheck{Type: &tcp}}
	assert.ErrorContains(t, ValidateAgentCreatePayload(request), "only allowed for internal agents built from a repository")
}
