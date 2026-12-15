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
	"net/http"

	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// URL is a proxy route in project; suffix follows /llm-proxies.
func URL(project, suffix string) string {
	return framework.AIGW("/llm-proxies%s?project=%s", suffix, project)
}

// CreateLLMProxy creates a project-level LLM proxy over an org-level provider.
func CreateLLMProxy(g Gomega, client *framework.AMPClient, doc framework.LLMProxyDocument) framework.LLMProxyDocument {
	return framework.CallJSON[framework.LLMProxyDocument](g, client, http.MethodPost, framework.AIGW("/llm-proxies"), doc, http.StatusCreated)
}

// GetLLMProxy retrieves an LLM proxy by name.
func GetLLMProxy(g Gomega, client *framework.AMPClient, project, name string) framework.LLMProxyDocument {
	return framework.CallJSON[framework.LLMProxyDocument](g, client, http.MethodGet, URL(project, "/"+name), nil, http.StatusOK)
}

// UpdateLLMProxy replaces an LLM proxy.
func UpdateLLMProxy(g Gomega, client *framework.AMPClient, doc framework.LLMProxyDocument) framework.LLMProxyDocument {
	return framework.CallJSON[framework.LLMProxyDocument](g, client, http.MethodPut,
		URL(doc.Metadata.Project(), "/"+doc.Metadata.Name), doc, http.StatusOK)
}

// DeleteLLMProxy deletes an LLM proxy.
func DeleteLLMProxy(g Gomega, client *framework.AMPClient, project, name string) {
	framework.Call(g, client, http.MethodDelete, URL(project, "/"+name), nil, http.StatusNoContent)
}
