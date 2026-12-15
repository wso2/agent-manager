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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

type Toolsets struct {
	ProjectToolset     ProjectToolsetHandler
	AgentToolset       AgentToolsetHandler
	EnvironmentToolset EnvironmentToolsetHandler
	LLMProviderToolset LLMProviderToolsetHandler
	MCPServerToolset   MCPServerToolsetHandler
	// Modules lists the tools of the active modules, served beside these.
	Modules ModuleToolSource
}

type ProjectToolsetHandler interface {
	ListProjects(ctx context.Context, ouID string, limit int, offset int) ([]*models.ProjectResponse, int32, error)
	CreateProject(ctx context.Context, ouID string, payload apiv1.CreateProjectRequest) (*models.ProjectResponse, error)
}

type AgentToolsetHandler interface {
	ListAgents(ctx context.Context, ouID string, projName string, limit int32, offset int32) ([]*models.AgentResponse, int32, error)
	GetAgent(ctx context.Context, ouID string, projectName string, agentName string) (*models.AgentResponse, error)
	GenerateToken(ctx context.Context, ouID string, projectName string, agentName string, environment string, expiresIn string) (*apiv1.TokenResponse, error)
	CreateAgent(ctx context.Context, ouID string, projectName string, req *apiv1.CreateAgentRequest) error
}

type EnvironmentToolsetHandler interface {
	ListEnvironments(ctx context.Context, ouID string, limit int32, offset int32) (*models.EnvironmentListResponse, error)
	GetEnvironment(ctx context.Context, ouID string, envName string) (*models.GatewayEnvironmentResponse, error)
}

type LLMProviderToolsetHandler interface {
	ListLLMProviders(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderResponse, int32, error)
	GetLLMProvider(ctx context.Context, ouID, handle string) (*models.LLMProviderResponse, error)
}

type MCPServerToolsetHandler interface {
	ListMCPServers(ctx context.Context, ouID string, limit, offset int32) ([]*models.MCPServerResponse, int32, error)
	GetMCPServer(ctx context.Context, ouID, handle string) (*models.MCPServerResponse, error)
}
