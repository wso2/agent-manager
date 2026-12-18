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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

const testA2AAgent = "a2a-agent"

func (m *MockToolsetHandler) AgentConfigurations(_ context.Context, ouID, projectName, agentName string) (*apiv2.AgentConfigurationResponse, error) {
	m.recordCall("AgentConfigurations", ouID, projectName, agentName)
	on := true
	header := "Authorization"
	return &apiv2.AgentConfigurationResponse{
		ProjectName: projectName, AgentName: agentName, Environment: gwmodels.DefaultEnvironmentName,
		EnableApiKeySecurity: &on, OauthConfig: &apiv2.OAuthConfig{HeaderName: &header, Issuers: []string{"https://idp.example.com"}},
	}, nil
}

func (m *MockToolsetHandler) UpdateAgentDeploySettings(
	_ context.Context, ouID, projectName, agentName string, req *apiv2.UpdateAgentDeploySettingsRequest,
) error {
	m.recordCall("UpdateAgentDeploySettings", ouID, projectName, agentName, req)
	return nil
}

// GetAgentCard serves a card whose security scheme carries a credential-named field, which is shown redacted.
func (m *MockToolsetHandler) GetAgentCard(_ context.Context, ouID, projectName, agentName string) (*gwmodels.A2AAgentCard, error) {
	m.recordCall("GetAgentCard", ouID, projectName, agentName)
	if agentName != testA2AAgent {
		return nil, gwerr.ErrAgentCardNotFound
	}
	return &gwmodels.A2AAgentCard{
		Source: "platform", Status: "fetched", SourceURL: "https://agent.example.com/.well-known/agent-card.json?token=" + testSecret,
		Card: []byte(`{"name":"helper","version":"1.0","securitySchemes":{"bearer":{"type":"http","token":"` + testSecret + `"}}}`),
	}, nil
}

func (m *MockToolsetHandler) RefreshAgentCard(_ context.Context, ouID, projectName, agentName string) error {
	m.recordCall("RefreshAgentCard", ouID, projectName, agentName)
	return nil
}

func agentArgs(extra map[string]any) map[string]any {
	args := map[string]any{"project_name": testProjectName, "agent_name": testAgentName}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

// Returns the test specs for tools registered by registerAgentSettingsTools.
func agentSettingsToolSpecs() []toolTestSpec {
	agentRef := []string{"project_name", "agent_name"}
	agentCall := func(t *testing.T, args []interface{}) {
		if args[0] != testOrgName || args[1] != testProjectName || args[2] != testAgentName {
			t.Errorf("args: got %v", args)
		}
	}
	return []toolTestSpec{
		{
			name: "get_agent_configurations", toolset: "agent-settings", permissions: []rbac.Permission{gwperm.AgentRead},
			descriptionKeywords: []string{"default environment", "security"}, descriptionMinLen: 40, requiredParams: agentRef,
			testArgs: agentArgs(nil), expectedMethod: "AgentConfigurations", validateCall: agentCall,
		},
		{
			name: "set_agent_deploy_settings", toolset: "agent-settings", permissions: []rbac.Permission{gwperm.AgentUpdate},
			descriptionKeywords: []string{"deploy:non_production"}, descriptionMinLen: 40,
			requiredParams: []string{"project_name", "agent_name", "settings"},
			testArgs:       agentArgs(map[string]any{"settings": map[string]any{"enableApiKeySecurity": false, "resilienceTimeoutSeconds": 30}}),
			expectedMethod: "UpdateAgentDeploySettings",
			validateCall: func(t *testing.T, args []interface{}) {
				agentCall(t, args)
				req := args[3].(*apiv2.UpdateAgentDeploySettingsRequest)
				if req.EnableApiKeySecurity == nil || *req.EnableApiKeySecurity || req.ResilienceTimeoutSeconds == nil || *req.ResilienceTimeoutSeconds != 30 ||
					req.EnableOAuthSecurity != nil {
					t.Errorf("request: got %+v", req)
				}
			},
		},
		{
			name: "get_agent_card", toolset: "agent-settings", permissions: []rbac.Permission{gwperm.AgentRead},
			descriptionKeywords: []string{"agent card", "[redacted]"}, descriptionMinLen: 40, requiredParams: agentRef,
			testArgs: agentArgs(map[string]any{"agent_name": testA2AAgent}), expectedMethod: "GetAgentCard",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[2] != testA2AAgent {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "refresh_agent_card", toolset: "agent-settings", permissions: []rbac.Permission{gwperm.AgentUpdate},
			descriptionKeywords: []string{"get_agent_card"}, descriptionMinLen: 40, requiredParams: agentRef,
			testArgs: agentArgs(nil), expectedMethod: "RefreshAgentCard", validateCall: agentCall,
		},
	}
}

func TestAgentSettingsToolsAuditActions(t *testing.T) {
	session, _ := setupTestServer(t)
	for name, want := range map[string]string{
		"set_agent_deploy_settings": "agent:update_deploy_settings",
		"refresh_agent_card":        "agent:refresh_card",
	} {
		if got := session.tools[name].opts.AuditAction; got != want {
			t.Errorf("%s: audit action %q, want %q", name, got, want)
		}
	}
}

// The writes need ai_gateway:deploy:non_production as well as agent:update, as their REST routes do.
func TestAgentSettingsWritesNeedNonProductionDeploy(t *testing.T) {
	mock := NewMockToolsetHandler()
	s := setupTestServerWithScopes(t, &Tools{AgentSettings: mock}, rbac.AgentUpdate.Scope())
	for name, args := range map[string]map[string]any{
		"set_agent_deploy_settings": agentArgs(map[string]any{"settings": map[string]any{"enableApiKeySecurity": true}}),
		"refresh_agent_card":        agentArgs(nil),
	} {
		if msg := mustFail(t, s, name, args); !strings.Contains(msg, "amp:"+gwperm.DeployNonProduction) {
			t.Errorf("%s: got %q", name, msg)
		}
	}
	if len(mock.calls) != 0 {
		t.Errorf("a refused write reached the service: %v", mock.calls)
	}
}

func TestGetAgentCardRedactsCredentials(t *testing.T) {
	s, _ := setupTestServer(t)
	text := mustCall(t, s, "get_agent_card", agentArgs(map[string]any{"agent_name": testA2AAgent}))
	assertNoSecret(t, text)
	if !strings.Contains(text, `"token":"[redacted]"`) || !strings.Contains(text, `"name":"helper"`) ||
		!strings.Contains(text, `"source_url":"https://agent.example.com/.well-known/agent-card.json"`) {
		t.Errorf("got %s", text)
	}
	if msg := mustFail(t, s, "get_agent_card", agentArgs(nil)); !strings.Contains(msg, "refresh_agent_card") {
		t.Errorf("a missing card does not say what to call: %q", msg)
	}
}

func TestAgentSettingsValidate(t *testing.T) {
	s, mock := setupTestServer(t)
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{agentArgs(map[string]any{"settings": map[string]any{"enableApiKey": true}}), "settings is invalid"},
		{agentArgs(nil), "settings is required"},
		{agentArgs(map[string]any{"settings": map[string]any{"instrumentationVersion": "0.4.0"}}), "instrumentationVersion cannot be changed"},
		{map[string]any{"project_name": "", "agent_name": testAgentName, "settings": map[string]any{}}, "project_name is required"},
	} {
		if msg := mustFail(t, s, "set_agent_deploy_settings", tc.args); !strings.Contains(msg, tc.want) {
			t.Errorf("got %q, want it to contain %q", msg, tc.want)
		}
	}
	if len(mock.calls["UpdateAgentDeploySettings"]) != 0 {
		t.Error("invalid settings reached the service")
	}
	text := mustCall(t, s, "get_agent_configurations", agentArgs(nil))
	if !strings.Contains(text, `"enableApiKeySecurity":true`) {
		t.Errorf("got %s", text)
	}
}

// A flag named for a key stays readable; every string or number under a credential-named field is hidden.
// A card may carry a credential as a field named for its header, or as a {name, value} header entry, at the root or
// deeper; both are hidden, while ordinary headers and the stored document stay as they are.
func TestRedactDocumentHidesCredentialHeaders(t *testing.T) {
	doc := map[string]any{
		"Authorization": "Bearer " + testSecret,
		"extensions": map[string]any{"headers": []any{
			map[string]any{"name": "Authorization", "value": "Bearer " + testSecret},
			map[string]any{"name": "X-Request-Source", "value": "amp"},
		}},
	}
	got := redactDocument(doc)
	headers := got["extensions"].(map[string]any)["headers"].([]any)
	if got["Authorization"] != redactedValue || headers[0].(map[string]any)["value"] != redactedValue {
		t.Errorf("credential headers are not hidden: %v", got)
	}
	if headers[0].(map[string]any)["name"] != "Authorization" || headers[1].(map[string]any)["value"] != "amp" {
		t.Errorf("ordinary header fields changed: %v", got)
	}
	if doc["Authorization"] != "Bearer "+testSecret {
		t.Errorf("the stored document was changed")
	}
	root := redactDocument(map[string]any{"name": "Cookie", "value": "session=" + testSecret})
	if root["value"] != redactedValue || root["name"] != "Cookie" {
		t.Errorf("a header entry at the root is not hidden: %v", root)
	}
}

func TestRedactDocument(t *testing.T) {
	got := redactDocument(map[string]any{
		"enableApiKeySecurity": true,
		"apiKey":               map[string]any{"value": testSecret, "rotate": false},
		"accessTokens":         []any{testSecret},
		"refreshToken":         testSecret,
		"oauth":                map[string]any{"refresh_token": testSecret, "flow": "code"},
		"name":                 "helper",
	})
	oauth := got["oauth"].(map[string]any)
	if got["refreshToken"] != redactedValue || oauth["refresh_token"] != redactedValue || oauth["flow"] != "code" {
		t.Errorf("refresh tokens are not hidden: %v", got)
	}
	key := got["apiKey"].(map[string]any)
	if got["enableApiKeySecurity"] != true || key["value"] != redactedValue || key["rotate"] != false ||
		got["accessTokens"].([]any)[0] != redactedValue || got["name"] != "helper" {
		t.Errorf("got %v", got)
	}
}
