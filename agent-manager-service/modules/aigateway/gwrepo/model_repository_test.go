//go:build integration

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

package gwrepo

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
)

func seedProvider(t *testing.T, ou, template string) uuid.UUID {
	t.Helper()
	handle := "provider-" + uuid.NewString()[:8]
	id := newArtifact(t, ou, gwmodels.KindLLMProvider, handle)
	require.NoError(t, db.GetDB().Create(&gwmodels.LLMProvider{
		UUID: id, OrgID: ou, TemplateHandle: template, Status: "CREATED",
		Configuration: gwmodels.LLMProviderConfig{Handle: handle, Name: handle, Exposure: gwmodels.LLMProviderExposureNone},
	}).Error)
	return id
}

func TestModelRepositoryLifecycle(t *testing.T) {
	ctx := context.Background()
	ou := testOrg(t)
	repo := NewModelRepo(db.GetDB())
	openai := seedProvider(t, ou, "openai")
	azure := seedProvider(t, ou, "azure-openai")

	alias := "primary"
	m := &gwmodels.Model{
		OrgID: ou, ModelName: "chat-standard",
		Configuration: gwmodels.ModelConfig{Name: "Chat Standard", Handle: "chat-standard", Version: "v1.0", Endpoints: []string{"openai", "partners"}},
		Targets: []gwmodels.ModelTarget{
			{ProviderID: openai, UpstreamName: "gpt-4o-mini", Alias: &alias},
			{ProviderID: azure, UpstreamName: "prod-gpt4o-mini"},
		},
	}
	require.NoError(t, repo.CreateModel(ctx, m))

	got, err := repo.GetModel(ctx, ou, m.UUID)
	require.NoError(t, err)
	require.Equal(t, "chat-standard", got.Artifact.Handle)
	require.Len(t, got.Targets, 2)
	require.Equal(t, 0, got.Targets[0].Position)
	require.Equal(t, "primary", *got.Targets[0].Alias)

	// The other org cannot see it.
	_, err = repo.GetModel(ctx, newOrg(t), m.UUID)
	require.True(t, errors.Is(err, gorm.ErrRecordNotFound))

	// Provider ↔ Model in both directions.
	users, err := repo.ModelsUsingProvider(ctx, ou, azure)
	require.NoError(t, err)
	require.Equal(t, []string{"chat-standard"}, users)
	counts, err := repo.ModelCountsByProvider(ctx, ou, []uuid.UUID{openai, azure, uuid.New()})
	require.NoError(t, err)
	require.Equal(t, 1, counts[openai])
	require.Equal(t, 1, counts[azure])
	providers, err := repo.Providers(ctx, ou, []uuid.UUID{openai, azure})
	require.NoError(t, err)
	require.Equal(t, "azure-openai", providers[azure].Template)
	require.Equal(t, gwmodels.LLMProviderExposureNone, providers[azure].Exposure)

	list, total, err := repo.ListModels(ctx, ou, gwmodels.ModelListFilter{ProviderID: &azure}, 20, 0)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, list[0].Targets, 2)
	_, total, err = repo.ListModels(ctx, ou, gwmodels.ModelListFilter{Endpoint: "partners"}, 20, 0)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	_, total, err = repo.ListModels(ctx, ou, gwmodels.ModelListFilter{Endpoint: "other"}, 20, 0)
	require.NoError(t, err)
	require.EqualValues(t, 0, total)

	taken, err := repo.ModelNameTaken(ctx, ou, "chat-standard", uuid.Nil)
	require.NoError(t, err)
	require.True(t, taken)
	taken, err = repo.ModelNameTaken(ctx, ou, "chat-standard", m.UUID)
	require.NoError(t, err)
	require.False(t, taken)

	// A second Model with the same modelName is refused by the database too.
	dup := &gwmodels.Model{
		OrgID: ou, ModelName: "chat-standard",
		Configuration: gwmodels.ModelConfig{Name: "Dup", Handle: "dup", Version: "v1.0"},
		Targets:       []gwmodels.ModelTarget{{ProviderID: openai, UpstreamName: "x"}},
	}
	require.True(t, dberr.IsDuplicateKey(repo.CreateModel(ctx, dup)))

	// Update replaces the targets.
	m.Targets = []gwmodels.ModelTarget{{ProviderID: openai, UpstreamName: "gpt-4o"}}
	m.Configuration.Version = "v1.1"
	require.NoError(t, repo.UpdateModel(ctx, m))
	got, err = repo.GetModel(ctx, ou, m.UUID)
	require.NoError(t, err)
	require.Len(t, got.Targets, 1)
	require.Equal(t, "v1.1", got.Artifact.Version)
	users, err = repo.ModelsUsingProvider(ctx, ou, azure)
	require.NoError(t, err)
	require.Empty(t, users)

	require.NoError(t, repo.DeleteModel(ctx, ou, m.UUID))
	_, err = repo.GetModel(ctx, ou, m.UUID)
	require.True(t, errors.Is(err, gorm.ErrRecordNotFound))
	var left int64
	require.NoError(t, db.GetDB().Model(&gwmodels.ModelTarget{}).Where("model_id = ?", m.UUID).Count(&left).Error)
	require.Zero(t, left)
}

func TestModelEndpointRepository(t *testing.T) {
	ctx := context.Background()
	ou := testOrg(t)
	repo := NewModelRepo(db.GetDB())
	e := &gwmodels.ModelEndpoint{OrgID: ou, Configuration: gwmodels.ModelEndpointConfig{
		Name: "Partners", Handle: "partners", Version: "v1.0", Context: "/partners/v1", InboundFormat: "openai",
		Security: gwmodels.ModelEndpointSecurity{Enabled: true},
	}}
	require.NoError(t, repo.CreateEndpoint(ctx, e))
	got, err := repo.GetEndpointByHandle(ctx, ou, "partners")
	require.NoError(t, err)
	require.Equal(t, e.UUID, got.UUID)
	require.True(t, got.Configuration.Security.Enabled)

	got.Configuration.Context = "/partners/v2"
	require.NoError(t, repo.UpdateEndpoint(ctx, got))
	got, err = repo.GetEndpoint(ctx, ou, e.UUID)
	require.NoError(t, err)
	require.Equal(t, "/partners/v2", got.Configuration.Context)

	list, total, err := repo.ListEndpoints(ctx, ou, 20, 0)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, list, 1)

	require.NoError(t, repo.DeleteEndpoint(ctx, ou, e.UUID))
	_, err = repo.GetEndpoint(ctx, ou, e.UUID)
	require.True(t, errors.Is(err, gorm.ErrRecordNotFound))
}
