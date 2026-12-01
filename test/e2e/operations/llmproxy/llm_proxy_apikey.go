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

package llmproxy

import (
	"fmt"

	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// CreateLLMProxyAPIKey creates an API key for an LLM proxy.
func CreateLLMProxyAPIKey(g Gomega, client *framework.AMPClient, orgName, projName, proxyID string, req framework.CreateLLMAPIKeyRequest) framework.CreateLLMAPIKeyResponse {
	path := fmt.Sprintf("/m/ai-gateway/orgs/%s/projects/%s/llm-proxies/%s/api-keys",
		orgName, projName, proxyID)

	resp, err := client.Post(path, req)
	g.Expect(err).NotTo(HaveOccurred(), "create LLM proxy API key request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 201)

	return framework.DecodeBody[framework.CreateLLMAPIKeyResponse](g, resp)
}
