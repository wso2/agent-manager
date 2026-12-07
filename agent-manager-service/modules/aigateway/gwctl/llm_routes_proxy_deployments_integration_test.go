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

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// llmProxyDeploymentsFixture is a proxy in a fresh project, placed on an egress gateway.
type llmProxyDeploymentsFixture struct {
	a        *routeAPI
	project  string
	name     string
	gateway  string
	proxy    gwspec.LlmProxyDocument
	provider string
}

// deployments is the proxy's deployments route; query is any query beyond the project.
func (f llmProxyDeploymentsFixture) deployments(suffix, query string) string {
	return llmProxyURL(f.project, "/"+f.name+"/deployments"+suffix, query)
}

// place replaces the proxy's placement with gateways.
func (f llmProxyDeploymentsFixture) place(t *testing.T, gateways []string) {
	t.Helper()
	expect(t, f.a.do(http.MethodPut, llmProxyURL(f.project, "/"+f.name, ""), llmProxyDoc(f.project, f.provider, f.name, gateways)), http.StatusOK)
}

func llmNewProxyDeploymentsFixture(t *testing.T) llmProxyDeploymentsFixture {
	t.Helper()
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	providerUID := *llmCreateProvider(t, a, unique("prov")).Metadata.Uid
	name := unique("px")
	proxy := llmCreateProxy(t, a, project, providerUID, name, gw.Name)
	return llmProxyDeploymentsFixture{a: a, project: project, name: name, gateway: gw.UUID.String(), proxy: proxy, provider: providerUID}
}

// A placed proxy lists its deployment; an undeployed one is restored.
func TestLLMRoutesProxyDeploymentLifecycle(t *testing.T) {
	f := llmNewProxyDeploymentsFixture(t)
	a, gwID := f.a, f.gateway

	list := expectInto[[]gwspec.LLMDeploymentResponse](t, a.do(http.MethodGet, f.deployments("", ""), nil), http.StatusOK)
	require.Len(t, list, 1)
	first := list[0]
	require.Equal(t, gwID, first.GatewayId)
	require.Equal(t, *f.proxy.Metadata.Uid, first.ArtifactId)

	filtered := expectInto[[]gwspec.LLMDeploymentResponse](t,
		a.do(http.MethodGet, f.deployments("", "gatewayId="+gwID+"&status="+first.Status), nil), http.StatusOK)
	require.Len(t, filtered, 1)

	rec := a.do(http.MethodPost, f.deployments("/restore", "deploymentId="+first.DeploymentId+"&gatewayId="+gwID), nil)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Equal(t, "Cannot restore the deployment the gateway is already deploying or serving", errorMessage(t, rec))

	f.place(t, []string{})
	after := expectInto[[]gwspec.LLMDeploymentResponse](t, a.do(http.MethodGet, f.deployments("", ""), nil), http.StatusOK)
	require.Len(t, after, 1)
	require.NotEqual(t, first.Status, after[0].Status, "the undeploy is recorded")

	restored := expectInto[gwspec.LLMDeploymentResponse](t,
		a.do(http.MethodPost, f.deployments("/restore", "deploymentId="+first.DeploymentId+"&gatewayId="+gwID), nil), http.StatusOK)
	require.Equal(t, first.DeploymentId, restored.DeploymentId)

	// A placed proxy is undeployed as part of its deletion.
	rec = a.do(http.MethodDelete, llmProxyURL(f.project, "/"+f.name, ""), nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

// Proxy deployment routes map bad input, unknown resources and state conflicts to their statuses.
func TestLLMRoutesProxyDeploymentErrors(t *testing.T) {
	f := llmNewProxyDeploymentsFixture(t)
	a := f.a
	dep := expectInto[[]gwspec.LLMDeploymentResponse](t, a.do(http.MethodGet, f.deployments("", ""), nil), http.StatusOK)[0]
	unknown := uuid.NewString()

	tests := []struct {
		name    string
		method  string
		path    string
		status  int
		message string
	}{
		{"restore without a deployment", http.MethodPost, f.deployments("/restore", "gatewayId="+unknown), http.StatusBadRequest, "deploymentId query parameter is required"},
		{"restore without a gateway", http.MethodPost, f.deployments("/restore", "deploymentId="+unknown), http.StatusBadRequest, "gatewayId query parameter is required"},
		{"restore an unknown deployment", http.MethodPost, f.deployments("/restore", "deploymentId="+unknown+"&gatewayId="+unknown), http.StatusNotFound, "Deployment not found"},
		{
			"restore on another gateway", http.MethodPost, f.deployments("/restore", "deploymentId="+dep.DeploymentId+"&gatewayId="+unknown),
			http.StatusBadRequest, "Deployment is bound to a different gateway",
		},
		{"list with a bad status", http.MethodGet, f.deployments("", "status=BOGUS"), http.StatusBadRequest, "Invalid deployment status"},
		{"list without a project", http.MethodGet, "/llm-proxies/" + f.name + "/deployments", http.StatusBadRequest, "project query parameter is required"},
		{"list an unknown proxy", http.MethodGet, llmProxyURL(f.project, "/"+unique("missing")+"/deployments", ""), http.StatusNotFound, "LLM proxy not found"},
		{
			"restore on an unknown proxy", http.MethodPost,
			llmProxyURL(f.project, "/"+unique("missing")+"/deployments/restore", "deploymentId="+unknown+"&gatewayId="+unknown),
			http.StatusNotFound, "LLM proxy not found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := a.do(tt.method, tt.path, nil)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			require.Equal(t, tt.message, errorMessage(t, rec))
		})
	}

	list := expectInto[[]gwspec.LLMDeploymentResponse](t, a.do(http.MethodGet, f.deployments("", ""), nil), http.StatusOK)
	require.Len(t, list, 1, "no refused call changes the deployments")
}

// Reading a proxy's deployments needs read access; restoring one needs deploy access.
func TestLLMRoutesProxyDeploymentNeedsScope(t *testing.T) {
	a := newRouteAPI(t)
	base := func(suffix string) string { return llmProxyURL("p", "/x/deployments"+suffix, "") }
	read := withScopes(scope(gwperm.LLMProxyRead))
	rec := a.do(http.MethodPost, base("/restore"), nil, read)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	deploy := withScopes(scope(gwperm.LLMProxyDeploy))
	rec = a.do(http.MethodGet, base(""), nil, deploy)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}

// Every public change to a proxy an agent's LLM configuration uses is refused, and the proxy is kept.
func TestLLMRoutesProxyUsedByAnAgentIsReadOnly(t *testing.T) {
	f := llmNewProxyDeploymentsFixture(t)
	a := f.a
	dep := expectInto[[]gwspec.LLMDeploymentResponse](t, a.do(http.MethodGet, f.deployments("", ""), nil), http.StatusOK)[0]
	agentID := a.agent(unique("proj"), unique("agent"))
	gwtest.LLMConfig(t, a.db, a.org, agentID, a.defaultEnv(), llmProxyUUID(t, f.proxy))

	changed := llmProxyDoc(f.project, f.provider, f.name, []string{})
	changed["spec"].(map[string]any)["description"] = "changed"
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPut, llmProxyURL(f.project, "/"+f.name, ""), changed},
		{http.MethodDelete, llmProxyURL(f.project, "/"+f.name, ""), nil},
		{http.MethodPost, f.deployments("/restore", "deploymentId="+dep.DeploymentId+"&gatewayId="+f.gateway), nil},
	} {
		rec := a.do(tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusConflict, rec.Code, "%s %s: %s", tc.method, tc.path, rec.Body.String())
		require.Equal(t, gwerr.ErrLLMProxyManagedByAMS.Error(), errorMessage(t, rec))
	}

	got := expectInto[gwspec.LlmProxyDocument](t, a.do(http.MethodGet, llmProxyURL(f.project, "/"+f.name, ""), nil), http.StatusOK)
	require.Equal(t, *f.proxy.Spec.Description, *got.Spec.Description, "the proxy is unchanged")
	list := expectInto[[]gwspec.LLMDeploymentResponse](t, a.do(http.MethodGet, f.deployments("", ""), nil), http.StatusOK)
	require.Len(t, list, 1)
	require.Equal(t, dep.Status, list[0].Status, "the deployment is unchanged")
}
