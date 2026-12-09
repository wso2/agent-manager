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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// gatewayBody is a deploy or undeploy body naming one gateway.
func gatewayBody(gateway string) map[string]any { return map[string]any{"gateway": gateway} }

// errorCode is the code of an error response.
func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), "body: %s", rec.Body.String())
	return body.Code
}

// gatewaysOfProvider is the provider's spec.gateways as a GET reads it.
func gatewaysOfProvider(t *testing.T, a *routeAPI, handle string) []string {
	t.Helper()
	doc := expectInto[gwspec.LlmProviderDocument](t, a.do(http.MethodGet, "/llm-providers/"+handle, nil), http.StatusOK)
	return doc.Spec.Gateways
}

// A provider saved undeployed is deployed to a gateway, deployed again, and undeployed, one gateway at a time.
func TestDeployRoutesLLMProviderLifecycle(t *testing.T) {
	a := newRouteAPI(t)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	handle := unique("dprov")
	llmCreateProvider(t, a, handle)
	require.Empty(t, gatewaysOfProvider(t, a, handle), "the provider is saved undeployed")

	added := expectInto[gwspec.DeploymentSummary](t,
		a.do(http.MethodPost, "/llm-providers/"+handle+"/deploy", gatewayBody(gw.Name)), http.StatusCreated)
	assert.Equal(t, gw.UUID.String(), added.GatewayId)
	assert.Equal(t, gw.Name, added.GatewayName)
	assert.NotEqual(t, string(gwmodels.DeploymentStatusUndeployed), added.Status)
	assert.Equal(t, []string{gw.Name}, gatewaysOfProvider(t, a, handle), "the deploy adds the gateway to spec.gateways")

	again := a.do(http.MethodPost, "/llm-providers/"+handle+"/deploy", gatewayBody(gw.Name))
	require.Equal(t, http.StatusOK, again.Code, "a deploy to a current gateway renders it again: %s", again.Body.String())

	undeployed := expectInto[gwspec.DeploymentSummary](t,
		a.do(http.MethodPost, "/llm-providers/"+handle+"/undeploy", gatewayBody(gw.Name)), http.StatusOK)
	assert.Equal(t, gw.UUID.String(), undeployed.GatewayId)
	assert.Empty(t, gatewaysOfProvider(t, a, handle), "the undeploy removes the gateway from spec.gateways")

	rec := a.do(http.MethodPost, "/llm-providers/"+handle+"/undeploy", gatewayBody(gw.Name))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, gwerr.ErrCodeNotPlaced, errorCode(t, rec))
}

// A provider is not undeployed from a gateway an LLM proxy that uses it is on, and a proxy is not deployed to a
// gateway its provider is not on.
func TestDeployRoutesLLMProxyFollowsProvider(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	providerHandle := unique("dprov")
	providerUID := *llmCreateProvider(t, a, providerHandle).Metadata.Uid
	name := unique("dpx")
	llmCreateProxy(t, a, project, providerUID, name)
	proxyPath := "/llm-proxies/" + name

	rec := a.do(http.MethodPost, proxyPath+"/deploy", gatewayBody(gw.Name))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, gwerr.ErrCodeProviderNotDeployed, errorCode(t, rec))

	expect(t, a.do(http.MethodPost, "/llm-providers/"+providerHandle+"/deploy", gatewayBody(gw.Name)), http.StatusCreated)
	added := expectInto[gwspec.DeploymentSummary](t, a.do(http.MethodPost, proxyPath+"/deploy", gatewayBody(gw.Name)), http.StatusCreated)
	assert.Equal(t, gw.Name, added.GatewayName)
	proxy := expectInto[gwspec.LlmProxyDocument](t, a.do(http.MethodGet, llmProxyURL(project, "/"+name, ""), nil), http.StatusOK)
	assert.Equal(t, []string{gw.Name}, proxy.Spec.Gateways, "the deploy adds the gateway to the proxy's spec.gateways")

	rec = a.do(http.MethodPost, "/llm-providers/"+providerHandle+"/undeploy", gatewayBody(gw.Name))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, gwerr.ErrCodeProviderInUse, errorCode(t, rec))
	assert.Equal(t, []string{gw.Name}, gatewaysOfProvider(t, a, providerHandle), "the refused undeploy changes nothing")

	expect(t, a.do(http.MethodPost, proxyPath+"/undeploy", gatewayBody(gw.Name)), http.StatusOK)
	proxy = expectInto[gwspec.LlmProxyDocument](t, a.do(http.MethodGet, llmProxyURL(project, "/"+name, ""), nil), http.StatusOK)
	assert.Empty(t, proxy.Spec.Gateways)
	expect(t, a.do(http.MethodPost, "/llm-providers/"+providerHandle+"/undeploy", gatewayBody(gw.Name)), http.StatusOK)
}

// Deploy and undeploy refuse bad bodies, unknown resources and gateways named by UUID.
func TestDeployRoutesRefuseBadRequests(t *testing.T) {
	a := newRouteAPI(t)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	handle := unique("dprov")
	llmCreateProvider(t, a, handle)
	for _, tc := range []struct {
		name   string
		path   string
		body   any
		status int
	}{
		{"malformed body", "/llm-providers/" + handle + "/deploy", "{", http.StatusBadRequest},
		{"unknown field", "/llm-providers/" + handle + "/deploy", map[string]any{"gateway": gw.Name, "x": 1}, http.StatusBadRequest},
		{"no gateway", "/llm-providers/" + handle + "/deploy", map[string]any{}, http.StatusBadRequest},
		{"gateway by UUID", "/llm-providers/" + handle + "/deploy", gatewayBody(gw.UUID.String()), http.StatusBadRequest},
		{"unknown gateway", "/llm-providers/" + handle + "/deploy", gatewayBody("no-such-gateway"), http.StatusBadRequest},
		{"unknown provider", "/llm-providers/" + unique("missing") + "/deploy", gatewayBody(gw.Name), http.StatusNotFound},
		{"unknown proxy", "/llm-proxies/" + unique("missing") + "/undeploy", gatewayBody(gw.Name), http.StatusNotFound},
		{
			"unknown MCP proxy", "/mcp-proxies/" + unique("missing") + "/deploy",
			map[string]any{"endpoint": "primary", "gateway": gw.Name},
			http.StatusNotFound,
		},
		{"unknown MCP proxy on undeploy", "/mcp-proxies/" + unique("missing") + "/undeploy", gatewayBody(gw.Name), http.StatusNotFound},
		{"MCP undeploy naming an endpoint", "/mcp-proxies/x/undeploy", map[string]any{"endpoint": "primary", "gateway": gw.Name}, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := a.do(http.MethodPost, tc.path, tc.body)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
		})
	}
	assert.Empty(t, gatewaysOfProvider(t, a, handle), "no refused call placed the provider")
}

// Each deploy and undeploy route needs its resource's deploy scope.
func TestDeployRoutesNeedDeployScope(t *testing.T) {
	a := newRouteAPI(t)
	for _, tc := range []struct{ path, read string }{
		{"/llm-providers/x/deploy", gwperm.LLMProviderRead},
		{"/llm-providers/x/undeploy", gwperm.LLMProviderRead},
		{"/llm-proxies/x/deploy", gwperm.LLMProxyRead},
		{"/llm-proxies/x/undeploy", gwperm.LLMProxyRead},
		{"/mcp-proxies/x/deploy", gwperm.MCPServerRead},
		{"/mcp-proxies/x/undeploy", gwperm.MCPServerRead},
	} {
		rec := a.do(http.MethodPost, tc.path, gatewayBody("g"), withScopes(scope(tc.read)))
		require.Equal(t, http.StatusForbidden, rec.Code, "%s: %s", tc.path, rec.Body.String())
	}
}

// mcpGateways is each endpoint's gateways as a GET reads them.
func mcpGateways(t *testing.T, a *routeAPI, handle string) []string {
	t.Helper()
	doc := expectInto[gwspec.McpProxyDocument](t, a.do(http.MethodGet, "/mcp-proxies/"+handle, nil), http.StatusOK)
	require.Len(t, doc.Spec.Endpoints, 1)
	return doc.Spec.Endpoints[0].Gateways
}

// An MCP proxy created with no gateways is saved undeployed, deployed and undeployed per endpoint, and a PUT that
// omits an endpoint's gateways keeps its placement.
func TestDeployRoutesMCPProxyLifecycle(t *testing.T) {
	a, _ := agSetup(t)
	gateway := agGatewayIn(t, a, a.defaultEnv().String())
	handle := unique("mcp")
	expect(t, a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody(handle)), http.StatusCreated)
	assert.Empty(t, mcpGateways(t, a, handle), "an endpoint that lists no gateway is saved undeployed")

	// A proxy with one endpoint deploys it without naming it.
	body := gatewayBody(gateway)
	added := expectInto[gwspec.DeploymentSummary](t, a.do(http.MethodPost, "/mcp-proxies/"+handle+"/deploy", body), http.StatusCreated)
	assert.Equal(t, gateway, added.GatewayName)
	require.NotNil(t, added.Endpoint)
	assert.Equal(t, "primary", *added.Endpoint)
	assert.Equal(t, []string{gateway}, mcpGateways(t, a, handle))

	// A PUT that leaves the endpoint's gateways out keeps them.
	update := agMCPProxyBody(handle)
	update["spec"].(map[string]any)["displayName"] = "renamed"
	expect(t, a.do(http.MethodPut, "/mcp-proxies/"+handle, update), http.StatusOK)
	assert.Equal(t, []string{gateway}, mcpGateways(t, a, handle), "an omitted gateways list keeps the placement")

	rec := a.do(http.MethodPost, "/mcp-proxies/"+handle+"/deploy", map[string]any{"endpoint": "primary", "gateway": gateway})
	require.Equal(t, http.StatusOK, rec.Code, "a deploy to a current gateway renders it again: %s", rec.Body.String())

	rec = a.do(http.MethodPost, "/mcp-proxies/"+handle+"/deploy", map[string]any{"endpoint": "nope", "gateway": gateway})
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	expect(t, a.do(http.MethodPost, "/mcp-proxies/"+handle+"/undeploy", body), http.StatusOK)
	assert.Empty(t, mcpGateways(t, a, handle))
	rec = a.do(http.MethodPost, "/mcp-proxies/"+handle+"/undeploy", body)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, gwerr.ErrCodeNotPlaced, errorCode(t, rec))
}

// Declaring or changing an MCP endpoint's gateways needs ai_gateway:mcp_server:deploy; a write that leaves them alone
// does not.
func TestDeployRoutesMCPPlacementNeedsDeployScope(t *testing.T) {
	a, _ := agSetup(t)
	gateway := agGatewayIn(t, a, a.defaultEnv().String())
	writer := withScopes(scope(gwperm.MCPServerCreate), scope(gwperm.MCPServerUpdate), scope(gwperm.MCPServerRead))

	rec := a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody(unique("mcp"), gateway), writer)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())

	handle := unique("mcp")
	expect(t, a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody(handle, gateway)), http.StatusCreated)

	same := agMCPProxyBody(handle, gateway)
	same["spec"].(map[string]any)["displayName"] = "renamed"
	rec = a.do(http.MethodPut, "/mcp-proxies/"+handle, same, writer)
	require.Equal(t, http.StatusOK, rec.Code, "an unchanged placement needs no deploy scope: %s", rec.Body.String())

	omitted := agMCPProxyBody(handle)
	rec = a.do(http.MethodPut, "/mcp-proxies/"+handle, omitted, writer)
	require.Equal(t, http.StatusOK, rec.Code, "an omitted placement needs no deploy scope: %s", rec.Body.String())

	cleared := agMCPProxyBody(handle)
	cleared["spec"].(map[string]any)["endpoints"].([]any)[0].(map[string]any)["gateways"] = []string{}
	rec = a.do(http.MethodPut, "/mcp-proxies/"+handle, cleared, writer)
	require.Equal(t, http.StatusForbidden, rec.Code, "undeploying needs the deploy scope: %s", rec.Body.String())
	assert.Equal(t, []string{gateway}, mcpGateways(t, a, handle))
}

// A proxy with more than one endpoint names the endpoint to deploy; an undeploy finds the endpoint from the gateway.
func TestDeployRoutesMCPProxyWithTwoEndpoints(t *testing.T) {
	a, _ := agSetup(t)
	gateway := agGatewayIn(t, a, a.defaultEnv().String())
	handle := unique("mcp")
	doc := agMCPProxyBody(handle)
	spec := doc["spec"].(map[string]any)
	spec["endpoints"] = append(spec["endpoints"].([]any), map[string]any{
		"id":       "secondary",
		"upstream": map[string]any{"main": map[string]any{"url": agPublicURL}},
	})
	expect(t, a.do(http.MethodPost, "/mcp-proxies", doc), http.StatusCreated)

	rec := a.do(http.MethodPost, "/mcp-proxies/"+handle+"/deploy", gatewayBody(gateway))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "primary, secondary", "the refusal lists the endpoints to choose from")

	added := expectInto[gwspec.DeploymentSummary](t, a.do(http.MethodPost, "/mcp-proxies/"+handle+"/deploy",
		map[string]any{"endpoint": "secondary", "gateway": gateway}), http.StatusCreated)
	require.NotNil(t, added.Endpoint)
	assert.Equal(t, "secondary", *added.Endpoint)

	removed := expectInto[gwspec.DeploymentSummary](t,
		a.do(http.MethodPost, "/mcp-proxies/"+handle+"/undeploy", gatewayBody(gateway)), http.StatusOK)
	require.NotNil(t, removed.Endpoint)
	assert.Equal(t, "secondary", *removed.Endpoint, "the gateway names the endpoint it carries")

	got := expectInto[gwspec.McpProxyDocument](t, a.do(http.MethodGet, "/mcp-proxies/"+handle, nil), http.StatusOK)
	require.Len(t, got.Spec.Endpoints, 2)
	for _, endpoint := range got.Spec.Endpoints {
		assert.Empty(t, endpoint.Gateways, "endpoint %s", endpoint.Id)
	}
}
