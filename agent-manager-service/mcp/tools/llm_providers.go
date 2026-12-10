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

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

type listLLMProvidersInput struct {
	Limit  *int `json:"limit,omitempty"`
	Offset *int `json:"offset,omitempty"`
}

type getLLMProviderInput struct {
	ProviderID string `json:"provider_id"`
}

// llmProviderItem carries the provider's id, its handle.
type llmProviderItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Template string `json:"template"`
}

type listLLMProvidersOutput struct {
	Total     int32             `json:"total"`
	Providers []llmProviderItem `json:"providers"`
}

type modelProviderItem struct {
	ID     string   `json:"id"`
	Name   string   `json:"name,omitempty"`
	Models []string `json:"models,omitempty"`
}

type getLLMProviderOutput struct {
	llmProviderItem
	Description string `json:"description,omitempty"`
	// Only the URL with what could carry a credential taken out, and whether a credential is set.
	UpstreamURL    string              `json:"upstream_url,omitempty"`
	UpstreamAuth   bool                `json:"upstream_auth_configured"`
	SandboxURL     string              `json:"sandbox_url,omitempty"`
	ModelProviders []modelProviderItem `json:"model_providers,omitempty"`
}

func (t *Toolsets) registerLLMProviderTools(server *gomcp.Server, reg *toolRegistry) {
	addTool(reg, server, &gomcp.Tool{
		Name: "list_llm_providers",
		Description: "List the LLM providers of your organization. " +
			"An LLM provider is an organization's connection to a model vendor, for example OpenAI. " +
			"Use a provider's `id` as the `provider_id` of get_llm_provider and attach_llm_provider_to_agent.",
		InputSchema: createSchema(map[string]any{
			"limit":  intProperty(fmt.Sprintf("Optional. Max providers to return (default %d, min %d, max %d).", utils.DefaultLimit, utils.MinLimit, utils.MaxLimit)),
			"offset": intProperty(fmt.Sprintf("Optional. Pagination offset (default %d, min %d).", utils.DefaultOffset, utils.MinOffset)),
		}, nil),
	}, audit.ActionLLMProviderRead, listLLMProviders(t.LLMProviderToolset), rbac.LLMProviderRead)

	addTool(reg, server, &gomcp.Tool{
		Name: "get_llm_provider",
		Description: "Get one LLM provider's details: its template, upstream URL, whether a credential is set, " +
			"and the models it serves. Credentials are never returned.",
		InputSchema: createSchema(map[string]any{
			"provider_id": stringProperty("Required. LLM provider id from list_llm_providers."),
		}, []string{"provider_id"}),
	}, audit.ActionLLMProviderRead, getLLMProvider(t.LLMProviderToolset), rbac.LLMProviderRead)
}

func toLLMProviderItem(p *models.LLMProviderResponse) llmProviderItem {
	return llmProviderItem{ID: p.Handle, Name: p.DisplayName, Template: p.Template}
}

func listLLMProviders(handler LLMProviderToolsetHandler) func(context.Context, *gomcp.CallToolRequest, listLLMProvidersInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input listLLMProvidersInput) (*gomcp.CallToolResult, any, error) {
		limit, offset, err := resolvePagination(input.Limit, input.Offset)
		if err != nil {
			return nil, nil, err
		}
		providers, total, err := handler.ListLLMProviders(ctx, resolveOUID(ctx), int32(limit), int32(offset))
		if err != nil {
			return nil, nil, wrapToolError("list_llm_providers", err)
		}
		items := make([]llmProviderItem, 0, len(providers))
		for _, p := range providers {
			if p != nil {
				items = append(items, toLLMProviderItem(p))
			}
		}
		return handleToolResult(listLLMProvidersOutput{Total: total, Providers: items}, nil)
	}
}

func getLLMProvider(handler LLMProviderToolsetHandler) func(context.Context, *gomcp.CallToolRequest, getLLMProviderInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input getLLMProviderInput) (*gomcp.CallToolResult, any, error) {
		providerID := strings.TrimSpace(input.ProviderID)
		if providerID == "" {
			return nil, nil, fmt.Errorf("provider_id is required. Call list_llm_providers to see valid providers")
		}
		p, err := handler.GetLLMProvider(ctx, resolveOUID(ctx), providerID)
		if err != nil {
			return nil, nil, wrapToolError("get_llm_provider", err)
		}
		if p == nil {
			return nil, nil, fmt.Errorf("get_llm_provider: provider service returned an empty response")
		}
		out := getLLMProviderOutput{llmProviderItem: toLLMProviderItem(p), Description: p.Description}
		if main := p.Upstream.Main; main != nil {
			out.UpstreamURL = redactURL(main.URL)
			out.UpstreamAuth = main.Auth != nil && main.Auth.SecretID != nil
		}
		if sandbox := p.Upstream.Sandbox; sandbox != nil {
			out.SandboxURL = redactURL(sandbox.URL)
		}
		out.ModelProviders = modelProviderItems(p.ModelProviders)
		return handleToolResult(out, nil)
	}
}

// modelProviderItems lists the vendors and models a provider serves, from its model list as the API stores it.
func modelProviderItems(raw json.RawMessage) []modelProviderItem {
	if len(raw) == 0 {
		return nil
	}
	var stored []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &stored) != nil {
		return nil
	}
	out := make([]modelProviderItem, 0, len(stored))
	for _, mp := range stored {
		item := modelProviderItem{ID: mp.ID, Name: mp.Name}
		for _, m := range mp.Models {
			item.Models = append(item.Models, m.ID)
		}
		out = append(out, item)
	}
	return out
}
