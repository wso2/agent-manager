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
	neturl "net/url"
	"strings"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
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

	t.registerLLMProviderWriteTools(server, reg)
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
		return handleToolResult(toGetLLMProviderOutput(p), nil)
	}
}

// toGetLLMProviderOutput is what the tools show of a provider: never a credential, and its URLs with what could
// carry one taken out.
func toGetLLMProviderOutput(p *models.LLMProviderResponse) getLLMProviderOutput {
	out := getLLMProviderOutput{llmProviderItem: toLLMProviderItem(p), Description: p.Description}
	if main := p.Upstream.Main; main != nil {
		out.UpstreamURL = redactURL(main.URL)
		out.UpstreamAuth = main.Auth != nil && main.Auth.SecretID != nil
	}
	if sandbox := p.Upstream.Sandbox; sandbox != nil {
		out.SandboxURL = redactURL(sandbox.URL)
	}
	out.ModelProviders = modelProviderItems(p.ModelProviders)
	return out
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

// modelInput is one model a vendor serves, as the REST document's modelProviders[].models[] takes it.
type modelInput struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// modelProviderInput is one vendor and its models, as the REST document's modelProviders[] takes it.
type modelProviderInput struct {
	ID     string       `json:"id"`
	Name   string       `json:"name,omitempty"`
	Models []modelInput `json:"models,omitempty"`
}

// createLLMProviderInput has no credential field: the schema refuses one, and the key is added in the console.
type createLLMProviderInput struct {
	ProviderID     string               `json:"provider_id"`
	DisplayName    string               `json:"display_name"`
	Template       string               `json:"template"`
	Description    string               `json:"description,omitempty"`
	UpstreamURL    string               `json:"upstream_url,omitempty"`
	ModelProviders []modelProviderInput `json:"model_providers,omitempty"`
}

type updateLLMProviderInput struct {
	ProviderID  string  `json:"provider_id"`
	DisplayName *string `json:"display_name,omitempty"`
	Description *string `json:"description,omitempty"`
	UpstreamURL *string `json:"upstream_url,omitempty"`
	// A nil list keeps the stored one; an empty list clears it.
	ModelProviders *[]modelProviderInput `json:"model_providers,omitempty"`
}

// writtenLLMProviderOutput is a created or updated provider, and what is left to do before it can be called.
type writtenLLMProviderOutput struct {
	getLLMProviderOutput
	NextStep string `json:"next_step,omitempty"`
}

type deletedLLMProviderOutput struct {
	ID      string `json:"id"`
	Deleted bool   `json:"deleted"`
}

type listLLMProviderTemplatesInput struct {
	Limit  *int `json:"limit,omitempty"`
	Offset *int `json:"offset,omitempty"`
}

type getLLMProviderTemplateInput struct {
	TemplateID string `json:"template_id"`
}

// llmProviderTemplateItem is what the tools show of a template: its upstream defaults, never a credential.
type llmProviderTemplateItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	BuiltIn     bool   `json:"built_in"`
	EndpointURL string `json:"endpoint_url,omitempty"`
	AuthType    string `json:"auth_type,omitempty"`
	AuthHeader  string `json:"auth_header,omitempty"`
}

type listLLMProviderTemplatesOutput struct {
	Total     int32                     `json:"total"`
	Templates []llmProviderTemplateItem `json:"templates"`
}

type getLLMProviderTemplateOutput struct {
	llmProviderTemplateItem
	OpenAPISpecURL string `json:"openapi_spec_url,omitempty"`
}

func modelProvidersSchema(description string) map[string]any {
	model := createSchema(map[string]any{
		"id":          stringProperty("Required. Model id, as the vendor names it, for example gpt-4o."),
		"name":        stringProperty("Optional. Display name."),
		"description": stringProperty("Optional. What the model is for."),
	}, []string{"id"})
	vendor := createSchema(map[string]any{
		"id":     stringProperty("Required. Vendor id, for example openai."),
		"name":   stringProperty("Optional. Vendor display name."),
		"models": arrayProperty("Optional. The vendor's models the provider serves.", model),
	}, []string{"id"})
	return arrayProperty(description, vendor)
}

func (t *Toolsets) registerLLMProviderWriteTools(server *gomcp.Server, reg *toolRegistry) {
	upstreamURL := "the vendor API's http(s) base URL, without credentials (no user info, key or token query parameter, or fragment)"
	addTool(reg, server, &gomcp.Tool{
		Name: "create_llm_provider",
		Description: "Add an LLM provider to your organization from a template (see list_llm_provider_templates). " +
			"API keys and other credentials are not accepted: a provider whose upstream needs one is created without it, " +
			"and the result says to add the key in the Agent Manager console.",
		Annotations: writeTool(),
		InputSchema: createSchema(map[string]any{
			"provider_id":     stringProperty("Required. Unique id for the provider: lowercase letters, digits and '-'."),
			"display_name":    stringProperty("Required. Human-readable name."),
			"template":        stringProperty("Required. Template id from list_llm_provider_templates, for example openai."),
			"description":     stringProperty("Optional. What the provider is for."),
			"upstream_url":    stringProperty("Optional. " + upstreamURL + "; left out, the template's URL is used."),
			"model_providers": modelProvidersSchema("Optional. The vendors and models the provider serves."),
		}, []string{"provider_id", "display_name", "template"}),
	}, audit.ActionLLMProviderCreate, createLLMProvider(t.LLMProviderToolset, t.LLMProviderTemplateToolset), rbac.LLMProviderCreate)

	addTool(reg, server, &gomcp.Tool{
		Name: "update_llm_provider",
		Description: "Change an LLM provider's display name, description, upstream URL or models. A field left out keeps its " +
			"current value, and the stored credential is kept untouched; credentials cannot be set here. " +
			"The upstream URL of a provider with a stored credential can only be changed in the Agent Manager console.",
		Annotations: writeTool(),
		InputSchema: createSchema(map[string]any{
			"provider_id":     stringProperty("Required. LLM provider id from list_llm_providers."),
			"display_name":    stringProperty("Optional. New display name."),
			"description":     stringProperty("Optional. New description; an empty string clears it."),
			"upstream_url":    stringProperty("Optional. New " + upstreamURL + "."),
			"model_providers": modelProvidersSchema("Optional. Replaces the vendors and models the provider serves; an empty list clears them."),
		}, []string{"provider_id"}),
	}, audit.ActionLLMProviderUpdate, updateLLMProvider(t.LLMProviderToolset, t.LLMProviderTemplateToolset), rbac.LLMProviderUpdate)

	addTool(reg, server, &gomcp.Tool{
		Name: "delete_llm_provider",
		Description: "Delete an LLM provider and its stored credential. Refused while something still uses it, " +
			"for example an agent it is attached to. This cannot be undone.",
		Annotations: destructiveTool(),
		InputSchema: createSchema(map[string]any{
			"provider_id": stringProperty("Required. LLM provider id from list_llm_providers."),
		}, []string{"provider_id"}),
	}, routeAction("DELETE /llm-providers/{providerId}", rbac.LLMProviderDelete), deleteLLMProvider(t.LLMProviderToolset), rbac.LLMProviderDelete)
}

func (t *Toolsets) registerLLMProviderTemplateTools(server *gomcp.Server, reg *toolRegistry) {
	addTool(reg, server, &gomcp.Tool{
		Name: "list_llm_provider_templates",
		Description: "List the LLM provider templates: the built-in ones, then your organization's. A template is a model " +
			"vendor's defaults (upstream URL, how it authenticates). Use a template's `id` as the `template` of create_llm_provider.",
		Annotations: readOnlyTool(),
		InputSchema: createSchema(map[string]any{
			"limit":  intProperty(fmt.Sprintf("Optional. Max templates to return (default %d, min %d, max %d).", utils.DefaultLimit, utils.MinLimit, utils.MaxLimit)),
			"offset": intProperty(fmt.Sprintf("Optional. Pagination offset (default %d, min %d).", utils.DefaultOffset, utils.MinOffset)),
		}, nil),
	}, actionLLMProviderTemplateRead, listLLMProviderTemplates(t.LLMProviderTemplateToolset), rbac.LLMProviderTemplateRead)

	addTool(reg, server, &gomcp.Tool{
		Name:        "get_llm_provider_template",
		Description: "Get one LLM provider template's details: its default upstream URL and how a provider on it authenticates.",
		Annotations: readOnlyTool(),
		InputSchema: createSchema(map[string]any{
			"template_id": stringProperty("Required. Template id from list_llm_provider_templates."),
		}, []string{"template_id"}),
	}, actionLLMProviderTemplateRead, getLLMProviderTemplate(t.LLMProviderTemplateToolset), rbac.LLMProviderTemplateRead)
}

// actionLLMProviderTemplateRead is the action the template reads record, the one their routes' permission derives.
const actionLLMProviderTemplateRead = audit.Action(rbac.LLMProviderTemplateRead)

// requireLLMUpstreamURL is the trimmed URL, refused unless it is an absolute http(s) URL that carries nothing that
// could be a credential: this surface never takes one, and a URL is stored and shown as given.
func requireLLMUpstreamURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("upstream_url cannot be empty")
	}
	if urlCarriesCredential(raw) {
		return "", fmt.Errorf("upstream_url must not carry credentials (user info, a key or token query parameter, or a fragment). " +
			"Add the provider's API key in the Agent Manager console")
	}
	u, err := neturl.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("upstream_url must be an absolute http(s) URL")
	}
	return raw, nil
}

// modelProvidersJSON is the vendors and models as the REST document stores them; nil for none.
func modelProvidersJSON(in []modelProviderInput) (json.RawMessage, error) {
	if len(in) == 0 {
		return nil, nil
	}
	doc := make([]apiv2.LLMModelProvider, 0, len(in))
	for i, mp := range in {
		id := strings.TrimSpace(mp.ID)
		if id == "" {
			return nil, fmt.Errorf("model_providers[%d].id is required", i)
		}
		vendor := apiv2.LLMModelProvider{Id: id, Name: optionalString(mp.Name)}
		for j, m := range mp.Models {
			mid := strings.TrimSpace(m.ID)
			if mid == "" {
				return nil, fmt.Errorf("model_providers[%d].models[%d].id is required", i, j)
			}
			vendor.Models = append(vendor.Models, apiv2.LLMModel{Id: mid, Name: optionalString(m.Name), Description: optionalString(m.Description)})
		}
		doc = append(doc, vendor)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("model_providers: %w", err)
	}
	return raw, nil
}

// optionalString is nil for a blank string, else the trimmed string.
func optionalString(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

// toWrittenLLMProviderOutput is the provider as get_llm_provider shows it, with a next step when its upstream takes
// a key it does not have yet.
func toWrittenLLMProviderOutput(p *models.LLMProviderResponse) writtenLLMProviderOutput {
	out := writtenLLMProviderOutput{getLLMProviderOutput: toGetLLMProviderOutput(p)}
	if main := p.Upstream.Main; main != nil && main.Auth != nil && main.Auth.Type != "none" && main.Auth.SecretID == nil {
		out.NextStep = "The provider has no API key for its upstream yet, so calls through it will be refused by the vendor. " +
			"Add the key to this provider in the Agent Manager console; MCP tools never take credentials."
	}
	return out
}

// templateUpstreamURL is the upstream URL the template gives a provider that brings none, refused as an upstream_url
// given here would be: the service would otherwise store it unchecked. Empty when the template gives none. The URL
// is never quoted in a refusal.
func templateUpstreamURL(ctx context.Context, templates LLMProviderTemplateToolsetHandler, toolName, ouID, template string) (string, error) {
	if templates == nil {
		return "", fmt.Errorf("%s: give upstream_url: the template's default URL cannot be checked here", toolName)
	}
	t, err := templates.GetLLMProviderTemplate(ctx, ouID, template)
	if err != nil {
		return "", wrapToolError(toolName, err)
	}
	if t == nil || t.Metadata == nil || strings.TrimSpace(t.Metadata.EndpointURL) == "" {
		return "", nil
	}
	url, err := requireLLMUpstreamURL(t.Metadata.EndpointURL)
	if err != nil {
		return "", fmt.Errorf("%s: the default upstream URL of template %q is not an absolute http(s) URL, or carries what could be a credential, "+
			"so it cannot be used here. Give upstream_url, or create the provider in the Agent Manager console", toolName, template)
	}
	return url, nil
}

func createLLMProvider(handler LLMProviderToolsetHandler, templates LLMProviderTemplateToolsetHandler) func(context.Context, *gomcp.CallToolRequest, createLLMProviderInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input createLLMProviderInput) (*gomcp.CallToolResult, any, error) {
		handle := strings.TrimSpace(input.ProviderID)
		if err := utils.ValidateResourceName(handle, "LLM provider"); err != nil {
			return nil, nil, fmt.Errorf("invalid provider_id: %w", err)
		}
		displayName := strings.TrimSpace(input.DisplayName)
		if displayName == "" {
			return nil, nil, fmt.Errorf("display_name is required")
		}
		template := strings.TrimSpace(input.Template)
		if template == "" {
			return nil, nil, fmt.Errorf("template is required. Call list_llm_provider_templates to see valid templates")
		}
		in := repositories.LLMProviderInput{
			Handle: handle, DisplayName: displayName, Description: strings.TrimSpace(input.Description), Template: template,
		}
		ouID := resolveOUID(ctx)
		url := input.UpstreamURL
		if url == "" {
			// The template's URL is checked here and sent as the provider's own, so what is stored is what was
			// checked, even if the template changes meanwhile.
			var err error
			if url, err = templateUpstreamURL(ctx, templates, "create_llm_provider", ouID, template); err != nil {
				return nil, nil, err
			}
		}
		if url != "" {
			url, err := requireLLMUpstreamURL(url)
			if err != nil {
				return nil, nil, err
			}
			in.Upstream.Main = &models.LLMProviderEndpoint{URL: url}
		}
		raw, err := modelProvidersJSON(input.ModelProviders)
		if err != nil {
			return nil, nil, err
		}
		in.ModelProviders = raw
		// The service fills the template's auth block with no value, so no credential is stored, and sets the
		// creator from the token, as for the REST create.
		p, err := handler.CreateLLMProvider(ctx, ouID, in)
		if err != nil {
			return nil, nil, wrapToolError("create_llm_provider", err)
		}
		if p == nil {
			return nil, nil, fmt.Errorf("create_llm_provider: provider service returned an empty response")
		}
		return handleToolResult(toWrittenLLMProviderOutput(p), nil)
	}
}

// copyLLMEndpoint is e with its auth copied without a value, which keeps the stored credential on save.
func copyLLMEndpoint(e *models.LLMProviderEndpoint) *models.LLMProviderEndpoint {
	if e == nil {
		return nil
	}
	out := &models.LLMProviderEndpoint{URL: e.URL, Ref: e.Ref}
	if a := e.Auth; a != nil {
		out.Auth = &models.LLMProviderEndpointAuth{Type: a.Type, Header: a.Header, SecretID: a.SecretID}
	}
	return out
}

func updateLLMProvider(handler LLMProviderToolsetHandler, templates LLMProviderTemplateToolsetHandler) func(context.Context, *gomcp.CallToolRequest, updateLLMProviderInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input updateLLMProviderInput) (*gomcp.CallToolResult, any, error) {
		providerID := strings.TrimSpace(input.ProviderID)
		if providerID == "" {
			return nil, nil, fmt.Errorf("provider_id is required. Call list_llm_providers to see valid providers")
		}
		if input.DisplayName == nil && input.Description == nil && input.UpstreamURL == nil && input.ModelProviders == nil {
			return nil, nil, fmt.Errorf("give display_name, description, upstream_url or model_providers to change")
		}
		ouID := resolveOUID(ctx)
		// The update replaces the whole provider (an endpoint without an auth block loses its credential), so it
		// starts from the stored one. Its auth goes back as stored, with no value, which keeps the credential.
		stored, err := handler.GetLLMProvider(ctx, ouID, providerID)
		if err != nil {
			return nil, nil, wrapToolError("update_llm_provider", err)
		}
		if stored == nil {
			return nil, nil, fmt.Errorf("update_llm_provider: provider service returned an empty response")
		}
		in := repositories.LLMProviderInput{
			Handle: stored.Handle, DisplayName: stored.DisplayName, Description: stored.Description, Template: stored.Template,
			Upstream: models.LLMProviderUpstream{
				Main: copyLLMEndpoint(stored.Upstream.Main), Sandbox: copyLLMEndpoint(stored.Upstream.Sandbox),
			},
			ModelProviders: stored.ModelProviders, OpenAPI: stored.OpenAPI,
			// Built from this read, so applied only if the provider has not changed since: the repository compares
			// the revision when it locks the row, and refuses a stale one, credential check included.
			ExpectedUpdatedAt: stored.UpdatedAt,
		}
		if input.DisplayName != nil {
			in.DisplayName = strings.TrimSpace(*input.DisplayName)
			if in.DisplayName == "" {
				return nil, nil, fmt.Errorf("display_name cannot be empty")
			}
		}
		if input.Description != nil {
			in.Description = strings.TrimSpace(*input.Description)
		}
		if input.UpstreamURL != nil {
			url, err := requireLLMUpstreamURL(*input.UpstreamURL)
			if err != nil {
				return nil, nil, err
			}
			main := in.Upstream.Main
			if main == nil || main.URL != url {
				// The stored credential would be sent to the new URL, so only the console, where the key can be
				// re-entered, may move it.
				if main != nil && main.Auth != nil && main.Auth.SecretID != nil {
					return nil, nil, fmt.Errorf("update_llm_provider: this provider has a stored credential, which would be sent to the new URL. " +
						"Change its upstream URL in the Agent Manager console")
				}
				if main == nil {
					main = &models.LLMProviderEndpoint{}
					in.Upstream.Main = main
				}
				main.URL, main.Ref = url, ""
			}
		}
		if input.ModelProviders != nil {
			raw, err := modelProvidersJSON(*input.ModelProviders)
			if err != nil {
				return nil, nil, err
			}
			in.ModelProviders = raw
		}
		// A provider with no upstream would take its template's URL in the service, unchecked; it is checked here.
		if main := in.Upstream.Main; main == nil || (main.URL == "" && main.Ref == "") {
			url, err := templateUpstreamURL(ctx, templates, "update_llm_provider", ouID, in.Template)
			if err != nil {
				return nil, nil, err
			}
			if url != "" {
				if main == nil {
					main = &models.LLMProviderEndpoint{}
					in.Upstream.Main = main
				}
				main.URL = url
			}
		}
		// The REST update sets no creator either: the repository keeps the stored one.
		p, err := handler.UpdateLLMProvider(ctx, ouID, in)
		if err != nil {
			return nil, nil, wrapToolError("update_llm_provider", err)
		}
		if p == nil {
			return nil, nil, fmt.Errorf("update_llm_provider: provider service returned an empty response")
		}
		return handleToolResult(toWrittenLLMProviderOutput(p), nil)
	}
}

func deleteLLMProvider(handler LLMProviderToolsetHandler) func(context.Context, *gomcp.CallToolRequest, getLLMProviderInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input getLLMProviderInput) (*gomcp.CallToolResult, any, error) {
		providerID := strings.TrimSpace(input.ProviderID)
		if providerID == "" {
			return nil, nil, fmt.Errorf("provider_id is required. Call list_llm_providers to see valid providers")
		}
		if err := handler.DeleteLLMProvider(ctx, resolveOUID(ctx), providerID); err != nil {
			return nil, nil, wrapToolError("delete_llm_provider", err)
		}
		return handleToolResult(deletedLLMProviderOutput{ID: providerID, Deleted: true}, nil)
	}
}

func toLLMProviderTemplateItem(t *models.LLMProviderTemplateResponse) llmProviderTemplateItem {
	item := llmProviderTemplateItem{ID: t.Handle, Name: t.DisplayName, Description: t.Description, BuiltIn: t.BuiltIn}
	if m := t.Metadata; m != nil {
		item.EndpointURL = redactURL(m.EndpointURL)
		if m.Auth != nil {
			item.AuthType, item.AuthHeader = m.Auth.Type, m.Auth.Header
		}
	}
	return item
}

func listLLMProviderTemplates(handler LLMProviderTemplateToolsetHandler) func(context.Context, *gomcp.CallToolRequest, listLLMProviderTemplatesInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input listLLMProviderTemplatesInput) (*gomcp.CallToolResult, any, error) {
		limit, offset, err := resolvePagination(input.Limit, input.Offset)
		if err != nil {
			return nil, nil, err
		}
		templates, total, err := handler.ListLLMProviderTemplates(ctx, resolveOUID(ctx), int32(limit), int32(offset))
		if err != nil {
			return nil, nil, wrapToolError("list_llm_provider_templates", err)
		}
		items := make([]llmProviderTemplateItem, 0, len(templates))
		for _, x := range templates {
			if x != nil {
				items = append(items, toLLMProviderTemplateItem(x))
			}
		}
		return handleToolResult(listLLMProviderTemplatesOutput{Total: total, Templates: items}, nil)
	}
}

func getLLMProviderTemplate(handler LLMProviderTemplateToolsetHandler) func(context.Context, *gomcp.CallToolRequest, getLLMProviderTemplateInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input getLLMProviderTemplateInput) (*gomcp.CallToolResult, any, error) {
		templateID := strings.TrimSpace(input.TemplateID)
		if templateID == "" {
			return nil, nil, fmt.Errorf("template_id is required. Call list_llm_provider_templates to see valid templates")
		}
		x, err := handler.GetLLMProviderTemplate(ctx, resolveOUID(ctx), templateID)
		if err != nil {
			return nil, nil, wrapToolError("get_llm_provider_template", err)
		}
		if x == nil {
			return nil, nil, fmt.Errorf("get_llm_provider_template: template service returned an empty response")
		}
		out := getLLMProviderTemplateOutput{llmProviderTemplateItem: toLLMProviderTemplateItem(x)}
		if x.Metadata != nil {
			out.OpenAPISpecURL = redactURL(x.Metadata.OpenapiSpecURL)
		}
		return handleToolResult(out, nil)
	}
}
