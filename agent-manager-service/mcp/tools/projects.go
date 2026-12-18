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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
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

type projectNameInput struct {
	ProjectName string `json:"project_name"`
}

type updateProjectInput struct {
	ProjectName string  `json:"project_name"`
	DisplayName *string `json:"display_name,omitempty"`
	Description *string `json:"description,omitempty"`
}

type deletedProjectOutput struct {
	ProjectName string `json:"project_name"`
	Deleted     bool   `json:"deleted"`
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

	addTool(reg, server, &gomcp.Tool{
		Name: "get_project",
		Description: "Get one project of your organization: its display name, description and when it was created. " +
			"Call list_projects to see valid project names.",
		Annotations: readOnlyTool(),
		InputSchema: createSchema(map[string]any{
			"project_name": stringProperty("Required. Project name from list_projects."),
		}, []string{"project_name"}),
	}, audit.ActionProjectRead, getProject(t.ProjectToolset), rbac.ProjectRead)

	addTool(reg, server, &gomcp.Tool{
		Name: "update_project",
		Description: "Change a project's display name or description. A field left out keeps its current value; " +
			"the project name itself cannot change.",
		Annotations: writeTool(),
		InputSchema: createSchema(map[string]any{
			"project_name": stringProperty("Required. Name of the project to change, from list_projects."),
			"display_name": stringProperty("Optional. New display name."),
			"description":  stringProperty("Optional. New description; an empty string clears it."),
		}, []string{"project_name"}),
	}, routeAction("PUT /projects/{projName}", rbac.ProjectUpdate), updateProject(t.ProjectToolset), rbac.ProjectUpdate)

	addTool(reg, server, &gomcp.Tool{
		Name: "delete_project",
		Description: "Delete a project of your organization. Refused while the project still has agents: delete them first " +
			"with delete_agent. This cannot be undone.",
		Annotations: destructiveTool(),
		InputSchema: createSchema(map[string]any{
			"project_name": stringProperty("Required. Name of the project to delete, from list_projects."),
		}, []string{"project_name"}),
	}, audit.ActionProjectDelete, deleteProject(t.ProjectToolset), rbac.ProjectDelete)
}

// requireProjectName is the trimmed project name, or an error naming the tool that lists them.
func requireProjectName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("project_name is required. Call list_projects to see valid projects")
	}
	return name, nil
}

func getProject(handler ProjectToolsetHandler) func(context.Context, *gomcp.CallToolRequest, projectNameInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input projectNameInput) (*gomcp.CallToolResult, any, error) {
		projectName, err := requireProjectName(input.ProjectName)
		if err != nil {
			return nil, nil, err
		}
		project, err := handler.GetProject(ctx, resolveOUID(ctx), projectName)
		if err != nil {
			return nil, nil, wrapToolError("get_project", err)
		}
		if project == nil {
			return nil, nil, fmt.Errorf("get_project: project service returned an empty response")
		}
		return handleToolResult(map[string]any{"project": projectOutput(project)}, nil)
	}
}

func updateProject(handler ProjectToolsetHandler) func(context.Context, *gomcp.CallToolRequest, updateProjectInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input updateProjectInput) (*gomcp.CallToolResult, any, error) {
		projectName, err := requireProjectName(input.ProjectName)
		if err != nil {
			return nil, nil, err
		}
		if input.DisplayName == nil && input.Description == nil {
			return nil, nil, fmt.Errorf("give display_name or description to change")
		}
		ouID := resolveOUID(ctx)
		// The update replaces the display name, so an omitted one is the stored one.
		stored, err := handler.GetProject(ctx, ouID, projectName)
		if err != nil {
			return nil, nil, wrapToolError("update_project", err)
		}
		if stored == nil {
			return nil, nil, fmt.Errorf("update_project: project service returned an empty response")
		}
		req := apiv2.UpdateProjectRequest{DisplayName: stored.DisplayName}
		if input.DisplayName != nil {
			req.DisplayName = strings.TrimSpace(*input.DisplayName)
		}
		if input.Description != nil {
			description := strings.TrimSpace(*input.Description)
			req.Description = &description
		}
		if err := utils.ValidateProjectUpdatePayload(req); err != nil {
			return nil, nil, err
		}
		project, err := handler.UpdateProject(ctx, ouID, projectName, req)
		if err != nil {
			return nil, nil, wrapToolError("update_project", err)
		}
		return handleToolResult(map[string]any{"project": projectOutput(project)}, nil)
	}
}

func deleteProject(handler ProjectToolsetHandler) func(context.Context, *gomcp.CallToolRequest, projectNameInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input projectNameInput) (*gomcp.CallToolResult, any, error) {
		projectName, err := requireProjectName(input.ProjectName)
		if err != nil {
			return nil, nil, err
		}
		if err := handler.DeleteProject(ctx, resolveOUID(ctx), projectName); err != nil {
			return nil, nil, wrapToolError("delete_project", err)
		}
		return handleToolResult(deletedProjectOutput{ProjectName: projectName, Deleted: true}, nil)
	}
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
		req := apiv2.CreateProjectRequest{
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
