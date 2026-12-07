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

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// A proxy is created in a project, listed, read, replaced and deleted.
func TestLLMRoutesProxyLifecycle(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	provider := llmCreateProvider(t, a, unique("prov"))
	providerUID := *provider.Metadata.Uid
	name := unique("px")

	created := llmCreateProxy(t, a, project, providerUID, name)
	require.Equal(t, "LlmProxy", created.Kind)
	require.Equal(t, name, created.Metadata.Name)
	require.Equal(t, project, modkit.ProjectOf(created.Metadata.Annotations))
	require.Equal(t, provider.Metadata.Name, created.Spec.Provider, "the provider is named by its handle")
	require.Equal(t, "proxy "+name, *created.Spec.Description)

	list := expectInto[gwspec.LLMProxyListResponse](t, a.do(http.MethodGet, llmProxyURL(project, "", "limit=999&offset=-1"), nil), http.StatusOK)
	require.EqualValues(t, 1, *list.Pagination.Total)
	require.EqualValues(t, 100, *list.Pagination.Limit, "the limit is capped")
	require.EqualValues(t, 0, *list.Pagination.Offset)
	require.Equal(t, *created.Metadata.Uid, *list.List[0].Metadata.Uid)

	got := expectInto[gwspec.LlmProxyDocument](t, a.do(http.MethodGet, llmProxyURL(project, "/"+name, ""), nil), http.StatusOK)
	require.Equal(t, *created.Metadata.Uid, *got.Metadata.Uid)

	changed := llmProxyDoc(project, providerUID, name, nil)
	changed["spec"].(map[string]any)["description"] = "changed"
	updated := expectInto[gwspec.LlmProxyDocument](t, a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), changed), http.StatusOK)
	require.Equal(t, "changed", *updated.Spec.Description)

	got = expectInto[gwspec.LlmProxyDocument](t, a.do(http.MethodGet, llmProxyURL(project, "/"+name, ""), nil), http.StatusOK)
	require.Equal(t, "changed", *got.Spec.Description, "the update is stored")

	rec := a.do(http.MethodDelete, llmProxyURL(project, "/"+name, ""), nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	rec = a.do(http.MethodGet, llmProxyURL(project, "/"+name, ""), nil)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	require.Equal(t, "LLM proxy not found", errorMessage(t, rec))
	list = expectInto[gwspec.LLMProxyListResponse](t, a.do(http.MethodGet, llmProxyURL(project, "", ""), nil), http.StatusOK)
	require.EqualValues(t, 0, *list.Pagination.Total)
}

// A proxy in one project is not found through another.
func TestLLMRoutesProxyIsScopedToItsProject(t *testing.T) {
	a := newRouteAPI(t)
	project, other := unique("proj"), unique("other")
	dbtest.EnsureProject(t, a.db, a.org, project)
	dbtest.EnsureProject(t, a.db, a.org, other)
	name := unique("px")
	llmCreateProxy(t, a, project, *llmCreateProvider(t, a, unique("prov")).Metadata.Uid, name)

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		rec := a.do(method, llmProxyURL(other, "/"+name, ""), nil)
		require.Equal(t, http.StatusNotFound, rec.Code, "%s: %s", method, rec.Body.String())
		require.Equal(t, "LLM proxy not found", errorMessage(t, rec))
	}
	list := expectInto[gwspec.LLMProxyListResponse](t, a.do(http.MethodGet, llmProxyURL(other, "", ""), nil), http.StatusOK)
	require.Empty(t, list.List)
}

// spec.gateways places the proxy on create and on replace; an absent list leaves the placement alone.
func TestLLMRoutesProxyPlacement(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress).Name
	providerUID := *llmCreateProvider(t, a, unique("prov")).Metadata.Uid
	name := unique("px")

	created := llmCreateProxy(t, a, project, providerUID, name, gw)
	require.Equal(t, []string{gw}, created.Spec.Gateways)
	require.Len(t, created.Status.Gateways, 1)

	got := expectInto[gwspec.LlmProxyDocument](t, a.do(http.MethodGet, llmProxyURL(project, "/"+name, ""), nil), http.StatusOK)
	require.Equal(t, []string{gw}, got.Spec.Gateways)

	kept := expectInto[gwspec.LlmProxyDocument](t,
		a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), llmProxyDoc(project, providerUID, name, nil)), http.StatusOK)
	require.Equal(t, []string{gw}, kept.Spec.Gateways, "an absent spec.gateways keeps the placement")

	cleared := expectInto[gwspec.LlmProxyDocument](t,
		a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), llmProxyDoc(project, providerUID, name, []string{})), http.StatusOK)
	require.Empty(t, cleared.Spec.Gateways, "an empty list undeploys everywhere")

	ingress := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleIngress).Name
	rec := a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), llmProxyDoc(project, providerUID, name, []string{ingress}))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	rec = a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), llmProxyDoc(project, providerUID, name, []string{"no-such-gateway"}))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	// A gateway is named by its handle; its UUID is refused.
	rec = a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), llmProxyDoc(project, providerUID, name, []string{uuid.NewString()}))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, errorMessage(t, rec), "not its UUID")
}

// Proxy routes map an unknown project, bad documents, unknown references and duplicates to their statuses.
func TestLLMRoutesProxyErrors(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	providerUID := *llmCreateProvider(t, a, unique("prov")).Metadata.Uid
	existing := unique("px")
	llmCreateProxy(t, a, project, providerUID, existing)
	noProject := unique("noproj")
	missing := unique("missing")

	wrongKind := llmProxyDoc(project, providerUID, unique("px"), nil)
	wrongKind["kind"] = "LlmProvider"
	noName := llmProxyDoc(project, providerUID, "", nil)
	noProjectDoc := llmProxyDoc("", providerUID, unique("px"), nil)
	otherProject := llmProxyDoc(unique("else"), providerUID, existing, nil)

	tests := []struct {
		name    string
		method  string
		path    string
		body    any
		status  int
		message string
	}{
		{"create in an unknown project", http.MethodPost, "/llm-proxies", llmProxyDoc(noProject, providerUID, unique("px"), nil), http.StatusNotFound, "Project not found"},
		{"create malformed body", http.MethodPost, "/llm-proxies", "{", http.StatusBadRequest, ""},
		{"create with the wrong kind", http.MethodPost, "/llm-proxies", wrongKind, http.StatusBadRequest, `invalid document: kind must be "LlmProxy" on this route, got "LlmProvider"`},
		{"create without a name", http.MethodPost, "/llm-proxies", noName, http.StatusBadRequest, "invalid document: metadata.name is required - it is the proxy's handle"},
		{"create without a project", http.MethodPost, "/llm-proxies", noProjectDoc, http.StatusBadRequest, "invalid document: metadata.annotations[\"ai-control-plane.choreolabs.com/project-id\"] is required - it names the proxy's project"},
		{"create on an unknown provider", http.MethodPost, "/llm-proxies", llmProxyDoc(project, uuid.NewString(), unique("px"), nil), http.StatusBadRequest, "Referenced provider not found"},
		{"create a duplicate", http.MethodPost, "/llm-proxies", llmProxyDoc(project, providerUID, existing, nil), http.StatusConflict, "LLM proxy already exists"},
		{"list an unknown project", http.MethodGet, llmProxyURL(noProject, "", ""), nil, http.StatusNotFound, "Project not found"},
		{"list without a project", http.MethodGet, "/llm-proxies", nil, http.StatusBadRequest, "project query parameter is required"},
		{"get in an unknown project", http.MethodGet, llmProxyURL(noProject, "/"+existing, ""), nil, http.StatusNotFound, "Project not found"},
		{"get an unknown proxy", http.MethodGet, llmProxyURL(project, "/"+missing, ""), nil, http.StatusNotFound, "LLM proxy not found"},
		{"update in an unknown project", http.MethodPut, llmProxyURL(noProject, "/"+existing, ""), llmProxyDoc(noProject, providerUID, existing, nil), http.StatusNotFound, "Project not found"},
		{"update with another project in the body", http.MethodPut, llmProxyURL(project, "/"+existing, ""), otherProject, http.StatusBadRequest, "metadata annotation project does not match the project query parameter"},
		{"update naming another proxy", http.MethodPut, llmProxyURL(project, "/"+existing, ""), llmProxyDoc(project, providerUID, missing, nil), http.StatusBadRequest, "metadata.name does not match the LLM proxy in the path"},
		{"update on an unknown provider", http.MethodPut, llmProxyURL(project, "/"+existing, ""), llmProxyDoc(project, uuid.NewString(), existing, nil), http.StatusBadRequest, "Referenced provider not found"},
		{"update an unknown proxy", http.MethodPut, llmProxyURL(project, "/"+missing, ""), llmProxyDoc(project, providerUID, missing, nil), http.StatusNotFound, "LLM proxy not found"},
		{"delete in an unknown project", http.MethodDelete, llmProxyURL(noProject, "/"+existing, ""), nil, http.StatusNotFound, "Project not found"},
		{"delete an unknown proxy", http.MethodDelete, llmProxyURL(project, "/"+missing, ""), nil, http.StatusNotFound, "LLM proxy not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := a.do(tt.method, tt.path, tt.body)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			if tt.name != "create malformed body" {
				require.Equal(t, tt.message, errorMessage(t, rec))
			}
		})
	}

	list := expectInto[gwspec.LLMProxyListResponse](t, a.do(http.MethodGet, llmProxyURL(project, "", ""), nil), http.StatusOK)
	require.EqualValues(t, 1, *list.Pagination.Total, "no refused create is stored")
}

// Each proxy route needs its own permission.
func TestLLMRoutesProxyNeedsScope(t *testing.T) {
	a := newRouteAPI(t)
	read := withScopes(scope(gwperm.LLMProxyRead))
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/llm-proxies"},
		{http.MethodPut, llmProxyURL("p", "/x", "")},
		{http.MethodDelete, llmProxyURL("p", "/x", "")},
	} {
		rec := a.do(tc.method, tc.path, nil, read)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s: %s", tc.method, tc.path, rec.Body.String())
	}
	write := withScopes(scope(gwperm.LLMProxyCreate), scope(gwperm.LLMProxyUpdate), scope(gwperm.LLMProxyDelete))
	for _, p := range []string{llmProxyURL("p", "", ""), llmProxyURL("p", "/x", "")} {
		rec := a.do(http.MethodGet, p, nil, write)
		require.Equal(t, http.StatusForbidden, rec.Code, "GET %s: %s", p, rec.Body.String())
	}
}

// A request that changes spec.gateways needs the deploy permission on top of create or update.
func TestLLMRoutesProxyPlacementNeedsDeployScope(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress).Name
	providerUID := *llmCreateProvider(t, a, unique("prov")).Metadata.Uid
	name := unique("px")
	llmCreateProxy(t, a, project, providerUID, name, gw)

	writeOnly := withScopes(scope(gwperm.LLMProxyCreate), scope(gwperm.LLMProxyUpdate), scope(gwperm.LLMProxyRead))
	url := llmProxyURL(project, "/"+name, "")

	rec := a.do(http.MethodPut, url, llmProxyDoc(project, providerUID, name, []string{}), writeOnly)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Contains(t, errorMessage(t, rec), "llm-proxies.deploy")
	rec = a.do(http.MethodPost, "/llm-proxies", llmProxyDoc(project, providerUID, unique("px"), []string{gw}), writeOnly)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())

	got := expectInto[gwspec.LlmProxyDocument](t, a.do(http.MethodGet, url, nil), http.StatusOK)
	require.Equal(t, []string{gw}, got.Spec.Gateways, "a refused change leaves the placement alone")

	// Without spec.gateways the write needs no deploy permission.
	expect(t, a.do(http.MethodPut, url, llmProxyDoc(project, providerUID, name, nil), writeOnly), http.StatusOK)
	plain := unique("px")
	expect(t, a.do(http.MethodPost, "/llm-proxies", llmProxyDoc(project, providerUID, plain, nil), writeOnly), http.StatusCreated)

	// With it, the same change goes through.
	withDeploy := withScopes(scope(gwperm.LLMProxyUpdate), scope(gwperm.LLMProxyRead), scope(gwperm.LLMProxyDeploy))
	cleared := expectInto[gwspec.LlmProxyDocument](t,
		a.do(http.MethodPut, url, llmProxyDoc(project, providerUID, name, []string{}), withDeploy), http.StatusOK)
	require.Empty(t, cleared.Spec.Gateways)
}

// A gateway that does not exist is refused before anything is written, so a create leaves no proxy behind and an
// update leaves the placement alone.
func TestLLMRoutesProxyUnknownGatewayChangesNothing(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress).Name
	providerUID := *llmCreateProvider(t, a, unique("prov")).Metadata.Uid
	unknown := "no-such-gateway"

	name := unique("px")
	rec := a.do(http.MethodPost, "/llm-proxies", llmProxyDoc(project, providerUID, name, []string{gw, unknown}))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, errorMessage(t, rec), "not found")
	rec = a.do(http.MethodGet, llmProxyURL(project, "/"+name, ""), nil)
	require.Equal(t, http.StatusNotFound, rec.Code, "a refused create stores nothing: "+rec.Body.String())
	rec = a.do(http.MethodPost, "/llm-proxies", llmProxyDoc(project, providerUID, name, []string{"bad-id"}))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	expect(t, a.do(http.MethodPost, "/llm-proxies", llmProxyDoc(project, providerUID, name, []string{gw})), http.StatusCreated)

	changed := llmProxyDoc(project, providerUID, name, []string{unknown})
	changed["spec"].(map[string]any)["description"] = "changed"
	rec = a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), changed)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	got := expectInto[gwspec.LlmProxyDocument](t, a.do(http.MethodGet, llmProxyURL(project, "/"+name, ""), nil), http.StatusOK)
	require.Equal(t, []string{gw}, got.Spec.Gateways, "the placement is unchanged")
	require.NotEqual(t, "changed", *got.Spec.Description, "a refused update is not stored")
}

// Replacing a gateway with another one in the same environment is allowed.
func TestLLMRoutesProxyReplacesAGatewayInItsEnvironment(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	first := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress).Name
	second := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress).Name
	providerUID := *llmCreateProvider(t, a, unique("prov")).Metadata.Uid
	name := unique("px")
	llmCreateProxy(t, a, project, providerUID, name, first)

	swapped := expectInto[gwspec.LlmProxyDocument](t,
		a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), llmProxyDoc(project, providerUID, name, []string{second})), http.StatusOK)
	require.Equal(t, []string{second}, swapped.Spec.Gateways)
	require.Empty(t, swapped.Status.Warnings)

	both := a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), llmProxyDoc(project, providerUID, name, []string{first, second}))
	require.Equal(t, http.StatusBadRequest, both.Code, "two gateways of one environment stay refused: "+both.Body.String())
}

// A replace reaches the gateways that keep the proxy: each gets a new deployment, whether or not spec.gateways is sent.
func TestLLMRoutesProxyUpdateRerendersPlacedGateways(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress).Name
	providerUID := *llmCreateProvider(t, a, unique("prov")).Metadata.Uid
	name := unique("px")
	llmCreateProxy(t, a, project, providerUID, name, gw)

	deployments := func() map[string]bool {
		list := expectInto[[]gwspec.LLMDeploymentResponse](t,
			a.do(http.MethodGet, llmProxyURL(project, "/"+name+"/deployments", ""), nil), http.StatusOK)
		ids := map[string]bool{}
		for _, d := range list {
			ids[d.DeploymentId] = true
		}
		return ids
	}
	before := deployments()
	require.NotEmpty(t, before)

	for _, gateways := range [][]string{nil, {gw}} {
		prev := deployments()
		doc := llmProxyDoc(project, providerUID, name, gateways)
		doc["spec"].(map[string]any)["description"] = unique("edited")
		expectInto[gwspec.LlmProxyDocument](t, a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), doc), http.StatusOK)
		require.Greater(t, len(deployments()), len(prev), "the edit is deployed to the gateway that keeps the proxy")
	}
}
