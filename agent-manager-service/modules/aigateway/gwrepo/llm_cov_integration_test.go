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
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func covStr(s string) *string { return &s }

// covProvider gives core a provider of ou with an upstream whose credential is secret, and returns it and its
// handle; the gateway keeps no config of it yet.
func covProvider(core *gwtest.Core, ou, secret string) (modkit.LLMProvider, string) {
	handle := "prov-" + uuid.NewString()[:8]
	p := modkit.LLMProvider{
		ID: uuid.Must(uuid.NewV7()).String(), Handle: handle, DisplayName: "Provider " + handle, Template: "openai",
		Main:           &modkit.Upstream{URL: "https://llm.example.com", AuthType: "api-key", AuthHeader: "Authorization"},
		ModelProviders: json.RawMessage(`[{"id":"openai","models":[{"id":"gpt-4o"}]}]`),
	}
	core.AddLLMProvider(ou, p, secret)
	return p, handle
}

// The repository reads the core's providers, by id and handle, listed and counted, with the gateway config it
// keeps of them, and writes that config under the provider's id and handle.
func TestCovLLMProviderRepoReadsTheCoreWithItsGatewayConfig(t *testing.T) {
	gdb := db.GetDB()
	core := &gwtest.Core{}
	repo := NewLLMProviderRepo(gdb, core)
	ou := newOrg(t)
	cp, handle := covProvider(core, ou, "sk-provider")
	covProvider(core, ou, "sk-second")

	byHandle, err := repo.GetByHandle(context.Background(), handle, ou)
	require.NoError(t, err)
	assert.Equal(t, cp.ID, byHandle.UUID.String())
	assert.Equal(t, "Provider "+handle, byHandle.Configuration.Name)
	assert.Equal(t, "openai", byHandle.TemplateHandle)
	assert.Equal(t, "https://llm.example.com", byHandle.Configuration.Upstream.Main.URL)
	assert.Nil(t, byHandle.Configuration.Upstream.Main.Auth.Value, "the credential stays in the core")
	require.Len(t, byHandle.ModelProviders, 1)
	assert.False(t, byHandle.HasGatewayConfig(), "the gateway keeps no config of it yet")
	_, err = repo.GetByHandle(context.Background(), handle, newOrg(t))
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = repo.GetByUUID(context.Background(), uuid.NewString(), ou)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = repo.GetByUUID(context.Background(), "not-a-uuid", ou)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	ctx := context.Background()
	context1 := "/one"
	byHandle.Configuration.Context = &context1
	require.NoError(t, repo.SaveGatewayConfig(ctx, byHandle))
	got, err := repo.GetByUUID(context.Background(), cp.ID, ou)
	require.NoError(t, err)
	require.True(t, got.HasGatewayConfig())
	assert.Equal(t, handle, got.Artifact.Handle, "the artifact takes the core handle")
	assert.Equal(t, gwmodels.KindLLMProvider, got.Artifact.Kind)
	assert.True(t, got.InCatalog, "a new provider artifact is in the catalog")
	assert.Equal(t, "/one", *got.Configuration.Context)

	context2 := "/two"
	got.Configuration.Context = &context2
	got.Configuration.Policies = []gwmodels.LLMPolicy{{Name: "pii", Version: "v1"}}
	require.NoError(t, repo.SaveGatewayConfig(ctx, got))
	got, err = repo.GetByUUID(context.Background(), cp.ID, ou)
	require.NoError(t, err)
	assert.Equal(t, "/two", *got.Configuration.Context)
	require.Len(t, got.Configuration.Policies, 1)

	page1, total, err := repo.List(ctx, ou, 1, 0)
	require.NoError(t, err)
	assert.Equal(t, 2, total, "the count comes with the page")
	page2, _, err := repo.List(ctx, ou, 1, 1)
	require.NoError(t, err)
	require.Len(t, page1, 1)
	require.Len(t, page2, 1)
	assert.NotEqual(t, page1[0].UUID, page2[0].UUID)
	empty, total, err := repo.List(ctx, ou, 1, 5)
	assert.Equal(t, 2, total)
	require.NoError(t, err)
	assert.Empty(t, empty)

	// A proxy of the provider is found.
	proxies := NewLLMProxyRepo(gdb, gwtest.NewSecrets())
	project := dbtest.Project(t, gdb, ou, "llm-"+uuid.NewString()[:8])
	proxyHandle := "px-" + uuid.NewString()[:8]
	require.NoError(t, proxies.Create(ctx, &gwmodels.LLMProxy{ProjectUUID: project, ProviderUUID: got.UUID},
		proxyHandle, "px", "v1", ou))
	has, err := repo.HasAssociatedProxies(ctx, got.UUID)
	require.NoError(t, err)
	assert.True(t, has)
	handles, users, err := LLMProxiesUsing(gdb, ou, got.UUID.String(), 10)
	require.NoError(t, err)
	assert.EqualValues(t, 1, users)
	assert.Equal(t, []string{proxyHandle}, handles)
}

// An LLM proxy is created against a live provider, read by handle (in or out of its project), listed and counted
// by organization, project and provider, updated, and deleted with its credential.
func TestCovLLMProxyRepoLifecycle(t *testing.T) {
	gdb := db.GetDB()
	secrets := gwtest.NewSecrets()
	repo := NewLLMProxyRepo(gdb, secrets)
	ou := newOrg(t)
	p1 := gwtest.LLMProvider(t, gdb, ou, "prov-"+uuid.NewString()[:8])
	p2 := gwtest.LLMProvider(t, gdb, ou, "prov-"+uuid.NewString()[:8])
	projA := dbtest.Project(t, gdb, ou, "a-"+uuid.NewString()[:8])
	projB := dbtest.Project(t, gdb, ou, "b-"+uuid.NewString()[:8])

	create := func(project, provider uuid.UUID, secret *string) (*gwmodels.LLMProxy, string) {
		handle := "px-" + uuid.NewString()[:8]
		px := &gwmodels.LLMProxy{ProjectUUID: project, ProviderUUID: provider, Description: "d"}
		if secret != nil {
			px.Configuration.UpstreamAuth = &gwmodels.UpstreamAuth{Type: covStr("api-key"), Value: secret}
		}
		require.NoError(t, repo.Create(context.Background(), px, handle, handle, "v1", ou))
		return px, handle
	}
	x1, h1 := create(projA, p1, covStr("sk-proxy"))
	_, h2 := create(projA, p2, nil)
	_, h3 := create(projB, p1, nil)

	assert.Equal(t, gwmodels.StatusCreated, x1.Status)
	stored, err := secrets.Get(context.Background(), ou, gwsecret.LLMProxy(x1.UUID))
	require.NoError(t, err)
	assert.Equal(t, "sk-proxy", stored)

	got, err := repo.GetByID(h1, ou)
	require.NoError(t, err)
	assert.Equal(t, x1.UUID, got.UUID)
	assert.Equal(t, h1, got.Handle)
	assert.Equal(t, "v1", got.Version)
	_, err = repo.GetByID(h1, newOrg(t))
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	inProject, err := repo.GetByIDAndProject(h1, ou, projA.String())
	require.NoError(t, err)
	assert.Equal(t, x1.UUID, inProject.UUID)
	_, err = repo.GetByIDAndProject(h1, ou, projB.String())
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "another project's proxy is not found")

	handles := func(ps []*gwmodels.LLMProxy) []string {
		out := make([]string, 0, len(ps))
		for _, p := range ps {
			out = append(out, p.Handle)
		}
		return out
	}
	all, err := repo.List(ou, 10, 0)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{h1, h2, h3}, handles(all))
	ofA, err := repo.ListByProject(ou, projA.String(), 10, 0)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{h1, h2}, handles(ofA))
	ofP1, err := repo.ListByProvider(ou, p1.String(), 1, 0)
	require.NoError(t, err)
	ofP1rest, err := repo.ListByProvider(ou, p1.String(), 1, 1)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{h1, h3}, append(handles(ofP1), handles(ofP1rest)...), "paging covers each proxy once")
	for _, c := range []struct {
		name  string
		count func() (int, error)
		want  int
	}{
		{"org", func() (int, error) { return repo.Count(ou) }, 3},
		{"project", func() (int, error) { return repo.CountByProject(ou, projA.String()) }, 2},
		{"provider", func() (int, error) { return repo.CountByProvider(ou, p1.String()) }, 2},
	} {
		n, err := c.count()
		require.NoError(t, err, c.name)
		assert.Equal(t, c.want, n, c.name)
	}
	exists, err := repo.Exists(h2, ou)
	require.NoError(t, err)
	assert.True(t, exists)

	update := &gwmodels.LLMProxy{Description: "updated", ProviderUUID: p2, OpenAPISpec: "openapi: 3.0.0"}
	update.Configuration.Context = covStr("/ctx")
	require.NoError(t, repo.Update(t.Context(), update, h1, ou))
	got, err = repo.GetByID(h1, ou)
	require.NoError(t, err)
	assert.Equal(t, "updated", got.Description)
	assert.Equal(t, p2, got.ProviderUUID)
	require.NotNil(t, got.Configuration.Context)
	assert.Equal(t, "/ctx", *got.Configuration.Context)
	require.ErrorIs(t, repo.Update(t.Context(), update, "px-missing", ou), gorm.ErrRecordNotFound)

	// An agent's LLM configuration makes it an agent proxy; deleting it in its project removes the mapping too.
	mapped, err := repo.IsAgentOrMonitorProxy(context.Background(), h3, ou)
	require.NoError(t, err)
	assert.False(t, mapped)
	cfgID, _ := mapLLMProxyToAgent(t, ou, covProxyID(t, repo, h3, ou))
	mapped, err = repo.IsAgentOrMonitorProxy(context.Background(), h3, ou)
	require.NoError(t, err)
	assert.True(t, mapped)

	require.Error(t, repo.DeleteInProject(context.Background(), h3, ou, projA.String()), "not in that project")
	require.NoError(t, repo.DeleteInProject(context.Background(), h3, ou, projB.String()))
	var mappings int64
	require.NoError(t, gdb.Model(&gwmodels.EnvAgentModelMapping{}).Where("config_id = ?", cfgID).Count(&mappings).Error)
	assert.Zero(t, mappings)

	require.NoError(t, repo.Delete(h1, ou))
	_, err = repo.GetByID(h1, ou)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = secrets.Get(context.Background(), ou, gwsecret.LLMProxy(x1.UUID))
	require.Error(t, err, "deleting the proxy deletes its credential")
	require.ErrorIs(t, repo.Delete(h1, ou), gorm.ErrRecordNotFound)
	n, err := repo.Count(ou)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

func covProxyID(t *testing.T, repo LLMProxyRepository, handle, ou string) uuid.UUID {
	t.Helper()
	p, err := repo.GetByIDCtx(context.Background(), handle, ou)
	require.NoError(t, err)
	return p.UUID
}
