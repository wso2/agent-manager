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
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// coreProviderDoc is a core provider document on the built-in openai template whose main upstream is url.
func coreProviderDoc(handle, url string) map[string]any {
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "LlmProvider",
		"metadata":   map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "Provider " + handle,
			"template":    "openai",
			"upstream": map[string]any{"main": map[string]any{
				"url":  url,
				"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "Bearer sk-pulled"},
			}},
		},
	}
}

// pulledProvider is the parts of a pulled provider deployment the tests read.
type pulledProvider struct {
	Spec struct {
		DisplayName string `yaml:"displayName"`
		Context     string `yaml:"context"`
		Template    string `yaml:"template"`
		Upstream    struct {
			URL  string `yaml:"url"`
			Auth struct {
				Header string `yaml:"header"`
				Value  string `yaml:"value"`
			} `yaml:"auth"`
		} `yaml:"upstream"`
	} `yaml:"spec"`
}

// pull is the provider's deployment the gateway whose token is key pulls.
func (a *intAPI) pull(providerUID, key string) pulledProvider {
	a.t.Helper()
	content := intZipEntry(a.t, a.call(http.MethodGet, "/llm-providers/"+providerUID, nil, intKey(key)),
		"llm-provider-"+providerUID+".yaml")
	var out pulledProvider
	require.NoError(a.t, yaml.Unmarshal([]byte(content), &out), content)
	return out
}

// deploymentsOn is the provider's deployment history on the gateway, newest first.
func (a *intAPI) deploymentsOn(handle, gatewayID string) []apiv1.LLMDeploymentResponse {
	a.t.Helper()
	return expectInto[[]apiv1.LLMDeploymentResponse](a.t,
		a.do(http.MethodGet, llmDeploymentsPath(handle)+"?gatewayId="+gatewayID, nil), http.StatusOK)
}

// A provider's gateway settings are read and written through gateway-config; a provider the gateway keeps no
// settings of reads as the defaults, placed nowhere.
func TestLLMProviderGatewayConfigIsReadAndWritten(t *testing.T) {
	a := newRouteAPI(t)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	handle := unique("cfg")
	expect(t, a.do(http.MethodPost, "/llm-providers", coreProviderDoc(handle, "https://u1.example.com/v1")), http.StatusCreated)

	got := expectInto[apiv1.LlmProviderGatewayConfig](t, a.do(http.MethodGet, llmProviderGatewayConfigPath(handle), nil), http.StatusOK)
	require.Equal(t, "/", *got.Context)
	require.Empty(t, got.Gateways)

	saved := expectInto[apiv1.LlmProviderGatewayConfig](t, a.do(http.MethodPut, llmProviderGatewayConfigPath(handle),
		map[string]any{"context": "/" + handle, "gateways": []string{gw.Name}, "inCatalog": false}), http.StatusOK)
	require.Equal(t, "/"+handle, *saved.Context)
	require.Equal(t, []string{gw.Name}, saved.Gateways)
	require.False(t, *saved.InCatalog)

	got = expectInto[apiv1.LlmProviderGatewayConfig](t, a.do(http.MethodGet, llmProviderGatewayConfigPath(handle), nil), http.StatusOK)
	require.Equal(t, saved.Context, got.Context)
	require.Equal(t, []string{gw.Name}, got.Gateways)

	rec := a.do(http.MethodGet, llmProviderGatewayConfigPath(unique("missing")), nil)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
}

// A provider's upstream changes in the core while it is placed on two gateways: each gets a new deployment, with
// no gateway-config call, and its next pull has the new upstream.
func TestUpstreamChangeRedeploysEveryPlacement(t *testing.T) {
	a := newINTAPI(t)
	g2 := gwtest.GatewayIn(t, a.db, a.org, gwmodels.GatewayRoleEgress, uuid.New()) // in an environment of its own
	g2Token, _ := a.intNewToken(g2.UUID)
	handle := unique("upstream")
	doc := coreProviderDoc(handle, "https://u1.example.com/v1")
	expect(t, a.do(http.MethodPost, "/llm-providers", doc), http.StatusCreated)
	saved := expectInto[apiv1.LlmProviderGatewayConfig](t, a.do(http.MethodPut, llmProviderGatewayConfigPath(handle),
		map[string]any{"context": "/" + handle, "gateways": []string{a.gateway.Name, g2.Name}}), http.StatusOK)
	require.ElementsMatch(t, []string{a.gateway.Name, g2.Name}, saved.Gateways)
	uid := *seedUID(t, a, handle)

	gateways := map[string]string{a.gateway.UUID.String(): a.token, g2.UUID.String(): g2Token}
	before := map[string]int{}
	for gatewayID, key := range gateways {
		before[gatewayID] = len(a.deploymentsOn(handle, gatewayID))
		require.Equal(t, "https://u1.example.com/v1", a.pull(uid, key).Spec.Upstream.URL)
	}

	upstream := doc["spec"].(map[string]any)["upstream"].(map[string]any)["main"].(map[string]any)
	upstream["url"] = "https://u2.example.com/v1"
	upstream["auth"].(map[string]any)["value"] = "***REDACTED***"
	expect(t, a.do(http.MethodPut, "/llm-providers/"+handle, doc), http.StatusOK)

	for gatewayID, key := range gateways {
		require.Eventually(t, func() bool { return len(a.deploymentsOn(handle, gatewayID)) == before[gatewayID]+1 },
			15*time.Second, 100*time.Millisecond, "gateway %s gets one more deployment", gatewayID)
		pulled := a.pull(uid, key)
		require.Equal(t, "https://u2.example.com/v1", pulled.Spec.Upstream.URL)
		require.Equal(t, "Bearer sk-pulled", a.pullSecret(pulled.Spec.Upstream.Auth.Value, key))
	}
}

// A provider credential's whole life reaches the gateway by reference: created, it is a handle the gateway can fetch;
// rotated, the redeployed artifact names a new handle and the old one is not found; removed from the gateway, its
// handle leaves the connection sync and is not found either. This runs on the server's configured vault (local in
// CI); TestModuleSecretVersionTracksCreateRotateDeleteOpenBao checks the versions handles come from on OpenBao.
func TestProviderCredentialCreateRotateDeleteReachTheGateway(t *testing.T) {
	a := newINTAPI(t)
	gatewayID := a.gateway.UUID.String()
	handle := unique("lifecycle")
	doc := coreProviderDoc(handle, "https://u1.example.com/v1")
	auth := doc["spec"].(map[string]any)["upstream"].(map[string]any)["main"].(map[string]any)["auth"].(map[string]any)
	auth["value"] = "Bearer sk-first"
	expect(t, a.do(http.MethodPost, "/llm-providers", doc), http.StatusCreated)
	expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(handle),
		map[string]any{"context": "/" + handle, "gateways": []string{a.gateway.Name}}), http.StatusOK)
	uid := *seedUID(t, a, handle)

	// Create.
	first := a.secretHandle(a.pull(uid, a.token).Spec.Upstream.Auth.Value)
	code, value := a.secretValue(first, a.token)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "Bearer sk-first", value)
	require.Contains(t, a.listedHandles(a.token), first)
	again := a.secretHandle(a.pull(uid, a.token).Spec.Upstream.Auth.Value)
	require.Equal(t, first, again, "an unchanged credential keeps its handle")

	// Rotate.
	before := len(a.deploymentsOn(handle, gatewayID))
	auth["value"] = "Bearer sk-second"
	expect(t, a.do(http.MethodPut, "/llm-providers/"+handle, doc), http.StatusOK)
	require.Eventually(t, func() bool { return len(a.deploymentsOn(handle, gatewayID)) == before+1 },
		15*time.Second, 100*time.Millisecond, "the rotation redeploys")
	second := a.secretHandle(a.pull(uid, a.token).Spec.Upstream.Auth.Value)
	require.NotEqual(t, first, second, "the redeployed artifact names a new handle")
	code, value = a.secretValue(second, a.token)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "Bearer sk-second", value)
	code, _ = a.secretValue(first, a.token)
	require.Equal(t, http.StatusNotFound, code, "the old handle is not found")
	listed := a.listedHandles(a.token)
	require.Contains(t, listed, second)
	require.NotContains(t, listed, first)

	// Delete from the gateway.
	expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(handle), map[string]any{"gateways": []string{}}), http.StatusOK)
	require.Eventually(t, func() bool {
		code, _ := a.secretValue(second, a.token)
		return code == http.StatusNotFound
	}, 15*time.Second, 100*time.Millisecond, "an undeployed credential is not found")
	require.NotContains(t, a.listedHandles(a.token), second, "the gateway's sync drops it")
}

// A deployment made before an upstream change and a gateway settings change is restored with its own gateway
// settings and the current upstream.
func TestRestoreRendersAgainstTheCurrentUpstream(t *testing.T) {
	a := newINTAPI(t)
	gatewayID := a.gateway.UUID.String()
	handle := unique("restore")
	doc := coreProviderDoc(handle, "https://u1.example.com/v1")
	expect(t, a.do(http.MethodPost, "/llm-providers", doc), http.StatusCreated)
	expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(handle),
		map[string]any{"context": "/first", "gateways": []string{a.gateway.Name}}), http.StatusOK)
	uid := *seedUID(t, a, handle)
	first := a.deploymentsOn(handle, gatewayID)
	require.Len(t, first, 1)

	upstream := doc["spec"].(map[string]any)["upstream"].(map[string]any)["main"].(map[string]any)
	upstream["url"] = "https://u2.example.com/v1"
	upstream["auth"].(map[string]any)["value"] = "***REDACTED***"
	expect(t, a.do(http.MethodPut, "/llm-providers/"+handle, doc), http.StatusOK)
	require.Eventually(t, func() bool { return len(a.deploymentsOn(handle, gatewayID)) == 2 },
		15*time.Second, 100*time.Millisecond, "the upstream change redeploys")

	expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(handle),
		map[string]any{"context": "/second", "gateways": []string{a.gateway.Name}}), http.StatusOK)
	require.Equal(t, "/second", a.pull(uid, a.token).Spec.Context)

	expect(t, a.do(http.MethodPost, llmDeploymentsPath(handle)+"/restore"+llmDeploymentQuery(first[0].DeploymentId, gatewayID), nil),
		http.StatusOK)
	pulled := a.pull(uid, a.token)
	require.Equal(t, "/first", pulled.Spec.Context, "the restored deployment's own gateway settings")
	require.Equal(t, "https://u2.example.com/v1", pulled.Spec.Upstream.URL, "the current upstream")
	require.Equal(t, "Bearer sk-pulled", a.pullSecret(pulled.Spec.Upstream.Auth.Value, a.token))
	require.Equal(t, "openai", pulled.Spec.Template)
}

// A core provider and an LLM proxy of one organization may share a handle: artifact handles are unique per kind.
func TestHandlesArePerKind(t *testing.T) {
	a := newRouteAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	handle := unique("shared")
	provider := llmCreateProvider(t, a, handle)
	proxy := llmCreateProxy(t, a, project, *provider.Metadata.Uid, handle)
	require.Equal(t, handle, proxy.Metadata.Name)
	require.Equal(t, handle, proxy.Spec.Provider)
}

// The core's provider permission does not cover the provider's gateway settings.
func TestGatewayConfigNeedsItsOwnPermission(t *testing.T) {
	a := newRouteAPI(t)
	handle := unique("perm")
	expect(t, a.do(http.MethodPost, "/llm-providers", coreProviderDoc(handle, "https://u1.example.com/v1")), http.StatusCreated)
	coreOnly := withScopes(rbac.LLMProviderRead.Scope(), rbac.LLMProviderUpdate.Scope())
	rec := a.do(http.MethodPut, llmProviderGatewayConfigPath(handle), map[string]any{"context": "/x"}, coreOnly)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	rec = a.do(http.MethodGet, llmProviderGatewayConfigPath(handle), nil, coreOnly)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())

	// The gateway's update permission alone may save settings, but not change the placement.
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	update := withScopes(scope(gwperm.LLMProviderGatewayUpdate))
	expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(handle), map[string]any{"context": "/x"}, update), http.StatusOK)
	rec = a.do(http.MethodPut, llmProviderGatewayConfigPath(handle), map[string]any{"gateways": []string{gw.Name}}, update)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}

// seedUID is the core id of the provider with the handle.
func seedUID(t *testing.T, a *intAPI, handle string) *string {
	t.Helper()
	got := expectInto[apiv1.LlmProviderDocument](t, a.do(http.MethodGet, "/llm-providers/"+handle, nil), http.StatusOK)
	require.NotNil(t, got.Metadata.Uid)
	return got.Metadata.Uid
}

// A PUT replaces the gateway settings: a setting the body leaves out is cleared, and the next deployment has none
// of its policies. Only the placement is kept when gateways is left out.
func TestGatewayConfigPutClearsOmittedSettings(t *testing.T) {
	a := newINTAPI(t)
	handle := unique("clear")
	expect(t, a.do(http.MethodPost, "/llm-providers", coreProviderDoc(handle, "https://u1.example.com/v1")), http.StatusCreated)
	window := map[string]any{"duration": 1, "unit": "minute"}
	expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(handle), map[string]any{
		"context":  "/" + handle,
		"vhost":    "llm.example.com",
		"security": map[string]any{"enabled": true, "apiKey": map[string]any{"enabled": true, "key": "x-api-key", "in": "header"}},
		"rateLimiting": map[string]any{"providerLevel": map[string]any{"global": map[string]any{
			"request": map[string]any{"enabled": true, "count": 100, "reset": window},
			"token":   map[string]any{"enabled": true, "count": 5000, "reset": window},
		}}},
		"gateways": []string{a.gateway.Name},
	}), http.StatusOK)
	uid := *seedUID(t, a, handle)
	require.Len(t, a.pullPolicies(uid), 3, "api-key-auth and both rate limits are deployed")

	saved := expectInto[apiv1.LlmProviderGatewayConfig](t,
		a.do(http.MethodPut, llmProviderGatewayConfigPath(handle), map[string]any{"context": "/" + handle, "vhost": nil}), http.StatusOK)
	require.Equal(t, []string{a.gateway.Name}, saved.Gateways, "an omitted gateways keeps the placement")

	got := expectInto[apiv1.LlmProviderGatewayConfig](t, a.do(http.MethodGet, llmProviderGatewayConfigPath(handle), nil), http.StatusOK)
	require.Nil(t, got.Security, "an omitted setting is cleared")
	require.Nil(t, got.RateLimiting)
	require.Nil(t, got.Vhost, "a null setting is cleared")
	require.Equal(t, "/"+handle, *got.Context)
	require.Empty(t, a.pullPolicies(uid), "the redeployment has none of the cleared settings' policies")
}

// pullPolicies is the names of the policies of the provider's deployment the test's gateway pulls.
func (a *intAPI) pullPolicies(providerUID string) []string {
	a.t.Helper()
	content := intZipEntry(a.t, a.call(http.MethodGet, "/llm-providers/"+providerUID, nil), "llm-provider-"+providerUID+".yaml")
	var doc struct {
		Spec struct {
			Policies []struct {
				Name string `yaml:"name"`
			} `yaml:"policies"`
		} `yaml:"spec"`
	}
	require.NoError(a.t, yaml.Unmarshal([]byte(content), &doc), content)
	names := make([]string, 0, len(doc.Spec.Policies))
	for _, p := range doc.Spec.Policies {
		names = append(names, p.Name)
	}
	return names
}
