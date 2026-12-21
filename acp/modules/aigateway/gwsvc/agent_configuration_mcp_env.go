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

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
)

// buildMCPMappingEnvironmentVariables produces the URL and API key env var templates for an MCP mapping.
func (s *agentConfigurationService) buildMCPMappingEnvironmentVariables(mappingName string, overrides []gwmodels.EnvironmentVariableConfig) ([]EnvConfigTemplate, error) {
	prefix := strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '_'
	}, mappingName)
	prefix = strings.ToUpper(prefix)
	if len(prefix) > 0 && prefix[0] >= '0' && prefix[0] <= '9' {
		prefix = "_" + prefix
	}

	type keyMeta struct {
		isSecret bool
		autoName string
	}
	knownKeys := map[string]keyMeta{
		"url":    {isSecret: false, autoName: fmt.Sprintf("%s_URL", prefix)},
		"apikey": {isSecret: true, autoName: fmt.Sprintf("%s_API_KEY", prefix)},
	}
	overrideMap := make(map[string]string)
	seen := make(map[string]bool)
	for _, ov := range overrides {
		if _, known := knownKeys[ov.Key]; !known {
			return nil, fmt.Errorf("unknown environment variable key %q for mapping %q: must be one of url, apikey", ov.Key, mappingName)
		}
		if seen[ov.Key] {
			return nil, fmt.Errorf("duplicate environment variable key %q", ov.Key)
		}
		seen[ov.Key] = true
		overrideMap[ov.Key] = ov.Name
	}

	keyOrder := []string{"url", "apikey"}
	envConfigTemplates := make([]EnvConfigTemplate, 0, len(keyOrder))
	usedNames := make(map[string]string)
	for _, key := range keyOrder {
		meta := knownKeys[key]
		name := meta.autoName
		if customName, ok := overrideMap[key]; ok {
			name = customName
		}
		if err := gwutil.ValidateEnvironmentVariableName(name); err != nil {
			return nil, fmt.Errorf("invalid environment variable name %q for key %q: %w", name, key, err)
		}
		if conflictKey, exists := usedNames[name]; exists {
			return nil, fmt.Errorf("duplicate environment variable name %q for keys %q and %q", name, conflictKey, key)
		}
		usedNames[name] = key
		envConfigTemplates = append(envConfigTemplates, EnvConfigTemplate{
			Key:      key,
			Name:     name,
			IsSecret: meta.isSecret,
		})
	}
	return envConfigTemplates, nil
}

func buildAgentMCPConfigProxy(
	config *gwmodels.AgentConfiguration,
	mapping *gwmodels.EnvAgentMCPMapping,
	source *gwmodels.MCPProxy,
	envName string,
	ouID string,
	handle string,
) *gwmodels.MCPProxy {
	// The agent configuration no longer deploys its own artifact: it reuses the single
	// gateway artifact the proxy deployed for this environment. That artifact lives at the
	// proxy's base context, so the injected proxy URL derived from this value is the shared
	// per-environment URL (identical for every agent that references the proxy).
	// A project proxy is served at /<project><context>, so the URL injected into the agent must
	// carry the project prefix; an org proxy's context is used as is.
	context := mcpGatewayContext(source, "")
	name := handle
	version := source.Version
	if source.Artifact != nil && source.Artifact.Version != "" {
		version = source.Artifact.Version
	}
	if version == "" {
		version = source.Configuration.Version
	}

	// The source proxy groups one or more endpoints; each endpoint is bound to at most
	// one environment (uq_proxy_env_single). Flatten the gateway settings of the endpoint
	// bound to this mapping's environment into the flat, single-environment config.
	endpoint, _ := resolveMCPEndpointForEnv(source, mapping.EnvironmentUUID.String())
	var resilience *gwmodels.Resilience
	var policies []gwmodels.MCPPolicy
	var security *gwmodels.SecurityConfig
	if endpoint != nil {
		cfg := endpoint.Configuration
		resilience = cfg.Resilience
		policies = cfg.Policies
		security = cfg.Security
	}

	return &gwmodels.MCPProxy{
		UUID:        mapping.ArtifactUUID,
		Description: config.Description,
		Status:      source.Status,
		Configuration: gwmodels.MCPProxyConfig{
			Name:       name,
			Version:    version,
			Context:    &context,
			Vhost:      source.Configuration.Vhost,
			Resilience: resilience,
			Policies:   policies,
			Security:   security,
		},
		OrganizationName: ouID,
		ID:               handle,
		Name:             name,
		Handle:           handle,
		Version:          version,
	}
}

// resolveMCPEndpointForEnv finds the endpoint bound to the given environment on a
// preloaded source proxy, returning that endpoint and its environment-binding join row.
// The uq_proxy_env_single constraint guarantees at most one endpoint per environment, so
// the first match is the only match. Returns (nil, nil) when the proxy has no endpoint
// bound to that environment (or the proxy / its Endpoints graph was not preloaded).
func resolveMCPEndpointForEnv(proxy *gwmodels.MCPProxy, envID string) (*gwmodels.MCPProxyEndpoint, *gwmodels.MCPProxyEndpointEnvironment) {
	if proxy == nil {
		return nil, nil
	}
	envID = strings.TrimSpace(envID)
	if envID == "" {
		return nil, nil
	}
	for i := range proxy.Endpoints {
		endpoint := &proxy.Endpoints[i]
		for j := range endpoint.Environments {
			ee := &endpoint.Environments[j]
			if ee.EnvironmentUUID.String() == envID {
				return endpoint, ee
			}
		}
	}
	return nil, nil
}

func buildMCPProxyMapping(sourceProxyUUID uuid.UUID, deployedProxy *gwmodels.MCPProxy) *gwmodels.MCPProxyMapping {
	return &gwmodels.MCPProxyMapping{
		UUID:               deployedProxy.UUID,
		SourceMCPProxyUUID: sourceProxyUUID,
		Description:        deployedProxy.Description,
		Status:             gwmodels.StatusCreated,
		Configuration:      deployedProxy.Configuration,
	}
}

// ensureMCPEnvVarRows creates the per-environment MCP env var name rows (with empty secret
// references) for a config/environment. The repository skips rows that already exist on
// the config/environment/name/key unique constraint, so concurrent callers race safely.
func (s *agentConfigurationService) ensureMCPEnvVarRows(ctx context.Context, configUUID, envUUID uuid.UUID, envTemplates []EnvConfigTemplate) error {
	variables := make([]gwmodels.AgentEnvConfigVariable, 0, len(envTemplates))
	for _, envTemplate := range envTemplates {
		variables = append(variables, gwmodels.AgentEnvConfigVariable{
			ConfigUUID:      configUUID,
			EnvironmentUUID: envUUID,
			VariableName:    envTemplate.Name,
			VariableKey:     envTemplate.Key,
		})
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		return s.envVariableRepo.CreateBatch(ctx, tx, variables)
	})
}

// CleanupEnvironmentMCPArtifacts removes all MCP-proxy data tied to a deleted environment.
// (a) Every agent-scoped MCP mapping deployed into the env is fully torn down (gateway
// artifact deletion broadcast, credential/secret cleanup, and DB rows). (b) The env's block
// is stripped from every org-level MCP proxy blueprint. Best-effort: per-item transactions,
// errors aggregated and returned but never fatal to the caller.
func (s *agentConfigurationService) CleanupEnvironmentMCPArtifacts(ctx context.Context, ouID string, envUUID uuid.UUID, envName string) error {
	if s.envMCPMappingRepo == nil {
		return nil
	}

	var errs []error

	// (a) Agent-scoped mappings deployed into this environment.
	mappings, err := s.envMCPMappingRepo.ListByEnvironment(ctx, envUUID)
	if err != nil {
		errs = append(errs, fmt.Errorf("list MCP mappings for environment %s: %w", envUUID, err))
	}
	for i := range mappings {
		mapping := &mappings[i]
		config, err := s.agentConfigRepo.GetByUUID(ctx, mapping.ConfigUUID, ouID)
		if err != nil {
			errs = append(errs, fmt.Errorf("mapping %s: load config %s: %w", mapping.ArtifactUUID, mapping.ConfigUUID, err))
			continue
		}
		if config == nil {
			errs = append(errs, fmt.Errorf("mapping %s: config %s not found", mapping.ArtifactUUID, mapping.ConfigUUID))
			continue
		}

		policy := platformAgentPolicy
		if agentComp, agentErr := LookupAgent(ctx, s.ocClient, ouID, config.ProjectName, config.AgentID); agentErr != nil {
			s.logger.Warn("failed to determine agent type during MCP env cleanup, assuming internal", "configUUID", config.UUID, "err", agentErr)
		} else {
			policy = placementPolicyFor(agentComp)
		}

		existingVarNames, err := s.loadExistingVarNames(ctx, config.UUID)
		if err != nil {
			errs = append(errs, fmt.Errorf("mapping %s: load env var names: %w", mapping.ArtifactUUID, err))
			continue
		}
		envTemplates, err := s.buildMCPMappingEnvironmentVariables(config.Name, varNamesToOverrides(existingVarNames))
		if err != nil {
			errs = append(errs, fmt.Errorf("mapping %s: build env vars: %w", mapping.ArtifactUUID, err))
			continue
		}

		// isLastEnv: only strip the shared Component-CR env vars when this env was the
		// config's last remaining MCP mapping.
		isLastEnv := true
		if siblings, listErr := s.envMCPMappingRepo.ListByConfig(ctx, config.UUID); listErr != nil {
			s.logger.Warn("failed to list sibling MCP mappings during env cleanup; treating as last env", "configUUID", config.UUID, "err", listErr)
		} else {
			for j := range siblings {
				if siblings[j].EnvironmentUUID != envUUID {
					isLastEnv = false
					break
				}
			}
		}

		if err := s.removeMCPMappingEnvironment(ctx, config, mapping, envName, ouID, config.ProjectName, config.AgentID, envTemplates, policy, isLastEnv); err != nil {
			errs = append(errs, fmt.Errorf("mapping %s: teardown: %w", mapping.ArtifactUUID, err))
		}
	}

	// (b) Org-level MCP proxies — remove the vanished environment's endpoint bindings.
	if s.mcpProxyRepo != nil && s.mcpProxyService != nil {
		const pageSize = 100
		for offset := 0; ; offset += pageSize {
			proxies, _, listErr := s.mcpProxyRepo.List(ctx, ouID, gwrepo.MCPProxyListFilter{AllProjects: true, Limit: pageSize, Offset: offset})
			if listErr != nil {
				errs = append(errs, fmt.Errorf("list MCP proxies (offset %d): %w", offset, listErr))
				break
			}
			for _, proxy := range proxies {
				if proxy == nil {
					continue
				}
				if err := s.mcpProxyService.RemoveEnvironmentFromEndpoints(ctx, proxy, envUUID, ouID); err != nil {
					errs = append(errs, fmt.Errorf("remove env %s from proxy %s: %w", envUUID, proxy.UUID, err))
				}
			}
			if len(proxies) < pageSize {
				break
			}
		}
	}

	return errors.Join(errs...)
}

// mcpEnvTemplatesForConfig rebuilds the config's MCP env var templates from the variable
// names currently persisted for it, so the names the agent already runs with (including user
// overrides) survive instead of being re-derived from the config name.
func (s *agentConfigurationService) mcpEnvTemplatesForConfig(
	ctx context.Context, config *gwmodels.AgentConfiguration,
) ([]EnvConfigTemplate, error) {
	vars, err := s.envVariableRepo.ListByConfig(ctx, config.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to load existing variable names: %w", err)
	}
	return s.mcpEnvTemplatesFromVars(config, vars)
}

// mcpEnvTemplatesFromVars is mcpEnvTemplatesForConfig for callers that already hold the
// config's variable rows.
func (s *agentConfigurationService) mcpEnvTemplatesFromVars(
	config *gwmodels.AgentConfiguration, vars []gwmodels.AgentEnvConfigVariable,
) ([]EnvConfigTemplate, error) {
	envTemplates, err := s.buildMCPMappingEnvironmentVariables(config.Name, varNamesToOverrides(s.variableNameMap(config.UUID, vars)))
	if err != nil {
		return nil, errors.Join(httpx.ErrInvalidInput, err)
	}
	return envTemplates, nil
}

// ensureMCPMappingCredentials mints the agent's key for the environment's shared MCP artifact when it has
// none, binds it to the agent's AI application, and revokes any other key the agent holds there.
func (s *agentConfigurationService) ensureMCPMappingCredentials(ctx context.Context, config *gwmodels.AgentConfiguration, mapping *gwmodels.EnvAgentMCPMapping, envName, ouID string) error {
	keyName := mcpMappingAPIKeyName(config, envName)
	// storageUUID scopes the key to this agent (persistence + listing); apiID is the shared
	// per-environment proxy artifact the gateway validates the key against.
	storageUUID := mapping.ArtifactUUID
	apiID := s.resolveMCPMappingAPIID(ctx, mapping, ouID)
	if apiID == uuid.Nil {
		return fmt.Errorf("MCP proxy shared artifact not found for environment %s", envName)
	}
	keyExists, err := s.mcpMappingAPIKeyExists(storageUUID, keyName)
	if err != nil {
		return fmt.Errorf("failed to inspect MCP API key for environment %s: %w", envName, err)
	}
	if !keyExists {
		proxyAPIKey, err := s.createMCPMappingAPIKey(ctx, ouID, apiID, storageUUID, keyName)
		if err != nil {
			return fmt.Errorf("failed to generate MCP API key for environment %s: %w", envName, err)
		}
		agentAppHandle := agentAppIdentifier(config.ProjectName, config.AgentID, envName)
		if _, _, err = s.aiApplicationService.EnsureAndBind(
			ctx, ouID, config.ProjectName, config.AgentID, envName,
			agentAppHandle,
			fmt.Sprintf("%s Application", config.AgentID),
			proxyAPIKey.KeyID,
		); err != nil {
			if revokeErr := s.revokeMCPMappingAPIKey(ctx, ouID, apiID, storageUUID, proxyAPIKey.KeyID); revokeErr != nil {
				s.logger.Warn("failed to revoke MCP API key after AI application failure", "environment", envName, "err", revokeErr)
			}
			return fmt.Errorf("failed to ensure AI application for MCP environment %s: %w", envName, err)
		}
	}
	if err := s.revokeStaleMCPMappingAPIKeys(ctx, ouID, apiID, storageUUID, keyName); err != nil {
		return fmt.Errorf("failed to revoke stale MCP API keys for environment %s: %w", envName, err)
	}
	return nil
}

func (s *agentConfigurationService) reconcileMCPMappingCredentials(ctx context.Context, config *gwmodels.AgentConfiguration, mapping *gwmodels.EnvAgentMCPMapping, sourceProxy *gwmodels.MCPProxy, envName, ouID string, envTemplates []EnvConfigTemplate, policy placementPolicy, firstEnvName string) error {
	if mcpProxyAPIKeySecurityEnabled(sourceProxy, mapping.EnvironmentUUID.String()) {
		return s.ensureMCPMappingCredentials(ctx, config, mapping, envName, ouID)
	}

	s.cleanupMCPMappingCredentials(ctx, config, mapping, envName, ouID)
	return nil
}

// cleanupNewMCPMapping tears a partially created binding back down. deleteEnvVars must be
// false when the environment's env var rows predate this attempt — a backfill binds an
// environment that was already promoted, and dropping its variable rows would strip the
// agent's MCP variable names entirely, leaving it worse off than the failed binding.
func (s *agentConfigurationService) cleanupNewMCPMapping(ctx context.Context, config *gwmodels.AgentConfiguration, mapping *gwmodels.EnvAgentMCPMapping, envName, ouID string, deleteEnvVars bool) {
	s.cleanupMCPMappingCredentials(ctx, config, mapping, envName, ouID)
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if deleteEnvVars {
			if err := s.envVariableRepo.DeleteByConfigAndEnv(ctx, tx, config.UUID, mapping.EnvironmentUUID); err != nil {
				return err
			}
		}
		if mapping.ConfigUUID != uuid.Nil {
			if err := s.envMCPMappingRepo.Delete(ctx, tx, mapping.ConfigUUID, mapping.EnvironmentUUID); err != nil {
				return err
			}
		}
		return s.deleteMCPMappingArtifacts(ctx, tx, ouID, mapping.ArtifactUUID)
	}); err != nil {
		s.logger.Warn("failed to clean up new MCP mapping after partial failure", "environment", envName, "artifactUUID", mapping.ArtifactUUID, "err", err)
	}
}
