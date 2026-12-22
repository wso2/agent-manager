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
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwutil"
)

// ensureExternalAgentForAPIKey gates the user-managed API key flows
// (create/rotate/revoke) for a config-scoped proxy. These keys are only
// user-managed for external agents (see placementPolicy.apiKeyPurpose); managed/internal
// agents have the platform inject console-managed keys, so user-driven actions must
// not proceed. When the agent backing the config is not external it returns
// gwerr.ErrAgentConfigNotExternal, which the controller maps to a 403. The check
// fails closed: if the agent type cannot be resolved the underlying error is
// returned and the action is rejected.
func (s *agentConfigurationService) ensureExternalAgentForAPIKey(ctx context.Context, ouID, projectName, agentName string) error {
	agent, err := LookupAgent(ctx, s.ocClient, ouID, projectName, agentName)
	if err != nil {
		if errors.Is(err, gwerr.ErrAgentNotFound) {
			return gwerr.ErrAgentConfigNotFound
		}
		return fmt.Errorf("failed to determine agent type: %w", err)
	}
	if agent.Provisioning != string(gwutil.ExternalAgent) {
		return gwerr.ErrAgentConfigNotExternal
	}
	return nil
}

// resolveMCPMappingAPIID resolves the shared per-environment artifact UUID that a mapping's
// inbound API key must target on the gateway (the apiID). It prefers the mapping's preloaded
// source proxy and falls back to loading the proxy by UUID.
func (s *agentConfigurationService) resolveMCPMappingAPIID(ctx context.Context, mapping *gwmodels.EnvAgentMCPMapping, ouID string) uuid.UUID {
	if id := mcpProxyEnvArtifactUUID(mapping.MCPProxy, mapping.EnvironmentUUID.String()); id != uuid.Nil {
		return id
	}
	if s.mcpProxyRepo != nil && mapping.MCPProxyUUID != uuid.Nil {
		if proxy, err := s.mcpProxyRepo.GetByUUID(ctx, mapping.MCPProxyUUID.String(), ouID); err == nil {
			return mcpProxyEnvArtifactUUID(proxy, mapping.EnvironmentUUID.String())
		}
	}
	return uuid.Nil
}

// createMCPMappingAPIKey mints a per-agent inbound API key. apiID is the shared
// per-environment proxy artifact the gateway validates the key against; storageUUID is the
// per-agent key-holder artifact under which the key is persisted and later listed/revoked.
// Keeping them distinct lets many agents share one gateway artifact while retaining
// per-agent key issuance and revocation.
func (s *agentConfigurationService) createMCPMappingAPIKey(ctx context.Context, ouID string, apiID, storageUUID uuid.UUID, keyName string) (*gwmodels.CreateAPIKeyResponse, error) {
	if s.apiKeyBroadcaster == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	if apiID == uuid.Nil {
		return nil, fmt.Errorf("MCP proxy shared artifact not found")
	}
	return s.apiKeyBroadcaster.broadcastCreate(ctx, ouID, apiID.String(), storageUUID.String(), &gwmodels.CreateAPIKeyRequest{
		Name: keyName,
	})
}

func (s *agentConfigurationService) revokeMCPMappingAPIKey(ctx context.Context, ouID string, apiID, storageUUID uuid.UUID, keyName string) error {
	if s.apiKeyBroadcaster == nil {
		return fmt.Errorf("API key service is not configured")
	}
	if apiID == uuid.Nil {
		if s.apiKeyBroadcaster.apiKeyRepo == nil {
			return nil
		}
		return s.apiKeyBroadcaster.apiKeyRepo.Delete(storageUUID.String(), keyName)
	}
	return s.apiKeyBroadcaster.broadcastRevoke(ctx, ouID, apiID.String(), storageUUID.String(), keyName)
}

func mcpMappingScopedID(config *gwmodels.AgentConfiguration, envName string) string {
	return scopedProxyIdentifier(config.ProjectName, config.AgentID, config.Name, envName)
}

func mcpMappingAPIKeyName(config *gwmodels.AgentConfiguration, envName string) string {
	return fmt.Sprintf("%s-key", mcpMappingScopedID(config, envName))
}

func (s *agentConfigurationService) mcpMappingAPIKeyExists(mappingUUID uuid.UUID, keyName string) (bool, error) {
	if s.apiKeyBroadcaster == nil || s.apiKeyBroadcaster.apiKeyRepo == nil {
		return false, nil
	}
	_, err := s.apiKeyBroadcaster.apiKeyRepo.GetByArtifactAndName(mappingUUID.String(), keyName)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return false, err
}

// revokeStaleMCPMappingAPIKeys revokes every key persisted under the per-agent key-holder
// artifact (storageUUID) except keepName, broadcasting revocation against the shared
// gateway artifact (apiID). storageUUID scopes the listing to this agent's keys; apiID
// tells the gateway which deployed artifact to drop the key from.
func (s *agentConfigurationService) revokeStaleMCPMappingAPIKeys(ctx context.Context, ouID string, apiID, storageUUID uuid.UUID, keepName string) error {
	if s.apiKeyBroadcaster == nil || s.apiKeyBroadcaster.apiKeyRepo == nil {
		return nil
	}
	keys, err := s.apiKeyBroadcaster.apiKeyRepo.ListByArtifact(ctx, storageUUID.String())
	if err != nil {
		return err
	}
	var errs []error
	for _, key := range keys {
		if key.Name == keepName {
			continue
		}
		if err := s.revokeMCPMappingAPIKey(ctx, ouID, apiID, storageUUID, key.Name); err != nil {
			errs = append(errs, fmt.Errorf("key %s: %w", key.Name, err))
		}
	}
	return errors.Join(errs...)
}

func (s *agentConfigurationService) revokeAllMCPMappingAPIKeys(ctx context.Context, ouID string, apiID, storageUUID uuid.UUID) error {
	return s.revokeStaleMCPMappingAPIKeys(ctx, ouID, apiID, storageUUID, "")
}

// resolveConfigAndEnvUUID loads an agent configuration, validates it belongs to
// the given agent/org/project, and resolves the environment name to its UUID.
// Shared prologue for the per-config key resolvers; the returned config has its
// env mappings preloaded (see AgentConfigurationRepository.GetByUUID).
func (s *agentConfigurationService) resolveConfigAndEnvUUID(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (*gwmodels.AgentConfiguration, string, error) {
	config, err := s.agentConfigRepo.GetByUUID(ctx, configUUID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", gwerr.ErrAgentConfigNotFound
		}
		return nil, "", fmt.Errorf("failed to get agent configuration: %w", err)
	}
	if config == nil || config.AgentID != agentName || config.ProjectName != projectName {
		return nil, "", gwerr.ErrAgentConfigNotFound
	}

	envs, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		return nil, "", fmt.Errorf("failed to list environments: %w", err)
	}
	for _, env := range envs {
		if env.Name == envName {
			return config, env.ID, nil
		}
	}
	return nil, "", gwerr.ErrAgentConfigNotFound
}

// resolveMCPMappingArtifactUUID resolves the env mapping artifact UUID that backs
// an external agent's MCP configuration in the given environment. This artifact is
// the key holder for the per-config MCP API key (distinct from the shared source
// MCP proxy). It validates that the configuration belongs to the agent/org.
func (s *agentConfigurationService) resolveMCPMappingArtifactUUID(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (uuid.UUID, error) {
	config, envUUID, err := s.resolveConfigAndEnvUUID(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return uuid.Nil, err
	}
	for _, mapping := range config.EnvMCPMappings {
		if mapping.EnvironmentUUID.String() == envUUID {
			return mapping.ArtifactUUID, nil
		}
	}
	return uuid.Nil, gwerr.ErrAgentConfigNotFound
}

// resolveMCPMappingKeyBinding resolves both the per-agent key-holder artifact UUID
// (storageUUID, under which the key is persisted/listed) and the shared per-environment
// proxy artifact UUID (apiID, which the gateway validates the key against) for an
// external agent's MCP configuration in the given environment.
func (s *agentConfigurationService) resolveMCPMappingKeyBinding(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (storageUUID, apiID uuid.UUID, err error) {
	config, envUUID, err := s.resolveConfigAndEnvUUID(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	for i := range config.EnvMCPMappings {
		mapping := &config.EnvMCPMappings[i]
		if mapping.EnvironmentUUID.String() == envUUID {
			apiID = s.resolveMCPMappingAPIID(ctx, mapping, ouID)
			if apiID == uuid.Nil {
				return uuid.Nil, uuid.Nil, fmt.Errorf("MCP proxy shared artifact not found for environment %s", envName)
			}
			return mapping.ArtifactUUID, apiID, nil
		}
	}
	return uuid.Nil, uuid.Nil, gwerr.ErrAgentConfigNotFound
}

// ListMCPConfigAPIKeys returns the masked, user-managed API key(s) for an external
// agent's MCP configuration in the given environment.
func (s *agentConfigurationService) ListMCPConfigAPIKeys(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (*gwmodels.ListAPIKeysResponse, error) {
	if s.apiKeyBroadcaster == nil || s.apiKeyBroadcaster.apiKeyRepo == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	mappingUUID, err := s.resolveMCPMappingArtifactUUID(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}

	stored, err := s.apiKeyBroadcaster.apiKeyRepo.ListByArtifact(ctx, mappingUUID.String())
	if err != nil {
		return nil, fmt.Errorf("failed to list API keys: %w", err)
	}

	return &gwmodels.ListAPIKeysResponse{Keys: gwmodels.ToUserManagedAPIKeyInfos(stored)}, nil
}

// CreateMCPConfigAPIKey generates the per-config MCP API key and broadcasts it to
// the gateways. The key is returned once.
func (s *agentConfigurationService) CreateMCPConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string, req *gwmodels.CreateAPIKeyRequest,
) (*gwmodels.CreateAPIKeyResponse, error) {
	if s.apiKeyBroadcaster == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return nil, err
	}
	storageUUID, apiID, err := s.resolveMCPMappingKeyBinding(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}
	return s.apiKeyBroadcaster.broadcastCreate(ctx, ouID, apiID.String(), storageUUID.String(), req)
}

// RotateMCPConfigAPIKey revokes the current per-config MCP API key and generates a
// new value under the same key name. The new key is returned once.
func (s *agentConfigurationService) RotateMCPConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string, req *gwmodels.RotateAPIKeyRequest,
) (*gwmodels.CreateAPIKeyResponse, error) {
	if s.apiKeyBroadcaster == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return nil, err
	}
	storageUUID, apiID, err := s.resolveMCPMappingKeyBinding(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}
	return s.apiKeyBroadcaster.broadcastRotate(ctx, ouID, apiID.String(), storageUUID.String(), keyName, req)
}

// RevokeMCPConfigAPIKey revokes and removes the per-config MCP API key.
func (s *agentConfigurationService) RevokeMCPConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string,
) error {
	if s.apiKeyBroadcaster == nil {
		return fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return err
	}
	storageUUID, apiID, err := s.resolveMCPMappingKeyBinding(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return err
	}
	return s.apiKeyBroadcaster.broadcastRevoke(ctx, ouID, apiID.String(), storageUUID.String(), keyName)
}

// resolveLLMProxyHandleForConfig resolves the LLM proxy handle backing an external
// agent's LLM configuration in the given environment. The proxy API key
// operations are keyed by this handle. Validates the config belongs to the agent/org.
func (s *agentConfigurationService) resolveLLMProxyHandleForConfig(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (string, error) {
	config, envUUID, err := s.resolveConfigAndEnvUUID(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return "", err
	}
	for _, mapping := range config.EnvMappings {
		if mapping.EnvironmentUUID.String() == envUUID && mapping.LLMProxy != nil {
			return mapping.LLMProxy.Handle, nil
		}
	}
	return "", gwerr.ErrAgentConfigNotFound
}

// ListLLMConfigAPIKeys returns the masked, user-managed API key(s) for an external
// agent's LLM configuration in the given environment.
func (s *agentConfigurationService) ListLLMConfigAPIKeys(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string,
) (*gwmodels.ListAPIKeysResponse, error) {
	if s.llmProxyAPIKeyService == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// if b, ok, err := s.modelBindingForKeys(ctx, ouID, projectName, agentName, configUUID, envName); err != nil || ok {
	// 	if err != nil {
	// 		return nil, err
	// 	}
	// 	return s.listModelBindingKeys(ctx, ouID, b)
	// }
	handle, err := s.resolveLLMProxyHandleForConfig(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}
	return s.llmProxyAPIKeyService.ListAPIKeys(ctx, ouID, projectName, handle)
}

// CreateLLMConfigAPIKey generates the per-config LLM API key and broadcasts it. The
// key is returned once.
func (s *agentConfigurationService) CreateLLMConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName string, req *gwmodels.CreateAPIKeyRequest,
) (*gwmodels.CreateAPIKeyResponse, error) {
	if s.llmProxyAPIKeyService == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return nil, err
	}
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// if b, ok, err := s.modelBindingForKeys(ctx, ouID, projectName, agentName, configUUID, envName); err != nil || ok {
	// 	if err != nil {
	// 		return nil, err
	// 	}
	// 	return s.reissueModelBindingKey(ctx, ouID, b, req)
	// }
	handle, err := s.resolveLLMProxyHandleForConfig(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}
	return s.llmProxyAPIKeyService.CreateAPIKey(ctx, ouID, handle, req)
}

// RotateLLMConfigAPIKey revokes the current per-config LLM API key and generates a
// new value under the same key name. The new key is returned once.
func (s *agentConfigurationService) RotateLLMConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string, req *gwmodels.RotateAPIKeyRequest,
) (*gwmodels.CreateAPIKeyResponse, error) {
	if s.llmProxyAPIKeyService == nil {
		return nil, fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return nil, err
	}
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// if b, ok, err := s.modelBindingForKeys(ctx, ouID, projectName, agentName, configUUID, envName); err != nil || ok {
	// 	if err != nil {
	// 		return nil, err
	// 	}
	// 	if keyName != b.KeyName {
	// 		return nil, gwerr.ErrAPIKeyNotFound
	// 	}
	// 	return s.modelKeys.RotateAPIKey(ctx, ouID, b.EndpointHandle, b.KeyName, req)
	// }
	handle, err := s.resolveLLMProxyHandleForConfig(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return nil, err
	}
	return s.llmProxyAPIKeyService.RotateAPIKey(ctx, ouID, handle, keyName, req)
}

// RevokeLLMConfigAPIKey revokes and removes the per-config LLM API key.
func (s *agentConfigurationService) RevokeLLMConfigAPIKey(
	ctx context.Context, ouID, projectName, agentName string, configUUID uuid.UUID, envName, keyName string,
) error {
	if s.llmProxyAPIKeyService == nil {
		return fmt.Errorf("API key service is not configured")
	}
	if err := s.ensureExternalAgentForAPIKey(ctx, ouID, projectName, agentName); err != nil {
		return err
	}
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// if b, ok, err := s.modelBindingForKeys(ctx, ouID, projectName, agentName, configUUID, envName); err != nil || ok {
	// 	if err != nil {
	// 		return err
	// 	}
	// 	if keyName != b.KeyName {
	// 		return gwerr.ErrAPIKeyNotFound
	// 	}
	// 	return s.modelKeys.RevokeAPIKey(ctx, ouID, b.EndpointHandle, b.KeyName)
	// }
	handle, err := s.resolveLLMProxyHandleForConfig(ctx, ouID, projectName, agentName, configUUID, envName)
	if err != nil {
		return err
	}
	return s.llmProxyAPIKeyService.RevokeAPIKey(ctx, ouID, handle, keyName)
}

// revokeMintedKeys revokes, best-effort, provider keys minted by an operation that then failed.
func (s *agentConfigurationService) revokeMintedKeys(ctx context.Context, ouID string, keys []providerKeyRef) {
	for _, k := range keys {
		if err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, k.providerUUID, k.keyID); err != nil {
			s.logger.Error("Failed to revoke a provider API key after a failed operation",
				"providerUUID", k.providerUUID, "apiKeyID", k.keyID, "error", err)
		}
	}
}
