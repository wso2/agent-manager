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

package agent

import (
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// CreateAgentParams holds parameters for creating any type of agent.
type CreateAgentParams struct {
	OrgName     string
	ProjectName string
	Request     framework.CreateAgentRequest
}

// CreateAgent creates an agent and returns the response.
func CreateAgent(g Gomega, client *framework.AMPClient, params *CreateAgentParams) framework.AgentDocument {
	resp, err := client.Post("/api/v1/agents", params.Request.Document(params.ProjectName))
	g.Expect(err).NotTo(HaveOccurred(), "create agent request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 202)

	return framework.DecodeBody[framework.AgentDocument](g, resp)
}
