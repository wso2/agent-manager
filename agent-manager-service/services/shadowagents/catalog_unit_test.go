// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package shadowagents

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// docsAnchors is the anchor of each AI platform's section in the Shadow Agent
// Discovery guide: the id the docs site gives its heading ("### OpenAI").
var docsAnchors = map[string]string{
	models.ShadowProviderOpenAI:    "openai",
	models.ShadowProviderAnthropic: "anthropic",
	models.ShadowProviderBedrock:   "amazon-bedrock",
	models.ShadowProviderGoogle:    "google-agent-platform",
	models.ShadowProviderFoundry:   "microsoft-foundry",
}

// TestFieldDocsPaths: every credential an AI platform's form takes links to its
// platform's section of the Shadow Agent Discovery guide, as a docs site path
// (never a full URL: the console prefixes the docs site of its version).
func TestFieldDocsPaths(t *testing.T) {
	for _, p := range Providers() {
		for _, f := range p.Fields {
			if f.DocsPath != "" {
				assert.Equal(t, DocsGuide+"#"+docsAnchors[p.Provider], f.DocsPath, "%s %s", p.Provider, f.Key)
				u, err := url.Parse(f.DocsPath)
				require.NoError(t, err, "%s %s", p.Provider, f.Key)
				assert.Empty(t, u.Scheme, "%s %s is a path", p.Provider, f.Key)
				assert.Empty(t, u.Host, "%s %s is a path", p.Provider, f.Key)
			}
			if p.HoldsCredential() && (f.Kind == FieldSecret || f.Kind == FieldKeyMap) {
				assert.NotEmpty(t, f.DocsPath, "%s %s is a credential, so it says where to find it", p.Provider, f.Key)
			}
		}
	}
	assert.Equal(t, "/guides/shadow-agent-discovery/", DocsGuide)
	for provider, keys := range map[string][]string{
		models.ShadowProviderBedrock: {"accessKeyId", "secretAccessKey", "sessionToken", "roleArn"},
		models.ShadowProviderFoundry: {"tenantId", "clientId", "clientSecret", "subscriptionIds"},
		models.ShadowProviderGoogle:  {"projectIds", "serviceAccountJson"},
	} {
		spec, ok := Provider(provider)
		require.True(t, ok, provider)
		for _, key := range keys {
			f, ok := spec.Field(key)
			require.True(t, ok, key)
			assert.Equal(t, DocsGuide+"#"+docsAnchors[provider], f.DocsPath, key)
		}
	}
}

// TestBedrockHasNoExternalID: the Amazon Bedrock form no longer collects an
// external ID, and says the role's trust policy must not require one.
func TestBedrockHasNoExternalID(t *testing.T) {
	bedrock, ok := Provider(models.ShadowProviderBedrock)
	require.True(t, ok)
	_, has := bedrock.Field("externalId")
	assert.False(t, has)
	for _, perm := range bedrock.Permissions {
		for _, item := range perm.Items {
			assert.NotContains(t, item, "the external ID its trust policy requires")
		}
	}
}

// TestGitHubIsGitHubComOnly: GitHub has no self-hosted server URL.
func TestGitHubIsGitHubComOnly(t *testing.T) {
	github, ok := Provider(models.ShadowProviderGitHub)
	require.True(t, ok)
	assert.Empty(t, github.Endpoints, "github.com only")
	assert.NotNil(t, github.Endpoints, "an empty list, not null, in the provider catalog")
	for _, perm := range github.Permissions {
		assert.NotContains(t, perm.Title, "Enterprise Server")
	}
	assert.Empty(t, DefaultEndpoints(models.ShadowProviderGitHub))

	assert.False(t, SelfHostedGitHub(models.ShadowConnectionConfig{}))
	assert.False(t, SelfHostedGitHub(models.ShadowConnectionConfig{Endpoints: map[string]string{EPGitHubAPI: " https://API.github.com/ "}}))
	assert.True(t, SelfHostedGitHub(models.ShadowConnectionConfig{Endpoints: map[string]string{EPGitHubAPI: "https://ghes.example.com/api/v3"}}))
	assert.True(t, SelfHostedGitHub(models.ShadowConnectionConfig{Endpoints: map[string]string{EPGitHubAPI: "https://api.acme.ghe.com"}}))
}
