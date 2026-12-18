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
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	reqlogger "github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// input structs
type listProjectAgentPairsInput struct {
	ProjectSearch string `json:"project_search"`
	AgentSearch   string `json:"agent_search"`
	ProjectLimit  *int   `json:"project_limit"`
	ProjectOffset *int   `json:"project_offset"`
	AgentLimit    *int   `json:"agent_limit"`
	AgentOffset   *int   `json:"agent_offset"`
}

type listAgentsInput struct {
	ProjectName string `json:"project_name"`
	Limit       *int   `json:"limit,omitempty"`
	Offset      *int   `json:"offset,omitempty"`
}
type createExternalAgentInput struct {
	ProjectName string  `json:"project_name"`
	AgentName   string  `json:"agent_name"`
	DisplayName string  `json:"display_name"`
	Description *string `json:"description"`
	// Language is accepted and ignored: it chose the setup guide the tool
	// returned before traces left the stack, and callers may still send it.
	Language    string `json:"language"`
	Environment string `json:"environment"`
}

type agentRefInput struct {
	ProjectName string `json:"project_name"`
	AgentName   string `json:"agent_name"`
}

type updateAgentInput struct {
	ProjectName string             `json:"project_name"`
	AgentName   string             `json:"agent_name"`
	DisplayName *string            `json:"display_name,omitempty"`
	Description *string            `json:"description,omitempty"`
	Labels      *map[string]string `json:"labels,omitempty"`
}

// output structs and helpers
type listAgentItem struct {
	Name         string             `json:"name"`
	Provisioning apiv1.Provisioning `json:"provisioning"`
}
type listAgentsOutput struct {
	Total       int32           `json:"total"`
	ProjectName string          `json:"project_name"`
	Agents      []listAgentItem `json:"agents"`
}
type projectAgentPair struct {
	ProjectName string `json:"project_name"`
	AgentName   string `json:"agent_name"`
}
type listProjectAgentPairsOutput struct {
	Pairs []projectAgentPair `json:"pairs"`
	Count int                `json:"count"`
	// Complete is false when the page left projects or agents out, so a caller
	// never mistakes one page for the whole organization.
	Complete               bool     `json:"complete"`
	MoreProjects           bool     `json:"more_projects,omitempty"`
	ProjectsWithMoreAgents []string `json:"projects_with_more_agents,omitempty"`
	Note                   string   `json:"note,omitempty"`
}
type tokenDetails struct {
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
}
type createExternalAgentOutput struct {
	ProjectName  string        `json:"project_name"`
	AgentName    string        `json:"agent_name"`
	TokenDetails *tokenDetails `json:"token_details,omitempty"`
	// Note says why there is no span key and how to get one later.
	Note string `json:"note,omitempty"`
}

// agentRepositoryOutput is where a platform-hosted agent is built from. The URL has what could carry a
// credential taken out, and the reference to the stored git credential is never returned.
type agentRepositoryOutput struct {
	URL     string `json:"url,omitempty"`
	Branch  string `json:"branch,omitempty"`
	AppPath string `json:"app_path,omitempty"`
}

type agentProvisioningOutput struct {
	Type       string                 `json:"type"`
	Repository *agentRepositoryOutput `json:"repository,omitempty"`
}

type agentTypeOutput struct {
	Type     string `json:"type,omitempty"`
	SubType  string `json:"sub_type,omitempty"`
	Language string `json:"language,omitempty"`
}

// agentConfigurationOutput is what an agent's runtime configuration switches on, without its environment
// variables, which may hold secrets.
type agentConfigurationOutput struct {
	AutoInstrumentation *bool `json:"auto_instrumentation,omitempty"`
	APIKeySecurity      *bool `json:"api_key_security,omitempty"`
	OAuthSecurity       *bool `json:"oauth_security,omitempty"`
}

type agentOutput struct {
	Name           string                    `json:"name"`
	DisplayName    string                    `json:"display_name,omitempty"`
	Description    string                    `json:"description,omitempty"`
	ProjectName    string                    `json:"project_name"`
	Status         string                    `json:"status,omitempty"`
	CreatedAt      time.Time                 `json:"created_at"`
	CreatedBy      string                    `json:"created_by,omitempty"`
	Provisioning   agentProvisioningOutput   `json:"provisioning"`
	Type           agentTypeOutput           `json:"type"`
	Labels         map[string]string         `json:"labels,omitempty"`
	IdentitySource string                    `json:"identity_source,omitempty"`
	Configuration  *agentConfigurationOutput `json:"configuration,omitempty"`
}

type deletedAgentOutput struct {
	ProjectName string `json:"project_name"`
	AgentName   string `json:"agent_name"`
	Deleted     bool   `json:"deleted"`
}

const (
	// spanKeyWait is how long create_external_agent waits for a span key.
	spanKeyWait = 5 * time.Second
	// spanKeyLifetime is how long that key lasts.
	spanKeyLifetime = 365 * 24 * time.Hour
)

func (t *Toolsets) registerAgentTools(server *gomcp.Server, reg *toolRegistry) {
	addTool(reg, server, &gomcp.Tool{
		Name: "list_agents",
		Description: "List agents in a project. " +
			"An agent is an AI application registered in Agent Manager. Provisioning indicates whether the platform hosts the agent internally or the agent runs externally.",
		InputSchema: createSchema(map[string]any{
			"project_name": stringProperty("Required. Project name to list agents from."),
			"limit":        intProperty(fmt.Sprintf("Optional. Max agents to return (default %d, min %d, max %d).", utils.DefaultLimit, utils.MinLimit, utils.MaxLimit)),
			"offset":       intProperty(fmt.Sprintf("Optional. Pagination offset (default %d, min %d).", utils.DefaultOffset, utils.MinOffset)),
		}, []string{"project_name"}),
	}, audit.ActionAgentRead, listAgents(t.AgentToolset), rbac.AgentRead)
	t.registerAgentLifecycleTools(server, reg)

	if t.ProjectToolset != nil {
		addTool(reg, server, &gomcp.Tool{
			Name: "list_project_agent_pairs",
			Description: "List project-agent name pairs within your organization (resolved from the caller's token), with optional project and agent name filters. " +
				"Each pair shows the project and the registered agent inside that project. " +
				"Results are paged: when `complete` is false, page on with project_offset or agent_offset before treating the list as the whole organization.",
			InputSchema: createSchema(map[string]any{
				"project_search": stringProperty("Optional. Filter project names by substring (case-insensitive)."),
				"agent_search":   stringProperty("Optional. Filter agent names by substring (case-insensitive)."),
				"project_limit":  intProperty(fmt.Sprintf("Optional. Max projects to return (default %d, min %d, max %d).", utils.DefaultLimit, utils.MinLimit, utils.MaxLimit)),
				"project_offset": intProperty(fmt.Sprintf("Optional. Project pagination offset (default %d, min %d, max %d).", utils.DefaultOffset, utils.MinOffset, math.MaxInt32)),
				"agent_limit":    intProperty(fmt.Sprintf("Optional. Max agents per project to return (default %d, min %d, max %d).", utils.DefaultLimit, utils.MinLimit, utils.MaxLimit)),
				"agent_offset":   intProperty(fmt.Sprintf("Optional. Agent pagination offset within each project (default %d, min %d, max %d).", utils.DefaultOffset, utils.MinOffset, math.MaxInt32)),
			}, nil),
		}, audit.ActionAgentRead, listProjectAgentPairs(t.AgentToolset, t.ProjectToolset), rbac.AgentRead, rbac.ProjectRead)
	}
	// needs the environment toolset to resolve the token environment
	if t.EnvironmentToolset != nil {
		addTool(reg, server, &gomcp.Tool{
			Name: "create_external_agent",
			Description: "Register an external agent in a project. " +
				"Returns the agent identity and a span key the agent sends its traces with. " +
				"When observability is off, or its data plane doesn't answer within 5 seconds, the agent is still created and a note says how to get a key later.",
			InputSchema: createSchema(map[string]any{
				"project_name": stringProperty("Required. Project name where the agent will be registered."),
				"agent_name":   stringProperty("Required. Unique name for the agent."),
				"display_name": stringProperty("Required. Human-readable display name for the agent."),
				"description":  stringProperty("Optional. Short description about what the agent does."),
				"language":     stringProperty("Optional. Ignored; accepted so existing callers keep working."),
				"environment":  stringProperty("Optional. Environment the span key is scoped to. If omitted, the organization's only environment is used; required when more than one environment is configured. Use list_environments to discover valid names."),
			}, []string{"project_name", "agent_name", "display_name"}),
		}, audit.ActionAgentCreate, createExternalAgent(t.AgentToolset, t.EnvironmentToolset), rbac.AgentCreate, rbac.AgentTokenManage)
	}
}

// registerAgentLifecycleTools registers the tools that read, change and delete one agent.
func (t *Toolsets) registerAgentLifecycleTools(server *gomcp.Server, reg *toolRegistry) {
	agentRef := map[string]any{
		"project_name": stringProperty("Required. Project the agent is in, from list_projects."),
		"agent_name":   stringProperty("Required. Agent name, from list_agents or list_project_agent_pairs."),
	}
	addTool(reg, server, &gomcp.Tool{
		Name: "get_agent",
		Description: "Get one agent's details: display name, description, status, provisioning (platform-hosted " +
			"`internal` or `external`) with the repository a hosted agent is built from, its type, labels and which " +
			"runtime security and instrumentation it has switched on. Credentials and environment variables are never returned.",
		Annotations: readOnlyTool(),
		InputSchema: createSchema(agentRef, []string{"project_name", "agent_name"}),
	}, audit.ActionAgentRead, getAgent(t.AgentToolset), rbac.AgentRead)

	addTool(reg, server, &gomcp.Tool{
		Name: "update_agent",
		Description: "Change an agent's display name, description or labels. A field left out keeps its current value; " +
			"labels, when given, replace the agent's whole label set. The agent's name, provisioning and identity cannot change here.",
		Annotations: writeTool(),
		InputSchema: createSchema(map[string]any{
			"project_name": agentRef["project_name"],
			"agent_name":   agentRef["agent_name"],
			"display_name": stringProperty("Optional. New display name."),
			"description":  stringProperty("Optional. New description; an empty string clears it."),
			"labels": map[string]any{
				"type":                 "object",
				"description":          "Optional. The agent's new labels, key to value; they replace the current set. {} removes every label.",
				"additionalProperties": map[string]any{"type": "string"},
			},
		}, []string{"project_name", "agent_name"}),
	}, audit.ActionAgentUpdate, updateAgent(t.AgentToolset), rbac.AgentUpdate)

	addTool(reg, server, &gomcp.Tool{
		Name: "delete_agent",
		Description: "Delete an agent with its configurations, deployments and identities. " +
			"This cannot be undone.",
		Annotations: destructiveTool(),
		InputSchema: createSchema(agentRef, []string{"project_name", "agent_name"}),
	}, audit.ActionAgentDelete, deleteAgent(t.AgentToolset), rbac.AgentDelete)
}

// agentRef is the trimmed project and agent names, or an error naming the tools that list them.
func agentRef(projectName, agentName string) (string, string, error) {
	projectName, err := requireProjectName(projectName)
	if err != nil {
		return "", "", err
	}
	agentName = strings.TrimSpace(agentName)
	if agentName == "" {
		return "", "", fmt.Errorf("agent_name is required. Call list_agents to see valid agents")
	}
	return projectName, agentName, nil
}

func toAgentOutput(a *models.AgentResponse) agentOutput {
	out := agentOutput{
		Name: a.Name, DisplayName: a.DisplayName, Description: a.Description, ProjectName: a.ProjectName,
		Status: a.Status, CreatedAt: a.CreatedAt, Labels: a.Labels,
		Provisioning: agentProvisioningOutput{Type: a.Provisioning.Type},
		Type:         agentTypeOutput{Type: a.Type.Type, SubType: a.Type.SubType, Language: a.Type.Language},
	}
	if r := a.Provisioning.Repository; r.Url != "" || r.Branch != "" || r.AppPath != "" {
		out.Provisioning.Repository = &agentRepositoryOutput{URL: redactURL(r.Url), Branch: r.Branch, AppPath: r.AppPath}
	}
	if a.CreatedBy != nil {
		out.CreatedBy = a.CreatedBy.Display
	}
	if a.Identity != nil {
		out.IdentitySource = string(a.Identity.Source)
	}
	if c := a.Configurations; c != nil {
		out.Configuration = &agentConfigurationOutput{
			AutoInstrumentation: c.EnableAutoInstrumentation,
			APIKeySecurity:      c.EnableApiKeySecurity,
			OAuthSecurity:       c.EnableOAuthSecurity,
		}
	}
	return out
}

func getAgent(handler AgentToolsetHandler) func(context.Context, *gomcp.CallToolRequest, agentRefInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input agentRefInput) (*gomcp.CallToolResult, any, error) {
		projectName, agentName, err := agentRef(input.ProjectName, input.AgentName)
		if err != nil {
			return nil, nil, err
		}
		agent, err := handler.GetAgent(ctx, resolveOUID(ctx), projectName, agentName)
		if err != nil {
			return nil, nil, wrapToolError("get_agent", err)
		}
		if agent == nil {
			return nil, nil, fmt.Errorf("get_agent: agent service returned an empty response")
		}
		return handleToolResult(map[string]any{"agent": toAgentOutput(agent)}, nil)
	}
}

func updateAgent(handler AgentToolsetHandler) func(context.Context, *gomcp.CallToolRequest, updateAgentInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input updateAgentInput) (*gomcp.CallToolResult, any, error) {
		projectName, agentName, err := agentRef(input.ProjectName, input.AgentName)
		if err != nil {
			return nil, nil, err
		}
		if input.DisplayName == nil && input.Description == nil && input.Labels == nil {
			return nil, nil, fmt.Errorf("give display_name, description or labels to change")
		}
		ouID := resolveOUID(ctx)
		// The update replaces the display name and description, so an omitted one is the stored one, as the REST
		// route reads the agent before it writes.
		stored, err := handler.GetAgent(ctx, ouID, projectName, agentName)
		if err != nil {
			return nil, nil, wrapToolError("update_agent", err)
		}
		if stored == nil {
			return nil, nil, fmt.Errorf("update_agent: agent service returned an empty response")
		}
		req := apiv1.UpdateAgentBasicInfoRequest{DisplayName: stored.DisplayName, Description: stored.Description}
		if input.DisplayName != nil {
			req.DisplayName = strings.TrimSpace(*input.DisplayName)
		}
		if input.Description != nil {
			req.Description = strings.TrimSpace(*input.Description)
		}
		// Nil labels keep the stored set.
		req.Labels = input.Labels
		if err := utils.ValidateAgentBasicInfoUpdatePayload(req); err != nil {
			return nil, nil, err
		}
		agent, err := handler.UpdateAgentBasicInfo(ctx, ouID, projectName, agentName, &req)
		if err != nil {
			return nil, nil, wrapToolError("update_agent", err)
		}
		if agent == nil {
			return nil, nil, fmt.Errorf("update_agent: agent service returned an empty response")
		}
		return handleToolResult(map[string]any{"agent": toAgentOutput(agent)}, nil)
	}
}

func deleteAgent(handler AgentToolsetHandler) func(context.Context, *gomcp.CallToolRequest, agentRefInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input agentRefInput) (*gomcp.CallToolResult, any, error) {
		projectName, agentName, err := agentRef(input.ProjectName, input.AgentName)
		if err != nil {
			return nil, nil, err
		}
		if err := handler.DeleteAgent(ctx, resolveOUID(ctx), projectName, agentName); err != nil {
			return nil, nil, wrapToolError("delete_agent", err)
		}
		return handleToolResult(deletedAgentOutput{ProjectName: projectName, AgentName: agentName, Deleted: true}, nil)
	}
}

func listAgents(handler AgentToolsetHandler) func(context.Context, *gomcp.CallToolRequest, listAgentsInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input listAgentsInput) (*gomcp.CallToolResult, any, error) {
		if input.ProjectName == "" {
			return nil, nil, fmt.Errorf("project_name is required")
		}
		ouID := resolveOUID(ctx)

		limit, offset, err := resolvePagination(input.Limit, input.Offset)
		if err != nil {
			return nil, nil, err
		}
		// Calls the service-layer interface
		agents, total, err := handler.ListAgents(ctx, ouID, input.ProjectName, int32(limit), int32(offset))
		if err != nil {
			return nil, nil, wrapToolError("list_agents", err)
		}
		formatted := make([]listAgentItem, 0, len(agents))
		for _, agent := range agents {
			if agent == nil {
				continue
			}
			formatted = append(formatted, listAgentItem{
				Name: agent.Name,
				Provisioning: apiv1.Provisioning{
					Type: agent.Provisioning.Type,
				},
			})
		}
		response := listAgentsOutput{
			Total:       total,
			ProjectName: input.ProjectName,
			Agents:      formatted,
		}
		return handleToolResult(response, nil)
	}
}

func listProjectAgentPairs(agentHandler AgentToolsetHandler, projectHandler ProjectToolsetHandler) func(context.Context, *gomcp.CallToolRequest, listProjectAgentPairsInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input listProjectAgentPairsInput) (*gomcp.CallToolResult, any, error) {
		projectLimit, projectOffset, err := resolveNamedPagination("project_", input.ProjectLimit, input.ProjectOffset)
		if err != nil {
			return nil, nil, err
		}
		agentLimit, agentOffset, err := resolveNamedPagination("agent_", input.AgentLimit, input.AgentOffset)
		if err != nil {
			return nil, nil, err
		}

		ouID := resolveOUID(ctx)
		projects, projectTotal, err := projectHandler.ListProjects(ctx, ouID, projectLimit, projectOffset)
		if err != nil {
			return nil, nil, wrapToolError("list_project_agent_pairs", err)
		}
		moreProjects := int(projectTotal) > projectOffset+len(projects)
		var projectsWithMoreAgents []string
		pairs := []projectAgentPair{}
		for _, project := range projects {
			if project == nil {
				continue
			}
			if !matchesSearch(project.Name, input.ProjectSearch) {
				continue
			}
			agents, agentTotal, err := agentHandler.ListAgents(ctx, ouID, project.Name, int32(agentLimit), int32(agentOffset))
			if err != nil {
				return nil, nil, wrapToolError("list_project_agent_pairs", err)
			}
			if int(agentTotal) > agentOffset+len(agents) {
				projectsWithMoreAgents = append(projectsWithMoreAgents, project.Name)
			}
			for _, agent := range agents {
				if agent == nil {
					continue
				}
				if !matchesSearch(agent.Name, input.AgentSearch) {
					continue
				}
				pairs = append(pairs, projectAgentPair{
					ProjectName: project.Name,
					AgentName:   agent.Name,
				})
			}
		}
		// A page that skipped earlier projects or agents is not the whole organization either, even when nothing follows.
		skippedEarlier := projectOffset > 0 || agentOffset > 0
		laterPages := moreProjects || len(projectsWithMoreAgents) > 0
		complete := !skippedEarlier && !laterPages
		note := ""
		switch {
		case laterPages:
			note = "This page is partial. Page on with project_offset (more_projects) or agent_offset (projects_with_more_agents) to see the rest"
		case skippedEarlier:
			note = "This is a later page: project_offset or agent_offset skipped earlier projects or agents. Start from offset 0 to see the whole organization"
		case len(pairs) == 0 && (input.ProjectSearch != "" || input.AgentSearch != ""):
			note = "No pairs matched the provided filters. Try a broader search"
		}
		return handleToolResult(listProjectAgentPairsOutput{
			Pairs:                  pairs,
			Count:                  len(pairs),
			Complete:               complete,
			MoreProjects:           moreProjects,
			ProjectsWithMoreAgents: projectsWithMoreAgents,
			Note:                   note,
		}, nil)
	}
}

func createExternalAgent(handler AgentToolsetHandler, envHandler EnvironmentToolsetHandler) func(context.Context, *gomcp.CallToolRequest, createExternalAgentInput) (*gomcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *gomcp.CallToolRequest, input createExternalAgentInput) (*gomcp.CallToolResult, any, error) {
		if input.ProjectName == "" {
			return nil, nil, fmt.Errorf("project_name is required")
		}
		agentName := strings.TrimSpace(input.AgentName)
		if agentName == "" {
			return nil, nil, fmt.Errorf("agent_name is required")
		}
		if err := utils.ValidateResourceName(agentName, "agent"); err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(input.DisplayName) == "" {
			return nil, nil, fmt.Errorf("display_name is required")
		}
		ouID := resolveOUID(ctx)

		// resolve the environment before creating the agent so a bad one
		// never leaves an agent behind
		environment, err := resolveTokenEnvironment(ctx, "create_external_agent", envHandler, ouID, input.Environment)
		if err != nil {
			return nil, nil, err
		}

		// external agent creation
		req := buildExternalAgentRequest(agentName, input.DisplayName, normalizeOptionalString(input.Description))
		if err := utils.ValidateAgentCreatePayload(req); err != nil {
			return nil, nil, err
		}

		if err := handler.CreateAgent(ctx, ouID, input.ProjectName, &req); err != nil {
			return nil, nil, wrapToolError("create_external_agent", err)
		}

		key, note := spanKey(ctx, ouID, input.ProjectName, agentName, environment)
		return handleToolResult(createExternalAgentOutput{
			ProjectName:  input.ProjectName,
			AgentName:    agentName,
			TokenDetails: key,
			Note:         note,
		}, nil)
	}
}

// spanKey asks the observability module for the agent's span key in the
// caller's organization ouID, waiting at most spanKeyWait; without a key it
// returns a note on how to get one later.
func spanKey(ctx context.Context, ouID, project, agent, environment string) (*tokenDetails, string) {
	issuer, ok := coreext.Lookup[spankeyv1.Issuer](spankeyv1.ID.ID())
	if !ok {
		return nil, "Observability is off, so the agent has no span key."
	}
	later := fmt.Sprintf("Get one later with Configure instrumentation on the agent's page in the console, or POST /api/v1/observability/agents/%s/span-key?project=%s.",
		agent, url.QueryEscape(project))
	if ouID == "" {
		return nil, "The agent has no span key yet: the caller's token names no organization. " + later
	}

	waitCtx, cancel := context.WithTimeout(ctx, spanKeyWait)
	defer cancel()
	key, err := issuer.AgentKey(waitCtx, spankeyv1.AgentKeyRequest{
		OrgID:    ouID,
		Project:  project,
		Agent:    agent,
		Lifetime: spanKeyLifetime,
	})
	switch {
	case errors.Is(err, spankeyv1.ErrNoAnswer):
		return nil, "The agent has no span key yet: the observability data plane didn't answer within 5 seconds. " + later
	case errors.Is(err, spankeyv1.ErrBusy):
		return nil, "The agent has no span key yet: too many span keys are waiting for this organization. " + later
	case err != nil:
		reqlogger.GetLogger(ctx).Error("create_external_agent: getting the span key failed",
			"org", ouID, "project", project, "agent", agent, "error", err)
		return nil, "The agent has no span key yet: it could not be made. " + later
	}

	// recorded before the key is handed back; a key never returned is never used
	if err := audit.RecordSync(ctx, spankeyv1.AuditAction,
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceAgent, "", agent),
		audit.Project(project),
		audit.Environment(environment),
		audit.Detail("agentName", agent),
		audit.Detail("expiresIn", int64(spanKeyLifetime.Seconds())),
	); err != nil {
		reqlogger.GetLogger(ctx).Error("create_external_agent: refusing the span key, the audit record failed",
			"org", ouID, "project", project, "agent", agent, "error", err)
		return nil, "The agent has no span key yet: it could not be recorded in the audit log. " + later
	}
	return &tokenDetails{Token: key.Token, ExpiresAt: key.ExpiresAt.UTC().Format(time.RFC3339)}, ""
}

func matchesSearch(value, search string) bool {
	needle := strings.ToLower(strings.TrimSpace(search))
	if needle == "" {
		return true
	}
	return strings.Contains(strings.ToLower(value), needle)
}

func buildExternalAgentRequest(name, displayName string, description *string) apiv1.CreateAgentRequest {
	return apiv1.CreateAgentRequest{
		Name:        name,
		DisplayName: displayName,
		Description: description,
		Provisioning: apiv1.Provisioning{
			Type: "external",
		},
		AgentType: &apiv1.AgentType{
			Type: "external-agent-api",
		},
	}
}
