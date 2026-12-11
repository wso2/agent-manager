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
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// TestPlaceModelOnAGateway drives a Model through amp-api the way the console does: a Models-only provider, a Model
// on the default endpoint named by the provider's handle, placement on a gateway, the gateway's fetch, and the
// undeploy and delete guards.
func TestPlaceModelOnAGateway(t *testing.T) {
	ctx := context.Background()
	gormDB := db.GetDB()
	sync := newSyncFixture(t)
	ou := sync.ouID
	env := uuid.New()
	gateway := gwtest.GatewayIn(t, gormDB, ou, gwmodels.GatewayRoleEgress, env)

	hub := &recordingEventHub{}
	modelKind := NewModelKind(gormDB)
	core := reconcile.NewCore(gormDB, sync.repo, hub,
		reconcile.Kinds{NewLLMProviderKind(gormDB), modelKind, NewModelEndpointKind(gormDB)}, reconcile.Config{},
		slog.New(slog.DiscardHandler))
	gateways := gwrepo.NewGatewayRepo(gormDB)
	providerRepo := gwrepo.NewLLMProviderRepo(gormDB, gwtest.NewSecrets())
	templates := NewLLMTemplateStore()
	templates.Load([]*gwmodels.LLMProviderTemplate{{Handle: "openai"}})
	providers := NewLLMProviderService(gormDB, providerRepo, gwrepo.NewLLMProviderTemplateRepo(gormDB),
		templates, nil, nil, gateways, sync.repo, nil, nil)
	providerDeployments := NewLLMProviderDeploymentService(NewTxRunner(gormDB), sync.repo, providerRepo, nil, gateways, nil, core)
	models := gwrepo.NewModelRepo(gormDB)
	providerDeployments.SetModelRepo(models)
	modelSvc := NewModelService(models, sync.repo, gateways, NewTxRunner(gormDB), core)
	modelDeployments := NewModelDeploymentService(models, sync.repo, gateways, NewTxRunner(gormDB), core)

	provider := goldenProvider()
	provider.UUID = uuid.Nil
	provider.Configuration.Handle = "openai-" + uuid.NewString()[:8]
	provider.Configuration.Upstream.Main.Auth = nil
	provider.Configuration.Exposure = gwmodels.LLMProviderExposureNone
	created, err := providers.Create(ctx, ou, "me", provider)
	require.NoError(t, err)

	view, err := modelSvc.CreateModel(ctx, ou, "me", &ModelInput{
		Handle: "chat-" + uuid.NewString()[:8], Name: "Chat " + uuid.NewString()[:8], Version: "v1.0",
		ModelName: "chat-standard-" + uuid.NewString()[:8],
		Targets:   []ModelTargetInput{{ProviderID: created.Configuration.Handle, Name: "gpt-4o-mini"}},
	})
	require.NoError(t, err)
	m := view.Model
	assert.Equal(t, []string{"openai"}, m.Configuration.Endpoints)

	// The pre-check an update runs: a Models-only provider needs nothing on the gateway, an unknown gateway is refused.
	require.NoError(t, modelDeployments.CheckModelPlacement(ctx, ou, []string{"openai"}, []uuid.UUID{created.UUID},
		[]string{gateway.UUID.String()}))
	require.ErrorIs(t, modelDeployments.CheckModelPlacement(ctx, ou, []string{"openai"}, []uuid.UUID{created.UUID},
		[]string{uuid.NewString()}), gwerr.ErrGatewayNotFound)

	results, err := modelDeployments.PlaceModel(ctx, ou, m.UUID, []string{gateway.UUID.String()})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.NoError(t, results[0].Err)
	assert.True(t, results[0].Placed)

	// The Models-only provider went to the gateway with the Model.
	providerPlaced, err := sync.repo.PlacedGateways(ctx, ou, created.UUID)
	require.NoError(t, err)
	assert.Equal(t, []string{gateway.UUID.String()}, providerPlaced)
	var events []string
	for _, e := range hub.published {
		events = append(events, string(e.EventType))
	}
	assert.Equal(t, []string{"llmprovider.deployed", "model.deployed"}, events)

	// What the gateway fetches.
	pulled, err := sync.repo.GetPullable(ctx, ou, m.UUID, gateway.UUID.String())
	require.NoError(t, err)
	content := string(pulled.Content)
	assert.Contains(t, content, "kind: Model")
	assert.Contains(t, content, "provider: "+created.Configuration.Handle)
	assert.Contains(t, content, "modelName: "+m.ModelName)
	providerYAML, err := sync.repo.GetPullable(ctx, ou, created.UUID, gateway.UUID.String())
	require.NoError(t, err)
	assert.Contains(t, string(providerYAML.Content), "exposure: none")
	assert.NotContains(t, string(providerYAML.Content), "context:")

	fetched, err := sync.svc.GetActiveDeploymentByGateway(ctx, gwmodels.KindModel, m.UUID.String(), ou, gateway.UUID.String())
	require.NoError(t, err)
	assert.Equal(t, content, fetched)

	// The Model is listed for its environment and its provider.
	onGateway := gateway.UUID.String()
	inEnv, total, err := modelSvc.ListModels(ctx, ou, gwmodels.ModelListFilter{ProviderID: &created.UUID}, &onGateway, 20, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	assert.Equal(t, []string{gateway.UUID.String()}, inEnv[0].Gateways)

	// The provider can be neither undeployed from that gateway nor deleted while the Model uses it.
	err = providerDeployments.modelsOnGateway(ctx, ou, created.UUID, gateway.UUID.String())
	require.ErrorIs(t, err, gwerr.ErrLLMProviderUsedByModels)

	// The view reports the placement per gateway.
	view, err = modelSvc.GetModel(ctx, ou, m.UUID)
	require.NoError(t, err)
	require.Len(t, view.Placement, 1)
	assert.Equal(t, gateway.UUID, view.Placement[0].GatewayID)

	// Placing it nowhere undeploys it; the provider is then free to leave the gateway.
	_, err = modelDeployments.PlaceModel(ctx, ou, m.UUID, []string{})
	require.NoError(t, err)
	require.NoError(t, providerDeployments.modelsOnGateway(ctx, ou, created.UUID, gateway.UUID.String()))
	err = providers.Delete(ctx, created.UUID.String(), ou, providerDeployments)
	require.ErrorIs(t, err, gwerr.ErrLLMProviderUsedByModels)

	// Deleting the Model undeploys it and tells the gateway to drop it.
	require.NoError(t, modelSvc.DeleteModel(ctx, ou, m.UUID))
	_, err = modelSvc.GetModel(ctx, ou, m.UUID)
	require.ErrorIs(t, err, gwerr.ErrModelNotFound)
	last := hub.published[len(hub.published)-1]
	assert.Equal(t, "model.deleted", string(last.EventType))
	require.NoError(t, providers.Delete(ctx, created.UUID.String(), ou, providerDeployments))
}

// TestModelEndpointsAreReservedAndDeployable creates an endpoint, refuses the reserved one, and deploys it.
func TestModelEndpointsAreReservedAndDeployable(t *testing.T) {
	ctx := context.Background()
	gormDB := db.GetDB()
	sync := newSyncFixture(t)
	env := uuid.New()
	gateway := gwtest.GatewayIn(t, gormDB, sync.ouID, gwmodels.GatewayRoleEgress, env)
	hub := &recordingEventHub{}
	core := reconcile.NewCore(gormDB, sync.repo, hub, reconcile.Kinds{NewModelEndpointKind(gormDB)}, reconcile.Config{},
		slog.New(slog.DiscardHandler)).WithGateways(gwrepo.NewGatewayRepo(gormDB))
	gateways := gwrepo.NewGatewayRepo(gormDB)
	models := gwrepo.NewModelRepo(gormDB)
	svc := NewModelService(models, sync.repo, gateways, NewTxRunner(gormDB), core)
	deployments := NewModelDeploymentService(models, sync.repo, gateways, NewTxRunner(gormDB), core)

	_, err := svc.CreateModelEndpoint(ctx, sync.ouID, "me", &ModelEndpointInput{
		Handle: "openai", Name: "Mine", Version: "v1.0", Context: "/mine/v1",
	})
	require.ErrorIs(t, err, gwerr.ErrModelEndpointReserved)
	_, err = svc.CreateModelEndpoint(ctx, sync.ouID, "me", &ModelEndpointInput{
		Handle: "mine", Name: "Mine", Version: "v1.0", Context: "/openai/v1",
	})
	require.ErrorIs(t, err, gwerr.ErrModelEndpointReserved)

	handle := "partners-" + uuid.NewString()[:8]
	v, err := svc.CreateModelEndpoint(ctx, sync.ouID, "me", &ModelEndpointInput{
		Handle: handle, Name: "Partners " + handle[9:], Version: "v1.0", Context: "/" + handle + "/v1",
	})
	require.NoError(t, err)
	assert.True(t, v.Endpoint.Configuration.Security.Enabled)
	assert.Len(t, v.Endpoint.Configuration.Transformers, 5)

	_, err = deployments.PlaceModelEndpoint(ctx, sync.ouID, handle, []string{gateway.UUID.String()})
	require.NoError(t, err)
	pulled, err := sync.repo.GetPullable(ctx, sync.ouID, v.Endpoint.UUID, gateway.UUID.String())
	require.NoError(t, err)
	assert.Contains(t, string(pulled.Content), "kind: ModelEndpoint")
	assert.Contains(t, string(pulled.Content), "api-key-auth")
	assert.Equal(t, "modelendpoint.deployed", string(hub.published[len(hub.published)-1].EventType))

	listed, total, err := svc.ListModelEndpoints(ctx, sync.ouID, nil, 20, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	require.Nil(t, listed[0].Endpoint, "the reserved endpoint comes first")
	// The reserved endpoint is in effect nowhere until a gateway pushes it (TestImportDefaultEndpointFromEachGateway).
	assert.Empty(t, listed[0].BaseURLs)
	assert.Empty(t, listed[0].Placement)
	// A stored endpoint shows only the gateways it is placed on.
	require.Len(t, listed[1].BaseURLs, 1)
	require.Len(t, listed[1].Placement, 1)
	assert.Equal(t, gateway.UUID, listed[1].Placement[0].GatewayID)
	assert.Equal(t, "https://gw.example.com/"+handle+"/v1", listed[1].BaseURLs[0].URL)
}

// TestModelPlacementKeepsEachEnvironmentsGateway places a Model and an endpoint the way LLM providers are placed: in
// any number of environments, on one gateway in each, and that gateway is fixed while it is placed there. Moving to
// another gateway of the same environment takes an undeploy first, and a refused request changes nothing.
func TestModelPlacementKeepsEachEnvironmentsGateway(t *testing.T) {
	ctx := context.Background()
	gormDB := db.GetDB()
	sync := newSyncFixture(t)
	ou := sync.ouID
	dev, prod := uuid.New(), uuid.New()
	dev1 := gwtest.GatewayIn(t, gormDB, ou, gwmodels.GatewayRoleEgress, dev)
	dev2 := gwtest.GatewayIn(t, gormDB, ou, gwmodels.GatewayRoleEgress, dev)
	prod1 := gwtest.GatewayIn(t, gormDB, ou, gwmodels.GatewayRoleEgress, prod)

	core := reconcile.NewCore(gormDB, sync.repo, &recordingEventHub{},
		reconcile.Kinds{NewLLMProviderKind(gormDB), NewModelKind(gormDB), NewModelEndpointKind(gormDB)}, reconcile.Config{},
		slog.New(slog.DiscardHandler)).WithGateways(gwrepo.NewGatewayRepo(gormDB))
	gateways := gwrepo.NewGatewayRepo(gormDB)
	providerRepo := gwrepo.NewLLMProviderRepo(gormDB, gwtest.NewSecrets())
	templates := NewLLMTemplateStore()
	templates.Load([]*gwmodels.LLMProviderTemplate{{Handle: "openai"}})
	providers := NewLLMProviderService(gormDB, providerRepo, gwrepo.NewLLMProviderTemplateRepo(gormDB),
		templates, nil, nil, gateways, sync.repo, nil, nil)
	models := gwrepo.NewModelRepo(gormDB)
	modelSvc := NewModelService(models, sync.repo, gateways, NewTxRunner(gormDB), core)
	deployments := NewModelDeploymentService(models, sync.repo, gateways, NewTxRunner(gormDB), core)

	provider := goldenProvider()
	provider.UUID = uuid.Nil
	provider.Configuration.Handle = "openai-" + uuid.NewString()[:8]
	provider.Configuration.Upstream.Main.Auth = nil
	provider.Configuration.Exposure = gwmodels.LLMProviderExposureNone
	created, err := providers.Create(ctx, ou, "me", provider)
	require.NoError(t, err)
	view, err := modelSvc.CreateModel(ctx, ou, "me", &ModelInput{
		Handle: "chat-" + uuid.NewString()[:8], Name: "Chat " + uuid.NewString()[:8], Version: "v1.0",
		ModelName: "chat-standard-" + uuid.NewString()[:8],
		Targets:   []ModelTargetInput{{ProviderID: created.Configuration.Handle, Name: "gpt-4o-mini"}},
	})
	require.NoError(t, err)
	m := view.Model
	placed := func(id uuid.UUID) []string {
		t.Helper()
		ids, err := sync.repo.PlacedGateways(ctx, ou, id)
		require.NoError(t, err)
		return ids
	}
	ids := func(gws ...*gwmodels.Gateway) []string {
		out := make([]string, 0, len(gws))
		for _, g := range gws {
			out = append(out, g.UUID.String())
		}
		return out
	}
	refusedSwap := func(t *testing.T, err error) {
		t.Helper()
		require.ErrorIs(t, err, httpx.ErrConflict)
		require.ErrorIs(t, err, errPlacementFixed)
		assert.Contains(t, err.Error(), "undeploy it from "+dev1.Name+" first, then deploy it to "+dev2.Name)
	}

	t.Run("a Model is on one gateway in each of several environments", func(t *testing.T) {
		_, err := deployments.PlaceModel(ctx, ou, m.UUID, ids(dev1))
		require.NoError(t, err)
		_, err = deployments.PlaceModel(ctx, ou, m.UUID, ids(dev1, prod1))
		require.NoError(t, err)
		assert.ElementsMatch(t, ids(dev1, prod1), placed(m.UUID))
	})

	t.Run("two gateways of one environment in a request are refused", func(t *testing.T) {
		_, err := deployments.PlaceModel(ctx, ou, m.UUID, ids(dev1, dev2, prod1))
		require.ErrorIs(t, err, errPlacementFixed)
		assert.ElementsMatch(t, ids(dev1, prod1), placed(m.UUID))
	})

	t.Run("swapping the environment's gateway in one request is refused and changes nothing", func(t *testing.T) {
		refusedSwap(t, deployments.CheckModelRemoval(ctx, ou, m.UUID, ids(dev2, prod1)))
		_, err := deployments.PlaceModel(ctx, ou, m.UUID, ids(dev2, prod1))
		refusedSwap(t, err)
		assert.ElementsMatch(t, ids(dev1, prod1), placed(m.UUID))
	})

	t.Run("undeploying first frees the environment for its other gateway", func(t *testing.T) {
		_, err := deployments.PlaceModel(ctx, ou, m.UUID, ids(prod1))
		require.NoError(t, err)
		_, err = deployments.PlaceModel(ctx, ou, m.UUID, ids(dev2, prod1))
		require.NoError(t, err)
		assert.ElementsMatch(t, ids(dev2, prod1), placed(m.UUID))
	})

	t.Run("an endpoint follows the same rule", func(t *testing.T) {
		handle := "partners-" + uuid.NewString()[:8]
		v, err := modelSvc.CreateModelEndpoint(ctx, ou, "me", &ModelEndpointInput{
			Handle: handle, Name: "Partners " + handle[9:], Version: "v1.0", Context: "/" + handle + "/v1",
		})
		require.NoError(t, err)
		e := v.Endpoint.UUID
		_, err = deployments.PlaceModelEndpoint(ctx, ou, handle, ids(dev1, prod1))
		require.NoError(t, err)

		refusedSwap(t, deployments.CheckModelEndpointPlacement(ctx, ou, e, ids(dev2, prod1)))
		_, err = deployments.PlaceModelEndpoint(ctx, ou, handle, ids(dev2, prod1))
		refusedSwap(t, err)
		assert.ElementsMatch(t, ids(dev1, prod1), placed(e))

		_, err = deployments.PlaceModelEndpoint(ctx, ou, handle, ids(prod1))
		require.NoError(t, err)
		require.NoError(t, deployments.CheckModelEndpointPlacement(ctx, ou, e, ids(dev2, prod1)))
		_, err = deployments.PlaceModelEndpoint(ctx, ou, handle, ids(dev2, prod1))
		require.NoError(t, err)
		assert.ElementsMatch(t, ids(dev2, prod1), placed(e))
	})
}
