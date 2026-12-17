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
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// itemErrorText is err's text when the gateway may see it, and "" when only "import failed" reaches it.
func itemErrorText(err error) string {
	var ie *itemError
	if errors.As(err, &ie) {
		return ie.msg
	}
	return ""
}

func pushedProviderConfig(t *testing.T, spec map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kindLLMProvider,
		"metadata": map[string]any{"name": "openai"}, "spec": spec,
	})
	require.NoError(t, err)
	return raw
}

func pushedProviderSpec() map[string]any {
	return map[string]any{
		"displayName": "OpenAI on GW", "version": "v1.0", "context": "/openai", "vhost": "llm.example.com",
		"template": "openai",
		"upstream": map[string]any{
			"url":  "https://api.openai.com/v1",
			"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": `{{ env "OPENAI_KEY" }}`},
		},
		"resilience": map[string]any{"timeout": "5s"},
		"policies": []any{
			map[string]any{"name": "word-count-guardrail", "version": "v1", "paths": []any{
				map[string]any{"path": "/chat", "methods": []any{"POST"}, "params": map[string]any{"max": 10}},
			}},
			map[string]any{"name": apiKeyAuthPolicyName, "version": apiKeyAuthPolicyVersion, "paths": []any{
				map[string]any{"path": "/*", "methods": []any{"*"}, "params": map[string]any{"key": "X-API-Key", "in": "header"}},
			}},
		},
	}
}

func TestProviderFromPushMapsCoreAndGatewayFields(t *testing.T) {
	provider, gw, err := providerFromPush(pushedProviderConfig(t, pushedProviderSpec()))

	require.NoError(t, err)
	assert.Equal(t, "openai", provider.Handle)
	assert.Equal(t, "OpenAI on GW", provider.DisplayName)
	assert.Equal(t, "openai", provider.Template)
	require.NotNil(t, provider.Main)
	assert.Equal(t, "https://api.openai.com/v1", provider.Main.URL)
	assert.Equal(t, "api-key", provider.Main.AuthType)
	assert.Equal(t, "Authorization", provider.Main.AuthHeader)
	require.NotNil(t, provider.Main.Credential)
	assert.Equal(t, `{{ env "OPENAI_KEY" }}`, *provider.Main.Credential, "the pushed text is kept as it is")
	assert.Nil(t, provider.Sandbox)

	require.NotNil(t, gw.Context)
	assert.Equal(t, "/openai", *gw.Context)
	require.NotNil(t, gw.VHost)
	assert.Equal(t, "llm.example.com", *gw.VHost)
	require.NotNil(t, gw.Resilience)
	require.Len(t, gw.Policies, 1, "the api-key-auth policy becomes security")
	assert.Equal(t, "word-count-guardrail", gw.Policies[0].Name)
	require.NotNil(t, gw.Security)
	require.NotNil(t, gw.Security.APIKey)
	assert.Equal(t, "X-API-Key", gw.Security.APIKey.Key)
	assert.Equal(t, "header", gw.Security.APIKey.In)
}

// A pushed exposure and API version are kept: a Models-only provider stays Models only, and Models send the version.
func TestProviderFromPushKeepsExposureAndAPIVersion(t *testing.T) {
	spec := pushedProviderSpec()
	spec["exposure"] = "none"
	spec["upstream"].(map[string]any)["apiVersion"] = "2024-10-21"

	provider, gw, err := providerFromPush(pushedProviderConfig(t, spec))

	require.NoError(t, err)
	assert.Equal(t, "none", gw.Exposure)
	assert.Equal(t, "2024-10-21", provider.Main.APIVersion)

	_, gw, err = providerFromPush(pushedProviderConfig(t, pushedProviderSpec()))
	require.NoError(t, err)
	assert.Empty(t, gw.Exposure, "no exposure is the route default")
}

func TestProviderFromPushResolvesUpstreamRef(t *testing.T) {
	spec := pushedProviderSpec()
	spec["upstream"] = map[string]any{"ref": "openai-def"}
	spec["upstreamDefinitions"] = []any{map[string]any{
		"name": "openai-def", "basePath": "/v1", "upstreams": []any{map[string]any{"url": "https://api.openai.com"}},
	}}

	provider, _, err := providerFromPush(pushedProviderConfig(t, spec))

	require.NoError(t, err)
	assert.Equal(t, "https://api.openai.com/v1", provider.Main.URL)
	assert.Empty(t, provider.Main.Ref, "the core needs the url, not the reference")
}

func TestProviderFromPushFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(map[string]any)
		want   string
	}{
		"no display name": {func(s map[string]any) { delete(s, "displayName") }, "LlmProvider needs a displayName and a template"},
		"no template":     {func(s map[string]any) { delete(s, "template") }, "LlmProvider needs a displayName and a template"},
		"no upstream":     {func(s map[string]any) { delete(s, "upstream") }, "configuration has no spec.upstream"},
		"no url or ref": {func(s map[string]any) {
			s["upstream"] = map[string]any{"auth": map[string]any{"type": "api-key"}}
		}, "upstream has no url or ref"},
		"undefined ref": {func(s map[string]any) {
			s["upstream"] = map[string]any{"ref": "nope"}
		}, `upstream "nope" is not defined in upstreamDefinitions`},
		"unknown exposure": {func(s map[string]any) { s["exposure"] = "hidden" }, "spec.exposure must be route or none"},
	} {
		t.Run(name, func(t *testing.T) {
			spec := pushedProviderSpec()
			tc.mutate(spec)

			_, _, err := providerFromPush(pushedProviderConfig(t, spec))

			require.Error(t, err)
			assert.Equal(t, tc.want, itemErrorText(err))
		})
	}
}

func TestProviderFromPushNotAnObject(t *testing.T) {
	_, _, err := providerFromPush(json.RawMessage(`{"spec":"text"}`))
	assert.Equal(t, "configuration is not a valid LlmProvider", itemErrorText(err))
}

func TestPushedProviderContentHoldsNoAuthValue(t *testing.T) {
	spec := pushedProviderSpec()

	content, err := withoutUpstreamAuthValues(pushedProviderConfig(t, spec))

	require.NoError(t, err)
	assert.NotContains(t, string(content), "OPENAI_KEY")
	var back struct {
		Spec struct {
			Upstream struct {
				Auth map[string]any `json:"auth"`
			} `json:"upstream"`
		} `json:"spec"`
	}
	require.NoError(t, json.Unmarshal(content, &back))
	assert.Equal(t, "Authorization", back.Spec.Upstream.Auth["header"], "the rest of the auth stays")
}

func TestPushedProviderContentHoldsNoDefinitionAuthValue(t *testing.T) {
	spec := pushedProviderSpec()
	spec["upstreamDefinitions"] = []any{map[string]any{
		"name": "main",
		"upstreams": []any{map[string]any{
			"url": "https://api.example.com", "auth": map[string]any{"header": "Authorization", "value": "sk-definition"},
		}},
	}}

	content, err := withoutUpstreamAuthValues(pushedProviderConfig(t, spec))

	require.NoError(t, err)
	assert.NotContains(t, string(content), "sk-definition")
	assert.Contains(t, string(content), "https://api.example.com", "the rest of the definition stays")
}

// encoding/json matches keys in any case, so the scrub must too: the decoder reads Auth.Value as the credential.
func TestPushedProviderContentHoldsNoAuthValueInAnyCase(t *testing.T) {
	spec := pushedProviderSpec()
	upstream := spec["upstream"].(map[string]any)
	delete(upstream, "auth")
	upstream["Auth"] = map[string]any{"type": "api-key", "header": "Authorization", "Value": "sk-mixed-case"}
	cfg := pushedProviderConfig(t, map[string]any{"Upstream": upstream})
	var doc map[string]any
	require.NoError(t, json.Unmarshal(cfg, &doc))
	doc["Spec"] = doc["spec"]
	delete(doc, "spec")
	cfg, err := json.Marshal(doc)
	require.NoError(t, err)

	content, err := withoutUpstreamAuthValues(cfg)

	require.NoError(t, err)
	assert.NotContains(t, string(content), "sk-mixed-case")
	assert.Contains(t, string(content), `"header":"Authorization"`, "the rest of the auth stays")
}

// The credential the import reads from a mixed-case auth is the one the scrub removes.
func TestImportEndpointReadsMixedCaseAuth(t *testing.T) {
	spec := pushedProviderSpec()
	upstream := spec["upstream"].(map[string]any)
	delete(upstream, "auth")
	upstream["Auth"] = map[string]any{"type": "api-key", "header": "Authorization", "Value": "sk-mixed-case"}
	cfg := pushedProviderConfig(t, spec)

	ep, err := importEndpoint(cfg)
	require.NoError(t, err)
	require.NotNil(t, ep.Credential)
	assert.Equal(t, "sk-mixed-case", *ep.Credential)

	content, err := withoutUpstreamAuthValues(cfg)
	require.NoError(t, err)
	assert.NotContains(t, string(content), "sk-mixed-case")
}
