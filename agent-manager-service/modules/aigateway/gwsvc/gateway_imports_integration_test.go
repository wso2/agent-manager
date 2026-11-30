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
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/resources"
)

// refusedByTestGateway is the refusal for an artifact the test gateway created.
const refusedByTestGateway = " (gateway Test gateway)"

// guardedLLM is the LLM services over the test database, refusing runtime changes to what a gateway created. hub
// records every event they send.
type guardedLLM struct {
	providers    *LLMProviderService
	deployments  *LLMProviderDeploymentService
	proxies      *LLMProxyService
	proxyDeploys *LLMProxyDeploymentService
	hub          *recordingEventHub
}

func newGuardedLLM(gdb *gorm.DB, secrets *gwtest.Secrets) guardedLLM {
	gateways := gwrepo.NewGatewayRepo(gdb)
	deployments := gwrepo.NewDeploymentRepo(gdb)
	imports := NewGatewayImports(gdb, gwrepo.NewGatewayImportRepo(gdb), gateways, deployments)
	hub := &recordingEventHub{}
	proxyKind := NewLLMProxyKind(gdb, gateways, deployments)
	core := reconcile.NewCore(gdb, deployments, hub, reconcile.Kinds{NewLLMProviderKind(gdb), proxyKind},
		reconcile.Config{}, discardLogger())
	providerRepo := gwrepo.NewLLMProviderRepo(gdb, secrets)
	proxyRepo := gwrepo.NewLLMProxyRepo(gdb, secrets)
	templateRepo := gwrepo.NewLLMProviderTemplateRepo(gdb)
	templates := NewLLMTemplateStore()
	templates.Load(resources.BuiltInLLMProviderTemplates)
	return guardedLLM{
		providers: NewLLMProviderService(gdb, providerRepo, templateRepo, templates, proxyRepo, gwrepo.NewArtifactRepo(gdb, secrets),
			gateways, deployments, nil, nil, imports),
		deployments:  NewLLMProviderDeploymentService(NewTxRunner(gdb), deployments, providerRepo, templateRepo, gateways, nil, core, imports),
		proxies:      NewLLMProxyService(proxyRepo, providerRepo, imports),
		proxyDeploys: NewLLMProxyDeploymentService(NewTxRunner(gdb), deployments, proxyRepo, providerRepo, gateways, nil, core, proxyKind, imports),
		hub:          hub,
	}
}

// importGemini imports the gateway's provider gemini-on-gw and returns it as stored.
func importGemini(t *testing.T, svc *ArtifactImportService, gw *gwmodels.Gateway) *gwmodels.LLMProvider {
	t.Helper()
	require.Empty(t, importOne(t, svc, gw, importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/gemini-on-gw"),
		ImportStatusDeployed)).Error)
	return importedProvider(t, svc.db, gw.OUID, "gemini-on-gw")
}

// importX1 imports the gateway's provider p1 and its proxy x1 in project Test, and returns the proxy as stored.
func importX1(t *testing.T, svc *ArtifactImportService, gw *gwmodels.Gateway) *gwmodels.LLMProxy {
	t.Helper()
	dbtest.EnsureProject(t, svc.db, gw.OUID, "Test")
	importProviderP1(t, svc, gw)
	require.Empty(t, importOne(t, svc, gw, proxyItem(t, proxySpec("p1"), inProject("Test"), nil)).Error)
	return importedProxy(t, svc.db, gw.OUID, "x1")
}

// ampProvider is a provider AMP created, with no import record.
func ampProvider(t *testing.T, gdb *gorm.DB, secrets *gwtest.Secrets, ouID, handle string) *gwmodels.LLMProvider {
	t.Helper()
	ctx := "/" + handle
	require.NoError(t, gwrepo.NewLLMProviderRepo(gdb, secrets).Create(gdb, &gwmodels.LLMProvider{
		TemplateHandle: "gemini",
		Configuration: gwmodels.LLMProviderConfig{
			Name: "AMP " + handle, Handle: handle, Version: "v1.0", Template: "gemini", Context: &ctx,
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "https://llm.example.com"}},
		},
	}, handle, "AMP "+handle, "v1.0", ouID))
	return importedProvider(t, gdb, ouID, handle)
}

func strRef(s string) *string { return &s }

func TestImportedProviderRefusesRuntimeUpdate(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	llm := newGuardedLLM(gdb, secrets)
	p := importGemini(t, svc, gw)
	update := *p
	update.Configuration.Context = strRef("/moved")

	_, err := llm.providers.Update(context.Background(), p.UUID.String(), gw.OUID, &update)

	require.ErrorIs(t, err, gwerr.ErrManagedByGateway)
	assert.Equal(t, gwerr.ErrManagedByGateway.Error()+refusedByTestGateway, err.Error())
	assert.Equal(t, "/gemini-on-gw", providerContext(importedProvider(t, gdb, gw.OUID, "gemini-on-gw")), "nothing is saved")
}

func TestImportedProviderRefusesOpenAPIChange(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	llm := newGuardedLLM(gdb, secrets)
	p := importGemini(t, svc, gw)
	update := *p
	update.OpenAPISpec = "openapi: 3.0.0"

	_, err := llm.providers.Update(context.Background(), p.UUID.String(), gw.OUID, &update)

	require.ErrorIs(t, err, gwerr.ErrManagedByGateway)
	assert.Equal(t, p.OpenAPISpec, importedProvider(t, gdb, gw.OUID, "gemini-on-gw").OpenAPISpec, "nothing is saved")
}

func TestImportedProviderAllowsDescription(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	llm := newGuardedLLM(gdb, secrets)
	p := importGemini(t, svc, gw)
	before := statusRow(t, gdb, gw, p.UUID)
	update := *p
	update.Description = "Gemini, served by the gateway"

	updated, err := llm.providers.Update(context.Background(), p.UUID.String(), gw.OUID, &update)

	require.NoError(t, err)
	assert.Equal(t, "Gemini, served by the gateway", updated.Description)
	assert.Equal(t, p.Configuration, importedProvider(t, gdb, gw.OUID, "gemini-on-gw").Configuration)
	after := statusRow(t, gdb, gw, p.UUID)
	assert.Nil(t, after.NextAttemptAt, "nothing is queued for the gateway")
	assert.Equal(t, before, after)
	assert.Empty(t, llm.hub.published)

	// Naming the gateway it is placed on keeps that placement: the update is saved and nothing is synced.
	update.Description = "kept on its gateway"
	got, err := llm.providers.UpdateAndSync(context.Background(), p.UUID.String(), gw.OUID, &update,
		[]string{gw.UUID.String()}, llm.deployments)
	require.NoError(t, err)
	assert.Equal(t, "kept on its gateway", got.Provider.Description)
	assert.Empty(t, got.Deployments)
	assert.Empty(t, got.Undeployments)
	assert.Equal(t, before, statusRow(t, gdb, gw, p.UUID))
	assert.Empty(t, llm.hub.published)
}

// A changed push updates the gateway's runtime and keeps what AMP owns: the description, models and catalog flag a
// user saved.
func TestImportedProviderKeepsAMPFieldsOnRepush(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	llm := newGuardedLLM(gdb, secrets)
	ctx := context.Background()
	p := importGemini(t, svc, gw)
	update := *p
	update.Description = "Gemini, served by the gateway"
	update.ModelProviders = []gwmodels.LLMModelProvider{{ID: "google", Models: []gwmodels.LLMModel{{ID: "gemini-2.5-pro"}}}}
	_, err := llm.providers.Update(ctx, p.UUID.String(), gw.OUID, &update)
	require.NoError(t, err)
	_, err = llm.providers.UpdateCatalogStatus(p.UUID.String(), gw.OUID, false)
	require.NoError(t, err)
	saved := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	changed := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/new"), ImportStatusDeployed)
	changed.DeployedAt = at(time.Now().UTC().Add(time.Hour))

	require.Empty(t, importOne(t, svc, gw, changed).Error)

	got := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	assert.Equal(t, "/new", providerContext(got), "the gateway's change is applied")
	assert.Equal(t, "Gemini, served by the gateway", got.Description)
	assert.Equal(t, saved.OpenAPISpec, got.OpenAPISpec)
	assert.Equal(t, saved.ModelList, got.ModelList)
	assert.NotEmpty(t, got.ModelList)
	assert.False(t, artifactByHandle(t, gdb, gw.OUID, "gemini-on-gw").InCatalog, "the catalog flag stays")
}

// A changed push updates the gateway's proxy and keeps the description and OpenAPI spec a user saved.
func TestImportedProxyKeepsAMPFieldsOnRepush(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	llm := newGuardedLLM(gdb, secrets)
	x1 := importX1(t, svc, gw)
	update := *x1
	update.Description, update.OpenAPISpec = "a proxy the gateway runs", "openapi: 3.0.0"
	_, err := llm.proxies.Update("x1", gw.OUID, &update)
	require.NoError(t, err)
	inCatalog := artifactByHandle(t, gdb, gw.OUID, "x1").InCatalog
	spec := proxySpec("p1")
	spec["context"] = "/x1-new"
	changed := proxyItem(t, spec, inProject("Test"), nil)
	changed.DeployedAt = at(time.Now().UTC().Add(time.Hour))

	require.Empty(t, importOne(t, svc, gw, changed).Error)

	got := importedProxy(t, gdb, gw.OUID, "x1")
	assert.Equal(t, "/x1-new", *got.Configuration.Context, "the gateway's change is applied")
	assert.Equal(t, "a proxy the gateway runs", got.Description)
	assert.Equal(t, "openapi: 3.0.0", got.OpenAPISpec)
	assert.Equal(t, inCatalog, artifactByHandle(t, gdb, gw.OUID, "x1").InCatalog)
}

func TestImportedProviderRefusesDeployAndDelete(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	llm := newGuardedLLM(gdb, secrets)
	p := importGemini(t, svc, gw)
	before := statusRow(t, gdb, gw, p.UUID)
	id, deploymentID, gatewayID := p.UUID.String(), before.DeploymentID.String(), gw.UUID.String()
	ctx := context.Background()

	_, err := llm.deployments.DeployLLMProvider(id, &gwmodels.DeployAPIRequest{GatewayID: gatewayID}, gw.OUID)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "deploy")
	_, err = llm.deployments.RestoreLLMProviderDeployment(id, deploymentID, gatewayID, gw.OUID)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "restore")
	update := *p
	update.Description = "only the description"
	other := gwtest.Gateway(t, gdb, gw.OUID, gwmodels.GatewayRoleEgress).UUID.String()
	for _, gateways := range [][]string{{other}, {gatewayID, other}, {}} {
		_, err = llm.providers.UpdateAndSync(ctx, id, gw.OUID, &update, gateways, llm.deployments)
		require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "update and sync to %v", gateways)
	}
	require.ErrorIs(t, llm.providers.Delete(ctx, id, gw.OUID, llm.deployments), gwerr.ErrManagedByGateway, "delete")

	stored := importedProvider(t, gdb, gw.OUID, "gemini-on-gw")
	assert.Equal(t, p.Status, stored.Status, "the provider is not left marked for deletion")
	assert.Empty(t, stored.Description, "the refused sync saved nothing")
	assert.Equal(t, before, statusRow(t, gdb, gw, p.UUID))
	assert.Empty(t, llm.hub.published)
}

func TestImportedProxyAndMCPRefuseUpdate(t *testing.T) {
	svc, gdb, gw, secrets, mcp := newImportServiceWithMCP(t)
	llm := newGuardedLLM(gdb, secrets)
	ctx := context.Background()

	x1 := importX1(t, svc, gw)
	update := *x1
	update.Configuration.Context = strRef("/x1-moved")
	_, err := llm.proxies.Update("x1", gw.OUID, &update)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "proxy")
	assert.Equal(t, gwerr.ErrManagedByGateway.Error()+refusedByTestGateway, err.Error())
	assert.Equal(t, "/x1", *importedProxy(t, gdb, gw.OUID, "x1").Configuration.Context)

	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	mapping := mcpBinding(t, importedMCP(t, gdb, gw.OUID)).ArtifactUUID
	rowBefore := statusRow(t, gdb, gw, mapping)
	req, err := mcp.Get(ctx, gw.OUID, "github-tools")
	require.NoError(t, err)
	req.Context = strRef("/github-v2")
	_, err = mcp.Update(ctx, gw.OUID, "github-tools", req)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "MCP proxy")
	assert.Equal(t, "/github", *importedMCP(t, gdb, gw.OUID).Configuration.Context)
	assert.Equal(t, rowBefore, statusRow(t, gdb, gw, mapping))
	// Offered plans reach the gateway with its subscriptions, so they are the gateway's too.
	req.Context, req.SubscriptionPlans = strRef("/github"), &[]string{"gold"}
	_, err = mcp.Update(ctx, gw.OUID, "github-tools", req)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "MCP proxy plans")
	assert.Empty(t, importedMCP(t, gdb, gw.OUID).Configuration.SubscriptionPlans)

	// The record outlives a removed deployment, and the gateway still owns the proxy.
	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusUndeployed)).Error)
	require.Nil(t, importRecord(t, gdb, gw.OUID, importedMCP(t, gdb, gw.OUID).UUID).DeployedArtifactID)
	req, err = mcp.Get(ctx, gw.OUID, "github-tools")
	require.NoError(t, err)
	req.Context = strRef("/github-v3")
	_, err = mcp.Update(ctx, gw.OUID, "github-tools", req)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "MCP proxy with its deployment removed")
	assert.Equal(t, "/github", *importedMCP(t, gdb, gw.OUID).Configuration.Context)
	// Its description stays AMP's to edit, though the endpoint is bound to no environment.
	req.Context, req.Description = strRef("/github"), strRef("parked on the gateway")
	_, err = mcp.Update(ctx, gw.OUID, "github-tools", req)
	require.NoError(t, err)
	assert.Equal(t, "parked on the gateway", importedMCP(t, gdb, gw.OUID).Description)
}

func TestImportedProxyAndMCPAllowDescription(t *testing.T) {
	svc, gdb, gw, secrets, mcp := newImportServiceWithMCP(t)
	llm := newGuardedLLM(gdb, secrets)
	ctx := context.Background()

	x1 := importX1(t, svc, gw)
	update := *x1
	update.Description = "a proxy the gateway runs"
	updated, err := llm.proxies.Update("x1", gw.OUID, &update)
	require.NoError(t, err)
	assert.Equal(t, "a proxy the gateway runs", updated.Description)
	assert.Equal(t, x1.Configuration, importedProxy(t, gdb, gw.OUID, "x1").Configuration)

	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	p := importedMCP(t, gdb, gw.OUID)
	mapping := mcpBinding(t, p).ArtifactUUID
	rowBefore := statusRow(t, gdb, gw, mapping)
	req, err := mcp.Get(ctx, gw.OUID, "github-tools")
	require.NoError(t, err)
	req.Description = strRef("GitHub's tools, through the gateway")
	got, err := mcp.Update(ctx, gw.OUID, "github-tools", req)
	require.NoError(t, err)
	assert.Equal(t, "GitHub's tools, through the gateway", *got.Description)

	after := importedMCP(t, gdb, gw.OUID)
	assert.Equal(t, "GitHub's tools, through the gateway", after.Description)
	assert.Equal(t, p.Configuration, after.Configuration)
	require.Len(t, after.Endpoints, 1)
	assert.Equal(t, p.Endpoints[0].UUID, after.Endpoints[0].UUID, "the endpoint is not written again")
	assert.Equal(t, mapping, mcpBinding(t, after).ArtifactUUID)
	assert.Equal(t, rowBefore, statusRow(t, gdb, gw, mapping), "nothing is rendered or queued")
	assert.Empty(t, llm.hub.published)
}

func TestImportedProxyAndMCPRefuseDeployAndDelete(t *testing.T) {
	svc, gdb, gw, secrets, mcp := newImportServiceWithMCP(t)
	llm := newGuardedLLM(gdb, secrets)
	ctx := context.Background()
	x1 := importX1(t, svc, gw)
	before := statusRow(t, gdb, gw, x1.UUID)
	deploymentID, gatewayID := before.DeploymentID.String(), gw.UUID.String()

	_, err := llm.proxyDeploys.DeployLLMProxy("x1", &gwmodels.DeployAPIRequest{GatewayID: gatewayID}, gw.OUID)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "deploy")
	_, err = llm.proxyDeploys.UndeployLLMProxyDeployment(ctx, "x1", deploymentID, gatewayID, gw.OUID)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "undeploy")
	_, err = llm.proxyDeploys.RestoreLLMProxyDeployment("x1", deploymentID, gatewayID, gw.OUID)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "restore")
	require.ErrorIs(t, llm.proxies.Delete(ctx, "x1", gw.OUID, llm.proxyDeploys), gwerr.ErrManagedByGateway, "delete")
	require.ErrorIs(t, llm.proxies.DeleteInProject(ctx, "x1", gw.OUID, x1.ProjectUUID.String(), llm.proxyDeploys),
		gwerr.ErrManagedByGateway, "delete in project")
	assert.Equal(t, x1.UUID, importedProxy(t, gdb, gw.OUID, "x1").UUID)
	assert.Equal(t, before, statusRow(t, gdb, gw, x1.UUID))
	assert.Empty(t, llm.hub.published)

	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	p := importedMCP(t, gdb, gw.OUID)
	require.ErrorIs(t, mcp.Delete(ctx, gw.OUID, "github-tools"), gwerr.ErrManagedByGateway, "MCP delete")
	assert.Equal(t, p.UUID, importedMCP(t, gdb, gw.OUID).UUID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, gdb, gw, mcpBinding(t, p).ArtifactUUID).Status)
}

// An imported template refuses changes; its delete forgets it (TestForgetImportedTemplate).
func TestImportedTemplateRefusesChanges(t *testing.T) {
	svc, gdb, gw := newImportService(t)
	require.Empty(t, importOne(t, svc, gw, importItem(t, kindLLMProviderTemplate, "acme-llm",
		map[string]any{"displayName": "Acme LLM"}, ImportStatusDeployed)).Error)

	_, err := svc.templates.Update(gw.OUID, "acme-llm", &gwmodels.LLMProviderTemplate{Name: "Renamed"})
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "update")
	assert.Equal(t, gwerr.ErrManagedByGateway.Error()+refusedByTestGateway, err.Error())

	assert.Equal(t, "Acme LLM", orgTemplate(t, gdb, gw.OUID, "acme-llm").Name)
}

// What AMP created has no import record, so its own writes go ahead as they always have.
func TestAMPArtifactsUnaffected(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	llm := newGuardedLLM(gdb, secrets)
	ctx := context.Background()
	p := ampProvider(t, gdb, secrets, gw.OUID, "amp-gemini")

	_, err := llm.deployments.DeployLLMProvider(p.UUID.String(), &gwmodels.DeployAPIRequest{GatewayID: gw.UUID.String()}, gw.OUID)
	require.NoError(t, err)
	update := *p
	update.Configuration.Context = strRef("/amp-moved")
	_, err = llm.providers.Update(ctx, p.UUID.String(), gw.OUID, &update)
	require.NoError(t, err)
	assert.Equal(t, "/amp-moved", providerContext(importedProvider(t, gdb, gw.OUID, "amp-gemini")))
	deployed := len(llm.hub.published)
	update.Description = "synced as before"
	synced, err := llm.providers.UpdateAndSync(ctx, p.UUID.String(), gw.OUID, &update, []string{gw.UUID.String()}, llm.deployments)
	require.NoError(t, err)
	require.Len(t, synced.Deployments, 1, "a sync to the gateway it is placed on redeploys it")
	assert.True(t, synced.Deployments[0].Success)
	assert.Greater(t, len(llm.hub.published), deployed)
	require.NoError(t, llm.providers.Delete(ctx, p.UUID.String(), gw.OUID, llm.deployments))
	artifactGone(t, gdb, gw.OUID, p.UUID)
	assert.NotEmpty(t, llm.hub.published, "the deploy and the delete reach the gateway")

	_, err = svc.templates.Create(gw.OUID, "me", &gwmodels.LLMProviderTemplate{Handle: "house", Name: "House"})
	require.NoError(t, err)
	_, err = svc.templates.Update(gw.OUID, "house", &gwmodels.LLMProviderTemplate{Name: "House v2"})
	require.NoError(t, err)
	assert.Equal(t, "House v2", orgTemplate(t, gdb, gw.OUID, "house").Name)
	require.NoError(t, svc.templates.Delete(gw.OUID, "house"))
}

func TestGatewayImportsOrigins(t *testing.T) {
	svc, gdb, gw, secrets := newImportServiceWithSecrets(t)
	imported := importGemini(t, svc, gw)
	require.Empty(t, importOne(t, svc, gw, importItem(t, kindLLMProviderTemplate, "acme-llm",
		map[string]any{"displayName": "Acme LLM"}, ImportStatusDeployed)).Error)
	tpl := orgTemplate(t, gdb, gw.OUID, "acme-llm")
	amp := ampProvider(t, gdb, secrets, gw.OUID, "amp-gemini")
	imports := newGatewayImports(gdb)

	got, err := imports.Origins(context.Background(), gw.OUID, []uuid.UUID{imported.UUID, amp.UUID, tpl.UUID})

	require.NoError(t, err)
	fromGateway := gwmodels.ImportOrigin{
		Origin: gwmodels.OriginGateway, SourceGatewayID: gw.UUID.String(), SourceGatewayName: "Test gateway",
	}
	assert.Equal(t, map[uuid.UUID]gwmodels.ImportOrigin{
		imported.UUID: fromGateway,
		amp.UUID:      {Origin: gwmodels.OriginControlPlane},
		tpl.UUID:      fromGateway,
	}, got)
}

// A record whose gateway is gone still refuses, naming the gateway by its id, and reports no gateway name.
func TestGatewayImportsMissingGateway(t *testing.T) {
	_, gdb, gw, secrets := newImportServiceWithSecrets(t)
	p := ampProvider(t, gdb, secrets, gw.OUID, "orphaned")
	gone := uuid.New()
	require.NoError(t, gwrepo.NewGatewayImportRepo(gdb).Save(context.Background(), &gwmodels.GatewayImport{
		OrgID: gw.OUID, TargetKind: gwmodels.ImportTargetArtifact, TargetID: p.UUID, DeployedArtifactID: &p.UUID,
		GatewayID: gone, ConfigHash: "h",
	}))
	imports := newGatewayImports(gdb)

	err := imports.RefuseIfImported(context.Background(), gw.OUID, p.UUID)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway)
	assert.Equal(t, gwerr.ErrManagedByGateway.Error()+" (gateway "+gone.String()+")", err.Error())

	got, err := imports.Origins(context.Background(), gw.OUID, []uuid.UUID{p.UUID})
	require.NoError(t, err)
	assert.Equal(t, gwmodels.ImportOrigin{Origin: gwmodels.OriginGateway, SourceGatewayID: gone.String()}, got[p.UUID])
}

// A scope change re-renders the proxy, so on an imported proxy it is refused before the scope is written.
func TestImportedMCPRefusesScopeChanges(t *testing.T) {
	svc, gdb, gw, _, mcp := newImportServiceWithMCP(t)
	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	p := importedMCP(t, gdb, gw.OUID)
	scopeRepo := gwrepo.NewMCPProxyScopeRepository(gdb)
	require.NoError(t, scopeRepo.Create(context.Background(), &gwmodels.MCPProxyScope{
		MCPProxyUUID: p.UUID, Action: "read", Description: "Read", Tools: []string{},
	}))
	imports := newGatewayImports(gdb)
	scopes := NewMCPProxyScopeService(scopeRepo, gwrepo.NewMCPProxyRepo(gdb, nil, nil), nil, nil, mcp, discardLogger(), imports)
	ctx := context.Background()

	_, err := scopes.Create(ctx, gw.OUID, "github-tools", gwmodels.MCPProxyScopeInput{Action: "write", Tools: []string{}})
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "create")
	_, err = scopes.Update(ctx, gw.OUID, "github-tools", "read", gwmodels.MCPProxyScopeUpdateInput{Description: strRef("Changed")})
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "update")
	require.ErrorIs(t, scopes.Delete(ctx, gw.OUID, "github-tools", "read"), gwerr.ErrManagedByGateway, "delete")

	stored, err := scopeRepo.ListByProxy(ctx, p.UUID)
	require.NoError(t, err)
	require.Len(t, stored, 1, "no scope is created or deleted")
	assert.Equal(t, "Read", stored[0].Description, "the scope is not changed")
}

// Removing an environment tears down each proxy's binding there, but an imported proxy's binding is the gateway's.
func TestEnvironmentRemovalSkipsImportedMCP(t *testing.T) {
	svc, gdb, gw, _, mcp := newImportServiceWithMCP(t)
	require.Empty(t, importOne(t, svc, gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	p := importedMCP(t, gdb, gw.OUID)
	mapping := mcpBinding(t, p).ArtifactUUID
	before := statusRow(t, gdb, gw, mapping)

	require.NoError(t, mcp.RemoveEnvironmentFromEndpoints(context.Background(), p, gatewayEnv(t, gdb, gw), gw.OUID))

	assert.Equal(t, mapping, mcpBinding(t, importedMCP(t, gdb, gw.OUID)).ArtifactUUID)
	assert.Equal(t, before, statusRow(t, gdb, gw, mapping))
}
