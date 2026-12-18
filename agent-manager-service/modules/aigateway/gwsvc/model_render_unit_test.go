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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func ptr[T any](v T) *T { return &v }

// renderedModel renders m and reads it back.
func renderedModel(t *testing.T, m *gwmodels.Model, creds map[int]*ModelTargetAuth) modelYAML {
	t.Helper()
	content, err := renderModel(m, creds)
	require.NoError(t, err)
	var out modelYAML
	require.NoError(t, yaml.Unmarshal(content, &out))
	return out
}

// A Model's targets name providers by handle, its endpoints default to the built-in one, and only the targets given
// a credential carry one.
func TestRenderModelNamesProvidersByHandle(t *testing.T) {
	m := &gwmodels.Model{
		Core: modkit.Model{
			Handle: "gpt-4o", DisplayName: "GPT 4o", Version: "v1.0", ModelName: "gpt-4o",
			Targets: []modkit.ModelTarget{
				{ProviderID: uuid.NewString(), Provider: "openai-prod", Name: "gpt-4o"},
				{ProviderID: uuid.NewString(), Provider: "azure-eu", Name: "gpt-4o", Alias: "az"},
			},
			Routing: &modkit.ModelRouting{Policy: "model-round-robin", Version: "v1", Params: map[string]any{"x": "y"}},
		},
		Gateway: &gwmodels.ModelGateway{Policies: []gwmodels.GatewayPolicy{{Name: "token-limit", Version: "v1"}}},
	}

	got := renderedModel(t, m, map[int]*ModelTargetAuth{1: {Type: "api-key", Header: "api-key", SecretRef: "ref"}})

	assert.Equal(t, gwmodels.KindModel, got.Kind)
	assert.Equal(t, "gpt-4o", got.Metadata.Name)
	assert.Equal(t, []string{gwmodels.DefaultModelEndpointHandle}, got.Spec.Endpoints)
	require.Len(t, got.Spec.Targets, 2)
	assert.Equal(t, "openai-prod", got.Spec.Targets[0].Provider)
	assert.Nil(t, got.Spec.Targets[0].Auth, "a target with no credential renders none")
	assert.Equal(t, "azure-eu", got.Spec.Targets[1].Provider)
	assert.Equal(t, "az", got.Spec.Targets[1].Alias)
	require.NotNil(t, got.Spec.Targets[1].Auth)
	assert.Equal(t, "ref", got.Spec.Targets[1].Auth.SecretRef)
	require.NotNil(t, got.Spec.Routing)
	assert.Equal(t, "model-round-robin", got.Spec.Routing.Policy.Name)
	assert.Equal(t, "v1", got.Spec.Routing.Policy.Version)
	assert.Equal(t, []gwmodels.GatewayPolicy{{Name: "token-limit", Version: "v1"}}, got.Spec.Policies)
}

func TestRenderModelRefusesWhatTheGatewayWouldNot(t *testing.T) {
	_, err := renderModel(&gwmodels.Model{Core: modkit.Model{Handle: "m"}, Gateway: &gwmodels.ModelGateway{}}, nil)
	assert.ErrorContains(t, err, "at least one target")

	_, err = renderModel(&gwmodels.Model{
		Core:    modkit.Model{Handle: "m", Targets: []modkit.ModelTarget{{ProviderID: "p-1", Name: "x"}}},
		Gateway: &gwmodels.ModelGateway{},
	}, nil)
	assert.ErrorContains(t, err, "provider p-1 not found", "a target whose provider the core no longer has")
}

func renderedEndpoint(t *testing.T, e *gwmodels.ModelEndpoint, providers map[uuid.UUID]gwmodels.ModelProviderRef) modelEndpointYAML {
	t.Helper()
	content, err := renderModelEndpoint(e, providers)
	require.NoError(t, err)
	var out modelEndpointYAML
	require.NoError(t, yaml.Unmarshal(content, &out))
	return out
}

func partnersEndpoint(cfg gwmodels.ModelEndpointGateway) *gwmodels.ModelEndpoint {
	return &gwmodels.ModelEndpoint{
		Core:    modkit.ModelEndpoint{Handle: "partners", DisplayName: "Partners", Version: "v1.0", Context: "/partners/v1", InboundFormat: "openai"},
		Gateway: &cfg,
	}
}

// The policy list is always explicit: an omitted list would turn the gateway's api-key-auth on, an empty one serves
// the endpoint open.
func TestRenderModelEndpointPolicyListIsExplicit(t *testing.T) {
	secured := renderedEndpoint(t, partnersEndpoint(gwmodels.ModelEndpointGateway{
		Security: gwmodels.ModelEndpointSecurity{Enabled: true},
		Policies: []gwmodels.GatewayPolicy{{Name: "token-limit", Version: "v1"}},
	}), nil)
	require.Len(t, secured.Spec.Policies, 2)
	assert.Equal(t, apiKeyAuthPolicyName, secured.Spec.Policies[0].Name, "api-key-auth comes first")
	assert.Equal(t, "token-limit", secured.Spec.Policies[1].Name)
	assert.Equal(t, "/partners/v1", secured.Spec.Context)
	assert.Equal(t, "openai", secured.Spec.InboundTemplate)

	content, err := renderModelEndpoint(partnersEndpoint(gwmodels.ModelEndpointGateway{}), nil)
	require.NoError(t, err)
	assert.Contains(t, string(content), "policies: []", "an open endpoint renders an empty list, not none")
}

// A template transformer carries the paths it writes upstream, which the gateway checks a provider's access control
// against; a 'none' one rewrites nothing and carries none, which the gateway would refuse. A provider transformer
// names the provider by handle.
func TestRenderModelEndpointTransformers(t *testing.T) {
	provider := uuid.New()
	got := renderedEndpoint(t, partnersEndpoint(gwmodels.ModelEndpointGateway{
		Transformers: []gwmodels.ModelEndpointTransformer{
			{Template: ptr("anthropic"), Type: "openai-to-anthropic-transformer", Version: ptr("v0")},
			{Template: ptr("mistralai"), Type: "none"},
			{ProviderID: ptr(provider.String()), Type: "openai-to-gemini-transformer", Version: ptr("v0")},
		},
	}), map[uuid.UUID]gwmodels.ModelProviderRef{provider: {UUID: provider, Handle: "gemini-prod"}})

	require.Len(t, got.Spec.Transformers, 3)
	assert.Equal(t, []string{"/v1/messages"}, got.Spec.Transformers[0].UpstreamPaths)
	assert.Equal(t, "v0", got.Spec.Transformers[0].Version)
	assert.Equal(t, "none", got.Spec.Transformers[1].Type)
	assert.Empty(t, got.Spec.Transformers[1].UpstreamPaths)
	assert.Empty(t, got.Spec.Transformers[1].Version)
	assert.Equal(t, "gemini-prod", got.Spec.Transformers[2].Provider)
	assert.Empty(t, got.Spec.Transformers[2].Template)

	_, err := renderModelEndpoint(partnersEndpoint(gwmodels.ModelEndpointGateway{
		Transformers: []gwmodels.ModelEndpointTransformer{{ProviderID: ptr(uuid.NewString()), Type: "t"}},
	}), nil)
	assert.ErrorContains(t, err, "not found", "a transformer whose provider is gone")
}

// A new OpenAI-format endpoint starts with the gateway's seed transformers, each at v0 with its upstream paths.
func TestDefaultModelEndpointTransformersMatchTheSeed(t *testing.T) {
	seed := DefaultModelEndpointTransformers()
	templates := make([]string, 0, len(seed))
	for _, tr := range seed {
		require.NotNil(t, tr.Template)
		templates = append(templates, *tr.Template)
		assert.Equal(t, "v0", *tr.Version)
		assert.NotEmpty(t, defaultTransformerPaths[*tr.Template], "%s has upstream paths", *tr.Template)
		assert.True(t, defaultEndpointTemplates[*tr.Template], "the built-in endpoint serves %s", *tr.Template)
	}
	assert.ElementsMatch(t, []string{"azure-openai", "anthropic", "gemini", "awsbedrock", "mistralai"}, templates)
}

// An endpoint serves a target whose provider speaks its format, or one a transformer covers by provider or template.
// The built-in endpoint serves the templates its seed covers.
func TestEndpointServesNeedsATransformerPerForeignTemplate(t *testing.T) {
	openai, anthropic, cohere := uuid.New(), uuid.New(), uuid.New()
	providers := map[uuid.UUID]gwmodels.ModelProviderRef{
		openai:    {UUID: openai, Handle: "openai-prod", Template: "openai"},
		anthropic: {UUID: anthropic, Handle: "claude", Template: "anthropic"},
		cohere:    {UUID: cohere, Handle: "cohere", Template: "cohere"},
	}
	target := func(id uuid.UUID) []modkit.ModelTarget {
		return []modkit.ModelTarget{{ProviderID: id.String(), Name: "m"}}
	}

	assert.NoError(t, endpointServes("partners", "openai", nil, target(openai), providers), "same format")
	err := endpointServes("partners", "openai", nil, target(anthropic), providers)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Equal(t, "endpoint partners has no transformer for provider claude (template anthropic)", endpointServeReason(err))
	assert.NoError(t, endpointServes("partners", "openai",
		[]gwmodels.ModelEndpointTransformer{{Template: ptr("anthropic"), Type: "none"}}, target(anthropic), providers),
		"a 'none' transformer covers the template")
	assert.NoError(t, endpointServes("partners", "openai",
		[]gwmodels.ModelEndpointTransformer{{ProviderID: ptr(anthropic.String()), Type: "t"}}, target(anthropic), providers),
		"a provider transformer covers the provider")

	assert.NoError(t, endpointServes(gwmodels.DefaultModelEndpointHandle, "openai", nil, target(anthropic), providers))
	assert.ErrorContains(t, endpointServes(gwmodels.DefaultModelEndpointHandle, "openai", nil, target(cohere), providers),
		"endpoint openai has no transformer for provider cohere")

	assert.NoError(t, endpointServes("partners", "openai", nil, []modkit.ModelTarget{{ProviderID: uuid.NewString()}}, providers),
		"a provider the core no longer has is not this check's")
}

func TestCheckPoliciesNeedsANameAndAMajorVersion(t *testing.T) {
	assert.NoError(t, checkPolicies("policies", []gwmodels.GatewayPolicy{{Name: "p", Version: "v1"}}))
	assert.ErrorContains(t, checkPolicies("policies", []gwmodels.GatewayPolicy{{Name: "p", Version: "v1.0"}}), "policies[0]")
	assert.ErrorContains(t, checkPolicies("faultPolicies", []gwmodels.GatewayPolicy{{Version: "v1"}}), "faultPolicies[0]")
}
