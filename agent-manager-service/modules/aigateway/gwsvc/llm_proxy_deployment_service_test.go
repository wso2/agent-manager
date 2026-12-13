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
	"testing"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// providerRepoMock returns a repomocks.LLMProviderRepositoryMock whose GetByUUID and
// GetByHandle both resolve to provider/err, matching what generateLLMProxyDeploymentYAML's
// provider resolution needs. Using the generated mock (instead of a hand-written one)
// means it always implements the full LLMProviderRepository interface as it grows.
func providerRepoMock(provider *gwmodels.LLMProvider, err error) *gwrepomocks.LLMProviderRepositoryMock {
	return &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc:   func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) { return provider, err },
		GetByHandleFunc: func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) { return provider, err },
	}
}

// TestGenerateLLMProxyDeploymentYAML_Basic tests basic YAML generation
func TestGenerateLLMProxyDeploymentYAML_Basic(t *testing.T) {
	providerUUID := uuid.New().String()
	providerHandle := "openai-provider"

	mockProvider := &gwmodels.LLMProvider{
		UUID: uuid.MustParse(providerUUID),
		Artifact: &gwmodels.Artifact{
			Handle: providerHandle,
		},
		Configuration: gwmodels.LLMProviderConfig{Handle: providerHandle},
	}

	service := &LLMProxyDeploymentService{
		providerRepo: providerRepoMock(mockProvider, nil),
	}

	proxy := &gwmodels.LLMProxy{
		Handle: "test-proxy",
		Configuration: gwmodels.LLMProxyConfig{
			Name:     "Test Proxy",
			Version:  "1.0.0",
			Provider: providerUUID,
		},
	}

	yamlStr, err := service.generateLLMProxyDeploymentYAML(context.Background(), proxy, "test-org")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if yamlStr == "" {
		t.Fatal("expected non-empty YAML")
	}

	// Parse and validate YAML structure
	var deployment LLMProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	// Validate basic fields
	if deployment.ApiVersion != apiVersionLLMProxy {
		t.Errorf("expected ApiVersion %s, got %s", apiVersionLLMProxy, deployment.ApiVersion)
	}
	if deployment.Kind != kindLLMProxy {
		t.Errorf("expected Kind %s, got %s", kindLLMProxy, deployment.Kind)
	}
	if deployment.Metadata.Name != proxy.Handle {
		t.Errorf("expected metadata.name %s, got %s", proxy.Handle, deployment.Metadata.Name)
	}
	if deployment.Spec.DisplayName != proxy.Configuration.Name {
		t.Errorf("expected displayName %s, got %s", proxy.Configuration.Name, deployment.Spec.DisplayName)
	}
	if deployment.Spec.Provider.ID != providerHandle {
		t.Errorf("expected provider.id %s, got %s", providerHandle, deployment.Spec.Provider.ID)
	}
}

// TestGenerateLLMProxyDeploymentYAML_WithResilience verifies the proxy's own resilience
// config is passed straight through to the deployment YAML, unmodified.
func TestGenerateLLMProxyDeploymentYAML_WithResilience(t *testing.T) {
	providerUUID := uuid.New().String()

	mockProvider := &gwmodels.LLMProvider{
		UUID: uuid.MustParse(providerUUID),
		Artifact: &gwmodels.Artifact{
			Handle: "openai-provider",
		},
		Configuration: gwmodels.LLMProviderConfig{Handle: "openai-provider"},
	}

	service := &LLMProxyDeploymentService{
		providerRepo: providerRepoMock(mockProvider, nil),
	}

	timeout := "15s"
	idleTimeout := "20s"
	proxy := &gwmodels.LLMProxy{
		Handle: "test-proxy",
		Configuration: gwmodels.LLMProxyConfig{
			Name:     "Test Proxy",
			Version:  "1.0.0",
			Provider: providerUUID,
			Resilience: &gwmodels.Resilience{
				Timeout:     &timeout,
				IdleTimeout: &idleTimeout,
			},
		},
	}

	yamlStr, err := service.generateLLMProxyDeploymentYAML(context.Background(), proxy, "test-org")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment LLMProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	if deployment.Spec.Resilience == nil {
		t.Fatal("expected resilience to be set")
	}
	if deployment.Spec.Resilience.Timeout == nil || *deployment.Spec.Resilience.Timeout != "15s" {
		t.Errorf("expected resilience.timeout 15s, got: %+v", deployment.Spec.Resilience.Timeout)
	}
	if deployment.Spec.Resilience.IdleTimeout == nil || *deployment.Spec.Resilience.IdleTimeout != "20s" {
		t.Errorf("expected resilience.idleTimeout 20s, got: %+v", deployment.Spec.Resilience.IdleTimeout)
	}
}

// TestGenerateLLMProxyDeploymentYAML_NoResilienceOmitsField verifies that when the proxy has
// no explicit resilience config, the field is omitted so the gateway applies its own defaults.
func TestGenerateLLMProxyDeploymentYAML_NoResilienceOmitsField(t *testing.T) {
	providerUUID := uuid.New().String()

	mockProvider := &gwmodels.LLMProvider{
		UUID: uuid.MustParse(providerUUID),
		Artifact: &gwmodels.Artifact{
			Handle: "openai-provider",
		},
		Configuration: gwmodels.LLMProviderConfig{Handle: "openai-provider"},
	}

	service := &LLMProxyDeploymentService{
		providerRepo: providerRepoMock(mockProvider, nil),
	}

	proxy := &gwmodels.LLMProxy{
		Handle: "test-proxy",
		Configuration: gwmodels.LLMProxyConfig{
			Name:     "Test Proxy",
			Version:  "1.0.0",
			Provider: providerUUID,
		},
	}

	yamlStr, err := service.generateLLMProxyDeploymentYAML(context.Background(), proxy, "test-org")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment LLMProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	if deployment.Spec.Resilience != nil {
		t.Errorf("expected resilience to be nil (gateway default applies), got: %+v", deployment.Spec.Resilience)
	}
}

// TestGenerateLLMProxyDeploymentYAML_WithContext tests YAML generation with custom context
func TestGenerateLLMProxyDeploymentYAML_WithContext(t *testing.T) {
	providerUUID := uuid.New().String()
	context := "/custom-context"
	vhost := "api.example.com"

	mockProvider := &gwmodels.LLMProvider{
		UUID: uuid.MustParse(providerUUID),
		Artifact: &gwmodels.Artifact{
			Handle: "provider-handle",
		},
		Configuration: gwmodels.LLMProviderConfig{Handle: "provider-handle"},
	}

	service := &LLMProxyDeploymentService{
		providerRepo: providerRepoMock(mockProvider, nil),
	}

	proxy := &gwmodels.LLMProxy{
		Handle: "test-proxy",
		Configuration: gwmodels.LLMProxyConfig{
			Name:     "Test Proxy",
			Version:  "1.0.0",
			Provider: providerUUID,
			Context:  &context,
			Vhost:    &vhost,
		},
	}

	yamlStr, err := service.generateLLMProxyDeploymentYAML(t.Context(), proxy, "test-org")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment LLMProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	if deployment.Spec.Context != context {
		t.Errorf("expected context %s, got %s", context, deployment.Spec.Context)
	}
	if deployment.Spec.VHost != vhost {
		t.Errorf("expected vhost %s, got %s", vhost, deployment.Spec.VHost)
	}
}

// TestGenerateLLMProxyDeploymentYAML_WithSecurityAPIKey tests security to policy conversion
func TestGenerateLLMProxyDeploymentYAML_WithSecurityAPIKey(t *testing.T) {
	providerUUID := uuid.New().String()

	mockProvider := &gwmodels.LLMProvider{
		UUID: uuid.MustParse(providerUUID),
		Artifact: &gwmodels.Artifact{
			Handle: "provider-handle",
		},
		Configuration: gwmodels.LLMProviderConfig{Handle: "provider-handle"},
	}

	service := &LLMProxyDeploymentService{
		providerRepo: providerRepoMock(mockProvider, nil),
	}

	enabled := true
	proxy := &gwmodels.LLMProxy{
		Handle: "test-proxy",
		Configuration: gwmodels.LLMProxyConfig{
			Name:     "Test Proxy",
			Version:  "1.0.0",
			Provider: providerUUID,
			Security: &gwmodels.SecurityConfig{
				Enabled: &enabled,
				APIKey: &gwmodels.APIKeySecurity{
					Enabled: &enabled,
					Key:     "x-api-key",
					In:      "header",
				},
			},
		},
	}

	yamlStr, err := service.generateLLMProxyDeploymentYAML(context.Background(), proxy, "test-org")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment LLMProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	// Security should not be in the spec (converted to policy)
	// Note: The spec doesn't include security field anymore

	// Check that API key auth policy was added
	foundPolicy := false
	for _, policy := range deployment.Spec.Policies {
		if policy.Name == apiKeyAuthPolicyName && policy.Version == apiKeyAuthPolicyVersion {
			foundPolicy = true
			if len(policy.Paths) != 1 {
				t.Errorf("expected 1 path, got %d", len(policy.Paths))
			}
			if policy.Paths[0].Path != "/*" {
				t.Errorf("expected path /*, got %s", policy.Paths[0].Path)
			}
			if len(policy.Paths[0].Methods) != 1 || policy.Paths[0].Methods[0] != "*" {
				t.Errorf("expected methods [*], got %v", policy.Paths[0].Methods)
			}
			// Check params
			if policy.Paths[0].Params["key"] != "x-api-key" {
				t.Errorf("expected param key=x-api-key, got %v", policy.Paths[0].Params["key"])
			}
			if policy.Paths[0].Params["in"] != "header" {
				t.Errorf("expected param in=header, got %v", policy.Paths[0].Params["in"])
			}
		}
	}
	if !foundPolicy {
		t.Error("expected to find api-key-auth policy")
	}
}

// TestGenerateLLMProxyDeploymentYAML_SecurityValidation tests security validation
func TestGenerateLLMProxyDeploymentYAML_SecurityValidation(t *testing.T) {
	providerUUID := uuid.New().String()

	mockProvider := &gwmodels.LLMProvider{
		UUID: uuid.MustParse(providerUUID),
		Artifact: &gwmodels.Artifact{
			Handle: "provider-handle",
		},
		Configuration: gwmodels.LLMProviderConfig{Handle: "provider-handle"},
	}

	service := &LLMProxyDeploymentService{
		providerRepo: providerRepoMock(mockProvider, nil),
	}

	tests := []struct {
		name        string
		security    *gwmodels.SecurityConfig
		expectError bool
		errorMsg    string
	}{
		{
			name: "empty API key",
			security: &gwmodels.SecurityConfig{
				Enabled: boolPtr(true),
				APIKey: &gwmodels.APIKeySecurity{
					Enabled: boolPtr(true),
					Key:     "",
					In:      "header",
				},
			},
			expectError: true,
			errorMsg:    "key is required",
		},
		{
			name: "invalid in parameter",
			security: &gwmodels.SecurityConfig{
				Enabled: boolPtr(true),
				APIKey: &gwmodels.APIKeySecurity{
					Enabled: boolPtr(true),
					Key:     "x-api-key",
					In:      "body",
				},
			},
			expectError: true,
			errorMsg:    "in must be 'header' or 'query'",
		},
		{
			name: "valid header",
			security: &gwmodels.SecurityConfig{
				Enabled: boolPtr(true),
				APIKey: &gwmodels.APIKeySecurity{
					Enabled: boolPtr(true),
					Key:     "x-api-key",
					In:      "header",
				},
			},
			expectError: false,
		},
		{
			name: "valid query",
			security: &gwmodels.SecurityConfig{
				Enabled: boolPtr(true),
				APIKey: &gwmodels.APIKeySecurity{
					Enabled: boolPtr(true),
					Key:     "apiKey",
					In:      "query",
				},
			},
			expectError: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			proxy := &gwmodels.LLMProxy{
				Handle: "test-proxy",
				Configuration: gwmodels.LLMProxyConfig{
					Name:     "Test Proxy",
					Version:  "1.0.0",
					Provider: providerUUID,
					Security: tc.security,
				},
			}

			_, err := service.generateLLMProxyDeploymentYAML(context.Background(), proxy, "test-org")
			if tc.expectError {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tc.errorMsg != "" && !contains(err.Error(), tc.errorMsg) {
					t.Errorf("expected error containing %q, got %q", tc.errorMsg, err.Error())
				}
			} else {
				if err != nil {
					t.Fatalf("expected no error, got: %v", err)
				}
			}
		})
	}
}

// TestGenerateLLMProxyDeploymentYAML_WithPolicies tests policy processing and version normalization
func TestGenerateLLMProxyDeploymentYAML_WithPolicies(t *testing.T) {
	providerUUID := uuid.New().String()

	mockProvider := &gwmodels.LLMProvider{
		UUID: uuid.MustParse(providerUUID),
		Artifact: &gwmodels.Artifact{
			Handle: "provider-handle",
		},
		Configuration: gwmodels.LLMProviderConfig{Handle: "provider-handle"},
	}

	service := &LLMProxyDeploymentService{
		providerRepo: providerRepoMock(mockProvider, nil),
	}

	proxy := &gwmodels.LLMProxy{
		Handle: "test-proxy",
		Configuration: gwmodels.LLMProxyConfig{
			Name:     "Test Proxy",
			Version:  "1.0.0",
			Provider: providerUUID,
			Policies: []gwmodels.LLMPolicy{
				{
					Name:    "rate-limit",
					Version: "1.2.3", // Should be normalized to v1
					Paths: []gwmodels.LLMPolicyPath{
						{
							Path:    "/api/*",
							Methods: []string{"GET", "POST"},
							Params: map[string]interface{}{
								"limit": 100,
							},
						},
					},
				},
				{
					Name:    "custom-policy",
					Version: "v2.0.0", // Should be normalized to v2
					Paths: []gwmodels.LLMPolicyPath{
						{
							Path:    "/*",
							Methods: []string{"*"},
							Params: map[string]interface{}{
								"enabled": true,
							},
						},
					},
				},
			},
		},
	}

	yamlStr, err := service.generateLLMProxyDeploymentYAML(context.Background(), proxy, "test-org")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment LLMProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	if len(deployment.Spec.Policies) != 2 {
		t.Fatalf("expected 2 policies, got %d", len(deployment.Spec.Policies))
	}

	// Check first policy
	policy1 := deployment.Spec.Policies[0]
	if policy1.Name != "rate-limit" {
		t.Errorf("expected policy name rate-limit, got %s", policy1.Name)
	}
	if policy1.Version != "v1" {
		t.Errorf("expected version v1, got %s", policy1.Version)
	}

	// Check second policy
	policy2 := deployment.Spec.Policies[1]
	if policy2.Name != "custom-policy" {
		t.Errorf("expected policy name custom-policy, got %s", policy2.Name)
	}
	if policy2.Version != "v2" {
		t.Errorf("expected version v2, got %s", policy2.Version)
	}
}

// TestGenerateLLMProxyDeploymentYAML_WithUpstreamAuth tests upstream auth handling
func TestGenerateLLMProxyDeploymentYAML_WithUpstreamAuth(t *testing.T) {
	providerUUID := uuid.New().String()

	mockProvider := &gwmodels.LLMProvider{
		UUID: uuid.MustParse(providerUUID),
		Artifact: &gwmodels.Artifact{
			Handle: "provider-handle",
		},
		Configuration: gwmodels.LLMProviderConfig{Handle: "provider-handle"},
	}

	service := &LLMProxyDeploymentService{
		providerRepo: providerRepoMock(mockProvider, nil),
	}

	authType := "bearer"
	header := "Authorization"
	value := "Bearer token123"

	proxy := &gwmodels.LLMProxy{
		Handle: "test-proxy",
		Configuration: gwmodels.LLMProxyConfig{
			Name:     "Test Proxy",
			Version:  "1.0.0",
			Provider: providerUUID,
			UpstreamAuth: &gwmodels.UpstreamAuth{
				Type:   &authType,
				Header: &header,
				Value:  &value,
			},
		},
	}

	yamlStr, err := service.generateLLMProxyDeploymentYAML(context.Background(), proxy, "test-org")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	var deployment LLMProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(yamlStr), &deployment); err != nil {
		t.Fatalf("failed to unmarshal YAML: %v", err)
	}

	if deployment.Spec.Provider.Auth == nil {
		t.Fatal("expected upstream auth to be set")
	}
	if deployment.Spec.Provider.Auth.Type == nil || *deployment.Spec.Provider.Auth.Type != authType {
		t.Errorf("expected auth type %s, got %v", authType, deployment.Spec.Provider.Auth.Type)
	}
	if deployment.Spec.Provider.Auth.Header == nil || *deployment.Spec.Provider.Auth.Header != header {
		t.Errorf("expected auth header %s, got %v", header, deployment.Spec.Provider.Auth.Header)
	}
	if deployment.Spec.Provider.Auth.Value == nil || *deployment.Spec.Provider.Auth.Value != value {
		t.Errorf("expected auth value %s, got %v", value, deployment.Spec.Provider.Auth.Value)
	}
}

// TestGenerateLLMProxyDeploymentYAML_ValidationErrors tests error cases
func TestGenerateLLMProxyDeploymentYAML_ValidationErrors(t *testing.T) {
	providerUUID := uuid.New().String()

	mockProvider := &gwmodels.LLMProvider{
		UUID: uuid.MustParse(providerUUID),
		Artifact: &gwmodels.Artifact{
			Handle: "provider-handle",
		},
		Configuration: gwmodels.LLMProviderConfig{Handle: "provider-handle"},
	}

	tests := []struct {
		name        string
		service     *LLMProxyDeploymentService
		proxy       *gwmodels.LLMProxy
		expectError bool
		errorMsg    string
	}{
		{
			name: "nil proxy",
			service: &LLMProxyDeploymentService{
				providerRepo: providerRepoMock(mockProvider, nil),
			},
			proxy:       nil,
			expectError: true,
			errorMsg:    "proxy is required",
		},
		{
			name: "empty provider",
			service: &LLMProxyDeploymentService{
				providerRepo: providerRepoMock(mockProvider, nil),
			},
			proxy: &gwmodels.LLMProxy{
				Handle: "test-proxy",
				Configuration: gwmodels.LLMProxyConfig{
					Name:     "Test Proxy",
					Version:  "1.0.0",
					Provider: "",
				},
			},
			expectError: true,
		},
		{
			name: "provider not found",
			service: &LLMProxyDeploymentService{
				providerRepo: providerRepoMock(nil, nil),
			},
			proxy: &gwmodels.LLMProxy{
				Handle: "test-proxy",
				Configuration: gwmodels.LLMProxyConfig{
					Name:     "Test Proxy",
					Version:  "1.0.0",
					Provider: providerUUID,
				},
			},
			expectError: true,
		},
		{
			name: "provider fetch error",
			service: &LLMProxyDeploymentService{
				providerRepo: providerRepoMock(nil, errors.New("db error")),
			},
			proxy: &gwmodels.LLMProxy{
				Handle: "test-proxy",
				Configuration: gwmodels.LLMProxyConfig{
					Name:     "Test Proxy",
					Version:  "1.0.0",
					Provider: providerUUID,
				},
			},
			expectError: true,
			errorMsg:    "failed to get provider",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.service.generateLLMProxyDeploymentYAML(context.Background(), tc.proxy, "test-org")
			if tc.expectError {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tc.errorMsg != "" && !contains(err.Error(), tc.errorMsg) {
					t.Errorf("expected error containing %q, got %q", tc.errorMsg, err.Error())
				}
			} else {
				if err != nil {
					t.Fatalf("expected no error, got: %v", err)
				}
			}
		})
	}
}

// Helper function to check if a string contains a substring
func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		(len(s) > 0 && len(substr) > 0 && findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
