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
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func identitySecurityWithMatch(match map[string]string) *models.SecurityConfig {
	sec := identityEnabledSecurity()
	sec.Identity.ToolScopeMatch = match
	return sec
}

func TestAppendMCPIdentityAuthPolicies_ToolScopeMatch(t *testing.T) {
	scopes := []models.MCPProxyScope{
		{Action: "read", Tools: []string{"get_repo", "list_repos"}},
		{Action: "admin", Tools: []string{"delete_repo", "get_repo", "list_repos"}},
	}
	sec := identitySecurityWithMatch(map[string]string{
		"get_repo":    models.ToolScopeMatchAny,
		"delete_repo": models.ToolScopeMatchAny, // one scope: same rule as "all"
	})

	authz := findMCPPolicy(appendMCPIdentityAuthPolicies(nil, sec, "gh-proxy", scopes), mcpAuthzPolicyName)
	require.NotNil(t, authz)
	assert.Equal(t, []map[string]interface{}{
		{"name": "delete_repo", "requiredScopes": []string{"gh-proxy:admin"}},
		{"name": "get_repo", "requiredScopes": []string{"gh-proxy:admin", "gh-proxy:read"}},
		{"name": "list_repos", "requiredScopes": []string{"gh-proxy:admin"}},
		{"name": "list_repos", "requiredScopes": []string{"gh-proxy:read"}},
	}, authz.Params["tools"])
}

func TestValidateToolScopeMatch(t *testing.T) {
	tooMany := map[string]string{}
	for i := range models.MaxToolScopeMatchEntries + 1 {
		tooMany[strings.Repeat("t", i+1)] = models.ToolScopeMatchAny
	}
	tests := []struct {
		name    string
		match   map[string]string
		wantErr string
	}{
		{name: "empty", match: nil},
		{name: "all and any", match: map[string]string{"a": "all", "b": "any"}},
		{name: "unknown value", match: map[string]string{"a": "some"}, wantErr: `must be "all" or "any"`},
		{name: "blank tool", match: map[string]string{" ": "any"}, wantErr: "empty tool name"},
		{name: "too many", match: tooMany, wantErr: "more than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateToolScopeMatch(&models.IdentitySecurity{ToolScopeMatch: tt.match})
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
	assert.NoError(t, validateToolScopeMatch(nil))
}

func TestDefaultMCPProxySecurity_KeepsOnlyAnyToolScopeMatch(t *testing.T) {
	out := defaultMCPProxySecurity(identitySecurityWithMatch(map[string]string{"a": "all", "b": "any"}))
	assert.Equal(t, map[string]string{"b": "any"}, out.Identity.ToolScopeMatch)

	out = defaultMCPProxySecurity(identitySecurityWithMatch(map[string]string{"a": "all"}))
	assert.Nil(t, out.Identity.ToolScopeMatch)
}

func TestNormalizeBindingSecurity_CarriesToolScopeMatch(t *testing.T) {
	enabled := true
	out, err := normalizeBindingSecurity(&models.MCPProxyEnvironmentSecurity{
		Identity: &models.IdentitySecurity{Enabled: &enabled, ToolScopeMatch: map[string]string{"get_repo": "any"}},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"get_repo": "any"}, out.Identity.ToolScopeMatch)

	_, err = normalizeBindingSecurity(&models.MCPProxyEnvironmentSecurity{
		Identity: &models.IdentitySecurity{Enabled: &enabled, ToolScopeMatch: map[string]string{"get_repo": "either"}},
	})
	assert.True(t, errors.Is(err, utils.ErrInvalidInput))
}

func TestValidateLLMSecurity_RejectsToolScopeMatch(t *testing.T) {
	disabled := false
	err := validateLLMSecurity(&models.SecurityConfig{
		Identity: &models.IdentitySecurity{Enabled: &disabled, ToolScopeMatch: map[string]string{"x": "any"}},
	})
	assert.True(t, errors.Is(err, utils.ErrInvalidInput))
}

func TestGroupedMCPIdentityRules(t *testing.T) {
	render := func(sec *models.SecurityConfig, scopes []models.MCPProxyScope) []byte {
		t.Helper()
		var d MCPProxyDeploymentYAML
		d.Spec.Policies = appendMCPIdentityAuthPolicies(nil, sec, "p", scopes)
		content, err := yaml.Marshal(d)
		require.NoError(t, err)
		return content
	}
	scopes := []models.MCPProxyScope{
		{Action: "read", Tools: []string{"a", "b"}},
		{Action: "write", Tools: []string{"a", "b"}},
	}

	grouped, err := groupedMCPIdentityRules(render(identityEnabledSecurity(), scopes))
	require.NoError(t, err)
	assert.Empty(t, grouped, "all-scope tools have one scope per rule")

	anyA, err := groupedMCPIdentityRules(render(identitySecurityWithMatch(map[string]string{"a": "any"}), scopes))
	require.NoError(t, err)
	assert.Len(t, anyA, 1)

	anyB, err := groupedMCPIdentityRules(render(identitySecurityWithMatch(map[string]string{"b": "any"}), scopes))
	require.NoError(t, err)
	assert.Len(t, anyB, 1)
	assert.NotEqual(t, anyA, anyB, "rules are keyed by tool, so one tool's grouped rule does not cover another's")
}

// scopeMatchKind is identityKind with scopes and a toolScopeMatch, storing whatever stored renders to.
func scopeMatchKind(t *testing.T, match map[string]string, stored []byte) (*MCPProxyKind, models.Placement) {
	t.Helper()
	setAudienceFlag(t, false)
	gw := audienceGateway(t, "v1.3.0")
	kind, ref := identityKind(t, gw, stored)
	load := kind.load
	kind.load = func(ctx context.Context, r models.ArtifactRef) (*mcpArtifact, error) {
		a, err := load(ctx, r)
		if err != nil {
			return nil, err
		}
		a.deployable.Configuration.Security = identitySecurityWithMatch(match)
		a.scopes = []models.MCPProxyScope{
			{Action: "read", Tools: []string{"get_forecast", "list_cities"}},
			{Action: "review", Tools: []string{"get_forecast", "list_cities"}},
		}
		return a, nil
	}
	return kind, models.Placement{ArtifactRef: ref, GatewayUUID: gw.UUID}
}

func renderedFor(t *testing.T, match map[string]string) []byte {
	t.Helper()
	kind, p := scopeMatchKind(t, match, nil)
	rendered, err := kind.Render(reconcile.WithRenderGateway(context.Background(), p.GatewayUUID), p.ArtifactRef)
	require.NoError(t, err)
	return rendered.Content
}

func TestMCPProxyKindDrifted_ToolScopeMatch(t *testing.T) {
	anyForecast := map[string]string{"get_forecast": models.ToolScopeMatchAny}
	anyCities := map[string]string{"list_cities": models.ToolScopeMatchAny}

	tests := []struct {
		name        string
		storedMatch map[string]string
		nowMatch    map[string]string
		wantDrift   bool
	}{
		{name: "any tool deployed as any is stable", storedMatch: anyForecast, nowMatch: anyForecast},
		{name: "all tools deployed as all is stable", storedMatch: nil, nowMatch: nil},
		{name: "any switched back to all drifts", storedMatch: anyForecast, nowMatch: nil, wantDrift: true},
		{name: "another tool's grouped rule does not hide a stale one", storedMatch: anyForecast, nowMatch: anyCities, wantDrift: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stored := renderedFor(t, tt.storedMatch)
			kind, p := scopeMatchKind(t, tt.nowMatch, stored)
			reason, drifted, err := kind.Drifted(context.Background(), p)
			require.NoError(t, err)
			assert.Equal(t, tt.wantDrift, drifted)
			if tt.wantDrift {
				assert.Equal(t, "MCP tool scope enforcement changed", reason)
			}
		})
	}
}
