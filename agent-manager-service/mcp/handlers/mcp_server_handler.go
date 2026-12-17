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

package handlers

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

type MCPServerHandler struct {
	servers services.MCPServerService
}

func NewMCPServerHandler(servers services.MCPServerService) *MCPServerHandler {
	return &MCPServerHandler{servers: servers}
}

// ListMCPServers lists every MCP server of the organization, its own and every project's: the tool takes no
// project, and a server it can't list it can't name.
func (h *MCPServerHandler) ListMCPServers(ctx context.Context, ouID string, limit, offset int32) ([]*models.MCPServerResponse, int32, error) {
	return h.servers.List(ctx, ouID, repositories.MCPServerListFilter{AllProjects: true}, limit, offset)
}

func (h *MCPServerHandler) GetMCPServer(ctx context.Context, ouID, handle string) (*models.MCPServerResponse, error) {
	return h.servers.Get(ctx, ouID, handle)
}
