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
	"log/slog"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

const orgPickerUpstream = "https://internal.example.com/mcp"

func orgPickerOrgProxy() *gwmodels.MCPProxy {
	return &gwmodels.MCPProxy{UUID: uuid.New(), Artifact: &gwmodels.Artifact{Handle: "org-mcp", Name: "Org MCP", Version: "v1"}}
}

func orgPickerProjectProxy() *gwmodels.MCPProxy {
	projUUID, projName := "proj-uuid", "p1"
	return &gwmodels.MCPProxy{
		UUID:        uuid.New(),
		ProjectUUID: &projUUID,
		ProjectName: &projName,
		Artifact:    &gwmodels.Artifact{Handle: "p1-mcp", Name: "P1 MCP", Version: "v1"},
		Endpoints: []gwmodels.MCPProxyEndpoint{{
			UUID:   uuid.New(),
			Handle: "primary",
			Configuration: gwmodels.MCPEndpointConfig{
				Upstream: &gwmodels.UpstreamEndpoint{URL: orgPickerUpstream, Auth: &gwmodels.UpstreamAuth{}},
			},
		}},
	}
}

// orgPickerSvc serves the proxies by handle and records the filter List was called with.
func orgPickerSvc(filter *gwrepo.MCPProxyListFilter, proxies ...*gwmodels.MCPProxy) *MCPProxyService {
	return &MCPProxyService{
		logger: slog.Default(),
		repo: &gwrepomocks.MCPProxyRepositoryMock{
			GetByHandleFunc: func(_ context.Context, handle, _ string) (*gwmodels.MCPProxy, error) {
				for _, p := range proxies {
					if p.Artifact.Handle == handle {
						return p, nil
					}
				}
				return nil, gwerr.ErrMCPProxyNotFound
			},
			ListFunc: func(_ context.Context, _ string, f gwrepo.MCPProxyListFilter) ([]*gwmodels.MCPProxy, int64, error) {
				if filter != nil {
					*filter = f
				}
				var out []*gwmodels.MCPProxy
				for _, p := range proxies {
					switch {
					case p.ProjectUUID == nil:
						out = append(out, p)
					case f.ProjectUUID != nil && *f.ProjectUUID == *p.ProjectUUID:
						out = append(out, p)
					}
				}
				return out, int64(len(out)), nil
			},
			CountFunc: func(context.Context, string) (int, error) { return 1, nil },
		},
	}
}

func TestOrgListWithoutProjectExcludesProjectProxies(t *testing.T) {
	var f gwrepo.MCPProxyListFilter
	svc := orgPickerSvc(&f, orgPickerOrgProxy(), orgPickerProjectProxy())

	resp, err := svc.List(context.Background(), "org", nil, 20, 0)
	require.NoError(t, err)
	assert.Nil(t, f.ProjectUUID)
	assert.False(t, f.AllProjects)
	require.Len(t, resp.List, 1)
	assert.Equal(t, "org-mcp", *resp.List[0].ID)
	assert.Nil(t, resp.List[0].ProjectName)
}

func TestOrgListWithProjectIncludesBoth(t *testing.T) {
	var f gwrepo.MCPProxyListFilter
	svc := orgPickerSvc(&f, orgPickerOrgProxy(), orgPickerProjectProxy())

	proj := "proj-uuid"
	resp, err := svc.List(context.Background(), "org", &proj, 20, 0)
	require.NoError(t, err)
	require.NotNil(t, f.ProjectUUID)
	assert.Equal(t, "proj-uuid", *f.ProjectUUID)
	assert.True(t, f.IncludeOrgOwned)
	assert.False(t, f.AllProjects)
	require.Len(t, resp.List, 2)
	assert.Equal(t, 2, resp.Count)
	assert.EqualValues(t, 2, resp.Pagination.Count)
	byID := map[string]gwmodels.MCPProxyListItem{}
	for _, it := range resp.List {
		byID[*it.ID] = it
	}
	assert.Nil(t, byID["org-mcp"].ProjectName)
	require.NotNil(t, byID["p1-mcp"].ProjectName)
	assert.Equal(t, "p1", *byID["p1-mcp"].ProjectName)
}

// boundOrgProxy is the org proxy with its endpoint bound to one environment through artifact.
func boundOrgProxy(artifact uuid.UUID) *gwmodels.MCPProxy {
	p := orgPickerOrgProxy()
	p.Endpoints = []gwmodels.MCPProxyEndpoint{{
		UUID:         uuid.New(),
		Handle:       "primary",
		Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: uuid.New(), ArtifactUUID: artifact}},
	}}
	return p
}

func TestOrgListReportsPlacementOnRows(t *testing.T) {
	artifact := uuid.New()
	gw := orgGateway(t, gwmodels.GatewayRoleEgress)
	svc := orgPickerSvc(nil, boundOrgProxy(artifact))
	svc.gatewayRepo = gatewaysInEnvs(map[*gwmodels.Gateway][]string{gw: nil})
	svc.deploymentRepo = &gwrepomocks.DeploymentRepositoryMock{
		StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
			return []gwmodels.DeploymentStatusRecord{{
				ArtifactUUID: artifact, GatewayUUID: gw.UUID,
				Status: gwmodels.DeploymentStatusDeployed, StatusDesired: gwmodels.DeploymentStatusDeployed,
			}}, nil
		},
	}

	resp, err := svc.List(context.Background(), "org", nil, 20, 0)

	require.NoError(t, err)
	require.Len(t, resp.List, 1)
	require.Len(t, resp.List[0].Placement, 1)
	assert.Equal(t, gw.UUID, resp.List[0].Placement[0].GatewayID)
	assert.Equal(t, "primary", resp.List[0].Placement[0].Endpoint)
}

func TestOrgListFailsWhenPlacementCannotBeRead(t *testing.T) {
	readFailed := errors.New("database unavailable")
	svc := orgPickerSvc(nil, boundOrgProxy(uuid.New()))
	svc.gatewayRepo = gatewaysInEnvs(map[*gwmodels.Gateway][]string{})
	svc.deploymentRepo = &gwrepomocks.DeploymentRepositoryMock{
		StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
			return nil, readFailed
		},
	}

	resp, err := svc.List(context.Background(), "org", nil, 20, 0)

	require.ErrorIs(t, err, readFailed)
	assert.Nil(t, resp)
}

func TestOrgGetProjectProxyIsReadOnlyNoEndpoints(t *testing.T) {
	svc := orgPickerSvc(nil, orgPickerProjectProxy())

	resp, err := svc.Get(context.Background(), "org", "p1-mcp")
	require.NoError(t, err)
	require.NotNil(t, resp.ProjectName)
	assert.Equal(t, "p1", *resp.ProjectName)
	assert.Empty(t, resp.Endpoints, "a project proxy's bindings are internal; they are not reported as endpoints")
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"endpoints"`, "the field is omitted, not an empty list")
	assert.NotContains(t, string(raw), orgPickerUpstream, "upstream must not be exposed")
}

func TestOrgGetOrgProxyKeepsUpstreamAndHasNoProjectName(t *testing.T) {
	p := orgPickerOrgProxy()
	p.Endpoints = []gwmodels.MCPProxyEndpoint{{
		UUID: uuid.New(), Handle: "primary",
		Configuration: gwmodels.MCPEndpointConfig{Upstream: &gwmodels.UpstreamEndpoint{URL: orgPickerUpstream}},
	}}
	svc := orgPickerSvc(nil, p)

	resp, err := svc.Get(context.Background(), "org", "org-mcp")
	require.NoError(t, err)
	assert.Nil(t, resp.ProjectName)
	require.Len(t, resp.Endpoints, 1, "an org proxy still reports its endpoints")
	require.NotNil(t, resp.Endpoints[0].Upstream.Main)
	assert.Equal(t, orgPickerUpstream, resp.Endpoints[0].Upstream.Main.URL)
}

func TestOrgUpdateProjectProxy_409ProjectOwned(t *testing.T) {
	svc := orgPickerSvc(nil, orgPickerProjectProxy())

	_, err := svc.Update(context.Background(), "org", "p1-mcp", &gwmodels.MCPProxyDTO{ID: "p1-mcp", Name: "x", Version: "v1"})
	assert.ErrorIs(t, err, gwerr.ErrMCPProxyProjectOwned)
}

func TestOrgDeleteProjectProxy_409ProjectOwned(t *testing.T) {
	svc := orgPickerSvc(nil, orgPickerProjectProxy())

	err := svc.Delete(context.Background(), "org", "p1-mcp")
	assert.ErrorIs(t, err, gwerr.ErrMCPProxyProjectOwned)
}

func TestScopeMutationsOnProjectProxy_ProjectOwned(t *testing.T) {
	proxy := orgPickerProjectProxy()
	scopeRepo := &gwrepomocks.MCPProxyScopeRepositoryMock{}
	svc := newScopeSvcForTest(scopeRepo, proxy)
	ctx := context.Background()

	_, err := svc.Create(ctx, "org", "p1-mcp", gwmodels.MCPProxyScopeInput{Action: "read"})
	assert.ErrorIs(t, err, gwerr.ErrMCPProxyProjectOwned)
	_, err = svc.Update(ctx, "org", "p1-mcp", "read", gwmodels.MCPProxyScopeUpdateInput{})
	assert.ErrorIs(t, err, gwerr.ErrMCPProxyProjectOwned)
	err = svc.Delete(ctx, "org", "p1-mcp", "read")
	assert.ErrorIs(t, err, gwerr.ErrMCPProxyProjectOwned)
}

func TestListEnvironmentScopesExcludesProjectProxies(t *testing.T) {
	var f gwrepo.MCPProxyListFilter
	proxyRepo := &gwrepomocks.MCPProxyRepositoryMock{
		ListFunc: func(_ context.Context, _ string, got gwrepo.MCPProxyListFilter) ([]*gwmodels.MCPProxy, int64, error) {
			f = got
			return nil, 0, nil
		},
	}
	envUUID := uuid.New()
	infra := &gwtest.Core{ListEnvironmentsFunc: func(context.Context, string) ([]*modkit.Environment, error) {
		return []*modkit.Environment{{Name: "dev", ID: envUUID.String()}}, nil
	}}
	svc := NewMCPProxyScopeService(&gwrepomocks.MCPProxyScopeRepositoryMock{}, proxyRepo, infra, nil, nil, slog.Default())

	_, err := svc.ListEnvironmentScopes(context.Background(), "org", "dev")
	require.NoError(t, err)
	assert.False(t, f.AllProjects, "the user-facing scope catalog must not sweep project proxies")
	assert.Nil(t, f.ProjectUUID)
}
