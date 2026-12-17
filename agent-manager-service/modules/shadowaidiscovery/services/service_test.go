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

// Package services is Shadow AI Discovery's service layer: platform connections, scans and the agents they found.
// It is main's services/shadow_agent_service.go, ported to the module: a connection's credential is kept in the
// module's secrets (rt.Secrets()), the caller comes from modkit, and the routes record the audit trail.
package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories/repomocks"
	sa "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents"
)

// These are main's service tests (services/shadow_agent_service_unit_test.go),
// ported to the module: the credential is in the module's secrets and the
// route writes the audit record. The scan worker's tests come with the worker.

const (
	shadowTestOU     = "ou-1"
	shadowSecretKey  = "sk-admin-SECRETSECRETSECRET-wxyz"
	shadowPromptMark = "SECRET-PROMPT-MARKER"
)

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
		CreateConnectionFunc: func(_ context.Context, c *models.ShadowConnection, also repositories.TxStep) error {
			if err := runStep(also); err != nil {
				return err
			}
			stored = c
			return nil
		},
	}
	svc := newShadowSvc(repo)
	v, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, openAIInput())
	require.NoError(t, err)
	require.NotNil(t, stored)

	assert.Equal(t, shadowTestOU, stored.OrgID)
	assert.NotContains(t, fmt.Sprintf("%+v", *stored), shadowProjectKey, "the row holds only hints; the key is in the module's secrets")
	secret, err := storedSecret(stored)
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
			assert.ErrorIs(t, err, models.ErrInvalidInput)
		})
	}
}

func TestShadowCreateConnection_CustomEndpointWarnsButIsAllowed(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(_ context.Context, _ *models.ShadowConnection, also repositories.TxStep) error {
			return runStep(also)
		},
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
		CreateConnectionFunc: func(_ context.Context, c *models.ShadowConnection, also repositories.TxStep) error {
			if err := runStep(also); err != nil {
				return err
			}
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
	id := uuid.New()
	existing := &models.ShadowConnection{
		ID: id, OrgID: shadowTestOU, Name: "OpenAI", Provider: models.ShadowProviderOpenAI,
		Config: models.ShadowConnectionConfig{Endpoints: sa.DefaultEndpoints(models.ShadowProviderOpenAI)},
	}
	require.NoError(t, putStoredSecret(existing, models.ShadowConnectionSecret{
		ScopedKeys: map[string]string{"proj_a": "sk-proj-AAAAAAAAAAAAAAAA"},
	}))
	var updated *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
			c := *existing
			return &c, nil
		},
		UpdateConnectionFunc: func(_ context.Context, c *models.ShadowConnection, also repositories.TxStep) error {
			if err := runStep(also); err != nil {
				return err
			}
			updated = c
			return nil
		},
	}
	svc := newShadowSvc(repo)
	_, err := svc.UpdateConnection(ctx, shadowTestOU, id, ShadowConnectionInput{
		Name: "OpenAI renamed", Provider: models.ShadowProviderOpenAI,
		// An empty value for a known project key keeps the stored key.
		Settings: map[string]any{"scopedKeys": map[string]any{"proj_a": ""}},
	})
	require.NoError(t, err)
	secret, err := storedSecret(updated)
	require.NoError(t, err)
	assert.Equal(t, "sk-proj-AAAAAAAAAAAAAAAA", secret.ScopedKeys["proj_a"])
	assert.Equal(t, []string{"proj_a"}, updated.Config.ScopedKeyIDs)

	_, err = svc.UpdateConnection(ctx, shadowTestOU, id, ShadowConnectionInput{
		Name: "x", Provider: models.ShadowProviderAnthropic, Settings: map[string]any{},
	})
	assert.ErrorIs(t, err, models.ErrInvalidInput, "the provider cannot change")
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
		secret, err := storedSecret(c)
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
			require.ErrorIs(t, err, models.ErrInvalidInput, name)
			assert.Contains(t, err.Error(), "endpoint host changed", name)
			assert.Empty(t, repo.UpdateConnectionCalls(), name)
		}
	})

	t.Run("host change with a new key is saved", func(t *testing.T) {
		repo, stored := newConn()
		rec := &shadowDetailRecorder{}
		ctx := modkit.WithAuditScope(context.Background(), rec)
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
		ctx := modkit.WithAuditScope(context.Background(), rec)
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
		const storedAccessKey = "aaaaaaaaaaaaaaaaaaaaaaaa"
		newBedrock := func() (*repomocks.ShadowAgentRepositoryMock, *models.ShadowConnection) {
			return storedShadowConnection(t, models.ShadowConnection{
				ID: uuid.New(), Name: "Bedrock", Provider: models.ShadowProviderBedrock,
				Config: models.ShadowConnectionConfig{
					Endpoints: sa.DefaultEndpoints(models.ShadowProviderBedrock),
					Regions:   []string{"us-east-1"}, AccessKeyID: "AKIAEXAMPLE",
				},
			}, models.ShadowConnectionSecret{SecretAccessKey: storedAccessKey})
		}
		settings := map[string]any{"regions": []any{"us-east-1"}, "accessKeyId": "AKIAEXAMPLE"}

		repo, stored := newBedrock()
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
			Name: "Bedrock", Provider: models.ShadowProviderBedrock, Settings: settings,
			Endpoints: map[string]string{sa.ValueOverrideKey(sa.EPBedrockAgent, "us-east-1"): "https://attacker.example"},
		})
		require.ErrorIs(t, err, models.ErrInvalidInput)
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
		secret, err := storedSecret(stored)
		require.NoError(t, err)
		assert.Equal(t, storedAccessKey, secret.SecretAccessKey)
	})

	t.Run("a source host has no credential, so its server can change", func(t *testing.T) {
		repo, stored := storedShadowConnection(t, models.ShadowConnection{
			ID: uuid.New(), Name: "GitHub", Provider: models.ShadowProviderGitHub,
			Config: models.ShadowConnectionConfig{
				Endpoints: sa.DefaultEndpoints(models.ShadowProviderGitHub), Organization: "acme", AllRepositories: true,
			},
		}, models.ShadowConnectionSecret{})
		require.NoError(t, testSecrets.Delete(context.Background(), stored.OrgID, shadowSecretPath(stored.ID)))
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
			Name: "GitHub", Provider: models.ShadowProviderGitHub,
			// A self-hosted server over plain http is supported.
			Endpoints: map[string]string{sa.EPGitHubAPI: "http://ghes.example.com/api/v3"},
			Settings:  map[string]any{"organization": "acme", sa.OptAllRepositories: true},
		})
		require.NoError(t, err)
		assert.Equal(t, "http://ghes.example.com/api/v3", stored.Config.Endpoints[sa.EPGitHubAPI])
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
		CreateConnectionFunc: func(_ context.Context, _ *models.ShadowConnection, also repositories.TxStep) error {
			return runStep(also)
		},
	}
	in := openAIInput()
	in.Endpoints = map[string]string{sa.EPOpenAIAPI: "http://gateway.example.com/v1"}
	_, err := newShadowSvc(repo).CreateConnection(auditableCtx(t), shadowTestOU, in)
	require.ErrorIs(t, err, models.ErrInvalidInput)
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
	_, err = newShadowSvc(upd).UpdateConnection(auditableCtx(t), shadowTestOU, stored.ID, ShadowConnectionInput{
		Name: "Bedrock", Provider: models.ShadowProviderBedrock,
		Settings: map[string]any{
			"regions": []any{"us-east-1"}, "accessKeyId": "AKIAEXAMPLE", "secretAccessKey": "bbbbbbbbbbbbbbbbbbbbbbbb",
		},
		Endpoints: map[string]string{sa.ValueOverrideKey(sa.EPBedrockAgent, "us-east-1"): "http://gateway.example.com"},
	})
	require.ErrorIs(t, err, models.ErrInvalidInput)
	assert.Contains(t, err.Error(), "us-east-1")
	assert.Empty(t, upd.UpdateConnectionCalls())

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

	v, err := newShadowSvcAllowingPrivate(repo).CreateConnection(auditableCtx(t), shadowTestOU, in)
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
		CreateConnectionFunc: func(_ context.Context, _ *models.ShadowConnection, also repositories.TxStep) error {
			return runStep(also)
		},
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
			require.ErrorIs(t, err, models.ErrInvalidInput)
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
		id := uuid.New()
		existing := &models.ShadowConnection{
			ID: id, OrgID: shadowTestOU, Name: "c", Provider: provider,
			Config: models.ShadowConnectionConfig{Endpoints: sa.DefaultEndpoints(provider)},
		}
		require.NoError(t, testSecrets.Put(context.Background(), shadowTestOU, shadowSecretPath(id), string(plain)))
		var updated *models.ShadowConnection
		repo := &repomocks.ShadowAgentRepositoryMock{
			GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
				c := *existing
				return &c, nil
			},
			UpdateConnectionFunc: func(_ context.Context, c *models.ShadowConnection, also repositories.TxStep) error {
				if err := runStep(also); err != nil {
					return err
				}
				updated = c
				return nil
			},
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
		plain := rawStoredSecret(*updated)
		assert.NotContains(t, plain, "apiKey")
		assert.NotContains(t, plain, "SECRETSECRET")
		secret, err := storedSecret((*updated))
		require.NoError(t, err)
		assert.Equal(t, "sk-proj-AAAAAAAAAAAAAAAA", secret.ScopedKeys["proj_a"])
		assert.Equal(t, map[string]string{"scopedKeys.proj_a": "sk-p…AAAA"}, v.Connection.SecretHints)
	})
	t.Run("the Admin key cannot be removed: it is not a field", func(t *testing.T) {
		repo, id, _ := stored(t, legacy, models.ShadowProviderOpenAI)
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
			Name: "c", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{}, RemoveSecrets: []string{"apiKey"},
		})
		require.ErrorIs(t, err, models.ErrInvalidInput)
		assert.Contains(t, err.Error(), `"apiKey" is not a secret field of OpenAI`)
	})
	t.Run("a stored connection with only the Admin key must add a project key", func(t *testing.T) {
		repo, id, _ := stored(t, map[string]any{"apiKey": shadowSecretKey}, models.ShadowProviderOpenAI)
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
			Name: "c", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{},
		})
		require.ErrorIs(t, err, models.ErrInvalidInput)
		assert.Contains(t, err.Error(), "Project keys needs at least one ID and key")
		assert.Empty(t, repo.UpdateConnectionCalls())
	})
	t.Run("removing every project key is refused", func(t *testing.T) {
		repo, id, _ := stored(t, both, models.ShadowProviderOpenAI)
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
			Name: "c", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{"scopedKeys": map[string]any{}},
		})
		require.ErrorIs(t, err, models.ErrInvalidInput)
		assert.Empty(t, repo.UpdateConnectionCalls())
	})
	t.Run("a required secret cannot be removed", func(t *testing.T) {
		repo, id, _ := stored(t, models.ShadowConnectionSecret{ClientSecret: "s3cr3t-value-123456"}, models.ShadowProviderFoundry)
		_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
			Name: "c", Provider: models.ShadowProviderFoundry,
			Settings:      map[string]any{"tenantId": "t", "clientId": "c"},
			RemoveSecrets: []string{"clientSecret"},
		})
		require.ErrorIs(t, err, models.ErrInvalidInput)
		assert.Contains(t, err.Error(), "cannot be removed")
	})
	t.Run("not a secret field", func(t *testing.T) {
		repo, id, _ := stored(t, both, models.ShadowProviderOpenAI)
		for _, k := range []string{"scopedKeys", "deepInspection", "apiKey", "nope"} {
			_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
				Name: "c", Provider: models.ShadowProviderOpenAI, Settings: map[string]any{}, RemoveSecrets: []string{k},
			})
			assert.ErrorIs(t, err, models.ErrInvalidInput, k)
		}
	})
}

// TestShadowServiceOptions: unticked Bedrock/Google services are stored as
// DisabledServices and read back as unticked; a connection saved before the
// options existed has every service on; a Bedrock connection needs at least
// one service; the removed services are not options any more.
func TestShadowServiceOptions(t *testing.T) {
	var stored *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(_ context.Context, c *models.ShadowConnection, also repositories.TxStep) error {
			if err := runStep(also); err != nil {
				return err
			}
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
	assert.Len(t, v.Settings, 7, "regions, access key ID, role, external ID and the three services; secrets are never settings")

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
		assert.ErrorIs(t, err, models.ErrInvalidInput, k)
	}

	// Nothing selected: refused.
	_, err = svc.CreateConnection(auditableCtx(t), shadowTestOU, bedrock("b3", map[string]any{
		sa.OptBedrockAgentCore: false, sa.OptBedrockRegistry: false, sa.OptBedrockClassicAgents: false,
	}))
	require.ErrorIs(t, err, models.ErrInvalidInput)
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
	require.ErrorIs(t, err, models.ErrInvalidInput)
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
		assert.ErrorIs(t, err, models.ErrInvalidInput, k)
	}
}

func TestShadowGetConnection_NotFoundIsNotMasked(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
	_, err := newShadowSvc(repo).GetConnection(context.Background(), shadowTestOU, uuid.New())
	assert.ErrorIs(t, err, models.ErrShadowConnectionNotFound)

	repo.GetConnectionFunc = func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
		return nil, assert.AnError
	}
	_, err = newShadowSvc(repo).GetConnection(context.Background(), shadowTestOU, uuid.New())
	assert.NotErrorIs(t, err, models.ErrShadowConnectionNotFound)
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
	assert.ErrorIs(t, err, models.ErrInvalidInput, "a connection of another org is not found")

	repo.CreateScanFunc = func(context.Context, *models.ShadowScan) error { return models.ErrShadowScanInProgress }
	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, nil)
	assert.ErrorIs(t, err, models.ErrShadowScanInProgress)

	repo.ListConnectionsFunc = func(context.Context, string) ([]models.ShadowConnection, error) {
		return []models.ShadowConnection{}, nil
	}
	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, nil)
	assert.ErrorIs(t, err, models.ErrShadowNoConnections)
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
	assert.ErrorIs(t, err, models.ErrInvalidInput)
	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, []uuid.UUID{inventory.ID})
	assert.ErrorIs(t, err, models.ErrInvalidInput, "an uploaded inventory is never scanned")

	repo.ListConnectionsFunc = func(context.Context, string) ([]models.ShadowConnection, error) {
		return []models.ShadowConnection{gh, inventory}, nil
	}
	_, err = svc.CreateScan(auditableCtx(t), shadowTestOU, nil)
	assert.ErrorIs(t, err, models.ErrShadowNoConnections)
}

// ---- source hosts (GitHub) ----

func TestShadowSourceHostConnection_StoresNoSecret(t *testing.T) {
	var stored *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(_ context.Context, c *models.ShadowConnection, also repositories.TxStep) error {
			if err := runStep(also); err != nil {
				return err
			}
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
	assert.ErrorIs(t, err, models.ErrInvalidInput)

	v, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
		Name: "GitHub", Provider: models.ShadowProviderGitHub,
		Settings: map[string]any{"organization": "acme", "repositories": []any{"payments"}},
	})
	require.NoError(t, err)
	assert.False(t, hasStoredSecret(stored))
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
		assert.ErrorIs(t, err, models.ErrInvalidInput, "%s is not a setting any more", key)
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
	assert.ErrorIs(t, err, models.ErrInvalidInput)
	assert.Empty(t, repo.CreateConnectionCalls())
	_, ok := sa.Provider("azure_devops")
	assert.False(t, ok)
}

func TestShadowSourceHostConnection_UpdateWithoutStoredSecret(t *testing.T) {
	id := uuid.New()
	existing := &models.ShadowConnection{
		ID: id, OrgID: shadowTestOU, Name: "GitHub", Provider: models.ShadowProviderGitHub,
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
		UpdateConnectionFunc: func(_ context.Context, c *models.ShadowConnection, also repositories.TxStep) error {
			if err := runStep(also); err != nil {
				return err
			}
			updated = c
			return nil
		},
	}
	_, err := newShadowSvc(repo).UpdateConnection(auditableCtx(t), shadowTestOU, id, ShadowConnectionInput{
		Name: "GitHub renamed", Provider: models.ShadowProviderGitHub,
		Settings: map[string]any{"organization": "acme", sa.OptAllRepositories: false, "repositories": []any{"payments"}},
	})
	require.NoError(t, err)
	assert.False(t, hasStoredSecret(updated))
	assert.Equal(t, []string{"payments"}, updated.Config.Repositories)
}

func TestShadowTestConnection_SourceHostIsRefused(t *testing.T) {
	gh := &models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Name: "GitHub", Provider: models.ShadowProviderGitHub}
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
			return gh, nil
		},
		// SaveConnectionTestFunc nil: must not be reached.
	}
	_, err := newShadowSvc(repo).TestConnection(context.Background(), shadowTestOU, gh.ID)
	assert.ErrorIs(t, err, models.ErrInvalidInput)
}

func TestShadowClearScans(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		DeleteFinishedScansFunc: func(context.Context, string) (int64, error) { return 3, nil },
	}
	n, err := newShadowSvc(repo).ClearScans(context.Background(), shadowTestOU)
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	require.Len(t, repo.DeleteFinishedScansCalls(), 1)
	assert.Equal(t, shadowTestOU, repo.DeleteFinishedScansCalls()[0].OrgID)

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
	assert.Equal(t, shadowTestOU, repo.DeleteScanCalls()[0].OrgID)
	assert.Equal(t, id, repo.DeleteScanCalls()[0].ID)

	repo.DeleteScanFunc = func(context.Context, string, uuid.UUID) error { return gorm.ErrRecordNotFound }
	assert.ErrorIs(t, newShadowSvc(repo).DeleteScan(context.Background(), shadowTestOU, id), models.ErrShadowScanNotFound)

	repo.DeleteScanFunc = func(context.Context, string, uuid.UUID) error { return models.ErrShadowScanActive }
	assert.ErrorIs(t, newShadowSvc(repo).DeleteScan(context.Background(), shadowTestOU, id), models.ErrShadowScanActive)

	repo.DeleteScanFunc = func(context.Context, string, uuid.UUID) error { return assert.AnError }
	err := newShadowSvc(repo).DeleteScan(context.Background(), shadowTestOU, id)
	assert.ErrorIs(t, err, assert.AnError)
	assert.NotErrorIs(t, err, models.ErrShadowScanNotFound, "a real error is not masked as not found")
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
	assert.Equal(t, shadowTestOU, call.OrgID)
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
	other := models.ShadowFinding{ID: uuid.New(), DisplayName: optionalText("Orders agent"), Provider: models.ShadowProviderBedrock}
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
	assert.ErrorIs(t, err, models.ErrShadowFindingNotFound)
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
	assert.ErrorIs(t, err, models.ErrInvalidInput)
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
		DisplayName: optionalText("Support Bot"), Attributes: map[string]any{"resourceId": account, "deployment": "gpt-4o", "agentKind": "prompt"},
	}
	external := models.ShadowFinding{
		ID: uuid.New(), Provider: models.ShadowProviderFoundry, Kind: models.ShadowKindPlatformAgent,
		DisplayName: optionalText("Orders-Agent"), Attributes: map[string]any{"agentKind": "external"},
	}
	bedrock := models.ShadowFinding{ID: uuid.New(), Provider: models.ShadowProviderBedrock, Kind: models.ShadowKindRuntime, DisplayName: optionalText("orders agent")}
	unrelated := models.ShadowFinding{ID: uuid.New(), Provider: models.ShadowProviderGoogle, Kind: models.ShadowKindRuntime, DisplayName: optionalText("Support Bot")}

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
	scan := &models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU}
	conn := &models.ShadowConnection{ID: uuid.New(), Provider: models.ShadowProviderOpenAI}
	started := time.Now().UTC()
	in := toShadowApply(scan, conn, out, started, started, true, log)

	assert.True(t, in.Complete)
	assert.Equal(t, started, in.ScanStartedAt)
	require.Len(t, in.Findings, 1, "only agent kinds with agent evidence and an ID are stored")
	f := in.Findings[0]
	assert.Equal(t, models.ShadowProviderOpenAI, f.Finding.Provider)
	assert.Equal(t, "active", deref(f.Finding.State))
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
	scan := &models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU}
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
	scan := &models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU}
	conn := &models.ShadowConnection{ID: uuid.New(), Provider: models.ShadowProviderGitHub}
	now := time.Now().UTC()
	in := toShadowApply(scan, conn, out, now, now, true, slog.New(slog.DiscardHandler))

	require.Len(t, in.Findings, 1, "the platform agent and the finding with only another platform's evidence are dropped")
	f := in.Findings[0]
	assert.Equal(t, "acme/agent:src/agent.py", f.Finding.ExternalID)
	require.Len(t, f.Signals, 1)
	assert.Equal(t, "github.d2_agent_import", f.Signals[0].Code)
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
	assert.ErrorIs(t, svc.DeleteFinding(context.Background(), shadowTestOU, uuid.New()), models.ErrShadowFindingNotFound)
	assert.ErrorIs(t, svc.DeleteFinding(context.Background(), "other-ou", id), models.ErrShadowFindingNotFound)
	n, err := svc.DeleteFindings(context.Background(), shadowTestOU)
	require.NoError(t, err)
	assert.Equal(t, 4, n)

	repo.DeleteFindingFunc = func(context.Context, string, uuid.UUID) (bool, error) { return false, errors.New("db down") }
	err = svc.DeleteFinding(context.Background(), shadowTestOU, id)
	require.Error(t, err)
	assert.NotErrorIs(t, err, models.ErrShadowFindingNotFound)
}

// Onboarding links the agent, by its ID, to an agent that exists in the
// project named, once, with the agent locked while the link is saved.
func TestShadowOnboardAgent(t *testing.T) {
	id := uuid.New()
	row := &repositories.ShadowFindingRow{ShadowFinding: models.ShadowFinding{
		ID: id, OrgID: shadowTestOU, Provider: models.ShadowProviderOpenAI, Kind: models.ShadowKindPlatformAgent, ExternalID: "agent_1",
	}}
	onboarded := false
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetFindingFunc: func(_ context.Context, org string, got uuid.UUID) (*repositories.ShadowFindingRow, error) {
			if org != shadowTestOU || got != id {
				return nil, gorm.ErrRecordNotFound
			}
			r := *row
			return &r, nil
		},
		ListSignalsFunc: func(context.Context, string, uuid.UUID) ([]models.ShadowFindingSignal, error) { return nil, nil },
		OnboardFindingFunc: func(_ context.Context, _ string, _ uuid.UUID, agentID uuid.UUID, _ string, _ time.Time,
			also repositories.TxStep,
		) error {
			// The agent is locked first, in the same transaction.
			if err := runStep(also); err != nil {
				return err
			}
			if onboarded {
				return models.ErrShadowAlreadyOnboarded
			}
			onboarded = true
			row.LinkedAgentID = &agentID
			return nil
		},
	}
	svc := newShadowSvc(repo)
	rec := &shadowDetailRecorder{}
	ctx := modkit.WithAuditScope(context.Background(), rec)

	_, err := svc.Onboard(ctx, shadowTestOU, id, " ", "support-agent")
	assert.ErrorIs(t, err, models.ErrInvalidInput, "a project is required")
	_, err = svc.Onboard(ctx, shadowTestOU, id, "default", "missing-agent")
	assert.ErrorIs(t, err, models.ErrAgentNotFound, "only an agent that exists can be linked")
	_, err = svc.Onboard(ctx, shadowTestOU, id, "other-project", "support-agent")
	assert.ErrorIs(t, err, models.ErrAgentNotFound, "an agent of another project is not linked")
	_, err = svc.Onboard(ctx, shadowTestOU, uuid.New(), "default", "support-agent")
	assert.ErrorIs(t, err, models.ErrShadowFindingNotFound)
	assert.Empty(t, repo.OnboardFindingCalls(), "nothing is linked before the checks pass")

	v, err := svc.Onboard(ctx, shadowTestOU, id, " default ", "support-agent")
	require.NoError(t, err)
	require.NotNil(t, v.Row.LinkedAgentID)
	assert.Equal(t, fakeAgentID("support-agent"), v.Row.LinkedAgentID.String())
	assert.Equal(t, "default", v.LinkedProject, "the agent's page links to the agent it was onboarded as")
	assert.Equal(t, "support-agent", v.LinkedAgent)
	assert.Len(t, repo.OnboardFindingCalls(), 1, "only the matching project is linked")
	assert.Equal(t, fakeAgentID("support-agent"), rec.details[0][AuditDetailAgentID], "the record names the agent")
	_, err = svc.Onboard(ctx, shadowTestOU, id, "default", "support-agent")
	assert.ErrorIs(t, err, models.ErrShadowAlreadyOnboarded)
}

// An agent deleted after it was found, before the link is saved, is not
// linked: the lock in the link's transaction finds it gone.
func TestShadowOnboardAgent_DeletedMeanwhile(t *testing.T) {
	id := uuid.New()
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetFindingFunc: func(context.Context, string, uuid.UUID) (*repositories.ShadowFindingRow, error) {
			return &repositories.ShadowFindingRow{ShadowFinding: models.ShadowFinding{ID: id, OrgID: shadowTestOU}}, nil
		},
		ListSignalsFunc: func(context.Context, string, uuid.UUID) ([]models.ShadowFindingSignal, error) { return nil, nil },
		OnboardFindingFunc: func(_ context.Context, _ string, _, _ uuid.UUID, _ string, _ time.Time, also repositories.TxStep) error {
			return runStep(also)
		},
	}
	svc := NewShadowAgentService(repo, ShadowConnectors{}, deletedOnLock{fakeAgents{"support-agent": "default"}},
		testSecrets, false, "scanner:test", discardLogger())
	_, err := svc.Onboard(auditableCtx(t), shadowTestOU, id, "default", "support-agent")
	assert.ErrorIs(t, err, models.ErrAgentNotFound)
}

// An agent deleted after it was onboarded, before its delete hook removed the
// link, leaves the finding without a project and name to link to.
func TestShadowGetFinding_LinkedAgentDeleted(t *testing.T) {
	id, gone := uuid.New(), uuid.New()
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetFindingFunc: func(context.Context, string, uuid.UUID) (*repositories.ShadowFindingRow, error) {
			return &repositories.ShadowFindingRow{ShadowFinding: models.ShadowFinding{
				ID: id, OrgID: shadowTestOU, LinkedAgentID: &gone,
			}}, nil
		},
		ListSignalsFunc: func(context.Context, string, uuid.UUID) ([]models.ShadowFindingSignal, error) { return nil, nil },
	}
	v, err := newShadowSvc(repo).GetFinding(context.Background(), shadowTestOU, id)
	require.NoError(t, err)
	assert.Empty(t, v.LinkedProject)
	assert.Empty(t, v.LinkedAgent)
}

// deletedOnLock finds agents by name, but not when it locks them: the agent
// was deleted in between.
type deletedOnLock struct{ fakeAgents }

func (deletedOnLock) LockAgent(context.Context, *gorm.DB, string, string) (modkit.Agent, error) {
	return modkit.Agent{}, modkit.ErrNotFound
}

// Google project IDs are checked on save: a project name with capitals or a
// 21-digit service account ID is refused with what to enter instead.
func TestShadowGoogleProjectIDs(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(_ context.Context, _ *models.ShadowConnection, also repositories.TxStep) error {
			return runStep(also)
		},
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
		require.ErrorIs(t, err, models.ErrInvalidInput, bad)
		assert.Contains(t, err.Error(), "is not a Google Cloud project ID", bad)
	}
}

// An onboarded agent can be removed from the unmanaged agents list and put
// back; an agent that is not onboarded cannot be removed.
func TestShadowCustomInventoryStoresNoSecret(t *testing.T) {
	var saved *models.ShadowConnection
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
		CreateConnectionFunc: func(_ context.Context, c *models.ShadowConnection, also repositories.TxStep) error {
			if err := runStep(also); err != nil {
				return err
			}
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
		assert.ErrorIs(t, err, models.ErrInvalidInput, "the HTTP inventory settings are gone")
	}
	v, err := svc.CreateConnection(auditableCtx(t), shadowTestOU, ShadowConnectionInput{
		Name: "inventory", Provider: models.ShadowProviderCustom,
	})
	require.NoError(t, err)
	require.NotNil(t, saved)
	assert.False(t, hasStoredSecret(saved), "no secret is stored")
	assert.Empty(t, saved.SecretHints)
	assert.Empty(t, v.Settings)
}
