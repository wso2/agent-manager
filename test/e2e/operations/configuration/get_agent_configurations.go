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

package configuration

import (
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// GetAgentConfigurations reads an agent's AI Gateway settings and the state of its LLM and MCP bindings.
func GetAgentConfigurations(g Gomega, client *framework.AMPClient, projName, agentName string) framework.AgentGatewayConfiguration {
	resp, err := client.Get(framework.GWAgent(projName, agentName, "/configurations"))
	g.Expect(err).NotTo(HaveOccurred(), "get agent configurations request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 200)

	return framework.DecodeBody[framework.AgentGatewayConfiguration](g, resp)
}
