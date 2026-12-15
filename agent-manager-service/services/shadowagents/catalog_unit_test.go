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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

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
