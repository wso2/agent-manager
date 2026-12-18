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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

const testGatewayName = "edge-gw"

// testGateway carries a token and properties, which no tool may return.
func testGateway(active bool) gwsvc.GatewayResponse {
	return gwsvc.GatewayResponse{
		ID: testGatewayID, Name: testGatewayName, DisplayName: "Edge", Token: testSecret,
		Properties: map[string]interface{}{"apiKey": testSecret}, Vhost: "edge.example.com",
		FunctionalityType: "egress", IsActive: active, Hosting: "SELF_HOSTED", UpdatedAt: time.Unix(1700000000, 0).UTC(),
	}
}

func (m *MockToolsetHandler) ListGateways(
	_ context.Context, ouID string, filters *gwsvc.GatewayListFilters, limit, offset int,
) (*gwsvc.GatewayListResponse, error) {
	m.recordCall("ListGateways", ouID, filters, limit, offset)
	return &gwsvc.GatewayListResponse{
		Count: 1, List: []gwsvc.GatewayResponse{testGateway(true)},
		Pagination: gwsvc.Pagination{Total: 1, Limit: limit, Offset: offset},
	}, nil
}

func (m *MockToolsetHandler) GetGateway(_ context.Context, ouID, gatewayID string) (*gwsvc.GatewayResponse, error) {
	m.recordCall("GetGateway", ouID, gatewayID)
	if gatewayID != testGatewayName && gatewayID != testGatewayID {
		return nil, gwerr.ErrGatewayNotFound
	}
	gw := testGateway(false)
	return &gw, nil
}

func (m *MockToolsetHandler) GetGatewayStatus(_ context.Context, ouID string, gatewayID *string) (*gwsvc.GatewayStatusListResponse, error) {
	m.recordCall("GetGatewayStatus", ouID, gatewayID)
	return &gwsvc.GatewayStatusListResponse{Count: 1, List: []gwsvc.GatewayStatusResponse{{ID: testGatewayID, Name: testGatewayName, IsActive: true}}}, nil
}

// Returns the test specs for tools registered by registerGatewayTools.
func gatewayToolSpecs() []toolTestSpec {
	return []toolTestSpec{
		{
			name: "list_gateways", toolset: "gateway", permissions: []rbac.Permission{gwperm.Read},
			descriptionKeywords: []string{"gateway", "never returned"}, descriptionMinLen: 40,
			optionalParams: []string{"type", "status", "hosting", "limit", "offset"},
			testArgs:       map[string]any{"type": "egress", "status": "ACTIVE", "hosting": "SELF_HOSTED"},
			expectedMethod: "ListGateways",
			validateCall: func(t *testing.T, args []interface{}) {
				f := args[1].(*gwsvc.GatewayListFilters)
				if f.FunctionalityType == nil || *f.FunctionalityType != "EGRESS" || f.Status == nil || !*f.Status ||
					f.Hosting != gwmodels.GatewayHostingSelfHosted {
					t.Errorf("filters: got %+v", f)
				}
				if args[0] != testOrgName || args[2] != 100 || args[3] != 0 {
					t.Errorf("org and page: got %v", args)
				}
			},
		},
		{
			name: "get_gateway", toolset: "gateway", permissions: []rbac.Permission{gwperm.Read},
			descriptionKeywords: []string{"gateway", "token"}, descriptionMinLen: 30,
			requiredParams: []string{"gateway_id"},
			testArgs:       map[string]any{"gateway_id": testGatewayName},
			expectedMethod: "GetGateway",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testGatewayName {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "get_gateway_health", toolset: "gateway", permissions: []rbac.Permission{gwperm.Read},
			descriptionKeywords: []string{"healthy"}, descriptionMinLen: 30,
			requiredParams: []string{"gateway_id"},
			testArgs:       map[string]any{"gateway_id": testGatewayID},
			expectedMethod: "GetGateway",
			validateCall:   func(t *testing.T, args []interface{}) {},
		},
		{
			name: "get_gateway_status", toolset: "gateway", permissions: []rbac.Permission{gwperm.Read},
			descriptionKeywords: []string{"status"}, descriptionMinLen: 30,
			optionalParams: []string{"gateway_id"},
			testArgs:       map[string]any{"gateway_id": testGatewayID},
			expectedMethod: "GetGatewayStatus",
			validateCall: func(t *testing.T, args []interface{}) {
				if id, ok := args[1].(*string); !ok || id == nil || *id != testGatewayID {
					t.Errorf("gateway id: got %v", args[1])
				}
			},
		},
	}
}

// No gateway tool returns a gateway's token or its properties.
func TestGatewayToolsNeverReturnTokens(t *testing.T) {
	s, _ := setupTestServer(t)
	for name, args := range map[string]map[string]any{
		"list_gateways":      {},
		"get_gateway":        {"gateway_id": testGatewayName},
		"get_gateway_health": {"gateway_id": testGatewayName},
		"get_gateway_status": {},
	} {
		text := mustCall(t, s, name, args)
		assertNoSecret(t, text)
		if strings.Contains(text, `"token"`) || strings.Contains(text, "properties") {
			t.Errorf("%s returns a token or properties field: %s", name, text)
		}
	}
}

func TestGetGatewayHealthFollowsActiveState(t *testing.T) {
	s, _ := setupTestServer(t)
	if text := mustCall(t, s, "get_gateway_health", map[string]any{"gateway_id": testGatewayName}); !strings.Contains(text, `"status":"unhealthy"`) {
		t.Errorf("an inactive gateway is reported healthy: %s", text)
	}
}

func TestGatewayToolsValidateAndMapErrors(t *testing.T) {
	s, mock := setupTestServer(t)
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"list_gateways", map[string]any{"hosting": "cloud"}, "hosting must be MANAGED or SELF_HOSTED"},
		{"list_gateways", map[string]any{"status": "up"}, "status must be ACTIVE or INACTIVE"},
		{"list_gateways", map[string]any{"type": "sideways"}, "type must be"},
		{"list_gateways", map[string]any{"limit": 0}, "limit must be between 1 and 1000"},
		{"get_gateway", map[string]any{"gateway_id": " "}, "gateway_id is required"},
		{"get_gateway", map[string]any{"gateway_id": "nope"}, "Call list_gateways"},
	} {
		if msg := mustFail(t, s, tc.tool, tc.args); !strings.Contains(msg, tc.want) {
			t.Errorf("%s %v: got %q, want it to contain %q", tc.tool, tc.args, msg, tc.want)
		}
	}
	if len(mock.calls["ListGateways"]) != 0 {
		t.Error("an invalid filter reached the service")
	}
}
