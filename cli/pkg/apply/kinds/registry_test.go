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

package kinds

import (
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// TestRegistryCoversEveryKind guards against a new kind being added to the
// apply order without a handler, which would fail every document of it.
func TestRegistryCoversEveryKind(t *testing.T) {
	c, err := amsvc.NewClientWithResponses("http://127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	reg := Registry(c)
	for _, kind := range []string{
		apply.KindAgent, apply.KindAgentModelConfig, apply.KindAgentMcpConfig, apply.KindAgentA2A,
		apply.KindAgentGatewaySettings, apply.KindAgentModelConfigSet, apply.KindAgentMcpConfigSet,
		apply.KindLlmProvider, apply.KindLlmProviderGatewayConfig, apply.KindMcpServer,
		apply.KindMcpProxy, apply.KindMcpProxyScope, apply.KindModel, apply.KindModelGatewayConfig,
		apply.KindModelEndpoint, apply.KindModelEndpointGatewayConfig,
	} {
		h, ok := reg[kind]
		if !ok || h == nil {
			t.Errorf("no handler registered for %s", kind)
			continue
		}
		if h.Kind() != kind {
			t.Errorf("handler for %s reports kind %s", kind, h.Kind())
		}
	}
}
