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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

// proxyGuardFixture is the proxy import fixture with the proxy services over the same organization, publishing to a
// recorded event hub.
type proxyGuardFixture struct {
	*proxyImportFixture
	hub         *recordingEventHub
	deployments gwrepo.DeploymentRepository
	proxySvc    *LLMProxyService
	deploySvc   *LLMProxyDeploymentService
	// build makes a deployment service over the same wiring that reads the placement through deployments.
	build func(deployments gwrepo.DeploymentRepository) *LLMProxyDeploymentService
}

func newProxyGuardFixture(t *testing.T) *proxyGuardFixture {
	t.Helper()
	k := newProxyImportFixture(t)
	f := &proxyGuardFixture{proxyImportFixture: k, hub: &recordingEventHub{}, deployments: gwrepo.NewDeploymentRepo(k.gdb)}
	gateways := gwrepo.NewGatewayRepo(k.gdb)
	kind := NewLLMProxyKind(k.gdb, gateways, f.deployments)
	core := reconcile.NewCore(k.gdb, f.deployments, f.hub, reconcile.Kinds{NewLLMProviderKind(k.gdb), kind},
		reconcile.Config{}, slog.New(slog.DiscardHandler))
	f.proxySvc = NewLLMProxyService(k.proxies, k.providers)
	f.build = func(deployments gwrepo.DeploymentRepository) *LLMProxyDeploymentService {
		return NewLLMProxyDeploymentService(NewTxRunner(k.gdb), deployments, k.proxies, k.providers, gateways, nil, core, kind)
	}
	f.deploySvc = f.build(f.deployments)
	return f
}

// importProxy imports shop-proxy deployed on g1 and returns it with its configuration column as stored.
func (f *proxyGuardFixture) importProxy(t *testing.T) (*gwmodels.LLMProxy, string) {
	t.Helper()
	f.pushOK(t, f.g1, f.proxyItem(t, "shop", false, proxyKey, ImportStatusDeployed, importT0, "r1"))
	p := f.proxy(t)
	require.True(t, p.Imported())
	return p, f.storedProxyConfiguration(t, p.UUID)
}

func (f *proxyGuardFixture) storedProxyConfiguration(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var raw string
	require.NoError(t, f.gdb.Table(gwmodels.LLMProxy{}.TableName()).Where("id = ?", id).Pluck("configuration", &raw).Error)
	return raw
}

func (f *proxyGuardFixture) pending(t *testing.T, p *gwmodels.LLMProxy) int64 {
	t.Helper()
	return f.count(t, &gwmodels.DeploymentStatusRecord{}, "artifact_id = ? AND next_attempt_at IS NOT NULL", p.UUID)
}

// proxyEdit is an update that changes the description and tries to change the OpenAPI spec and the runtime.
func proxyEdit(description string) *gwmodels.LLMProxy {
	context := "/evil"
	return &gwmodels.LLMProxy{
		Description:  description,
		OpenAPISpec:  "openapi: 3.1.0",
		ProviderUUID: uuid.New(),
		Configuration: gwmodels.LLMProxyConfig{
			Name: "Hijacked", Version: "v9.9", Context: &context, Provider: uuid.NewString(),
			Policies: []gwmodels.LLMPolicy{{Name: "extra", Version: "v1.0.0"}},
		},
	}
}

// controlProxy is a proxy AMP created over the imported provider and placed on g1, with the hub's recording of that
// cleared.
func (f *proxyGuardFixture) controlProxy(t *testing.T) *gwmodels.LLMProxy {
	t.Helper()
	provider := f.provider(t, f.providerHandle)
	created, err := f.proxySvc.Create(context.Background(), f.ouID, "me", &gwmodels.LLMProxy{
		ProjectUUID:   f.shop,
		Configuration: gwmodels.LLMProxyConfig{Name: "cp-" + uuid.NewString()[:8], Version: "v1", Provider: provider.UUID.String()},
	})
	require.NoError(t, err)
	require.False(t, created.Imported())
	_, _, err = f.deploySvc.SyncPlacement(context.Background(), created.Handle, f.ouID, []string{f.g1.UUID.String()})
	require.NoError(t, err)
	require.NotEmpty(t, f.hub.published, "the placement is recorded")
	f.hub.published = nil
	return created
}

func TestUpdateImportedProxySavesOnlyTheDescription(t *testing.T) {
	f := newProxyGuardFixture(t)
	p, before := f.importProxy(t)
	rowBefore := f.proxyStatusRow(t, f.g1, p)

	updated, err := f.proxySvc.Update(p.Handle, f.ouID, proxyEdit("Edited in AMP"))

	require.NoError(t, err)
	assert.Equal(t, "Edited in AMP", updated.Description)
	got := f.proxy(t)
	assert.Equal(t, "Edited in AMP", got.Description)
	assert.Equal(t, p.OpenAPISpec, got.OpenAPISpec)
	assert.Equal(t, p.ProviderUUID, got.ProviderUUID)
	assert.Equal(t, "Shop", got.Configuration.Name)
	assert.JSONEq(t, before, f.storedProxyConfiguration(t, p.UUID), "the runtime is as the gateway pushed it")
	assert.Equal(t, rowBefore.DeploymentID, f.proxyStatusRow(t, f.g1, p).DeploymentID)
	assert.Equal(t, int64(1), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", p.UUID))
	assert.Empty(t, f.hub.published)
}

// racyProxies runs hook once, right after the first GetByID returns, as a write landing between a read and the write
// that follows it would.
type racyProxies struct {
	gwrepo.LLMProxyRepository
	hook func()
}

func (r *racyProxies) GetByID(id, ouID string) (*gwmodels.LLMProxy, error) {
	p, err := r.LLMProxyRepository.GetByID(id, ouID)
	if hook := r.hook; hook != nil {
		r.hook = nil
		hook()
	}
	return p, err
}

// A push that commits between an AMP edit's read and its write keeps the runtime it wrote; the edit saves only the
// description.
func TestUpdateImportedProxyKeepsANewerPush(t *testing.T) {
	f := newProxyGuardFixture(t)
	p, _ := f.importProxy(t)
	var pushed string
	proxies := &racyProxies{LLMProxyRepository: f.proxies, hook: func() {
		newer := f.proxyItem(t, "shop", false, proxyKey, ImportStatusDeployed, importT0.Add(time.Hour), "r2")
		var cfg map[string]any
		require.NoError(t, json.Unmarshal(newer.Configuration, &cfg))
		cfg["spec"].(map[string]any)["vhost"] = "newer.example.com"
		raw, err := json.Marshal(cfg)
		require.NoError(t, err)
		newer.Configuration = raw
		f.pushOK(t, f.g1, newer)
		pushed = f.storedProxyConfiguration(t, p.UUID)
	}}

	updated, err := NewLLMProxyService(proxies, f.providers).Update(p.Handle, f.ouID, proxyEdit("Edited in AMP"))

	require.NoError(t, err)
	require.NotEmpty(t, pushed, "the push ran between the read and the write")
	assert.Equal(t, "Edited in AMP", updated.Description)
	got := f.proxy(t)
	assert.Equal(t, "Edited in AMP", got.Description)
	assert.Equal(t, "newer.example.com", *got.Configuration.Vhost)
	assert.JSONEq(t, pushed, f.storedProxyConfiguration(t, p.UUID), "the runtime is the newer push's")
}

// A client that echoes the redaction marker back must not replace the credential the gateway pushed.
func TestUpdateImportedProxyRedactedEchoKeepsCredential(t *testing.T) {
	f := newProxyGuardFixture(t)
	p, before := f.importProxy(t)
	echo := "***REDACTED***"
	up := proxyEdit("Edited in AMP")
	up.Configuration.UpstreamAuth = &gwmodels.UpstreamAuth{Value: &echo}

	_, err := f.proxySvc.Update(p.Handle, f.ouID, up)

	require.NoError(t, err)
	secret, err := f.secrets.Get(context.Background(), f.ouID, gwsecret.LLMProxy(p.UUID))
	require.NoError(t, err)
	assert.Equal(t, proxyKey, secret)
	assert.JSONEq(t, before, f.storedProxyConfiguration(t, p.UUID))
}

// The control: AMP's own proxy takes the same edit into its runtime, so the equal configuration above is the guard's.
func TestUpdateControlPlaneProxyTakesRuntime(t *testing.T) {
	f := newProxyGuardFixture(t)
	p := f.controlProxy(t)
	up := proxyEdit("Edited")
	up.ProviderUUID = p.ProviderUUID
	up.Configuration.Provider = p.ProviderUUID.String()

	_, err := f.proxySvc.Update(p.Handle, f.ouID, up)

	require.NoError(t, err)
	got, err := f.proxies.GetByID(p.Handle, f.ouID)
	require.NoError(t, err)
	assert.Equal(t, "Hijacked", got.Configuration.Name)
	require.NotNil(t, got.Configuration.Context)
	assert.Equal(t, "/evil", *got.Configuration.Context)
}

func TestUpdateImportedProxyPlacementChangeIs403(t *testing.T) {
	f := newProxyGuardFixture(t)
	p, _ := f.importProxy(t)
	ctx := context.Background()
	g1, g2 := f.g1.UUID.String(), f.g2.UUID.String()

	require.ErrorIs(t, f.deploySvc.RequireImportPlacement(ctx, f.ouID, p, []string{g1, g2}), gwerr.ErrArtifactReadOnly)
	require.ErrorIs(t, f.deploySvc.RequireImportPlacement(ctx, f.ouID, p, []string{}), gwerr.ErrArtifactReadOnly)
	// The placement echoed back, in any order and with a repeat, is not a change.
	require.NoError(t, f.deploySvc.RequireImportPlacement(ctx, f.ouID, p, []string{g1, g1}))
	require.NoError(t, f.deploySvc.RequireImportPlacement(ctx, f.ouID, p, []string{strings.ToUpper(g1)}),
		"an upper-case echo is the same gateway")

	_, _, err := f.deploySvc.SyncPlacement(ctx, p.Handle, f.ouID, []string{g2})
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	assert.Nil(t, f.proxyStatusRow(t, f.g2, p))
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, f.proxyStatusRow(t, f.g1, p).Status)
	assert.Empty(t, f.hub.published)
}

// The same recorder and queue check see what an import's placement change must not cause: the events of a
// control_plane proxy's placement change, and a render owed to a gateway.
func TestControlPlaneProxyChangesAreRecordedAndQueued(t *testing.T) {
	f := newProxyGuardFixture(t)
	ctx := context.Background()
	p := f.controlProxy(t)
	require.Zero(t, f.pending(t, p))

	_, _, err := f.deploySvc.SyncPlacement(ctx, p.Handle, f.ouID, []string{f.g2.UUID.String()})
	require.NoError(t, err)
	assert.NotEmpty(t, f.hub.published, "the placement change is published")

	_, err = f.deployments.QueueRender(ctx, nil, f.ouID, p.UUID, []uuid.UUID{f.g2.UUID}, "test", gwrepo.QueueScopePlaced)
	require.NoError(t, err)
	assert.NotZero(t, f.pending(t, p), "a render owed shows in the queue check")
}

func TestRestoreImportedProxyRefused(t *testing.T) {
	f := newProxyGuardFixture(t)
	p, _ := f.importProxy(t)
	d := f.rowDeployment(t, f.proxyStatusRow(t, f.g1, p))

	_, err := f.deploySvc.RestoreLLMProxyDeployment(p.Handle, d.DeploymentID.String(), f.g1.UUID.String(), f.ouID)
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)

	_, err = f.deploySvc.UndeployLLMProxyDeployment(context.Background(), p.Handle, d.DeploymentID.String(), f.g1.UUID.String(), f.ouID)
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)

	assert.Equal(t, gwmodels.DeploymentStatusDeployed, f.proxyStatusRow(t, f.g1, p).Status)
	assert.Empty(t, f.hub.published)
}

// The recorder does see the restore and undeploy of a proxy AMP created, so the empty recording above means something.
func TestRestoreAndUndeployControlPlaneProxyArePublished(t *testing.T) {
	f := newProxyGuardFixture(t)
	p := f.controlProxy(t)
	first := f.rowDeployment(t, f.proxyStatusRow(t, f.g1, p))
	g1 := f.g1.UUID.String()

	_, err := f.deploySvc.UndeployLLMProxyDeployment(context.Background(), p.Handle, first.DeploymentID.String(), g1, f.ouID)
	require.NoError(t, err)
	assert.NotEmpty(t, f.hub.published, "an undeploy is published")
	f.hub.published = nil

	_, err = f.deploySvc.RestoreLLMProxyDeployment(p.Handle, first.DeploymentID.String(), g1, f.ouID)
	require.NoError(t, err)
	assert.NotEmpty(t, f.hub.published, "a restore is published")
}

func TestDeleteImportedProxyWhileDeployed(t *testing.T) {
	f := newProxyGuardFixture(t)
	p, _ := f.importProxy(t)
	ctx := context.Background()

	err := f.proxySvc.DeleteInProject(ctx, p.Handle, f.ouID, p.ProjectUUID.String(), f.deploySvc)
	require.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	f.proxy(t)

	// The gateway removing it frees it for deletion, which sends the gateways nothing.
	require.NoError(t, f.deployments.RecordImportRemoved(ctx, f.gdb, gwmodels.Placement{
		ArtifactRef: proxyRef(f.ouID, p.UUID, p.Handle), GatewayUUID: f.g1.UUID,
	}, importT0.Add(time.Minute)))
	require.NoError(t, f.proxySvc.DeleteInProject(ctx, p.Handle, f.ouID, p.ProjectUUID.String(), f.deploySvc))

	_, err = f.proxies.GetByID(p.Handle, f.ouID)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.Empty(t, f.hub.published, "deleting an import tells no gateway")
}

// The recorder does see the delete of a proxy AMP created, so the empty recording above means something.
func TestDeleteControlPlaneProxyPublishesEvent(t *testing.T) {
	f := newProxyGuardFixture(t)
	p := f.controlProxy(t)

	require.NoError(t, f.proxySvc.DeleteInProject(context.Background(), p.Handle, f.ouID, p.ProjectUUID.String(), f.deploySvc))

	var types []string
	for _, evt := range f.hub.published {
		types = append(types, string(evt.EventType))
	}
	assert.Contains(t, types, "llmproxy.deleted")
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

// watchedDeploySvc is the deployment service reading the placement through w.
func (f *proxyGuardFixture) watchedDeploySvc(w *watchedProxyDeployments) *LLMProxyDeploymentService {
	return f.build(w)
}

// A push that lands after the early check is caught by the check made under the status-row lock in the delete itself.
func TestDeleteImportedProxyRechecksInsideTheDelete(t *testing.T) {
	f := newProxyGuardFixture(t)
	p, _ := f.importProxy(t)
	ctx := context.Background()
	require.NoError(t, f.deployments.RecordImportRemoved(ctx, f.gdb, gwmodels.Placement{
		ArtifactRef: proxyRef(f.ouID, p.UUID, p.Handle), GatewayUUID: f.g1.UUID,
	}, importT0.Add(time.Minute)))
	w := &watchedProxyDeployments{DeploymentRepository: f.deployments, gdb: f.gdb, flipOnce: true}
	svc := f.watchedDeploySvc(w)

	err := f.proxySvc.DeleteInProject(ctx, p.Handle, f.ouID, p.ProjectUUID.String(), svc)

	require.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	assert.Equal(t, 1, w.locks)
	f.proxy(t)
	assert.Empty(t, f.hub.published)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, f.proxyStatusRow(t, f.g1, p).Status)

	// The refused delete left the proxy usable: once the gateway removes it again, the delete goes through.
	require.NoError(t, f.deployments.RecordImportRemoved(ctx, f.gdb, gwmodels.Placement{
		ArtifactRef: proxyRef(f.ouID, p.UUID, p.Handle), GatewayUUID: f.g1.UUID,
	}, importT0.Add(2*time.Minute)))
	require.NoError(t, f.proxySvc.DeleteInProject(ctx, p.Handle, f.ouID, p.ProjectUUID.String(), svc))
	assert.Equal(t, 2, w.locks)
}

// Only an import takes the lock: AMP's own proxies delete as before.
func TestDeleteControlPlaneProxyTakesNoStatusRowLock(t *testing.T) {
	f := newProxyGuardFixture(t)
	p := f.controlProxy(t)
	w := &watchedProxyDeployments{DeploymentRepository: f.deployments, gdb: f.gdb}

	require.NoError(t, f.proxySvc.DeleteInProject(context.Background(), p.Handle, f.ouID, p.ProjectUUID.String(), f.watchedDeploySvc(w)))

	assert.Zero(t, w.locks)
}

// A handle another kind already holds is a clash, not a server error.
func TestCreateProxyOverProviderHandleIs409(t *testing.T) {
	f := newProxyGuardFixture(t)
	provider := f.provider(t, f.providerHandle)

	_, err := f.proxySvc.Create(context.Background(), f.ouID, "me", &gwmodels.LLMProxy{
		ProjectUUID:   f.shop,
		Configuration: gwmodels.LLMProxyConfig{Name: f.providerHandle, Version: "v1", Provider: provider.UUID.String()},
	})

	require.ErrorIs(t, err, gwerr.ErrLLMProxyExists)
}
