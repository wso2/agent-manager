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

type listMCPServersInput struct {
	Limit  *int `json:"limit,omitempty"`
	Offset *int `json:"offset,omitempty"`
}

type getMCPServerInput struct {
	ServerID string `json:"server_id"`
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
