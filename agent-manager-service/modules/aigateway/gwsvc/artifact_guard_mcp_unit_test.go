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

package gwsvc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

func TestSamePlanSet(t *testing.T) {
	tests := []struct {
		name              string
		requested, stored []string
		same              bool
	}{
		{"both empty", nil, []string{}, true},
		{"same order", []string{"gold", "silver"}, []string{"gold", "silver"}, true},
		{"other order", []string{"silver", "gold"}, []string{"gold", "silver"}, true},
		{"blanks and repeats are ignored", []string{" gold", "gold", ""}, []string{"gold"}, true},
		{"a plan added", []string{"gold", "silver"}, []string{"gold"}, false},
		{"a plan dropped", []string{"gold"}, []string{"gold", "silver"}, false},
		{"a plan swapped", []string{"bronze"}, []string{"gold"}, false},
		{"none against some", nil, []string{"gold"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.same, samePlanSet(tc.requested, tc.stored))
		})
	}
}

func TestMCPBindingArtifactsSkipsUnboundEnvironments(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	proxy := &gwmodels.MCPProxy{Endpoints: []gwmodels.MCPProxyEndpoint{
		{Environments: []gwmodels.MCPProxyEndpointEnvironment{{ArtifactUUID: a}, {ArtifactUUID: uuid.Nil}}},
		{Environments: []gwmodels.MCPProxyEndpointEnvironment{{ArtifactUUID: b}}},
	}}

	assert.Equal(t, []uuid.UUID{a, b}, mcpBindingArtifacts(proxy))
	assert.Empty(t, mcpBindingArtifacts(&gwmodels.MCPProxy{}))
}
