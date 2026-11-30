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

package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

func TestAppendMCPIdentityAuthPolicies_AudiencesOnlyWhenGiven(t *testing.T) {
	without := appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "p", nil)
	auth := findMCPPolicy(without, mcpAuthPolicyName)
	require.NotNil(t, auth)
	assert.NotContains(t, auth.Params, "audiences", "default output must be unchanged")

	with := appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "p", nil, "https://gw.example.com/p/mcp")
	auth = findMCPPolicy(with, mcpAuthPolicyName)
	require.NotNil(t, auth)
	assert.Equal(t, []interface{}{"https://gw.example.com/p/mcp"}, auth.Params["audiences"])
}

func TestStoredMCPAudiences_RoundTrip(t *testing.T) {
	policies := appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "p", nil, "https://gw.example.com/p/mcp")
	var d MCPProxyDeploymentYAML
	d.Spec.Policies = policies
	raw, err := yaml.Marshal(d)
	require.NoError(t, err)

	got, err := storedMCPAudiences(raw)
	require.NoError(t, err)
	assert.Equal(t, []string{"https://gw.example.com/p/mcp"}, got)

	none, err := storedMCPAudiences([]byte("spec: {}\n"))
	require.NoError(t, err)
	assert.Empty(t, none)
}

func TestParseSemverAndGate(t *testing.T) {
	cases := map[string]bool{
		"v1.3.0": true, "v1.3.1": true, "v1.10.0": true, "v2.0.0": true, "1.3.0": true,
		"v1.2.9": false, "v1.1.2": false, "v1.0.3": false, "v1": false, "": false, "vx.y.z": false,
		"1.3.": false, "1.3.+": false, "1.3.-rc": false, "v1.3.0-rc1": true, "v1.3.0+build": true,
	}
	for in, want := range cases {
		v, ok := parseSemver(in)
		assert.Equal(t, want, ok && !semverLess(v, mcpAudienceMinAuthVersion), in)
	}
}

func TestGatewaySupportsMCPAudiences(t *testing.T) {
	gw := func(version string) *models.Gateway {
		return &models.Gateway{Manifest: map[string]interface{}{
			"policies": []interface{}{map[string]interface{}{"name": "mcp-auth", "version": version}},
		}}
	}
	supported, reported := gatewaySupportsMCPAudiences(gw("v1.3.0"))
	assert.True(t, supported && reported)
	supported, reported = gatewaySupportsMCPAudiences(gw("v1.2.1"))
	assert.False(t, supported)
	assert.True(t, reported)
	supported, reported = gatewaySupportsMCPAudiences(&models.Gateway{})
	assert.False(t, supported || reported, "unreported manifest is reported as unknown")
	supported, reported = gatewaySupportsMCPAudiences(nil)
	assert.False(t, supported || reported)
}

func TestMCPAudiencesFor(t *testing.T) {
	ctxPath := "/Weather/"
	proxy := &models.MCPProxy{Handle: "weather", Configuration: models.MCPProxyConfig{Context: &ctxPath}}

	plain, err := mcpAudiencesFor(&models.Gateway{Vhost: "gw.example.com:8443"}, proxy)
	require.NoError(t, err)
	assert.Equal(t, []string{"https://gw.example.com:8443/Weather/mcp"}, plain, "already canonical: one audience")

	// Registered form and canonical form both name this proxy, so both are accepted.
	odd, err := mcpAudiencesFor(&models.Gateway{Vhost: "GW.Example.com:443"}, proxy)
	require.NoError(t, err)
	assert.Equal(t, []string{"https://GW.Example.com:443/Weather/mcp", "https://gw.example.com/Weather/mcp"}, odd)
}

func TestMCPPublicURL_UnchangedFromRegistration(t *testing.T) {
	ctxPath := "/Weather/"
	proxy := &models.MCPProxy{Handle: "weather", Configuration: models.MCPProxyConfig{Context: &ctxPath}}
	got := mcpPublicURL(&models.Gateway{Vhost: "GW.Example.com:443"}, proxy)
	assert.Equal(t, "https://GW.Example.com:443/Weather/mcp", got, "registration value must stay as before")
}

func TestAudienceChanged(t *testing.T) {
	marshal := func(aud ...string) []byte {
		var d MCPProxyDeploymentYAML
		d.Spec.Policies = appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "p", nil, aud...)
		raw, err := yaml.Marshal(d)
		require.NoError(t, err)
		return raw
	}
	_, drifted, err := audienceChanged(marshal(), marshal("https://gw/p/mcp"))
	require.NoError(t, err)
	assert.True(t, drifted, "audience added")
	_, drifted, err = audienceChanged(marshal("https://gw/p/mcp"), marshal())
	require.NoError(t, err)
	assert.True(t, drifted, "audience removed")
	_, drifted, err = audienceChanged(marshal("https://gw/p/mcp"), marshal("https://gw/p/mcp"))
	require.NoError(t, err)
	assert.False(t, drifted, "unchanged")
}

// One tool can need several scopes and one scope can cover several tools. The audience goes only on
// mcp-auth, so the per-tool scope rules in mcp-authz must be identical with and without it.
func TestAppendMCPIdentityAuthPolicies_AudienceDoesNotChangeScopeRules(t *testing.T) {
	scopes := []models.MCPProxyScope{
		{Action: "read", Tools: []string{"get_repo", "list_repos"}},
		{Action: "admin", Tools: []string{"delete_repo", "get_repo"}},
	}
	without := appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "gh-proxy", scopes)
	with := appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "gh-proxy", scopes, "https://gw.example.com/gh/mcp")

	authzWithout := findMCPPolicy(without, mcpAuthzPolicyName)
	authzWith := findMCPPolicy(with, mcpAuthzPolicyName)
	require.NotNil(t, authzWithout)
	require.NotNil(t, authzWith)
	assert.Equal(t, authzWithout.Params, authzWith.Params, "tool scope rules must not change")
	assert.NotContains(t, authzWith.Params, "audiences")

	authWithout := findMCPPolicy(without, mcpAuthPolicyName)
	authWith := findMCPPolicy(with, mcpAuthPolicyName)
	assert.Equal(t, authWithout.Params["requiredScopes"], authWith.Params["requiredScopes"])
	assert.Contains(t, authWith.Params, "audiences")

	// get_repo needs both scopes, so a caller must hold read and admin.
	rules := authzWith.Params["tools"].([]map[string]interface{})
	var getRepo [][]string
	for _, r := range rules {
		if r["name"] == "get_repo" {
			getRepo = append(getRepo, r["requiredScopes"].([]string))
		}
	}
	assert.Equal(t, [][]string{{"gh-proxy:admin"}, {"gh-proxy:read"}}, getRepo)
}
