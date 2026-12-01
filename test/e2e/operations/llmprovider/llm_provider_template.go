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

package llmprovider

import (
	"net/url"

	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// templatesPath is the LLM provider template collection.
const templatesPath = "/m/ai-gateway/llm-provider-templates"

// CreateLLMProviderTemplate creates an LLM provider template from its document.
func CreateLLMProviderTemplate(g Gomega, client *framework.AMPClient, doc framework.LLMProviderTemplateDocument) framework.LLMProviderTemplateDocument {
	resp, err := client.Post(templatesPath, doc)
	g.Expect(err).NotTo(HaveOccurred(), "create LLM provider template request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 201)

	return framework.DecodeBody[framework.LLMProviderTemplateDocument](g, resp)
}

// ListLLMProviderTemplates returns all LLM provider templates.
func ListLLMProviderTemplates(g Gomega, client *framework.AMPClient) framework.LLMProviderTemplateList {
	resp, err := client.Get(templatesPath)
	g.Expect(err).NotTo(HaveOccurred(), "list LLM provider templates request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 200)

	return framework.DecodeBody[framework.LLMProviderTemplateList](g, resp)
}

// DeleteLLMProviderTemplate deletes an LLM provider template by handle.
func DeleteLLMProviderTemplate(g Gomega, client *framework.AMPClient, templateID string) {
	resp, err := client.Delete(templatesPath + "/" + url.PathEscape(templateID))
	g.Expect(err).NotTo(HaveOccurred(), "delete LLM provider template request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 204)
}
