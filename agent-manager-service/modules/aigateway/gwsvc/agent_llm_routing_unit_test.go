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
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func intPtr(v int) *int { return &v }

func TestValidateRoutingRequest(t *testing.T) {
	target := func(provider, model string) gwmodels.LLMRoutingTarget {
		return gwmodels.LLMRoutingTarget{ProviderName: provider, Model: model}
	}
	tooMany := make([]gwmodels.LLMRoutingTarget, maxRoutingTargets+1)
	for i := range tooMany {
		tooMany[i] = target("openai", "m"+strings.Repeat("x", i))
	}
	tests := []struct {
		name    string
		routing gwmodels.LLMRoutingConfig
		wantErr string
	}{
		{name: "round robin", routing: gwmodels.LLMRoutingConfig{
			Strategy: "roundRobin",
			Targets:  []gwmodels.LLMRoutingTarget{target("openai", "gpt-4o"), target("anthropic", "claude")},
		}},
		{name: "weighted with suspension off", routing: gwmodels.LLMRoutingConfig{
			Strategy: "weighted", SuspendDuration: intPtr(0),
			Targets: []gwmodels.LLMRoutingTarget{{ProviderName: "openai", Model: "gpt-4o", Weight: intPtr(3)}},
		}},
		{name: "unknown strategy", routing: gwmodels.LLMRoutingConfig{
			Strategy: "random",
			Targets:  []gwmodels.LLMRoutingTarget{target("openai", "gpt-4o")},
		}, wantErr: "strategy"},
		{name: "no targets", routing: gwmodels.LLMRoutingConfig{Strategy: "roundRobin"}, wantErr: "at least one target"},
		{name: "too many targets", routing: gwmodels.LLMRoutingConfig{Strategy: "roundRobin", Targets: tooMany}, wantErr: "at most"},
		{name: "negative suspension", routing: gwmodels.LLMRoutingConfig{
			Strategy: "roundRobin", SuspendDuration: intPtr(-1),
			Targets: []gwmodels.LLMRoutingTarget{target("openai", "gpt-4o")},
		}, wantErr: "suspendDuration"},
		{name: "missing model", routing: gwmodels.LLMRoutingConfig{
			Strategy: "roundRobin",
			Targets:  []gwmodels.LLMRoutingTarget{target("openai", "")},
		}, wantErr: "needs a model"},
		{name: "missing provider", routing: gwmodels.LLMRoutingConfig{
			Strategy: "roundRobin",
			Targets:  []gwmodels.LLMRoutingTarget{target("", "gpt-4o")},
		}, wantErr: "needs a providerName"},
		{name: "zero weight", routing: gwmodels.LLMRoutingConfig{
			Strategy: "weighted",
			Targets:  []gwmodels.LLMRoutingTarget{{ProviderName: "openai", Model: "gpt-4o", Weight: intPtr(0)}},
		}, wantErr: "weight"},
		{name: "duplicate target", routing: gwmodels.LLMRoutingConfig{
			Strategy: "roundRobin",
			Targets:  []gwmodels.LLMRoutingTarget{target("openai", "gpt-4o"), target("openai", "gpt-4o")},
		}, wantErr: "twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRoutingRequest(&tt.routing)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, httpx.ErrInvalidInput)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestRoutingProviderHandlesSkipsThePrimaryAndRepeats(t *testing.T) {
	r := &gwmodels.LLMRoutingConfig{Targets: []gwmodels.LLMRoutingTarget{
		{ProviderName: "openai", Model: "a"},
		{ProviderName: "anthropic", Model: "b"},
		{ProviderName: "gemini", Model: "c"},
		{ProviderName: "anthropic", Model: "d"},
	}}
	assert.Equal(t, []string{"anthropic", "gemini"}, routingProviderHandles("openai", r))
	assert.Nil(t, routingProviderHandles("openai", nil))
}

// routedProxy is goldenProxy routing across its primary provider and an Anthropic provider.
func routedProxy(strategy string) *gwmodels.LLMProxy {
	proxy := goldenProxy()
	authType, header, ref := "api-key", "X-API-Key", "llm-proxies/"+proxy.UUID.String()+"/providers/anthropic-uuid/upstream-auth"
	proxy.Configuration.AdditionalProviders = []gwmodels.LLMProxyAdditionalProvider{{
		ProviderUUID: "anthropic-uuid", Handle: "anthropic-claude",
		Auth:        &gwmodels.UpstreamAuth{Type: &authType, Header: &header, SecretRef: &ref},
		Transformer: &gwmodels.LLMProxyTransformer{Type: "openai-to-anthropic-transformer", Version: "v0"},
	}}
	proxy.Configuration.Routing = &gwmodels.LLMProxyRouting{
		Strategy: strategy, SuspendDuration: intPtr(45),
		Targets: []gwmodels.LLMProxyRoutingTarget{
			{ProviderUUID: goldenProvider().UUID.String(), Model: "gpt-4o", Weight: 2},
			{ProviderUUID: "anthropic-uuid", Model: "claude-sonnet-4-5"},
		},
	}
	return proxy
}

func renderedSpec(t *testing.T, proxy *gwmodels.LLMProxy) map[string]any {
	t.Helper()
	out, err := renderLLMProxy(proxy, goldenProvider(), nil)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(out), &doc))
	return doc["spec"].(map[string]any)
}

func routingPolicyOf(t *testing.T, spec map[string]any) map[string]any {
	t.Helper()
	for _, p := range spec["policies"].([]any) {
		policy := p.(map[string]any)
		if strings.HasPrefix(policy["name"].(string), "model-") {
			return policy
		}
	}
	t.Fatal("no model routing policy rendered")
	return nil
}

func TestRenderLLMProxyRoundRobinRouting(t *testing.T) {
	spec := renderedSpec(t, routedProxy(gwmodels.LLMRoutingStrategyRoundRobin))

	assert.Equal(t, []any{map[string]any{
		"id": "anthropic-claude",
		"auth": map[string]any{
			"type": "api-key", "header": "X-API-Key",
			"secretRef": "llm-proxies/7a2d3b63-1e8f-4d2b-8b4f-1f6c7a8b9cad/providers/anthropic-uuid/upstream-auth",
		},
		"transformer": map[string]any{"type": "openai-to-anthropic-transformer", "version": "v0"},
	}}, spec["additionalProviders"])

	policy := routingPolicyOf(t, spec)
	assert.Equal(t, "model-round-robin", policy["name"])
	assert.Equal(t, "v1", policy["version"])
	path := policy["paths"].([]any)[0].(map[string]any)
	assert.Equal(t, "/chat/completions", path["path"])
	assert.Equal(t, []any{"POST"}, path["methods"])
	assert.Equal(t, map[string]any{
		"suspendDuration": 45,
		// The primary's target names no provider; a round robin carries no weights.
		"models": []any{
			map[string]any{"model": "gpt-4o"},
			map[string]any{"model": "claude-sonnet-4-5", "provider": "anthropic-claude"},
		},
	}, path["params"])
}

func TestRenderLLMProxyWeightedRoutingDefaultsWeightToOne(t *testing.T) {
	policy := routingPolicyOf(t, renderedSpec(t, routedProxy(gwmodels.LLMRoutingStrategyWeighted)))

	assert.Equal(t, "model-weighted-round-robin", policy["name"])
	params := policy["paths"].([]any)[0].(map[string]any)["params"].(map[string]any)
	assert.Equal(t, []any{
		map[string]any{"model": "gpt-4o", "weight": 2},
		map[string]any{"model": "claude-sonnet-4-5", "provider": "anthropic-claude", "weight": 1},
	}, params["models"])
}

func TestRenderLLMProxyWithoutRoutingIsUnchanged(t *testing.T) {
	spec := renderedSpec(t, goldenProxy())
	assert.NotContains(t, spec, "additionalProviders")
}

func TestRenderLLMProxyRefusesATargetOfAnUnknownProvider(t *testing.T) {
	proxy := routedProxy(gwmodels.LLMRoutingStrategyRoundRobin)
	proxy.Configuration.AdditionalProviders = nil

	_, err := renderLLMProxy(proxy, goldenProvider(), nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "not one of the proxy's providers")
}

func TestResolveLLMProxySecretsResolvesEveryProviderKey(t *testing.T) {
	content, err := renderLLMProxy(routedProxy(gwmodels.LLMRoutingStrategyRoundRobin), goldenProvider(), nil)
	require.NoError(t, err)
	var asked []string
	replace := func(ref deploymentSecret) (string, error) {
		asked = append(asked, ref.path)
		return "plain-" + ref.path[strings.LastIndex(ref.path[:len(ref.path)-len("/upstream-auth")], "/")+1:], nil
	}

	resolved, err := resolveLLMProxySecretsInYAML(content, replace)

	require.NoError(t, err)
	assert.Len(t, asked, 2, "the primary's and the additional provider's keys")
	assert.NotContains(t, resolved, "secretRef")
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(resolved), &doc))
	spec := doc["spec"].(map[string]any)
	extra := spec["additionalProviders"].([]any)[0].(map[string]any)["auth"].(map[string]any)
	assert.Equal(t, "plain-anthropic-uuid/upstream-auth", extra["value"])
	assert.NotEmpty(t, spec["provider"].(map[string]any)["auth"].(map[string]any)["value"])
}

func TestRoutingResponseNamesProvidersByHandle(t *testing.T) {
	proxy := routedProxy(gwmodels.LLMRoutingStrategyWeighted)

	got := routingResponse("openai-main", goldenProvider().UUID.String(), proxy.Configuration)

	assert.Equal(t, &gwmodels.LLMRoutingConfig{
		Strategy: "weighted", SuspendDuration: intPtr(45),
		Targets: []gwmodels.LLMRoutingTarget{
			{ProviderName: "openai-main", Model: "gpt-4o", Weight: intPtr(2)},
			{ProviderName: "anthropic-claude", Model: "claude-sonnet-4-5"},
		},
	}, got)
	assert.Nil(t, routingResponse("openai-main", "x", goldenProxy().Configuration))
}

// failingEventHub refuses every event, as an unreachable gateway does.
type failingEventHub struct{ stubEventHub }

func (*failingEventHub) PublishEvent(context.Context, string, eventhub.Event) error {
	return errors.New("gateway unreachable")
}

// keyServiceFixture is an agent configuration service whose provider keys are stored in memory and delivered to one
// gateway through hub.
type keyServiceFixture struct {
	svc     *agentConfigurationService
	stored  []string
	revoked []string
}

func newKeyServiceFixture(provider *gwmodels.LLMProvider, hub eventhub.EventHub) *keyServiceFixture {
	f := &keyServiceFixture{}
	providerRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) { return provider, nil },
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{{UUID: uuid.New()}}, nil
		},
	}
	apiKeyRepo := &gwrepomocks.APIKeyRepositoryMock{
		UpsertFunc: func(k *gwmodels.StoredAPIKey) error {
			f.stored = append(f.stored, k.Name)
			return nil
		},
		DeleteFunc: func(_, name string) error {
			f.revoked = append(f.revoked, name)
			return nil
		},
	}
	f.svc = &agentConfigurationService{
		llmProviderAPIKeyService: NewLLMProviderAPIKeyService(providerRepo, gatewayRepo, NewGatewayEventsService(hub), apiKeyRepo),
		logger:                   slog.New(slog.DiscardHandler),
	}
	return f
}

// Each key minted on an additional provider has a name of its own, so revoking a replaced one never removes a key a
// later update minted under the same proxy handle; a provider the proxy already holds a key for keeps it and its name.
func TestBuildAdditionalProvidersNamesEachMintedKey(t *testing.T) {
	provider := goldenProvider()
	f := newKeyServiceFixture(provider, &stubEventHub{})

	first, minted, err := f.svc.buildAdditionalProviders(context.Background(), "org", "agent-proxy",
		[]*gwmodels.LLMProvider{provider}, nil)
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.Len(t, minted, 1)
	assert.True(t, strings.HasPrefix(first[0].KeyName, "agent-proxy-"), first[0].KeyName)
	assert.Equal(t, first[0].KeyName, minted[0].keyID)

	again, minted, err := f.svc.buildAdditionalProviders(context.Background(), "org", "agent-proxy",
		[]*gwmodels.LLMProvider{provider}, nil)
	require.NoError(t, err)
	require.Len(t, minted, 1)
	assert.NotEqual(t, first[0].KeyName, again[0].KeyName)

	kept, minted, err := f.svc.buildAdditionalProviders(context.Background(), "org", "agent-proxy",
		[]*gwmodels.LLMProvider{provider}, first)
	require.NoError(t, err)
	assert.Empty(t, minted)
	assert.Equal(t, first[0].KeyName, kept[0].KeyName)
	assert.Same(t, first[0].Auth, kept[0].Auth)
}

// A key stored before its delivery failed is revoked along with the failed mint.
func TestBuildAdditionalProvidersRevokesAKeyWhoseDeliveryFailed(t *testing.T) {
	provider := goldenProvider()
	f := newKeyServiceFixture(provider, &failingEventHub{})

	_, minted, err := f.svc.buildAdditionalProviders(context.Background(), "org", "agent-proxy",
		[]*gwmodels.LLMProvider{provider}, nil)
	require.Error(t, err)
	assert.Empty(t, minted)
	require.Len(t, f.stored, 1)
	assert.Equal(t, f.stored, f.revoked)
}

// Revocation names each key by its own name, and a key from before keys had one by the proxy handle.
func TestRevokeAdditionalProviderKeysUsesEachKeysName(t *testing.T) {
	provider := goldenProvider()
	f := newKeyServiceFixture(provider, &stubEventHub{})
	auth := &gwmodels.UpstreamAuth{}

	errs := f.svc.revokeAdditionalProviderKeys(context.Background(), "org", "agent-proxy", []gwmodels.LLMProxyAdditionalProvider{
		{ProviderUUID: provider.UUID.String(), Auth: auth, KeyName: "agent-proxy-1a2b3c4d"},
		{ProviderUUID: provider.UUID.String(), Auth: auth},
		{ProviderUUID: provider.UUID.String()},
	})
	assert.Empty(t, errs)
	assert.Equal(t, []string{"agent-proxy-1a2b3c4d", "agent-proxy"}, f.revoked)
}

// An update whose save committed but whose reload failed says so, so the caller restores the prior configuration
// instead of revoking keys the saved one names; one that failed to save does not.
func TestLLMProxyUpdateMarksAFailureAfterTheSave(t *testing.T) {
	proxy := goldenProxy()
	reads := 0
	saveErr := error(nil)
	repo := &gwrepomocks.LLMProxyRepositoryMock{
		GetByIDFunc: func(string, string) (*gwmodels.LLMProxy, error) {
			reads++
			if reads > 1 {
				return nil, errors.New("database went away")
			}
			current := *proxy
			return &current, nil
		},
		UpdateFunc: func(context.Context, *gwmodels.LLMProxy, string, string) error { return saveErr },
	}
	svc := NewLLMProxyService(repo, nil)
	updates := *proxy
	updates.Configuration.Provider = ""

	_, err := svc.Update(context.Background(), proxy.Handle, "org", &updates)
	assert.ErrorIs(t, err, errProxyUpdateCommitted)

	reads, saveErr = 0, errors.New("write refused")
	_, err = svc.Update(context.Background(), proxy.Handle, "org", &updates)
	require.Error(t, err)
	assert.NotErrorIs(t, err, errProxyUpdateCommitted)
}

// Releasing revokes each dropped provider's key and forgets only those whose key is gone, so a failed revocation is
// retried by the next release; the failure is returned for callers that must not delete the proxy meanwhile.
func TestReleaseDroppedProvidersForgetsOnlyRevokedKeys(t *testing.T) {
	ok, failing, keyless := uuid.New(), uuid.New(), uuid.New()
	proxyUUID := uuid.New()
	var forgotten []gwmodels.LLMProxyProvider
	proxyRepo := &gwrepomocks.LLMProxyRepositoryMock{
		MarkDroppedProvidersFunc: func(context.Context, string, uuid.UUID) ([]gwmodels.LLMProxyProvider, error) {
			return []gwmodels.LLMProxyProvider{
				{ProviderUUID: ok, KeyName: "agent-proxy-aaaa1111", Releasing: true},
				{ProviderUUID: failing, KeyName: "agent-proxy-bbbb2222", Releasing: true},
				{ProviderUUID: keyless, Releasing: true},
			}, nil
		},
		ForgetProvidersFunc: func(_ context.Context, _ string, _ uuid.UUID, released []gwmodels.LLMProxyProvider) error {
			forgotten = released
			return nil
		},
		PendingKeyRevocationsFunc: func(context.Context, string) ([]gwmodels.PendingKeyRevocation, error) {
			return []gwmodels.PendingKeyRevocation{}, nil
		},
		RetirementsFunc: func(context.Context, string, time.Time) ([]gwmodels.LLMProxyRetirement, error) {
			return []gwmodels.LLMProxyRetirement{}, nil
		},
	}
	providerRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, id, _ string) (*gwmodels.LLMProvider, error) {
			if id == failing.String() {
				return nil, errors.New("database went away")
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
	apiKeyRepo := &gwrepomocks.APIKeyRepositoryMock{DeleteFunc: func(string, string) error { return nil }}
	svc := &agentConfigurationService{
		llmProxyService: NewLLMProxyService(proxyRepo, providerRepo),
		llmProviderAPIKeyService: NewLLMProviderAPIKeyService(providerRepo, gatewayRepo,
			NewGatewayEventsService(&stubEventHub{}), apiKeyRepo),
		logger: slog.New(slog.DiscardHandler),
	}

	errs := svc.releaseDroppedProviders(context.Background(), "org", "agent-proxy", proxyUUID)
	require.Len(t, errs, 1)
	assert.Contains(t, errs[0].Error(), "agent-proxy-bbbb2222")
	require.Len(t, forgotten, 2)
	assert.Equal(t, ok, forgotten[0].ProviderUUID)
	assert.Equal(t, "agent-proxy-aaaa1111", forgotten[0].KeyName, "a record is forgotten under the key it was released with")
	assert.Equal(t, keyless, forgotten[1].ProviderUUID)

	assert.Empty(t, svc.releaseDroppedProviders(context.Background(), "org", "agent-proxy", uuid.Nil),
		"a proxy with no id has nothing recorded to release")
}

// A replaced proxy's keys are recorded before it goes; each pending key is revoked and forgotten, and one whose
// revocation fails stays pending for a later save.
func TestRetireProxyKeysRecordsThenRevokesPendingKeys(t *testing.T) {
	good, failing := uuid.New(), uuid.New()
	proxyUUID := uuid.New()
	var recorded []string
	var forgotten []string
	proxyRepo := &gwrepomocks.LLMProxyRepositoryMock{
		RecordKeyRevocationsFunc: func(_ context.Context, _ string, id uuid.UUID, fallback string) error {
			recorded = append(recorded, id.String()+"/"+fallback)
			return nil
		},
		PendingKeyRevocationsFunc: func(context.Context, string) ([]gwmodels.PendingKeyRevocation, error) {
			return []gwmodels.PendingKeyRevocation{
				{ProviderUUID: good, KeyName: "agent-proxy-aaaa1111"},
				{ProviderUUID: failing, KeyName: "agent-proxy-bbbb2222"},
			}, nil
		},
		ForgetKeyRevocationFunc: func(_ context.Context, _ uuid.UUID, keyName string) error {
			forgotten = append(forgotten, keyName)
			return nil
		},
	}
	svc := pendingKeyFixture(proxyRepo, failing)

	failed, err := svc.retireProxyKeys(context.Background(), "org", "agent-proxy", proxyUUID)
	require.NoError(t, err)
	assert.Equal(t, 1, failed)
	assert.Equal(t, []string{proxyUUID.String() + "/agent-proxy"}, recorded,
		"a key recorded without a name is the one named after the proxy")
	assert.Equal(t, []string{"agent-proxy-aaaa1111"}, forgotten, "a key whose revocation failed stays pending")

	failed, err = svc.retireProxyKeys(context.Background(), "org", "agent-proxy", uuid.Nil)
	require.NoError(t, err)
	assert.Zero(t, failed, "a proxy with no id has nothing recorded to retire")
}

// When the keys cannot be recorded, retiring fails so the caller keeps the proxy, the only record of them.
func TestRetireProxyKeysKeepsTheProxyWhenRecordingFails(t *testing.T) {
	proxyRepo := &gwrepomocks.LLMProxyRepositoryMock{
		RecordKeyRevocationsFunc: func(context.Context, string, uuid.UUID, string) error {
			return errors.New("database went away")
		},
	}
	svc := pendingKeyFixture(proxyRepo, uuid.Nil)
	_, err := svc.retireProxyKeys(context.Background(), "org", "agent-proxy", uuid.New())
	require.Error(t, err)
	assert.Empty(t, proxyRepo.PendingKeyRevocationsCalls(), "nothing is revoked from an unrecorded list")
}

// A failure to list pending keys is reported, not swallowed.
func TestRevokePendingProviderKeysReportsAListFailure(t *testing.T) {
	proxyRepo := &gwrepomocks.LLMProxyRepositoryMock{
		PendingKeyRevocationsFunc: func(context.Context, string) ([]gwmodels.PendingKeyRevocation, error) {
			return nil, errors.New("database went away")
		},
	}
	assert.Len(t, pendingKeyFixture(proxyRepo, uuid.Nil).revokePendingProviderKeys(context.Background(), "org"), 1)
}

// pendingKeyFixture is a service whose provider key revocations fail for the failing provider only.
func pendingKeyFixture(proxyRepo *gwrepomocks.LLMProxyRepositoryMock, failing uuid.UUID) *agentConfigurationService {
	providerRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, id, _ string) (*gwmodels.LLMProvider, error) {
			if id == failing.String() {
				return nil, errors.New("database went away")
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
	apiKeyRepo := &gwrepomocks.APIKeyRepositoryMock{DeleteFunc: func(string, string) error { return nil }}
	return &agentConfigurationService{
		llmProxyService: NewLLMProxyService(proxyRepo, providerRepo),
		llmProviderAPIKeyService: NewLLMProviderAPIKeyService(providerRepo, gatewayRepo,
			NewGatewayEventsService(&stubEventHub{}), apiKeyRepo),
		logger: slog.New(slog.DiscardHandler),
	}
}

// retireFixture is a service whose proxies the repository resolves through proxyRepo, for undeploy and delete alike.
func retireFixture(proxyRepo *gwrepomocks.LLMProxyRepositoryMock) *agentConfigurationService {
	svc := pendingKeyFixture(proxyRepo, uuid.Nil)
	svc.llmProxyDeploymentService = &LLMProxyDeploymentService{proxyRepo: proxyRepo}
	return svc
}

// retiringRepo is a repository for a proxy no configuration uses, with no keys pending; lookups find no proxy unless
// a test says otherwise.
func retiringRepo() *gwrepomocks.LLMProxyRepositoryMock {
	return &gwrepomocks.LLMProxyRepositoryMock{
		IsMappedFunc:             func(context.Context, uuid.UUID) (bool, error) { return false, nil },
		RecordKeyRevocationsFunc: func(context.Context, string, uuid.UUID, string) error { return nil },
		PendingKeyRevocationsFunc: func(context.Context, string) ([]gwmodels.PendingKeyRevocation, error) {
			return []gwmodels.PendingKeyRevocation{}, nil
		},
		GetByIDFunc: func(string, string) (*gwmodels.LLMProxy, error) { return nil, gorm.ErrRecordNotFound },
		GetByIDCtxFunc: func(context.Context, string, string) (*gwmodels.LLMProxy, error) {
			return nil, gorm.ErrRecordNotFound
		},
		ForgetRetirementFunc: func(context.Context, uuid.UUID) error { return nil },
	}
}

// A retirement retried after the proxy went records its keys and forgets the retirement.
func TestRetireProxyForgetsTheRetirementOfAProxyAlreadyGone(t *testing.T) {
	repo := retiringRepo()
	proxyUUID := uuid.New()
	errs := retireFixture(repo).retireProxy(context.Background(), "org", "agent-proxy", proxyUUID)
	assert.Empty(t, errs)
	require.Len(t, repo.RecordKeyRevocationsCalls(), 1)
	require.Len(t, repo.ForgetRetirementCalls(), 1)
	assert.Equal(t, proxyUUID, repo.ForgetRetirementCalls()[0].ProxyUUID)
}

// A proxy a configuration uses again, after its update rolled back, is kept, and its retirement forgotten.
func TestRetireProxyKeepsAProxyInUseAgain(t *testing.T) {
	repo := retiringRepo()
	repo.IsMappedFunc = func(context.Context, uuid.UUID) (bool, error) { return true, nil }
	errs := retireFixture(repo).retireProxy(context.Background(), "org", "agent-proxy", uuid.New())
	assert.Empty(t, errs)
	assert.Empty(t, repo.RecordKeyRevocationsCalls(), "nothing of a proxy in use is revoked")
	assert.Empty(t, repo.GetByIDCalls(), "a proxy in use is not undeployed")
	assert.Len(t, repo.ForgetRetirementCalls(), 1)
}

// Whatever step fails, the retirement stays for a later save to retry.
func TestRetireProxyKeepsTheRetirementWhenAStepFails(t *testing.T) {
	boom := errors.New("database went away")
	for name, breakIt := range map[string]func(*gwrepomocks.LLMProxyRepositoryMock){
		"checking use": func(r *gwrepomocks.LLMProxyRepositoryMock) {
			r.IsMappedFunc = func(context.Context, uuid.UUID) (bool, error) { return false, boom }
		},
		"recording keys": func(r *gwrepomocks.LLMProxyRepositoryMock) {
			r.RecordKeyRevocationsFunc = func(context.Context, string, uuid.UUID, string) error { return boom }
		},
		"undeploying": func(r *gwrepomocks.LLMProxyRepositoryMock) {
			r.GetByIDFunc = func(string, string) (*gwmodels.LLMProxy, error) { return nil, boom }
		},
		"deleting": func(r *gwrepomocks.LLMProxyRepositoryMock) {
			r.GetByIDCtxFunc = func(context.Context, string, string) (*gwmodels.LLMProxy, error) { return nil, boom }
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo := retiringRepo()
			breakIt(repo)
			errs := retireFixture(repo).retireProxy(context.Background(), "org", "agent-proxy", uuid.New())
			assert.NotEmpty(t, errs)
			assert.Empty(t, repo.ForgetRetirementCalls())
		})
	}
	assert.Empty(t, retireFixture(retiringRepo()).retireProxy(context.Background(), "org", "agent-proxy", uuid.Nil),
		"a proxy with no id has nothing to retire")
}

// A later save retries only retirements old enough that the update which recorded them has finished.
func TestRetireAbandonedProxiesRetriesOnlyOldRetirements(t *testing.T) {
	repo := retiringRepo()
	stale := uuid.New()
	var cutoff time.Time
	repo.RetirementsFunc = func(_ context.Context, _ string, before time.Time) ([]gwmodels.LLMProxyRetirement, error) {
		cutoff = before
		return []gwmodels.LLMProxyRetirement{{ProxyUUID: stale, ProxyHandle: "old-proxy"}}, nil
	}
	retireFixture(repo).retireAbandonedProxies(context.Background(), "org")
	assert.WithinDuration(t, time.Now().Add(-retirementGrace), cutoff, time.Minute)
	require.Len(t, repo.ForgetRetirementCalls(), 1)
	assert.Equal(t, stale, repo.ForgetRetirementCalls()[0].ProxyUUID)

	repo.RetirementsFunc = func(context.Context, string, time.Time) ([]gwmodels.LLMProxyRetirement, error) {
		return nil, errors.New("database went away")
	}
	retireFixture(repo).retireAbandonedProxies(context.Background(), "org")
	assert.Len(t, repo.ForgetRetirementCalls(), 1, "nothing more is retired when listing fails")
}
