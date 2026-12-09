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
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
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

// seedProviderErr stores a provider document's gateway half through the gateway's own provider service, as the
// gateway's provider routes did before the core took the provider documents over. The gateway keeps its
// providers until it reads them from the core; until then its tests seed them this way.
func seedProviderErr(t *testing.T, a *routeAPI, doc map[string]any) (*gwmodels.LLMProvider, error) {
	t.Helper()
	spec, _ := doc["spec"].(map[string]any)
	raw, err := json.Marshal(spec)
	require.NoError(t, err)
	var req apiv1.CreateLLMProviderRequest
	require.NoError(t, json.Unmarshal(raw, &req))
	req.Id, _ = doc["metadata"].(map[string]any)["name"].(string)
	req.Name, _ = spec["displayName"].(string)

	gw := aigateway.Current()
	ctx := modkit.WithOrgID(context.Background(), a.org)
	gateways, err := gw.LLMProviderService.ResolveGatewayHandles(a.org, req.Gateways)
	if err != nil {
		return nil, err
	}
	provider := gwconv.ConvertSpecToModelLLMProvider(&req, a.org)
	var created *gwmodels.LLMProvider
	if len(gateways) > 0 {
		resp, err := gw.LLMProviderService.CreateAndDeploy(ctx, a.org, "system", provider, gateways, gw.LLMProviderDeploymentService)
		if err != nil {
			return nil, err
		}
		created = resp.Provider
	} else if created, err = gw.LLMProviderService.Create(ctx, a.org, "system", provider); err != nil {
		return nil, err
	}
	if inCatalog, _ := spec["inCatalog"].(bool); inCatalog {
		if _, err := gw.LLMProviderService.UpdateCatalogStatus(created.UUID.String(), a.org, true); err != nil {
			return nil, err
		}
	}
	return created, nil
}

// seedProvider is seedProviderErr for a provider that must be stored; it returns its document's metadata.
func seedProvider(t *testing.T, a *routeAPI, doc map[string]any) apiv1.LlmProviderDocument {
	t.Helper()
	created, err := seedProviderErr(t, a, doc)
	require.NoError(t, err)
	uid := created.UUID.String()
	return apiv1.LlmProviderDocument{Metadata: apiv1.DocumentMetadata{Name: created.Artifact.Handle, Uid: &uid}}
}

// undeployProvider takes the provider off every gateway it is placed on.
func undeployProvider(t *testing.T, a *routeAPI, uid string) {
	t.Helper()
	gw := aigateway.Current()
	existing, err := gw.LLMProviderService.Get(uid, a.org)
	require.NoError(t, err)
	_, err = gw.LLMProviderService.UpdateAndSync(modkit.WithOrgID(context.Background(), a.org), uid, a.org, existing,
		[]string{}, gw.LLMProviderDeploymentService)
	require.NoError(t, err)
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
