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

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
)

// toolsProxy is an org MCP proxy published to the catalog with one endpoint bound to each of envUUIDs.
func toolsProxy(envUUIDs ...uuid.UUID) *gwmodels.MCPProxy {
	envs := make([]gwmodels.MCPProxyEndpointEnvironment, 0, len(envUUIDs))
	for _, id := range envUUIDs {
		envs = append(envs, gwmodels.MCPProxyEndpointEnvironment{EnvironmentUUID: id, ArtifactUUID: uuid.New()})
	}
	return &gwmodels.MCPProxy{
		UUID:          uuid.New(),
		Artifact:      &gwmodels.Artifact{Handle: "tools", InCatalog: true},
		Configuration: gwmodels.MCPProxyConfig{Name: "tools"},
		Endpoints:     []gwmodels.MCPProxyEndpoint{{UUID: uuid.New(), Environments: envs}},
	}
}

// mcpConfigFixture is a fixture whose MCP proxy repository answers proxies by handle and whose configuration writes
// succeed; the configuration a create writes is what the repository then reads back.
func mcpConfigFixture(t *testing.T, proxies map[string]*gwmodels.MCPProxy) *configFixture {
	t.Helper()
	f := newConfigFixture(t)
	f.mcpProxyRepo.GetByHandleFunc = func(_ context.Context, handle, _ string) (*gwmodels.MCPProxy, error) {
		if p, ok := proxies[handle]; ok {
			return p, nil
		}
		return nil, gorm.ErrRecordNotFound
	}
	var created *gwmodels.AgentConfiguration
	f.configRepo.CreateFunc = func(_ context.Context, _ *gorm.DB, cfg *gwmodels.AgentConfiguration) error {
		cfg.UUID = uuid.New()
		created = cfg
		return nil
	}
	f.configRepo.GetByUUIDFunc = func(_ context.Context, id uuid.UUID, _ string) (*gwmodels.AgentConfiguration, error) {
		if created != nil && created.UUID == id {
			return created, nil
		}
		return nil, gorm.ErrRecordNotFound
	}
	f.configRepo.SetMCPProxyRefFunc = func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error { return nil }
	f.configRepo.SetMCPEnvScopeFunc = func(context.Context, *gorm.DB, uuid.UUID, []uuid.UUID, []uuid.UUID) error { return nil }
	f.configRepo.DeleteFunc = func(context.Context, *gorm.DB, uuid.UUID, string) error { return nil }
	f.configRepo.UpdateFunc = func(context.Context, *gorm.DB, *gwmodels.AgentConfiguration) error { return nil }
	f.mcpMapRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentMCPMapping, error) {
		return []gwmodels.EnvAgentMCPMapping{}, nil
	}
	f.varRepo.CreateBatchFunc = func(context.Context, *gorm.DB, []gwmodels.AgentEnvConfigVariable) error { return nil }
	f.varRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
		return []gwmodels.AgentEnvConfigVariable{}, nil
	}
	return f
}

func createMCPRequest(envs ...string) gwmodels.CreateAgentModelConfigRequest {
	mappings := make(map[string]gwmodels.EnvModelConfigRequest, len(envs))
	for _, env := range envs {
		mappings[env] = gwmodels.EnvModelConfigRequest{ProviderName: "tools"}
	}
	return gwmodels.CreateAgentModelConfigRequest{Name: "cfg", Type: "mcp", EnvMappings: mappings}
}

func otherProjectID() *string {
	id := uuid.NewString()
	return &id
}

// mcpRequestRefusals are requests either flow refuses before it writes anything.
var mcpRequestRefusals = []struct {
	name    string
	arrange func(f *configFixture, proxy *gwmodels.MCPProxy)
	envs    map[string]gwmodels.EnvModelConfigRequest
	wantIs  error
	wantMsg string
}{
	{
		name:    "blank proxy",
		envs:    map[string]gwmodels.EnvModelConfigRequest{"dev": {ProviderName: "  "}},
		wantIs:  httpx.ErrInvalidInput,
		wantMsg: "MCP proxy is required for environment dev",
	},
	{
		name: "proxy unreadable",
		arrange: func(f *configFixture, _ *gwmodels.MCPProxy) {
			f.mcpProxyRepo.GetByHandleFunc = func(context.Context, string, string) (*gwmodels.MCPProxy, error) {
				return nil, errStoreDown
			}
		},
		wantIs: errStoreDown, wantMsg: "failed to validate MCP proxy for environment dev",
	},
	{
		name:    "another project's proxy",
		arrange: func(_ *configFixture, p *gwmodels.MCPProxy) { p.ProjectUUID = otherProjectID() },
		wantIs:  gwerr.ErrMCPProxyNotFound,
	},
	{
		name: "the proxy's MCP server was deleted",
		arrange: func(_ *configFixture, p *gwmodels.MCPProxy) {
			server := "deleted-server"
			p.MCPServerID = &server
		},
		wantIs: gwerr.ErrMCPProxyNotFound, wantMsg: "fronts an MCP server that was deleted",
	},
	{
		name: "two proxies",
		arrange: func(f *configFixture, p *gwmodels.MCPProxy) {
			other := toolsProxy()
			f.mcpProxyRepo.GetByHandleFunc = func(_ context.Context, handle, _ string) (*gwmodels.MCPProxy, error) {
				if handle == "other" {
					return other, nil
				}
				return p, nil
			}
			f.envs = append(f.envs, &modkit.Environment{ID: uuid.NewString(), Name: "prod"})
		},
		envs: map[string]gwmodels.EnvModelConfigRequest{"dev": {ProviderName: "tools"}, "prod": {ProviderName: "other"}},
	},
}

func TestCreateMCPConfig_Refusals(t *testing.T) {
	tests := append([]struct {
		name    string
		arrange func(f *configFixture, proxy *gwmodels.MCPProxy)
		envs    map[string]gwmodels.EnvModelConfigRequest
		wantIs  error
		wantMsg string
	}{
		{
			name:    "service not configured",
			arrange: func(f *configFixture, _ *gwmodels.MCPProxy) { f.svc.mcpProxyService = nil },
			wantMsg: "MCP configuration service is not fully configured",
		},
		{
			name:    "no environments",
			envs:    map[string]gwmodels.EnvModelConfigRequest{},
			wantIs:  httpx.ErrInvalidInput,
			wantMsg: "at least one environment mapping is required",
		},
		{
			name: "environments unreadable",
			arrange: func(f *configFixture, _ *gwmodels.MCPProxy) {
				f.core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) {
					return nil, errStoreDown
				}
			},
			wantIs: errStoreDown, wantMsg: "failed to list environments",
		},
		{
			name:   "unknown environment",
			envs:   map[string]gwmodels.EnvModelConfigRequest{"staging": {ProviderName: "tools"}},
			wantIs: gwerr.ErrEnvironmentNotFound,
		},
		{
			name: "invalid environment id",
			arrange: func(f *configFixture, _ *gwmodels.MCPProxy) {
				f.envs = []*modkit.Environment{{ID: "not-a-uuid", Name: "dev"}}
			},
			wantMsg: `invalid environment id "dev"`,
		},
	}, mcpRequestRefusals...)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proxy := toolsProxy()
			f := mcpConfigFixture(t, map[string]*gwmodels.MCPProxy{"tools": proxy})
			if tt.arrange != nil {
				tt.arrange(f, proxy)
			}
			req := createMCPRequest("dev")
			if tt.envs != nil {
				req.EnvMappings = tt.envs
			}
			_, err := f.svc.createMCPConfig(auditableCtx(t), covOU, covProject, covAgent, req, "user", platformAgentPolicy)
			require.Error(t, err)
			if tt.wantIs != nil {
				require.ErrorIs(t, err, tt.wantIs)
			}
			if tt.wantMsg != "" {
				assert.ErrorContains(t, err, tt.wantMsg)
			}
			assert.Empty(t, f.configRepo.CreateCalls(), "no configuration is written")
		})
	}
}

func TestCreateMCPConfig_RejectsUnknownVariableKey(t *testing.T) {
	f := mcpConfigFixture(t, map[string]*gwmodels.MCPProxy{"tools": toolsProxy()})
	req := createMCPRequest("dev")
	req.EnvironmentVariables = []gwmodels.EnvironmentVariableConfig{{Key: "token", Name: "TOKEN"}}
	_, err := f.svc.createMCPConfig(auditableCtx(t), covOU, covProject, covAgent, req, "user", platformAgentPolicy)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, `unknown environment variable key "token"`)
}

// An environment the proxy cannot be deployed in yet is recorded with empty variables and no mapping.
func TestCreateMCPConfig_NotDeployableEnvironmentGetsVariablesOnly(t *testing.T) {
	for _, tt := range []struct {
		name   string
		policy placementPolicy
	}{
		{"platform-hosted agent", platformAgentPolicy},
		{"external agent", externalAgentPolicy},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := mcpConfigFixture(t, nil)
			// The endpoint is bound to dev, but no gateway is mapped to it.
			proxy := toolsProxy(f.env("dev"))
			f.mcpProxyRepo.GetByHandleFunc = func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return proxy, nil }
			if tt.policy.external() {
				f.core.GetAgentFunc = nil // the response is built without looking the agent up
			} else {
				f.internalAgent()
			}

			resp, err := f.svc.createMCPConfig(auditableCtx(t), covOU, covProject, covAgent, createMCPRequest("dev"), "user", tt.policy)
			require.NoError(t, err)
			assert.Equal(t, "cfg", resp.Name)
			assert.Empty(t, f.mcpMapRepo.CreateCalls(), "no mapping is created where the proxy cannot be deployed")
			require.Len(t, f.varRepo.CreateBatchCalls(), 1)
			vars := f.varRepo.CreateBatchCalls()[0].Variables
			require.Len(t, vars, 2)
			assert.Equal(t, f.env("dev"), vars[0].EnvironmentUUID)
		})
	}
}

// A create that fails after the configuration row was written removes the row again.
func TestCreateMCPConfig_CleansUpAfterLaterFailure(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(f *configFixture)
		wantMsg string
	}{
		{
			name: "proxy reference not recorded",
			arrange: func(f *configFixture) {
				f.configRepo.SetMCPProxyRefFunc = func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error { return errStoreDown }
			},
			wantMsg: "failed to record MCP proxy reference",
		},
		{
			name: "scope not recorded",
			arrange: func(f *configFixture) {
				f.configRepo.SetMCPEnvScopeFunc = func(context.Context, *gorm.DB, uuid.UUID, []uuid.UUID, []uuid.UUID) error {
					return errStoreDown
				}
			},
		},
		{
			name: "variables not written",
			arrange: func(f *configFixture) {
				f.varRepo.CreateBatchFunc = func(context.Context, *gorm.DB, []gwmodels.AgentEnvConfigVariable) error { return errStoreDown }
			},
			wantMsg: "failed to create MCP environment variables for dev",
		},
		{
			name: "gateway unreadable",
			arrange: func(f *configFixture) {
				f.svc.mcpProxyService.deploymentRepo = f.deployRepo
				f.deployRepo.PlacedGatewaysFunc = func(context.Context, string, uuid.UUID) ([]string, error) { return nil, errStoreDown }
			},
			wantMsg: "failed to resolve gateway for MCP environment dev",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := mcpConfigFixture(t, nil)
			proxy := toolsProxy(f.env("dev"))
			f.mcpProxyRepo.GetByHandleFunc = func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return proxy, nil }
			tt.arrange(f)

			_, err := f.svc.createMCPConfig(auditableCtx(t), covOU, covProject, covAgent, createMCPRequest("dev"), "user", platformAgentPolicy)
			require.ErrorIs(t, err, errStoreDown)
			if tt.wantMsg != "" {
				assert.ErrorContains(t, err, tt.wantMsg)
			}
			require.Len(t, f.configRepo.CreateCalls(), 1)
			require.Len(t, f.configRepo.DeleteCalls(), 1, "the configuration row is removed")
			assert.Equal(t, f.configRepo.CreateCalls()[0].Config.UUID, f.configRepo.DeleteCalls()[0].ConfigUUID)
		})
	}
}

func TestCreateMCPConfig_ConfigurationNotWritten(t *testing.T) {
	f := mcpConfigFixture(t, map[string]*gwmodels.MCPProxy{"tools": toolsProxy()})
	f.configRepo.CreateFunc = func(context.Context, *gorm.DB, *gwmodels.AgentConfiguration) error { return errStoreDown }
	_, err := f.svc.createMCPConfig(auditableCtx(t), covOU, covProject, covAgent, createMCPRequest("dev"), "user", platformAgentPolicy)
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to create MCP configuration")
}

// existingMCPConfig is a stored MCP configuration of the fixture's agent with no mappings.
func existingMCPConfig(f *configFixture) *gwmodels.AgentConfiguration {
	cfg := mcpConfig()
	f.storedConfig(cfg)
	return cfg
}

func TestUpdateMCPConfig_Refusals(t *testing.T) {
	tests := append([]struct {
		name    string
		arrange func(f *configFixture, proxy *gwmodels.MCPProxy)
		envs    map[string]gwmodels.EnvModelConfigRequest
		wantIs  error
		wantMsg string
	}{
		{
			name:    "service not configured",
			arrange: func(f *configFixture, _ *gwmodels.MCPProxy) { f.svc.mcpProxyRepo = nil },
			wantMsg: "MCP configuration service is not fully configured",
		},
		{
			name: "environments unreadable",
			arrange: func(f *configFixture, _ *gwmodels.MCPProxy) {
				f.core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) {
					return nil, errStoreDown
				}
			},
			wantIs: errStoreDown, wantMsg: "failed to list environments",
		},
		{
			name: "agent unreadable",
			arrange: func(f *configFixture, _ *gwmodels.MCPProxy) {
				f.core.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
					return nil, errStoreDown
				}
			},
			wantIs: errStoreDown, wantMsg: "failed to determine agent type",
		},
		{
			name:   "unknown environment",
			envs:   map[string]gwmodels.EnvModelConfigRequest{"staging": {ProviderName: "tools"}},
			wantIs: gwerr.ErrEnvironmentNotFound,
		},
	}, mcpRequestRefusals...)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proxy := toolsProxy()
			f := mcpConfigFixture(t, map[string]*gwmodels.MCPProxy{"tools": proxy})
			if tt.arrange != nil {
				tt.arrange(f, proxy)
			}
			envs := map[string]gwmodels.EnvModelConfigRequest{"dev": {ProviderName: "tools"}}
			if tt.envs != nil {
				envs = tt.envs
			}
			cfg := existingMCPConfig(f)
			_, err := f.svc.updateMCPConfig(auditableCtx(t), cfg, covOU, covProject, covAgent,
				gwmodels.UpdateAgentModelConfigRequest{Name: "renamed", EnvMappings: envs})
			require.Error(t, err)
			if tt.wantIs != nil {
				require.ErrorIs(t, err, tt.wantIs)
			}
			if tt.wantMsg != "" {
				assert.ErrorContains(t, err, tt.wantMsg)
			}
			assert.Empty(t, f.configRepo.UpdateCalls(), "nothing is written")
			assert.Equal(t, "cfg", cfg.Name)
		})
	}
}

func TestUpdateMCPConfig_WriteFailures(t *testing.T) {
	t.Run("name", func(t *testing.T) {
		f := mcpConfigFixture(t, nil)
		f.configRepo.UpdateFunc = func(context.Context, *gorm.DB, *gwmodels.AgentConfiguration) error { return errStoreDown }
		_, err := f.svc.updateMCPConfig(auditableCtx(t), existingMCPConfig(f), covOU, covProject, covAgent,
			gwmodels.UpdateAgentModelConfigRequest{Description: "new"})
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to update MCP configuration")
	})
	t.Run("stored variables unreadable", func(t *testing.T) {
		f := mcpConfigFixture(t, nil)
		f.varRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
			return nil, errStoreDown
		}
		_, err := f.svc.updateMCPConfig(auditableCtx(t), existingMCPConfig(f), covOU, covProject, covAgent,
			gwmodels.UpdateAgentModelConfigRequest{})
		require.ErrorIs(t, err, errStoreDown)
	})
	t.Run("variable names unreadable", func(t *testing.T) {
		f := mcpConfigFixture(t, nil)
		f.varRepo.LockAndListByAgentFunc = func(context.Context, *gorm.DB, string, string, string) ([]gwmodels.AgentEnvConfigVariable, error) {
			return []gwmodels.AgentEnvConfigVariable{}, nil
		}
		f.varRepo.ListByConfigForUpdateFunc = func(context.Context, *gorm.DB, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
			return nil, errStoreDown
		}
		_, err := f.svc.updateMCPConfig(auditableCtx(t), existingMCPConfig(f), covOU, covProject, covAgent,
			gwmodels.UpdateAgentModelConfigRequest{EnvironmentVariables: []gwmodels.EnvironmentVariableConfig{{Key: "url", Name: "TOOLS_URL"}}})
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to load existing variable names")
	})
}

// Naming a variable that has no stored name yet changes no stored name.
func TestUpdateMCPConfigEnvironmentVariableNames_NewKeyOnly(t *testing.T) {
	f := mcpConfigFixture(t, nil)
	f.varRepo.LockAndListByAgentFunc = func(context.Context, *gorm.DB, string, string, string) ([]gwmodels.AgentEnvConfigVariable, error) {
		return []gwmodels.AgentEnvConfigVariable{}, nil
	}
	f.varRepo.ListByConfigForUpdateFunc = func(context.Context, *gorm.DB, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
		return []gwmodels.AgentEnvConfigVariable{{VariableKey: "url", VariableName: "CFG_URL"}}, nil
	}
	err := f.svc.updateMCPConfigEnvironmentVariableNames(context.Background(), mcpConfig(), covOU, covProject, covAgent,
		nil, platformAgentPolicy, "", []gwmodels.EnvironmentVariableConfig{{Key: "apikey", Name: "CFG_KEY"}})
	require.NoError(t, err)
	assert.Empty(t, f.varRepo.UpdateVariableNamesCalls())

	err = f.svc.updateMCPConfigEnvironmentVariableNames(context.Background(), mcpConfig(), covOU, covProject, covAgent,
		nil, platformAgentPolicy, "", []gwmodels.EnvironmentVariableConfig{{Key: "token", Name: "TOKEN"}})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// A rename without environment mappings refreshes the mappings that can be refreshed, and skips those whose
// environment or artifact is gone.
func TestUpdateMCPConfig_RenameRefreshesMappings(t *testing.T) {
	t.Run("nothing to refresh", func(t *testing.T) {
		f := mcpConfigFixture(t, nil)
		f.internalAgent()
		cfg := existingMCPConfig(f)
		cfg.EnvMCPMappings = []gwmodels.EnvAgentMCPMapping{
			{EnvironmentUUID: uuid.New(), MCPProxy: toolsProxy()},   // environment deleted
			{EnvironmentUUID: f.env("dev")},                         // no proxy
			{EnvironmentUUID: f.env("dev"), MCPProxy: toolsProxy()}, // no artifact in dev
		}
		resp, err := f.svc.updateMCPConfig(auditableCtx(t), cfg, covOU, covProject, covAgent,
			gwmodels.UpdateAgentModelConfigRequest{Name: "renamed"})
		require.NoError(t, err)
		assert.Equal(t, "renamed", resp.Name)
		assert.Empty(t, f.db.statements(), "no mapping is rewritten")
	})

	t.Run("a mapping that cannot be rewritten fails the update", func(t *testing.T) {
		f := mcpConfigFixture(t, nil)
		cfg := existingMCPConfig(f)
		cfg.EnvMCPMappings = []gwmodels.EnvAgentMCPMapping{
			{ConfigUUID: cfg.UUID, EnvironmentUUID: f.env("dev"), ArtifactUUID: uuid.New(), MCPProxy: toolsProxy(f.env("dev"))},
		}
		f.failDB(t, errStoreDown)
		_, err := f.svc.updateMCPConfig(auditableCtx(t), cfg, covOU, covProject, covAgent,
			gwmodels.UpdateAgentModelConfigRequest{Name: "renamed"})
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to update MCP mapping for environment dev")
	})
}

// An environment that is no longer deployable has its mapping torn down; a failure to do so fails the update.
func TestUpdateMCPConfig_TeardownOfUndeployableEnvironmentFails(t *testing.T) {
	proxy := toolsProxy() // serves no environment
	f := mcpConfigFixture(t, map[string]*gwmodels.MCPProxy{"tools": proxy})
	cfg := existingMCPConfig(f)
	cfg.EnvMCPMappings = []gwmodels.EnvAgentMCPMapping{
		{ConfigUUID: cfg.UUID, EnvironmentUUID: f.env("dev"), ArtifactUUID: uuid.New(), MCPProxy: proxy, MCPProxyUUID: proxy.UUID},
	}
	f.apiKeyRepo.ListByArtifactFunc = func(context.Context, string) ([]gwmodels.StoredAPIKey, error) {
		return []gwmodels.StoredAPIKey{}, nil
	}
	f.mcpProxyRepo.GetByUUIDFunc = func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return proxy, nil }
	f.mcpMapRepo.DeleteFunc = func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error { return errStoreDown }

	_, err := f.svc.updateMCPConfig(auditableCtx(t), cfg, covOU, covProject, covAgent, gwmodels.UpdateAgentModelConfigRequest{
		EnvMappings: map[string]gwmodels.EnvModelConfigRequest{"dev": {ProviderName: "tools"}},
	})
	require.ErrorIs(t, err, errStoreDown)
	require.Len(t, f.mcpMapRepo.DeleteCalls(), 1)
	assert.Equal(t, f.env("dev"), f.mcpMapRepo.DeleteCalls()[0].EnvUUID)
}

// A newly requested environment the proxy cannot be deployed in gets its variables only.
func TestUpdateMCPConfig_NewUndeployableEnvironment(t *testing.T) {
	proxy := toolsProxy()
	f := mcpConfigFixture(t, map[string]*gwmodels.MCPProxy{"tools": proxy})
	f.internalAgent()
	cfg := existingMCPConfig(f)
	f.varRepo.CreateBatchFunc = func(context.Context, *gorm.DB, []gwmodels.AgentEnvConfigVariable) error { return errStoreDown }

	_, err := f.svc.updateMCPConfig(auditableCtx(t), cfg, covOU, covProject, covAgent, gwmodels.UpdateAgentModelConfigRequest{
		EnvMappings: map[string]gwmodels.EnvModelConfigRequest{"dev": {ProviderName: "tools"}},
	})
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to create MCP environment variables for dev")
	assert.Empty(t, f.mcpMapRepo.CreateCalls())
}

func TestUpdateMCPConfig_GatewayUnreadable(t *testing.T) {
	f := mcpConfigFixture(t, nil)
	proxy := toolsProxy(f.env("dev"))
	f.mcpProxyRepo.GetByHandleFunc = func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return proxy, nil }
	f.svc.mcpProxyService.deploymentRepo = f.deployRepo
	f.deployRepo.PlacedGatewaysFunc = func(context.Context, string, uuid.UUID) ([]string, error) { return nil, errStoreDown }

	_, err := f.svc.updateMCPConfig(auditableCtx(t), existingMCPConfig(f), covOU, covProject, covAgent, gwmodels.UpdateAgentModelConfigRequest{
		EnvMappings: map[string]gwmodels.EnvModelConfigRequest{"dev": {ProviderName: "tools"}},
	})
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to resolve gateway for MCP environment dev")
}

func TestDeleteMCPConfig_Failures(t *testing.T) {
	t.Run("mappings unreadable", func(t *testing.T) {
		f := mcpConfigFixture(t, nil)
		f.mcpMapRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentMCPMapping, error) {
			return nil, errStoreDown
		}
		err := f.svc.deleteMCPConfig(auditableCtx(t), mcpConfig(), covOU, covProject, covAgent)
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to list MCP environment mappings")
	})
	t.Run("environments unreadable", func(t *testing.T) {
		f := mcpConfigFixture(t, nil)
		f.core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) { return nil, errStoreDown }
		err := f.svc.deleteMCPConfig(auditableCtx(t), mcpConfig(), covOU, covProject, covAgent)
		require.ErrorIs(t, err, errStoreDown)
	})
	t.Run("row not deleted", func(t *testing.T) {
		f := mcpConfigFixture(t, nil)
		f.configRepo.DeleteFunc = func(context.Context, *gorm.DB, uuid.UUID, string) error { return errStoreDown }
		err := f.svc.deleteMCPConfig(auditableCtx(t), mcpConfig(), covOU, covProject, covAgent)
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to delete MCP configuration")
	})
}

// Deleting an agent's MCP configuration revokes each mapping's keys, then deletes the row and the mappings' artifacts.
func TestDeleteForAgentDeletion_MCPConfiguration(t *testing.T) {
	agentUUID := uuid.New()
	arrange := func(t *testing.T) (*configFixture, *gwmodels.AgentConfiguration) {
		t.Helper()
		f := mcpConfigFixture(t, nil)
		cfg := mcpConfig()
		cfg.AgentUUID = agentUUID
		f.storedConfig(cfg)
		return f, cfg
	}

	t.Run("no mappings", func(t *testing.T) {
		f, cfg := arrange(t)
		require.NoError(t, f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true))
		require.Len(t, f.configRepo.DeleteCalls(), 1)
	})

	t.Run("artifacts not deleted", func(t *testing.T) {
		f, cfg := arrange(t)
		f.svc.mcpProxyService = nil
		artifact := uuid.New()
		f.mcpMapRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentMCPMapping, error) {
			return []gwmodels.EnvAgentMCPMapping{{EnvironmentUUID: f.env("dev"), ArtifactUUID: artifact}}, nil
		}
		f.apiKeyRepo.ListByArtifactFunc = func(context.Context, string) ([]gwmodels.StoredAPIKey, error) {
			return []gwmodels.StoredAPIKey{}, nil
		}
		err := f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true)
		require.ErrorIs(t, err, errNoQueries)
		assert.ErrorContains(t, err, "failed to delete MCP configuration for agent deletion")
		require.Len(t, f.apiKeyRepo.ListByArtifactCalls(), 1, "the mapping's keys are revoked first")
		assert.Equal(t, artifact.String(), f.apiKeyRepo.ListByArtifactCalls()[0].ArtifactUUID)
	})

	t.Run("repository not configured", func(t *testing.T) {
		f, cfg := arrange(t)
		f.svc.envMCPMappingRepo = nil
		require.ErrorContains(t, f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true),
			"MCP configuration repository is not configured")
	})

	t.Run("mappings unreadable", func(t *testing.T) {
		f, cfg := arrange(t)
		f.mcpMapRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentMCPMapping, error) {
			return nil, errStoreDown
		}
		require.ErrorIs(t, f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true), errStoreDown)
	})

	// The environments only name the keys to revoke; the agent is being deleted either way.
	t.Run("environments unreadable", func(t *testing.T) {
		f, cfg := arrange(t)
		f.core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) { return nil, errStoreDown }
		require.NoError(t, f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true))
		assert.Len(t, f.configRepo.DeleteCalls(), 1)
	})
}

// A failed cleanup is only logged: it runs after the request already failed.
func TestCleanupMCPConfig_FailureIsLogged(t *testing.T) {
	f := mcpConfigFixture(t, nil)
	f.mcpMapRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentMCPMapping, error) {
		return nil, errStoreDown
	}
	f.svc.cleanupMCPConfig(context.Background(), uuid.New(), covOU)
	assert.Empty(t, f.configRepo.DeleteCalls(), "the row is not deleted without its mappings' artifacts")
}

func TestMCPProxyArtifactVersion(t *testing.T) {
	tests := []struct {
		name  string
		proxy *gwmodels.MCPProxy
		want  string
	}{
		{"no proxy", nil, gwmodels.DefaultProxyVersion},
		{"artifact version", &gwmodels.MCPProxy{Artifact: &gwmodels.Artifact{Version: "v3"}, Version: "v2"}, "v3"},
		{"proxy version", &gwmodels.MCPProxy{Artifact: &gwmodels.Artifact{}, Version: "v2"}, "v2"},
		{"configuration version", &gwmodels.MCPProxy{Configuration: gwmodels.MCPProxyConfig{Version: "v1"}}, "v1"},
		{"no version", &gwmodels.MCPProxy{}, gwmodels.DefaultProxyVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, mcpProxyArtifactVersion(tt.proxy))
		})
	}
}

// Binding a project proxy needs the agent's project; one that cannot be read refuses the binding.
func TestRequireMCPProxyBindable_ProjectUnreadable(t *testing.T) {
	f := newConfigFixture(t)
	f.core.GetProjectFunc = func(context.Context, string, string) (*modkit.Project, error) { return nil, errStoreDown }
	proxy := toolsProxy()
	proxy.ProjectUUID = otherProjectID()
	err := f.svc.requireMCPProxyBindable(context.Background(), proxy, covOU, covProject)
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to resolve project")
}

// A server lookup that fails for another reason than not found is reported as such.
func TestRequireProxyServerExists_LookupFails(t *testing.T) {
	f := newConfigFixture(t)
	f.svc.ocClient = failingServerCore{f.core}
	server := "srv"
	proxy := toolsProxy()
	proxy.MCPServerID = &server
	err := f.svc.requireProxyServerExists(context.Background(), proxy, covOU)
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to read the MCP server")
}

// failingServerCore is a core whose MCP server reads fail.
type failingServerCore struct{ modkit.CoreAPI }

func (failingServerCore) GetMCPServerByID(context.Context, string, string) (modkit.MCPServer, error) {
	return modkit.MCPServer{}, errStoreDown
}
