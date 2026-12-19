// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
)

func TestListOrgAPIKeysGroupsTheKeysOfProvidersThatTakeThem(t *testing.T) {
	provider := func(name string) *models.LLMProvider {
		id := uuid.New()
		return &models.LLMProvider{UUID: id, Artifact: &models.Artifact{UUID: id, Name: name}}
	}
	anthropic, openAI := provider("anthropic"), provider("OpenAI")
	key := func(owner *models.LLMProvider, name string, purpose int) models.StoredAPIKey {
		return models.StoredAPIKey{
			ArtifactUUID: owner.UUID, Name: name, DisplayName: name, MaskedAPIKey: "sk-***", Status: "active",
			Purpose: purpose, CreatedAt: time.Now(),
		}
	}

	// The repository returns a page of the providers that take API keys, in name order.
	providers := &repomocks.LLMProviderRepositoryMock{
		ListTakingAPIKeysFunc: func(_ context.Context, orgUUID string, limit, offset int) ([]*models.LLMProvider, int64, error) {
			assert.Equal(t, "ou-1", orgUUID)
			assert.Equal(t, 5, limit)
			assert.Equal(t, 10, offset)
			return []*models.LLMProvider{anthropic, openAI}, 42, nil
		},
	}
	keys := &repomocks.APIKeyRepositoryMock{
		ListByArtifactsFunc: func(_ context.Context, ouID string, artifacts []uuid.UUID) ([]models.StoredAPIKey, error) {
			assert.Equal(t, "ou-1", ouID)
			assert.Equal(t, []uuid.UUID{anthropic.UUID, openAI.UUID}, artifacts, "keys are read for the page's providers only")
			return []models.StoredAPIKey{
				key(openAI, "prod", models.APIKeyPurposeUserManaged),
				key(openAI, "console-test", models.APIKeyPurposeTest),
				key(anthropic, "batch", models.APIKeyPurposeUserManaged),
			}, nil
		},
	}
	svc := NewLLMProviderAPIKeyService(providers, nil, nil, keys)

	got, err := svc.ListOrgAPIKeys(context.Background(), "ou-1", 5, 10)

	require.NoError(t, err)
	require.Len(t, got.Providers, 2)
	assert.Equal(t, "anthropic", got.Providers[0].ProviderName, "in the repository's name order")
	assert.Equal(t, anthropic.UUID.String(), got.Providers[0].ProviderID)
	assert.Equal(t, "OpenAI", got.Providers[1].ProviderName)
	require.Len(t, got.Providers[1].Keys, 1, "only user-managed keys")
	assert.Equal(t, "prod", got.Providers[1].Keys[0].Name)
	assert.Equal(t, int64(42), got.Total)
	assert.Equal(t, 5, got.Limit)
	assert.Equal(t, 10, got.Offset)
	assert.Len(t, providers.ListTakingAPIKeysCalls(), 1, "two queries in all, however many providers")
	assert.Len(t, keys.ListByArtifactsCalls(), 1)
}

func TestListOrgAPIKeysStopsWhenTheRequestIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	providers := &repomocks.LLMProviderRepositoryMock{
		ListTakingAPIKeysFunc: func(ctx context.Context, _ string, _, _ int) ([]*models.LLMProvider, int64, error) {
			return nil, 0, ctx.Err()
		},
	}
	svc := NewLLMProviderAPIKeyService(providers, nil, nil, &repomocks.APIKeyRepositoryMock{})
	_, err := svc.ListOrgAPIKeys(ctx, "ou-1", 20, 0)
	require.ErrorIs(t, err, context.Canceled, "the request's context reaches the database")
}
