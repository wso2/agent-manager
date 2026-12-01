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
	"fmt"
	"net/url"

	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// GenerateAgentToken generates a JWT token for an agent.
func GenerateAgentToken(g Gomega, client *framework.AMPClient, orgName, projName, agentName, environment string, expiresIn string) framework.TokenResponse {
	path := fmt.Sprintf("/api/v1/agents/%s/token?%s", url.PathEscape(agentName), url.Values{"project": {projName}, "environment": {environment}}.Encode())

	req := framework.TokenRequest{
		ExpiresIn: expiresIn,
	}

	resp, err := client.Post(path, req)
	g.Expect(err).NotTo(HaveOccurred(), "generate token request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 200)

	return framework.DecodeBody[framework.TokenResponse](g, resp)
}
