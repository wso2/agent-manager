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

package gwapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwctl"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
)

// These cover the gateway's routes on the core's LLM providers and templates: mounting, permissions and org
// resolution.

// providerProbe records which handler ran and for which org; any other method panics on the nil embed.
type providerProbe struct {
	gwctl.LLMController
	gotOrg      string
	gotPath     string
	consumers   bool
	policies    bool
	templateGet bool
	templatePut bool
	configGet   bool
	configPut   bool
}

func (c *providerProbe) GetLLMProviderGatewayConfig(w http.ResponseWriter, r *http.Request) {
	c.configGet = true
	c.gotPath = r.PathValue("providerId")
	w.WriteHeader(http.StatusOK)
}

func (c *providerProbe) UpdateLLMProviderGatewayConfig(w http.ResponseWriter, r *http.Request) {
	c.configPut = true
	c.gotPath = r.PathValue("providerId")
	w.WriteHeader(http.StatusOK)
}

func (c *providerProbe) ListLLMProviderConsumers(w http.ResponseWriter, r *http.Request) {
	c.consumers = true
	c.gotOrg = modkit.OrgID(r.Context())
	c.gotPath = r.PathValue("providerId")
	w.WriteHeader(http.StatusOK)
}

func (c *providerProbe) ListAvailableLLMPolicies(w http.ResponseWriter, r *http.Request) {
	c.policies = true
	c.gotOrg = modkit.OrgID(r.Context())
	w.WriteHeader(http.StatusOK)
}

func (c *providerProbe) GetLLMProviderTemplateGatewayConfig(w http.ResponseWriter, r *http.Request) {
	c.templateGet = true
	c.gotPath = r.PathValue("templateId")
	w.WriteHeader(http.StatusOK)
}

func (c *providerProbe) UpdateLLMProviderTemplateGatewayConfig(w http.ResponseWriter, r *http.Request) {
	c.templatePut = true
	c.gotPath = r.PathValue("templateId")
	w.WriteHeader(http.StatusOK)
}

func mountProviders(t *testing.T, ctrl gwctl.LLMController) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	registerLLMProviderGatewayRoutes(moduleRoute{coreRouter{middleware.NewRouteRegistrar(mux, nil, audit.NewNoopRecorder())}}, ctrl)
	return mux
}

func callGet(t *testing.T, mux *http.ServeMux, target string, scope string) *httptest.ResponseRecorder {
	t.Helper()
	return callMethod(t, mux, http.MethodGet, target, scope)
}

// callPost drives a write route.
func callPost(t *testing.T, mux *http.ServeMux, target, body, scope string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(jwtassertion.ContextWithTokenClaimsAndScope(req.Context(),
		&jwtassertion.TokenClaims{Sub: "user-a", OuId: "01900000-0000-7000-8000-0000000000a1", OuHandle: "handle-a", Scope: scope}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// callMethod issues a request with no body on the given method.
func callMethod(t *testing.T, mux *http.ServeMux, method, target, scope string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req = req.WithContext(jwtassertion.ContextWithTokenClaimsAndScope(req.Context(),
		&jwtassertion.TokenClaims{Sub: "user-a", OuId: "01900000-0000-7000-8000-0000000000a1", OuHandle: "handle-a", Scope: scope}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// The provider's consumers are the gateway's to read, with the org from the token.
func TestProviderConsumersRouteNeedsTheGatewayRead(t *testing.T) {
	ctrl := &providerProbe{}
	rec := callGet(t, mountProviders(t, ctrl), "/llm-providers/openai/consumers", gwperm.Scope(gwperm.LLMProviderGatewayRead))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, ctrl.consumers)
	assert.Equal(t, "01900000-0000-7000-8000-0000000000a1", ctrl.gotOrg, "the organization comes from the token, not the path")
	assert.Equal(t, "openai", ctrl.gotPath)

	refused := &providerProbe{}
	rec = callGet(t, mountProviders(t, refused), "/llm-providers/openai/consumers", gwperm.Scope(gwperm.LLMProviderGatewayUpdate))
	assert.Equal(t, http.StatusForbidden, rec.Code, "an unrelated permission does not admit the route")
	assert.False(t, refused.consumers, "the handler must not run for a refused request")
}

// The policies route is not shadowed by the consumers route beside it.
func TestProviderPoliciesRouteMounts(t *testing.T) {
	ctrl := &providerProbe{}
	rec := callGet(t, mountProviders(t, ctrl), "/llm-providers/policies", gwperm.Scope(gwperm.LLMProviderGatewayRead))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, ctrl.policies)
	assert.False(t, ctrl.consumers)
}

// A template's gateway settings are read and changed under their own permissions.
func TestTemplateGatewayConfigRoutesNeedTheirPermissions(t *testing.T) {
	ctrl := &providerProbe{}
	mux := mountProviders(t, ctrl)
	require.Equal(t, http.StatusOK, callGet(t, mux, "/llm-provider-templates/openai/gateway-config",
		gwperm.Scope(gwperm.LLMProviderGatewayRead)).Code)
	assert.True(t, ctrl.templateGet)
	assert.Equal(t, "openai", ctrl.gotPath)

	rec := callMethod(t, mux, http.MethodPut, "/llm-provider-templates/openai/gateway-config", gwperm.Scope(gwperm.LLMProviderGatewayRead))
	assert.Equal(t, http.StatusForbidden, rec.Code, "read must not admit an update")
	assert.False(t, ctrl.templatePut)

	rec = callMethod(t, mux, http.MethodPut, "/llm-provider-templates/openai/gateway-config", gwperm.Scope(gwperm.LLMProviderGatewayUpdate))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, ctrl.templatePut)
}

// A token with no org is refused before any handler runs.
func TestProviderRouteRefusesATokenWithNoOrg(t *testing.T) {
	ctrl := &providerProbe{}
	req := httptest.NewRequest(http.MethodGet, "/llm-providers/p/consumers", nil)
	req = req.WithContext(jwtassertion.ContextWithTokenClaimsAndScope(req.Context(),
		&jwtassertion.TokenClaims{Sub: "user-a", Scope: gwperm.Scope(gwperm.LLMProviderGatewayRead)}))
	rec := httptest.NewRecorder()
	mountProviders(t, ctrl).ServeHTTP(rec, req)

	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Empty(t, ctrl.gotOrg, "the handler must not run without a resolved organization")
}

// A provider's gateway settings are read with the gateway's read permission and written with its update
// permission; the core's provider permissions don't reach them.
func TestProviderGatewayConfigRoutesNeedTheGatewayPermissions(t *testing.T) {
	ctrl := &providerProbe{}
	mux := mountProviders(t, ctrl)
	rec := callGet(t, mux, "/llm-providers/openai/gateway-config", gwperm.Scope(gwperm.LLMProviderGatewayRead))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, ctrl.configGet)
	assert.Equal(t, "openai", ctrl.gotPath)
	rec = callMethod(t, mux, http.MethodPut, "/llm-providers/openai/gateway-config", gwperm.Scope(gwperm.LLMProviderGatewayUpdate))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, ctrl.configPut)

	refused := &providerProbe{}
	mux = mountProviders(t, refused)
	rec = callMethod(t, mux, http.MethodPut, "/llm-providers/openai/gateway-config", gwperm.Scope(gwperm.LLMProviderGatewayRead))
	assert.Equal(t, http.StatusForbidden, rec.Code)
	rec = callGet(t, mux, "/llm-providers/openai/gateway-config", "amp:llm_provider:read amp:llm_provider:update")
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.False(t, refused.configGet || refused.configPut)
}
