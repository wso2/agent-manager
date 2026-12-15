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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// requireProxiesAcceptAgentIdentity refuses to connect an agent whose identity comes from a trusted identity provider
// to an MCP proxy that would not accept its tokens: one whose owner has not configured the agent's issuer (D14), or
// whose endpoint in the environment is not secured by OAuth (D15). The messages name neither the issuer nor claims.
// An agent without such an identity uses the platform's Thunder tokens, which the gateway cannot accept beside
// external issuers on one proxy, so it is refused (409) a proxy that has external issuers configured.
func (s *agentConfigurationService) requireProxiesAcceptAgentIdentity(
	ctx context.Context, ouID, projectName, agentName string, proxiesByEnv map[string]*gwmodels.MCPProxy,
) error {
	if s.mcpIssuerRepo == nil {
		return nil
	}
	agent, err := LookupAgent(ctx, s.ocClient, ouID, projectName, agentName)
	if err != nil {
		return fmt.Errorf("failed to validate agent: %w", err)
	}
	if agent.Identity == nil || agent.Identity.Source != agentIdentityTrustedID {
		return s.refuseThunderAgentOnExternalIssuers(ctx, ouID, proxiesByEnv)
	}
	envs, err := ListEnvironments(ctx, s.ocClient, ouID)
	if err != nil {
		return fmt.Errorf("failed to list environments: %w", err)
	}
	envIDByName := make(map[string]string, len(envs))
	for _, env := range envs {
		envIDByName[env.Name] = env.ID
	}
	checked := make(map[string]struct{}, len(proxiesByEnv))
	for envName, proxy := range proxiesByEnv {
		name := mcpProxyHandle(proxy)
		if endpoint, _ := resolveMCPEndpointForEnv(proxy, envIDByName[envName]); endpoint != nil && !mcpIdentityEnabled(endpoint.Configuration.Security) {
			return fmt.Errorf("%w: %s does not use OAuth (identity) security on its endpoint, so it cannot accept this agent's identity", httpx.ErrInvalidInput, name)
		}
		if _, done := checked[proxy.UUID.String()]; done {
			continue
		}
		checked[proxy.UUID.String()] = struct{}{}
		ok, err := s.mcpIssuerRepo.IssuerConfigured(ctx, ouID, proxy.UUID, agent.Identity.Issuer)
		if err != nil {
			return fmt.Errorf("failed to check the MCP proxy's accepted issuers: %w", err)
		}
		if !ok {
			return fmt.Errorf("%w: %s does not accept tokens from this agent's identity provider; ask its owner to add it", httpx.ErrInvalidInput, name)
		}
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
		issuers, err := s.mcpIssuerRepo.ListByProxy(ctx, ouID, proxy.UUID)
		if err != nil {
			return fmt.Errorf("failed to check the MCP proxy's accepted issuers: %w", err)
		}
		if len(issuers) > 0 {
			return fmt.Errorf("%w: %s accepts tokens only from external identity providers, so an agent that uses the platform identity cannot connect to it",
				httpx.ErrConflict, mcpProxyHandle(proxy))
		}
	}
	return nil
}
