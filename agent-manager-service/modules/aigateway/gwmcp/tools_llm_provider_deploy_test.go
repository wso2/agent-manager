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
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

const testDeploymentID = "00000000-0000-0000-0000-0000000000d1"

// DeployLLMProvider serves a provider placed on testGatewayName. As the handler does, it asks allowChange only when
// the requested gateways differ, and records the call only when it saves.
func (m *MockToolsetHandler) DeployLLMProvider(
	_ context.Context, ouID, providerID string, gateways []string, allowChange func() error,
) (*LLMProviderPlacement, error) {
	if !sameGatewaySet(gateways, []string{testGatewayName}) {
		if err := allowChange(); err != nil {
			return nil, err
		}
	}
	m.recordCall("DeployLLMProvider", ouID, providerID, gateways)
	return &LLMProviderPlacement{
		Provider: testLLMProvider(providerID), Gateways: gateways,
		Deployments: []gwmodels.GatewayDeploymentResult{{GatewayID: "gw-2", Success: false, Error: "unreachable"}},
	}, nil
}

func testDeployment() *gwmodels.Deployment {
	status := gwmodels.DeploymentStatusDeployed
	return &gwmodels.Deployment{
		DeploymentID: uuid.MustParse(testDeploymentID), GatewayUUID: uuid.MustParse(testGatewayID), Status: &status, StatusDesired: &status,
		Content: []byte(testSecret), Metadata: map[string]interface{}{"auth": testSecret}, CreatedAt: time.Unix(1700000000, 0).UTC(),
	}
}

func (m *MockToolsetHandler) GetLLMProviderDeployments(
	_ context.Context, ouID, providerID string, gatewayID, status *string,
) ([]*gwmodels.Deployment, error) {
	m.recordCall("GetLLMProviderDeployments", ouID, providerID, gatewayID, status)
	return []*gwmodels.Deployment{testDeployment()}, nil
}

func (m *MockToolsetHandler) RestoreLLMProviderDeployment(
	_ context.Context, ouID, providerID, deploymentID, gatewayID string,
) (*gwmodels.Deployment, error) {
	m.recordCall("RestoreLLMProviderDeployment", ouID, providerID, deploymentID, gatewayID)
	if gatewayID != testGatewayID {
		return nil, gwerr.ErrGatewayIDMismatch
	}
	return testDeployment(), nil
}

func (m *MockToolsetHandler) ListLLMProviderConsumers(_ context.Context, ouID, providerID string) ([]gwsvc.LLMProviderConsumer, error) {
	m.recordCall("ListLLMProviderConsumers", ouID, providerID)
	return []gwsvc.LLMProviderConsumer{{ProxyID: "p1", ProxyName: "proxy-1", ProjectName: testProjectName, ConsumerType: "agent", ConsumerName: testAgentName}}, nil
}

// Returns the test specs for tools registered by registerLLMProviderDeployTools.
func llmProviderDeployToolSpecs() []toolTestSpec {
	return []toolTestSpec{
		{
			name: "deploy_llm_provider", toolset: "llm-provider", permissions: []rbac.Permission{gwperm.LLMProviderGatewayUpdate},
			descriptionKeywords: []string{"gateway", "undeployed", "credential"}, descriptionMinLen: 60,
			requiredParams: []string{"provider_id", "gateways"},
			testArgs:       map[string]any{"provider_id": testProviderID, "gateways": []any{testGatewayName, "gw-2"}},
			expectedMethod: "DeployLLMProvider",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProviderID || strings.Join(args[2].([]string), ",") != testGatewayName+",gw-2" {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "get_llm_provider_deployments", toolset: "llm-provider", permissions: []rbac.Permission{gwperm.LLMProviderGatewayRead},
			descriptionKeywords: []string{"deployments", "restore_llm_provider_deployment"}, descriptionMinLen: 40,
			requiredParams: []string{"provider_id"}, optionalParams: []string{"gateway_id", "status"},
			testArgs:       map[string]any{"provider_id": testProviderID, "status": "DEPLOYED"},
			expectedMethod: "GetLLMProviderDeployments",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[2].(*string) != nil || *args[3].(*string) != "DEPLOYED" {
					t.Errorf("filters: got %v", args)
				}
			},
		},
		{
			name: "restore_llm_provider_deployment", toolset: "llm-provider", permissions: []rbac.Permission{gwperm.LLMProviderGatewayDeploy},
			descriptionKeywords: []string{"earlier deployment"}, descriptionMinLen: 40,
			requiredParams: []string{"provider_id", "deployment_id", "gateway_id"},
			testArgs:       map[string]any{"provider_id": testProviderID, "deployment_id": testDeploymentID, "gateway_id": testGatewayID},
			expectedMethod: "RestoreLLMProviderDeployment",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[1] != testProviderID || args[2] != testDeploymentID || args[3] != testGatewayID {
					t.Errorf("args: got %v", args)
				}
			},
		},
		{
			name: "list_llm_provider_consumers", toolset: "llm-provider", permissions: []rbac.Permission{gwperm.LLMProviderGatewayRead},
			descriptionKeywords: []string{"agents"}, descriptionMinLen: 30,
			requiredParams: []string{"provider_id"},
			testArgs:       map[string]any{"provider_id": testProviderID},
			expectedMethod: "ListLLMProviderConsumers",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[1] != testProviderID {
					t.Errorf("args: got %v", args)
				}
			},
		},
	}
}

func TestLLMProviderDeployToolsAuditActions(t *testing.T) {
	session, _ := setupTestServer(t)
	for name, want := range map[string]string{
		"deploy_llm_provider":             "llm_provider_gateway:update",
		"restore_llm_provider_deployment": "llm_provider_gateway:restore",
	} {
		if got := session.tools[name].opts.AuditAction; got != want {
			t.Errorf("%s: audit action %q, want %q", name, got, want)
		}
	}
}

// Changing where a provider runs needs the deploy permission too, as the REST gateway-config PUT does; saving the
// same placement does not.
func TestDeployLLMProviderNeedsDeployPermissionToChangePlacement(t *testing.T) {
	mock := NewMockToolsetHandler()
	s := setupTestServerWithScopes(t, &Tools{LLMProviders: mock}, rbac.Permission(gwperm.LLMProviderGatewayUpdate).Scope())
	msg := mustFail(t, s, "deploy_llm_provider", map[string]any{"provider_id": testProviderID, "gateways": []any{"gw-2"}})
	if !strings.Contains(msg, "amp:"+gwperm.LLMProviderGatewayDeploy) {
		t.Errorf("got %q", msg)
	}
	if len(mock.calls["DeployLLMProvider"]) != 0 {
		t.Error("the placement was saved without the deploy permission")
	}
	mustCall(t, s, "deploy_llm_provider", map[string]any{"provider_id": testProviderID, "gateways": []any{testGatewayName}})
}

func TestDeployLLMProviderReportsPlacementAndWarnings(t *testing.T) {
	s, _ := setupTestServer(t)
	text := mustCall(t, s, "deploy_llm_provider", map[string]any{"provider_id": testProviderID, "gateways": []any{testGatewayName, "gw-2"}})
	assertNoSecret(t, text)
	if !strings.Contains(text, "could not deploy to gateway gw-2: unreachable") || !strings.Contains(text, `"gateways":["edge-gw","gw-2"]`) {
		t.Errorf("got %s", text)
	}
	if msg := mustFail(t, s, "deploy_llm_provider", map[string]any{"provider_id": testProviderID}); !strings.Contains(msg, "gateways is required") {
		t.Errorf("a missing gateway list was not refused: %s", msg)
	}
}

func TestDeploymentToolsOmitContentAndMapErrors(t *testing.T) {
	s, _ := setupTestServer(t)
	text := mustCall(t, s, "get_llm_provider_deployments", map[string]any{"provider_id": testProviderID})
	assertNoSecret(t, text)
	if !strings.Contains(text, testDeploymentID) || !strings.Contains(text, `"status":"DEPLOYED"`) {
		t.Errorf("got %s", text)
	}
	msg := mustFail(t, s, "restore_llm_provider_deployment",
		map[string]any{"provider_id": testProviderID, "deployment_id": testDeploymentID, "gateway_id": "00000000-0000-0000-0000-0000000000a2"})
	if !strings.Contains(msg, "bound to a different gateway") {
		t.Errorf("got %q", msg)
	}
	if msg := mustFail(t, s, "restore_llm_provider_deployment", map[string]any{"provider_id": testProviderID, "deployment_id": "", "gateway_id": ""}); !strings.Contains(msg, "get_llm_provider_deployments") {
		t.Errorf("got %q", msg)
	}
}

func TestSameGatewaySet(t *testing.T) {
	for _, tc := range []struct {
		a, b []string
		want bool
	}{
		{[]string{"a", "b"}, []string{"b", "a"}, true},
		{nil, []string{}, true},
		{[]string{"a"}, []string{"a", "b"}, false},
		{[]string{"a", "b"}, []string{"a"}, false},
		{[]string{"a", "a"}, []string{"a"}, true},
	} {
		if got := sameGatewaySet(tc.a, tc.b); got != tc.want {
			t.Errorf("sameGatewaySet(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
