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

package gwsvc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1/identitymocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/resources"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// importItem is an item the gateway pushes for its own artifact of kind, named handle, with spec. A deployed item
// was deployed now.
func importItem(t *testing.T, kind, handle string, spec map[string]any, status string) ImportArtifactRequest {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kind,
		"metadata": map[string]any{"name": handle}, "spec": spec,
	})
	require.NoError(t, err)
	now := time.Now().UTC()
	item := ImportArtifactRequest{DPID: uuid.NewString(), Configuration: cfg, Status: status, CreatedAt: now, UpdatedAt: now}
	if status == ImportStatusDeployed {
		item.DeployedAt = &now
	}
	return item
}

// newImportService is the import service over the real repositories, for a new organization with one egress
// gateway mapped to its default environment. Its built-in templates are AMP's own.
func newImportService(t *testing.T) (*ArtifactImportService, *gorm.DB, *gwmodels.Gateway) {
	t.Helper()
	svc, gdb, gw, _ := newImportServiceWithSecrets(t)
	return svc, gdb, gw
}

// newImportServiceWithSecrets is newImportService, and the secret store its repositories keep credentials in.
func newImportServiceWithSecrets(t *testing.T) (*ArtifactImportService, *gorm.DB, *gwmodels.Gateway, *gwtest.Secrets) {
	t.Helper()
	svc, gdb, gw, secrets, _ := newImportServiceWithMCP(t)
	return svc, gdb, gw, secrets
}

// newImportServiceWithMCP is newImportServiceWithSecrets, and the MCP proxy service it imports MCP proxies through.
func newImportServiceWithMCP(t *testing.T) (*ArtifactImportService, *gorm.DB, *gwmodels.Gateway, *gwtest.Secrets, *MCPProxyService) {
	t.Helper()
	f := newImportFixture(t)
	return f.svc, f.gdb, f.gw, f.secrets, f.mcp
}

// importFixture is the import service and what it is built from.
type importFixture struct {
	svc     *ArtifactImportService
	gdb     *gorm.DB
	gw      *gwmodels.Gateway
	secrets *gwtest.Secrets
	mcp     *MCPProxyService
	mcpKind *MCPProxyKind
	core    *reconcile.Core
	hub     *recordingEventHub // every event the core sends
}

// newImportFixture builds newImportService's service and keeps what it is built from.
func newImportFixture(t *testing.T) importFixture {
	t.Helper()
	gdb := db.GetDB()
	gw := gwtest.Gateway(t, gdb, dbtest.Org(t, gdb), gwmodels.GatewayRoleEgress)
	secrets := gwtest.NewSecrets()
	coreAPI := repositories.NewCoreReadAPI(gdb)
	deployments := gwrepo.NewDeploymentRepo(gdb)
	gateways := gwrepo.NewGatewayRepo(gdb)
	tplStore := NewLLMTemplateStore()
	tplStore.Load(resources.BuiltInLLMProviderTemplates)
	imports := newGatewayImports(gdb)
	templates := NewLLMProviderTemplateService(gwrepo.NewLLMProviderTemplateRepo(gdb), tplStore, imports)
	mcpKind := NewMCPProxyKind(gdb, gateways, deployments, nil, nil)
	hub := &recordingEventHub{}
	// The organization has no identity provider, as in a fresh install.
	resolver := &identitymocks.DirectoryMock{ForFunc: func(context.Context, string, string) (identityv1.Client, error) {
		return nil, identityv1.ErrNotProvisioned
	}}
	core := reconcile.NewCore(gdb, deployments, hub,
		reconcile.Kinds{NewLLMProviderKind(gdb), NewLLMProxyKind(gdb, gateways, deployments), mcpKind},
		reconcile.Config{}, discardLogger())
	mcp := NewMCPProxyService(gdb, gwrepo.NewMCPProxyRepo(gdb, coreAPI, secrets), gwrepo.NewMCPProxyEndpointRepository(gdb),
		deployments, gateways, gwrepo.NewEnvAgentMCPMappingRepository(gdb), gwrepo.NewAgentConfigurationRepository(gdb),
		nil, nil, discardLogger(), secrets, gwrepo.NewMCPProxyScopeRepository(gdb), resolver, core, mcpKind, coreAPI, nil, imports)
	store := gwsecret.NewStore()
	store.Use(secrets)
	svc := NewArtifactImportService(gdb, gwrepo.NewGatewayImportRepo(gdb), deployments, gwrepo.NewArtifactRepo(gdb, secrets),
		gateways, core, templates, gwrepo.NewLLMProviderRepo(gdb, secrets), gwrepo.NewLLMProxyRepo(gdb, secrets), mcp, coreAPI, store)
	return importFixture{svc: svc, gdb: gdb, gw: gw, secrets: secrets, mcp: mcp, mcpKind: mcpKind, core: core, hub: hub}
}

// newGatewayImports reads the import records of the test database.
func newGatewayImports(gdb *gorm.DB) *GatewayImports {
	return NewGatewayImports(gdb, gwrepo.NewGatewayImportRepo(gdb), gwrepo.NewGatewayRepo(gdb), gwrepo.NewDeploymentRepo(gdb))
}

// importCtx is a context whose logger writes into the returned buffer, so a test reads what an import logs.
func importCtx() (context.Context, *bytes.Buffer) {
	var buf bytes.Buffer
	return logger.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&buf, nil))), &buf
}

func orgRows(t *testing.T, gdb *gorm.DB, table, ouID string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, gdb.Table(table).Where("org_id = ?", ouID).Count(&n).Error)
	return n
}

func importRecord(t *testing.T, gdb *gorm.DB, ouID string, id uuid.UUID) *gwmodels.GatewayImport {
	t.Helper()
	rec, err := gwrepo.NewGatewayImportRepo(gdb).GetByArtifact(context.Background(), ouID, id)
	require.NoError(t, err)
	return rec
}

func orgTemplate(t *testing.T, gdb *gorm.DB, ouID, handle string) *gwmodels.LLMProviderTemplate {
	t.Helper()
	tpl, err := gwrepo.NewLLMProviderTemplateRepo(gdb).GetByHandle(handle, ouID)
	require.NoError(t, err)
	return tpl
}

// configHash is the hash the service records for item in the organization, under the organization's stored key.
func configHash(t *testing.T, svc *ArtifactImportService, ouID string, item ImportArtifactRequest) string {
	t.Helper()
	hash, err := ConfigHash(storedHashKey(t, svc, ouID), item.Configuration)
	require.NoError(t, err)
	return hash
}

func storedHashKey(t *testing.T, svc *ArtifactImportService, ouID string) []byte {
	t.Helper()
	key, err := svc.hashKey(context.Background(), ouID)
	require.NoError(t, err)
	return key
}

func failedWith(msg string) ImportArtifactResult {
	return ImportArtifactResult{Status: importStatusFailed, Error: msg}
}

var builtinTemplateHandles = []string{"openai", "anthropic", "awsbedrock", "azure-openai", "azureai-foundry", "gemini", "mistralai"}

func TestImportBuiltinTemplatesWriteNothing(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	handles := map[string]string{}
	var items []ImportArtifactRequest
	for _, handle := range builtinTemplateHandles {
		item := importItem(t, kindLLMProviderTemplate, handle, map[string]any{"displayName": handle, "managedBy": "wso2"},
			ImportStatusDeployed)
		handles[item.DPID] = handle
		items = append(items, item)
	}

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), items)

	assert.Equal(t, 7, resp.Total)
	assert.Equal(t, 7, resp.Success)
	assert.Zero(t, resp.Failed)
	for dpid, handle := range handles {
		assert.Equal(t, ImportArtifactResult{ID: handle, Status: ImportStatusDeployed}, resp.Artifacts[dpid])
	}
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_llm_provider_templates", gw.OUID))
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

func TestImportCustomTemplate(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	item := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{
		"displayName": "Acme LLM", "managedBy": "customer",
		"promptTokens": map[string]any{"location": "payload", "identifier": "$.usage.prompt_tokens"},
	}, ImportStatusDeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item})

	assert.Equal(t, ImportArtifactResult{ID: "acme-llm", Status: ImportStatusDeployed}, resp.Artifacts[item.DPID])
	tpl := orgTemplate(t, gdb, gw.OUID, "acme-llm")
	assert.Equal(t, "Acme LLM", tpl.Name)
	assert.Equal(t, "gateway", tpl.CreatedBy)
	assert.Equal(t, &gwmodels.ExtractionIdentifier{Location: "payload", Identifier: "$.usage.prompt_tokens"}, tpl.PromptTokens)
	rec := importRecord(t, gdb, gw.OUID, tpl.UUID)
	require.NotNil(t, rec)
	assert.Equal(t, gwmodels.ImportTargetTemplate, rec.TargetKind)
	assert.Equal(t, tpl.UUID, rec.TargetID)
	assert.Nil(t, rec.DeployedArtifactID)
	assert.Equal(t, gw.UUID, rec.GatewayID)
	assert.Equal(t, configHash(t, svc, gw.OUID, item), rec.ConfigHash)
}

func TestImportTemplateSameHashWritesNothing(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	item := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme LLM"}, ImportStatusDeployed)
	svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item})
	before := orgTemplate(t, gdb, gw.OUID, "acme-llm")
	time.Sleep(10 * time.Millisecond) // so a write's timestamp would differ

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item})

	assert.Equal(t, ImportArtifactResult{ID: "acme-llm", Status: ImportStatusDeployed}, resp.Artifacts[item.DPID])
	after := orgTemplate(t, gdb, gw.OUID, "acme-llm")
	assert.Equal(t, before.UUID, after.UUID)
	assert.True(t, before.UpdatedAt.Equal(after.UpdatedAt), "the template is not written again")
	assert.Equal(t, int64(1), orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

func TestImportChangedTemplateIsUpdatedInPlace(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	first := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme LLM"}, ImportStatusDeployed)
	svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{first})
	created := orgTemplate(t, gdb, gw.OUID, "acme-llm")
	changed := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme LLM v2"}, ImportStatusDeployed)
	changed.DPID = first.DPID

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{changed})

	assert.Equal(t, ImportArtifactResult{ID: "acme-llm", Status: ImportStatusDeployed}, resp.Artifacts[changed.DPID])
	updated := orgTemplate(t, gdb, gw.OUID, "acme-llm")
	assert.Equal(t, created.UUID, updated.UUID)
	assert.Equal(t, "Acme LLM v2", updated.Name)
	rec := importRecord(t, gdb, gw.OUID, created.UUID)
	require.NotNil(t, rec)
	assert.Equal(t, configHash(t, svc, gw.OUID, changed), rec.ConfigHash)
	assert.Equal(t, int64(1), orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

func TestImportBuiltinHandleWithoutManagedBy(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	item := importItem(t, kindLLMProviderTemplate, "openai", map[string]any{"displayName": "My OpenAI"}, ImportStatusDeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item})

	assert.Equal(t, 1, resp.Failed)
	assert.Equal(t, failedWith(`template "openai" is built into Agent Manager`), resp.Artifacts[item.DPID])
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_llm_provider_templates", gw.OUID))
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

// A template the module can't decode fails without echoing the configuration back.
func TestImportMalformedTemplate(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	item := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"promptTokens": "sk-not-an-object"},
		ImportStatusDeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item})

	assert.Equal(t, failedWith("configuration is not a valid LlmProviderTemplate"), resp.Artifacts[item.DPID])
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_llm_provider_templates", gw.OUID))
}

func TestImportUnknownKind(t *testing.T) {
	svc, _, gw := newImportService(t)
	restAPI := importItem(t, "RestApi", "reading-list", map[string]any{"context": "/books"}, ImportStatusDeployed)
	template := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme"}, ImportStatusDeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{restAPI, template})

	assert.Equal(t, ImportArtifactsResponse{
		Total: 2, Success: 1, Failed: 1,
		Artifacts: map[string]ImportArtifactResult{
			restAPI.DPID:  failedWith(`kind "RestApi" is not supported by Agent Manager`),
			template.DPID: {ID: "acme-llm", Status: ImportStatusDeployed},
		},
	}, resp)
}

// An item whose kind, handle or status can't be read fails under its own dpid; the rest of the batch imports.
func TestImportUnreadableItemsFailAlone(t *testing.T) {
	svc, _, gw := newImportService(t)
	notObject := ImportArtifactRequest{DPID: uuid.NewString(), Configuration: json.RawMessage(`[1]`), Status: ImportStatusDeployed}
	noName := ImportArtifactRequest{
		DPID: uuid.NewString(), Configuration: json.RawMessage(`{"kind":"LlmProviderTemplate","metadata":{}}`),
		Status: ImportStatusDeployed,
	}
	noKind := ImportArtifactRequest{
		DPID: uuid.NewString(), Configuration: json.RawMessage(`{"metadata":{"name":"x"}}`), Status: ImportStatusDeployed,
	}
	badStatus := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme"}, "paused")
	good := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme"}, ImportStatusDeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(),
		[]ImportArtifactRequest{notObject, noName, noKind, badStatus, good})

	assert.Equal(t, ImportArtifactsResponse{
		Total: 5, Success: 1, Failed: 4,
		Artifacts: map[string]ImportArtifactResult{
			notObject.DPID: failedWith("configuration is not a JSON object"),
			noName.DPID:    failedWith("configuration has no metadata.name"),
			noKind.DPID:    failedWith(`kind "" is not supported by Agent Manager`),
			badStatus.DPID: failedWith(`status "paused" is not deployed or undeployed`),
			good.DPID:      {ID: "acme-llm", Status: ImportStatusDeployed},
		},
	}, resp)
}

func TestImportUndeployUnknownIsNoop(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	item := importItem(t, kindLLMProviderTemplate, "never-seen", map[string]any{"displayName": "Never"}, ImportStatusUndeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item})

	assert.Equal(t, ImportArtifactResult{ID: "never-seen", Status: ImportStatusUndeployed}, resp.Artifacts[item.DPID])
	assert.Equal(t, 1, resp.Success)
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_llm_provider_templates", gw.OUID))
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

func TestImportRemovedTemplateIsDeleted(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	spec := map[string]any{"displayName": "Acme LLM"}
	svc.Import(context.Background(), gw.OUID, gw.UUID.String(),
		[]ImportArtifactRequest{importItem(t, kindLLMProviderTemplate, "acme-llm", spec, ImportStatusDeployed)})
	removed := importItem(t, kindLLMProviderTemplate, "acme-llm", spec, ImportStatusUndeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{removed})

	assert.Equal(t, ImportArtifactResult{ID: "acme-llm", Status: ImportStatusUndeployed}, resp.Artifacts[removed.DPID])
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_llm_provider_templates", gw.OUID))
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

// A removed template that a provider still uses is kept, with its record, as AMP's own delete keeps it.
func TestImportRemovedTemplateInUseIsKept(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	spec := map[string]any{"displayName": "Acme LLM"}
	svc.Import(context.Background(), gw.OUID, gw.UUID.String(),
		[]ImportArtifactRequest{importItem(t, kindLLMProviderTemplate, "acme-llm", spec, ImportStatusDeployed)})
	tpl := orgTemplate(t, gdb, gw.OUID, "acme-llm")
	require.NoError(t, gwrepo.NewLLMProviderRepo(gdb, gwtest.NewSecrets()).Create(gdb, &gwmodels.LLMProvider{
		TemplateHandle: "acme-llm",
		Configuration: gwmodels.LLMProviderConfig{
			Name: "uses-acme", Handle: "uses-acme", Version: "v1",
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "https://llm.example.com"}},
		},
	}, "uses-acme", "uses-acme", "v1", gw.OUID))
	removed := importItem(t, kindLLMProviderTemplate, "acme-llm", spec, ImportStatusUndeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{removed})

	assert.Equal(t, ImportArtifactResult{ID: "acme-llm", Status: ImportStatusUndeployed}, resp.Artifacts[removed.DPID])
	assert.Equal(t, tpl.UUID, orgTemplate(t, gdb, gw.OUID, "acme-llm").UUID)
	assert.NotNil(t, importRecord(t, gdb, gw.OUID, tpl.UUID))
}

// A template AMP created is never taken over by a gateway, and a gateway's removal leaves it alone.
func TestImportRefusesATemplateAMPCreated(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	_, err := svc.templates.Create(gw.OUID, "me", &gwmodels.LLMProviderTemplate{Handle: "house", Name: "House"})
	require.NoError(t, err)
	spec := map[string]any{"displayName": "Gateway's own"}
	deployed := importItem(t, kindLLMProviderTemplate, "house", spec, ImportStatusDeployed)
	removed := importItem(t, kindLLMProviderTemplate, "house", spec, ImportStatusUndeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{deployed, removed})

	assert.Equal(t, failedWith(`an artifact named "house" already exists in Agent Manager and was not created on this gateway`),
		resp.Artifacts[deployed.DPID])
	assert.Equal(t, ImportArtifactResult{ID: "house", Status: ImportStatusUndeployed}, resp.Artifacts[removed.DPID])
	assert.Equal(t, "House", orgTemplate(t, gdb, gw.OUID, "house").Name)
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

// fakeImporter stands in for a kind's importer, so the orchestrator is tested apart from any one kind. kind is the
// artifacts.kind it keeps, "" for templates.
type fakeImporter struct {
	kind             string
	applyFn          func(tx *gorm.DB, in importInput) (importOutput, error)
	removeFn         func(tx *gorm.DB, in importInput) error
	applied, removed int
}

func (f *fakeImporter) artifactKind() string { return f.kind }

func (f *fakeImporter) apply(_ context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	f.applied++
	return f.applyFn(tx, in)
}

func (f *fakeImporter) remove(_ context.Context, tx *gorm.DB, in importInput) error {
	f.removed++
	if f.removeFn == nil {
		return nil
	}
	return f.removeFn(tx, in)
}

func createArtifact(t *testing.T, tx *gorm.DB, ouID, kind, handle string) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	require.NoError(t, gwrepo.NewArtifactRepo(tx, nil).Create(tx, &gwmodels.Artifact{
		UUID: id, Handle: handle, Name: handle, Version: "v1", Kind: kind, OUID: ouID,
	}))
	return id
}

// selfDeployingImporter creates the pushed artifact on its first import and deploys the artifact itself, as the
// provider and proxy importers do.
func selfDeployingImporter(t *testing.T, kind string) *fakeImporter {
	return &fakeImporter{kind: kind, applyFn: func(tx *gorm.DB, in importInput) (importOutput, error) {
		var id uuid.UUID
		if in.Record != nil {
			id = in.Record.TargetID
		} else {
			id = createArtifact(t, tx, in.OUID, kind, in.Handle)
		}
		return importOutput{
			ArtifactID: &id, DeployedArtifactID: &id, DeployedKind: kind, DeployedHandle: in.Handle,
			Content: []byte("kind: " + kind),
		}, nil
	}}
}

func artifactByHandle(t *testing.T, gdb *gorm.DB, ouID, handle string) *gwmodels.Artifact {
	t.Helper()
	art, err := gwrepo.NewArtifactRepo(gdb, nil).GetByHandle(handle, ouID)
	require.NoError(t, err)
	return art
}

func statusRow(t *testing.T, gdb *gorm.DB, gw *gwmodels.Gateway, artifactID uuid.UUID) *gwmodels.DeploymentStatusRecord {
	t.Helper()
	row, err := gwrepo.NewDeploymentRepo(gdb).GetStatusRecord(context.Background(), gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: gw.OUID, ArtifactUUID: artifactID}, GatewayUUID: gw.UUID,
	})
	require.NoError(t, err)
	require.NotNil(t, row)
	return row
}

func at(t time.Time) *time.Time { return &t }

func TestImportRecordsTheGatewaysDeployment(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	svc.importers[kindLLMProvider] = selfDeployingImporter(t, gwmodels.KindLLMProvider)
	item := importItem(t, kindLLMProvider, "gem", map[string]any{"context": "/gem"}, ImportStatusDeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item})

	art := artifactByHandle(t, gdb, gw.OUID, "gem")
	assert.Equal(t, ImportArtifactResult{ID: art.UUID.String(), Status: ImportStatusDeployed}, resp.Artifacts[item.DPID])
	row := statusRow(t, gdb, gw, art.UUID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
	assert.Nil(t, row.NextAttemptAt, "nothing is queued for the gateway")
	assert.True(t, gwmodels.NewPerformedAt(*item.DeployedAt).Equal(row.PerformedAt))
	require.NotNil(t, row.DeploymentID)
	deployment, err := gwrepo.NewDeploymentRepo(gdb).GetWithContent(row.DeploymentID.String(), art.UUID.String(), gw.OUID)
	require.NoError(t, err)
	assert.Equal(t, "kind: LlmProvider", string(deployment.Content))
	rec := importRecord(t, gdb, gw.OUID, art.UUID)
	require.NotNil(t, rec)
	assert.Equal(t, gwmodels.ImportTargetArtifact, rec.TargetKind)
	assert.Equal(t, art.UUID, rec.TargetID)
	assert.Equal(t, &art.UUID, rec.DeployedArtifactID)
	assert.Equal(t, gw.UUID, rec.GatewayID)
	assert.Equal(t, configHash(t, svc, gw.OUID, item), rec.ConfigHash)
}

// An unchanged push, or one older than what the gateway last deployed, writes nothing; a newer change applies.
func TestImportSkipsAnUnchangedOrOlderPush(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	fake := selfDeployingImporter(t, gwmodels.KindLLMProvider)
	svc.importers[kindLLMProvider] = fake
	t0 := time.Now().UTC().Add(-time.Hour)
	first := importItem(t, kindLLMProvider, "gem", map[string]any{"context": "/gem"}, ImportStatusDeployed)
	first.DeployedAt = at(t0)
	push := func(item ImportArtifactRequest) ImportArtifactResult {
		return svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item}).Artifacts[item.DPID]
	}
	push(first)
	art := artifactByHandle(t, gdb, gw.OUID, "gem")
	want := ImportArtifactResult{ID: art.UUID.String(), Status: ImportStatusDeployed}

	again := first
	again.DeployedAt = at(t0.Add(time.Minute))
	assert.Equal(t, want, push(again))
	assert.Equal(t, 1, fake.applied, "an unchanged push is not applied")

	older := importItem(t, kindLLMProvider, "gem", map[string]any{"context": "/older"}, ImportStatusDeployed)
	older.DeployedAt = at(t0.Add(-time.Minute))
	assert.Equal(t, want, push(older))
	assert.Equal(t, 1, fake.applied, "an older push is not applied")
	assert.Equal(t, configHash(t, svc, gw.OUID, first), importRecord(t, gdb, gw.OUID, art.UUID).ConfigHash)

	newer := importItem(t, kindLLMProvider, "gem", map[string]any{"context": "/newer"}, ImportStatusDeployed)
	newer.DeployedAt = at(t0.Add(time.Hour))
	assert.Equal(t, want, push(newer))
	assert.Equal(t, 2, fake.applied)
	assert.Equal(t, configHash(t, svc, gw.OUID, newer), importRecord(t, gdb, gw.OUID, art.UUID).ConfigHash)
	assert.True(t, gwmodels.NewPerformedAt(*newer.DeployedAt).Equal(statusRow(t, gdb, gw, art.UUID).PerformedAt))
}

// A removal marks the gateway's status row UNDEPLOYED and keeps the artifact and its record, so a later deploy of
// the same configuration deploys it again.
func TestImportRemovalKeepsTheRecord(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	fake := selfDeployingImporter(t, gwmodels.KindLLMProvider)
	svc.importers[kindLLMProvider] = fake
	t0 := time.Now().UTC().Add(-time.Hour)
	spec := map[string]any{"context": "/gem"}
	deployed := importItem(t, kindLLMProvider, "gem", spec, ImportStatusDeployed)
	deployed.DeployedAt = at(t0)
	svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{deployed})
	art := artifactByHandle(t, gdb, gw.OUID, "gem")
	removed := importItem(t, kindLLMProvider, "gem", spec, ImportStatusUndeployed)
	removed.UpdatedAt = t0.Add(time.Minute)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{removed})

	assert.Equal(t, ImportArtifactResult{ID: art.UUID.String(), Status: ImportStatusUndeployed}, resp.Artifacts[removed.DPID])
	assert.Equal(t, 1, fake.removed)
	row := statusRow(t, gdb, gw, art.UUID)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.Status)
	assert.True(t, gwmodels.NewPerformedAt(removed.UpdatedAt).Equal(row.PerformedAt))
	rec := importRecord(t, gdb, gw.OUID, art.UUID)
	require.NotNil(t, rec)
	assert.Equal(t, &art.UUID, rec.DeployedArtifactID)

	redeployed := importItem(t, kindLLMProvider, "gem", spec, ImportStatusDeployed)
	redeployed.DeployedAt = at(t0.Add(2 * time.Minute))
	resp = svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{redeployed})

	assert.Equal(t, ImportArtifactResult{ID: art.UUID.String(), Status: ImportStatusDeployed}, resp.Artifacts[redeployed.DPID])
	assert.Equal(t, 2, fake.applied)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, gdb, gw, art.UUID).Status)
}

// An importer that deploys a separate artifact and deletes it on removal (MCP) leaves the record without a
// deployed artifact; the next deploy records the new one.
func TestImportClearsADeployedArtifactTheImporterRemoved(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	fake := &fakeImporter{kind: gwmodels.KindMCPProxy}
	fake.applyFn = func(tx *gorm.DB, in importInput) (importOutput, error) {
		var proxy uuid.UUID
		if in.Record != nil {
			proxy = in.Record.TargetID
		} else {
			proxy = createArtifact(t, tx, in.OUID, gwmodels.KindMCPProxy, in.Handle)
		}
		mappingHandle := fmt.Sprintf("%s-%d", in.Handle, fake.applied)
		mapping := createArtifact(t, tx, in.OUID, gwmodels.KindMCPMapping, mappingHandle)
		return importOutput{
			ArtifactID: &proxy, DeployedArtifactID: &mapping, DeployedKind: gwmodels.KindMCPMapping,
			DeployedHandle: mappingHandle, Content: []byte("kind: Mcp"),
		}, nil
	}
	fake.removeFn = func(tx *gorm.DB, in importInput) error {
		return tx.Where("id = ?", *in.Record.DeployedArtifactID).Delete(&gwmodels.Artifact{}).Error
	}
	svc.importers[kindMCPProxy] = fake
	spec := map[string]any{"context": "/tools"}
	push := func(status string) ImportArtifactResult {
		item := importItem(t, kindMCPProxy, "tools", spec, status)
		return svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item}).Artifacts[item.DPID]
	}

	first := push(ImportStatusDeployed)
	proxy := artifactByHandle(t, gdb, gw.OUID, "tools")
	mapping := artifactByHandle(t, gdb, gw.OUID, "tools-1")
	assert.Equal(t, ImportArtifactResult{ID: mapping.UUID.String(), Status: ImportStatusDeployed}, first)

	assert.Equal(t, ImportArtifactResult{ID: proxy.UUID.String(), Status: ImportStatusUndeployed}, push(ImportStatusUndeployed))
	rec := importRecord(t, gdb, gw.OUID, proxy.UUID)
	require.NotNil(t, rec)
	assert.Equal(t, proxy.UUID, rec.TargetID)
	assert.Nil(t, rec.DeployedArtifactID)

	again := push(ImportStatusDeployed)
	assert.Equal(t, 2, fake.applied, "a deploy after the removal is applied though its configuration is unchanged")
	remapped := artifactByHandle(t, gdb, gw.OUID, "tools-2")
	assert.Equal(t, ImportArtifactResult{ID: remapped.UUID.String(), Status: ImportStatusDeployed}, again)
	assert.Equal(t, &remapped.UUID, importRecord(t, gdb, gw.OUID, proxy.UUID).DeployedArtifactID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, gdb, gw, remapped.UUID).Status)
}

// An artifact AMP created is never taken over by a gateway, and a gateway's removal leaves it alone.
func TestImportRefusesAnArtifactAMPCreated(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	fake := selfDeployingImporter(t, gwmodels.KindLLMProvider)
	svc.importers[kindLLMProvider] = fake
	createArtifact(t, gdb, gw.OUID, gwmodels.KindLLMProvider, "p1")
	deployed := importItem(t, kindLLMProvider, "p1", map[string]any{"context": "/p1"}, ImportStatusDeployed)
	removed := importItem(t, kindLLMProvider, "p1", map[string]any{"context": "/p1"}, ImportStatusUndeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{deployed, removed})

	assert.Equal(t, failedWith(`an artifact named "p1" already exists in Agent Manager and was not created on this gateway`),
		resp.Artifacts[deployed.DPID])
	assert.Equal(t, ImportArtifactResult{Status: ImportStatusUndeployed}, resp.Artifacts[removed.DPID])
	assert.Zero(t, fake.applied+fake.removed)
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

// A duplicate key means a concurrent push created the object first: the item runs once more, and a second
// duplicate fails it.
func TestImportRetriesOnceOnDuplicateKey(t *testing.T) {
	duplicate := fmt.Errorf("create template: %w", gorm.ErrDuplicatedKey)
	for name, tc := range map[string]struct {
		duplicates int
		want       ImportArtifactResult
	}{
		"once":  {duplicates: 1, want: ImportArtifactResult{ID: "acme-llm", Status: ImportStatusDeployed}},
		"twice": {duplicates: 2, want: failedWith(importFailedMessage)},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _, gw := newImportService(t)
			fake := &fakeImporter{}
			fake.applyFn = func(*gorm.DB, importInput) (importOutput, error) {
				if fake.applied <= tc.duplicates {
					return importOutput{}, duplicate
				}
				return importOutput{Builtin: true}, nil
			}
			svc.importers[kindLLMProviderTemplate] = fake
			item := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme"}, ImportStatusDeployed)
			ctx, _ := importCtx()

			resp := svc.Import(ctx, gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item})

			assert.Equal(t, tc.want, resp.Artifacts[item.DPID])
			assert.Equal(t, 2, fake.applied)
		})
	}
}

// An unexpected error reaches the gateway only as "import failed". The log names the item and the cause, and
// neither carries the item's configuration.
func TestImportReportsUnexpectedErrorsWithoutDetail(t *testing.T) {
	svc, _, gw := newImportService(t)
	svc.importers[kindLLMProviderTemplate] = &fakeImporter{applyFn: func(*gorm.DB, importInput) (importOutput, error) {
		return importOutput{}, errors.New("database is down")
	}}
	item := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"apiKey": "sk-secret"}, ImportStatusDeployed)
	ctx, logs := importCtx()

	resp := svc.Import(ctx, gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item})

	assert.Equal(t, failedWith(importFailedMessage), resp.Artifacts[item.DPID])
	for _, want := range []string{"database is down", item.DPID, kindLLMProviderTemplate, "acme-llm"} {
		assert.Contains(t, logs.String(), want)
	}
	assert.NotContains(t, logs.String(), "sk-secret")
}

// Every item fails when the pushing gateway can't be resolved in the organization, and nothing is written.
func TestImportFailsEveryItemOfAGatewayItCannotResolve(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	for name, target := range map[string]struct{ ouID, gatewayID string }{
		"unknown gateway":      {gw.OUID, uuid.NewString()},
		"another organization": {dbtest.Org(t, gdb), gw.UUID.String()},
	} {
		t.Run(name, func(t *testing.T) {
			items := []ImportArtifactRequest{
				importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme"}, ImportStatusDeployed),
				importItem(t, kindLLMProviderTemplate, "openai", map[string]any{"managedBy": "wso2"}, ImportStatusDeployed),
			}
			ctx, _ := importCtx()

			resp := svc.Import(ctx, target.ouID, target.gatewayID, items)

			assert.Equal(t, 2, resp.Failed)
			for _, item := range items {
				assert.Equal(t, failedWith(importFailedMessage), resp.Artifacts[item.DPID])
			}
			assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_llm_provider_templates", target.ouID))
		})
	}
}

// A handle another kind of artifact holds is refused before anything else, imported or not, whatever the status.
func TestImportRefusesAHandleAnotherKindHolds(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	fake := selfDeployingImporter(t, gwmodels.KindLLMProvider)
	svc.importers[kindLLMProvider] = fake
	createArtifact(t, gdb, gw.OUID, gwmodels.KindLLMProxy, "shared")
	imported := createArtifact(t, gdb, gw.OUID, gwmodels.KindLLMProxy, "imported")
	require.NoError(t, gwrepo.NewGatewayImportRepo(gdb).Save(context.Background(), &gwmodels.GatewayImport{
		OrgID: gw.OUID, TargetKind: gwmodels.ImportTargetArtifact, TargetID: imported, DeployedArtifactID: &imported,
		GatewayID: gw.UUID, ConfigHash: "h",
	}))
	spec := map[string]any{"context": "/p"}
	items := []ImportArtifactRequest{
		importItem(t, kindLLMProvider, "shared", spec, ImportStatusDeployed),
		importItem(t, kindLLMProvider, "shared", spec, ImportStatusUndeployed),
		importItem(t, kindLLMProvider, "imported", spec, ImportStatusDeployed),
	}

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), items)

	assert.Equal(t, failedWith(`an artifact named "shared" of kind "LlmProxy" already exists in Agent Manager`),
		resp.Artifacts[items[0].DPID])
	assert.Equal(t, failedWith(`an artifact named "shared" of kind "LlmProxy" already exists in Agent Manager`),
		resp.Artifacts[items[1].DPID])
	assert.Equal(t, failedWith(`an artifact named "imported" of kind "LlmProxy" already exists in Agent Manager`),
		resp.Artifacts[items[2].DPID])
	assert.Zero(t, fake.applied+fake.removed)
}

// A template keeps the gateway that created it: another gateway's identical copy succeeds without writes, a
// different one is refused, and its removal leaves the template alone.
func TestImportTemplateFromAnotherGateway(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	other := gwtest.Gateway(t, gdb, gw.OUID, gwmodels.GatewayRoleEgress)
	spec := map[string]any{"displayName": "Acme LLM"}
	first := importItem(t, kindLLMProviderTemplate, "acme-llm", spec, ImportStatusDeployed)
	svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{first})
	tpl := orgTemplate(t, gdb, gw.OUID, "acme-llm")
	before := importRecord(t, gdb, gw.OUID, tpl.UUID)
	require.NotNil(t, before)
	same := importItem(t, kindLLMProviderTemplate, "acme-llm", spec, ImportStatusDeployed)
	changed := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Other"}, ImportStatusDeployed)
	removed := importItem(t, kindLLMProviderTemplate, "acme-llm", spec, ImportStatusUndeployed)

	resp := svc.Import(context.Background(), gw.OUID, other.UUID.String(), []ImportArtifactRequest{same, changed, removed})

	assert.Equal(t, ImportArtifactResult{ID: "acme-llm", Status: ImportStatusDeployed}, resp.Artifacts[same.DPID])
	assert.Equal(t, failedWith(`template "acme-llm" was created on another gateway`), resp.Artifacts[changed.DPID])
	assert.Equal(t, ImportArtifactResult{ID: "acme-llm", Status: ImportStatusUndeployed}, resp.Artifacts[removed.DPID])
	after := orgTemplate(t, gdb, gw.OUID, "acme-llm")
	assert.Equal(t, "Acme LLM", after.Name)
	assert.True(t, tpl.UpdatedAt.Equal(after.UpdatedAt), "the template is not written")
	assert.Equal(t, before, importRecord(t, gdb, gw.OUID, tpl.UUID), "the record still names the first gateway")
}

// An artifact keeps the gateway that created it: another gateway's deploy is refused, and its removal leaves the
// first gateway's deployment alone.
func TestImportArtifactFromAnotherGateway(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	other := gwtest.Gateway(t, gdb, gw.OUID, gwmodels.GatewayRoleEgress)
	fake := selfDeployingImporter(t, gwmodels.KindLLMProvider)
	svc.importers[kindLLMProvider] = fake
	spec := map[string]any{"context": "/gem"}
	svc.Import(context.Background(), gw.OUID, gw.UUID.String(),
		[]ImportArtifactRequest{importItem(t, kindLLMProvider, "gem", spec, ImportStatusDeployed)})
	art := artifactByHandle(t, gdb, gw.OUID, "gem")
	before := importRecord(t, gdb, gw.OUID, art.UUID)
	require.NotNil(t, before)
	rowBefore := statusRow(t, gdb, gw, art.UUID)
	deployed := importItem(t, kindLLMProvider, "gem", spec, ImportStatusDeployed)
	removed := importItem(t, kindLLMProvider, "gem", spec, ImportStatusUndeployed)

	resp := svc.Import(context.Background(), gw.OUID, other.UUID.String(), []ImportArtifactRequest{deployed, removed})

	assert.Equal(t, failedWith(`an artifact named "gem" was created on another gateway`), resp.Artifacts[deployed.DPID])
	assert.Equal(t, ImportArtifactResult{Status: ImportStatusUndeployed}, resp.Artifacts[removed.DPID])
	assert.Equal(t, 1, fake.applied)
	assert.Zero(t, fake.removed)
	assert.Equal(t, before, importRecord(t, gdb, gw.OUID, art.UUID), "the record still names the first gateway")
	assert.Equal(t, rowBefore, statusRow(t, gdb, gw, art.UUID), "the first gateway's status row is untouched")
}

// A record whose gateway was deleted passes to the next gateway of the organization that pushes the object, which
// then owns it: its push is applied and recorded on it, for a template, a provider and an MCP proxy alike.
func TestImportAdoptsADeletedGatewaysImports(t *testing.T) {
	f := newImportFixture(t)
	ctx, ouID := context.Background(), f.gw.OUID
	template := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme LLM"}, ImportStatusDeployed)
	provider := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/gemini-on-gw"), ImportStatusDeployed)
	mcp := mcpItem(t, mcpSpec(), ImportStatusDeployed)
	f.svc.Import(ctx, ouID, f.gw.UUID.String(), []ImportArtifactRequest{template, provider, mcp})
	tpl := orgTemplate(t, f.gdb, ouID, "acme-llm")
	p := importedProvider(t, f.gdb, ouID, "gemini-on-gw")
	mcpProxy := importedMCP(t, f.gdb, ouID)
	replacement := gwtest.Gateway(t, f.gdb, ouID, gwmodels.GatewayRoleEgress)
	require.NoError(t, NewPlatformGatewayService(gwrepo.NewGatewayRepo(f.gdb)).DeleteGateway(f.gw.UUID.String(), ouID))

	template = importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme LLM v2"}, ImportStatusDeployed)
	provider = importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/moved"), ImportStatusDeployed)
	mcp = mcpItem(t, mcpSpec(), ImportStatusDeployed)
	resp := f.svc.Import(ctx, ouID, replacement.UUID.String(), []ImportArtifactRequest{template, provider, mcp})

	require.Equal(t, 3, resp.Success, "response: %+v", resp)
	assert.Equal(t, "Acme LLM v2", orgTemplate(t, f.gdb, ouID, "acme-llm").Name)
	assert.Equal(t, "/moved", providerContext(importedProvider(t, f.gdb, ouID, "gemini-on-gw")))
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, f.gdb, replacement, p.UUID).Status)
	moved := importedMCP(t, f.gdb, ouID)
	assert.Equal(t, mcpProxy.UUID, moved.UUID)
	assert.Equal(t, gatewayEnv(t, f.gdb, replacement), mcpBinding(t, moved).EnvironmentUUID, "it follows its new gateway")
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, f.gdb, replacement, mcpBinding(t, moved).ArtifactUUID).Status)
	for _, id := range []uuid.UUID{tpl.UUID, p.UUID, mcpProxy.UUID} {
		assert.Equal(t, replacement.UUID, importRecord(t, f.gdb, ouID, id).GatewayID)
	}
	assert.Equal(t, int64(3), orgRows(t, f.gdb, "mod_ai_gateway_gateway_imports", ouID))
	assert.Empty(t, f.hub.published)
}

// A deleted gateway's removed object passes to the gateway that pushes its removal too.
func TestImportAdoptsADeletedGatewaysRemoval(t *testing.T) {
	f := newImportFixture(t)
	ouID := f.gw.OUID
	deployed := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/gemini-on-gw"), ImportStatusDeployed)
	require.Empty(t, importOne(t, f.svc, f.gw, deployed).Error)
	p := importedProvider(t, f.gdb, ouID, "gemini-on-gw")
	replacement := gwtest.Gateway(t, f.gdb, ouID, gwmodels.GatewayRoleEgress)
	require.NoError(t, NewPlatformGatewayService(gwrepo.NewGatewayRepo(f.gdb)).DeleteGateway(f.gw.UUID.String(), ouID))

	res := importOne(t, f.svc, replacement, removedItem(deployed))

	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusUndeployed}, res)
	assert.Equal(t, replacement.UUID, importRecord(t, f.gdb, ouID, p.UUID).GatewayID)
}

// providerSpec is the spec of a gateway's own provider on the gemini template.
func providerSpec(context string) map[string]any {
	return map[string]any{
		"displayName": "Gemini on GW", "version": "v1.0", "context": context, "template": "gemini",
		"upstream": map[string]any{
			"url":  "https://generativelanguage.googleapis.com",
			"auth": map[string]any{"type": "api-key", "header": "x-goog-api-key", "value": "sk-secret"},
		},
	}
}

func importedProvider(t *testing.T, gdb *gorm.DB, ouID, handle string) *gwmodels.LLMProvider {
	t.Helper()
	p, err := gwrepo.NewLLMProviderRepo(gdb, nil).GetByHandle(handle, ouID)
	require.NoError(t, err)
	return p
}

func providerContext(p *gwmodels.LLMProvider) string {
	if p.Configuration.Context == nil {
		return ""
	}
	return *p.Configuration.Context
}

func importOne(t *testing.T, svc *ArtifactImportService, gw *gwmodels.Gateway, item ImportArtifactRequest) ImportArtifactResult {
	t.Helper()
	return svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item}).Artifacts[item.DPID]
}

func TestImportProviderCreatesRows(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	item := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/gemini-on-gw"), ImportStatusDeployed)

	res := importOne(t, svc, gw, item)

	p := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusDeployed}, res)
	assert.Equal(t, "gemini", p.TemplateHandle)
	assert.Equal(t, "/gemini-on-gw", providerContext(p))
	assert.Equal(t, "Gemini on GW", p.Configuration.Name)
	assert.Equal(t, "gateway", p.CreatedBy)
	row := statusRow(t, gdb, gw, p.UUID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
	rec := importRecord(t, gdb, gw.OUID, p.UUID)
	require.NotNil(t, rec)
	assert.Equal(t, gwmodels.ImportTargetArtifact, rec.TargetKind)
	assert.Equal(t, p.UUID, *rec.DeployedArtifactID)
	assert.Equal(t, gw.UUID, rec.GatewayID)
}

func TestImportProviderSealsKey(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	item := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusDeployed)
	ctx, logs := importCtx()

	resp := svc.Import(ctx, gw.OUID, gw.UUID.String(), []ImportArtifactRequest{item})

	p := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	auth := p.Configuration.Upstream.Main.Auth
	require.NotNil(t, auth)
	path := "llm-providers/" + p.UUID.String() + "/upstream-auth"
	require.NotNil(t, auth.SecretRef)
	assert.Equal(t, path, *auth.SecretRef)
	assert.Nil(t, auth.Value)
	stored, err := secrets.Get(ctx, gw.OUID, path)
	require.NoError(t, err)
	assert.Equal(t, "sk-secret", stored)

	var deployment gwmodels.Deployment
	require.NoError(t, gdb.Where("artifact_id = ?", p.UUID).Take(&deployment).Error)
	assert.NotContains(t, string(deployment.Content), "sk-secret")
	assert.Contains(t, string(deployment.Content), path)
	body, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "sk-secret")
	rec, err := json.Marshal(importRecord(t, gdb, gw.OUID, p.UUID))
	require.NoError(t, err)
	assert.NotContains(t, string(rec), "sk-secret")
	assert.NotContains(t, logs.String(), "sk-secret")

	// A failed item's error carries no credential either.
	bad := providerSpec("/g")
	bad["template"] = "nope"
	failed := importOne(t, svc, gw, importItem(t, kindLLMProvider, "bad", bad, ImportStatusDeployed))
	assert.NotContains(t, failed.Error, "sk-secret")
}

func TestImportProviderNewerUpdates(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	first := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/old"), ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, first).Error)
	second := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/new"), ImportStatusDeployed)
	second.DeployedAt = at(first.DeployedAt.Add(time.Minute))

	res := importOne(t, svc, gw, second)

	p := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusDeployed}, res)
	assert.Equal(t, "/new", providerContext(p))
	assert.EqualValues(t, 1, orgRows(t, gdb, "mod_ai_gateway_artifacts", gw.OUID))
	assert.Equal(t, "llm-providers/"+p.UUID.String()+"/upstream-auth", *p.Configuration.Upstream.Main.Auth.SecretRef)
}

func TestImportProviderOlderSkipped(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	first := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/current"), ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, first).Error)
	older := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/older"), ImportStatusDeployed)
	older.DeployedAt = at(first.DeployedAt.Add(-time.Hour))

	res := importOne(t, svc, gw, older)

	p := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusDeployed}, res)
	assert.Equal(t, "/current", providerContext(p))
}

func TestImportProviderAMPOwnedHandle(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	require.NoError(t, gwrepo.NewLLMProviderRepo(gdb, gwtest.NewSecrets()).Create(gdb, &gwmodels.LLMProvider{
		TemplateHandle: "gemini",
		Configuration: gwmodels.LLMProviderConfig{
			Name: "AMP p1", Handle: "p1", Version: "v1",
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "https://llm.example.com"}},
		},
	}, "p1", "AMP p1", "v1", gw.OUID))
	item := importItem(t, kindLLMProvider, "p1", providerSpec("/hijack"), ImportStatusDeployed)

	res := importOne(t, svc, gw, item)

	assert.Equal(t, failedWith(`an artifact named "p1" already exists in Agent Manager and was not created on this gateway`), res)
	p := importedProvider(t, gdb, gw.OUID, "p1")
	assert.Equal(t, "AMP p1", p.Configuration.Name)
	assert.Equal(t, "https://llm.example.com", p.Configuration.Upstream.Main.URL)
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

func TestImportProviderUnknownTemplate(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	spec := providerSpec("/x")
	spec["template"] = "missing"

	res := importOne(t, svc, gw, importItem(t, kindLLMProvider, "x", spec, ImportStatusDeployed))

	assert.Equal(t, failedWith(`LLM provider template "missing" does not exist in Agent Manager`), res)
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_artifacts", gw.OUID))
}

func TestImportProviderOrgTemplate(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	require.Empty(t, importOne(t, svc, gw,
		importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme"}, ImportStatusDeployed)).Error)
	spec := providerSpec("/acme")
	spec["template"] = "acme-llm"

	res := importOne(t, svc, gw, importItem(t, kindLLMProvider, "acme-on-gw", spec, ImportStatusDeployed))

	assert.Empty(t, res.Error)
	assert.Equal(t, "acme-llm", importedProvider(t, gdb, gw.OUID, "acme-on-gw").TemplateHandle)
}

// The artifacts table is unique on name and version, so a taken pair is reported, not left to a duplicate key.
func TestImportProviderNameVersionTaken(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	createArtifact(t, gdb, gw.OUID, gwmodels.KindLLMProxy, "holder")
	require.NoError(t, gdb.Model(&gwmodels.Artifact{}).Where("org_id = ? AND handle = ?", gw.OUID, "holder").
		Updates(map[string]any{"name": "Gemini on GW", "version": "v1.0"}).Error)

	res := importOne(t, svc, gw, importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusDeployed))

	assert.Equal(t, failedWith(`an artifact named "Gemini on GW" version "v1.0" already exists in Agent Manager`), res)
	assert.EqualValues(t, 1, orgRows(t, gdb, "mod_ai_gateway_artifacts", gw.OUID))
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

func TestImportProviderUndeploy(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	deployed := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, deployed).Error)
	p := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	firstDeployment := *statusRow(t, gdb, gw, p.UUID).DeploymentID
	removed := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusUndeployed)
	removed.UpdatedAt = deployed.UpdatedAt.Add(time.Minute)

	res := importOne(t, svc, gw, removed)

	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusUndeployed}, res)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, gdb, gw, p.UUID).Status)
	assert.Equal(t, p.UUID, importedProvider(t, gdb, gw.OUID, "gemini-on-gw").UUID)
	assert.NotNil(t, importRecord(t, gdb, gw.OUID, p.UUID))

	again := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusDeployed)
	again.DeployedAt = at(removed.UpdatedAt.Add(time.Minute))
	res = importOne(t, svc, gw, again)

	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusDeployed}, res)
	row := statusRow(t, gdb, gw, p.UUID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
	require.NotNil(t, row.DeploymentID)
	assert.NotEqual(t, firstDeployment, *row.DeploymentID)
}

// The gateway pushes a removed artifact again on every reconnect; that unchanged push writes nothing.
func TestImportRepeatedRemovalWritesNothing(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	deployed := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, deployed).Error)
	p := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	removed := deployed
	removed.Status, removed.DeployedAt, removed.UpdatedAt = ImportStatusUndeployed, nil, deployed.UpdatedAt.Add(time.Minute)
	require.Empty(t, importOne(t, svc, gw, removed).Error)
	before := statusRow(t, gdb, gw, p.UUID)
	time.Sleep(10 * time.Millisecond) // so a write's timestamp would differ

	res := importOne(t, svc, gw, removed)

	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusUndeployed}, res)
	assert.Equal(t, before, statusRow(t, gdb, gw, p.UUID), "the status row is not written again")
}

func TestImportProviderConcurrentPushes(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	items := []ImportArtifactRequest{
		importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusDeployed),
		importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusDeployed),
	}
	results := make([]ImportArtifactResult, len(items))
	var wg sync.WaitGroup
	for i := range items {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = importOne(t, svc, gw, items[i])
		}()
	}
	wg.Wait()

	p := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	assert.EqualValues(t, 1, orgRows(t, gdb, "mod_ai_gateway_artifacts", gw.OUID))
	for _, res := range results {
		assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusDeployed}, res)
	}
}

func TestImportedProviderNotInGatewaySync(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	require.Empty(t, importOne(t, svc, gw,
		importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusDeployed)).Error)
	internal := NewGatewayInternalAPIService(nil, nil, gwrepo.NewDeploymentRepo(gdb), gwrepo.NewArtifactRepo(gdb, gwtest.NewSecrets()),
		nil, nil, nil, gatewayKinds())

	got, err := internal.ListGatewayDeployments(context.Background(), gw.OUID, gw.UUID.String())

	require.NoError(t, err)
	assert.Empty(t, got)
}

// proxySpec is the spec of a gateway's own proxy in front of provider.
func proxySpec(provider string) map[string]any {
	return map[string]any{
		"displayName": "Proxy x1", "version": "v1.0", "context": "/x1",
		"provider": map[string]any{
			"id":   provider,
			"auth": map[string]any{"type": "api-key", "header": "x-api-key", "value": "sk-proxy-secret"},
		},
	}
}

// proxyItem is a deployed proxy x1 whose metadata names project through annotation.
func proxyItem(t *testing.T, spec map[string]any, annotations, labels map[string]any) ImportArtifactRequest {
	t.Helper()
	return withMetadata(t, importItem(t, kindLLMProxy, "x1", spec, ImportStatusDeployed), annotations, labels)
}

// withMetadata is item with the annotations and labels, when given, on its configuration's metadata.
func withMetadata(t *testing.T, item ImportArtifactRequest, annotations, labels map[string]any) ImportArtifactRequest {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(item.Configuration, &doc))
	meta := doc["metadata"].(map[string]any)
	if annotations != nil {
		meta["annotations"] = annotations
	}
	if labels != nil {
		meta["labels"] = labels
	}
	cfg, err := json.Marshal(doc)
	require.NoError(t, err)
	item.Configuration = cfg
	return item
}

func inProject(project string) map[string]any {
	return map[string]any{"gateway.api-platform.wso2.com/project-id": project}
}

func importedProxy(t *testing.T, gdb *gorm.DB, ouID, handle string) *gwmodels.LLMProxy {
	t.Helper()
	p, err := gwrepo.NewLLMProxyRepo(gdb, nil).GetByID(handle, ouID)
	require.NoError(t, err)
	return p
}

// importProviderP1 imports the gateway's provider p1.
func importProviderP1(t *testing.T, svc *ArtifactImportService, gw *gwmodels.Gateway) *gwmodels.LLMProvider {
	t.Helper()
	require.Empty(t, importOne(t, svc, gw, importItem(t, kindLLMProvider, "p1", providerSpec("/p1"), ImportStatusDeployed)).Error)
	return importedProvider(t, svc.db, gw.OUID, "p1")
}

func TestImportProxyCreates(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	projectID := dbtest.EnsureProject(t, gdb, gw.OUID, "Test")
	p1 := importProviderP1(t, svc, gw)

	res := importOne(t, svc, gw, proxyItem(t, proxySpec("p1"), inProject("Test"), nil))

	assert.Equal(t, ImportArtifactResult{ID: "x1", Status: ImportStatusDeployed}, res)
	x1 := importedProxy(t, gdb, gw.OUID, "x1")
	assert.Equal(t, projectID, x1.ProjectUUID)
	assert.Equal(t, p1.UUID, x1.ProviderUUID)
	assert.Equal(t, p1.UUID.String(), x1.Configuration.Provider)
	assert.Equal(t, "gateway", x1.CreatedBy)
	assert.Equal(t, "/x1", *x1.Configuration.Context)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, gdb, gw, x1.UUID).Status)
	rec := importRecord(t, gdb, gw.OUID, x1.UUID)
	require.NotNil(t, rec)
	assert.Equal(t, x1.UUID, *rec.DeployedArtifactID)
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_agent_model_configs", gw.OUID))
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_agent_model_config_llm", gw.OUID))
}

func TestImportProxyProjectResolution(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	byName := dbtest.EnsureProject(t, gdb, gw.OUID, "Test")
	byID := dbtest.EnsureProject(t, gdb, gw.OUID, "Other")
	importProviderP1(t, svc, gw)

	// The label is used when there is no annotation, and a UUID is looked up by id.
	require.Empty(t, importOne(t, svc, gw, proxyItem(t, proxySpec("p1"), nil, map[string]any{"project-id": "Test"})).Error)
	assert.Equal(t, byName, importedProxy(t, gdb, gw.OUID, "x1").ProjectUUID)

	spec := proxySpec("p1")
	spec["displayName"] = "Proxy x2"
	second := proxyItem(t, spec, inProject(byID.String()), map[string]any{"project-id": "Test"})
	second.Configuration = bytes.Replace(second.Configuration, []byte(`"name":"x1"`), []byte(`"name":"x2"`), 1)
	require.Empty(t, importOne(t, svc, gw, second).Error)
	assert.Equal(t, byID, importedProxy(t, gdb, gw.OUID, "x2").ProjectUUID, "the annotation wins over the label")
}

func TestImportProxyMissingProjectFailsAlone(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	dbtest.EnsureProject(t, gdb, gw.OUID, "Test")
	tpl := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme"}, ImportStatusDeployed)
	prov := importItem(t, kindLLMProvider, "p1", providerSpec("/p1"), ImportStatusDeployed)
	proxy := proxyItem(t, proxySpec("p1"), inProject("nope"), nil)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{proxy, prov, tpl})

	assert.Equal(t, 2, resp.Success)
	assert.Equal(t, 1, resp.Failed)
	assert.Empty(t, resp.Artifacts[tpl.DPID].Error)
	assert.Empty(t, resp.Artifacts[prov.DPID].Error)
	assert.Equal(t, failedWith(`project "nope" does not exist in Agent Manager`), resp.Artifacts[proxy.DPID])
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_llm_proxies", gw.OUID))
}

func TestImportProxyMissingProvider(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	dbtest.EnsureProject(t, gdb, gw.OUID, "Test")

	res := importOne(t, svc, gw, proxyItem(t, proxySpec("ghost"), inProject("Test"), nil))

	assert.Equal(t, failedWith(`LLM provider "ghost" does not exist in Agent Manager`), res)
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_artifacts", gw.OUID))
}

func TestImportProxyProviderInSameBatch(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	dbtest.EnsureProject(t, gdb, gw.OUID, "Test")
	proxy := proxyItem(t, proxySpec("p1"), inProject("Test"), nil)
	prov := importItem(t, kindLLMProvider, "p1", providerSpec("/p1"), ImportStatusDeployed)

	resp := svc.Import(context.Background(), gw.OUID, gw.UUID.String(), []ImportArtifactRequest{proxy, prov})

	assert.Equal(t, 2, resp.Success)
	assert.Zero(t, resp.Failed)
	assert.Equal(t, ImportArtifactResult{ID: "x1", Status: ImportStatusDeployed}, resp.Artifacts[proxy.DPID])
	assert.NotNil(t, importedProxy(t, gdb, gw.OUID, "x1"))
}

func TestImportProxyNameVersionTaken(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	dbtest.EnsureProject(t, gdb, gw.OUID, "Test")
	importProviderP1(t, svc, gw)
	createArtifact(t, gdb, gw.OUID, gwmodels.KindLLMProxy, "holder")
	require.NoError(t, gdb.Model(&gwmodels.Artifact{}).Where("org_id = ? AND handle = ?", gw.OUID, "holder").
		Updates(map[string]any{"name": "Proxy x1", "version": "v1.0"}).Error)

	res := importOne(t, svc, gw, proxyItem(t, proxySpec("p1"), inProject("Test"), nil))

	assert.Equal(t, failedWith(`an artifact named "Proxy x1" version "v1.0" already exists in Agent Manager`), res)
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_llm_proxies", gw.OUID))
}

func TestImportProxySealsKey(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	dbtest.EnsureProject(t, gdb, gw.OUID, "Test")
	importProviderP1(t, svc, gw)
	ctx, logs := importCtx()

	resp := svc.Import(ctx, gw.OUID, gw.UUID.String(), []ImportArtifactRequest{proxyItem(t, proxySpec("p1"), inProject("Test"), nil)})

	x1 := importedProxy(t, gdb, gw.OUID, "x1")
	auth := x1.Configuration.UpstreamAuth
	require.NotNil(t, auth)
	path := "llm-proxies/" + x1.UUID.String() + "/upstream-auth"
	require.NotNil(t, auth.SecretRef)
	assert.Equal(t, path, *auth.SecretRef)
	assert.Nil(t, auth.Value)
	stored, err := secrets.Get(ctx, gw.OUID, path)
	require.NoError(t, err)
	assert.Equal(t, "sk-proxy-secret", stored)

	var deployment gwmodels.Deployment
	require.NoError(t, gdb.Where("artifact_id = ?", x1.UUID).Take(&deployment).Error)
	assert.NotContains(t, string(deployment.Content), "sk-proxy-secret")
	assert.Contains(t, string(deployment.Content), path)
	body, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "sk-proxy-secret")
	rec, err := json.Marshal(importRecord(t, gdb, gw.OUID, x1.UUID))
	require.NoError(t, err)
	assert.NotContains(t, string(rec), "sk-proxy-secret")
	assert.NotContains(t, logs.String(), "sk-proxy-secret")

	// A later item's failure, here a taken name and version, carries no credential either.
	clash := proxySpec("p1")
	clash["displayName"] = "Proxy x1"
	other := proxyItem(t, clash, inProject("Test"), nil)
	other.Configuration = bytes.Replace(other.Configuration, []byte(`"name":"x1"`), []byte(`"name":"x2"`), 1)
	failed := importOne(t, svc, gw, other)
	assert.Equal(t, importStatusFailed, failed.Status)
	assert.NotContains(t, failed.Error, "sk-proxy-secret")
}

// mcpSpec is the spec of a gateway's own MCP proxy for GitHub's tools, with its upstream credential.
func mcpSpec() map[string]any {
	return map[string]any{
		"displayName": "GitHub Tools", "version": "v1.0", "context": "/github", "specVersions": []any{"2025-06-18"},
		"upstream": map[string]any{
			"url":  "https://api.githubcopilot.com/mcp",
			"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "Bearer ghp-secret"},
		},
		"resilience": map[string]any{"timeout": "30s"},
		"policies":   []any{map[string]any{"name": "log-message", "version": "v1"}},
	}
}

// mcpItem is the gateway's MCP proxy github-tools, which the gateway files under project Test.
func mcpItem(t *testing.T, spec map[string]any, status string) ImportArtifactRequest {
	t.Helper()
	return withMetadata(t, importItem(t, kindMCPProxy, "github-tools", spec, status), inProject("Test"), nil)
}

func importedMCP(t *testing.T, gdb *gorm.DB, ouID string) *gwmodels.MCPProxy {
	t.Helper()
	p, err := gwrepo.NewMCPProxyRepo(gdb, nil, nil).GetByHandle(context.Background(), "github-tools", ouID)
	require.NoError(t, err)
	return p
}

// mcpBinding is the imported proxy's one endpoint-environment binding.
func mcpBinding(t *testing.T, p *gwmodels.MCPProxy) gwmodels.MCPProxyEndpointEnvironment {
	t.Helper()
	require.Len(t, p.Endpoints, 1)
	require.Len(t, p.Endpoints[0].Environments, 1)
	return p.Endpoints[0].Environments[0]
}

func gatewayEnv(t *testing.T, gdb *gorm.DB, gw *gwmodels.Gateway) uuid.UUID {
	t.Helper()
	mappings, err := gwrepo.NewGatewayRepo(gdb).GetEnvironmentMappingsByGatewayID(gw.UUID.String())
	require.NoError(t, err)
	require.Len(t, mappings, 1)
	return mappings[0].EnvironmentUUID
}

func artifactGone(t *testing.T, gdb *gorm.DB, ouID string, id uuid.UUID) {
	t.Helper()
	_, err := gwrepo.NewArtifactRepo(gdb, nil).GetByUUID(id.String(), ouID)
	assert.ErrorIs(t, err, gwerr.ErrArtifactNotFound)
}

func TestImportMCPCreatesOrgProxy(t *testing.T) {
	svc, gdb, gw, _, mcp := newImportServiceWithMCP(t)
	dbtest.EnsureProject(t, gdb, gw.OUID, "Test")

	res := importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed))

	listed, err := mcp.List(context.Background(), gw.OUID, nil, 0, 0)
	require.NoError(t, err)
	require.Len(t, listed.List, 1)
	assert.Equal(t, "github-tools", *listed.List[0].ID)
	p := importedMCP(t, gdb, gw.OUID)
	assert.Nil(t, p.ProjectUUID)
	assert.Equal(t, "gateway", p.CreatedBy)
	assert.Equal(t, "GitHub Tools", p.Configuration.Name)
	assert.Equal(t, "v1.0", p.Configuration.Version)
	assert.Equal(t, "2025-06-18", p.Configuration.SpecVersion)
	binding := mcpBinding(t, p)
	endpoint := p.Endpoints[0]
	assert.Equal(t, "default", endpoint.Handle)
	assert.Equal(t, "https://api.githubcopilot.com/mcp", endpoint.Configuration.Upstream.URL)
	assert.Equal(t, []gwmodels.MCPPolicy{{Name: "log-message", Version: "v1"}}, endpoint.Configuration.Policies)
	assert.Equal(t, "30s", *endpoint.Configuration.Resilience.Timeout)
	assert.Equal(t, []string{"2025-06-18"}, endpoint.Configuration.SpecVersions)
	require.NotNil(t, endpoint.Configuration.Security)
	assert.False(t, *endpoint.Configuration.Security.Enabled, "the gateway's own policies secure it")
	assert.Equal(t, gatewayEnv(t, gdb, gw), binding.EnvironmentUUID)
	assert.EqualValues(t, 1, orgRows(t, gdb, "mod_ai_gateway_mcp_proxy_endpoint_environments", gw.OUID))
	mapping, err := gwrepo.NewArtifactRepo(gdb, nil).GetByUUID(binding.ArtifactUUID.String(), gw.OUID)
	require.NoError(t, err)
	assert.Equal(t, gwmodels.KindMCPMapping, mapping.Kind)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, gdb, gw, mapping.UUID).Status)
	assert.Equal(t, ImportArtifactResult{ID: mapping.UUID.String(), Status: ImportStatusDeployed}, res)
	rec := importRecord(t, gdb, gw.OUID, p.UUID)
	require.NotNil(t, rec)
	assert.Equal(t, gwmodels.ImportTargetArtifact, rec.TargetKind)
	assert.Equal(t, &mapping.UUID, rec.DeployedArtifactID)
	assert.Equal(t, gw.UUID, rec.GatewayID)
}

// The gateway files its MCP proxy under a project, but the import is an organization proxy, so the context the
// gateway serves it at is stored as pushed.
func TestImportMCPKeepsGatewayContext(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	dbtest.EnsureProject(t, gdb, gw.OUID, "Test")

	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)

	p := importedMCP(t, gdb, gw.OUID)
	assert.Nil(t, p.ProjectUUID)
	require.NotNil(t, p.Configuration.Context)
	assert.Equal(t, "/github", *p.Configuration.Context)
	var deployment gwmodels.Deployment
	require.NoError(t, gdb.Where("artifact_id = ?", mcpBinding(t, p).ArtifactUUID).Take(&deployment).Error)
	assert.Contains(t, string(deployment.Content), `"context":"/github"`)
}

// A removal deletes the proxy's mapping artifact and its binding; the proxy, its endpoint and its record stay. The
// gateway is answered with the proxy's id, which its existence check finds, so it keeps its own MCP proxy.
func TestImportMCPRemoveKeepsProxy(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	p := importedMCP(t, gdb, gw.OUID)
	mapping := mcpBinding(t, p).ArtifactUUID

	res := importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusUndeployed))

	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusUndeployed}, res)
	internal := NewGatewayInternalAPIService(nil, nil, gwrepo.NewDeploymentRepo(gdb), gwrepo.NewArtifactRepo(gdb, gwtest.NewSecrets()),
		nil, nil, nil, gatewayKinds())
	exists, err := internal.CheckArtifactsExist(context.Background(), gw.OUID, []string{res.ID})
	require.NoError(t, err)
	assert.Equal(t, []gwmodels.ArtifactExistence{{ArtifactID: res.ID, Exists: true}}, exists)
	again := importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusUndeployed))
	assert.Equal(t, ImportArtifactResult{ID: p.UUID.String(), Status: ImportStatusUndeployed}, again,
		"a later push is answered with the same id while the deployment stays removed")
	artifactGone(t, gdb, gw.OUID, mapping)
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_artifact_gateway_status", gw.OUID), "the status row went with it")
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_artifact_deployments", gw.OUID))
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_mcp_proxy_endpoint_environments", gw.OUID))
	kept := importedMCP(t, gdb, gw.OUID)
	assert.Equal(t, p.UUID, kept.UUID)
	require.Len(t, kept.Endpoints, 1)
	assert.Equal(t, p.Endpoints[0].UUID, kept.Endpoints[0].UUID)
	assert.Empty(t, kept.Endpoints[0].Environments)
	rec := importRecord(t, gdb, gw.OUID, p.UUID)
	require.NotNil(t, rec)
	assert.Nil(t, rec.DeployedArtifactID)
}

// A deploy after a removal binds the same proxy again, under a new mapping artifact.
func TestImportMCPRedeployAfterRemove(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	p := importedMCP(t, gdb, gw.OUID)
	removed := mcpBinding(t, p).ArtifactUUID
	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusUndeployed)).Error)

	res := importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed))

	again := importedMCP(t, gdb, gw.OUID)
	assert.Equal(t, p.UUID, again.UUID)
	mapping := mcpBinding(t, again).ArtifactUUID
	assert.NotEqual(t, removed, mapping)
	assert.Equal(t, ImportArtifactResult{ID: mapping.String(), Status: ImportStatusDeployed}, res)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, gdb, gw, mapping).Status)
	rec := importRecord(t, gdb, gw.OUID, p.UUID)
	require.NotNil(t, rec)
	assert.Equal(t, &mapping, rec.DeployedArtifactID)
	assert.EqualValues(t, 2, orgRows(t, gdb, "mod_ai_gateway_artifacts", gw.OUID), "the proxy and its one mapping")
}

// A newer push updates the proxy in place: the same proxy and mapping artifact, and the new credential in the vault.
func TestImportMCPNewerUpdatesInPlace(t *testing.T) {
	svc, gdb, gw, secrets, _ := newImportServiceWithMCP(t)
	first := mcpItem(t, mcpSpec(), ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, first).Error)
	p := importedMCP(t, gdb, gw.OUID)
	mapping := mcpBinding(t, p).ArtifactUUID
	spec := mcpSpec()
	spec["upstream"] = map[string]any{
		"url":  "https://mcp.example.com/github",
		"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "Bearer ghp-rotated"},
	}
	second := mcpItem(t, spec, ImportStatusDeployed)
	second.DeployedAt = at(first.DeployedAt.Add(time.Minute))

	res := importOne(t, svc, gw, second)

	assert.Equal(t, ImportArtifactResult{ID: mapping.String(), Status: ImportStatusDeployed}, res)
	updated := importedMCP(t, gdb, gw.OUID)
	assert.Equal(t, p.UUID, updated.UUID)
	assert.Equal(t, mapping, mcpBinding(t, updated).ArtifactUUID, "the mapping artifact keeps its id")
	assert.Equal(t, "https://mcp.example.com/github", updated.Endpoints[0].Configuration.Upstream.URL)
	stored, err := secrets.Get(context.Background(), gw.OUID, gwsecret.MCPEndpoint(p.UUID, "default"))
	require.NoError(t, err)
	assert.Equal(t, "Bearer ghp-rotated", stored)
	assert.EqualValues(t, 2, orgRows(t, gdb, "mod_ai_gateway_artifacts", gw.OUID))
	assert.Equal(t, configHash(t, svc, gw.OUID, second), importRecord(t, gdb, gw.OUID, p.UUID).ConfigHash)
	assert.True(t, gwmodels.NewPerformedAt(*second.DeployedAt).Equal(statusRow(t, gdb, gw, mapping).PerformedAt))
}

// The push is the gateway's whole configuration, so a credential it no longer carries is dropped, not kept.
func TestImportMCPDropsACredentialThePushLeavesOut(t *testing.T) {
	svc, gdb, gw, secrets, _ := newImportServiceWithMCP(t)
	first := mcpItem(t, mcpSpec(), ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, first).Error)
	spec := mcpSpec()
	spec["upstream"] = map[string]any{"url": "https://api.githubcopilot.com/mcp", "auth": map[string]any{"type": "none"}}
	second := mcpItem(t, spec, ImportStatusDeployed)
	second.DeployedAt = at(first.DeployedAt.Add(time.Minute))

	require.Empty(t, importOne(t, svc, gw, second).Error)

	p := importedMCP(t, gdb, gw.OUID)
	assert.Nil(t, p.Endpoints[0].Configuration.Upstream.Auth)
	_, err := secrets.Get(context.Background(), gw.OUID, gwsecret.MCPEndpoint(p.UUID, "default"))
	assert.ErrorIs(t, err, modkit.ErrNotFound, "the stored credential is deleted")
}

// A push after the organization's environment changed binds the proxy to the new one; the old environment's binding
// goes, so no deployed row outlives the record that keeps AMP away from it.
func TestImportMCPFollowsTheOrganizationsEnvironment(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	first := mcpItem(t, mcpSpec(), ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, first).Error)
	old := mcpBinding(t, importedMCP(t, gdb, gw.OUID)).ArtifactUUID
	require.NoError(t, gdb.Model(&models.Environment{}).Where("org_id = ? AND name = ?", gw.OUID, models.DefaultEnvironmentName).
		Update("name", "retired").Error)
	env := uuid.New()
	dbtest.EnvironmentNamed(t, gdb, gw.OUID, env, models.DefaultEnvironmentName)
	spec := mcpSpec()
	spec["context"] = "/github-v2"
	second := mcpItem(t, spec, ImportStatusDeployed)
	second.DeployedAt = at(first.DeployedAt.Add(time.Minute))

	res := importOne(t, svc, gw, second)

	binding := mcpBinding(t, importedMCP(t, gdb, gw.OUID))
	assert.Equal(t, env, binding.EnvironmentUUID)
	assert.Equal(t, ImportArtifactResult{ID: binding.ArtifactUUID.String(), Status: ImportStatusDeployed}, res)
	artifactGone(t, gdb, gw.OUID, old)
	assert.EqualValues(t, 1, orgRows(t, gdb, "mod_ai_gateway_artifact_gateway_status", gw.OUID))
}

// MCP proxies are bound to the organization's environment, where every gateway is placed, whatever environments
// the pushing gateway is mapped to.
func TestImportMCPBindsTheOrganizationsEnvironment(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	ouID := gw.OUID
	other := gwtest.GatewayIn(t, gdb, ouID, gwmodels.GatewayRoleEgress, uuid.New())

	require.Empty(t, importOne(t, svc, other, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)

	assert.Equal(t, dbtest.Environment(t, gdb, ouID), mcpBinding(t, importedMCP(t, gdb, ouID)).EnvironmentUUID)
}

func TestImportMCPNameVersionTaken(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	createArtifact(t, gdb, gw.OUID, gwmodels.KindLLMProxy, "holder")
	require.NoError(t, gdb.Model(&gwmodels.Artifact{}).Where("org_id = ? AND handle = ?", gw.OUID, "holder").
		Updates(map[string]any{"name": "GitHub Tools", "version": "v1.0"}).Error)

	res := importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed))

	assert.Equal(t, failedWith(`an artifact named "GitHub Tools" version "v1.0" already exists in Agent Manager`), res)
	assert.EqualValues(t, 1, orgRows(t, gdb, "mod_ai_gateway_artifacts", gw.OUID))
	assert.Zero(t, orgRows(t, gdb, "mod_ai_gateway_gateway_imports", gw.OUID))
}

func TestImportMCPSealsKey(t *testing.T) {
	svc, gdb, gw, secrets, _ := newImportServiceWithMCP(t)
	ctx, logs := importCtx()

	resp := svc.Import(ctx, gw.OUID, gw.UUID.String(), []ImportArtifactRequest{mcpItem(t, mcpSpec(), ImportStatusDeployed)})

	p := importedMCP(t, gdb, gw.OUID)
	auth := p.Endpoints[0].Configuration.Upstream.Auth
	require.NotNil(t, auth)
	path := gwsecret.MCPEndpoint(p.UUID, "default")
	require.NotNil(t, auth.SecretRef)
	assert.Equal(t, path, *auth.SecretRef)
	assert.Nil(t, auth.Value)
	assert.Equal(t, "Authorization", *auth.Header)
	stored, err := secrets.Get(ctx, gw.OUID, path)
	require.NoError(t, err)
	assert.Equal(t, "Bearer ghp-secret", stored)

	for _, table := range []string{"mod_ai_gateway_mcp_proxies", "mod_ai_gateway_mcp_proxy_endpoints"} {
		var configs []string
		require.NoError(t, gdb.Table(table).Where("org_id = ?", gw.OUID).Pluck("configuration", &configs).Error)
		require.NotEmpty(t, configs)
		for _, cfg := range configs {
			assert.NotContains(t, cfg, "ghp-secret", table)
		}
	}
	var deployment gwmodels.Deployment
	require.NoError(t, gdb.Where("artifact_id = ?", mcpBinding(t, p).ArtifactUUID).Take(&deployment).Error)
	assert.NotContains(t, string(deployment.Content), "ghp-secret")
	assert.Contains(t, string(deployment.Content), path)
	body, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "ghp-secret")
	rec, err := json.Marshal(importRecord(t, gdb, gw.OUID, p.UUID))
	require.NoError(t, err)
	assert.NotContains(t, string(rec), "ghp-secret")
	assert.NotContains(t, logs.String(), "ghp-secret")

	// A failed item's error carries no credential either.
	bad := mcpSpec()
	delete(bad, "version")
	failed := importOne(t, svc, gw, mcpItem(t, bad, ImportStatusDeployed))
	assert.Equal(t, importStatusFailed, failed.Status)
	assert.NotContains(t, failed.Error, "ghp-secret")
}

// A scope change re-renders a proxy's placed artifacts, but an imported proxy's mapping is the gateway's: the
// redeploy is refused before rendering, nothing is queued, and its status row keeps the gateway's deployment.
func TestImportedMCPNotQueuedByRedeploy(t *testing.T) {
	svc, gdb, gw, _, mcp := newImportServiceWithMCP(t)
	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	p := importedMCP(t, gdb, gw.OUID)
	mapping := mcpBinding(t, p).ArtifactUUID
	before := statusRow(t, gdb, gw, mapping)

	require.ErrorIs(t, mcp.RedeployMCPProxy(context.Background(), p, gw.OUID), gwerr.ErrManagedByGateway)

	assert.Equal(t, before, statusRow(t, gdb, gw, mapping), "the status row is untouched")
	queued, err := gwrepo.NewDeploymentRepo(gdb).QueueRender(context.Background(), nil, gw.OUID, mapping, nil,
		"the proxy's scopes changed", gwrepo.QueueScopePlaced)
	require.NoError(t, err)
	assert.Zero(t, queued)
}

func TestImportHashKeyCreatedOnce(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	ctx := context.Background()
	_, err := secrets.Get(ctx, gw.OUID, gwsecret.ImportHashKey())
	require.ErrorIs(t, err, modkit.ErrNotFound)

	first := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme"}, ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, first).Error)
	key, err := secrets.Get(ctx, gw.OUID, gwsecret.ImportHashKey())
	require.NoError(t, err)
	raw, err := base64.StdEncoding.DecodeString(key)
	require.NoError(t, err)
	assert.Len(t, raw, 32)

	second := importItem(t, kindLLMProviderTemplate, "other-llm", map[string]any{"displayName": "Other"}, ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, second).Error)
	again, err := secrets.Get(ctx, gw.OUID, gwsecret.ImportHashKey())
	require.NoError(t, err)
	assert.True(t, key == again, "the vault's key changed on the second import")

	otherGW := gwtest.Gateway(t, gdb, dbtest.Org(t, gdb), gwmodels.GatewayRoleEgress)
	third := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme"}, ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, otherGW, third).Error)
	otherKey, err := secrets.Get(ctx, otherGW.OUID, gwsecret.ImportHashKey())
	require.NoError(t, err)
	assert.True(t, key != otherKey, "two organizations share a key")
}

func TestImportRecordHashIsKeyed(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	item := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, item).Error)

	p := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	rec := importRecord(t, gdb, gw.OUID, p.UUID)
	var v any
	require.NoError(t, json.Unmarshal(item.Configuration, &v))
	canonical, err := json.Marshal(v)
	require.NoError(t, err)
	plain := sha256.Sum256(canonical)
	assert.True(t, hex.EncodeToString(plain[:]) != rec.ConfigHash, "the record holds an unkeyed hash")

	stored, err := secrets.Get(context.Background(), gw.OUID, gwsecret.ImportHashKey())
	require.NoError(t, err)
	key, err := base64.StdEncoding.DecodeString(stored)
	require.NoError(t, err)
	want, err := ConfigHash(key, item.Configuration)
	require.NoError(t, err)
	assert.Equal(t, want, rec.ConfigHash)
}

func TestImportProviderKeyRotationReapplies(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	first := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/g"), ImportStatusDeployed)
	require.Empty(t, importOne(t, svc, gw, first).Error)
	p := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	deployments := func() int64 {
		var n int64
		require.NoError(t, gdb.Model(&gwmodels.Deployment{}).Where("artifact_id = ?", p.UUID).Count(&n).Error)
		return n
	}
	require.EqualValues(t, 1, deployments())

	spec := providerSpec("/g")
	spec["upstream"].(map[string]any)["auth"].(map[string]any)["value"] = "sk-rotated"
	second := importItem(t, kindLLMProvider, "gemini-on-gw", spec, ImportStatusDeployed)
	second.DeployedAt = at(first.DeployedAt.Add(time.Minute))
	require.Empty(t, importOne(t, svc, gw, second).Error)

	stored, err := secrets.Get(context.Background(), gw.OUID, gwsecret.LLMProvider(p.UUID))
	require.NoError(t, err)
	assert.True(t, stored == "sk-rotated", "the vault does not hold the rotated credential")
	assert.EqualValues(t, 2, deployments())
	assert.Equal(t, configHash(t, svc, gw.OUID, second), importRecord(t, gdb, gw.OUID, p.UUID).ConfigHash)

	// The same push again writes nothing.
	third := second
	third.DPID = uuid.NewString()
	third.DeployedAt = at(second.DeployedAt.Add(time.Minute))
	require.Empty(t, importOne(t, svc, gw, third).Error)
	assert.EqualValues(t, 2, deployments())
}

// A store failure part-way through an MCP proxy's import fails that item and rolls it back: a first import leaves
// nothing behind, and a failed update leaves the imported proxy as it was. The next push applies.
func TestImportMCPStoreFailureRollsTheItemBack(t *testing.T) {
	f := newImportFixture(t)
	ouID := f.gw.OUID
	endpoints := f.mcp.endpointRepo
	storeDown := errors.New("endpoint store is down")
	f.mcp.endpointRepo = &gwrepomocks.MCPProxyEndpointRepositoryMock{
		CreateEndpointFunc: func(context.Context, *gorm.DB, *gwmodels.MCPProxyEndpoint) error { return storeDown },
	}
	first := mcpItem(t, mcpSpec(), ImportStatusDeployed)

	assert.Equal(t, failedWith(importFailedMessage), importOne(t, f.svc, f.gw, first))
	assert.Zero(t, orgRows(t, f.gdb, "mod_ai_gateway_artifacts", ouID), "the proxy is rolled back")
	assert.Zero(t, orgRows(t, f.gdb, "mod_ai_gateway_gateway_imports", ouID))

	f.mcp.endpointRepo = endpoints
	require.Empty(t, importOne(t, f.svc, f.gw, first).Error)
	p := importedMCP(t, f.gdb, ouID)
	f.mcp.endpointRepo = &gwrepomocks.MCPProxyEndpointRepositoryMock{
		DeleteEndpointFunc: func(context.Context, *gorm.DB, uuid.UUID) error { return storeDown },
	}
	spec := mcpSpec()
	spec["context"] = "/moved"
	second := mcpItem(t, spec, ImportStatusDeployed)
	second.DeployedAt = at(first.DeployedAt.Add(time.Minute))

	assert.Equal(t, failedWith(importFailedMessage), importOne(t, f.svc, f.gw, second))
	kept := importedMCP(t, f.gdb, ouID)
	require.NotNil(t, kept.Configuration.Context)
	assert.Equal(t, "/github", *kept.Configuration.Context, "the failed update is rolled back")
	assert.Equal(t, mcpBinding(t, p), mcpBinding(t, kept))
	assert.Equal(t, configHash(t, f.svc, ouID, first), importRecord(t, f.gdb, ouID, p.UUID).ConfigHash)
}
