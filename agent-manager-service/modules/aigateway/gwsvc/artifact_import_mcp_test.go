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
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

const (
	mcpKey    = "ghp-pushed-secret"
	mcpHandle = "github-tools"
)

// mcpImportFixture is the kind import fixture with the MCP importer over the real repositories, and the placement
// worker of MCP proxies. Both its gateways serve the organization's default environment, and the organization has
// the projects shop and billing.
type mcpImportFixture struct {
	*kindImportFixture
	mcp     *MCPProxyService
	kind    *MCPProxyKind
	worker  *reconcile.Worker
	env     uuid.UUID
	core    *projectCore
	shop    uuid.UUID
	billing uuid.UUID
}

func newMCPImportFixture(t *testing.T) *mcpImportFixture {
	t.Helper()
	k := newKindImportFixture(t)
	gateways, deployments := gwrepo.NewGatewayRepo(k.gdb), gwrepo.NewDeploymentRepo(k.gdb)
	f := &mcpImportFixture{kindImportFixture: k, env: dbtest.Environment(t, k.gdb, k.ouID)}
	f.shop, f.billing = dbtest.Project(t, k.gdb, k.ouID, "shop"), dbtest.Project(t, k.gdb, k.ouID, "billing")
	f.core = &projectCore{Core: &gwtest.Core{}, byName: map[string]string{
		"shop": f.shop.String(), "billing": f.billing.String(),
	}}
	f.kind = NewMCPProxyKind(k.gdb, gateways, deployments, nil, nil)
	core := reconcile.NewCore(k.gdb, deployments, &recordingEventHub{}, reconcile.Kinds{f.kind},
		reconcile.Config{Lease: time.Minute, AttemptBudget: 3}, slog.New(slog.DiscardHandler))
	f.worker = reconcile.NewWorker(core, slog.New(slog.DiscardHandler))
	f.mcp = NewMCPProxyService(k.gdb, gwrepo.NewMCPProxyRepo(k.gdb, nil, k.secrets), gwrepo.NewMCPProxyEndpointRepository(k.gdb),
		deployments, gateways, nil, nil, nil, nil, slog.New(slog.DiscardHandler), k.secrets, nil, nil, core, f.kind, nil, nil)
	k.svc = NewArtifactImportService(k.gdb, gwrepo.NewArtifactRepo(k.gdb, k.secrets), deployments, gateways,
		uuidGatewayArtifacts, nil, nil, nil, f.mcp, f.core, nil, nil, nil)
	return f
}

// projectItem is a deployed item for the MCP proxy handle, whose metadata names project by annotation or, when label
// is set, by label.
func (f *mcpImportFixture) projectItem(
	t *testing.T, handle, project string, label bool, deployedAt time.Time, revision string,
) ImportArtifactRequest {
	t.Helper()
	labels := map[string]any{"team": "edge"}
	meta := map[string]any{"name": handle, "labels": labels}
	if label {
		labels[importProjectLabel] = project
	} else {
		meta["annotations"] = map[string]any{importProjectAnnotation: project}
	}
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kindMCPProxy, "metadata": meta,
		"spec": mcpSpec("https://1.1.1.1/mcp", mcpKey),
	})
	require.NoError(t, err)
	item := kindItem(t, kindMCPProxy, handle, map[string]any{}, ImportStatusDeployed, deployedAt, revision)
	item.Configuration = cfg
	return item
}

func (f *mcpImportFixture) proxyNamed(t *testing.T, handle string) *gwmodels.MCPProxy {
	t.Helper()
	p, err := f.mcp.repo.GetByHandle(context.Background(), handle, f.ouID)
	require.NoError(t, err)
	return p
}

// mcpSpec is the spec of a gateway's own MCP proxy in front of url, which sends key upstream.
func mcpSpec(url, key string) map[string]any {
	return map[string]any{
		"displayName": "GitHub Tools", "version": "v1.0", "context": "/github", "vhost": "mcp.example.com",
		"specVersions": []string{"2025-06-18"},
		"upstream": map[string]any{
			"url":  url,
			"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": key},
		},
	}
}

func mcpItem(t *testing.T, status string, deployedAt time.Time, revision, url, key string) ImportArtifactRequest {
	t.Helper()
	return kindItem(t, kindMCPProxy, mcpHandle, mcpSpec(url, key), status, deployedAt, revision)
}

func (f *mcpImportFixture) proxy(t *testing.T) *gwmodels.MCPProxy {
	t.Helper()
	p, err := f.mcp.repo.GetByHandle(context.Background(), mcpHandle, f.ouID)
	require.NoError(t, err)
	return p
}

// binding is the proxy's one (endpoint, environment) binding.
func (f *mcpImportFixture) binding(t *testing.T, p *gwmodels.MCPProxy) gwmodels.MCPProxyEndpointEnvironment {
	t.Helper()
	require.Len(t, p.Endpoints, 1)
	require.Len(t, p.Endpoints[0].Environments, 1)
	return p.Endpoints[0].Environments[0]
}

// bindingRow is the status row of the binding's artifact on gateway, or nil.
func (f *mcpImportFixture) bindingRow(t *testing.T, gateway, artifact uuid.UUID) *gwmodels.DeploymentStatusRecord {
	t.Helper()
	row, err := gwrepo.NewDeploymentRepo(f.gdb).GetStatusRecord(context.Background(), gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: f.ouID, ArtifactUUID: artifact}, GatewayUUID: gateway,
	})
	require.NoError(t, err)
	return row
}

// ampProxy stores AMP's own proxy of the handle the gateway pushes, with one endpoint bound to env.
func (f *mcpImportFixture) ampProxy(t *testing.T, env uuid.UUID) *gwmodels.MCPProxy {
	t.Helper()
	ctx := context.Background()
	dbtest.EnvironmentWithID(t, f.gdb, f.ouID, env)
	endpoints, err := f.mcp.buildMCPEndpointsForStorage([]gwmodels.MCPProxyEndpointDTO{{
		ID:           "primary",
		Upstream:     gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "https://amp.example.com/mcp"}},
		Environments: []gwmodels.MCPEndpointEnvironmentDTO{{EnvironmentUUID: env.String()}},
	}}, nil)
	require.NoError(t, err)
	proxy := &gwmodels.MCPProxy{
		CreatedBy: "alice", Description: "AMP's own",
		Configuration: gwmodels.MCPProxyConfig{Name: "GitHub Tools in AMP", Version: "v1.0"},
	}
	require.NoError(t, f.gdb.Transaction(func(tx *gorm.DB) error {
		if err := f.mcp.repo.Create(ctx, tx, proxy, mcpHandle, "GitHub Tools in AMP", "v1.0", f.ouID, nil, nil); err != nil {
			return err
		}
		return f.mcp.persistMCPEndpoints(ctx, tx, proxy.UUID, mcpHandle, "v1.0", endpoints, f.ouID)
	}))
	return f.proxy(t)
}

func TestImportMCPCreatesOrgProxyBoundToGatewayEnv(t *testing.T) {
	f := newMCPImportFixture(t)
	item := mcpItem(t, ImportStatusDeployed, importT0, "r1", "https://1.1.1.1/mcp", mcpKey)

	results, logs := f.push(t, f.g1, item)

	p := f.proxy(t)
	b := f.binding(t, p)
	assert.Equal(t, ImportArtifactResult{
		ID: b.ArtifactUUID.String(), Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI,
	}, results[item.DPID])
	assert.Nil(t, p.ProjectUUID)
	assert.Equal(t, int64(1), f.count(t, &gwmodels.MCPProxy{}, "id = ? AND project_id IS NULL", p.UUID))
	assert.True(t, p.Imported())
	assert.True(t, p.Artifact.InCatalog)
	assert.Equal(t, importedBy, p.CreatedBy)
	assert.Equal(t, "GitHub Tools", p.Configuration.Name)
	assert.Equal(t, "v1.0", p.Configuration.Version)
	require.NotNil(t, p.Configuration.Context)
	assert.Equal(t, "/github", *p.Configuration.Context)
	require.NotNil(t, p.Configuration.Vhost)
	assert.Equal(t, "mcp.example.com", *p.Configuration.Vhost)

	endpoint := p.Endpoints[0]
	assert.Equal(t, mcpImportEndpointHandle, endpoint.Handle)
	assert.Equal(t, f.env, b.EnvironmentUUID)
	assert.Equal(t, "https://1.1.1.1/mcp", endpoint.Configuration.Upstream.URL)
	assert.Equal(t, []string{"2025-06-18"}, endpoint.Configuration.SpecVersions)
	require.NotNil(t, endpoint.Configuration.Security)
	assert.False(t, isBoolTrue(endpoint.Configuration.Security.Enabled), "the gateway's own policies secure it")
	art, err := gwrepo.NewArtifactRepo(f.gdb, nil).GetByUUID(b.ArtifactUUID.String(), f.ouID)
	require.NoError(t, err)
	assert.Equal(t, gwmodels.KindMCPMapping, art.Kind)
	assert.Equal(t, gwmodels.OriginGatewayAPI, art.Origin, "placement and rendering read the binding's origin")

	row := f.bindingRow(t, f.g1.UUID, b.ArtifactUUID)
	require.NotNil(t, row)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
	assert.Nil(t, f.bindingRow(t, f.g2.UUID, b.ArtifactUUID), "only the pushing gateway runs it")

	list, err := f.mcp.List(context.Background(), f.ouID, nil, 0, 0)
	require.NoError(t, err)
	require.Len(t, list.List, 1)
	require.NotNil(t, list.List[0].ID)
	assert.Equal(t, mcpHandle, *list.List[0].ID)
	assert.Equal(t, gwmodels.OriginGatewayAPI, list.List[0].Origin)
	require.Len(t, list.List[0].Placement, 1, "the list row names the gateway that runs it")
	assert.Equal(t, f.g1.UUID, list.List[0].Placement[0].GatewayID)
	assert.Equal(t, mcpImportEndpointHandle, list.List[0].Placement[0].Endpoint)

	// The credential is sealed into the secret store; neither the endpoint nor the deployment holds it.
	path := gwsecret.MCPEndpoint(p.UUID, mcpImportEndpointHandle)
	stored, err := f.secrets.Get(context.Background(), f.ouID, path)
	require.NoError(t, err)
	assert.Equal(t, mcpKey, stored)
	auth := endpoint.Configuration.Upstream.Auth
	require.NotNil(t, auth)
	assert.Nil(t, auth.Value)
	require.NotNil(t, auth.SecretRef)
	assert.Equal(t, path, *auth.SecretRef)
	var raw string
	require.NoError(t, f.gdb.Table(gwmodels.MCPProxyEndpoint{}.TableName()).Where("id = ?", endpoint.UUID).
		Pluck("configuration", &raw).Error)
	assert.NotContains(t, raw, mcpKey)
	content := string(f.rowDeployment(t, row).Content)
	assert.NotContains(t, content, mcpKey)
	assert.Contains(t, content, path)
	assert.Contains(t, content, `"labels":{"team":"edge"}`, "the rest of the pushed configuration is kept")
	assert.NotContains(t, logs, mcpKey)

	// The environment's other managed gateway is never given the gateway's own proxy.
	require.NoError(t, f.worker.PlaceEnv(context.Background(), f.ouID, f.env))
	assert.Nil(t, f.bindingRow(t, f.g2.UUID, b.ArtifactUUID))
}

// Once the pushing gateway's row is gone, as when that gateway is deleted, the binding has no row at all; the
// placement pass still leaves it off the environment's other gateway, where AMP's own binding would go.
func TestImportedMCPBindingIsNotPlacedOnceItsRowIsGone(t *testing.T) {
	f := newMCPImportFixture(t)
	f.pushOK(t, f.g1, mcpItem(t, ImportStatusDeployed, importT0, "r1", "https://1.1.1.1/mcp", mcpKey))
	b := f.binding(t, f.proxy(t))
	require.NoError(t, f.gdb.Where("artifact_id = ?", b.ArtifactUUID).Delete(&gwmodels.DeploymentStatusRecord{}).Error)
	unplaced := func() []uuid.UUID {
		t.Helper()
		records, err := f.kind.UnplacedRecords(context.Background(), f.ouID, &f.env, "", 10)
		require.NoError(t, err)
		ids := make([]uuid.UUID, 0, len(records))
		for _, r := range records {
			ids = append(ids, r.ArtifactUUID)
		}
		return ids
	}

	assert.Empty(t, unplaced())
	require.NoError(t, f.worker.PlaceEnv(context.Background(), f.ouID, f.env))
	assert.Nil(t, f.bindingRow(t, f.g1.UUID, b.ArtifactUUID))
	assert.Nil(t, f.bindingRow(t, f.g2.UUID, b.ArtifactUUID))

	require.NoError(t, f.gdb.Model(&gwmodels.Artifact{}).Where("id = ?", b.ArtifactUUID).
		Update("origin", gwmodels.OriginControlPlane).Error)
	assert.Equal(t, []uuid.UUID{b.ArtifactUUID}, unplaced(), "the same binding of AMP's own would be placed")
}

// A newer push writes the configuration the gateway runs over the import; AMP's description and catalog flag stay,
// and the binding keeps its artifact.
func TestImportMCPNewerPushReplacesUpstreamKeepsDescription(t *testing.T) {
	f := newMCPImportFixture(t)
	f.pushOK(t, f.g1, mcpItem(t, ImportStatusDeployed, importT0, "r1", "https://old.example.com/mcp", mcpKey))
	p := f.proxy(t)
	b := f.binding(t, p)
	require.NoError(t, f.gdb.Model(&gwmodels.MCPProxy{}).Where("id = ?", p.UUID).
		UpdateColumn("description", "Edited in AMP").Error)
	require.NoError(t, f.gdb.Model(&gwmodels.Artifact{}).Where("id = ?", p.UUID).UpdateColumn("in_catalog", false).Error)
	newer := mcpItem(t, ImportStatusDeployed, importT0.Add(time.Minute), "r2", "https://new.example.com/mcp", "ghp-rotated")

	res := f.pushOK(t, f.g1, newer)

	updated := f.proxy(t)
	assert.Equal(t, b.ArtifactUUID.String(), res.ID)
	assert.Equal(t, p.UUID, updated.UUID)
	assert.Equal(t, b.ArtifactUUID, f.binding(t, updated).ArtifactUUID)
	assert.Equal(t, "https://new.example.com/mcp", updated.Endpoints[0].Configuration.Upstream.URL)
	assert.Equal(t, "Edited in AMP", updated.Description)
	assert.False(t, updated.Artifact.InCatalog)
	assert.True(t, updated.Imported())
	path := gwsecret.MCPEndpoint(p.UUID, mcpImportEndpointHandle)
	stored, err := f.secrets.Get(context.Background(), f.ouID, path)
	require.NoError(t, err)
	assert.Equal(t, "ghp-rotated", stored)
	assert.Equal(t, int64(2), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", b.ArtifactUUID))
	d := f.rowDeployment(t, f.bindingRow(t, f.g1.UUID, b.ArtifactUUID))
	assert.Equal(t, "r2", d.Metadata[importRevisionProperty])
	assert.NotContains(t, string(d.Content), "ghp-rotated")
	assert.Contains(t, string(d.Content), path)
}

// The gateway removing its proxy undeploys the binding there; the proxy and its endpoint stay.
func TestImportMCPUndeployedKeepsProxy(t *testing.T) {
	f := newMCPImportFixture(t)
	f.pushOK(t, f.g1, mcpItem(t, ImportStatusDeployed, importT0, "r1", "https://1.1.1.1/mcp", mcpKey))
	p := f.proxy(t)
	b := f.binding(t, p)

	res := f.pushOK(t, f.g1, mcpItem(t, ImportStatusUndeployed, importT0.Add(time.Minute), "", "https://1.1.1.1/mcp", mcpKey))

	assert.Equal(t, ImportArtifactResult{
		ID: b.ArtifactUUID.String(), Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI,
	}, res)
	row := f.bindingRow(t, f.g1.UUID, b.ArtifactUUID)
	require.NotNil(t, row)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.Status)
	kept := f.proxy(t)
	assert.Equal(t, p.UUID, kept.UUID)
	assert.Equal(t, b, f.binding(t, kept))
	assert.Equal(t, "https://1.1.1.1/mcp", kept.Endpoints[0].Configuration.Upstream.URL)

	list, err := f.mcp.List(context.Background(), f.ouID, nil, 0, 0)
	require.NoError(t, err)
	require.Len(t, list.List, 1)
	assert.NotNil(t, list.List[0].Placement, "the placement was read")
	assert.Empty(t, list.List[0].Placement, "a server its gateway removed runs nowhere")
}

func TestImportMCPGatewayWithoutEnvironmentFails(t *testing.T) {
	f := newMCPImportFixture(t)
	unmapped := gwtest.GatewayIn(t, f.gdb, f.ouID, gwmodels.GatewayRoleEgress)
	item := mcpItem(t, ImportStatusDeployed, importT0, "r1", "https://1.1.1.1/mcp", mcpKey)

	results, logs := f.push(t, unmapped, item)

	assert.Equal(t, failedWith("the gateway serves no environment in Agent Manager"), results[item.DPID])
	assert.Zero(t, f.count(t, &gwmodels.Artifact{}, "org_id = ? AND kind IN ?", f.ouID,
		[]string{gwmodels.KindMCPProxy, gwmodels.KindMCPMapping}))
	assert.Zero(t, f.secrets.Len())
	assert.NotContains(t, logs, mcpKey)
}

// AMP's own proxy of the handle, bound to another environment only, is refused too, and neither rebound nor changed.
func TestImportMCPOverAMPProxyWithoutBindingFails(t *testing.T) {
	f := newMCPImportFixture(t)
	before := f.ampProxy(t, uuid.New())
	item := mcpItem(t, ImportStatusDeployed, importT0, "r1", "https://1.1.1.1/mcp", mcpKey)

	results, logs := f.push(t, f.g1, item)

	assert.Equal(t, ampRefused(mcpHandle), results[item.DPID])
	after := f.proxy(t)
	assert.False(t, after.Imported())
	assert.Equal(t, before.Configuration, after.Configuration)
	assert.Equal(t, before.Endpoints, after.Endpoints)
	assert.Zero(t, f.count(t, &gwmodels.Deployment{}, "org_id = ?", f.ouID))
	assert.NotContains(t, logs, mcpKey)
}

// An import stays in the environment it was created in: a gateway of another environment pushing its handle fails.
func TestImportMCPFromAnotherEnvironmentFails(t *testing.T) {
	f := newMCPImportFixture(t)
	f.pushOK(t, f.g1, mcpItem(t, ImportStatusDeployed, importT0, "r1", "https://old.example.com/mcp", mcpKey))
	before := f.proxy(t)
	elsewhere := gwtest.GatewayIn(t, f.gdb, f.ouID, gwmodels.GatewayRoleEgress, uuid.New())
	item := mcpItem(t, ImportStatusDeployed, importT0.Add(time.Minute), "r2", "https://new.example.com/mcp", "ghp-rotated")

	results, _ := f.push(t, elsewhere, item)

	assert.Equal(t, failedWith(`MCP proxy "github-tools" is bound to another environment`), results[item.DPID])
	after := f.proxy(t)
	assert.Equal(t, before.Configuration, after.Configuration)
	assert.Equal(t, f.binding(t, before), f.binding(t, after))
	assert.Equal(t, "https://old.example.com/mcp", after.Endpoints[0].Configuration.Upstream.URL)
	assert.Equal(t, int64(1), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", f.binding(t, after).ArtifactUUID))
}

// A server whose metadata names a project is that project's: it is left off the organization's list and shows on
// the project's, with the gateway that runs it.
func TestImportMCPIntoProjectByName(t *testing.T) {
	f := newMCPImportFixture(t)
	item := f.projectItem(t, mcpHandle, "shop", false, importT0, "r1")

	results, _ := f.push(t, f.g1, item)

	p := f.proxy(t)
	b := f.binding(t, p)
	assert.Equal(t, ImportArtifactResult{
		ID: b.ArtifactUUID.String(), Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI,
	}, results[item.DPID])
	require.NotNil(t, p.ProjectUUID)
	assert.Equal(t, f.shop.String(), *p.ProjectUUID)
	require.NotNil(t, p.ProjectName)
	assert.Equal(t, "shop", *p.ProjectName)
	assert.True(t, p.Imported())
	assert.Equal(t, mcpHandle, p.Artifact.Name, "a project server's artifact is named by its handle")
	assert.False(t, p.Artifact.InCatalog)
	assert.Equal(t, "GitHub Tools", p.Configuration.Name)
	row := f.bindingRow(t, f.g1.UUID, b.ArtifactUUID)
	require.NotNil(t, row)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)

	org, err := f.mcp.List(context.Background(), f.ouID, nil, 50, 0)
	require.NoError(t, err)
	assert.Empty(t, org.List, "the organization's list leaves a project's servers out")
	shop := f.shop.String()
	inShop, err := f.mcp.List(context.Background(), f.ouID, &shop, 50, 0)
	require.NoError(t, err)
	require.Len(t, inShop.List, 1)
	got := inShop.List[0]
	require.NotNil(t, got.ID)
	assert.Equal(t, mcpHandle, *got.ID)
	assert.Equal(t, gwmodels.OriginGatewayAPI, got.Origin)
	require.NotNil(t, got.ProjectName)
	assert.Equal(t, "shop", *got.ProjectName)
	require.Len(t, got.Placement, 1, "the project's list row names the gateway that runs it")
	assert.Equal(t, f.g1.UUID, got.Placement[0].GatewayID)
}

func TestImportMCPIntoProjectByUUID(t *testing.T) {
	f := newMCPImportFixture(t)

	f.pushOK(t, f.g1, f.projectItem(t, mcpHandle, f.shop.String(), false, importT0, "r1"))

	p := f.proxy(t)
	require.NotNil(t, p.ProjectUUID)
	assert.Equal(t, f.shop.String(), *p.ProjectUUID)
	require.NotNil(t, p.ProjectName)
	assert.Equal(t, "shop", *p.ProjectName)
}

func TestImportMCPIntoProjectByLabel(t *testing.T) {
	f := newMCPImportFixture(t)

	f.pushOK(t, f.g1, f.projectItem(t, mcpHandle, "shop", true, importT0, "r1"))

	p := f.proxy(t)
	require.NotNil(t, p.ProjectUUID)
	assert.Equal(t, f.shop.String(), *p.ProjectUUID)
}

func TestImportMCPUnknownProjectFails(t *testing.T) {
	f := newMCPImportFixture(t)
	item := f.projectItem(t, mcpHandle, "nowhere", false, importT0, "r1")

	results, logs := f.push(t, f.g1, item)

	assert.Equal(t, failedWith(`project "nowhere" does not exist in Agent Manager`), results[item.DPID])
	assert.Zero(t, f.count(t, &gwmodels.Artifact{}, "org_id = ? AND kind = ?", f.ouID, gwmodels.KindMCPProxy))
	assert.NotContains(t, logs, mcpKey)
}

// A server stays in the project it was imported into; a push naming another project fails and writes nothing.
func TestImportMCPOtherProjectFails(t *testing.T) {
	f := newMCPImportFixture(t)
	f.pushOK(t, f.g1, f.projectItem(t, mcpHandle, "shop", false, importT0, "r1"))
	before := f.proxy(t)
	item := f.projectItem(t, mcpHandle, "billing", false, importT0.Add(time.Minute), "r2")

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, failedWith(`MCP proxy "github-tools" belongs to another project`), results[item.DPID])
	after := f.proxy(t)
	require.NotNil(t, after.ProjectUUID)
	assert.Equal(t, f.shop.String(), *after.ProjectUUID)
	assert.Equal(t, before.Configuration, after.Configuration)
	assert.Equal(t, int64(1), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", f.binding(t, after).ArtifactUUID))
}

// A server imported at org level, as an earlier build did, is not moved into the project a later push names.
func TestImportMCPOrgImportThenProjectPushFails(t *testing.T) {
	f := newMCPImportFixture(t)
	f.pushOK(t, f.g1, mcpItem(t, ImportStatusDeployed, importT0, "r1", "https://1.1.1.1/mcp", mcpKey))
	item := f.projectItem(t, mcpHandle, "shop", false, importT0.Add(time.Minute), "r2")

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, failedWith(`MCP proxy "github-tools" belongs to another project`), results[item.DPID])
	assert.Nil(t, f.proxy(t).ProjectUUID)
}

// A project's server is not moved to org level by a later push that names no project.
func TestImportMCPProjectImportThenOrgPushFails(t *testing.T) {
	f := newMCPImportFixture(t)
	f.pushOK(t, f.g1, f.projectItem(t, mcpHandle, "shop", false, importT0, "r1"))
	item := mcpItem(t, ImportStatusDeployed, importT0.Add(time.Minute), "r2", "https://1.1.1.1/mcp", mcpKey)

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, failedWith(`MCP proxy "github-tools" belongs to another project`), results[item.DPID])
	after := f.proxy(t)
	require.NotNil(t, after.ProjectUUID)
	assert.Equal(t, f.shop.String(), *after.ProjectUUID)
}

// A project of the same name but another id is not the import's project, so its pushes are refused, as an LLM
// proxy's are.
func TestImportMCPRecreatedProjectFails(t *testing.T) {
	f := newMCPImportFixture(t)
	f.pushOK(t, f.g1, f.projectItem(t, mcpHandle, "shop", false, importT0, "r1"))
	require.NoError(t, f.gdb.Table("projects").Where("id = ?", f.shop).Update("name", "shop-old").Error)
	f.core.byName["shop"] = dbtest.Project(t, f.gdb, f.ouID, "shop").String()
	item := f.projectItem(t, mcpHandle, "shop", false, importT0.Add(time.Minute), "r2")

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, failedWith(`MCP proxy "github-tools" belongs to another project`), results[item.DPID])
	after := f.proxy(t)
	require.NotNil(t, after.ProjectUUID)
	assert.Equal(t, f.shop.String(), *after.ProjectUUID)
}

// Project servers are named by handle, so two projects may each import a server of the same name and version.
func TestImportMCPSameNameInTwoProjects(t *testing.T) {
	f := newMCPImportFixture(t)

	f.pushOK(t, f.g1, f.projectItem(t, mcpHandle, "shop", false, importT0, "r1"))
	f.pushOK(t, f.g1, f.projectItem(t, "github-tools-2", "billing", false, importT0, "r1"))

	inShop, inBilling := f.proxy(t), f.proxyNamed(t, "github-tools-2")
	assert.Equal(t, mcpHandle, inShop.Artifact.Name)
	assert.Equal(t, "github-tools-2", inBilling.Artifact.Name)
	assert.Equal(t, "GitHub Tools", inShop.Configuration.Name)
	assert.Equal(t, "GitHub Tools", inBilling.Configuration.Name)
	require.NotNil(t, inBilling.ProjectUUID)
	assert.Equal(t, f.billing.String(), *inBilling.ProjectUUID)
}

// The URL an agent gets for an imported project server is where the gateway serves it, with no project prefix.
func TestImportedProjectMCPAgentURLHasNoProjectPrefix(t *testing.T) {
	f := newMCPImportFixture(t)
	f.pushOK(t, f.g1, f.projectItem(t, mcpHandle, "shop", false, importT0, "r1"))

	url := agentMCPURL(f.proxy(t))

	assert.True(t, strings.HasSuffix(url, "/github/mcp"), url)
	assert.NotContains(t, url, "/shop/")
}

// The org GET is the console's only read of an imported project server, so it keeps the server's endpoint.
func TestGetImportedProjectMCPKeepsEndpoints(t *testing.T) {
	f := newMCPImportFixture(t)
	f.pushOK(t, f.g1, f.projectItem(t, mcpHandle, "shop", false, importT0, "r1"))

	dto, err := f.mcp.Get(context.Background(), f.ouID, mcpHandle)

	require.NoError(t, err)
	require.NotNil(t, dto.ProjectName)
	assert.Equal(t, "shop", *dto.ProjectName)
	require.Len(t, dto.Endpoints, 1)
	assert.Equal(t, mcpImportEndpointHandle, dto.Endpoints[0].ID)
}
