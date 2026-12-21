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
)

// configKeyOps runs each of the per-configuration API key operations; each returns only its error.
var configKeyOps = map[string]func(s *agentConfigurationService, ctx context.Context, configUUID uuid.UUID) error{
	"list MCP": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		_, err := s.ListMCPConfigAPIKeys(ctx, covOU, covProject, covAgent, id, "dev")
		return err
	},
	"create MCP": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		_, err := s.CreateMCPConfigAPIKey(ctx, covOU, covProject, covAgent, id, "dev", &gwmodels.CreateAPIKeyRequest{Name: "k"})
		return err
	},
	"rotate MCP": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		_, err := s.RotateMCPConfigAPIKey(ctx, covOU, covProject, covAgent, id, "dev", "k", &gwmodels.RotateAPIKeyRequest{})
		return err
	},
	"revoke MCP": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		return s.RevokeMCPConfigAPIKey(ctx, covOU, covProject, covAgent, id, "dev", "k")
	},
	"list LLM": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		_, err := s.ListLLMConfigAPIKeys(ctx, covOU, covProject, covAgent, id, "dev")
		return err
	},
	"create LLM": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		_, err := s.CreateLLMConfigAPIKey(ctx, covOU, covProject, covAgent, id, "dev", &gwmodels.CreateAPIKeyRequest{Name: "k"})
		return err
	},
	"rotate LLM": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		_, err := s.RotateLLMConfigAPIKey(ctx, covOU, covProject, covAgent, id, "dev", "k", &gwmodels.RotateAPIKeyRequest{})
		return err
	},
	"revoke LLM": func(s *agentConfigurationService, ctx context.Context, id uuid.UUID) error {
		return s.RevokeLLMConfigAPIKey(ctx, covOU, covProject, covAgent, id, "dev", "k")
	},
}

// Without the key services wired, every key operation refuses before it reads anything.
func TestConfigAPIKeys_RefuseWithoutKeyService(t *testing.T) {
	for name, op := range configKeyOps {
		t.Run(name, func(t *testing.T) {
			f := newConfigFixture(t)
			f.svc.apiKeyBroadcaster = nil
			f.svc.llmProxyAPIKeyService = nil
			err := op(f.svc, auditableCtx(t), uuid.New())
			require.ErrorContains(t, err, "API key service is not configured")
			assert.Empty(t, f.configRepo.GetByUUIDCalls())
		})
	}
}

// User-driven key changes are for external agents only; listing is not gated.
func TestConfigAPIKeys_RefuseHostedAgents(t *testing.T) {
	for name, op := range configKeyOps {
		if name == "list MCP" || name == "list LLM" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			f := newConfigFixture(t)
			f.internalAgent()
			err := op(f.svc, auditableCtx(t), uuid.New())
			require.ErrorIs(t, err, gwerr.ErrAgentConfigNotExternal)
			assert.Empty(t, f.configRepo.GetByUUIDCalls())
		})
	}
}

func TestEnsureExternalAgentForAPIKey(t *testing.T) {
	t.Run("a missing agent is reported as a missing configuration", func(t *testing.T) {
		f := newConfigFixture(t)
		f.core.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
			return nil, modkit.ErrNotFound
		}
		err := f.svc.ensureExternalAgentForAPIKey(context.Background(), covOU, covProject, covAgent)
		require.ErrorIs(t, err, gwerr.ErrAgentConfigNotFound)
	})

	t.Run("an agent that cannot be read fails closed", func(t *testing.T) {
		f := newConfigFixture(t)
		f.core.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
			return nil, errStoreDown
		}
		err := f.svc.ensureExternalAgentForAPIKey(context.Background(), covOU, covProject, covAgent)
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "failed to determine agent type")
	})
}

// The configuration a key operation names must be the agent's, in an environment that exists.
func TestResolveConfigAndEnvUUID_Refusals(t *testing.T) {
	cfg := mcpConfig()
	tests := []struct {
		name    string
		arrange func(f *configFixture)
		wantIs  error
		wantMsg string
	}{
		{
			name: "configuration not found",
			arrange: func(f *configFixture) {
				f.configRepo.GetByUUIDFunc = func(context.Context, uuid.UUID, string) (*gwmodels.AgentConfiguration, error) {
					return nil, gorm.ErrRecordNotFound
				}
			},
			wantIs: gwerr.ErrAgentConfigNotFound,
		},
		{
			name: "configuration unreadable",
			arrange: func(f *configFixture) {
				f.configRepo.GetByUUIDFunc = func(context.Context, uuid.UUID, string) (*gwmodels.AgentConfiguration, error) {
					return nil, errStoreDown
				}
			},
			wantIs: errStoreDown, wantMsg: "failed to get agent configuration",
		},
		{
			name: "another agent's configuration",
			arrange: func(f *configFixture) {
				other := *cfg
				other.AgentID = "someone-else"
				f.storedConfig(&other)
			},
			wantIs: gwerr.ErrAgentConfigNotFound,
		},
		{
			name: "environments unreadable",
			arrange: func(f *configFixture) {
				f.storedConfig(cfg)
				f.core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) {
					return nil, errStoreDown
				}
			},
			wantIs: errStoreDown, wantMsg: "failed to list environments",
		},
		{
			name: "unknown environment",
			arrange: func(f *configFixture) {
				f.storedConfig(cfg)
				f.envs = []*modkit.Environment{{ID: uuid.NewString(), Name: "prod"}}
			},
			wantIs: gwerr.ErrAgentConfigNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newConfigFixture(t)
			tt.arrange(f)
			_, _, err := f.svc.resolveConfigAndEnvUUID(context.Background(), covOU, covProject, covAgent, cfg.UUID, "dev")
			require.ErrorIs(t, err, tt.wantIs)
			if tt.wantMsg != "" {
				assert.ErrorContains(t, err, tt.wantMsg)
			}
		})
	}
}

// A configuration with no mapping in the environment has no key there.
func TestConfigAPIKeys_NoMappingInEnvironment(t *testing.T) {
	for name, op := range configKeyOps {
		t.Run(name, func(t *testing.T) {
			f := newConfigFixture(t)
			cfg := mcpConfig()
			f.storedConfig(cfg)
			err := op(f.svc, auditableCtx(t), cfg.UUID)
			require.ErrorIs(t, err, gwerr.ErrAgentConfigNotFound)
		})
	}
}

func TestListMCPConfigAPIKeys_StoreFailure(t *testing.T) {
	f := newConfigFixture(t)
	cfg := mcpConfig()
	artifact := uuid.New()
	cfg.EnvMCPMappings = []gwmodels.EnvAgentMCPMapping{{EnvironmentUUID: f.env("dev"), ArtifactUUID: artifact}}
	f.storedConfig(cfg)
	f.apiKeyRepo.ListByArtifactFunc = func(context.Context, string) ([]gwmodels.StoredAPIKey, error) {
		return nil, errStoreDown
	}

	_, err := f.svc.ListMCPConfigAPIKeys(context.Background(), covOU, covProject, covAgent, cfg.UUID, "dev")
	require.ErrorIs(t, err, errStoreDown)
	assert.ErrorContains(t, err, "failed to list API keys")
	require.Len(t, f.apiKeyRepo.ListByArtifactCalls(), 1)
	assert.Equal(t, artifact.String(), f.apiKeyRepo.ListByArtifactCalls()[0].ArtifactUUID)
}

// A mapping whose proxy has no artifact in the environment cannot have a key minted against it.
func TestCreateMCPConfigAPIKey_NoSharedArtifact(t *testing.T) {
	f := newConfigFixture(t)
	cfg := mcpConfig()
	proxyUUID := uuid.New()
	cfg.EnvMCPMappings = []gwmodels.EnvAgentMCPMapping{{EnvironmentUUID: f.env("dev"), MCPProxyUUID: proxyUUID}}
	f.storedConfig(cfg)
	f.mcpProxyRepo.GetByUUIDFunc = func(context.Context, string, string) (*gwmodels.MCPProxy, error) {
		return nil, errStoreDown
	}

	_, err := f.svc.CreateMCPConfigAPIKey(auditableCtx(t), covOU, covProject, covAgent, cfg.UUID, "dev", &gwmodels.CreateAPIKeyRequest{})
	require.ErrorContains(t, err, "MCP proxy shared artifact not found for environment dev")
	require.Len(t, f.mcpProxyRepo.GetByUUIDCalls(), 1)
	assert.Equal(t, proxyUUID.String(), f.mcpProxyRepo.GetByUUIDCalls()[0].ProxyUUID)
	assert.Empty(t, f.apiKeyRepo.UpsertCalls(), "no key is minted")
}

func TestMCPMappingAPIKeyHelpers_WithoutKeyStore(t *testing.T) {
	ctx := context.Background()
	apiID, storage := uuid.New(), uuid.New()

	t.Run("no broadcaster", func(t *testing.T) {
		f := newConfigFixture(t)
		f.svc.apiKeyBroadcaster = nil
		_, err := f.svc.createMCPMappingAPIKey(ctx, covOU, apiID, storage, "k")
		require.ErrorContains(t, err, "API key service is not configured")
		require.ErrorContains(t, f.svc.revokeMCPMappingAPIKey(ctx, covOU, apiID, storage, "k"), "API key service is not configured")
		exists, err := f.svc.mcpMappingAPIKeyExists(storage, "k")
		require.NoError(t, err)
		assert.False(t, exists)
		require.NoError(t, f.svc.revokeAllMCPMappingAPIKeys(ctx, covOU, apiID, storage))
	})

	t.Run("no shared artifact", func(t *testing.T) {
		f := newConfigFixture(t)
		_, err := f.svc.createMCPMappingAPIKey(ctx, covOU, uuid.Nil, storage, "k")
		require.ErrorContains(t, err, "MCP proxy shared artifact not found")
		assert.Empty(t, f.gatewayRepo.GetByOrganizationIDCalls())
	})

	t.Run("revoking without a shared artifact only removes the stored key", func(t *testing.T) {
		f := newConfigFixture(t)
		f.apiKeyRepo.DeleteFunc = func(string, string) error { return nil }
		require.NoError(t, f.svc.revokeMCPMappingAPIKey(ctx, covOU, uuid.Nil, storage, "k"))
		require.Len(t, f.apiKeyRepo.DeleteCalls(), 1)
		assert.Equal(t, storage.String(), f.apiKeyRepo.DeleteCalls()[0].ArtifactUUID)
		assert.Empty(t, f.gatewayRepo.GetByOrganizationIDCalls(), "nothing is broadcast")

		f.svc.apiKeyBroadcaster.apiKeyRepo = nil
		require.NoError(t, f.svc.revokeMCPMappingAPIKey(ctx, covOU, uuid.Nil, storage, "k"))
	})

	t.Run("a key lookup failure is reported", func(t *testing.T) {
		f := newConfigFixture(t)
		f.apiKeyRepo.GetByArtifactAndNameFunc = func(string, string) (*gwmodels.StoredAPIKey, error) {
			return nil, errStoreDown
		}
		exists, err := f.svc.mcpMappingAPIKeyExists(storage, "k")
		require.ErrorIs(t, err, errStoreDown)
		assert.False(t, exists)
	})
}

// Stale keys are revoked one by one; each failure is reported and the rest still revoked.
func TestRevokeStaleMCPMappingAPIKeys(t *testing.T) {
	ctx := context.Background()
	apiID, storage := uuid.New(), uuid.New()

	t.Run("listing fails", func(t *testing.T) {
		f := newConfigFixture(t)
		f.apiKeyRepo.ListByArtifactFunc = func(context.Context, string) ([]gwmodels.StoredAPIKey, error) {
			return nil, errStoreDown
		}
		require.ErrorIs(t, f.svc.revokeStaleMCPMappingAPIKeys(ctx, covOU, apiID, storage, "keep"), errStoreDown)
	})

	t.Run("every other key is attempted", func(t *testing.T) {
		f := newConfigFixture(t)
		f.apiKeyRepo.ListByArtifactFunc = func(context.Context, string) ([]gwmodels.StoredAPIKey, error) {
			return []gwmodels.StoredAPIKey{{Name: "keep"}, {Name: "old-1"}, {Name: "old-2"}}, nil
		}
		f.gatewayRepo.GetByOrganizationIDFunc = func(context.Context, string) ([]*gwmodels.Gateway, error) {
			return nil, errStoreDown
		}
		err := f.svc.revokeStaleMCPMappingAPIKeys(ctx, covOU, apiID, storage, "keep")
		require.ErrorIs(t, err, errStoreDown)
		assert.ErrorContains(t, err, "key old-1")
		assert.ErrorContains(t, err, "key old-2")
		assert.NotContains(t, err.Error(), "key keep")
		assert.Len(t, f.gatewayRepo.GetByOrganizationIDCalls(), 2)
	})
}

// A mapping whose proxy is not preloaded and cannot be loaded has no shared artifact.
func TestResolveMCPMappingAPIID_ProxyUnavailable(t *testing.T) {
	f := newConfigFixture(t)
	f.mcpProxyRepo.GetByUUIDFunc = func(context.Context, string, string) (*gwmodels.MCPProxy, error) {
		return nil, errStoreDown
	}
	got := f.svc.resolveMCPMappingAPIID(context.Background(), &gwmodels.EnvAgentMCPMapping{
		EnvironmentUUID: uuid.New(), MCPProxyUUID: uuid.New(),
	}, covOU)
	assert.Equal(t, uuid.Nil, got)
}
