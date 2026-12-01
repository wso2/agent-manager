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

package services

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
)

func TestListAgentEnvironmentResources_ReadsConfigurationsGuardrailsAndTools(t *testing.T) {
	devUUID, goneEnvUUID := uuid.New(), uuid.New()
	openaiUUID, anthropicUUID, deletedProviderUUID := uuid.New(), uuid.New(), uuid.New()
	endpointArtifact := uuid.New()
	tools := []map[string]interface{}{{"name": "search_issues"}, {"name": "get_pull_request"}}
	proxyTools := []map[string]interface{}{{"name": "only-on-the-proxy"}}

	configRepo := &repomocks.AgentConfigurationRepositoryMock{
		// One query returns every LLM configuration with its mappings and proxies.
		ListLLMConfigsByAgentFunc: func(_ context.Context, _, _, _ string) ([]models.AgentConfiguration, error) {
			return []models.AgentConfiguration{
				{Name: "openai-main", EnvMappings: []models.EnvAgentModelMapping{
					{
						EnvironmentUUID:     devUUID,
						LLMProxy:            &models.LLMProxy{ProviderUUID: openaiUUID},
						PolicyConfiguration: models.LLMPolicies{{Name: "pii-masking"}, {Name: "word-count"}},
					},
					// A provider that was deleted is left out.
					{EnvironmentUUID: devUUID, LLMProxy: &models.LLMProxy{ProviderUUID: deletedProviderUUID}},
					// An environment that no longer exists keeps its own key, which no deployment
					// of the agent matches, so the registry never shows it.
					{EnvironmentUUID: goneEnvUUID, LLMProxy: &models.LLMProxy{ProviderUUID: openaiUUID}},
				}},
				// Another configuration with guardrails of its own: none here, and none on its provider.
				{Name: "claude-main", EnvMappings: []models.EnvAgentModelMapping{
					{EnvironmentUUID: devUUID, LLMProxy: &models.LLMProxy{ProviderUUID: anthropicUUID}},
				}},
			}, nil
		},
		ListMCPServersByAgentFunc: func(_ context.Context, _, _, _ string) ([]models.AgentConfiguration, error) {
			return []models.AgentConfiguration{{EnvMCPMappings: []models.EnvAgentMCPMapping{{
				EnvironmentUUID: devUUID,
				ArtifactUUID:    endpointArtifact,
				MCPProxy: &models.MCPProxy{
					Artifact:      &models.Artifact{Handle: "github-mcp", Name: "GitHub MCP"},
					Configuration: models.MCPProxyConfig{Capabilities: &models.MCPProxyCapabilities{Tools: &proxyTools}},
					Endpoints: []models.MCPProxyEndpoint{{
						Configuration: models.MCPEndpointConfig{Capabilities: &models.MCPProxyCapabilities{Tools: &tools}},
						Environments:  []models.MCPProxyEndpointEnvironment{{ArtifactUUID: endpointArtifact}},
					}},
				},
			}}}}, nil
		},
	}
	providerRepo := &repomocks.LLMProviderRepositoryMock{
		// One query for every provider the configurations use; a deleted one is not returned.
		ListByUUIDsFunc: func(_ context.Context, providerIDs []string, _ string) ([]*models.LLMProvider, error) {
			assert.ElementsMatch(t, []string{openaiUUID.String(), deletedProviderUUID.String(), anthropicUUID.String()}, providerIDs,
				"each provider is asked for once")
			return []*models.LLMProvider{
				{UUID: anthropicUUID, Artifact: &models.Artifact{Handle: "anthropic", Name: "Anthropic"}},
				{
					UUID:          openaiUUID,
					Artifact:      &models.Artifact{Handle: "openai", Name: "OpenAI"},
					Configuration: models.LLMProviderConfig{Policies: []models.LLMPolicy{{Name: "pii-masking"}, {Name: "content-safety"}}},
				},
			}, nil
		},
	}
	// No environment list is read: the results are keyed by environment UUID.
	svc := &agentConfigurationService{agentConfigRepo: configRepo, llmProviderRepo: providerRepo}

	resources, err := svc.ListAgentEnvironmentResources(context.Background(), "acme", "proj1", "notes")

	require.NoError(t, err)
	assert.Equal(t, map[string]*models.AgentEnvironmentResources{
		goneEnvUUID.String(): {
			LLMConfigurations: []models.AgentRegistryLLMConfiguration{{
				Name:       "openai-main",
				Provider:   models.AgentRegistryResourceRef{ID: "openai", DisplayName: "OpenAI"},
				Guardrails: []string{"pii-masking", "content-safety"},
			}},
		},
		devUUID.String(): {
			// Each configuration with its own guardrails: the configuration's, then its
			// provider's, each once.
			LLMConfigurations: []models.AgentRegistryLLMConfiguration{
				{
					Name:       "openai-main",
					Provider:   models.AgentRegistryResourceRef{ID: "openai", DisplayName: "OpenAI"},
					Guardrails: []string{"pii-masking", "word-count", "content-safety"},
				},
				{
					Name:       "claude-main",
					Provider:   models.AgentRegistryResourceRef{ID: "anthropic", DisplayName: "Anthropic"},
					Guardrails: []string{},
				},
			},
			// The tools of the endpoint deployed as the agent's artifact, not the proxy's own.
			MCPServers: []models.AgentRegistryResourceRef{
				{ID: "github-mcp", DisplayName: "GitHub MCP", Tools: []string{"search_issues", "get_pull_request"}},
			},
		},
	}, resources)
}

func TestMCPToolNames_UsesTheEndpointInTheMappingsEnvironment(t *testing.T) {
	devUUID, prodUUID := uuid.New(), uuid.New()
	devTools := []map[string]interface{}{{"name": "greet_new"}}
	prodTools := []map[string]interface{}{{"name": "greet_old"}}
	proxy := &models.MCPProxy{Endpoints: []models.MCPProxyEndpoint{
		{
			Configuration: models.MCPEndpointConfig{Capabilities: &models.MCPProxyCapabilities{Tools: &devTools}},
			Environments:  []models.MCPProxyEndpointEnvironment{{EnvironmentUUID: devUUID, ArtifactUUID: uuid.New()}},
		},
		{
			Configuration: models.MCPEndpointConfig{Capabilities: &models.MCPProxyCapabilities{Tools: &prodTools}},
			Environments:  []models.MCPProxyEndpointEnvironment{{EnvironmentUUID: prodUUID, ArtifactUUID: uuid.New()}},
		},
	}}
	// The agent's mapping has its own artifact, which no endpoint is deployed as.
	mapping := models.EnvAgentMCPMapping{EnvironmentUUID: devUUID, ArtifactUUID: uuid.New(), MCPProxy: proxy}

	assert.Equal(t, []string{"greet_new"}, mcpToolNames(mapping))
}
