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

package gwctl

import (
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

func TestMCPPlacementChanges(t *testing.T) {
	ep := func(id string, gateways []string) gwmodels.MCPProxyEndpointDTO {
		return gwmodels.MCPProxyEndpointDTO{ID: id, Gateways: gateways}
	}
	placed := []gwmodels.MCPProxyEndpointDTO{ep("a", []string{"g1", "g2"}), ep("b", nil)}
	tests := []struct {
		name      string
		placed    []gwmodels.MCPProxyEndpointDTO
		requested []gwmodels.MCPProxyEndpointDTO
		want      bool
	}{
		{"create without gateways", nil, []gwmodels.MCPProxyEndpointDTO{ep("a", nil)}, false},
		{"create with an empty list", nil, []gwmodels.MCPProxyEndpointDTO{ep("a", []string{})}, false},
		{"create with gateways", nil, []gwmodels.MCPProxyEndpointDTO{ep("a", []string{"g1"})}, true},
		{"same gateways in another order", placed, []gwmodels.MCPProxyEndpointDTO{ep("a", []string{"g2", "g1"}), ep("b", nil)}, false},
		{"omitted gateways keep the placement", placed, []gwmodels.MCPProxyEndpointDTO{ep("a", nil), ep("b", nil)}, false},
		{"an empty list undeploys", placed, []gwmodels.MCPProxyEndpointDTO{ep("a", []string{}), ep("b", nil)}, true},
		{"a gateway added", placed, []gwmodels.MCPProxyEndpointDTO{ep("a", []string{"g1", "g2"}), ep("b", []string{"g3"})}, true},
		{"a placed endpoint removed", placed, []gwmodels.MCPProxyEndpointDTO{ep("b", nil)}, true},
		{"an unplaced endpoint removed", placed, []gwmodels.MCPProxyEndpointDTO{ep("a", nil)}, false},
		{"a new endpoint without gateways", placed, []gwmodels.MCPProxyEndpointDTO{ep("a", nil), ep("b", nil), ep("c", nil)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mcpPlacementChanges(tt.placed, tt.requested); got != tt.want {
				t.Errorf("mcpPlacementChanges() = %v, want %v", got, tt.want)
			}
		})
	}
}
