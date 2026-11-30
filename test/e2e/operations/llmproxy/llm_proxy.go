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
		URL(doc.Metadata.Project, "/"+doc.Metadata.Name), doc, http.StatusOK)
}

// DeleteLLMProxy deletes an LLM proxy.
func DeleteLLMProxy(g Gomega, client *framework.AMPClient, project, name string) {
	framework.Call(g, client, http.MethodDelete, URL(project, "/"+name), nil, http.StatusNoContent)
}
