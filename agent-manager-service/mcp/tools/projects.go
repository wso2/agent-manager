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
	"fmt"
	"strings"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

type listProjectsInput struct {
	Limit  *int `json:"limit,omitempty"`
	Offset *int `json:"offset,omitempty"`
}
type createProjectInput struct {
	ProjectName string  `json:"project_name"`
	DisplayName string  `json:"display_name"`
	Description *string `json:"description"`
}

type listProjectItem struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

// createdProject is a project as create_project returns it.
type createdProject struct {
	UUID        string    `json:"uuid"`
	Name        string    `json:"name"`
	DisplayName string    `json:"displayName"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"createdAt"`
}

func projectOutput(p *models.ProjectResponse) createdProject {
	if p == nil {
		return createdProject{}
	}
	return createdProject{UUID: p.UUID, Name: p.Name, DisplayName: p.DisplayName, Description: p.Description, CreatedAt: p.CreatedAt}
}

type listProjectsOutput struct {
	Total    int32             `json:"total"`
	Projects []listProjectItem `json:"projects"`
}

func (t *Toolsets) registerProjectTools(server *gomcp.Server, reg *toolRegistry) {
	addTool(reg, server, &gomcp.Tool{
		Name: "list_projects",
		Description: "List projects in your organization (resolved from the caller's token). " +
			"A project is a logical container that groups agents and related resources within an organization. " +
			"Supports pagination with `limit` and `offset`.",
		InputSchema: createSchema(map[string]any{
			"limit":  intProperty(fmt.Sprintf("Optional. Max projects to return (default %d, min %d, max %d).", utils.DefaultLimit, utils.MinLimit, utils.MaxLimit)),
			"offset": intProperty(fmt.Sprintf("Optional. Pagination offset (default %d, min %d).", utils.DefaultOffset, utils.MinOffset)),
		}, nil),
	}, audit.ActionProjectRead, listProjects(t.ProjectToolset), rbac.ProjectRead)

	addTool(reg, server, &gomcp.Tool{
		Name: "create_project",
		Description: "Create a new project in your organization (resolved from the caller's token). " +
			"A project is a logical container for agents and related resources within an organization.",
		InputSchema: createSchema(map[string]any{
			"project_name": stringProperty("Required. Unique name for the project."),
			"display_name": stringProperty("Required. Project display name."),
			"description":  stringProperty("Optional. Project description."),
		}, []string{"project_name", "display_name"}),
	}, audit.ActionProjectCreate, createProject(t.ProjectToolset), rbac.ProjectCreate)
}

func listProjects(handler ProjectToolsetHandler) func(context.Context, *gomcp.CallToolRequest, listProjectsInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input listProjectsInput) (*gomcp.CallToolResult, any, error) {
		ouID := resolveOUID(ctx)

		limit, offset, err := resolvePagination(input.Limit, input.Offset)
		if err != nil {
			return nil, nil, err
		}
		// Calls the service-layer interface
		projects, total, err := handler.ListProjects(ctx, ouID, limit, offset)
		if err != nil {
			return nil, nil, wrapToolError("list_projects", err)
		}
		// Format the response recieved from service layer.
		formatted := make([]listProjectItem, 0, len(projects))
		for _, project := range projects {
			if project == nil {
				continue
			}
			formatted = append(formatted, listProjectItem{
				Name:      project.Name,
				CreatedAt: project.CreatedAt,
			})
		}
		response := listProjectsOutput{
			Total:    total,
			Projects: formatted,
		}
		return handleToolResult(response, nil)
	}
}

func createProject(handler ProjectToolsetHandler) func(context.Context, *gomcp.CallToolRequest, createProjectInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input createProjectInput) (*gomcp.CallToolResult, any, error) {
		ouID := resolveOUID(ctx)
		projectName := strings.TrimSpace(input.ProjectName)
		displayName := strings.TrimSpace(input.DisplayName)

		if projectName == "" {
			return nil, nil, fmt.Errorf("project_name is required")
		}
		if err := utils.ValidateResourceName(projectName, "project"); err != nil {
			return nil, nil, err
		}
		if displayName == "" {
			return nil, nil, fmt.Errorf("display_name is required")
		}
		req := apiv1.CreateProjectRequest{
			Name:        projectName,
			DisplayName: displayName,
			Description: normalizeOptionalString(input.Description),
		}
		project, err := handler.CreateProject(ctx, ouID, req)
		if err != nil {
			return nil, nil, wrapToolError("create_project", err)
		}
		response := map[string]any{
			"project": projectOutput(project),
		}
		return handleToolResult(response, nil)
	}
}
