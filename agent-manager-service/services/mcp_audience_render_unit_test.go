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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/reconcile"
)

func setAudienceFlag(t *testing.T, on bool) {
	t.Helper()
	cfg := config.GetConfig()
	require.NotNil(t, cfg)
	prev := cfg.MCPAudienceValidationEnabled
	cfg.MCPAudienceValidationEnabled = on
	t.Cleanup(func() { cfg.MCPAudienceValidationEnabled = prev })
}

func audienceGateway(t *testing.T, authVersion string) *models.Gateway {
	gw := newGateway(t, models.GatewayRoleBoth, true)
	gw.Vhost = "gw.example.com:19080"
	if authVersion != "" {
		gw.Manifest = map[string]interface{}{"policies": []interface{}{
			map[string]interface{}{"name": "mcp-auth", "version": authVersion},
		}}
	}
	return gw
}

// identityKind is a kind that renders one identity-secured proxy placed on gw. stored is the deployment
// already on the gateway (nil for an empty one).
func identityKind(t *testing.T, gw *models.Gateway, stored []byte) (*MCPProxyKind, models.ArtifactRef) {
	t.Helper()
	return identityKindIn(t, []*models.Gateway{gw}, []string{gw.UUID.String()}, stored)
}

// identityKindIn is identityKind for an environment holding gateways, with the binding placed on placed
// (none on a first deploy).
func identityKindIn(t *testing.T, gateways []*models.Gateway, placed []string, stored []byte) (*MCPProxyKind, models.ArtifactRef) {
	t.Helper()
	ctxPath := "/default/weather"
	proxy := &models.MCPProxy{
		Handle: "weather",
		Configuration: models.MCPProxyConfig{
			Name: "Weather", Version: "v1.0", Context: &ctxPath, SpecVersion: "2025-06-18",
			Upstream: models.UpstreamConfig{Main: &models.UpstreamEndpoint{URL: "https://weather.example.com/mcp"}},
			Security: identityEnabledSecurity(),
		},
	}
	ref := models.ArtifactRef{OUID: "org", ArtifactUUID: uuid.New()}
	deployments := deployedTo(placed...)
	deployments.GetPullableFunc = func(context.Context, string, uuid.UUID, string) (*models.Deployment, error) {
		return &models.Deployment{Content: stored}, nil
	}
	return &MCPProxyKind{
		gatewayRepo:    gatewayFixtureRepo(t, testMCPEnvUUID, gateways),
		deploymentRepo: deployments,
		load: func(context.Context, models.ArtifactRef) (*mcpArtifact, error) {
			return &mcpArtifact{
				deployable: proxy, proxyHandle: "weather", source: proxy,
			}, nil
		},
	}, ref
}

// renderedAudiences renders ref the way the core does when the content is deployed on gw.
func renderedAudiences(t *testing.T, kind *MCPProxyKind, ref models.ArtifactRef, gw *models.Gateway) []string {
	t.Helper()
	rendered, err := kind.Render(reconcile.WithRenderGateway(context.Background(), gw.UUID), ref)
	require.NoError(t, err)
	got, err := storedMCPAudiences(rendered.Content)
	require.NoError(t, err)
	return got
}

func TestMCPProxyKindRender_AudienceMatrix(t *testing.T) {
	const url = "https://gw.example.com:19080/default/weather/mcp"

	t.Run("flag off: nothing emitted, even on a new gateway", func(t *testing.T) {
		setAudienceFlag(t, false)
		gw := audienceGateway(t, "v1.3.0")
		kind, ref := identityKind(t, gw, nil)
		assert.Empty(t, renderedAudiences(t, kind, ref, gw))
	})
	t.Run("flag on, supported gateway: the proxy URL", func(t *testing.T) {
		setAudienceFlag(t, true)
		gw := audienceGateway(t, "v1.3.0")
		kind, ref := identityKind(t, gw, nil)
		assert.Equal(t, []string{url}, renderedAudiences(t, kind, ref, gw))
	})
	t.Run("flag on, old gateway: nothing emitted", func(t *testing.T) {
		setAudienceFlag(t, true)
		gw := audienceGateway(t, "v1.2.1")
		kind, ref := identityKind(t, gw, nil)
		assert.Empty(t, renderedAudiences(t, kind, ref, gw))
	})
	t.Run("flag on, manifest not reported, nothing deployed: nothing emitted", func(t *testing.T) {
		setAudienceFlag(t, true)
		gw := audienceGateway(t, "")
		kind, ref := identityKind(t, gw, nil)
		assert.Empty(t, renderedAudiences(t, kind, ref, gw))
	})
	t.Run("flag on, manifest not reported, audience deployed: kept", func(t *testing.T) {
		setAudienceFlag(t, true)
		stored := mustRenderWithAudience(t, url)
		gw := audienceGateway(t, "")
		kind, ref := identityKind(t, gw, stored)
		assert.Equal(t, []string{url}, renderedAudiences(t, kind, ref, gw), "a cold manifest must not switch enforcement off")
	})
	t.Run("flag on, validation render with no gateway: nothing emitted", func(t *testing.T) {
		setAudienceFlag(t, true)
		kind, ref := identityKind(t, audienceGateway(t, "v1.3.0"), nil)
		rendered, err := kind.Render(context.Background(), ref)
		require.NoError(t, err)
		got, err := storedMCPAudiences(rendered.Content)
		require.NoError(t, err)
		assert.Empty(t, got)
	})
}

// A first deploy renders before its deployment row exists, so nothing is placed yet. The audience must come
// from the gateway the binding is deployed on, not from guessing the environment's gateway.
func TestMCPProxyKindRender_AudienceOnFirstDeploy(t *testing.T) {
	setAudienceFlag(t, true)

	t.Run("two managed egress gateways: the named one, no ambiguity error", func(t *testing.T) {
		first, second := audienceGateway(t, "v1.3.0"), audienceGateway(t, "v1.3.0")
		second.Vhost = "gw2.example.com:19080"
		kind, ref := identityKindIn(t, []*models.Gateway{first, second}, nil, nil)
		assert.Equal(t, []string{"https://gw2.example.com:19080/default/weather/mcp"}, renderedAudiences(t, kind, ref, second))
	})
	t.Run("self-hosted gateway: the audience is emitted", func(t *testing.T) {
		gw := audienceGateway(t, "v1.3.0")
		gw.Hosting = models.GatewayHostingSelfHosted
		kind, ref := identityKindIn(t, []*models.Gateway{gw}, nil, nil)
		assert.Equal(t, []string{"https://gw.example.com:19080/default/weather/mcp"}, renderedAudiences(t, kind, ref, gw))
	})
	t.Run("gateway lookup fails: the error is returned", func(t *testing.T) {
		kind, ref := identityKindIn(t, []*models.Gateway{audienceGateway(t, "v1.3.0")}, nil, nil)
		_, err := kind.Render(reconcile.WithRenderGateway(context.Background(), uuid.New()), ref)
		require.Error(t, err, "a missing gateway must not become no audience")
	})
}

func mustRenderWithAudience(t *testing.T, aud string) []byte {
	t.Helper()
	var d MCPProxyDeploymentYAML
	d.Spec.Policies = appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "weather", nil, aud)
	raw, err := yaml.Marshal(d)
	require.NoError(t, err)
	return raw
}

func TestMCPProxyKindDrifted_AudienceRollout(t *testing.T) {
	const url = "https://gw.example.com:19080/default/weather/mcp"

	t.Run("flag on: stored without audience drifts", func(t *testing.T) {
		setAudienceFlag(t, true)
		gw := audienceGateway(t, "v1.3.0")
		kind, ref := identityKind(t, gw, plainIdentityDeployment(t))
		reason, drifted, err := kind.Drifted(context.Background(), models.Placement{ArtifactRef: ref, GatewayUUID: gw.UUID})
		require.NoError(t, err)
		assert.True(t, drifted)
		assert.Equal(t, "MCP token audience validation changed", reason)
	})
	t.Run("flag off: stored without audience does not drift", func(t *testing.T) {
		setAudienceFlag(t, false)
		gw := audienceGateway(t, "v1.3.0")
		kind, ref := identityKind(t, gw, plainIdentityDeployment(t))
		_, drifted, err := kind.Drifted(context.Background(), models.Placement{ArtifactRef: ref, GatewayUUID: gw.UUID})
		require.NoError(t, err)
		assert.False(t, drifted, "released behaviour: no redeploy")
	})
	t.Run("flag off: stored audience is removed", func(t *testing.T) {
		setAudienceFlag(t, false)
		gw := audienceGateway(t, "v1.3.0")
		kind, ref := identityKind(t, gw, mustRenderWithAudience(t, url))
		_, drifted, err := kind.Drifted(context.Background(), models.Placement{ArtifactRef: ref, GatewayUUID: gw.UUID})
		require.NoError(t, err)
		assert.True(t, drifted, "turning the flag off rolls back")
	})
	t.Run("flag on: matching audience is stable", func(t *testing.T) {
		setAudienceFlag(t, true)
		gw := audienceGateway(t, "v1.3.0")
		kind, ref := identityKind(t, gw, mustRenderWithAudience(t, url))
		_, drifted, err := kind.Drifted(context.Background(), models.Placement{ArtifactRef: ref, GatewayUUID: gw.UUID})
		require.NoError(t, err)
		assert.False(t, drifted)
	})
}

func plainIdentityDeployment(t *testing.T) []byte {
	t.Helper()
	var d MCPProxyDeploymentYAML
	d.Spec.Policies = appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "weather", nil)
	raw, err := yaml.Marshal(d)
	require.NoError(t, err)
	return raw
}
