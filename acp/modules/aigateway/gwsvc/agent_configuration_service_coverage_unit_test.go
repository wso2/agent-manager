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

// configLookupOps runs each service entry point that starts by loading the configuration and checking it is the
// agent's; each returns only its error.
var configLookupOps = map[string]func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error{
	"Get": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		_, err := s.Get(ctx, id, covOU, covProject, covAgent)
		return err
	},
	"GetMCP": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		_, err := s.GetMCP(ctx, id, covOU, covProject, covAgent)
		return err
	},
	"Update": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		_, err := s.Update(ctx, id, covOU, covProject, covAgent, gwmodels.UpdateAgentModelConfigRequest{})
		return err
	},
	"UpdateMCP": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		_, err := s.UpdateMCP(ctx, id, covOU, covProject, covAgent, gwmodels.UpdateAgentModelConfigRequest{})
		return err
	},
	"Delete": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		return s.Delete(ctx, id, covOU, covProject, covAgent)
	},
	"DeleteMCP": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		return s.DeleteMCP(ctx, id, covOU, covProject, covAgent)
	},
}

// A configuration that is missing, unreadable or another agent's is refused before anything else is read.
func TestConfigLookup_Refusals(t *testing.T) {
	for name, op := range configLookupOps {
		t.Run(name+"/not found", func(t *testing.T) {
			f := newConfigFixture(t)
			f.configRepo.GetByUUIDFunc = func(context.Context, uuid.UUID, string) (*gwmodels.AgentConfiguration, error) {
				return nil, gorm.ErrRecordNotFound
			}
			require.ErrorIs(t, op(f.svc, auditableCtx(t), uuid.New()), gwerr.ErrAgentConfigNotFound)
		})
		t.Run(name+"/unreadable", func(t *testing.T) {
			f := newConfigFixture(t)
			f.configRepo.GetByUUIDFunc = func(context.Context, uuid.UUID, string) (*gwmodels.AgentConfiguration, error) {
				return nil, errStoreDown
			}
			err := op(f.svc, auditableCtx(t), uuid.New())
			require.ErrorIs(t, err, errStoreDown)
			assert.NotErrorIs(t, err, gwerr.ErrAgentConfigNotFound)
		})
		t.Run(name+"/another agent's", func(t *testing.T) {
			f := newConfigFixture(t)
			cfg := mcpConfig()
			cfg.AgentID = "someone-else"
			f.storedConfig(cfg)
			f.core.GetAgentFunc = nil // panics if reached
			require.ErrorIs(t, op(f.svc, auditableCtx(t), cfg.UUID), gwerr.ErrAgentConfigNotFound)
		})
	}
}

// The MCP entry points do not serve an LLM configuration.
func TestMCPEntryPoints_RefuseLLMConfiguration(t *testing.T) {
	for _, name := range []string{"GetMCP", "UpdateMCP", "DeleteMCP"} {
		t.Run(name, func(t *testing.T) {
			f := newConfigFixture(t)
			cfg := llmConfig()
			f.storedConfig(cfg)
			require.ErrorIs(t, configLookupOps[name](f.svc, auditableCtx(t), cfg.UUID), gwerr.ErrAgentConfigNotFound)
		})
	}
}

// An update made from a stale read is refused before the agent is even looked up.
func TestUpdate_RefusesStaleRevision(t *testing.T) {
	for _, name := range []string{"Update", "UpdateMCP"} {
		t.Run(name, func(t *testing.T) {
			f := newConfigFixture(t)
			cfg := mcpConfig()
			f.storedConfig(cfg)
			f.core.GetAgentFunc = nil // panics if reached
			ctx := ExpectAgentConfigRevision(auditableCtx(t), "stale")
			require.ErrorIs(t, configLookupOps[name](f.svc, ctx, cfg.UUID), ErrAgentConfigChanged)
		})
	}
}

// An update needs the agent: one that cannot be read fails the update, and a hosted agent's configuration cannot
// be changed here.
func TestUpdate_AgentChecks(t *testing.T) {
	for _, name := range []string{"Update", "UpdateMCP"} {
		t.Run(name+"/agent unreadable", func(t *testing.T) {
			f := newConfigFixture(t)
			cfg := mcpConfig()
			f.storedConfig(cfg)
			f.core.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
				return nil, errStoreDown
			}
			err := configLookupOps[name](f.svc, auditableCtx(t), cfg.UUID)
			require.ErrorIs(t, err, errStoreDown)
			assert.ErrorContains(t, err, "failed to validate agent")
		})
		t.Run(name+"/hosted agent", func(t *testing.T) {
			f := newConfigFixture(t)
			cfg := mcpConfig()
			f.storedConfig(cfg)
			f.internalAgent()
			require.ErrorIs(t, configLookupOps[name](f.svc, auditableCtx(t), cfg.UUID), httpx.ErrNotImplemented)
		})
	}
}

// Reading a configuration whose agent cannot be read answers it as a platform-hosted agent's: no proxy URL.
func TestGet_AgentUnreadableAssumesHosted(t *testing.T) {
	for _, name := range []string{"Get", "GetMCP"} {
		t.Run(name, func(t *testing.T) {
			f := newConfigFixture(t)
			cfg := mcpConfig()
			cfg.EnvMappings = []gwmodels.EnvAgentModelMapping{{EnvironmentUUID: f.env("dev")}}
			f.storedConfig(cfg)
			f.core.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
				return nil, errStoreDown
			}
			var resp *gwmodels.AgentModelConfigResponse
			var err error
			if name == "Get" {
				resp, err = f.svc.Get(context.Background(), cfg.UUID, covOU, covProject, covAgent)
			} else {
				resp, err = f.svc.GetMCP(context.Background(), cfg.UUID, covOU, covProject, covAgent)
			}
			require.NoError(t, err)
			assert.Equal(t, cfg.UUID.String(), resp.UUID)
			require.Contains(t, resp.EnvModelConfig, "dev")
			assert.Nil(t, resp.EnvModelConfig["dev"].LLMProxy)
		})
	}
}

// Update and Delete hand an MCP configuration to the MCP flows.
func TestUpdateAndDelete_RouteMCPConfiguration(t *testing.T) {
	t.Run("update", func(t *testing.T) {
		f := newConfigFixture(t)
		cfg := mcpConfig()
		f.storedConfig(cfg)
		f.svc.mcpProxyService = nil
		_, err := f.svc.Update(auditableCtx(t), cfg.UUID, covOU, covProject, covAgent, gwmodels.UpdateAgentModelConfigRequest{})
		require.ErrorContains(t, err, "MCP configuration service is not fully configured")
	})
	t.Run("delete", func(t *testing.T) {
		f := newConfigFixture(t)
		cfg := mcpConfig()
		f.storedConfig(cfg)
		f.svc.envMCPMappingRepo = nil
		require.ErrorContains(t, f.svc.Delete(auditableCtx(t), cfg.UUID, covOU, covProject, covAgent),
			"MCP configuration repository is not configured")
	})
}

// llmUpdateFixture is a fixture whose LLM configuration is mapped in dev to a proxy of provider p, which the
// provider repository answers by handle "p".
func llmUpdateFixture(t *testing.T) (*configFixture, *gwmodels.AgentConfiguration) {
	t.Helper()
	f := newConfigFixture(t)
	provider := &gwmodels.LLMProvider{UUID: uuid.New(), InCatalog: true}
	f.providerRepo.GetByHandleFunc = func(_ context.Context, handle, _ string) (*gwmodels.LLMProvider, error) {
		if handle == "p" {
			return provider, nil
		}
		return nil, gorm.ErrRecordNotFound
	}
	cfg := llmConfig()
	cfg.EnvMappings = []gwmodels.EnvAgentModelMapping{{
		ConfigUUID: cfg.UUID, EnvironmentUUID: f.env("dev"),
		LLMProxy: &gwmodels.LLMProxy{
			UUID: uuid.New(), Handle: "cfg-proxy",
			Configuration: gwmodels.LLMProxyConfig{Provider: provider.UUID.String()},
		},
	}}
	f.storedConfig(cfg)
	return f, cfg
}

// The providers an update names are checked before anything is changed.
func TestUpdate_ProviderValidation(t *testing.T) {
	badTimeout := "soon"
	tests := []struct {
		name    string
		mapping gwmodels.EnvModelConfigRequest
		arrange func(f *configFixture)
		wantIs  error
		wantMsg string
	}{
		{
			name:    "invalid resilience",
			mapping: gwmodels.EnvModelConfigRequest{ProviderName: "p", Configuration: gwmodels.EnvProviderConfiguration{Resilience: &gwmodels.Resilience{Timeout: &badTimeout}}},
			wantIs:  httpx.ErrInvalidInput,
		},
		{
			name:    "provider unreadable",
			mapping: gwmodels.EnvModelConfigRequest{ProviderName: "p"},
			arrange: func(f *configFixture) {
				f.providerRepo.GetByHandleFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
					return nil, errStoreDown
				}
			},
			wantIs: errStoreDown, wantMsg: "failed to validate provider for environment dev",
		},
		{
			name:    "provider not in the catalog",
			mapping: gwmodels.EnvModelConfigRequest{ProviderName: "p"},
			arrange: func(f *configFixture) {
				f.providerRepo.GetByHandleFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
					return &gwmodels.LLMProvider{UUID: uuid.New()}, nil
				}
			},
			wantIs: httpx.ErrInvalidInput, wantMsg: "must be in catalog",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, cfg := llmUpdateFixture(t)
			if tt.arrange != nil {
				tt.arrange(f)
			}
			_, err := f.svc.Update(auditableCtx(t), cfg.UUID, covOU, covProject, covAgent, gwmodels.UpdateAgentModelConfigRequest{
				EnvMappings: map[string]gwmodels.EnvModelConfigRequest{"dev": tt.mapping},
			})
			require.ErrorIs(t, err, tt.wantIs)
			if tt.wantMsg != "" {
				assert.ErrorContains(t, err, tt.wantMsg)
			}
			assert.Empty(t, f.configRepo.UpdateCalls(), "nothing is written")
		})
	}
}

// An update without environment mappings only renames, and answers the configuration as stored; a mapping whose
// environment was deleted is keyed by its id.
func TestUpdate_RenameOnly(t *testing.T) {
	f, cfg := llmUpdateFixture(t)
	gone := uuid.New()
	cfg.EnvMappings = append(cfg.EnvMappings, gwmodels.EnvAgentModelMapping{ConfigUUID: cfg.UUID, EnvironmentUUID: gone})
	f.configRepo.UpdateFunc = func(context.Context, *gorm.DB, *gwmodels.AgentConfiguration) error { return nil }
	f.providerRepo.GetByUUIDFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
		return nil, gorm.ErrRecordNotFound
	}
	f.deployRepo.PlacedGatewaysFunc = func(context.Context, string, uuid.UUID) ([]string, error) { return nil, nil }
	f.proxyRepo.GetByIDCtxFunc = func(context.Context, string, string) (*gwmodels.LLMProxy, error) {
		return nil, gorm.ErrRecordNotFound
	}
	f.proxyRepo.GetByIDFunc = func(string, string) (*gwmodels.LLMProxy, error) { return nil, gorm.ErrRecordNotFound }

	resp, err := f.svc.Update(auditableCtx(t), cfg.UUID, covOU, covProject, covAgent,
		gwmodels.UpdateAgentModelConfigRequest{Name: "renamed"})
	require.NoError(t, err)
	assert.Equal(t, "renamed", resp.Name)
	require.Len(t, f.configRepo.UpdateCalls(), 1)
	assert.Contains(t, resp.EnvModelConfig, gone.String())
}

func TestUpdate_NameWriteFails(t *testing.T) {
	f, cfg := llmUpdateFixture(t)
	f.configRepo.UpdateFunc = func(context.Context, *gorm.DB, *gwmodels.AgentConfiguration) error { return errStoreDown }
	_, err := f.svc.Update(auditableCtx(t), cfg.UUID, covOU, covProject, covAgent,
		gwmodels.UpdateAgentModelConfigRequest{Description: "new"})
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to update configuration")
}

// Renaming variables merges the request over the names stored; a key not stored yet is added.
func TestUpdateNameAndVariables_Renames(t *testing.T) {
	t.Run("stored names unreadable", func(t *testing.T) {
		f := newConfigFixture(t)
		f.varRepo.ListByConfigForUpdateFunc = func(context.Context, *gorm.DB, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
			return nil, errStoreDown
		}
		err := f.svc.updateNameAndVariables(context.Background(), llmConfig(), gwmodels.UpdateAgentModelConfigRequest{
			EnvironmentVariables: []gwmodels.EnvironmentVariableConfig{{Key: "url", Name: "MY_URL"}},
		})
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to load existing variable names")
	})

	t.Run("an MCP configuration adds a key not stored yet", func(t *testing.T) {
		f := newConfigFixture(t)
		cfg := mcpConfig()
		f.varRepo.ListByConfigForUpdateFunc = func(context.Context, *gorm.DB, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
			return []gwmodels.AgentEnvConfigVariable{{VariableKey: "url", VariableName: "CFG_URL"}}, nil
		}
		var renamed map[string]string
		f.varRepo.UpdateVariableNamesFunc = func(_ context.Context, _ *gorm.DB, _ uuid.UUID, names map[string]string) error {
			renamed = names
			return nil
		}
		err := f.svc.updateNameAndVariables(context.Background(), cfg, gwmodels.UpdateAgentModelConfigRequest{
			EnvironmentVariables: []gwmodels.EnvironmentVariableConfig{{Key: "apikey", Name: "MY_KEY"}},
		})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"apikey": "MY_KEY"}, renamed)
	})
}

// requestForDev is an update that maps dev to provider p, as it already is.
func requestForDev() gwmodels.UpdateAgentModelConfigRequest {
	return gwmodels.UpdateAgentModelConfigRequest{
		EnvMappings: map[string]gwmodels.EnvModelConfigRequest{"dev": {ProviderName: "p"}},
	}
}

func TestUpdate_StoredVariableNamesUnreadable(t *testing.T) {
	f, cfg := llmUpdateFixture(t)
	f.varRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
		return nil, errStoreDown
	}
	_, err := f.svc.Update(auditableCtx(t), cfg.UUID, covOU, covProject, covAgent, requestForDev())
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to load existing variable names")
}

// A cancelled update stops before changing any environment.
func TestUpdate_Cancelled(t *testing.T) {
	f, cfg := llmUpdateFixture(t)
	f.varRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(auditableCtx(t))
	cancel()
	_, err := f.svc.Update(ctx, cfg.UUID, covOU, covProject, covAgent, requestForDev())
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "operation cancelled")
}

func TestUpdate_UnknownEnvironment(t *testing.T) {
	f, cfg := llmUpdateFixture(t)
	f.varRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
		return nil, nil
	}
	_, err := f.svc.Update(auditableCtx(t), cfg.UUID, covOU, covProject, covAgent, gwmodels.UpdateAgentModelConfigRequest{
		EnvMappings: map[string]gwmodels.EnvModelConfigRequest{"staging": {ProviderName: "p"}},
	})
	require.ErrorIs(t, err, gwerr.ErrEnvironmentNotFound)
}

// Updating an environment whose proxy keeps its provider fails when the proxy's gateway cannot be read, and the
// rollback has nothing of its own to undo.
func TestUpdate_SameProviderGatewayUnreadable(t *testing.T) {
	f, cfg := llmUpdateFixture(t)
	f.varRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.AgentEnvConfigVariable, error) {
		return nil, nil
	}
	f.proxyRepo.GetByIDFunc = func(string, string) (*gwmodels.LLMProxy, error) { return nil, errStoreDown }
	_, err := f.svc.Update(auditableCtx(t), cfg.UUID, covOU, covProject, covAgent, requestForDev())
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to resolve gateway for environment dev")
	assert.Empty(t, f.proxyRepo.GetByIDCtxCalls(), "no proxy is deleted")
}

func TestDeleteForAgentDeletion_Refusals(t *testing.T) {
	agentUUID := uuid.New()
	t.Run("not found", func(t *testing.T) {
		f := newConfigFixture(t)
		f.configRepo.GetByUUIDFunc = func(context.Context, uuid.UUID, string) (*gwmodels.AgentConfiguration, error) {
			return nil, gorm.ErrRecordNotFound
		}
		require.ErrorIs(t, f.svc.DeleteForAgentDeletion(auditableCtx(t), uuid.New(), covOU, agentUUID, true), gwerr.ErrAgentConfigNotFound)
	})
	t.Run("unreadable", func(t *testing.T) {
		f := newConfigFixture(t)
		f.configRepo.GetByUUIDFunc = func(context.Context, uuid.UUID, string) (*gwmodels.AgentConfiguration, error) {
			return nil, errStoreDown
		}
		require.ErrorIs(t, f.svc.DeleteForAgentDeletion(auditableCtx(t), uuid.New(), covOU, agentUUID, true), errStoreDown)
	})
	t.Run("another agent's", func(t *testing.T) {
		f := newConfigFixture(t)
		cfg := llmConfig()
		cfg.AgentUUID = uuid.New()
		f.storedConfig(cfg)
		require.ErrorIs(t, f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true), gwerr.ErrAgentConfigNotFound)
	})
	t.Run("mappings unreadable", func(t *testing.T) {
		f := newConfigFixture(t)
		cfg := llmConfig()
		cfg.AgentUUID = agentUUID
		f.storedConfig(cfg)
		f.envMapRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentModelMapping, error) {
			return nil, errStoreDown
		}
		err := f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true)
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to list environment mappings")
	})
	t.Run("environments unreadable", func(t *testing.T) {
		f := newConfigFixture(t)
		cfg := llmConfig()
		cfg.AgentUUID = agentUUID
		f.storedConfig(cfg)
		f.envMapRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentModelMapping, error) {
			return nil, nil
		}
		f.core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) { return nil, errStoreDown }
		err := f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true)
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to list environments")
	})
}

// Deleting an agent's LLM configuration keeps the row when a proxy's cleanup fails, so the next attempt retries
// it; mappings without a proxy or in a deleted environment are skipped.
func TestDeleteForAgentDeletion_KeepsRowWhenCleanupFails(t *testing.T) {
	f := newConfigFixture(t)
	agentUUID := uuid.New()
	cfg := llmConfig()
	cfg.AgentUUID = agentUUID
	f.storedConfig(cfg)
	proxy := &gwmodels.LLMProxy{
		UUID: uuid.New(), Handle: "cfg-proxy", ProviderUUID: uuid.New(),
		Configuration: gwmodels.LLMProxyConfig{
			UpstreamAuth: &gwmodels.UpstreamAuth{},
			AdditionalProviders: []gwmodels.LLMProxyAdditionalProvider{
				{ProviderUUID: uuid.NewString(), Handle: "extra", Auth: &gwmodels.UpstreamAuth{}},
			},
		},
	}
	f.envMapRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentModelMapping, error) {
		return []gwmodels.EnvAgentModelMapping{
			{EnvironmentUUID: f.env("dev")},                  // no proxy
			{EnvironmentUUID: uuid.New(), LLMProxy: proxy},   // environment deleted
			{EnvironmentUUID: f.env("dev"), LLMProxy: proxy}, // cleaned up
		}, nil
	}
	f.proxyRepo.GetByIDFunc = func(string, string) (*gwmodels.LLMProxy, error) { return nil, errStoreDown }
	f.providerRepo.GetByUUIDFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
		return nil, errStoreDown
	}

	err := f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true)
	require.ErrorContains(t, err, "external cleanup incomplete")
	assert.ErrorContains(t, err, "revoke proxy key cfg-key")
	assert.ErrorContains(t, err, "revoke key cfg-proxy of provider extra")
	assert.Empty(t, f.configRepo.DeleteCalls(), "the row is kept for a retry")
	assert.Empty(t, f.proxyRepo.GetByIDCtxCalls(), "the proxy is kept while one of its keys remains")
}

// With the keys revoked, every later step's failure is collected and the row is kept.
func TestDeleteForAgentDeletion_CollectsLaterStepFailures(t *testing.T) {
	f := newConfigFixture(t)
	agentUUID := uuid.New()
	cfg := llmConfig()
	cfg.AgentUUID = agentUUID
	f.storedConfig(cfg)
	proxy := &gwmodels.LLMProxy{
		UUID: uuid.New(), Handle: "cfg-proxy", ProviderUUID: uuid.New(),
		Configuration: gwmodels.LLMProxyConfig{UpstreamAuth: &gwmodels.UpstreamAuth{}},
	}
	f.envMapRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentModelMapping, error) {
		return []gwmodels.EnvAgentModelMapping{{EnvironmentUUID: f.env("dev"), LLMProxy: proxy}}, nil
	}
	f.proxyRepo.GetByIDFunc = func(string, string) (*gwmodels.LLMProxy, error) { return nil, errStoreDown }
	f.proxyRepo.GetByIDCtxFunc = func(context.Context, string, string) (*gwmodels.LLMProxy, error) {
		return nil, errStoreDown
	}
	f.providerRepo.GetByUUIDFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
		return nil, errStoreDown
	}

	err := f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true)
	require.ErrorContains(t, err, "external cleanup incomplete")
	assert.ErrorContains(t, err, "revoke provider key cfg-proxy")
	assert.ErrorContains(t, err, "undeploy proxy cfg-proxy")
	assert.ErrorContains(t, err, "delete proxy cfg-proxy")
	assert.Empty(t, f.configRepo.DeleteCalls())
}

func TestDeleteForAgentDeletion_RowDeleteFails(t *testing.T) {
	f := newConfigFixture(t)
	agentUUID := uuid.New()
	cfg := llmConfig()
	cfg.AgentUUID = agentUUID
	f.storedConfig(cfg)
	f.envMapRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]gwmodels.EnvAgentModelMapping, error) {
		return nil, nil
	}
	f.configRepo.DeleteFunc = func(context.Context, *gorm.DB, uuid.UUID, string) error { return errStoreDown }
	err := f.svc.DeleteForAgentDeletion(auditableCtx(t), cfg.UUID, covOU, agentUUID, true)
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to delete configuration from DB")
}
