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
	"sort"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
	"github.com/wso2/agent-manager/acp/pkg/logger"
)

// resolveGatewayForProvider is the gateway the agent's LLM proxy for this provider lands on in the environment
// (placementPolicy.providerGateway).
func (s *agentConfigurationService) resolveGatewayForProvider(
	ctx context.Context, providerUUIDStr, ouID string, envUUID uuid.UUID, policy placementPolicy,
) (*gwmodels.Gateway, error) {
	return policy.providerGateway(ctx, s.llmProxyDeploymentService, s.gatewayRepo, ouID, providerUUIDStr, envUUID)
}

func (s *agentConfigurationService) ProviderEnvironments(
	ctx context.Context, ouID, projectName, agentID, providerHandle string,
) ([]string, error) {
	agent, err := LookupAgent(ctx, s.ocClient, ouID, projectName, agentID)
	if err != nil {
		if errors.Is(err, gwerr.ErrAgentNotFound) {
			return nil, gwerr.ErrAgentNotFound
		}
		return nil, fmt.Errorf("failed to validate agent: %w", err)
	}
	policy := placementPolicyFor(agent)

	provider, err := s.llmProviderRepo.GetByHandle(ctx, providerHandle, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("provider %s not found: %w", providerHandle, gwerr.ErrLLMProviderNotFound)
		}
		return nil, fmt.Errorf("failed to get provider: %w", err)
	}
	placed, err := s.llmProxyDeploymentService.PlacedGateways(ctx, ouID, provider.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list deployed gateways for provider %s: %w", provider.UUID, err)
	}
	envs, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}

	names := []string{}
	for _, env := range envs {
		envUUID, err := uuid.Parse(env.ID)
		if err != nil {
			return nil, fmt.Errorf("invalid environment id %q: %w", env.Name, err)
		}
		// The anchor requireProvider accepts; reading the placed gateways once keeps this to one query per
		// environment instead of two.
		anchor, err := policy.providerAnchor(s.gatewayRepo, envUUID, placed)
		if err != nil {
			return nil, err
		}
		if anchor != nil {
			names = append(names, env.Name)
		}
	}
	return names, nil
}

// requireProviderPlacements checks, before anything is created or changed, every requested
// environment that would get a new or re-pointed LLM proxy. existing is the config's current mappings
// by environment name (nil on create); an environment keeping its provider is not re-checked.
func (s *agentConfigurationService) requireProviderPlacements(
	ctx context.Context, ouID string, requested map[string]gwmodels.EnvModelConfigRequest,
	envMap map[string]*modkit.Environment, existing map[string]*gwmodels.EnvAgentModelMapping,
	policy placementPolicy,
) error {
	envNames := make([]string, 0, len(requested))
	for envName := range requested {
		envNames = append(envNames, envName)
	}
	sort.Strings(envNames)
	for _, envName := range envNames {
		env, ok := envMap[envName]
		if !ok {
			continue
		}
		envUUID, err := uuid.Parse(env.ID)
		if err != nil {
			return fmt.Errorf("invalid environment id %q: %w", envName, err)
		}
		provider, err := s.llmProviderRepo.GetByHandle(ctx, requested[envName].ProviderName, ouID)
		if err != nil {
			return fmt.Errorf("failed to get provider: %w", err)
		}
		if err := s.requireRoutingPlacements(ctx, ouID, requested[envName], envName, envUUID, policy); err != nil {
			return err
		}
		if current := existing[envName]; current != nil && current.LLMProxy != nil &&
			current.LLMProxy.Configuration.Provider == provider.UUID.String() {
			continue
		}
		if err := policy.requireProvider(ctx, s.llmProxyDeploymentService, s.gatewayRepo,
			ouID, provider.UUID, envUUID); err != nil {
			// The returned message names the provider and environment; the ids are for operators.
			logger.GetLogger(ctx).Info("Refused LLM provider placement",
				"ouID", ouID, "providerUUID", provider.UUID, "environmentUUID", envUUID, "error", err)
			return fmt.Errorf("LLM provider %q in environment %s: %w", requested[envName].ProviderName, envName, err)
		}
	}
	return nil
}

// requireRoutingPlacements checks that every provider the environment's routing names, besides the primary, is
// placed where the environment's LLM proxies go, as the primary is.
func (s *agentConfigurationService) requireRoutingPlacements(
	ctx context.Context, ouID string, mapping gwmodels.EnvModelConfigRequest, envName string, envUUID uuid.UUID,
	policy placementPolicy,
) error {
	for _, handle := range routingProviderHandles(mapping.ProviderName, mapping.Routing) {
		p, err := s.llmProviderRepo.GetByHandle(ctx, handle, ouID)
		if err != nil {
			return fmt.Errorf("failed to get provider %s: %w", handle, err)
		}
		if err := policy.requireProvider(ctx, s.llmProxyDeploymentService, s.gatewayRepo, ouID, p.UUID, envUUID); err != nil {
			return fmt.Errorf("LLM provider %q in environment %s: %w", handle, envName, err)
		}
	}
	return nil
}

// llmProxyGateway is the gateway the agent's LLM proxy is placed on in the environment, whatever the placement's
// status (placementPolicy.ownGateway).
func (s *agentConfigurationService) llmProxyGateway(
	ctx context.Context, policy placementPolicy, proxyHandle, ouID string, envUUID uuid.UUID,
) (*gwmodels.Gateway, error) {
	placed, err := s.placedGatewaysOfProxy(ctx, proxyHandle, ouID)
	if err != nil {
		return nil, err
	}
	return policy.ownGateway(s.gatewayRepo, ouID, envUUID, placed)
}

// placedGatewaysOfProxy is the gateways the LLM proxy is placed on; none when the proxy is gone.
func (s *agentConfigurationService) placedGatewaysOfProxy(ctx context.Context, proxyHandle, ouID string) ([]string, error) {
	placed, err := s.llmProxyDeploymentService.PlacedGatewaysOfProxy(ctx, proxyHandle, ouID)
	if err != nil && !errors.Is(err, gwerr.ErrLLMProxyNotFound) {
		return nil, fmt.Errorf("failed to list the gateways proxy %s is placed on: %w", proxyHandle, err)
	}
	return placed, nil
}

// errMCPEnvNotDeployable reports that an MCP proxy cannot back an agent binding in an
// environment. Not a failure: the connection is still recorded and its env vars are still
// injected, they just resolve to nothing until the proxy gains an endpoint there.
var errMCPEnvNotDeployable = errors.New("MCP proxy has no deployable endpoint in this environment")

// resolveDeployableMCPGateway returns the gateway that can back an agent binding to proxy in
// envUUID. It is the single definition of deployability: the proxy needs an endpoint bound to
// the environment, a shared gateway artifact owned by that binding, and a gateway mapped to
// the environment. Any of those missing yields errMCPEnvNotDeployable; every other error is
// unexpected and worth surfacing.
func (s *agentConfigurationService) resolveDeployableMCPGateway(
	ctx context.Context, proxy *gwmodels.MCPProxy, ouID string, envUUID uuid.UUID,
) (*gwmodels.Gateway, error) {
	if endpoint, _ := resolveMCPEndpointForEnv(proxy, envUUID.String()); endpoint == nil {
		return nil, errMCPEnvNotDeployable
	}
	sharedArtifactUUID := mcpProxyEnvArtifactUUID(proxy, envUUID.String())
	if sharedArtifactUUID == uuid.Nil {
		s.logger.Warn("Treating MCP environment as non-deployable; missing shared artifact",
			"ouID", ouID, "correlationID", logger.GetCorrelationId(ctx),
			"environmentUUID", envUUID, "mcpProxyUUID", proxy.UUID)
		return nil, errMCPEnvNotDeployable
	}
	gateway, err := s.placedGatewayForMCPArtifact(ctx, sharedArtifactUUID, ouID, envUUID)
	if err != nil {
		if errors.Is(err, errNoGatewayForEnvironment) {
			return nil, errMCPEnvNotDeployable
		}
		return nil, err
	}
	return gateway, nil
}

// mcpEnvGateway is one environment's resolution of the gateway an MCP proxy binding would use.
type mcpEnvGateway struct {
	gateway *gwmodels.Gateway
	err     error
}

// resolveMCPEnvGateways resolves every requested environment's gateway exactly once and refuses, before
// the caller changes anything, a binding the agent cannot use. A platform-hosted agent is refused any
// self-hosted gateway; an external agent is refused one only where the proxy uses Agent Identity, which
// self-hosted gateways cannot validate. A resolution that fails is kept in the result for the caller's
// per-environment handling (deferred, strict or not deployable).
func (s *agentConfigurationService) resolveMCPEnvGateways(
	ctx context.Context, ouID string, proxiesByEnv map[string]*gwmodels.MCPProxy, envMap map[string]*modkit.Environment,
	policy placementPolicy,
) (map[string]mcpEnvGateway, error) {
	resolved := make(map[string]mcpEnvGateway, len(proxiesByEnv))
	for envName, proxy := range proxiesByEnv {
		envUUID, err := uuid.Parse(envMap[envName].ID)
		if err != nil {
			return nil, fmt.Errorf("invalid environment id %q: %w", envName, err)
		}
		gateway, err := s.resolveDeployableMCPGateway(ctx, proxy, ouID, envUUID)
		if err == nil {
			refused := policy.refusedBy(gateway, mcpProxySecurityForEnv(proxy, envUUID.String()))
			switch {
			case refused.has(ruleManagedConsumer):
				return nil, errMCPProxyOnSelfHostedGateway(proxy, envName)
			case refused.has(ruleAgentIdentity):
				if s.mcpIssuerRepo != nil {
					ok, trustErr := configuredIssuersTrustedOn(ctx, s.mcpIssuerRepo, s.ocClient, ouID, proxy.UUID, gateway)
					if trustErr != nil {
						return nil, trustErr
					}
					if ok {
						resolved[envName] = mcpEnvGateway{gateway: gateway, err: nil}
						continue
					}
				}
				return nil, fmt.Errorf("%w: MCP proxy %s is on self-hosted gateway %s in environment %s; use API key security",
					errMCPIdentityOnSelfHostedGateway, mcpProxyHandle(proxy), gateway.Name, envName)
			}
		}
		resolved[envName] = mcpEnvGateway{gateway: gateway, err: err}
	}
	return resolved, nil
}

// errMCPProxyOnSelfHostedGateway refuses a platform-hosted agent's binding to an MCP proxy whose
// gateway in the environment is self-hosted (see placementPolicy).
func errMCPProxyOnSelfHostedGateway(proxy *gwmodels.MCPProxy, envName string) error {
	return fmt.Errorf("%w: MCP proxy %s is on a self-hosted gateway in environment %s; platform-hosted agents can only use MCP proxies on managed gateways; use a separate MCP proxy for self-hosted gateways",
		httpx.ErrInvalidInput, mcpProxyHandle(proxy), envName)
}

// errMCPGatewayNotManaged reports that an MCP proxy resolves to a self-hosted gateway in an environment
// where the agent may not use it: the agent may only use managed gateways, or the proxy uses Agent
// Identity there, which a self-hosted gateway cannot validate. The proxy-side and binding checks keep
// this from happening; if it does anyway, the agent gets no URL there rather than one that points its
// traffic at a gateway it cannot use.
var errMCPGatewayNotManaged = errors.New("MCP proxy is on a self-hosted gateway in this environment")

// mcpArtifactGateway is the gateway the agent reaches the MCP proxy's shared per-environment artifact
// through, or errMCPGatewayNotManaged (logged) when the policy refuses that gateway for the proxy's
// security in the environment.
func (s *agentConfigurationService) mcpArtifactGateway(
	ctx context.Context, policy placementPolicy, proxy *gwmodels.MCPProxy, artifactUUID uuid.UUID, ouID string, envUUID uuid.UUID,
) (*gwmodels.Gateway, error) {
	gateway, err := s.placedGatewayForMCPArtifact(ctx, artifactUUID, ouID, envUUID)
	if err != nil {
		return nil, err
	}
	refused := policy.refusedBy(gateway, mcpProxySecurityForEnv(proxy, envUUID.String()))
	switch {
	case refused.has(ruleManagedConsumer):
		s.logger.Warn("Leaving the agent's MCP URL empty; the proxy is on a self-hosted gateway in this environment",
			"ouID", ouID, "environmentUUID", envUUID, "artifactUUID", artifactUUID, "gatewayUUID", gateway.UUID)
		return nil, errMCPGatewayNotManaged
	case refused.has(ruleAgentIdentity):
		if s.mcpIssuerRepo != nil {
			ok, trustErr := configuredIssuersTrustedOn(ctx, s.mcpIssuerRepo, s.ocClient, ouID, proxy.UUID, gateway)
			if trustErr != nil {
				return nil, trustErr
			}
			if ok {
				return gateway, nil
			}
		}
		s.logger.Warn("Leaving the agent's MCP URL empty; the proxy uses Agent Identity on a self-hosted gateway in this environment",
			"ouID", ouID, "environmentUUID", envUUID, "artifactUUID", artifactUUID, "gatewayUUID", gateway.UUID)
		return nil, errMCPGatewayNotManaged
	}
	return gateway, nil
}

// placedGatewayForMCPArtifact returns the gateway the MCP proxy's shared per-environment
// artifact is placed on, whatever the placement's status and hosting.
func (s *agentConfigurationService) placedGatewayForMCPArtifact(
	ctx context.Context, artifactUUID uuid.UUID, ouID string, envUUID uuid.UUID,
) (*gwmodels.Gateway, error) {
	var deployed []string
	if s.mcpProxyService != nil && s.mcpProxyService.deploymentRepo != nil {
		ids, err := s.mcpProxyService.deploymentRepo.PlacedGateways(ctx, ouID, artifactUUID)
		if err != nil {
			return nil, fmt.Errorf("failed to list deployed gateways for MCP artifact %s: %w", artifactUUID, err)
		}
		deployed = ids
	}
	return resolveEgressGatewayForArtifact(s.gatewayRepo, ouID, envUUID, deployed, nil)
}
