// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
)

// The connection records name the host the credentials actually go to.
// Bedrock's first catalog endpoint is STS, which is called only to assume a
// role; recording it for every connection named a host never contacted.
func TestAuditConnectionEndpoint_NamesTheEndpointTheConnectionCalls(t *testing.T) {
	bedrock := func(role string, disabled ...string) *models.ShadowConnection {
		return &models.ShadowConnection{Provider: models.ShadowProviderBedrock, Config: models.ShadowConnectionConfig{
			RoleARN:          role,
			DisabledServices: disabled,
			Endpoints: map[string]string{
				sa.EPBedrockSTS:       "https://sts.{region}.amazonaws.com",
				sa.EPBedrockAgentCore: "http://shadow-mock.shadow-mock.svc.cluster.local/bedrock",
				sa.EPBedrockRegistry:  "https://agent-registry-control.{region}.api.aws",
				sa.EPBedrockAgent:     "https://bedrock-agent.{region}.amazonaws.com",
			},
		}}
	}

	assert.Equal(t, "http://shadow-mock.shadow-mock.svc.cluster.local/bedrock", auditConnectionEndpoint(bedrock("")),
		"no role: STS is never called")
	assert.Equal(t, "https://sts.region.amazonaws.com", auditConnectionEndpoint(bedrock("arn:aws:iam::123456789012:role/scan")),
		"with a role, STS is where the access key goes first")
	assert.Equal(t, "https://agent-registry-control.region.api.aws",
		auditConnectionEndpoint(bedrock("", sa.OptBedrockAgentCore)), "an unticked service is not called")

	openai := &models.ShadowConnection{Provider: models.ShadowProviderOpenAI, Config: models.ShadowConnectionConfig{
		Endpoints: map[string]string{sa.EPOpenAIAPI: "https://api.openai.com/v1"},
	}}
	assert.Equal(t, "https://api.openai.com/v1", auditConnectionEndpoint(openai))

	custom := &models.ShadowConnection{Provider: models.ShadowProviderCustom}
	assert.Empty(t, auditConnectionEndpoint(custom), "an uploaded inventory has no endpoint")
}
