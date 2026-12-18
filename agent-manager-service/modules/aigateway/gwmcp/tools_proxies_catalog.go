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

package gwmcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
)

// The page bounds of the REST LLM proxy and A2A proxy lists.
const (
	proxyListDefaultLimit = 20
	proxyListMaxLimit     = 100
)

type projectListInput struct {
	ProjectName string `json:"project_name"`
	Limit       *int   `json:"limit,omitempty"`
	Offset      *int   `json:"offset,omitempty"`
}

type llmProxyRefInput struct {
	ProjectName string `json:"project_name"`
	ProxyID     string `json:"proxy_id"`
}

type llmProxyDeploymentsInput struct {
	ProjectName string `json:"project_name"`
	ProxyID     string `json:"proxy_id"`
	GatewayID   string `json:"gateway_id,omitempty"`
	Status      string `json:"status,omitempty"`
}

// llmProxyItem is an LLM proxy without its upstream credential: only whether one is configured.
type llmProxyItem struct {
	ID                     string    `json:"id"`
	Name                   string    `json:"name,omitempty"`
	Version                string    `json:"version,omitempty"`
	Description            string    `json:"description,omitempty"`
	Provider               string    `json:"provider"`
	Context                string    `json:"context,omitempty"`
	Vhost                  string    `json:"vhost,omitempty"`
	Status                 string    `json:"status,omitempty"`
	Gateways               []string  `json:"gateways"`
	Guardrails             []string  `json:"guardrails,omitempty"`
	UpstreamAuthConfigured bool      `json:"upstream_auth_configured"`
	CreatedBy              string    `json:"created_by,omitempty"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type listLLMProxiesOutput struct {
	ProjectName string         `json:"project_name"`
	Proxies     []llmProxyItem `json:"proxies"`
	Count       int            `json:"count"`
	Total       int            `json:"total"`
	Limit       int            `json:"limit"`
	Offset      int            `json:"offset"`
}

func projectListSchema(what string) map[string]any {
	return createSchema(map[string]any{
		"project_name": stringProperty("Required. Project to list " + what + " of."),
		"limit":        intProperty(fmt.Sprintf("Optional. Page size, 1 to %d. Default %d.", proxyListMaxLimit, proxyListDefaultLimit)),
		"offset":       intProperty("Optional. Number of entries to skip. Default 0."),
	}, []string{"project_name"})
}

// registerLLMProxyTools registers the project LLM proxy reads, served by REST under ai_gateway:llm_proxy:read.
func (t *Tools) registerLLMProxyTools(reg Registrar) {
	addTool(reg, toolDef{
		Name: "list_llm_proxies",
		Description: "List a project's LLM proxies: the LLM provider each one fronts, its context path, the gateways it runs on and its guardrails. " +
			"Upstream credentials are never returned.",
		InputSchema: projectListSchema("the LLM proxies"),
	}, "", listLLMProxies(t), gwperm.LLMProxyRead)

	addTool(reg, toolDef{
		Name:        "get_llm_proxy",
		Description: "Get one of a project's LLM proxies by `id` from list_llm_proxies. Upstream credentials are never returned.",
		InputSchema: createSchema(map[string]any{
			"project_name": stringProperty("Required. Project the proxy belongs to."),
			"proxy_id":     stringProperty("Required. LLM proxy `id` from list_llm_proxies."),
		}, []string{"project_name", "proxy_id"}),
	}, "", getLLMProxy(t), gwperm.LLMProxyRead)

	addTool(reg, toolDef{
		Name:        "get_llm_proxy_deployments",
		Description: "List an LLM proxy's deployments to gateways, newest first, with each one's status.",
		InputSchema: createSchema(map[string]any{
			"project_name": stringProperty("Required. Project the proxy belongs to."),
			"proxy_id":     stringProperty("Required. LLM proxy `id` from list_llm_proxies."),
			"gateway_id":   stringProperty("Optional. Only deployments to this gateway (`id` from list_gateways)."),
			"status":       stringProperty("Optional. Only deployments with this status: DEPLOYED, UNDEPLOYED or ARCHIVED."),
		}, []string{"project_name", "proxy_id"}),
	}, "", getLLMProxyDeployments(t), gwperm.LLMProxyRead)
}

func requireProject(name string) (string, error) {
	if name = strings.TrimSpace(name); name == "" {
		return "", errors.New("project_name is required. Call list_projects to see valid projects")
	}
	return name, nil
}

func requireLLMProxyRef(projectName, proxyID string) (string, string, error) {
	project, err := requireProject(projectName)
	if err != nil {
		return "", "", err
	}
	if proxyID = strings.TrimSpace(proxyID); proxyID == "" {
		return "", "", errors.New("proxy_id is required. Call list_llm_proxies to see the project's proxies")
	}
	return project, proxyID, nil
}

func listLLMProxies(t *Tools) func(context.Context, projectListInput) (any, error) {
	return func(ctx context.Context, in projectListInput) (any, error) {
		project, err := requireProject(in.ProjectName)
		if err != nil {
			return nil, err
		}
		limit, offset, err := pageOf(in.Limit, in.Offset, proxyListDefaultLimit, proxyListMaxLimit)
		if err != nil {
			return nil, err
		}
		views, total, err := t.LLMProxies.ListLLMProxies(ctx, modkit.OrgID(ctx), project, limit, offset)
		if err != nil {
			return nil, wrapToolError("list_llm_proxies", err)
		}
		out := listLLMProxiesOutput{ProjectName: project, Proxies: make([]llmProxyItem, 0, len(views)), Total: total, Limit: limit, Offset: offset}
		for i := range views {
			if views[i].Proxy != nil {
				out.Proxies = append(out.Proxies, toLLMProxyItem(&views[i]))
			}
		}
		out.Count = len(out.Proxies)
		return out, nil
	}
}

func getLLMProxy(t *Tools) func(context.Context, llmProxyRefInput) (any, error) {
	return func(ctx context.Context, in llmProxyRefInput) (any, error) {
		const toolName = "get_llm_proxy"
		project, proxyID, err := requireLLMProxyRef(in.ProjectName, in.ProxyID)
		if err != nil {
			return nil, err
		}
		view, err := t.LLMProxies.GetLLMProxy(ctx, modkit.OrgID(ctx), project, proxyID)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		if view == nil || view.Proxy == nil {
			return nil, fmt.Errorf("%s: proxy service returned an empty response", toolName)
		}
		return toLLMProxyItem(view), nil
	}
}

func getLLMProxyDeployments(t *Tools) func(context.Context, llmProxyDeploymentsInput) (any, error) {
	return func(ctx context.Context, in llmProxyDeploymentsInput) (any, error) {
		project, proxyID, err := requireLLMProxyRef(in.ProjectName, in.ProxyID)
		if err != nil {
			return nil, err
		}
		deployments, err := t.LLMProxies.GetLLMProxyDeployments(ctx, modkit.OrgID(ctx), project, proxyID, optional(in.GatewayID), optional(in.Status))
		if err != nil {
			return nil, wrapToolError("get_llm_proxy_deployments", err)
		}
		return toDeploymentsOutput(deployments), nil
	}
}

func toLLMProxyItem(v *LLMProxyView) llmProxyItem {
	p := v.Proxy
	id := p.Handle
	if id == "" {
		id = p.UUID.String()
	}
	cfg := p.Configuration
	item := llmProxyItem{
		ID: id, Name: p.Name, Version: p.Version, Description: p.Description, Provider: v.Provider,
		Context: deref(cfg.Context), Vhost: deref(cfg.Vhost), Status: p.Status, Gateways: v.Gateways,
		Guardrails: policyNames(cfg.Policies), CreatedBy: p.CreatedBy, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
		UpstreamAuthConfigured: cfg.UpstreamAuth != nil && cfg.UpstreamAuth.Type != nil && *cfg.UpstreamAuth.Type != "none",
	}
	if item.Gateways == nil {
		item.Gateways = []string{}
	}
	return item
}

// Catalog

type listCatalogInput struct {
	Kind           string `json:"kind,omitempty"`
	Name           string `json:"name,omitempty"`
	EnvironmentID  string `json:"environment_id,omitempty"`
	GatewayHosting string `json:"gateway_hosting,omitempty"`
	Limit          *int   `json:"limit,omitempty"`
	Offset         *int   `json:"offset,omitempty"`
}

type catalogItem struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Version   string    `json:"version"`
	Kind      string    `json:"kind"`
	InCatalog bool      `json:"in_catalog"`
	CreatedAt time.Time `json:"created_at"`
}

type catalogDeploymentItem struct {
	Gateway     string `json:"gateway"`
	Environment string `json:"environment,omitempty"`
	Status      string `json:"status"`
	Vhost       string `json:"vhost,omitempty"`
}

type catalogLLMProviderItem struct {
	catalogItem
	Description    string                  `json:"description,omitempty"`
	Status         string                  `json:"status,omitempty"`
	Template       string                  `json:"template,omitempty"`
	Context        string                  `json:"context,omitempty"`
	Vhost          string                  `json:"vhost,omitempty"`
	Models         []string                `json:"models,omitempty"`
	APIKeyRequired bool                    `json:"api_key_required"`
	Guardrails     []string                `json:"guardrails,omitempty"`
	Deployments    []catalogDeploymentItem `json:"deployments,omitempty"`
}

type listCatalogOutput struct {
	Entries []any `json:"entries"`
	Count   int   `json:"count"`
	Total   int64 `json:"total"`
	Limit   int   `json:"limit"`
	Offset  int   `json:"offset"`
}

var catalogKinds = []string{
	gwmodels.CatalogKindLLMProvider, gwmodels.CatalogKindAgent, gwmodels.CatalogKindMCP,
	gwmodels.CatalogKindMCPProxy, gwmodels.CatalogKindMCPMapping,
}

// registerCatalogTools registers the catalog read, served by REST under ai_gateway:catalog:read.
func (t *Tools) registerCatalogTools(reg Registrar) {
	addTool(reg, toolDef{
		Name: "list_catalog",
		Description: "List what your organization publishes in its catalog: LLM providers, agents, MCP servers and MCP proxies. " +
			"With kind LlmProvider each entry also has its models, whether it needs an API key, its guardrails and the gateways it runs on.",
		InputSchema: createSchema(map[string]any{
			"kind":            stringProperty("Optional. One of " + strings.Join(catalogKinds, ", ") + ". Omit for every kind."),
			"name":            stringProperty("Optional, LlmProvider only. Text to match in the provider's name."),
			"environment_id":  stringProperty("Optional, LlmProvider only. Only providers deployed in this environment (its UUID)."),
			"gateway_hosting": stringProperty("Optional, LlmProvider only. MANAGED or SELF_HOSTED."),
			"limit":           intProperty(fmt.Sprintf("Optional. Page size, %d to %d. Default %d.", gwutil.MinLimit, gwutil.MaxLimit, gwutil.DefaultLimit)),
			"offset":          intProperty("Optional. Number of entries to skip. Default 0."),
		}, nil),
	}, "", listCatalog(t), gwperm.CatalogRead)
}

func listCatalog(t *Tools) func(context.Context, listCatalogInput) (any, error) {
	return func(ctx context.Context, in listCatalogInput) (any, error) {
		const toolName = "list_catalog"
		kind := strings.TrimSpace(in.Kind)
		if kind != "" && !containsString(catalogKinds, kind) {
			return nil, fmt.Errorf("kind must be one of %s", strings.Join(catalogKinds, ", "))
		}
		limit, offset, err := pageOf(in.Limit, in.Offset, gwutil.DefaultLimit, gwutil.MaxLimit)
		if err != nil {
			return nil, err
		}
		ouID := modkit.OrgID(ctx)
		if kind != gwmodels.CatalogKindLLMProvider {
			if in.Name != "" || in.EnvironmentID != "" || in.GatewayHosting != "" {
				return nil, errors.New("name, environment_id and gateway_hosting filter LlmProvider entries only: pass kind LlmProvider")
			}
			entries, total, err := t.Catalog.ListCatalog(ctx, ouID, kind, limit, offset)
			if err != nil {
				return nil, wrapToolError(toolName, err)
			}
			out := listCatalogOutput{Entries: make([]any, 0, len(entries)), Total: total, Limit: limit, Offset: offset}
			for _, e := range entries {
				out.Entries = append(out.Entries, catalogItem{ID: e.Handle, Name: e.Name, Version: e.Version, Kind: e.Kind, InCatalog: e.InCatalog, CreatedAt: e.CreatedAt})
			}
			out.Count = len(out.Entries)
			return out, nil
		}
		filters := &gwmodels.CatalogListFilters{OrganizationName: ouID, Kind: kind, Limit: limit, Offset: offset}
		if filters.Name = strings.TrimSpace(in.Name); len(filters.Name) > 255 {
			return nil, errors.New("name: at most 255 characters")
		}
		if env := strings.TrimSpace(in.EnvironmentID); env != "" {
			if _, err := uuid.Parse(env); err != nil {
				return nil, errors.New("environment_id must be the environment's UUID. Call list_environments to see them")
			}
			filters.EnvironmentUUID = env
		}
		switch hosting := strings.ToUpper(strings.TrimSpace(in.GatewayHosting)); hosting {
		case "":
		case "MANAGED":
			filters.GatewayHosting = gwmodels.GatewayHostingManaged
		case "SELF_HOSTED":
			filters.GatewayHosting = gwmodels.GatewayHostingSelfHosted
		default:
			return nil, errors.New("gateway_hosting must be MANAGED or SELF_HOSTED")
		}
		entries, total, err := t.Catalog.ListCatalogLLMProviders(ctx, filters)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		out := listCatalogOutput{Entries: make([]any, 0, len(entries)), Total: total, Limit: limit, Offset: offset}
		for i := range entries {
			out.Entries = append(out.Entries, toCatalogLLMProviderItem(&entries[i]))
		}
		out.Count = len(out.Entries)
		return out, nil
	}
}

func toCatalogLLMProviderItem(e *gwmodels.CatalogLLMProviderEntry) catalogLLMProviderItem {
	item := catalogLLMProviderItem{
		catalogItem: catalogItem{ID: e.Handle, Name: e.Name, Version: e.Version, Kind: e.Kind, InCatalog: e.InCatalog, CreatedAt: e.CreatedAt},
		Description: e.Description, Status: e.Status, Template: e.Template, Context: deref(e.Context), Vhost: deref(e.VHost),
		Guardrails: e.Policies,
	}
	for _, mp := range e.ModelProviders {
		for _, m := range mp.Models {
			item.Models = append(item.Models, m.ID)
		}
	}
	if s := e.Security; s != nil && s.APIKeyEnabled != nil {
		item.APIKeyRequired = *s.APIKeyEnabled
	}
	for _, d := range e.Deployments {
		item.Deployments = append(item.Deployments, catalogDeploymentItem{
			Gateway: d.GatewayName, Environment: deref(d.EnvironmentName), Status: string(d.Status), Vhost: d.VHost,
		})
	}
	return item
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// A2A proxies

type a2aProxyRefInput struct {
	ProjectName string `json:"project_name"`
	AgentName   string `json:"agent_name"`
}

// a2aProxyItem is an A2A proxy with its upstream auth header shown only as configured or not.
type a2aProxyItem struct {
	AgentName              string    `json:"agent_name"`
	AgentDisplayName       string    `json:"agent_display_name,omitempty"`
	Environment            string    `json:"environment"`
	Status                 string    `json:"status"`
	StatusReason           string    `json:"status_reason,omitempty"`
	GatewayURL             string    `json:"gateway_url,omitempty"`
	UpstreamAuthConfigured bool      `json:"upstream_auth_configured"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type listA2AProxiesOutput struct {
	ProjectName string         `json:"project_name"`
	Proxies     []a2aProxyItem `json:"proxies"`
	Count       int            `json:"count"`
	Total       int            `json:"total"`
	Limit       int            `json:"limit"`
	Offset      int            `json:"offset"`
}

// registerA2AProxyTools registers the A2A proxy reads, served by REST under ai_gateway:a2a_proxy:read.
func (t *Tools) registerA2AProxyTools(reg Registrar) {
	addTool(reg, toolDef{
		Name: "list_a2a_proxies",
		Description: "List a project's A2A proxies in the default environment: the agent each fronts, its status and the gateway URL clients call. " +
			"Upstream credentials are never returned.",
		InputSchema: projectListSchema("the A2A proxies"),
	}, "", listA2AProxies(t), gwperm.A2AProxyRead)

	addTool(reg, toolDef{
		Name:        "get_a2a_proxy",
		Description: "Get the A2A proxy of an agent in the default environment. Upstream credentials are never returned.",
		InputSchema: agentRefSchema(),
	}, "", getA2AProxy(t), gwperm.A2AProxyRead)
}

func listA2AProxies(t *Tools) func(context.Context, projectListInput) (any, error) {
	return func(ctx context.Context, in projectListInput) (any, error) {
		project, err := requireProject(in.ProjectName)
		if err != nil {
			return nil, err
		}
		limit, offset, err := pageOf(in.Limit, in.Offset, proxyListDefaultLimit, proxyListMaxLimit)
		if err != nil {
			return nil, err
		}
		proxies, total, err := t.A2AProxies.ListA2AProxies(ctx, modkit.OrgID(ctx), project, limit, offset)
		if err != nil {
			return nil, wrapToolError("list_a2a_proxies", err)
		}
		out := listA2AProxiesOutput{ProjectName: project, Proxies: make([]a2aProxyItem, 0, len(proxies)), Total: total, Limit: limit, Offset: offset}
		for i := range proxies {
			out.Proxies = append(out.Proxies, toA2AProxyItem(&proxies[i]))
		}
		out.Count = len(out.Proxies)
		return out, nil
	}
}

func getA2AProxy(t *Tools) func(context.Context, a2aProxyRefInput) (any, error) {
	return func(ctx context.Context, in a2aProxyRefInput) (any, error) {
		const toolName = "get_a2a_proxy"
		project, agent, err := requireProjectAgent(in.ProjectName, in.AgentName)
		if err != nil {
			return nil, err
		}
		p, err := t.A2AProxies.GetA2AProxy(ctx, modkit.OrgID(ctx), project, agent)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		if p == nil {
			return nil, fmt.Errorf("%s: proxy service returned an empty response", toolName)
		}
		return toA2AProxyItem(p), nil
	}
}

func toA2AProxyItem(p *gwmodels.A2AProxyStatus) a2aProxyItem {
	return a2aProxyItem{
		AgentName: p.AgentName, AgentDisplayName: p.AgentDisplayName, Environment: gwmodels.DefaultEnvironmentName,
		Status: string(p.Status), StatusReason: p.StatusReason, GatewayURL: p.GatewayURL,
		UpstreamAuthConfigured: p.UpstreamAuthHeader != "", CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}
