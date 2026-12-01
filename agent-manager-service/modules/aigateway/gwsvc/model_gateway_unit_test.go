// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func strp(s string) *string { return &s }

func TestValidateProviderExposure(t *testing.T) {
	tests := []struct {
		name string
		cfg  gwmodels.LLMProviderConfig
		want error
	}{
		{name: "default route", cfg: gwmodels.LLMProviderConfig{Context: strp("/anthropic")}},
		{name: "models only", cfg: gwmodels.LLMProviderConfig{Exposure: "none"}},
		{name: "unknown exposure", cfg: gwmodels.LLMProviderConfig{Exposure: "public"}, want: gwerr.ErrLLMProviderInvalidExposure},
		{name: "reserved context", cfg: gwmodels.LLMProviderConfig{Context: strp("/openai/v1/")}, want: gwerr.ErrModelEndpointReserved},
		{name: "reserved context is fine without a route", cfg: gwmodels.LLMProviderConfig{Exposure: "none", Context: strp("/openai/v1")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateProviderExposure(tt.cfg)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, tt.want) || !errors.Is(err, httpx.ErrInvalidInput) {
				t.Fatalf("error %v, want %v as invalid input", err, tt.want)
			}
		})
	}
}

func TestRenderModelsOnlyProviderHasNoRoute(t *testing.T) {
	enabled := true
	provider := &gwmodels.LLMProvider{
		UUID: uuid.New(), TemplateHandle: "azure-openai",
		Artifact: &gwmodels.Artifact{Handle: "azure-eu"},
		Configuration: gwmodels.LLMProviderConfig{
			Name: "Azure EU", Handle: "azure-eu", Version: "v1.0", Template: "azure-openai", Exposure: "none",
			Context: strp("/azure"), AccessControl: &gwmodels.LLMAccessControl{Mode: "allow_all"},
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{
				URL: "https://contoso.openai.azure.com", APIVersion: "2024-10-21",
			}},
			Security: &gwmodels.SecurityConfig{Enabled: &enabled, APIKey: &gwmodels.APIKeySecurity{Enabled: &enabled, Key: "X-API-Key", In: "header"}},
		},
	}
	out, err := renderLLMProvider(provider)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Spec map[string]interface{} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"context", "vhost", "accessControl", "policies"} {
		if _, ok := doc.Spec[field]; ok {
			t.Errorf("a models-only provider must not render %s:\n%s", field, out)
		}
	}
	if doc.Spec["exposure"] != "none" {
		t.Errorf("exposure not rendered:\n%s", out)
	}
	upstream, _ := doc.Spec["upstream"].(map[string]interface{})
	if upstream["apiVersion"] != "2024-10-21" {
		t.Errorf("upstream.apiVersion not rendered:\n%s", out)
	}
}

func TestRenderRoutedProviderKeepsItsRoute(t *testing.T) {
	provider := &gwmodels.LLMProvider{
		UUID: uuid.New(), TemplateHandle: "openai", Artifact: &gwmodels.Artifact{Handle: "openai-prod"},
		Configuration: gwmodels.LLMProviderConfig{
			Name: "OpenAI", Handle: "openai-prod", Version: "v1.0", Template: "openai", Context: strp("/openai-prod"),
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "https://api.openai.com/v1"}},
		},
	}
	out, err := renderLLMProvider(provider)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "context: /openai-prod") || strings.Contains(out, "exposure:") {
		t.Fatalf("a routed provider renders as before:\n%s", out)
	}
}

func TestRefuseModelsOnly(t *testing.T) {
	if err := refuseModelsOnly(&gwmodels.LLMProvider{Configuration: gwmodels.LLMProviderConfig{Exposure: "none"}}); !errors.Is(err, gwerr.ErrLLMProviderModelsOnly) {
		t.Fatalf("models-only provider: %v", err)
	}
	if err := refuseModelsOnly(&gwmodels.LLMProvider{}); err != nil {
		t.Fatalf("routed provider: %v", err)
	}
}

func TestRoutedSecured(t *testing.T) {
	on := true
	secured := &gwmodels.LLMProvider{TemplateHandle: "openai", Configuration: gwmodels.LLMProviderConfig{
		Template: "openai",
		Security: &gwmodels.SecurityConfig{Enabled: &on, APIKey: &gwmodels.APIKeySecurity{Enabled: &on, Key: "X-API-Key", In: "header"}},
	}}
	if header, ok := routedSecured(secured); !ok || header == "" {
		t.Fatalf("a secured routed provider needs a target credential (header %q)", header)
	}
	modelsOnly := *secured
	modelsOnly.Configuration.Exposure = "none"
	if _, ok := routedSecured(&modelsOnly); ok {
		t.Fatal("a models-only provider is called with its own credential")
	}
	if _, ok := routedSecured(&gwmodels.LLMProvider{}); ok {
		t.Fatal("an open route needs no credential")
	}
}

func TestModelBindingKeyName(t *testing.T) {
	got := modelBindingKeyName("Support Agent", "chat_config", "Development")
	if got != "agent-support-agent-chat-config-development" {
		t.Fatalf("key name %q", got)
	}
	// The gateway accepts 3-63 characters with no repeated separators; a longer name is dropped there unacked.
	a := modelBindingKeyName("customer-support-agent", "primary-llm-configuration", "production-environment")
	b := modelBindingKeyName("customer-support-agent", "primary-llm-configuration", "production-environment-2")
	if len(a) > 63 || len(b) > 63 || a == b {
		t.Fatalf("long names must fit 63 characters and stay distinct: %q (%d), %q (%d)", a, len(a), b, len(b))
	}
	if strings.Contains(a, "--") || strings.HasSuffix(a, "-") {
		t.Fatalf("key name %q has a repeated or trailing separator", a)
	}
	if got := modelBindingKeyName("a--b", "c__d", "e"); got != "agent-a-b-c-d-e" {
		t.Fatalf("repeated separators kept: %q", got)
	}
	if again := modelBindingKeyName("customer-support-agent", "primary-llm-configuration", "production-environment"); again != a {
		t.Fatalf("the name must be stable: %q then %q", a, again)
	}
}

func TestAccessControlAllowsNothing(t *testing.T) {
	tests := []struct {
		name string
		ac   *gwmodels.LLMAccessControl
		want bool
	}{
		{name: "none set renders deny_all", ac: nil, want: true},
		{name: "deny_all without exceptions", ac: &gwmodels.LLMAccessControl{Mode: "deny_all"}, want: true},
		{name: "unknown mode renders deny_all", ac: &gwmodels.LLMAccessControl{Mode: "open"}, want: true},
		{name: "deny_all with an exception", ac: &gwmodels.LLMAccessControl{
			Mode:       "deny_all",
			Exceptions: []gwmodels.RouteException{{Path: "/chat/completions", Methods: []string{"POST"}}},
		}},
		{name: "allow_all", ac: &gwmodels.LLMAccessControl{Mode: "allow_all"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.ac.AllowsNothing(); got != tt.want {
				t.Fatalf("AllowsNothing() = %v, want %v", got, tt.want)
			}
		})
	}
}
