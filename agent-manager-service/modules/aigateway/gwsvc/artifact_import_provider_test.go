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
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/resources"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// kindImportFixture is the import service with its real template and provider importers, over the test database,
// for a new organization with two mapped gateways. Its built-in templates are AMP's own.
type kindImportFixture struct {
	svc       *ArtifactImportService
	gdb       *gorm.DB
	ouID      string
	g1, g2    *gwmodels.Gateway
	secrets   *gwtest.Secrets
	providers gwrepo.LLMProviderRepository
	templates gwrepo.LLMProviderTemplateRepository
}

func newKindImportFixture(t *testing.T) *kindImportFixture {
	t.Helper()
	gdb := db.GetDB()
	ouID := dbtest.Org(t, gdb)
	store := NewLLMTemplateStore()
	store.Load(resources.BuiltInLLMProviderTemplates)
	f := &kindImportFixture{
		gdb: gdb, ouID: ouID, secrets: gwtest.NewSecrets(), templates: gwrepo.NewLLMProviderTemplateRepo(gdb),
		g1: gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleEgress),
		g2: gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleEgress),
	}
	f.providers = gwrepo.NewLLMProviderRepo(gdb, f.secrets)
	f.svc = NewArtifactImportService(gdb, gwrepo.NewArtifactRepo(gdb, f.secrets), gwrepo.NewDeploymentRepo(gdb),
		gwrepo.NewGatewayRepo(gdb), uuidGatewayArtifacts, NewLLMProviderTemplateService(f.templates, store), f.providers,
		nil, nil, nil, nil, nil, nil)
	return f
}

// push imports the items from gw and returns the results by dpid and what was logged.
func (f *kindImportFixture) push(
	t *testing.T, gw *gwmodels.Gateway, items ...ImportArtifactRequest,
) (map[string]ImportArtifactResult, string) {
	t.Helper()
	var logs bytes.Buffer
	ctx := logger.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)))
	resp := f.svc.Import(ctx, f.ouID, gw.UUID.String(), items)
	require.Equal(t, len(items), resp.Total)
	return resp.Artifacts, logs.String()
}

// pushOK imports one item from gw, which must succeed, and returns its result.
func (f *kindImportFixture) pushOK(t *testing.T, gw *gwmodels.Gateway, item ImportArtifactRequest) ImportArtifactResult {
	t.Helper()
	results, logs := f.push(t, gw, item)
	result, ok := results[item.DPID]
	require.True(t, ok, "no result for %s\n%s", item.DPID, logs)
	require.Empty(t, result.Error, logs)
	return result
}

func (f *kindImportFixture) provider(t *testing.T, handle string) *gwmodels.LLMProvider {
	t.Helper()
	p, err := f.providers.GetByHandle(handle, f.ouID)
	require.NoError(t, err)
	return p
}

func (f *kindImportFixture) template(t *testing.T, handle string) *gwmodels.LLMProviderTemplate {
	t.Helper()
	tpl, err := f.templates.GetByHandle(handle, f.ouID)
	require.NoError(t, err)
	return tpl
}

// statusRow is the provider's status row on gw, or nil.
func (f *kindImportFixture) statusRow(t *testing.T, gw *gwmodels.Gateway, p *gwmodels.LLMProvider) *gwmodels.DeploymentStatusRecord {
	t.Helper()
	row, err := gwrepo.NewDeploymentRepo(f.gdb).GetStatusRecord(context.Background(), gwmodels.Placement{
		ArtifactRef: providerRef(f.ouID, p.UUID, p.Configuration.Handle), GatewayUUID: gw.UUID,
	})
	require.NoError(t, err)
	return row
}

// rowDeployment is the deployment the status row points at.
func (f *kindImportFixture) rowDeployment(t *testing.T, row *gwmodels.DeploymentStatusRecord) gwmodels.Deployment {
	t.Helper()
	require.NotNil(t, row)
	require.NotNil(t, row.DeploymentID)
	var d gwmodels.Deployment
	require.NoError(t, f.gdb.Where("id = ?", *row.DeploymentID).Take(&d).Error)
	return d
}

func (f *kindImportFixture) count(t *testing.T, model any, where string, args ...any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, f.gdb.Model(model).Where(where, args...).Count(&n).Error)
	return n
}

// storedConfiguration is the provider row's configuration column as stored.
func (f *kindImportFixture) storedConfiguration(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var raw string
	require.NoError(t, f.gdb.Table(gwmodels.LLMProvider{}.TableName()).Where("id = ?", id).Pluck("configuration", &raw).Error)
	return raw
}

const providerKey = "sk-pushed-secret"

// providerSpec is the spec of a gateway's own provider on the built-in gemini template.
func providerSpec(url, key string) map[string]any {
	return map[string]any{
		"displayName": "Gemini on GW", "version": "v1.0", "context": "/gemini", "vhost": "llm.example.com",
		"template": "gemini",
		"upstream": map[string]any{
			"url":  url,
			"auth": map[string]any{"type": "api-key", "header": "x-goog-api-key", "value": key},
		},
	}
}

// kindItem is an item of kind named handle with spec, pushed with status for the deployment made at deployedAt
// under revision.
func kindItem(
	t *testing.T, kind, handle string, spec map[string]any, status string, deployedAt time.Time, revision string,
) ImportArtifactRequest {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kind,
		"metadata": map[string]any{"name": handle, "labels": map[string]any{"team": "edge"}}, "spec": spec,
	})
	require.NoError(t, err)
	item := ImportArtifactRequest{
		DPID: uuid.NewString(), Configuration: cfg, Status: status, CreatedAt: deployedAt, UpdatedAt: deployedAt,
	}
	if status != ImportStatusUndeployed {
		item.DeployedAt = &deployedAt
	}
	if revision != "" {
		rev, err := json.Marshal(revision)
		require.NoError(t, err)
		item.Properties = map[string]json.RawMessage{importRevisionProperty: rev}
	}
	return item
}

func providerItem(t *testing.T, status string, deployedAt time.Time, revision, url string) ImportArtifactRequest {
	t.Helper()
	return kindItem(t, kindLLMProvider, "gemini-on-gw", providerSpec(url, providerKey), status, deployedAt, revision)
}

var importT0 = time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)

func TestImportProviderCreatesDeployedImport(t *testing.T) {
	f := newKindImportFixture(t)
	item := providerItem(t, ImportStatusDeployed, importT0, "r1", "https://generativelanguage.googleapis.com")

	results, logs := f.push(t, f.g1, item)

	p := f.provider(t, "gemini-on-gw")
	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI},
		results[item.DPID])
	assert.True(t, p.Imported())
	assert.Equal(t, importedBy, p.CreatedBy)
	assert.Equal(t, "gemini", p.TemplateHandle)
	assert.Equal(t, "Gemini on GW", p.Configuration.Name)
	assert.Equal(t, "v1.0", p.Configuration.Version)
	require.NotNil(t, p.Configuration.Context)
	assert.Equal(t, "/gemini", *p.Configuration.Context)
	require.NotNil(t, p.Configuration.VHost)
	assert.Equal(t, "llm.example.com", *p.Configuration.VHost)
	assert.Equal(t, "https://generativelanguage.googleapis.com", p.Configuration.Upstream.Main.URL)

	row := f.statusRow(t, f.g1, p)
	require.NotNil(t, row)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
	assert.Nil(t, f.statusRow(t, f.g2, p), "only the pushing gateway runs it")

	// The credential is sealed into the secret store; neither the row nor the deployment holds it.
	path := gwsecret.LLMProvider(p.UUID)
	stored, err := f.secrets.Get(context.Background(), f.ouID, path)
	require.NoError(t, err)
	assert.Equal(t, providerKey, stored)
	auth := p.Configuration.Upstream.Main.Auth
	require.NotNil(t, auth)
	assert.Nil(t, auth.Value)
	require.NotNil(t, auth.SecretRef)
	assert.Equal(t, path, *auth.SecretRef)
	assert.NotContains(t, f.storedConfiguration(t, p.UUID), providerKey)
	content := string(f.rowDeployment(t, row).Content)
	assert.NotContains(t, content, providerKey)
	assert.Contains(t, content, path)
	assert.Contains(t, content, `"labels":{"team":"edge"}`, "the rest of the pushed configuration is kept")
	assert.Contains(t, content, `"header":"x-goog-api-key"`)
	assert.NotContains(t, logs, providerKey)
}

// A newer push writes the runtime the gateway runs; what AMP owns (description, OpenAPI, models, catalog) stays.
func TestImportProviderNewerPushUpdatesRuntimeKeepsAMPFields(t *testing.T) {
	f := newKindImportFixture(t)
	f.pushOK(t, f.g1, providerItem(t, ImportStatusDeployed, importT0, "r1", "https://old.example.com"))
	p := f.provider(t, "gemini-on-gw")
	require.NoError(t, f.gdb.Model(&gwmodels.LLMProvider{}).Where("id = ?", p.UUID).UpdateColumns(map[string]any{
		"description": "Edited in AMP", "openapi_spec": "openapi: 3.0.0", "model_list": `[{"id":"gemini"}]`,
	}).Error)
	require.NoError(t, f.gdb.Model(&gwmodels.Artifact{}).Where("id = ?", p.UUID).UpdateColumn("in_catalog", false).Error)
	newer := kindItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("https://new.example.com", "sk-rotated"),
		ImportStatusDeployed, importT0.Add(time.Minute), "r2")

	res := f.pushOK(t, f.g1, newer)

	updated := f.provider(t, "gemini-on-gw")
	assert.Equal(t, p.UUID.String(), res.ID)
	assert.Equal(t, p.UUID, updated.UUID)
	assert.Equal(t, "https://new.example.com", updated.Configuration.Upstream.Main.URL)
	assert.Equal(t, "Edited in AMP", updated.Description)
	assert.Equal(t, "openapi: 3.0.0", updated.OpenAPISpec)
	assert.Equal(t, `[{"id":"gemini"}]`, updated.ModelList)
	assert.False(t, updated.InCatalog)
	assert.True(t, updated.Imported())
	assert.Equal(t, importedBy, updated.CreatedBy)
	stored, err := f.secrets.Get(context.Background(), f.ouID, gwsecret.LLMProvider(p.UUID))
	require.NoError(t, err)
	assert.Equal(t, "sk-rotated", stored)
	assert.Equal(t, int64(2), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", p.UUID))
	d := f.rowDeployment(t, f.statusRow(t, f.g1, updated))
	assert.Equal(t, "r2", d.Metadata[importRevisionProperty])
}

// An older push from another gateway leaves the working copy and the first gateway's row alone, and still records
// what the second gateway runs.
func TestImportProviderOlderPushKeepsWorkingCopy(t *testing.T) {
	f := newKindImportFixture(t)
	f.pushOK(t, f.g1, providerItem(t, ImportStatusDeployed, importT0, "r2", "https://new.example.com"))
	p := f.provider(t, "gemini-on-gw")
	g1Before := f.statusRow(t, f.g1, p)
	older := providerItem(t, ImportStatusFailed, importT0.Add(-time.Hour), "r1", "https://old.example.com")

	res := f.pushOK(t, f.g2, older)

	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusFailed, Origin: gwmodels.OriginGatewayAPI}, res)
	assert.Equal(t, "https://new.example.com", f.provider(t, "gemini-on-gw").Configuration.Upstream.Main.URL)
	assert.Equal(t, g1Before, f.statusRow(t, f.g1, p))
	g2 := f.statusRow(t, f.g2, p)
	require.NotNil(t, g2)
	assert.Equal(t, gwmodels.DeploymentStatusFailed, g2.Status)
	d := f.rowDeployment(t, g2)
	assert.Equal(t, "r1", d.Metadata[importRevisionProperty])
	assert.True(t, importT0.Add(-time.Hour).Equal(d.CreatedAt))
	assert.Contains(t, string(d.Content), "https://old.example.com")
}

// The gateway pushes everything again on every reconnect; the same revision writes nothing.
func TestImportProviderSameRevisionTwice(t *testing.T) {
	f := newKindImportFixture(t)
	item := providerItem(t, ImportStatusDeployed, importT0, "r1", "https://llm.example.com")
	f.pushOK(t, f.g1, item)
	p := f.provider(t, "gemini-on-gw")
	row := f.statusRow(t, f.g1, p)
	config := f.storedConfiguration(t, p.UUID)

	again := item
	again.DPID = uuid.NewString()
	res := f.pushOK(t, f.g1, again)

	assert.Equal(t, p.UUID.String(), res.ID)
	assert.Equal(t, int64(1), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", p.UUID))
	assert.Equal(t, row, f.statusRow(t, f.g1, p))
	assert.Equal(t, p, f.provider(t, "gemini-on-gw"))
	assert.Equal(t, config, f.storedConfiguration(t, p.UUID))
}

func TestImportProviderUnknownTemplateFails(t *testing.T) {
	f := newKindImportFixture(t)
	spec := providerSpec("https://llm.example.com", providerKey)
	spec["template"] = "missing"
	item := kindItem(t, kindLLMProvider, "gemini-on-gw", spec, ImportStatusDeployed, importT0, "r1")

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, failedWith(`LLM provider template "missing" does not exist in Agent Manager`), results[item.DPID])
	assert.Zero(t, f.count(t, &gwmodels.Artifact{}, "org_id = ?", f.ouID))
	assert.Zero(t, f.secrets.Len())
}

// The gateway ships AMP's built-in templates too: its copies are accepted under their handles and nothing is written.
func TestImportBuiltinTemplateWritesNothing(t *testing.T) {
	f := newKindImportFixture(t)
	var items []ImportArtifactRequest
	for _, builtin := range resources.BuiltInLLMProviderTemplates {
		items = append(items, kindItem(t, kindLLMProviderTemplate, builtin.Handle,
			map[string]any{"displayName": builtin.Name, "managedBy": managedByWSO2}, ImportStatusDeployed, importT0, ""))
	}
	require.NotEmpty(t, items)

	results, _ := f.push(t, f.g1, items...)

	for i, item := range items {
		assert.Equal(t, ImportArtifactResult{
			ID: resources.BuiltInLLMProviderTemplates[i].Handle, Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI,
		}, results[item.DPID])
	}
	assert.Zero(t, f.count(t, &gwmodels.LLMProviderTemplate{}, "org_id = ?", f.ouID))
}

// A gateway's own template becomes an organization template, which a provider in the same push can use.
func TestImportOrgTemplateCreatesImport(t *testing.T) {
	f := newKindImportFixture(t)
	deployedAt := time.Date(2026, 11, 20, 10, 0, 0, 123456789, time.UTC)
	tplItem := kindItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{
		"displayName": "Acme LLM", "managedBy": "customer",
		"promptTokens": map[string]any{"location": "payload", "identifier": "$.usage.prompt_tokens"},
		"metadata":     map[string]any{"endpointUrl": "https://acme.example.com"},
	}, ImportStatusDeployed, deployedAt, "")
	spec := providerSpec("https://acme.example.com", providerKey)
	spec["template"] = "acme-llm"
	provItem := kindItem(t, kindLLMProvider, "acme-on-gw", spec, ImportStatusDeployed, deployedAt, "r1")

	results, logs := f.push(t, f.g1, provItem, tplItem)

	tpl := f.template(t, "acme-llm")
	assert.Equal(t, ImportArtifactResult{ID: tpl.UUID.String(), Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI},
		results[tplItem.DPID])
	assert.True(t, tpl.Imported())
	assert.Equal(t, importedBy, tpl.CreatedBy)
	assert.Equal(t, "Acme LLM", tpl.Name)
	assert.Equal(t, &gwmodels.ExtractionIdentifier{Location: "payload", Identifier: "$.usage.prompt_tokens"}, tpl.PromptTokens)
	require.NotNil(t, tpl.Metadata)
	assert.Equal(t, "https://acme.example.com", tpl.Metadata.EndpointURL)
	want := deployedAt.Truncate(time.Microsecond)
	assert.True(t, want.Equal(tpl.CreatedAt), "created at %s", tpl.CreatedAt)
	assert.True(t, want.Equal(tpl.UpdatedAt), "updated at %s", tpl.UpdatedAt)
	require.Empty(t, results[provItem.DPID].Error, logs)
	assert.Equal(t, "acme-llm", f.provider(t, "acme-on-gw").TemplateHandle)
}

// An imported template takes a push only when it is newer than the one that last wrote it, and keeps its description.
func TestImportOrgTemplateUpdatesOnlyWhenNewer(t *testing.T) {
	f := newKindImportFixture(t)
	push := func(name string, deployedAt time.Time) ImportArtifactResult {
		t.Helper()
		return f.pushOK(t, f.g1, kindItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": name},
			ImportStatusDeployed, deployedAt, ""))
	}
	push("Acme v1", importT0)
	created := f.template(t, "acme-llm")
	require.NoError(t, f.gdb.Model(&gwmodels.LLMProviderTemplate{}).Where("id = ?", created.UUID).
		UpdateColumn("description", "Edited in AMP").Error)

	for name, at := range map[string]time.Time{"Acme older": importT0.Add(-time.Hour), "Acme same": importT0} {
		assert.Equal(t, created.UUID.String(), push(name, at).ID)
		kept := f.template(t, "acme-llm")
		assert.Equal(t, "Acme v1", kept.Name, name)
		assert.True(t, importT0.Equal(kept.UpdatedAt), name)
	}

	assert.Equal(t, created.UUID.String(), push("Acme v2", importT0.Add(time.Hour)).ID)
	updated := f.template(t, "acme-llm")
	assert.Equal(t, created.UUID, updated.UUID)
	assert.Equal(t, "Acme v2", updated.Name)
	assert.Equal(t, "Edited in AMP", updated.Description)
	assert.True(t, importT0.Add(time.Hour).Equal(updated.UpdatedAt))
	assert.True(t, importT0.Equal(updated.CreatedAt))
	assert.True(t, updated.Imported())
}

// A template AMP created is never written by a push, however new: the push is refused, and its removal is accepted and
// changes nothing. A template of a new name in the same push is imported.
func TestImportRefusesATemplateNamedLikeAMPs(t *testing.T) {
	f := newKindImportFixture(t)
	amp := &gwmodels.LLMProviderTemplate{OUID: f.ouID, Handle: "acme-llm", Name: "AMP Acme", CreatedBy: "admin"}
	require.NoError(t, f.templates.Create(amp))
	before := f.template(t, "acme-llm")
	later := time.Now().UTC().Add(time.Hour)
	refused := kindItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Gateway Acme"},
		ImportStatusDeployed, later, "")
	removed := kindItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Gateway Acme"},
		ImportStatusUndeployed, later, "")
	other := kindItem(t, kindLLMProviderTemplate, "acme-llm-2", map[string]any{"displayName": "Gateway Acme 2"},
		ImportStatusDeployed, later, "")

	results, logs := f.push(t, f.g1, refused, removed, other)

	assert.Equal(t, failedWith(
		`a template named "acme-llm" was created in Agent Manager; rename the gateway's template to import it`),
		results[refused.DPID])
	assert.Equal(t, ImportArtifactResult{Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI},
		results[removed.DPID])
	assert.Equal(t, before, f.template(t, "acme-llm"))
	assert.Equal(t, gwmodels.OriginControlPlane, before.Origin)
	require.Empty(t, results[other.DPID].Error, logs)
	created := f.template(t, "acme-llm-2")
	assert.True(t, created.Imported())
	assert.Equal(t, created.UUID.String(), results[other.DPID].ID)
}

func TestImportTemplateOverBuiltinFails(t *testing.T) {
	f := newKindImportFixture(t)
	item := kindItem(t, kindLLMProviderTemplate, "openai", map[string]any{"displayName": "My OpenAI", "managedBy": "customer"},
		ImportStatusDeployed, importT0, "")

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, failedWith(`template "openai" is built into Agent Manager`), results[item.DPID])
	assert.Zero(t, f.count(t, &gwmodels.LLMProviderTemplate{}, "org_id = ?", f.ouID))
}

// A removal on the gateway marks its row UNDEPLOYED; the provider stays, for a user to delete in AMP.
func TestImportUndeployedProviderMarksRowUndeployed(t *testing.T) {
	f := newKindImportFixture(t)
	f.pushOK(t, f.g1, providerItem(t, ImportStatusDeployed, importT0, "r1", "https://llm.example.com"))
	p := f.provider(t, "gemini-on-gw")

	res := f.pushOK(t, f.g1, providerItem(t, ImportStatusUndeployed, importT0.Add(time.Minute), "", "https://llm.example.com"))

	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI}, res)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, f.statusRow(t, f.g1, p).Status)
	kept := f.provider(t, "gemini-on-gw")
	assert.Equal(t, p.UUID, kept.UUID)
	assert.True(t, kept.Imported())
	assert.Equal(t, "https://llm.example.com", kept.Configuration.Upstream.Main.URL)
}

// A push made before a removal the gateway already reported is stale: it writes nothing, and the item still succeeds.
func TestImportProviderPushBeforeARemovalKeepsWorkingCopy(t *testing.T) {
	f := newKindImportFixture(t)
	f.pushOK(t, f.g1, providerItem(t, ImportStatusDeployed, importT0, "r1", "https://a.example.com"))
	p := f.provider(t, "gemini-on-gw")
	f.pushOK(t, f.g1, providerItem(t, ImportStatusUndeployed, importT0.Add(2*time.Hour), "", ""))
	config := f.storedConfiguration(t, p.UUID)

	res := f.pushOK(t, f.g1, providerItem(t, ImportStatusDeployed, importT0.Add(time.Hour), "r2", "https://b.example.com"))

	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI}, res)
	kept := f.provider(t, "gemini-on-gw")
	assert.Equal(t, "https://a.example.com", kept.Configuration.Upstream.Main.URL)
	assert.Equal(t, config, f.storedConfiguration(t, p.UUID))
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, f.statusRow(t, f.g1, kept).Status)
	assert.Equal(t, int64(1), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", p.UUID))
}
