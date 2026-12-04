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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/resources"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// noEnvironments is the core of an organization whose environments hold no identity resource servers to clean up.
var noEnvironments = &gwtest.Core{ListEnvironmentsFunc: func(context.Context, string) ([]*modkit.Environment, error) {
	return nil, nil
}}

// mcpGuardFixture is the MCP import fixture with its service and worker over a recorded event hub, and the scope
// service over that service.
type mcpGuardFixture struct {
	*mcpImportFixture
	hub         *recordingEventHub
	deployments gwrepo.DeploymentRepository
	scopes      MCPProxyScopeService
}

func newMCPGuardFixture(t *testing.T) *mcpGuardFixture {
	t.Helper()
	m := newMCPImportFixture(t)
	f := &mcpGuardFixture{mcpImportFixture: m, hub: &recordingEventHub{}, deployments: gwrepo.NewDeploymentRepo(m.gdb)}
	gateways := gwrepo.NewGatewayRepo(m.gdb)
	core := reconcile.NewCore(m.gdb, f.deployments, f.hub, reconcile.Kinds{m.kind},
		reconcile.Config{Lease: time.Minute, AttemptBudget: 3}, slog.New(slog.DiscardHandler))
	m.worker = reconcile.NewWorker(core, slog.New(slog.DiscardHandler))
	// The service looks projects up to tell whether a project proxy's project is gone.
	m.core.ListEnvironmentsFunc = noEnvironments.ListEnvironmentsFunc
	m.mcp = NewMCPProxyService(m.gdb, gwrepo.NewMCPProxyRepo(m.gdb, nil, m.secrets), gwrepo.NewMCPProxyEndpointRepository(m.gdb),
		f.deployments, gateways, nil, nil, nil, nil, slog.New(slog.DiscardHandler), m.secrets,
		gwrepo.NewMCPProxyScopeRepository(m.gdb), nil, core, m.kind, m.core, nil)
	store := NewLLMTemplateStore()
	store.Load(resources.BuiltInLLMProviderTemplates)
	m.svc = NewArtifactImportService(m.gdb, gwrepo.NewArtifactRepo(m.gdb, m.secrets), f.deployments, gateways,
		uuidGatewayArtifacts, NewLLMProviderTemplateService(m.templates, store), m.providers, nil, m.mcp, m.core,
		nil, nil, nil)
	f.scopes = NewMCPProxyScopeService(gwrepo.NewMCPProxyScopeRepository(m.gdb), m.mcp.repo, noEnvironments, nil, m.mcp, slog.New(slog.DiscardHandler))
	return f
}

// importMCP imports the gateway's proxy deployed on g1 and returns it with its stored configuration column.
func (f *mcpGuardFixture) importMCP(t *testing.T) (*gwmodels.MCPProxy, string) {
	t.Helper()
	f.pushOK(t, f.g1, mcpItem(t, ImportStatusDeployed, importT0, "r1", "https://1.1.1.1/mcp", mcpKey))
	p := f.proxy(t)
	require.True(t, p.Imported())
	return p, f.storedMCPConfiguration(t, p.UUID)
}

// importProjectMCP imports the gateway's proxy into project, deployed on g1.
func (f *mcpGuardFixture) importProjectMCP(t *testing.T, project string) *gwmodels.MCPProxy {
	t.Helper()
	f.pushOK(t, f.g1, f.projectItem(t, mcpHandle, project, false, importT0, "r1"))
	p := f.proxy(t)
	require.True(t, p.Imported())
	require.NotNil(t, p.ProjectUUID)
	return p
}

func (f *mcpGuardFixture) storedMCPConfiguration(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var raw string
	require.NoError(t, f.gdb.Table(gwmodels.MCPProxy{}.TableName()).Where("id = ?", id).Pluck("configuration", &raw).Error)
	return raw
}

func (f *mcpGuardFixture) storedEndpoint(t *testing.T, p *gwmodels.MCPProxy) string {
	t.Helper()
	var raw string
	require.NoError(t, f.gdb.Table(gwmodels.MCPProxyEndpoint{}.TableName()).Where("id = ?", p.Endpoints[0].UUID).
		Pluck("configuration", &raw).Error)
	return raw
}

// pending counts the binding's rows with a render owed.
func (f *mcpGuardFixture) pending(t *testing.T, p *gwmodels.MCPProxy) int64 {
	t.Helper()
	return f.count(t, &gwmodels.DeploymentStatusRecord{}, "artifact_id = ? AND next_attempt_at IS NOT NULL", f.binding(t, p).ArtifactUUID)
}

// mcpDeployments counts the deployments of the proxy's binding.
func (f *mcpGuardFixture) mcpDeployments(t *testing.T, p *gwmodels.MCPProxy) int64 {
	t.Helper()
	return f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", f.binding(t, p).ArtifactUUID)
}

// mcpEdit is an update that changes the description and tries to change the endpoint, the context and the plans.
func (f *mcpGuardFixture) mcpEdit(description string) *gwmodels.MCPProxyDTO {
	echo := "***REDACTED***"
	return &gwmodels.MCPProxyDTO{
		ID: mcpHandle, Name: "Hijacked", Version: "v9.9", Description: &description,
		Context: ptr("/evil"),
		Endpoints: []gwmodels.MCPProxyEndpointDTO{{
			ID: "evil",
			Upstream: gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{
				URL:  "https://8.8.8.8/evil",
				Auth: &gwmodels.UpstreamAuth{Type: ptr("api-key"), Header: ptr("Authorization"), Value: &echo},
			}},
			Gateways: []string{f.g1.UUID.String()},
		}},
	}
}

func ptr[T any](v T) *T { return &v }

// mcpCreateRequest is a proxy of the handle the gateway pushes, with one endpoint pinned to g1.
func (f *mcpGuardFixture) mcpCreateRequest() *gwmodels.MCPProxyDTO {
	return &gwmodels.MCPProxyDTO{
		ID: mcpHandle, Name: "GitHub Tools in AMP", Version: "v1.0", Context: ptr("/github"),
		Endpoints: []gwmodels.MCPProxyEndpointDTO{{
			ID:       "primary",
			Upstream: gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "https://1.1.1.1/mcp"}},
			Gateways: []string{f.g1.UUID.String()},
		}},
	}
}

// controlMCP is a proxy AMP created and placed on g1, with the hub's recording of that cleared.
func (f *mcpGuardFixture) controlMCP(t *testing.T) *gwmodels.MCPProxy {
	t.Helper()
	_, err := f.mcp.Create(context.Background(), f.ouID, "me", f.mcpCreateRequest())
	require.NoError(t, err)
	p := f.proxy(t)
	require.False(t, p.Imported())
	rows, err := f.deployments.StatusRecordsFor(context.Background(), f.ouID, []uuid.UUID{f.binding(t, p).ArtifactUUID})
	require.NoError(t, err)
	require.NotEmpty(t, rows, "the binding is placed")
	require.NotEmpty(t, f.hub.published, "the placement is recorded")
	f.hub.published = nil
	return p
}

func TestUpdateImportedMCPKeepsEndpoints(t *testing.T) {
	f := newMCPGuardFixture(t)
	p, before := f.importMCP(t)
	endpointBefore := f.storedEndpoint(t, p)
	b := f.binding(t, p)
	rowBefore := f.bindingRow(t, f.g1.UUID, b.ArtifactUUID)
	deployments := f.mcpDeployments(t, p)
	// The plans of the request echo the stored set: none.
	req := f.mcpEdit("Edited in AMP")
	req.SubscriptionPlans = &[]string{}

	updated, err := f.mcp.Update(context.Background(), f.ouID, mcpHandle, req)

	require.NoError(t, err)
	assert.Equal(t, "Edited in AMP", *updated.Description)
	require.Len(t, updated.Endpoints, 1)
	assert.Equal(t, []string{f.g1.UUID.String()}, updated.Endpoints[0].Gateways, "the reply names the pushing gateway")
	assert.Equal(t, []string{f.g1.UUID.String()}, updated.Gateways)
	got := f.proxy(t)
	assert.Equal(t, "Edited in AMP", got.Description)
	assert.Equal(t, "GitHub Tools", got.Configuration.Name)
	assert.Equal(t, "v1.0", got.Configuration.Version)
	assert.JSONEq(t, before, f.storedMCPConfiguration(t, p.UUID), "the runtime is as the gateway pushed it")
	assert.JSONEq(t, endpointBefore, f.storedEndpoint(t, got))
	require.Len(t, got.Endpoints, 1)
	assert.Equal(t, p.Endpoints[0].UUID, got.Endpoints[0].UUID, "the endpoint row is kept")
	assert.Equal(t, b, f.binding(t, got), "the binding is kept")
	assert.True(t, got.Artifact.InCatalog)
	// The echoed redaction marker never replaces the credential the gateway pushed.
	secret, err := f.secrets.Get(context.Background(), f.ouID, gwsecret.MCPEndpoint(p.UUID, mcpImportEndpointHandle))
	require.NoError(t, err)
	assert.Equal(t, mcpKey, secret)
	assert.Equal(t, rowBefore.DeploymentID, f.bindingRow(t, f.g1.UUID, b.ArtifactUUID).DeploymentID)
	assert.Equal(t, deployments, f.mcpDeployments(t, got), "nothing was redeployed")
	assert.Zero(t, f.pending(t, got))
	assert.Empty(t, f.hub.published)
}

// The control: AMP's own proxy takes the same edit into its endpoints and is redeployed, so the unchanged state above
// is the guard's, and the recorder and the queue check can see what an import's edit must not cause.
func TestUpdateControlPlaneMCPTakesEndpointsAndRedeploys(t *testing.T) {
	f := newMCPGuardFixture(t)
	p := f.controlMCP(t)
	deployments := f.mcpDeployments(t, p)
	req := f.mcpEdit("Edited")
	req.ID = mcpHandle

	_, err := f.mcp.Update(context.Background(), f.ouID, mcpHandle, req)

	require.NoError(t, err)
	got := f.proxy(t)
	assert.Equal(t, "Hijacked", got.Configuration.Name)
	assert.Equal(t, "evil", got.Endpoints[0].Handle)
	assert.Greater(t, f.mcpDeployments(t, got), deployments, "the edit is redeployed")
	assert.NotEmpty(t, f.hub.published, "the redeploy is published")

	_, err = f.deployments.QueueRender(context.Background(), nil, f.ouID, f.binding(t, got).ArtifactUUID,
		[]uuid.UUID{f.g1.UUID}, "test", gwrepo.QueueScopePlaced)
	require.NoError(t, err)
	assert.NotZero(t, f.pending(t, got), "a render owed shows in the queue check")
}

func TestUpdateImportedMCPPlansRefused(t *testing.T) {
	f := newMCPGuardFixture(t)
	p, before := f.importMCP(t)
	// Stored plans, so that an echo in another order and a changed set can both be told from no change.
	cfg := p.Configuration
	cfg.SubscriptionPlans = []string{"gold", "silver"}
	require.NoError(t, f.gdb.Model(&gwmodels.MCPProxy{}).Where("id = ?", p.UUID).Update("configuration", dbx.JSON(cfg)).Error)
	stored := f.storedMCPConfiguration(t, p.UUID)
	require.NotEqual(t, before, stored)
	ctx := context.Background()
	plans := func(h ...string) *gwmodels.MCPProxyDTO {
		req := f.mcpEdit("Edited in AMP")
		req.SubscriptionPlans = &h
		return req
	}

	for name, req := range map[string]*gwmodels.MCPProxyDTO{
		"a new plan": plans("gold", "silver", "bronze"), "a dropped plan": plans("gold"), "none": plans(),
	} {
		_, err := f.mcp.Update(ctx, f.ouID, mcpHandle, req)
		require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly, name)
	}
	assert.Empty(t, f.proxy(t).Description, "a refused edit saves nothing")

	// The set echoed in another order, and a request that leaves the plans out, are plain saves.
	_, err := f.mcp.Update(ctx, f.ouID, mcpHandle, plans("silver", "gold"))
	require.NoError(t, err)
	_, err = f.mcp.Update(ctx, f.ouID, mcpHandle, f.mcpEdit("Again"))
	require.NoError(t, err)
	assert.Equal(t, "Again", f.proxy(t).Description)
	assert.JSONEq(t, stored, f.storedMCPConfiguration(t, p.UUID))
	assert.Empty(t, f.hub.published)
}

func TestDeleteImportedMCPWhileDeployed(t *testing.T) {
	f := newMCPGuardFixture(t)
	p, _ := f.importMCP(t)
	ctx := context.Background()
	b := f.binding(t, p)

	err := f.mcp.Delete(ctx, f.ouID, mcpHandle)
	require.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	f.proxy(t)

	// The gateway removing it frees it for deletion, which sends the gateways nothing.
	require.NoError(t, f.deployments.RecordImportRemoved(ctx, f.gdb, gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: f.ouID, ArtifactUUID: b.ArtifactUUID, Kind: gwmodels.KindMCPMapping},
		GatewayUUID: f.g1.UUID,
	}, importT0.Add(time.Minute)))
	require.NoError(t, f.mcp.Delete(ctx, f.ouID, mcpHandle))

	_, err = f.mcp.repo.GetByHandle(ctx, mcpHandle, f.ouID)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.Zero(t, f.count(t, &gwmodels.Artifact{}, "id = ?", b.ArtifactUUID), "the binding artifact went with it")
	assert.Empty(t, f.hub.published, "deleting an import tells no gateway")
}

// An imported project server has no project route, so the org route deletes it under the import rule: refused while
// a gateway runs it, then removed without a word to the gateways.
func TestDeleteImportedProjectMCPWhileDeployed(t *testing.T) {
	f := newMCPGuardFixture(t)
	p := f.importProjectMCP(t, "shop")
	ctx := context.Background()
	b := f.binding(t, p)

	require.ErrorIs(t, f.mcp.Delete(ctx, f.ouID, mcpHandle), gwerr.ErrArtifactDeployed)

	require.NoError(t, f.deployments.RecordImportRemoved(ctx, f.gdb, gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: f.ouID, ArtifactUUID: b.ArtifactUUID, Kind: gwmodels.KindMCPMapping},
		GatewayUUID: f.g1.UUID,
	}, importT0.Add(time.Minute)))
	require.NoError(t, f.mcp.Delete(ctx, f.ouID, mcpHandle))

	_, err := f.mcp.repo.GetByHandle(ctx, mcpHandle, f.ouID)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.Empty(t, f.hub.published, "deleting an import tells no gateway")
}

// The org route still never edits a project's server, imported or not.
func TestUpdateImportedProjectMCPIsProjectOwned(t *testing.T) {
	f := newMCPGuardFixture(t)
	p := f.importProjectMCP(t, "shop")

	_, err := f.mcp.Update(context.Background(), f.ouID, mcpHandle, f.mcpEdit("new"))

	require.ErrorIs(t, err, gwerr.ErrMCPProxyProjectOwned)
	assert.Equal(t, p.Description, f.proxy(t).Description)
}

// The recorder does see the delete of a proxy AMP created, so the empty recording above means something.
func TestDeleteControlPlaneMCPPublishesEvent(t *testing.T) {
	f := newMCPGuardFixture(t)
	f.controlMCP(t)

	require.NoError(t, f.mcp.Delete(context.Background(), f.ouID, mcpHandle))

	assert.NotEmpty(t, f.hub.published, "deleting a placed proxy of AMP's is published")
}

// watchedMCPDeployments counts the status-row locks taken and, once, records the artifacts as deployed right after the
// first status read, as a push landing between a check and the delete that follows it would.
type watchedMCPDeployments struct {
	gwrepo.DeploymentRepository
	gdb      *gorm.DB
	locks    int
	flipOnce bool
}

func (w *watchedMCPDeployments) StatusRecordsFor(ctx context.Context, ouID string, ids []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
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

func (w *watchedMCPDeployments) LockStatusRows(ctx context.Context, tx *gorm.DB, ouID string, ids []uuid.UUID) error {
	w.locks++
	return w.DeploymentRepository.LockStatusRows(ctx, tx, ouID, ids)
}

func (w *watchedMCPDeployments) WithTx(tx *gorm.DB) gwrepo.DeploymentRepository {
	return &watchedMCPDeployments{DeploymentRepository: w.DeploymentRepository.WithTx(tx), gdb: w.gdb, flipOnce: w.flipOnce}
}

// A push that lands after the early check is caught by the check made under the status-row lock in the delete itself.
func TestDeleteImportedMCPRechecksInsideTheDelete(t *testing.T) {
	f := newMCPGuardFixture(t)
	p, _ := f.importMCP(t)
	ctx := context.Background()
	b := f.binding(t, p)
	removed := func(at time.Duration) {
		require.NoError(t, f.deployments.RecordImportRemoved(ctx, f.gdb, gwmodels.Placement{
			ArtifactRef: gwmodels.ArtifactRef{OUID: f.ouID, ArtifactUUID: b.ArtifactUUID, Kind: gwmodels.KindMCPMapping},
			GatewayUUID: f.g1.UUID,
		}, importT0.Add(at)))
	}
	removed(time.Minute)
	w := &watchedMCPDeployments{DeploymentRepository: f.deployments, gdb: f.gdb, flipOnce: true}
	f.mcp.deploymentRepo = w

	err := f.mcp.Delete(ctx, f.ouID, mcpHandle)

	require.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	assert.Equal(t, 1, w.locks)
	f.proxy(t)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, f.bindingRow(t, f.g1.UUID, b.ArtifactUUID).Status)
	assert.Empty(t, f.hub.published)

	// The refused delete left the proxy usable: once the gateway removes it again, the delete goes through.
	removed(2 * time.Minute)
	require.NoError(t, f.mcp.Delete(ctx, f.ouID, mcpHandle))
	assert.Equal(t, 2, w.locks)
}

// Only an import takes the lock: AMP's own proxies delete as before.
func TestDeleteControlPlaneMCPTakesNoStatusRowLock(t *testing.T) {
	f := newMCPGuardFixture(t)
	f.controlMCP(t)
	w := &watchedMCPDeployments{DeploymentRepository: f.deployments, gdb: f.gdb}
	f.mcp.deploymentRepo = w

	require.NoError(t, f.mcp.Delete(context.Background(), f.ouID, mcpHandle))

	assert.Zero(t, w.locks)
}

// mcpReadsAs serves the unlocked reads with the given origin, as a read made before the handle changed hands would.
type mcpReadsAs struct {
	gwrepo.MCPProxyRepository
	origin string
}

func (r mcpReadsAs) GetByHandle(ctx context.Context, handle, orgUUID string) (*gwmodels.MCPProxy, error) {
	p, err := r.MCPProxyRepository.GetByHandle(ctx, handle, orgUUID)
	if p != nil && p.Artifact != nil {
		p.Artifact.Origin = r.origin
	}
	return p, err
}

// An import replaced by AMP's own proxy after the unlocked check is updated as AMP's: the whole edit is saved.
func TestUpdateOfAReplacedImportSavesTheWholeEdit(t *testing.T) {
	f := newMCPGuardFixture(t)
	f.controlMCP(t)
	f.mcp.repo = mcpReadsAs{MCPProxyRepository: f.mcp.repo, origin: gwmodels.OriginGatewayAPI}

	_, err := f.mcp.Update(context.Background(), f.ouID, mcpHandle, f.mcpEdit("Edited"))

	require.NoError(t, err)
	got := f.proxy(t)
	assert.Equal(t, "Hijacked", got.Configuration.Name, "not only the description")
	assert.Equal(t, "evil", got.Endpoints[0].Handle)
}

// failingMCPDelete fails the proxy row's delete, as a reference committed after the in-use check would.
type failingMCPDelete struct{ gwrepo.MCPProxyRepository }

func (failingMCPDelete) Delete(context.Context, *gorm.DB, string, string) error {
	return gwerr.ErrMCPProxyHasMappings
}

// A failed proxy delete keeps the import's bindings, which share its transaction.
func TestDeleteImportedMCPKeepsBindingsWhenTheProxyDeleteFails(t *testing.T) {
	f := newMCPGuardFixture(t)
	p, _ := f.importMCP(t)
	ctx := context.Background()
	b := f.binding(t, p)
	require.NoError(t, f.deployments.RecordImportRemoved(ctx, f.gdb, gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: f.ouID, ArtifactUUID: b.ArtifactUUID, Kind: gwmodels.KindMCPMapping},
		GatewayUUID: f.g1.UUID,
	}, importT0.Add(time.Minute)))
	repo := f.mcp.repo
	f.mcp.repo = failingMCPDelete{MCPProxyRepository: repo}

	err := f.mcp.Delete(ctx, f.ouID, mcpHandle)

	require.ErrorIs(t, err, gwerr.ErrMCPProxyHasMappings)
	assert.EqualValues(t, 1, f.count(t, &gwmodels.Artifact{}, "id = ?", b.ArtifactUUID), "the binding is kept")
	assert.Equal(t, b, f.binding(t, f.proxy(t)))

	// The control: the same delete goes through once the proxy row can go.
	f.mcp.repo = repo
	require.NoError(t, f.mcp.Delete(ctx, f.ouID, mcpHandle))
	assert.Zero(t, f.count(t, &gwmodels.Artifact{}, "id = ?", b.ArtifactUUID))
}

func TestScopeOnImportedMCPIs403(t *testing.T) {
	f := newMCPGuardFixture(t)
	p, _ := f.importMCP(t)
	ctx := context.Background()
	scopes := gwrepo.NewMCPProxyScopeRepository(f.gdb)
	require.NoError(t, scopes.Create(ctx, &gwmodels.MCPProxyScope{MCPProxyUUID: p.UUID, Action: "read", Tools: []string{}}))
	deployments := f.mcpDeployments(t, p)

	_, err := f.scopes.Create(ctx, f.ouID, mcpHandle, gwmodels.MCPProxyScopeInput{Action: "write"})
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	desc := "changed"
	_, err = f.scopes.Update(ctx, f.ouID, mcpHandle, "read", gwmodels.MCPProxyScopeUpdateInput{Description: &desc})
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	require.ErrorIs(t, f.scopes.Delete(ctx, f.ouID, mcpHandle, "read"), gwerr.ErrArtifactReadOnly)

	list, err := scopes.ListByProxy(ctx, p.UUID)
	require.NoError(t, err)
	require.Len(t, list, 1, "no scope was added or deleted")
	assert.Empty(t, list[0].Description)
	assert.Zero(t, f.pending(t, p), "no render was queued")
	assert.Equal(t, deployments, f.mcpDeployments(t, p), "nothing was re-rendered")
	assert.Empty(t, f.hub.published)
}

// The control: the same scope calls on a proxy AMP created are saved and re-render its binding, which the recorder and
// the deployment count see, so the refusals above and their empty recording mean something.
func TestScopeOnControlPlaneMCPIsSavedAndRerendered(t *testing.T) {
	f := newMCPGuardFixture(t)
	p := f.controlMCP(t)
	ctx := context.Background()
	deployments := f.mcpDeployments(t, p)

	_, err := f.scopes.Create(ctx, f.ouID, mcpHandle, gwmodels.MCPProxyScopeInput{Action: "read"})
	require.NoError(t, err)
	assert.Greater(t, f.mcpDeployments(t, p), deployments, "a scope change re-renders the binding")
	assert.NotEmpty(t, f.hub.published, "and the gateway is told")
	desc := "changed"
	_, err = f.scopes.Update(ctx, f.ouID, mcpHandle, "read", gwmodels.MCPProxyScopeUpdateInput{Description: &desc})
	require.NoError(t, err)
	got, err := gwrepo.NewMCPProxyScopeRepository(f.gdb).Get(ctx, p.UUID, "read")
	require.NoError(t, err)
	assert.Equal(t, "changed", got.Description)
	require.NoError(t, f.scopes.Delete(ctx, f.ouID, mcpHandle, "read"))
}

// A handle another kind already holds is a clash, not a server error.
func TestCreateMCPOverProviderHandleIs409(t *testing.T) {
	f := newMCPGuardFixture(t)
	f.pushOK(t, f.g1, providerItem(t, ImportStatusDeployed, importT0, "r1", "https://generativelanguage.googleapis.com"))
	req := f.mcpCreateRequest()
	req.ID = "gemini-on-gw"

	_, err := f.mcp.Create(context.Background(), f.ouID, "me", req)

	require.ErrorIs(t, err, gwerr.ErrMCPProxyExists)
}
