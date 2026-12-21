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
	"fmt"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwutil"
)

// envCredentialData tracks proxy credentials for external agents
type envCredentialData struct {
	apiKey   string
	proxyURL string
}

// buildConfigResponse builds the full configuration response
func (s *agentConfigurationService) buildConfigResponse(ctx context.Context, config *gwmodels.AgentConfiguration, policy placementPolicy) (*gwmodels.AgentModelConfigResponse, error) {
	// Taken before the response is built, of the configuration as stored, as Update takes it.
	revision := agentConfigRevision(config)
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// if config.TypeID == gwmodels.AgentConfigTypeIDModel && s.models != nil {
	// 	return s.buildModelConfigResponse(ctx, config)
	// }
	// Get environment names
	envs, err := ListEnvironments(ctx, s.ocClient, config.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]string)
	for _, env := range envs {
		envMap[env.ID] = env.Name
	}

	s.logger.Info("Building config response", "configUUID", config.UUID, "envCount", len(envs))

	// Build environment model config map
	envModelConfig := make(map[string]gwmodels.EnvModelConfigResponse)
	for _, mapping := range config.EnvMappings {
		envName := envMap[mapping.EnvironmentUUID.String()]
		// Fall back to UUID if environment was deleted
		if envName == "" {
			envName = mapping.EnvironmentUUID.String()
		}

		var proxyInfo *gwmodels.LLMProxyInfo = nil
		if mapping.LLMProxy != nil {
			providerUUID := mapping.LLMProxy.ProviderUUID.String()
			authName, authIn := llmProxyAPIKeySecurity(mapping.LLMProxy)
			proxyInfo = &gwmodels.LLMProxyInfo{
				ProxyUUID:      gwutil.StrAsStrPointer(mapping.LLMProxy.UUID.String()),
				ProxyName:      gwutil.StrAsStrPointer(mapping.LLMProxy.Handle),
				ProviderUUID:   gwutil.StrAsStrPointer(providerUUID),
				AuthHeaderName: gwutil.StrAsStrPointer(authName),
				AuthIn:         gwutil.StrAsStrPointer(authIn),
				Policies:       mapping.PolicyConfiguration,
				Resilience:     mapping.LLMProxy.Configuration.Resilience,
			}
			if provider, err := s.llmProviderRepo.GetByUUID(ctx, providerUUID, config.OUID); err == nil {
				if provider.Artifact != nil {
					proxyInfo.ProviderName = gwutil.StrAsStrPointer(provider.Artifact.Handle)
				}
				proxyInfo.ProviderPolicies = provider.Configuration.Policies
			}
			if proxyInfo.ProviderName != nil {
				proxyInfo.Routing = routingResponse(*proxyInfo.ProviderName, providerUUID, mapping.LLMProxy.Configuration)
			}

			// Add proxy URL for external agents (subsequent GET calls)
			if policy.external() {
				gateway, err := s.llmProxyGateway(ctx, policy, mapping.LLMProxy.Handle, config.OUID, mapping.EnvironmentUUID)
				if err == nil {
					url := buildPublicProxyURL(gateway, mapping.LLMProxy.Configuration.Context)
					proxyInfo.URL = &url
				}
			}
		}

		envModelConfig[envName] = gwmodels.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}
	for _, mapping := range config.EnvMCPMappings {
		envName := envMap[mapping.EnvironmentUUID.String()]
		if envName == "" {
			envName = mapping.EnvironmentUUID.String()
		}
		var proxyInfo *gwmodels.LLMProxyInfo
		if mapping.MCPProxy != nil {
			proxyName := ""
			if mapping.MCPProxy.Artifact != nil {
				proxyName = mapping.MCPProxy.Artifact.Handle
			}
			if proxyName == "" {
				proxyName = mapping.MCPProxy.Configuration.Name
			}
			proxyInfo = &gwmodels.LLMProxyInfo{
				ProxyUUID:      gwutil.StrAsStrPointer(mapping.ArtifactUUID.String()),
				ProviderName:   gwutil.StrAsStrPointer(proxyName),
				AuthHeaderName: gwutil.StrAsStrPointer(mcpProxyAPIKeyHeaderName(mapping.MCPProxy, mapping.EnvironmentUUID.String())),
			}
			sharedArtifactUUID := s.resolveMCPMappingAPIID(ctx, &mapping, config.OUID)
			if gateway, err := s.mcpArtifactGateway(ctx, policy, mapping.MCPProxy, sharedArtifactUUID, config.OUID, mapping.EnvironmentUUID); err == nil && sharedArtifactUUID != uuid.Nil {
				deployedProxy := buildAgentMCPConfigProxy(config, &mapping, mapping.MCPProxy, envName, config.OUID,
					mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName))
				// User-facing invoke URL in the config response: externally-reachable vhost.
				url := buildMCPProxyURL(gateway, deployedProxy.Configuration)
				proxyInfo.URL = &url
			}
		}
		envModelConfig[envName] = gwmodels.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}

	// Variable rows are stored per-environment but names are config-level — collapse to one entry per key.
	envVars := s.dedupeEnvVariablesByKey(config.UUID, config.EnvVariables)

	return &gwmodels.AgentModelConfigResponse{
		UUID:                 config.UUID.String(),
		Name:                 config.Name,
		Description:          config.Description,
		AgentID:              config.AgentID,
		Type:                 gwmodels.AgentConfigTypeFromID(config.TypeID),
		ProjectName:          config.ProjectName,
		EnvModelConfig:       envModelConfig,
		EnvironmentVariables: envVars,
		CreatedAt:            config.CreatedAt,
		UpdatedAt:            config.UpdatedAt,
		Revision:             revision,
	}, nil
}

// envCredentialKeys returns the keys (environment UUIDs) of the credential map, for safe logging.
func envCredentialKeys(m map[string]envCredentialData) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// buildExternalAgentConfigResponse builds response with one-time credentials for external agents
func (s *agentConfigurationService) buildExternalAgentConfigResponse(
	ctx context.Context,
	config *gwmodels.AgentConfiguration,
	envCredentials map[string]envCredentialData,
) (*gwmodels.AgentModelConfigResponse, error) {
	// Reload configuration with relationships (EnvMappings, LLMProxy, etc.)
	reloadedConfig, err := s.agentConfigRepo.GetByUUID(ctx, config.UUID, config.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to reload configuration: %w", err)
	}
	revision := agentConfigRevision(reloadedConfig)

	s.logger.Info(
		"Building external agent config response",
		"configUUID", config.UUID,
		"envMappingCount", len(reloadedConfig.EnvMappings),
		"envMCPMappingCount", len(reloadedConfig.EnvMCPMappings),
		"envCredentialCount", len(envCredentials),
	)

	// Get environment names
	envs, err := ListEnvironments(ctx, s.ocClient, config.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]string)
	for _, env := range envs {
		envMap[env.ID] = env.Name
	}

	// Build environment model config map WITH credentials
	envModelConfig := make(map[string]gwmodels.EnvModelConfigResponse)
	for _, mapping := range reloadedConfig.EnvMappings {
		envUUID := mapping.EnvironmentUUID.String()
		envName := envMap[envUUID]
		if envName == "" {
			envName = envUUID
		}

		var proxyInfo *gwmodels.LLMProxyInfo
		if mapping.LLMProxy != nil {
			providerUUID := mapping.LLMProxy.ProviderUUID.String()
			authName, authIn := llmProxyAPIKeySecurity(mapping.LLMProxy)
			proxyInfo = &gwmodels.LLMProxyInfo{
				ProxyUUID:      gwutil.StrAsStrPointer(mapping.LLMProxy.UUID.String()),
				ProxyName:      gwutil.StrAsStrPointer(mapping.LLMProxy.Handle),
				ProviderUUID:   gwutil.StrAsStrPointer(providerUUID),
				AuthHeaderName: gwutil.StrAsStrPointer(authName),
				AuthIn:         gwutil.StrAsStrPointer(authIn),
				Policies:       mapping.PolicyConfiguration,
				Resilience:     mapping.LLMProxy.Configuration.Resilience,
			}
			if provider, err := s.llmProviderRepo.GetByUUID(ctx, providerUUID, config.OUID); err == nil {
				if provider.Artifact != nil {
					proxyInfo.ProviderName = gwutil.StrAsStrPointer(provider.Artifact.Handle)
				}
				proxyInfo.ProviderPolicies = provider.Configuration.Policies
			}
			if proxyInfo.ProviderName != nil {
				proxyInfo.Routing = routingResponse(*proxyInfo.ProviderName, providerUUID, mapping.LLMProxy.Configuration)
			}

			// Add credentials for external agents
			if creds, ok := envCredentials[envUUID]; ok {
				proxyInfo.URL = &creds.proxyURL
				proxyInfo.APIKey = &creds.apiKey
				s.logger.Info(
					"Added credentials for external agent",
					"envUUID", envUUID,
					"hasProxyURL", creds.proxyURL != "",
					"hasAPIKey", creds.apiKey != "",
				)
			} else {
				s.logger.Warn(
					"No credentials found for environment",
					"envUUID", envUUID,
					"availableEnvUUIDs", envCredentialKeys(envCredentials),
				)
			}
		}

		envModelConfig[envName] = gwmodels.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}
	for _, mapping := range reloadedConfig.EnvMCPMappings {
		envUUID := mapping.EnvironmentUUID.String()
		envName := envMap[envUUID]
		if envName == "" {
			envName = envUUID
		}

		var proxyInfo *gwmodels.LLMProxyInfo
		if mapping.MCPProxy != nil {
			proxyName := ""
			if mapping.MCPProxy.Artifact != nil {
				proxyName = mapping.MCPProxy.Artifact.Handle
			}
			if proxyName == "" {
				proxyName = mapping.MCPProxy.Configuration.Name
			}
			proxyInfo = &gwmodels.LLMProxyInfo{
				ProxyUUID:      gwutil.StrAsStrPointer(mapping.ArtifactUUID.String()),
				ProviderName:   gwutil.StrAsStrPointer(proxyName),
				AuthHeaderName: gwutil.StrAsStrPointer(mcpProxyAPIKeyHeaderName(mapping.MCPProxy, mapping.EnvironmentUUID.String())),
			}
			sharedArtifactUUID := s.resolveMCPMappingAPIID(ctx, &mapping, config.OUID)
			var gateway *gwmodels.Gateway
			var gwErr error
			if sharedArtifactUUID != uuid.Nil {
				gateway, gwErr = s.mcpArtifactGateway(ctx, externalAgentPolicy, mapping.MCPProxy, sharedArtifactUUID, config.OUID, mapping.EnvironmentUUID)
			} else {
				gwErr = errNoGatewayForEnvironment
			}
			if creds, ok := envCredentials[envUUID]; ok {
				proxyInfo.URL = &creds.proxyURL
				if creds.apiKey != "" {
					proxyInfo.APIKey = &creds.apiKey
				}
				s.logger.Info(
					"Added MCP credentials for external agent",
					"envUUID", envUUID,
					"hasProxyURL", creds.proxyURL != "",
					"hasAPIKey", creds.apiKey != "",
				)
			} else if gwErr == nil {
				deployedProxy := buildAgentMCPConfigProxy(reloadedConfig, &mapping, mapping.MCPProxy, envName, config.OUID,
					mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName))
				// External agent's invoke URL: externally-reachable vhost.
				url := buildMCPProxyURL(gateway, deployedProxy.Configuration)
				proxyInfo.URL = &url
			} else {
				s.logger.Warn(
					"No MCP credentials found for environment",
					"envUUID", envUUID,
					"availableEnvUUIDs", envCredentialKeys(envCredentials),
				)
			}
		}

		envModelConfig[envName] = gwmodels.EnvModelConfigResponse{
			EnvironmentName: envName,
			LLMProxy:        proxyInfo,
		}
	}

	// Variable rows are stored per-environment but names are config-level — collapse to one entry per key.
	envVars := s.dedupeEnvVariablesByKey(reloadedConfig.UUID, reloadedConfig.EnvVariables)

	return &gwmodels.AgentModelConfigResponse{
		UUID:                 reloadedConfig.UUID.String(),
		Name:                 reloadedConfig.Name,
		Description:          reloadedConfig.Description,
		AgentID:              reloadedConfig.AgentID,
		Type:                 gwmodels.AgentConfigTypeFromID(reloadedConfig.TypeID),
		ProjectName:          reloadedConfig.ProjectName,
		EnvModelConfig:       envModelConfig,
		EnvironmentVariables: envVars,
		CreatedAt:            reloadedConfig.CreatedAt,
		UpdatedAt:            reloadedConfig.UpdatedAt,
		Revision:             revision,
	}, nil
}
