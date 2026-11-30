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
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// removedItem is item as the gateway pushes it after removing the artifact.
func removedItem(item ImportArtifactRequest) ImportArtifactRequest {
	item.Status, item.DeployedAt, item.UpdatedAt = ImportStatusUndeployed, nil, item.UpdatedAt.Add(time.Minute)
	return item
}

// redeployedItem is item as the gateway pushes it when it deploys the artifact again.
func redeployedItem(item ImportArtifactRequest) ImportArtifactRequest {
	item.Status, item.DeployedAt = ImportStatusDeployed, at(time.Now().UTC().Add(time.Hour))
	return item
}

func secretGone(t *testing.T, secrets *gwtest.Secrets, ouID, path string) {
	t.Helper()
	_, err := secrets.Get(context.Background(), ouID, path)
	assert.ErrorIs(t, err, modkit.ErrNotFound, "secret %s", path)
}

// A provider the gateway removed is forgotten: its rows, secret and record go, and no gateway hears of it. The
// gateway's next push imports it again.
func TestForgetImportedProvider(t *testing.T) {
	f := newImportFixture(t)
	llm := newGuardedLLM(f.gdb, f.secrets)
	ouID := f.gw.OUID
	deployed := importItem(t, kindLLMProvider, "gemini-on-gw", providerSpec("/gemini-on-gw"), ImportStatusDeployed)
	require.Empty(t, importOne(t, f.svc, f.gw, deployed).Error)
	p := importedProvider(t, f.gdb, ouID, "gemini-on-gw")
	require.Empty(t, importOne(t, f.svc, f.gw, removedItem(deployed)).Error)

	require.NoError(t, llm.providers.Delete(context.Background(), p.UUID.String(), ouID, llm.deployments))

	artifactGone(t, f.gdb, ouID, p.UUID)
	assert.Nil(t, importRecord(t, f.gdb, ouID, p.UUID))
	secretGone(t, f.secrets, ouID, gwsecret.LLMProvider(p.UUID))
	assert.Zero(t, orgRows(t, f.gdb, "mod_ai_gateway_artifact_gateway_status", ouID))
	assert.Zero(t, orgRows(t, f.gdb, "mod_ai_gateway_artifact_deployments", ouID))
	assert.Empty(t, llm.hub.published, "no gateway hears of it")
	assert.Empty(t, f.hub.published)

	require.Empty(t, importOne(t, f.svc, f.gw, redeployedItem(deployed)).Error)
	back := importedProvider(t, f.gdb, ouID, "gemini-on-gw")
	assert.NotEqual(t, p.UUID, back.UUID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, f.gdb, f.gw, back.UUID).Status)
	assert.NotNil(t, importRecord(t, f.gdb, ouID, back.UUID))
}

// A proxy the gateway removed is forgotten, and the gateway's next push imports it again.
func TestForgetImportedProxy(t *testing.T) {
	f := newImportFixture(t)
	llm := newGuardedLLM(f.gdb, f.secrets)
	ouID := f.gw.OUID
	x1 := importX1(t, f.svc, f.gw)
	deployed := proxyItem(t, proxySpec("p1"), inProject("Test"), nil)
	require.Empty(t, importOne(t, f.svc, f.gw, removedItem(deployed)).Error)

	require.NoError(t, llm.proxies.DeleteInProject(context.Background(), "x1", ouID, x1.ProjectUUID.String(), llm.proxyDeploys))

	artifactGone(t, f.gdb, ouID, x1.UUID)
	assert.Nil(t, importRecord(t, f.gdb, ouID, x1.UUID))
	secretGone(t, f.secrets, ouID, gwsecret.LLMProxy(x1.UUID))
	assert.Empty(t, llm.hub.published, "no gateway hears of it")
	assert.Empty(t, f.hub.published)

	require.Empty(t, importOne(t, f.svc, f.gw, redeployedItem(deployed)).Error)
	back := importedProxy(t, f.gdb, ouID, "x1")
	assert.NotEqual(t, x1.UUID, back.UUID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, f.gdb, f.gw, back.UUID).Status)
}

// An MCP proxy the gateway removed is forgotten with its endpoint and credential, and comes back on the next push.
func TestForgetImportedMCP(t *testing.T) {
	f := newImportFixture(t)
	ouID := f.gw.OUID
	deployed := mcpItem(t, mcpSpec(), ImportStatusDeployed)
	require.Empty(t, importOne(t, f.svc, f.gw, deployed).Error)
	p := importedMCP(t, f.gdb, ouID)
	require.Empty(t, importOne(t, f.svc, f.gw, removedItem(deployed)).Error)

	require.NoError(t, f.mcp.Delete(context.Background(), ouID, "github-tools"))

	artifactGone(t, f.gdb, ouID, p.UUID)
	assert.Nil(t, importRecord(t, f.gdb, ouID, p.UUID))
	secretGone(t, f.secrets, ouID, gwsecret.MCPEndpoint(p.UUID, mcpImportEndpointHandle))
	assert.Zero(t, orgRows(t, f.gdb, "mod_ai_gateway_artifacts", ouID))
	assert.Empty(t, f.hub.published, "no gateway hears of it")

	require.Empty(t, importOne(t, f.svc, f.gw, redeployedItem(deployed)).Error)
	back := importedMCP(t, f.gdb, ouID)
	assert.NotEqual(t, p.UUID, back.UUID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, f.gdb, f.gw, mcpBinding(t, back).ArtifactUUID).Status)
}

// A template is forgotten once no provider uses it, and comes back on the gateway's next push.
func TestForgetImportedTemplate(t *testing.T) {
	f := newImportFixture(t)
	llm := newGuardedLLM(f.gdb, f.secrets)
	ouID := f.gw.OUID
	template := importItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme LLM"}, ImportStatusDeployed)
	require.Empty(t, importOne(t, f.svc, f.gw, template).Error)
	spec := providerSpec("/acme")
	spec["template"] = "acme-llm"
	provider := importItem(t, kindLLMProvider, "acme-on-gw", spec, ImportStatusDeployed)
	require.Empty(t, importOne(t, f.svc, f.gw, provider).Error)
	tpl := orgTemplate(t, f.gdb, ouID, "acme-llm")

	require.ErrorIs(t, f.svc.templates.Delete(ouID, "acme-llm"), gwerr.ErrLLMProviderTemplateInUse)
	assert.NotNil(t, importRecord(t, f.gdb, ouID, tpl.UUID), "a template in use stays")

	require.Empty(t, importOne(t, f.svc, f.gw, removedItem(provider)).Error)
	require.NoError(t, llm.providers.Delete(context.Background(), "acme-on-gw", ouID, llm.deployments))
	require.NoError(t, f.svc.templates.Delete(ouID, "acme-llm"))

	assert.Zero(t, orgRows(t, f.gdb, "mod_ai_gateway_llm_provider_templates", ouID))
	assert.Nil(t, importRecord(t, f.gdb, ouID, tpl.UUID))
	assert.Empty(t, llm.hub.published)
	assert.Empty(t, f.hub.published)

	require.Empty(t, importOne(t, f.svc, f.gw, template).Error)
	assert.NotEqual(t, tpl.UUID, orgTemplate(t, f.gdb, ouID, "acme-llm").UUID)
}

// What the gateway still runs is refused, whichever import it is, and nothing is removed.
func TestForgetRefusesWhatTheGatewayRuns(t *testing.T) {
	f := newImportFixture(t)
	llm := newGuardedLLM(f.gdb, f.secrets)
	ctx, ouID := context.Background(), f.gw.OUID
	x1 := importX1(t, f.svc, f.gw)
	p := importedProvider(t, f.gdb, ouID, "p1")
	require.Empty(t, importOne(t, f.svc, f.gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	mcpProxy := importedMCP(t, f.gdb, ouID)
	artifacts := orgRows(t, f.gdb, "mod_ai_gateway_artifacts", ouID)

	for name, err := range map[string]error{
		"provider": llm.providers.Delete(ctx, p.UUID.String(), ouID, llm.deployments),
		"proxy":    llm.proxies.DeleteInProject(ctx, "x1", ouID, x1.ProjectUUID.String(), llm.proxyDeploys),
		"MCP":      f.mcp.Delete(ctx, ouID, "github-tools"),
	} {
		require.ErrorIs(t, err, gwerr.ErrManagedByGateway, name)
		assert.Equal(t, gwerr.ErrManagedByGateway.Error()+refusedByTestGateway, err.Error(), name)
	}

	assert.Equal(t, artifacts, orgRows(t, f.gdb, "mod_ai_gateway_artifacts", ouID))
	for _, id := range []uuid.UUID{p.UUID, x1.UUID, mcpProxy.UUID} {
		assert.NotNil(t, importRecord(t, f.gdb, ouID, id))
	}
	assert.Empty(t, llm.hub.published)
	assert.Empty(t, f.hub.published)
}

// A gateway whose deployments are all its own imports can be deleted: nothing is sent, their status rows go with
// the gateway, and the imports can then be forgotten.
func TestDeletingAGatewayWithImports(t *testing.T) {
	f := newImportFixture(t)
	llm := newGuardedLLM(f.gdb, f.secrets)
	ctx, ouID := context.Background(), f.gw.OUID
	x1 := importX1(t, f.svc, f.gw)
	require.Empty(t, importOne(t, f.svc, f.gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)

	require.NoError(t, NewPlatformGatewayService(gwrepo.NewGatewayRepo(f.gdb)).DeleteGateway(f.gw.UUID.String(), ouID))

	assert.Zero(t, orgRows(t, f.gdb, "mod_ai_gateway_artifact_gateway_status", ouID))
	assert.Empty(t, llm.hub.published, "no gateway hears of it")
	assert.Empty(t, f.hub.published)

	require.NoError(t, llm.proxies.DeleteInProject(ctx, "x1", ouID, x1.ProjectUUID.String(), llm.proxyDeploys))
	require.NoError(t, llm.providers.Delete(ctx, "p1", ouID, llm.deployments))
	require.NoError(t, f.mcp.Delete(ctx, ouID, "github-tools"))
	assert.Zero(t, orgRows(t, f.gdb, "mod_ai_gateway_artifacts", ouID))
	assert.Zero(t, orgRows(t, f.gdb, "mod_ai_gateway_gateway_imports", ouID))
	assert.Empty(t, llm.hub.published)
	assert.Empty(t, f.hub.published)
}

// An imported MCP binding is its gateway's own, so it doesn't keep the gateway in its environment.
func TestUnmappingAGatewayWithAnImportedMCP(t *testing.T) {
	f := newImportFixture(t)
	require.Empty(t, importOne(t, f.svc, f.gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	mapping := mcpBinding(t, importedMCP(t, f.gdb, f.gw.OUID)).ArtifactUUID
	before := statusRow(t, f.gdb, f.gw, mapping)
	svc := NewPlatformGatewayService(gwrepo.NewGatewayRepo(f.gdb)).WithEnvironmentGuard(f.core)

	require.NoError(t, svc.RemoveGatewayFromEnvironment(context.Background(), f.gw.UUID.String(),
		gatewayEnv(t, f.gdb, f.gw).String()))

	assert.Equal(t, before, statusRow(t, f.gdb, f.gw, mapping), "the gateway keeps running it")
	assert.Empty(t, f.hub.published)
}

// The placement pass never places an imported binding, even once its gateway is gone and another gateway serves
// the environment.
func TestPlacementSkipsAnImportedMCP(t *testing.T) {
	f := newImportFixture(t)
	ctx, ouID := context.Background(), f.gw.OUID
	require.Empty(t, importOne(t, f.svc, f.gw, mcpItem(t, mcpSpec(), ImportStatusDeployed)).Error)
	mapping := mcpBinding(t, importedMCP(t, f.gdb, ouID)).ArtifactUUID
	env := gatewayEnv(t, f.gdb, f.gw)
	gwtest.GatewayIn(t, f.gdb, ouID, gwmodels.GatewayRoleEgress, env)
	require.NoError(t, NewPlatformGatewayService(gwrepo.NewGatewayRepo(f.gdb)).DeleteGateway(f.gw.UUID.String(), ouID))

	records, err := f.mcpKind.UnplacedRecords(ctx, ouID, &env, "", 100)

	require.NoError(t, err)
	for _, record := range records {
		assert.NotEqual(t, mapping, record.ArtifactUUID, "the imported binding is not placed")
	}
}

// An MCP proxy an agent uses is refused as its gateway's while the gateway runs it, and as in use once it doesn't.
func TestForgetKeepsAnMCPAnAgentUses(t *testing.T) {
	f := newImportFixture(t)
	ctx, ouID := context.Background(), f.gw.OUID
	deployed := mcpItem(t, mcpSpec(), ImportStatusDeployed)
	require.Empty(t, importOne(t, f.svc, f.gw, deployed).Error)
	p := importedMCP(t, f.gdb, ouID)
	now := time.Now().UTC()
	cfg := gwmodels.AgentConfiguration{
		UUID: uuid.Must(uuid.NewV7()), Name: "tools", OUID: ouID, Type: gwmodels.AgentConfigTypeMCP,
		AgentUUID: dbtest.EnsureAgent(t, f.gdb, ouID, "Test", "agent"), CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, f.gdb.Omit(clause.Associations).Create(&cfg).Error)
	require.NoError(t, f.gdb.Create(&gwmodels.AgentMCPConfigProxy{
		ConfigUUID: cfg.UUID, MCPProxyUUID: p.UUID, CreatedAt: now, UpdatedAt: now,
	}).Error)

	err := f.mcp.Delete(ctx, ouID, "github-tools")
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway, "the gateway runs it")
	assert.Equal(t, gwerr.ErrManagedByGateway.Error()+refusedByTestGateway, err.Error())

	require.Empty(t, importOne(t, f.svc, f.gw, removedItem(deployed)).Error)
	require.ErrorIs(t, f.mcp.Delete(ctx, ouID, "github-tools"), gwerr.ErrMCPProxyHasMappings, "an agent uses it")
	assert.NotNil(t, importRecord(t, f.gdb, ouID, p.UUID))
}
