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
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

const orgPickerUpstream = "https://internal.example.com/mcp"

func orgPickerOrgProxy() *gwmodels.MCPProxy {
	return &gwmodels.MCPProxy{UUID: uuid.New(), Artifact: &gwmodels.Artifact{Handle: "org-mcp", Name: "Org MCP", Version: "v1"}}
}

// orgPickerProjectProxy is a proxy published from a project's agent, left over from before project proxies were
// made like any other: read and delete only.
func orgPickerProjectProxy() *gwmodels.MCPProxy {
	projUUID, projName := "proj-uuid", "p1"
	return &gwmodels.MCPProxy{
		UUID:          uuid.New(),
		ProjectUUID:   &projUUID,
		ProjectName:   &projName,
		Configuration: gwmodels.MCPProxyConfig{Source: &gwmodels.MCPProxySource{ComponentName: "agent", EndpointName: "mcp"}},
		Artifact:      &gwmodels.Artifact{Handle: "p1-mcp", Name: "P1 MCP", Version: "v1"},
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
		coreAPI: &gwtest.Core{},
		logger:  slog.Default(),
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

	resp, err := svc.List(context.Background(), "org", nil, false, 20, 0)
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
	resp, err := svc.List(context.Background(), "org", &proj, false, 20, 0)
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

func TestOrgListAllProjectsIncludesEveryProject(t *testing.T) {
	var f gwrepo.MCPProxyListFilter
	svc := orgPickerSvc(&f, orgPickerOrgProxy(), orgPickerProjectProxy())

	_, err := svc.List(context.Background(), "org", nil, true, 20, 0)
	require.NoError(t, err)
	assert.True(t, f.AllProjects)
	assert.Nil(t, f.ProjectUUID)
}

func TestOrgGetProjectProxyIsReadOnlyNoEndpoints(t *testing.T) {
	svc := orgPickerSvc(nil, orgPickerProjectProxy())

	resp, err := svc.Get(context.Background(), "org", "p1-mcp")
	require.NoError(t, err)
	require.NotNil(t, resp.ProjectName)
	assert.Equal(t, "p1", *resp.ProjectName)
	assert.Nil(t, resp.Upstream, "an agent's in-cluster address is not reported")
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
	require.NotNil(t, resp.Upstream, "a URL proxy reports its upstream")
	assert.Equal(t, orgPickerUpstream, resp.Upstream.URL)
}

func TestOrgUpdateProjectProxy_409ProjectOwned(t *testing.T) {
	svc := orgPickerSvc(nil, orgPickerProjectProxy())

	_, err := svc.Update(context.Background(), "org", "p1-mcp", &gwmodels.MCPProxyDTO{ID: "p1-mcp", Name: "x", Version: "v1"})
	assert.ErrorIs(t, err, gwerr.ErrMCPProxyProjectOwned)
}

// A failed first read refuses the update, so the project and import checks are never skipped.
func TestOrgUpdateFailsClosedWhenTheFirstReadFails(t *testing.T) {
	svc := orgPickerSvc(nil)
	svc.repo.(*gwrepomocks.MCPProxyRepositoryMock).GetByHandleFunc = func(context.Context, string, string) (*gwmodels.MCPProxy, error) {
		return nil, errors.New("db down")
	}

	_, err := svc.Update(context.Background(), "org", "org-mcp", &gwmodels.MCPProxyDTO{ID: "org-mcp", Name: "x", Version: "v1"})

	require.ErrorContains(t, err, "db down")
}

// deletableProjectProxySvc serves proxy for a delete: its project exists, no environment
// binds it, and mappings are the agent mappings that reference it. deleted records the
// ids of the proxies the repository deleted.
func deletableProjectProxySvc(proxy *gwmodels.MCPProxy, mappings []gwmodels.EnvAgentMCPMapping, deleted *[]uuid.UUID) *MCPProxyService {
	svc := orgPickerSvc(nil, proxy)
	repo := svc.repo.(*gwrepomocks.MCPProxyRepositoryMock)
	repo.DeleteTxFunc = func(_ context.Context, _ *gorm.DB, proxyID uuid.UUID, _ string) error {
		*deleted = append(*deleted, proxyID)
		return nil
	}
	svc.tx = inlineTx
	svc.secrets = gwtest.NewSecrets()
	svc.coreAPI = &gwtest.Core{
		GetProjectFunc: func(_ context.Context, _, name string) (*modkit.Project, error) {
			return &modkit.Project{ID: *proxy.ProjectUUID, Name: name}, nil
		},
		ListEnvironmentsFunc: func(context.Context, string) ([]*modkit.Environment, error) { return []*modkit.Environment{}, nil },
		// The agent the proxy was published from is gone.
		GetAgentFunc: func(context.Context, string, string, string) (*modkit.Agent, error) { return nil, modkit.ErrNotFound },
	}
	svc.endpointRepo = &gwrepomocks.MCPProxyEndpointRepositoryMock{
		ListEndpointEnvironmentsByProxyFunc: func(context.Context, uuid.UUID) ([]gwmodels.MCPProxyEndpointEnvironment, error) {
			return []gwmodels.MCPProxyEndpointEnvironment{}, nil
		},
	}
	svc.mcpProxyScopeRepo = &gwrepomocks.MCPProxyScopeRepositoryMock{
		ListByProxyFunc: func(context.Context, uuid.UUID) ([]gwmodels.MCPProxyScope, error) {
			return []gwmodels.MCPProxyScope{}, nil
		},
	}
	svc.envMCPMappingRepo = &gwrepomocks.EnvAgentMCPMappingRepositoryMock{
		ListByMCPProxyFunc: func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentMCPMapping, error) {
			return mappings, nil
		},
	}
	return svc
}

func TestOrgDeleteProjectProxyDeletesIt(t *testing.T) {
	var deleted []uuid.UUID
	proxy := orgPickerProjectProxy()
	svc := deletableProjectProxySvc(proxy, nil, &deleted)

	require.NoError(t, svc.Delete(context.Background(), "org", "p1-mcp"),
		"a project proxy is deleted directly, while its project still exists")
	assert.Equal(t, []uuid.UUID{proxy.UUID}, deleted, "the proxy it loaded is the one deleted")
}

func TestOrgDeleteProjectProxyDeletesItsSealedCredential(t *testing.T) {
	var deleted []uuid.UUID
	proxy := orgPickerProjectProxy()
	proxy.Endpoints = []gwmodels.MCPProxyEndpoint{{UUID: uuid.New(), Handle: "default"}}
	svc := deletableProjectProxySvc(proxy, nil, &deleted)
	secrets := gwtest.NewSecrets()
	path := gwsecret.MCPEndpoint(proxy.UUID, "default")
	require.NoError(t, secrets.Put(context.Background(), "org", path, "s3cret"))
	svc.secrets = secrets

	require.NoError(t, svc.Delete(context.Background(), "org", "p1-mcp"))

	_, err := secrets.Get(context.Background(), "org", path)
	assert.ErrorIs(t, err, modkit.ErrNotFound, "the credential goes with the proxy")
}

func TestOrgDeleteProjectProxyInUse_409HasMappings(t *testing.T) {
	var deleted []uuid.UUID
	svc := deletableProjectProxySvc(orgPickerProjectProxy(), []gwmodels.EnvAgentMCPMapping{{}}, &deleted)

	err := svc.Delete(context.Background(), "org", "p1-mcp")
	assert.ErrorIs(t, err, gwerr.ErrMCPProxyHasMappings, "an agent still using the proxy refuses the delete")
	assert.Empty(t, deleted)
}

// sourcedProjectProxy is a project proxy published from the agent "weather" in its project.
func sourcedProjectProxy() *gwmodels.MCPProxy {
	proxy := orgPickerProjectProxy()
	proxy.Configuration.Source = &gwmodels.MCPProxySource{ComponentName: "weather", EndpointName: "mcp"}
	return proxy
}

func TestOrgDeleteProjectProxyWhileItsAgentExists_409(t *testing.T) {
	var deleted []uuid.UUID
	var asked []string
	svc := deletableProjectProxySvc(sourcedProjectProxy(), nil, &deleted)
	svc.coreAPI.(*gwtest.Core).GetAgentFunc = func(_ context.Context, _, project, name string) (*modkit.Agent, error) {
		asked = append(asked, project+"/"+name)
		return &modkit.Agent{Name: name}, nil
	}

	err := svc.Delete(context.Background(), "org", "p1-mcp")
	assert.ErrorIs(t, err, gwerr.ErrMCPProxySourceAgentExists, "the agent's endpoint would be taken off the gateways")
	assert.Equal(t, []string{"p1/weather"}, asked, "the agent is looked up in the proxy's project")
	assert.Empty(t, deleted)
}

func TestOrgDeleteProjectProxyWhoseAgentIsGoneDeletesIt(t *testing.T) {
	var deleted []uuid.UUID
	proxy := sourcedProjectProxy()
	svc := deletableProjectProxySvc(proxy, nil, &deleted)
	svc.coreAPI.(*gwtest.Core).GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
		return nil, modkit.ErrNotFound
	}

	require.NoError(t, svc.Delete(context.Background(), "org", "p1-mcp"))
	assert.Equal(t, []uuid.UUID{proxy.UUID}, deleted)
}

func TestOrgDeleteProjectProxyWhoseAgentCannotBeReadDeletesNothing(t *testing.T) {
	var deleted []uuid.UUID
	svc := deletableProjectProxySvc(sourcedProjectProxy(), nil, &deleted)
	svc.coreAPI.(*gwtest.Core).GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
		return nil, errors.New("database unavailable")
	}

	err := svc.Delete(context.Background(), "org", "p1-mcp")
	require.Error(t, err)
	assert.NotErrorIs(t, err, gwerr.ErrMCPProxySourceAgentExists)
	assert.Empty(t, deleted)
}

func TestOrgDeleteProjectProxyWhoseProjectIsGoneDoesNotLookForItsAgent(t *testing.T) {
	var deleted []uuid.UUID
	proxy := sourcedProjectProxy()
	proxy.ProjectName = nil
	svc := deletableProjectProxySvc(proxy, nil, &deleted)

	require.NoError(t, svc.Delete(context.Background(), "org", "p1-mcp"), "a proxy whose project is gone has no agent left")
	assert.Equal(t, []uuid.UUID{proxy.UUID}, deleted)
}

func TestDeleteProxyWhoseScopesCannotBeReadDeletesNothing(t *testing.T) {
	var deleted []uuid.UUID
	svc := deletableProjectProxySvc(orgPickerProjectProxy(), nil, &deleted)
	svc.mcpProxyScopeRepo = &gwrepomocks.MCPProxyScopeRepositoryMock{
		ListByProxyFunc: func(context.Context, uuid.UUID) ([]gwmodels.MCPProxyScope, error) {
			return nil, errors.New("database unavailable")
		},
	}

	err := svc.Delete(context.Background(), "org", "p1-mcp")
	require.Error(t, err, "without its scopes the role permissions could not be cleaned up afterwards")
	assert.Empty(t, deleted)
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
	svc := NewMCPProxyScopeService(&gwrepomocks.MCPProxyScopeRepositoryMock{}, proxyRepo, infra, nil, nil, slog.Default(), nil)

	_, err := svc.ListEnvironmentScopes(context.Background(), "org", "dev")
	require.NoError(t, err)
	assert.False(t, f.AllProjects, "the user-facing scope catalog must not sweep project proxies")
	assert.Nil(t, f.ProjectUUID)
}

// An update of a missing proxy returns the lookup error before resolving its upstream server.
func TestUpdateMissingProxyReturnsNotFound(t *testing.T) {
	for name, missing := range map[string]error{"record": gorm.ErrRecordNotFound, "proxy": gwerr.ErrMCPProxyNotFound} {
		svc := &MCPProxyService{
			repo: &gwrepomocks.MCPProxyRepositoryMock{
				GetByHandleFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return nil, missing },
			},
		}
		_, err := svc.Update(context.Background(), "org", "missing-mcp", &gwmodels.MCPProxyDTO{
			ID: "missing-mcp", Name: "x", Version: "v1",
		})
		require.ErrorIs(t, err, gwerr.ErrMCPProxyNotFound, name)
	}
}
