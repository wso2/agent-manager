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
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// findMCPPolicy returns a pointer to the first policy matching name, or nil.
func findMCPPolicy(policies []gwmodels.MCPPolicy, name string) *gwmodels.MCPPolicy {
	for i := range policies {
		if policies[i].Name == name {
			return &policies[i]
		}
	}
	return nil
}

// TestGenerateMCPProxyDeploymentYAML_Basic verifies a minimal proxy renders the
// expected apiVersion/kind/metadata and applies the default context and spec version.
func TestGenerateMCPProxyDeploymentYAML_Basic(t *testing.T) {
	service := &MCPProxyService{}

	proxy := &gwmodels.MCPProxy{
		Handle: "test-mcp-proxy",
		Configuration: gwmodels.MCPProxyConfig{
			Name:    "Test MCP Proxy",
			Version: "1.0.0",
			Upstream: gwmodels.UpstreamConfig{
				Main: &gwmodels.UpstreamEndpoint{URL: "https://mcp.example.com"},
			},
		},
	}

	yamlStr, err := service.generateMCPProxyDeploymentYAML(proxy, "x", nil)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if yamlStr == "" {
		t.Fatal("expected non-empty YAML")
	}

	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	if deployment.ApiVersion != apiVersionMCPProxy {
		t.Errorf("expected ApiVersion %s, got %s", apiVersionMCPProxy, deployment.ApiVersion)
	}
	if deployment.Kind != kindMCPProxy {
		t.Errorf("expected Kind %s, got %s", kindMCPProxy, deployment.Kind)
	}
	if deployment.Metadata.Name != proxy.Handle {
		t.Errorf("expected metadata.name %s, got %s", proxy.Handle, deployment.Metadata.Name)
	}
	if deployment.Spec.DisplayName != proxy.Configuration.Name {
		t.Errorf("expected displayName %s, got %s", proxy.Configuration.Name, deployment.Spec.DisplayName)
	}
	if deployment.Spec.Version != proxy.Configuration.Version {
		t.Errorf("expected version %s, got %s", proxy.Configuration.Version, deployment.Spec.Version)
	}
	if deployment.Spec.Context != "/" {
		t.Errorf("expected default context '/', got %q", deployment.Spec.Context)
	}
	if !slices.Equal(deployment.Spec.SpecVersions, []string{mcpSpecVersionJune2025}) {
		t.Errorf("expected default specVersions [%s], got %v", mcpSpecVersionJune2025, deployment.Spec.SpecVersions)
	}
	if deployment.Spec.Upstream.URL != "https://mcp.example.com" {
		t.Errorf("expected upstream url https://mcp.example.com, got %s", deployment.Spec.Upstream.URL)
	}
	if len(deployment.Spec.Policies) != 0 {
		t.Errorf("expected no policies by default, got %d", len(deployment.Spec.Policies))
	}
}

// TestGenerateMCPProxyDeploymentYAML_WithResilience verifies that the
// resilience block passes through directly to the deployment spec, mirroring
// the LLM provider behavior.
func TestGenerateMCPProxyDeploymentYAML_WithResilience(t *testing.T) {
	service := &MCPProxyService{}
	timeout := "15s"
	idleTimeout := "20s"

	proxy := &gwmodels.MCPProxy{
		Handle: "test-mcp-proxy",
		Configuration: gwmodels.MCPProxyConfig{
			Name:    "Test MCP Proxy",
			Version: "1.0.0",
			Upstream: gwmodels.UpstreamConfig{
				Main: &gwmodels.UpstreamEndpoint{URL: "https://mcp.example.com"},
			},
			Resilience: &gwmodels.Resilience{
				Timeout:     &timeout,
				IdleTimeout: &idleTimeout,
			},
		},
	}

	yamlStr, err := service.generateMCPProxyDeploymentYAML(proxy, "x", nil)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	if deployment.Spec.Resilience == nil {
		t.Fatalf("expected resilience to be set")
	}
	if deployment.Spec.Resilience.Timeout == nil || *deployment.Spec.Resilience.Timeout != "15s" {
		t.Errorf("expected resilience.timeout 15s, got: %+v", deployment.Spec.Resilience.Timeout)
	}
	if deployment.Spec.Resilience.IdleTimeout == nil || *deployment.Spec.Resilience.IdleTimeout != "20s" {
		t.Errorf("expected resilience.idleTimeout 20s, got: %+v", deployment.Spec.Resilience.IdleTimeout)
	}
}

// TestGenerateMCPProxyDeploymentYAML_WithContextAndVhost verifies an explicit
// context and vhost flow through to the spec, with the default MCP version.
func TestGenerateMCPProxyDeploymentYAML_WithContextAndVhost(t *testing.T) {
	service := &MCPProxyService{}

	proxy := &gwmodels.MCPProxy{
		Handle: "ctx-proxy",
		Configuration: gwmodels.MCPProxyConfig{
			Name:    "Ctx Proxy",
			Version: "v2",
			Context: strPtr("/custom-context"),
			Vhost:   strPtr("mcp.example.com"),
			Upstream: gwmodels.UpstreamConfig{
				Main: &gwmodels.UpstreamEndpoint{URL: "https://mcp.example.com"},
			},
		},
	}

	yamlStr, err := service.generateMCPProxyDeploymentYAML(proxy, "x", nil)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	if deployment.Spec.Context != "/custom-context" {
		t.Errorf("expected context /custom-context, got %q", deployment.Spec.Context)
	}
	if deployment.Spec.Vhost == nil || *deployment.Spec.Vhost != "mcp.example.com" {
		t.Errorf("expected vhost mcp.example.com, got %v", deployment.Spec.Vhost)
	}
	if !slices.Equal(deployment.Spec.SpecVersions, []string{mcpSpecVersionJune2025}) {
		t.Errorf("expected specVersions [%s], got %v", mcpSpecVersionJune2025, deployment.Spec.SpecVersions)
	}
}

// TestGenerateMCPProxyDeploymentYAML_PreservesUpstreamPath verifies the
// trailing "/mcp" path segment survives to the deployed upstream URL
// unchanged, since the gateway no longer re-appends it itself.
func TestGenerateMCPProxyDeploymentYAML_PreservesUpstreamPath(t *testing.T) {
	service := &MCPProxyService{}

	proxy := &gwmodels.MCPProxy{
		Handle: "preserve-proxy",
		Configuration: gwmodels.MCPProxyConfig{
			Name:    "Preserve Proxy",
			Version: "v1",
			Upstream: gwmodels.UpstreamConfig{
				Main: &gwmodels.UpstreamEndpoint{URL: "https://host.example.com/godzilla/server/v1.0/mcp"},
			},
		},
	}

	yamlStr, err := service.generateMCPProxyDeploymentYAML(proxy, "x", nil)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	// The gateway no longer re-appends "/mcp" itself, so the full upstream URL,
	// including the "/mcp" suffix, must reach it unchanged.
	want := "https://host.example.com/godzilla/server/v1.0/mcp"
	if deployment.Spec.Upstream.URL != want {
		t.Errorf("expected upstream url %q unchanged, got %q", want, deployment.Spec.Upstream.URL)
	}
}

// TestGenerateMCPProxyDeploymentYAML_WithSecurityAPIKey verifies API key security
// is converted into an api-key-auth policy (and not surfaced as a security field).
func TestGenerateMCPProxyDeploymentYAML_WithSecurityAPIKey(t *testing.T) {
	service := &MCPProxyService{}

	proxy := &gwmodels.MCPProxy{
		Handle: "secure-proxy",
		Configuration: gwmodels.MCPProxyConfig{
			Name:    "Secure Proxy",
			Version: "v1",
			Upstream: gwmodels.UpstreamConfig{
				Main: &gwmodels.UpstreamEndpoint{URL: "https://mcp.example.com"},
			},
			Security: &gwmodels.SecurityConfig{
				Enabled: boolPtr(true),
				APIKey: &gwmodels.APIKeySecurity{
					Enabled: boolPtr(true),
					Key:     "X-API-Key",
					In:      "header",
				},
			},
		},
	}

	yamlStr, err := service.generateMCPProxyDeploymentYAML(proxy, "x", nil)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	policy := findMCPPolicy(deployment.Spec.Policies, apiKeyAuthPolicyName)
	if policy == nil {
		t.Fatalf("expected an %s policy, got policies: %+v", apiKeyAuthPolicyName, deployment.Spec.Policies)
	}
	if policy.Version != apiKeyAuthPolicyVersion {
		t.Errorf("expected policy version %s, got %s", apiKeyAuthPolicyVersion, policy.Version)
	}
	if policy.Params["key"] != "X-API-Key" {
		t.Errorf("expected param key X-API-Key, got %v", policy.Params["key"])
	}
	if policy.Params["in"] != "header" {
		t.Errorf("expected param in header, got %v", policy.Params["in"])
	}
}

// TestGenerateMCPProxyDeploymentYAML_SecurityValidation covers the validation
// branches of API key security configuration.
func TestGenerateMCPProxyDeploymentYAML_SecurityValidation(t *testing.T) {
	tests := []struct {
		name       string
		key        string
		in         string
		expectErr  bool
		errKeyword string
	}{
		{name: "empty key", key: "", in: "header", expectErr: true, errKeyword: "key is required"},
		{name: "invalid in", key: "X-API-Key", in: "body", expectErr: true, errKeyword: "in must be 'header' or 'query'"},
		{name: "valid header", key: "X-API-Key", in: "header", expectErr: false},
		{name: "valid query", key: "apiKey", in: "query", expectErr: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &MCPProxyService{}
			proxy := &gwmodels.MCPProxy{
				Handle: "sec-proxy",
				Configuration: gwmodels.MCPProxyConfig{
					Name:    "Sec Proxy",
					Version: "v1",
					Upstream: gwmodels.UpstreamConfig{
						Main: &gwmodels.UpstreamEndpoint{URL: "https://mcp.example.com"},
					},
					Security: &gwmodels.SecurityConfig{
						Enabled: boolPtr(true),
						APIKey: &gwmodels.APIKeySecurity{
							Enabled: boolPtr(true),
							Key:     tt.key,
							In:      tt.in,
						},
					},
				},
			}

			_, err := service.generateMCPProxyDeploymentYAML(proxy, "x", nil)
			if tt.expectErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if tt.errKeyword != "" && !strings.Contains(err.Error(), tt.errKeyword) {
					t.Errorf("expected error to contain %q, got %q", tt.errKeyword, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
		})
	}
}

// TestGenerateMCPProxyDeploymentYAML_WithBackendAuth verifies upstream auth is
// converted into a backend-authentication (set-headers) policy.
func TestGenerateMCPProxyDeploymentYAML_WithBackendAuth(t *testing.T) {
	service := &MCPProxyService{}

	proxy := &gwmodels.MCPProxy{
		Handle: "auth-proxy",
		Configuration: gwmodels.MCPProxyConfig{
			Name:    "Auth Proxy",
			Version: "v1",
			Upstream: gwmodels.UpstreamConfig{
				Main: &gwmodels.UpstreamEndpoint{
					URL: "https://mcp.example.com",
					Auth: &gwmodels.UpstreamAuth{
						Type:   strPtr("api-key"),
						Header: strPtr("Authorization"),
						Value:  strPtr("Bearer token123"),
					},
				},
			},
		},
	}

	yamlStr, err := service.generateMCPProxyDeploymentYAML(proxy, "x", nil)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	policy := findMCPPolicy(deployment.Spec.Policies, mcpBackendAuthPolicyName)
	if policy == nil {
		t.Fatalf("expected a %s policy, got policies: %+v", mcpBackendAuthPolicyName, deployment.Spec.Policies)
	}
	if policy.Version != mcpBackendAuthPolicyVersion {
		t.Errorf("expected policy version %s, got %s", mcpBackendAuthPolicyVersion, policy.Version)
	}

	request, ok := policy.Params["request"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected request param map, got %T", policy.Params["request"])
	}
	headers, ok := request["headers"].([]interface{})
	if !ok || len(headers) != 1 {
		t.Fatalf("expected one header entry, got %v", request["headers"])
	}
	header, ok := headers[0].(map[string]interface{})
	if !ok {
		t.Fatalf("expected header map, got %T", headers[0])
	}
	if header["name"] != "Authorization" {
		t.Errorf("expected header name Authorization, got %v", header["name"])
	}
	if header["value"] != "Bearer token123" {
		t.Errorf("expected header value 'Bearer token123', got %v", header["value"])
	}
}

// TestGenerateMCPProxyDeploymentYAML_PrefersArtifactIdentity verifies the backing
// artifact's handle/name/version take precedence over configuration values.
func TestGenerateMCPProxyDeploymentYAML_PrefersArtifactIdentity(t *testing.T) {
	service := &MCPProxyService{}

	proxy := &gwmodels.MCPProxy{
		UUID:   uuid.New(),
		Handle: "config-handle",
		Configuration: gwmodels.MCPProxyConfig{
			Name:    "Config Name",
			Version: "config-version",
			Upstream: gwmodels.UpstreamConfig{
				Main: &gwmodels.UpstreamEndpoint{URL: "https://mcp.example.com"},
			},
		},
		Artifact: &gwmodels.Artifact{
			Handle:  "artifact-handle",
			Name:    "Artifact Name",
			Version: "artifact-version",
		},
	}

	yamlStr, err := service.generateMCPProxyDeploymentYAML(proxy, "x", nil)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	if deployment.Metadata.Name != "artifact-handle" {
		t.Errorf("expected metadata.name artifact-handle, got %s", deployment.Metadata.Name)
	}
	if deployment.Spec.DisplayName != "Artifact Name" {
		t.Errorf("expected displayName Artifact Name, got %s", deployment.Spec.DisplayName)
	}
	if deployment.Spec.Version != "artifact-version" {
		t.Errorf("expected version artifact-version, got %s", deployment.Spec.Version)
	}
}

// TestGenerateMCPProxyDeploymentYAML_PolicyVersionNormalized verifies user-defined
// policy versions are normalized to their major version.
func TestGenerateMCPProxyDeploymentYAML_PolicyVersionNormalized(t *testing.T) {
	service := &MCPProxyService{}

	proxy := &gwmodels.MCPProxy{
		Handle: "policy-proxy",
		Configuration: gwmodels.MCPProxyConfig{
			Name:    "Policy Proxy",
			Version: "v1",
			Upstream: gwmodels.UpstreamConfig{
				Main: &gwmodels.UpstreamEndpoint{URL: "https://mcp.example.com"},
			},
			Policies: []gwmodels.MCPPolicy{
				{Name: "content-length-guardrail", Version: "1.2.3"},
			},
		},
	}

	yamlStr, err := service.generateMCPProxyDeploymentYAML(proxy, "x", nil)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	policy := findMCPPolicy(deployment.Spec.Policies, "content-length-guardrail")
	if policy == nil {
		t.Fatalf("expected content-length-guardrail policy, got %+v", deployment.Spec.Policies)
	}
	if policy.Version != "v1" {
		t.Errorf("expected normalized version v1, got %s", policy.Version)
	}
}

// TestGenerateMCPProxyDeploymentYAML_MissingUpstreamURL verifies an empty upstream
// URL is rejected.
func TestGenerateMCPProxyDeploymentYAML_MissingUpstreamURL(t *testing.T) {
	tests := []struct {
		name  string
		proxy *gwmodels.MCPProxy
	}{
		{
			name: "nil upstream main",
			proxy: &gwmodels.MCPProxy{
				Handle:        "p",
				Configuration: gwmodels.MCPProxyConfig{Name: "p", Version: "v1"},
			},
		},
		{
			name: "empty upstream url",
			proxy: &gwmodels.MCPProxy{
				Handle: "p",
				Configuration: gwmodels.MCPProxyConfig{
					Name:     "p",
					Version:  "v1",
					Upstream: gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "   "}},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &MCPProxyService{}
			_, err := service.generateMCPProxyDeploymentYAML(tt.proxy, "x", nil)
			if err == nil {
				t.Fatal("expected an error for missing upstream URL, got nil")
			}
			if !strings.Contains(err.Error(), "upstream URL or ref is required") {
				t.Errorf("expected 'upstream URL or ref is required', got %q", err.Error())
			}
		})
	}
}

// TestAppendMCPBackendAuthPolicy covers the upstream-auth-to-policy conversion
// branches in isolation.
func TestAppendMCPBackendAuthPolicy(t *testing.T) {
	t.Run("nil auth leaves policies unchanged", func(t *testing.T) {
		out := appendMCPBackendAuthPolicy(nil, nil)
		if len(out) != 0 {
			t.Errorf("expected no policies, got %d", len(out))
		}
	})

	t.Run("header without value or secretRef is skipped", func(t *testing.T) {
		out := appendMCPBackendAuthPolicy(nil, &gwmodels.UpstreamAuth{Header: strPtr("Authorization")})
		if len(out) != 0 {
			t.Errorf("expected no policies when neither value nor secretRef is set, got %d", len(out))
		}
	})

	t.Run("secretRef takes precedence over value", func(t *testing.T) {
		out := appendMCPBackendAuthPolicy(nil, &gwmodels.UpstreamAuth{
			Header:    strPtr("Authorization"),
			Value:     strPtr("plain"),
			SecretRef: strPtr("encrypted-ref"),
		})
		if len(out) != 1 {
			t.Fatalf("expected one policy, got %d", len(out))
		}
		header := firstHeaderParam(t, out[0])
		if _, hasValue := header["value"]; hasValue {
			t.Error("expected no plaintext value when secretRef is present")
		}
		if header["secretRef"] != "encrypted-ref" {
			t.Errorf("expected secretRef encrypted-ref, got %v", header["secretRef"])
		}
	})

	t.Run("appends to existing policies", func(t *testing.T) {
		existing := []gwmodels.MCPPolicy{{Name: "log-message", Version: "v1"}}
		out := appendMCPBackendAuthPolicy(existing, &gwmodels.UpstreamAuth{
			Header: strPtr("Authorization"),
			Value:  strPtr("Bearer x"),
		})
		if len(out) != 2 {
			t.Fatalf("expected two policies, got %d", len(out))
		}
		if out[1].Name != mcpBackendAuthPolicyName {
			t.Errorf("expected appended policy %s, got %s", mcpBackendAuthPolicyName, out[1].Name)
		}
	})
}

func firstHeaderParam(t *testing.T, policy gwmodels.MCPPolicy) map[string]interface{} {
	t.Helper()
	request, ok := policy.Params["request"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected request param map, got %T", policy.Params["request"])
	}
	headers, ok := request["headers"].([]interface{})
	if !ok || len(headers) == 0 {
		t.Fatalf("expected header entries, got %v", request["headers"])
	}
	header, ok := headers[0].(map[string]interface{})
	if !ok {
		t.Fatalf("expected header map, got %T", headers[0])
	}
	return header
}

// TestAppendMCPAPIKeyAuthPolicy covers the security-to-policy conversion branches.
func TestAppendMCPAPIKeyAuthPolicy(t *testing.T) {
	t.Run("nil security leaves policies unchanged", func(t *testing.T) {
		out, err := appendMCPAPIKeyAuthPolicy(nil, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(out) != 0 {
			t.Errorf("expected no policies, got %d", len(out))
		}
	})

	t.Run("disabled api key leaves policies unchanged", func(t *testing.T) {
		out, err := appendMCPAPIKeyAuthPolicy(nil, &gwmodels.SecurityConfig{
			Enabled: boolPtr(true),
			APIKey:  &gwmodels.APIKeySecurity{Enabled: boolPtr(false), Key: "X-API-Key", In: "header"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(out) != 0 {
			t.Errorf("expected no policies for disabled api key, got %d", len(out))
		}
	})

	t.Run("an api-key-auth policy of the proxy's own is kept as the key check", func(t *testing.T) {
		condition := "request.path.startsWith('/admin')"
		own := []gwmodels.MCPPolicy{{
			Name: apiKeyAuthPolicyName, Version: "v1", ExecutionCondition: &condition,
			Params: map[string]interface{}{"key": "X-API-Key", "in": "header"},
		}}
		out, err := appendMCPAPIKeyAuthPolicy(own, &gwmodels.SecurityConfig{
			Enabled: boolPtr(true),
			APIKey:  &gwmodels.APIKeySecurity{Enabled: boolPtr(true), Key: "X-API-Key", In: "header"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(out) != 1 || out[0].ExecutionCondition == nil || *out[0].ExecutionCondition != condition {
			t.Errorf("expected the conditional policy alone, got %+v", out)
		}
	})

	t.Run("an own policy for another key is replaced by the security's", func(t *testing.T) {
		own := []gwmodels.MCPPolicy{{
			Name: apiKeyAuthPolicyName, Version: "v1", Params: map[string]interface{}{"key": "X-Old", "in": "header"},
		}}
		out, err := appendMCPAPIKeyAuthPolicy(own, &gwmodels.SecurityConfig{
			Enabled: boolPtr(true),
			APIKey:  &gwmodels.APIKeySecurity{Enabled: boolPtr(true), Key: "X-New", In: "header"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(out) != 2 || out[1].Params["key"] != "X-New" {
			t.Errorf("expected the security's key appended, got %+v", out)
		}
		merged := mergeMCPPoliciesForDeployment(out)
		if len(merged) != 1 || merged[0].Params["key"] != "X-New" {
			t.Errorf("expected one api-key-auth policy for X-New after the merge, got %+v", merged)
		}
	})

	t.Run("empty key returns error", func(t *testing.T) {
		_, err := appendMCPAPIKeyAuthPolicy(nil, &gwmodels.SecurityConfig{
			Enabled: boolPtr(true),
			APIKey:  &gwmodels.APIKeySecurity{Enabled: boolPtr(true), Key: "  ", In: "header"},
		})
		if err == nil || !strings.Contains(err.Error(), "key is required") {
			t.Errorf("expected 'key is required' error, got %v", err)
		}
	})

	t.Run("invalid in returns error", func(t *testing.T) {
		_, err := appendMCPAPIKeyAuthPolicy(nil, &gwmodels.SecurityConfig{
			Enabled: boolPtr(true),
			APIKey:  &gwmodels.APIKeySecurity{Enabled: boolPtr(true), Key: "X-API-Key", In: "cookie"},
		})
		if err == nil || !strings.Contains(err.Error(), "in must be 'header' or 'query'") {
			t.Errorf("expected 'in must be header or query' error, got %v", err)
		}
	})

	t.Run("in is lowercased", func(t *testing.T) {
		out, err := appendMCPAPIKeyAuthPolicy(nil, &gwmodels.SecurityConfig{
			Enabled: boolPtr(true),
			APIKey:  &gwmodels.APIKeySecurity{Enabled: boolPtr(true), Key: "X-API-Key", In: "HEADER"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(out) != 1 || out[0].Params["in"] != "header" {
			t.Errorf("expected lowercased in=header, got %+v", out)
		}
	})
}

// TestMergeMCPPoliciesForDeployment verifies the merge-vs-override behaviour for
// duplicate policy identities.
func TestMergeMCPPoliciesForDeployment(t *testing.T) {
	t.Run("set-headers policies merge their header lists", func(t *testing.T) {
		policies := []gwmodels.MCPPolicy{
			{
				Name:    mcpSetHeadersPolicyName,
				Version: "v1",
				Params: map[string]interface{}{
					"request": map[string]interface{}{
						"headers": []interface{}{map[string]interface{}{"name": "A"}},
					},
				},
			},
			{
				Name:    mcpSetHeadersPolicyName,
				Version: "v1",
				Params: map[string]interface{}{
					"request": map[string]interface{}{
						"headers": []interface{}{map[string]interface{}{"name": "B"}},
					},
				},
			},
		}

		out := mergeMCPPoliciesForDeployment(policies)
		if len(out) != 1 {
			t.Fatalf("expected merged into one policy, got %d", len(out))
		}
		request := out[0].Params["request"].(map[string]interface{})
		headers := request["headers"].([]interface{})
		if len(headers) != 2 {
			t.Errorf("expected merged header list of length 2, got %d", len(headers))
		}
	})

	t.Run("non-mergeable duplicate is overridden by the later policy", func(t *testing.T) {
		policies := []gwmodels.MCPPolicy{
			{Name: "custom-policy", Version: "v1", Params: map[string]interface{}{"max": 10}},
			{Name: "custom-policy", Version: "v1", Params: map[string]interface{}{"max": 99}},
		}

		out := mergeMCPPoliciesForDeployment(policies)
		if len(out) != 1 {
			t.Fatalf("expected one policy, got %d", len(out))
		}
		if out[0].Params["max"] != 99 {
			t.Errorf("expected later policy to override (max=99), got %v", out[0].Params["max"])
		}
	})

	t.Run("policies with distinct identities are kept separate", func(t *testing.T) {
		policies := []gwmodels.MCPPolicy{
			{Name: mcpSetHeadersPolicyName, Version: "v1"},
			{Name: mcpLogMessagePolicyName, Version: "v1"},
		}
		out := mergeMCPPoliciesForDeployment(policies)
		if len(out) != 2 {
			t.Errorf("expected two distinct policies, got %d", len(out))
		}
	})
}

// TestGenerateMCPProxyDeploymentYAML_UpstreamURLPassthrough covers the URL edge
// cases the old normalizer used to special-case: none of them should be
// altered now, only whitespace-trimmed.
func TestGenerateMCPProxyDeploymentYAML_UpstreamURLPassthrough(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "url ending in /mcp is kept as-is", in: "https://host.example.com/api/mcp", want: "https://host.example.com/api/mcp"},
		{name: "trailing slash after /mcp is kept as-is", in: "https://host.example.com/api/mcp/", want: "https://host.example.com/api/mcp/"},
		{name: "non-mcp path untouched", in: "https://host.example.com/api/v1", want: "https://host.example.com/api/v1"},
		{name: "bare host with /mcp kept as-is", in: "https://host.example.com/mcp", want: "https://host.example.com/mcp"},
		{name: "non-url passthrough", in: "not a url", want: "not a url"},
		{name: "trims whitespace", in: "  https://host.example.com/x  ", want: "https://host.example.com/x"},
	}

	service := &MCPProxyService{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proxy := &gwmodels.MCPProxy{
				Handle: "passthrough-proxy",
				Configuration: gwmodels.MCPProxyConfig{
					Name:    "Passthrough Proxy",
					Version: "v1",
					Upstream: gwmodels.UpstreamConfig{
						Main: &gwmodels.UpstreamEndpoint{URL: tt.in},
					},
				},
			}

			yamlStr, err := service.generateMCPProxyDeploymentYAML(proxy, "x", nil)
			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}

			var deployment MCPProxyDeploymentYAML
			if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
				t.Fatalf("failed to unmarshal YAML: %v", err)
			}
			if deployment.Spec.Upstream.URL != tt.want {
				t.Errorf("upstream url = %q, want %q", deployment.Spec.Upstream.URL, tt.want)
			}
		})
	}
}

// TestAppendMCPIdentityAuthPolicies_InvertsScopesToPerToolRules covers the Agent Identity
// policy emission: mcp-auth (pinned issuer + the advertised scope union) plus one mcp-authz
// rule per tool, inverted from the proxy's scope->tools rows.
func TestAppendMCPIdentityAuthPolicies_InvertsScopesToPerToolRules(t *testing.T) {
	sec := identityEnabledSecurity()
	scopes := []gwmodels.MCPProxyScope{
		{Action: "read", Tools: []string{"get_repo", "list_repos"}},
		{Action: "admin", Tools: []string{"delete_repo", "get_repo"}},
	}
	out := appendMCPIdentityAuthPolicies(nil, sec, "gh-proxy", scopes)
	assert.Len(t, out, 2)

	auth := out[0]
	assert.Equal(t, "mcp-auth", auth.Name)
	assert.Equal(t, []interface{}{"ThunderKeyManager"}, auth.Params["issuers"])
	assert.Equal(t, []string{"gh-proxy:admin", "gh-proxy:read"}, auth.Params["requiredScopes"])

	authz := out[1]
	assert.Equal(t, "mcp-authz", authz.Name)
	rules := authz.Params["tools"].([]map[string]interface{})
	assert.Equal(t, []map[string]interface{}{
		{"name": "delete_repo", "requiredScopes": []string{"gh-proxy:admin"}},
		{"name": "get_repo", "requiredScopes": []string{"gh-proxy:admin", "gh-proxy:read"}},
		{"name": "list_repos", "requiredScopes": []string{"gh-proxy:read"}},
	}, rules)
}

func TestAppendMCPIdentityAuthPolicies_NoScopesEmitsAuthOnly(t *testing.T) {
	out := appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "gh-proxy", nil)
	assert.Len(t, out, 1)
	assert.Equal(t, "mcp-auth", out[0].Name)
	_, hasScopes := out[0].Params["requiredScopes"]
	assert.False(t, hasScopes)
}

// A scope covering no tool still belongs in mcp-auth's advertised union — it is a scope
// clients may request — even though it yields no mcp-authz rule to enforce.
func TestAppendMCPIdentityAuthPolicies_ToollessScopeIsAdvertisedButNotEnforced(t *testing.T) {
	scopes := []gwmodels.MCPProxyScope{
		{Action: "read", Tools: []string{"get_repo"}},
		{Action: "audit"},
	}
	out := appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "gh-proxy", scopes)
	assert.Len(t, out, 2)

	assert.Equal(t, []string{"gh-proxy:audit", "gh-proxy:read"}, out[0].Params["requiredScopes"])
	assert.Equal(t, []map[string]interface{}{
		{"name": "get_repo", "requiredScopes": []string{"gh-proxy:read"}},
	}, out[1].Params["tools"])
}

func TestAppendMCPIdentityAuthPolicies_IdentityOffEmitsNothing(t *testing.T) {
	scopes := []gwmodels.MCPProxyScope{{Action: "read", Tools: []string{"get_repo"}}}

	assert.Empty(t, appendMCPIdentityAuthPolicies(nil, nil, "gh-proxy", scopes))

	on := true
	apiKeySec := &gwmodels.SecurityConfig{Enabled: &on, APIKey: &gwmodels.APIKeySecurity{Enabled: &on}}
	assert.Empty(t, appendMCPIdentityAuthPolicies(nil, apiKeySec, "gh-proxy", scopes))

	existing := []gwmodels.MCPPolicy{{Name: "log-message", Version: "v1"}}
	disabledIdentitySec := &gwmodels.SecurityConfig{Enabled: &on, Identity: &gwmodels.IdentitySecurity{Enabled: boolPtr(false)}}
	assert.Equal(t, existing, appendMCPIdentityAuthPolicies(existing, disabledIdentitySec, "gh-proxy", scopes))
}

func TestMCPProxyEnvArtifactHandleUsesFullCompactedEnvironmentUUID(t *testing.T) {
	const proxyHandle = "shared-mcp-proxy"
	const endpointHandle = "primary"
	envID1 := "12345678-0000-0000-0000-000000000001"
	envID2 := "12345678-ffff-ffff-ffff-ffffffffffff"

	handle1 := mcpProxyEnvArtifactHandle(proxyHandle, endpointHandle, envID1)
	handle2 := mcpProxyEnvArtifactHandle(proxyHandle, endpointHandle, envID2)

	if handle1 == handle2 {
		t.Fatalf("expected distinct handles for environments with the same first 8 UUID characters")
	}
	if !strings.HasSuffix(handle1, "-12345678000000000000000000000001") {
		t.Fatalf("expected full compacted UUID suffix, got %q", handle1)
	}
	if !strings.HasSuffix(handle2, "-12345678ffffffffffffffffffffffff") {
		t.Fatalf("expected full compacted UUID suffix, got %q", handle2)
	}
}

func TestMCPProxyEnvArtifactHandleDistinguishesEndpoints(t *testing.T) {
	const proxyHandle = "shared-mcp-proxy"
	envID := "12345678-0000-0000-0000-000000000001"

	handle1 := mcpProxyEnvArtifactHandle(proxyHandle, "primary", envID)
	handle2 := mcpProxyEnvArtifactHandle(proxyHandle, "secondary", envID)

	if handle1 == handle2 {
		t.Fatalf("expected distinct handles for different endpoints in the same environment")
	}
}

// A scope bound to no tools contributes no mcp-authz rule; when it is the only
// scope, mcp-authz is omitted entirely and the endpoint degrades to
// authenticated-only rather than emitting an empty rule set.
func TestAppendMCPIdentityAuthPolicies_ScopeWithNoToolsEmitsAuthOnly(t *testing.T) {
	out := appendMCPIdentityAuthPolicies(nil, identityEnabledSecurity(), "gh-proxy", []gwmodels.MCPProxyScope{
		{Action: "read", Tools: []string{}},
	})
	assert.Len(t, out, 1)
	assert.Equal(t, "mcp-auth", out[0].Name)
	assert.Equal(t, []string{"gh-proxy:read"}, out[0].Params["requiredScopes"])
}

// A proxy that fronts an MCP server renders its gateway settings only, with no upstream: the pull adds the server's.
func TestGenerateMCPProxyDeploymentYAML_FrontingAServerRendersNoUpstream(t *testing.T) {
	server := uuid.NewString()
	proxy := &gwmodels.MCPProxy{Handle: "fronting", MCPServerID: &server, Configuration: gwmodels.MCPProxyConfig{
		Policies: []gwmodels.MCPPolicy{{Name: "log-message", Version: "v1"}},
	}}

	yamlStr, err := (&MCPProxyService{}).generateMCPProxyDeploymentYAML(proxy, "x", nil)
	require.NoError(t, err)
	var deployment MCPProxyDeploymentYAML
	require.NoError(t, yaml.Unmarshal([]byte(yamlStr), &deployment))
	assert.Empty(t, deployment.Spec.Upstream.URL)
	assert.Equal(t, []string{mcpSpecVersionJune2025}, deployment.Spec.SpecVersions)

	_, err = (&MCPProxyService{}).generateMCPProxyDeploymentYAML(&gwmodels.MCPProxy{Handle: "neither"}, "x", nil)
	assert.ErrorContains(t, err, "upstream URL or ref is required", "a proxy fronting no server needs its own upstream")
}

// The pull gives a stored deployment the server's current upstream and MCP versions, and its credential as a header
// merged into the proxy's own set-headers policy.
func TestCompleteMCPProxyDeploymentAddsTheServersUpstream(t *testing.T) {
	stored := MCPProxyDeploymentYAML{
		ApiVersion: apiVersionMCPProxy, Kind: kindMCPProxy, Metadata: DeploymentMetadata{Name: "weather"},
		Spec: MCPProxyDeploymentSpec{
			DisplayName: "Weather", Version: "v1.0", Context: "/weather", SpecVersions: []string{mcpSpecVersionJune2025},
			Policies: []gwmodels.MCPPolicy{{Name: mcpSetHeadersPolicyName, Version: "v1", Params: map[string]interface{}{
				"request": map[string]interface{}{"headers": []interface{}{map[string]interface{}{"name": "X-Trace", "value": "on"}}},
			}}},
		},
	}
	content, err := yaml.Marshal(stored)
	require.NoError(t, err)
	server := modkit.MCPServer{
		Handle: "weather", SpecVersions: []string{"2025-11-25"},
		Upstream: modkit.Upstream{URL: "https://mcp.example.com/mcp", AuthType: "api-key", AuthHeader: "X-Key"},
	}

	out, err := completeMCPProxyDeployment(string(content), server, "secret-1")
	require.NoError(t, err)
	var got MCPProxyDeploymentYAML
	require.NoError(t, yaml.Unmarshal([]byte(out), &got))
	assert.Equal(t, "/weather", got.Spec.Context, "the proxy's own settings stay")
	assert.Equal(t, "https://mcp.example.com/mcp", got.Spec.Upstream.URL)
	assert.Equal(t, []string{"2025-11-25"}, got.Spec.SpecVersions)
	require.Len(t, got.Spec.Policies, 1, "the credential header joins the proxy's set-headers policy")
	headers := got.Spec.Policies[0].Params["request"].(map[string]interface{})["headers"].([]interface{})
	assert.Len(t, headers, 2)
	assert.Contains(t, out, "secret-1")

	server.Upstream.AuthType, server.SpecVersions = "none", nil
	out, err = completeMCPProxyDeployment(string(content), server, "")
	require.NoError(t, err)
	assert.NotContains(t, out, "X-Key", "a server with no credential adds no header")
	assert.Contains(t, out, mcpSpecVersionJune2025, "a server with no versions keeps the default")

	_, err = completeMCPProxyDeployment(string(content), modkit.MCPServer{Handle: "empty"}, "")
	assert.ErrorContains(t, err, "has no upstream")
}
