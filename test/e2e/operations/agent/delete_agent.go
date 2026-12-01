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
	"github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// DeleteAgent deletes an agent by name.
func DeleteAgent(g Gomega, client *framework.AMPClient, orgName, projName, agentName string) {
	path := AgentPath(projName, agentName)

	resp, err := client.Delete(path)
	g.Expect(err).NotTo(HaveOccurred(), "delete agent request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 204)
}

// DeleteAgentBestEffort deletes a disposable per-run agent and ignores the
// outcome. Intended for AfterAll teardown to free cluster CPU between suites: it
// never fails the spec, since a wedged deployment can make the delete return a
// non-204 status.
func DeleteAgentBestEffort(client *framework.AMPClient, orgName, projName, agentName string) {
	path := AgentPath(projName, agentName)
	resp, err := client.Delete(path)
	if err != nil {
		ginkgo.GinkgoWriter.Printf("teardown: delete agent %q failed: %v\n", agentName, err)
		return
	}
	defer resp.Body.Close()
	ginkgo.GinkgoWriter.Printf("teardown: deleted agent %q (status %d)\n", agentName, resp.StatusCode)
}
