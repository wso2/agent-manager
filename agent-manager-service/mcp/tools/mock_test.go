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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// MockToolsetHandler implements every toolset interface for use in tool-package tests.
type MockToolsetHandler struct {
	calls          map[string][]interface{}
	createAgentErr error
	// errs makes the named method fail with the error.
	errs map[string]error
	// agent and mcpServer, when set, are what GetAgent and GetMCPServer return.
	agent     *models.AgentResponse
	mcpServer *models.MCPServerResponse
	// llmProvider, when set, is what GetLLMProvider returns.
	llmProvider *models.LLMProviderResponse
	// llmTemplate and mcpServerInfo, when set, are what GetLLMProviderTemplate and FetchMCPServerInfo return.
	llmTemplate   *models.LLMProviderTemplateResponse
	mcpServerInfo *models.MCPServerInfo
}

func NewMockToolsetHandler() *MockToolsetHandler {
	return &MockToolsetHandler{
		calls: make(map[string][]interface{}),
		errs:  make(map[string]error),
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
	ctx context.Context, ouID string, payload apiv2.CreateProjectRequest,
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

func (m *MockToolsetHandler) GetAgent(
	ctx context.Context, ouID string, projectName string, agentName string,
) (*models.AgentResponse, error) {
	m.recordCall("GetAgent", ouID, projectName, agentName)
	if err := m.errs["GetAgent"]; err != nil {
		return nil, err
	}
	if m.agent != nil {
		return m.agent, nil
	}
	return &models.AgentResponse{Name: agentName, DisplayName: "Stored Agent", Provisioning: models.Provisioning{Type: string(utils.InternalAgent)}}, nil
}

func (m *MockToolsetHandler) CreateAgent(
	ctx context.Context, ouID string, projectName string, req *apiv2.CreateAgentRequest,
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
	if err := m.errs["GetLLMProvider"]; err != nil {
		return nil, err
	}
	if handle != testProviderID {
		return nil, utils.ErrLLMProviderNotFound
	}
	if m.llmProvider != nil {
		return m.llmProvider, nil
	}
	return testLLMProvider(), nil
}

// llmProviderFrom is the provider the service would return for in.
func llmProviderFrom(in repositories.LLMProviderInput) *models.LLMProviderResponse {
	return &models.LLMProviderResponse{
		Handle: in.Handle, DisplayName: in.DisplayName, Description: in.Description, Template: in.Template,
		Upstream: in.Upstream, ModelProviders: in.ModelProviders, OpenAPI: in.OpenAPI,
	}
}

func (m *MockToolsetHandler) CreateLLMProvider(ctx context.Context, ouID string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
	m.recordCall("CreateLLMProvider", ouID, in)
	if err := m.errs["CreateLLMProvider"]; err != nil {
		return nil, err
	}
	// As the service does: the template's URL and auth block, with no value, so no credential.
	out := llmProviderFrom(in)
	if out.Upstream.Main == nil {
		out.Upstream.Main = &models.LLMProviderEndpoint{URL: "https://api.openai.com/v1"}
	} else {
		main := *out.Upstream.Main
		out.Upstream.Main = &main
	}
	if out.Upstream.Main.Auth == nil {
		out.Upstream.Main.Auth = &models.LLMProviderEndpointAuth{Type: "api-key", Header: "Authorization"}
	}
	return out, nil
}

func (m *MockToolsetHandler) UpdateLLMProvider(ctx context.Context, ouID string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
	m.recordCall("UpdateLLMProvider", ouID, in)
	if err := m.errs["UpdateLLMProvider"]; err != nil {
		return nil, err
	}
	return llmProviderFrom(in), nil
}

func (m *MockToolsetHandler) DeleteLLMProvider(ctx context.Context, ouID, handle string) error {
	m.recordCall("DeleteLLMProvider", ouID, handle)
	return m.errs["DeleteLLMProvider"]
}

// LLM Provider Template Toolset Handler

func testLLMProviderTemplate() *models.LLMProviderTemplateResponse {
	return &models.LLMProviderTemplateResponse{
		UUID: "00000000-0000-0000-0000-0000000000c1", Handle: testTemplateID, DisplayName: "OpenAI", BuiltIn: true,
		Metadata: &models.LLMProviderTemplateMetadata{
			EndpointURL:    "https://api.openai.com/v1",
			Auth:           &models.LLMProviderTemplateAuth{Type: "api-key", Header: "Authorization", ValuePrefix: "Bearer "},
			OpenapiSpecURL: "https://example.com/openai.yaml?token=must-never-be-returned",
			OpenAPISpec:    "openapi: 3.0.0",
		},
	}
}

func (m *MockToolsetHandler) ListLLMProviderTemplates(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderTemplateResponse, int32, error) {
	m.recordCall("ListLLMProviderTemplates", ouID, limit, offset)
	if err := m.errs["ListLLMProviderTemplates"]; err != nil {
		return nil, 0, err
	}
	return []*models.LLMProviderTemplateResponse{testLLMProviderTemplate()}, 1, nil
}

func (m *MockToolsetHandler) GetLLMProviderTemplate(ctx context.Context, ouID, handle string) (*models.LLMProviderTemplateResponse, error) {
	m.recordCall("GetLLMProviderTemplate", ouID, handle)
	if handle != testTemplateID {
		return nil, utils.ErrLLMProviderTemplateNotFound
	}
	if m.llmTemplate != nil {
		return m.llmTemplate, nil
	}
	return testLLMProviderTemplate(), nil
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
	if m.mcpServer != nil {
		return m.mcpServer, nil
	}
	return testMCPServer(), nil
}

func (m *MockToolsetHandler) CreateMCPServer(ctx context.Context, ouID string, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
	m.recordCall("CreateMCPServer", ouID, in)
	if err := m.errs["CreateMCPServer"]; err != nil {
		return nil, err
	}
	return &models.MCPServerResponse{Handle: in.Handle, DisplayName: in.DisplayName, Tools: in.Tools}, nil
}

func (m *MockToolsetHandler) UpdateMCPServer(ctx context.Context, ouID string, in repositories.MCPServerInput) (*models.MCPServerResponse, error) {
	m.recordCall("UpdateMCPServer", ouID, in)
	if err := m.errs["UpdateMCPServer"]; err != nil {
		return nil, err
	}
	return &models.MCPServerResponse{Handle: in.Handle, DisplayName: in.DisplayName, Tools: in.Tools}, nil
}

func (m *MockToolsetHandler) DeleteMCPServer(ctx context.Context, ouID, handle string) error {
	m.recordCall("DeleteMCPServer", ouID, handle)
	return m.errs["DeleteMCPServer"]
}

func testMCPServerInfo() *models.MCPServerInfo {
	return &models.MCPServerInfo{
		Tools:             []map[string]any{{"name": "search", "description": "Search the docs"}},
		Prompts:           []map[string]any{{"name": "summarize"}},
		Resources:         []map[string]any{{"uri": "docs://index"}},
		ServerInfo:        map[string]any{"name": "docs-server", "version": "1.2.0"},
		SupportedVersions: []string{"2025-06-18"},
		Listed:            models.MCPServerListed{Tools: true, Prompts: true, Resources: true},
	}
}

func (m *MockToolsetHandler) FetchMCPServerInfo(ctx context.Context, ouID, url string) (*models.MCPServerInfo, error) {
	m.recordCall("FetchMCPServerInfo", ouID, url)
	if err := m.errs["FetchMCPServerInfo"]; err != nil {
		return nil, err
	}
	if m.mcpServerInfo != nil {
		return m.mcpServerInfo, nil
	}
	return testMCPServerInfo(), nil
}

// Project lifecycle

func (m *MockToolsetHandler) GetProject(ctx context.Context, ouID string, projectName string) (*models.ProjectResponse, error) {
	m.recordCall("GetProject", ouID, projectName)
	if err := m.errs["GetProject"]; err != nil {
		return nil, err
	}
	return &models.ProjectResponse{Name: projectName, DisplayName: "Stored Project", Description: "stored description"}, nil
}

func (m *MockToolsetHandler) UpdateProject(ctx context.Context, ouID string, projectName string, payload apiv2.UpdateProjectRequest) (*models.ProjectResponse, error) {
	m.recordCall("UpdateProject", ouID, projectName, payload)
	if err := m.errs["UpdateProject"]; err != nil {
		return nil, err
	}
	return &models.ProjectResponse{Name: projectName, DisplayName: payload.DisplayName, Description: utils.StrPointerAsStr(payload.Description, "")}, nil
}

func (m *MockToolsetHandler) DeleteProject(ctx context.Context, ouID string, projectName string) error {
	m.recordCall("DeleteProject", ouID, projectName)
	return m.errs["DeleteProject"]
}

// Agent lifecycle

func (m *MockToolsetHandler) UpdateAgentBasicInfo(ctx context.Context, ouID string, projectName string, agentName string, req *apiv2.UpdateAgentBasicInfoRequest) (*models.AgentResponse, error) {
	m.recordCall("UpdateAgentBasicInfo", ouID, projectName, agentName, req)
	if err := m.errs["UpdateAgentBasicInfo"]; err != nil {
		return nil, err
	}
	out := &models.AgentResponse{Name: agentName, ProjectName: projectName, DisplayName: req.DisplayName, Description: req.Description}
	if req.Labels != nil {
		out.Labels = *req.Labels
	}
	return out, nil
}

func (m *MockToolsetHandler) DeleteAgent(ctx context.Context, ouID string, projectName string, agentName string) error {
	m.recordCall("DeleteAgent", ouID, projectName, agentName)
	return m.errs["DeleteAgent"]
}

// Subscription Plan Toolset Handler

func testSubscriptionPlan() *models.SubscriptionPlan {
	return &models.SubscriptionPlan{
		Handle: testPlanID, Name: "Gold", Description: "For partners", Status: subscriptionplan.StatusActive,
		Conditions: []subscriptionplan.Condition{{ID: "c1", Type: "request-count", Params: []byte(`{"limits":[{"count":100}]}`)}},
	}
}

func (m *MockToolsetHandler) ListSubscriptionPlans(ctx context.Context, ouID string, opts models.SubscriptionPlanListOptions) ([]*models.SubscriptionPlan, int, error) {
	m.recordCall("ListSubscriptionPlans", ouID, opts)
	if err := m.errs["ListSubscriptionPlans"]; err != nil {
		return nil, 0, err
	}
	return []*models.SubscriptionPlan{testSubscriptionPlan()}, 1, nil
}

func (m *MockToolsetHandler) GetSubscriptionPlan(ctx context.Context, ouID, handle string) (*models.SubscriptionPlan, *models.SubscriptionPlanUsage, error) {
	m.recordCall("GetSubscriptionPlan", ouID, handle)
	if handle != testPlanID {
		return nil, nil, subscriptionplan.ErrNotFound
	}
	return testSubscriptionPlan(), &models.SubscriptionPlanUsage{MCPProxies: 2, Subscriptions: 5}, nil
}
