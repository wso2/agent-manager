//go:build integration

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

package repositories

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// modelInput is a Model "handle" served as modelName, with one target per provider.
func modelInput(handle, modelName string, endpoints []string, providers ...string) ModelInput {
	in := ModelInput{Handle: handle, DisplayName: handle, Version: "v1.0", ModelName: modelName, Endpoints: endpoints}
	for _, p := range providers {
		in.Targets = append(in.Targets, ModelTargetInput{Provider: p, Name: "gpt-4o", Alias: p})
	}
	return in
}

func endpointInput(handle string) ModelEndpointInput {
	return ModelEndpointInput{Handle: handle, DisplayName: handle, Version: "v1.0", Context: "/" + handle, InboundFormat: "openai"}
}

// modelOrg is an organization with providers "openai-prod" and "azure-eu" and an endpoint "partners".
func modelOrg(t *testing.T) (string, ModelRepository, ModelEndpointRepository, LLMProviderRepository) {
	t.Helper()
	ctx := context.Background()
	ou := newOrg(t)
	providers := NewLLMProviderRepo(db.GetDB(), testSecrets(t))
	for _, h := range []string{"openai-prod", "azure-eu"} {
		_, err := providers.Create(ctx, ou, providerInput(h, "sk-"+h))
		require.NoError(t, err)
	}
	endpoints := NewModelEndpointRepo(db.GetDB())
	_, err := endpoints.Create(ctx, ou, endpointInput("partners"))
	require.NoError(t, err)
	return ou, NewModelRepo(db.GetDB()), endpoints, providers
}

// A Model's targets name providers by handle and are stored by id; its endpoints default to the built-in one.
func TestModelRepositoryLifecycle(t *testing.T) {
	ctx := context.Background()
	ou, repo, _, _ := modelOrg(t)

	created, err := repo.Create(ctx, ou, modelInput("gpt", "gpt-4o", nil, "openai-prod", "azure-eu"))
	require.NoError(t, err)
	assert.NotEmpty(t, created.UUID)
	assert.Equal(t, []string{models.BuiltInModelEndpointHandle}, created.Endpoints)
	require.Len(t, created.Targets, 2)
	assert.Equal(t, "openai-prod", created.Targets[0].Provider)
	assert.NotEmpty(t, created.Targets[0].ProviderID)
	assert.Equal(t, "azure-eu", created.Targets[1].Alias)

	got, err := repo.Get(ctx, ou, "gpt")
	require.NoError(t, err)
	assert.Equal(t, created.Targets, got.Targets)

	in := modelInput("gpt", "gpt-4o-mini", []string{"partners"}, "azure-eu")
	in.Description = "smaller"
	updated, err := repo.Update(ctx, ou, in)
	require.NoError(t, err)
	assert.Equal(t, created.UUID, updated.UUID)
	assert.Equal(t, "gpt-4o-mini", updated.ModelName)
	assert.Equal(t, []string{"partners"}, updated.Endpoints)
	require.Len(t, updated.Targets, 1, "the targets are replaced")
	assert.Equal(t, "azure-eu", updated.Targets[0].Provider)

	byProvider, err := repo.List(ctx, ou, ModelFilter{Provider: "openai-prod"})
	require.NoError(t, err)
	assert.Empty(t, byProvider)
	byEndpoint, err := repo.List(ctx, ou, ModelFilter{Endpoint: "partners"})
	require.NoError(t, err)
	require.Len(t, byEndpoint, 1)

	require.NoError(t, repo.Delete(ctx, ou, "gpt"))
	_, err = repo.Get(ctx, ou, "gpt")
	assert.ErrorIs(t, err, utils.ErrModelNotFound)
	assert.ErrorIs(t, repo.Delete(ctx, ou, "gpt"), utils.ErrModelNotFound)
}

func TestModelRepositoryRefusals(t *testing.T) {
	ctx := context.Background()
	ou, repo, _, _ := modelOrg(t)
	_, err := repo.Create(ctx, ou, modelInput("gpt", "gpt-4o", nil, "openai-prod"))
	require.NoError(t, err)

	_, err = repo.Create(ctx, ou, modelInput("gpt", "other", nil, "openai-prod"))
	assert.ErrorIs(t, err, utils.ErrModelExists, "a taken handle")
	_, err = repo.Create(ctx, ou, modelInput("gpt", "gpt-4o", nil, "openai-prod"))
	assert.ErrorIs(t, err, utils.ErrModelExists, "the same Model again is a taken handle, not a taken modelName")

	_, err = repo.Create(ctx, ou, modelInput("gpt-2", "gpt-4o", nil, "openai-prod"))
	assert.ErrorIs(t, err, utils.ErrModelNameInUse, "clients send the modelName, so it is unique in the organization")

	_, err = repo.Create(ctx, ou, modelInput("x", "x", nil, "missing"))
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, `spec.targets[0].provider: no LLM provider "missing"`)

	_, err = repo.Create(ctx, ou, modelInput("x", "x", nil, "openai-prod "))
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "only the exact handle names a provider")
	_, err = repo.Create(ctx, ou, modelInput("y", "y", []string{"partners "}, "openai-prod"))
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "only the exact handle names an endpoint")

	_, err = repo.Create(ctx, ou, modelInput("y", "y", []string{"nowhere"}, "openai-prod"))
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, `spec.endpoints: no model endpoint "nowhere"`)

	_, err = repo.Update(ctx, ou, modelInput("absent", "absent", nil, "openai-prod"))
	assert.ErrorIs(t, err, utils.ErrModelNotFound)

	other := newOrg(t)
	_, err = repo.Get(ctx, other, "gpt")
	assert.ErrorIs(t, err, utils.ErrModelNotFound, "another organization's Model is not found")
}

// A provider a Model targets and an endpoint a Model names stay until the Model lets go of them.
func TestModelsHoldTheirProvidersAndEndpoints(t *testing.T) {
	ctx := context.Background()
	ou, repo, endpoints, providers := modelOrg(t)
	_, err := repo.Create(ctx, ou, modelInput("gpt", "gpt-4o", []string{"partners"}, "openai-prod"))
	require.NoError(t, err)

	err = providers.Delete(ctx, ou, "openai-prod")
	var usedBy *LLMProviderUsedByModelsError
	require.ErrorAs(t, err, &usedBy)
	assert.ErrorIs(t, err, utils.ErrLLMProviderUsedByModels)
	assert.Equal(t, []string{"gpt"}, usedBy.Models)

	err = endpoints.Delete(ctx, ou, "partners")
	var inUse *ModelEndpointInUseError
	require.ErrorAs(t, err, &inUse)
	assert.ErrorIs(t, err, utils.ErrModelEndpointInUse)
	assert.Equal(t, []string{"gpt"}, inUse.Models)

	require.NoError(t, repo.Delete(ctx, ou, "gpt"))
	require.NoError(t, endpoints.Delete(ctx, ou, "partners"))
	require.NoError(t, providers.Delete(ctx, ou, "openai-prod"))
}

// The built-in endpoint is listed first, read without a row, counted like any other, and never written by users.
func TestModelEndpointRepository(t *testing.T) {
	ctx := context.Background()
	ou, repo, endpoints, _ := modelOrg(t)
	_, err := repo.Create(ctx, ou, modelInput("a", "a", nil, "openai-prod"))
	require.NoError(t, err)
	_, err = repo.Create(ctx, ou, modelInput("b", "b", []string{"openai", "partners"}, "openai-prod"))
	require.NoError(t, err)

	all, err := endpoints.List(ctx, ou)
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.True(t, all[0].BuiltIn)
	assert.Equal(t, models.BuiltInModelEndpointHandle, all[0].Handle)
	assert.Equal(t, models.BuiltInModelEndpointContext, all[0].Context)
	assert.Equal(t, 2, all[0].ModelCount)
	assert.Equal(t, "partners", all[1].Handle)
	assert.Equal(t, 1, all[1].ModelCount)

	builtIn, err := endpoints.Get(ctx, ou, models.BuiltInModelEndpointHandle)
	require.NoError(t, err)
	assert.True(t, builtIn.BuiltIn)
	assert.Empty(t, builtIn.UUID, "no row until a gateway pushes it")
	assert.Equal(t, 2, builtIn.ModelCount)

	_, err = endpoints.Create(ctx, ou, endpointInput(models.BuiltInModelEndpointHandle))
	assert.ErrorIs(t, err, utils.ErrModelEndpointBuiltIn)
	_, err = endpoints.Update(ctx, ou, endpointInput(models.BuiltInModelEndpointHandle))
	assert.ErrorIs(t, err, utils.ErrModelEndpointBuiltIn)
	assert.ErrorIs(t, endpoints.Delete(ctx, ou, models.BuiltInModelEndpointHandle), utils.ErrModelEndpointBuiltIn)

	_, err = endpoints.Create(ctx, ou, endpointInput("partners"))
	assert.ErrorIs(t, err, utils.ErrModelEndpointExists)

	// One context per organization: a second endpoint at it is refused when it is saved, created or updated.
	clash := endpointInput("partners-2")
	clash.Context = "/partners"
	_, err = endpoints.Create(ctx, ou, clash)
	assert.ErrorIs(t, err, utils.ErrModelEndpointContextTaken)
	_, err = endpoints.Create(ctx, ou, endpointInput("others"))
	require.NoError(t, err)
	moved := endpointInput("others")
	moved.Context = "/partners"
	_, err = endpoints.Update(ctx, ou, moved)
	assert.ErrorIs(t, err, utils.ErrModelEndpointContextTaken)
	require.NoError(t, endpoints.Delete(ctx, ou, "others"))

	in := endpointInput("partners")
	in.Context = "/partners/v2"
	in.InboundFormat = models.ModelInboundAnthropic
	updated, err := endpoints.Update(ctx, ou, in)
	require.NoError(t, err)
	assert.Equal(t, "/partners/v2", updated.Context)
	assert.Equal(t, models.ModelInboundAnthropic, updated.InboundFormat)
	assert.Equal(t, 1, updated.ModelCount, "an update answers with the count a read gives")

	_, err = endpoints.Get(ctx, ou, "absent")
	assert.ErrorIs(t, err, utils.ErrModelEndpointNotFound)
}

// Only the exact handle names a Model or an endpoint: SQL Server pads the strings it compares, so "partners " must
// not read, update or delete "partners".
func TestModelReadsNeedTheExactHandle(t *testing.T) {
	ctx := context.Background()
	ou, repo, endpoints, _ := modelOrg(t)
	_, err := repo.Create(ctx, ou, modelInput("gpt", "gpt-4o", nil, "openai-prod"))
	require.NoError(t, err)

	_, err = repo.Get(ctx, ou, "gpt ")
	assert.ErrorIs(t, err, utils.ErrModelNotFound)
	assert.ErrorIs(t, repo.Delete(ctx, ou, "gpt "), utils.ErrModelNotFound)
	_, err = endpoints.Get(ctx, ou, "partners ")
	assert.ErrorIs(t, err, utils.ErrModelEndpointNotFound)
	assert.ErrorIs(t, endpoints.Delete(ctx, ou, "partners "), utils.ErrModelEndpointNotFound)

	_, err = repo.Get(ctx, ou, "gpt")
	assert.NoError(t, err, "the exact handle still reads")
}

// An update writes the routing as the create does, and can clear it.
func TestModelUpdateKeepsAndClearsRouting(t *testing.T) {
	ctx := context.Background()
	ou, repo, _, _ := modelOrg(t)
	in := modelInput("gpt", "gpt-4o", nil, "openai-prod", "azure-eu")
	_, err := repo.Create(ctx, ou, in)
	require.NoError(t, err)

	in.Routing = &models.ModelRouting{
		Policy: models.ModelRoutingPolicy{Name: "weighted-round-robin", Version: "v1"},
		Params: map[string]any{"weights": map[string]any{"openai-prod": float64(3), "azure-eu": float64(1)}},
	}
	updated, err := repo.Update(ctx, ou, in)
	require.NoError(t, err)
	require.NotNil(t, updated.Routing)
	assert.Equal(t, *in.Routing, *updated.Routing)

	got, err := repo.Get(ctx, ou, "gpt")
	require.NoError(t, err)
	require.NotNil(t, got.Routing)
	assert.Equal(t, *in.Routing, *got.Routing)

	in.Routing = nil
	cleared, err := repo.Update(ctx, ou, in)
	require.NoError(t, err)
	assert.Nil(t, cleared.Routing)
}
