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
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

func createArtifactForTest(t *testing.T, repo ArtifactRepository, ou, handle, name, version string) *gwmodels.Artifact {
	t.Helper()
	a := &gwmodels.Artifact{
		UUID: uuid.Must(uuid.NewV7()), Handle: handle, Name: name, Version: version,
		Kind: gwmodels.KindRestAPI, OUID: ou,
	}
	require.NoError(t, repo.Create(db.GetDB(), a))
	return a
}

func TestArtifactCreateDefaultsOrigin(t *testing.T) {
	repo := NewArtifactRepo(db.GetDB(), nil)
	ou := testOrg(t)
	a := createArtifactForTest(t, repo, ou, "default-origin", "default-origin", "v1")

	got, err := repo.GetByUUID(a.UUID.String(), ou)
	require.NoError(t, err)
	require.Equal(t, gwmodels.OriginControlPlane, got.Origin)
	require.False(t, got.Imported())
}

func TestMarkImported(t *testing.T) {
	repo := NewArtifactRepo(db.GetDB(), nil)
	ou, other := newOrg(t), newOrg(t)
	a := createArtifactForTest(t, repo, ou, "mark-a", "mark-a", "v1")
	b := createArtifactForTest(t, repo, ou, "mark-b", "mark-b", "v1")
	untouched := createArtifactForTest(t, repo, other, "mark-c", "mark-c", "v1")

	require.NoError(t, repo.MarkImported(db.GetDB(), ou, a.UUID, b.UUID, untouched.UUID))

	for _, id := range []uuid.UUID{a.UUID, b.UUID} {
		got, err := repo.GetByUUID(id.String(), ou)
		require.NoError(t, err)
		require.Equal(t, gwmodels.OriginGatewayAPI, got.Origin)
		require.True(t, got.Imported())
	}
	got, err := repo.GetByUUID(untouched.UUID.String(), other)
	require.NoError(t, err)
	require.Equal(t, gwmodels.OriginControlPlane, got.Origin, "an id listed under another org is left alone")

	require.NoError(t, repo.MarkImported(db.GetDB(), ou), "no ids is a no-op")
}

func TestImportedFlagOnReads(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := newOrg(t)
	artifacts := NewArtifactRepo(gdb, nil)
	providers := NewLLMProviderRepo(gdb, gwtest.NewSecrets())
	proxies := NewLLMProxyRepo(gdb, gwtest.NewSecrets())
	mcps := NewMCPProxyRepo(gdb, repositories.NewCoreReadAPI(gdb), gwtest.NewSecrets())
	project := dbtest.Project(t, gdb, ou, "checkout")

	provider := &gwmodels.LLMProvider{
		TemplateHandle: "openai", Status: "CREATED",
		Configuration: gwmodels.LLMProviderConfig{Name: "prov", Handle: "prov", Version: "v1", Template: "openai"},
	}
	require.NoError(t, providers.Create(gdb, provider, "prov", "prov", "v1", ou))
	proxy := &gwmodels.LLMProxy{
		ProjectUUID: project, ProviderUUID: provider.UUID,
		Configuration: gwmodels.LLMProxyConfig{Name: "prx", Version: "v1"},
	}
	require.NoError(t, proxies.Create(ctx, proxy, "prx", "prx", "v1", ou))
	mcp := &gwmodels.MCPProxy{Configuration: gwmodels.MCPProxyConfig{Name: "mcp", Version: "v1"}}
	require.NoError(t, gdb.Transaction(func(tx *gorm.DB) error {
		return mcps.Create(ctx, tx, mcp, "mcp", "mcp", "v1", ou, nil, nil)
	}))

	for _, id := range []uuid.UUID{provider.UUID, proxy.UUID, mcp.UUID} {
		require.NoError(t, artifacts.MarkImported(gdb, ou, id))
	}

	t.Run("provider", func(t *testing.T) {
		byUUID, err := providers.GetByUUID(provider.UUID.String(), ou)
		require.NoError(t, err)
		require.True(t, byUUID.Imported())
		byHandle, err := providers.GetByHandle("prov", ou)
		require.NoError(t, err)
		require.True(t, byHandle.Imported())
		list, err := providers.List(ou, 10, 0)
		require.NoError(t, err)
		require.Len(t, list, 1)
		require.True(t, list[0].Imported())
	})
	t.Run("llm proxy", func(t *testing.T) {
		byHandle, err := proxies.GetByID("prx", ou)
		require.NoError(t, err)
		require.True(t, byHandle.Imported())
		byProject, err := proxies.GetByIDAndProject("prx", ou, project.String())
		require.NoError(t, err)
		require.True(t, byProject.Imported())
		for name, list := range map[string]func() ([]*gwmodels.LLMProxy, error){
			"List":           func() ([]*gwmodels.LLMProxy, error) { return proxies.List(ou, 10, 0) },
			"ListByProject":  func() ([]*gwmodels.LLMProxy, error) { return proxies.ListByProject(ou, project.String(), 10, 0) },
			"ListByProvider": func() ([]*gwmodels.LLMProxy, error) { return proxies.ListByProvider(ou, provider.UUID.String(), 10, 0) },
		} {
			got, err := list()
			require.NoError(t, err, name)
			require.Len(t, got, 1, name)
			require.True(t, got[0].Imported(), name)
		}
	})
	t.Run("mcp proxy", func(t *testing.T) {
		byUUID, err := mcps.GetByUUID(ctx, mcp.UUID.String(), ou)
		require.NoError(t, err)
		require.True(t, byUUID.Imported())
		byHandle, err := mcps.GetByHandle(ctx, "mcp", ou)
		require.NoError(t, err)
		require.True(t, byHandle.Imported())
		list, _, err := mcps.List(ctx, ou, MCPProxyListFilter{})
		require.NoError(t, err)
		require.Len(t, list, 1)
		require.True(t, list[0].Imported())
	})
}

func TestImportedFalseWithoutArtifact(t *testing.T) {
	require.False(t, (&gwmodels.LLMProvider{}).Imported())
	require.False(t, (&gwmodels.MCPProxy{}).Imported())
}

func TestTemplateCreateDefaultsOrigin(t *testing.T) {
	ou := newOrg(t)
	repo := NewLLMProviderTemplateRepo(db.GetDB())
	require.NoError(t, repo.Create(&gwmodels.LLMProviderTemplate{OUID: ou, Handle: "tpl-origin", Name: "Tpl"}))

	got, err := repo.GetByHandle("tpl-origin", ou)
	require.NoError(t, err)
	require.Equal(t, gwmodels.OriginControlPlane, got.Origin)
	require.False(t, got.Imported())
}

func TestNameVersionTaken(t *testing.T) {
	repo := NewArtifactRepo(db.GetDB(), nil)
	ou, other := newOrg(t), newOrg(t)
	a := createArtifactForTest(t, repo, ou, "nvt-a", "Shared Name", "v1")

	taken, err := repo.NameVersionTaken(ou, "Shared Name", "v1", nil)
	require.NoError(t, err)
	require.True(t, taken)

	taken, err = repo.NameVersionTaken(ou, "Shared Name", "v1", &a.UUID)
	require.NoError(t, err)
	require.False(t, taken, "the artifact itself does not count")

	taken, err = repo.NameVersionTaken(ou, "Shared Name", "v2", nil)
	require.NoError(t, err)
	require.False(t, taken)

	taken, err = repo.NameVersionTaken(other, "Shared Name", "v1", nil)
	require.NoError(t, err)
	require.False(t, taken, "another org's artifacts do not count")
}
