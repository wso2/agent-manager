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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// mistralaiLikeTemplate mirrors the shape the built-in templates actually serve, as
// observed live: an endpoint URL plus an api-key auth block with a "Bearer " prefix.
func mistralaiLikeTemplate() modkit.LLMProviderTemplate {
	return modkit.LLMProviderTemplate{
		Handle:          "mistralai",
		BuiltIn:         true,
		EndpointURL:     "https://api.mistral.ai",
		AuthType:        "api-key",
		AuthHeader:      "Authorization",
		AuthValuePrefix: "Bearer ",
	}
}

func providerWithUpstream(upstream *gwmodels.UpstreamConfig) *gwmodels.LLMProvider {
	return &gwmodels.LLMProvider{
		Configuration: gwmodels.LLMProviderConfig{
			Handle:   "diag",
			Name:     "Diag",
			Version:  "v1.0",
			Template: "mistralai",
			Upstream: upstream,
		},
	}
}

// The core of #1667: every client documents the endpoint URL as inherited from the
// template, but no layer filled it in, so the deployed proxy had no upstream URL and
// the empty value was silently dropped from the gateway config.
func TestApplyTemplateUpstreamDefaults_FillsURLAndAuthWhenAbsent(t *testing.T) {
	provider := providerWithUpstream(nil)

	applyTemplateUpstreamDefaults(provider, mistralaiLikeTemplate())

	main := provider.Configuration.Upstream.Main
	require.NotNil(t, main)
	assert.Equal(t, "https://api.mistral.ai", main.URL)
	require.NotNil(t, main.Auth)
	assert.Equal(t, "api-key", *main.Auth.Type)
	assert.Equal(t, "Authorization", *main.Auth.Header)
}

// Live evidence showed a created provider carrying auth with a type and a value but
// no header at all, so even a provider with a URL could not authenticate upstream.
func TestApplyTemplateUpstreamDefaults_FillsHeaderOnCallerSuppliedAuth(t *testing.T) {
	provider := providerWithUpstream(&gwmodels.UpstreamConfig{
		Main: &gwmodels.UpstreamEndpoint{
			Auth: &gwmodels.UpstreamAuth{
				Type:  strPtr("api-key"),
				Value: strPtr("sk-caller-key"),
			},
		},
	})

	applyTemplateUpstreamDefaults(provider, mistralaiLikeTemplate())

	main := provider.Configuration.Upstream.Main
	assert.Equal(t, "https://api.mistral.ai", main.URL)
	assert.Equal(t, "Authorization", *main.Auth.Header)
	assert.Equal(t, "Bearer sk-caller-key", *main.Auth.Value,
		"the template's value prefix must be applied to the credential")
}

func TestApplyTemplateUpstreamDefaults_DoesNotDoublePrefix(t *testing.T) {
	provider := providerWithUpstream(&gwmodels.UpstreamConfig{
		Main: &gwmodels.UpstreamEndpoint{
			Auth: &gwmodels.UpstreamAuth{Value: strPtr("Bearer sk-already-prefixed")},
		},
	})

	applyTemplateUpstreamDefaults(provider, mistralaiLikeTemplate())

	assert.Equal(t, "Bearer sk-already-prefixed", *provider.Configuration.Upstream.Main.Auth.Value)
}

func TestApplyTemplateUpstreamDefaults_CallerValuesWin(t *testing.T) {
	provider := providerWithUpstream(&gwmodels.UpstreamConfig{
		Main: &gwmodels.UpstreamEndpoint{
			URL: "https://proxy.internal/mistral",
			Auth: &gwmodels.UpstreamAuth{
				Type:   strPtr("none"),
				Header: strPtr("X-Custom-Key"),
			},
		},
	})

	applyTemplateUpstreamDefaults(provider, mistralaiLikeTemplate())

	main := provider.Configuration.Upstream.Main
	assert.Equal(t, "https://proxy.internal/mistral", main.URL)
	assert.Equal(t, "none", *main.Auth.Type)
	assert.Equal(t, "X-Custom-Key", *main.Auth.Header)
}

// A URL with no credential used to leave auth omitted entirely; the template's
// scheme now applies so the provider is at least coherent.
func TestApplyTemplateUpstreamDefaults_URLOnlyStillGetsTheAuthScheme(t *testing.T) {
	provider := providerWithUpstream(&gwmodels.UpstreamConfig{
		Main: &gwmodels.UpstreamEndpoint{URL: "https://proxy.internal/mistral"},
	})

	applyTemplateUpstreamDefaults(provider, mistralaiLikeTemplate())

	auth := provider.Configuration.Upstream.Main.Auth
	require.NotNil(t, auth)
	assert.Equal(t, "api-key", *auth.Type)
	assert.Equal(t, "Authorization", *auth.Header)
	assert.Nil(t, auth.Value)
}

func TestApplyTemplateUpstreamDefaults_TemplateWithoutMetadataChangesNothing(t *testing.T) {
	provider := providerWithUpstream(nil)

	applyTemplateUpstreamDefaults(provider, modkit.LLMProviderTemplate{Handle: "bare"})

	assert.Nil(t, provider.Configuration.Upstream)
}

func TestValidateProviderVersion(t *testing.T) {
	for _, valid := range []string{"v1.0", "v2.11", "v10.0"} {
		assert.NoError(t, validateProviderVersion(valid), "version %q should be accepted", valid)
	}
	// "v1" is what the CLI sent by default and the server accepted without complaint,
	// despite the spec pattern.
	for _, invalid := range []string{"v1", "1.0", "v1.0.0", "", "latest"} {
		err := validateProviderVersion(invalid)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, "version %q should be rejected", invalid)
	}
}

// serviceWithTemplates builds a service that reads templates through a core
// answering with get.
func serviceWithTemplates(get func(ctx context.Context, orgID, handle string) (modkit.LLMProviderTemplate, error)) *LLMProviderService {
	return &LLMProviderService{core: &gwtest.Core{GetLLMProviderTemplateFunc: get}}
}

func TestResolveTemplate_ReadsTheCoreTemplate(t *testing.T) {
	svc := serviceWithTemplates(func(_ context.Context, orgID, handle string) (modkit.LLMProviderTemplate, error) {
		assert.Equal(t, "inhouse", handle)
		assert.Equal(t, "ou-acme", orgID)
		return modkit.LLMProviderTemplate{Handle: handle, EndpointURL: "https://llm.internal"}, nil
	})

	resolved, err := svc.resolveTemplate(context.Background(), "inhouse", "ou-acme")

	require.NoError(t, err)
	assert.Equal(t, "https://llm.internal", resolved.EndpointURL)
}

func TestResolveTemplate_UnknownHandleIsTemplateNotFound(t *testing.T) {
	svc := serviceWithTemplates(func(context.Context, string, string) (modkit.LLMProviderTemplate, error) {
		return modkit.LLMProviderTemplate{}, modkit.ErrNotFound
	})

	_, err := svc.resolveTemplate(context.Background(), "ghost", "ou-acme")

	assert.ErrorIs(t, err, gwerr.ErrLLMProviderTemplateNotFound)
}

func TestResolveTemplate_CoreErrorIsNotMaskedAsNotFound(t *testing.T) {
	boom := errors.New("connection refused")
	svc := serviceWithTemplates(func(context.Context, string, string) (modkit.LLMProviderTemplate, error) {
		return modkit.LLMProviderTemplate{}, boom
	})

	_, err := svc.resolveTemplate(context.Background(), "inhouse", "ou-acme")

	assert.ErrorIs(t, err, boom)
	assert.NotErrorIs(t, err, gwerr.ErrLLMProviderTemplateNotFound)
}
