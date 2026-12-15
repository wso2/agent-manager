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

// Package clillmprovider holds amctl llm-provider commands as thin,
// assertion-backed operations over the amctl harness, mirroring
// operations/llmprovider (HTTP).
package clillmprovider

import (
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework/amctl"
)

// LLMProvider is the subset of the CLI's llm-provider document we assert on.
type LLMProvider struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		DisplayName string `json:"displayName"`
		Template    string `json:"template"`
	} `json:"spec"`
	// GatewayConfig is set when create placed the provider on gateways, in a second call.
	GatewayConfig *GatewayConfig `json:"gatewayConfig,omitempty"`
}

// GatewayConfig is the subset of a provider's gateway config we assert on: the data of
// `amctl llm-provider deploy --json`.
type GatewayConfig struct {
	Context  string   `json:"context"`
	Gateways []string `json:"gateways"`
}

// LLMProviderList is the data shape of `amctl llm-provider list --json`.
type LLMProviderList struct {
	List []LLMProvider `json:"list"`
}

// DeleteResult is the data shape of `amctl llm-provider delete --json`.
type DeleteResult struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

// CreateLLMProvider runs `amctl llm-provider create` with no upstream or API key,
// so the CLI defers to the template. With gateways (names) it deploys the provider
// to them in a second call; without, the provider is in the core only.
func CreateLLMProvider(g Gomega, h *amctl.Harness, org, id, displayName, template string, gateways ...string) LLMProvider {
	args := []string{
		"llm-provider", "create", id,
		"--display-name", displayName,
		"--template", template,
		"--org", org,
		"--json",
	}
	for _, gw := range gateways {
		args = append(args, "--gateways", gw)
	}
	return amctl.DecodeData[LLMProvider](g, h.Run(args...))
}

// DeployLLMProvider runs `amctl llm-provider deploy`: the provider's placement becomes
// gateways, and with none it is undeployed from every gateway.
func DeployLLMProvider(g Gomega, h *amctl.Harness, id string, gateways ...string) GatewayConfig {
	args := []string{"llm-provider", "deploy", id, "--json"}
	if len(gateways) == 0 {
		args = append(args, "--none")
	}
	for _, gw := range gateways {
		args = append(args, "--gateways", gw)
	}
	return amctl.DecodeData[GatewayConfig](g, h.Run(args...))
}

// ListLLMProviders runs `amctl llm-provider list` and returns the provider list.
func ListLLMProviders(g Gomega, h *amctl.Harness, org string) LLMProviderList {
	return amctl.DecodeData[LLMProviderList](g, h.Run(
		"llm-provider", "list", "--org", org, "--json",
	))
}

// DeleteLLMProvider runs `amctl llm-provider delete --yes` and returns the result.
func DeleteLLMProvider(g Gomega, h *amctl.Harness, org, id string) DeleteResult {
	return amctl.DecodeData[DeleteResult](g, h.Run(
		"llm-provider", "delete", id, "--org", org, "--yes", "--json",
	))
}

// Ids returns the provider ids in the list, for membership assertions.
func (l LLMProviderList) Ids() []string {
	ids := make([]string, 0, len(l.List))
	for _, p := range l.List {
		ids = append(ids, p.Metadata.Name)
	}
	return ids
}
