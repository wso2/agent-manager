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

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// modelDeployFixture is the provider fixture with a Model deployment service whose reconcile core renders
// providers, Models and model endpoints.
type modelDeployFixture struct {
	*providerFixture
	repo    *gwrepo.ModelRepo
	models  *ModelDeploymentService
	configs *ModelGatewayService
}

func newModelDeployFixture(t *testing.T) *modelDeployFixture {
	t.Helper()
	f := &modelDeployFixture{providerFixture: newProviderFixture(t)}
	gormDB := db.GetDB()
	core := reconcile.NewCore(gormDB, f.sync.repo, f.hub, reconcile.Kinds{
		NewLLMProviderKind(gormDB, f.core), NewModelKind(gormDB, f.core), NewModelEndpointKind(gormDB, f.core),
	}, reconcile.Config{}, slog.New(slog.DiscardHandler))
	f.repo = gwrepo.NewModelRepo(gormDB, f.core)
	f.models = NewModelDeploymentService(f.repo, f.sync.repo, gwrepo.NewGatewayRepo(gormDB), NewTxRunner(gormDB), core)
	f.configs = NewModelGatewayService(f.repo, f.models, gwrepo.NewGatewayRepo(gormDB), f.sync.repo, core, NewTxRunner(gormDB))
	return f
}

// gatewayIn is a further egress gateway of the organization in the environments.
func (f *modelDeployFixture) gatewayIn(t *testing.T, envs ...uuid.UUID) uuid.UUID {
	t.Helper()
	return gwtest.GatewayIn(t, db.GetDB(), f.sync.ouID, gwmodels.GatewayRoleEgress, envs...).UUID
}

// routedProvider is a provider with its own route, deployed on the gateways.
func (f *modelDeployFixture) routedProvider(t *testing.T, gateways ...uuid.UUID) *gwmodels.LLMProvider {
	t.Helper()
	p := f.newProvider(t)
	ids := make([]string, 0, len(gateways))
	for _, g := range gateways {
		ids = append(ids, g.String())
	}
	saved, err := f.providers.UpdateAndSync(context.Background(), p.UUID.String(), f.sync.ouID, p, ids, f.deployment)
	require.NoError(t, err)
	for _, d := range saved.Deployments {
		require.True(t, d.Success, "%+v", d)
	}
	return saved.Provider
}

// modelsOnlyProvider is a provider with no route of its own, with its gateway config saved and placed nowhere.
func (f *modelDeployFixture) modelsOnlyProvider(t *testing.T) *gwmodels.LLMProvider {
	t.Helper()
	p := f.newProvider(t)
	p.Configuration.Exposure = gwmodels.LLMProviderExposureNone
	saved, err := f.providers.SaveGatewayConfig(context.Background(), p.UUID.String(), f.sync.ouID, p)
	require.NoError(t, err)
	return saved
}

// newModel gives the core a Model with one target on the provider, served on endpoints (the built-in one when
// none), and saves its gateway config.
func (f *modelDeployFixture) newModel(t *testing.T, provider *gwmodels.LLMProvider, endpoints ...string) *gwmodels.Model {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	handle := "m-" + id.String()[24:]
	f.core.AddModel(f.sync.ouID, modkit.Model{
		ID: id.String(), Handle: handle, DisplayName: handle, Version: "v1.0", ModelName: handle, Endpoints: endpoints,
		Targets: []modkit.ModelTarget{{ProviderID: provider.UUID.String(), Provider: provider.Configuration.Handle, Name: "gpt-4o"}},
	})
	t.Cleanup(func() { db.GetDB().Exec(`DELETE FROM mod_ai_gateway_artifacts WHERE id = ?`, id) })
	m, err := f.repo.GetModel(context.Background(), f.sync.ouID, id)
	require.NoError(t, err)
	require.NoError(t, f.repo.SaveModelGateway(context.Background(), m, gwmodels.ModelGateway{}))
	m, err = f.repo.GetModel(context.Background(), f.sync.ouID, id)
	require.NoError(t, err)
	return m
}

// newEndpoint gives the core an OpenAI-format endpoint and saves its gateway config, checking keys.
func (f *modelDeployFixture) newEndpoint(t *testing.T) *gwmodels.ModelEndpoint {
	t.Helper()
	return f.newEndpointIn(t, "openai")
}

// newEndpointIn gives the core an endpoint of the inbound format and saves its gateway config, checking keys.
func (f *modelDeployFixture) newEndpointIn(t *testing.T, format string) *gwmodels.ModelEndpoint {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	handle := "e-" + id.String()[24:]
	f.core.AddModelEndpoint(f.sync.ouID, modkit.ModelEndpoint{
		ID: id.String(), Handle: handle, DisplayName: handle, Version: "v1.0", Context: "/" + handle, InboundFormat: format,
	})
	t.Cleanup(func() { db.GetDB().Exec(`DELETE FROM mod_ai_gateway_artifacts WHERE id = ?`, id) })
	e, err := f.repo.GetEndpoint(context.Background(), f.sync.ouID, id)
	require.NoError(t, err)
	require.NoError(t, f.repo.SaveEndpointGateway(context.Background(), e,
		gwmodels.ModelEndpointGateway{Security: gwmodels.ModelEndpointSecurity{Enabled: true}}))
	e, err = f.repo.GetEndpoint(context.Background(), f.sync.ouID, id)
	require.NoError(t, err)
	return e
}

func (f *modelDeployFixture) placedOn(t *testing.T, id uuid.UUID) []string {
	t.Helper()
	got, err := f.models.PlacedGateways(context.Background(), f.sync.ouID, id)
	require.NoError(t, err)
	return got
}

func resultErrors(results []PlacementResult) []error {
	var out []error
	for _, r := range results {
		if r.Err != nil {
			out = append(out, r.Err)
		}
	}
	return out
}

// A Model goes on the gateways asked for, provided its provider is there, and comes off the ones left out.
func TestPlaceModelOnAGateway(t *testing.T) {
	f := newModelDeployFixture(t)
	ctx := context.Background()
	gw := f.sync.gateway
	m := f.newModel(t, f.routedProvider(t, gw))

	results, err := f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{gw.String()})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.True(t, results[0].Placed)
	assert.NoError(t, results[0].Err)
	assert.Equal(t, []string{gw.String()}, f.placedOn(t, m.UUID))

	results, err = f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{gw.String()})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.False(t, results[0].Placed, "already there: a redeploy")

	results, err = f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, nil)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.True(t, results[0].Removed)
	assert.Empty(t, f.placedOn(t, m.UUID))
}

func TestPlaceModelRefusals(t *testing.T) {
	f := newModelDeployFixture(t)
	ctx := context.Background()
	gw := f.sync.gateway

	t.Run("a gateway that is not a UUID", func(t *testing.T) {
		m := f.newModel(t, f.routedProvider(t, gw))
		_, err := f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{"default"})
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	})

	t.Run("another organization's gateway", func(t *testing.T) {
		m := f.newModel(t, f.routedProvider(t, gw))
		other := f.sync.seedGateway(t, newSyncFixture(t).ouID)
		_, err := f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{other.String()})
		assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
	})

	t.Run("an ingress gateway", func(t *testing.T) {
		m := f.newModel(t, f.routedProvider(t, gw))
		ingress := gwtest.GatewayIn(t, db.GetDB(), f.sync.ouID, gwmodels.GatewayRoleIngress).UUID
		_, err := f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{ingress.String()})
		assert.ErrorIs(t, err, httpx.ErrConflict)
		assert.ErrorIs(t, err, errInvalidEgressGateway)
	})

	t.Run("a Model with no gateway config", func(t *testing.T) {
		p := f.routedProvider(t, gw)
		id := uuid.New()
		f.core.AddModel(f.sync.ouID, modkit.Model{
			ID: id.String(), Handle: "bare-" + id.String()[:8],
			Targets: []modkit.ModelTarget{{ProviderID: p.UUID.String(), Provider: p.Configuration.Handle, Name: "x"}},
		})
		_, err := f.models.PlaceModel(ctx, f.sync.ouID, id, []string{gw.String()})
		assert.ErrorContains(t, err, "save the Model's gateway config")
	})

	t.Run("a Model the core does not have", func(t *testing.T) {
		_, err := f.models.PlaceModel(ctx, f.sync.ouID, uuid.New(), []string{gw.String()})
		assert.ErrorIs(t, err, gwerr.ErrModelNotFound)
	})

	t.Run("its provider is not on the gateway", func(t *testing.T) {
		p := f.routedProvider(t)
		m := f.newModel(t, p)
		_, err := f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{gw.String()})
		require.ErrorIs(t, err, gwerr.ErrModelNotOnGateway)
		assert.ErrorContains(t, err, "are not deployed on gateway")
		var missing *gwerr.PrerequisiteError
		require.ErrorAs(t, err, &missing, "the refusal names what to deploy where")
		assert.Equal(t, []string{p.Configuration.Handle}, missing.Providers)
		assert.NotEmpty(t, missing.Gateway)
		assert.Empty(t, f.placedOn(t, m.UUID))
	})

	t.Run("its endpoint is not on the gateway", func(t *testing.T) {
		e := f.newEndpoint(t)
		m := f.newModel(t, f.routedProvider(t, gw), e.Handle())
		_, err := f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{gw.String()})
		require.ErrorIs(t, err, gwerr.ErrModelNotOnGateway)
		assert.ErrorContains(t, err, "endpoint "+e.Handle()+" is not deployed")
		var missing *gwerr.PrerequisiteError
		require.ErrorAs(t, err, &missing)
		assert.Equal(t, []string{e.Handle()}, missing.Endpoints)
	})

	t.Run("its provider's route lets nothing through", func(t *testing.T) {
		p := f.newProvider(t)
		p.Configuration.AccessControl = &gwmodels.LLMAccessControl{Mode: "deny_all"}
		_, err := f.providers.UpdateAndSync(ctx, p.UUID.String(), f.sync.ouID, p, []string{gw.String()}, f.deployment)
		require.NoError(t, err)
		m := f.newModel(t, p)
		_, err = f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{gw.String()})
		require.ErrorIs(t, err, gwerr.ErrModelProviderRouteClosed)
		assert.ErrorContains(t, err, p.Configuration.Handle)
		assert.Empty(t, f.placedOn(t, m.UUID))
		assert.NoError(t, f.models.CheckModelOnGateways(ctx, f.sync.ouID, m.UUID, m.Endpoints(), m.ProviderIDs()),
			"the check before a Model change only looks where the Model is placed")
	})
}

// A Model with a Models-only provider takes the provider with it onto the gateway.
func TestPlaceModelDeploysItsModelsOnlyProvider(t *testing.T) {
	f := newModelDeployFixture(t)
	saved := f.modelsOnlyProvider(t)
	m := f.newModel(t, saved)

	_, err := f.models.PlaceModel(context.Background(), f.sync.ouID, m.UUID, []string{f.sync.gateway.String()})

	require.NoError(t, err)
	assert.Equal(t, []string{f.sync.gateway.String()}, f.placedOn(t, saved.UUID))

	_, err = f.models.PlaceModel(context.Background(), f.sync.ouID, m.UUID, nil)
	require.NoError(t, err)
	assert.Empty(t, f.placedOn(t, saved.UUID), "and it comes off with the Model")
}

// A Model and a model endpoint are on at most one gateway of each environment. The gateway is fixed while it is
// there: moving it to another gateway of the environment takes an undeploy first.
func TestModelPlacementKeepsEachEnvironmentsGateway(t *testing.T) {
	f := newModelDeployFixture(t)
	ctx := context.Background()
	dev, prod := uuid.New(), uuid.New()
	devA, devB, prodA := f.gatewayIn(t, dev), f.gatewayIn(t, dev), f.gatewayIn(t, prod)
	// A Models-only provider goes wherever its Models go, so it never decides where they may go.
	provider := f.modelsOnlyProvider(t)

	t.Run("one gateway in each of several environments", func(t *testing.T) {
		m := f.newModel(t, provider)
		_, err := f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{devA.String(), prodA.String()})
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{devA.String(), prodA.String()}, f.placedOn(t, m.UUID))
		_, err = f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, nil)
		require.NoError(t, err)
	})

	t.Run("two gateways of one environment in a request are refused", func(t *testing.T) {
		m := f.newModel(t, provider)
		_, err := f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{devA.String(), devB.String()})
		require.ErrorIs(t, err, httpx.ErrConflict)
		assert.Empty(t, f.placedOn(t, m.UUID), "a refused request changes nothing")
	})

	t.Run("moving to the environment's other gateway takes an undeploy first", func(t *testing.T) {
		m := f.newModel(t, provider)
		_, err := f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{devA.String()})
		require.NoError(t, err)

		_, err = f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{devB.String()})
		require.ErrorIs(t, err, httpx.ErrConflict)
		assert.ErrorContains(t, err, "undeploy it from")
		assert.Equal(t, []string{devA.String()}, f.placedOn(t, m.UUID), "it stays where it was")

		_, err = f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, nil)
		require.NoError(t, err)
		_, err = f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{devB.String()})
		require.NoError(t, err)
		assert.Equal(t, []string{devB.String()}, f.placedOn(t, m.UUID))
	})

	t.Run("an endpoint follows the same rule", func(t *testing.T) {
		e := f.newEndpoint(t)
		_, err := f.models.PlaceModelEndpoint(ctx, f.sync.ouID, e, []string{devA.String()})
		require.NoError(t, err)
		_, err = f.models.PlaceModelEndpoint(ctx, f.sync.ouID, e, []string{devA.String(), devB.String()})
		require.ErrorIs(t, err, httpx.ErrConflict)
		assert.Equal(t, []string{devA.String()}, f.placedOn(t, e.UUID))
	})
}

// An endpoint can't leave a gateway while a Model placed there is served on it; the built-in endpoint is the
// gateways' own.
func TestModelEndpointPlacement(t *testing.T) {
	f := newModelDeployFixture(t)
	ctx := context.Background()
	gw := f.sync.gateway
	e := f.newEndpoint(t)

	results, err := f.models.PlaceModelEndpoint(ctx, f.sync.ouID, e, []string{gw.String()})
	require.NoError(t, err)
	require.Empty(t, resultErrors(results))
	m := f.newModel(t, f.routedProvider(t, gw), e.Handle())
	results, err = f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{gw.String()})
	require.NoError(t, err)
	require.Empty(t, resultErrors(results), "the endpoint is on the gateway now")

	_, err = f.models.PlaceModelEndpoint(ctx, f.sync.ouID, e, nil)
	require.ErrorIs(t, err, gwerr.ErrModelEndpointInUse)
	var inUse *gwerr.EndpointModelsError
	require.ErrorAs(t, err, &inUse)
	require.Len(t, inUse.Models, 1)
	assert.Equal(t, m.Handle(), inUse.Models[0].Model)
	assert.Equal(t, []string{gw.String()}, f.placedOn(t, e.UUID))

	_, err = f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, nil)
	require.NoError(t, err)
	_, err = f.models.PlaceModelEndpoint(ctx, f.sync.ouID, e, nil)
	require.NoError(t, err, "free once the Model has left")
	assert.Empty(t, f.placedOn(t, e.UUID))

	builtIn := &gwmodels.ModelEndpoint{Core: modkit.ModelEndpoint{Handle: gwmodels.DefaultModelEndpointHandle, BuiltIn: true}}
	_, err = f.models.PlaceModelEndpoint(ctx, f.sync.ouID, builtIn, []string{gw.String()})
	assert.ErrorIs(t, err, gwerr.ErrModelEndpointReserved)
}

// Before the core saves a Model change it asks whether the gateways the Model is on can still serve it.
func TestCheckModelOnGatewaysLooksWhereTheModelIs(t *testing.T) {
	f := newModelDeployFixture(t)
	ctx := context.Background()
	gw := f.sync.gateway
	m := f.newModel(t, f.routedProvider(t, gw))
	_, err := f.models.PlaceModel(ctx, f.sync.ouID, m.UUID, []string{gw.String()})
	require.NoError(t, err)

	elsewhere := f.routedProvider(t)
	err = f.models.CheckModelOnGateways(ctx, f.sync.ouID, m.UUID, m.Endpoints(), []uuid.UUID{elsewhere.UUID})
	assert.ErrorIs(t, err, gwerr.ErrModelNotOnGateway, "a new target whose provider is not on the Model's gateway")

	e := f.newEndpoint(t)
	err = f.models.CheckModelOnGateways(ctx, f.sync.ouID, m.UUID, []string{e.Handle()}, m.ProviderIDs())
	assert.ErrorIs(t, err, gwerr.ErrModelNotOnGateway, "a new endpoint that is not on the Model's gateway")

	assert.NoError(t, f.models.CheckModelOnGateways(ctx, f.sync.ouID, m.UUID, m.Endpoints(), m.ProviderIDs()))
}

// An endpoint's transformers each name a provider or a template, a type, and a major version unless they rewrite
// nothing ('none'); a provider may be named by handle and is stored by id.
func TestSaveEndpointGatewayChecksTheTransformers(t *testing.T) {
	f := newModelDeployFixture(t)
	ctx := context.Background()
	e := f.newEndpoint(t)
	provider := f.routedProvider(t)
	save := func(tr ...gwmodels.ModelEndpointTransformer) error {
		_, _, err := f.configs.SaveEndpointGateway(ctx, f.sync.ouID, e.Handle(), "alice",
			EndpointGatewayInput{Transformers: tr, TransformersSet: true}, nil)
		return err
	}

	assert.ErrorContains(t, save(gwmodels.ModelEndpointTransformer{Type: "t", Version: ptr("v0")}), "exactly one of provider or template")
	assert.ErrorContains(t, save(gwmodels.ModelEndpointTransformer{Template: ptr("anthropic"), ProviderID: ptr(provider.UUID.String()), Type: "t"}),
		"exactly one of provider or template")
	assert.ErrorContains(t, save(gwmodels.ModelEndpointTransformer{Template: ptr("anthropic")}), "type is required")
	assert.ErrorContains(t, save(gwmodels.ModelEndpointTransformer{Template: ptr("anthropic"), Type: "t", Version: ptr("0")}),
		"major version")
	assert.ErrorContains(t, save(gwmodels.ModelEndpointTransformer{ProviderID: ptr("missing"), Type: "none"}), `no LLM provider "missing"`)

	require.NoError(t, save(
		gwmodels.ModelEndpointTransformer{Template: ptr("mistralai"), Type: "none"},
		gwmodels.ModelEndpointTransformer{ProviderID: ptr(provider.Configuration.Handle), Type: "openai-to-anthropic-transformer", Version: ptr("v0")},
	), "'none' needs no version, and a provider can be named by handle")
	saved, err := f.repo.GetEndpoint(ctx, f.sync.ouID, e.UUID)
	require.NoError(t, err)
	require.Len(t, saved.Gateway.Transformers, 2)
	assert.Equal(t, provider.UUID.String(), *saved.Gateway.Transformers[1].ProviderID, "stored by id")

	_, _, err = f.configs.SaveEndpointGateway(ctx, f.sync.ouID, e.Handle(), "alice", EndpointGatewayInput{}, nil)
	require.NoError(t, err)
	saved, err = f.repo.GetEndpoint(ctx, f.sync.ouID, e.UUID)
	require.NoError(t, err)
	assert.Equal(t, DefaultModelEndpointTransformers(), saved.Gateway.Transformers,
		"an OpenAI endpoint saved without transformers gets the gateway's seed set")
	assert.Empty(t, saved.Gateway.CreatedBy, "a later save keeps the config's first creator")

	_, _, err = f.configs.SaveEndpointGateway(ctx, f.sync.ouID, gwmodels.DefaultModelEndpointHandle, "alice", EndpointGatewayInput{}, nil)
	assert.ErrorIs(t, err, gwerr.ErrModelEndpointReserved, "the built-in endpoint's config is the gateways'")
}

// An endpoint change that would leave it unable to serve a Model naming it is refused, naming the Model; so is a
// Model placement through an endpoint that can't serve it.
func TestEndpointMustServeItsModels(t *testing.T) {
	f := newModelDeployFixture(t)
	ctx := context.Background()
	e := f.newEndpoint(t)
	anthropic := f.newProvider(t)
	f.core.AddLLMProvider(f.sync.ouID, modkit.LLMProvider{
		ID: anthropic.UUID.String(), Handle: anthropic.Configuration.Handle, Template: "anthropic",
		Main: &modkit.Upstream{URL: "https://api.anthropic.com", AuthType: "api-key", AuthHeader: "x-api-key"},
	}, "sk")
	anthropic.Configuration.Exposure = gwmodels.LLMProviderExposureNone
	_, err := f.providers.SaveGatewayConfig(ctx, anthropic.UUID.String(), f.sync.ouID, anthropic)
	require.NoError(t, err)
	_, _, err = f.configs.SaveEndpointGateway(ctx, f.sync.ouID, e.Handle(), "alice", EndpointGatewayInput{
		TransformersSet: true,
		Transformers:    []gwmodels.ModelEndpointTransformer{{Template: ptr("anthropic"), Type: "openai-to-anthropic-transformer", Version: ptr("v0")}},
	}, nil)
	require.NoError(t, err)
	m := f.newModel(t, anthropic, e.Handle())

	_, _, err = f.configs.SaveEndpointGateway(ctx, f.sync.ouID, e.Handle(), "alice",
		EndpointGatewayInput{TransformersSet: true, Transformers: []gwmodels.ModelEndpointTransformer{}}, nil)
	require.ErrorIs(t, err, gwerr.ErrModelEndpointUnservable)
	var broken *gwerr.EndpointModelsError
	require.ErrorAs(t, err, &broken)
	require.Len(t, broken.Models, 1)
	assert.Equal(t, m.Handle(), broken.Models[0].Model)
	assert.Contains(t, broken.Models[0].Reason, "no transformer for provider "+anthropic.Configuration.Handle)

	// An Anthropic-format endpoint serves the Anthropic provider with no transformer, until its format changes.
	native := f.newEndpointIn(t, "anthropic")
	f.newModel(t, anthropic, native.Handle())
	before := modkit.ModelEndpoint{ID: native.UUID.String(), Handle: native.Handle(), InboundFormat: "anthropic"}
	after := before
	after.InboundFormat = "openai"
	assert.ErrorIs(t, f.configs.CheckModelEndpointUpdate(ctx, f.sync.ouID, before, after, false), gwerr.ErrModelEndpointUnservable,
		"a format change no transformer covers")
	assert.NoError(t, f.configs.CheckModelEndpointUpdate(ctx, f.sync.ouID, before, before, false))

	plain := f.newEndpoint(t) // the seed set covers anthropic, so drop it
	_, _, err = f.configs.SaveEndpointGateway(ctx, f.sync.ouID, plain.Handle(), "alice",
		EndpointGatewayInput{TransformersSet: true, Transformers: []gwmodels.ModelEndpointTransformer{}}, nil)
	require.NoError(t, err)
	next := m.Core
	next.Endpoints = []string{plain.Handle()}
	err = f.configs.CheckModelUpdate(ctx, f.sync.ouID, m.Core, next, false)
	require.ErrorIs(t, err, gwerr.ErrModelEndpointUnservable, "a Model moved to an endpoint that can't serve its targets")
}

// The Model kinds render only what has a gateway config, and an artifact that is gone is a permanent failure.
func TestModelKindsRender(t *testing.T) {
	f := newModelDeployFixture(t)
	ctx := context.Background()
	gormDB := db.GetDB()
	models, endpoints := NewModelKind(gormDB, f.core), NewModelEndpointKind(gormDB, f.core)
	ref := func(id uuid.UUID) gwmodels.ArtifactRef {
		return gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: id}
	}

	missing := uuid.New()
	assert.Equal(t, missing.String(), models.GatewayArtifactID(ref(missing)))
	assert.Equal(t, missing.String(), endpoints.GatewayArtifactID(ref(missing)))
	_, err := models.Render(ctx, ref(missing))
	assert.ErrorContains(t, err, "not found")
	_, err = endpoints.Render(ctx, ref(missing))
	assert.ErrorContains(t, err, "not found")

	// Known to the core, with no gateway config yet.
	bare := uuid.Must(uuid.NewV7())
	f.core.AddModel(f.sync.ouID, modkit.Model{ID: bare.String(), Handle: "bare", Version: "v1.0", ModelName: "bare"})
	t.Cleanup(func() { gormDB.Exec(`DELETE FROM mod_ai_gateway_artifacts WHERE id = ?`, bare) })
	_, err = models.Render(ctx, ref(bare))
	assert.ErrorContains(t, err, "has no gateway config")
	bareEndpoint := uuid.Must(uuid.NewV7())
	f.core.AddModelEndpoint(f.sync.ouID, modkit.ModelEndpoint{ID: bareEndpoint.String(), Handle: "bare-ep", Context: "/bare", InboundFormat: "openai"})
	t.Cleanup(func() { gormDB.Exec(`DELETE FROM mod_ai_gateway_artifacts WHERE id = ?`, bareEndpoint) })
	_, err = endpoints.Render(ctx, ref(bareEndpoint))
	assert.ErrorContains(t, err, "has no gateway config")

	// An endpoint whose transformer names a provider renders it by its handle.
	provider := f.routedProvider(t)
	e := f.newEndpoint(t)
	_, _, err = f.configs.SaveEndpointGateway(ctx, f.sync.ouID, e.Handle(), "alice", EndpointGatewayInput{
		TransformersSet: true, SecurityEnabled: ptr(true),
		Transformers: []gwmodels.ModelEndpointTransformer{
			{ProviderID: ptr(provider.Configuration.Handle), Type: "openai-to-anthropic-transformer", Version: ptr("v0")},
		},
	}, nil)
	require.NoError(t, err)
	rendered, err := endpoints.Render(ctx, ref(e.UUID))
	require.NoError(t, err)
	assert.Contains(t, string(rendered.Content), provider.Configuration.Handle)

	m := f.newModel(t, provider)
	rendered, err = models.Render(ctx, ref(m.UUID))
	require.NoError(t, err)
	assert.Contains(t, string(rendered.Content), m.Handle())
}
