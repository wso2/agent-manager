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

package gwrepo

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// A Model is the core's; the module keeps only its gateway config, and an artifact made the first time it is saved.
func TestModelRepoKeepsTheGatewayConfigOfACoreModel(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	org := dbtest.Org(t, gdb)
	core := &gwtest.Core{}
	id := uuid.New()
	core.AddModel(org, modkit.Model{ID: id.String(), Handle: "gpt", Version: "v1.0", ModelName: "gpt-4o"})
	repo := NewModelRepo(gdb, core)

	m, err := repo.GetModel(ctx, org, id)
	require.NoError(t, err)
	assert.Equal(t, "gpt", m.Handle())
	assert.Equal(t, []string{gwmodels.DefaultModelEndpointHandle}, m.Endpoints(), "no endpoints is the built-in one")
	assert.False(t, m.HasGatewayConfig(), "nothing saved yet")

	require.NoError(t, repo.SaveModelGateway(ctx, m, gwmodels.ModelGateway{
		CreatedBy: "alice", Policies: []gwmodels.GatewayPolicy{{Name: "a", Version: "v1"}},
	}))
	m, err = repo.GetModelByHandle(ctx, org, "gpt")
	require.NoError(t, err)
	require.True(t, m.HasGatewayConfig())
	assert.Equal(t, gwmodels.KindModel, m.Artifact.Kind)
	assert.Equal(t, "v1.0", m.Artifact.Version)
	assert.Equal(t, "alice", m.Gateway.CreatedBy)

	core.AddModel(org, modkit.Model{ID: id.String(), Handle: "gpt", Version: "v2.0", ModelName: "gpt-4o"})
	m, err = repo.GetModel(ctx, org, id)
	require.NoError(t, err)
	require.NoError(t, repo.SaveModelGateway(ctx, m, gwmodels.ModelGateway{
		Policies: []gwmodels.GatewayPolicy{{Name: "b", Version: "v1"}},
	}))
	m, err = repo.GetModel(ctx, org, id)
	require.NoError(t, err)
	require.Len(t, m.Gateway.Policies, 1)
	assert.Equal(t, "b", m.Gateway.Policies[0].Name, "a save replaces the policies")
	assert.Equal(t, "v2.0", m.Artifact.Version, "the artifact keeps the core's version")
	var artifacts int64
	require.NoError(t, gdb.Model(&gwmodels.Artifact{}).Where("id = ?", id).Count(&artifacts).Error)
	assert.Equal(t, int64(1), artifacts)

	all, err := repo.ListModels(ctx, org)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.True(t, all[0].HasGatewayConfig())

	_, err = repo.GetModel(ctx, org, uuid.New())
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "a Model the core does not have")
	_, err = repo.GetModel(ctx, dbtest.Org(t, gdb), id)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "nor another organization's")
}

// The built-in endpoint, which the core lists for every organization, has no id until a gateway pushes it, and so
// no gateway config; others keep theirs.
func TestModelRepoKeepsTheGatewayConfigOfACoreEndpoint(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	org := dbtest.Org(t, gdb)
	core := &gwtest.Core{}
	id := uuid.New()
	core.AddModelEndpoint(org, modkit.ModelEndpoint{ID: id.String(), Handle: "partners", Version: "v1.0", InboundFormat: "openai"})
	repo := NewModelRepo(gdb, core)

	builtIn, err := repo.GetEndpointByHandle(ctx, org, gwmodels.DefaultModelEndpointHandle)
	require.NoError(t, err)
	assert.Equal(t, uuid.Nil, builtIn.UUID)
	assert.True(t, builtIn.Reserved())
	assert.False(t, builtIn.HasGatewayConfig())

	e, err := repo.GetEndpoint(ctx, org, id)
	require.NoError(t, err)
	template := "anthropic"
	require.NoError(t, repo.SaveEndpointGateway(ctx, e, gwmodels.ModelEndpointGateway{
		Security:     gwmodels.ModelEndpointSecurity{Enabled: true},
		Transformers: []gwmodels.ModelEndpointTransformer{{Template: &template, Type: "none"}},
	}))

	all, err := repo.ListEndpoints(ctx, org)
	require.NoError(t, err)
	require.Len(t, all, 2)
	byHandle := map[string]*gwmodels.ModelEndpoint{}
	for _, e := range all {
		byHandle[e.Handle()] = e
	}
	require.True(t, byHandle["partners"].HasGatewayConfig())
	assert.True(t, byHandle["partners"].Gateway.Security.Enabled)
	require.Len(t, byHandle["partners"].Gateway.Transformers, 1)
	assert.Equal(t, "none", byHandle["partners"].Gateway.Transformers[0].Type)
	assert.Equal(t, gwmodels.KindModelEndpoint, byHandle["partners"].Artifact.Kind)
	assert.False(t, byHandle[gwmodels.DefaultModelEndpointHandle].HasGatewayConfig())

	_, err = repo.GetEndpointByHandle(ctx, org, "absent")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

// The providers a Model's placement checks read: one the core no longer has is left out, one without a gateway
// config can't be deployed.
func TestModelRepoProviders(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	org := dbtest.Org(t, gdb)
	core := &gwtest.Core{}
	id := uuid.New()
	core.AddLLMProvider(org, modkit.LLMProvider{ID: id.String(), Handle: "openai-prod", Template: "openai"}, "")

	got, err := NewModelRepo(gdb, core).Providers(ctx, org, []uuid.UUID{id, uuid.New()})

	require.NoError(t, err)
	require.Len(t, got, 1)
	p := got[id]
	assert.Equal(t, "openai-prod", p.Handle)
	assert.Equal(t, "openai", p.Template)
	assert.False(t, p.Deployable)
	assert.False(t, p.RouteClosed, "a provider with no gateway config has no route to close")
}
