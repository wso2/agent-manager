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
package gwsvc

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/resources"
)

const proxyKey = "sk-proxy-secret"

// proxyImportFixture is the kind import fixture with the proxy importer over the real repositories, and two
// projects of the organization.
type proxyImportFixture struct {
	*kindImportFixture
	proxies        gwrepo.LLMProxyRepository
	shop           uuid.UUID
	billing        uuid.UUID
	providerHandle string
}

func newProxyImportFixture(t *testing.T) *proxyImportFixture {
	t.Helper()
	k := newKindImportFixture(t)
	f := &proxyImportFixture{kindImportFixture: k, proxies: gwrepo.NewLLMProxyRepo(k.gdb, k.secrets)}
	f.shop, f.billing = dbtest.Project(t, k.gdb, k.ouID, "shop"), dbtest.Project(t, k.gdb, k.ouID, "billing")
	core := &projectCore{Core: &gwtest.Core{}, byName: map[string]string{
		"shop": f.shop.String(), "billing": f.billing.String(),
	}}
	store := NewLLMTemplateStore()
	store.Load(resources.BuiltInLLMProviderTemplates)
	k.svc = NewArtifactImportService(k.gdb, gwrepo.NewArtifactRepo(k.gdb, k.secrets), gwrepo.NewDeploymentRepo(k.gdb),
		gwrepo.NewGatewayRepo(k.gdb), uuidGatewayArtifacts, NewLLMProviderTemplateService(k.templates, store),
		k.providers, f.proxies, nil, core, nil, nil, nil)
	f.providerHandle = "gemini-on-gw"
	k.pushOK(t, k.g1, providerItem(t, ImportStatusDeployed, importT0, "r1", "https://llm.example.com"))
	return f
}

// proxyItem is an item for the proxy shop-proxy on the imported provider, in the project named project, which is
// carried by annotation or, when label is set, by label.
func (f *proxyImportFixture) proxyItem(
	t *testing.T, project string, label bool, key string, status string, deployedAt time.Time, revision string,
) ImportArtifactRequest {
	t.Helper()
	meta := map[string]any{"name": "shop-proxy"}
	switch {
	case project == "":
	case label:
		meta["labels"] = map[string]any{importProjectLabel: project}
	default:
		meta["annotations"] = map[string]any{importProjectAnnotation: project}
	}
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kindLLMProxy, "metadata": meta,
		"spec": map[string]any{
			"displayName": "Shop", "version": "v1.0", "context": "/shop", "vhost": "shop.example.com",
			"provider": map[string]any{"id": f.providerHandle, "auth": map[string]any{"type": "api-key", "header": "x-key", "value": key}},
		},
	})
	require.NoError(t, err)
	item := kindItem(t, kindLLMProxy, "shop-proxy", map[string]any{}, status, deployedAt, revision)
	item.Configuration = cfg
	return item
}

func (f *proxyImportFixture) proxy(t *testing.T) *gwmodels.LLMProxy {
	t.Helper()
	p, err := f.proxies.GetByID("shop-proxy", f.ouID)
	require.NoError(t, err)
	return p
}

// proxyStatusRow is the proxy's status row on gw, or nil.
func (f *proxyImportFixture) proxyStatusRow(t *testing.T, gw *gwmodels.Gateway, p *gwmodels.LLMProxy) *gwmodels.DeploymentStatusRecord {
	t.Helper()
	row, err := gwrepo.NewDeploymentRepo(f.gdb).GetStatusRecord(context.Background(), gwmodels.Placement{
		ArtifactRef: proxyRef(f.ouID, p.UUID, "shop-proxy"), GatewayUUID: gw.UUID,
	})
	require.NoError(t, err)
	return row
}

func (f *proxyImportFixture) assertImportedIn(t *testing.T, project uuid.UUID, res ImportArtifactResult) {
	t.Helper()
	p := f.proxy(t)
	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI}, res)
	assert.True(t, p.Imported())
	assert.Equal(t, importedBy, p.CreatedBy)
	assert.Equal(t, project, p.ProjectUUID)
	assert.Equal(t, f.provider(t, f.providerHandle).UUID, p.ProviderUUID)
	assert.Equal(t, "Shop", p.Configuration.Name)
	assert.Equal(t, "v1.0", p.Configuration.Version)
	require.NotNil(t, p.Configuration.Context)
	assert.Equal(t, "/shop", *p.Configuration.Context)
	row := f.proxyStatusRow(t, f.g1, p)
	require.NotNil(t, row)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
}

func TestImportProxyByProjectName(t *testing.T) {
	f := newProxyImportFixture(t)

	res := f.pushOK(t, f.g1, f.proxyItem(t, "shop", false, proxyKey, ImportStatusDeployed, importT0, "r1"))

	f.assertImportedIn(t, f.shop, res)
}

func TestImportProxyByProjectUUID(t *testing.T) {
	f := newProxyImportFixture(t)

	res := f.pushOK(t, f.g1, f.proxyItem(t, f.billing.String(), false, proxyKey, ImportStatusDeployed, importT0, "r1"))

	f.assertImportedIn(t, f.billing, res)
}

func TestImportProxyLabelFallback(t *testing.T) {
	f := newProxyImportFixture(t)

	res := f.pushOK(t, f.g1, f.proxyItem(t, "shop", true, proxyKey, ImportStatusDeployed, importT0, "r1"))

	f.assertImportedIn(t, f.shop, res)
}

func TestImportProxyNeedsProject(t *testing.T) {
	f := newProxyImportFixture(t)
	item := f.proxyItem(t, "", false, proxyKey, ImportStatusDeployed, importT0, "r1")

	results, logs := f.push(t, f.g1, item)

	assert.Equal(t, failedWith("LlmProxy needs a project"), results[item.DPID])
	assert.Zero(t, f.count(t, &gwmodels.Artifact{}, "org_id = ? AND kind = ?", f.ouID, gwmodels.KindLLMProxy))
	assert.NotContains(t, logs, proxyKey)
}

func TestImportProxyUnknownProject(t *testing.T) {
	f := newProxyImportFixture(t)
	item := f.proxyItem(t, "nowhere", false, proxyKey, ImportStatusDeployed, importT0, "r1")

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, failedWith(`project "nowhere" does not exist in Agent Manager`), results[item.DPID])
	assert.Zero(t, f.count(t, &gwmodels.Artifact{}, "org_id = ? AND kind = ?", f.ouID, gwmodels.KindLLMProxy))
}

func TestImportProxyUnknownProvider(t *testing.T) {
	f := newProxyImportFixture(t)
	f.providerHandle = "missing"
	item := f.proxyItem(t, "shop", false, proxyKey, ImportStatusDeployed, importT0, "r1")

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, failedWith(`LLM provider "missing" does not exist in Agent Manager`), results[item.DPID])
	assert.Zero(t, f.count(t, &gwmodels.Artifact{}, "org_id = ? AND kind = ?", f.ouID, gwmodels.KindLLMProxy))
	assert.Equal(t, 1, f.secrets.Len(), "only the provider's credential is stored")
}

// A newer push writes the runtime the gateway runs; AMP's description and OpenAPI stay, and the new credential is
// sealed, never kept in the new deployment's content.
func TestImportProxyNewerPushKeepsDescription(t *testing.T) {
	f := newProxyImportFixture(t)
	f.pushOK(t, f.g1, f.proxyItem(t, "shop", false, proxyKey, ImportStatusDeployed, importT0, "r1"))
	p := f.proxy(t)
	require.NoError(t, f.gdb.Model(&gwmodels.LLMProxy{}).Where("id = ?", p.UUID).UpdateColumns(map[string]any{
		"description": "Edited in AMP", "openapi_spec": "openapi: 3.0.0",
	}).Error)
	newer := f.proxyItem(t, "shop", false, "sk-rotated", ImportStatusDeployed, importT0.Add(time.Minute), "r2")

	res := f.pushOK(t, f.g1, newer)

	updated := f.proxy(t)
	assert.Equal(t, p.UUID.String(), res.ID)
	assert.Equal(t, p.UUID, updated.UUID)
	assert.Equal(t, "Edited in AMP", updated.Description)
	assert.Equal(t, "openapi: 3.0.0", updated.OpenAPISpec)
	assert.True(t, updated.Imported())
	assert.Equal(t, int64(2), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", p.UUID))
	stored, err := f.secrets.Get(context.Background(), f.ouID, gwsecret.LLMProxy(p.UUID))
	require.NoError(t, err)
	assert.Equal(t, "sk-rotated", stored)
	d := f.rowDeployment(t, f.proxyStatusRow(t, f.g1, updated))
	assert.Equal(t, "r2", d.Metadata[importRevisionProperty])
	assert.NotContains(t, string(d.Content), "sk-rotated")
	assert.Contains(t, string(d.Content), gwsecret.LLMProxy(p.UUID))
}

// A proxy stays in the project it was created in; a push naming another project fails and writes nothing.
func TestImportProxyOtherProjectFails(t *testing.T) {
	f := newProxyImportFixture(t)
	f.pushOK(t, f.g1, f.proxyItem(t, "shop", false, proxyKey, ImportStatusDeployed, importT0, "r1"))
	before := f.proxy(t)
	item := f.proxyItem(t, "billing", false, "sk-rotated", ImportStatusDeployed, importT0.Add(time.Minute), "r2")

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, failedWith(`LLM proxy "shop-proxy" belongs to another project`), results[item.DPID])
	assert.Equal(t, f.shop, f.proxy(t).ProjectUUID)
	assert.Equal(t, before.Configuration, f.proxy(t).Configuration)
	assert.Equal(t, int64(1), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", before.UUID))
}

// The credential is stored in the module's secrets at the proxy's path; neither the row, the deployment nor the log
// holds it.
func TestImportProxySealsCredential(t *testing.T) {
	f := newProxyImportFixture(t)
	item := f.proxyItem(t, "shop", false, proxyKey, ImportStatusDeployed, importT0, "r1")

	results, logs := f.push(t, f.g1, item)

	require.Empty(t, results[item.DPID].Error)
	p := f.proxy(t)
	path := gwsecret.LLMProxy(p.UUID)
	stored, err := f.secrets.Get(context.Background(), f.ouID, path)
	require.NoError(t, err)
	assert.Equal(t, proxyKey, stored)
	auth := p.Configuration.UpstreamAuth
	require.NotNil(t, auth)
	assert.Nil(t, auth.Value)
	require.NotNil(t, auth.SecretRef)
	assert.Equal(t, path, *auth.SecretRef)
	var raw string
	require.NoError(t, f.gdb.Table(gwmodels.LLMProxy{}.TableName()).Where("id = ?", p.UUID).Pluck("configuration", &raw).Error)
	assert.NotContains(t, raw, proxyKey)
	content := string(f.rowDeployment(t, f.proxyStatusRow(t, f.g1, p)).Content)
	assert.NotContains(t, content, proxyKey)
	assert.Contains(t, content, path)
	assert.Contains(t, content, `"header":"x-key"`, "the rest of the pushed configuration is kept")
	assert.NotContains(t, logs, proxyKey)
}
