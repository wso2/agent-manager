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
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// coreModelDoc is a core Model document with one target on provider, served on endpoints (the built-in one when
// none).
func coreModelDoc(handle, provider string, endpoints ...string) map[string]any {
	spec := map[string]any{
		"displayName": "Model " + handle, "version": "v1.0", "modelName": handle,
		"targets": []any{map[string]any{"provider": provider, "name": "gpt-4o"}},
	}
	if len(endpoints) > 0 {
		spec["endpoints"] = endpoints
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "Model",
		"metadata": map[string]any{"name": handle}, "spec": spec,
	}
}

// coreEndpointDoc is a core ModelEndpoint document in the OpenAI format.
func coreEndpointDoc(handle string) map[string]any {
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "ModelEndpoint",
		"metadata": map[string]any{"name": handle},
		"spec":     map[string]any{"displayName": "Endpoint " + handle, "version": "v1.0", "context": "/" + handle, "inboundFormat": "openai"},
	}
}

// A Model and its endpoint are placed through their gateway-config routes, once the provider is on the gateway; the
// endpoint issues, rotates and revokes API keys; and what the routes refuse is answered with its status.
func TestModelGatewayRoutes(t *testing.T) {
	a := newRouteAPIWithRealCore(t)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	provider, endpoint, model := unique("prov"), unique("ep"), unique("chat")

	expect(t, a.do(http.MethodPost, "/llm-providers", coreProviderDoc(provider, "https://api.example.com/v1")), http.StatusCreated)
	expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(provider),
		map[string]any{"context": "/" + provider, "gateways": []string{gw.Name}, "accessControl": map[string]any{"mode": "allow_all"}}), http.StatusOK)
	expect(t, a.do(http.MethodPost, "/model-endpoints", coreEndpointDoc(endpoint)), http.StatusCreated)
	expect(t, a.do(http.MethodPost, "/models", coreModelDoc(model, provider, endpoint)), http.StatusCreated)

	// The endpoint: read before any settings, then secured and placed.
	epPath := "/model-endpoints/" + endpoint + "/gateway-config"
	got := expectInto[apiv1.ModelEndpointGatewayConfig](t, a.do(http.MethodGet, epPath, nil), http.StatusOK)
	assert.Empty(t, got.Gateways)
	saved := expectInto[apiv1.ModelEndpointGatewayConfig](t, a.do(http.MethodPut, epPath,
		map[string]any{"security": map[string]any{"enabled": true}, "gateways": []string{gw.Name}}), http.StatusOK)
	assert.Equal(t, []string{gw.Name}, saved.Gateways)
	require.NotNil(t, saved.Security)
	assert.True(t, *saved.Security.Enabled)
	require.Len(t, saved.BaseUrls, 1)
	assert.Contains(t, saved.BaseUrls[0].Url, "/"+endpoint)
	// The API key check turned off is recorded, and the placement is kept when gateways is left out.
	off := expectInto[apiv1.ModelEndpointGatewayConfig](t, a.do(http.MethodPut, epPath,
		map[string]any{"security": map[string]any{"enabled": false}}), http.StatusOK)
	assert.False(t, *off.Security.Enabled)
	assert.Equal(t, []string{gw.Name}, off.Gateways)
	expect(t, a.do(http.MethodPut, epPath, map[string]any{"security": map[string]any{"enabled": true}}), http.StatusOK)

	// The Model, on the gateway that serves its endpoint and provider.
	mPath := "/models/" + model + "/gateway-config"
	mGot := expectInto[apiv1.ModelGatewayConfig](t, a.do(http.MethodGet, mPath, nil), http.StatusOK)
	assert.Empty(t, mGot.Gateways)
	mSaved := expectInto[apiv1.ModelGatewayConfig](t, a.do(http.MethodPut, mPath,
		map[string]any{"gateways": []string{gw.Name}}), http.StatusOK)
	assert.Equal(t, []string{gw.Name}, mSaved.Gateways)
	mGot = expectInto[apiv1.ModelGatewayConfig](t, a.do(http.MethodGet, mPath, nil), http.StatusOK)
	assert.Equal(t, []string{gw.Name}, mGot.Gateways)
	// Redeployed in place when gateways is left out, with its policies.
	policy := map[string]any{"name": "token-limit", "version": "v1", "params": map[string]any{"max": 10}}
	withPolicies := expectInto[apiv1.ModelGatewayConfig](t, a.do(http.MethodPut, mPath,
		map[string]any{"policies": []any{policy}, "faultPolicies": []any{policy}}), http.StatusOK)
	require.Len(t, withPolicies.Policies, 1)
	assert.Equal(t, "token-limit", withPolicies.Policies[0].Name)
	require.Len(t, withPolicies.FaultPolicies, 1)
	assert.Equal(t, []string{gw.Name}, withPolicies.Gateways)
	rec := a.do(http.MethodPut, mPath, map[string]any{"policies": []any{map[string]any{"name": "token-limit", "version": "1.0"}}})
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	// The endpoint's transformers name a provider by handle and read back the same way; its policies are kept.
	withTransformers := expectInto[apiv1.ModelEndpointGatewayConfig](t, a.do(http.MethodPut, epPath, map[string]any{
		"security": map[string]any{"enabled": true}, "policies": []any{policy},
		"transformers": []any{
			map[string]any{"template": "mistralai", "type": "none"},
			map[string]any{"provider": provider, "type": "openai-to-anthropic-transformer", "version": "v0"},
		},
	}), http.StatusOK)
	require.Len(t, withTransformers.Transformers, 2)
	require.NotNil(t, withTransformers.Transformers[1].Provider)
	assert.Equal(t, provider, *withTransformers.Transformers[1].Provider)
	require.Len(t, withTransformers.Policies, 1)
	rec = a.do(http.MethodPut, epPath, map[string]any{"transformers": []any{map[string]any{"type": "none"}}})
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	// API keys of the endpoint.
	keys := "/model-endpoints/" + endpoint + "/api-keys"
	expect(t, a.do(http.MethodPost, keys, map[string]any{}), http.StatusBadRequest)
	created := expect(t, a.do(http.MethodPost, keys, map[string]any{"name": "ci-key", "displayName": "CI key"}), http.StatusCreated)
	assert.NotEmpty(t, created["apiKey"])
	listed := expect(t, a.do(http.MethodGet, keys, nil), http.StatusOK)
	assert.Contains(t, listed, "keys")
	rotated := expect(t, a.do(http.MethodPut, keys+"/ci-key", map[string]any{"displayName": "CI key 2"}), http.StatusOK)
	assert.NotEqual(t, created["apiKey"], rotated["apiKey"])
	expect(t, a.do(http.MethodPut, keys+"/ci-key", nil), http.StatusOK)
	expect(t, a.do(http.MethodDelete, keys+"/ci-key", nil), http.StatusNoContent)

	// Refusals.
	for _, tc := range []struct {
		name         string
		method, path string
		body         any
		opts         []reqOpt
		status       int
	}{
		{"an unknown Model", http.MethodGet, "/models/" + unique("ghost") + "/gateway-config", nil, nil, http.StatusNotFound},
		{"an unknown Model on update", http.MethodPut, "/models/" + unique("ghost") + "/gateway-config", map[string]any{}, nil, http.StatusNotFound},
		{"an unknown endpoint", http.MethodGet, "/model-endpoints/" + unique("ghost") + "/gateway-config", nil, nil, http.StatusNotFound},
		{"an unknown endpoint on update", http.MethodPut, "/model-endpoints/" + unique("ghost") + "/gateway-config", map[string]any{}, nil, http.StatusNotFound},
		{"an unknown gateway", http.MethodPut, mPath, map[string]any{"gateways": []string{unique("nogw")}}, nil, http.StatusBadRequest},
		{"a gateway listed twice", http.MethodPut, mPath, map[string]any{"gateways": []string{gw.Name, gw.Name}}, nil, http.StatusBadRequest},
		{"a body that is not JSON", http.MethodPut, mPath, "{", nil, http.StatusBadRequest},
		{"an endpoint body that is not JSON", http.MethodPut, epPath, "{", nil, http.StatusBadRequest},
		{"a placement change without deploy", http.MethodPut, mPath, map[string]any{"gateways": []string{}}, []reqOpt{withScopes(scope(gwperm.ModelGatewayUpdate))}, http.StatusForbidden},
		{"the keys of an unknown endpoint", http.MethodGet, "/model-endpoints/" + unique("ghost") + "/api-keys", nil, nil, http.StatusNotFound},
		{"a rotation of an unknown key", http.MethodPut, keys + "/" + unique("nokey"), map[string]any{}, nil, http.StatusNotFound},
		{"a revocation of an unknown key, which is already gone", http.MethodDelete, keys + "/" + unique("nokey"), nil, nil, http.StatusNoContent},
		{"a key on an unknown endpoint", http.MethodPost, "/model-endpoints/" + unique("ghost") + "/api-keys", map[string]any{"name": "k"}, nil, http.StatusNotFound},
		{"a key list without api_key_manage", http.MethodGet, keys, nil, []reqOpt{withScopes(scope(gwperm.ModelGatewayRead))}, http.StatusForbidden},
		{"an endpoint taken off under its Model", http.MethodPut, epPath, map[string]any{"gateways": []string{}}, nil, http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := a.do(tc.method, tc.path, tc.body, tc.opts...)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
		})
	}

	// Taken off: the Model first, then its endpoint.
	expect(t, a.do(http.MethodPut, mPath, map[string]any{"gateways": []string{}}), http.StatusOK)
	off = expectInto[apiv1.ModelEndpointGatewayConfig](t, a.do(http.MethodPut, epPath,
		map[string]any{"security": map[string]any{"enabled": true}, "gateways": []string{}}), http.StatusOK)
	assert.Empty(t, off.Gateways)
}

// docUID is the metadata.uid of the core document at path.
func docUID(t *testing.T, a *routeAPI, path string) string {
	t.Helper()
	doc := expect(t, a.do(http.MethodGet, path, nil), http.StatusOK)
	uid, _ := doc["metadata"].(map[string]any)["uid"].(string)
	require.NotEmpty(t, uid, path)
	return uid
}

// deploymentCount is the number of deployments the artifact has had.
func deploymentCount(t *testing.T, a *routeAPI, artifactID string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, a.db.Table("mod_ai_gateway_artifact_deployments").Where("artifact_id = ?", artifactID).Count(&n).Error)
	return n
}

// A placed Model reaches its gateway and follows the core: the gateway pulls it, its endpoint and the endpoint's keys;
// a change to the Model, its endpoint or a target provider redeploys it; and a delete takes it off the gateway.
func TestModelLifecycleReachesTheGateway(t *testing.T) {
	a := newINTAPI(t)
	gw := a.gateway
	secured, direct, endpoint, model := unique("sec"), unique("direct"), unique("ep"), unique("chat")

	// A routed provider whose route checks API keys, and a Models-only one.
	expect(t, a.do(http.MethodPost, "/llm-providers", coreProviderDoc(secured, "https://s1.example.com/v1")), http.StatusCreated)
	expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(secured), map[string]any{
		"context": "/" + secured, "gateways": []string{gw.Name}, "accessControl": map[string]any{"mode": "allow_all"},
		"security": map[string]any{"enabled": true, "apiKey": map[string]any{"enabled": true, "key": "x-api-key", "in": "header"}},
	}), http.StatusOK)
	directDoc := coreProviderDoc(direct, "https://d1.example.com/v1")
	expect(t, a.do(http.MethodPost, "/llm-providers", directDoc), http.StatusCreated)
	expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(direct), map[string]any{"exposure": "none"}), http.StatusOK)

	endpointDoc := coreEndpointDoc(endpoint)
	expect(t, a.do(http.MethodPost, "/model-endpoints", endpointDoc), http.StatusCreated)
	expect(t, a.do(http.MethodPut, "/model-endpoints/"+endpoint+"/gateway-config",
		map[string]any{"security": map[string]any{"enabled": true}, "gateways": []string{gw.Name}}), http.StatusOK)

	modelDoc := coreModelDoc(model, secured, endpoint)
	spec := modelDoc["spec"].(map[string]any)
	spec["targets"] = append(spec["targets"].([]any), map[string]any{"provider": direct, "name": "gpt-4o-mini"})
	spec["routing"] = map[string]any{"policy": map[string]any{"name": "model-round-robin", "version": "v1"}}
	expect(t, a.do(http.MethodPost, "/models", modelDoc), http.StatusCreated)
	placed := expectInto[apiv1.ModelGatewayConfig](t, a.do(http.MethodPut, "/models/"+model+"/gateway-config",
		map[string]any{"gateways": []string{gw.Name}}), http.StatusOK)
	assert.Equal(t, []string{gw.Name}, placed.Gateways)
	assert.Empty(t, placed.Warnings)

	modelUID := docUID(t, a.routeAPI, "/models/"+model)
	endpointUID := docUID(t, a.routeAPI, "/model-endpoints/"+endpoint)

	// The gateway pulls what it was sent.
	for _, path := range []string{"/models/" + modelUID, "/model-endpoints/" + endpointUID} {
		rec := a.call(http.MethodGet, path, nil, intKey(a.token))
		require.Equal(t, http.StatusOK, rec.Code, "%s: %s", path, rec.Body.String())
		assert.Equal(t, "application/zip", rec.Header().Get("Content-Type"))
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"an unknown Model":    a.call(http.MethodGet, "/models/"+uuid.NewString(), nil, intKey(a.token)),
		"an unknown endpoint": a.call(http.MethodGet, "/model-endpoints/"+uuid.NewString(), nil, intKey(a.token)),
	} {
		assert.Equal(t, http.StatusNotFound, rec.Code, "%s: %s", name, rec.Body.String())
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"a Model pull":     a.call(http.MethodGet, "/models/"+modelUID, nil, intNoKey),
		"an endpoint pull": a.call(http.MethodGet, "/model-endpoints/"+endpointUID, nil, intNoKey),
		"a key sync":       a.call(http.MethodGet, "/model-endpoints/api-keys", nil, intNoKey),
	} {
		assert.Equal(t, http.StatusUnauthorized, rec.Code, "%s without a gateway token: %s", name, rec.Body.String())
	}
	expect(t, a.do(http.MethodPost, "/model-endpoints/"+endpoint+"/api-keys", map[string]any{"name": "pulled"}), http.StatusCreated)
	keys := a.call(http.MethodGet, "/model-endpoints/api-keys", nil, intKey(a.token))
	require.Equal(t, http.StatusOK, keys.Code, keys.Body.String())
	assert.Contains(t, keys.Body.String(), endpointUID)

	// A change to the Model redeploys it.
	before := deploymentCount(t, a.routeAPI, modelUID)
	spec["targets"].([]any)[0].(map[string]any)["name"] = "gpt-4.1"
	expect(t, a.do(http.MethodPut, "/models/"+model, modelDoc), http.StatusOK)
	require.Eventually(t, func() bool { return deploymentCount(t, a.routeAPI, modelUID) > before },
		15*time.Second, 100*time.Millisecond, "the Model is redeployed after its change")

	// So does a change to a target provider.
	before = deploymentCount(t, a.routeAPI, modelUID)
	directDoc["spec"].(map[string]any)["upstream"].(map[string]any)["main"].(map[string]any)["url"] = "https://d2.example.com/v1"
	expect(t, a.do(http.MethodPut, "/llm-providers/"+direct, directDoc), http.StatusOK)
	require.Eventually(t, func() bool { return deploymentCount(t, a.routeAPI, modelUID) > before },
		15*time.Second, 100*time.Millisecond, "the Model is redeployed after its provider's change")

	// A change to the endpoint redeploys the endpoint.
	before = deploymentCount(t, a.routeAPI, endpointUID)
	endpointDoc["spec"].(map[string]any)["displayName"] = "Renamed " + endpoint
	expect(t, a.do(http.MethodPut, "/model-endpoints/"+endpoint, endpointDoc), http.StatusOK)
	require.Eventually(t, func() bool { return deploymentCount(t, a.routeAPI, endpointUID) > before },
		15*time.Second, 100*time.Millisecond, "the endpoint is redeployed after its change")

	// Deleted while placed, the Model leaves its gateway: its teardown is sent and then cleared.
	teardowns := func(id string) int64 {
		var n int64
		require.NoError(t, a.db.Table("mod_ai_gateway_model_teardowns").Where("artifact_id = ?", id).Count(&n).Error)
		return n
	}
	rec := a.do(http.MethodDelete, "/models/"+model, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	require.Eventually(t, func() bool { return teardowns(modelUID) == 0 }, 15*time.Second, 100*time.Millisecond,
		"the Model's teardown is sent and cleared")
	rec = a.call(http.MethodGet, "/models/"+modelUID, nil, intKey(a.token))
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	// Then the endpoint, still placed, is deleted too.
	rec = a.do(http.MethodDelete, "/model-endpoints/"+endpoint, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	require.Eventually(t, func() bool { return teardowns(endpointUID) == 0 }, 15*time.Second, 100*time.Millisecond,
		"the endpoint's teardown is sent and cleared")
}

// The routing catalog a Model's routing drawer reads is for=routing: every row it lists is filed under Routing, and it
// is the org's, so it can't be scoped to a provider. Another for is refused.
func TestRoutingPolicyCatalogRoute(t *testing.T) {
	a := newRouteAPIWithRealCore(t)
	gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)

	got := expectInto[apiv1.PolicyCatalogResponse](t, a.do(http.MethodGet, "/llm-providers/policies?for=routing", nil), http.StatusOK)
	for _, p := range got.List {
		assert.Contains(t, p.Categories, "Routing", "%s is in the routing catalog", p.Name)
	}

	expect(t, a.do(http.MethodGet, "/llm-providers/policies?for=routing&providerId="+uuid.NewString(), nil), http.StatusBadRequest)
	expect(t, a.do(http.MethodGet, "/llm-providers/policies?for=transformers", nil), http.StatusBadRequest)
}
