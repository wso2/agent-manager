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
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

// modelPlacementFixture is the provider fixture plus a Model deployment service over the same core and repositories.
type modelPlacementFixture struct {
	*providerFixture
	models *ModelDeploymentService
}

func newModelPlacementFixture(t *testing.T) *modelPlacementFixture {
	t.Helper()
	f := &modelPlacementFixture{providerFixture: newProviderFixture(t)}
	gormDB := db.GetDB()
	core := reconcile.NewCore(gormDB, f.sync.repo, f.hub, reconcile.Kinds{NewLLMProviderKind(gormDB, f.core)}, reconcile.Config{},
		slog.New(slog.DiscardHandler))
	f.models = NewModelDeploymentService(gwrepo.NewModelRepo(gormDB, f.core), f.sync.repo, gwrepo.NewGatewayRepo(gormDB),
		NewTxRunner(gormDB), core)
	return f
}

// savedProvider saves a provider's gateway config with the exposure and no gateways.
func (f *modelPlacementFixture) savedProvider(t *testing.T, exposure string) *gwmodels.LLMProvider {
	t.Helper()
	provider := f.newProvider(t)
	provider.Configuration.Exposure = exposure
	saved, err := f.providers.SaveGatewayConfig(context.Background(), provider.UUID.String(), f.sync.ouID, provider)
	require.NoError(t, err)
	return saved
}

// model gives the core a Model targeting the provider and places it on the gateways.
func (f *modelPlacementFixture) model(t *testing.T, provider uuid.UUID, gateways ...uuid.UUID) gwmodels.ArtifactRef {
	t.Helper()
	ref := f.sync.seedArtifact(t, f.sync.ouID, gwmodels.KindModel)
	f.core.AddModel(f.sync.ouID, modkit.Model{
		ID: ref.ArtifactUUID.String(), Handle: ref.Handle,
		Targets: []modkit.ModelTarget{{ProviderID: provider.String(), Name: "gpt-4o"}},
	})
	for _, g := range gateways {
		f.sync.deploy(t, ref, g)
	}
	return ref
}

func (f *modelPlacementFixture) undeployModel(t *testing.T, ref gwmodels.ArtifactRef, gateway uuid.UUID) {
	t.Helper()
	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		_, err := f.sync.repo.BeginUndeploy(context.Background(), tx, gwmodels.Placement{ArtifactRef: ref, GatewayUUID: gateway})
		return err
	}))
}

func (f *modelPlacementFixture) settle(t *testing.T, provider uuid.UUID) {
	t.Helper()
	require.NoError(t, f.models.SettleModelsOnlyProviders(context.Background(), f.sync.ouID, []uuid.UUID{provider}))
}

func (f *modelPlacementFixture) placed(t *testing.T, id uuid.UUID) []string {
	t.Helper()
	got, err := f.sync.repo.PlacedGateways(context.Background(), f.sync.ouID, id)
	require.NoError(t, err)
	return got
}

func sortedGateways(ids ...uuid.UUID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, id.String())
	}
	slices.Sort(out)
	return out
}

// A Models-only provider goes on a gateway with the first Model that uses it there and comes off when the last one
// leaves; the provider and its gateway config stay for the next Model.
func TestModelsOnlyProviderFollowsItsModels(t *testing.T) {
	f := newModelPlacementFixture(t)
	gw1, gw2 := f.sync.gateway, f.sync.seedGateway(t, f.sync.ouID)
	provider := f.savedProvider(t, gwmodels.LLMProviderExposureNone)
	require.Empty(t, f.placed(t, provider.UUID), "a Models-only provider is placed nowhere until a Model needs it")

	a := f.model(t, provider.UUID, gw1)
	b := f.model(t, provider.UUID, gw1, gw2)
	f.settle(t, provider.UUID)
	assert.Equal(t, sortedGateways(gw1, gw2), f.placed(t, provider.UUID), "placed where its Models are")

	f.undeployModel(t, b, gw2)
	f.settle(t, provider.UUID)
	assert.Equal(t, []string{gw1.String()}, f.placed(t, provider.UUID), "off the gateway its last Model left")

	f.undeployModel(t, b, gw1)
	f.settle(t, provider.UUID)
	assert.Equal(t, []string{gw1.String()}, f.placed(t, provider.UUID), "kept while another Model on the gateway uses it")

	f.undeployModel(t, a, gw1)
	f.settle(t, provider.UUID)
	assert.Empty(t, f.placed(t, provider.UUID), "off every gateway once no Model is placed")

	assert.Equal(t, int64(1), f.artifactCount(t, provider.UUID), "the provider's artifact stays")
	kept, err := f.providers.Get(context.Background(), provider.UUID.String(), f.sync.ouID)
	require.NoError(t, err)
	assert.True(t, kept.HasGatewayConfig(), "its gateway config stays")
	assert.Equal(t, gwmodels.LLMProviderExposureNone, kept.Configuration.ExposureOrDefault())

	f.settle(t, provider.UUID)
	assert.Empty(t, f.placed(t, provider.UUID), "settling again changes nothing")
}

// A Model that no longer targets the provider (changed or deleted) no longer holds it on its gateway.
func TestModelsOnlyProviderLeavesWithADroppedTarget(t *testing.T) {
	f := newModelPlacementFixture(t)
	provider := f.savedProvider(t, gwmodels.LLMProviderExposureNone)
	a := f.model(t, provider.UUID, f.sync.gateway)
	f.settle(t, provider.UUID)
	require.Equal(t, []string{f.sync.gateway.String()}, f.placed(t, provider.UUID))

	other := uuid.New()
	f.core.AddModel(f.sync.ouID, modkit.Model{
		ID: a.ArtifactUUID.String(), Handle: a.Handle, Targets: []modkit.ModelTarget{{ProviderID: other.String(), Name: "x"}},
	})
	require.NoError(t, f.models.SettleAllModelsOnlyProviders(context.Background(), f.sync.ouID))
	assert.Empty(t, f.placed(t, provider.UUID))
}

// A provider with a route of its own is placed by users: no Model coming or going changes that.
func TestRouteProviderIsNotSettled(t *testing.T) {
	f := newModelPlacementFixture(t)
	provider := f.newProvider(t)
	_, err := f.providers.UpdateAndSync(context.Background(), provider.UUID.String(), f.sync.ouID, provider,
		[]string{f.sync.gateway.String()}, f.deployment)
	require.NoError(t, err)

	f.settle(t, provider.UUID)
	assert.Equal(t, []string{f.sync.gateway.String()}, f.placed(t, provider.UUID), "no Model uses it, and it stays")
}
