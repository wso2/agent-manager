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
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// MockToolsetHandler implements every toolset interface for use in tool-package tests.
type MockToolsetHandler struct {
	calls          map[string][]interface{}
	createAgentErr error
}

func NewMockToolsetHandler() *MockToolsetHandler {
	return &MockToolsetHandler{
		calls: make(map[string][]interface{}),
	}
}

func (m *MockToolsetHandler) recordCall(method string, args ...interface{}) {
	m.calls[method] = append(m.calls[method], args)
}

// Project Toolset Handler

func (m *MockToolsetHandler) ListProjects(
	ctx context.Context, ouID string, limit int, offset int,
) ([]*models.ProjectResponse, int32, error) {
	m.recordCall("ListProjects", ouID, limit, offset)
	return []*models.ProjectResponse{
		{Name: "test-project", CreatedAt: time.Time{}},
	}, 1, nil
}

func (m *MockToolsetHandler) CreateProject(
	ctx context.Context, ouID string, payload apiv1.CreateProjectRequest,
) (*models.ProjectResponse, error) {
	m.recordCall("CreateProject", ouID, payload)
	return &models.ProjectResponse{Name: payload.Name, CreatedAt: time.Time{}}, nil
}

// Agent Toolset Handler

func (m *MockToolsetHandler) ListAgents(
	ctx context.Context, ouID string, projName string, limit int32, offset int32,
) ([]*models.AgentResponse, int32, error) {
	m.recordCall("ListAgents", ouID, projName, limit, offset)
	return []*models.AgentResponse{
		{Name: "test-agent"},
	}, 1, nil
}

func (m *MockToolsetHandler) GenerateToken(
	ctx context.Context, ouID string, projectName string, agentName string,
	environment string, expiresIn string,
) (*apiv1.TokenResponse, error) {
	m.recordCall("GenerateToken", ouID, projectName, agentName, environment, expiresIn)
	return &apiv1.TokenResponse{
		Token:     "test-token",
		ExpiresAt: 0,
	}, nil
}

func (m *MockToolsetHandler) GetAgent(
	ctx context.Context, ouID string, projectName string, agentName string,
) (*models.AgentResponse, error) {
	m.recordCall("GetAgent", ouID, projectName, agentName)
	return &models.AgentResponse{Name: agentName, Provisioning: models.Provisioning{Type: string(utils.InternalAgent)}}, nil
}

func (m *MockToolsetHandler) CreateAgent(
	ctx context.Context, ouID string, projectName string, req *apiv1.CreateAgentRequest,
) error {
	m.recordCall("CreateAgent", ouID, projectName, req)
	return m.createAgentErr
}

// Environment Toolset Handler

func (m *MockToolsetHandler) ListEnvironments(
	ctx context.Context, ouID string, limit int32, offset int32,
) (*models.EnvironmentListResponse, error) {
	m.recordCall("ListEnvironments", ouID, limit, offset)
	return &models.EnvironmentListResponse{
		Environments: []models.GatewayEnvironmentResponse{
			{UUID: testEnvUUID, Name: testEnvName, DisplayName: "Default Env", IsProduction: false},
		},
		Total:  1,
		Limit:  limit,
		Offset: offset,
	}, nil
}

func (m *MockToolsetHandler) GetEnvironment(
	ctx context.Context, ouID string, envName string,
) (*models.GatewayEnvironmentResponse, error) {
	m.recordCall("GetEnvironment", ouID, envName)
	if envName != testEnvName {
		return nil, utils.ErrEnvironmentNotFound
	}
	return &models.GatewayEnvironmentResponse{UUID: testEnvUUID, Name: testEnvName, DisplayName: "Default Env", IsProduction: false}, nil
}

// LLM Provider Toolset Handler

func testLLMProvider() *models.LLMProviderResponse {
	secretID := uuid.New()
	return &models.LLMProviderResponse{
		UUID: "00000000-0000-0000-0000-0000000000b1", Handle: testProviderID, DisplayName: "Test Provider", Template: testTemplateID,
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{
			URL:  "https://api.openai.com/v1?api_key=sk-must-never-be-returned",
			Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "Authorization", SecretID: &secretID},
		}},
		ModelProviders: []byte(`[{"id":"openai","name":"OpenAI","models":[{"id":"gpt-4o"}]}]`),
	}
}

func (m *MockToolsetHandler) ListLLMProviders(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderResponse, int32, error) {
	m.recordCall("ListLLMProviders", ouID, limit, offset)
	return []*models.LLMProviderResponse{testLLMProvider()}, 1, nil
}

func (m *MockToolsetHandler) GetLLMProvider(ctx context.Context, ouID, handle string) (*models.LLMProviderResponse, error) {
	m.recordCall("GetLLMProvider", ouID, handle)
	if handle != testProviderID {
		return nil, utils.ErrLLMProviderNotFound
	}
	return testLLMProvider(), nil
}

// MCP Server Toolset Handler

func testMCPServer() *models.MCPServerResponse {
	secretID := uuid.New()
	return &models.MCPServerResponse{
		UUID: "00000000-0000-0000-0000-0000000000c1", Handle: testMCPServerID, DisplayName: "Weather",
		Upstream: models.MCPServerUpstream{
			URL:  "https://user:sk-must-never-be-returned@mcp.example.com/mcp",
			Auth: &models.MCPServerAuth{Type: "api-key", Header: "Authorization", SecretID: &secretID},
		},
		SpecVersions: []string{"2025-06-18"},
		Tools:        []byte(`[{"name":"forecast","description":"Tomorrow's weather"}]`),
	}
}

func (m *MockToolsetHandler) ListMCPServers(ctx context.Context, ouID string, limit, offset int32) ([]*models.MCPServerResponse, int32, error) {
	m.recordCall("ListMCPServers", ouID, limit, offset)
	return []*models.MCPServerResponse{testMCPServer()}, 1, nil
}

func (m *MockToolsetHandler) GetMCPServer(ctx context.Context, ouID, handle string) (*models.MCPServerResponse, error) {
	m.recordCall("GetMCPServer", ouID, handle)
	if handle != testMCPServerID {
		return nil, utils.ErrMCPServerNotFound
	}
	return testMCPServer(), nil
}
