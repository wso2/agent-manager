// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

// UNIT tests that the per-agent API keys Agent Manager itself creates and revokes
// for an agent's MCP config are audited, fail-closed, like LLM proxy keys.
package services

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/secretmanagersvc"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// mcpKeyAuditBroadcaster is a key broadcaster backed by mocks: one gateway, and a key
// store that accepts every write.
func mcpKeyAuditBroadcaster(storedKeys ...models.StoredAPIKey) (*apiKeyBroadcaster, *repomocks.APIKeyRepositoryMock) {
	repo := &repomocks.APIKeyRepositoryMock{}
	repo.TransactionFunc = func(_ context.Context, fn func(repositories.APIKeyRepository, *gorm.DB) error) error {
		return fn(repo, &gorm.DB{})
	}
	repo.UpsertFunc = func(*models.StoredAPIKey) error { return nil }
	repo.DeleteFunc = func(string, string) error { return nil }
	repo.ListByArtifactFunc = func(context.Context, string) ([]models.StoredAPIKey, error) { return storedKeys, nil }
	gatewayRepo := &repomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*models.Gateway, error) {
			return []*models.Gateway{{UUID: uuid.New()}}, nil
		},
	}
	return &apiKeyBroadcaster{
		gatewayRepo:    gatewayRepo,
		gatewayService: NewGatewayEventsService(&stubEventHub{}),
		apiKeyRepo:     repo,
	}, repo
}

// refusingRevokeRecorder accepts every record except the intent to revoke a key.
type refusingRevokeRecorder struct{}

func (refusingRevokeRecorder) Record(context.Context, audit.Event) {}

func (refusingRevokeRecorder) RecordSync(_ context.Context, e audit.Event) error {
	if e.Action == audit.ActionAPIKeyRevoke {
		return errors.New("audit store unavailable")
	}
	return nil
}

func (refusingRevokeRecorder) Close(context.Context) error { return nil }

func mcpKeyAuditEvents(events []audit.Event, action audit.Action) []audit.Event {
	var out []audit.Event
	for _, e := range events {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

// requireMCPKeyRecord checks a record names the key and its MCP-config owner, and
// carries none of the key's value.
func requireMCPKeyRecord(t *testing.T, e audit.Event, config *models.AgentConfiguration, envName, keyName, keyValue string) {
	t.Helper()
	assert.Equal(t, audit.ResourceAPIKey, e.ResourceType)
	assert.Equal(t, config.UUID.String(), e.ResourceID)
	assert.Equal(t, keyName, e.ResourceName)
	assert.Equal(t, config.ProjectName, e.ProjectName)
	assert.Equal(t, envName, e.Environment)
	assert.Equal(t, audit.APIKeyOwnerMCPConfig, e.Details["ownerType"])
	assert.Equal(t, config.Name, e.Details["ownerName"])
	assert.Equal(t, keyName, e.Details["keyName"])
	if keyValue != "" {
		raw, err := json.Marshal(e)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), keyValue, "the record must not carry the key value")
	}
}

// Adding an MCP config to an agent mints its per-environment key. That write must be
// recorded as api-key:create, and the revoke that undoes it when a later step fails as
// api-key:revoke.
func TestCreateMCPConfig_RecordsTheKeyItMints(t *testing.T) {
	svc, f := selfHostedMCPConfigService(t)
	// A managed gateway, and a proxy that requires an API key, so the create mints one.
	f.gatewayRepo.GetByUUIDFunc = func(string) (*models.Gateway, error) {
		return &models.Gateway{UUID: f.gatewayUUID, Vhost: "https://gw.example.com"}, nil
	}
	enabled := true
	f.mapping.MCPProxy.Endpoints[0].Configuration.Security = &models.SecurityConfig{
		Enabled: &enabled,
		APIKey:  &models.APIKeySecurity{Enabled: &enabled, Key: "x-api-key", In: "header"},
	}
	// The mapping the create makes is what its rollback finds and revokes the key of.
	var created []models.EnvAgentMCPMapping
	svc.envMCPMappingRepo = &repomocks.EnvAgentMCPMappingRepositoryMock{
		ListByConfigFunc: func(context.Context, uuid.UUID) ([]models.EnvAgentMCPMapping, error) {
			return created, nil
		},
		CreateFunc: func(_ context.Context, _ *gorm.DB, m *models.EnvAgentMCPMapping, _ *models.MCPProxyMapping, _, _, _, _ string) error {
			mapping := *m
			mapping.MCPProxy = f.mapping.MCPProxy
			created = append(created, mapping)
			return nil
		},
	}
	configUUID := uuid.New()
	configRepo, ok := svc.agentConfigRepo.(*repomocks.AgentConfigurationRepositoryMock)
	require.True(t, ok)
	configRepo.CreateFunc = func(_ context.Context, _ *gorm.DB, c *models.AgentConfiguration) error {
		c.UUID = configUUID
		return nil
	}
	// The rollback's delete is where the test stops: reaching it is what is checked, and
	// failing it keeps the artifact teardown, which needs a reconcile core, out of the test.
	configRepo.DeleteFunc = func(context.Context, *gorm.DB, uuid.UUID, string) error {
		return errors.New("stop at the delete")
	}
	broadcaster, keyRepo := mcpKeyAuditBroadcaster()
	keyRepo.ListByArtifactFunc = func(context.Context, string) ([]models.StoredAPIKey, error) {
		keys := []models.StoredAPIKey{}
		for _, call := range keyRepo.UpsertCalls() {
			keys = append(keys, *call.Key)
		}
		return keys, nil
	}
	svc.apiKeyBroadcaster = broadcaster
	// The secret store refuses the key, so the create rolls back after minting it.
	var keyValue string
	svc.secretClient = &clientmocks.SecretManagementClientMock{
		CreateSecretFunc: func(_ context.Context, _ secretmanagersvc.SecretLocation, data map[string]string) (string, error) {
			keyValue = data[secretmanagersvc.SecretKeyAPIKey]
			return "", errors.New("secret store unavailable")
		},
	}
	req := models.CreateAgentModelConfigRequest{
		Name: "cfg1", Type: "mcp",
		EnvMappings: map[string]models.EnvModelConfigRequest{"dev": {ProviderName: "proxy1"}},
	}

	t.Run("records create and the rollback revoke", func(t *testing.T) {
		created = nil
		ctx, sink, flush := capturingAuditCtx(t)
		_, err := svc.createMCPConfig(ctx, f.ouID, "proj1", "agent1", req, "user", platformAgentPolicy)
		require.ErrorContains(t, err, "failed to store MCP API key")
		flush()
		require.NotEmpty(t, keyValue, "the key must have been minted")

		creates := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyCreate)
		require.Len(t, creates, 2, "an intent record and its outcome")
		assert.Equal(t, audit.OutcomeUnknown, creates[0].Outcome)
		assert.Equal(t, audit.OutcomeSuccess, creates[1].Outcome)
		revokes := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke)
		require.Len(t, revokes, 2, "the rollback revoke is recorded too")
		assert.Equal(t, audit.OutcomeSuccess, revokes[1].Outcome)

		config := &models.AgentConfiguration{UUID: configUUID, Name: "cfg1", ProjectName: "proj1", AgentID: "agent1"}
		keyName := keyRepo.UpsertCalls()[0].Key.Name
		for _, e := range append(creates, revokes...) {
			requireMCPKeyRecord(t, e, config, "dev", keyName, keyValue)
		}
		assert.Len(t, configRepo.DeleteCalls(), 1, "a recorded revoke lets the rollback delete the config")
	})

	t.Run("a refused rollback revoke keeps the config and its key", func(t *testing.T) {
		created = nil
		deletesBefore := len(configRepo.DeleteCalls())
		ctx := audit.WithRecorder(context.Background(), refusingRevokeRecorder{})
		_, err := svc.createMCPConfig(ctx, f.ouID, "proj1", "agent1", req, "user", platformAgentPolicy)
		require.ErrorContains(t, err, "failed to store MCP API key")
		assert.Len(t, configRepo.DeleteCalls(), deletesBefore, "the config, and so its key rows, must be kept")
	})

	t.Run("a failed intent record stops the key being minted", func(t *testing.T) {
		before := len(keyRepo.UpsertCalls())
		_, err := svc.createMCPConfig(context.Background(), f.ouID, "proj1", "agent1", req, "user", platformAgentPolicy)
		require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
		assert.Len(t, keyRepo.UpsertCalls(), before, "no key may be stored without its record")
	})

	// When the env var rows cannot be written, the key's secret already exists. It is deleted
	// only once the rollback has revoked the key; a refused revoke keeps it with the key.
	t.Run("the key secret goes only after its key is revoked", func(t *testing.T) {
		secrets := &clientmocks.SecretManagementClientMock{
			CreateSecretFunc: func(context.Context, secretmanagersvc.SecretLocation, map[string]string) (string, error) {
				return "ref", nil
			},
			DeleteSecretFunc: func(context.Context, secretmanagersvc.SecretLocation, string) error { return nil },
		}
		svc.secretClient = secrets
		svc.envVariableRepo = &repomocks.AgentEnvConfigVariableRepositoryMock{
			CreateBatchFunc: func(context.Context, *gorm.DB, []models.AgentEnvConfigVariable) error {
				return errors.New("variable store unavailable")
			},
		}

		created = nil
		_, err := svc.createMCPConfig(audit.WithRecorder(context.Background(), refusingRevokeRecorder{}),
			f.ouID, "proj1", "agent1", req, "user", platformAgentPolicy)
		require.ErrorContains(t, err, "failed to create MCP environment variables")
		assert.Empty(t, secrets.DeleteSecretCalls(), "a refused revoke keeps the key's secret")

		created = nil
		ctx, _, flush := capturingAuditCtx(t)
		_, err = svc.createMCPConfig(ctx, f.ouID, "proj1", "agent1", req, "user", platformAgentPolicy)
		flush()
		require.ErrorContains(t, err, "failed to create MCP environment variables")
		assert.Len(t, secrets.DeleteSecretCalls(), 1)
	})
}

// mcpKeyAuditEnsureFixture is a service whose mapping has no key yet, so
// ensureMCPMappingCredentials mints one, then fails to bind it to the agent's AI
// application and revokes it.
func mcpKeyAuditEnsureFixture(t *testing.T, storedKeys ...models.StoredAPIKey) (
	*agentConfigurationService, *repomocks.APIKeyRepositoryMock, *models.AgentConfiguration, *models.EnvAgentMCPMapping,
) {
	t.Helper()
	f := newMCPURLTestFixture()
	broadcaster, keyRepo := mcpKeyAuditBroadcaster(storedKeys...)
	keyRepo.GetByArtifactAndNameFunc = func(string, string) (*models.StoredAPIKey, error) {
		return nil, gorm.ErrRecordNotFound
	}
	svc := &agentConfigurationService{
		apiKeyBroadcaster: broadcaster,
		envVariableRepo: &repomocks.AgentEnvConfigVariableRepositoryMock{
			ListByConfigAndEnvFunc: func(context.Context, uuid.UUID, uuid.UUID) ([]models.AgentEnvConfigVariable, error) {
				return []models.AgentEnvConfigVariable{}, nil
			},
		},
		aiApplicationService: &AIApplicationService{appRepo: &repomocks.AIApplicationRepositoryMock{
			CreateFunc: func(context.Context, *gorm.DB, *models.AIApplication) (bool, error) {
				return false, errors.New("application store unavailable")
			},
		}},
		logger: discardLogger(),
	}
	config := &models.AgentConfiguration{UUID: uuid.New(), OUID: f.ouID, ProjectName: "proj1", AgentID: "agent1", Name: "cfg1"}
	return svc, keyRepo, config, &f.mapping
}

// ensureMCPMappingCredentials mints a mapping's key when it is missing (environment
// activation, credential reconcile). That key, and the revoke undoing it, are recorded.
func TestEnsureMCPMappingCredentials_RecordsTheKeyItMints(t *testing.T) {
	svc, keyRepo, config, mapping := mcpKeyAuditEnsureFixture(t)
	ctx, sink, flush := capturingAuditCtx(t)

	_, err := svc.ensureMCPMappingCredentials(ctx, config, mapping, "dev", config.OUID)
	require.ErrorContains(t, err, "failed to ensure AI application")
	flush()

	keyName := mcpMappingAPIKeyName(config, "dev")
	require.Len(t, keyRepo.UpsertCalls(), 1)
	creates := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyCreate)
	require.Len(t, creates, 2)
	revokes := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke)
	require.Len(t, revokes, 2)
	for _, e := range append(creates, revokes...) {
		requireMCPKeyRecord(t, e, config, "dev", keyName, "")
	}

	t.Run("a failed intent record stops the key being minted", func(t *testing.T) {
		svc, keyRepo, config, mapping := mcpKeyAuditEnsureFixture(t)
		_, err := svc.ensureMCPMappingCredentials(context.Background(), config, mapping, "dev", config.OUID)
		require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
		assert.Empty(t, keyRepo.UpsertCalls(), "no key may be stored without its record")
	})
}

// A mapping whose key already exists keeps it, and every other key stored for it is
// revoked as stale. Each of those revokes is recorded.
func TestEnsureMCPMappingCredentials_RecordsStaleKeyRevokes(t *testing.T) {
	svc, keyRepo, config, mapping := mcpKeyAuditEnsureFixture(t)
	keyName := mcpMappingAPIKeyName(config, "dev")
	keyRepo.ListByArtifactFunc = func(context.Context, string) ([]models.StoredAPIKey, error) {
		return []models.StoredAPIKey{{Name: keyName}, {Name: "old-key"}}, nil
	}
	keyRepo.GetByArtifactAndNameFunc = func(string, string) (*models.StoredAPIKey, error) {
		return &models.StoredAPIKey{Name: keyName}, nil
	}
	svc.envVariableRepo = &repomocks.AgentEnvConfigVariableRepositoryMock{
		ListByConfigAndEnvFunc: func(context.Context, uuid.UUID, uuid.UUID) ([]models.AgentEnvConfigVariable, error) {
			return []models.AgentEnvConfigVariable{{SecretReference: "ref"}}, nil
		},
	}
	ctx, sink, flush := capturingAuditCtx(t)

	_, err := svc.ensureMCPMappingCredentials(ctx, config, mapping, "dev", config.OUID)
	require.NoError(t, err)
	flush()

	assert.Empty(t, mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyCreate), "the current key is kept, not re-minted")
	revokes := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke)
	require.Len(t, revokes, 2, "only the stale key is revoked")
	for _, e := range revokes {
		requireMCPKeyRecord(t, e, config, "dev", "old-key", "")
	}
}

// Deleting a config, or unbinding it from an environment, revokes every key stored for
// the mapping through cleanupMCPMappingCredentials. Each revoke is recorded.
func TestCleanupMCPMappingCredentials_RecordsEachRevoke(t *testing.T) {
	svc, _, config, mapping := mcpKeyAuditEnsureFixture(t,
		models.StoredAPIKey{Name: "key-a"}, models.StoredAPIKey{Name: "key-b"})
	svc.secretClient = &clientmocks.SecretManagementClientMock{
		DeleteSecretFunc: func(context.Context, secretmanagersvc.SecretLocation, string) error { return nil },
	}
	svc.ocClient = &clientmocks.OpenChoreoClientMock{}
	ctx, sink, flush := capturingAuditCtx(t)

	require.NoError(t, svc.cleanupMCPMappingCredentials(ctx, config, mapping, "dev", config.OUID))
	flush()

	revokes := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke)
	require.Len(t, revokes, 4, "an intent and an outcome per key")
	assert.ElementsMatch(t, []string{"key-a", "key-a", "key-b", "key-b"},
		[]string{revokes[0].ResourceName, revokes[1].ResourceName, revokes[2].ResourceName, revokes[3].ResourceName})
	for _, e := range revokes {
		requireMCPKeyRecord(t, e, config, "dev", e.ResourceName, "")
	}
}

// mcpKeyAuditTeardownFixture is mcpKeyAuditEnsureFixture with what tearing a mapping down
// needs: a transaction, and repos and a secret client that count their deletes.
func mcpKeyAuditTeardownFixture(t *testing.T) (*agentConfigurationService, *repomocks.EnvAgentMCPMappingRepositoryMock,
	*clientmocks.SecretManagementClientMock, *models.AgentConfiguration, *models.EnvAgentMCPMapping,
) {
	t.Helper()
	svc, _, config, mapping := mcpKeyAuditEnsureFixture(t, models.StoredAPIKey{Name: "key-a"})
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: &noopTxPool{}}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	svc.db = database
	mappingRepo := &repomocks.EnvAgentMCPMappingRepositoryMock{
		DeleteFunc: func(context.Context, *gorm.DB, uint) error { return nil },
	}
	svc.envMCPMappingRepo = mappingRepo
	svc.envVariableRepo = &repomocks.AgentEnvConfigVariableRepositoryMock{
		ListByConfigAndEnvFunc: func(context.Context, uuid.UUID, uuid.UUID) ([]models.AgentEnvConfigVariable, error) {
			return []models.AgentEnvConfigVariable{}, nil
		},
		DeleteByConfigAndEnvFunc: func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error { return nil },
	}
	secrets := &clientmocks.SecretManagementClientMock{
		DeleteSecretFunc: func(context.Context, secretmanagersvc.SecretLocation, string) error { return nil },
	}
	svc.secretClient = secrets
	svc.ocClient = &clientmocks.OpenChoreoClientMock{}
	return svc, mappingRepo, secrets, config, mapping
}

// Removing a mapping deletes its artifact, and with it the mapping's stored key rows. So
// when a key revoke cannot be recorded, every teardown path must stop before that delete
// and keep the mapping, its artifact and its key secret, leaving the key stored and
// revocable rather than gone with no api-key:revoke record.
func TestMCPMappingTeardown_KeepsTheMappingWhenARevokeIsRefused(t *testing.T) {
	teardowns := map[string]func(*agentConfigurationService, context.Context, *models.AgentConfiguration, *models.EnvAgentMCPMapping) error{
		"environment removal": func(svc *agentConfigurationService, ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping) error {
			return svc.removeMCPMappingEnvironment(ctx, config, mapping, "dev", config.OUID, config.ProjectName, config.AgentID, nil, externalAgentPolicy, false)
		},
		"teardown keeping env vars": func(svc *agentConfigurationService, ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping) error {
			return svc.teardownMCPMappingKeepEnvVars(ctx, config, mapping, "dev", config.OUID)
		},
		"partial activation rollback": func(svc *agentConfigurationService, ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping) error {
			svc.cleanupNewMCPMapping(ctx, config, mapping, "dev", config.OUID, true)
			return nil
		},
	}
	for name, teardown := range teardowns {
		t.Run(name, func(t *testing.T) {
			svc, mappingRepo, secrets, config, mapping := mcpKeyAuditTeardownFixture(t)
			mapping.ID = 7

			err := teardown(svc, context.Background(), config, mapping)
			if name != "partial activation rollback" {
				require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
			}
			assert.Empty(t, mappingRepo.DeleteCalls(), "the mapping, and so its key rows, must be kept")
			assert.Empty(t, secrets.DeleteSecretCalls(), "the key's secret must be kept with it")

			ctx, sink, flush := capturingAuditCtx(t)
			require.NoError(t, teardown(svc, ctx, config, mapping))
			flush()
			assert.Len(t, mappingRepo.DeleteCalls(), 1, "a recorded revoke lets the teardown go on")
			assert.Len(t, mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke), 2)
		})
	}
}

// Deleting the agent deletes its MCP configs, and with them their artifacts and key rows.
// A refused revoke must stop that delete too.
func TestDeleteMCPConfigForAgentDeletion_KeepsTheConfigWhenARevokeIsRefused(t *testing.T) {
	svc, mappingRepo, secrets, config, mapping := mcpKeyAuditTeardownFixture(t)
	mappingRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]models.EnvAgentMCPMapping, error) {
		return []models.EnvAgentMCPMapping{*mapping}, nil
	}
	svc.ocClient = &clientmocks.OpenChoreoClientMock{
		ListEnvironmentsFunc: func(context.Context, string) ([]*models.EnvironmentResponse, error) {
			return []*models.EnvironmentResponse{{UUID: mapping.EnvironmentUUID.String(), Name: "dev"}}, nil
		},
	}
	configRepo := &repomocks.AgentConfigurationRepositoryMock{
		DeleteFunc: func(context.Context, *gorm.DB, uuid.UUID, string) error { return nil },
	}
	svc.agentConfigRepo = configRepo

	err := svc.deleteMCPConfigForAgentDeletion(context.Background(), config, config.OUID)
	require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
	assert.Empty(t, configRepo.DeleteCalls(), "the config, and so its key rows, must be kept")
	assert.Empty(t, secrets.DeleteSecretCalls())
}

// A refused revoke must leave the agent's runtime as it was, so the keys are revoked before
// the mapping's variables are removed from the agent.
func TestMCPMappingTeardown_RevokesBeforeTheRuntimeIsTouched(t *testing.T) {
	newOCClient := func(mapping *models.EnvAgentMCPMapping) *clientmocks.OpenChoreoClientMock {
		return &clientmocks.OpenChoreoClientMock{
			ListEnvironmentsFunc: func(context.Context, string) ([]*models.EnvironmentResponse, error) {
				return []*models.EnvironmentResponse{{UUID: mapping.EnvironmentUUID.String(), Name: "dev"}}, nil
			},
			GetComponentFunc: func(context.Context, string, string, string) (*models.AgentResponse, error) {
				return &models.AgentResponse{Name: "agent1", Provisioning: models.Provisioning{Type: string(utils.InternalAgent)}}, nil
			},
			RemoveComponentEnvironmentVariablesFunc: func(context.Context, string, string, string, []string) error { return nil },
			RemoveWorkloadEnvVarsFunc:               func(context.Context, string, string, []string) error { return nil },
			RemoveReleaseBindingEnvVarsFunc:         func(context.Context, string, string, string, string, []string) error { return nil },
		}
	}

	t.Run("environment removal", func(t *testing.T) {
		svc, _, _, config, mapping := mcpKeyAuditTeardownFixture(t)
		oc := newOCClient(mapping)
		svc.ocClient = oc
		templates := []EnvConfigTemplate{{Key: "url", Name: "MCP_URL"}}
		remove := func(ctx context.Context) error {
			return svc.removeMCPMappingEnvironment(ctx, config, mapping, "dev", config.OUID, config.ProjectName, config.AgentID, templates, platformAgentPolicy, false)
		}

		require.ErrorIs(t, remove(context.Background()), audit.ErrRecorderUnavailable)
		assert.Empty(t, oc.RemoveReleaseBindingEnvVarsCalls(), "a refused revoke must leave the agent's variables")

		ctx, _, flush := capturingAuditCtx(t)
		require.NoError(t, remove(ctx))
		flush()
		assert.Len(t, oc.RemoveReleaseBindingEnvVarsCalls(), 1)
	})

	t.Run("config delete", func(t *testing.T) {
		svc, mappingRepo, secrets, config, mapping := mcpKeyAuditTeardownFixture(t)
		oc := newOCClient(mapping)
		svc.ocClient = oc
		mappingRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]models.EnvAgentMCPMapping, error) {
			return []models.EnvAgentMCPMapping{*mapping}, nil
		}
		svc.envVariableRepo = &repomocks.AgentEnvConfigVariableRepositoryMock{
			ListByConfigFunc: func(context.Context, uuid.UUID) ([]models.AgentEnvConfigVariable, error) {
				return []models.AgentEnvConfigVariable{{VariableName: "MCP_URL", EnvironmentUUID: mapping.EnvironmentUUID}}, nil
			},
		}
		configRepo := &repomocks.AgentConfigurationRepositoryMock{
			DeleteFunc: func(context.Context, *gorm.DB, uuid.UUID, string) error { return nil },
		}
		svc.agentConfigRepo = configRepo

		err := svc.deleteMCPConfig(context.Background(), config, config.OUID, config.ProjectName, config.AgentID)
		require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
		assert.Empty(t, oc.RemoveComponentEnvironmentVariablesCalls(), "a refused revoke must leave the agent's variables")
		assert.Empty(t, oc.RemoveReleaseBindingEnvVarsCalls())
		assert.Empty(t, secrets.DeleteSecretCalls())
		assert.Empty(t, configRepo.DeleteCalls())
	})
}

// When the mapping's environment name cannot be resolved, its keys are still deleted with
// its artifact, so they are still revoked and recorded; the record names no environment.
// Only the key secret, whose location needs the name, is left alone.
func TestCleanupMCPMappingCredentials_RevokesWithoutAnEnvironmentName(t *testing.T) {
	svc, _, secrets, config, mapping := mcpKeyAuditTeardownFixture(t)

	require.ErrorIs(t, svc.cleanupMCPMappingCredentials(context.Background(), config, mapping, "", config.OUID),
		audit.ErrRecorderUnavailable, "the keys may not be dropped unrecorded")

	ctx, sink, flush := capturingAuditCtx(t)
	require.NoError(t, svc.cleanupMCPMappingCredentials(ctx, config, mapping, "", config.OUID))
	flush()
	revokes := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke)
	require.Len(t, revokes, 2)
	for _, e := range revokes {
		requireMCPKeyRecord(t, e, config, "", "key-a", "")
	}
	assert.Empty(t, secrets.DeleteSecretCalls())
}

// If the stored keys cannot even be listed, none of them was revoked or recorded, so the
// mapping, and with it the keys, must be kept.
func TestMCPMappingTeardown_KeepsTheMappingWhenItsKeysCannotBeListed(t *testing.T) {
	svc, mappingRepo, secrets, config, mapping := mcpKeyAuditTeardownFixture(t)
	keyRepo, ok := svc.apiKeyBroadcaster.apiKeyRepo.(*repomocks.APIKeyRepositoryMock)
	require.True(t, ok)
	keyRepo.ListByArtifactFunc = func(context.Context, string) ([]models.StoredAPIKey, error) {
		return nil, errors.New("key store unavailable")
	}
	ctx, _, flush := capturingAuditCtx(t)

	err := svc.teardownMCPMappingKeepEnvVars(ctx, config, mapping, "dev", config.OUID)
	flush()
	require.ErrorIs(t, err, errMCPMappingKeysNotListed)
	assert.Empty(t, mappingRepo.DeleteCalls())
	assert.Empty(t, secrets.DeleteSecretCalls())
}

// When the proxy no longer has an artifact in the environment, no gateway can be told
// and only the stored key row is deleted. That still ends the key, so it is recorded,
// marked as reaching no gateway; and without a record the row is kept.
func TestRevokeMCPMappingAPIKey_StoreOnlyDeleteIsRecorded(t *testing.T) {
	svc, keyRepo, config, mapping := mcpKeyAuditEnsureFixture(t)

	t.Run("recorded", func(t *testing.T) {
		ctx, sink, flush := capturingAuditCtx(t)
		require.NoError(t, svc.revokeMCPMappingAPIKey(ctx, config.OUID, config, "dev", uuid.Nil, mapping.ArtifactUUID, "key-a"))
		flush()

		revokes := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke)
		require.Len(t, revokes, 2)
		for _, e := range revokes {
			requireMCPKeyRecord(t, e, config, "dev", "key-a", "")
			assert.EqualValues(t, 0, e.Details["gatewayCount"])
		}
		require.Len(t, keyRepo.DeleteCalls(), 1)
	})

	t.Run("refused without a record", func(t *testing.T) {
		before := len(keyRepo.DeleteCalls())
		err := svc.revokeMCPMappingAPIKey(context.Background(), config.OUID, config, "dev", uuid.Nil, mapping.ArtifactUUID, "key-a")
		require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
		assert.Len(t, keyRepo.DeleteCalls(), before)
	})
}

// The per-config key routes are recorded once, by their controller. Their service
// methods must not add a second record for the same key write.
func TestMCPConfigAPIKeyRoutes_ServiceWritesNoSecondRecord(t *testing.T) {
	f := newMCPURLTestFixture()
	config := &models.AgentConfiguration{
		UUID: uuid.New(), OUID: f.ouID, ProjectName: "proj1", AgentID: "agent1", Name: "cfg1",
		EnvMCPMappings: []models.EnvAgentMCPMapping{f.mapping},
	}
	broadcaster, keyRepo := mcpKeyAuditBroadcaster()
	keyRepo.GetByArtifactAndNameFunc = func(string, string) (*models.StoredAPIKey, error) {
		return &models.StoredAPIKey{Name: "key-1", APIKeyHash: "h"}, nil
	}
	svc := &agentConfigurationService{
		apiKeyBroadcaster: broadcaster,
		ocClient: &clientmocks.OpenChoreoClientMock{
			GetComponentFunc: func(context.Context, string, string, string) (*models.AgentResponse, error) {
				return &models.AgentResponse{Name: "agent1", Provisioning: models.Provisioning{Type: string(utils.ExternalAgent)}}, nil
			},
			GetEnvironmentFunc: func(_ context.Context, _, envName string) (*models.EnvironmentResponse, error) {
				return &models.EnvironmentResponse{Name: envName}, nil
			},
		},
		agentConfigRepo: &repomocks.AgentConfigurationRepositoryMock{
			GetByUUIDFunc: func(context.Context, uuid.UUID, string) (*models.AgentConfiguration, error) { return config, nil },
		},
		infraResourceManager: stubInfraManager{
			listOrgEnvs: func(context.Context, string) ([]*models.EnvironmentResponse, error) {
				return []*models.EnvironmentResponse{{UUID: f.envUUID.String(), Name: "dev"}}, nil
			},
		},
		logger: discardLogger(),
	}
	ctx, sink, flush := capturingAuditCtx(t)
	ctx = tierGrantedOn(ctx)

	_, err := svc.CreateMCPConfigAPIKey(ctx, f.ouID, "proj1", "agent1", config.UUID, "dev", &models.CreateAPIKeyRequest{Name: "key-1"})
	require.NoError(t, err)
	_, err = svc.RotateMCPConfigAPIKey(ctx, f.ouID, "proj1", "agent1", config.UUID, "dev", "key-1", &models.RotateAPIKeyRequest{})
	require.NoError(t, err)
	require.NoError(t, svc.RevokeMCPConfigAPIKey(ctx, f.ouID, "proj1", "agent1", config.UUID, "dev", "key-1"))
	flush()

	for _, e := range sink.captured() {
		assert.NotContains(t, []audit.Action{audit.ActionAPIKeyCreate, audit.ActionAPIKeyRotate, audit.ActionAPIKeyRevoke}, e.Action,
			"the controller already records this key write")
	}
}
