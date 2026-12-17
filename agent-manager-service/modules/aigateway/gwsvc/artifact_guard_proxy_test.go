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
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

// proxyGuardFixture is the proxy import fixture with the proxy services over the same organization, publishing to a
// recorded event hub.
type proxyGuardFixture struct {
	*llmProxyFixture
	hub         *recordingEventHub
	deployments gwrepo.DeploymentRepository
	proxySvc    *LLMProxyService
	// build makes a deployment service that reads the placement through deployments.
	build func(deployments gwrepo.DeploymentRepository) *LLMProxyDeploymentService
}

func newProxyGuardFixture(t *testing.T) *proxyGuardFixture {
	t.Helper()
	k := newLLMProxyFixture(t)
	gdb := db.GetDB()
	f := &proxyGuardFixture{llmProxyFixture: k, hub: &recordingEventHub{}, deployments: gwrepo.NewDeploymentRepo(gdb)}
	gateways := gwrepo.NewGatewayRepo(gdb)
	coreAPI := &gwtest.Core{}
	coreAPI.AddLLMProvider(k.ouID, modkit.LLMProvider{ID: k.providerID.String(), Handle: "openai", DisplayName: "OpenAI", Template: "openai"}, "")
	kind := NewLLMProxyKind(gdb, coreAPI, gateways, f.deployments, nil)
	core := reconcile.NewCore(gdb, f.deployments, f.hub, reconcile.Kinds{kind},
		reconcile.Config{Lease: time.Minute, AttemptBudget: 3}, slog.New(slog.DiscardHandler))
	guard := NewImportGuard(gdb, k.imports, f.deployments, k.managed)
	providers := gwrepo.NewLLMProviderRepo(gdb, coreAPI)
	f.proxySvc = NewLLMProxyService(k.llm, providers).WithImportGuard(guard)
	f.build = func(deployments gwrepo.DeploymentRepository) *LLMProxyDeploymentService {
		return NewLLMProxyDeploymentService(NewTxRunner(gdb), deployments, k.llm, providers, gateways, nil, core, kind, nil).
			WithImportGuard(guard)
	}
	return f
}

// importProxy imports shop-proxy into proj-a, deployed on the fixture's gateway.
func (f *proxyGuardFixture) importProxy(t *testing.T) *gwmodels.LLMProxy {
	t.Helper()
	f.project(t, "proj-a")
	require.Equal(t, 1, f.run(f.item(t, "proj-a", time.Now().UTC().Add(-time.Hour), nil)).Success)
	return f.stored(t)
}

// removeFromGateway records that the gateway no longer runs the proxy.
func (f *proxyGuardFixture) removeFromGateway(t *testing.T) {
	t.Helper()
	gone := f.item(t, "proj-a", time.Now().UTC().Add(-time.Hour), nil)
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = time.Now().UTC()
	require.Equal(t, 1, f.run(gone).Success)
}

// watchedProxyDeployments counts the status-row locks taken and, once, records the artifact as deployed right after
// the first status read, as a push landing between a check and the delete that follows it would.
type watchedProxyDeployments struct {
	gwrepo.DeploymentRepository
	gdb      *gorm.DB
	locks    int
	flipOnce bool
}

func (w *watchedProxyDeployments) StatusRecordsFor(ctx context.Context, ouID string, ids []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
	rows, err := w.DeploymentRepository.StatusRecordsFor(ctx, ouID, ids)
	if w.flipOnce {
		w.flipOnce = false
		err = w.gdb.Model(&gwmodels.DeploymentStatusRecord{}).Where("artifact_id IN ?", ids).
			Updates(map[string]any{
				"status": gwmodels.DeploymentStatusDeployed, "status_desired": gwmodels.DeploymentStatusDeployed,
			}).Error
	}
	return rows, err
}

func (w *watchedProxyDeployments) LockStatusRows(ctx context.Context, tx *gorm.DB, ouID string, ids []uuid.UUID) error {
	w.locks++
	return w.DeploymentRepository.LockStatusRows(ctx, tx, ouID, ids)
}

func (w *watchedProxyDeployments) WithTx(tx *gorm.DB) gwrepo.DeploymentRepository {
	return &watchedProxyDeployments{DeploymentRepository: w.DeploymentRepository.WithTx(tx), gdb: w.gdb, flipOnce: w.flipOnce}
}

func TestImportedLLMProxyDeleteWhilePlaced(t *testing.T) {
	f := newProxyGuardFixture(t)
	p := f.importProxy(t)
	ctx := context.Background()
	svc := f.build(f.deployments)

	err := f.proxySvc.DeleteInProject(ctx, p.Handle, f.ouID, p.ProjectUUID.String(), svc)
	require.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	f.stored(t)

	f.removeFromGateway(t)
	require.NoError(t, f.proxySvc.DeleteInProject(ctx, p.Handle, f.ouID, p.ProjectUUID.String(), svc))

	_, err = f.llm.GetByIDCtx(ctx, p.Handle, f.ouID)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.Empty(t, f.hub.published, "deleting an import tells no gateway")
}

// A push that lands after the early check is caught by the check made under the status-row lock in the delete itself.
func TestImportedLLMProxyDeleteRechecksUnderTheLock(t *testing.T) {
	f := newProxyGuardFixture(t)
	p := f.importProxy(t)
	f.removeFromGateway(t)
	w := &watchedProxyDeployments{DeploymentRepository: f.deployments, gdb: db.GetDB(), flipOnce: true}
	svc := f.build(w)
	ctx := context.Background()

	err := f.proxySvc.DeleteInProject(ctx, p.Handle, f.ouID, p.ProjectUUID.String(), svc)

	require.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	assert.Equal(t, 1, w.locks)
	f.stored(t)
	assert.Empty(t, f.hub.published)
	placed, ok := f.placed(t, f.gateway, p.UUID)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)

	f.removeFromGateway(t)
	require.NoError(t, f.proxySvc.DeleteInProject(ctx, p.Handle, f.ouID, p.ProjectUUID.String(), svc))
	assert.Equal(t, 2, w.locks)
}

// Only an import takes the lock: a proxy created here deletes as before.
func TestControlPlaneLLMProxyDeleteTakesNoStatusRowLock(t *testing.T) {
	f := newProxyGuardFixture(t)
	f.importProxy(t)
	created, err := f.proxySvc.Create(context.Background(), f.ouID, "me", &gwmodels.LLMProxy{
		ProjectUUID:   f.projects["proj-a"],
		Configuration: gwmodels.LLMProxyConfig{Name: "own-proxy", Version: "v1", Provider: f.providerID.String()},
	})
	require.NoError(t, err)
	w := &watchedProxyDeployments{DeploymentRepository: f.deployments, gdb: db.GetDB()}

	require.NoError(t, f.proxySvc.DeleteInProject(context.Background(), created.Handle, f.ouID, created.ProjectUUID.String(), f.build(w)))

	assert.Zero(t, w.locks)
}

func TestImportedLLMProxyUpdateKeepsTheGatewaysRuntime(t *testing.T) {
	f := newProxyGuardFixture(t)
	p := f.importProxy(t)
	var before string
	require.NoError(t, db.GetDB().Table(gwmodels.LLMProxy{}.TableName()).Where("id = ?", p.UUID).Pluck("configuration", &before).Error)
	path := "/evil"

	updated, err := f.proxySvc.Update(context.Background(), p.Handle, f.ouID, &gwmodels.LLMProxy{
		Description: "Edited", ProviderUUID: uuid.New(),
		Configuration: gwmodels.LLMProxyConfig{Name: "Hijacked", Version: "v9", Context: &path, Provider: uuid.NewString()},
	})

	require.NoError(t, err)
	assert.Equal(t, "Edited", updated.Description)
	var after string
	require.NoError(t, db.GetDB().Table(gwmodels.LLMProxy{}.TableName()).Where("id = ?", p.UUID).Pluck("configuration", &after).Error)
	assert.JSONEq(t, before, after, "the runtime is as the gateway pushed it")
	assert.Equal(t, p.ProviderUUID, f.stored(t).ProviderUUID)
	assert.Empty(t, f.hub.published)
}

func TestImportedLLMProxyDeploymentChangesAreRefused(t *testing.T) {
	f := newProxyGuardFixture(t)
	p := f.importProxy(t)
	ctx := context.Background()
	svc := f.build(f.deployments)

	_, _, err := svc.SyncPlacement(ctx, p.Handle, f.ouID, nil)
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	_, err = svc.RestoreLLMProxyDeployment(context.Background(), p.Handle, uuid.NewString(), f.gateway.UUID.String(), f.ouID)
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	_, err = svc.UndeployLLMProxyDeployment(ctx, p.Handle, uuid.NewString(), f.gateway.UUID.String(), f.ouID)
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	_, err = svc.DeployForEnvironment(ctx, p, f.ouID, f.env, f.gateway.UUID)
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)

	placed, ok := f.placed(t, f.gateway, p.UUID)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
	assert.Empty(t, f.hub.published)
}

// mcpGuardService is an MCP proxy service over the import fixture that publishes to a recorded hub and reads the
// placement through deployments.
func mcpGuardService(f *mcpImportFixture, hub *recordingEventHub, deployments gwrepo.DeploymentRepository) *MCPProxyService {
	gdb := db.GetDB()
	base := gwrepo.NewDeploymentRepo(gdb)
	kind := NewMCPProxyKind(gdb, &gwtest.Core{}, gwrepo.NewGatewayRepo(gdb), base, nil, nil)
	core := reconcile.NewCore(gdb, base, hub, reconcile.Kinds{kind},
		reconcile.Config{Lease: time.Minute, AttemptBudget: 3}, slog.New(slog.DiscardHandler))
	noEnvironments := &gwtest.Core{ListEnvironmentsFunc: func(context.Context, string) ([]*modkit.Environment, error) {
		return []*modkit.Environment{}, nil
	}}
	return &MCPProxyService{
		coreAPI: noEnvironments, db: gdb, tx: NewTxRunner(gdb), repo: f.proxies, endpointRepo: gwrepo.NewMCPProxyEndpointRepository(gdb),
		deploymentRepo: deployments, mcpProxyScopeRepo: gwrepo.NewMCPProxyScopeRepository(gdb), core: core, kind: kind,
		secrets: f.secrets, logger: discardLogger(),
	}
}

// A push that lands after the early check is caught by the check made under the status-row lock in the delete itself,
// and a delete that goes through tells no gateway.
func TestImportedMCPProxyDeleteRechecksUnderTheLock(t *testing.T) {
	f := newMCPImportFixture(t)
	at := time.Now().UTC().Add(-time.Hour)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success)
	proxy := f.proxy(t, "deepwiki")
	binding := mcpBindingArtifactOf(t, proxy)
	gone := f.item(t, "deepwiki", "", at)
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = at.Add(time.Minute)
	require.Equal(t, 1, f.run(gone).Success)

	hub := &recordingEventHub{}
	w := &watchedProxyDeployments{DeploymentRepository: gwrepo.NewDeploymentRepo(db.GetDB()), gdb: db.GetDB(), flipOnce: true}
	svc := mcpGuardService(f, hub, w).WithImportGuard(NewImportGuard(db.GetDB(), f.imports, w.DeploymentRepository, f.managed))
	ctx := context.Background()

	err := svc.Delete(ctx, f.ouID, "deepwiki")

	require.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	assert.Equal(t, 1, w.locks)
	f.proxy(t, "deepwiki")
	placed, ok := f.placed(t, f.gateway, binding)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)

	gone.DPID, gone.UpdatedAt = uuid.NewString(), at.Add(2*time.Minute)
	require.Equal(t, 1, f.run(gone).Success)
	require.NoError(t, svc.Delete(ctx, f.ouID, "deepwiki"))
	assert.Equal(t, 2, w.locks)
	assert.Empty(t, hub.published, "deleting an import tells no gateway")
}

// The MCP catalog describes an imported org proxy with the URL its gateway serves it on.
func TestMCPCatalogDescribesImportedOrgProxy(t *testing.T) {
	f := newMCPImportFixture(t)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", time.Now().UTC().Add(-time.Hour))).Success)
	deployments := gwrepo.NewDeploymentRepo(db.GetDB())
	svc := mcpGuardService(f, &recordingEventHub{}, deployments).WithImportGuard(NewImportGuard(db.GetDB(), f.imports, deployments, f.managed))

	svc.gatewayRepo = gwrepo.NewGatewayRepo(db.GetDB())

	got, err := NewMCPCatalog(svc).Describe(context.Background(), f.ouID, "deepwiki")

	require.NoError(t, err)
	assert.Equal(t, f.proxy(t, "deepwiki").UUID.String(), got.ID)
	assert.NotEmpty(t, got.URL)
}

// Deleting an imported org proxy the gateway removed publishes ProxyDeleted, as any proxy delete does.
func TestDeleteImportedOrgProxyPublishesProxyDeleted(t *testing.T) {
	f := newMCPImportFixture(t)
	at := time.Now().UTC().Add(-time.Hour)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success)
	proxy := f.proxy(t, "deepwiki")
	gone := f.item(t, "deepwiki", "", at)
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = at.Add(time.Minute)
	require.Equal(t, 1, f.run(gone).Success)

	hub := &recordingEventHub{}
	deployments := gwrepo.NewDeploymentRepo(db.GetDB())
	svc := mcpGuardService(f, hub, deployments).WithImportGuard(NewImportGuard(db.GetDB(), f.imports, deployments, f.managed))
	var got []mcpcatalogv1.ProxyDeletion
	svc.UseDeletePublisher(func(_ context.Context, _ *gorm.DB, d mcpcatalogv1.ProxyDeletion) error {
		got = append(got, d)
		return nil
	})

	require.NoError(t, svc.Delete(context.Background(), f.ouID, "deepwiki"))

	assert.Equal(t, []mcpcatalogv1.ProxyDeletion{{OrgID: f.ouID, ProxyID: proxy.UUID.String()}}, got)
	assert.Empty(t, hub.published, "deleting an import tells no gateway")
}

// A description-only save that lists the same gateways in another order is not a change to the gateway's configuration.
func TestImportedMCPProxyUpdateIgnoresGatewayOrder(t *testing.T) {
	f := newMCPImportFixture(t)
	gw2, _ := f.otherGateway(t)
	at := time.Now().UTC().Add(-time.Hour)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success)
	require.Equal(t, 1, f.runOn(gw2, f.item(t, "deepwiki", "", at.Add(time.Minute))).Success)
	svc := mcpGuardService(f, &recordingEventHub{}, gwrepo.NewDeploymentRepo(db.GetDB()))
	svc.gatewayRepo = gwrepo.NewGatewayRepo(db.GetDB())
	svc = svc.WithImportGuard(NewImportGuard(db.GetDB(), f.imports, gwrepo.NewDeploymentRepo(db.GetDB()), f.managed))
	ctx := context.Background()
	dto, err := svc.Get(ctx, f.ouID, "deepwiki")
	require.NoError(t, err)
	require.Len(t, dto.Gateways, 2)
	slices.Reverse(dto.Gateways)
	for i := range dto.Endpoints {
		slices.Reverse(dto.Endpoints[i].Gateways)
	}
	desc := "Edited here"
	dto.Description = &desc

	_, err = svc.Update(ctx, f.ouID, "deepwiki", dto)

	require.NoError(t, err)
}

// staleBindings answers with the bindings a proxy had before another push bound it to a new environment.
type staleBindings struct {
	gwrepo.MCPProxyEndpointRepository
	envs []gwmodels.MCPProxyEndpointEnvironment
}

func (s staleBindings) ListEndpointEnvironmentsByProxy(context.Context, uuid.UUID) ([]gwmodels.MCPProxyEndpointEnvironment, error) {
	return s.envs, nil
}

// A binding a push adds after the delete first read the proxy's bindings is checked under the proxy's lock.
func TestImportedMCPProxyDeleteRereadsBindingsUnderTheLock(t *testing.T) {
	f := newMCPImportFixture(t)
	at := time.Now().UTC().Add(-time.Hour)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success)
	gone := f.item(t, "deepwiki", "", at)
	gone.Status, gone.UpdatedAt = ImportStatusUndeployed, at.Add(time.Minute)
	require.Equal(t, 1, f.run(gone).Success)
	stale, err := gwrepo.NewMCPProxyEndpointRepository(db.GetDB()).ListEndpointEnvironmentsByProxy(
		context.Background(), f.proxy(t, "deepwiki").UUID)
	require.NoError(t, err)
	before := f.proxy(t, "deepwiki")
	other, _ := f.otherGateway(t)
	require.Equal(t, 1, f.runOn(other, f.item(t, "deepwiki", "", at.Add(2*time.Minute))).Success)

	deployments := gwrepo.NewDeploymentRepo(db.GetDB())
	svc := mcpGuardService(f, &recordingEventHub{}, deployments)
	svc.endpointRepo = staleBindings{MCPProxyEndpointRepository: svc.endpointRepo, envs: stale}

	err = svc.deleteLoadedMCPProxy(context.Background(), f.ouID, before, true, true)

	require.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	assert.Len(t, bindings(f.proxy(t, "deepwiki")), 2, "nothing is deleted")
}

// Every gateway of an environment that imported the same server is listed, as each runs it.
func TestImportedMCPProxyReportsEveryGatewayOfAnEnvironment(t *testing.T) {
	f := newMCPImportFixture(t)
	at := time.Now().UTC().Add(-time.Hour)
	twin := gwtest.GatewayIn(t, db.GetDB(), f.ouID, gwmodels.GatewayRoleEgress, f.env)
	require.Equal(t, 1, f.run(f.item(t, "deepwiki", "", at)).Success)
	require.Equal(t, 1, f.runOn(twin, f.item(t, "deepwiki", "", at)).Success)
	deployments := gwrepo.NewDeploymentRepo(db.GetDB())
	svc := mcpGuardService(f, &recordingEventHub{}, deployments).
		WithImportGuard(NewImportGuard(db.GetDB(), f.imports, deployments, f.managed))
	svc.gatewayRepo = gwrepo.NewGatewayRepo(db.GetDB())
	ctx := context.Background()

	dto, err := svc.Get(ctx, f.ouID, "deepwiki")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{f.gateway.Name, twin.Name}, dto.Gateways)

	list, err := svc.List(ctx, f.ouID, nil, false, 20, 0)
	require.NoError(t, err)
	require.Len(t, list.List, 1)
	assert.Len(t, list.List[0].Placement, 2)
}

// mcpBindingArtifactOf is the artifact of the proxy's one binding.
func mcpBindingArtifactOf(t *testing.T, p *gwmodels.MCPProxy) uuid.UUID {
	t.Helper()
	ids := mcpBindingArtifacts(p)
	require.Len(t, ids, 1)
	return ids[0]
}
