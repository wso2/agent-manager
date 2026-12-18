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
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

const (
	testIssuerID   = "00000000-0000-0000-0000-0000000000f1"
	testMCPPolicy  = "mcp-acl"
	busyProxyID    = "busy-proxy"
	serverProxyID  = "server-owned"
	weatherProxyID = "weather"
)

// storedURLProxy is a URL proxy whose upstream credential is stored, which no tool may return or overwrite.
func storedURLProxy(id string) *gwmodels.MCPProxyDTO {
	header, value, project := "Authorization", testSecret, testProjectName
	return &gwmodels.MCPProxyDTO{
		ID: id, Name: "Weather", Version: "v1", ProjectName: &project,
		Upstream:  &gwmodels.MCPProxyUpstream{URL: "https://weather.example.com/mcp", Auth: &gwmodels.MCPProxyUpstreamAuth{Type: "api-key", Header: &header, Value: &value}},
		Placement: []gwmodels.MCPGatewayPlacement{{DeploymentSummary: gwmodels.DeploymentSummary{GatewayName: testGatewayName}}},
	}
}

func (m *MockToolsetHandler) ListMCPPolicies(_ context.Context, ouID, proxyID string) (*gwmodels.PolicyCatalogResponse, error) {
	m.recordCall("ListMCPPolicies", ouID, proxyID)
	return &gwmodels.PolicyCatalogResponse{AvailabilityKnown: true, List: []gwmodels.PolicyCatalogItem{
		{Name: testMCPPolicy, Version: "v1", Status: gwmodels.PolicyCatalogStatusInstalled, Parameters: map[string]interface{}{"type": "object"}},
		{Name: "not-here", Version: "v1", Status: gwmodels.PolicyCatalogStatusNotInstalled},
	}}, nil
}

func (m *MockToolsetHandler) CreateMCPProxy(_ context.Context, ouID string, req *gwmodels.MCPProxyDTO) (*gwmodels.MCPProxyDTO, error) {
	m.recordCall("CreateMCPProxy", ouID, req)
	if req.ID == weatherProxyID+"-taken" {
		return nil, gwerr.ErrMCPProxyExists
	}
	return req, nil
}

// UpdateMCPProxy applies change to the update the handler builds from a stored URL proxy, as the handler does.
func (m *MockToolsetHandler) UpdateMCPProxy(
	_ context.Context, ouID, proxyID string, change func(*gwmodels.MCPProxyDTO) error,
) (*gwmodels.MCPProxyDTO, error) {
	if proxyID == serverProxyID {
		return nil, gwerr.ErrMCPProxyServerOwned
	}
	req := mcpProxyUpdateOf(storedURLProxy(proxyID))
	if err := change(req); err != nil {
		return nil, err
	}
	m.recordCall("UpdateMCPProxy", ouID, proxyID, req)
	return req, nil
}

func (m *MockToolsetHandler) DeleteMCPProxy(_ context.Context, ouID, proxyID string) error {
	m.recordCall("DeleteMCPProxy", ouID, proxyID)
	if proxyID == busyProxyID {
		return gwerr.ErrMCPProxyHasMappings
	}
	return nil
}

func (m *MockToolsetHandler) ListMCPProxyScopes(_ context.Context, ouID, proxyID string) (*gwmodels.MCPProxyScopesResult, error) {
	m.recordCall("ListMCPProxyScopes", ouID, proxyID)
	return &gwmodels.MCPProxyScopesResult{ProxyHandle: proxyID, Scopes: []gwmodels.MCPProxyScope{{Action: "read", Tools: []string{"get_forecast"}}}}, nil
}

func testIssuerView() gwmodels.MCPProxyIssuerView {
	return gwmodels.MCPProxyIssuerView{
		Issuer:          gwmodels.MCPProxyIssuer{UUID: uuid.MustParse(testIssuerID), Issuer: "https://idp.example.com", CreatedAt: time.Unix(1700000000, 0).UTC()},
		Rules:           []gwmodels.MCPProxyToolRuleView{{ToolName: "get_forecast", Claims: []gwmodels.MCPToolClaim{{Claim: "groups", Values: []string{"ops"}}}}},
		ConnectedAgents: []gwmodels.MCPAgentRef{{Name: "zeta", Project: testProjectName}, {Name: "alpha", Project: testProjectName}},
		Trusted:         true,
	}
}

func (m *MockToolsetHandler) ListMCPProxyIssuers(_ context.Context, ouID, proxyID string) ([]gwmodels.MCPProxyIssuerView, error) {
	m.recordCall("ListMCPProxyIssuers", ouID, proxyID)
	return []gwmodels.MCPProxyIssuerView{testIssuerView()}, nil
}

func (m *MockToolsetHandler) GetMCPProxyIssuer(_ context.Context, ouID, proxyID, issuerID string) (*gwmodels.MCPProxyIssuerView, error) {
	m.recordCall("GetMCPProxyIssuer", ouID, proxyID, issuerID)
	v := testIssuerView()
	return &v, nil
}

// Returns the test specs for tools registered by registerMCPProxyManageTools.
func mcpProxyManageToolSpecs() []toolTestSpec {
	return []toolTestSpec{
		{
			name: "list_mcp_policies", toolset: "mcp-proxy", permissions: []rbac.Permission{gwperm.MCPProxyRead},
			descriptionKeywords: []string{"policies", "params_schema"}, descriptionMinLen: 40, optionalParams: []string{"proxy_id", "name"},
			testArgs: map[string]any{"proxy_id": testProxyID}, expectedMethod: "ListMCPPolicies",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProxyID {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "create_mcp_proxy", toolset: "mcp-proxy", permissions: []rbac.Permission{gwperm.MCPProxyCreate},
			descriptionKeywords: []string{"mcp_server", "upstream_url", "credential"}, descriptionMinLen: 60,
			requiredParams: []string{"name", "display_name", "version"},
			optionalParams: []string{"description", "context", "mcp_server", "upstream_url", "project_name", "gateways", "in_catalog", "policies"},
			testArgs: map[string]any{
				"name": weatherProxyID, "display_name": "Weather", "version": "v1", "upstream_url": "https://weather.example.com/mcp",
				"project_name": testProjectName, "gateways": []any{testGatewayName}, "policies": []any{map[string]any{"name": testMCPPolicy, "version": "v1"}},
			},
			expectedMethod: "CreateMCPProxy",
			validateCall: func(t *testing.T, args []interface{}) {
				req := args[1].(*gwmodels.MCPProxyDTO)
				if req.ID != weatherProxyID || req.Upstream == nil || req.Upstream.Auth != nil || req.McpServer != nil ||
					req.ProjectName == nil || *req.ProjectName != testProjectName || len(req.Gateways) != 1 || req.Policies == nil || len(*req.Policies) != 1 {
					t.Errorf("request: got %+v", req)
				}
			},
		},
		{
			name: "update_mcp_proxy", toolset: "mcp-proxy", permissions: []rbac.Permission{gwperm.MCPProxyUpdate},
			descriptionKeywords: []string{"upstream credential"}, descriptionMinLen: 60, requiredParams: []string{"proxy_id"},
			optionalParams: []string{"display_name", "description", "version", "in_catalog", "gateways", "policies"},
			testArgs:       map[string]any{"proxy_id": weatherProxyID, "description": "new", "gateways": []any{}},
			expectedMethod: "UpdateMCPProxy",
			validateCall: func(t *testing.T, args []interface{}) {
				req := args[2].(*gwmodels.MCPProxyDTO)
				// The stored credential is kept by leaving its value out; the type and header stay.
				if req.Upstream == nil || req.Upstream.Auth == nil || req.Upstream.Auth.Value != nil || req.Upstream.Auth.Type != "api-key" {
					t.Errorf("upstream: got %+v", req.Upstream)
				}
				if req.Name != "Weather" || req.Description == nil || *req.Description != "new" || req.Gateways == nil || len(req.Gateways) != 0 {
					t.Errorf("request: got %+v", req)
				}
			},
		},
		{
			name: "delete_mcp_proxy", toolset: "mcp-proxy", permissions: []rbac.Permission{gwperm.MCPProxyDelete},
			descriptionKeywords: []string{"cannot be undone"}, descriptionMinLen: 40, requiredParams: []string{"proxy_id"},
			testArgs: map[string]any{"proxy_id": weatherProxyID}, expectedMethod: "DeleteMCPProxy",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != weatherProxyID {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "list_mcp_proxy_scopes", toolset: "mcp-proxy", permissions: []rbac.Permission{gwperm.ScopeRead},
			descriptionKeywords: []string{"scopes"}, descriptionMinLen: 30, requiredParams: []string{"proxy_id"},
			testArgs: map[string]any{"proxy_id": weatherProxyID}, expectedMethod: "ListMCPProxyScopes",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[1] != weatherProxyID {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "list_mcp_proxy_issuers", toolset: "mcp-proxy", permissions: []rbac.Permission{gwperm.MCPProxyRead},
			descriptionKeywords: []string{"issuer_id"}, descriptionMinLen: 40, requiredParams: []string{"proxy_id"},
			optionalParams: []string{"issuer_id"},
			testArgs:       map[string]any{"proxy_id": weatherProxyID, "issuer_id": testIssuerID}, expectedMethod: "GetMCPProxyIssuer",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[1] != weatherProxyID || args[2] != testIssuerID {
					t.Errorf("args: got %v", args)
				}
			},
		},
	}
}

func TestMCPProxyManageToolsAuditActions(t *testing.T) {
	session, _ := setupTestServer(t)
	for name, want := range map[string]string{
		"create_mcp_proxy": "mcp_proxy:create", "update_mcp_proxy": "mcp_proxy:update", "delete_mcp_proxy": "mcp_proxy:delete",
	} {
		if got := session.tools[name].opts.AuditAction; got != want {
			t.Errorf("%s: audit action %q, want %q", name, got, want)
		}
	}
}

func TestMCPProxyWritesNeverReturnOrTakeCredentials(t *testing.T) {
	s, mock := setupTestServer(t)
	text := mustCall(t, s, "update_mcp_proxy", map[string]any{"proxy_id": weatherProxyID, "display_name": "Weather 2"})
	assertNoSecret(t, text)
	if !strings.Contains(text, `"upstream_auth_configured":true`) || !strings.Contains(text, `"name":"Weather 2"`) {
		t.Errorf("got %s", text)
	}
	for _, args := range []map[string]any{
		{"name": weatherProxyID, "display_name": "W", "version": "v1", "upstream_url": "https://x.example.com", "auth": map[string]any{"value": testSecret}},
		{
			"name": weatherProxyID, "display_name": "W", "version": "v1", "upstream_url": "https://x.example.com",
			"policies": []any{map[string]any{"name": testMCPPolicy, "version": "v1", "params": map[string]any{"headers": map[string]any{"apiKey": testSecret}}}},
		},
	} {
		assertNoSecret(t, mustFail(t, s, "create_mcp_proxy", args))
	}
	if msg := mustFail(t, s, "update_mcp_proxy", map[string]any{"proxy_id": weatherProxyID, "upstream": map[string]any{"auth": "x"}}); !strings.Contains(msg, "invalid arguments") {
		t.Errorf("an upstream change was not refused: %q", msg)
	}
	if len(mock.calls["CreateMCPProxy"]) != 0 {
		t.Error("a credential reached the service")
	}
}

func TestMCPProxyManageToolsValidateAndMapErrors(t *testing.T) {
	s, mock := setupTestServer(t)
	base := func(extra map[string]any) map[string]any {
		args := map[string]any{"name": weatherProxyID, "display_name": "W", "version": "v1"}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"create_mcp_proxy", base(nil), "exactly one of mcp_server"},
		{"create_mcp_proxy", base(map[string]any{"mcp_server": "s", "upstream_url": "https://x.example.com"}), "exactly one of mcp_server"},
		{"create_mcp_proxy", base(map[string]any{"version": " ", "mcp_server": "s"}), "name, display_name and version are required"},
		{"create_mcp_proxy", base(map[string]any{"mcp_server": "s", "policies": []any{map[string]any{"name": testMCPPolicy}}}), "name and version are required"},
		{"update_mcp_proxy", map[string]any{"proxy_id": weatherProxyID, "display_name": " "}, "display_name must not be empty"},
		{"update_mcp_proxy", map[string]any{"proxy_id": serverProxyID}, "through its MCP server"},
		{"delete_mcp_proxy", map[string]any{"proxy_id": busyProxyID}, "detach_mcp_proxy_from_agent"},
		{"delete_mcp_proxy", map[string]any{"proxy_id": ""}, "proxy_id is required"},
		{"list_mcp_policies", map[string]any{"name": "not-here"}, "no policy named"},
		{"list_mcp_proxy_issuers", map[string]any{"proxy_id": " "}, "proxy_id is required"},
	} {
		if msg := mustFail(t, s, tc.tool, tc.args); !strings.Contains(msg, tc.want) {
			t.Errorf("%s %v: got %q, want it to contain %q", tc.tool, tc.args, msg, tc.want)
		}
	}
	if len(mock.calls["CreateMCPProxy"])+len(mock.calls["UpdateMCPProxy"]) != 0 {
		t.Errorf("a refused write reached the service: %v", mock.calls)
	}
	if msg := mustFail(t, s, "create_mcp_proxy", base(map[string]any{"name": weatherProxyID + "-taken", "mcp_server": "s"})); !strings.Contains(msg, "Pick another name") {
		t.Errorf("got %q", msg)
	}
}

func TestMCPProxyManageReads(t *testing.T) {
	s, _ := setupTestServer(t)
	text := mustCall(t, s, "list_mcp_policies", nil)
	if !strings.Contains(text, testMCPPolicy) || strings.Contains(text, "not-here") || strings.Contains(text, "params_schema") {
		t.Errorf("only installed policies, without schemas, are listed: %s", text)
	}
	if text = mustCall(t, s, "list_mcp_policies", map[string]any{"name": testMCPPolicy}); !strings.Contains(text, "params_schema") {
		t.Errorf("one policy comes with its schema: %s", text)
	}
	text = mustCall(t, s, "list_mcp_proxy_issuers", map[string]any{"proxy_id": weatherProxyID})
	if !strings.Contains(text, testIssuerID) || strings.Index(text, `"alpha"`) > strings.Index(text, `"zeta"`) {
		t.Errorf("got %s", text)
	}
	if text = mustCall(t, s, "list_mcp_proxy_scopes", map[string]any{"proxy_id": weatherProxyID}); !strings.Contains(text, `"tools":["get_forecast"]`) {
		t.Errorf("got %s", text)
	}
}

// The update starts from the stored proxy, leaving out the upstream credential's value so the service keeps it.
func TestMCPProxyUpdateOfKeepsCredentialOut(t *testing.T) {
	req := mcpProxyUpdateOf(storedURLProxy(weatherProxyID))
	if req.Upstream.Auth.Value != nil || *req.Upstream.Auth.Header != "Authorization" || req.Gateways != nil || req.Placement != nil {
		t.Errorf("got %+v", req)
	}
}
