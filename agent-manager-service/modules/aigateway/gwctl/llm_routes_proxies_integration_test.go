//go:build integration

// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
)

// llmProxiesPath is the proxies collection of project.
func llmProxiesPath(project string) string { return "/orgs/{org}/projects/" + project + "/llm-proxies" }

// A proxy is created in a project, listed, read, updated and deleted.
func TestLLMRoutesProxyLifecycle(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	projectID := dbtest.EnsureProject(t, a.db, a.org, project)
	providerUID := *llmCreateProvider(t, a, unique("prov")).Metadata.Uid
	name := unique("px")

	created := llmCreateProxy(t, a, project, providerUID, name)
	require.Equal(t, projectID.String(), created.ProjectId)
	require.Equal(t, providerUID, created.ProviderUuid)
	require.Equal(t, name, *created.Configuration.Name)
	require.Equal(t, "proxy "+name, *created.Description)

	list := expectInto[gwspec.LLMProxyListResponse](t, a.do(http.MethodGet, llmProxiesPath(project)+"?limit=999&offset=-1", nil), http.StatusOK)
	require.EqualValues(t, 1, list.Total)
	require.EqualValues(t, 100, list.Limit, "the limit is capped")
	require.EqualValues(t, 0, list.Offset)
	require.Equal(t, created.Uuid, list.Proxies[0].Uuid)

	got := expectInto[gwspec.LLMProxyResponse](t, a.do(http.MethodGet, llmProxiesPath(project)+"/"+name, nil), http.StatusOK)
	require.Equal(t, created.Uuid, got.Uuid)

	updated := expectInto[gwspec.LLMProxyResponse](t, a.do(http.MethodPut, llmProxiesPath(project)+"/"+name, map[string]any{
		"description":   "changed",
		"providerUuid":  providerUID,
		"configuration": map[string]any{"name": name, "version": "v1.0", "context": "/" + name, "provider": providerUID},
	}), http.StatusOK)
	require.Equal(t, "changed", *updated.Description)

	got = expectInto[gwspec.LLMProxyResponse](t, a.do(http.MethodGet, llmProxiesPath(project)+"/"+name, nil), http.StatusOK)
	require.Equal(t, "changed", *got.Description, "the update is stored")

	rec := a.do(http.MethodDelete, llmProxiesPath(project)+"/"+name, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	rec = a.do(http.MethodGet, llmProxiesPath(project)+"/"+name, nil)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	require.Equal(t, "LLM proxy not found", errorMessage(t, rec))
	list = expectInto[gwspec.LLMProxyListResponse](t, a.do(http.MethodGet, llmProxiesPath(project), nil), http.StatusOK)
	require.EqualValues(t, 0, list.Total)
}

// Proxy routes map an unknown project, bad input, unknown references and duplicates to their statuses.
func TestLLMRoutesProxyErrors(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	providerUID := *llmCreateProvider(t, a, unique("prov")).Metadata.Uid
	existing := unique("px")
	llmCreateProxy(t, a, project, providerUID, existing)
	base := llmProxiesPath(project)
	noProject := llmProxiesPath(unique("noproj"))
	unknownProvider := uuid.NewString()
	missing := unique("missing")

	noName := llmProxyBody(providerUID, "")
	unknownRef := llmProxyBody(unknownProvider, unique("px"))

	tests := []struct {
		name    string
		method  string
		path    string
		body    any
		status  int
		message string
	}{
		{"create in an unknown project", http.MethodPost, noProject, llmProxyBody(providerUID, unique("px")), http.StatusNotFound, "Project not found"},
		{"create malformed body", http.MethodPost, base, "{", http.StatusBadRequest, "Invalid request body"},
		{
			"create with a non-UUID provider", http.MethodPost, base, llmProxyBody("not-a-uuid", unique("px")), http.StatusBadRequest,
			"Invalid UUID in request",
		},
		{"create without a name", http.MethodPost, base, noName, http.StatusBadRequest, "Invalid input"},
		{"create on an unknown provider", http.MethodPost, base, unknownRef, http.StatusBadRequest, "Referenced provider not found"},
		{"create a duplicate", http.MethodPost, base, llmProxyBody(providerUID, existing), http.StatusConflict, "LLM proxy already exists"},
		{"list an unknown project", http.MethodGet, noProject, nil, http.StatusNotFound, "Project not found"},
		{"get in an unknown project", http.MethodGet, noProject + "/" + existing, nil, http.StatusNotFound, "Project not found"},
		{"get an unknown proxy", http.MethodGet, base + "/" + missing, nil, http.StatusNotFound, "LLM proxy not found"},
		{"update in an unknown project", http.MethodPut, noProject + "/" + existing, map[string]any{}, http.StatusNotFound, "Project not found"},
		{"update malformed body", http.MethodPut, base + "/" + existing, "{", http.StatusBadRequest, "Invalid request body"},
		{
			"update with a non-UUID provider", http.MethodPut, base + "/" + existing,
			map[string]any{"providerUuid": "nope"},
			http.StatusBadRequest,
			"Invalid UUID in request",
		},
		{
			"update an unknown proxy", http.MethodPut, base + "/" + missing,
			map[string]any{"providerUuid": providerUID},
			http.StatusNotFound,
			"LLM proxy not found",
		},
		{"delete in an unknown project", http.MethodDelete, noProject + "/" + existing, nil, http.StatusNotFound, "Project not found"},
		{"delete an unknown proxy", http.MethodDelete, base + "/" + missing, nil, http.StatusNotFound, "LLM proxy not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := a.do(tt.method, tt.path, tt.body)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			require.Equal(t, tt.message, errorMessage(t, rec))
		})
	}

	list := expectInto[gwspec.LLMProxyListResponse](t, a.do(http.MethodGet, base, nil), http.StatusOK)
	require.EqualValues(t, 1, list.Total, "no refused create is stored")
}

// Each proxy route needs its own permission.
func TestLLMRoutesProxyNeedsScope(t *testing.T) {
	a := newRouteAPI(t)
	base := llmProxiesPath("p")
	read := withScopes(scope(gwperm.LLMProxyRead))
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, base},
		{http.MethodPut, base + "/x"},
		{http.MethodDelete, base + "/x"},
	} {
		rec := a.do(tc.method, tc.path, nil, read)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s: %s", tc.method, tc.path, rec.Body.String())
	}
	write := withScopes(scope(gwperm.LLMProxyCreate), scope(gwperm.LLMProxyUpdate), scope(gwperm.LLMProxyDelete))
	for _, p := range []string{base, base + "/x"} {
		rec := a.do(http.MethodGet, p, nil, write)
		require.Equal(t, http.StatusForbidden, rec.Code, "GET %s: %s", p, rec.Body.String())
	}
}

// The console's edit page puts back the whole proxy; on one a gateway created, a description edit goes through.
func TestLLMRoutesImportedProxyRoundTrip(t *testing.T) {
	a := newINTAPI(t)
	dbtest.EnsureProject(t, a.db, a.org, "Test")
	a.importArtifact(importProviderItem("p1"))
	a.importArtifact(gatewayArtifactItem("LlmProxy", "x1", map[string]any{
		"displayName": "Proxy x1", "version": "v1.0", "context": "/x1",
		"provider": map[string]any{
			"id":   "p1",
			"auth": map[string]any{"type": "api-key", "header": "x-api-key", "value": "sk-proxy-secret"},
		},
	}, map[string]any{"gateway.api-platform.wso2.com/project-id": "Test"}))

	rec := a.roundTrip(llmProxiesPath("Test")+"/x1", func(doc map[string]any) { doc["description"] = "round trip" })

	got := expectInto[gwspec.LLMProxyResponse](t, rec, http.StatusOK)
	require.Equal(t, "round trip", *got.Description)
}

// A proxy shows where it was created, on a read and in the list.
func TestLLMRoutesProxyOrigin(t *testing.T) {
	a := newINTAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	own := unique("px")
	llmCreateProxy(t, a.routeAPI, project, *llmCreateProvider(t, a.routeAPI, unique("prov")).Metadata.Uid, own)
	a.importArtifact(importProviderItem("p1"))
	a.importArtifact(gatewayArtifactItem("LlmProxy", "x1", map[string]any{
		"displayName": "Proxy x1", "version": "v1.0", "context": "/x1",
		"provider": map[string]any{"id": "p1"},
	}, map[string]any{"gateway.api-platform.wso2.com/project-id": project}))
	gwID, gwName := a.gateway.UUID.String(), a.gateway.DisplayName

	origin, srcID, srcName := originOf(expect(t, a.do(http.MethodGet, llmProxiesPath(project)+"/"+own, nil), http.StatusOK))
	require.Equal(t, "control_plane", origin)
	require.Nil(t, srcID)
	require.Nil(t, srcName)
	origin, srcID, srcName = originOf(expect(t, a.do(http.MethodGet, llmProxiesPath(project)+"/x1", nil), http.StatusOK))
	require.Equal(t, "gateway", origin)
	require.Equal(t, gwID, srcID)
	require.Equal(t, gwName, srcName)

	list := expectInto[struct{ Proxies []map[string]any }](t, a.do(http.MethodGet, llmProxiesPath(project), nil), http.StatusOK)
	require.Len(t, list.Proxies, 2)
	byOrigin := map[any]any{}
	for _, p := range list.Proxies {
		o, id, _ := originOf(p)
		byOrigin[o] = id
	}
	require.Equal(t, map[any]any{"control_plane": nil, "gateway": gwID}, byOrigin)
}

// Editing the description of a proxy a gateway created answers with the gateway that created it.
func TestLLMRoutesImportedProxyUpdateOrigin(t *testing.T) {
	a := newINTAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	a.importArtifact(importProviderItem("p1"))
	a.importArtifact(gatewayArtifactItem("LlmProxy", "x1", map[string]any{
		"displayName": "Proxy x1", "version": "v1.0", "context": "/x1", "provider": map[string]any{"id": "p1"},
	}, map[string]any{"gateway.api-platform.wso2.com/project-id": project}))

	rec := a.roundTrip(llmProxiesPath(project)+"/x1", func(doc map[string]any) { doc["description"] = "edited" })

	origin, srcID, srcName := originOf(expect(t, rec, http.StatusOK))
	require.Equal(t, "gateway", origin)
	require.Equal(t, a.gateway.UUID.String(), srcID)
	require.Equal(t, a.gateway.DisplayName, srcName)
}

// A proxy a gateway created keeps its runtime there: a PUT that changes it, a DELETE while the gateway runs it, and
// a deploy, undeploy or restore are 409s naming the gateway, and its deployment stays as the gateway reported it.
func TestLLMRoutesImportedProxyRuntimeChangesAre409(t *testing.T) {
	a := newINTAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	a.importArtifact(importProviderItem("p1"))
	a.importArtifact(gatewayArtifactItem("LlmProxy", "x1", map[string]any{
		"displayName": "Proxy x1", "version": "v1.0", "context": "/x1", "provider": map[string]any{"id": "p1"},
	}, map[string]any{"gateway.api-platform.wso2.com/project-id": project}))
	path := llmProxiesPath(project) + "/x1"
	id := expectInto[gwspec.LLMProxyResponse](t, a.do(http.MethodGet, path, nil), http.StatusOK).Uuid
	before := a.gatewayStatus(id)
	query := llmDeploymentQuery(before.DeploymentID.String(), a.gateway.UUID.String())
	refused := gwerr.ErrManagedByGateway.Error() + " (gateway " + a.gateway.DisplayName + ")"

	for name, call := range map[string]func(*testing.T) *httptest.ResponseRecorder{
		"runtime change": func(t *testing.T) *httptest.ResponseRecorder {
			return a.roundTrip(path, func(doc map[string]any) {
				cfg, _ := doc["configuration"].(map[string]any)
				require.NotNil(t, cfg, "the proxy has a configuration: %v", doc)
				cfg["context"] = "/moved"
			})
		},
		"delete": func(*testing.T) *httptest.ResponseRecorder { return a.do(http.MethodDelete, path, nil) },
		"deploy": func(*testing.T) *httptest.ResponseRecorder {
			return a.do(http.MethodPost, path+"/deployments", map[string]any{"gatewayId": a.gateway.UUID.String()})
		},
		"undeploy": func(*testing.T) *httptest.ResponseRecorder {
			return a.do(http.MethodPost, path+"/deployments/undeploy"+query, nil)
		},
		"restore": func(*testing.T) *httptest.ResponseRecorder {
			return a.do(http.MethodPost, path+"/deployments/restore"+query, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			rec := call(t)
			require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
			require.Equal(t, refused, errorMessage(t, rec))
		})
	}
	got := expectInto[gwspec.LLMProxyResponse](t, a.do(http.MethodGet, path, nil), http.StatusOK)
	require.Equal(t, "/x1", *got.Configuration.Context, "the refused update changed nothing")
	require.Equal(t, before, a.gatewayStatus(id), "the proxy stays as its gateway deployed it")
}
