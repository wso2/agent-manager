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

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

const testLLMProxyID = "support-proxy"

// testLLMProxy carries an upstream credential, which no tool may return.
func testLLMProxy() LLMProxyView {
	authType, header, value, ctxPath := "api-key", "Authorization", testSecret, "/support"
	return LLMProxyView{
		Proxy: &gwmodels.LLMProxy{
			UUID: uuid.MustParse("00000000-0000-0000-0000-0000000000b1"), Handle: testLLMProxyID, Name: "Support", Version: "v1",
			Configuration: gwmodels.LLMProxyConfig{
				Context:      &ctxPath,
				UpstreamAuth: &gwmodels.UpstreamAuth{Type: &authType, Header: &header, Value: &value},
				Policies:     []gwmodels.LLMPolicy{{Name: testGuardrailName, Version: "v1"}},
			},
		},
		Provider: testProviderID, Gateways: []string{testGatewayName},
	}
}

func (m *MockToolsetHandler) ListLLMProxies(_ context.Context, ouID, projectName string, limit, offset int) ([]LLMProxyView, int, error) {
	m.recordCall("ListLLMProxies", ouID, projectName, limit, offset)
	if projectName != testProjectName {
		return nil, 0, gwerr.ErrProjectNotFound
	}
	return []LLMProxyView{testLLMProxy()}, 1, nil
}

func (m *MockToolsetHandler) GetLLMProxy(_ context.Context, ouID, projectName, proxyID string) (*LLMProxyView, error) {
	m.recordCall("GetLLMProxy", ouID, projectName, proxyID)
	if proxyID != testLLMProxyID {
		return nil, gwerr.ErrLLMProxyNotFound
	}
	v := testLLMProxy()
	return &v, nil
}

func (m *MockToolsetHandler) GetLLMProxyDeployments(
	_ context.Context, ouID, projectName, proxyID string, gatewayID, status *string,
) ([]*gwmodels.Deployment, error) {
	m.recordCall("GetLLMProxyDeployments", ouID, projectName, proxyID, gatewayID, status)
	return []*gwmodels.Deployment{testDeployment()}, nil
}

func (m *MockToolsetHandler) ListCatalog(_ context.Context, ouID, kind string, limit, offset int) ([]gwmodels.CatalogEntry, int64, error) {
	m.recordCall("ListCatalog", ouID, kind, limit, offset)
	return []gwmodels.CatalogEntry{{Handle: "weather", Name: "Weather", Version: "v1", Kind: gwmodels.CatalogKindMCPProxy, InCatalog: true}}, 1, nil
}

func (m *MockToolsetHandler) ListCatalogLLMProviders(_ context.Context, filters *gwmodels.CatalogListFilters) ([]gwmodels.CatalogLLMProviderEntry, int64, error) {
	m.recordCall("ListCatalogLLMProviders", filters)
	on := true
	return []gwmodels.CatalogLLMProviderEntry{{
		Handle: testProviderID, Name: "Test Provider", Kind: gwmodels.CatalogKindLLMProvider, InCatalog: true,
		ModelProviders: []gwmodels.LLMModelProvider{{ID: "openai", Models: []gwmodels.LLMModel{{ID: "gpt-4o"}}}},
		Security:       &gwmodels.SecuritySummary{APIKeyEnabled: &on},
		Deployments:    []gwmodels.DeploymentSummary{{GatewayName: testGatewayName, Status: gwmodels.DeploymentStatusDeployed}},
	}}, 1, nil
}

func (m *MockToolsetHandler) ListA2AProxies(_ context.Context, ouID, projectName string, limit, offset int) ([]gwmodels.A2AProxyStatus, int, error) {
	m.recordCall("ListA2AProxies", ouID, projectName, limit, offset)
	return []gwmodels.A2AProxyStatus{{AgentName: testAgentName, Status: gwmodels.DeploymentStatusDeployed, UpstreamAuthHeader: testSecret}}, 1, nil
}

func (m *MockToolsetHandler) GetA2AProxy(_ context.Context, ouID, projectName, agentName string) (*gwmodels.A2AProxyStatus, error) {
	m.recordCall("GetA2AProxy", ouID, projectName, agentName)
	return &gwmodels.A2AProxyStatus{
		AgentName: agentName, Status: gwmodels.DeploymentStatusDeployed, UpstreamAuthHeader: testSecret,
		GatewayURL: "https://gw.example.com/a2a/" + agentName,
	}, nil
}

// Returns the test specs for tools registered by registerLLMProxyTools, registerCatalogTools and
// registerA2AProxyTools.
func proxyAndCatalogToolSpecs() []toolTestSpec {
	proxyRef := map[string]any{"project_name": testProjectName, "proxy_id": testLLMProxyID}
	return []toolTestSpec{
		{
			name: "list_llm_proxies", toolset: "llm-proxy", permissions: []rbac.Permission{gwperm.LLMProxyRead},
			descriptionKeywords: []string{"llm provider", "never returned"}, descriptionMinLen: 40,
			requiredParams: []string{"project_name"}, optionalParams: []string{"limit", "offset"},
			testArgs: map[string]any{"project_name": testProjectName}, expectedMethod: "ListLLMProxies",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[1] != testProjectName || args[2] != 20 || args[3] != 0 {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "get_llm_proxy", toolset: "llm-proxy", permissions: []rbac.Permission{gwperm.LLMProxyRead},
			descriptionKeywords: []string{"never returned"}, descriptionMinLen: 40, requiredParams: []string{"project_name", "proxy_id"},
			testArgs: proxyRef, expectedMethod: "GetLLMProxy",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[1] != testProjectName || args[2] != testLLMProxyID {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "get_llm_proxy_deployments", toolset: "llm-proxy", permissions: []rbac.Permission{gwperm.LLMProxyRead},
			descriptionKeywords: []string{"deployments"}, descriptionMinLen: 40, requiredParams: []string{"project_name", "proxy_id"},
			optionalParams: []string{"gateway_id", "status"},
			testArgs:       map[string]any{"project_name": testProjectName, "proxy_id": testLLMProxyID, "gateway_id": testGatewayID},
			expectedMethod: "GetLLMProxyDeployments",
			validateCall: func(t *testing.T, args []interface{}) {
				if *args[3].(*string) != testGatewayID || args[4].(*string) != nil {
					t.Errorf("filters: got %v", args)
				}
			},
		},
		{
			name: "list_catalog", toolset: "catalog", permissions: []rbac.Permission{gwperm.CatalogRead},
			descriptionKeywords: []string{"catalog", "llmprovider"}, descriptionMinLen: 40,
			optionalParams: []string{"kind", "name", "environment_id", "gateway_hosting", "limit", "offset"},
			testArgs:       map[string]any{"kind": gwmodels.CatalogKindLLMProvider, "gateway_hosting": "MANAGED", "environment_id": testEnvUUID},
			expectedMethod: "ListCatalogLLMProviders",
			validateCall: func(t *testing.T, args []interface{}) {
				f := args[0].(*gwmodels.CatalogListFilters)
				if f.OrganizationName != testOrgName || f.GatewayHosting != gwmodels.GatewayHostingManaged || f.EnvironmentUUID != testEnvUUID || f.Limit != 50 {
					t.Errorf("filters: got %+v", f)
				}
			},
		},
		{
			name: "list_a2a_proxies", toolset: "a2a-proxy", permissions: []rbac.Permission{gwperm.A2AProxyRead},
			descriptionKeywords: []string{"a2a", "never returned"}, descriptionMinLen: 40,
			requiredParams: []string{"project_name"}, optionalParams: []string{"limit", "offset"},
			testArgs: map[string]any{"project_name": testProjectName}, expectedMethod: "ListA2AProxies",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProjectName {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "get_a2a_proxy", toolset: "a2a-proxy", permissions: []rbac.Permission{gwperm.A2AProxyRead},
			descriptionKeywords: []string{"a2a"}, descriptionMinLen: 40, requiredParams: []string{"project_name", "agent_name"},
			testArgs: agentArgs(nil), expectedMethod: "GetA2AProxy",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[2] != testAgentName {
					t.Errorf("args: got %v", args)
				}
			},
		},
	}
}

// LLM and A2A proxies are shown with their upstream credential only as configured or not.
func TestProxyToolsNeverReturnUpstreamCredentials(t *testing.T) {
	s, _ := setupTestServer(t)
	for name, args := range map[string]map[string]any{
		"list_llm_proxies": {"project_name": testProjectName},
		"get_llm_proxy":    {"project_name": testProjectName, "proxy_id": testLLMProxyID},
		"list_a2a_proxies": {"project_name": testProjectName},
		"get_a2a_proxy":    agentArgs(nil),
	} {
		text := mustCall(t, s, name, args)
		assertNoSecret(t, text)
		if !strings.Contains(text, `"upstream_auth_configured":true`) {
			t.Errorf("%s does not say an upstream credential is configured: %s", name, text)
		}
	}
	text := mustCall(t, s, "get_llm_proxy", map[string]any{"project_name": testProjectName, "proxy_id": testLLMProxyID})
	if !strings.Contains(text, `"provider":"test-provider"`) || !strings.Contains(text, `"gateways":["edge-gw"]`) || !strings.Contains(text, `"context":"/support"`) {
		t.Errorf("got %s", text)
	}
}

func TestProxyAndCatalogToolsValidateAndMapErrors(t *testing.T) {
	s, mock := setupTestServer(t)
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"list_llm_proxies", map[string]any{"project_name": "other"}, "Call list_projects"},
		{"get_llm_proxy", map[string]any{"project_name": testProjectName, "proxy_id": "nope"}, "Call list_llm_proxies"},
		{"get_llm_proxy", map[string]any{"project_name": testProjectName, "proxy_id": ""}, "proxy_id is required"},
		{"list_a2a_proxies", map[string]any{"project_name": testProjectName, "limit": 101}, "limit must be between 1 and 100"},
		{"list_catalog", map[string]any{"kind": "widget"}, "kind must be one of"},
		{"list_catalog", map[string]any{"kind": gwmodels.CatalogKindMCPProxy, "name": "x"}, "LlmProvider entries only"},
		{"list_catalog", map[string]any{"kind": gwmodels.CatalogKindLLMProvider, "environment_id": "dev"}, "environment's UUID"},
		{"list_catalog", map[string]any{"kind": gwmodels.CatalogKindLLMProvider, "gateway_hosting": "cloud"}, "MANAGED or SELF_HOSTED"},
	} {
		if msg := mustFail(t, s, tc.tool, tc.args); !strings.Contains(msg, tc.want) {
			t.Errorf("%s %v: got %q, want it to contain %q", tc.tool, tc.args, msg, tc.want)
		}
	}
	if len(mock.calls["ListCatalog"])+len(mock.calls["ListCatalogLLMProviders"]) != 0 {
		t.Error("an invalid catalog query reached the service")
	}
	text := mustCall(t, s, "list_catalog", nil)
	if !strings.Contains(text, `"id":"weather"`) || argAt(t, mock, "ListCatalog", 1) != "" {
		t.Errorf("got %s", text)
	}
	text = mustCall(t, s, "list_catalog", map[string]any{"kind": gwmodels.CatalogKindLLMProvider})
	if !strings.Contains(text, `"models":["gpt-4o"]`) || !strings.Contains(text, `"api_key_required":true`) {
		t.Errorf("got %s", text)
	}
}
