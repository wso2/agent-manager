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
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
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

// providerGatewayFields are the fields of a provider document's spec that are the gateway's: seedProviderErr puts
// them through the gateway-config route, and the rest through the core's provider route.
var providerGatewayFields = map[string]bool{
	"context": true, "vhost": true, "resilience": true, "accessControl": true, "rateLimiting": true,
	"policies": true, "security": true, "inCatalog": true, "gateways": true,
}

// seedProviderErr stores a provider document as a client does: the provider through the core's route, then its
// gateway settings and placement through the gateway's gateway-config route. It returns the provider as the gateway
// reads it.
func seedProviderErr(t *testing.T, a *routeAPI, doc map[string]any) (*gwmodels.LLMProvider, error) {
	t.Helper()
	spec, _ := doc["spec"].(map[string]any)
	handle, _ := doc["metadata"].(map[string]any)["name"].(string)
	coreSpec := map[string]any{}
	gatewayConfig := map[string]any{}
	for k, v := range spec {
		switch {
		case providerGatewayFields[k]:
			gatewayConfig[k] = v
		case k != "version":
			coreSpec[k] = v
		}
	}
	coreDoc := map[string]any{
		"apiVersion": doc["apiVersion"], "kind": doc["kind"], "metadata": map[string]any{"name": handle}, "spec": coreSpec,
	}
	if rec := a.do(http.MethodPost, "/llm-providers", coreDoc); rec.Code != http.StatusCreated {
		return nil, fmt.Errorf("create the provider: %d %s", rec.Code, rec.Body.String())
	}
	if rec := a.do(http.MethodPut, llmProviderGatewayConfigPath(handle), gatewayConfig); rec.Code != http.StatusOK {
		return nil, fmt.Errorf("set the provider's gateway config: %d %s", rec.Code, rec.Body.String())
	}
	return aigateway.Current().LLMProviderService.Get(context.Background(), handle, a.org)
}

// llmProviderGatewayConfigPath is the gateway-config route of the provider with the handle.
func llmProviderGatewayConfigPath(handle string) string {
	return "/llm-providers/" + handle + "/gateway-config"
}

// seedProvider is seedProviderErr for a provider that must be stored; it returns its document's metadata.
func seedProvider(t *testing.T, a *routeAPI, doc map[string]any) apiv1.LlmProviderDocument {
	t.Helper()
	created, err := seedProviderErr(t, a, doc)
	require.NoError(t, err)
	uid := created.UUID.String()
	return apiv1.LlmProviderDocument{Metadata: apiv1.DocumentMetadata{Name: created.Configuration.Handle, Uid: &uid}}
}

// undeployProvider takes the provider off every gateway it is placed on.
func undeployProvider(t *testing.T, a *routeAPI, uid string) {
	t.Helper()
	expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(uid), map[string]any{"gateways": []string{}}), http.StatusOK)
}

// llmCreateProvider stores a provider on the built-in openai template, placed on gateways (handles).
func llmCreateProvider(t *testing.T, a *routeAPI, handle string, gateways ...string) apiv1.LlmProviderDocument {
	t.Helper()
	return seedProvider(t, a, llmProviderDoc(handle, gateways...))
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
func llmCreateProxy(t *testing.T, a *routeAPI, project, providerUUID, name string, gateways ...string) apiv1.LlmProxyDocument {
	t.Helper()
	return expectInto[apiv1.LlmProxyDocument](t,
		a.do(http.MethodPost, "/llm-proxies", llmProxyDoc(project, providerUUID, name, gateways)), http.StatusCreated)
}

// llmProxyUUID is the proxy's id as a UUID.
func llmProxyUUID(t *testing.T, p apiv1.LlmProxyDocument) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(*p.Metadata.Uid)
	require.NoError(t, err)
	return id
}
