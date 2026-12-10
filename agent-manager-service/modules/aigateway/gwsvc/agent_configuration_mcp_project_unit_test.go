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

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func projectScopedProxy(projectUUID, projectName string) *gwmodels.MCPProxy {
	return &gwmodels.MCPProxy{
		Artifact:    &gwmodels.Artifact{InCatalog: false},
		ProjectUUID: &projectUUID,
		ProjectName: &projectName,
	}
}

func TestMCPProxyBindableFromProject(t *testing.T) {
	t.Run("org proxy in catalog", func(t *testing.T) {
		require.NoError(t, mcpProxyBindableFromProject(&gwmodels.MCPProxy{Artifact: &gwmodels.Artifact{InCatalog: true}}, "p-1"))
	})
	t.Run("org proxy not in catalog", func(t *testing.T) {
		err := mcpProxyBindableFromProject(&gwmodels.MCPProxy{Artifact: &gwmodels.Artifact{InCatalog: false}}, "p-1")
		require.ErrorIs(t, err, httpx.ErrInvalidInput)
	})
	t.Run("project proxy of the same project, not in catalog", func(t *testing.T) {
		require.NoError(t, mcpProxyBindableFromProject(projectScopedProxy("p-1", "p1"), "p-1"))
	})
	t.Run("project proxy of another project is not found", func(t *testing.T) {
		err := mcpProxyBindableFromProject(projectScopedProxy("p-2", "p2"), "p-1")
		require.ErrorIs(t, err, gwerr.ErrMCPProxyNotFound)
	})
}

func TestValidateMCPProxiesInCatalog_ProjectScope(t *testing.T) {
	s := &agentConfigurationService{
		mcpProxyRepo: &gwrepomocks.MCPProxyRepositoryMock{
			GetByHandleFunc: func(_ context.Context, handle, _ string) (*gwmodels.MCPProxy, error) {
				switch handle {
				case "weather":
					return projectScopedProxy("p-1", "p1"), nil
				case "other":
					return projectScopedProxy("p-2", "p2"), nil
				case "org":
					return &gwmodels.MCPProxy{Artifact: &gwmodels.Artifact{InCatalog: true}}, nil
				}
				return nil, gorm.ErrRecordNotFound
			},
		},
		ocClient: &gwtest.Core{
			GetProjectFunc: func(_ context.Context, _, name string) (*modkit.Project, error) {
				return &modkit.Project{Name: name, ID: "p-1"}, nil
			},
		},
	}
	ctx := context.Background()

	require.NoError(t, s.ValidateMCPProxiesInCatalog(ctx, "org1", "p1", []string{"weather", "org"}))
	require.ErrorIs(t, s.ValidateMCPProxiesInCatalog(ctx, "org1", "p1", []string{"other"}), gwerr.ErrMCPProxyNotFound)
	require.ErrorIs(t, s.ValidateMCPProxiesInCatalog(ctx, "org1", "p1", []string{"missing"}), gwerr.ErrMCPProxyNotFound)
}

// agentMCPURL is the URL an agent bound to proxy gets injected, built the way every
// injection path builds it: from the deployed proxy buildAgentMCPConfigProxy derives.
func agentMCPURL(source *gwmodels.MCPProxy) string {
	envUUID := uuid.New()
	mapping := &gwmodels.EnvAgentMCPMapping{EnvironmentUUID: envUUID, ArtifactUUID: uuid.New(), MCPProxy: source}
	deployed := buildAgentMCPConfigProxy(&gwmodels.AgentConfiguration{}, mapping, source, "dev", "org1", "h")
	return buildMCPProxyURL(&gwmodels.Gateway{Vhost: "gw.example.com"}, deployed.Configuration)
}

func TestAgentMCPURL_ProjectProxyIncludesProjectPrefix(t *testing.T) {
	ctxPath := "/weather"
	proxy := projectScopedProxy("p-1", "p1")
	proxy.Configuration = gwmodels.MCPProxyConfig{Name: "weather", Context: &ctxPath}
	require.Equal(t, "https://gw.example.com/p1/weather/mcp", agentMCPURL(proxy))
	require.Equal(t, "/weather", *proxy.Configuration.Context, "the stored proxy is not mutated")
}

// An imported project proxy is served where the gateway put it, so its URL has no project prefix.
func TestAgentMCPURL_ImportedProjectProxyKeepsGatewayContext(t *testing.T) {
	ctxPath := "/weather"
	proxy := projectScopedProxy("p-1", "p1")
	proxy.Artifact = &gwmodels.Artifact{Origin: gwmodels.OriginGatewayAPI}
	proxy.Configuration = gwmodels.MCPProxyConfig{Name: "weather", Context: &ctxPath}
	require.Equal(t, "https://gw.example.com/weather/mcp", agentMCPURL(proxy))
}

func TestMCPEnvArtifact_ImportedProjectProxyHasNoProjectName(t *testing.T) {
	ctxPath := "/weather"
	proxy := projectScopedProxy("p-1", "p1")
	proxy.Artifact = &gwmodels.Artifact{Handle: "weather", Origin: gwmodels.OriginGatewayAPI}
	proxy.Configuration = gwmodels.MCPProxyConfig{Name: "weather", Version: "v1.0", Context: &ctxPath}
	endpoint := &gwmodels.MCPProxyEndpoint{Handle: "default"}
	ee := &gwmodels.MCPProxyEndpointEnvironment{EnvironmentUUID: uuid.New(), ArtifactUUID: uuid.New()}

	got := buildMCPProxyEnvArtifact(proxy, endpoint, ee)

	require.Nil(t, got.Artifact, "an import keeps the gateway's display name")
	require.NotNil(t, got.Configuration.Context)
	require.Equal(t, "/weather", *got.Configuration.Context)
}

func TestAgentMCPURL_OrgProxyUnchanged(t *testing.T) {
	ctxPath := "/weather"
	proxy := &gwmodels.MCPProxy{
		Artifact:      &gwmodels.Artifact{InCatalog: true},
		Configuration: gwmodels.MCPProxyConfig{Name: "weather", Context: &ctxPath},
	}
	require.Equal(t, "https://gw.example.com/weather/mcp", agentMCPURL(proxy))
}
