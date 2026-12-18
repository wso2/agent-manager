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
	// "time"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

type Toolsets struct {
	ProjectToolset     ProjectToolsetHandler
	AgentToolset       AgentToolsetHandler
	EnvironmentToolset EnvironmentToolsetHandler
	LLMProviderToolset LLMProviderToolsetHandler
	// LLMProviderTemplateToolset serves the read-only LLM provider template tools; nil leaves them out.
	LLMProviderTemplateToolset LLMProviderTemplateToolsetHandler
	MCPServerToolset           MCPServerToolsetHandler
	// SubscriptionPlanToolset serves the read-only subscription plan tools; nil leaves them out.
	SubscriptionPlanToolset SubscriptionPlanToolsetHandler
	// Modules lists the tools of the active modules, served beside these.
	Modules ModuleToolSource
}

type ProjectToolsetHandler interface {
	ListProjects(ctx context.Context, ouID string, limit int, offset int) ([]*models.ProjectResponse, int32, error)
	CreateProject(ctx context.Context, ouID string, payload apiv2.CreateProjectRequest) (*models.ProjectResponse, error)
	GetProject(ctx context.Context, ouID string, projectName string) (*models.ProjectResponse, error)
	UpdateProject(ctx context.Context, ouID string, projectName string, payload apiv2.UpdateProjectRequest) (*models.ProjectResponse, error)
	// DeleteProject deletes the project and, as the REST route does, the event subscriptions it held.
	DeleteProject(ctx context.Context, ouID string, projectName string) error
}

type AgentToolsetHandler interface {
	ListAgents(ctx context.Context, ouID string, projName string, limit int32, offset int32) ([]*models.AgentResponse, int32, error)
	GetAgent(ctx context.Context, ouID string, projectName string, agentName string) (*models.AgentResponse, error)
	CreateAgent(ctx context.Context, ouID string, projectName string, req *apiv2.CreateAgentRequest) error
	// UpdateAgentBasicInfo writes the agent's details and keeps its identity untouched.
	UpdateAgentBasicInfo(ctx context.Context, ouID string, projectName string, agentName string, req *apiv2.UpdateAgentBasicInfoRequest) (*models.AgentResponse, error)
	// DeleteAgent deletes the agent and, as the REST route does, the event subscriptions it held.
	DeleteAgent(ctx context.Context, ouID string, projectName string, agentName string) error
}

type EnvironmentToolsetHandler interface {
	ListEnvironments(ctx context.Context, ouID string, limit int32, offset int32) (*models.EnvironmentListResponse, error)
	GetEnvironment(ctx context.Context, ouID string, envName string) (*models.GatewayEnvironmentResponse, error)
}

type LLMProviderToolsetHandler interface {
	ListLLMProviders(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderResponse, int32, error)
	GetLLMProvider(ctx context.Context, ouID, handle string) (*models.LLMProviderResponse, error)
	// CreateLLMProvider and UpdateLLMProvider store in as the REST routes do; in never carries a credential value.
	CreateLLMProvider(ctx context.Context, ouID string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error)
	UpdateLLMProvider(ctx context.Context, ouID string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error)
	DeleteLLMProvider(ctx context.Context, ouID, handle string) error
}

type LLMProviderTemplateToolsetHandler interface {
	ListLLMProviderTemplates(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderTemplateResponse, int32, error)
	GetLLMProviderTemplate(ctx context.Context, ouID, handle string) (*models.LLMProviderTemplateResponse, error)
}

type MCPServerToolsetHandler interface {
	ListMCPServers(ctx context.Context, ouID string, limit, offset int32) ([]*models.MCPServerResponse, int32, error)
	GetMCPServer(ctx context.Context, ouID, handle string) (*models.MCPServerResponse, error)
	CreateMCPServer(ctx context.Context, ouID string, in repositories.MCPServerInput) (*models.MCPServerResponse, error)
	UpdateMCPServer(ctx context.Context, ouID string, in repositories.MCPServerInput) (*models.MCPServerResponse, error)
	DeleteMCPServer(ctx context.Context, ouID, handle string) error
	// FetchMCPServerInfo asks the MCP server at url what it offers, without a credential.
	FetchMCPServerInfo(ctx context.Context, ouID, url string) (*models.MCPServerInfo, error)
}

type SubscriptionPlanToolsetHandler interface {
	ListSubscriptionPlans(ctx context.Context, ouID string, opts models.SubscriptionPlanListOptions) ([]*models.SubscriptionPlan, int, error)
	// GetSubscriptionPlan is the plan and how much uses it.
	GetSubscriptionPlan(ctx context.Context, ouID, handle string) (*models.SubscriptionPlan, *models.SubscriptionPlanUsage, error)
}
