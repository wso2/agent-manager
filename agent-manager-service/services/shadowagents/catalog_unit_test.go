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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// helpURLHosts are the documentation sites of each platform a field may link to.
var helpURLHosts = map[string][]string{
	models.ShadowProviderOpenAI:    {"help.openai.com"},
	models.ShadowProviderAnthropic: {"platform.claude.com"},
	models.ShadowProviderBedrock:   {"docs.aws.amazon.com"},
	models.ShadowProviderGoogle:    {"docs.cloud.google.com"},
	models.ShadowProviderFoundry:   {"learn.microsoft.com"},
}

// TestFieldHelpURLs: every credential an AI platform's form takes links to the
// platform's own page about where to find it, over https, on that platform's
// documentation site.
func TestFieldHelpURLs(t *testing.T) {
	for _, p := range Providers() {
		for _, f := range p.Fields {
			if f.HelpURL != "" {
				u, err := url.Parse(f.HelpURL)
				require.NoError(t, err, "%s %s", p.Provider, f.Key)
				assert.Equal(t, "https", u.Scheme, "%s %s", p.Provider, f.Key)
				assert.Contains(t, helpURLHosts[p.Provider], u.Host, "%s %s links to its platform's documentation", p.Provider, f.Key)
			}
			if p.HoldsCredential() && (f.Kind == FieldSecret || f.Kind == FieldKeyMap) {
				assert.NotEmpty(t, f.HelpURL, "%s %s is a credential, so it says where to find it", p.Provider, f.Key)
			}
		}
	}
	bedrock, ok := Provider(models.ShadowProviderBedrock)
	require.True(t, ok)
	for _, key := range []string{"accessKeyId", "secretAccessKey", "sessionToken", "roleArn"} {
		f, ok := bedrock.Field(key)
		require.True(t, ok, key)
		assert.True(t, strings.HasPrefix(f.HelpURL, "https://docs.aws.amazon.com/IAM/"), key)
	}
}

// TestRemovedFields: the Amazon Bedrock form has no External ID, and GitHub
// has no self-hosted server URL.
func TestRemovedFields(t *testing.T) {
	bedrock, ok := Provider(models.ShadowProviderBedrock)
	require.True(t, ok)
	_, has := bedrock.Field("externalId")
	assert.False(t, has)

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
