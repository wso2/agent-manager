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

package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const (
	shadowTestOU     = "ou-1"
	shadowSecretKey  = "sk-admin-SECRETSECRETSECRET-wxyz"
	shadowPromptMark = "SECRET-PROMPT-MARKER"
)

var shadowTestKey = bytes.Repeat([]byte{7}, 32)

// fakeAgentLookup finds the agents it lists (agent name to project). Like
// the real lookup, it finds an agent by name whatever project is asked for,
// and returns the agent's own project.
type fakeAgentLookup map[string]string

func (f fakeAgentLookup) GetAgent(_ context.Context, _ string, _, agent string) (*models.AgentResponse, error) {
	project, ok := f[agent]
	if !ok {
		return nil, utils.ErrAgentNotFound
	}
	return &models.AgentResponse{Name: agent, ProjectName: project}, nil
}

func newShadowSvc(repo *repomocks.ShadowAgentRepositoryMock) *shadowAgentService {
	return NewShadowAgentService(repo, ShadowConnectors{}, fakeAgentLookup{"support-agent": "default"},
		shadowTestKey, discardLogger()).(*shadowAgentService)
}

const shadowProjectKey = "sk-proj-AAAAAAAAAAAAAAAA"

// openAISettings is a valid OpenAI form: a project key.
func openAISettings() map[string]any {
	return map[string]any{"scopedKeys": map[string]any{"proj_a": shadowProjectKey}}
}

func openAIInput() ShadowConnectionInput {
	return ShadowConnectionInput{Name: "OpenAI prod", Provider: models.ShadowProviderOpenAI, Settings: openAISettings()}
}

// ---- connections ----

func TestShadowCreateConnection_EncryptsSecretAndReturnsOnlyHints(t *testing.T) {
	var stored *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(_ context.Context, c *models.ShadowConnection) error {
			stored = c
			return nil
		},
	}
	svc := newShadowSvc(repo)
	v, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, openAIInput())
	require.NoError(t, err)
	require.NotNil(t, stored)

	assert.Equal(t, shadowTestOU, stored.OUID)
	assert.NotContains(t, string(stored.SecretEncrypted), "SECRETSECRET", "the secret is stored encrypted")
	secret, err := decryptShadowSecret(stored.SecretEncrypted, shadowTestKey)
	require.NoError(t, err)
	assert.Equal(t, shadowProjectKey, secret.ScopedKeys["proj_a"])
	assert.Equal(t, []string{"proj_a"}, stored.Config.ScopedKeyIDs)
	assert.Equal(t, map[string]string{"scopedKeys.proj_a": "sk-p…AAAA"}, stored.SecretHints)
	assert.Equal(t, "https://api.openai.com/v1", stored.Config.Endpoints[sa.EPOpenAIAPI])

	view, err := json.Marshal(v.Settings)
	require.NoError(t, err)
	assert.NotContains(t, string(view), "SECRETSECRET", "settings never carry a secret")
	assert.Empty(t, v.EndpointWarnings)
}

func TestShadowCreateConnection_RefusesWithoutAuditRecorder(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		// CreateConnectionFunc nil: must not be reached.
	}
	_, err := newShadowSvc(repo).CreateConnection(context.Background(), shadowTestOU, openAIInput())
	assert.ErrorIs(t, err, audit.ErrRecorderUnavailable)
}

func TestShadowCreateConnection_Validation(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
	}
	svc := newShadowSvc(repo)
	tests := map[string]ShadowConnectionInput{
		"unknown provider":        {Name: "x", Provider: "acme", Settings: map[string]any{}},
		"missing name":            {Name: " ", Provider: models.ShadowProviderOpenAI, Settings: openAISettings()},
		"missing required secret": {Name: "x", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{}},
		"unknown setting": {Name: "x", Provider: models.ShadowProviderOpenAI, Settings: func() map[string]any {
			s := openAISettings()
			s["region"] = "x"
			return s
		}()},
		"removed setting (deep inspection)": {Name: "x", Provider: models.ShadowProviderOpenAI, Settings: func() map[string]any {
			s := openAISettings()
			s["deepInspection"] = true
			return s
		}()},
		"unknown endpoint": {
			Name: "x", Provider: models.ShadowProviderOpenAI, Settings: openAISettings(),
			Endpoints: map[string]string{"nope": "https://x"},
		},
		"removed endpoint (CloudTrail)": {
			Name: "x", Provider: models.ShadowProviderBedrock,
			Settings:  map[string]any{"regions": []any{"us-east-1"}, "accessKeyId": "AKIA", "secretAccessKey": "s"},
			Endpoints: map[string]string{"cloudtrail": "https://cloudtrail.us-east-1.amazonaws.com"},
		},
		"endpoint with a query": {
			Name: "x", Provider: models.ShadowProviderOpenAI, Settings: openAISettings(),
			Endpoints: map[string]string{sa.EPOpenAIAPI: "https://api.openai.com/v1?key=1"},
		},
		"wrong type": {Name: "x", Provider: models.ShadowProviderBedrock, Settings: map[string]any{
			"regions": "us-east-1", "accessKeyId": "AKIA", "secretAccessKey": "s",
		}},
		"missing required list": {Name: "x", Provider: models.ShadowProviderGoogle, Settings: map[string]any{
			"projectIds": []any{}, "locations": []any{"us-central1"}, "serviceAccountJson": `{"type":"service_account"}`,
		}},
		"service account key is not JSON": {Name: "x", Provider: models.ShadowProviderGoogle, Settings: map[string]any{
			"projectIds": []any{"my-agents-project"}, "locations": []any{"us-central1"}, "serviceAccountJson": "not json",
		}},
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, in)
			assert.ErrorIs(t, err, utils.ErrInvalidInput)
		})
	}
}

func TestShadowCreateConnection_CustomEndpointWarnsButIsAllowed(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(context.Context, *models.ShadowConnection) error { return nil },
	}
	in := openAIInput()
	in.Endpoints = map[string]string{sa.EPOpenAIAPI: "https://proxy.example.com/v1/"}
	v, err := newShadowSvc(repo).CreateConnection(auditableCtx(t), shadowTestOU, in)
	require.NoError(t, err)
	assert.Equal(t, "https://proxy.example.com/v1", v.Connection.Config.Endpoints[sa.EPOpenAIAPI])
	require.Len(t, v.EndpointWarnings, 1)
	assert.Contains(t, v.EndpointWarnings[0], "not an official OpenAI host")
}

func TestShadowCreateConnection_AzureCheckboxDefaultsAndOptionalFields(t *testing.T) {
	var stored *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(_ context.Context, c *models.ShadowConnection) error {
			stored = c
			return nil
		},
	}
	_, err := newShadowSvc(repo).CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
		Name: "Foundry", Provider: models.ShadowProviderFoundry,
		Settings: map[string]any{"tenantId": "t", "clientId": "c", "clientSecret": "s3cr3t-value-123456"},
	})
	require.NoError(t, err)
	assert.True(t, stored.Config.AllSubscriptions, "ticked by default")
	assert.True(t, stored.Config.IncludeClassicAgents, "ticked by default")
}

func TestShadowUpdateConnection_EmptySecretKeepsStoredOne(t *testing.T) {
	ctx := auditableCtx(t)
	encrypted, err := (&shadowAgentService{encryptionKey: shadowTestKey}).encryptSecret(models.ShadowConnectionSecret{
		ScopedKeys: map[string]string{"proj_a": "sk-proj-AAAAAAAAAAAAAAAA"},
	})
	require.NoError(t, err)
	id := uuid.New()
	existing := &models.ShadowConnection{
		ID: id, OUID: shadowTestOU, Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
		Config:          models.ShadowConnectionConfig{Endpoints: sa.DefaultEndpoints(models.ShadowProviderOpenAI)},
		SecretEncrypted: encrypted,
	}
	var updated *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
			c := *existing
			return &c, nil
		},
		UpdateConnectionFunc: updateConnectionFunc(func() *models.ShadowConnection {
			c := *existing
			return &c
		}, func(c *models.ShadowConnection) { updated = c }),
	}
	svc := newShadowSvc(repo)
	_, err = svc.UpdateConnection(ctx, shadowTestOU, id, ShadowConnectionInput{
		Name: "OpenAI renamed", Provider: models.ShadowProviderOpenAI,
		// An empty value for a known project key keeps the stored key.
		Settings: map[string]any{"scopedKeys": map[string]any{"proj_a": ""}},
	})
	require.NoError(t, err)
	secret, err := decryptShadowSecret(updated.SecretEncrypted, shadowTestKey)
	require.NoError(t, err)
	assert.Equal(t, "sk-proj-AAAAAAAAAAAAAAAA", secret.ScopedKeys["proj_a"])
	assert.Equal(t, []string{"proj_a"}, updated.Config.ScopedKeyIDs)

	_, err = svc.UpdateConnection(ctx, shadowTestOU, id, ShadowConnectionInput{
		Name: "x", Provider: models.ShadowProviderAnthropic, Settings: map[string]any{},
	})
	assert.ErrorIs(t, err, utils.ErrInvalidInput, "the provider cannot change")
}

// allowPrivateShadowEndpointsInTest turns SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS
// on for one test.
func allowPrivateShadowEndpointsInTest(t *testing.T) {
	t.Helper()
	cfg := config.GetConfig()
	prev := cfg.ShadowAgentsAllowPrivateEndpoints
	cfg.ShadowAgentsAllowPrivateEndpoints = true
	t.Cleanup(func() { cfg.ShadowAgentsAllowPrivateEndpoints = prev })
}

// shadowDetailRecorder keeps the details of the audit events written to it.
type shadowDetailRecorder struct {
	mu      sync.Mutex
	details []map[string]any
}

func (r *shadowDetailRecorder) Record(_ context.Context, e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.details = append(r.details, e.Details)
}

func (r *shadowDetailRecorder) RecordSync(ctx context.Context, e audit.Event) error {
	r.Record(ctx, e)
	return nil
}

func (r *shadowDetailRecorder) Close(context.Context) error { return nil }

// storedShadowConnection is a mock repository holding one connection whose
// updates are kept, so each update starts from the last one stored.
func storedShadowConnection(t *testing.T, c models.ShadowConnection, secret models.ShadowConnectionSecret) (
	*repomocks.ShadowAgentRepositoryMock, *models.ShadowConnection,
) {
	t.Helper()
	encrypted, err := (&shadowAgentService{encryptionKey: shadowTestKey}).encryptSecret(secret)
	require.NoError(t, err)
	c.SecretEncrypted = encrypted
	c.OUID = shadowTestOU
	stored := &c
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
			cp := *stored
			return &cp, nil
		},
		UpdateConnectionFunc: updateConnectionFunc(func() *models.ShadowConnection {
			cp := *stored
			return &cp
		}, func(u *models.ShadowConnection) { *stored = *u }),
	}
	return repo, stored
}

// updateConnectionFunc is a repository UpdateConnection over read and save:
// it applies the change to the connection read and saves the result, unless
// the change fails, as the repository does in its transaction.
func updateConnectionFunc(read func() *models.ShadowConnection, save func(*models.ShadowConnection)) func(
	context.Context, string, uuid.UUID, func(*models.ShadowConnection) (bool, error),
) (*models.ShadowConnection, error) {
	return func(
		_ context.Context, _ string, _ uuid.UUID, change func(*models.ShadowConnection) (bool, error),
	) (*models.ShadowConnection, error) {
		c := read()
		if _, err := change(c); err != nil {
			return nil, err
		}
		save(c)
		return c, nil
	}
}

// TestShadowUpdateConnection_EndpointHostChangeNeedsTheCredentialAgain: a
// stored credential is sent to the endpoints, so after a host change it must
// be entered again; otherwise one admin could point another admin's
// connection at their own server and receive its key.
func TestShadowUpdateConnection_EndpointHostChangeNeedsTheCredentialAgain(t *testing.T) {
	const storedKey = "sk-proj-AAAAAAAAAAAAAAAA"
	newConn := func() (*repomocks.ShadowAgentRepositoryMock, *models.ShadowConnection) {
		return storedShadowConnection(t, models.ShadowConnection{
			ID: uuid.New(), Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
			Config: models.ShadowConnectionConfig{
				Endpoints: sa.DefaultEndpoints(models.ShadowProviderOpenAI), ScopedKeyIDs: []string{"proj_a"},
			},
		}, models.ShadowConnectionSecret{ScopedKeys: map[string]string{"proj_a": storedKey}})
	}
	keyOf := func(c *models.ShadowConnection) string {
		secret, err := decryptShadowSecret(c.SecretEncrypted, shadowTestKey)
		require.NoError(t, err)
		return secret.ScopedKeys["proj_a"]
	}

	t.Run("host change without the key is refused", func(t *testing.T) {
		for name, settings := range map[string]map[string]any{
			"key map omitted": {},
			"key row empty":   {"scopedKeys": map[string]any{"proj_a": ""}},
		} {
			repo, stored := newConn()
			_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
				Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
				Endpoints: map[string]string{sa.EPOpenAIAPI: "https://attacker.example/v1"},
				Settings:  settings,
			})
			require.ErrorIs(t, err, utils.ErrInvalidInput, name)
			assert.Contains(t, err.Error(), "endpoint host changed", name)
			assert.Equal(t, "https://api.openai.com/v1", stored.Config.Endpoints[sa.EPOpenAIAPI], "nothing is saved: "+name)
		}
	})

	t.Run("host change with a new key is saved", func(t *testing.T) {
		repo, stored := newConn()
		rec := &shadowDetailRecorder{}
		ctx := audit.WithRecorder(context.Background(), rec)
		_, err := newShadowSvc(repo).UpdateConnection(ctx, shadowTestOU, stored.ID, ShadowConnectionInput{
			Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
			Endpoints: map[string]string{sa.EPOpenAIAPI: "https://proxy.example.com/v1"},
			Settings:  map[string]any{"scopedKeys": map[string]any{"proj_a": "sk-proj-BBBBBBBBBBBBBBBB"}},
		})
		require.NoError(t, err)
		assert.Equal(t, "sk-proj-BBBBBBBBBBBBBBBB", keyOf(stored))
		assert.Equal(t, "https://proxy.example.com/v1", stored.Config.Endpoints[sa.EPOpenAIAPI])
		require.NotEmpty(t, rec.details)
		assert.Equal(t, true, rec.details[len(rec.details)-1]["endpointsChanged"])
	})

	t.Run("a path change keeps the key", func(t *testing.T) {
		repo, stored := newConn()
		rec := &shadowDetailRecorder{}
		ctx := audit.WithRecorder(context.Background(), rec)
		_, err := newShadowSvc(repo).UpdateConnection(ctx, shadowTestOU, stored.ID, ShadowConnectionInput{
			Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
			Endpoints: map[string]string{sa.EPOpenAIAPI: "https://API.openai.com:443/v2"},
		})
		require.NoError(t, err)
		assert.Equal(t, storedKey, keyOf(stored))
		require.NotEmpty(t, rec.details)
		assert.Equal(t, false, rec.details[len(rec.details)-1]["endpointsChanged"])
	})

	t.Run("a region's URL override counts", func(t *testing.T) {
		const storedSecret = "aaaaaaaaaaaaaaaaaaaaaaaa"
		newBedrock := func() (*repomocks.ShadowAgentRepositoryMock, *models.ShadowConnection) {
			return storedShadowConnection(t, models.ShadowConnection{
				ID: uuid.New(), Name: "Bedrock", Provider: models.ShadowProviderBedrock,
				Config: models.ShadowConnectionConfig{
					Endpoints: sa.DefaultEndpoints(models.ShadowProviderBedrock),
					Regions:   []string{"us-east-1"}, AccessKeyID: "AKIAEXAMPLE",
				},
			}, models.ShadowConnectionSecret{SecretAccessKey: storedSecret})
		}
		settings := map[string]any{"regions": []any{"us-east-1"}, "accessKeyId": "AKIAEXAMPLE"}

		repo, stored := newBedrock()
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
			Name: "Bedrock", Provider: models.ShadowProviderBedrock, Settings: settings,
			Endpoints: map[string]string{sa.ValueOverrideKey(sa.EPBedrockAgent, "us-east-1"): "https://attacker.example"},
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Contains(t, err.Error(), "endpoint host changed")

		// The same host as the template filled in, another path: kept.
		repo, stored = newBedrock()
		_, err = newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
			Name: "Bedrock", Provider: models.ShadowProviderBedrock, Settings: settings,
			Endpoints: map[string]string{
				sa.ValueOverrideKey(sa.EPBedrockAgent, "us-east-1"): "https://bedrock-agent.us-east-1.amazonaws.com/p",
			},
		})
		require.NoError(t, err)
		secret, err := decryptShadowSecret(stored.SecretEncrypted, shadowTestKey)
		require.NoError(t, err)
		assert.Equal(t, storedSecret, secret.SecretAccessKey)
	})

	t.Run("a GitHub source has no server URL to change", func(t *testing.T) {
		repo, stored := storedShadowConnection(t, models.ShadowConnection{
			ID: uuid.New(), Name: "GitHub", Provider: models.ShadowProviderGitHub,
			Config: models.ShadowConnectionConfig{
				Endpoints: sa.DefaultEndpoints(models.ShadowProviderGitHub), Organization: "acme", AllRepositories: true,
			},
		}, models.ShadowConnectionSecret{})
		stored.SecretEncrypted = nil
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
			Name: "GitHub", Provider: models.ShadowProviderGitHub,
			// Self-hosted servers are no longer supported.
			Endpoints: map[string]string{sa.EPGitHubAPI: "https://ghes.example.com/api/v3"},
			Settings:  map[string]any{"organization": "acme", sa.OptAllRepositories: true},
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Contains(t, err.Error(), "self-hosted GitHub servers (GitHub Enterprise Server and GHE.com) are no longer supported")
	})

	t.Run("the github.com API URL, the old default, is accepted and not stored", func(t *testing.T) {
		repo, stored := storedShadowConnection(t, models.ShadowConnection{
			ID: uuid.New(), Name: "GitHub", Provider: models.ShadowProviderGitHub,
			Config: models.ShadowConnectionConfig{
				Endpoints:    map[string]string{sa.EPGitHubAPI: sa.GitHubAPIURL},
				Organization: "acme", AllRepositories: true,
			},
		}, models.ShadowConnectionSecret{})
		stored.SecretEncrypted = nil
		// A client that sends back what it read.
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
			Name: "GitHub", Provider: models.ShadowProviderGitHub,
			Endpoints: map[string]string{sa.EPGitHubAPI: "https://API.github.com/"},
			Settings:  map[string]any{"organization": "acme", sa.OptAllRepositories: true},
		})
		require.NoError(t, err)
		assert.NotContains(t, stored.Config.Endpoints, sa.EPGitHubAPI)
	})

	t.Run("a blank API URL is taken as not given", func(t *testing.T) {
		repo, stored := storedShadowConnection(t, models.ShadowConnection{
			ID: uuid.New(), Name: "GitHub", Provider: models.ShadowProviderGitHub,
			Config: models.ShadowConnectionConfig{
				Endpoints: sa.DefaultEndpoints(models.ShadowProviderGitHub), Organization: "acme", AllRepositories: true,
			},
		}, models.ShadowConnectionSecret{})
		stored.SecretEncrypted = nil
		for _, blank := range []string{"", "   "} {
			_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
				Name: "GitHub", Provider: models.ShadowProviderGitHub,
				Endpoints: map[string]string{sa.EPGitHubAPI: blank},
				Settings:  map[string]any{"organization": "acme", sa.OptAllRepositories: true},
			})
			require.NoError(t, err, "api %q", blank)
			assert.NotContains(t, stored.Config.Endpoints, sa.EPGitHubAPI)
		}
	})

	t.Run("saving a source stored with a self-hosted server drops its URL", func(t *testing.T) {
		repo, stored := storedShadowConnection(t, models.ShadowConnection{
			ID: uuid.New(), Name: "GitHub", Provider: models.ShadowProviderGitHub,
			Config: models.ShadowConnectionConfig{
				Endpoints:    map[string]string{sa.EPGitHubAPI: "https://ghes.example.com/api/v3"},
				Organization: "acme", AllRepositories: true,
			},
		}, models.ShadowConnectionSecret{})
		stored.SecretEncrypted = nil
		require.True(t, sa.SelfHostedGitHub(stored.Config))
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
			Name: "GitHub", Provider: models.ShadowProviderGitHub,
			Settings: map[string]any{"organization": "acme", sa.OptAllRepositories: true},
		})
		require.NoError(t, err)
		assert.NotContains(t, stored.Config.Endpoints, sa.EPGitHubAPI)
		assert.False(t, sa.SelfHostedGitHub(stored.Config))
	})
}

// TestShadowConnection_PlainHTTPEndpointNeedsPrivateEndpointsAllowed: a
// credential is not sent in cleartext unless the install allows private
// endpoints.
func TestShadowConnection_PlainHTTPEndpointNeedsPrivateEndpointsAllowed(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(context.Context, *models.ShadowConnection) error { return nil },
	}
	in := openAIInput()
	in.Endpoints = map[string]string{sa.EPOpenAIAPI: "http://gateway.example.com/v1"}
	_, err := newShadowSvc(repo).CreateConnection(auditableCtx(t), shadowTestOU, in)
	require.ErrorIs(t, err, utils.ErrInvalidInput)
	assert.Contains(t, err.Error(), "https://")
	assert.Empty(t, repo.CreateConnectionCalls())

	// A region's URL too, on update.
	upd, stored := storedShadowConnection(t, models.ShadowConnection{
		ID: uuid.New(), Name: "Bedrock", Provider: models.ShadowProviderBedrock,
		Config: models.ShadowConnectionConfig{
			Endpoints: sa.DefaultEndpoints(models.ShadowProviderBedrock),
			Regions:   []string{"us-east-1"}, AccessKeyID: "AKIAEXAMPLE",
		},
	}, models.ShadowConnectionSecret{SecretAccessKey: "aaaaaaaaaaaaaaaaaaaaaaaa"})
	before := *stored
	_, err = newShadowSvc(upd).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
		Name: "Bedrock", Provider: models.ShadowProviderBedrock,
		Settings: map[string]any{
			"regions": []any{"us-east-1"}, "accessKeyId": "AKIAEXAMPLE", "secretAccessKey": "bbbbbbbbbbbbbbbbbbbbbbbb",
		},
		Endpoints: map[string]string{sa.ValueOverrideKey(sa.EPBedrockAgent, "us-east-1"): "http://gateway.example.com"},
	})
	require.ErrorIs(t, err, utils.ErrInvalidInput)
	assert.Contains(t, err.Error(), "us-east-1")
	assert.Equal(t, before, *stored, "nothing is saved")

	// The URL of a region the connection does not scan is dropped, not refused.
	_, err = newShadowSvc(upd).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
		Name: "Bedrock", Provider: models.ShadowProviderBedrock,
		Settings: map[string]any{
			"regions": []any{"us-east-1"}, "accessKeyId": "AKIAEXAMPLE", "secretAccessKey": "bbbbbbbbbbbbbbbbbbbbbbbb",
		},
		Endpoints: map[string]string{sa.ValueOverrideKey(sa.EPBedrockAgent, "eu-west-1"): "http://gateway.example.com"},
	})
	require.NoError(t, err)
	assert.NotContains(t, stored.Config.Endpoints, sa.ValueOverrideKey(sa.EPBedrockAgent, "eu-west-1"))

	allowPrivateShadowEndpointsInTest(t)
	v, err := newShadowSvc(repo).CreateConnection(auditableCtx(t), shadowTestOU, in)
	require.NoError(t, err)
	assert.Equal(t, "http://gateway.example.com/v1", v.Connection.Config.Endpoints[sa.EPOpenAIAPI])
}

// TestShadowScopedKeysRequired: OpenAI and Anthropic list agents with
// project or workspace keys, so at least one is required. There is no Admin
// API key: it cannot list agents, and the form has no field for it.
func TestShadowScopedKeysRequired(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(context.Context, *models.ShadowConnection) error { return nil },
	}
	svc := newShadowSvc(repo)
	ok := map[string]ShadowConnectionInput{
		"openai project keys only": {Name: "b", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{
			"scopedKeys": map[string]any{"proj_a": "sk-proj-a"},
		}},
		"anthropic workspace keys only": {Name: "c", Provider: models.ShadowProviderAnthropic, Settings: map[string]any{
			"scopedKeys": map[string]any{"wrkspc_a": "sk-ant-api03-a"},
		}},
	}
	for name, in := range ok {
		t.Run(name, func(t *testing.T) {
			_, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, in)
			assert.NoError(t, err)
		})
	}
	bad := map[string]struct {
		in   ShadowConnectionInput
		want string
	}{
		"openai admin key": {ShadowConnectionInput{Name: "a", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{
			"apiKey": "sk-admin-x", "scopedKeys": map[string]any{"proj_a": "sk-proj-a"},
		}}, `unknown setting "apiKey" for OpenAI`},
		"openai empty key map": {ShadowConnectionInput{Name: "d", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{
			"scopedKeys": map[string]any{},
		}}, "Project keys needs at least one ID and key"},
		"anthropic admin key": {ShadowConnectionInput{Name: "e", Provider: models.ShadowProviderAnthropic, Settings: map[string]any{
			"apiKey": "sk-ant-admin01-x", "scopedKeys": map[string]any{"wrkspc_a": "sk-ant-api03-a"},
		}}, `unknown setting "apiKey" for Anthropic`},
		"anthropic no workspace key": {
			ShadowConnectionInput{Name: "g", Provider: models.ShadowProviderAnthropic, Settings: map[string]any{}},
			"Workspace keys needs at least one ID and key",
		},
		"removeSecrets on create": {ShadowConnectionInput{
			Name: "f", Provider: models.ShadowProviderOpenAI, Settings: openAISettings(), RemoveSecrets: []string{"scopedKeys"},
		}, "removeSecrets applies only when updating"},
	}
	for name, tc := range bad {
		t.Run(name, func(t *testing.T) {
			_, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, tc.in)
			require.ErrorIs(t, err, utils.ErrInvalidInput)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

// TestShadowUpdateConnection_RemoveSecrets: only an optional secret field
// can be removed, the project keys stay required, and an Admin API key
// stored by an earlier version is dropped when the platform is saved.
func TestShadowUpdateConnection_RemoveSecrets(t *testing.T) {
	// stored takes the secret as the earlier JSON may have held it, so a
	// map can carry a member the current model no longer has.
	stored := func(t *testing.T, secret any, provider string) (*repomocks.ShadowAgentRepositoryMock, uuid.UUID, **models.ShadowConnection) {
		t.Helper()
		plain, err := json.Marshal(secret)
		require.NoError(t, err)
		encrypted, err := utils.EncryptBytes(plain, shadowTestKey)
		require.NoError(t, err)
		id := uuid.New()
		existing := &models.ShadowConnection{
			ID: id, OUID: shadowTestOU, Name: "c", Provider: provider,
			Config: models.ShadowConnectionConfig{Endpoints: sa.DefaultEndpoints(provider)}, SecretEncrypted: encrypted,
		}
		var updated *models.ShadowConnection
		repo := &repomocks.ShadowAgentRepositoryMock{
			GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
				c := *existing
				return &c, nil
			},
			UpdateConnectionFunc: updateConnectionFunc(func() *models.ShadowConnection {
				c := *existing
				return &c
			}, func(c *models.ShadowConnection) { updated = c }),
		}
		return repo, id, &updated
	}
	both := models.ShadowConnectionSecret{ScopedKeys: map[string]string{"proj_a": "sk-proj-AAAAAAAAAAAAAAAA"}}
	legacy := map[string]any{"apiKey": shadowSecretKey, "scopedKeys": map[string]string{"proj_a": "sk-proj-AAAAAAAAAAAAAAAA"}}

	t.Run("an Admin key stored by an earlier version is dropped on save", func(t *testing.T) {
		repo, id, updated := stored(t, legacy, models.ShadowProviderOpenAI)
		v, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
			Name: "c", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{},
		})
		require.NoError(t, err)
		plain, err := utils.DecryptBytes((*updated).SecretEncrypted, shadowTestKey)
		require.NoError(t, err)
		assert.NotContains(t, string(plain), "apiKey")
		assert.NotContains(t, string(plain), "SECRETSECRET")
		secret, err := decryptShadowSecret((*updated).SecretEncrypted, shadowTestKey)
		require.NoError(t, err)
		assert.Equal(t, "sk-proj-AAAAAAAAAAAAAAAA", secret.ScopedKeys["proj_a"])
		assert.Equal(t, map[string]string{"scopedKeys.proj_a": "sk-p…AAAA"}, v.Connection.SecretHints)
	})
	t.Run("the Admin key cannot be removed: it is not a field", func(t *testing.T) {
		repo, id, _ := stored(t, legacy, models.ShadowProviderOpenAI)
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
			Name: "c", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{}, RemoveSecrets: []string{"apiKey"},
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Contains(t, err.Error(), `"apiKey" is not a secret field of OpenAI`)
	})
	t.Run("a stored connection with only the Admin key must add a project key", func(t *testing.T) {
		repo, id, updated := stored(t, map[string]any{"apiKey": shadowSecretKey}, models.ShadowProviderOpenAI)
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
			Name: "c", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{},
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Contains(t, err.Error(), "Project keys needs at least one ID and key")
		assert.Nil(t, *updated, "nothing is saved")
	})
	t.Run("removing every project key is refused", func(t *testing.T) {
		repo, id, updated := stored(t, both, models.ShadowProviderOpenAI)
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
			Name: "c", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{"scopedKeys": map[string]any{}},
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Nil(t, *updated, "nothing is saved")
	})
	t.Run("a required secret cannot be removed", func(t *testing.T) {
		repo, id, _ := stored(t, models.ShadowConnectionSecret{ClientSecret: "s3cr3t-value-123456"}, models.ShadowProviderFoundry)
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
			Name: "c", Provider: models.ShadowProviderFoundry,
			Settings:      map[string]any{"tenantId": "t", "clientId": "c"},
			RemoveSecrets: []string{"clientSecret"},
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Contains(t, err.Error(), "cannot be removed")
	})
	t.Run("not a secret field", func(t *testing.T) {
		repo, id, _ := stored(t, both, models.ShadowProviderOpenAI)
		for _, k := range []string{"scopedKeys", "deepInspection", "apiKey", "nope"} {
			_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
				Name: "c", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{}, RemoveSecrets: []string{k},
			})
			assert.ErrorIs(t, err, utils.ErrInvalidInput, k)
		}
	})
}

// TestShadowServiceOptions: unticked Bedrock/Google services are stored as
// DisabledServices and read back as unticked; a connection saved before the
// options existed has every service on; a Bedrock connection needs at least
// one service; the removed services are not options any more.
// TestShadowConnection_ExternalIDRemoved: the Amazon Bedrock form no longer
// has an external ID, so one is refused, and a stored one is not kept.
func TestShadowConnection_ExternalIDRemoved(t *testing.T) {
	spec, ok := sa.Provider(models.ShadowProviderBedrock)
	require.True(t, ok)
	_, has := spec.Field("externalId")
	assert.False(t, has, "the Bedrock form has no External ID field")

	settings := map[string]any{
		"regions": []any{"us-east-1"}, "accessKeyId": "AKIAIOSFODNN7EXAMPLE",
		"secretAccessKey": "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		"roleArn":         "arn:aws:iam::123456789012:role/AmpShadowDiscovery",
	}
	t.Run("an external ID is refused", func(t *testing.T) {
		withExternalID := maps.Clone(settings)
		withExternalID["externalId"] = "ext-123"
		repo := &repomocks.ShadowAgentRepositoryMock{
			ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
				return []models.ShadowConnection{}, nil
			},
		}
		_, err := newShadowSvc(repo).CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
			Name: "AWS", Provider: models.ShadowProviderBedrock, Settings: withExternalID,
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Contains(t, err.Error(), `unknown setting "externalId"`)
	})

	t.Run("the settings shown have no external ID", func(t *testing.T) {
		got := shadowSettingsOf(models.ShadowProviderBedrock, models.ShadowConnectionConfig{
			RoleARN: "arn:aws:iam::123456789012:role/AmpShadowDiscovery",
		})
		assert.NotContains(t, got, "externalId")
		assert.Equal(t, "arn:aws:iam::123456789012:role/AmpShadowDiscovery", got["roleArn"])
	})

	t.Run("a stored external ID still loads and is not written back", func(t *testing.T) {
		var cfg models.ShadowConnectionConfig
		require.NoError(t, json.Unmarshal(
			[]byte(`{"roleArn":"arn:aws:iam::123456789012:role/AmpShadowDiscovery","externalId":"ext-123"}`), &cfg))
		assert.Equal(t, "arn:aws:iam::123456789012:role/AmpShadowDiscovery", cfg.RoleARN)
		saved, err := json.Marshal(cfg)
		require.NoError(t, err)
		assert.NotContains(t, string(saved), "externalId")
		assert.NotContains(t, string(saved), "ext-123")
	})
}

func TestShadowServiceOptions(t *testing.T) {
	var stored *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(_ context.Context, c *models.ShadowConnection) error {
			stored = c
			return nil
		},
	}
	svc := newShadowSvc(repo)
	bedrock := func(name string, extra map[string]any) ShadowConnectionInput {
		settings := map[string]any{"regions": []any{"us-east-1"}, "accessKeyId": "AKIA", "secretAccessKey": "s"}
		for k, v := range extra {
			settings[k] = v
		}
		return ShadowConnectionInput{Name: name, Provider: models.ShadowProviderBedrock, Settings: settings}
	}
	v, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, bedrock("b1", map[string]any{sa.OptBedrockRegistry: false}))
	require.NoError(t, err)
	assert.Equal(t, []string{sa.OptBedrockRegistry}, stored.Config.DisabledServices)
	assert.Equal(t, false, v.Settings[sa.OptBedrockRegistry])
	assert.Equal(t, true, v.Settings[sa.OptBedrockAgentCore])
	assert.Equal(t, true, v.Settings[sa.OptBedrockClassicAgents])
	assert.Len(t, v.Settings, 6, "regions, access key ID, role and the three services; secrets are never settings")

	// Defaults: every service on.
	_, err = svc.CreateConnection(auditableCtx(t), shadowTestOU, bedrock("b2", nil))
	require.NoError(t, err)
	assert.Empty(t, stored.Config.DisabledServices)

	// A connection stored before the options existed reads as all on.
	legacy := shadowSettingsOf(models.ShadowProviderBedrock, models.ShadowConnectionConfig{Regions: []string{"us-east-1"}})
	for _, k := range []string{sa.OptBedrockAgentCore, sa.OptBedrockRegistry, sa.OptBedrockClassicAgents} {
		assert.Equal(t, true, legacy[k], k)
	}

	// The removed services are unknown settings.
	for _, k := range []string{"readCloudWatchMetrics", "readCloudTrail", "readInvocationLogging"} {
		_, err = svc.CreateConnection(auditableCtx(t), shadowTestOU, bedrock("b-"+k, map[string]any{k: false}))
		assert.ErrorIs(t, err, utils.ErrInvalidInput, k)
	}

	// Nothing selected: refused.
	_, err = svc.CreateConnection(auditableCtx(t), shadowTestOU, bedrock("b3", map[string]any{
		sa.OptBedrockAgentCore: false, sa.OptBedrockRegistry: false, sa.OptBedrockClassicAgents: false,
	}))
	require.ErrorIs(t, err, utils.ErrInvalidInput)
	assert.Contains(t, err.Error(), "Select at least one Bedrock service to scan.")

	// Google: either service can be unticked, but not both.
	google := func(name string, off ...string) ShadowConnectionInput {
		settings := map[string]any{
			"projectIds": []any{"my-agents-project"}, "locations": []any{"us-central1"}, "serviceAccountJson": `{"type":"service_account"}`,
		}
		for _, k := range off {
			settings[k] = false
		}
		return ShadowConnectionInput{Name: name, Provider: models.ShadowProviderGoogle, Settings: settings}
	}
	_, err = svc.CreateConnection(auditableCtx(t), shadowTestOU, google("g", sa.OptGoogleRegistry))
	require.NoError(t, err)
	assert.Equal(t, []string{sa.OptGoogleRegistry}, stored.Config.DisabledServices)
	_, err = svc.CreateConnection(auditableCtx(t), shadowTestOU, google("g-runtime-off", sa.OptGoogleRuntime))
	require.NoError(t, err)
	assert.Equal(t, []string{sa.OptGoogleRuntime}, stored.Config.DisabledServices)
	_, err = svc.CreateConnection(auditableCtx(t), shadowTestOU, google("g-none", sa.OptGoogleRuntime, sa.OptGoogleRegistry))
	require.ErrorIs(t, err, utils.ErrInvalidInput)
	assert.Contains(t, err.Error(), "Select at least one Google service to scan.")
	legacyGoogle := shadowSettingsOf(models.ShadowProviderGoogle, models.ShadowConnectionConfig{ProjectIDs: []string{"p-1"}})
	assert.Equal(t, true, legacyGoogle[sa.OptGoogleRuntime], "a connection stored before the option scans Agent Runtime")
	for _, k := range []string{"readMonitoring", "readAuditLogs"} {
		_, err = svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
			Name: "g-" + k, Provider: models.ShadowProviderGoogle, Settings: map[string]any{
				"projectIds": []any{"my-agents-project"}, "locations": []any{"us-central1"}, "serviceAccountJson": `{"type":"service_account"}`,
				k: false,
			},
		})
		assert.ErrorIs(t, err, utils.ErrInvalidInput, k)
	}
}

func TestShadowGetConnection_NotFoundIsNotMasked(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
	_, err := newShadowSvc(repo).GetConnection(context.Background(), shadowTestOU, uuid.New())
	assert.ErrorIs(t, err, utils.ErrShadowConnectionNotFound)

	repo.GetConnectionFunc = func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
		return nil, assert.AnError
	}
	_, err = newShadowSvc(repo).GetConnection(context.Background(), shadowTestOU, uuid.New())
	assert.NotErrorIs(t, err, utils.ErrShadowConnectionNotFound)
	assert.ErrorIs(t, err, assert.AnError)
}

// ---- scans ----

func TestShadowCreateScan(t *testing.T) {
	c1 := models.ShadowConnection{ID: uuid.New()}
	c2 := models.ShadowConnection{ID: uuid.New()}
	var created *models.ShadowScan
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{c1, c2}, nil
		},
		CreateScanFunc: func(_ context.Context, s *models.ShadowScan) error {
			created = s
			return nil
		},
	}
	svc := newShadowSvc(repo)
	// All connections.
	scan, err := svc.CreateScan(auditableCtx(t), shadowTestOU, nil)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanQueued, created.Status)
	assert.Equal(t, []string{c1.ID.String(), c2.ID.String()}, created.ConnectionIDs)
	assert.Equal(t, created, scan)

	// One connection, and a repeated ID counted once.
	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, []uuid.UUID{c2.ID, c2.ID})
	require.NoError(t, err)
	assert.Equal(t, []string{c2.ID.String()}, created.ConnectionIDs)

	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, []uuid.UUID{uuid.New()})
	assert.ErrorIs(t, err, utils.ErrInvalidInput, "a connection of another org is not found")

	repo.CreateScanFunc = func(context.Context, *models.ShadowScan) error { return utils.ErrShadowScanInProgress }
	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, nil)
	assert.ErrorIs(t, err, utils.ErrShadowScanInProgress)

	repo.ListConnectionsFunc = func(context.Context, string) ([]models.ShadowConnection, error) {
		return []models.ShadowConnection{}, nil
	}
	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, nil)
	assert.ErrorIs(t, err, utils.ErrShadowNoConnections)
}

// TestShadowCreateScan_SkipsSourceHosts: a cloud scan never includes a
// GitHub connection; its scan command runs on the customer's machine.
func TestShadowCreateScan_SkipsSourceHosts(t *testing.T) {
	cloud := models.ShadowConnection{ID: uuid.New(), Provider: models.ShadowProviderFoundry}
	gh := models.ShadowConnection{ID: uuid.New(), Provider: models.ShadowProviderGitHub}
	inventory := models.ShadowConnection{ID: uuid.New(), Provider: models.ShadowProviderCustom}
	var created *models.ShadowScan
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{gh, cloud, inventory}, nil
		},
		CreateScanFunc: func(_ context.Context, s *models.ShadowScan) error {
			created = s
			return nil
		},
	}
	svc := newShadowSvc(repo)
	_, err := svc.CreateScan(auditableCtx(t), shadowTestOU, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{cloud.ID.String()}, created.ConnectionIDs)

	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, []uuid.UUID{gh.ID})
	assert.ErrorIs(t, err, utils.ErrInvalidInput)
	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, []uuid.UUID{inventory.ID})
	assert.ErrorIs(t, err, utils.ErrInvalidInput, "an uploaded inventory is never scanned")

	repo.ListConnectionsFunc = func(context.Context, string) ([]models.ShadowConnection, error) {
		return []models.ShadowConnection{gh, inventory}, nil
	}
	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, nil)
	assert.ErrorIs(t, err, utils.ErrShadowNoConnections)
}

// ---- source hosts (GitHub) ----

func TestShadowSourceHostConnection_StoresNoSecret(t *testing.T) {
	var stored *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(_ context.Context, c *models.ShadowConnection) error {
			stored = c
			return nil
		},
	}
	svc := newShadowSvc(repo)

	// Every repository is not ticked by default, so repositories are required.
	_, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
		Name: "GitHub", Provider: models.ShadowProviderGitHub,
		Settings: map[string]any{"organization": "acme"},
	})
	assert.ErrorIs(t, err, utils.ErrInvalidInput)

	v, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
		Name: "GitHub", Provider: models.ShadowProviderGitHub,
		Settings: map[string]any{"organization": "acme", "repositories": []any{"payments"}},
	})
	require.NoError(t, err)
	assert.Nil(t, stored.SecretEncrypted)
	assert.Empty(t, stored.SecretHints)
	assert.False(t, stored.Config.AllRepositories, "not ticked by default")
	assert.True(t, stored.Config.PrivateRepositories, "ticked by default")
	assert.True(t, stored.Config.ReadCIFiles, "ticked by default")
	assert.Equal(t, true, v.Settings[sa.OptPrivateRepos])

	_, err = svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
		Name: "Public", Provider: models.ShadowProviderGitHub,
		Settings: map[string]any{"organization": "acme", sa.OptAllRepositories: true, sa.OptPrivateRepos: false},
	})
	require.NoError(t, err)
	assert.False(t, stored.Config.PrivateRepositories)

	for _, key := range []string{"personalAccessToken", "useEntra", "clientSecret"} {
		_, err = svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
			Name: "GitHub " + key, Provider: models.ShadowProviderGitHub,
			Settings: map[string]any{"organization": "acme", sa.OptAllRepositories: true, key: "x"},
		})
		assert.ErrorIs(t, err, utils.ErrInvalidInput, "%s is not a setting any more", key)
	}
}

// Azure DevOps is not a platform any more: a connection for it is refused.
func TestShadowAzureDevOpsIsNotAPlatform(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
	}
	svc := newShadowSvc(repo)
	_, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
		Name: "Azure DevOps", Provider: "azure_devops",
		Settings: map[string]any{"organization": "contoso", "allProjects": true},
	})
	assert.ErrorIs(t, err, utils.ErrInvalidInput)
	assert.Empty(t, repo.CreateConnectionCalls())
	_, ok := sa.Provider("azure_devops")
	assert.False(t, ok)
}

func TestShadowSourceHostConnection_UpdateWithoutStoredSecret(t *testing.T) {
	id := uuid.New()
	existing := &models.ShadowConnection{
		ID: id, OUID: shadowTestOU, Name: "GitHub", Provider: models.ShadowProviderGitHub,
		Config: models.ShadowConnectionConfig{
			Endpoints: sa.DefaultEndpoints(models.ShadowProviderGitHub), Organization: "acme", AllRepositories: true,
		},
		// SecretEncrypted nil: a source host stores no secret.
	}
	var updated *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
			c := *existing
			return &c, nil
		},
		UpdateConnectionFunc: updateConnectionFunc(func() *models.ShadowConnection {
			c := *existing
			return &c
		}, func(c *models.ShadowConnection) { updated = c }),
	}
	_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
		Name: "GitHub renamed", Provider: models.ShadowProviderGitHub,
		Settings: map[string]any{"organization": "acme", sa.OptAllRepositories: false, "repositories": []any{"payments"}},
	})
	require.NoError(t, err)
	assert.Nil(t, updated.SecretEncrypted)
	assert.Equal(t, []string{"payments"}, updated.Config.Repositories)
}

func TestShadowTestConnection_SourceHostIsRefused(t *testing.T) {
	gh := &models.ShadowConnection{ID: uuid.New(), OUID: shadowTestOU, Name: "GitHub", Provider: models.ShadowProviderGitHub}
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
			return gh, nil
		},
		// SaveConnectionTestFunc nil: must not be reached.
	}
	_, err := newShadowSvc(repo).TestConnection(context.Background(), shadowTestOU, gh.ID)
	assert.ErrorIs(t, err, utils.ErrInvalidInput)
}

func TestShadowClearScans(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		DeleteFinishedScansFunc: func(context.Context, string) (int64, error) { return 3, nil },
	}
	n, err := newShadowSvc(repo).ClearScans(context.Background(), shadowTestOU)
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	require.Len(t, repo.DeleteFinishedScansCalls(), 1)
	assert.Equal(t, shadowTestOU, repo.DeleteFinishedScansCalls()[0].OuID)

	repo.DeleteFinishedScansFunc = func(context.Context, string) (int64, error) { return 0, assert.AnError }
	_, err = newShadowSvc(repo).ClearScans(context.Background(), shadowTestOU)
	assert.ErrorIs(t, err, assert.AnError)
}

func TestShadowDeleteScan(t *testing.T) {
	id := uuid.New()
	repo := &repomocks.ShadowAgentRepositoryMock{
		DeleteScanFunc: func(context.Context, string, uuid.UUID) error { return nil },
	}
	require.NoError(t, newShadowSvc(repo).DeleteScan(context.Background(), shadowTestOU, id))
	require.Len(t, repo.DeleteScanCalls(), 1)
	assert.Equal(t, shadowTestOU, repo.DeleteScanCalls()[0].OuID)
	assert.Equal(t, id, repo.DeleteScanCalls()[0].ID)

	repo.DeleteScanFunc = func(context.Context, string, uuid.UUID) error { return gorm.ErrRecordNotFound }
	assert.ErrorIs(t, newShadowSvc(repo).DeleteScan(context.Background(), shadowTestOU, id), utils.ErrShadowScanNotFound)

	repo.DeleteScanFunc = func(context.Context, string, uuid.UUID) error { return utils.ErrShadowScanActive }
	assert.ErrorIs(t, newShadowSvc(repo).DeleteScan(context.Background(), shadowTestOU, id), utils.ErrShadowScanActive)

	repo.DeleteScanFunc = func(context.Context, string, uuid.UUID) error { return assert.AnError }
	err := newShadowSvc(repo).DeleteScan(context.Background(), shadowTestOU, id)
	assert.ErrorIs(t, err, assert.AnError)
	assert.NotErrorIs(t, err, utils.ErrShadowScanNotFound, "a real error is not masked as not found")
}

func TestShadowListScans(t *testing.T) {
	scans := []models.ShadowScan{{ID: uuid.New()}}
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListScansFunc: func(context.Context, string, int, int) ([]models.ShadowScan, int64, error) {
			return scans, 31, nil
		},
	}
	list, total, err := newShadowSvc(repo).ListScans(context.Background(), shadowTestOU, 10, 20)
	require.NoError(t, err)
	assert.Equal(t, scans, list)
	assert.Equal(t, 31, total)
	call := repo.ListScansCalls()[0]
	assert.Equal(t, shadowTestOU, call.OuID)
	assert.Equal(t, 10, call.Limit)
	assert.Equal(t, 20, call.Offset)

	// Out-of-range values fall back to the first page of 20.
	_, _, err = newShadowSvc(repo).ListScans(context.Background(), shadowTestOU, 0, -5)
	require.NoError(t, err)
	call = repo.ListScansCalls()[1]
	assert.Equal(t, 20, call.Limit)
	assert.Equal(t, 0, call.Offset)

	repo.ListScansFunc = func(context.Context, string, int, int) ([]models.ShadowScan, int64, error) {
		return nil, 0, assert.AnError
	}
	_, _, err = newShadowSvc(repo).ListScans(context.Background(), shadowTestOU, 10, 0)
	assert.ErrorIs(t, err, assert.AnError)
}

// ---- agents ----

func findingRepo(f models.ShadowFinding) *repomocks.ShadowAgentRepositoryMock {
	return &repomocks.ShadowAgentRepositoryMock{
		GetFindingFunc: func(context.Context, string, uuid.UUID) (*repositories.ShadowFindingRow, error) {
			return &repositories.ShadowFindingRow{ShadowFinding: f}, nil
		},
		ListSignalsFunc: func(context.Context, string, uuid.UUID) ([]models.ShadowFindingSignal, error) {
			return []models.ShadowFindingSignal{{Code: sa.SigOpenAIAgentObject, Source: "GET /v1/agents"}}, nil
		},
	}
}

func TestShadowGetFinding(t *testing.T) {
	other := models.ShadowFinding{ID: uuid.New(), DisplayName: "Orders agent", Provider: models.ShadowProviderBedrock}
	f := models.ShadowFinding{
		ID: uuid.New(), Provider: models.ShadowProviderFoundry, Kind: models.ShadowKindPlatformAgent,
		Related: []models.ShadowFindingRelation{
			{FindingID: other.ID.String(), Relation: "possible_duplicate"},
			{FindingID: uuid.New().String(), Relation: "possible_duplicate"}, // deleted with its connection
		},
	}
	repo := findingRepo(f)
	repo.GetFindingFunc = func(_ context.Context, _ string, id uuid.UUID) (*repositories.ShadowFindingRow, error) {
		switch id {
		case f.ID:
			return &repositories.ShadowFindingRow{ShadowFinding: f}, nil
		case other.ID:
			return &repositories.ShadowFindingRow{ShadowFinding: other}, nil
		}
		return nil, gorm.ErrRecordNotFound
	}
	v, err := newShadowSvc(repo).GetFinding(context.Background(), shadowTestOU, f.ID)
	require.NoError(t, err)
	require.Len(t, v.Signals, 1)
	require.Len(t, v.Related, 1, "a relation to a deleted agent is left out")
	assert.Equal(t, "Orders agent", v.Related[0].DisplayName)
	assert.Equal(t, models.ShadowProviderBedrock, v.Related[0].Provider)

	_, err = newShadowSvc(repo).GetFinding(context.Background(), shadowTestOU, uuid.New())
	assert.ErrorIs(t, err, utils.ErrShadowFindingNotFound)
}

func TestShadowListFindings_Validation(t *testing.T) {
	var got repositories.ShadowFindingFilter
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListFindingsFunc: func(_ context.Context, _ string, f repositories.ShadowFindingFilter) ([]repositories.ShadowFindingRow, int, error) {
			got = f
			return nil, 0, nil
		},
	}
	svc := newShadowSvc(repo)
	_, _, err := svc.ListFindings(context.Background(), shadowTestOU, repositories.ShadowFindingFilter{Provider: "openai", Limit: 0, Offset: -3})
	require.NoError(t, err)
	assert.Equal(t, 50, got.Limit)
	assert.Equal(t, 0, got.Offset)
	_, _, err = svc.ListFindings(context.Background(), shadowTestOU, repositories.ShadowFindingFilter{Provider: "acme"})
	assert.ErrorIs(t, err, utils.ErrInvalidInput)
	on := true
	_, _, err = svc.ListFindings(context.Background(), shadowTestOU, repositories.ShadowFindingFilter{Onboarded: &on})
	require.NoError(t, err)
	require.NotNil(t, got.Onboarded)
	assert.True(t, *got.Onboarded, "the onboarding filter reaches the repository")
}

func TestCorrelateShadowFindings(t *testing.T) {
	account := "/subscriptions/s/resourceGroups/rg/providers/Microsoft.CognitiveServices/accounts/acct"
	agent := models.ShadowFinding{
		ID: uuid.New(), Provider: models.ShadowProviderFoundry, Kind: models.ShadowKindPlatformAgent,
		DisplayName: "Support Bot", Attributes: map[string]any{"resourceId": account, "deployment": "gpt-4o", "agentKind": "prompt"},
	}
	external := models.ShadowFinding{
		ID: uuid.New(), Provider: models.ShadowProviderFoundry, Kind: models.ShadowKindPlatformAgent,
		DisplayName: "Orders-Agent", Attributes: map[string]any{"agentKind": "external"},
	}
	bedrock := models.ShadowFinding{ID: uuid.New(), Provider: models.ShadowProviderBedrock, Kind: models.ShadowKindRuntime, DisplayName: "orders agent"}
	unrelated := models.ShadowFinding{ID: uuid.New(), Provider: models.ShadowProviderGoogle, Kind: models.ShadowKindRuntime, DisplayName: "Support Bot"}

	rel, sig := CorrelateShadowFindings([]models.ShadowFinding{agent, external, bedrock, unrelated}, time.Now())

	assert.Empty(t, rel[agent.ID], "a Foundry agent that is not external is not matched")
	assert.Empty(t, sig[agent.ID])

	require.Len(t, rel[external.ID], 1)
	assert.Equal(t, "possible_duplicate", rel[external.ID][0].Relation)
	assert.Equal(t, bedrock.ID.String(), rel[external.ID][0].FindingID)
	assert.Equal(t, sa.SigFoundryPossibleDupOf, sig[external.ID][0].Code)
	assert.Empty(t, rel[unrelated.ID], "only Foundry external agents are matched by name")
}

// ---- persistence input: retention and the evidence catalog ----

func TestToShadowApply_AppliesRetentionAndCatalog(t *testing.T) {
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	nan := math.NaN()
	created := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	out := &sa.Result{
		Findings: []*sa.Finding{
			{
				Kind: models.ShadowKindPlatformAgent, ExternalID: "agent_1", DisplayName: "Bot", State: "active",
				ProviderCreatedAt: &created,
				OwnerHint:         models.ShadowOwnerHint{Email: "dev@example.com", Source: "GET /v1/agents"},
				Attributes: map[string]any{
					"model": "gpt-4.1", "instructions": shadowPromptMark, "system": shadowPromptMark,
					"sessionCount": 4, "models": []string{"x"},
				},
				Signals: []sa.Signal{
					{Code: sa.SigOpenAIAgentObject, Source: "GET /v1/agents", Observed: map[string]any{
						"toolCount": 1, "prompt": shadowPromptMark + strings.Repeat("x", 100), "nan": nan,
					}},
					{Code: "openai.plain_usage", Source: "GET /v1/organization/usage/completions"},
				},
			},
			// No agent evidence (only a removed code): not stored.
			{Kind: models.ShadowKindRuntime, ExternalID: "rt", Signals: []sa.Signal{{Code: "bedrock.runtime_in_use"}}},
			{Kind: "api_key", ExternalID: "key_1", Signals: []sa.Signal{{Code: sa.SigOpenAIAgentObject}}},
			{Kind: "tool_infrastructure", ExternalID: "gw", Signals: []sa.Signal{{Code: sa.SigOpenAIAgentObject}}},
			{Kind: models.ShadowKindPlatformAgent, ExternalID: " ", Signals: []sa.Signal{{Code: sa.SigOpenAIAgentObject}}},
		},
	}
	scan := &models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU}
	conn := &models.ShadowConnection{ID: uuid.New(), Provider: models.ShadowProviderOpenAI}
	started := time.Now().UTC()
	in := toShadowApply(scan, conn, out, started, started, true, log)

	assert.True(t, in.Complete)
	assert.Equal(t, started, in.ScanStartedAt)
	require.Len(t, in.Findings, 1, "only agent kinds with agent evidence and an ID are stored")
	f := in.Findings[0]
	assert.Equal(t, models.ShadowProviderOpenAI, f.Finding.Provider)
	assert.Equal(t, "active", f.Finding.State)
	assert.Equal(t, &created, f.Finding.ProviderCreatedAt)
	assert.Equal(t, "dev@example.com", f.Finding.OwnerHint.Email, "an owner the listing gives is kept")
	assert.Equal(t, map[string]any{"model": "gpt-4.1"}, f.Finding.Attributes, "only allow-listed attributes")
	require.Len(t, f.Signals, 1, "unknown and removed evidence codes are dropped")
	assert.Equal(t, sa.SigOpenAIAgentObject, f.Signals[0].Code)
	assert.Equal(t, "GET /v1/agents", f.Signals[0].Source)
	assert.NotContains(t, f.Signals[0].Observed, "prompt", "long free text is not observed data")
	assert.NotContains(t, f.Signals[0].Observed, "nan")
	assert.EqualValues(t, 1, f.Signals[0].Observed["toolCount"])

	stored, err := json.Marshal(in)
	require.NoError(t, err)
	assert.NotContains(t, string(stored), shadowPromptMark)
	assert.NotContains(t, logs.String(), shadowPromptMark)

	assert.False(t, toShadowApply(scan, conn, out, started, started, false, log).Complete)
}

// TestToShadowApply_KeepsCodeAgentEvidence stores a code agent the source
// code scan found, with its source evidence and who confirmed it.
func TestToShadowApply_KeepsCodeAgentEvidence(t *testing.T) {
	out := &sa.Result{
		Findings: []*sa.Finding{{
			Kind: models.ShadowKindCodeAgent, ExternalID: "acme/agent:src/agent.py", DisplayName: "agent",
			Attributes: map[string]any{
				"framework": "langgraph", "reviewedBy": "rules", "snippet": shadowPromptMark,
				"branch": "main", "projectPath": "/samples/support", "language": "python",
			},
			Signals: []sa.Signal{{Code: "github.d1_agent_dependency", Source: "requirements.txt"}},
		}},
	}
	scan := &models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU}
	conn := &models.ShadowConnection{ID: uuid.New(), Provider: models.ShadowProviderGitHub}
	now := time.Now().UTC()
	in := toShadowApply(scan, conn, out, now, now, true, slog.New(slog.DiscardHandler))

	require.Len(t, in.Findings, 1)
	f := in.Findings[0]
	assert.Equal(t, models.ShadowKindCodeAgent, f.Finding.Kind)
	assert.Equal(t, map[string]any{
		"framework": "langgraph", "reviewedBy": "rules", "branch": "main", "projectPath": "/samples/support", "language": "python",
	}, f.Finding.Attributes)
	require.Len(t, f.Signals, 1)
	assert.Equal(t, "github.d1_agent_dependency", f.Signals[0].Code)
	assert.Equal(t, "requirements.txt", f.Signals[0].Source)
}

func TestValidShadowKind_AgentsOnly(t *testing.T) {
	assert.True(t, validShadowKind(false, models.ShadowKindPlatformAgent))
	assert.True(t, validShadowKind(false, models.ShadowKindRuntime))
	assert.False(t, validShadowKind(false, models.ShadowKindCodeAgent), "an agent platform lists no code agents")
	assert.True(t, validShadowKind(true, models.ShadowKindCodeAgent))
	assert.False(t, validShadowKind(true, models.ShadowKindPlatformAgent), "a repository host finds code agents only")
	assert.False(t, validShadowKind(true, models.ShadowKindRuntime))
	for _, k := range []string{"api_key", "principal", "tool_infrastructure", "project", "deployment", ""} {
		assert.False(t, validShadowKind(false, k), k)
		assert.False(t, validShadowKind(true, k), k)
	}
}

func TestToShadowApply_DropsFindingsAndEvidenceOfAnotherPlatform(t *testing.T) {
	out := &sa.Result{
		Findings: []*sa.Finding{
			{
				Kind: models.ShadowKindPlatformAgent, ExternalID: "asst_1", DisplayName: "platform agent",
				Signals: []sa.Signal{{Code: "github.d1_agent_dependency", Source: "requirements.txt"}},
			},
			{
				Kind: models.ShadowKindCodeAgent, ExternalID: "acme/agent:src/agent.py", DisplayName: "agent",
				Signals: []sa.Signal{
					{Code: "bedrock.classic_agent", Source: "requirements.txt"},
					{Code: "foundry.agent_object", Source: "scan"},
					{Code: "github.d2_agent_import", Source: "src/agent.py"},
				},
			},
			{
				Kind: models.ShadowKindCodeAgent, ExternalID: "acme/other:main.py", DisplayName: "other",
				Signals: []sa.Signal{{Code: "openai.agent_object", Source: "scan"}},
			},
		},
	}
	scan := &models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU}
	conn := &models.ShadowConnection{ID: uuid.New(), Provider: models.ShadowProviderGitHub}
	now := time.Now().UTC()
	in := toShadowApply(scan, conn, out, now, now, true, slog.New(slog.DiscardHandler))

	require.Len(t, in.Findings, 1, "the platform agent and the finding with only another platform's evidence are dropped")
	f := in.Findings[0]
	assert.Equal(t, "acme/agent:src/agent.py", f.Finding.ExternalID)
	require.Len(t, f.Signals, 1)
	assert.Equal(t, "github.d2_agent_import", f.Signals[0].Code)
}

func TestConnectionOutcome(t *testing.T) {
	ok := models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK}
	skip := models.ShadowScanCallResult{Call: "b", Outcome: models.ShadowCallSkipped}
	denied := models.ShadowScanCallResult{Call: "c", Outcome: models.ShadowCallPermissionDenied, Message: "no"}
	auth := models.ShadowScanCallResult{Call: "d", Outcome: models.ShadowCallAuthFailed, Message: "bad key"}
	o, _ := connectionOutcome([]models.ShadowScanCallResult{ok, skip})
	assert.Equal(t, shadowConnectionOK, o)
	o, msg := connectionOutcome([]models.ShadowScanCallResult{ok, denied})
	assert.Equal(t, shadowConnectionPartial, o)
	assert.Contains(t, msg, "1 of 2 calls failed")
	o, _ = connectionOutcome([]models.ShadowScanCallResult{auth, skip})
	assert.Equal(t, models.ShadowCallAuthFailed, o)
	o, _ = connectionOutcome([]models.ShadowScanCallResult{denied})
	assert.Equal(t, shadowConnectionFailed, o)
}

// ---- scanner ----

type fakeShadowConnector struct {
	provider string
	scan     func(conn sa.Connection) *sa.Result
	// scanCtx, when set, is used instead of scan.
	scanCtx func(ctx context.Context, conn sa.Connection) *sa.Result
}

func (f *fakeShadowConnector) Provider() string { return f.provider }
func (f *fakeShadowConnector) Scan(ctx context.Context, conn sa.Connection) *sa.Result {
	if f.scanCtx != nil {
		return f.scanCtx(ctx, conn)
	}
	return f.scan(conn)
}

func (f *fakeShadowConnector) Test(context.Context, sa.Connection) models.ShadowConnectionTestInfo {
	return models.ShadowConnectionTestInfo{OK: true, Checks: []models.ShadowConnectionCheck{}}
}

type shadowScannerHarness struct {
	mu   sync.Mutex
	scan models.ShadowScan
	// tasks are the scan's tasks, one per connection that has no final
	// result yet; claimed and done say which a worker claimed or ended.
	tasks   []models.ShadowScanTask
	claimed map[uuid.UUID]bool
	done    map[uuid.UUID]bool
	// results are the scan's stored results, by connection.
	results map[string]models.ShadowScanConnectionResult
	applied map[string]repositories.ShadowConnectionApply
	// finished is the scan as its last task finished it.
	finished *models.ShadowScan
	// progress is every progress write, in order.
	progress []models.ShadowScanConnectionResult
	// cancelled makes the scan no longer running, as a user's cancel does.
	cancelled bool
	// pruned is the connections of every PruneScans call, in order.
	pruned [][]uuid.UUID
	repo   *repomocks.ShadowAgentRepositoryMock
}

func (h *shadowScannerHarness) cancel() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cancelled = true
}

// orderedResults returns the scan's results in its connections' order, a
// connection with none queued. Call it with h.mu held.
func (h *shadowScannerHarness) orderedResults() []models.ShadowScanConnectionResult {
	out := make([]models.ShadowScanConnectionResult, 0, len(h.scan.ConnectionIDs))
	for _, id := range h.scan.ConnectionIDs {
		r, ok := h.results[id]
		if !ok {
			r = models.ShadowScanConnectionResult{ConnectionID: id, Outcome: models.ShadowConnectionQueued}
		}
		out = append(out, r)
	}
	return out
}

// newShadowScannerHarness runs one scan over conns with an in-memory
// repository that hands out a task per connection the scan has no final
// result for (claimed with the scan's attempts), and records what each
// connection applied. Like the repository, the last task to finish finishes
// the scan, and a connection keeps no more agents than the scan has left.
func newShadowScannerHarness(scan models.ShadowScan, conns ...models.ShadowConnection) *shadowScannerHarness {
	h := &shadowScannerHarness{
		scan: scan, claimed: map[uuid.UUID]bool{}, done: map[uuid.UUID]bool{},
		results: map[string]models.ShadowScanConnectionResult{}, applied: map[string]repositories.ShadowConnectionApply{},
	}
	for _, r := range scan.Results {
		h.results[r.ConnectionID] = r
	}
	for _, id := range scan.ConnectionIDs {
		if r, ok := h.results[id]; ok && r.Outcome != models.ShadowConnectionQueued && r.Outcome != models.ShadowConnectionRunning {
			continue
		}
		h.tasks = append(h.tasks, models.ShadowScanTask{
			ID: uuid.New(), ScanID: scan.ID, OUID: scan.OUID, ConnectionID: id,
			Status: models.ShadowScanTaskQueued, Attempts: scan.Attempts,
		})
	}
	byID := map[uuid.UUID]models.ShadowConnection{}
	for _, c := range conns {
		byID[c.ID] = c
	}
	live := func(refs []repositories.ShadowScanTaskRef) []uuid.UUID {
		h.mu.Lock()
		defer h.mu.Unlock()
		out := []uuid.UUID{}
		for _, r := range refs {
			if !h.cancelled && !h.done[r.ID] {
				out = append(out, r.ID)
			}
		}
		return out
	}
	h.repo = &repomocks.ShadowAgentRepositoryMock{
		ClaimScanTasksFunc: func(
			_ context.Context, _ time.Time, _ time.Duration, limits repositories.ShadowScanClaimLimits,
		) ([]repositories.ShadowClaimedTask, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			out := []repositories.ShadowClaimedTask{}
			for _, t := range h.tasks {
				if len(out) == limits.Slots {
					break
				}
				if h.claimed[t.ID] {
					continue
				}
				h.claimed[t.ID] = true
				t.Status = models.ShadowScanTaskRunning
				s := h.scan
				s.Results = h.orderedResults()
				out = append(out, repositories.ShadowClaimedTask{Task: t, Scan: s})
			}
			return out, nil
		},
		GetConnectionFunc: func(_ context.Context, _ string, id uuid.UUID) (*models.ShadowConnection, error) {
			c, ok := byID[id]
			if !ok {
				return nil, gorm.ErrRecordNotFound
			}
			return &c, nil
		},
		// Connections run concurrently, so the mock's callbacks are too.
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return conns, nil
		},
		// As the repository does, a result of a scan no longer running is
		// refused and nothing is written.
		FinishScanTaskFunc: func(_ context.Context, in repositories.ShadowConnectionApply) (repositories.ShadowScanTaskFinish, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.cancelled || h.done[in.Task.ID] {
				return repositories.ShadowScanTaskFinish{}, utils.ErrShadowScanNotRunning
			}
			var connID string
			for _, t := range h.tasks {
				if t.ID == in.Task.ID {
					connID = t.ConnectionID
				}
			}
			out := repositories.ShadowScanTaskFinish{}
			result := *in.Result
			if in.MaxScanAgents > 0 {
				other := 0
				for id, r := range h.results {
					if id != connID {
						other += r.FindingsCount
					}
				}
				if left := max(in.MaxScanAgents-other, 0); len(in.Findings) > left {
					in.Findings, in.Complete, out.LimitReached = in.Findings[:left], false, true
					if in.OverLimitResult != nil {
						result = *in.OverLimitResult
					}
				}
			}
			result.FindingsCount = len(in.Findings)
			out.Written = len(in.Findings)
			h.results[connID] = result
			h.applied[connID] = in
			h.done[in.Task.ID] = true
			if len(h.done) < len(h.tasks) {
				return out, nil
			}
			finished := h.scan
			finished.Results = h.orderedResults()
			finished.Status = repositories.ShadowScanFinalStatus(finished.Results)
			finished.FindingsCount = repositories.ShadowResultsFindingsCount(finished.Results)
			h.finished = &finished
			out.ScanFinished, out.ScanStatus, out.ScanFindings = true, finished.Status, finished.FindingsCount
			return out, nil
		},
		ListOrgFindingsFunc: func(context.Context, string) ([]models.ShadowFinding, error) { return []models.ShadowFinding{}, nil },
		ApplyCorrelationFunc: func(context.Context, string, map[uuid.UUID][]models.ShadowFindingRelation,
			map[uuid.UUID][]models.ShadowFindingSignal,
		) error {
			return nil
		},
		RenewScanTaskLeasesFunc: func(_ context.Context, refs []repositories.ShadowScanTaskRef, _, _ time.Time) ([]uuid.UUID, error) {
			return live(refs), nil
		},
		PruneScansFunc: func(_ context.Context, _ string, ids []uuid.UUID, _ int) (int64, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.pruned = append(h.pruned, ids)
			return 0, nil
		},
		LiveScanTasksFunc: func(_ context.Context, refs []repositories.ShadowScanTaskRef) ([]uuid.UUID, error) {
			return live(refs), nil
		},
		ReleaseScanTaskLeaseFunc: func(_ context.Context, ref repositories.ShadowScanTaskRef, _ time.Time) (bool, error) {
			return len(live([]repositories.ShadowScanTaskRef{ref})) == 1, nil
		},
		UpdateScanTaskProgressFunc: func(
			_ context.Context, ref repositories.ShadowScanTaskRef, result models.ShadowScanConnectionResult,
		) (bool, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.cancelled || h.done[ref.ID] {
				return false, nil
			}
			h.progress = append(h.progress, result)
			h.results[result.ConnectionID] = result
			return true, nil
		},
	}
	return h
}

func agentResult(id string, calls ...models.ShadowScanCallResult) *sa.Result {
	return &sa.Result{
		Findings: []*sa.Finding{{
			Kind: models.ShadowKindPlatformAgent, ExternalID: id,
			Signals: []sa.Signal{{Code: sa.SigOpenAIAgentObject, Source: "GET /v1/agents"}},
		}},
		Calls: calls,
	}
}

// One platform failing (here, panicking) never breaks the others: its
// connection fails, the other's agents are saved, the scan is partial.
func TestShadowScannerIsolatesFailingProviders(t *testing.T) {
	enc, err := (&shadowAgentService{encryptionKey: shadowTestKey}).encryptSecret(models.ShadowConnectionSecret{ScopedKeys: map[string]string{"proj_a": shadowSecretKey}})
	require.NoError(t, err)
	good := models.ShadowConnection{ID: uuid.New(), OUID: shadowTestOU, Name: "good", Provider: models.ShadowProviderOpenAI, SecretEncrypted: enc}
	bad := models.ShadowConnection{ID: uuid.New(), OUID: shadowTestOU, Name: "bad", Provider: models.ShadowProviderAnthropic, SecretEncrypted: enc}
	connectors := ShadowConnectors{
		models.ShadowProviderOpenAI: &fakeShadowConnector{provider: models.ShadowProviderOpenAI, scan: func(conn sa.Connection) *sa.Result {
			assert.Equal(t, shadowSecretKey, conn.Secret.ScopedKeys["proj_a"], "the connector gets the decrypted secret")
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "GET /v1/agents", Outcome: models.ShadowCallOK, Items: 1})
		}},
		models.ShadowProviderAnthropic: &fakeShadowConnector{provider: models.ShadowProviderAnthropic, scan: func(sa.Connection) *sa.Result {
			panic("connector bug")
		}},
	}
	started := time.Now().UTC()
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1,
		StartedAt: &started, ConnectionIDs: []string{good.ID.String(), bad.ID.String()},
	}
	h := newShadowScannerHarness(scan, good, bad)
	logs := &bytes.Buffer{}
	scanner := NewShadowAgentScanner(h.repo, connectors, shadowTestKey, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	scanner.RunOnce(context.Background())

	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanPartial, h.finished.Status)
	require.Len(t, h.finished.Results, 2)
	byName := map[string]models.ShadowScanConnectionResult{}
	for _, r := range h.finished.Results {
		byName[r.ConnectionName] = r
	}
	assert.Equal(t, shadowConnectionOK, byName["good"].Outcome)
	assert.Equal(t, 1, byName["good"].FindingsCount)
	assert.Equal(t, shadowConnectionFailed, byName["bad"].Outcome)
	assert.Contains(t, byName["bad"].Calls[0].Message, "internal error")
	assert.True(t, h.applied[good.ID.String()].Complete, "every call succeeded: the listing is complete")
	assert.False(t, h.applied[bad.ID.String()].Complete, "a failed connection never marks an agent as gone")
	assert.Equal(t, started, h.applied[good.ID.String()].ScanStartedAt)
	assert.NotContains(t, logs.String(), "SECRETSECRET", "the credential is never logged")
}

// A listing is complete only when every call succeeded or was skipped on
// purpose; then the repository may mark agents that were not returned.
func TestShadowScannerCompleteListing(t *testing.T) {
	enc, err := (&shadowAgentService{encryptionKey: shadowTestKey}).encryptSecret(models.ShadowConnectionSecret{})
	require.NoError(t, err)
	cases := map[string]struct {
		calls    []models.ShadowScanCallResult
		complete bool
	}{
		"all ok":             {[]models.ShadowScanCallResult{{Call: "a", Outcome: models.ShadowCallOK}}, true},
		"ok and skipped":     {[]models.ShadowScanCallResult{{Call: "a", Outcome: models.ShadowCallOK}, {Call: "b", Outcome: models.ShadowCallSkipped}}, true},
		"one call failed":    {[]models.ShadowScanCallResult{{Call: "a", Outcome: models.ShadowCallOK}, {Call: "b", Outcome: models.ShadowCallPermissionDenied}}, false},
		"page limit reached": {[]models.ShadowScanCallResult{{Call: "a", Outcome: models.ShadowCallOK}, {Call: "a (page limit)", Outcome: models.ShadowCallFailed}}, false},
		"auth failed":        {[]models.ShadowScanCallResult{{Call: "a", Outcome: models.ShadowCallAuthFailed}}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := models.ShadowConnection{ID: uuid.New(), OUID: shadowTestOU, Name: "c", Provider: models.ShadowProviderOpenAI, SecretEncrypted: enc}
			started := time.Now().UTC()
			scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, StartedAt: &started, ConnectionIDs: []string{c.ID.String()}}
			h := newShadowScannerHarness(scan, c)
			connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
				provider: models.ShadowProviderOpenAI, scan: func(sa.Connection) *sa.Result { return agentResult("agent_1", tc.calls...) },
			}}
			NewShadowAgentScanner(h.repo, connectors, shadowTestKey, discardLogger()).RunOnce(context.Background())
			assert.Equal(t, tc.complete, h.applied[c.ID.String()].Complete)
			assert.Len(t, h.applied[c.ID.String()].Findings, 1, "the agents found are saved either way")
		})
	}
}

// A connection whose task was claimed more than shadowScanMaxAttempts times
// is given up: it fails without running, and as the scan's only connection
// it fails the scan.
func TestShadowScannerGivesUpAfterMaxAttempts(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Attempts: shadowScanMaxAttempts + 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			t.Error("a given up connection is not scanned")
			return &sa.Result{}
		},
	}}
	NewShadowAgentScanner(h.repo, connectors, shadowTestKey, discardLogger()).RunOnce(context.Background())
	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanFailed, h.finished.Status)
	assert.Contains(t, h.finished.Results[0].Message, "gave up")
	assert.Equal(t, "c", h.finished.Results[0].ConnectionName, "a given up connection gets its name")
	assert.Len(t, h.pruned, 1, "a scan given up on has finished too")
}

// TestShadowScannerLeavesPendingScans: a run claims only tasks, which only
// queued and running cloud scans have. A pending source code scan never
// expires; it waits for its results until they are published or uploaded, or
// it is cancelled. Every other repository func is nil, so any other call
// panics.
func TestShadowScannerLeavesPendingScans(t *testing.T) {
	claimed := 0
	repo := &repomocks.ShadowAgentRepositoryMock{
		ClaimScanTasksFunc: func(
			context.Context, time.Time, time.Duration, repositories.ShadowScanClaimLimits,
		) ([]repositories.ShadowClaimedTask, error) {
			claimed++
			return []repositories.ShadowClaimedTask{}, nil
		},
	}
	scanner := NewShadowAgentScanner(repo, ShadowConnectors{}, shadowTestKey, discardLogger())
	scanner.(*shadowAgentScanner).now = func() time.Time { return time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC) }
	scanner.RunOnce(context.Background())
	scanner.RunOnce(context.Background())
	assert.Equal(t, 2, claimed)
}

func TestShadowDeleteAgents(t *testing.T) {
	id := uuid.New()
	repo := &repomocks.ShadowAgentRepositoryMock{
		DeleteFindingFunc: func(_ context.Context, ou string, got uuid.UUID) (bool, error) {
			return ou == shadowTestOU && got == id, nil
		},
		DeleteFindingsFunc: func(context.Context, string) (int64, error) { return 4, nil },
	}
	svc := newShadowSvc(repo)
	require.NoError(t, svc.DeleteFinding(context.Background(), shadowTestOU, id))
	assert.ErrorIs(t, svc.DeleteFinding(context.Background(), shadowTestOU, uuid.New()), utils.ErrShadowFindingNotFound)
	assert.ErrorIs(t, svc.DeleteFinding(context.Background(), "other-ou", id), utils.ErrShadowFindingNotFound)
	n, err := svc.DeleteFindings(context.Background(), shadowTestOU)
	require.NoError(t, err)
	assert.Equal(t, 4, n)

	repo.DeleteFindingFunc = func(context.Context, string, uuid.UUID) (bool, error) { return false, errors.New("db down") }
	err = svc.DeleteFinding(context.Background(), shadowTestOU, id)
	require.Error(t, err)
	assert.NotErrorIs(t, err, utils.ErrShadowFindingNotFound)
}

// Onboarding links the agent to a registered external agent that exists in
// the project named, once.
func TestShadowOnboardAgent(t *testing.T) {
	id := uuid.New()
	row := &repositories.ShadowFindingRow{ShadowFinding: models.ShadowFinding{
		ID: id, OUID: shadowTestOU, Provider: models.ShadowProviderOpenAI, Kind: models.ShadowKindPlatformAgent, ExternalID: "agent_1",
	}}
	onboarded := false
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetFindingFunc: func(_ context.Context, ou string, got uuid.UUID) (*repositories.ShadowFindingRow, error) {
			if ou != shadowTestOU || got != id {
				return nil, gorm.ErrRecordNotFound
			}
			r := *row
			return &r, nil
		},
		ListSignalsFunc: func(context.Context, string, uuid.UUID) ([]models.ShadowFindingSignal, error) { return nil, nil },
		OnboardFindingFunc: func(_ context.Context, _ string, _ uuid.UUID, project, agent, _ string, _ time.Time) error {
			if onboarded {
				return utils.ErrShadowAlreadyOnboarded
			}
			onboarded = true
			row.LinkedProject, row.LinkedAgent = project, agent
			return nil
		},
	}
	svc := newShadowSvc(repo)
	ctx := auditableCtx(t)

	_, err := svc.Onboard(ctx, shadowTestOU, id, " ", "support-agent")
	assert.ErrorIs(t, err, utils.ErrInvalidInput, "a project is required")
	_, err = svc.Onboard(ctx, shadowTestOU, id, "default", "missing-agent")
	assert.ErrorIs(t, err, utils.ErrAgentNotFound, "only an agent that exists can be linked")
	_, err = svc.Onboard(ctx, shadowTestOU, id, "other-project", "support-agent")
	assert.ErrorIs(t, err, utils.ErrAgentNotFound, "an agent of another project is not linked")
	_, err = svc.Onboard(ctx, shadowTestOU, uuid.New(), "default", "support-agent")
	assert.ErrorIs(t, err, utils.ErrShadowFindingNotFound)
	assert.Empty(t, repo.OnboardFindingCalls(), "nothing is linked before the checks pass")

	v, err := svc.Onboard(ctx, shadowTestOU, id, " default ", "support-agent")
	require.NoError(t, err)
	assert.Equal(t, "default", v.Row.LinkedProject)
	assert.Equal(t, "support-agent", v.Row.LinkedAgent)
	assert.Len(t, repo.OnboardFindingCalls(), 1, "only the matching project is linked")
	_, err = svc.Onboard(ctx, shadowTestOU, id, "default", "support-agent")
	assert.ErrorIs(t, err, utils.ErrShadowAlreadyOnboarded)
}

// Google project IDs are checked on save: a project name with capitals or a
// 21-digit service account ID is refused with what to enter instead.
func TestShadowGoogleProjectIDs(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(context.Context, *models.ShadowConnection) error { return nil },
	}
	svc := newShadowSvc(repo)
	create := func(project string) error {
		_, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
			Name: "g-" + project, Provider: models.ShadowProviderGoogle, Settings: map[string]any{
				"projectIds": []any{project}, "locations": []any{"us-central1"},
				"serviceAccountJson": `{"type":"service_account"}`,
			},
		})
		return err
	}
	for _, ok := range []string{"shadow-agent-discovery-sasindu", "my-agents-1", "example.com:my-project", "812584083435"} {
		assert.NoError(t, create(ok), ok)
	}
	for _, bad := range []string{"Shadow-agent-Discovery-sasindu", "106904982347791141658", "ab", "1project", "ends-with-"} {
		err := create(bad)
		require.ErrorIs(t, err, utils.ErrInvalidInput, bad)
		assert.Contains(t, err.Error(), "is not a Google Cloud project ID", bad)
	}
}

// Bring your own inventory is saved with no setting and no secret: its
// agents come from uploaded files. An Agents URL or API key is refused.
func TestShadowCustomInventoryStoresNoSecret(t *testing.T) {
	var saved *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(_ context.Context, c *models.ShadowConnection) error {
			saved = c
			return nil
		},
	}
	svc := newShadowSvc(repo)
	for _, old := range []map[string]any{
		{"agentsUrl": "https://agents.example.com/v1/agents"}, {"apiKey": "x"},
	} {
		_, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
			Name: "old", Provider: models.ShadowProviderCustom, Settings: old,
		})
		assert.ErrorIs(t, err, utils.ErrInvalidInput, "the HTTP inventory settings are gone")
	}
	v, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
		Name: "inventory", Provider: models.ShadowProviderCustom,
	})
	require.NoError(t, err)
	require.NotNil(t, saved)
	assert.Nil(t, saved.SecretEncrypted, "no secret is stored")
	assert.Empty(t, saved.SecretHints)
	assert.Empty(t, v.Settings)
}

// ---- a source in a queued or running scan ----

// A source that a queued or running scan includes cannot be deleted: the
// repository refuses it, the service passes the refusal on as it is, and the
// audit trail records a failed delete.
func TestShadowDeleteConnection_RefusedWhileScanned(t *testing.T) {
	conn := models.ShadowConnection{
		ID: uuid.New(), OUID: shadowTestOU, Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
		Config: models.ShadowConnectionConfig{Endpoints: sa.DefaultEndpoints(models.ShadowProviderOpenAI)},
	}
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
			c := conn
			return &c, nil
		},
		DeleteConnectionFunc: func(context.Context, string, uuid.UUID) (bool, error) {
			return false, utils.ErrShadowConnectionScanActive
		},
	}
	rec := newCaptureRecorder()
	err := newShadowSvc(repo).DeleteConnection(audit.WithRecorder(context.Background(), rec), shadowTestOU, conn.ID)
	require.ErrorIs(t, err, utils.ErrShadowConnectionScanActive)
	assert.NotErrorIs(t, err, utils.ErrShadowConnectionNotFound)
	require.Len(t, rec.events, 2, "the intent record and its completion")
	assert.Equal(t, audit.OutcomeFailure, rec.events[1].Outcome)
}

// While a queued or running scan includes a source, an update that changes
// its credential or any endpoint is refused; a rename is not.
func TestShadowUpdateConnection_CredentialChangeRefusedWhileScanned(t *testing.T) {
	const storedKey = "sk-proj-AAAAAAAAAAAAAAAA"
	// newConn holds one OpenAI connection that a running scan includes: the
	// mock refuses what the repository refuses, a credential change.
	newConn := func() (*repomocks.ShadowAgentRepositoryMock, *models.ShadowConnection, *[]bool) {
		repo, stored := storedShadowConnection(t, models.ShadowConnection{
			ID: uuid.New(), Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
			Config: models.ShadowConnectionConfig{
				Endpoints: sa.DefaultEndpoints(models.ShadowProviderOpenAI), ScopedKeyIDs: []string{"proj_a"},
			},
		}, models.ShadowConnectionSecret{ScopedKeys: map[string]string{"proj_a": storedKey}})
		var asked []bool
		save := repo.UpdateConnectionFunc
		repo.UpdateConnectionFunc = func(
			ctx context.Context, ouID string, id uuid.UUID, change func(*models.ShadowConnection) (bool, error),
		) (*models.ShadowConnection, error) {
			return save(ctx, ouID, id, func(c *models.ShadowConnection) (bool, error) {
				credentialChanged, err := change(c)
				if err != nil {
					return false, err
				}
				asked = append(asked, credentialChanged)
				if credentialChanged {
					return false, utils.ErrShadowConnectionCredentialScanActive
				}
				return false, nil
			})
		}
		return repo, stored, &asked
	}

	refused := map[string]ShadowConnectionInput{
		"a new key": {
			Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
			Settings: map[string]any{"scopedKeys": map[string]any{"proj_a": "sk-proj-BBBBBBBBBBBBBBBB"}},
		},
		"an endpoint path on the same host": {
			Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
			Endpoints: map[string]string{sa.EPOpenAIAPI: "https://api.openai.com/v2"},
		},
	}
	for name, in := range refused {
		t.Run(name+" is refused", func(t *testing.T) {
			repo, stored, asked := newConn()
			rec := newCaptureRecorder()
			_, err := newShadowSvc(repo).UpdateConnection(
				audit.WithRecorder(context.Background(), rec), shadowTestOU, stored.ID, in)
			require.ErrorIs(t, err, utils.ErrShadowConnectionCredentialScanActive)
			assert.Equal(t, []bool{true}, *asked)
			assert.Equal(t, "https://api.openai.com/v1", stored.Config.Endpoints[sa.EPOpenAIAPI], "nothing is saved")
			require.Len(t, rec.events, 2, "the intent record and its completion")
			assert.Equal(t, audit.OutcomeFailure, rec.events[1].Outcome)
		})
	}

	t.Run("a rename is saved", func(t *testing.T) {
		repo, stored, asked := newConn()
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
			Name: "OpenAI renamed", Provider: models.ShadowProviderOpenAI,
			Settings: map[string]any{"scopedKeys": map[string]any{"proj_a": ""}},
		})
		require.NoError(t, err)
		assert.Equal(t, []bool{false}, *asked)
		assert.Equal(t, "OpenAI renamed", stored.Name)
		secret, err := decryptShadowSecret(stored.SecretEncrypted, shadowTestKey)
		require.NoError(t, err)
		assert.Equal(t, storedKey, secret.ScopedKeys["proj_a"])
	})
}

// An update applies to the connection the repository reads in its
// transaction, not to an earlier read: a rename saved after another update
// replaced the key keeps the new key.
func TestShadowUpdateConnection_StartsFromTheStoredConnection(t *testing.T) {
	const oldKey, newKey = "sk-proj-AAAAAAAAAAAAAAAA", "sk-proj-BBBBBBBBBBBBBBBB"
	repo, stored := storedShadowConnection(t, models.ShadowConnection{
		ID: uuid.New(), Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
		Config: models.ShadowConnectionConfig{
			Endpoints: sa.DefaultEndpoints(models.ShadowProviderOpenAI), ScopedKeyIDs: []string{"proj_a"},
		},
	}, models.ShadowConnectionSecret{ScopedKeys: map[string]string{"proj_a": oldKey}})
	earlier := *stored
	repo.GetConnectionFunc = func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
		cp := earlier
		return &cp, nil
	}
	_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
		Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
		Settings: map[string]any{"scopedKeys": map[string]any{"proj_a": newKey}},
	})
	require.NoError(t, err)

	var credentialChanged []bool
	save := repo.UpdateConnectionFunc
	repo.UpdateConnectionFunc = func(
		ctx context.Context, ouID string, id uuid.UUID, change func(*models.ShadowConnection) (bool, error),
	) (*models.ShadowConnection, error) {
		return save(ctx, ouID, id, func(c *models.ShadowConnection) (bool, error) {
			changed, err := change(c)
			credentialChanged = append(credentialChanged, changed)
			return changed, err
		})
	}
	_, err = newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
		Name: "OpenAI renamed", Provider: models.ShadowProviderOpenAI,
		Settings: map[string]any{"scopedKeys": map[string]any{"proj_a": ""}},
	})
	require.NoError(t, err)
	assert.Equal(t, []bool{false}, credentialChanged, "a rename does not change the credential")
	assert.Equal(t, "OpenAI renamed", stored.Name)
	secret, err := decryptShadowSecret(stored.SecretEncrypted, shadowTestKey)
	require.NoError(t, err)
	assert.Equal(t, newKey, secret.ScopedKeys["proj_a"], "the new key is kept")
	assert.Empty(t, repo.GetConnectionCalls(), "the earlier read is not used")
}

// The settings that name the identity a secret belongs to count as part of
// the credential, and so does any endpoint change; scope settings do not.
func TestShadowCredentialConfigChanged(t *testing.T) {
	base := func() models.ShadowConnectionConfig {
		return models.ShadowConnectionConfig{
			Endpoints: map[string]string{"api": "https://example.com/v1"},
			TenantID:  "t", ClientID: "c", AccessKeyID: "AKIA", RoleARN: "arn:r",
			Regions: []string{"us-east-1"}, SubscriptionIDs: []string{"s"},
		}
	}
	changed := map[string]func(*models.ShadowConnectionConfig){
		"endpoint path":  func(c *models.ShadowConnectionConfig) { c.Endpoints["api"] = "https://example.com/v2" },
		"endpoint added": func(c *models.ShadowConnectionConfig) { c.Endpoints["other"] = "https://example.com" },
		"tenant":         func(c *models.ShadowConnectionConfig) { c.TenantID = "t2" },
		"client":         func(c *models.ShadowConnectionConfig) { c.ClientID = "c2" },
		"access key ID":  func(c *models.ShadowConnectionConfig) { c.AccessKeyID = "AKIB" },
		"role":           func(c *models.ShadowConnectionConfig) { c.RoleARN = "arn:r2" },
	}
	for name, edit := range changed {
		after := base()
		edit(&after)
		assert.True(t, shadowCredentialConfigChanged(base(), after), name)
	}
	same := map[string]func(*models.ShadowConnectionConfig){
		"nothing":       func(*models.ShadowConnectionConfig) {},
		"regions":       func(c *models.ShadowConnectionConfig) { c.Regions = []string{"eu-west-1"} },
		"subscriptions": func(c *models.ShadowConnectionConfig) { c.SubscriptionIDs = nil },
	}
	for name, edit := range same {
		after := base()
		edit(&after)
		assert.False(t, shadowCredentialConfigChanged(base(), after), name)
	}
}

func TestShadowListFindings_SearchAlsoMatchesPlatformNames(t *testing.T) {
	var got []repositories.ShadowFindingFilter
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListFindingsFunc: func(_ context.Context, _ string, f repositories.ShadowFindingFilter) ([]repositories.ShadowFindingRow, int, error) {
			got = append(got, f)
			return []repositories.ShadowFindingRow{}, 0, nil
		},
	}
	svc := newShadowSvc(repo)
	for _, search := range []string{" anthropic ", "inventory", "no such platform", ""} {
		_, _, err := svc.ListFindings(context.Background(), shadowTestOU, repositories.ShadowFindingFilter{Search: search})
		require.NoError(t, err)
	}
	require.Len(t, got, 4)
	assert.Equal(t, []string{models.ShadowProviderAnthropic}, got[0].SearchProviders, "case and spaces are ignored")
	assert.Equal(t, []string{models.ShadowProviderCustom}, got[1].SearchProviders, "part of the name matches")
	assert.Empty(t, got[2].SearchProviders)
	assert.Empty(t, got[3].SearchProviders, "no search, no platform")
}
