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

package gwsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

const pushedKeyHeader = "X-API-Key"

// keySecurity is AMP's API-key security asking for name in in.
func keySecurity(name, in string) *gwmodels.SecurityConfig {
	on, keyOn := true, true
	return &gwmodels.SecurityConfig{Enabled: &on, APIKey: &gwmodels.APIKeySecurity{Enabled: &keyOn, Key: name, In: in}}
}

// llmAPIKeyAuth is an api-key-auth policy of version on one path, as a gateway pushes it.
func llmAPIKeyAuth(version, path string, methods []string, params map[string]any) gwmodels.LLMPolicy {
	return gwmodels.LLMPolicy{Name: apiKeyAuthPolicyName, Version: version, Paths: []gwmodels.LLMPolicyPath{
		{Path: path, Methods: methods, Params: params},
	}}
}

func keyParams(key, in string) map[string]any { return map[string]any{"key": key, "in": in} }

var otherLLMPolicy = gwmodels.LLMPolicy{Name: "word-count-guardrail", Version: "v1", Paths: []gwmodels.LLMPolicyPath{
	{Path: "/chat", Methods: []string{"POST"}, Params: map[string]any{"max": 10}},
}}

type llmSecurityCase struct {
	name     string
	pushed   *gwmodels.SecurityConfig
	policies []gwmodels.LLMPolicy
	security *gwmodels.SecurityConfig
	kept     []gwmodels.LLMPolicy
}

// llmSecurityCases are pushed LLM policies and the security and policies an import keeps of them.
func llmSecurityCases() []llmSecurityCase {
	exact := llmAPIKeyAuth("v1", "/*", []string{"*"}, keyParams(pushedKeyHeader, "header"))
	twoPaths := exact
	twoPaths.Paths = append(twoPaths.Paths, gwmodels.LLMPolicyPath{
		Path: "/chat", Methods: []string{"POST"}, Params: keyParams("X-Chat-Key", "header"),
	})
	odd := func(p gwmodels.LLMPolicy) []gwmodels.LLMPolicy { return []gwmodels.LLMPolicy{otherLLMPolicy, p} }
	withExtra := keyParams(pushedKeyHeader, "header")
	withExtra["allowAnonymous"] = true
	return []llmSecurityCase{
		{
			name:     "the exact shape AMP renders is security, and dropped",
			policies: []gwmodels.LLMPolicy{otherLLMPolicy, exact}, security: keySecurity(pushedKeyHeader, "header"),
			kept: []gwmodels.LLMPolicy{otherLLMPolicy},
		},
		{
			name: "a query key in the exact shape", policies: []gwmodels.LLMPolicy{
				llmAPIKeyAuth("v1", "/*", []string{"*"}, keyParams("api_key", "query")),
			},
			security: keySecurity("api_key", "query"), kept: []gwmodels.LLMPolicy{},
		},
		{name: "another version is kept", policies: odd(llmAPIKeyAuth("v2", "/*", []string{"*"},
			keyParams(pushedKeyHeader, "header"))), security: keySecurity(pushedKeyHeader, "header")},
		{name: "another path is kept", policies: odd(llmAPIKeyAuth("v1", "/chat", []string{"*"},
			keyParams(pushedKeyHeader, "header"))), security: keySecurity(pushedKeyHeader, "header")},
		{name: "other methods are kept", policies: odd(llmAPIKeyAuth("v1", "/*", []string{"POST"},
			keyParams(pushedKeyHeader, "header"))), security: keySecurity(pushedKeyHeader, "header")},
		{
			name: "another param is kept", policies: odd(llmAPIKeyAuth("v1", "/*", []string{"*"}, withExtra)),
			security: keySecurity(pushedKeyHeader, "header"),
		},
		{
			name: "more than one path is kept, the first key asked for", policies: odd(twoPaths),
			security: keySecurity(pushedKeyHeader, "header"),
		},
		{name: "a key AMP would trim is kept", policies: odd(llmAPIKeyAuth("v1", "/*", []string{"*"},
			keyParams(" X-API-Key ", "Header"))), security: keySecurity(pushedKeyHeader, "header")},
		{name: "a policy naming no usable key is no security", policies: odd(llmAPIKeyAuth("v1", "/*", []string{"*"},
			keyParams(pushedKeyHeader, "cookie")))},
		{name: "no policy is no security", policies: []gwmodels.LLMPolicy{otherLLMPolicy}},
		{
			name: "a pushed key requirement stands", pushed: keySecurity("X-Own", "header"),
			policies: odd(exact), security: keySecurity("X-Own", "header"),
		},
	}
}

func (c llmSecurityCase) wantPolicies() []gwmodels.LLMPolicy {
	if c.kept != nil {
		return c.kept
	}
	return c.policies
}

// A pushed api-key-auth policy is the provider's API-key security, as AMP would have rendered it.
func TestPushedProviderMapsAPIKeyAuthIntoSecurity(t *testing.T) {
	for _, c := range llmSecurityCases() {
		t.Run(c.name, func(t *testing.T) {
			provider := pushedProvider("acme-gw", LLMProviderDeploymentSpec{Policies: c.policies, Security: c.pushed})

			assert.Equal(t, c.security, provider.Configuration.Security)
			assert.Equal(t, c.wantPolicies(), provider.Configuration.Policies)
		})
	}
}

// A pushed api-key-auth policy is the proxy's API-key security, as AMP would have rendered it.
func TestPushedProxyMapsAPIKeyAuthIntoSecurity(t *testing.T) {
	for _, c := range llmSecurityCases() {
		t.Run(c.name, func(t *testing.T) {
			proxy := pushedProxy(LLMProxyDeploymentSpec{Policies: c.policies, Security: c.pushed}, uuid.New(), uuid.New())

			assert.Equal(t, c.security, proxy.Configuration.Security)
			assert.Equal(t, c.wantPolicies(), proxy.Configuration.Policies)
		})
	}
}

// A pushed api-key-auth policy is the MCP endpoint's API-key security, as AMP would have rendered it.
func TestImportedMCPProxyMapsAPIKeyAuthIntoSecurity(t *testing.T) {
	exact := gwmodels.MCPPolicy{Name: apiKeyAuthPolicyName, Version: "v1", Params: keyParams(pushedKeyHeader, "header")}
	other := gwmodels.MCPPolicy{Name: "mcp-authz", Version: "v1", Params: map[string]any{"rules": []any{}}}
	condition := "request.path == '/mcp'"
	off := false
	variant := func(change func(p *gwmodels.MCPPolicy)) []gwmodels.MCPPolicy {
		p := exact
		p.Params = keyParams(pushedKeyHeader, "header")
		change(&p)
		return []gwmodels.MCPPolicy{other, p}
	}
	for _, c := range []struct {
		name     string
		policies []gwmodels.MCPPolicy
		security *gwmodels.SecurityConfig
		kept     []gwmodels.MCPPolicy
	}{
		{
			name: "the exact shape AMP renders is security, and dropped", policies: []gwmodels.MCPPolicy{other, exact},
			security: keySecurity(pushedKeyHeader, "header"), kept: []gwmodels.MCPPolicy{other},
		},
		{
			name: "another version is kept", policies: variant(func(p *gwmodels.MCPPolicy) { p.Version = "v2" }),
			security: keySecurity(pushedKeyHeader, "header"),
		},
		{
			name: "a display name is kept", policies: variant(func(p *gwmodels.MCPPolicy) { p.DisplayName = "Key" }),
			security: keySecurity(pushedKeyHeader, "header"),
		},
		{
			name: "a condition is kept", policies: variant(func(p *gwmodels.MCPPolicy) { p.ExecutionCondition = &condition }),
			security: keySecurity(pushedKeyHeader, "header"),
		},
		{
			name: "another param is kept", policies: variant(func(p *gwmodels.MCPPolicy) { p.Params["realm"] = "x" }),
			security: keySecurity(pushedKeyHeader, "header"),
		},
		{
			name:     "a policy naming no usable key is no security",
			policies: variant(func(p *gwmodels.MCPPolicy) { p.Params["key"] = " " }),
			security: &gwmodels.SecurityConfig{Enabled: &off},
		},
		{
			name: "no policy is no security", policies: []gwmodels.MCPPolicy{other},
			security: &gwmodels.SecurityConfig{Enabled: &off},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			endpoint, _ := importedMCPProxy(MCPProxyDeploymentSpec{Policies: c.policies}, uuid.New())

			assert.Equal(t, c.security, endpoint.Security)
			want := c.kept
			if want == nil {
				want = c.policies
			}
			require.NotNil(t, endpoint.Policies)
			assert.Equal(t, want, *endpoint.Policies)
		})
	}
}

// apiKeyAuthSpec is spec with an api-key-auth policy of the exact shape AMP renders.
func apiKeyAuthSpec(spec map[string]any) map[string]any {
	spec["policies"] = []any{map[string]any{"name": apiKeyAuthPolicyName, "version": "v1", "paths": []any{
		map[string]any{"path": "/*", "methods": []any{"*"}, "params": keyParams(pushedKeyHeader, "header")},
	}}}
	return spec
}

// Importing maps the policy into the model only: the deployment recorded is what the gateway runs.
func TestImportersMapAPIKeyAuthIntoTheModelOnly(t *testing.T) {
	t.Run("provider", func(t *testing.T) {
		r := newImporterRepos()
		out, err := r.providerImporter().apply(context.Background(), nil,
			providerInput(t, apiKeyAuthSpec(importerProviderSpec()), nil, writeFullMetadata))

		require.NoError(t, err)
		created := r.providers.CreateCalls()[0].P
		assert.Equal(t, keySecurity(pushedKeyHeader, "header"), created.Configuration.Security)
		assert.Empty(t, created.Configuration.Policies)
		assert.Contains(t, string(out.Content), apiKeyAuthPolicyName)
	})
	t.Run("LLM proxy", func(t *testing.T) {
		r := newProxyImporterRepos()
		out, err := r.importer().apply(context.Background(), nil,
			proxyInput(t, "shop", apiKeyAuthSpec(importerProxySpec()), nil, writeFullMetadata))

		require.NoError(t, err)
		created := r.proxies.CreateCalls()[0].P
		assert.Equal(t, keySecurity(pushedKeyHeader, "header"), created.Configuration.Security)
		assert.Empty(t, created.Configuration.Policies)
		assert.Contains(t, string(out.Content), apiKeyAuthPolicyName)
	})
	t.Run("MCP proxy", func(t *testing.T) {
		r := newMCPImporterRepos(t)
		spec := importerMCPSpec(rawMCPAuth())
		spec["policies"] = []any{map[string]any{
			"name": apiKeyAuthPolicyName, "version": "v1", "params": keyParams(pushedKeyHeader, "header"),
		}}
		out, err := r.importer().apply(context.Background(), r.tx, r.input(t, spec, false, writeFullMetadata))

		require.NoError(t, err)
		assert.True(t, mcpProxyAPIKeySecurityEnabled(r.written(), r.env.String()),
			"an agent binding to the import mints its key")
		assert.Contains(t, string(out.Content), apiKeyAuthPolicyName)
	})
}

// bindingFixture is buildLLMProxyConfig's collaborators, mocked down to the repositories, over one provider.
type bindingFixture struct {
	svc    *agentConfigurationService
	minted []string // the names of the provider keys stored
}

func newBindingFixture(provider *gwmodels.LLMProvider) *bindingFixture {
	f := &bindingFixture{}
	providers := &gwrepomocks.LLMProviderRepositoryMock{
		GetByHandleFunc: func(string, string) (*gwmodels.LLMProvider, error) { return provider, nil },
		GetByUUIDFunc:   func(string, string) (*gwmodels.LLMProvider, error) { return provider, nil },
	}
	gateways := &gwrepomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{{UUID: uuid.New()}}, nil
		},
	}
	keys := &gwrepomocks.APIKeyRepositoryMock{UpsertFunc: func(k *gwmodels.StoredAPIKey) error {
		f.minted = append(f.minted, k.Name)
		return nil
	}}
	project := &modkit.Project{ID: uuid.NewString(), Name: "shop"}
	f.svc = &agentConfigurationService{
		logger:                   discardLogger(),
		llmProviderRepo:          providers,
		llmProviderAPIKeyService: NewLLMProviderAPIKeyService(providers, gateways, NewGatewayEventsService(&stubEventHub{}), keys),
		ocClient: &gwtest.Core{GetProjectFunc: func(context.Context, string, string) (*modkit.Project, error) {
			return project, nil
		}},
	}
	return f
}

func (f *bindingFixture) bind(t *testing.T, provider *gwmodels.LLMProvider) (*gwmodels.LLMProxy, string) {
	t.Helper()
	config := &gwmodels.AgentConfiguration{OUID: "ou-acme", ProjectName: "shop", AgentID: "support", Name: "support"}
	proxy, keyID, _, _, err := f.svc.buildLLMProxyConfig(auditableCtx(t), config, "dev",
		gwmodels.EnvModelConfigRequest{ProviderName: provider.Configuration.Handle})
	require.NoError(t, err)
	return proxy, keyID
}

// An agent bound to an imported provider whose gateway checks an API key gets a provider key and a proxy that asks
// for its own, as one bound to an AMP provider with API-key security does.
func TestAgentBindingToAnImportedProviderWithAPIKeyAuthMintsAKey(t *testing.T) {
	imported := pushedProvider("acme-gw", LLMProviderDeploymentSpec{Policies: []gwmodels.LLMPolicy{
		llmAPIKeyAuth("v1", "/*", []string{"*"}, keyParams(pushedKeyHeader, "header")),
	}})
	imported.UUID = uuid.New()
	imported.Artifact = &gwmodels.Artifact{UUID: imported.UUID, Origin: gwmodels.OriginGatewayAPI}
	require.True(t, imported.Imported())
	amp := goldenProvider()
	amp.Configuration.Security = keySecurity(pushedKeyHeader, "header")

	for name, provider := range map[string]*gwmodels.LLMProvider{"imported": imported, "AMP's": amp} {
		t.Run(name, func(t *testing.T) {
			f := newBindingFixture(provider)

			proxy, keyID := f.bind(t, provider)

			assert.NotEmpty(t, keyID)
			assert.Len(t, f.minted, 1, "a provider key is minted for the proxy")
			require.NotNil(t, proxy.Configuration.UpstreamAuth)
			assert.Equal(t, pushedKeyHeader, *proxy.Configuration.UpstreamAuth.Header)
			assert.NotNil(t, proxy.Configuration.UpstreamAuth.Value)
			assert.True(t, proxy.Configuration.Security.RequiresAPIKey(), "the proxy checks the agent's key")
		})
	}
}
