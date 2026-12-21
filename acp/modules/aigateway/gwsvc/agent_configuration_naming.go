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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
)

// nonK8sNameChar matches any character not valid in a Kubernetes resource name segment.
var nonK8sNameChar = regexp.MustCompile(`[^a-z0-9-]`)

// multiHyphenRe matches two or more consecutive hyphens.
var multiHyphenRe = regexp.MustCompile(`-{2,}`)

// sanitizeForK8sName converts a string to a valid Kubernetes resource name segment.
// It lowercases the input, replaces spaces and underscores with hyphens, strips
// remaining invalid characters, collapses consecutive hyphens, trims leading/trailing
// hyphens, and caps the result at 63 characters.
func sanitizeForK8sName(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer(" ", "-", "_", "-").Replace(s)
	s = nonK8sNameChar.ReplaceAllString(s, "")
	s = multiHyphenRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 63 {
		s = strings.TrimRight(s[:63], "-")
	}
	return s
}

// agentAppIdentifier builds a stable, collision-resistant handle for the per-agent-per-env
// AIApplication. Format: "<agentPrefix>-<16-hex-chars>".
func agentAppIdentifier(projectName, agentID, envName string) string {
	raw := fmt.Sprintf("%s/%s/%s", projectName, agentID, envName)
	hash := sha256.Sum256([]byte(raw))
	hashSuffix := hex.EncodeToString(hash[:8])
	prefix := sanitizeForK8sName(agentID)
	if len(prefix) > proxyNamePrefixMaxLen {
		prefix = prefix[:proxyNamePrefixMaxLen]
	}
	return fmt.Sprintf("%s-%s", prefix, hashSuffix)
}

// scopedProxyIdentifier builds a deterministic, collision-resistant identifier
// from the config name and a hash of all scoping segments (project, agent, config, env).
// Format: "<configPrefix>-<16-hex-chars>" where configPrefix is the first 10 chars
// of the sanitized config name.
func scopedProxyIdentifier(projectName, agentName, configName, envName string) string {
	return hashSuffixedName(configName, fmt.Sprintf("%s/%s/%s/%s", projectName, agentName, configName, envName))
}

// mcpMappingProxyName builds the artifact handle/name and deployed proxy name for an
// agent-scoped MCP proxy mapping. It mirrors the LLM proxy naming scheme exactly:
// "<scopedID>-proxy", where scopedID is scopedProxyIdentifier(project, agent, config, env).
// Handle and name are identical, matching how LLM proxies derive both from the same value.
func mcpMappingProxyName(projectName, agentID, configName, envName string) string {
	return fmt.Sprintf("%s-proxy", scopedProxyIdentifier(projectName, agentID, configName, envName))
}

// ensureURLScheme returns the host as an absolute URL, defaulting scheme-less
// hosts to https. Gateways may be registered with bare vhosts.
func ensureURLScheme(host string) string {
	if strings.Contains(host, "://") {
		return host
	}
	return "https://" + host
}

// buildPublicProxyURL constructs the proxy base URL from the gateway's public vhost and
// an optional context path. This is the address for callers outside the cluster, and for
// MCP, whose URL doubles as the identity resource identifier. Platform-hosted agents get
// buildInternalProxyURL instead — they reach the gateway in-cluster.
func buildPublicProxyURL(gateway *gwmodels.Gateway, contextPath *string) string {
	base := ensureURLScheme(gateway.Vhost)
	if contextPath != nil {
		return fmt.Sprintf("%s%s", base, *contextPath)
	}
	return base
}

// mcpProxyServingBase is the fully normalized public base the gateway actually
// serves the proxy on: the proxy's own vhost override when set (the deployment
// spec forwards it), else the gateway's vhost. Bare hosts default to https and
// any trailing slash is dropped.
func mcpProxyServingBase(gateway *gwmodels.Gateway, override *string) string {
	base := gateway.Vhost
	if override != nil {
		if host := strings.TrimSpace(*override); host != "" {
			base = host
		}
	}
	return strings.TrimRight(ensureURLScheme(strings.TrimSpace(base)), "/")
}

// buildMCPProxyURL constructs the MCP proxy URL from the serving base and the
// proxy's optional context path, appending the "/mcp" route.
func buildMCPProxyURL(gateway *gwmodels.Gateway, cfg gwmodels.MCPProxyConfig) string {
	path := "/mcp"
	if cfg.Context != nil {
		if trimmed := strings.TrimSpace(*cfg.Context); trimmed != "" {
			path = strings.TrimRight(trimmed, "/") + "/mcp"
		}
	}
	return mcpProxyServingBase(gateway, cfg.Vhost) + path
}

// mcpProxyAPIKeySecurityEnabled reports whether the source MCP proxy requires API
// key security for the given environment. When it returns false, agent mappings
// derived from the proxy are deployed without minting a gateway key, binding an app
// key, or injecting the apikey env var — mirroring how an LLM provider with security
// disabled yields proxies with no API key wired in the gateway. Security is stored
// per-environment on the blueprint, so the environment UUID selects the block.
func mcpProxyAPIKeySecurityEnabled(proxy *gwmodels.MCPProxy, envID string) bool {
	security := mcpProxySecurityForEnv(proxy, envID)
	if security == nil || !isBoolTrue(security.Enabled) {
		return false
	}
	return security.APIKey != nil && isBoolTrue(security.APIKey.Enabled)
}

// providerProxyAPIKeySecurity returns the parameter name and location ("header" or
// "query") agents should send their credential in when calling a proxy provisioned in
// front of this provider. It follows what the provider itself is configured with, so
// the name and location an admin sets on the provider are what their agents use rather
// than a platform-only default — including when the provider reads its own key from
// the query string, which a plain header-name lookup would otherwise collapse to a
// header-based default and lose entirely.
func providerProxyAPIKeySecurity(provider *gwmodels.LLMProvider) (name, in string) {
	if provider == nil {
		return gwmodels.DefaultLLMProxyAPIKeyHeader, "header"
	}
	return provider.Configuration.Security.APIKeyNameAndLocation(gwmodels.DefaultLLMProxyAPIKeyHeader)
}

// newProxyIngressSecurity builds a proxy's ingress security from its provider: name,
// location, and whether a credential is required at all. The requirement used to be
// hardcoded on, so a provider set to None still produced a proxy demanding API-Key.
// Name and location are kept when off, so re-enabling restores what was configured.
func newProxyIngressSecurity(provider *gwmodels.LLMProvider) *gwmodels.SecurityConfig {
	var providerSecurity *gwmodels.SecurityConfig
	if provider != nil {
		providerSecurity = provider.Configuration.Security
	}
	required := providerSecurity.RequiresAPIKey()
	ingressName, ingressIn := providerProxyAPIKeySecurity(provider)
	return &gwmodels.SecurityConfig{
		Enabled: &required,
		APIKey: &gwmodels.APIKeySecurity{
			Enabled: &required,
			Key:     ingressName,
			In:      ingressIn,
		},
	}
}

// llmProxyAPIKeySecurity returns the parameter name and location ("header" or "query")
// the agent must send its credential in when calling the given LLM proxy, or ("", "")
// when the proxy doesn't actually require one — api-key auth was never configured, or
// is explicitly turned off. Unlike a plain header-name lookup, it never fabricates a
// name for a proxy that doesn't need one (an unsecured proxy must not be reported as
// requiring a credential), and it never discards a query-based proxy's real parameter
// name just because the location isn't "header". Unlike an MCP proxy, an LLM proxy
// stores its security config on the proxy itself rather than per bound environment.
func llmProxyAPIKeySecurity(proxy *gwmodels.LLMProxy) (name, in string) {
	if proxy == nil || !isAPIKeyAuthEnabled(proxy.Configuration.Security) {
		return "", ""
	}
	return proxy.Configuration.Security.APIKeyNameAndLocation(gwmodels.DefaultLLMProxyAPIKeyHeader)
}

func mcpProxyAPIKeyHeaderName(proxy *gwmodels.MCPProxy, envID string) string {
	security := mcpProxySecurityForEnv(proxy, envID)
	if security == nil || security.APIKey == nil {
		return "X-API-Key"
	}
	header := strings.TrimSpace(security.APIKey.Key)
	if header == "" {
		return "X-API-Key"
	}
	return header
}

// mcpProxySecurityForEnv returns the security config from the endpoint bound to the given
// environment, or nil when the proxy has no endpoint bound to that environment.
func mcpProxySecurityForEnv(proxy *gwmodels.MCPProxy, envID string) *gwmodels.SecurityConfig {
	endpoint, _ := resolveMCPEndpointForEnv(proxy, envID)
	if endpoint == nil {
		return nil
	}
	return endpoint.Configuration.Security
}

// mcpProxyEnvArtifactUUID returns the stable per-environment gateway artifact UUID for the
// given environment from the endpoint→environment binding, or uuid.Nil when the proxy has
// no endpoint bound to that environment. This UUID is the gateway-facing apiID that
// per-agent inbound API keys are minted against, so the gateway validates them against the
// single shared artifact the endpoint deployed for that environment.
func mcpProxyEnvArtifactUUID(proxy *gwmodels.MCPProxy, envID string) uuid.UUID {
	_, ee := resolveMCPEndpointForEnv(proxy, envID)
	if ee == nil {
		return uuid.Nil
	}
	return ee.ArtifactUUID
}

// agentProxyAnnotations names the proxy's project and agent for the gateway's budget policy.
func agentProxyAnnotations(projectName, agentName string) map[string]string {
	if projectName == "" || agentName == "" {
		return nil
	}
	return map[string]string{AnnotationProjectID: projectName, AnnotationAgentID: agentName}
}
