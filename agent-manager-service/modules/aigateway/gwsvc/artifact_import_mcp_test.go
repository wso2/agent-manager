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
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpprobev1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

const mcpServerCoreKind = "mcp_server/v1"

type mcpImportFixture struct {
	svc      *ArtifactImportService
	managed  *gwtest.FakeManaged
	imports  gwrepo.GatewayImportRepository
	secrets  *gwtest.Secrets
	proxies  gwrepo.MCPProxyRepository
	ouID     string
	gateway  *gwmodels.Gateway
	env      uuid.UUID
	projects map[string]uuid.UUID
}

func newMCPImportFixture(t *testing.T) *mcpImportFixture {
	t.Helper()
	return newMCPImportFixtureOn(t, db.GetDB())
}

// newMCPImportFixtureOn is the fixture with the managed unit's transaction opened on gdb.
func newMCPImportFixtureOn(t *testing.T, unitDB *gorm.DB) *mcpImportFixture {
	t.Helper()
	gdb := db.GetDB()
	f := &mcpImportFixture{ouID: dbtest.Org(t, gdb), secrets: gwtest.NewSecrets(), projects: map[string]uuid.UUID{}}
	f.gateway = gwtest.Gateway(t, gdb, f.ouID, gwmodels.GatewayRoleEgress)
	f.env = f.envOf(t, f.gateway)
	f.managed = &gwtest.FakeManaged{DB: unitDB}
	f.imports = gwrepo.NewGatewayImportRepo(gdb)
	core := repositories.NewCoreReadAPI(gdb, nil, nil)
	f.proxies = gwrepo.NewMCPProxyRepo(gdb, core)
	mcp := &MCPProxyService{
		coreAPI: core, db: gdb, tx: NewTxRunner(gdb), repo: f.proxies, endpointRepo: gwrepo.NewMCPProxyEndpointRepository(gdb),
		artifactRepo: gwrepo.NewArtifactRepo(gdb, nil), secrets: f.secrets, logger: discardLogger(),
	}
	f.svc = NewArtifactImportService(gdb, f.managed, gwrepo.NewDeploymentRepo(gdb), f.imports,
		gwrepo.NewLLMProviderTemplateConfigRepo(gdb), gwrepo.NewLLMProviderRepo(gdb, &gwtest.Core{}),
		gwrepo.NewLLMProxyRepo(gdb, f.secrets),
		NewPlatformGatewayService(gwrepo.NewGatewayRepo(gdb)), mcp, core, f.secrets, discardLogger())
	return f
}

// hostVault is an external vault behind the host's staging transaction: a credential not staged yet rolls the
// transaction back, is staged, and the transaction runs again.
type hostVault struct {
	*gwtest.StagingSecrets
	runs int
}

type stageRequest struct{ org, path, value string }

func (*stageRequest) Error() string { return "the credential needs staging" }

func (v *hostVault) Put(ctx context.Context, orgID, path, value string) error {
	if err := v.StagingSecrets.Put(ctx, orgID, path, value); err != nil {
		return &stageRequest{org: orgID, path: path, value: value}
	}
	return nil
}

func (v *hostVault) In(*gorm.DB) modkit.Secrets { return v }

func (v *hostVault) WithCredentialTransaction(
	ctx context.Context, gdb *gorm.DB, fn func(context.Context, *gorm.DB) error,
) error {
	for staged := 0; ; staged++ {
		v.runs++
		err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return fn(ctx, tx) })
		var req *stageRequest
		if !errors.As(err, &req) || staged == 3 {
			return err
		}
		if _, err := v.Prepare(ctx, req.org, req.path, req.value); err != nil {
			return err
		}
	}
}

// behindHostVault has the imports keep their credentials in a hostVault.
func (f *mcpImportFixture) behindHostVault() *hostVault {
	v := &hostVault{StagingSecrets: gwtest.NewStagingSecrets()}
	f.svc.secrets, f.svc.mcp.secrets = v, v
	return v
}

func (f *mcpImportFixture) envOf(t *testing.T, gw *gwmodels.Gateway) uuid.UUID {
	t.Helper()
	mappings, err := gwrepo.NewGatewayRepo(db.GetDB()).GetEnvironmentMappingsByGatewayID(gw.UUID.String())
	require.NoError(t, err)
	require.Len(t, mappings, 1)
	return mappings[0].EnvironmentUUID
}

// otherGateway is a gateway of the organization serving another environment.
func (f *mcpImportFixture) otherGateway(t *testing.T) (*gwmodels.Gateway, uuid.UUID) {
	t.Helper()
	env := uuid.New()
	return gwtest.GatewayIn(t, db.GetDB(), f.ouID, gwmodels.GatewayRoleEgress, env), env
}

func (f *mcpImportFixture) project(t *testing.T, name string) uuid.UUID {
	t.Helper()
	id := dbtest.Project(t, db.GetDB(), f.ouID, name)
	f.projects[name] = id
	return id
}

func mcpPush(t *testing.T, handle string, project string, mutate func(spec map[string]any)) json.RawMessage {
	t.Helper()
	spec := map[string]any{
		"displayName": "DeepWiki", "version": "v1.0", "context": "/deepwiki", "specVersions": []string{"2025-06-18"},
		"upstream": map[string]any{
			"url":  "http://deepwiki:8080/mcp",
			"auth": map[string]any{"type": "api-key", "header": "X-Key", "value": "s3cret"},
		},
		"resilience": map[string]any{"timeout": "15s"},
	}
	if mutate != nil {
		mutate(spec)
	}
	meta := map[string]any{"name": handle}
	if project != "" {
		meta["annotations"] = map[string]any{"gateway.api-platform.wso2.com/project-id": project}
	}
	raw, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kindMCPProxy, "metadata": meta, "spec": spec,
	})
	require.NoError(t, err)
	return raw
}

func (f *mcpImportFixture) item(t *testing.T, handle, project string, at time.Time) ImportArtifactRequest {
	t.Helper()
	return ImportArtifactRequest{
		DPID: uuid.NewString(), Configuration: mcpPush(t, handle, project, nil), Status: ImportStatusDeployed,
		CreatedAt: at, UpdatedAt: at, DeployedAt: &at,
	}
}

// itemWith is item with mutate applied to the pushed spec.
func (f *mcpImportFixture) itemWith(
	t *testing.T, handle, project string, at time.Time, mutate func(spec map[string]any),
) ImportArtifactRequest {
	t.Helper()
	it := f.item(t, handle, project, at)
	it.Configuration = mcpPush(t, handle, project, mutate)
	return it
}

func (f *mcpImportFixture) runOn(gw *gwmodels.Gateway, items ...ImportArtifactRequest) ImportArtifactsResponse {
	return f.svc.Import(context.Background(), f.ouID, gw.UUID.String(), items)
}

func (f *mcpImportFixture) run(items ...ImportArtifactRequest) ImportArtifactsResponse {
	return f.runOn(f.gateway, items...)
}

func (f *mcpImportFixture) proxy(t *testing.T, handle string) *gwmodels.MCPProxy {
	t.Helper()
	p, err := f.proxies.GetByHandle(context.Background(), handle, f.ouID)
	require.NoError(t, err)
	return p
}

// bindings are the artifacts of the proxy's endpoint environments, by environment.
func bindings(p *gwmodels.MCPProxy) map[uuid.UUID]uuid.UUID {
	out := map[uuid.UUID]uuid.UUID{}
	for _, e := range p.Endpoints {
		for _, ee := range e.Environments {
			out[ee.EnvironmentUUID] = ee.ArtifactUUID
		}
	}
	return out
}

func (f *mcpImportFixture) mark(t *testing.T, id uuid.UUID) *gwmodels.ImportedArtifact {
	t.Helper()
	m, err := f.imports.Mark(context.Background(), nil, f.ouID, id)
	require.NoError(t, err)
	return m
}

func (f *mcpImportFixture) placed(t *testing.T, gw *gwmodels.Gateway, id uuid.UUID) (gwmodels.ImportPlacement, bool) {
	t.Helper()
	placed, err := gwrepo.NewDeploymentRepo(db.GetDB()).ImportPlacements(context.Background(), f.ouID, gw.UUID)
	require.NoError(t, err)
	p, ok := placed[id]
	return p, ok
}

func TestImportOrgMCPCreatesServerAndFrontingProxy(t *testing.T) {
	f := newMCPImportFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := f.item(t, "deepwiki", "", at)

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	require.Len(t, f.managed.Applied, 1)
	applied := f.managed.Applied[0]
	assert.Equal(t, mcpServerCoreKind, applied.Kind)
	assert.Equal(t, at.UnixMicro(), applied.Revision)
	assert.Equal(t, f.gateway.Name, applied.SourceLabel)
	spec, ok := applied.Spec.(managedv1.Server)
	require.True(t, ok)
	assert.Equal(t, "deepwiki", spec.Handle)
	assert.Equal(t, "DeepWiki", spec.DisplayName)
	assert.Equal(t, "http://deepwiki:8080/mcp", spec.Upstream.URL)
	assert.Equal(t, "api-key", spec.Upstream.AuthType)
	assert.Equal(t, "X-Key", spec.Upstream.AuthHeader)
	require.NotNil(t, spec.Upstream.Credential)
	assert.Equal(t, "s3cret", *spec.Upstream.Credential)
	assert.Equal(t, []string{"2025-06-18"}, spec.SpecVersions)
	serverID := applied.Result.ID
	assert.Equal(t, serverID, resp.Artifacts[it.DPID].ID)

	proxy := f.proxy(t, "deepwiki")
	require.NotNil(t, proxy.MCPServerID)
	assert.Equal(t, serverID, *proxy.MCPServerID)
	assert.Nil(t, proxy.ProjectUUID)
	require.Len(t, proxy.Endpoints, 1)
	assert.Equal(t, "default", proxy.Endpoints[0].Handle)
	assert.Nil(t, proxy.Endpoints[0].Configuration.Upstream, "the server's upstream is the core's")
	binding, ok := bindings(proxy)[f.env]
	require.True(t, ok, "the endpoint is bound to the gateway's environment")

	for _, id := range []uuid.UUID{proxy.UUID, binding} {
		m := f.mark(t, id)
		require.NotNil(t, m, "%s is marked", id)
		require.NotNil(t, m.CoreKind)
		assert.Equal(t, gwmodels.CoreKindMCPServer, *m.CoreKind)
		require.NotNil(t, m.CoreID)
		assert.Equal(t, serverID, *m.CoreID)
		assert.Equal(t, f.gateway.Name, m.SourceLabel)
	}
	claim, err := f.imports.Claim(context.Background(), nil, f.ouID, gwmodels.CoreKindMCPServer, "deepwiki")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.Equal(t, serverID, claim.CoreID)

	placed, ok := f.placed(t, f.gateway, binding)
	require.True(t, ok, "the placement is on the binding artifact")
	assert.Equal(t, at.UnixMicro(), placed.Revision)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
	_, onProxy := f.placed(t, f.gateway, proxy.UUID)
	assert.False(t, onProxy)
	var deployment gwmodels.Deployment
	require.NoError(t, db.GetDB().Where("artifact_id = ? AND name = ?", binding, gwrepo.ImportedDeploymentName).
		Take(&deployment).Error)
	assert.NotContains(t, string(deployment.Content), "s3cret", "the content holds no auth value")
	assert.Contains(t, string(deployment.Content), "deepwiki:8080")
}

func TestImportOrgMCPCoreRefusal(t *testing.T) {
	f := newMCPImportFixture(t)
	f.managed.Refuse = map[string]error{
		"mcp_server/deepwiki": httpx.NewValidationError("Invalid MCP server", "upstream.url must be an absolute URL"),
	}
	it := f.item(t, "deepwiki", "", time.Now().UTC())

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, "Invalid MCP server: upstream.url must be an absolute URL", resp.Artifacts[it.DPID].Error)
	assert.Empty(t, f.managed.Applied)
}

// fakeProber answers every probe with offers, or err, and records url|header|value of each.
type fakeProber struct {
	offers mcpprobev1.Offers
	err    error
	calls  []string
}

func (p *fakeProber) Probe(_ context.Context, _, url, header, value string) (mcpprobev1.Offers, error) {
	p.calls = append(p.calls, url+"|"+header+"|"+value)
	return p.offers, p.err
}

// probedBy has the fixture's imports probe through prober.
func (f *mcpImportFixture) probedBy(prober *fakeProber) {
	f.svc.probe = NewMCPProbe()
	f.svc.probe.Use(func() (mcpprobev1.Prober, bool) { return prober, true })
}

func lastServerSpec(t *testing.T, f *mcpImportFixture) managedv1.Server {
	t.Helper()
	require.NotEmpty(t, f.managed.Applied)
	spec, ok := f.managed.Applied[len(f.managed.Applied)-1].Spec.(managedv1.Server)
	require.True(t, ok)
	return spec
}

func TestImportOrgMCPStoresWhatTheServerOffers(t *testing.T) {
	f := newMCPImportFixture(t)
	prober := &fakeProber{offers: mcpprobev1.Offers{
		Tools: json.RawMessage(`[{"name":"ask"}]`), Resources: json.RawMessage(`[{"uri":"wiki://index"}]`),
	}}
	f.probedBy(prober)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)

	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success)

	spec := lastServerSpec(t, f)
	assert.JSONEq(t, `[{"name":"ask"}]`, string(spec.Tools))
	assert.JSONEq(t, `[{"uri":"wiki://index"}]`, string(spec.Resources))
	assert.Nil(t, spec.Prompts)
	assert.Equal(t, []string{"http://deepwiki:8080/mcp|X-Key|s3cret"}, prober.calls, "probed with the pushed credential")

	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success, "the same revision again")
	other, _ := f.otherGateway(t)
	require.Equal(t, 1, f.runOn(other, f.item(t, "deepwiki", "", at.Add(-time.Minute))).Success, "an older revision")
	assert.Len(t, prober.calls, 1, "a push that can't change the row probes nothing")
}

func TestImportOrgMCPKeepsTheStoredOffersWhenTheProbeFails(t *testing.T) {
	f := newMCPImportFixture(t)
	prober := &fakeProber{offers: mcpprobev1.Offers{Tools: json.RawMessage(`[{"name":"ask"}]`)}}
	f.probedBy(prober)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success)
	prober.offers, prober.err = mcpprobev1.Offers{}, errors.New("connection refused")

	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at.Add(time.Minute))).Success, "a failed probe still imports")

	spec := lastServerSpec(t, f)
	assert.Nil(t, spec.Tools, "nil asks the core to keep the stored list")
	assert.Nil(t, spec.Prompts)
	assert.Nil(t, spec.Resources)
	assert.Len(t, prober.calls, 2)
}

func TestImportOrgMCPProbesWithoutACredentialTheGatewayResolves(t *testing.T) {
	f := newMCPImportFixture(t)
	prober := &fakeProber{}
	f.probedBy(prober)
	it := f.itemWith(t, "deepwiki", "", time.Now().UTC(), func(spec map[string]any) {
		spec["upstream"].(map[string]any)["auth"] = map[string]any{"type": "api-key", "header": "X-Key", "value": `{{ env "KEY" }}`}
	})

	require.Equal(t, 1, f.run(it).Success)

	assert.Equal(t, []string{"http://deepwiki:8080/mcp||"}, prober.calls)
}

func TestImportOrgMCPProbesWithinThePushBudget(t *testing.T) {
	f := newMCPImportFixture(t)
	prober := &fakeProber{offers: mcpprobev1.Offers{Tools: json.RawMessage(`[{"name":"ask"}]`)}}
	f.probedBy(prober)
	in := importInput{
		OUID: f.ouID, Handle: "deepwiki", Revision: 1, ProbeUntil: time.Now().Add(-time.Second),
		Snapshot: &importSnapshot{Managed: map[string]map[string]modkit.ManagedRow{}},
	}

	tools, _, _ := (&mcpImporter{svc: f.svc}).offers(context.Background(), in, &managedv1.Endpoint{URL: "http://deepwiki:8080/mcp"})

	assert.Nil(t, tools)
	assert.Empty(t, prober.calls, "a push past its probe budget probes nothing")
}

func TestImportOrgMCPSecondGatewayWithAnOlderRevisionSkipsARepeat(t *testing.T) {
	f := newMCPImportFixture(t)
	other, _ := f.otherGateway(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success)
	older := f.item(t, "deepwiki", "", at.Add(-time.Minute))
	require.Equal(t, 1, f.runOn(other, older).Success)
	calls := f.managed.DoCalls

	require.Equal(t, 1, f.runOn(other, f.item(t, "deepwiki", "", at.Add(-time.Minute))).Success)

	assert.Equal(t, calls, f.managed.DoCalls, "a repeat is skipped on that gateway's own placement")
}

func TestImportProjectMCPOlderPlacementNamesNoUnsealedCredential(t *testing.T) {
	f := newMCPImportFixture(t)
	f.project(t, "proj-a")
	other, _ := f.otherGateway(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "proj-a", at)).Success)

	require.Equal(t, 1, f.runOn(other, f.item(t, "deepwiki", "proj-a", at.Add(-time.Minute))).Success)

	binding := bindings(f.proxy(t, "deepwiki"))[f.envOf(t, other)]
	var d gwmodels.Deployment
	require.NoError(t, db.GetDB().Where("artifact_id = ? AND gateway_id = ? AND name = ?", binding, other.UUID,
		gwrepo.ImportedDeploymentName).Take(&d).Error)
	assert.NotContains(t, string(d.Content), "secretRef", "the older push sealed nothing")
	assert.NotContains(t, string(d.Content), "s3cret")
}

func TestImportedMCPProxyDescriptionSaveRechecksTheProxy(t *testing.T) {
	f := newMCPImportFixture(t)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", time.Now().UTC())).Success)
	deployments := gwrepo.NewDeploymentRepo(db.GetDB())
	svc := mcpGuardService(f, &recordingEventHub{}, deployments)
	svc.gatewayRepo = gwrepo.NewGatewayRepo(db.GetDB())
	dto, err := svc.Get(context.Background(), f.ouID, "deepwiki")
	require.NoError(t, err)
	stale := *f.proxy(t, "deepwiki")
	stale.UUID = uuid.New()
	desc := "Edited"
	dto.Description = &desc

	_, err = svc.updateImported(context.Background(), f.ouID, "deepwiki", &stale, dto)

	require.ErrorIs(t, err, gwerr.ErrMCPProxyNotFound, "the handle no longer names the proxy that was checked")
}

// An update that read the proxy before another saved its description is refused, not saved over that description.
func TestImportedMCPProxyDescriptionSaveChecksTheRevision(t *testing.T) {
	f := newMCPImportFixture(t)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", time.Now().UTC())).Success)
	deployments := gwrepo.NewDeploymentRepo(db.GetDB())
	svc := mcpGuardService(f, &recordingEventHub{}, deployments)
	svc.gatewayRepo = gwrepo.NewGatewayRepo(db.GetDB())
	dto, err := svc.Get(context.Background(), f.ouID, "deepwiki")
	require.NoError(t, err)
	proxy := f.proxy(t, "deepwiki")
	require.NotNil(t, proxy.Artifact)
	desc := "Edited"
	dto.Description = &desc
	stale := ExpectMCPProxyRevision(context.Background(), proxy.Artifact.UpdatedAt.Add(-time.Second))

	_, err = svc.updateImported(stale, f.ouID, "deepwiki", proxy, dto)

	require.ErrorIs(t, err, httpx.ErrConflict)
	assert.NotEqual(t, "Edited", f.proxy(t, "deepwiki").Description, "nothing was saved")
}

func TestImportOrgMCPOpensNoSavepoint(t *testing.T) {
	recording, statements := gwtest.RecordStatements(db.GetDB())
	f := newMCPImportFixtureOn(t, recording)

	resp := f.run(f.item(t, "deepwiki", "", time.Now().UTC().Add(-time.Hour)))

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Zero(t, statements.Savepoints(), "a managed unit's transaction refuses savepoints")
}

func TestImportOrgMCPResolvesRef(t *testing.T) {
	f := newMCPImportFixture(t)
	it := f.item(t, "deepwiki", "", time.Now().UTC().Add(-time.Hour))
	it.Configuration = mcpPush(t, "deepwiki", "", func(spec map[string]any) {
		spec["upstream"] = map[string]any{"ref": "wiki"}
		spec["upstreamDefinitions"] = []any{map[string]any{
			"name": "wiki", "basePath": "/mcp", "upstreams": []any{map[string]any{"url": "http://deepwiki:8080"}},
		}}
	})

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	spec, ok := f.managed.Applied[0].Spec.(managedv1.Server)
	require.True(t, ok)
	assert.Equal(t, "http://deepwiki:8080/mcp", spec.Upstream.URL)
}

func TestImportOrgMCPTakenProxyRollsBackServer(t *testing.T) {
	f := newMCPImportFixture(t)
	require.NoError(t, f.proxies.Create(context.Background(), db.GetDB(), &gwmodels.MCPProxy{
		CreatedBy: "someone", Configuration: gwmodels.MCPProxyConfig{Name: "Mine", Version: "v1"},
	}, "deepwiki", "Mine", "v1", f.ouID, nil, nil))
	it := f.item(t, "deepwiki", "", time.Now().UTC().Add(-time.Hour))

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an MCP proxy named "deepwiki" was created in Agent Control Plane; rename the gateway's MCP server to import it`,
		resp.Artifacts[it.DPID].Error)
	claim, err := f.imports.Claim(context.Background(), nil, f.ouID, gwmodels.CoreKindMCPServer, "deepwiki")
	require.NoError(t, err)
	assert.Nil(t, claim)
	assert.Nil(t, f.mark(t, f.proxy(t, "deepwiki").UUID))
	rows, err := f.managed.List(context.Background(), mcpServerCoreKind)
	require.NoError(t, err)
	assert.Empty(t, rows, "the server rolled back with the unit")
}

func TestImportOrgMCPNameHeldByAnotherKindIsFine(t *testing.T) {
	f := newMCPImportFixture(t)
	require.NoError(t, db.GetDB().Create(&gwmodels.Artifact{
		UUID: uuid.New(), Handle: "some-llm", Name: "DeepWiki", Version: "v1.0", Kind: gwmodels.KindLLMProvider, OUID: f.ouID,
	}).Error)
	it := f.item(t, "deepwiki", "", time.Now().UTC().Add(-time.Hour))

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
}

func TestImportOrgMCPNameHeldByAnotherMCPProxyRollsBackServer(t *testing.T) {
	f := newMCPImportFixture(t)
	require.NoError(t, f.proxies.Create(context.Background(), db.GetDB(), &gwmodels.MCPProxy{
		CreatedBy: "someone", Configuration: gwmodels.MCPProxyConfig{Name: "DeepWiki", Version: "v1.0"},
	}, "other-handle", "DeepWiki", "v1.0", f.ouID, nil, nil))
	it := f.item(t, "deepwiki", "", time.Now().UTC().Add(-time.Hour))

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an MCP proxy named "DeepWiki" version "v1.0" already exists in Agent Control Plane`,
		resp.Artifacts[it.DPID].Error)
	claim, err := f.imports.Claim(context.Background(), nil, f.ouID, gwmodels.CoreKindMCPServer, "deepwiki")
	require.NoError(t, err)
	assert.Nil(t, claim)
	rows, err := f.managed.List(context.Background(), mcpServerCoreKind)
	require.NoError(t, err)
	assert.Empty(t, rows, "the server rolled back with the unit")
	_, err = f.proxies.GetByHandle(context.Background(), "deepwiki", f.ouID)
	assert.Error(t, err, "no proxy was written")
}

func TestImportOrgMCPSecondGatewayAddsBinding(t *testing.T) {
	f := newMCPImportFixture(t)
	gw2, env2 := f.otherGateway(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	first := f.item(t, "deepwiki", "", at)
	require.Equal(t, 1, f.run(first).Success)
	second := f.item(t, "deepwiki", "", at.Add(time.Minute))

	resp := f.runOn(gw2, second)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	rows, err := f.managed.List(context.Background(), mcpServerCoreKind)
	require.NoError(t, err)
	require.Len(t, rows, 1, "one server")
	assert.Equal(t, rows[0].ID, resp.Artifacts[second.DPID].ID)
	proxy := f.proxy(t, "deepwiki")
	require.Len(t, proxy.Endpoints, 1, "one endpoint")
	bound := bindings(proxy)
	require.Len(t, bound, 2)
	assert.NotEqual(t, bound[f.env], bound[env2])
	_, ok := f.placed(t, f.gateway, bound[f.env])
	assert.True(t, ok)
	p2, ok := f.placed(t, gw2, bound[env2])
	require.True(t, ok)
	assert.Equal(t, at.Add(time.Minute).UnixMicro(), p2.Revision)
	assert.NotNil(t, f.mark(t, bound[env2]), "the second binding is marked too")
}

func TestImportOrgMCPDetachedDropsProxyPlacement(t *testing.T) {
	f := newMCPImportFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	first := f.item(t, "deepwiki", "", at)
	serverID := f.run(first).Artifacts[first.DPID].ID
	require.NotEmpty(t, serverID)
	proxy := f.proxy(t, "deepwiki")
	binding := bindings(proxy)[f.env]
	f.managed.Clash = map[string]*modkit.ClashError{"mcp_server/deepwiki": {ID: serverID, Owner: "user"}}
	newer := f.item(t, "deepwiki", "", at.Add(time.Minute))

	resp := f.run(newer)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, msgDetached, resp.Artifacts[newer.DPID].Error)
	assert.NotNil(t, f.proxy(t, "deepwiki"), "the proxy stays")
	assert.Nil(t, f.mark(t, proxy.UUID))
	assert.Nil(t, f.mark(t, binding))
	_, ok := f.placed(t, f.gateway, binding)
	assert.False(t, ok, "the placement is gone")
	claim, err := f.imports.Claim(context.Background(), nil, f.ouID, gwmodels.CoreKindMCPServer, "deepwiki")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.True(t, claim.Detached)
}

func TestImportOrgMCPUserTwinAndOtherModule(t *testing.T) {
	f := newMCPImportFixture(t)
	f.managed.Clash = map[string]*modkit.ClashError{
		"mcp_server/twin":  {ID: "user-id", Owner: "user"},
		"mcp_server/other": {ID: "x", Owner: "module:elsewhere"},
	}
	twin := f.item(t, "twin", "", time.Now().UTC())
	other := f.item(t, "other", "", time.Now().UTC())

	resp := f.run(twin, other)

	assert.Equal(t, `an artifact named "twin" was created in Agent Control Plane; rename the gateway's artifact to import it`,
		resp.Artifacts[twin.DPID].Error)
	assert.Equal(t, `an artifact named "other" is managed by elsewhere in Agent Control Plane`, resp.Artifacts[other.DPID].Error)
}

func TestImportOrgMCPUnchangedOpensNoUnit(t *testing.T) {
	f := newMCPImportFixture(t)
	it := f.item(t, "deepwiki", "", time.Now().UTC().Add(-time.Hour))
	serverID := f.run(it).Artifacts[it.DPID].ID
	calls := f.managed.DoCalls

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, calls, f.managed.DoCalls)
	assert.Equal(t, serverID, resp.Artifacts[it.DPID].ID)
}

func TestImportOrgMCPUndeployedRecordsRemovalOnly(t *testing.T) {
	f := newMCPImportFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := f.item(t, "deepwiki", "", at)
	serverID := f.run(it).Artifacts[it.DPID].ID
	binding := bindings(f.proxy(t, "deepwiki"))[f.env]
	applied := len(f.managed.Applied)
	gone := f.item(t, "deepwiki", "", at)
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = at.Add(time.Minute)

	resp := f.run(gone)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, serverID, resp.Artifacts[gone.DPID].ID)
	placed, ok := f.placed(t, f.gateway, binding)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)
	assert.Len(t, f.managed.Applied, applied, "no core write")
}

func TestImportProjectMCPIsModuleOnly(t *testing.T) {
	f := newMCPImportFixture(t)
	projectID := f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := f.item(t, "deepwiki", "proj-a", at)

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Empty(t, f.managed.Applied, "no core write")
	assert.Zero(t, f.managed.DoCalls)
	proxy := f.proxy(t, "deepwiki")
	assert.Equal(t, proxy.UUID.String(), resp.Artifacts[it.DPID].ID)
	require.NotNil(t, proxy.ProjectUUID)
	assert.Equal(t, projectID.String(), *proxy.ProjectUUID)
	assert.Nil(t, proxy.MCPServerID)
	assert.Nil(t, proxy.Configuration.Source)
	require.Len(t, proxy.Endpoints, 1)
	upstream := proxy.Endpoints[0].Configuration.Upstream
	require.NotNil(t, upstream)
	assert.Equal(t, "http://deepwiki:8080/mcp", upstream.URL)
	require.NotNil(t, upstream.Auth)
	assert.Nil(t, upstream.Auth.Value, "the credential is sealed")
	ref := gwsecret.MCPEndpoint(proxy.UUID, "default")
	require.NotNil(t, upstream.Auth.SecretRef)
	assert.Equal(t, ref, *upstream.Auth.SecretRef)
	secret, err := f.secrets.Get(context.Background(), f.ouID, ref)
	require.NoError(t, err)
	assert.Equal(t, "s3cret", secret)

	binding := bindings(proxy)[f.env]
	for _, id := range []uuid.UUID{proxy.UUID, binding} {
		m := f.mark(t, id)
		require.NotNil(t, m)
		assert.Nil(t, m.CoreKind, "no core kind")
		assert.Nil(t, m.CoreID)
	}
	placed, ok := f.placed(t, f.gateway, binding)
	require.True(t, ok)
	assert.Equal(t, at.UnixMicro(), placed.Revision)
}

func TestImportProjectMCPStagesTheCredentialForAnExternalVault(t *testing.T) {
	f := newMCPImportFixture(t)
	vault := f.behindHostVault()
	f.project(t, "proj-a")
	it := f.item(t, "deepwiki", "proj-a", time.Now().UTC())

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, 2, vault.runs, "staged once, then run again")
	proxy := f.proxy(t, "deepwiki")
	secret, err := vault.Get(context.Background(), f.ouID, gwsecret.MCPEndpoint(proxy.UUID, "default"))
	require.NoError(t, err)
	assert.Equal(t, "s3cret", secret)
}

func TestImportProjectMCPNewestRevisionWinsAcrossGateways(t *testing.T) {
	f := newMCPImportFixture(t)
	f.project(t, "proj-a")
	other, _ := f.otherGateway(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	url := func(u string) func(spec map[string]any) {
		return func(spec map[string]any) { spec["upstream"].(map[string]any)["url"] = u }
	}
	require.Equal(t, 1, f.run(f.itemWith(t, "deepwiki", "proj-a", at, url("http://new:8080/mcp"))).Success)

	resp := f.runOn(other, f.itemWith(t, "deepwiki", "proj-a", at.Add(-time.Minute), url("http://old:8080/mcp")))

	require.Equal(t, 1, resp.Success, "%+v", resp)
	proxy := f.proxy(t, "deepwiki")
	require.Len(t, proxy.Endpoints, 1)
	assert.Equal(t, "http://new:8080/mcp", proxy.Endpoints[0].Configuration.Upstream.URL,
		"an older push from another gateway changes nothing")
	assert.Len(t, bindings(proxy), 2, "the other gateway's environment is bound")
}

func TestImportMCPRepairsAgentBindings(t *testing.T) {
	f := newMCPImportFixture(t)
	f.project(t, "proj-a")
	var repaired []string
	f.svc.bindingRepair = func(_ context.Context, ouID, handle string) { repaired = append(repaired, ouID+"/"+handle) }
	f.svc.background = func(work func()) { work() }
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)

	require.Equal(t, 2, f.run(f.item(t, "deepwiki", "", at), f.item(t, "local", "proj-a", at)).Success)

	assert.Equal(t, []string{f.ouID + "/deepwiki", f.ouID + "/local"}, repaired, "one at a time, in push order")
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success, "the same revision again")
	assert.Len(t, repaired, 2, "a push that changes nothing repairs nothing")
	gone := f.item(t, "deepwiki", "", at)
	gone.Status, gone.UpdatedAt = ImportStatusUndeployed, at.Add(time.Hour)
	require.Equal(t, 1, f.run(gone).Success)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at.Add(time.Minute))).Success, "a push dated before the removal")
	assert.Len(t, repaired, 2, "a push the removal makes stale repairs nothing")
}

func TestImportProjectMCPByAUUIDShapedName(t *testing.T) {
	f := newMCPImportFixture(t)
	name := uuid.NewString()
	projectID := f.project(t, name)

	resp := f.run(f.item(t, "deepwiki", name, time.Now().UTC()))

	require.Equal(t, 1, resp.Success, "%+v", resp)
	proxy := f.proxy(t, "deepwiki")
	require.NotNil(t, proxy.ProjectUUID)
	assert.Equal(t, projectID.String(), *proxy.ProjectUUID, "no project has that id, so it is a name")
}

func TestImportProjectMCPByProjectID(t *testing.T) {
	f := newMCPImportFixture(t)
	projectID := f.project(t, "proj-a")
	it := f.item(t, "deepwiki", projectID.String(), time.Now().UTC().Add(-time.Hour))

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	require.NotNil(t, f.proxy(t, "deepwiki").ProjectUUID)
}

func TestImportProjectMCPMissingProjectAndEnvironment(t *testing.T) {
	f := newMCPImportFixture(t)
	missing := f.item(t, "deepwiki", "nope", time.Now().UTC())

	resp := f.run(missing)

	assert.Equal(t, `project "nope" does not exist in Agent Control Plane`, resp.Artifacts[missing.DPID].Error)
	f.project(t, "proj-a")
	require.NoError(t, db.GetDB().Where("gateway_id = ?", f.gateway.UUID).Delete(&gwmodels.GatewayEnvironmentMapping{}).Error)
	noEnv := f.item(t, "deepwiki", "proj-a", time.Now().UTC())

	resp = f.run(noEnv)

	assert.Equal(t, "the gateway serves no environment in Agent Control Plane", resp.Artifacts[noEnv.DPID].Error)
}

func TestImportProjectMCPOtherProject(t *testing.T) {
	f := newMCPImportFixture(t)
	f.project(t, "proj-a")
	f.project(t, "proj-b")
	at := time.Now().UTC().Add(-time.Hour)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "proj-a", at)).Success)
	other := f.item(t, "deepwiki", "proj-b", at.Add(time.Minute))

	resp := f.run(other)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `MCP proxy "deepwiki" belongs to another project`, resp.Artifacts[other.DPID].Error)
}

func TestImportOrgMCPMeetingAProjectProxy(t *testing.T) {
	f := newMCPImportFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "proj-a", at)).Success)
	org := f.item(t, "deepwiki", "", at.Add(time.Minute))

	resp := f.run(org)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an MCP server named "deepwiki" is already imported into a project; push it with that project, or rename it`,
		resp.Artifacts[org.DPID].Error)
}

func TestImportProjectMCPMeetingAnOrgImport(t *testing.T) {
	f := newMCPImportFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success)
	other, _ := f.otherGateway(t)
	project := f.item(t, "deepwiki", "proj-a", at.Add(time.Minute))

	resp := f.runOn(other, project)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an MCP server named "deepwiki" is already imported for the whole organization; push it without a project, or rename it`,
		resp.Artifacts[project.DPID].Error)
}

func TestImportProjectMCPUnchangedReportsProxyID(t *testing.T) {
	f := newMCPImportFixture(t)
	f.project(t, "proj-a")
	it := f.item(t, "deepwiki", "proj-a", time.Now().UTC().Add(-time.Hour))
	id := f.run(it).Artifacts[it.DPID].ID
	require.NotEmpty(t, id)

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[it.DPID].ID)
}

func TestImportedProxiesAreNotAutoPlaced(t *testing.T) {
	f := newMCPImportFixture(t)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", time.Now().UTC().Add(-time.Hour))).Success)
	proxy := f.proxy(t, "deepwiki")
	binding := bindings(proxy)[f.env]
	require.NoError(t, db.GetDB().Where("artifact_id = ? AND org_id = ?", binding, f.ouID).
		Delete(&gwmodels.DeploymentStatusRecord{}).Error)
	kind := NewMCPProxyKind(db.GetDB(), &gwtest.Core{}, gwrepo.NewGatewayRepo(db.GetDB()), gwrepo.NewDeploymentRepo(db.GetDB()), nil, nil)

	records, err := kind.UnplacedRecords(context.Background(), f.ouID, nil, "", 100)

	require.NoError(t, err)
	assert.Empty(t, records, "a marked binding is never placed by the Agent Control Plane")
}

func TestImportOrgMCPPushOlderThanRemovalChangesNothing(t *testing.T) {
	f := newMCPImportFixture(t)
	at := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Microsecond)
	it := f.item(t, "deepwiki", "", at)
	serverID := f.run(it).Artifacts[it.DPID].ID
	binding := bindings(f.proxy(t, "deepwiki"))[f.env]
	gone := f.item(t, "deepwiki", "", at)
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = at.Add(2 * time.Hour)
	require.Equal(t, 1, f.run(gone).Success)
	applied := len(f.managed.Applied)

	late := mcpPushAt(t, "deepwiki", "", at.Add(time.Hour), "/late")
	resp := f.run(late)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, serverID, resp.Artifacts[late.DPID].ID)
	assert.Len(t, f.managed.Applied, applied, "a push older than the removal leaves the core row alone")
	placed, ok := f.placed(t, f.gateway, binding)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)

	require.Equal(t, 1, f.run(mcpPushAt(t, "deepwiki", "", at.Add(150*time.Minute), "/again")).Success)
	assert.Len(t, f.managed.Applied, applied+1, "a push after the removal applies")
	placed, ok = f.placed(t, f.gateway, binding)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
}

func TestImportProjectMCPPushOlderThanRemovalChangesNothing(t *testing.T) {
	f := newMCPImportFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "proj-a", at)).Success)
	before := f.proxy(t, "deepwiki")
	binding := bindings(before)[f.env]
	gone := f.item(t, "deepwiki", "proj-a", at)
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = at.Add(2 * time.Hour)
	require.Equal(t, 1, f.run(gone).Success)

	late := mcpPushAt(t, "deepwiki", "proj-a", at.Add(time.Hour), "/late")
	resp := f.run(late)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, before.UUID.String(), resp.Artifacts[late.DPID].ID)
	assert.Equal(t, before.Configuration.Context, f.proxy(t, "deepwiki").Configuration.Context, "the proxy's settings stay")
	placed, ok := f.placed(t, f.gateway, binding)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)

	require.Equal(t, 1, f.run(mcpPushAt(t, "deepwiki", "proj-a", at.Add(150*time.Minute), "/again")).Success)
	assert.Equal(t, "/again", *f.proxy(t, "deepwiki").Configuration.Context)
	placed, ok = f.placed(t, f.gateway, binding)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
}

// An organization server's push older than a removal still being recorded waits for it, then changes nothing.
func TestImportOrgMCPPushWaitsForARemovalInProgress(t *testing.T) {
	if db.GetDB().Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	f := newMCPImportFixture(t)
	at := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Microsecond)
	it := f.item(t, "deepwiki", "", at)
	serverID := f.run(it).Artifacts[it.DPID].ID
	before := f.proxy(t, "deepwiki")
	binding := bindings(before)[f.env]
	applied := len(f.managed.Applied)
	removal := holdRemoval(t, f.ouID, f.gateway, binding, at.Add(2*time.Hour))

	late := mcpPushAt(t, "deepwiki", "", at.Add(time.Hour), "/late")
	resp := runWhileHeld(t, func() ImportArtifactsResponse { return f.run(late) }, removal)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, serverID, resp.Artifacts[late.DPID].ID)
	assert.Len(t, f.managed.Applied, applied, "the push rolled back the core row")
	assert.Equal(t, before.Configuration.Context, f.proxy(t, "deepwiki").Configuration.Context, "and the proxy")
	placed, ok := f.placed(t, f.gateway, binding)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)
}

// A project proxy's push older than a removal still being recorded waits for it, then changes nothing.
func TestImportProjectMCPPushWaitsForARemovalInProgress(t *testing.T) {
	if db.GetDB().Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	f := newMCPImportFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "proj-a", at)).Success)
	before := f.proxy(t, "deepwiki")
	binding := bindings(before)[f.env]
	removal := holdRemoval(t, f.ouID, f.gateway, binding, at.Add(2*time.Hour))

	late := mcpPushAt(t, "deepwiki", "proj-a", at.Add(time.Hour), "/late")
	resp := runWhileHeld(t, func() ImportArtifactsResponse { return f.run(late) }, removal)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, before.UUID.String(), resp.Artifacts[late.DPID].ID)
	assert.Equal(t, before.Configuration.Context, f.proxy(t, "deepwiki").Configuration.Context, "the proxy's settings stay")
	placed, ok := f.placed(t, f.gateway, binding)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)
}

// mcpPushAt is a deployed push of the MCP server, revised at at, served at context.
func mcpPushAt(t *testing.T, handle, project string, at time.Time, context string) ImportArtifactRequest {
	t.Helper()
	return ImportArtifactRequest{
		DPID:          uuid.NewString(),
		Configuration: mcpPush(t, handle, project, func(spec map[string]any) { spec["context"] = context }),
		Status:        ImportStatusDeployed, CreatedAt: at, UpdatedAt: at, DeployedAt: &at,
	}
}
