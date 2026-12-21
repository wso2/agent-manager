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

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
)

// processEnvProviderChange handles Scenario A: provider changed for an existing environment.
// External ops run outside any transaction; a short per-env TX follows.
// Returns the old proxy handle (for later cleanup) and the rollback resource for the new proxy.
func (s *agentConfigurationService) processEnvProviderChange(
	ctx context.Context,
	configUUID uuid.UUID,
	config *gwmodels.AgentConfiguration,
	env *modkit.Environment,
	envUUID uuid.UUID,
	envName string,
	envMapping gwmodels.EnvModelConfigRequest,
	existingMapping *gwmodels.EnvAgentModelMapping,
	ouID string,
	existingVarNames map[string]string,
	policy placementPolicy,
	firstEnvName string,
) (oldProxyHandle string, rbRes rollbackResource, pendingBind pendingAppBinding, err error) {
	s.logger.Info("Provider changed for environment, recreating proxy",
		"environment", envName,
		"oldProviderUUID", existingMapping.LLMProxy.Configuration.Provider,
		"newProviderName", envMapping.ProviderName)

	proxyConfig, providerAPIKeyID, providerUUID, scopedID, extraKeys, err := s.buildLLMProxyConfig(ctx, config, env.Name, envMapping)
	if err != nil {
		return "", rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to build proxy config for environment %s: %w", envName, err)
	}

	// Register provider credentials immediately so they are cleaned up on any subsequent failure.
	rbRes = rollbackResource{
		providerAPIKeyID:  providerAPIKeyID,
		providerUUID:      providerUUID,
		extraProviderKeys: extraKeys,
		mappingKey:        &gwmodels.EnvAgentModelMapping{ConfigUUID: existingMapping.ConfigUUID, EnvironmentUUID: existingMapping.EnvironmentUUID},
		oldProxyUUID:      existingMapping.LLMProxyUUID,
	}

	// Resolve gateway where the new provider is deployed
	gateway, err := s.resolveGatewayForProvider(ctx, providerUUID, ouID, envUUID, policy)
	if err == nil {
		err = s.requireAdditionalOnGateway(ctx, ouID, gateway.UUID, proxyConfig.Configuration)
	}
	if err != nil {
		return "", rbRes, pendingAppBinding{}, fmt.Errorf("failed to resolve gateway for environment %s: %w", envName, err)
	}

	proxy, err := s.llmProxyService.Create(ctx, ouID, gwmodels.UserRoleSystem, proxyConfig)
	if err != nil {
		return "", rbRes, pendingAppBinding{}, fmt.Errorf("failed to create proxy for environment %s: %w", envName, err)
	}
	rbRes.proxyHandle = proxy.Handle

	deployment, err := s.llmProxyDeploymentService.DeployForEnvironment(ctx, proxy, ouID, envUUID, gateway.UUID)
	if err != nil {
		return "", rbRes, pendingAppBinding{}, fmt.Errorf("failed to deploy proxy for environment %s: %w", envName, err)
	}
	rbRes.deploymentID = deployment.DeploymentID
	rbRes.gatewayID = gateway.UUID.String()

	proxyAPIKey, err := s.llmProxyAPIKeyService.CreateAPIKey(ctx, ouID, proxy.Handle, &gwmodels.CreateAPIKeyRequest{
		Name:    fmt.Sprintf("%s-key", scopedID),
		Purpose: policy.apiKeyPurpose(),
	})
	if err != nil {
		return "", rbRes, pendingAppBinding{}, fmt.Errorf("failed to generate API key for environment %s: %w", envName, err)
	}
	rbRes.proxyAPIKeyID = proxyAPIKey.KeyID

	// Ensure one AI application exists per agent+env and bind the proxy API key
	// — deferred until every environment succeeds (flushPendingAppBindings in Update).
	agentAppHandle := agentAppIdentifier(config.ProjectName, config.AgentID, envName)
	pendingBind = pendingAppBinding{
		ouID: ouID, projectName: config.ProjectName, agentID: config.AgentID, envName: envName,
		appHandle:  agentAppHandle,
		appName:    fmt.Sprintf("%s Application", config.AgentID),
		apiKeyUUID: proxyAPIKey.KeyID,
	}

	envConfigTemplates, err := s.buildEnvironmentVariables(config.Name, varNamesToOverrides(existingVarNames))
	if err != nil {
		s.rollbackProxies(ctx, []rollbackResource{rbRes}, ouID)
		return "", rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to build environment variables for %s: %w", envName, err)
	}
	variables := []gwmodels.AgentEnvConfigVariable{}
	for _, envConfigTemplate := range envConfigTemplates {
		variables = append(variables, gwmodels.AgentEnvConfigVariable{
			ConfigUUID:      config.UUID,
			EnvironmentUUID: envUUID,
			VariableName:    envConfigTemplate.Name,
			VariableKey:     envConfigTemplate.Key,
		})
	}

	// Capture the old proxy before the association gets repointed below.
	oldProxy := existingMapping.LLMProxy
	if oldProxy != nil {
		oldProxyHandle = oldProxy.Handle
	}

	// Short per-env TX: DB writes only.
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		existingMapping.LLMProxyUUID = proxy.UUID
		// Keep the LLMProxy association in sync with the FK. existingMapping.LLMProxy
		// still points to the OLD proxy struct; GORM's Save() on a belongs-to
		// association re-derives the FK column from the association's own primary
		// key, which would otherwise silently revert LLMProxyUUID back to the old
		// proxy right after we set it. Combined with the ON DELETE CASCADE on
		// fk_env_mapping_proxy, that reverted FK means this mapping row gets
		// cascade-deleted outright once Phase 5 cleans up the old (still-referenced)
		// proxy — the config ends up with no LLM provider configured at all.
		existingMapping.LLMProxy = proxy
		if err := s.envMappingRepo.Update(ctx, tx, existingMapping); err != nil {
			return fmt.Errorf("failed to update environment mapping for %s: %w", envName, err)
		}
		if err := s.envVariableRepo.DeleteByConfigAndEnv(ctx, tx, configUUID, envUUID); err != nil {
			return fmt.Errorf("failed to delete old environment variables for %s: %w", envName, err)
		}
		if err := s.envVariableRepo.CreateBatch(ctx, tx, variables); err != nil {
			return fmt.Errorf("failed to create environment variables for %s: %w", envName, err)
		}
		// The old proxy is retired after the update succeeds; recorded with the switch, so it is retired even if
		// that cleanup fails.
		if oldProxy != nil {
			if err := s.llmProxyService.RecordRetirement(ctx, tx, ouID, oldProxy.UUID, oldProxy.Handle); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return "", rbRes, pendingAppBinding{}, err
	}

	return oldProxyHandle, rbRes, pendingBind, nil
}

// processEnvProxyUpdate handles Scenario B: same provider, update proxy config and redeploy.
// No DB TX needed — mapping already points to the same proxy UUID.
// Returns a non-nil rollback resource only if a new providerAPIKeyID was created.
func (s *agentConfigurationService) processEnvProxyUpdate(
	ctx context.Context,
	config *gwmodels.AgentConfiguration,
	env *modkit.Environment,
	envUUID uuid.UUID,
	envName string,
	envMapping gwmodels.EnvModelConfigRequest,
	existingMapping *gwmodels.EnvAgentModelMapping,
	ouID string,
	policy placementPolicy,
) (rollbackResource, error) {
	s.logger.Info("Updating proxy configuration for environment",
		"environment", envName,
		"providerName", envMapping.ProviderName)

	if existingMapping.LLMProxy == nil {
		return rollbackResource{}, fmt.Errorf("existing proxy not found for environment %s", envName)
	}

	gateway, err := s.llmProxyGateway(ctx, policy, existingMapping.LLMProxy.Handle, ouID, envUUID)
	if err != nil {
		return rollbackResource{}, fmt.Errorf("failed to resolve gateway for environment %s: %w", envName, err)
	}

	// Providers an earlier save could not release are released first, so this one may route to them again.
	s.releaseDroppedProviders(ctx, ouID, existingMapping.LLMProxy.Handle, existingMapping.LLMProxy.UUID)
	proxyConfig, providerUUID, minted, err := s.buildLLMProxyUpdateConfig(ctx, config, envMapping, existingMapping.LLMProxy)
	if err != nil {
		return rollbackResource{}, fmt.Errorf("failed to build proxy config for environment %s: %w", envName, err)
	}
	if err := s.requireAdditionalOnGateway(ctx, ouID, gateway.UUID, proxyConfig.Configuration); err != nil {
		s.revokeMintedKeys(ctx, ouID, minted)
		return rollbackResource{}, fmt.Errorf("environment %s: %w", envName, err)
	}

	// LLMProxy.Handle is gorm:"-"; the repository backfills it from Configuration.Name.
	// Use the existing proxy's handle rather than recomputing it, so the proxy identity
	// is preserved exactly as created.
	proxyHandle := existingMapping.LLMProxy.Handle
	proxyConfig.UUID = existingMapping.LLMProxy.UUID
	proxyConfig.Handle = proxyHandle
	proxyConfig.CreatedBy = existingMapping.LLMProxy.CreatedBy
	proxyConfig.Status = existingMapping.LLMProxy.Status

	// A provider the update drops keeps its record and stored key until the save can no longer be rolled back:
	// restoring the prior configuration needs them.
	updatedProxy, err := s.llmProxyService.Update(gwrepo.KeepDroppedProviders(ctx), proxyHandle, ouID, proxyConfig)
	if errors.Is(err, errProxyUpdateCommitted) {
		// The new configuration, and the keys it names, are saved: restore the prior one before revoking them.
		return rollbackResource{
			proxyHandle:       proxyHandle,
			priorProxyConfig:  existingMapping.LLMProxy,
			providerUUID:      providerUUID,
			extraProviderKeys: minted,
		}, fmt.Errorf("failed to update proxy for environment %s: %w", envName, err)
	}
	if err != nil {
		s.revokeMintedKeys(ctx, ouID, minted)
		return rollbackResource{}, fmt.Errorf("failed to update proxy for environment %s: %w", envName, err)
	}

	// The proxy's configuration was already persisted by the Update call above,
	// so every failure from here on must carry existingMapping.LLMProxy (the
	// pre-update snapshot) back to the caller — otherwise rollbackProxies has
	// no way to restore it and the proxy is left holding the new config with
	// no matching deployment.
	// The deployment the gateway serves now: a failed save restores it.
	existingDeployment, err := s.llmProxyDeploymentService.CurrentDeployment(ctx, updatedProxy, ouID, gateway.UUID)
	if err != nil {
		return rollbackResource{
			proxyHandle:       proxyHandle,
			priorProxyConfig:  existingMapping.LLMProxy,
			providerUUID:      providerUUID,
			extraProviderKeys: minted,
		}, fmt.Errorf("failed to get the current deployment for environment %s: %w", envName, err)
	}

	// A nil deployment means nothing is placed on the gateway to refresh, e.g. after a public-route undeploy.
	newDeployment, err := s.llmProxyDeploymentService.Redeploy(ctx, updatedProxy, ouID, gateway.UUID,
		"the agent's model configuration changed")
	if err != nil {
		return rollbackResource{
			proxyHandle:       proxyHandle,
			priorProxyConfig:  existingMapping.LLMProxy,
			providerUUID:      providerUUID,
			extraProviderKeys: minted,
		}, fmt.Errorf("failed to redeploy proxy for environment %s: %w", envName, err)
	}

	var newDeploymentID uuid.UUID
	if newDeployment != nil {
		newDeploymentID = newDeployment.DeploymentID
	}
	s.logger.Info("Proxy configuration updated and redeployed",
		"environment", envName,
		"proxyHandle", updatedProxy.Handle,
		"newDeploymentID", newDeploymentID)

	// Persist updated PolicyConfiguration to DB.
	existingMapping.PolicyConfiguration = gwmodels.LLMPolicies(envMapping.Configuration.Policies)
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		return s.envMappingRepo.Update(ctx, tx, existingMapping)
	}); err != nil {
		// Carry the new deployment as superseded and the pre-update proxy snapshot
		// back to the caller. rollbackProxies restores the prior config, restores
		// the old deployment over the new one (deploying newDeployment already
		// superseded existingDeployment's Deployed status, see restoreDeploymentID
		// doc comment), then deletes the new one without undeploying the proxy.
		var restoreDeploymentID uuid.UUID
		if existingDeployment != nil {
			restoreDeploymentID = existingDeployment.DeploymentID
		}
		return rollbackResource{
			proxyHandle:            proxyHandle,
			supersededDeploymentID: newDeploymentID,
			gatewayID:              gateway.UUID.String(),
			priorProxyConfig:       existingMapping.LLMProxy,
			providerUUID:           providerUUID,
			restoreDeploymentID:    restoreDeploymentID,
			extraProviderKeys:      minted,
		}, fmt.Errorf("failed to update policy configuration for environment %s: %w", envName, err)
	}

	if existingDeployment != nil && newDeployment != nil && existingDeployment.DeploymentID != newDeploymentID {
		if err := s.llmProxyDeploymentService.DeleteLLMProxyDeployment(updatedProxy.Handle, existingDeployment.DeploymentID.String(), ouID); err != nil {
			s.logger.Warn("Failed to clean up old deployment after redeployment",
				"environment", envName,
				"oldDeploymentID", existingDeployment.DeploymentID,
				"error", err)
		}
	}

	// Scenario B preserves the proxy handle and context path, so the proxy URL and secret reference
	// are identical to what is already injected. Skip Component CR and ReleaseBinding updates to
	// avoid triggering an unnecessary agent pod restart.

	// The providers the proxy no longer routes to lose its record, its stored key and the key itself. One another
	// update routes to again keeps all three; one a failed release leaves is released by the next save.
	s.releaseDroppedProviders(ctx, ouID, proxyHandle, updatedProxy.UUID)

	return rollbackResource{providerUUID: providerUUID}, nil
}

// processNewEnv handles Scenario C: new environment added during update.
// Mirrors Create() per-env logic: external ops then a short per-env TX.
func (s *agentConfigurationService) processNewEnv(
	ctx context.Context,
	configUUID uuid.UUID,
	config *gwmodels.AgentConfiguration,
	env *modkit.Environment,
	envUUID uuid.UUID,
	envName string,
	envMapping gwmodels.EnvModelConfigRequest,
	ouID string,
	existingVarNames map[string]string,
	policy placementPolicy,
	firstEnvName string,
) (rollbackResource, pendingAppBinding, error) {
	s.logger.Info("Adding new environment to configuration",
		"environment", envName,
		"providerName", envMapping.ProviderName)

	proxyConfig, providerAPIKeyID, providerUUID, scopedID, extraKeys, err := s.buildLLMProxyConfig(ctx, config, env.Name, envMapping)
	if err != nil {
		return rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to build proxy config for environment %s: %w", envName, err)
	}

	// Register provider credentials immediately so they are cleaned up on any subsequent failure.
	rbRes := rollbackResource{providerAPIKeyID: providerAPIKeyID, providerUUID: providerUUID, extraProviderKeys: extraKeys}

	// Resolve gateway where the provider is deployed
	gateway, err := s.resolveGatewayForProvider(ctx, providerUUID, ouID, envUUID, policy)
	if err == nil {
		err = s.requireAdditionalOnGateway(ctx, ouID, gateway.UUID, proxyConfig.Configuration)
	}
	if err != nil {
		return rbRes, pendingAppBinding{}, fmt.Errorf("failed to resolve gateway for environment %s: %w", envName, err)
	}

	proxy, err := s.llmProxyService.Create(ctx, ouID, gwmodels.UserRoleSystem, proxyConfig)
	if err != nil {
		return rbRes, pendingAppBinding{}, fmt.Errorf("failed to create proxy for environment %s: %w", envName, err)
	}
	rbRes.proxyHandle = proxy.Handle

	deployment, err := s.llmProxyDeploymentService.DeployForEnvironment(ctx, proxy, ouID, envUUID, gateway.UUID)
	if err != nil {
		return rbRes, pendingAppBinding{}, fmt.Errorf("failed to deploy proxy for environment %s: %w", envName, err)
	}
	rbRes.deploymentID = deployment.DeploymentID
	rbRes.gatewayID = gateway.UUID.String()

	proxyAPIKey, err := s.llmProxyAPIKeyService.CreateAPIKey(ctx, ouID, proxy.Handle, &gwmodels.CreateAPIKeyRequest{
		Name:    fmt.Sprintf("%s-key", scopedID),
		Purpose: policy.apiKeyPurpose(),
	})
	if err != nil {
		return rbRes, pendingAppBinding{}, fmt.Errorf("failed to generate API key for environment %s: %w", envName, err)
	}
	rbRes.proxyAPIKeyID = proxyAPIKey.KeyID

	// Ensure one AI application exists per agent+env and bind the proxy API key
	// — deferred until every environment succeeds (flushPendingAppBindings in Update).
	agentAppHandle := agentAppIdentifier(config.ProjectName, config.AgentID, envName)
	pendingBind := pendingAppBinding{
		ouID: ouID, projectName: config.ProjectName, agentID: config.AgentID, envName: envName,
		appHandle:  agentAppHandle,
		appName:    fmt.Sprintf("%s Application", config.AgentID),
		apiKeyUUID: proxyAPIKey.KeyID,
	}

	envConfigTemplates, err := s.buildEnvironmentVariables(config.Name, varNamesToOverrides(existingVarNames))
	if err != nil {
		s.rollbackProxies(ctx, []rollbackResource{rbRes}, ouID)
		return rollbackResource{}, pendingAppBinding{}, fmt.Errorf("failed to build environment variables for %s: %w", envName, err)
	}
	variables := []gwmodels.AgentEnvConfigVariable{}
	for _, envConfigTemplate := range envConfigTemplates {
		variables = append(variables, gwmodels.AgentEnvConfigVariable{
			ConfigUUID:      config.UUID,
			EnvironmentUUID: envUUID,
			VariableName:    envConfigTemplate.Name,
			VariableKey:     envConfigTemplate.Key,
		})
	}

	// Short per-env TX: DB writes only.
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		mapping := &gwmodels.EnvAgentModelMapping{
			ConfigUUID:      configUUID,
			EnvironmentUUID: envUUID,
			LLMProxyUUID:    proxy.UUID,
		}
		if err := s.envMappingRepo.Create(ctx, tx, mapping); err != nil {
			return fmt.Errorf("failed to create environment mapping for %s: %w", envName, err)
		}
		if err := s.envVariableRepo.CreateBatch(ctx, tx, variables); err != nil {
			return fmt.Errorf("failed to create environment variables for %s: %w", envName, err)
		}
		return nil
	}); err != nil {
		return rbRes, pendingAppBinding{}, err
	}

	return rbRes, pendingBind, nil
}

// processEnvRemoval handles Scenario D: environment removed from the request.
// Removes env vars from the ReleaseBinding and, only when this is the last
// remaining environment (isLastEnv == true), also clears the Component CR.
func (s *agentConfigurationService) processEnvRemoval(
	ctx context.Context,
	configUUID uuid.UUID,
	envUUIDStr string,
	mapping *gwmodels.EnvAgentModelMapping,
	configName string,
	envName string,
	ouID string,
	projectName string,
	agentName string,
	policy placementPolicy,
	existingVarNames map[string]string,
	isLastEnv bool,
) error {
	proxyHandle := "<nil>"
	if mapping.LLMProxy != nil {
		proxyHandle = mapping.LLMProxy.Handle
	}
	s.logger.Info("Removing environment from configuration",
		"environment", envUUIDStr,
		"proxyHandle", proxyHandle)

	envUUIDParsed, err := uuid.Parse(envUUIDStr)
	if err != nil {
		return fmt.Errorf("invalid environment UUID %q: %w", envUUIDStr, err)
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.envVariableRepo.DeleteByConfigAndEnv(ctx, tx, configUUID, envUUIDParsed); err != nil {
			return fmt.Errorf("failed to delete environment variables for %s: %w", envUUIDStr, err)
		}
		if err := s.envMappingRepo.Delete(ctx, tx, mapping.ConfigUUID, mapping.EnvironmentUUID); err != nil {
			return fmt.Errorf("failed to delete environment mapping for %s: %w", envUUIDStr, err)
		}
		// The proxy no mapping uses now is retired after the update; recorded here, so it is retired even if that
		// cleanup fails.
		if mapping.LLMProxy != nil {
			return s.llmProxyService.RecordRetirement(ctx, tx, ouID, mapping.LLMProxy.UUID, mapping.LLMProxy.Handle)
		}
		return nil
	})
}
