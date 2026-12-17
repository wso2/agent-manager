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
	"strings"

	"github.com/google/uuid"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

// UseIdentityDirectory allows the renderer to check actual provisioned Thunder bindings through the core capability.
func (s *MCPProxyService) UseIdentityDirectory(d identityv1.Directory) {
	if s != nil && s.kind != nil {
		s.kind.directory = d
	}
}

func (k *MCPProxyKind) renderIssuers(ctx context.Context, ref gwmodels.ArtifactRef, a *mcpArtifact, target uuid.UUID) ([]mcpRenderIssuer, error) {
	gateways, deployments := k.gatewayRepo, k.deploymentRepo
	deployments, gateways = placementReposIn(ctx, deployments, gateways)
	gateways = gateways.WithContext(ctx)
	var gateway *gwmodels.Gateway
	var err error
	if target != uuid.Nil {
		gateway, err = gateways.GetByUUID(target.String())
	} else {
		var anchors []string
		anchors, err = deployments.PlacedGateways(ctx, ref.OUID, ref.ArtifactUUID)
		if err == nil {
			gateway, err = resolveEgressGatewayForArtifact(gateways, ref.OUID, a.environment, anchors, nil)
		}
		// As for other proxies, a binding in an environment with no gateway yet is saved and placed later.
		if errors.Is(err, errNoGatewayForEnvironment) {
			return nil, reconcile.InputNotReady("no gateway is mapped to the MCP proxy's environment yet")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("resolve MCP authorization gateway: %w", err)
	}
	if gateway.OUID != ref.OUID {
		return nil, fmt.Errorf("MCP authorization gateway organization mismatch")
	}
	supported, err := gatewayHasPerIssuerPolicies(ctx, gateway)
	if err != nil {
		return nil, err
	}
	if !supported {
		return nil, reconcile.InputNotReady("MCP issuer authorization requires reported mcp-auth >=1.4.0 and mcp-authz >=1.3.0 policies")
	}
	// The gateway trusts an issuer through the key manager in its configuration with that issuer, so issuers
	// are rendered by URL, as agent OAuth does; only those still among the organization's identity providers.
	registered, err := k.core.ListTrustedIssuers(ctx, ref.OUID)
	if err != nil {
		return nil, fmt.Errorf("read trusted MCP issuers: %w", err)
	}
	trusted := make(map[string]struct{}, len(registered))
	for _, t := range registered {
		if !t.Platform {
			trusted[t.Issuer] = struct{}{}
		}
	}
	tools, err := k.proxyTools(ctx, ref.OUID, a.source)
	if err != nil {
		return nil, err
	}
	cfg := a.source.Configuration
	contextPath := mcpGatewayContext(a.source, "")
	cfg.Context = &contextPath
	defaultAudience := buildMCPProxyURL(gateway, cfg)
	publicGatewayURL := mcpProxyServingBase(gateway, cfg.Vhost)
	issuers := make([]mcpRenderIssuer, 0, len(a.issuers)+1)
	for _, configured := range a.issuers {
		if !renderableIssuer(trusted, configured.Issuer) {
			continue // deleted identity provider, or one the gateway cannot match on: never rendered, so its tokens get 401
		}
		audience := defaultAudience
		if configured.Audience != nil {
			audience = *configured.Audience
		}
		if _, _, err := validateIssuerAudience(&audience); err != nil {
			return nil, reconcile.Permanent(fmt.Errorf("invalid configured MCP audience"))
		}
		rules := configured.Rules
		if tools != nil {
			rules = make([]gwmodels.MCPProxyToolRule, 0, len(configured.Rules))
			for _, r := range configured.Rules {
				if _, ok := tools[r.ToolName]; ok {
					rules = append(rules, r)
				}
			}
		}
		issuers = append(issuers, mcpRenderIssuer{gatewayURL: publicGatewayURL, name: configured.Issuer, issuer: configured.Issuer, audience: audience, rules: rules, thunder: false})
	}
	// With no issuer left the render fails and the deployment is withdrawn, rather than falling back to Thunder.
	if len(issuers) == 0 {
		return nil, reconcile.InputNotReady("no configured MCP issuer is one of the organization's identity providers")
	}
	thunder, err := k.hasConnectedThunderAgent(ctx, ref, a)
	if err != nil {
		return nil, err
	}
	if thunder {
		// Refused by appendMCPPerIssuerPolicies: mixing Thunder and external issuers on one proxy is deferred.
		issuers = append(issuers, mcpRenderIssuer{name: mcpIdentityIssuerKeyManager, issuer: mcpIdentityIssuerKeyManager, thunder: true})
	}
	sort.Slice(issuers, func(i, j int) bool { return issuers[i].issuer < issuers[j].issuer })
	return issuers, nil
}

// gatewayHasPerIssuerPolicies requires full release versions; a major alias or prerelease proves no features.
// A failed manifest cache read is returned, so it is retried instead of withdrawing a live proxy as unsupported.
func gatewayHasPerIssuerPolicies(ctx context.Context, gateway *gwmodels.Gateway) (bool, error) {
	manifest := gateway.Manifest
	cached, ok, err := gatewayManifestCache.Get(ctx, gateway.UUID.String())
	if err != nil {
		return false, fmt.Errorf("read gateway policy manifest: %w", err)
	}
	if ok {
		manifest = cached
	}
	if len(manifest) == 0 {
		return false, nil
	}
	have := map[string]bool{}
	for _, p := range extractGatewayPolicyManifestItems(manifest) {
		minimum := ""
		switch p.Name {
		case mcpAuthPolicyName:
			minimum = "1.4.0"
		case mcpAuthzPolicyName:
			minimum = "1.3.0"
		}
		if v, ok := v1ReleaseVersion(p.Version); ok && minimum != "" && compareVersions(v, minimum) >= 0 {
			have[p.Name] = true
		}
	}
	return have[mcpAuthPolicyName] && have[mcpAuthzPolicyName], nil
}

// v1ReleaseVersion is version without its optional "v" when it is a full 1.x.y release: three numeric segments without
// leading zeros, so a major alias ("v1") or a prerelease ("1.3.0-rc.1") is refused.
func v1ReleaseVersion(version string) (string, bool) {
	v := strings.TrimPrefix(version, "v")
	parts := strings.Split(v, ".")
	if len(parts) != 3 || parts[0] != "1" {
		return "", false
	}
	for _, part := range parts {
		if part == "" || strings.Trim(part, "0123456789") != "" || (len(part) > 1 && part[0] == '0') {
			return "", false
		}
	}
	return v, true
}

func (k *MCPProxyKind) hasConnectedThunderAgent(ctx context.Context, ref gwmodels.ArtifactRef, a *mcpArtifact) (bool, error) {
	if k.directory == nil {
		return false, nil
	}
	envs, err := k.core.ListEnvironments(ctx, ref.OUID)
	if err != nil {
		return false, fmt.Errorf("read MCP environment: %w", err)
	}
	envName := ""
	for _, env := range envs {
		if env.ID == a.environment.String() {
			envName = env.Name
		}
	}
	if envName == "" {
		return false, fmt.Errorf("MCP environment is unavailable")
	}
	provisioned, err := k.directory.ListProvisionedAgents(ctx, ref.OUID, envName)
	if errors.Is(err, identityv1.ErrNotProvisioned) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read provisioned MCP agents: %w", err)
	}
	if len(provisioned) == 0 {
		return false, nil
	}
	var ids []string
	err = gwtx.Or(ctx, k.db).WithContext(ctx).Table("mod_ai_gateway_agent_model_config_mcp_envs e").
		Joins("JOIN mod_ai_gateway_agent_model_configs c ON c.org_id=e.org_id AND c.id=e.config_id").
		Where("e.org_id=? AND e.mcp_proxy_id=? AND e.environment_id=? AND e.excluded=?", ref.OUID, a.source.UUID, a.environment, false).
		Distinct().Pluck("c.agent_id", &ids).Error
	if err != nil {
		return false, fmt.Errorf("read connected MCP agents: %w", err)
	}
	for _, id := range ids {
		agent, err := k.core.GetAgent(ctx, ref.OUID, id)
		if errors.Is(err, modkit.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("read connected MCP agent: %w", err)
		}
		if agent.Identity != nil && agent.Identity.Source == agentIdentityTrustedID {
			continue
		}
		for _, p := range provisioned {
			if p.ProjectName == agent.ProjectName && p.AgentName == agent.Name && p.Status == "completed" && p.AgentID != "" {
				return true, nil
			}
		}
	}
	return false, nil
}

// renderableIssuer is the one test of whether an issuer is rendered, shared by the renderer and placement: it is
// still one of the organization's identity providers, and the gateway can match on it. Any other issuer is left
// out, so it never takes the proxy's other issuers down with it.
func renderableIssuer(trusted map[string]struct{}, issuer string) bool {
	if _, ok := trusted[issuer]; !ok {
		return false
	}
	_, err := issuerCondition(issuer)
	return err == nil
}

// configuredIssuersTrustedOn reports whether at least one configured issuer is still one of the organization's
// identity providers, as the renderer serves those and skips the rest, and the gateway reports the policies that
// enforce them; used by self-hosted placement and connect checks.
func configuredIssuersTrustedOn(ctx context.Context, repo gwrepo.MCPProxyIssuerRepository, core modkit.CoreAPI, org string, proxy uuid.UUID, gateway *gwmodels.Gateway) (bool, error) {
	issuers, err := repo.ListByProxy(ctx, org, proxy)
	if err != nil {
		return false, err
	}
	if len(issuers) == 0 {
		return false, nil
	}
	registered, err := core.ListTrustedIssuers(ctx, org)
	if err != nil {
		return false, err
	}
	trusted := make(map[string]struct{}, len(registered))
	for _, t := range registered {
		if !t.Platform {
			trusted[t.Issuer] = struct{}{}
		}
	}
	for _, issuer := range issuers {
		if renderableIssuer(trusted, issuer.Issuer) {
			return gatewayHasPerIssuerPolicies(ctx, gateway)
		}
	}
	return false, nil
}

// RedeployAgentMCPProxies handles the core's durable identity-change event without importing core tables.
func (s *MCPProxyService) RedeployAgentMCPProxies(ctx context.Context, org, agent string) error {
	var ids []string
	err := s.db.WithContext(ctx).Table("mod_ai_gateway_agent_model_config_mcp_envs e").
		Joins("JOIN mod_ai_gateway_agent_model_configs c ON c.id=e.config_id AND c.org_id=e.org_id").
		Where("e.org_id=? AND c.agent_id=? AND e.excluded=?", org, agent, false).Distinct().Pluck("e.mcp_proxy_id", &ids).Error
	if err != nil {
		return fmt.Errorf("read agent MCP authorization targets: %w", err)
	}
	var errs []error
	for _, id := range ids {
		proxy, err := s.repo.GetByUUID(ctx, id, org)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, s.RedeployMCPProxy(ctx, proxy, org))
	}
	return errors.Join(errs...)
}

// proxyTools is the set of the proxy's MCP server tools, or nil when the server lists none (unknown), so rules
// for tools that no longer exist are skipped.
func (k *MCPProxyKind) proxyTools(ctx context.Context, org string, proxy *gwmodels.MCPProxy) (map[string]struct{}, error) {
	if proxy.MCPServerID == nil {
		return nil, nil //nolint:nilnil // nil: the tool list is unknown, so no rule is skipped
	}
	server, err := k.core.GetMCPServerByID(ctx, org, *proxy.MCPServerID)
	if err != nil {
		return nil, fmt.Errorf("read the MCP proxy's server: %w", err)
	}
	names, err := MCPServerToolNames(server)
	if err != nil || names == nil {
		return nil, err
	}
	tools := make(map[string]struct{}, len(names))
	for _, n := range names {
		tools[n] = struct{}{}
	}
	return tools, nil
}
