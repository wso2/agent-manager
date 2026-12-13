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
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// catalogCore serves one MCP server; its other calls are not expected.
type catalogCore struct {
	modkit.CoreAPI
	server modkit.MCPServer
	err    error
}

func (c catalogCore) GetMCPServerByID(context.Context, string, string) (modkit.MCPServer, error) {
	return c.server, c.err
}

func TestMCPCatalogReadsTheServersCapabilities(t *testing.T) {
	serverID := uuid.NewString()
	proxy := &gwmodels.MCPProxy{UUID: uuid.New(), MCPServerID: &serverID}
	describe := func(core catalogCore, p *gwmodels.MCPProxy) (*mcpcatalogv1.Proxy, error) {
		out := &mcpcatalogv1.Proxy{}
		err := NewMCPCatalog(&MCPProxyService{coreAPI: core}).describeServer(context.Background(), "org", p, out)
		return out, err
	}

	out, err := describe(catalogCore{server: modkit.MCPServer{
		ID: serverID, Tools: json.RawMessage(`[{"name":"search"}]`), Prompts: json.RawMessage(`null`),
	}}, proxy)
	require.NoError(t, err)
	require.Len(t, out.Tools, 1)
	assert.Equal(t, "search", out.Tools[0]["name"])
	assert.Empty(t, out.Prompts)
	assert.Empty(t, out.Resources)

	const big = `[{"name":"search","inputSchema":{"maximum":9223372036854775807}}]`
	out, err = describe(catalogCore{server: modkit.MCPServer{ID: serverID, Tools: json.RawMessage(big)}}, proxy)
	require.NoError(t, err)
	encoded, err := json.Marshal(out.Tools)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), "9223372036854775807", "a large number stays as written")

	_, err = describe(catalogCore{err: modkit.ErrNotFound}, proxy)
	assert.ErrorIs(t, err, modkit.ErrNotFound)

	_, err = describe(catalogCore{server: modkit.MCPServer{ID: serverID, Tools: json.RawMessage(`{"name":"x"}`)}}, proxy)
	assert.Error(t, err, "not a list")

	_, err = describe(catalogCore{err: errors.New("not called")}, &gwmodels.MCPProxy{UUID: uuid.New()})
	assert.NoError(t, err, "a proxy that fronts no server lists nothing")
}

func TestMCPCatalogDescribeRefusals(t *testing.T) {
	project := uuid.NewString()
	down := errors.New("db down")
	for name, tc := range map[string]struct {
		handle string
		proxy  *gwmodels.MCPProxy
		err    error
		want   error
	}{
		"no handle":     {handle: " ", want: mcpcatalogv1.ErrNotFound},
		"unknown":       {handle: "x", err: gorm.ErrRecordNotFound, want: mcpcatalogv1.ErrNotFound},
		"project proxy": {handle: "x", proxy: &gwmodels.MCPProxy{ProjectUUID: &project}, want: mcpcatalogv1.ErrProjectOwned},
		"database down": {handle: "x", err: down, want: down},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := NewMCPCatalog(&MCPProxyService{repo: &gwrepomocks.MCPProxyRepositoryMock{
				GetByHandleFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return tc.proxy, tc.err },
			}})
			_, err := catalog.Describe(context.Background(), "org", tc.handle)
			assert.ErrorIs(t, err, tc.want)
		})
	}
	_, err := NewMCPCatalog(nil).Describe(context.Background(), "org", "x")
	assert.Error(t, err)
}

// Describe builds its answer from the one proxy it read: its name and plans, and no
// URL while it is not deployed.
func TestMCPCatalogDescribeUsesTheProxyItRead(t *testing.T) {
	calls := 0
	proxy := &gwmodels.MCPProxy{
		UUID:          uuid.New(),
		Configuration: gwmodels.MCPProxyConfig{Name: "DeepWiki", Version: "v1", SubscriptionPlans: []string{"gold"}},
	}
	catalog := NewMCPCatalog(&MCPProxyService{repo: &gwrepomocks.MCPProxyRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) {
			calls++
			return proxy, nil
		},
	}})
	out, err := catalog.Describe(context.Background(), "org", "deepwiki")
	require.ErrorIs(t, err, mcpcatalogv1.ErrNotDeployed)
	assert.Equal(t, 1, calls, "the proxy is read once")
	assert.Equal(t, "DeepWiki", out.Name)
	assert.Equal(t, []string{"gold"}, out.SubscriptionPlans)
	assert.Empty(t, out.URL)
}

// The gateway URL comes from the deployed gateway the placement read (only the
// organization's own: the repository filters by organization); one without a host name or
// one that is gone gives no URL.
func TestMCPCatalogDescribeGatewayURL(t *testing.T) {
	env, artifact, gatewayID := uuid.New(), uuid.New(), uuid.New()
	proxy := &gwmodels.MCPProxy{
		UUID:          uuid.New(),
		Configuration: gwmodels.MCPProxyConfig{Name: "DeepWiki", Version: "v1"},
		Endpoints: []gwmodels.MCPProxyEndpoint{{
			UUID: uuid.New(), Handle: "main",
			Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: env, ArtifactUUID: artifact}},
		}},
	}
	for name, tc := range map[string]struct {
		gateways []*gwmodels.Gateway
		want     string
	}{
		"deployed":     {gateways: []*gwmodels.Gateway{{UUID: gatewayID, OUID: "org", Vhost: "gw.example.com"}}, want: "https://gw.example.com/mcp"},
		"no host name": {gateways: []*gwmodels.Gateway{{UUID: gatewayID, OUID: "org"}}},
		"gateway gone": {},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := NewMCPCatalog(&MCPProxyService{
				repo: &gwrepomocks.MCPProxyRepositoryMock{
					GetByHandleFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return proxy, nil },
				},
				deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
					StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
						return []gwmodels.DeploymentStatusRecord{{
							ArtifactUUID: artifact, GatewayUUID: gatewayID,
							Status: gwmodels.DeploymentStatusDeployed, StatusDesired: gwmodels.DeploymentStatusDeployed,
						}}, nil
					},
				},
				gatewayRepo: &gwrepomocks.GatewayRepositoryMock{
					GetByOrganizationIDFunc: func(ctx context.Context, _ string) ([]*gwmodels.Gateway, error) {
						require.NotNil(t, ctx)
						return tc.gateways, nil
					},
				},
			})
			out, err := catalog.Describe(context.Background(), "org", "deepwiki")
			if tc.want == "" {
				require.ErrorIs(t, err, mcpcatalogv1.ErrNotDeployed)
				assert.Empty(t, out.URL)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, out.URL)
		})
	}
}

// Only a deployed binding gives the URL: one still deploying, or failed, gives none, and with
// several endpoints the first deployed one is served.
func TestMCPCatalogDescribeServesTheFirstDeployedBinding(t *testing.T) {
	env := uuid.New()
	first, second, gatewayA, gatewayB := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	proxy := &gwmodels.MCPProxy{
		UUID:          uuid.New(),
		Configuration: gwmodels.MCPProxyConfig{Name: "DeepWiki", Version: "v1"},
		Endpoints: []gwmodels.MCPProxyEndpoint{
			{UUID: uuid.New(), Handle: "a", Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: env, ArtifactUUID: first}}},
			{UUID: uuid.New(), Handle: "b", Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: env, ArtifactUUID: second}}},
		},
	}
	gateways := []*gwmodels.Gateway{
		{UUID: gatewayA, OUID: "org", Name: "a", Vhost: "a.example.com"},
		{UUID: gatewayB, OUID: "org", Name: "b", Vhost: "b.example.com"},
	}
	describe := func(firstStatus gwmodels.DeploymentStatus) (*mcpcatalogv1.Proxy, error) {
		return NewMCPCatalog(&MCPProxyService{
			repo: &gwrepomocks.MCPProxyRepositoryMock{
				GetByHandleFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return proxy, nil },
			},
			deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
				StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
					return []gwmodels.DeploymentStatusRecord{
						{ArtifactUUID: first, GatewayUUID: gatewayA, Status: firstStatus, StatusDesired: gwmodels.DeploymentStatusDeployed},
						{ArtifactUUID: second, GatewayUUID: gatewayB, Status: gwmodels.DeploymentStatusDeployed, StatusDesired: gwmodels.DeploymentStatusDeployed},
					}, nil
				},
			},
			gatewayRepo: &gwrepomocks.GatewayRepositoryMock{
				GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) { return gateways, nil },
			},
		}).Describe(context.Background(), "org", "deepwiki")
	}
	out, err := describe(gwmodels.DeploymentStatusDeployed)
	require.NoError(t, err)
	assert.Equal(t, "https://a.example.com/mcp", out.URL, "the first deployed endpoint")
	for _, status := range []gwmodels.DeploymentStatus{gwmodels.DeploymentStatusPending, gwmodels.DeploymentStatusFailed} {
		out, err = describe(status)
		require.NoError(t, err, status)
		assert.Equal(t, "https://b.example.com/mcp", out.URL, "%s is skipped", status)
	}
}
