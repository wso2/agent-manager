//go:build integration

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

package gwctl_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
)

// llmProviderDoc is a provider document on the built-in openai template.
func llmProviderDoc(handle string, gateways ...string) map[string]any {
	spec := map[string]any{
		"displayName": "Provider " + handle,
		"version":     "v1.0",
		"context":     "/" + handle,
		"template":    "openai",
		"upstream": map[string]any{
			"main": map[string]any{
				"url":  "https://api.openai.com/v1",
				"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "Bearer sk-test"},
			},
		},
	}
	if gateways != nil {
		spec["gateways"] = gateways
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "LlmProvider",
		"metadata":   map[string]any{"name": handle},
		"spec":       spec,
	}
}

// llmCreateProvider creates a provider through the API and returns its document.
func llmCreateProvider(t *testing.T, a *routeAPI, handle string, gateways ...string) gwspec.LlmProviderDocument {
	t.Helper()
	doc := expectInto[gwspec.LlmProviderDocument](t, a.do(http.MethodPost, "/llm-providers", llmProviderDoc(handle, gateways...)), http.StatusCreated)
	require.NotNil(t, doc.Metadata.Uid)
	return doc
}

// llmProxyDoc is a proxy document in project on provider (a handle or UUID); gateways nil leaves the placement alone.
func llmProxyDoc(project, provider, name string, gateways []string) map[string]any {
	spec := map[string]any{"provider": provider, "version": "v1.0", "context": "/" + name, "description": "proxy " + name}
	if gateways != nil {
		spec["gateways"] = gateways
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "LlmProxy",
		"metadata":   map[string]any{"name": name, "annotations": map[string]any{"ai-control-plane.choreolabs.com/project-id": project}},
		"spec":       spec,
	}
}

// llmProxyURL is a proxy route in project; suffix follows /llm-proxies and query is any further query string.
func llmProxyURL(project, suffix, query string) string {
	url := "/llm-proxies" + suffix + "?project=" + project
	if query != "" {
		url += "&" + query
	}
	return url
}

// llmCreateProxy creates a proxy in project through the API and returns its document.
func llmCreateProxy(t *testing.T, a *routeAPI, project, providerUUID, name string, gateways ...string) gwspec.LlmProxyDocument {
	t.Helper()
	return expectInto[gwspec.LlmProxyDocument](t,
		a.do(http.MethodPost, "/llm-proxies", llmProxyDoc(project, providerUUID, name, gateways)), http.StatusCreated)
}

// llmProxyUUID is the proxy's id as a UUID.
func llmProxyUUID(t *testing.T, p gwspec.LlmProxyDocument) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(*p.Metadata.Uid)
	require.NoError(t, err)
	return id
}
