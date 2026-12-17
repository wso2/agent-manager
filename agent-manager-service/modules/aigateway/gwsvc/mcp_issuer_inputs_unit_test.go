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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// Placement accepts a proxy on a self-hosted gateway only when at least one of its issuers is one the renderer
// serves there: still trusted by the organization, matchable by the gateway, with the gateway's policies reported.
func TestConfiguredIssuersTrustedOnNeedsARenderableIssuer(t *testing.T) {
	ctx := context.Background()
	supported := &gwmodels.Gateway{UUID: uuid.New(), Manifest: policyManifest("mcp-auth", "v1.4.0", "mcp-authz", "v1.3.0")}
	unsupported := &gwmodels.Gateway{UUID: uuid.New()}
	issuers := func(urls ...string) *gwrepomocks.MCPProxyIssuerRepositoryMock {
		return &gwrepomocks.MCPProxyIssuerRepositoryMock{
			ListByProxyFunc: func(context.Context, string, uuid.UUID) ([]gwmodels.MCPProxyIssuer, error) {
				out := make([]gwmodels.MCPProxyIssuer, 0, len(urls))
				for _, u := range urls {
					out = append(out, gwmodels.MCPProxyIssuer{Issuer: u})
				}
				return out, nil
			},
		}
	}
	core := &gwtest.Core{TrustedIssuers: []modkit.TrustedIssuer{
		{Issuer: "urn:example:idp"}, {Issuer: "https://idp.example"}, {Issuer: "https://platform.example", Platform: true},
	}}
	for name, tc := range map[string]struct {
		configured []string
		gateway    *gwmodels.Gateway
		want       bool
	}{
		"no issuers":                             {nil, supported, false},
		"only an issuer the gateway can't match": {[]string{"urn:example:idp"}, supported, false},
		"one renderable issuer beside it":        {[]string{"urn:example:idp", "https://idp.example"}, supported, true},
		"renderable, but policies unreported":    {[]string{"https://idp.example"}, unsupported, false},
		"no longer trusted":                      {[]string{"https://gone.example"}, supported, false},
		"the platform issuer":                    {[]string{"https://platform.example"}, supported, false},
	} {
		t.Run(name, func(t *testing.T) {
			ok, err := configuredIssuersTrustedOn(ctx, issuers(tc.configured...), core, "org", uuid.New(), tc.gateway)
			require.NoError(t, err)
			assert.Equal(t, tc.want, ok)
		})
	}

	readErr := errors.New("read failed")
	failing := &gwrepomocks.MCPProxyIssuerRepositoryMock{
		ListByProxyFunc: func(context.Context, string, uuid.UUID) ([]gwmodels.MCPProxyIssuer, error) { return nil, readErr },
	}
	_, err := configuredIssuersTrustedOn(ctx, failing, core, "org", uuid.New(), supported)
	require.ErrorIs(t, err, readErr)
}

// Rules are kept only for tools the proxy's MCP server still lists; an unknown list (no server, no tools) keeps all.
func TestProxyToolsReadsTheServersToolList(t *testing.T) {
	ctx := context.Background()
	core := &gwtest.Core{}
	core.AddMCPServer("org", modkit.MCPServer{ID: "listed", Handle: "listed", Tools: []byte(`[{"name":"read"},{"name":"write"}]`)}, "")
	core.AddMCPServer("org", modkit.MCPServer{ID: "empty", Handle: "empty"}, "")
	core.AddMCPServer("org", modkit.MCPServer{ID: "broken", Handle: "broken", Tools: []byte(`{`)}, "")
	k := &MCPProxyKind{core: core}
	id := func(s string) *string { return &s }

	tools, err := k.proxyTools(ctx, "org", &gwmodels.MCPProxy{})
	require.NoError(t, err)
	assert.Nil(t, tools, "no server: the tool list is unknown")

	tools, err = k.proxyTools(ctx, "org", &gwmodels.MCPProxy{MCPServerID: id("listed")})
	require.NoError(t, err)
	assert.Equal(t, map[string]struct{}{"read": {}, "write": {}}, tools)

	tools, err = k.proxyTools(ctx, "org", &gwmodels.MCPProxy{MCPServerID: id("empty")})
	require.NoError(t, err)
	assert.Nil(t, tools, "a server without tools: the list is unknown")

	_, err = k.proxyTools(ctx, "org", &gwmodels.MCPProxy{MCPServerID: id("broken")})
	require.Error(t, err)

	_, err = k.proxyTools(ctx, "org", &gwmodels.MCPProxy{MCPServerID: id("missing")})
	require.Error(t, err)
}

func deploymentWith(t *testing.T, policies ...gwmodels.MCPPolicy) []byte {
	t.Helper()
	content, err := yaml.Marshal(MCPProxyDeploymentYAML{Spec: MCPProxyDeploymentSpec{Policies: policies}})
	require.NoError(t, err)
	return content
}

// A stored revision carries the generated issuer policy only when a policy has its name, its reserved label and its
// condition; a user label that merely contains the words does not count.
func TestCarriesSystemIssuerAuthz(t *testing.T) {
	condition := "true"
	generated := gwmodels.MCPPolicy{Name: mcpAuthzPolicyName, DisplayName: mcpSystemIssuerAuthz, ExecutionCondition: &condition}
	user := gwmodels.MCPPolicy{Name: mcpAuthzPolicyName, DisplayName: "example " + mcpSystemIssuerAuthz}
	legacy := gwmodels.MCPPolicy{Name: mcpAuthzPolicyName, DisplayName: mcpSystemIssuerAuthz}

	assert.True(t, carriesSystemIssuerAuthz(deploymentWith(t, user, generated)))
	assert.False(t, carriesSystemIssuerAuthz(deploymentWith(t, user)))
	assert.False(t, carriesSystemIssuerAuthz(deploymentWith(t, legacy)), "the label alone, without the issuer condition")
	assert.True(t, carriesSystemIssuerAuthz([]byte("{not yaml")), "unreadable content is compared, not trusted")
}

// A plain revision of a proxy without external issuers restores without being compared with the current render,
// even when a user policy's label contains the reserved words.
func TestValidateRestoreSkipsPlainRevisions(t *testing.T) {
	ctx := context.Background()
	ref := gwmodels.ArtifactRef{OUID: "org", ArtifactUUID: uuid.New(), Kind: gwmodels.KindMCPMapping}
	plain := &MCPProxyKind{load: func(context.Context, gwmodels.ArtifactRef) (*mcpArtifact, error) { return &mcpArtifact{}, nil }}
	content := deploymentWith(t, gwmodels.MCPPolicy{Name: "set-headers", DisplayName: "example " + mcpSystemIssuerAuthz})
	require.NoError(t, plain.ValidateRestore(ctx, ref, uuid.New(), content))

	loadErr := errors.New("load failed")
	failing := &MCPProxyKind{load: func(context.Context, gwmodels.ArtifactRef) (*mcpArtifact, error) { return nil, loadErr }}
	require.ErrorIs(t, failing.ValidateRestore(ctx, ref, uuid.New(), content), loadErr)
}

// The backend credential takes the per-issuer merge key only beside a generated issuer policy, never because a
// user policy carries the reserved label.
func TestBackendAuthKeyFollowsTheGeneratedIssuerPolicy(t *testing.T) {
	header, value := "Authorization", "Bearer upstream"
	auth := &gwmodels.UpstreamAuth{Header: &header, Value: &value}
	condition := "true"
	labelled := gwmodels.MCPPolicy{Name: mcpAuthzPolicyName, Version: mcpAuthzPolicyVersion, DisplayName: mcpSystemIssuerAuthz}
	generated := labelled
	generated.ExecutionCondition = &condition

	plain := appendMCPBackendAuthPolicy([]gwmodels.MCPPolicy{labelled}, auth)
	assert.Equal(t, mcpBackendAuthPolicyDisplayName, plain[len(plain)-1].DisplayName)

	perIssuer := appendMCPBackendAuthPolicy([]gwmodels.MCPPolicy{generated}, auth)
	assert.Equal(t, mcpSystemBackendAuth, perIssuer[len(perIssuer)-1].DisplayName)
}

// Issuers the gateway cannot tell apart, or cannot serve on every method, fail the render instead of being merged.
func TestPerIssuerRefusesIssuersItCannotSeparate(t *testing.T) {
	base := renderIssuerFixture()
	base.gatewayURL = "https://gw.example"
	other := base
	other.issuer, other.name = "https://second.example.com/", "second"
	for name, tc := range map[string]struct {
		change func(*mcpRenderIssuer)
		want   string
	}{
		"different public gateway URLs":     {func(i *mcpRenderIssuer) { i.gatewayURL = "https://other.example" }, "inconsistent public gateway URLs"},
		"the same issuer twice":             {func(i *mcpRenderIssuer) { i.issuer = base.issuer }, "ambiguous"},
		"an unnamed issuer":                 {func(i *mcpRenderIssuer) { i.name = "" }, "ambiguous"},
		"an issuer the gateway can't match": {func(i *mcpRenderIssuer) { i.issuer = "urn:example:idp" }, "invalid MCP token issuer"},
	} {
		t.Run(name, func(t *testing.T) {
			second := other
			tc.change(&second)
			_, err := appendMCPPerIssuerPolicies(nil, "ledger", nil, []mcpRenderIssuer{base, second})
			require.ErrorContains(t, err, tc.want)
		})
	}

	noAudience := base
	noAudience.audience = ""
	_, err := appendMCPPerIssuerPolicies(nil, "ledger", nil, []mcpRenderIssuer{noAudience})
	require.ErrorContains(t, err, "audience is unavailable")
}
