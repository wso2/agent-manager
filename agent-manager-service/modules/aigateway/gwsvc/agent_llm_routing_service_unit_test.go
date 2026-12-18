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
	"errors"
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
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// routingProvider is a catalog provider with no security of its own, made from template.
func routingProvider(handle, template string) *gwmodels.LLMProvider {
	return &gwmodels.LLMProvider{
		UUID: uuid.New(), TemplateHandle: template, InCatalog: true,
		Configuration: gwmodels.LLMProviderConfig{Handle: handle},
	}
}

// providerLookup finds providers by handle; the handle "broken" fails as a database that went away does.
func providerLookup(providers ...*gwmodels.LLMProvider) *gwrepomocks.LLMProviderRepositoryMock {
	byHandle := map[string]*gwmodels.LLMProvider{}
	for _, p := range providers {
		byHandle[p.Configuration.Handle] = p
	}
	return &gwrepomocks.LLMProviderRepositoryMock{
		GetByHandleFunc: func(_ context.Context, handle, _ string) (*gwmodels.LLMProvider, error) {
			if p, ok := byHandle[handle]; ok {
				return p, nil
			}
			if handle == "broken" {
				return nil, errors.New("database went away")
			}
			return nil, gorm.ErrRecordNotFound
		},
	}
}

func roundRobin(targets ...gwmodels.LLMRoutingTarget) *gwmodels.LLMRoutingConfig {
	return &gwmodels.LLMRoutingConfig{Strategy: gwmodels.LLMRoutingStrategyRoundRobin, Targets: targets}
}

// A routing request is stored with each target's provider named by id, and the providers besides the primary are
// returned once each, in the order the targets first name them.
func TestResolveRoutingNamesEachTargetByProviderID(t *testing.T) {
	primary := routingProvider("openai-main", "openai")
	claude := routingProvider("anthropic-claude", "anthropic")
	mistral := routingProvider("mistral", "mistralai")
	svc := &agentConfigurationService{llmProviderRepo: providerLookup(primary, claude, mistral)}
	sixty := 60

	additional, routing, err := svc.resolveRouting(context.Background(), "org", primary, &gwmodels.LLMRoutingConfig{
		Strategy: gwmodels.LLMRoutingStrategyWeighted, SuspendDuration: &sixty,
		Targets: []gwmodels.LLMRoutingTarget{
			{ProviderName: "openai-main", Model: "gpt-4o", Weight: intPtr(3)},
			{ProviderName: "anthropic-claude", Model: "claude-sonnet-4-5"},
			{ProviderName: "mistral", Model: "mistral-large", Weight: intPtr(1)},
			{ProviderName: "anthropic-claude", Model: "claude-haiku-4-5", Weight: intPtr(2)},
		},
	})

	require.NoError(t, err)
	assert.Equal(t, []*gwmodels.LLMProvider{claude, mistral}, additional)
	assert.Equal(t, &gwmodels.LLMProxyRouting{
		Strategy: gwmodels.LLMRoutingStrategyWeighted, SuspendDuration: &sixty,
		Targets: []gwmodels.LLMProxyRoutingTarget{
			{ProviderUUID: primary.UUID.String(), Model: "gpt-4o", Weight: 3},
			{ProviderUUID: claude.UUID.String(), Model: "claude-sonnet-4-5"},
			{ProviderUUID: mistral.UUID.String(), Model: "mistral-large", Weight: 1},
			{ProviderUUID: claude.UUID.String(), Model: "claude-haiku-4-5", Weight: 2},
		},
	}, routing)
}

func TestResolveRoutingWithoutRoutingReturnsNothing(t *testing.T) {
	svc := &agentConfigurationService{}

	additional, routing, err := svc.resolveRouting(context.Background(), "org", routingProvider("openai-main", "openai"), nil)

	require.NoError(t, err)
	assert.Nil(t, additional)
	assert.Nil(t, routing)
}

// A request is refused, before anything is created, when the primary cannot serve the OpenAI API the agent calls,
// or a target names a provider that is missing, out of the catalog or of a template routing cannot call.
func TestResolveRoutingRefusesWhatCannotBeRouted(t *testing.T) {
	openai := routingProvider("openai-main", "openai")
	claude := routingProvider("anthropic-claude", "anthropic")
	azure := routingProvider("azure", "azure-openai")
	private := routingProvider("private", "openai")
	private.InCatalog = false
	modelsOnly := routingProvider("models-only", "openai")
	modelsOnly.Configuration.Exposure = gwmodels.LLMProviderExposureNone
	svc := &agentConfigurationService{llmProviderRepo: providerLookup(openai, claude, azure, private, modelsOnly)}
	to := func(handle string) *gwmodels.LLMRoutingConfig {
		return roundRobin(gwmodels.LLMRoutingTarget{ProviderName: handle, Model: "m"})
	}

	for name, tc := range map[string]struct {
		primary *gwmodels.LLMProvider
		routing *gwmodels.LLMRoutingConfig
		is      error
		says    string
	}{
		"an unknown strategy": {
			primary: openai, routing: &gwmodels.LLMRoutingConfig{Strategy: "random", Targets: to("openai-main").Targets},
			is: httpx.ErrInvalidInput, says: "routing strategy",
		},
		"a primary that needs a transformer": {
			primary: claude, routing: to("openai-main"), is: httpx.ErrInvalidInput, says: "cannot be the primary provider",
		},
		"a primary of an unsupported template": {
			primary: azure, routing: to("openai-main"), is: httpx.ErrInvalidInput, says: "cannot be the primary provider",
		},
		"a target that does not exist": {
			primary: openai, routing: to("ghost"), is: gwerr.ErrLLMProviderNotFound, says: "provider ghost not found",
		},
		"a target whose lookup fails": {
			primary: openai, routing: to("broken"), says: "failed to get provider broken: database went away",
		},
		"a target outside the catalog": {
			primary: openai, routing: to("private"), is: httpx.ErrInvalidInput, says: "must be in catalog",
		},
		"a Models-only target, which has no route to call": {
			primary: openai, routing: to("models-only"), is: gwerr.ErrLLMProviderModelsOnly, says: "provider models-only",
		},
		"a target of an unsupported template": {
			primary: openai, routing: to("azure"), is: httpx.ErrInvalidInput, says: "cannot be a routing target",
		},
	} {
		t.Run(name, func(t *testing.T) {
			additional, routing, err := svc.resolveRouting(context.Background(), "org", tc.primary, tc.routing)

			require.Error(t, err)
			if tc.is != nil {
				assert.ErrorIs(t, err, tc.is)
			}
			assert.Contains(t, err.Error(), tc.says)
			assert.Nil(t, additional)
			assert.Nil(t, routing)
		})
	}
}

// A provider whose API is not OpenAI's is called through the gateway's transformer for it; one with no API key
// security of its own needs no key.
func TestBuildAdditionalProvidersTransformsANonOpenAIProvider(t *testing.T) {
	claude := routingProvider("anthropic-claude", "anthropic")
	svc := &agentConfigurationService{}

	out, minted, err := svc.buildAdditionalProviders(context.Background(), "org", "agent-proxy",
		[]*gwmodels.LLMProvider{claude}, nil)

	require.NoError(t, err)
	assert.Empty(t, minted)
	assert.Equal(t, []gwmodels.LLMProxyAdditionalProvider{{
		ProviderUUID: claude.UUID.String(), Handle: "anthropic-claude",
		Transformer: &gwmodels.LLMProxyTransformer{Type: "openai-to-anthropic-transformer", Version: routingTransformerVersion},
	}}, out)
}

// queryKeyProvider is a secured provider whose API key the gateway would have to read from the query string,
// which it cannot.
func queryKeyProvider() *gwmodels.LLMProvider {
	p := goldenProvider()
	p.Configuration.Security.APIKey.In = "query"
	return p
}

// A provider whose key cannot reach it is refused before a key is minted on it.
func TestBuildAdditionalProvidersRefusesAKeyTheGatewayCannotSend(t *testing.T) {
	provider := queryKeyProvider()
	f := newKeyServiceFixture(provider, &stubEventHub{})

	_, minted, err := f.svc.buildAdditionalProviders(context.Background(), "org", "agent-proxy",
		[]*gwmodels.LLMProvider{provider}, nil)

	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Empty(t, minted)
	assert.Empty(t, f.stored)
}

// applyRouting sets the proxy's additional providers and routing, and leaves the proxy as it was when the routing
// is refused or a key cannot be minted.
func TestApplyRoutingSetsTheProxysProvidersOnlyOnSuccess(t *testing.T) {
	primary := routingProvider("openai-main", "openai")
	claude := routingProvider("anthropic-claude", "anthropic")
	secured := queryKeyProvider()
	secured.InCatalog = true
	f := newKeyServiceFixture(secured, &stubEventHub{})
	f.svc.llmProviderRepo = providerLookup(primary, claude, secured)
	apply := func(r *gwmodels.LLMRoutingConfig) (gwmodels.LLMProxyConfig, error) {
		var cfg gwmodels.LLMProxyConfig
		_, err := f.svc.applyRouting(context.Background(), "org", primary,
			gwmodels.EnvModelConfigRequest{ProviderName: "openai-main", Routing: r}, "agent-proxy", nil, &cfg)
		return cfg, err
	}

	cfg, err := apply(roundRobin(
		gwmodels.LLMRoutingTarget{ProviderName: "openai-main", Model: "gpt-4o"},
		gwmodels.LLMRoutingTarget{ProviderName: "anthropic-claude", Model: "claude-sonnet-4-5"},
	))
	require.NoError(t, err)
	require.Len(t, cfg.AdditionalProviders, 1)
	assert.Equal(t, "anthropic-claude", cfg.AdditionalProviders[0].Handle)
	require.NotNil(t, cfg.Routing)
	assert.Len(t, cfg.Routing.Targets, 2)

	cfg, err = apply(roundRobin(gwmodels.LLMRoutingTarget{ProviderName: "ghost", Model: "m"}))
	require.ErrorIs(t, err, gwerr.ErrLLMProviderNotFound)
	assert.Equal(t, gwmodels.LLMProxyConfig{}, cfg)

	cfg, err = apply(roundRobin(gwmodels.LLMRoutingTarget{ProviderName: secured.Configuration.Handle, Model: "m"}))
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Equal(t, gwmodels.LLMProxyConfig{}, cfg)
}

// The gateway calls each additional provider through the provider's own route on that gateway, so a proxy is only
// placed where every provider it routes to is.
func TestRequireAdditionalOnGatewayNeedsEveryProviderThere(t *testing.T) {
	gateway := uuid.New()
	there, elsewhere, unlisted := uuid.New(), uuid.New(), uuid.New()
	svc := &agentConfigurationService{llmProxyDeploymentService: &LLMProxyDeploymentService{
		deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
			PlacedGatewaysFunc: func(_ context.Context, _ string, provider uuid.UUID) ([]string, error) {
				switch provider {
				case there:
					return []string{uuid.NewString(), gateway.String()}, nil
				case elsewhere:
					return []string{uuid.NewString()}, nil
				}
				return nil, errors.New("database went away")
			},
		},
	}}
	check := func(providers ...gwmodels.LLMProxyAdditionalProvider) error {
		return svc.requireAdditionalOnGateway(context.Background(), "org", gateway,
			gwmodels.LLMProxyConfig{AdditionalProviders: providers})
	}

	require.NoError(t, check())
	require.NoError(t, check(gwmodels.LLMProxyAdditionalProvider{ProviderUUID: there.String(), Handle: "there"}))

	err := check(
		gwmodels.LLMProxyAdditionalProvider{ProviderUUID: there.String(), Handle: "there"},
		gwmodels.LLMProxyAdditionalProvider{ProviderUUID: elsewhere.String(), Handle: "elsewhere"},
	)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), `routing target provider "elsewhere" is not deployed on the gateway`)

	err = check(gwmodels.LLMProxyAdditionalProvider{ProviderUUID: unlisted.String(), Handle: "unlisted"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to list deployed gateways for provider unlisted")

	err = check(gwmodels.LLMProxyAdditionalProvider{ProviderUUID: "not-a-uuid", Handle: "bad"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `invalid provider id "not-a-uuid"`)
}

// revokeFixture is an agent configuration service whose provider key revocations succeed, except on the providers
// in failing, whose lookup fails; it records the name of each key it revoked.
type revokeFixture struct {
	svc       *agentConfigurationService
	proxyRepo *gwrepomocks.LLMProxyRepositoryMock
	revoked   []string
}

func newRevokeFixture(failing ...uuid.UUID) *revokeFixture {
	f := &revokeFixture{proxyRepo: &gwrepomocks.LLMProxyRepositoryMock{
		// No deleted proxy's key is pending unless a test says so.
		PendingKeyRevocationsFunc: func(context.Context, string) ([]gwmodels.PendingKeyRevocation, error) {
			return []gwmodels.PendingKeyRevocation{}, nil
		},
		RetirementsFunc: func(context.Context, string, time.Time) ([]gwmodels.LLMProxyRetirement, error) {
			return []gwmodels.LLMProxyRetirement{}, nil
		},
	}}
	providerRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, id, _ string) (*gwmodels.LLMProvider, error) {
			for _, bad := range failing {
				if id == bad.String() {
					return nil, errors.New("database went away")
				}
			}
			p := goldenProvider()
			p.UUID = uuid.MustParse(id)
			return p, nil
		},
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{{UUID: uuid.New()}}, nil
		},
	}
	apiKeyRepo := &gwrepomocks.APIKeyRepositoryMock{DeleteFunc: func(_, name string) error {
		f.revoked = append(f.revoked, name)
		return nil
	}}
	f.svc = &agentConfigurationService{
		llmProxyService: NewLLMProxyService(f.proxyRepo, providerRepo),
		llmProviderAPIKeyService: NewLLMProviderAPIKeyService(providerRepo, gatewayRepo,
			NewGatewayEventsService(&stubEventHub{}), apiKeyRepo),
		logger: slog.New(slog.DiscardHandler),
	}
	return f
}

// A key that cannot be revoked is reported and the others are still revoked.
func TestRevokeAdditionalProviderKeysReportsAFailedRevocation(t *testing.T) {
	ok, failing := uuid.New(), uuid.New()
	f := newRevokeFixture(failing)
	auth := &gwmodels.UpstreamAuth{}

	errs := f.svc.revokeAdditionalProviderKeys(context.Background(), "org", "agent-proxy", []gwmodels.LLMProxyAdditionalProvider{
		{ProviderUUID: failing.String(), Handle: "failing", Auth: auth, KeyName: "agent-proxy-bbbb2222"},
		{ProviderUUID: ok.String(), Handle: "ok", Auth: auth, KeyName: "agent-proxy-aaaa1111"},
	})

	require.Len(t, errs, 1)
	assert.Contains(t, errs[0].Error(), "revoke key agent-proxy-bbbb2222 of provider failing")
	assert.Equal(t, []string{"agent-proxy-aaaa1111"}, f.revoked)
}

// A release that cannot read what to release, or cannot forget what it revoked, says so; the next release retries.
func TestReleaseDroppedProvidersReportsAFailedStep(t *testing.T) {
	proxyUUID, dropped := uuid.New(), uuid.New()

	t.Run("marking", func(t *testing.T) {
		f := newRevokeFixture()
		f.proxyRepo.MarkDroppedProvidersFunc = func(context.Context, string, uuid.UUID) ([]gwmodels.LLMProxyProvider, error) {
			return nil, errors.New("database went away")
		}

		errs := f.svc.releaseDroppedProviders(context.Background(), "org", "agent-proxy", proxyUUID)

		require.Len(t, errs, 1)
		assert.Contains(t, errs[0].Error(), "release the dropped providers of proxy agent-proxy")
		assert.Empty(t, f.revoked)
		assert.Empty(t, f.proxyRepo.ForgetProvidersCalls())
	})

	t.Run("forgetting", func(t *testing.T) {
		f := newRevokeFixture()
		f.proxyRepo.MarkDroppedProvidersFunc = func(context.Context, string, uuid.UUID) ([]gwmodels.LLMProxyProvider, error) {
			return []gwmodels.LLMProxyProvider{{ProviderUUID: dropped, KeyName: "agent-proxy-aaaa1111", Releasing: true}}, nil
		}
		f.proxyRepo.ForgetProvidersFunc = func(context.Context, string, uuid.UUID, []gwmodels.LLMProxyProvider) error {
			return errors.New("database went away")
		}

		errs := f.svc.releaseDroppedProviders(context.Background(), "org", "agent-proxy", proxyUUID)

		require.Len(t, errs, 1)
		assert.Contains(t, errs[0].Error(), "forget the released providers of proxy agent-proxy")
		assert.Equal(t, []string{"agent-proxy-aaaa1111"}, f.revoked)
	})

	t.Run("nothing revoked", func(t *testing.T) {
		f := newRevokeFixture(dropped)
		f.proxyRepo.MarkDroppedProvidersFunc = func(context.Context, string, uuid.UUID) ([]gwmodels.LLMProxyProvider, error) {
			return []gwmodels.LLMProxyProvider{{ProviderUUID: dropped, KeyName: "agent-proxy-aaaa1111", Releasing: true}}, nil
		}

		errs := f.svc.releaseDroppedProviders(context.Background(), "org", "agent-proxy", proxyUUID)

		require.Len(t, errs, 1)
		assert.Empty(t, f.proxyRepo.ForgetProvidersCalls(), "a provider whose key is still there is not forgotten")
	})
}

// Keys minted by a failed operation are each revoked; one that cannot be does not stop the others.
func TestRevokingMintedKeysIsBestEffort(t *testing.T) {
	ok, failing := uuid.New(), uuid.New()
	keys := []providerKeyRef{
		{providerUUID: failing.String(), keyID: "agent-proxy-bbbb2222"},
		{providerUUID: ok.String(), keyID: "agent-proxy-aaaa1111"},
	}

	f := newRevokeFixture(failing)
	f.svc.revokeRollbackProviderKeys(context.Background(), "org", keys)
	assert.Equal(t, []string{"agent-proxy-aaaa1111"}, f.revoked)

	f = newRevokeFixture(failing)
	f.svc.revokeMintedKeys(context.Background(), "org", keys)
	assert.Equal(t, []string{"agent-proxy-aaaa1111"}, f.revoked)
}

// Rolling back a proxy that was created, not updated, revokes the keys minted on its additional providers.
func TestRollbackProxiesRevokesTheNewProxysProviderKeys(t *testing.T) {
	provider := uuid.New()
	f := newRevokeFixture()

	f.svc.rollbackProxies(context.Background(), []rollbackResource{{
		extraProviderKeys: []providerKeyRef{{providerUUID: provider.String(), keyID: "agent-proxy-aaaa1111"}},
	}}, "org")

	assert.Equal(t, []string{"agent-proxy-aaaa1111"}, f.revoked)
}

// A routed configuration is refused when its routing is invalid or a provider it routes to cannot be placed where
// the environment's proxy goes, before anything is created.
func TestCreateLLMConfigChecksRouting(t *testing.T) {
	create := func(f *llmPlacementFixture, routing *gwmodels.LLMRoutingConfig) error {
		_, err := f.svc.createLLMConfig(context.Background(), llmPlacementOU, "proj", "agent",
			gwmodels.CreateAgentModelConfigRequest{Name: "cfg", Type: "llm", EnvMappings: map[string]gwmodels.EnvModelConfigRequest{
				"dev": {ProviderName: "managed-p", Routing: routing},
			}}, "user", platformAgentPolicy)
		return err
	}

	t.Run("invalid routing", func(t *testing.T) {
		f := newLLMPlacementFixture(t, "dev")
		f.provider("managed-p", gwmodels.GatewayHostingManaged)

		err := create(f, &gwmodels.LLMRoutingConfig{Strategy: "random"})

		require.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.Contains(t, err.Error(), "environment dev: ")
	})

	t.Run("a target the environment cannot reach", func(t *testing.T) {
		f := newLLMPlacementFixture(t, "dev")
		f.provider("managed-p", gwmodels.GatewayHostingManaged)
		f.provider("self-p", gwmodels.GatewayHostingSelfHosted)

		err := create(f, roundRobin(
			gwmodels.LLMRoutingTarget{ProviderName: "managed-p", Model: "gpt-4o"},
			gwmodels.LLMRoutingTarget{ProviderName: "self-p", Model: "gpt-4o"},
		))

		require.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.Contains(t, err.Error(), `LLM provider "self-p" in environment dev: `)
	})
}

func TestRequireRoutingPlacementsReportsAFailedLookup(t *testing.T) {
	f := newLLMPlacementFixture(t, "dev")

	err := f.svc.requireRoutingPlacements(context.Background(), llmPlacementOU, gwmodels.EnvModelConfigRequest{
		ProviderName: "managed-p", Routing: roundRobin(gwmodels.LLMRoutingTarget{ProviderName: "ghost", Model: "m"}),
	}, "dev", f.env("dev"), platformAgentPolicy)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get provider ghost")
}

// An update's routing is checked like a create's before any environment changes.
func TestUpdateLLMConfigChecksRouting(t *testing.T) {
	f := newLLMPlacementFixture(t, "dev")
	f.provider("managed-p", gwmodels.GatewayHostingManaged)
	configUUID := uuid.New()
	f.svc.agentConfigRepo = &gwrepomocks.AgentConfigurationRepositoryMock{
		GetByUUIDFunc: func(context.Context, uuid.UUID, string) (*gwmodels.AgentConfiguration, error) {
			return &gwmodels.AgentConfiguration{
				UUID: configUUID, ProjectName: "proj", AgentID: "agent", TypeID: gwmodels.AgentConfigTypeIDLLM,
			}, nil
		},
	}
	core := f.svc.ocClient.(*gwtest.Core)
	core.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
		return &modkit.Agent{Name: "agent", Provisioning: string(gwutil.ExternalAgent)}, nil
	}
	update := func(routing *gwmodels.LLMRoutingConfig) error {
		_, err := f.svc.Update(context.Background(), configUUID, llmPlacementOU, "proj", "agent",
			gwmodels.UpdateAgentModelConfigRequest{EnvMappings: map[string]gwmodels.EnvModelConfigRequest{
				"dev": {ProviderName: "managed-p", Routing: routing},
			}})
		return err
	}

	err := update(&gwmodels.LLMRoutingConfig{Strategy: "random"})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), "environment dev: ")

	err = update(roundRobin(gwmodels.LLMRoutingTarget{ProviderName: "ghost", Model: "m"}))
	require.ErrorIs(t, err, gwerr.ErrLLMProviderNotFound)
}

// proxyConfigFixture builds proxy configurations for the agent "helper" of project "shop", whose providers are
// found by handle and whose primary provider keys are minted through hub.
func proxyConfigFixture(t *testing.T, primary *gwmodels.LLMProvider, hub *stubEventHub, others ...*gwmodels.LLMProvider) *keyServiceFixture {
	t.Helper()
	var f *keyServiceFixture
	if hub == nil {
		f = newKeyServiceFixture(primary, &failingEventHub{})
	} else {
		f = newKeyServiceFixture(primary, hub)
	}
	f.svc.llmProviderRepo = providerLookup(append(others, primary)...)
	f.svc.ocClient = &gwtest.Core{GetProjectFunc: func(_ context.Context, _, name string) (*modkit.Project, error) {
		switch name {
		case "shop":
			return &modkit.Project{ID: uuid.NewString(), Name: name}, nil
		case "bad-id":
			return &modkit.Project{ID: "not-a-uuid", Name: name}, nil
		}
		return nil, errors.New("core unreachable")
	}}
	return f
}

// Building a new proxy fails, having created nothing it keeps, when its project, provider, routing or the provider's
// key cannot be had.
func TestBuildLLMProxyConfigFailsCleanly(t *testing.T) {
	agent := func(project string) *gwmodels.AgentConfiguration {
		return &gwmodels.AgentConfiguration{OUID: "org", ProjectName: project, AgentID: "helper", Name: "chat"}
	}
	primary := goldenProvider()
	claude := routingProvider("anthropic-claude", "anthropic")

	for name, tc := range map[string]struct {
		f       *keyServiceFixture
		project string
		mapping gwmodels.EnvModelConfigRequest
		is      error
		says    string
	}{
		"the project cannot be read": {
			f: proxyConfigFixture(t, primary, &stubEventHub{}), project: "gone",
			mapping: gwmodels.EnvModelConfigRequest{ProviderName: primary.Configuration.Handle},
			says:    "failed to get project",
		},
		"the provider cannot be read": {
			f: proxyConfigFixture(t, primary, &stubEventHub{}), project: "shop",
			mapping: gwmodels.EnvModelConfigRequest{ProviderName: "ghost"},
			says:    "failed to get provider",
		},
		"the project id is invalid": {
			f: proxyConfigFixture(t, primary, &stubEventHub{}), project: "bad-id",
			mapping: gwmodels.EnvModelConfigRequest{ProviderName: primary.Configuration.Handle},
			says:    "invalid project UUID",
		},
		"the routing is refused": {
			f: proxyConfigFixture(t, primary, &stubEventHub{}, claude), project: "shop",
			mapping: gwmodels.EnvModelConfigRequest{
				ProviderName: "anthropic-claude",
				Routing:      roundRobin(gwmodels.LLMRoutingTarget{ProviderName: primary.Configuration.Handle, Model: "gpt-4o"}),
			},
			is: httpx.ErrInvalidInput, says: "cannot be the primary provider",
		},
		"the provider's key cannot reach it": {
			f: proxyConfigFixture(t, queryKeyProvider(), &stubEventHub{}), project: "shop",
			mapping: gwmodels.EnvModelConfigRequest{ProviderName: primary.Configuration.Handle},
			is:      httpx.ErrInvalidInput, says: "api key location",
		},
		"the provider's key cannot be minted": {
			f: proxyConfigFixture(t, primary, nil), project: "shop",
			mapping: gwmodels.EnvModelConfigRequest{ProviderName: primary.Configuration.Handle},
			says:    "failed to create api key for provider",
		},
	} {
		t.Run(name, func(t *testing.T) {
			proxy, keyID, _, _, minted, err := tc.f.svc.buildLLMProxyConfig(context.Background(), agent(tc.project), "dev", tc.mapping)

			require.Error(t, err)
			if tc.is != nil {
				assert.ErrorIs(t, err, tc.is)
			}
			assert.Contains(t, err.Error(), tc.says)
			assert.Nil(t, proxy)
			assert.Empty(t, keyID)
			assert.Empty(t, minted)
		})
	}
}

// Updating a proxy fails, keeping the proxy as it was, when its new provider or routing cannot be had.
func TestBuildLLMProxyUpdateConfigFailsCleanly(t *testing.T) {
	primary := goldenProvider()
	claude := routingProvider("anthropic-claude", "anthropic")
	f := proxyConfigFixture(t, primary, &stubEventHub{}, claude)
	config := &gwmodels.AgentConfiguration{OUID: "org", ProjectName: "shop", AgentID: "helper", Name: "chat"}
	existing := goldenProxy()

	_, _, _, err := f.svc.buildLLMProxyUpdateConfig(context.Background(), config,
		gwmodels.EnvModelConfigRequest{ProviderName: "ghost"}, existing)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get provider")

	_, _, minted, err := f.svc.buildLLMProxyUpdateConfig(context.Background(), config, gwmodels.EnvModelConfigRequest{
		ProviderName: "anthropic-claude",
		Routing:      roundRobin(gwmodels.LLMRoutingTarget{ProviderName: primary.Configuration.Handle, Model: "gpt-4o"}),
	}, existing)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Empty(t, minted)
	assert.Equal(t, goldenProxy(), existing)
}

// Only an additional provider's auth is resolved: an entry without one is left as it is, and a document that leaves
// nothing to resolve comes back unchanged.
func TestResolveLLMProxySecretsResolvesOnlyAdditionalProvidersAuth(t *testing.T) {
	replace := func(ref deploymentSecret) (string, error) {
		if ref.path == "unreadable" {
			return "", errors.New("secret store unreachable")
		}
		return "plain-" + ref.path, nil
	}

	unrouted := "spec:\n  additionalProviders:\n    - handle: open\n"
	resolved, err := resolveLLMProxySecretsInYAML(unrouted, replace)
	require.NoError(t, err)
	assert.Equal(t, unrouted, resolved)

	resolved, err = resolveLLMProxySecretsInYAML(
		"spec:\n  additionalProviders:\n    - handle: open\n    - handle: keyed\n      auth:\n        secretRef: extra\n", replace,
	)
	require.NoError(t, err)
	assert.Contains(t, resolved, "value: plain-extra")
	assert.NotContains(t, resolved, "secretRef")

	_, err = resolveLLMProxySecretsInYAML("spec:\n  additionalProviders:\n    - just-a-name\n", replace)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "spec.additionalProviders[0]")

	_, err = resolveLLMProxySecretsInYAML(
		"spec:\n  additionalProviders:\n    - auth:\n        secretRef: unreadable\n", replace,
	)
	require.EqualError(t, err, "secret store unreachable")
}
