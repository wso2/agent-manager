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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
)

func (s *agentConfigurationService) createLLMConfig(ctx context.Context, ouID, projectName, agentID string,
	req gwmodels.CreateAgentModelConfigRequest, createdBy string, policy placementPolicy,
) (*gwmodels.AgentModelConfigResponse, error) {
	// Validate that at least one environment mapping is provided (CRIT-5).
	// The binding:"required,min=1" tag on the DTO is ignored by net/http + json.NewDecoder,
	// so we enforce it explicitly here.
	if len(req.EnvMappings) == 0 {
		return nil, fmt.Errorf("%w: at least one environment mapping is required", httpx.ErrInvalidInput)
	}

	// Fail fast: validate env var names before any I/O.
	// If the config name would generate a reserved env var prefix the error is returned here,
	// before any gateway/proxy/deployment resources have been created.
	// The returned slice is intentionally discarded; it is rebuilt at deployment time.
	if _, err := s.buildEnvironmentVariables(req.Name, req.EnvironmentVariables); err != nil {
		return nil, errors.Join(httpx.ErrInvalidInput, err)
	}

	// Validate all providers exist and are in catalog (shared with the create-time preflight).
	handles := make([]string, 0, len(req.EnvMappings))
	for envName, envMapping := range req.EnvMappings {
		handles = append(handles, envMapping.ProviderName)
		if err := envMapping.Configuration.Resilience.Validate(); err != nil {
			return nil, fmt.Errorf("%w: environment %s: %w", httpx.ErrInvalidInput, envName, err)
		}
		if envMapping.Routing != nil {
			if err := validateRoutingRequest(envMapping.Routing); err != nil {
				return nil, fmt.Errorf("environment %s: %w", envName, err)
			}
			handles = append(handles, routingProviderHandles(envMapping.ProviderName, envMapping.Routing)...)
		}
	}
	if err := s.ValidateProvidersInCatalog(ctx, ouID, handles); err != nil {
		return nil, err
	}

	// Validate environment UUIDs exist
	envs, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]*modkit.Environment)
	for _, env := range envs {
		envMap[env.Name] = env
	}

	for envName := range req.EnvMappings {
		if _, exists := envMap[envName]; !exists {
			return nil, fmt.Errorf("%w: %s", gwerr.ErrEnvironmentNotFound, envName)
		}
	}

	if err := s.requireProviderPlacements(ctx, ouID, req.EnvMappings, envMap, nil, policy); err != nil {
		return nil, err
	}

	// Build config struct (UUID assigned on Create)
	config := &gwmodels.AgentConfiguration{
		Name:        req.Name,
		Description: req.Description,
		AgentID:     agentID,
		TypeID:      gwmodels.AgentConfigTypeToID(req.Type),
		OUID:        ouID,
		ProjectName: projectName,
	}

	// Phase 1 — Short TX: persist config row only.
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.agentConfigRepo.Create(ctx, tx, config); err != nil {
			if errors.Is(err, gwerr.ErrAgentConfigAlreadyExists) {
				return err
			}
			return fmt.Errorf("failed to create configuration: %w", err)
		}
		return nil
	}); err != nil {
		if errors.Is(err, gwerr.ErrAgentConfigAlreadyExists) {
			return nil, gwerr.ErrAgentConfigAlreadyExists
		}
		return nil, err
	}

	// Track created resources for rollback across all environments.
	var rollbackResources []rollbackResource

	// AI application bindings are deferred until every environment below
	// succeeds — see flushPendingAppBindings.
	var pendingAppBindings []pendingAppBinding

	// Track credentials for external agents.
	var envCredentials map[string]envCredentialData
	if policy.external() {
		envCredentials = make(map[string]envCredentialData)
	}

	// Phase 2 — Loop over environments: external ops first, then short per-env TX.
	// NOTE: map iteration order is non-deterministic; partial failures leave a random subset processed.
	for envName, envMapping := range req.EnvMappings {
		// Context cancellation check before each env.
		select {
		case <-ctx.Done():
			// Use a fresh context for cleanup so cancelled ctx doesn't prevent rollback (CRIT-2).
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			s.processRollBack(cleanupCtx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("operation cancelled: %w", ctx.Err())
		default:
		}

		env, exists := envMap[envName]
		if !exists {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("%w: %s", gwerr.ErrEnvironmentNotFound, envName)
		}

		envUUID, err := uuid.Parse(env.ID)
		if err != nil {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("invalid environment id %q: %w", envName, err)
		}

		// External ops — no transaction held.
		proxyConfig, providerAPIKeyID, providerUUID, scopedID, extraKeys, err := s.buildLLMProxyConfig(ctx, config, env.Name, envMapping)
		if err != nil {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("failed to build proxy config for environment %s: %w", envName, err)
		}
		// Track provider credentials immediately so they are cleaned up even if proxy creation fails.
		rollbackResources = append(rollbackResources, rollbackResource{
			providerAPIKeyID:  providerAPIKeyID,
			providerUUID:      providerUUID,
			extraProviderKeys: extraKeys,
		})
		// Capture index immediately after append to avoid fragile len(slice)-1 indexing below.
		rbIdx := len(rollbackResources) - 1

		// Resolve gateway where the provider is deployed (ensures proxy uses the same gateway)
		gateway, err := s.resolveGatewayForProvider(ctx, providerUUID, ouID, envUUID, policy)
		if err == nil {
			err = s.requireAdditionalOnGateway(ctx, ouID, gateway.UUID, proxyConfig.Configuration)
		}
		if err != nil {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("failed to resolve gateway for environment %s: %w", envName, err)
		}

		proxy, err := s.llmProxyService.Create(ctx, ouID, createdBy, proxyConfig)
		if err != nil {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("failed to create proxy for environment %s: %w", envName, err)
		}
		// Update the rollback entry with the proxy handle now that it was created.
		rollbackResources[rbIdx].proxyHandle = proxy.Handle

		deployment, err := s.llmProxyDeploymentService.DeployForEnvironment(ctx, proxy, ouID, envUUID, gateway.UUID)
		if err != nil {
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, fmt.Errorf("failed to deploy proxy for environment %s: %w", envName, err)
		}
		rollbackResources[rbIdx].deploymentID = deployment.DeploymentID
		rollbackResources[rbIdx].gatewayID = gateway.UUID.String()

		proxyAPIKey, err := s.llmProxyAPIKeyService.CreateAPIKey(ctx, ouID, proxy.Handle, &gwmodels.CreateAPIKeyRequest{
			Name:    fmt.Sprintf("%s-key", scopedID),
			Purpose: policy.apiKeyPurpose(),
		})
		if err != nil {
			s.rollbackProxies(ctx, rollbackResources, ouID)
			s.compensatingDeleteConfig(ctx, config.UUID, ouID)
			return nil, fmt.Errorf("failed to generate API key for environment %s: %w", envName, err)
		}
		s.logger.Info("Created proxy API key", "proxyHandle", proxy.Handle, "proxyKeyName", proxyAPIKey.KeyID, "name", fmt.Sprintf("%s-key", scopedID))
		rollbackResources[rbIdx].proxyAPIKeyID = proxyAPIKey.KeyID

		// Ensure one AI application exists per agent+env and bind the proxy API
		// key — deferred until every environment succeeds (flushPendingAppBindings).
		agentAppHandle := agentAppIdentifier(config.ProjectName, config.AgentID, env.Name)
		pendingAppBindings = append(pendingAppBindings, pendingAppBinding{
			ouID: ouID, projectName: config.ProjectName, agentID: config.AgentID, envName: env.Name,
			appHandle:  agentAppHandle,
			appName:    fmt.Sprintf("%s Application", config.AgentID),
			apiKeyUUID: proxyAPIKey.KeyID,
		})

		// Public proxy URL (nil-safe context) — what an external agent's operator is handed.
		var proxyContext *string
		if proxy != nil {
			proxyContext = proxy.Configuration.Context
		}
		proxyURL := buildPublicProxyURL(gateway, proxyContext)

		// Capture credentials for external agents.
		if policy.external() {
			envCredentials[envUUID.String()] = envCredentialData{
				apiKey:   proxyAPIKey.APIKey,
				proxyURL: proxyURL,
			}
		}

		// Build environment variables (pure computation, no I/O).
		envConfigTemplates, err := s.buildEnvironmentVariables(config.Name, req.EnvironmentVariables)
		if err != nil {
			s.rollbackProxies(ctx, rollbackResources, ouID)
			s.compensatingDeleteConfig(ctx, config.UUID, ouID)
			return nil, fmt.Errorf("failed to build environment variables for %s: %w", envName, err)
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
				ConfigUUID:          config.UUID,
				EnvironmentUUID:     envUUID,
				LLMProxyUUID:        proxy.UUID,
				PolicyConfiguration: gwmodels.LLMPolicies(envMapping.Configuration.Policies),
			}
			if err := s.envMappingRepo.Create(ctx, tx, mapping); err != nil {
				return fmt.Errorf("failed to create environment mapping for %s: %w", envName, err)
			}
			if err := s.envVariableRepo.CreateBatch(ctx, tx, variables); err != nil {
				return fmt.Errorf("failed to create environment variables for %s: %w", envName, err)
			}
			return nil
		}); err != nil {
			// CASCADE on config row will clean up any mappings/variables written for earlier envs.
			s.processRollBack(ctx, rollbackResources, ouID, config.UUID)
			return nil, err
		}

		s.logger.Info(
			"Created proxy and deployment for environment",
			"environment", envName,
			// Public address of the proxy — NOT what a platform agent's pod is handed.
			"proxyPublicURL", proxyURL,
			"proxyUUID", proxy.UUID,
		)
	}

	// Phase 2b — Bind AI applications now that every environment has otherwise
	// succeeded; a bind failure here still rolls back everything created above.
	if err := s.flushPendingAppBindings(ctx, pendingAppBindings, &rollbackResources); err != nil {
		s.rollbackProxies(ctx, rollbackResources, ouID)
		s.compensatingDeleteConfig(ctx, config.UUID, ouID)
		return nil, err
	}

	// Phase 3 — Success.
	s.logger.Info(
		"Agent configuration created successfully",
		"configUUID", config.UUID,
		"configName", config.Name,
		"agentID", agentID,
		"ouID", ouID,
		"projectName", projectName,
		"createdBy", createdBy,
		"environmentCount", len(req.EnvMappings),
	)

	// Return created configuration with credentials for external agents
	if policy.external() {
		return s.buildExternalAgentConfigResponse(ctx, config, envCredentials)
	}
	return s.Get(ctx, config.UUID, ouID, projectName, agentID)
}

func (s *agentConfigurationService) deleteLLMConfig(ctx context.Context, existingConfig *gwmodels.AgentConfiguration, ouID, projectName, agentName string) error {
	configUUID := existingConfig.UUID

	s.logger.Info("Deleting agent configuration", "configUUID", existingConfig.UUID, "name", existingConfig.Name)

	// Get all environment mappings
	mappings, err := s.envMappingRepo.ListByConfig(ctx, configUUID)
	if err != nil {
		return fmt.Errorf("failed to list environment mappings: %w", err)
	}

	environments, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		return fmt.Errorf("error while listing environments: %w", err)
	}

	envIDNameMap := make(map[string]string)

	for _, env := range environments {
		envIDNameMap[env.ID] = env.Name
	}

	// Steps 1-4: Per-mapping cleanup in strict order before DB deletion.
	// External resources are cleaned up before DB deletion so that if any step fails,
	// the DB row remains and the caller can retry. On retry, already-deleted external
	// resources are skipped gracefully.
	// Order matters: revoke API keys (1) before undeploying (2) so the gateway still has
	// the proxy config when it processes the revocation event.
	//
	// Key names mirror the naming convention used during Create/buildLLMProxyConfig:
	//   proxyHandle       = "{configPrefix}-{hash}-{providerHash}-proxy"  (= Configuration.Name)
	//   proxy API key     = "{configPrefix}-{hash}-{providerHash}-key"
	//   provider API key  = "{configPrefix}-{hash}-{providerHash}-proxy"  (= proxyHandle)
	for _, mapping := range mappings {
		if mapping.LLMProxy == nil {
			continue
		}
		_, ok := envIDNameMap[mapping.EnvironmentUUID.String()]
		if !ok {
			s.logger.Warn("environment is not available")
			continue
		}

		// Handle is backfilled from Configuration.Name by the repository
		// ("{configPrefix}-{hash}-{providerHash}-proxy"), since LLMProxy.Handle is gorm:"-".
		proxyHandle := mapping.LLMProxy.Handle

		// Step 1: Revoke API keys (must happen before undeployment so the gateway still has
		// the proxy config when it processes the revocation event).
		proxyKeyName := fmt.Sprintf("%s-key", strings.TrimSuffix(proxyHandle, "-proxy"))
		providerKeyName := proxyHandle

		s.logger.Info("Revoking API keys", "proxyHandle", proxyHandle, "proxyKeyName", proxyKeyName, "providerKeyName", providerKeyName)

		if err := s.llmProxyAPIKeyService.RevokeAPIKey(ctx, ouID, proxyHandle, proxyKeyName); err != nil {
			s.logger.Warn(
				"Failed to revoke proxy API key during deletion (best-effort)",
				"proxyHandle", proxyHandle,
				"keyName", proxyKeyName,
				"error", err,
			)
		}

		// A key on an additional provider is recorded only by this proxy: keep the proxy while one fails, so
		// deleting the configuration again retries it.
		additionalErrs := s.releaseDroppedProviders(ctx, ouID, providerKeyName, mapping.LLMProxy.UUID)
		additionalErrs = append(additionalErrs,
			s.revokeAdditionalProviderKeys(ctx, ouID, providerKeyName, mapping.LLMProxy.Configuration.AdditionalProviders)...)
		if len(additionalErrs) > 0 {
			return fmt.Errorf("failed to revoke the additional provider keys of proxy %q: %w",
				proxyHandle, errors.Join(additionalErrs...))
		}

		// Revoke provider API key (only if provider auth was configured).
		if mapping.LLMProxy.Configuration.UpstreamAuth != nil {
			providerUUID := mapping.LLMProxy.ProviderUUID.String()
			if err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, providerUUID, providerKeyName); err != nil {
				s.logger.Warn(
					"Failed to revoke provider API key during deletion (best-effort)",
					"providerUUID", providerUUID,
					"keyName", providerKeyName,
					"error", err,
				)
			}
		}

		// Step 2: Undeploy proxy deployments.
		s.logger.Info(
			"Cleaning up proxy deployments for deleted config",
			"configUUID", configUUID,
			"proxyHandle", proxyHandle,
		)

		if err := s.llmProxyDeploymentService.UndeployEverywhere(ctx, proxyHandle, ouID); err != nil {
			if errors.Is(err, gwerr.ErrLLMProxyNotFound) {
				// Proxy already gone — skip deployment cleanup for this mapping.
				s.logger.Info(
					"Proxy already deleted, skipping deployment cleanup",
					"proxyHandle", proxyHandle,
				)
			} else {
				s.logger.Error(
					"Failed to undeploy proxy during cleanup",
					"proxyHandle", proxyHandle,
					"error", err,
				)
			}
		}

		// Step 3: Delete proxy record.
		if err := s.llmProxyService.Delete(ctx, proxyHandle, ouID, s.llmProxyDeploymentService); err != nil {
			// ErrLLMProxyNotFound means already deleted — treat as success.
			if !errors.Is(err, gwerr.ErrLLMProxyNotFound) {
				return fmt.Errorf("failed to delete proxy %q: %w", proxyHandle, err)
			}
			s.logger.Info("Proxy already deleted, skipping", "proxyHandle", proxyHandle)
		}
	}

	// Step 4: Delete DB records only after all external resources are confirmed cleaned up.
	err = s.db.Transaction(func(tx *gorm.DB) error {
		// Delete configuration (cascades to mappings and variables)
		if err := s.agentConfigRepo.Delete(ctx, tx, configUUID, ouID); err != nil {
			return fmt.Errorf("failed to delete configuration: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	modkit.AuditResource(ctx, "agent-config", configUUID.String(), existingConfig.Name)
	modkit.AuditDetail(ctx, "agentName", agentName)
	modkit.AuditDetail(ctx, "configName", existingConfig.Name)
	modkit.AuditDetail(ctx, "environmentCount", len(mappings))
	s.logger.Info(
		"Agent configuration deleted successfully",
		"configUUID", configUUID,
		"configName", existingConfig.Name,
		"ouID", ouID,
		"environmentCount", len(mappings),
	)

	return nil
}

// buildLLMProxyConfig constructs proxy configuration from request.
// Returns the proxy config, provider API key ID, provider UUID, the
// scoped ID used to derive the proxy's handle, and any error. The provider UUID is needed by
// rollbackProxies to revoke the provider API key on failure. The scoped ID is returned so callers
// can name related resources (deployment, proxy API key) without re-deriving it from proxy.Handle.
//
// The proxy handle folds in the target provider's UUID, so a proxy's identity is always
// provider-specific. This matters most on a provider swap (processEnvProviderChange): the
// replacement proxy is created before the old one is deleted, so if the handle didn't vary by
// provider, the new proxy would collide with the still-live old one under the exact same handle.
func (s *agentConfigurationService) buildLLMProxyConfig(
	ctx context.Context,
	config *gwmodels.AgentConfiguration,
	envName string,
	envMapping gwmodels.EnvModelConfigRequest,
) (*gwmodels.LLMProxy, string, string, string, []providerKeyRef, error) {
	project, err := LookupProject(ctx, s.ocClient, config.OUID, config.ProjectName)
	if err != nil {
		return nil, "", "", "", nil, fmt.Errorf("failed to get project: %w", err)
	}

	// Get provider details
	provider, err := s.llmProviderRepo.GetByHandle(ctx, envMapping.ProviderName, config.OUID)
	if err != nil {
		return nil, "", "", "", nil, fmt.Errorf("failed to get provider: %w", err)
	}
	if err := refuseModelsOnly(provider); err != nil {
		return nil, "", "", "", nil, fmt.Errorf("%w: %w", httpx.ErrConflict, err)
	}

	providerHash := sha256.Sum256([]byte(provider.UUID.String()))
	scopedID := fmt.Sprintf("%s-%s",
		scopedProxyIdentifier(config.ProjectName, config.AgentID, config.Name, envName),
		hex.EncodeToString(providerHash[:4]))
	proxyName := fmt.Sprintf("%s-proxy", scopedID)
	contextPath := fmt.Sprintf("/%s", scopedID)

	apiKeyId := ""
	providerUUID := provider.UUID.String()

	// Parse project UUID
	projectUUID, err := uuid.Parse(project.ID)
	if err != nil {
		return nil, "", "", "", nil, fmt.Errorf("invalid project UUID: %w", err)
	}

	// Build proxy configuration
	proxyConfig := &gwmodels.LLMProxy{
		Description: fmt.Sprintf("LLM proxy for agent %s", config.AgentID),
		ProjectUUID: projectUUID,
		Configuration: gwmodels.LLMProxyConfig{
			Name:        proxyName,
			Version:     gwmodels.DefaultProxyVersion,
			Context:     &contextPath,
			Provider:    provider.UUID.String(),
			Security:    newProxyIngressSecurity(provider),
			Policies:    envMapping.Configuration.Policies,
			Resilience:  envMapping.Configuration.Resilience,
			Annotations: agentProxyAnnotations(config.ProjectName, config.AgentID),
		},
	}

	// The additional providers' keys are named like the primary's: after the proxy.
	extraKeys, err := s.applyRouting(ctx, config.OUID, provider, envMapping, proxyName, nil, &proxyConfig.Configuration)
	if err != nil {
		s.revokeMintedKeys(ctx, config.OUID, extraKeys)
		return nil, "", "", "", nil, err
	}

	var upstreamAuthConfig gwmodels.UpstreamAuth

	providerSecurityConfig := provider.Configuration.Security
	if providerSecurityConfig != nil && providerSecurityConfig.Enabled != nil && *providerSecurityConfig.Enabled {
		// Provider is secured.
		providerApiKeyConfig := providerSecurityConfig.APIKey

		if providerApiKeyConfig != nil && providerApiKeyConfig.Enabled != nil && *providerApiKeyConfig.Enabled {
			// Provider api key security is enabled.
			// Resolved before anything is created, so a provider whose credential the
			// upstream contract can't carry fails with nothing to roll back.
			upstreamHeader, err := providerUpstreamAPIKeyAuth(provider)
			if err != nil {
				s.revokeMintedKeys(ctx, config.OUID, extraKeys)
				return nil, "", "", "", nil, err
			}

			apiKey, err := s.llmProviderAPIKeyService.CreateAPIKey(ctx, config.OUID, provider.UUID.String(), &gwmodels.CreateAPIKeyRequest{
				Name:        proxyName,
				DisplayName: proxyName,
				Purpose:     gwmodels.APIKeyPurposeConsoleManaged,
			})
			s.logger.Info("Created provider API key", "providerUUID", provider.UUID.String(), "providerKeyName", proxyName)
			if err != nil {
				s.revokeMintedKeys(ctx, config.OUID, extraKeys)
				return nil, "", "", "", nil, fmt.Errorf("failed to create api key for provider: %w", err)
			}

			apiKeyId = apiKey.KeyID

			// The proxy's repository stores the key when the proxy is saved.
			upstreamAuthConfig.Type = gwutil.StrAsStrPointer(gwmodels.AuthTypeAPIKey)
			upstreamAuthConfig.Header = gwutil.StrAsStrPointer(upstreamHeader)
			upstreamAuthConfig.Value = &apiKey.APIKey
			proxyConfig.Configuration.UpstreamAuth = &upstreamAuthConfig
		}
	}

	return proxyConfig, apiKeyId, providerUUID, scopedID, extraKeys, nil
}

// buildLLMProxyUpdateConfig builds a proxy config for the Update flow (Scenario B).
// It preserves the existing proxy's Name, Context, Security, and ProjectUUID —
// only mutable fields (Provider, UpstreamAuth, Policies) are updated.
func (s *agentConfigurationService) buildLLMProxyUpdateConfig(
	ctx context.Context,
	config *gwmodels.AgentConfiguration,
	envMapping gwmodels.EnvModelConfigRequest,
	existingProxy *gwmodels.LLMProxy,
) (*gwmodels.LLMProxy, string, []providerKeyRef, error) {
	provider, err := s.llmProviderRepo.GetByHandle(ctx, envMapping.ProviderName, config.OUID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to get provider: %w", err)
	}
	providerUUID := provider.UUID.String()

	proxyConfig := &gwmodels.LLMProxy{
		Description: fmt.Sprintf("LLM proxy for agent %s", config.AgentID),
		ProjectUUID: existingProxy.ProjectUUID,
		Configuration: gwmodels.LLMProxyConfig{
			Name:         existingProxy.Configuration.Name,
			Version:      gwmodels.DefaultProxyVersion,
			Context:      existingProxy.Configuration.Context,
			Provider:     provider.UUID.String(),
			Security:     existingProxy.Configuration.Security,
			Policies:     envMapping.Configuration.Policies,
			UpstreamAuth: existingProxy.Configuration.UpstreamAuth,
			Resilience:   envMapping.Configuration.Resilience,
			Annotations:  agentProxyAnnotations(config.ProjectName, config.AgentID),
		},
	}

	// A provider the proxy already routes to keeps its key; a new one gets a key named after the proxy.
	minted, err := s.applyRouting(ctx, config.OUID, provider, envMapping, existingProxy.Handle,
		existingProxy.Configuration.AdditionalProviders, &proxyConfig.Configuration)
	if err != nil {
		s.revokeMintedKeys(ctx, config.OUID, minted)
		return nil, "", nil, err
	}
	return proxyConfig, providerUUID, minted, nil
}
