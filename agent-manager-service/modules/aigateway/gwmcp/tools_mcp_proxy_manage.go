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
	"sort"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// The REST MCP proxy writes record these actions.
var (
	mcpProxyCreateAction = auditAction("mcp_proxy:create")
	mcpProxyUpdateAction = auditAction("mcp_proxy:update")
	mcpProxyDeleteAction = auditAction("mcp_proxy:delete")
)

type listMCPPoliciesInput struct {
	ProxyID string `json:"proxy_id,omitempty"`
	Name    string `json:"name,omitempty"`
}

type mcpPolicyInput struct {
	Name    string         `json:"name"`
	Version string         `json:"version"`
	Params  map[string]any `json:"params,omitempty"`
}

// createMCPProxyInput takes no upstream credential: a URL proxy whose upstream needs one is created in the console.
type createMCPProxyInput struct {
	Name        string           `json:"name"`
	DisplayName string           `json:"display_name"`
	Version     string           `json:"version"`
	Description string           `json:"description,omitempty"`
	Context     string           `json:"context,omitempty"`
	MCPServer   string           `json:"mcp_server,omitempty"`
	UpstreamURL string           `json:"upstream_url,omitempty"`
	ProjectName string           `json:"project_name,omitempty"`
	Gateways    []string         `json:"gateways,omitempty"`
	InCatalog   *bool            `json:"in_catalog,omitempty"`
	Policies    []mcpPolicyInput `json:"policies,omitempty"`
}

// updateMCPProxyInput changes non-credential fields only; the upstream and its credential are kept.
type updateMCPProxyInput struct {
	ProxyID     string            `json:"proxy_id"`
	DisplayName *string           `json:"display_name,omitempty"`
	Description *string           `json:"description,omitempty"`
	Version     *string           `json:"version,omitempty"`
	InCatalog   *bool             `json:"in_catalog,omitempty"`
	Gateways    *[]string         `json:"gateways,omitempty"`
	Policies    *[]mcpPolicyInput `json:"policies,omitempty"`
}

type mcpProxyRefInput struct {
	ProxyID string `json:"proxy_id"`
}

type mcpProxyIssuerRefInput struct {
	ProxyID  string `json:"proxy_id"`
	IssuerID string `json:"issuer_id"`
}

type listMCPPoliciesOutput struct {
	Policies          []guardrailItem `json:"policies"`
	Total             int             `json:"total"`
	AvailabilityKnown bool            `json:"availability_known"`
	Note              string          `json:"note,omitempty"`
}

// mcpProxySummary is a proxy as written: its upstream URL but never the upstream credential, only whether one is
// stored.
type mcpProxySummary struct {
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	Version                string   `json:"version"`
	Description            string   `json:"description,omitempty"`
	Context                string   `json:"context,omitempty"`
	ProjectName            string   `json:"project_name,omitempty"`
	MCPServer              string   `json:"mcp_server,omitempty"`
	UpstreamURL            string   `json:"upstream_url,omitempty"`
	UpstreamAuthConfigured bool     `json:"upstream_auth_configured"`
	InCatalog              bool     `json:"in_catalog"`
	Gateways               []string `json:"gateways"`
	Policies               []string `json:"policies,omitempty"`
}

type deleteMCPProxyOutput struct {
	ID      string `json:"id"`
	Deleted bool   `json:"deleted"`
}

type mcpProxyScopeItem struct {
	Action      string   `json:"action"`
	Description string   `json:"description,omitempty"`
	Tools       []string `json:"tools"`
}

type mcpProxyScopesOutput struct {
	ProxyID string              `json:"proxy_id"`
	Scopes  []mcpProxyScopeItem `json:"scopes"`
	Count   int                 `json:"count"`
}

type mcpIssuerRuleItem struct {
	Tool   string                  `json:"tool"`
	Claims []gwmodels.MCPToolClaim `json:"claims"`
}

type mcpIssuerAudienceItem struct {
	Environment string `json:"environment"`
	Audience    string `json:"audience"`
}

type mcpIssuerAgentItem struct {
	Name    string `json:"name"`
	Project string `json:"project"`
}

type mcpIssuerToolItem struct {
	Name       string `json:"name"`
	Restricted bool   `json:"restricted"`
}

type mcpProxyIssuerItem struct {
	IssuerID           string                  `json:"issuer_id"`
	Issuer             string                  `json:"issuer"`
	Audience           string                  `json:"audience,omitempty"`
	Trusted            bool                    `json:"trusted"`
	Rules              []mcpIssuerRuleItem     `json:"rules"`
	EffectiveAudiences []mcpIssuerAudienceItem `json:"effective_audiences,omitempty"`
	ConnectedAgents    []mcpIssuerAgentItem    `json:"connected_agents,omitempty"`
	Tools              []mcpIssuerToolItem     `json:"tools,omitempty"`
	CreatedAt          time.Time               `json:"created_at"`
	UpdatedAt          time.Time               `json:"updated_at"`
}

type mcpProxyIssuersOutput struct {
	ProxyID string               `json:"proxy_id"`
	Issuers []mcpProxyIssuerItem `json:"issuers"`
	Count   int                  `json:"count"`
}

func mcpPolicySchema() map[string]any {
	return createSchema(map[string]any{
		"name":    stringProperty("Required. Policy name from list_mcp_policies."),
		"version": stringProperty("Required. Policy version from list_mcp_policies."),
		"params": map[string]any{
			"type": "object",
			"description": "Policy parameters, checked against the `params_schema` list_mcp_policies returns for the policy when called with its name. " +
				"Never put a credential here (an API key, token, secret or password): such a parameter is refused, and a policy that needs one is set in the console.",
		},
	}, []string{"name", "version"})
}

func proxyIDSchema() map[string]any {
	return createSchema(map[string]any{"proxy_id": stringProperty("Required. MCP proxy `id` from list_mcp_proxies.")}, []string{"proxy_id"})
}

// registerMCPProxyManageTools registers the MCP proxy writes and the policy, scope and issuer reads, under the
// permissions and actions of their REST routes. No tool takes or returns an upstream credential.
func (t *Tools) registerMCPProxyManageTools(reg Registrar) {
	addTool(reg, toolDef{
		Name: "list_mcp_policies",
		Description: "List the policies MCP proxies can use, those installed on the proxy's gateways when proxy_id is given. " +
			"Pass name to get one policy with its `params_schema`, which create_mcp_proxy and update_mcp_proxy check `params` against.",
		InputSchema: createSchema(map[string]any{
			"proxy_id": stringProperty("Optional. MCP proxy `id` from list_mcp_proxies: list the policies its gateways have."),
			"name":     stringProperty("Optional. One policy's name, to get its params_schema."),
		}, nil),
	}, "", listMCPPolicies(t), gwperm.MCPProxyRead)

	addTool(reg, toolDef{
		Name: "create_mcp_proxy",
		Description: "Publish an MCP server through the AI gateway as an MCP proxy: give exactly one of mcp_server (a registered MCP server's handle, which must equal name) " +
			"or upstream_url (a public MCP URL that needs no credential; an upstream that needs one is set up in the console). " +
			"Then attach it to agents with attach_mcp_proxy_to_agent.",
		InputSchema: createSchema(map[string]any{
			"name":         stringProperty("Required. The proxy's handle: lowercase letters, digits and dashes, unique in your organization."),
			"display_name": stringProperty("Required. Display name."),
			"version":      stringProperty("Required. Version, e.g. v1.0."),
			"description":  stringProperty("Optional. Description."),
			"context":      stringProperty("Optional. Context path the gateway serves the proxy on, e.g. /weather. Defaults from the name."),
			"mcp_server":   stringProperty("Optional. Handle of the registered MCP server to front. Give this or upstream_url."),
			"upstream_url": stringProperty("Optional. Public URL of the MCP server to front, needing no credential. Give this or mcp_server."),
			"project_name": stringProperty("Optional. Project to create the proxy in. Omit for an organization proxy."),
			"gateways":     arrayProperty("Optional. Gateway names (handles) from list_gateways to deploy the proxy to.", map[string]any{"type": "string"}),
			"in_catalog":   map[string]any{"type": "boolean", "description": "Optional. List the proxy in the catalog. Default false."},
			"policies":     arrayProperty("Optional. Policies from list_mcp_policies.", mcpPolicySchema()),
		}, []string{"name", "display_name", "version"}),
	}, mcpProxyCreateAction, createMCPProxy(t), gwperm.MCPProxyCreate)

	addTool(reg, toolDef{
		Name: "update_mcp_proxy",
		// Destructive: an empty gateways list undeploys the proxy from every gateway.
		Destructive: true,
		Description: "Change an MCP proxy's display name, description, version, catalog listing, gateways or policies; fields left out are kept, " +
			"and so are its upstream and any stored upstream credential. Agents already promoted to a gateway the proxy now runs on are bound in the background.",
		InputSchema: createSchema(map[string]any{
			"proxy_id":     stringProperty("Required. MCP proxy `id` from list_mcp_proxies."),
			"display_name": stringProperty("Optional. New display name."),
			"description":  stringProperty("Optional. New description."),
			"version":      stringProperty("Optional. New version."),
			"in_catalog":   map[string]any{"type": "boolean", "description": "Optional. List the proxy in the catalog or not."},
			"gateways": arrayProperty("Optional. Every gateway name (handle) the proxy should run on, replacing the current ones; an empty list undeploys it everywhere.",
				map[string]any{"type": "string"}),
			"policies": arrayProperty("Optional. The proxy's policies, replacing the current ones; an empty list removes them.", mcpPolicySchema()),
		}, []string{"proxy_id"}),
	}, mcpProxyUpdateAction, updateMCPProxy(t), gwperm.MCPProxyUpdate)

	addTool(reg, toolDef{
		Name: "delete_mcp_proxy",
		Description: "Delete an MCP proxy and undeploy it from every gateway. Refused while agents are attached to it (detach them with detach_mcp_proxy_from_agent first) " +
			"or while it belongs to an MCP server. This cannot be undone.",
		InputSchema: proxyIDSchema(),
		Destructive: true,
	}, mcpProxyDeleteAction, deleteMCPProxy(t), gwperm.MCPProxyDelete)

	addTool(reg, toolDef{
		Name:        "list_mcp_proxy_scopes",
		Description: "List an MCP proxy's scopes: each scope's action and the tools it grants.",
		InputSchema: proxyIDSchema(),
	}, "", listMCPProxyScopes(t), gwperm.ScopeRead)

	addTool(reg, toolDef{
		Name: "list_mcp_proxy_issuers",
		Description: "List the token issuers an MCP proxy trusts, with each one's per-tool claim rules, audiences and the agents connected through it. " +
			"Pass issuer_id for one issuer.",
		InputSchema: createSchema(map[string]any{
			"proxy_id":  stringProperty("Required. MCP proxy `id` from list_mcp_proxies."),
			"issuer_id": stringProperty("Optional. One issuer's `issuer_id` from this tool."),
		}, []string{"proxy_id"}),
	}, "", listMCPProxyIssuers(t), gwperm.MCPProxyRead)
}

func listMCPPolicies(t *Tools) func(context.Context, listMCPPoliciesInput) (any, error) {
	return func(ctx context.Context, in listMCPPoliciesInput) (any, error) {
		const toolName = "list_mcp_policies"
		resp, err := t.MCPProxies.ListMCPPolicies(ctx, modkit.OrgID(ctx), strings.TrimSpace(in.ProxyID))
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		known := resp == nil || resp.AvailabilityKnown
		out := listMCPPoliciesOutput{Policies: []guardrailItem{}, AvailabilityKnown: known}
		if !known {
			out.Note = "No gateway has reported its policies yet, so these are all known policies and it is not known which are installed."
		}
		name := strings.TrimSpace(in.Name)
		if resp != nil {
			for _, p := range resp.List {
				// Only installed policies can be used, unless no gateway has reported yet.
				if known && p.Status != gwmodels.PolicyCatalogStatusInstalled {
					continue
				}
				if name != "" {
					if p.Name == name {
						out.Policies = append(out.Policies, guardrailItem{Name: p.Name, Version: p.Version, DisplayName: p.DisplayName, Description: p.Description, ParamsSchema: p.Parameters})
						break
					}
					continue
				}
				// Schemas are returned one policy at a time: the whole list with them is too large for a model.
				out.Policies = append(out.Policies, guardrailItem{Name: p.Name, Version: p.Version, DisplayName: p.DisplayName, Description: p.Description})
			}
		}
		if name != "" && len(out.Policies) == 0 {
			return nil, fmt.Errorf("%s: no policy named %q. Call list_mcp_policies without name to see valid policies", toolName, name)
		}
		out.Total = len(out.Policies)
		return out, nil
	}
}

// toMCPPolicies refuses a credential-named parameter, as the guardrail tools do.
func toMCPPolicies(in []mcpPolicyInput) ([]gwmodels.MCPPolicy, error) {
	out := make([]gwmodels.MCPPolicy, 0, len(in))
	for i, p := range in {
		name, version := strings.TrimSpace(p.Name), strings.TrimSpace(p.Version)
		if name == "" || version == "" {
			return nil, fmt.Errorf("policies[%d]: name and version are required. Call list_mcp_policies to see valid policies", i)
		}
		if path := credentialParam(p.Params, ""); path != "" {
			return nil, fmt.Errorf("policies[%d].params.%s: credentials cannot be passed through this tool; set a policy that needs one in the console", i, path)
		}
		out = append(out, gwmodels.MCPPolicy{Name: name, Version: version, Params: p.Params})
	}
	return out, nil
}

func createMCPProxy(t *Tools) func(context.Context, createMCPProxyInput) (any, error) {
	return func(ctx context.Context, in createMCPProxyInput) (any, error) {
		const toolName = "create_mcp_proxy"
		name, displayName, version := strings.TrimSpace(in.Name), strings.TrimSpace(in.DisplayName), strings.TrimSpace(in.Version)
		if name == "" || displayName == "" || version == "" {
			return nil, errors.New("name, display_name and version are required")
		}
		server, upstream := strings.TrimSpace(in.MCPServer), strings.TrimSpace(in.UpstreamURL)
		if (server == "") == (upstream == "") {
			return nil, errors.New("give exactly one of mcp_server (a registered MCP server's handle) and upstream_url")
		}
		if upstream != "" && urlCarriesCredential(upstream) {
			return nil, errors.New("upstream_url must not carry a credential (user info, a fragment, or a key, token, secret or " +
				"signature query parameter). Set up an upstream that needs a credential in the console")
		}
		req := &gwmodels.MCPProxyDTO{ID: name, Name: displayName, Version: version, Gateways: in.Gateways}
		if d := strings.TrimSpace(in.Description); d != "" {
			req.Description = &d
		}
		if c := strings.TrimSpace(in.Context); c != "" {
			req.Context = &c
		}
		if server != "" {
			req.McpServer = &server
		} else {
			req.Upstream = &gwmodels.MCPProxyUpstream{URL: upstream}
		}
		if in.InCatalog != nil {
			req.InCatalog = *in.InCatalog
		}
		if len(in.Policies) > 0 {
			policies, err := toMCPPolicies(in.Policies)
			if err != nil {
				return nil, err
			}
			req.Policies = &policies
		}
		// A project proxy's project is named for the audit record and the event, as the REST create does.
		if project := strings.TrimSpace(in.ProjectName); project != "" {
			req.ProjectName = &project
			modkit.AuditProject(ctx, project)
			modkit.EventProject(ctx, project)
		}
		resp, err := t.MCPProxies.CreateMCPProxy(ctx, modkit.OrgID(ctx), req)
		if err != nil {
			return nil, wrapMCPProxyWriteError(toolName, err)
		}
		if resp == nil {
			return nil, fmt.Errorf("%s: MCP proxy service returned an empty response", toolName)
		}
		return toMCPProxySummary(resp), nil
	}
}

func updateMCPProxy(t *Tools) func(context.Context, updateMCPProxyInput) (any, error) {
	return func(ctx context.Context, in updateMCPProxyInput) (any, error) {
		const toolName = "update_mcp_proxy"
		proxyID := strings.TrimSpace(in.ProxyID)
		if proxyID == "" {
			return nil, errors.New("proxy_id is required. Call list_mcp_proxies to see valid proxies")
		}
		var policies *[]gwmodels.MCPPolicy
		if in.Policies != nil {
			p, err := toMCPPolicies(*in.Policies)
			if err != nil {
				return nil, err
			}
			policies = &p
		}
		change := func(req *gwmodels.MCPProxyDTO) error {
			if in.DisplayName != nil {
				if req.Name = strings.TrimSpace(*in.DisplayName); req.Name == "" {
					return refuse(errors.New("display_name must not be empty"))
				}
			}
			if in.Version != nil {
				if req.Version = strings.TrimSpace(*in.Version); req.Version == "" {
					return refuse(errors.New("version must not be empty"))
				}
			}
			if in.Description != nil {
				d := *in.Description
				req.Description = &d
			}
			if in.InCatalog != nil {
				req.InCatalog = *in.InCatalog
			}
			if in.Gateways != nil {
				req.Gateways = append([]string{}, *in.Gateways...)
			}
			if policies != nil {
				req.Policies = policies
			}
			// A project proxy's project is named for the audit record and the event, as the REST update does.
			if req.ProjectName != nil {
				modkit.AuditProject(ctx, *req.ProjectName)
				modkit.EventProject(ctx, *req.ProjectName)
			}
			return nil
		}
		resp, err := t.MCPProxies.UpdateMCPProxy(ctx, modkit.OrgID(ctx), proxyID, change)
		if err != nil {
			return nil, wrapMCPProxyWriteError(toolName, err)
		}
		if resp == nil {
			return nil, fmt.Errorf("%s: MCP proxy service returned an empty response", toolName)
		}
		return toMCPProxySummary(resp), nil
	}
}

func deleteMCPProxy(t *Tools) func(context.Context, mcpProxyRefInput) (any, error) {
	return func(ctx context.Context, in mcpProxyRefInput) (any, error) {
		proxyID := strings.TrimSpace(in.ProxyID)
		if proxyID == "" {
			return nil, errors.New("proxy_id is required. Call list_mcp_proxies to see valid proxies")
		}
		if err := t.MCPProxies.DeleteMCPProxy(ctx, modkit.OrgID(ctx), proxyID); err != nil {
			return nil, wrapMCPProxyWriteError("delete_mcp_proxy", err)
		}
		return deleteMCPProxyOutput{ID: proxyID, Deleted: true}, nil
	}
}

// wrapMCPProxyWriteError explains the MCP proxy refusals, then defers to wrapToolError.
func wrapMCPProxyWriteError(toolName string, err error) error {
	switch {
	case errors.Is(err, ssrf.ErrInvalidURL):
		return invalidURLError(toolName)
	case errors.Is(err, gwerr.ErrMCPProxyHasMappings):
		return fmt.Errorf("%s: %w. Detach it from its agents with detach_mcp_proxy_from_agent first", toolName, err)
	case errors.Is(err, gwerr.ErrMCPProxyServerOwned):
		return fmt.Errorf("%s: %w. Change or delete it through its MCP server", toolName, err)
	case errors.Is(err, gwerr.ErrMCPProxyExists), errors.Is(err, gwerr.ErrArtifactExists):
		return fmt.Errorf("%s: %w. Pick another name", toolName, err)
	case errors.Is(err, httpx.ErrInvalidInput):
		return fmt.Errorf("%s: %w", toolName, err)
	}
	return wrapToolError(toolName, err)
}

func toMCPProxySummary(p *gwmodels.MCPProxyDTO) mcpProxySummary {
	s := mcpProxySummary{
		ID: p.ID, Name: p.Name, Version: p.Version, Description: deref(p.Description), Context: deref(p.Context),
		ProjectName: deref(p.ProjectName), MCPServer: deref(p.McpServer), InCatalog: p.InCatalog, Gateways: []string{},
	}
	if p.Upstream != nil {
		s.UpstreamURL = redactURL(p.Upstream.URL)
		s.UpstreamAuthConfigured = p.Upstream.Auth != nil
	}
	for _, g := range p.Placement {
		s.Gateways = append(s.Gateways, g.GatewayName)
	}
	if len(s.Gateways) == 0 && len(p.Gateways) > 0 {
		s.Gateways = append(s.Gateways, p.Gateways...)
	}
	if p.Policies != nil {
		for _, pol := range *p.Policies {
			s.Policies = append(s.Policies, pol.Name)
		}
	}
	return s
}

func listMCPProxyScopes(t *Tools) func(context.Context, mcpProxyRefInput) (any, error) {
	return func(ctx context.Context, in mcpProxyRefInput) (any, error) {
		const toolName = "list_mcp_proxy_scopes"
		proxyID := strings.TrimSpace(in.ProxyID)
		if proxyID == "" {
			return nil, errors.New("proxy_id is required. Call list_mcp_proxies to see valid proxies")
		}
		resp, err := t.MCPProxies.ListMCPProxyScopes(ctx, modkit.OrgID(ctx), proxyID)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		out := mcpProxyScopesOutput{ProxyID: proxyID, Scopes: []mcpProxyScopeItem{}}
		if resp != nil {
			if resp.ProxyHandle != "" {
				out.ProxyID = resp.ProxyHandle
			}
			for _, s := range resp.Scopes {
				tools := s.Tools
				if tools == nil {
					tools = []string{}
				}
				out.Scopes = append(out.Scopes, mcpProxyScopeItem{Action: s.Action, Description: s.Description, Tools: tools})
			}
		}
		out.Count = len(out.Scopes)
		return out, nil
	}
}

func listMCPProxyIssuers(t *Tools) func(context.Context, mcpProxyIssuerRefInput) (any, error) {
	return func(ctx context.Context, in mcpProxyIssuerRefInput) (any, error) {
		const toolName = "list_mcp_proxy_issuers"
		proxyID := strings.TrimSpace(in.ProxyID)
		if proxyID == "" {
			return nil, errors.New("proxy_id is required. Call list_mcp_proxies to see valid proxies")
		}
		ouID := modkit.OrgID(ctx)
		var views []gwmodels.MCPProxyIssuerView
		if issuerID := strings.TrimSpace(in.IssuerID); issuerID != "" {
			view, err := t.MCPProxies.GetMCPProxyIssuer(ctx, ouID, proxyID, issuerID)
			if err != nil {
				return nil, wrapToolError(toolName, err)
			}
			if view != nil {
				views = append(views, *view)
			}
		} else {
			list, err := t.MCPProxies.ListMCPProxyIssuers(ctx, ouID, proxyID)
			if err != nil {
				return nil, wrapToolError(toolName, err)
			}
			views = list
		}
		out := mcpProxyIssuersOutput{ProxyID: proxyID, Issuers: make([]mcpProxyIssuerItem, 0, len(views))}
		for i := range views {
			out.Issuers = append(out.Issuers, toMCPProxyIssuerItem(&views[i]))
		}
		out.Count = len(out.Issuers)
		return out, nil
	}
}

func toMCPProxyIssuerItem(v *gwmodels.MCPProxyIssuerView) mcpProxyIssuerItem {
	item := mcpProxyIssuerItem{
		IssuerID: v.Issuer.UUID.String(), Issuer: v.Issuer.Issuer, Audience: deref(v.Issuer.Audience), Trusted: v.Trusted,
		Rules: []mcpIssuerRuleItem{}, CreatedAt: v.Issuer.CreatedAt, UpdatedAt: v.Issuer.UpdatedAt,
	}
	for _, r := range v.Rules {
		item.Rules = append(item.Rules, mcpIssuerRuleItem{Tool: r.ToolName, Claims: r.Claims})
	}
	for _, a := range v.EffectiveAudiences {
		item.EffectiveAudiences = append(item.EffectiveAudiences, mcpIssuerAudienceItem{Environment: a.Environment, Audience: a.Audience})
	}
	for _, a := range v.ConnectedAgents {
		item.ConnectedAgents = append(item.ConnectedAgents, mcpIssuerAgentItem{Name: a.Name, Project: a.Project})
	}
	for _, tool := range v.Tools {
		item.Tools = append(item.Tools, mcpIssuerToolItem{Name: tool.Name, Restricted: tool.Restricted})
	}
	sort.Slice(item.ConnectedAgents, func(i, j int) bool { return item.ConnectedAgents[i].Name < item.ConnectedAgents[j].Name })
	return item
}
