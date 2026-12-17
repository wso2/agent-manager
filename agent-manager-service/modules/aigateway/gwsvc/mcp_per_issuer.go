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
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"gopkg.in/yaml.v3"
)

const mcpVerifiedIssuerHeader = "x-amp-token-issuer"

// The marker survives the stored YAML's completion pass. User policies retain their historical merge key.
const (
	mcpSystemIssuerAuthz = "AMP issuer authorization"
	mcpSystemBackendAuth = "AMP backend authentication"
)

// isSystemIssuerAuthz reports whether p is an issuer authorization policy this renderer generated: the mcp-authz
// policy with the reserved label, which users may not take, and the issuer condition it always carries.
func isSystemIssuerAuthz(p gwmodels.MCPPolicy) bool {
	return p.Name == mcpAuthzPolicyName && p.DisplayName == mcpSystemIssuerAuthz && p.ExecutionCondition != nil
}

// carriesSystemIssuerAuthz reports whether stored deployment content holds a generated issuer policy. Content that
// does not parse counts as holding one, so it is compared with the current render rather than trusted.
func carriesSystemIssuerAuthz(content []byte) bool {
	var stored MCPProxyDeploymentYAML
	if err := yaml.Unmarshal(content, &stored); err != nil {
		return true
	}
	return slices.ContainsFunc(stored.Spec.Policies, isSystemIssuerAuthz)
}

type mcpRenderIssuer struct {
	gatewayURL string // Public serving base for metadata; independent of a custom token audience.
	name       string
	issuer     string
	audience   string
	rules      []gwmodels.MCPProxyToolRule
	thunder    bool
}

// issuerCondition compares the raw verified iss, without URL normalization. JSON quoting is also CEL quoting.
func issuerCondition(issuer string) (string, error) {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" || u.RawQuery != "" ||
		strings.ContainsAny(issuer, "'\\\"") || strings.IndexFunc(issuer, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return "", fmt.Errorf("invalid MCP token issuer")
	}
	raw, err := json.Marshal(issuer)
	if err != nil {
		return "", fmt.Errorf("invalid MCP token issuer")
	}
	return "'" + mcpVerifiedIssuerHeader + "' in request.Headers && size(request.Headers['" + mcpVerifiedIssuerHeader + "']) == 1 && request.Headers['" + mcpVerifiedIssuerHeader + "'][0] == " + string(raw), nil
}

func mcpClaimMatcher(claim string, values []string) map[string]any {
	return map[string]any{"claim": claim, "values": values}
}

func mcpAudienceRule(name, audience string) map[string]any {
	return map[string]any{"name": name, "claims": map[string]any{"allOf": []map[string]any{mcpClaimMatcher("aud", []string{audience})}}}
}

// Every exact rule repeats aud, in addition to the wildcard and method rules. No-rule tools remain open
// after authentication and the issuer's audience check. No agent identity claims are turned into access rules.
func appendMCPPerIssuerPolicies(policies []gwmodels.MCPPolicy, handle string, scopes []gwmodels.MCPProxyScope, issuers []mcpRenderIssuer) ([]gwmodels.MCPPolicy, error) {
	out := make([]gwmodels.MCPPolicy, 0, len(policies)+len(issuers)+2)
	// A user authenticator must not anchor the generated authenticator before later header transforms.
	for _, p := range policies {
		// Trimmed, as the policy merge keys names: a padded name would otherwise take the generated entry's slot.
		if strings.TrimSpace(p.Name) != mcpAuthPolicyName {
			out = append(out, p)
		}
	}
	baseLen := len(out)
	names := make([]string, 0, len(issuers))
	conditions := make([]string, 0, len(issuers))
	advertised := map[string]struct{}{}
	seen := map[string]bool{}
	commonAudience := ""
	gatewayURL := ""
	for _, issuer := range issuers {
		if gatewayURL != "" && issuer.gatewayURL != gatewayURL {
			return nil, fmt.Errorf("MCP issuers have inconsistent public gateway URLs")
		}
		if issuer.gatewayURL != "" {
			gatewayURL = issuer.gatewayURL
		}
		if seen[issuer.issuer] || issuer.name == "" {
			return nil, fmt.Errorf("ambiguous MCP token issuer")
		}
		seen[issuer.issuer] = true
		if issuer.thunder {
			return nil, fmt.Errorf("gateway cannot enforce external audiences on every method while preserving Thunder tokens")
		}
		if commonAudience == "" {
			commonAudience = issuer.audience
		} else if commonAudience != issuer.audience {
			return nil, fmt.Errorf("gateway cannot enforce differing issuer audiences on every method")
		}
		condition, err := issuerCondition(issuer.issuer)
		if err != nil {
			return nil, err
		}
		names = append(names, issuer.name)
		conditions = append(conditions, "("+condition+")")
		params := map[string]any{}
		if issuer.thunder {
			legacy := appendMCPIdentityAuthPolicies(nil, &gwmodels.SecurityConfig{Enabled: boolAddress(true), Identity: &gwmodels.IdentitySecurity{Enabled: boolAddress(true)}}, handle, scopes)
			if len(legacy) > 1 {
				params = legacy[1].Params
			}
			for _, sc := range scopes {
				advertised[sc.ScopeString(handle)] = struct{}{}
			}
		} else {
			if issuer.audience == "" {
				return nil, fmt.Errorf("MCP issuer audience is unavailable")
			}
			tools := []map[string]any{mcpAudienceRule("*", issuer.audience)}
			for _, rule := range issuer.rules {
				var claims []gwmodels.MCPToolClaim
				if err := json.Unmarshal([]byte(rule.Claims), &claims); err != nil {
					return nil, fmt.Errorf("invalid stored MCP tool rule")
				}
				item := mcpAudienceRule(rule.ToolName, issuer.audience)
				all := []map[string]any{mcpClaimMatcher("aud", []string{issuer.audience})}
				for _, claim := range claims {
					if claim.Claim == "scope" || claim.Claim == "scp" {
						// scope and scp select the gateway's permission semantics. Scope extraction
						// is configured by the gateway's trusted identity provider, not per tool.
						permission := mcpAudienceRule(rule.ToolName, issuer.audience)
						permission["scopes"] = map[string]any{"anyOf": claim.Values}
						tools = append(tools, permission)
						for _, value := range claim.Values {
							advertised[value] = struct{}{}
						}
						continue
					}
					all = append(all, mcpClaimMatcher(claim.Claim, claim.Values))
				}
				item["claims"] = map[string]any{"allOf": all}
				tools = append(tools, item)
			}
			params["tools"] = tools
			for _, kind := range []string{"resources", "prompts", "methods"} {
				params[kind] = []map[string]any{mcpAudienceRule("*", issuer.audience)}
			}
		}
		out = append(out, gwmodels.MCPPolicy{Name: mcpAuthzPolicyName, Version: mcpAuthzPolicyVersion, DisplayName: mcpSystemIssuerAuthz, ExecutionCondition: &condition, Params: params})
	}
	sort.Strings(names)
	authParams := map[string]any{"issuers": names, "claimMappings": map[string]string{"iss": mcpVerifiedIssuerHeader}, "forwardToken": false, "audiences": []string{commonAudience}}
	if gatewayURL != "" {
		authParams["gatewayUrl"] = gatewayURL
	}
	if len(advertised) > 0 {
		union := make([]string, 0, len(advertised))
		for v := range advertised {
			union = append(union, v)
		}
		sort.Strings(union)
		authParams["requiredScopes"] = union
	}
	// All-method audience validation is safe only when every accepted external issuer has the same audience.
	// Mixed Thunder and differing audiences are explicitly refused above; per-issuer aud rules remain defense in depth.
	out = append(out, gwmodels.MCPPolicy{Name: mcpAuthPolicyName, Version: mcpAuthPolicyVersion, Params: authParams})
	safety := "!(" + strings.Join(conditions, " || ") + ")"
	deny := map[string]any{"name": "*", "claims": map[string]any{"allOf": []map[string]any{mcpClaimMatcher("iss", []string{"urn:amp:deny:unknown-issuer"})}}}
	params := map[string]any{}
	for _, kind := range []string{"tools", "resources", "prompts", "methods"} {
		params[kind] = []map[string]any{deny}
	}
	out = append(out, gwmodels.MCPPolicy{Name: mcpAuthzPolicyName, Version: mcpAuthzPolicyVersion, DisplayName: mcpSystemIssuerAuthz, ExecutionCondition: &safety, Params: params})
	// Authentication must precede the conditional authorizers, which consume its verified header.
	auth := out[len(out)-2]
	out = append(out[:baseLen], append([]gwmodels.MCPPolicy{auth}, append(out[baseLen:len(out)-2], out[len(out)-1])...)...)
	return out, nil
}

func boolAddress(v bool) *bool { return &v }
