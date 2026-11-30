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

	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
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

func TestMCPIdentifierFor_IsCanonical(t *testing.T) {
	ctxPath := "/Weather/"
	proxy := &models.MCPProxy{Handle: "weather", Configuration: models.MCPProxyConfig{Context: &ctxPath}}
	gateway := &models.Gateway{Vhost: "GW.Example.com"}
	got, err := mcpIdentifierFor(gateway, proxy)
	require.NoError(t, err)
	canon, err := thundersvc.CanonicalMCPResourceIdentifier(got)
	require.NoError(t, err)
	assert.Equal(t, canon, got, "identifier must already be canonical")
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
