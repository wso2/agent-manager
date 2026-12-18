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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

type listMCPServersInput struct {
	Limit  *int `json:"limit,omitempty"`
	Offset *int `json:"offset,omitempty"`
}

type getMCPServerInput struct {
	ServerID string `json:"server_id"`
}

type fetchMCPServerInfoInput struct {
	URL string `json:"url"`
}

type createMCPServerInput struct {
	ServerID    string  `json:"server_id"`
	DisplayName string  `json:"display_name"`
	URL         string  `json:"url"`
	Description *string `json:"description,omitempty"`
	ProjectName string  `json:"project_name,omitempty"`
}

type updateMCPServerInput struct {
	ServerID    string  `json:"server_id"`
	DisplayName *string `json:"display_name,omitempty"`
	Description *string `json:"description,omitempty"`
	URL         *string `json:"url,omitempty"`
}

type mcpServerIDInput struct {
	ServerID string `json:"server_id"`
}

type fetchMCPServerInfoOutput struct {
	ServerName        string        `json:"server_name,omitempty"`
	ServerVersion     string        `json:"server_version,omitempty"`
	SupportedVersions []string      `json:"mcp_spec_versions,omitempty"`
	Tools             []mcpToolItem `json:"tools"`
	Prompts           []string      `json:"prompts,omitempty"`
	Resources         []string      `json:"resources,omitempty"`
	// ToolsListed is false when the server gave no answer to its tools list, so an empty tools list may be
	// incomplete rather than a server without tools.
	ToolsListed bool   `json:"tools_listed"`
	Note        string `json:"note,omitempty"`
}

// toolsNotListedNote is the next step when a server gave no answer to its tools list.
const toolsNotListedNote = "The server did not answer its tools list (it failed, or the server offers no tools), " +
	"so the tools shown may be incomplete. Call fetch_mcp_server_info again to retry; " +
	"for a stored server, call update_mcp_server with its current url to ask it again."

// writtenMCPServerOutput is a created or updated server, with a note when its tools list may be incomplete.
type writtenMCPServerOutput struct {
	Server mcpServerItem `json:"server"`
	Note   string        `json:"note,omitempty"`
}

type deletedMCPServerOutput struct {
	ID      string `json:"id"`
	Deleted bool   `json:"deleted"`
}

// mcpServerItem carries the server's id, its handle.
type mcpServerItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ToolCount int    `json:"tool_count"`
}

type listMCPServersOutput struct {
	Total   int32           `json:"total"`
	Servers []mcpServerItem `json:"servers"`
}

type mcpToolItem struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type getMCPServerOutput struct {
	mcpServerItem
	Description string `json:"description,omitempty"`
	// Only the URL with what could carry a credential taken out, and whether a credential is set.
	UpstreamURL     string        `json:"upstream_url,omitempty"`
	UpstreamAuth    bool          `json:"upstream_auth_configured"`
	MCPSpecVersions []string      `json:"mcp_spec_versions,omitempty"`
	Tools           []mcpToolItem `json:"tools"`
	Prompts         []string      `json:"prompts,omitempty"`
	Resources       []string      `json:"resources,omitempty"`
}

func (t *Toolsets) registerMCPServerTools(server *gomcp.Server, reg *toolRegistry) {
	addTool(reg, server, &gomcp.Tool{
		Name: "list_mcp_servers",
		Description: "List the MCP servers registered in your organization, with how many tools each offers. " +
			"Use a server's `id` as the `server_id` of get_mcp_server.",
		InputSchema: createSchema(map[string]any{
			"limit":  intProperty(fmt.Sprintf("Optional. Max servers to return (default %d, min %d, max %d).", utils.DefaultLimit, utils.MinLimit, utils.MaxLimit)),
			"offset": intProperty(fmt.Sprintf("Optional. Pagination offset (default %d, min %d).", utils.DefaultOffset, utils.MinOffset)),
		}, nil),
	}, audit.ActionMCPServerRead, listMCPServers(t.MCPServerToolset), rbac.MCPServerRead)

	addTool(reg, server, &gomcp.Tool{
		Name: "get_mcp_server",
		Description: "Get one MCP server's details: its upstream URL, whether a credential is set, the MCP versions " +
			"it supports, and the tools, prompts and resources it offers. Credentials are never returned.",
		InputSchema: createSchema(map[string]any{
			"server_id": stringProperty("Required. MCP server id from list_mcp_servers."),
		}, []string{"server_id"}),
	}, audit.ActionMCPServerRead, getMCPServer(t.MCPServerToolset), rbac.MCPServerRead)

	urlProperty := stringProperty("Required. The MCP server's public http(s) URL, without credentials.")
	addTool(reg, server, &gomcp.Tool{
		Name: "fetch_mcp_server_info",
		Description: "Preview what an MCP server offers before adding it: connect to its URL and list its tools, prompts, " +
			"resources and supported MCP versions. Nothing is stored. Credentials are not accepted, so a server that " +
			"needs one must be added in the Agent Manager console.",
		Annotations: &gomcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(true)},
		InputSchema: createSchema(map[string]any{"url": urlProperty}, []string{"url"}),
	}, routeAction("POST /mcp-servers/fetch-server-info", rbac.MCPServerCreate), fetchMCPServerInfo(t.MCPServerToolset), rbac.MCPServerCreate)

	addTool(reg, server, &gomcp.Tool{
		Name: "create_mcp_server",
		Description: "Add an MCP server to your organization, or to one project. The server is asked what it offers, " +
			"as fetch_mcp_server_info does, and its tools, prompts and resources are stored with it. " +
			"Credentials are not accepted: a server that needs one must be added in the Agent Manager console.",
		Annotations: writeTool(),
		InputSchema: createSchema(map[string]any{
			"server_id":    stringProperty("Required. Unique id for the server: lowercase letters, digits and '-', starting with a letter."),
			"display_name": stringProperty("Required. Human-readable name."),
			"url":          urlProperty,
			"description":  stringProperty("Optional. What the server is for."),
			"project_name": stringProperty("Optional. Project the server belongs to, from list_projects; left out, it belongs to the organization. It cannot change later."),
		}, []string{"server_id", "display_name", "url"}),
	}, audit.ActionMCPServerCreate, createMCPServer(t.MCPServerToolset), rbac.MCPServerCreate)

	addTool(reg, server, &gomcp.Tool{
		Name: "update_mcp_server",
		Description: "Change an MCP server's display name, description or URL. A field left out keeps its current value, " +
			"and a stored credential is kept untouched. A url, even the current one, is asked what it offers and the stored tools are refreshed, " +
			"except on a server with a stored credential: the request is sent without it, so its current url is not asked again and the stored tools stay as they are. " +
			"The URL of a server with a stored credential can only be changed in the Agent Manager console.",
		Annotations: writeTool(),
		InputSchema: createSchema(map[string]any{
			"server_id":    stringProperty("Required. MCP server id from list_mcp_servers."),
			"display_name": stringProperty("Optional. New display name."),
			"description":  stringProperty("Optional. New description; an empty string clears it."),
			"url":          stringProperty("Optional. New public http(s) URL, without credentials."),
		}, []string{"server_id"}),
	}, audit.ActionMCPServerUpdate, updateMCPServer(t.MCPServerToolset), rbac.MCPServerUpdate)

	addTool(reg, server, &gomcp.Tool{
		Name:        "delete_mcp_server",
		Description: "Delete an MCP server and its stored credential. Refused while something still uses it. This cannot be undone.",
		Annotations: destructiveTool(),
		InputSchema: createSchema(map[string]any{
			"server_id": stringProperty("Required. MCP server id from list_mcp_servers."),
		}, []string{"server_id"}),
	}, routeAction("DELETE /mcp-servers/{mcpServerId}", rbac.MCPServerDelete), deleteMCPServer(t.MCPServerToolset), rbac.MCPServerDelete)
}

func boolPtr(b bool) *bool { return &b }

// requireUpstreamURL is the trimmed URL, refused when it carries what could be a credential: this surface never takes
// one, and a URL is stored and shown as given.
func requireUpstreamURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("url is required")
	}
	if urlCarriesCredential(raw) {
		return "", fmt.Errorf("url must not carry credentials (user info, a key or token query parameter, or a fragment). " +
			"Add a server that needs a credential in the Agent Manager console")
	}
	// Refused before anything else reads it: a parse error quotes the URL, and with it any credential it carries,
	// so the refusal says only what is wrong, and no probe, log or audit record sees the cause.
	if _, err := ssrf.ValidateURLShape(raw); err != nil {
		return "", fmt.Errorf("url must be an absolute http(s) URL with a host and no user info: %w", ssrf.ErrInvalidURL)
	}
	return raw, nil
}

// urlCarriesCredential reports whether raw has user info, a fragment or a credential-named query parameter, which
// redactURL would take out. A URL that does not parse is false here, and refused by requireUpstreamURL after.
func urlCarriesCredential(raw string) bool {
	u, err := neturl.Parse(raw)
	if err != nil {
		return false
	}
	if u.User != nil || u.Fragment != "" {
		return true
	}
	for name := range u.Query() {
		lower := strings.ToLower(name)
		for _, hint := range credentialQueryHints {
			if strings.Contains(lower, hint) {
				return true
			}
		}
	}
	return false
}

func toFetchMCPServerInfoOutput(info *models.MCPServerInfo) fetchMCPServerInfoOutput {
	out := fetchMCPServerInfoOutput{SupportedVersions: info.SupportedVersions, Tools: []mcpToolItem{}}
	out.ServerName, _ = info.ServerInfo["name"].(string)
	out.ServerVersion, _ = info.ServerInfo["version"].(string)
	for _, tool := range info.Tools {
		name, _ := tool["name"].(string)
		description, _ := tool["description"].(string)
		out.Tools = append(out.Tools, mcpToolItem{Name: name, Description: description})
	}
	out.Prompts = namesOf(info.Prompts)
	out.Resources = namesOf(info.Resources)
	out.ToolsListed = info.Listed.Tools
	if !info.Listed.Tools {
		out.Note = toolsNotListedNote
	}
	return out
}

// namesOf are the names of prompts or resources: a resource is named by its name, or else its URI.
func namesOf(entries []map[string]any) []string {
	var out []string
	for _, e := range entries {
		for _, key := range []string{"name", "uri"} {
			if v, ok := e[key].(string); ok && v != "" {
				out = append(out, v)
				break
			}
		}
	}
	return out
}

// probeMCPServer asks the server at url what it offers, for a create or update that stores it, and records the
// probe beside the request's own record, as the REST flow records fetch-server-info before the write.
func probeMCPServer(ctx context.Context, handler MCPServerToolsetHandler, toolName, ouID, url string) (*models.MCPServerInfo, error) {
	info, err := handler.FetchMCPServerInfo(ctx, ouID, url)
	audit.RecordAncillary(ctx, routeAction("POST /mcp-servers/fetch-server-info", rbac.MCPServerCreate),
		audit.SurfaceOpt(audit.SurfaceMCP),
		audit.Detail("tool", toolName),
		audit.Detail("url", redactURL(url)),
		audit.Result(err),
	)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, fmt.Errorf("the MCP server service returned an empty response")
	}
	return info, nil
}

// applyMCPServerInfo stores what a server reported it offers on in. A list the server did not answer is stored empty.
func applyMCPServerInfo(in *repositories.MCPServerInput, info *models.MCPServerInfo) error {
	in.SpecVersions = info.SupportedVersions
	in.Tools, in.Prompts, in.Resources, in.ServerInfo = nil, nil, nil, nil
	for _, f := range []struct {
		dst  *json.RawMessage
		list []map[string]any
	}{{&in.Tools, info.Tools}, {&in.Prompts, info.Prompts}, {&in.Resources, info.Resources}} {
		if f.list == nil {
			continue
		}
		raw, err := json.Marshal(f.list)
		if err != nil {
			return err
		}
		*f.dst = raw
	}
	if len(info.ServerInfo) > 0 {
		raw, err := json.Marshal(info.ServerInfo)
		if err != nil {
			return err
		}
		in.ServerInfo = raw
	}
	return nil
}

func fetchMCPServerInfo(handler MCPServerToolsetHandler) func(context.Context, *gomcp.CallToolRequest, fetchMCPServerInfoInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input fetchMCPServerInfoInput) (*gomcp.CallToolResult, any, error) {
		url, err := requireUpstreamURL(input.URL)
		if err != nil {
			return nil, nil, err
		}
		info, err := handler.FetchMCPServerInfo(ctx, resolveOUID(ctx), url)
		if err != nil {
			return nil, nil, wrapToolError("fetch_mcp_server_info", err)
		}
		if info == nil {
			return nil, nil, fmt.Errorf("fetch_mcp_server_info: MCP server service returned an empty response")
		}
		return handleToolResult(toFetchMCPServerInfoOutput(info), nil)
	}
}

func createMCPServer(handler MCPServerToolsetHandler) func(context.Context, *gomcp.CallToolRequest, createMCPServerInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input createMCPServerInput) (*gomcp.CallToolResult, any, error) {
		serverID := strings.TrimSpace(input.ServerID)
		if serverID == "" {
			return nil, nil, fmt.Errorf("server_id is required")
		}
		if err := utils.ValidateResourceName(serverID, "MCP server"); err != nil {
			return nil, nil, err
		}
		displayName := strings.TrimSpace(input.DisplayName)
		if displayName == "" {
			return nil, nil, fmt.Errorf("display_name is required")
		}
		url, err := requireUpstreamURL(input.URL)
		if err != nil {
			return nil, nil, err
		}
		in := repositories.MCPServerInput{
			Handle: serverID, Project: strings.TrimSpace(input.ProjectName), DisplayName: displayName,
			Upstream: models.MCPServerUpstream{URL: url},
		}
		if d := normalizeOptionalString(input.Description); d != nil {
			in.Description = *d
		}
		ouID := resolveOUID(ctx)
		info, err := probeMCPServer(ctx, handler, "create_mcp_server", ouID, url)
		if err != nil {
			return nil, nil, wrapToolError("create_mcp_server", err)
		}
		if err := applyMCPServerInfo(&in, info); err != nil {
			return nil, nil, fmt.Errorf("create_mcp_server: %w", err)
		}
		s, err := handler.CreateMCPServer(ctx, ouID, in)
		if err != nil {
			return nil, nil, wrapToolError("create_mcp_server", err)
		}
		if s == nil {
			return nil, nil, fmt.Errorf("create_mcp_server: MCP server service returned an empty response")
		}
		return handleToolResult(writtenMCPServerOutputOf(s, info), nil)
	}
}

// writtenMCPServerOutputOf is the server as written, with a note when probed, which info is, and its tools list got
// no answer. Without a probe, info is nil.
func writtenMCPServerOutputOf(s *models.MCPServerResponse, info *models.MCPServerInfo) writtenMCPServerOutput {
	out := writtenMCPServerOutput{Server: toMCPServerItem(s)}
	if info != nil && !info.Listed.Tools {
		out.Note = toolsNotListedNote
	}
	return out
}

// hasStoredCredential reports whether the server sends a stored credential upstream.
func hasStoredCredential(s *models.MCPServerResponse) bool {
	return s.Upstream.Auth != nil && s.Upstream.Auth.SecretID != nil
}

func updateMCPServer(handler MCPServerToolsetHandler) func(context.Context, *gomcp.CallToolRequest, updateMCPServerInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input updateMCPServerInput) (*gomcp.CallToolResult, any, error) {
		serverID := strings.TrimSpace(input.ServerID)
		if serverID == "" {
			return nil, nil, fmt.Errorf("server_id is required. Call list_mcp_servers to see valid servers")
		}
		if input.DisplayName == nil && input.Description == nil && input.URL == nil {
			return nil, nil, fmt.Errorf("give display_name, description or url to change")
		}
		ouID := resolveOUID(ctx)
		// The update replaces the whole server, so it starts from the stored one. Its auth is kept as stored,
		// with no value, which keeps the stored credential.
		stored, err := handler.GetMCPServer(ctx, ouID, serverID)
		if err != nil {
			return nil, nil, wrapToolError("update_mcp_server", err)
		}
		if stored == nil {
			return nil, nil, fmt.Errorf("update_mcp_server: MCP server service returned an empty response")
		}
		// The update is built from this read, so it is applied only if the server has not changed since: the
		// repository compares the revision when it locks the row, after any probe, and refuses a stale one.
		in := repositories.MCPServerInput{
			Handle: stored.Handle, Project: stored.ProjectName, DisplayName: stored.DisplayName,
			Description: stored.Description, Upstream: stored.Upstream, SpecVersions: stored.SpecVersions,
			Tools: stored.Tools, Prompts: stored.Prompts, Resources: stored.Resources, ServerInfo: stored.ServerInfo,
			ExpectedUpdatedAt: stored.UpdatedAt,
		}
		if a := stored.Upstream.Auth; a != nil {
			in.Upstream.Auth = &models.MCPServerAuth{Type: a.Type, Header: a.Header, SecretID: a.SecretID}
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
		var info *models.MCPServerInfo
		if input.URL != nil {
			url, err := requireUpstreamURL(*input.URL)
			if err != nil {
				return nil, nil, err
			}
			moved := url != stored.Upstream.URL
			// The stored credential would be sent to the new URL, so only the console, where the credential
			// can be re-entered, may move it.
			if moved && hasStoredCredential(stored) {
				return nil, nil, fmt.Errorf("update_mcp_server: this server has a stored credential, which would be sent to the new URL. " +
					"Change its URL in the Agent Manager console")
			}
			// A new URL is asked what it offers. So is the current one, which retries a probe whose tools list got
			// no answer, unless the server has a stored credential: this probe sends none, so the server would
			// refuse it, and the stored lists stay as they are.
			if moved || !hasStoredCredential(stored) {
				info, err = probeMCPServer(ctx, handler, "update_mcp_server", ouID, url)
				if err != nil {
					return nil, nil, wrapToolError("update_mcp_server", err)
				}
				if err := applyMCPServerInfo(&in, info); err != nil {
					return nil, nil, fmt.Errorf("update_mcp_server: %w", err)
				}
				in.Upstream.URL = url
			}
		}
		s, err := handler.UpdateMCPServer(ctx, ouID, in)
		if err != nil {
			return nil, nil, wrapToolError("update_mcp_server", err)
		}
		if s == nil {
			return nil, nil, fmt.Errorf("update_mcp_server: MCP server service returned an empty response")
		}
		return handleToolResult(writtenMCPServerOutputOf(s, info), nil)
	}
}

func deleteMCPServer(handler MCPServerToolsetHandler) func(context.Context, *gomcp.CallToolRequest, mcpServerIDInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input mcpServerIDInput) (*gomcp.CallToolResult, any, error) {
		serverID := strings.TrimSpace(input.ServerID)
		if serverID == "" {
			return nil, nil, fmt.Errorf("server_id is required. Call list_mcp_servers to see valid servers")
		}
		if err := handler.DeleteMCPServer(ctx, resolveOUID(ctx), serverID); err != nil {
			return nil, nil, wrapToolError("delete_mcp_server", err)
		}
		return handleToolResult(deletedMCPServerOutput{ID: serverID, Deleted: true}, nil)
	}
}

// mcpEntries decodes a server's tools, prompts or resources list.
func mcpEntries(raw json.RawMessage) []map[string]any {
	var out []map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func toMCPServerItem(s *models.MCPServerResponse) mcpServerItem {
	return mcpServerItem{ID: s.Handle, Name: s.DisplayName, ToolCount: len(mcpEntries(s.Tools))}
}

func listMCPServers(handler MCPServerToolsetHandler) func(context.Context, *gomcp.CallToolRequest, listMCPServersInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input listMCPServersInput) (*gomcp.CallToolResult, any, error) {
		limit, offset, err := resolvePagination(input.Limit, input.Offset)
		if err != nil {
			return nil, nil, err
		}
		servers, total, err := handler.ListMCPServers(ctx, resolveOUID(ctx), int32(limit), int32(offset))
		if err != nil {
			return nil, nil, wrapToolError("list_mcp_servers", err)
		}
		items := make([]mcpServerItem, 0, len(servers))
		for _, s := range servers {
			if s != nil {
				items = append(items, toMCPServerItem(s))
			}
		}
		return handleToolResult(listMCPServersOutput{Total: total, Servers: items}, nil)
	}
}

// entryNames are the names of a server's prompts or resources: a resource is named by its name, or else its URI.
func entryNames(raw json.RawMessage) []string {
	var out []string
	for _, e := range mcpEntries(raw) {
		for _, key := range []string{"name", "uri"} {
			if v, ok := e[key].(string); ok && v != "" {
				out = append(out, v)
				break
			}
		}
	}
	return out
}

func getMCPServer(handler MCPServerToolsetHandler) func(context.Context, *gomcp.CallToolRequest, getMCPServerInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input getMCPServerInput) (*gomcp.CallToolResult, any, error) {
		serverID := strings.TrimSpace(input.ServerID)
		if serverID == "" {
			return nil, nil, fmt.Errorf("server_id is required. Call list_mcp_servers to see valid servers")
		}
		s, err := handler.GetMCPServer(ctx, resolveOUID(ctx), serverID)
		if err != nil {
			return nil, nil, wrapToolError("get_mcp_server", err)
		}
		if s == nil {
			return nil, nil, fmt.Errorf("get_mcp_server: MCP server service returned an empty response")
		}
		out := getMCPServerOutput{
			mcpServerItem: toMCPServerItem(s), Description: s.Description,
			UpstreamURL:     redactURL(s.Upstream.URL),
			UpstreamAuth:    s.Upstream.Auth != nil && s.Upstream.Auth.SecretID != nil,
			MCPSpecVersions: s.SpecVersions,
			Tools:           []mcpToolItem{},
			Prompts:         entryNames(s.Prompts),
			Resources:       entryNames(s.Resources),
		}
		for _, tool := range mcpEntries(s.Tools) {
			name, _ := tool["name"].(string)
			description, _ := tool["description"].(string)
			out.Tools = append(out.Tools, mcpToolItem{Name: name, Description: description})
		}
		return handleToolResult(out, nil)
	}
}
