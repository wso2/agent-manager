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
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
)

func (s *agentConfigurationService) createMCPConfig(ctx context.Context, ouID, projectName, agentID string,
	req gwmodels.CreateAgentModelConfigRequest, createdBy string, policy placementPolicy,
) (*gwmodels.AgentModelConfigResponse, error) {
	if s.mcpProxyRepo == nil || s.envMCPMappingRepo == nil || s.mcpProxyService == nil {
		return nil, fmt.Errorf("MCP configuration service is not fully configured")
	}
	if len(req.EnvMappings) == 0 {
		return nil, fmt.Errorf("%w: at least one environment mapping is required", httpx.ErrInvalidInput)
	}
	if _, err := s.buildMCPMappingEnvironmentVariables(req.Name, req.EnvironmentVariables); err != nil {
		return nil, errors.Join(httpx.ErrInvalidInput, err)
	}

	proxiesByEnv := make(map[string]*gwmodels.MCPProxy, len(req.EnvMappings))
	for envName, envMapping := range req.EnvMappings {
		proxyHandle := strings.TrimSpace(envMapping.ProviderName)
		if proxyHandle == "" {
			return nil, fmt.Errorf("%w: MCP proxy is required for environment %s", httpx.ErrInvalidInput, envName)
		}
		proxy, err := s.mcpProxyRepo.GetByHandle(ctx, proxyHandle, ouID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("MCP proxy for environment %s not found: %w", envName, gwerr.ErrMCPProxyNotFound)
			}
			return nil, fmt.Errorf("failed to validate MCP proxy for environment %s: %w", envName, err)
		}
		if err := s.requireProjectProxyInProject(ctx, proxy, ouID, projectName); err != nil {
			return nil, err
		}
		if err := s.requireProxyServerExists(ctx, proxy, ouID); err != nil {
			return nil, err
		}
		proxiesByEnv[envName] = proxy
	}
	if err := requireSingleMCPProxy(proxiesByEnv); err != nil {
		return nil, err
	}
	identity, err := s.requireProxiesAcceptAgentIdentity(ctx, ouID, projectName, agentID, proxiesByEnv)
	if err != nil {
		return nil, err
	}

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

	gateways, err := s.resolveMCPEnvGateways(ctx, ouID, proxiesByEnv, envMap, policy)
	if err != nil {
		return nil, err
	}

	config := &gwmodels.AgentConfiguration{
		Name:        req.Name,
		Description: req.Description,
		AgentID:     agentID,
		TypeID:      gwmodels.AgentConfigTypeIDMCP,
		OUID:        ouID,
		ProjectName: projectName,
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		return s.agentConfigRepo.Create(ctx, tx, config)
	}); err != nil {
		if errors.Is(err, gwerr.ErrAgentConfigAlreadyExists) {
			return nil, gwerr.ErrAgentConfigAlreadyExists
		}
		return nil, fmt.Errorf("failed to create MCP configuration: %w", err)
	}

	// Recorded straight after the configuration row and before the per-environment loop
	// below, so a connection whose proxy is deployable in no environment at all still
	// carries a resolvable reference and stays reachable from ReconcileMCPBindingsForProxy.
	// It cannot be part of the literal above: agent_mcp_config_proxy's composite foreign
	// key requires the configuration row to exist first.
	if err := s.connectConfigToProxy(ctx, ouID, config, proxiesByEnv, identity); err != nil {
		s.cleanupMCPConfig(ctx, config.UUID, ouID)
		return nil, err
	}

	// Record the scope before the per-environment loop, so a reconcile racing this create
	// cannot widen a connection the request deliberately keeps narrow (a CLI `set --env dev`
	// creates a dev-only connection).
	if err := s.recordMCPRequestScope(ctx, mcpScopeCreate, config, ouID, projectName, envMap, req.EnvMappings); err != nil {
		s.cleanupMCPConfig(ctx, config.UUID, ouID)
		return nil, err
	}

	firstEnvName := ""

	var envCredentials map[string]envCredentialData
	if policy.external() {
		envCredentials = make(map[string]envCredentialData)
	}

	// AI application bindings are deferred until every environment below
	// succeeds — see flushPendingAppBindings.
	var pendingAppBindings []pendingAppBinding

	for envName := range req.EnvMappings {
		env := envMap[envName]
		envUUID, err := uuid.Parse(env.ID)
		if err != nil {
			s.cleanupMCPConfig(ctx, config.UUID, ouID)
			return nil, fmt.Errorf("invalid environment id %q: %w", envName, err)
		}
		sourceProxy := proxiesByEnv[envName]

		envTemplates, err := s.buildMCPMappingEnvironmentVariables(config.Name, req.EnvironmentVariables)
		if err != nil {
			s.cleanupMCPConfig(ctx, config.UUID, ouID)
			return nil, fmt.Errorf("failed to build MCP environment variables for %s: %w", envName, err)
		}

		// The proxy is selected for the agent regardless of environment, but it is only
		// deployable in some of them. Elsewhere, create no mapping/deployment and inject empty
		// env vars.
		gateway, gwErr := gateways[envName].gateway, gateways[envName].err
		if gwErr != nil {
			// A create names the environments it wants, so a gateway it cannot use (no
			// egress-designated gateway, an ambiguous one, a failed lookup) fails it: deferring
			// would answer "success" with a connection that cannot bind until the gateway is
			// fixed, and an external agent would get no credentials for it at all. Only a
			// not-yet-deployable environment is recorded configured but unbound, for the
			// reconcile or the next promotion to bind.
			if !errors.Is(gwErr, errMCPEnvNotDeployable) {
				s.cleanupMCPConfig(ctx, config.UUID, ouID)
				return nil, fmt.Errorf("failed to resolve gateway for MCP environment %s: %w", envName, gwErr)
			}
			if err := s.provisionUnconfiguredMCPEnv(ctx, config, envUUID, envName, ouID, projectName, agentID,
				envTemplates, policy, firstEnvName, envCredentials); err != nil {
				s.cleanupMCPConfig(ctx, config.UUID, ouID)
				return nil, err
			}
			continue
		}

		handle := mcpMappingProxyName(projectName, agentID, config.Name, envName)
		artifactName := handle
		sourceProxyVersion := mcpProxyArtifactVersion(sourceProxy)
		mapping := &gwmodels.EnvAgentMCPMapping{
			ConfigUUID:      config.UUID,
			EnvironmentUUID: envUUID,
			MCPProxyUUID:    sourceProxy.UUID,
			ArtifactUUID:    uuid.New(),
		}
		deployedProxy := buildAgentMCPConfigProxy(config, mapping, sourceProxy, envName, ouID, handle)
		proxyMapping := buildMCPProxyMapping(sourceProxy.UUID, deployedProxy)
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			if err := s.envMCPMappingRepo.Create(ctx, tx, mapping, proxyMapping, handle, artifactName, sourceProxyVersion, ouID); err != nil {
				return err
			}
			return nil
		}); err != nil {
			s.cleanupMCPConfig(ctx, config.UUID, ouID)
			return nil, err
		}

		// The agent configuration deploys nothing: the proxy already deployed the single
		// gateway artifact for this environment. We only mint the per-agent inbound key
		// (against the shared artifact) and inject the env vars pointing at its URL.
		sharedArtifactUUID := mcpProxyEnvArtifactUUID(sourceProxy, env.ID)
		scopedID := scopedProxyIdentifier(config.ProjectName, config.AgentID, config.Name, env.Name)
		// Only provision an inbound API key when the source MCP proxy has api-key
		// security enabled. When disabled, no gateway key / app binding is created and no
		// apikey env var is injected (only the URL).
		secured := mcpProxyAPIKeySecurityEnabled(sourceProxy, mapping.EnvironmentUUID.String())
		var proxyAPIKey *gwmodels.CreateAPIKeyResponse
		if secured {
			var err error
			proxyAPIKey, err = s.createMCPMappingAPIKey(ctx, ouID, sharedArtifactUUID, mapping.ArtifactUUID, fmt.Sprintf("%s-key", scopedID))
			if err != nil {
				s.cleanupMCPConfig(ctx, config.UUID, ouID)
				return nil, fmt.Errorf("failed to generate MCP API key for environment %s: %w", envName, err)
			}
			// Ensure one AI application exists per agent+env and bind this key —
			// deferred until every environment succeeds (flushPendingAppBindings).
			agentAppHandle := agentAppIdentifier(config.ProjectName, config.AgentID, env.Name)
			pendingAppBindings = append(pendingAppBindings, pendingAppBinding{
				ouID: ouID, projectName: config.ProjectName, agentID: config.AgentID, envName: env.Name,
				appHandle:  agentAppHandle,
				appName:    fmt.Sprintf("%s Application", config.AgentID),
				apiKeyUUID: proxyAPIKey.KeyID,
			})
		}
		variables := make([]gwmodels.AgentEnvConfigVariable, 0, len(envTemplates))
		for _, envTemplate := range envTemplates {
			variables = append(variables, gwmodels.AgentEnvConfigVariable{
				ConfigUUID:      config.UUID,
				EnvironmentUUID: envUUID,
				VariableName:    envTemplate.Name,
				VariableKey:     envTemplate.Key,
			})
		}
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			return s.envVariableRepo.CreateBatch(ctx, tx, variables)
		}); err != nil {
			if secured {
				if revokeErr := s.revokeMCPMappingAPIKey(ctx, ouID, sharedArtifactUUID, mapping.ArtifactUUID, proxyAPIKey.KeyID); revokeErr != nil {
					s.logger.Warn("failed to revoke MCP API key after env var persistence failure", "environment", envName, "err", revokeErr)
				}
			}
			s.cleanupMCPConfig(ctx, config.UUID, ouID)
			return nil, fmt.Errorf("failed to create MCP environment variables for %s: %w", envName, err)
		}

		proxyURL := buildMCPProxyURL(gateway, deployedProxy.Configuration)
		if policy.external() {
			apiKey := ""
			if proxyAPIKey != nil {
				apiKey = proxyAPIKey.APIKey
			}
			envCredentials[envUUID.String()] = envCredentialData{
				apiKey:   apiKey,
				proxyURL: proxyURL,
			}
		}
	}

	// Bind AI applications now that every environment has otherwise succeeded;
	// a bind failure here still cleans up everything created above.
	var mcpAppRollback []rollbackResource
	if err := s.flushPendingAppBindings(ctx, pendingAppBindings, &mcpAppRollback); err != nil {
		// mcpAppRollback holds any AI applications a partially-successful flush
		// already created — cleanupMCPConfig only tears down the MCP config
		// itself, so those apps must be rolled back separately or they leak.
		s.rollbackProxies(ctx, mcpAppRollback, ouID)
		s.cleanupMCPConfig(ctx, config.UUID, ouID)
		return nil, err
	}

	if policy.external() {
		return s.buildExternalAgentConfigResponse(ctx, config, envCredentials)
	}
	return s.GetMCP(ctx, config.UUID, ouID, projectName, agentID)
}

func (s *agentConfigurationService) updateMCPConfig(ctx context.Context, existingConfig *gwmodels.AgentConfiguration, ouID, projectName, agentName string,
	req gwmodels.UpdateAgentModelConfigRequest,
) (*gwmodels.AgentModelConfigResponse, error) {
	if s.mcpProxyRepo == nil || s.envMCPMappingRepo == nil || s.mcpProxyService == nil {
		return nil, fmt.Errorf("MCP configuration service is not fully configured")
	}

	allEnvs, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	envMap := make(map[string]*modkit.Environment, len(allEnvs))
	uuidToEnvName := make(map[string]string, len(allEnvs))
	for _, e := range allEnvs {
		envMap[e.Name] = e
		uuidToEnvName[e.ID] = e.Name
	}

	// Resolved before anything is persisted: a failure here aborts the update, and the name
	// and description must not already be written when it does.
	policy, firstEnvName, agentErr := s.agentDeploymentShape(ctx, ouID, projectName, agentName)
	if agentErr != nil {
		return nil, agentErr
	}

	// Proxies are resolved and the agent's identity checked before anything is persisted, so a refused update
	// leaves nothing applied.
	var proxiesByEnv map[string]*gwmodels.MCPProxy
	if req.EnvMappings != nil {
		proxiesByEnv = make(map[string]*gwmodels.MCPProxy, len(req.EnvMappings))
		for envName, envMapping := range req.EnvMappings {
			if _, exists := envMap[envName]; !exists {
				return nil, fmt.Errorf("%w: %s", gwerr.ErrEnvironmentNotFound, envName)
			}
			proxyHandle := strings.TrimSpace(envMapping.ProviderName)
			if proxyHandle == "" {
				return nil, fmt.Errorf("%w: MCP proxy is required for environment %s", httpx.ErrInvalidInput, envName)
			}
			proxy, err := s.mcpProxyRepo.GetByHandle(ctx, proxyHandle, ouID)
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, fmt.Errorf("MCP proxy for environment %s not found: %w", envName, gwerr.ErrMCPProxyNotFound)
				}
				return nil, fmt.Errorf("failed to validate MCP proxy for environment %s: %w", envName, err)
			}
			if err := s.requireProjectProxyInProject(ctx, proxy, ouID, projectName); err != nil {
				return nil, err
			}
			if err := s.requireProxyServerExists(ctx, proxy, ouID); err != nil {
				return nil, err
			}
			proxiesByEnv[envName] = proxy
		}
		if err := requireSingleMCPProxy(proxiesByEnv); err != nil {
			return nil, err
		}
		// shortcut: an update that moves the connection to another proxy writes its per-environment rows (with core
		// calls between them) before the reference, so it is checked here only, not under the proxy lock as a create
		// is; an issuer removed meanwhile leaves the agent refused at the gateway (fail-closed). Upgrade if updates
		// that change the proxy become common.
		if _, err := s.requireProxiesAcceptAgentIdentity(ctx, ouID, projectName, agentName, proxiesByEnv); err != nil {
			return nil, err
		}
	}

	nameChanged := req.Name != "" && req.Name != existingConfig.Name
	if req.Name != "" {
		existingConfig.Name = req.Name
	}
	if req.Description != "" {
		existingConfig.Description = req.Description
	}
	if req.Name != "" || req.Description != "" {
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			return s.agentConfigRepo.Update(ctx, tx, existingConfig)
		}); err != nil {
			return nil, fmt.Errorf("failed to update MCP configuration: %w", err)
		}
	}

	if len(req.EnvironmentVariables) > 0 {
		if err := s.updateMCPConfigEnvironmentVariableNames(ctx, existingConfig, ouID, projectName, agentName, uuidToEnvName, policy, firstEnvName, req.EnvironmentVariables); err != nil {
			return nil, err
		}
	}

	envTemplates, err := s.mcpEnvTemplatesForConfig(ctx, existingConfig)
	if err != nil {
		return nil, err
	}

	if req.EnvMappings == nil {
		if nameChanged {
			if err := s.refreshAllMCPMappings(ctx, existingConfig, ouID, uuidToEnvName, envTemplates, policy, firstEnvName); err != nil {
				return nil, err
			}
		}
		return s.GetMCP(ctx, existingConfig.UUID, ouID, projectName, agentName)
	}

	existingEnvMap := make(map[string]*gwmodels.EnvAgentMCPMapping, len(existingConfig.EnvMCPMappings))
	for i := range existingConfig.EnvMCPMappings {
		envUUID := existingConfig.EnvMCPMappings[i].EnvironmentUUID.String()
		name := uuidToEnvName[envUUID]
		if name == "" {
			name = envUUID
		}
		existingEnvMap[name] = &existingConfig.EnvMCPMappings[i]
	}

	// Every environment's gateway is resolved once, before anything is recorded or applied: the
	// steps below commit one by one, so a self-hosted refusal must come first, and the loop
	// reuses these resolutions rather than racing a second lookup.
	gateways, err := s.resolveMCPEnvGateways(ctx, ouID, proxiesByEnv, envMap, policy)
	if err != nil {
		return nil, err
	}

	// Record the scope the request expresses before any environment is applied or torn
	// down — see recordMCPRequestScope. The per-environment steps below commit one by one,
	// so recording intent last let a mid-update failure (a teardown that errored after an
	// earlier one succeeded) return before the exclusion was written, and the next
	// reconcile re-bound the environment the user had just removed. Recording first is safe
	// in both directions: an exclusion only makes a racing reconcile do less, and an
	// inclusion only lets it bind what this request asked for anyway.
	// existingConfig still holds the pre-update mappings, so removals are visible.
	if err := s.recordMCPRequestScope(ctx, mcpScopeUpdate, existingConfig, ouID, projectName, envMap, req.EnvMappings); err != nil {
		return nil, err
	}

	for envName := range req.EnvMappings {
		env := envMap[envName]
		envUUID, err := uuid.Parse(env.ID)
		if err != nil {
			return nil, fmt.Errorf("invalid environment id %q: %w", envName, err)
		}
		sourceProxy := proxiesByEnv[envName]
		handle := mcpMappingProxyName(projectName, agentName, existingConfig.Name, envName)
		artifactName := handle
		sourceVersion := mcpProxyArtifactVersion(sourceProxy)
		// A non-deployable environment gets its mapping torn down / never created and its env
		// vars injected empty.
		gwErr := gateways[envName].err
		if gwErr != nil && !errors.Is(gwErr, errMCPEnvNotDeployable) {
			return nil, fmt.Errorf("failed to resolve gateway for MCP environment %s: %w", envName, gwErr)
		}
		deployable := gwErr == nil

		if mapping, ok := existingEnvMap[envName]; ok {
			if deployable {
				if err := s.updateExistingMCPMapping(ctx, existingConfig, mapping, sourceProxy, envName, ouID, handle, artifactName, sourceVersion, false); err != nil {
					return nil, err
				}
				if err := s.reconcileMCPMappingCredentials(ctx, existingConfig, mapping, sourceProxy, envName, ouID, envTemplates, policy, firstEnvName); err != nil {
					return nil, err
				}
			} else {
				// The environment is no longer deployable (the proxy blueprint no longer
				// configures it, or it has no active gateway): tear down the deployment/
				// credentials but keep the env var names, re-pointed to empty.
				if err := s.teardownMCPMappingKeepEnvVars(ctx, existingConfig, mapping, envName, ouID); err != nil {
					return nil, err
				}
			}
			delete(existingEnvMap, envName)
			continue
		}

		if !deployable {
			if err := s.provisionUnconfiguredMCPEnv(ctx, existingConfig, envUUID, envName, ouID, projectName, agentName,
				envTemplates, policy, firstEnvName, nil); err != nil {
				return nil, err
			}
			continue
		}

		if err := s.activateMCPMappingForEnv(ctx, existingConfig, sourceProxy, envUUID, envName, ouID,
			mcpActivationInputs{
				envTemplates: envTemplates,
				policy:       policy,
				firstEnvName: firstEnvName,
			}); err != nil {
			return nil, fmt.Errorf("failed to bind MCP proxy for environment %s: %w", envName, err)
		}
	}

	survivingEnvCount := len(req.EnvMappings)
	for envName, mapping := range existingEnvMap {
		isLastEnv := survivingEnvCount == 0
		if err := s.removeMCPMappingEnvironment(ctx, existingConfig, mapping, envName, ouID, projectName, agentName, envTemplates, policy, isLastEnv); err != nil {
			return nil, err
		}
	}

	// Re-pointed only once every environment above has been dealt with. Writing it earlier
	// would leave a half-applied proxy switch permanently unrepairable: the reference would
	// name the new proxy while the environments the loop never reached still had mapping
	// rows to the old one, and neither side's reconcile would claim them — the new proxy's
	// sees those environments as already mapped, and the old proxy's no longer recognises
	// the configuration as its own.
	//
	// A reconcile racing this update therefore acts on the OLD proxy, which is safe: the
	// loop above re-points anything it bound (see the sourceChanged branch).
	if err := s.setConfigMCPProxy(ctx, existingConfig, soleMCPProxyUUID(proxiesByEnv)); err != nil {
		return nil, err
	}

	return s.GetMCP(ctx, existingConfig.UUID, ouID, projectName, agentName)
}

// updateMCPConfigEnvironmentVariableNames renames the env vars an MCP configuration
// reports. External agents read them themselves, so only the stored names change.
func (s *agentConfigurationService) updateMCPConfigEnvironmentVariableNames(
	ctx context.Context,
	config *gwmodels.AgentConfiguration,
	ouID, projectName, agentName string,
	uuidToEnvName map[string]string,
	policy placementPolicy,
	firstEnvName string,
	overrides []gwmodels.EnvironmentVariableConfig,
) error {
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		agentVars, err := s.envVariableRepo.LockAndListByAgent(ctx, tx, ouID, projectName, agentName)
		if err != nil {
			return fmt.Errorf("failed to lock agent variable names: %w", err)
		}
		vars, err := s.envVariableRepo.ListByConfigForUpdate(ctx, tx, config.UUID)
		if err != nil {
			return fmt.Errorf("failed to load existing variable names: %w", err)
		}
		oldVarNames := make(map[string]string)
		for _, v := range vars {
			if _, ok := oldVarNames[v.VariableKey]; !ok {
				oldVarNames[v.VariableKey] = v.VariableName
			}
		}
		merged := varNamesToOverrides(oldVarNames)
		for _, ev := range overrides {
			found := false
			for i := range merged {
				if merged[i].Key == ev.Key {
					merged[i].Name = ev.Name
					found = true
					break
				}
			}
			if !found {
				merged = append(merged, ev)
			}
		}
		newTemplates, err := s.buildMCPMappingEnvironmentVariables(config.Name, merged)
		if err != nil {
			return errors.Join(httpx.ErrInvalidInput, err)
		}

		changedOldKeys := make([]string, 0, len(overrides))
		for _, ev := range overrides {
			if old, ok := oldVarNames[ev.Key]; ok && old != ev.Name {
				changedOldKeys = append(changedOldKeys, old)
			}
		}
		if len(changedOldKeys) == 0 {
			return nil
		}

		for _, template := range newTemplates {
			for _, v := range agentVars {
				if v.ConfigUUID != config.UUID && v.VariableName == template.Name {
					return fmt.Errorf("%w: environment variable name %q belongs to another configuration", httpx.ErrInvalidInput, template.Name)
				}
			}
		}

		keyNameMap := make(map[string]string, len(overrides))
		for _, ev := range overrides {
			keyNameMap[ev.Key] = ev.Name
		}
		if err := s.envVariableRepo.UpdateVariableNames(ctx, tx, config.UUID, keyNameMap); err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&gwmodels.AgentConfiguration{}).
			Where("id = ?", config.UUID).
			Update("updated_at", time.Now()).Error; err != nil {
			return fmt.Errorf("failed to bump MCP configuration updatedAt: %w", err)
		}

		return nil
	}); err != nil {
		return fmt.Errorf("failed to update MCP environment variable names: %w", err)
	}
	return nil
}

func (s *agentConfigurationService) refreshAllMCPMappings(ctx context.Context, config *gwmodels.AgentConfiguration, ouID string, uuidToEnvName map[string]string,
	envTemplates []EnvConfigTemplate, policy placementPolicy, firstEnvName string,
) error {
	for i := range config.EnvMCPMappings {
		mapping := &config.EnvMCPMappings[i]
		envName := uuidToEnvName[mapping.EnvironmentUUID.String()]
		if envName == "" || mapping.MCPProxy == nil {
			continue
		}
		if mcpProxyEnvArtifactUUID(mapping.MCPProxy, mapping.EnvironmentUUID.String()) == uuid.Nil {
			s.logger.Warn("skipping MCP mapping refresh; missing shared artifact", "environment", envName)
			continue
		}
		handle := mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName)
		artifactName := handle
		version := mcpProxyArtifactVersion(mapping.MCPProxy)
		if err := s.updateExistingMCPMapping(ctx, config, mapping, mapping.MCPProxy, envName, ouID, handle, artifactName, version, false); err != nil {
			return err
		}
		if err := s.reconcileMCPMappingCredentials(ctx, config, mapping, mapping.MCPProxy, envName, ouID, envTemplates, policy, firstEnvName); err != nil {
			return err
		}
	}
	return nil
}

func (s *agentConfigurationService) updateExistingMCPMapping(ctx context.Context, config *gwmodels.AgentConfiguration, mapping *gwmodels.EnvAgentMCPMapping,
	sourceProxy *gwmodels.MCPProxy, envName, ouID, handle, artifactName, version string, redeploy bool,
) error {
	mapping.MCPProxyUUID = sourceProxy.UUID
	mapping.MCPProxy = sourceProxy
	deployedProxy := buildAgentMCPConfigProxy(config, mapping, sourceProxy, envName, ouID, handle)
	proxyMapping := buildMCPProxyMapping(sourceProxy.UUID, deployedProxy)
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.WithContext(ctx).Model(&gwmodels.Artifact{}).
			Where("id = ?", mapping.ArtifactUUID).
			Updates(map[string]interface{}{
				"handle":     handle,
				"name":       artifactName,
				"version":    version,
				"kind":       gwmodels.KindMCPMapping,
				"in_catalog": false,
				"updated_at": time.Now(),
			}).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&gwmodels.MCPProxyMapping{}).
			Where("id = ?", mapping.ArtifactUUID).
			Updates(map[string]interface{}{
				"source_mcp_proxy_id": proxyMapping.SourceMCPProxyUUID,
				"description":         proxyMapping.Description,
				"configuration":       dbx.JSON(proxyMapping.Configuration),
			}).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&gwmodels.EnvAgentMCPMapping{}).
			Where("config_id = ? AND environment_id = ?", mapping.ConfigUUID, mapping.EnvironmentUUID).
			Updates(map[string]interface{}{
				"mcp_proxy_id":        mapping.MCPProxyUUID,
				"mapping_artifact_id": mapping.ArtifactUUID,
			}).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		return fmt.Errorf("failed to update MCP mapping for environment %s: %w", envName, err)
	}
	// redeploy is retained for signature compatibility; agent configurations no longer
	// deploy their own gateway artifacts (the proxy owns the per-environment artifact).
	_ = redeploy
	return nil
}

// provisionUnconfiguredMCPEnv handles an environment the selected MCP proxy has no
// blueprint block for: no mapping is created, nothing is deployed and no API key is
// minted. It persists the per-environment env var name rows (with empty secret
// references) and injects the URL + API-key env vars as empty strings for internal
// agents, or records empty credentials for external agents — so the agent still has the
// variable names defined but blank in that environment. Env var name persistence is
// hard (returns an error); the runtime injection is best-effort (logged and continued),
// mirroring the configured path.
func (s *agentConfigurationService) provisionUnconfiguredMCPEnv(ctx context.Context,
	config *gwmodels.AgentConfiguration, envUUID uuid.UUID, envName, ouID, projectName, agentID string,
	envTemplates []EnvConfigTemplate, policy placementPolicy, firstEnvName string,
	envCredentials map[string]envCredentialData,
) error {
	// Reuse the idempotent row-creation helper so repeated updateMCPConfig calls for an
	// unconfigured environment do not accumulate duplicate env var rows for the same
	// config/environment pair.
	if err := s.ensureMCPEnvVarRows(ctx, config.UUID, envUUID, envTemplates); err != nil {
		return fmt.Errorf("failed to create MCP environment variables for %s: %w", envName, err)
	}

	if envCredentials != nil {
		envCredentials[envUUID.String()] = envCredentialData{apiKey: "", proxyURL: ""}
	}
	return nil
}

func (s *agentConfigurationService) cleanupMCPMappingCredentials(ctx context.Context, config *gwmodels.AgentConfiguration, mapping *gwmodels.EnvAgentMCPMapping, envName, ouID string) {
	if config == nil || mapping == nil || envName == "" {
		return
	}
	handle := mcpMappingProxyName(config.ProjectName, config.AgentID, config.Name, envName)
	scopedID := scopedProxyIdentifier(config.ProjectName, config.AgentID, config.Name, envName)
	keyName := fmt.Sprintf("%s-key", scopedID)
	if err := s.revokeAllMCPMappingAPIKeys(ctx, ouID, s.resolveMCPMappingAPIID(ctx, mapping, ouID), mapping.ArtifactUUID); err != nil {
		s.logger.Warn("failed to revoke MCP mapping API key", "mappingHandle", handle, "keyName", keyName, "err", err)
	}
}

func (s *agentConfigurationService) removeMCPMappingEnvironment(ctx context.Context, config *gwmodels.AgentConfiguration, mapping *gwmodels.EnvAgentMCPMapping,
	envName, ouID, projectName, agentName string, envTemplates []EnvConfigTemplate, policy placementPolicy, isLastEnv bool,
) error {
	s.cleanupMCPMappingCredentials(ctx, config, mapping, envName, ouID)
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.envVariableRepo.DeleteByConfigAndEnv(ctx, tx, config.UUID, mapping.EnvironmentUUID); err != nil {
			return err
		}
		if err := s.envMCPMappingRepo.Delete(ctx, tx, mapping.ConfigUUID, mapping.EnvironmentUUID); err != nil {
			return err
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mapping.ArtifactUUID)
	})
}

// deleteMCPMappingArtifacts deletes the mappings' gateway artifacts with their deployments and status rows in tx, the
// deleting transaction, and writes their delete events last in it.
func (s *agentConfigurationService) deleteMCPMappingArtifacts(ctx context.Context, tx *gorm.DB, ouID string, artifactUUIDs ...uuid.UUID) error {
	var events []reconcile.DeleteEvents
	if s.mcpProxyService != nil {
		var err error
		if events, err = s.mcpProxyService.prepareMCPArtifactDeletes(ctx, tx, ouID, artifactUUIDs, false); err != nil {
			return err
		}
	}
	for _, artifactUUID := range artifactUUIDs {
		if err := deleteMCPArtifactRows(tx, artifactUUID, ouID); err != nil {
			return err
		}
	}
	return reconcile.MergeDeleteEvents(events...).Publish(ctx, tx)
}

func mcpMappingArtifacts(mappings []gwmodels.EnvAgentMCPMapping) []uuid.UUID {
	artifactUUIDs := make([]uuid.UUID, 0, len(mappings))
	for _, mapping := range mappings {
		artifactUUIDs = append(artifactUUIDs, mapping.ArtifactUUID)
	}
	return artifactUUIDs
}

// teardownMCPMappingKeepEnvVars removes an MCP mapping's gateway deployment and
// credentials for an environment whose proxy blueprint no longer has a block, but KEEPS
// the env var name rows (the caller re-points their values to empty). It mirrors
// removeMCPMappingEnvironment minus the ReleaseBinding/Component env var removal and
// minus deleting the env var rows.
func (s *agentConfigurationService) teardownMCPMappingKeepEnvVars(ctx context.Context, config *gwmodels.AgentConfiguration,
	mapping *gwmodels.EnvAgentMCPMapping, envName, ouID string,
) error {
	s.cleanupMCPMappingCredentials(ctx, config, mapping, envName, ouID)
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.envMCPMappingRepo.Delete(ctx, tx, mapping.ConfigUUID, mapping.EnvironmentUUID); err != nil {
			return err
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mapping.ArtifactUUID)
	})
}

func mcpProxyArtifactVersion(source *gwmodels.MCPProxy) string {
	if source == nil {
		return gwmodels.DefaultProxyVersion
	}
	if source.Artifact != nil && source.Artifact.Version != "" {
		return source.Artifact.Version
	}
	if source.Version != "" {
		return source.Version
	}
	if source.Configuration.Version != "" {
		return source.Configuration.Version
	}
	return gwmodels.DefaultProxyVersion
}

func (s *agentConfigurationService) deleteMCPConfig(ctx context.Context, existingConfig *gwmodels.AgentConfiguration, ouID, projectName, agentName string) error {
	if s.envMCPMappingRepo == nil {
		return fmt.Errorf("MCP configuration repository is not configured")
	}
	mappings, err := s.envMCPMappingRepo.ListByConfig(ctx, existingConfig.UUID)
	if err != nil {
		return fmt.Errorf("failed to list MCP environment mappings: %w", err)
	}

	envs, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		return fmt.Errorf("error while listing environments: %w", err)
	}
	envIDNameMap := make(map[string]string, len(envs))
	for _, env := range envs {
		envIDNameMap[env.ID] = env.Name
	}

	for _, mapping := range mappings {
		envName := envIDNameMap[mapping.EnvironmentUUID.String()]
		s.cleanupMCPMappingCredentials(ctx, existingConfig, &mapping, envName, ouID)
	}

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.agentConfigRepo.Delete(ctx, tx, existingConfig.UUID, ouID); err != nil {
			return err
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mcpMappingArtifacts(mappings)...)
	}); err != nil {
		return fmt.Errorf("failed to delete MCP configuration: %w", err)
	}

	return nil
}

func (s *agentConfigurationService) deleteMCPConfigForAgentDeletion(ctx context.Context, existingConfig *gwmodels.AgentConfiguration, ouID string) error {
	if s.envMCPMappingRepo == nil {
		return fmt.Errorf("MCP configuration repository is not configured")
	}
	mappings, err := s.envMCPMappingRepo.ListByConfig(ctx, existingConfig.UUID)
	if err != nil {
		return fmt.Errorf("failed to list MCP environment mappings: %w", err)
	}
	envs, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		s.logger.Warn("failed to list environments for MCP credential cleanup during agent deletion", "err", err)
	}
	envIDNameMap := make(map[string]string, len(envs))
	for _, env := range envs {
		envIDNameMap[env.ID] = env.Name
	}

	for _, mapping := range mappings {
		envName := envIDNameMap[mapping.EnvironmentUUID.String()]
		s.cleanupMCPMappingCredentials(ctx, existingConfig, &mapping, envName, ouID)
	}

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.agentConfigRepo.Delete(ctx, tx, existingConfig.UUID, ouID); err != nil {
			return err
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mcpMappingArtifacts(mappings)...)
	}); err != nil {
		return fmt.Errorf("failed to delete MCP configuration for agent deletion: %w", err)
	}

	s.logger.Info("MCP agent configuration deleted for agent deletion",
		"configUUID", existingConfig.UUID, "configName", existingConfig.Name, "ouID", ouID)
	return nil
}

func (s *agentConfigurationService) cleanupMCPConfig(ctx context.Context, configUUID uuid.UUID, ouID string) {
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var mappings []gwmodels.EnvAgentMCPMapping
		if s.envMCPMappingRepo != nil {
			var err error
			mappings, err = s.envMCPMappingRepo.ListByConfig(ctx, configUUID)
			if err != nil {
				return err
			}
		}
		if err := s.agentConfigRepo.Delete(ctx, tx, configUUID, ouID); err != nil {
			return err
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mcpMappingArtifacts(mappings)...)
	}); err != nil {
		s.logger.Warn("failed to clean up MCP configuration", "configUUID", configUUID, "error", err)
	}
}

// mcpProxyBindableFromProject reports whether an agent in the project with agentProjectUUID may bind
// the proxy as a tool. An org proxy must be published to the catalog; a project proxy must belong to
// the agent's own project, and any other project's proxy is reported as not found so its existence
// isn't leaked.
func mcpProxyBindableFromProject(proxy *gwmodels.MCPProxy, agentProjectUUID string) error {
	if proxy.ProjectUUID != nil {
		if *proxy.ProjectUUID != agentProjectUUID {
			return fmt.Errorf("MCP proxy %s not found: %w", proxyHandleOf(proxy), gwerr.ErrMCPProxyNotFound)
		}
		return nil
	}
	if proxy.Artifact == nil || !proxy.Artifact.InCatalog {
		return fmt.Errorf("%w: MCP proxy %s must be in catalog", httpx.ErrInvalidInput, proxyHandleOf(proxy))
	}
	return nil
}

// requireProxyServerExists refuses, as not found, a proxy whose MCP server was deleted: the proxy is being deleted
// with its server, and an agent's MCP connection to it would keep that delete from finishing.
func (s *agentConfigurationService) requireProxyServerExists(ctx context.Context, proxy *gwmodels.MCPProxy, ouID string) error {
	if proxy.MCPServerID == nil || s.ocClient == nil {
		return nil
	}
	if _, err := s.ocClient.GetMCPServerByID(ctx, ouID, *proxy.MCPServerID); err != nil {
		if errors.Is(err, modkit.ErrNotFound) {
			return fmt.Errorf("MCP proxy %q fronts an MCP server that was deleted: %w", proxyHandleOf(proxy), gwerr.ErrMCPProxyNotFound)
		}
		return fmt.Errorf("failed to read the MCP server of MCP proxy %q: %w", proxyHandleOf(proxy), err)
	}
	return nil
}

// requireProjectProxyInProject enforces only the project-proxy rule for createMCPConfig/updateMCPConfig: a
// project proxy must belong to the agent's project (else not found). An org proxy is not checked here, as
// before.
func (s *agentConfigurationService) requireProjectProxyInProject(
	ctx context.Context, proxy *gwmodels.MCPProxy, ouID, projectName string,
) error {
	if proxy.ProjectUUID == nil {
		return nil
	}
	return s.requireMCPProxyBindable(ctx, proxy, ouID, projectName)
}

// requireMCPProxyBindable applies mcpProxyBindableFromProject for an agent in projectName. The
// project's UUID is only looked up for a project proxy; an org proxy doesn't need it.
func (s *agentConfigurationService) requireMCPProxyBindable(
	ctx context.Context, proxy *gwmodels.MCPProxy, ouID, projectName string,
) error {
	agentProjectUUID := ""
	if proxy.ProjectUUID != nil {
		project, err := LookupProject(ctx, s.ocClient, ouID, projectName)
		if err != nil {
			return fmt.Errorf("failed to resolve project %s: %w", projectName, err)
		}
		agentProjectUUID = project.ID
	}
	return mcpProxyBindableFromProject(proxy, agentProjectUUID)
}
