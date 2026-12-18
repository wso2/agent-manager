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

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

// providerFixture is an org with one egress gateway and the provider services over the real repositories.
type providerFixture struct {
	sync       *syncFixture
	hub        *recordingEventHub
	core       *gwtest.Core
	providers  *LLMProviderService
	deployment *LLMProviderDeploymentService
}

func newProviderFixture(t *testing.T) *providerFixture {
	t.Helper()
	f := &providerFixture{sync: newSyncFixture(t), hub: &recordingEventHub{}, core: &gwtest.Core{}}
	gormDB := db.GetDB()
	core := reconcile.NewCore(gormDB, f.sync.repo, f.hub, reconcile.Kinds{NewLLMProviderKind(gormDB, f.core)}, reconcile.Config{},
		slog.New(slog.DiscardHandler))
	gateways := gwrepo.NewGatewayRepo(gormDB)
	providerRepo := gwrepo.NewLLMProviderRepo(gormDB, f.core)
	f.deployment = NewLLMProviderDeploymentService(NewTxRunner(gormDB), f.sync.repo, providerRepo, gateways, nil, core)
	f.providers = NewLLMProviderService(gormDB, providerRepo, nil, nil, gateways, f.sync.repo, nil, nil, nil)
	return f
}

// newProvider gives the core a provider with the golden provider's gateway config, which the gateway keeps no config
// of yet, and returns it as the gateway reads it.
func (f *providerFixture) newProvider(t *testing.T) *gwmodels.LLMProvider {
	t.Helper()
	golden := goldenProvider()
	handle := "p-" + uuid.NewString()[:8]
	id := uuid.Must(uuid.NewV7())
	f.core.AddLLMProvider(f.sync.ouID, modkit.LLMProvider{
		ID: id.String(), Handle: handle, DisplayName: "Provider " + handle, Template: "openai",
		Main: &modkit.Upstream{URL: "https://api.openai.com/v1", AuthType: "api-key", AuthHeader: "Authorization"},
	}, "Bearer sk-test")
	t.Cleanup(func() {
		db.GetDB().Exec(`DELETE FROM mod_ai_gateway_artifacts WHERE id = ?`, id)
		db.GetDB().Exec(`DELETE FROM mod_ai_gateway_llm_provider_teardowns WHERE provider_id = ?`, id)
	})
	provider, err := f.providers.Get(context.Background(), id.String(), f.sync.ouID)
	require.NoError(t, err)
	golden.Configuration.Handle, golden.Configuration.Name = provider.Configuration.Handle, provider.Configuration.Name
	golden.Configuration.Upstream = provider.Configuration.Upstream
	provider.Configuration = golden.Configuration
	return provider
}

func (f *providerFixture) artifactCount(t *testing.T, id uuid.UUID) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Table("mod_ai_gateway_artifacts").Where("id = ? AND org_id = ?", id, f.sync.ouID).Count(&n).Error)
	return n
}

// Saving a provider's gateway config with a gateway deploys it there; the deployment holds the gateway config
// only.
func TestGatewayConfigSaveDeploysTheProvider(t *testing.T) {
	f := newProviderFixture(t)
	provider := f.newProvider(t)

	got, err := f.providers.UpdateAndSync(context.Background(), provider.UUID.String(), f.sync.ouID, provider,
		[]string{f.sync.gateway.String()}, f.deployment)

	require.NoError(t, err)
	require.Len(t, got.Deployments, 1)
	assert.True(t, got.Deployments[0].Success)
	assert.Equal(t, int64(1), f.artifactCount(t, provider.UUID))
	p := gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: provider.UUID, Kind: gwmodels.KindLLMProvider},
		GatewayUUID: f.sync.gateway,
	}
	row, err := f.sync.repo.GetStatusRecord(context.Background(), p)
	require.NoError(t, err)
	require.NotNil(t, row)
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, row.Status)
	pulled, err := f.sync.repo.GetPullable(context.Background(), f.sync.ouID, provider.UUID, f.sync.gateway.String())
	require.NoError(t, err)
	assert.Contains(t, string(pulled.Content), "name: "+provider.Configuration.Handle)
	assert.NotContains(t, string(pulled.Content), "upstream:", "the deployment keeps the gateway config only")
	require.Len(t, f.hub.published, 1)
	assert.Equal(t, "llmprovider.deployed", string(f.hub.published[0].EventType))
}

// A deleted provider's finalize hook removes its artifact and records its gateways; the teardown sends the delete
// event there and removes itself.
func TestProviderTeardownDropsItFromItsGateways(t *testing.T) {
	f := newProviderFixture(t)
	provider := f.newProvider(t)
	_, err := f.providers.UpdateAndSync(context.Background(), provider.UUID.String(), f.sync.ouID, provider,
		[]string{f.sync.gateway.String()}, f.deployment)
	require.NoError(t, err)

	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		return RecordLLMProviderTeardown(context.Background(), tx, f.sync.ouID, provider.UUID.String())
	}))
	assert.Zero(t, f.artifactCount(t, provider.UUID), "the finalize hook removes the artifact")
	pending := gwmodels.PendingKeyRevocation{OrgID: f.sync.ouID, ProviderUUID: provider.UUID, KeyName: "agent-proxy-aaaa1111"}
	require.NoError(t, db.GetDB().Create(&pending).Error)

	require.NoError(t, f.deployment.TeardownLLMProvider(context.Background(), provider.UUID.String()))
	var pendingLeft int64
	require.NoError(t, db.GetDB().Model(&gwmodels.PendingKeyRevocation{}).Where("provider_id = ?", provider.UUID).
		Count(&pendingLeft).Error)
	assert.Zero(t, pendingLeft, "keys pending revocation on the provider go with it")
	last := f.hub.published[len(f.hub.published)-1]
	assert.Equal(t, "llmprovider.deleted", string(last.EventType))
	assert.Equal(t, f.sync.gateway.String(), last.GatewayID)
	assert.Equal(t, provider.UUID.String(), last.EntityID)
	var left int64
	require.NoError(t, db.GetDB().Model(&LLMProviderTeardown{}).Where("provider_id = ?", provider.UUID).Count(&left).Error)
	assert.Zero(t, left, "a done teardown is removed")
	require.NoError(t, f.deployment.TeardownLLMProvider(context.Background(), provider.UUID.String()), "a redelivery is a no-op")
}

// A teardown reaches every active gateway of the org, not just the gateways the artifact's rows name. The events go
// in gateway order. A provider the gateway kept no config of has nothing to tear down.
func TestTeardownReachesEveryActiveGatewayOfTheOrg(t *testing.T) {
	f := newProviderFixture(t)
	other := f.sync.seedGateway(t, f.sync.ouID)
	inactive := f.sync.seedGateway(t, f.sync.ouID)
	require.NoError(t, db.GetDB().Exec(`UPDATE mod_ai_gateway_gateways SET is_active = ? WHERE id = ?`, false, inactive).Error)
	provider := f.newProvider(t)
	_, err := f.providers.SaveGatewayConfig(context.Background(), provider.UUID.String(), f.sync.ouID, provider)
	require.NoError(t, err)
	unconfigured := f.newProvider(t)

	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := RecordLLMProviderTeardown(context.Background(), tx, f.sync.ouID, unconfigured.UUID.String()); err != nil {
			return err
		}
		return RecordLLMProviderTeardown(context.Background(), tx, f.sync.ouID, provider.UUID.String())
	}))
	require.NoError(t, f.deployment.TeardownLLMProvider(context.Background(), unconfigured.UUID.String()))
	assert.Empty(t, f.hub.published, "nothing to tear down")
	require.NoError(t, f.deployment.TeardownLLMProvider(context.Background(), provider.UUID.String()))

	var addressed []string
	for _, evt := range f.hub.published {
		require.Equal(t, "llmprovider.deleted", string(evt.EventType))
		addressed = append(addressed, evt.GatewayID)
	}
	want := []string{f.sync.gateway.String(), other.String()}
	slices.Sort(want)
	assert.Equal(t, want, addressed)
}

// queuedProviderKind is the provider kind left to the worker, so the reason a redeploy is owed stays on the row.
type queuedProviderKind struct{ *LLMProviderKind }

func (queuedProviderKind) RendersInline() bool { return false }

// A provider change redeploys it with a reason that holds whatever changed, not only its upstream.
func TestProviderChangeOwesARedeployWithItsReason(t *testing.T) {
	f := newProviderFixture(t)
	provider := f.newProvider(t)
	_, err := f.providers.UpdateAndSync(context.Background(), provider.UUID.String(), f.sync.ouID, provider,
		[]string{f.sync.gateway.String()}, f.deployment)
	require.NoError(t, err)

	gormDB := db.GetDB()
	queued := reconcile.NewCore(gormDB, f.sync.repo, f.hub,
		reconcile.Kinds{queuedProviderKind{NewLLMProviderKind(gormDB, f.core)}}, reconcile.Config{}, slog.New(slog.DiscardHandler))
	redeploy := NewLLMProviderDeploymentService(NewTxRunner(gormDB), f.sync.repo, gwrepo.NewLLMProviderRepo(gormDB, f.core),
		gwrepo.NewGatewayRepo(gormDB), nil, queued)
	require.NoError(t, redeploy.RedeployLLMProvider(context.Background(), f.sync.ouID, provider.UUID.String()))

	row, err := f.sync.repo.GetStatusRecord(context.Background(), gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: provider.UUID, Kind: gwmodels.KindLLMProvider},
		GatewayUUID: f.sync.gateway,
	})
	require.NoError(t, err)
	require.NotNil(t, row)
	assert.Equal(t, "the LLM provider changed", row.RenderReason)
}
