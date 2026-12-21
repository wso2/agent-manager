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
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
)

func TestBuildEnvironmentVariables(t *testing.T) {
	svc := &agentConfigurationService{logger: discardLogger()}

	t.Run("a name starting with a digit is prefixed", func(t *testing.T) {
		got, err := svc.buildEnvironmentVariables("1st-model", nil)
		require.NoError(t, err)
		names := make([]string, 0, len(got))
		for _, v := range got {
			names = append(names, v.Name)
		}
		assert.ElementsMatch(t, []string{"_1ST_MODEL_URL", "_1ST_MODEL_API_KEY"}, names)
	})

	t.Run("unknown key", func(t *testing.T) {
		_, err := svc.buildEnvironmentVariables("cfg", []gwmodels.EnvironmentVariableConfig{{Key: "token", Name: "T"}})
		require.ErrorContains(t, err, `unknown environment variable key "token"`)
	})

	t.Run("duplicate key", func(t *testing.T) {
		_, err := svc.buildEnvironmentVariables("cfg", []gwmodels.EnvironmentVariableConfig{
			{Key: "url", Name: "A_URL"}, {Key: "url", Name: "B_URL"},
		})
		require.ErrorContains(t, err, `duplicate environment variable key "url"`)
	})
}

// Variable names are stored per environment but are one per configuration: the first stored name wins.
func TestVariableNames_FirstOccurrenceWins(t *testing.T) {
	svc := &agentConfigurationService{logger: discardLogger()}
	configUUID := uuid.New()
	vars := []gwmodels.AgentEnvConfigVariable{
		{VariableKey: "url", VariableName: "FIRST_URL"},
		{VariableKey: "url", VariableName: "DIVERGED_URL"},
	}

	assert.Equal(t, map[string]string{"url": "FIRST_URL"}, svc.variableNameMap(configUUID, vars))
	assert.Equal(t, []gwmodels.EnvironmentVariableConfig{{Key: "url", Name: "FIRST_URL"}},
		svc.dedupeEnvVariablesByKey(configUUID, vars))
}

func TestLoadExistingVarNames_StoreFailure(t *testing.T) {
	f := newConfigFixture(t)
	f.varRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
		return nil, errStoreDown
	}
	_, err := f.svc.loadExistingVarNames(context.Background(), uuid.New())
	require.ErrorIs(t, err, errStoreDown)
}

func TestNamingHelpers(t *testing.T) {
	long := strings.Repeat("a", 62) + "-" + strings.Repeat("b", 10)
	assert.Equal(t, strings.Repeat("a", 62), sanitizeForK8sName(long), "a cut that ends on a hyphen drops it")

	noEndpoint := &gwmodels.MCPProxy{}
	envID := uuid.NewString()
	assert.False(t, mcpProxyAPIKeySecurityEnabled(noEndpoint, envID))
	assert.Equal(t, "X-API-Key", mcpProxyAPIKeyHeaderName(noEndpoint, envID))
}

// A response lists a mapping whose environment was deleted under the environment's id.
func TestBuildConfigResponse_DeletedEnvironment(t *testing.T) {
	f := newConfigFixture(t)
	gone := uuid.New()
	cfg := llmConfig()
	cfg.EnvMappings = []gwmodels.EnvAgentModelMapping{{EnvironmentUUID: gone}}
	cfg.EnvMCPMappings = []gwmodels.EnvAgentMCPMapping{{EnvironmentUUID: gone}}

	resp, err := f.svc.buildConfigResponse(context.Background(), cfg, platformAgentPolicy)
	require.NoError(t, err)
	assert.Contains(t, resp.EnvModelConfig, gone.String())
}

func TestBuildConfigResponse_EnvironmentsUnreadable(t *testing.T) {
	f := newConfigFixture(t)
	f.core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) { return nil, errStoreDown }
	_, err := f.svc.buildConfigResponse(context.Background(), llmConfig(), platformAgentPolicy)
	require.ErrorIs(t, err, errStoreDown)
}

func TestBuildExternalAgentConfigResponse(t *testing.T) {
	t.Run("configuration not reloaded", func(t *testing.T) {
		f := newConfigFixture(t)
		f.configRepo.GetByUUIDFunc = func(context.Context, uuid.UUID, string) (*gwmodels.AgentConfiguration, error) {
			return nil, errStoreDown
		}
		_, err := f.svc.buildExternalAgentConfigResponse(context.Background(), llmConfig(), nil)
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to reload configuration")
	})

	t.Run("environments unreadable", func(t *testing.T) {
		f := newConfigFixture(t)
		cfg := llmConfig()
		f.storedConfig(cfg)
		f.core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) { return nil, errStoreDown }
		_, err := f.svc.buildExternalAgentConfigResponse(context.Background(), cfg, nil)
		require.ErrorIs(t, err, errStoreDown)
	})

	// An environment that got no credentials, here a deleted one, is answered without them.
	t.Run("environment without credentials", func(t *testing.T) {
		f := newConfigFixture(t)
		gone := uuid.New()
		cfg := llmConfig()
		cfg.EnvMappings = []gwmodels.EnvAgentModelMapping{{EnvironmentUUID: gone, LLMProxy: &gwmodels.LLMProxy{UUID: uuid.New()}}}
		cfg.EnvMCPMappings = []gwmodels.EnvAgentMCPMapping{{EnvironmentUUID: gone, MCPProxy: toolsProxy()}}
		f.storedConfig(cfg)
		f.providerRepo.GetByUUIDFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
			return nil, gorm.ErrRecordNotFound
		}
		creds := map[string]envCredentialData{f.env("dev").String(): {proxyURL: "https://gw/dev", apiKey: "k"}}

		resp, err := f.svc.buildExternalAgentConfigResponse(context.Background(), cfg, creds)
		require.NoError(t, err)
		require.Contains(t, resp.EnvModelConfig, gone.String())
		proxy := resp.EnvModelConfig[gone.String()].LLMProxy
		require.NotNil(t, proxy)
		assert.Nil(t, proxy.APIKey)
		assert.Nil(t, proxy.URL)
	})
}

func TestProcessEnvProxyUpdate_NoExistingProxy(t *testing.T) {
	f := newConfigFixture(t)
	_, err := f.svc.processEnvProxyUpdate(context.Background(), llmConfig(), f.envs[0], f.env("dev"), "dev",
		gwmodels.EnvModelConfigRequest{ProviderName: "p"}, &gwmodels.EnvAgentModelMapping{}, covOU, platformAgentPolicy)
	require.ErrorContains(t, err, "existing proxy not found for environment dev")
}

// Removing an environment deletes its variables and mapping; each failure is reported.
func TestProcessEnvRemoval(t *testing.T) {
	mapping := &gwmodels.EnvAgentModelMapping{ConfigUUID: uuid.New(), EnvironmentUUID: uuid.New()}

	t.Run("invalid environment id", func(t *testing.T) {
		f := newConfigFixture(t)
		err := f.svc.processEnvRemoval(context.Background(), mapping.ConfigUUID, "not-a-uuid", mapping, "cfg", "dev",
			covOU, covProject, covAgent, platformAgentPolicy, nil, true)
		require.ErrorContains(t, err, `invalid environment UUID "not-a-uuid"`)
	})

	t.Run("variables not deleted", func(t *testing.T) {
		f := newConfigFixture(t)
		f.varRepo.DeleteByConfigAndEnvFunc = func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error { return errStoreDown }
		err := f.svc.processEnvRemoval(context.Background(), mapping.ConfigUUID, mapping.EnvironmentUUID.String(), mapping,
			"cfg", "dev", covOU, covProject, covAgent, platformAgentPolicy, nil, true)
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to delete environment variables")
		assert.Empty(t, f.envMapRepo.DeleteCalls())
	})

	t.Run("mapping not deleted", func(t *testing.T) {
		f := newConfigFixture(t)
		f.varRepo.DeleteByConfigAndEnvFunc = func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error { return nil }
		f.envMapRepo.DeleteFunc = func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error { return errStoreDown }
		err := f.svc.processEnvRemoval(context.Background(), mapping.ConfigUUID, mapping.EnvironmentUUID.String(), mapping,
			"cfg", "dev", covOU, covProject, covAgent, platformAgentPolicy, nil, true)
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to delete environment mapping")
	})

	t.Run("a mapping without a proxy has none to retire", func(t *testing.T) {
		f := newConfigFixture(t)
		f.varRepo.DeleteByConfigAndEnvFunc = func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error { return nil }
		f.envMapRepo.DeleteFunc = func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error { return nil }
		require.NoError(t, f.svc.processEnvRemoval(context.Background(), mapping.ConfigUUID, mapping.EnvironmentUUID.String(),
			mapping, "cfg", "dev", covOU, covProject, covAgent, platformAgentPolicy, nil, true))
		assert.Empty(t, f.proxyRepo.RecordRetirementCalls())
	})
}

func TestProviderEnvironments_Failures(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(f *configFixture)
		wantMsg string
	}{
		{
			name: "agent unreadable",
			arrange: func(f *configFixture) {
				f.core.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) { return nil, errStoreDown }
			},
			wantMsg: "failed to validate agent",
		},
		{
			name: "provider unreadable",
			arrange: func(f *configFixture) {
				f.providerRepo.GetByHandleFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
					return nil, errStoreDown
				}
			},
			wantMsg: "failed to get provider",
		},
		{
			name: "placements unreadable",
			arrange: func(f *configFixture) {
				f.deployRepo.PlacedGatewaysFunc = func(context.Context, string, uuid.UUID) ([]string, error) { return nil, errStoreDown }
			},
			wantMsg: "failed to list deployed gateways for provider",
		},
		{
			name: "environments unreadable",
			arrange: func(f *configFixture) {
				f.core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) { return nil, errStoreDown }
			},
			wantMsg: "failed to list environments",
		},
		{
			name: "gateway unreadable",
			arrange: func(f *configFixture) {
				f.gatewayRepo.EnvironmentMappingExistsFunc = func(string, string) (bool, error) { return false, errStoreDown }
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newConfigFixture(t)
			f.managedGateway()
			f.providerRepo.GetByHandleFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
				return &gwmodels.LLMProvider{UUID: uuid.New(), InCatalog: true}, nil
			}
			tt.arrange(f)
			_, err := f.svc.ProviderEnvironments(context.Background(), covOU, covProject, covAgent, "p")
			require.ErrorIs(t, err, errStoreDown)
			if tt.wantMsg != "" {
				assert.ErrorContains(t, err, tt.wantMsg)
			}
		})
	}

	t.Run("invalid environment id", func(t *testing.T) {
		f := newConfigFixture(t)
		f.managedGateway()
		f.providerRepo.GetByHandleFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: uuid.New(), InCatalog: true}, nil
		}
		f.envs = []*modkit.Environment{{ID: "not-a-uuid", Name: "dev"}}
		_, err := f.svc.ProviderEnvironments(context.Background(), covOU, covProject, covAgent, "p")
		require.ErrorContains(t, err, `invalid environment id "dev"`)
	})
}

// requireProviderPlacements checks only the environments that exist, and reports what it cannot read.
func TestRequireProviderPlacements_Failures(t *testing.T) {
	requested := map[string]gwmodels.EnvModelConfigRequest{"dev": {ProviderName: "p"}, "gone": {ProviderName: "p"}}

	t.Run("provider unreadable", func(t *testing.T) {
		f := newConfigFixture(t)
		f.providerRepo.GetByHandleFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
			return nil, errStoreDown
		}
		envMap := map[string]*modkit.Environment{"dev": f.envs[0]}
		err := f.svc.requireProviderPlacements(context.Background(), covOU, requested, envMap, nil, platformAgentPolicy)
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to get provider")
	})

	t.Run("invalid environment id", func(t *testing.T) {
		f := newConfigFixture(t)
		envMap := map[string]*modkit.Environment{"dev": {ID: "not-a-uuid", Name: "dev"}}
		err := f.svc.requireProviderPlacements(context.Background(), covOU, requested, envMap, nil, platformAgentPolicy)
		require.ErrorContains(t, err, `invalid environment id "dev"`)
	})
}

func TestLLMProxyGateway_PlacementsUnreadable(t *testing.T) {
	f := newConfigFixture(t)
	f.proxyRepo.GetByIDCtxFunc = func(context.Context, string, string) (*gwmodels.LLMProxy, error) {
		return &gwmodels.LLMProxy{UUID: uuid.New()}, nil
	}
	f.proxyRepo.GetByIDFunc = func(string, string) (*gwmodels.LLMProxy, error) {
		return &gwmodels.LLMProxy{UUID: uuid.New()}, nil
	}
	f.deployRepo.PlacedGatewaysFunc = func(context.Context, string, uuid.UUID) ([]string, error) { return nil, errStoreDown }
	_, err := f.svc.llmProxyGateway(context.Background(), externalAgentPolicy, "cfg-proxy", covOU, f.env("dev"))
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to list the gateways proxy cfg-proxy is placed on")
}

// An MCP proxy endpoint bound to the environment without a shared artifact cannot back a binding there.
func TestResolveDeployableMCPGateway_MissingSharedArtifact(t *testing.T) {
	f := newConfigFixture(t)
	envUUID := f.env("dev")
	proxy := &gwmodels.MCPProxy{UUID: uuid.New(), Endpoints: []gwmodels.MCPProxyEndpoint{{
		Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: envUUID}},
	}}}
	_, err := f.svc.resolveDeployableMCPGateway(context.Background(), proxy, covOU, envUUID)
	require.ErrorIs(t, err, errMCPEnvNotDeployable)
	assert.Empty(t, f.gatewayRepo.ListWithFiltersCalls(), "no gateway is looked up")
}
