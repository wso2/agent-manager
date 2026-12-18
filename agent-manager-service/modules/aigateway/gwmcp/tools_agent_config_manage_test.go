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

package gwmcp

import (
	"context"
	"strings"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

const (
	testConfigID    = "00000000-0000-0000-0000-0000000000c1"
	missingConfigID = "00000000-0000-0000-0000-0000000000c9"
)

// testAgentConfig is a configuration whose proxy carries an API key, which no tool may return.
func testAgentConfig(configType string) *gwmodels.AgentModelConfigResponse {
	provider, proxy, url, key := testProviderID, "cfg-default-proxy", "https://gw.example.com/cfg", testSecret
	if configType == gwmodels.AgentConfigTypeMCP {
		provider = testProxyID
	}
	return &gwmodels.AgentModelConfigResponse{
		UUID: testConfigID, Name: "cfg", Description: "stored", Type: configType,
		EnvModelConfig: map[string]gwmodels.EnvModelConfigResponse{testEnvName: {EnvironmentName: testEnvName, LLMProxy: &gwmodels.LLMProxyInfo{
			ProviderName: &provider, ProxyName: &proxy, URL: &url, APIKey: &key,
			Policies: []gwmodels.LLMPolicy{{Name: testGuardrailName, Version: "v1"}},
		}}},
		EnvironmentVariables: []gwmodels.EnvironmentVariableConfig{{Name: "OPENAI_API_KEY", Key: "apikey"}},
	}
}

func (m *MockToolsetHandler) ListAgentConfigs(
	_ context.Context, ouID, projectName, agentName, configType string, limit, offset int,
) ([]*gwmodels.AgentModelConfigResponse, gwmodels.PaginationInfo, error) {
	m.recordCall("ListAgentConfigs", ouID, projectName, agentName, configType, limit, offset)
	return []*gwmodels.AgentModelConfigResponse{testAgentConfig(configType)}, gwmodels.PaginationInfo{Count: 1, Limit: limit, Offset: offset}, nil
}

func (m *MockToolsetHandler) GetAgentConfig(
	_ context.Context, ouID, projectName, agentName, configType, configID string,
) (*gwmodels.AgentModelConfigResponse, error) {
	m.recordCall("GetAgentConfig", ouID, projectName, agentName, configType, configID)
	if configID == missingConfigID {
		return nil, gwerr.ErrAgentConfigNotFound
	}
	if _, err := parseConfigID(configID); err != nil {
		return nil, err
	}
	return testAgentConfig(configType), nil
}

func (m *MockToolsetHandler) UpdateAgentConfig(
	_ context.Context, ouID, projectName, agentName, configID string, req gwmodels.UpdateAgentModelConfigRequest,
) (*gwmodels.AgentModelConfigResponse, error) {
	m.recordCall("UpdateAgentConfig", ouID, projectName, agentName, configID, req)
	return testAgentConfig(gwmodels.AgentConfigTypeLLM), nil
}

func (m *MockToolsetHandler) DeleteAgentConfig(_ context.Context, ouID, projectName, agentName, configType, configID string) error {
	m.recordCall("DeleteAgentConfig", ouID, projectName, agentName, configType, configID)
	return nil
}

func configRef(extra map[string]any) map[string]any {
	args := map[string]any{"project_name": testProjectName, "agent_name": testAgentName, "config_id": testConfigID}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

// Returns the test specs for tools registered by registerAgentConfigManageTools.
func agentConfigManageToolSpecs() []toolTestSpec {
	listCall := func(configType string) func(t *testing.T, args []interface{}) {
		return func(t *testing.T, args []interface{}) {
			if args[0] != testOrgName || args[1] != testProjectName || args[2] != testAgentName || args[3] != configType || args[4] != 20 || args[5] != 0 {
				t.Errorf("args: got %v", args)
			}
		}
	}
	getCall := func(configType string) func(t *testing.T, args []interface{}) {
		return func(t *testing.T, args []interface{}) {
			if args[3] != configType || args[4] != testConfigID {
				t.Errorf("args: got %v", args)
			}
		}
	}
	deleteCall := func(configType string) func(t *testing.T, args []interface{}) {
		return func(t *testing.T, args []interface{}) {
			if args[0] != testOrgName || args[3] != configType || args[4] != testConfigID {
				t.Errorf("args: got %v", args)
			}
		}
	}
	ref := []string{"project_name", "agent_name", "config_id"}
	return []toolTestSpec{
		{
			name: "list_agent_llm_configs", toolset: "agent-config", permissions: []rbac.Permission{gwperm.AgentRead},
			descriptionKeywords: []string{"llm provider", "never returned"}, descriptionMinLen: 40,
			requiredParams: []string{"project_name", "agent_name"}, optionalParams: []string{"limit", "offset"},
			testArgs:       map[string]any{"project_name": testProjectName, "agent_name": testAgentName},
			expectedMethod: "ListAgentConfigs", validateCall: listCall(gwmodels.AgentConfigTypeLLM),
		},
		{
			name: "get_agent_llm_config", toolset: "agent-config", permissions: []rbac.Permission{gwperm.AgentRead},
			descriptionKeywords: []string{"config_id"}, descriptionMinLen: 40, requiredParams: ref,
			testArgs: configRef(nil), expectedMethod: "GetAgentConfig", validateCall: getCall(gwmodels.AgentConfigTypeLLM),
		},
		{
			name: "list_agent_mcp_configs", toolset: "agent-config", permissions: []rbac.Permission{gwperm.AgentRead},
			descriptionKeywords: []string{"mcp proxy"}, descriptionMinLen: 40,
			requiredParams: []string{"project_name", "agent_name"}, optionalParams: []string{"limit", "offset"},
			testArgs:       map[string]any{"project_name": testProjectName, "agent_name": testAgentName},
			expectedMethod: "ListAgentConfigs", validateCall: listCall(gwmodels.AgentConfigTypeMCP),
		},
		{
			name: "get_agent_mcp_config", toolset: "agent-config", permissions: []rbac.Permission{gwperm.AgentRead},
			descriptionKeywords: []string{"config_id"}, descriptionMinLen: 40, requiredParams: ref,
			testArgs: configRef(nil), expectedMethod: "GetAgentConfig", validateCall: getCall(gwmodels.AgentConfigTypeMCP),
		},
		{
			name: "update_agent_llm_config", toolset: "agent-config", permissions: []rbac.Permission{gwperm.AgentUpdate},
			descriptionKeywords: []string{"provider", "guardrails"}, descriptionMinLen: 40, requiredParams: ref,
			optionalParams: []string{"description", "provider_id", "environments", "guardrails"},
			testArgs:       configRef(map[string]any{"description": "new"}),
			expectedMethod: "UpdateAgentConfig",
			validateCall: func(t *testing.T, args []interface{}) {
				req := args[4].(gwmodels.UpdateAgentModelConfigRequest)
				// The stored name is kept, and a description change sends no mappings, so no environment is touched.
				if req.Name != "cfg" || req.Description != "new" || req.EnvMappings != nil {
					t.Errorf("request: got %+v", req)
				}
			},
		},
		{
			name: "update_agent_mcp_config", toolset: "agent-config", permissions: []rbac.Permission{gwperm.AgentUpdate},
			descriptionKeywords: []string{"mcp proxy"}, descriptionMinLen: 40, requiredParams: ref,
			optionalParams: []string{"description", "proxy_id", "environments"},
			testArgs:       configRef(map[string]any{"proxy_id": "other-proxy"}),
			expectedMethod: "UpdateAgentConfig",
			validateCall: func(t *testing.T, args []interface{}) {
				req := args[4].(gwmodels.UpdateAgentModelConfigRequest)
				if req.Description != "stored" || req.EnvMappings[testEnvName].ProviderName != "other-proxy" {
					t.Errorf("request: got %+v", req)
				}
			},
		},
		{
			name: "detach_llm_provider_from_agent", toolset: "agent-config", permissions: []rbac.Permission{gwperm.AgentDelete},
			descriptionKeywords: []string{"revoked", "cannot be undone"}, descriptionMinLen: 40, requiredParams: ref,
			testArgs: configRef(nil), expectedMethod: "DeleteAgentConfig", validateCall: deleteCall(gwmodels.AgentConfigTypeLLM),
		},
		{
			name: "detach_mcp_proxy_from_agent", toolset: "agent-config", permissions: []rbac.Permission{gwperm.AgentDelete},
			descriptionKeywords: []string{"revoked", "cannot be undone"}, descriptionMinLen: 40, requiredParams: ref,
			testArgs: configRef(nil), expectedMethod: "DeleteAgentConfig", validateCall: deleteCall(gwmodels.AgentConfigTypeMCP),
		},
	}
}

// The tools that delete, detach or undeploy are marked destructive, and only they are.
func TestDestructiveTools(t *testing.T) {
	want := map[string]bool{
		"detach_llm_provider_from_agent": true, "detach_mcp_proxy_from_agent": true,
		"delete_budget": true, "delete_mcp_proxy": true,
		"deploy_llm_provider": true, "update_mcp_proxy": true,
	}
	session, _ := setupTestServer(t)
	for name, tool := range session.tools {
		if tool.tool.Destructive != want[name] {
			t.Errorf("%s: destructive %v, want %v", name, tool.tool.Destructive, want[name])
		}
		if tool.tool.Destructive && tool.tool.ReadOnly {
			t.Errorf("%s: a destructive tool is read-only", name)
		}
	}
}

// The configuration tools record the actions of the REST config routes.
func TestAgentConfigToolsAuditActions(t *testing.T) {
	session, _ := setupTestServer(t)
	for name, want := range map[string]string{
		"update_agent_llm_config":        "agent_config:update",
		"update_agent_mcp_config":        "agent_config:update",
		"detach_llm_provider_from_agent": "agent_config:delete",
		"detach_mcp_proxy_from_agent":    "agent_config:delete",
	} {
		if got := session.tools[name].opts.AuditAction; got != want {
			t.Errorf("%s: audit action %q, want %q", name, got, want)
		}
	}
}

func TestAgentConfigToolsNeverReturnKeys(t *testing.T) {
	s, _ := setupTestServer(t)
	for _, tool := range []string{"list_agent_llm_configs", "list_agent_mcp_configs"} {
		assertNoSecret(t, mustCall(t, s, tool, map[string]any{"project_name": testProjectName, "agent_name": testAgentName}))
	}
	for _, tool := range []string{"get_agent_llm_config", "get_agent_mcp_config", "detach_llm_provider_from_agent"} {
		assertNoSecret(t, mustCall(t, s, tool, configRef(nil)))
	}
	assertNoSecret(t, mustCall(t, s, "update_agent_llm_config", configRef(map[string]any{"description": "new"})))
}

func TestAgentConfigToolsValidateAndMapErrors(t *testing.T) {
	s, mock := setupTestServer(t)
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"get_agent_llm_config", configRef(map[string]any{"config_id": ""}), "config_id is required. Call list_agent_llm_configs"},
		{"get_agent_mcp_config", configRef(map[string]any{"config_id": "cfg"}), "must be the configuration's UUID. Call list_agent_mcp_configs"},
		{"detach_llm_provider_from_agent", configRef(map[string]any{"config_id": missingConfigID}), "configuration not found"},
		{"list_agent_llm_configs", map[string]any{"project_name": testProjectName, "agent_name": testAgentName, "limit": 101}, "limit must be between 1 and 100"},
		{"update_agent_llm_config", configRef(map[string]any{"guardrails": []any{map[string]any{
			"name": testGuardrailName, "version": "v1",
			"params": map[string]any{"apiKey": testSecret},
		}}}), "credential"},
		{"update_agent_llm_config", configRef(map[string]any{"api_key": "x"}), "invalid arguments"},
		{"update_agent_llm_config", configRef(map[string]any{"description": ""}), "description cannot be empty"},
		{"update_agent_mcp_config", configRef(map[string]any{"description": "  "}), "description cannot be empty"},
	} {
		msg := mustFail(t, s, tc.tool, tc.args)
		if !strings.Contains(msg, tc.want) {
			t.Errorf("%s: got %q, want it to contain %q", tc.tool, msg, tc.want)
		}
		assertNoSecret(t, msg)
	}
	if len(mock.calls["DeleteAgentConfig"]) != 0 || len(mock.calls["UpdateAgentConfig"]) != 0 {
		t.Errorf("a refused call reached the service: %v", mock.calls)
	}
}

// hostedAgentConfigMock refuses updates as the service does for a hosted agent.
type hostedAgentConfigMock struct{ *MockToolsetHandler }

func (m hostedAgentConfigMock) UpdateAgentConfig(
	context.Context, string, string, string, string, gwmodels.UpdateAgentModelConfigRequest,
) (*gwmodels.AgentModelConfigResponse, error) {
	return nil, httpx.ErrNotImplemented
}

func TestUpdateAgentConfigExplainsHostedAgents(t *testing.T) {
	mock := hostedAgentConfigMock{NewMockToolsetHandler()}
	s := setupTestServerWithToolsets(t, &Tools{AgentConfigs: mock, Core: mock, LLMProviders: mock})
	if msg := mustFail(t, s, "update_agent_llm_config", configRef(map[string]any{"description": "new"})); !strings.Contains(msg, "not supported for this agent") {
		t.Errorf("got %q", msg)
	}
}

// staleConfigMock refuses updates as the service does once the configuration changed after the tool read it.
type staleConfigMock struct{ *MockToolsetHandler }

func (m staleConfigMock) UpdateAgentConfig(
	context.Context, string, string, string, string, gwmodels.UpdateAgentModelConfigRequest,
) (*gwmodels.AgentModelConfigResponse, error) {
	return nil, gwsvc.ErrAgentConfigChanged
}

// An update built from a read the configuration has since moved past is refused as a conflict, with a message telling
// the caller to read it again, rather than undoing the newer change.
func TestUpdateAgentConfigRefusesAStaleRead(t *testing.T) {
	mock := staleConfigMock{NewMockToolsetHandler()}
	s := setupTestServerWithToolsets(t, &Tools{AgentConfigs: mock, Core: mock, LLMProviders: mock})
	for _, tool := range []string{"update_agent_llm_config", "update_agent_mcp_config"} {
		if msg := mustFail(t, s, tool, configRef(map[string]any{"description": "new"})); !strings.Contains(msg, "changed since it was read") {
			t.Errorf("%s: got %q", tool, msg)
		}
	}
}

func TestParseConfigID(t *testing.T) {
	if _, err := parseConfigID(testConfigID); err != nil {
		t.Errorf("a UUID was refused: %v", err)
	}
	if _, err := parseConfigID("../x"); err == nil {
		t.Error("a non-UUID was accepted")
	}
}

// multiEnvConfigMock stores an LLM configuration in dev, with fallback routing, and in prod, a production environment.
type multiEnvConfigMock struct{ *MockToolsetHandler }

func (m multiEnvConfigMock) GetAgentConfig(
	_ context.Context, ouID, projectName, agentName, configType, configID string,
) (*gwmodels.AgentModelConfigResponse, error) {
	m.recordCall("GetAgentConfig", ouID, projectName, agentName, configType, configID)
	cfg := testAgentConfig(configType)
	dev := cfg.EnvModelConfig[testEnvName]
	routed := *dev.LLMProxy
	routed.Routing = &gwmodels.LLMRoutingConfig{Strategy: "fallback", Targets: []gwmodels.LLMRoutingTarget{{ProviderName: testProviderID}}}
	prod := *dev.LLMProxy
	cfg.EnvModelConfig = map[string]gwmodels.EnvModelConfigResponse{
		"dev":  {EnvironmentName: "dev", LLMProxy: &routed},
		"prod": {EnvironmentName: "prod", LLMProxy: &prod},
	}
	return cfg, nil
}

func (multiEnvConfigMock) ListEnvironments(context.Context, string) ([]modkit.Environment, error) {
	return []modkit.Environment{{Name: "dev"}, {Name: "prod", IsProduction: true}}, nil
}

func callUpdateLLMConfig(t *testing.T, m multiEnvConfigMock, extraScopes string, args map[string]any) (bool, string) {
	t.Helper()
	session := setupTestServerWithScopes(t, &Tools{AgentConfigs: m, Core: m, LLMProviders: m}, strings.TrimSpace(unionScopes()+" "+extraScopes))
	res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: "update_agent_llm_config", Arguments: configRef(args)})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	return res.IsError, res.Content[0].(*gomcp.TextContent).Text
}

// The service replaces the whole set of environments, so a change to one sends the others as stored, routing
// included, and a description change sends none.
func TestUpdateAgentLLMConfigKeepsOtherEnvironmentsAndRouting(t *testing.T) {
	prodScope := gwperm.Scope(gwperm.DeployProduction)

	t.Run("a guardrails change in dev keeps prod and dev's routing", func(t *testing.T) {
		m := multiEnvConfigMock{NewMockToolsetHandler()}
		failed, text := callUpdateLLMConfig(t, m, prodScope, map[string]any{"environments": []any{"dev"}, "guardrails": []any{}})
		if failed {
			t.Fatalf("tool failed: %s", text)
		}
		req := m.calls["UpdateAgentConfig"][0].([]interface{})[4].(gwmodels.UpdateAgentModelConfigRequest)
		dev, prod := req.EnvMappings["dev"], req.EnvMappings["prod"]
		if len(req.EnvMappings) != 2 || dev.Routing == nil || dev.Routing.Strategy != "fallback" || len(dev.Configuration.Policies) != 0 ||
			prod.ProviderName != testProviderID || len(prod.Configuration.Policies) != 1 {
			t.Errorf("request: got %+v", req)
		}
		if !strings.Contains(text, `"updated_environments":["dev"]`) {
			t.Errorf("got %s", text)
		}
	})

	t.Run("a description change touches no environment and needs no production scope", func(t *testing.T) {
		m := multiEnvConfigMock{NewMockToolsetHandler()}
		if failed, text := callUpdateLLMConfig(t, m, "", map[string]any{"description": "new"}); failed {
			t.Fatalf("tool failed: %s", text)
		}
		if req := m.calls["UpdateAgentConfig"][0].([]interface{})[4].(gwmodels.UpdateAgentModelConfigRequest); req.EnvMappings != nil {
			t.Errorf("request: got %+v", req)
		}
	})

	t.Run("a change that redeploys prod needs the production scope", func(t *testing.T) {
		m := multiEnvConfigMock{NewMockToolsetHandler()}
		failed, text := callUpdateLLMConfig(t, m, "", map[string]any{"environments": []any{"dev"}, "guardrails": []any{}})
		if !failed || !strings.Contains(text, prodScope) || !strings.Contains(text, "prod") {
			t.Fatalf("want a refusal naming %s, got failed=%v: %s", prodScope, failed, text)
		}
		if len(m.calls["UpdateAgentConfig"]) != 0 {
			t.Error("the update reached the service")
		}
	})

	t.Run("a provider change is refused where routing is set", func(t *testing.T) {
		m := multiEnvConfigMock{NewMockToolsetHandler()}
		failed, text := callUpdateLLMConfig(t, m, prodScope, map[string]any{"environments": []any{"dev"}, "provider_id": "other"})
		if !failed || !strings.Contains(text, "routes requests across several providers") {
			t.Fatalf("got failed=%v: %s", failed, text)
		}
	})

	t.Run("nothing to change is refused", func(t *testing.T) {
		m := multiEnvConfigMock{NewMockToolsetHandler()}
		if failed, text := callUpdateLLMConfig(t, m, prodScope, nil); !failed || !strings.Contains(text, "nothing to change") {
			t.Fatalf("got failed=%v: %s", failed, text)
		}
	})
}
