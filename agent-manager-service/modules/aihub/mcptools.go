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

package aihub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// The AI Hub's MCP tools, served by the core at /mcp. Each one calls the service its REST route's controller
// calls, under the route's permission and audit action, so validation, the portal call and events are the same.
// A portal's shared key is never read here, and no tool takes or returns a secret.

// hubToolRegistrar adds a tool to the core's MCP server: modkit.Runtime is one.
type hubToolRegistrar interface {
	MCPTool(tool modkit.MCPTool, perm string, h modkit.MCPToolHandler, opts ...modkit.RouteOption)
}

// hubToolPortals is what the tools read of the portal registry (RegistryService).
type hubToolPortals interface {
	List(ctx context.Context, orgID string, q PortalListQuery) ([]Portal, int, error)
	Get(ctx context.Context, orgID, handle string) (*Portal, error)
}

// hubToolMCPPublishing is what the tools use of MCP proxy publishing (PublishingService).
type hubToolMCPPublishing interface {
	GetPublication(ctx context.Context, orgID, portalHandle, proxyHandle string) (*Listing, error)
	Publish(ctx context.Context, orgID, portalHandle, proxyHandle string, match ListingMatch) (*Listing, bool, error)
	Unpublish(ctx context.Context, orgID, portalHandle, proxyHandle string, match ListingMatch) error
	Deprecate(ctx context.Context, orgID, portalHandle, proxyHandle string, match ListingMatch) (*Listing, error)
	ListForProxy(ctx context.Context, orgID, proxyHandle string) ([]ListingSummary, string, error)
}

// hubToolAgentPublishing is what the tools use of agent publishing (AgentPublishingService).
type hubToolAgentPublishing interface {
	GetPublication(ctx context.Context, orgID, portalHandle string, agent AgentRef) (*AgentListing, error)
	Publish(ctx context.Context, orgID, portalHandle string, agent AgentRef, match ListingMatch) (*AgentListing, bool, error)
	Unpublish(ctx context.Context, orgID, portalHandle string, agent AgentRef, match ListingMatch) error
	Deprecate(ctx context.Context, orgID, portalHandle string, agent AgentRef, match ListingMatch) (*AgentListing, error)
	ListForAgent(ctx context.Context, orgID string, agent AgentRef) ([]ListingSummary, *AgentSource, error)
}

// hubTools are the module's MCP tools.
type hubTools struct {
	portals hubToolPortals
	mcp     hubToolMCPPublishing
	agents  hubToolAgentPublishing
	// can reports whether the caller holds a permission (rt.Can). The agent tools need the core's agent:read
	// too, as their REST routes do (AlsoRequires), since a listing carries the agent's card.
	can func(ctx context.Context, perm string) bool
}

// MCP tool names.
const (
	toolListAIHubs         = "list_ai_hubs"
	toolGetAIHub           = "get_ai_hub"
	toolListPublications   = "list_publications"
	toolGetPublication     = "get_publication"
	toolPublishMCPProxy    = "publish_mcp_proxy"
	toolUnpublishMCPProxy  = "unpublish_mcp_proxy"
	toolDeprecateMCPProxy  = "deprecate_mcp_proxy"
	toolPublishAgent       = "publish_agent"
	toolUnpublishAgent     = "unpublish_agent"
	toolDeprecateAgent     = "deprecate_agent"
	hubToolKindMCPProxy    = "mcp_proxy"
	hubToolKindAgent       = "agent"
	hubToolMaxQueryLength  = 256
	hubToolMaxHandleLength = 255
)

// register adds the tools to reg.
func (t *hubTools) register(reg hubToolRegistrar) {
	hubHandle := stringSchema("Required. The AI Hub's handle, from list_ai_hubs.")
	proxyID := stringSchema("The MCP proxy's id (its handle), from list_mcp_proxies. Give it, or project_name and agent_name.")
	project := stringSchema("The agent's project, from list_projects. Give it with agent_name, or give proxy_id instead.")
	agent := stringSchema("The agent's name, from list_agents. Give it with project_name, or give proxy_id instead.")

	addHubTool(reg, hubToolDef{
		name: toolListAIHubs,
		description: "List the AI Hubs (API portals) your organization publishes MCP proxies and agents to. " +
			"Use a hub's `handle` as the `hub_handle` argument of get_ai_hub, get_publication and the publish tools.",
		properties: map[string]any{
			"query":  stringSchema("Optional. Only hubs whose name or handle contains this text."),
			"limit":  intSchema(fmt.Sprintf("Optional. Max hubs to return (default %d, min 1, max %d).", defaultListLimit, maxListLimit)),
			"offset": intSchema("Optional. Pagination offset (default 0)."),
		},
		perm: portalperm.APIPortalRead, readOnly: true,
	}, t.listAIHubs)

	addHubTool(reg, hubToolDef{
		name:        toolGetAIHub,
		description: "Get one AI Hub (API portal): its name, URLs and status. To see what is published on it, call get_publication.",
		properties:  map[string]any{"hub_handle": hubHandle},
		required:    []string{"hub_handle"},
		perm:        portalperm.APIPortalRead, readOnly: true,
	}, t.getAIHub)

	addHubTool(reg, hubToolDef{
		name: toolListPublications,
		description: "List the AI Hubs an MCP proxy or an agent is published or drafted on, with each listing's state " +
			"(DRAFT, PUBLISHED or DEPRECATED). Give proxy_id for an MCP proxy, or project_name and agent_name for an agent.",
		properties: map[string]any{"proxy_id": proxyID, "project_name": project, "agent_name": agent},
		perm:       portalperm.PublicationRead, readOnly: true,
	}, t.listPublications)

	addHubTool(reg, hubToolDef{
		name: toolGetPublication,
		description: "Get the live listing of an MCP proxy or an agent on one AI Hub: its name, version, status, URLs, " +
			"and the subscription plans it offers. Give proxy_id for an MCP proxy, or project_name and agent_name for an agent.",
		properties: map[string]any{"hub_handle": hubHandle, "proxy_id": proxyID, "project_name": project, "agent_name": agent},
		required:   []string{"hub_handle"},
		perm:       portalperm.PublicationRead, readOnly: true,
	}, t.getPublication)

	proxyStatus := map[string]any{
		"hub_handle": hubHandle,
		"proxy_id":   stringSchema("Required. The MCP proxy's id (its handle), from list_mcp_proxies."),
	}
	agentStatus := map[string]any{
		"hub_handle":   hubHandle,
		"project_name": stringSchema("Required. The agent's project, from list_projects."),
		"agent_name":   stringSchema("Required. The agent's name, from list_agents."),
	}
	for _, d := range []struct {
		name, action, description string
		destructive               bool
	}{
		{toolPublishMCPProxy, StatusActionPublish, "Publish an MCP proxy's draft listing to an AI Hub, or publish it again with the draft's " +
			"changes (which also lifts a deprecation). The draft is prepared in the Agent Manager console first.", false},
		{toolDeprecateMCPProxy, StatusActionDeprecate, "Mark an MCP proxy's published listing on an AI Hub as deprecated. " +
			"It stays listed until it is unpublished; publish_mcp_proxy lifts the deprecation.", false},
		{toolUnpublishMCPProxy, StatusActionUnpublish, "Take an MCP proxy's listing off an AI Hub. Consumers can no longer find " +
			"it there; the listing is kept as a draft to publish again. The hub refuses while it has subscriptions.", true},
	} {
		action := d.action
		addHubTool(reg, hubToolDef{
			name: d.name, description: d.description, properties: proxyStatus, required: []string{"hub_handle", "proxy_id"},
			perm: portalperm.PublicationMCPProxyPublish, audit: ActionChangeStatus, destructive: d.destructive,
		}, func(ctx context.Context, in hubStatusInput) (any, error) {
			return t.changeMCPProxyStatus(ctx, d.name, action, in)
		})
	}
	for _, d := range []struct {
		name, action, description string
		destructive               bool
	}{
		{toolPublishAgent, StatusActionPublish, "Publish an agent's draft listing to an AI Hub, or publish it again with the draft's " +
			"changes (which also lifts a deprecation). The draft is prepared in the Agent Manager console first.", false},
		{toolDeprecateAgent, StatusActionDeprecate, "Mark an agent's published listing on an AI Hub as deprecated. " +
			"It stays listed until it is unpublished; publish_agent lifts the deprecation.", false},
		{toolUnpublishAgent, StatusActionUnpublish, "Take an agent's listing off an AI Hub. Consumers can no longer find it " +
			"there; the listing is kept as a draft to publish again. The hub refuses while it has subscriptions.", true},
	} {
		action := d.action
		addHubTool(reg, hubToolDef{
			name: d.name, description: d.description, properties: agentStatus,
			required: []string{"hub_handle", "project_name", "agent_name"},
			perm:     portalperm.PublicationAgentPublish, audit: ActionChangeStatus, destructive: d.destructive,
		}, func(ctx context.Context, in hubStatusInput) (any, error) {
			return t.changeAgentStatus(ctx, d.name, action, in)
		})
	}
}

// hubToolDef is a tool as declared here.
type hubToolDef struct {
	name, description string
	properties        map[string]any
	required          []string
	// perm is the REST route's permission, by its full name.
	perm string
	// audit is the REST route's audit action; empty for a read, which is not audited.
	audit       string
	readOnly    bool
	destructive bool
}

// addHubTool registers a typed tool. Arguments are decoded strictly, so a misspelled property is refused rather
// than dropped. A *modkit.Error from h is shown to the model; any other error is logged by the core and reported
// as a failure without its text, so internal details stay out of the conversation.
func addHubTool[T any](reg hubToolRegistrar, def hubToolDef, h func(ctx context.Context, in T) (any, error)) {
	schema := map[string]any{"type": "object", "properties": def.properties, "additionalProperties": false}
	if len(def.required) > 0 {
		schema["required"] = def.required
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		panic(fmt.Sprintf("mcp tool %s: %v", def.name, err))
	}
	var opts []modkit.RouteOption
	if def.audit != "" {
		opts = append(opts, modkit.Audit(def.audit))
	}
	tool := modkit.MCPTool{
		Name: def.name, Description: def.description, InputSchema: raw,
		ReadOnly: def.readOnly, Destructive: def.destructive,
	}
	reg.MCPTool(tool, portalperm.Short(def.perm), func(ctx context.Context, args json.RawMessage) (any, error) {
		var in T
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return nil, &modkit.Error{Message: fmt.Sprintf("%s: invalid arguments: %v", def.name, err)}
		}
		return h(ctx, in)
	}, opts...)
}

func stringSchema(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func intSchema(description string) map[string]any {
	return map[string]any{"type": "integer", "description": description}
}

// Inputs.

type listAIHubsInput struct {
	Query  string `json:"query,omitempty"`
	Limit  *int   `json:"limit,omitempty"`
	Offset *int   `json:"offset,omitempty"`
}

type getAIHubInput struct {
	HubHandle string `json:"hub_handle"`
}

// hubTargetInput names an MCP proxy, or an agent by its project and name.
type hubTargetInput struct {
	ProxyID     string `json:"proxy_id,omitempty"`
	ProjectName string `json:"project_name,omitempty"`
	AgentName   string `json:"agent_name,omitempty"`
}

type getPublicationInput struct {
	HubHandle string `json:"hub_handle"`
	hubTargetInput
}

// hubStatusInput is a publish, deprecate or unpublish call: an MCP proxy tool takes proxy_id, an agent tool
// project_name and agent_name; the schemas say which, and the handlers check it.
type hubStatusInput struct {
	HubHandle string `json:"hub_handle"`
	hubTargetInput
}

// Outputs. None has a field for a portal's shared key.

type hubToolHub struct {
	Handle      string     `json:"handle"`
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	URL         string     `json:"url"`
	PublicURL   string     `json:"public_url,omitempty"`
	Status      string     `json:"status"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

type listAIHubsOutput struct {
	Total int          `json:"total"`
	Hubs  []hubToolHub `json:"hubs"`
}

type hubToolPublicationSummary struct {
	HubHandle   string     `json:"hub_handle"`
	HubName     string     `json:"hub_name"`
	State       string     `json:"state"`
	HasDraft    bool       `json:"has_draft"`
	DisplayName string     `json:"display_name,omitempty"`
	Version     string     `json:"version,omitempty"`
	ViewURL     string     `json:"view_url,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

type listPublicationsOutput struct {
	Kind         string                      `json:"kind"`
	ProxyID      string                      `json:"proxy_id,omitempty"`
	ProjectName  string                      `json:"project_name,omitempty"`
	AgentName    string                      `json:"agent_name,omitempty"`
	GatewayURL   string                      `json:"gateway_url,omitempty"`
	AgentURL     string                      `json:"agent_url,omitempty"`
	Count        int                         `json:"count"`
	Publications []hubToolPublicationSummary `json:"publications"`
}

type hubToolPlan struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type hubToolPublication struct {
	Kind          string        `json:"kind"`
	HubHandle     string        `json:"hub_handle"`
	HubName       string        `json:"hub_name"`
	ProxyID       string        `json:"proxy_id,omitempty"`
	ProjectName   string        `json:"project_name,omitempty"`
	AgentName     string        `json:"agent_name,omitempty"`
	DisplayName   string        `json:"display_name"`
	Version       string        `json:"version"`
	Description   string        `json:"description,omitempty"`
	Status        string        `json:"status"`
	ViewURL       string        `json:"view_url,omitempty"`
	ProductionURL string        `json:"production_url,omitempty"`
	SandboxURL    string        `json:"sandbox_url,omitempty"`
	Tags          []string      `json:"tags,omitempty"`
	Plans         []hubToolPlan `json:"subscription_plans,omitempty"`
	UpdatedAt     time.Time     `json:"updated_at"`
}

type unpublishOutput struct {
	Kind        string `json:"kind"`
	HubHandle   string `json:"hub_handle"`
	ProxyID     string `json:"proxy_id,omitempty"`
	ProjectName string `json:"project_name,omitempty"`
	AgentName   string `json:"agent_name,omitempty"`
	Status      string `json:"status"`
}

// Handlers.

func (t *hubTools) listAIHubs(ctx context.Context, in listAIHubsInput) (any, error) {
	limit, offset := defaultListLimit, 0
	if in.Limit != nil {
		limit = *in.Limit
	}
	if in.Offset != nil {
		offset = *in.Offset
	}
	if limit < 1 || limit > maxListLimit {
		return nil, toolError(toolListAIHubs, fmt.Sprintf("limit must be between 1 and %d", maxListLimit))
	}
	if offset < 0 || offset > 1<<31-1 {
		return nil, toolError(toolListAIHubs, "offset must be 0 or more")
	}
	query := strings.TrimSpace(in.Query)
	if len(query) > hubToolMaxQueryLength {
		return nil, toolError(toolListAIHubs, fmt.Sprintf("query must be at most %d characters", hubToolMaxQueryLength))
	}
	if err := checkText(query); err != nil {
		return nil, mapHubToolError(toolListAIHubs, err)
	}
	list, total, err := t.portals.List(ctx, modkit.OrgID(ctx), PortalListQuery{Search: query, Limit: limit, Offset: offset})
	if err != nil {
		return nil, mapHubToolError(toolListAIHubs, err)
	}
	out := listAIHubsOutput{Total: total, Hubs: make([]hubToolHub, 0, len(list))}
	for i := range list {
		out.Hubs = append(out.Hubs, toHubToolHub(&list[i]))
	}
	return out, nil
}

func (t *hubTools) getAIHub(ctx context.Context, in getAIHubInput) (any, error) {
	handle, err := hubHandleArg(toolGetAIHub, in.HubHandle)
	if err != nil {
		return nil, err
	}
	p, err := t.portals.Get(ctx, modkit.OrgID(ctx), handle)
	if err != nil {
		return nil, mapHubToolError(toolGetAIHub, err)
	}
	return toHubToolHub(p), nil
}

func (t *hubTools) listPublications(ctx context.Context, in hubTargetInput) (any, error) {
	kind, proxy, agent, err := t.target(ctx, toolListPublications, in)
	if err != nil {
		return nil, err
	}
	orgID := modkit.OrgID(ctx)
	out := listPublicationsOutput{Kind: kind, Publications: []hubToolPublicationSummary{}}
	var list []ListingSummary
	if kind == hubToolKindMCPProxy {
		var gatewayURL string
		list, gatewayURL, err = t.mcp.ListForProxy(ctx, orgID, proxy)
		out.ProxyID, out.GatewayURL = proxy, gatewayURL
	} else {
		var source *AgentSource
		list, source, err = t.agents.ListForAgent(ctx, orgID, agent)
		out.ProjectName, out.AgentName = agent.Project, agent.Name
		if source != nil {
			out.AgentURL = source.URL
		}
	}
	if err != nil {
		return nil, mapHubToolError(toolListPublications, err)
	}
	for i := range list {
		out.Publications = append(out.Publications, toHubToolPublicationSummary(&list[i]))
	}
	out.Count = len(out.Publications)
	return out, nil
}

func (t *hubTools) getPublication(ctx context.Context, in getPublicationInput) (any, error) {
	hub, err := hubHandleArg(toolGetPublication, in.HubHandle)
	if err != nil {
		return nil, err
	}
	kind, proxy, agent, err := t.target(ctx, toolGetPublication, in.hubTargetInput)
	if err != nil {
		return nil, err
	}
	orgID := modkit.OrgID(ctx)
	if kind == hubToolKindMCPProxy {
		pub, err := t.mcp.GetPublication(ctx, orgID, hub, proxy)
		if err != nil {
			return nil, mapHubToolError(toolGetPublication, err)
		}
		return toHubToolMCPPublication(pub), nil
	}
	pub, err := t.agents.GetPublication(ctx, orgID, hub, agent)
	if err != nil {
		return nil, mapHubToolError(toolGetPublication, err)
	}
	return toHubToolAgentPublication(pub), nil
}

func (t *hubTools) changeMCPProxyStatus(ctx context.Context, tool, action string, in hubStatusInput) (any, error) {
	hub, err := hubHandleArg(tool, in.HubHandle)
	if err != nil {
		return nil, err
	}
	if in.ProjectName != "" || in.AgentName != "" {
		return nil, toolError(tool, "takes proxy_id only; for an agent call the matching *_agent tool")
	}
	proxy, err := handleArg(tool, "proxy_id", in.ProxyID, "Call list_mcp_proxies to see valid proxies")
	if err != nil {
		return nil, err
	}
	statusDetails(ctx, action)
	orgID := modkit.OrgID(ctx)
	switch action {
	case StatusActionPublish:
		pub, _, err := t.mcp.Publish(ctx, orgID, hub, proxy, ListingMatch{})
		if err != nil {
			return nil, mapHubToolError(tool, err)
		}
		return toHubToolMCPPublication(pub), nil
	case StatusActionDeprecate:
		pub, err := t.mcp.Deprecate(ctx, orgID, hub, proxy, ListingMatch{})
		if err != nil {
			return nil, mapHubToolError(tool, err)
		}
		return toHubToolMCPPublication(pub), nil
	default:
		if err := t.mcp.Unpublish(ctx, orgID, hub, proxy, ListingMatch{}); err != nil {
			return nil, mapHubToolError(tool, err)
		}
		return unpublishOutput{Kind: hubToolKindMCPProxy, HubHandle: hub, ProxyID: proxy, Status: "UNPUBLISHED"}, nil
	}
}

func (t *hubTools) changeAgentStatus(ctx context.Context, tool, action string, in hubStatusInput) (any, error) {
	hub, err := hubHandleArg(tool, in.HubHandle)
	if err != nil {
		return nil, err
	}
	if in.ProxyID != "" {
		return nil, toolError(tool, "takes project_name and agent_name only; for an MCP proxy call the matching *_mcp_proxy tool")
	}
	agent, err := agentArg(tool, in.hubTargetInput)
	if err != nil {
		return nil, err
	}
	if err := t.requireAgentRead(ctx, tool); err != nil {
		return nil, err
	}
	statusDetails(ctx, action)
	orgID := modkit.OrgID(ctx)
	switch action {
	case StatusActionPublish:
		pub, _, err := t.agents.Publish(ctx, orgID, hub, agent, ListingMatch{})
		if err != nil {
			return nil, mapHubToolError(tool, err)
		}
		return toHubToolAgentPublication(pub), nil
	case StatusActionDeprecate:
		pub, err := t.agents.Deprecate(ctx, orgID, hub, agent, ListingMatch{})
		if err != nil {
			return nil, mapHubToolError(tool, err)
		}
		return toHubToolAgentPublication(pub), nil
	default:
		if err := t.agents.Unpublish(ctx, orgID, hub, agent, ListingMatch{}); err != nil {
			return nil, mapHubToolError(tool, err)
		}
		return unpublishOutput{
			Kind: hubToolKindAgent, HubHandle: hub, ProjectName: agent.Project, AgentName: agent.Name, Status: "UNPUBLISHED",
		}, nil
	}
}

// statusDetails records which status change a call made, as statusAction does for the REST route.
func statusDetails(ctx context.Context, action string) {
	modkit.AuditDetail(ctx, "action", action)
	modkit.EventData(ctx, "action", action)
}

// target reads which item a read tool is about: an MCP proxy, or an agent (which needs agent:read too).
func (t *hubTools) target(ctx context.Context, tool string, in hubTargetInput) (string, string, AgentRef, error) {
	hasProxy := strings.TrimSpace(in.ProxyID) != ""
	hasAgent := strings.TrimSpace(in.ProjectName) != "" || strings.TrimSpace(in.AgentName) != ""
	switch {
	case hasProxy && hasAgent:
		return "", "", AgentRef{}, toolError(tool, "give either proxy_id or project_name and agent_name, not both")
	case hasProxy:
		proxy, err := handleArg(tool, "proxy_id", in.ProxyID, "Call list_mcp_proxies to see valid proxies")
		return hubToolKindMCPProxy, proxy, AgentRef{}, err
	case hasAgent:
		agent, err := agentArg(tool, in)
		if err != nil {
			return "", "", AgentRef{}, err
		}
		if err := t.requireAgentRead(ctx, tool); err != nil {
			return "", "", AgentRef{}, err
		}
		return hubToolKindAgent, "", agent, nil
	}
	return "", "", AgentRef{}, toolError(tool,
		"give proxy_id for an MCP proxy (call list_mcp_proxies), or project_name and agent_name for an agent (call list_agents)")
}

// requireAgentRead refuses an agent tool to a caller without the core's agent:read, as the agent routes'
// AlsoRequires does: a listing carries the agent's card.
func (t *hubTools) requireAgentRead(ctx context.Context, tool string) error {
	if t.can != nil && !t.can(ctx, coreAgentRead) {
		return &modkit.PermissionDenied{
			Permission: coreAgentRead,
			Message:    tool + ": insufficient permissions: agent listings also require the " + coreAgentRead + " permission",
		}
	}
	return nil
}

func hubHandleArg(tool, v string) (string, error) {
	return handleArg(tool, "hub_handle", v, "Call list_ai_hubs to see valid AI Hubs")
}

// handleArg reads a required handle or name argument.
func handleArg(tool, name, v, hint string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", toolError(tool, name+" is required. "+hint)
	}
	if len(v) > hubToolMaxHandleLength {
		return "", toolError(tool, fmt.Sprintf("%s must be at most %d characters", name, hubToolMaxHandleLength))
	}
	if err := checkText(v); err != nil {
		return "", mapHubToolError(tool, err)
	}
	return v, nil
}

func agentArg(tool string, in hubTargetInput) (AgentRef, error) {
	project, err := handleArg(tool, "project_name", in.ProjectName, "Call list_projects to see valid projects")
	if err != nil {
		return AgentRef{}, err
	}
	name, err := handleArg(tool, "agent_name", in.AgentName, "Call list_agents to see valid agents")
	if err != nil {
		return AgentRef{}, err
	}
	return AgentRef{Project: project, Name: name}, nil
}

// toolError is a message shown to the model.
func toolError(tool, msg string) error {
	return &modkit.Error{Message: tool + ": " + msg}
}

// mapHubToolError turns the errors a model can act on into messages saying what to do next. Any other error is
// returned as is: the core logs it and reports only that the tool failed.
func mapHubToolError(tool string, err error) error {
	hints := []struct {
		target error
		msg    string
	}{
		{ErrPortalNotFound, "AI Hub not found. Call list_ai_hubs to see valid AI Hubs"},
		{ErrMCPProxyNotFound, "MCP proxy not found. Call list_mcp_proxies to see valid proxies"},
		{ErrAgentNotFound, "agent not found. Call list_agents to see valid agents"},
		{ErrNotPublished, "not published to this AI Hub. Call list_publications to see where it is published"},
		{ErrDraftNotFound, "there is no draft listing for this AI Hub. Prepare the listing in the Agent Manager console, then publish"},
		{ErrStateConflict, "the listing is not in a state that allows this (e.g. it is already deprecated). Call get_publication to see its status"},
		{ErrListingChanged, "the listing was changed by another request. Call get_publication and retry"},
		{ErrDraftChanged, "the draft changed while it was being published. Try again"},
	}
	for _, h := range hints {
		if errors.Is(err, h.target) {
			return toolError(tool, h.msg)
		}
	}
	// Errors whose own message tells the caller what is wrong.
	for _, target := range []error{
		ErrCatalogUnavailable, ErrAgentCatalogUnavailable, ErrAgentsNotEnabled, ErrPortalRejected,
		ErrPortalUnavailable, errPlanDeprecated, httpx.ErrInvalidInput, httpx.ErrConflict,
	} {
		if errors.Is(err, target) {
			return toolError(tool, err.Error())
		}
	}
	return fmt.Errorf("%s: %w", tool, err)
}

// Conversions.

func toHubToolHub(p *Portal) hubToolHub {
	out := hubToolHub{
		Handle: p.Handle, Name: p.DisplayName, Description: valueOrEmpty(p.Description),
		URL: p.URL, PublicURL: valueOrEmpty(p.PublicURL), Status: p.Status,
	}
	if !p.CreatedAt.IsZero() {
		created := p.CreatedAt
		out.CreatedAt = &created
	}
	if !p.UpdatedAt.IsZero() {
		updated := p.UpdatedAt
		out.UpdatedAt = &updated
	}
	return out
}

func toHubToolPublicationSummary(s *ListingSummary) hubToolPublicationSummary {
	api := toPublicationSummary(s)
	out := hubToolPublicationSummary{
		HubHandle: api.PortalHandle, HubName: api.PortalName, State: api.State, HasDraft: api.HasDraft,
		DisplayName: api.DisplayName, Version: api.Version, UpdatedAt: api.UpdatedAt,
	}
	if api.ViewUrl != nil {
		out.ViewURL = *api.ViewUrl
	}
	return out
}

func toHubToolPublication(kind string, portal *Portal, p *Publication, viewURL string) hubToolPublication {
	out := hubToolPublication{
		Kind: kind, DisplayName: p.DisplayName, Version: p.Version, Description: valueOrEmpty(p.Description),
		Status: valueOrEmpty(p.Status), ViewURL: viewURL, ProductionURL: productionURL(p),
		SandboxURL: valueOrEmpty(p.SandboxURL), Tags: p.Tags, UpdatedAt: p.UpdatedAt,
	}
	if portal != nil {
		out.HubHandle, out.HubName = portal.Handle, portal.DisplayName
	}
	return out
}

func toHubToolMCPPublication(l *Listing) hubToolPublication {
	out := toHubToolPublication(hubToolKindMCPProxy, l.Portal, l.Publication, l.ViewURL)
	out.ProxyID = l.ProxyHandle
	for _, plan := range l.Plans {
		out.Plans = append(out.Plans, hubToolPlan{ID: plan.Handle, Name: plan.Name})
	}
	return out
}

func toHubToolAgentPublication(l *AgentListing) hubToolPublication {
	out := toHubToolPublication(hubToolKindAgent, l.Portal, l.Publication, l.ViewURL)
	out.ProjectName, out.AgentName = l.Agent.Project, l.Agent.Name
	return out
}
