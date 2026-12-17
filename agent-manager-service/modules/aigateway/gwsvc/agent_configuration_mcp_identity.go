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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// agentMCPIdentity is what the connect check learned about the agent, kept so its issuer part can run again from the
// database alone under the proxy lock. checked is false when there is nothing to check.
type agentMCPIdentity struct {
	checked bool
	issuer  string // the agent's trusted issuer; empty for the platform identity
}

// requireProxiesAcceptAgentIdentity refuses to connect an agent whose identity comes from a trusted identity provider
// to an MCP proxy that would not accept its tokens: one whose owner has not configured the agent's issuer (D14), or
// whose endpoint in the environment is not secured by OAuth (D15). The messages name neither the issuer nor claims.
// An agent without such an identity uses the platform's Thunder tokens, which the gateway cannot accept beside
// external issuers on one proxy, so it is refused (409) a proxy that has external issuers configured.
func (s *agentConfigurationService) requireProxiesAcceptAgentIdentity(
	ctx context.Context, ouID, projectName, agentName string, proxiesByEnv map[string]*gwmodels.MCPProxy,
) (agentMCPIdentity, error) {
	if s.mcpIssuerRepo == nil {
		return agentMCPIdentity{}, nil
	}
	agent, err := LookupAgent(ctx, s.ocClient, ouID, projectName, agentName)
	if err != nil {
		return agentMCPIdentity{}, fmt.Errorf("failed to validate agent: %w", err)
	}
	if agent.Identity == nil || agent.Identity.Source != agentIdentityTrustedID {
		return agentMCPIdentity{checked: true}, s.refuseThunderAgentOnExternalIssuers(ctx, ouID, proxiesByEnv)
	}
	identity := agentMCPIdentity{checked: true, issuer: agent.Identity.Issuer}
	envs, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		return identity, fmt.Errorf("failed to list environments: %w", err)
	}
	envIDByName := make(map[string]string, len(envs))
	for _, env := range envs {
		envIDByName[env.Name] = env.ID
	}
	checked := make(map[string]struct{}, len(proxiesByEnv))
	for envName, proxy := range proxiesByEnv {
		name := mcpProxyHandle(proxy)
		if endpoint, _ := resolveMCPEndpointForEnv(proxy, envIDByName[envName]); endpoint != nil && !mcpIdentityEnabled(endpoint.Configuration.Security) {
			return identity, fmt.Errorf("%w: %s does not use OAuth (identity) security on its endpoint, so it cannot accept this agent's identity", httpx.ErrInvalidInput, name)
		}
		if _, done := checked[proxy.UUID.String()]; done {
			continue
		}
		checked[proxy.UUID.String()] = struct{}{}
		if err := s.requireProxyAcceptsIssuer(ctx, ouID, proxy, identity.issuer); err != nil {
			return identity, err
		}
	}
	return identity, nil
}

func (s *agentConfigurationService) requireProxyAcceptsIssuer(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, issuer string) error {
	ok, err := s.mcpIssuerRepo.IssuerConfigured(ctx, ouID, proxy.UUID, issuer)
	if err != nil {
		return fmt.Errorf("failed to check the MCP proxy's accepted issuers: %w", err)
	}
	if !ok {
		return fmt.Errorf("%w: %s does not accept tokens from this agent's identity provider; ask its owner to add it", httpx.ErrInvalidInput, mcpProxyHandle(proxy))
	}
	return nil
}

// refuseThunderAgentOnExternalIssuers refuses a proxy that accepts external issuers: the renderer cannot mix them with
// Thunder tokens, and would withdraw the proxy for every agent.
func (s *agentConfigurationService) refuseThunderAgentOnExternalIssuers(ctx context.Context, ouID string, proxiesByEnv map[string]*gwmodels.MCPProxy) error {
	checked := make(map[string]struct{}, len(proxiesByEnv))
	for _, proxy := range proxiesByEnv {
		if _, done := checked[proxy.UUID.String()]; done {
			continue
		}
		checked[proxy.UUID.String()] = struct{}{}
		if err := s.requireProxyWithoutIssuers(ctx, ouID, proxy); err != nil {
			return err
		}
	}
	return nil
}

func (s *agentConfigurationService) requireProxyWithoutIssuers(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy) error {
	issuers, err := s.mcpIssuerRepo.ListByProxy(ctx, ouID, proxy.UUID)
	if err != nil {
		return fmt.Errorf("failed to check the MCP proxy's accepted issuers: %w", err)
	}
	external := len(issuers) > 0
	if !external {
		// A proxy whose last issuer was removed stays external and does not render for platform identity tokens.
		if external, err = s.mcpIssuerRepo.UsesExternalIssuers(ctx, ouID, proxy.UUID); err != nil {
			return fmt.Errorf("failed to check the MCP proxy's accepted issuers: %w", err)
		}
	}
	if external {
		return fmt.Errorf("%w: %s accepts tokens only from external identity providers, so an agent that uses the platform identity cannot connect to it",
			httpx.ErrConflict, mcpProxyHandle(proxy))
	}
	return nil
}

// connectConfigToProxy records the configuration's proxy reference, the row that makes the agent one of the proxy's
// connected agents, in one transaction with the issuer part of the connect check, under the proxy lock issuer writes
// take. An issuer write either commits first, and this check sees it, or sees this agent under its own lock and is
// refused, so the agent is never bound to a proxy that no longer accepts its tokens. Only database reads run here.
func (s *agentConfigurationService) connectConfigToProxy(
	ctx context.Context, ouID string, config *gwmodels.AgentConfiguration, proxiesByEnv map[string]*gwmodels.MCPProxy, identity agentMCPIdentity,
) error {
	proxyUUID := soleMCPProxyUUID(proxiesByEnv)
	if !identity.checked || proxyUUID == nil || samePtrUUID(configMCPProxyRef(config), proxyUUID) {
		return s.setConfigMCPProxy(ctx, config, proxyUUID)
	}
	var proxy *gwmodels.MCPProxy
	for _, p := range proxiesByEnv {
		if p != nil && p.UUID == *proxyUUID {
			proxy = p
		}
	}
	err := s.mcpIssuerRepo.WithProxyLock(ctx, ouID, *proxyUUID, func(ctx context.Context) error {
		if identity.issuer == "" {
			if err := s.requireProxyWithoutIssuers(ctx, ouID, proxy); err != nil {
				return err
			}
		} else if err := s.requireProxyAcceptsIssuer(ctx, ouID, proxy, identity.issuer); err != nil {
			return err
		}
		return s.agentConfigRepo.SetMCPProxyRef(ctx, gwtx.From(ctx), config.UUID, *proxyUUID)
	})
	if err != nil {
		if errors.Is(err, httpx.ErrInvalidInput) || errors.Is(err, httpx.ErrConflict) {
			return err
		}
		return fmt.Errorf("failed to record MCP proxy reference for configuration %s: %w", config.UUID, err)
	}
	config.MCPProxyRef = &gwmodels.AgentMCPConfigProxy{ConfigUUID: config.UUID, TypeID: gwmodels.AgentConfigTypeIDMCP, MCPProxyUUID: *proxyUUID}
	return nil
}
