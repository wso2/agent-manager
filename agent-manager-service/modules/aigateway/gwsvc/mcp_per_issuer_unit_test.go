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
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"gopkg.in/yaml.v3"
)

func renderIssuerFixture() mcpRenderIssuer {
	return mcpRenderIssuer{name: "okta", issuer: "https://idp.example.com/", audience: "api://ledger", rules: []gwmodels.MCPProxyToolRule{{ToolName: "read", Claims: `[{"claim":"roles","values":["reader"]}]`}}}
}

func TestPerIssuerAudienceAndOpenTools(t *testing.T) {
	issuer := renderIssuerFixture()
	policies, err := appendMCPPerIssuerPolicies(nil, "ledger", nil, []mcpRenderIssuer{issuer})
	require.NoError(t, err)
	require.Len(t, policies, 3)
	auth := policies[0]
	assert.Equal(t, mcpAuthPolicyName, auth.Name)
	assert.Equal(t, []string{"api://ledger"}, auth.Params["audiences"])
	assert.Equal(t, false, auth.Params["forwardToken"])
	assert.Equal(t, map[string]string{"iss": mcpVerifiedIssuerHeader}, auth.Params["claimMappings"])
	assert.NotContains(t, auth.Params, "requiredScopes", "no metadata union may become mandatory")
	tools := policies[1].Params["tools"].([]map[string]any)
	require.Len(t, tools, 2)
	assert.Equal(t, "*", tools[0]["name"])
	assert.Equal(t, "read", tools[1]["name"])
	assert.Len(t, tools[1]["claims"].(map[string]any)["allOf"], 2)
	for _, family := range []string{"methods", "resources", "prompts"} {
		assert.NotEmpty(t, policies[1].Params[family])
	}
	assert.Contains(t, *policies[1].ExecutionCondition, "https://idp.example.com/")
	assert.Contains(t, *policies[1].ExecutionCondition, "size(")
	assert.Contains(t, *policies[2].ExecutionCondition, "!(")
}

// A user mcp-auth entry with a padded name is dropped like an exact one, so the generated authenticator still runs
// after the user's header transforms.
func TestPerIssuerDropsPaddedUserAuthenticator(t *testing.T) {
	user := []gwmodels.MCPPolicy{{Name: " " + mcpAuthPolicyName + " ", Version: "v1"}, {Name: "set-headers", Version: "v1"}}
	policies, err := appendMCPPerIssuerPolicies(user, "ledger", nil, []mcpRenderIssuer{renderIssuerFixture()})
	require.NoError(t, err)
	assert.Equal(t, "set-headers", policies[0].Name)
	auths := 0
	for i, p := range policies {
		if strings.TrimSpace(p.Name) == mcpAuthPolicyName {
			auths++
			assert.Positive(t, i, "the authenticator comes after the user's transform")
		}
	}
	assert.Equal(t, 1, auths)
}

func TestPerIssuerUnsupportedCasesFailClosed(t *testing.T) {
	one := renderIssuerFixture()
	two := one
	two.issuer = "https://second.example.com"
	two.name = "second"
	two.audience = "api://another"
	_, err := appendMCPPerIssuerPolicies(nil, "ledger", nil, []mcpRenderIssuer{one, two})
	require.ErrorContains(t, err, "differing issuer audiences")
	two.thunder = true
	_, err = appendMCPPerIssuerPolicies(nil, "ledger", nil, []mcpRenderIssuer{one, two})
	require.ErrorContains(t, err, "Thunder")
	one.rules[0].Claims = "broken"
	_, err = appendMCPPerIssuerPolicies(nil, "ledger", nil, []mcpRenderIssuer{one})
	require.ErrorContains(t, err, "invalid stored")
}

func TestPerIssuerMergeAndCompletion(t *testing.T) {
	a := renderIssuerFixture()
	b := a
	b.issuer = "https://second.example.com"
	b.name = "second"
	userCondition := "true"
	user := []gwmodels.MCPPolicy{{Name: mcpAuthPolicyName, Version: "v1", Params: map[string]any{"forwardToken": true}}, {Name: "set-headers", Version: "v1", Params: map[string]any{}}, {Name: mcpAuthzPolicyName, Version: "v1", ExecutionCondition: &userCondition, Params: map[string]any{"user": "old"}}, {Name: mcpAuthzPolicyName, Version: "v1", Params: map[string]any{"user": "new"}}}
	policies, err := appendMCPPerIssuerPolicies(user, "ledger", nil, []mcpRenderIssuer{a, b})
	require.NoError(t, err)
	policies = mergeMCPPoliciesForDeployment(normalizeMCPPoliciesForDeployment(policies))
	require.Len(t, policies, 6)
	assert.Equal(t, "set-headers", policies[0].Name)
	assert.Equal(t, "new", policies[1].Params["user"])
	assert.Nil(t, policies[1].ExecutionCondition, "user policy merge behavior stays unchanged")
	assert.Equal(t, mcpAuthPolicyName, policies[2].Name, "verified header overwritten after user transforms")
	assert.Equal(t, false, policies[2].Params["forwardToken"])
	deployment := MCPProxyDeploymentYAML{Spec: MCPProxyDeploymentSpec{Policies: policies}}
	raw, err := yaml.Marshal(deployment)
	require.NoError(t, err)
	completed, err := completeMCPProxyDeployment(string(raw), modkit.MCPServer{Upstream: modkit.Upstream{URL: "https://backend.example.com", AuthType: "api-key", AuthHeader: "Authorization"}}, "backend-credential")
	require.NoError(t, err)
	var result MCPProxyDeploymentYAML
	require.NoError(t, yaml.Unmarshal([]byte(completed), &result))
	require.Equal(t, mcpSystemBackendAuth, result.Spec.Policies[len(result.Spec.Policies)-1].DisplayName, "backend credential is installed after authentication")
	require.NotContains(t, result.Spec.Policies[0].Params, "request", "backend credential cannot merge into a preceding user transform")
	count := 0
	for _, p := range result.Spec.Policies {
		if p.DisplayName == mcpSystemIssuerAuthz {
			count++
		}
	}
	assert.Equal(t, 3, count, "both issuer instances and the safety net survive re-merge")
}

func TestIssuerCELValidation(t *testing.T) {
	for _, bad := range []string{"https://idp.example/a' || true", "https://idp.example/a\\b", "https://idp.example/\n", "https://idp.example/\t", "https://idp.example/a\"", "urn:issuer", "https://user:pass@idp.example", "https://idp.example/?secret=yes"} {
		_, err := issuerCondition(bad)
		assert.Error(t, err, bad)
	}
	a, err := issuerCondition("https://idp.example")
	require.NoError(t, err)
	b, err := issuerCondition("https://idp.example/")
	require.NoError(t, err)
	assert.NotEqual(t, a, b)
}

func TestPerIssuerStrictVersions(t *testing.T) {
	for _, tc := range []struct {
		auth, authz string
		ok          bool
	}{{"v1.4.0", "v1.3.0", true}, {"1.4.0", "1.3.0", true}, {"v1", "v1", false}, {"v1.4.0", "v1.2.9", false}, {"v1.3.9", "v1.3.0", false}, {"v1.4.0", "v1.3.0-rc.1", false}, {"v2.0.0", "v2.0.0", false}, {"", "", false}, {"v1.04.0", "v1.3.0", false}, {"v1.10.0", "v1.3.0", true}, {"V1.4.0", "v1.3.0", false}} {
		g := &gwmodels.Gateway{UUID: uuid.New(), Manifest: policyManifest("mcp-auth", tc.auth, "mcp-authz", tc.authz)}
		ok, err := gatewayHasPerIssuerPolicies(context.Background(), g)
		require.NoError(t, err)
		assert.Equal(t, tc.ok, ok, tc)
	}
	ok, err := gatewayHasPerIssuerPolicies(context.Background(), &gwmodels.Gateway{UUID: uuid.New()})
	require.NoError(t, err)
	assert.False(t, ok)
}

// A failed manifest cache read is an error to retry, not "policies not reported", which would withdraw the proxy.
func TestPerIssuerManifestReadErrorIsReturned(t *testing.T) {
	original := gatewayManifestCache
	t.Cleanup(func() { gatewayManifestCache = original })
	gatewayManifestCache = &failingManifestCacheBackend{}
	g := &gwmodels.Gateway{UUID: uuid.New(), Manifest: policyManifest("mcp-auth", "v1.4.0", "mcp-authz", "v1.3.0")}
	ok, err := gatewayHasPerIssuerPolicies(context.Background(), g)
	require.ErrorIs(t, err, errCacheUnavailable)
	assert.False(t, ok)
}

func TestPerIssuerLegacyGoldens(t *testing.T) {
	for _, mode := range []string{"off", "apikey", "oauth", "oauth-unscoped"} {
		t.Run(mode, func(t *testing.T) {
			proxy, scopes := goldenMCPProxy()
			ep := &proxy.Endpoints[0]
			switch mode {
			case "off":
				ep.Configuration.Security = nil
			case "oauth", "oauth-unscoped":
				ep.Configuration.Security = identityEnabledSecurity()
			}
			if mode == "oauth-unscoped" {
				scopes = []gwmodels.MCPProxyScope{{Action: "read", Tools: nil}}
			}
			a := newMCPArtifact(proxy, ep, &ep.Environments[0], scopes)
			raw, err := renderMCPProxy(a.deployable, a.proxyHandle, a.scopes)
			require.NoError(t, err)
			path := filepath.Join("testdata", "mcp-legacy-"+mode+".yaml")
			if os.Getenv("UPDATE_GOLDEN") != "" {
				require.NoError(t, os.WriteFile(path, []byte(raw), 0o600))
			}
			golden, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, string(golden), raw)
			// Stored issuer settings never affect API-key/off endpoints.
			deployment, err := buildMCPProxyDeploymentWithIssuers(a.deployable, a.proxyHandle, a.scopes, []mcpRenderIssuer{renderIssuerFixture()})
			require.NoError(t, err)
			if mode == "off" || mode == "apikey" {
				got, err := yaml.Marshal(deployment)
				require.NoError(t, err)
				assert.Equal(t, raw, string(got))
			}
		})
	}
}

func TestConfiguredIssuerCannotFallBackToLegacy(t *testing.T) {
	proxy, scopes := goldenMCPProxy()
	ep := &proxy.Endpoints[0]
	ep.Configuration.Security = identityEnabledSecurity()
	a := newMCPArtifact(proxy, ep, &ep.Environments[0], scopes)
	a.issuers = []gwmodels.MCPProxyIssuer{{Issuer: "https://idp.example"}}
	dbFailure := errors.New("read unavailable")
	k := &MCPProxyKind{load: func(context.Context, gwmodels.ArtifactRef) (*mcpArtifact, error) { return a, nil }, gatewayRepo: failingGateways(dbFailure)}
	rendered, err := k.RenderOn(context.Background(), gwmodels.ArtifactRef{OUID: "org"}, uuid.New())
	require.ErrorIs(t, err, dbFailure)
	assert.Empty(t, rendered.Content)
	assert.False(t, strings.Contains(string(rendered.Content), mcpIdentityIssuerKeyManager))
}

// failingGateways is a gateway repository whose reads fail with err, bound to any context.
func failingGateways(err error) *gwrepomocks.GatewayRepositoryMock {
	repo := &gwrepomocks.GatewayRepositoryMock{GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return nil, err }}
	repo.WithContextFunc = func(context.Context) gwrepo.GatewayRepository { return repo }
	return repo
}

// Scope rows use permission semantics; each row must pass, alongside custom claim rows.
func TestPerIssuerScopePermissions(t *testing.T) {
	for _, key := range []string{"scope", "scp"} {
		t.Run(key, func(t *testing.T) {
			issuer := renderIssuerFixture()
			issuer.rules[0].Claims = `[{"claim":"` + key + `","values":["balance:read","balance:admin"]},{"claim":"roles","values":["reader"]}]`
			policies, err := appendMCPPerIssuerPolicies(nil, "ledger", nil, []mcpRenderIssuer{issuer})
			require.NoError(t, err)
			assert.Equal(t, []string{"balance:admin", "balance:read"}, policies[0].Params["requiredScopes"])
			tools := policies[1].Params["tools"].([]map[string]any)
			require.Len(t, tools, 3)
			assert.Equal(t, map[string]any{"anyOf": []string{"balance:read", "balance:admin"}}, tools[1]["scopes"])
			assert.Len(t, tools[2]["claims"].(map[string]any)["allOf"], 2, "audience and roles remain required")
		})
	}
	issuer := renderIssuerFixture()
	issuer.rules[0].Claims = `[{"claim":"scope","values":["read","admin"]},{"claim":"scp","values":["write"]}]`
	policies, err := appendMCPPerIssuerPolicies(nil, "ledger", nil, []mcpRenderIssuer{issuer})
	require.NoError(t, err)
	tools := policies[1].Params["tools"].([]map[string]any)
	require.Len(t, tools, 4, "scope rows remain separate AND requirements, not one union")
	assert.Equal(t, map[string]any{"anyOf": []string{"read", "admin"}}, tools[1]["scopes"])
	assert.Equal(t, map[string]any{"anyOf": []string{"write"}}, tools[2]["scopes"])
}

func TestPerIssuerMetadataUsesPublicGatewayURL(t *testing.T) {
	issuer := renderIssuerFixture()
	issuer.gatewayURL = "https://public-gateway.example.com"
	policies, err := appendMCPPerIssuerPolicies(nil, "ledger", nil, []mcpRenderIssuer{issuer})
	require.NoError(t, err)
	assert.Equal(t, "https://public-gateway.example.com", policies[0].Params["gatewayUrl"])
	assert.Equal(t, []string{"api://ledger"}, policies[0].Params["audiences"], "metadata URL is independent of token audience overrides")
	other := issuer
	other.name = "other"
	other.issuer = "https://other.example.com"
	other.gatewayURL = "https://wrong-gateway.example.com"
	_, err = appendMCPPerIssuerPolicies(nil, "ledger", nil, []mcpRenderIssuer{issuer, other})
	require.ErrorContains(t, err, "inconsistent public gateway")
}
