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

package llmprovider

import (
	"fmt"
	"net/http"
	"net/url"

	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// CreateLLMProvider creates a core LLM provider in the token's org. It isn't on any gateway until its gateway
// config places it (DeployLLMProvider).
func CreateLLMProvider(g Gomega, client *framework.AMPClient, name string, spec framework.LLMProviderSpec) framework.LLMProviderDocument {
	doc := framework.LLMProviderDocument{
		APIVersion: framework.LLMProviderAPIVersion,
		Kind:       framework.LLMProviderKind,
		Metadata:   framework.DocumentMetadata{Name: name},
		Spec:       spec,
	}
	resp, err := client.Post("/api/v1/llm-providers", doc)
	g.Expect(err).NotTo(HaveOccurred(), "create LLM provider request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 201)

	return framework.DecodeBody[framework.LLMProviderDocument](g, resp)
}

// DeployLLMProvider writes a provider's gateway config, served at /<provider> and placed on the gateways.
//
// The config has the same security and access control the console sends (API-key security enabled + allow-all
// access): without them the provider deploys with zero routes and the proxy that fronts it returns 404.
func DeployLLMProvider(g Gomega, client *framework.AMPClient, providerID string, gateways ...string) framework.LLMProviderGatewayConfig {
	return PutGatewayConfig(g, client, providerID, framework.LLMProviderGatewayConfig{
		Context: "/" + providerID,
		Security: &framework.SecurityConfig{
			Enabled: true,
			APIKey:  &framework.SecurityAPIKey{Enabled: true, Key: "API-Key", In: "header"},
		},
		AccessControl: &framework.LLMAccessControl{Mode: "allow_all", Exceptions: []string{}},
		Gateways:      append([]string{}, gateways...),
	})
}

// CreateAndDeployLLMProvider creates a provider and then places it on the gateways (DeployLLMProvider).
func CreateAndDeployLLMProvider(g Gomega, client *framework.AMPClient, name string, spec framework.LLMProviderSpec, gateways ...string) framework.LLMProviderDocument {
	doc := CreateLLMProvider(g, client, name, spec)
	DeployLLMProvider(g, client, name, gateways...)
	return doc
}

// GetGatewayConfig reads a provider's gateway config.
func GetGatewayConfig(g Gomega, client *framework.AMPClient, providerID string) framework.LLMProviderGatewayConfig {
	return framework.CallJSON[framework.LLMProviderGatewayConfig](g, client, http.MethodGet, gatewayConfigPath(providerID), nil, http.StatusOK)
}

// PutGatewayConfig replaces a provider's gateway config and returns it as saved.
func PutGatewayConfig(g Gomega, client *framework.AMPClient, providerID string, cfg framework.LLMProviderGatewayConfig) framework.LLMProviderGatewayConfig {
	cfg.Warnings = nil
	return framework.CallJSON[framework.LLMProviderGatewayConfig](g, client, http.MethodPut, gatewayConfigPath(providerID), cfg, http.StatusOK)
}

// PlaceLLMProvider changes only where a provider is placed: an empty list undeploys it everywhere.
func PlaceLLMProvider(g Gomega, client *framework.AMPClient, providerID string, gateways []string) framework.LLMProviderGatewayConfig {
	cfg := GetGatewayConfig(g, client, providerID)
	cfg.Gateways = append([]string{}, gateways...)
	return PutGatewayConfig(g, client, providerID, cfg)
}

func gatewayConfigPath(providerID string) string {
	return "/api/v1/llm-providers/" + url.PathEscape(providerID) + "/gateway-config"
}

// GetLLMProvider retrieves an LLM provider by handle.
func GetLLMProvider(g Gomega, client *framework.AMPClient, providerID string) framework.LLMProviderDocument {
	resp, err := client.Get(fmt.Sprintf("/api/v1/llm-providers/%s", providerID))
	g.Expect(err).NotTo(HaveOccurred(), "get LLM provider request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 200)

	return framework.DecodeBody[framework.LLMProviderDocument](g, resp)
}

// DeleteLLMProvider deletes an LLM provider by handle.
func DeleteLLMProvider(g Gomega, client *framework.AMPClient, providerID string) {
	resp, err := client.Delete(fmt.Sprintf("/api/v1/llm-providers/%s", providerID))
	g.Expect(err).NotTo(HaveOccurred(), "delete LLM provider request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, 204)
}
