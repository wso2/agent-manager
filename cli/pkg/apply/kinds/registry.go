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
	"github.com/wso2/agent-manager/cli/pkg/apply"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// Registry returns a handler for every document kind apply understands, so
// the commands wire the whole engine from one place. A kind missing here makes
// every document of that kind fail, including the internal Set kinds that
// Expand creates for agents with config lists.
func Registry(c *amsvc.ClientWithResponses) apply.Registry {
	reg := apply.Registry{}
	for _, h := range []apply.Handler{
		NewMcpServer(c),
		NewLlmProvider(c),
		NewMcpProxy(c),
		NewMcpProxyScope(c),
		NewLlmProviderGatewayConfig(c),
		NewModelEndpoint(c),
		NewModelEndpointGatewayConfig(c),
		NewModel(c),
		NewModelGatewayConfig(c),
		NewAgent(c),
		NewGatewaySettings(c),
		NewA2A(c),
		NewModelConfig(c),
		NewMcpConfig(c),
		NewModelConfigSet(c),
		NewMcpConfigSet(c),
	} {
		reg[h.Kind()] = h
	}
	return reg
}
