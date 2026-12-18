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
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// Returns the test specs for tools registered by registerAgentTools.
// New tools added to agents.go must have a spec here — registration_test.go fails the build otherwise.
func agentToolSpecs() []toolTestSpec {
	return []toolTestSpec{
		{
			name:                "list_agents",
			toolset:             "agent",
			permissions:         []rbac.Permission{rbac.AgentRead},
			action:              audit.ActionAgentRead,
			descriptionKeywords: []string{"list", "agent"},
			descriptionMinLen:   20,
			requiredParams:      []string{"project_name"},
			optionalParams:      []string{"limit", "offset"},
			testArgs: map[string]any{
				"project_name": testProjectName,
			},
			expectedMethod: "ListAgents",
			validateCall: func(t *testing.T, args []interface{}) {
				if got, want := args[0], testOrgName; got != want {
					t.Errorf("ouID: got %v, want %q", got, want)
				}
				if got, want := args[1], testProjectName; got != want {
					t.Errorf("projectName: got %v, want %q", got, want)
				}
			},
		},
		{
			name:                "list_project_agent_pairs",
			toolset:             "agent",
			permissions:         []rbac.Permission{rbac.AgentRead, rbac.ProjectRead},
			action:              audit.ActionAgentRead,
			descriptionKeywords: []string{"project", "agent"},
			descriptionMinLen:   20,
			requiredParams:      nil,
			optionalParams: []string{
				"project_search", "agent_search",
				"project_limit", "project_offset",
				"agent_limit", "agent_offset",
			},
			testArgs:       map[string]any{},
			expectedMethod: "ListProjects",
			validateCall: func(t *testing.T, args []interface{}) {
				if got, want := args[0], testOrgName; got != want {
					t.Errorf("ouID: got %v, want %q", got, want)
				}
			},
		},
		{
			name:                "create_external_agent",
			toolset:             "agent",
			permissions:         []rbac.Permission{rbac.AgentCreate, rbac.AgentTokenManage},
			action:              audit.ActionAgentCreate,
			descriptionKeywords: []string{"external", "agent"},
			descriptionMinLen:   20,
			requiredParams:      []string{"project_name", "agent_name", "display_name"},
			optionalParams:      []string{"description", "environment"},
			testArgs: map[string]any{
				"project_name": testProjectName,
				"agent_name":   testAgentName,
				"display_name": testDisplayName,

				"environment": testEnvName,
			},
			expectedMethod: "CreateAgent",
			validateCall: func(t *testing.T, args []interface{}) {
				if got, want := args[0], testOrgName; got != want {
					t.Errorf("ouID: got %v, want %q", got, want)
				}
				if got, want := args[1], testProjectName; got != want {
					t.Errorf("projectName: got %v, want %q", got, want)
				}
				req, ok := args[2].(*apiv1.CreateAgentRequest)
				if !ok {
					t.Fatalf("args[2] is not *apiv1.CreateAgentRequest: %T", args[2])
				}
				if got, want := req.Name, testAgentName; got != want {
					t.Errorf("CreateAgentRequest.Name: got %q, want %q", got, want)
				}
				if got, want := req.DisplayName, testDisplayName; got != want {
					t.Errorf("CreateAgentRequest.DisplayName: got %q, want %q", got, want)
				}
			},
		},
		{
			name:                "get_agent",
			toolset:             "agent",
			permissions:         []rbac.Permission{rbac.AgentRead},
			action:              audit.ActionAgentRead,
			descriptionKeywords: []string{"agent", "provisioning"},
			descriptionMinLen:   20,
			requiredParams:      []string{"project_name", "agent_name"},
			testArgs:            map[string]any{"project_name": testProjectName, "agent_name": testAgentName},
			expectedMethod:      "GetAgent",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProjectName || args[2] != testAgentName {
					t.Errorf("got %v, want [%q %q %q]", args, testOrgName, testProjectName, testAgentName)
				}
			},
		},
		{
			name:                "update_agent",
			toolset:             "agent",
			permissions:         []rbac.Permission{rbac.AgentUpdate},
			action:              audit.ActionAgentUpdate,
			descriptionKeywords: []string{"agent", "display name", "labels"},
			descriptionMinLen:   20,
			requiredParams:      []string{"project_name", "agent_name"},
			optionalParams:      []string{"display_name", "description", "labels"},
			testArgs: map[string]any{
				"project_name": testProjectName, "agent_name": testAgentName,
				"display_name": testDisplayName, "labels": map[string]any{"team": "search"},
			},
			expectedMethod: "UpdateAgentBasicInfo",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProjectName || args[2] != testAgentName {
					t.Errorf("got %v, want [%q %q %q ...]", args, testOrgName, testProjectName, testAgentName)
				}
				req, ok := args[3].(*apiv1.UpdateAgentBasicInfoRequest)
				if !ok {
					t.Fatalf("args[3] is %T", args[3])
				}
				if req.DisplayName != testDisplayName {
					t.Errorf("DisplayName: got %q, want %q", req.DisplayName, testDisplayName)
				}
				if req.Labels == nil || (*req.Labels)["team"] != "search" {
					t.Errorf("Labels: got %v, want team=search", req.Labels)
				}
			},
		},
		{
			name:                "delete_agent",
			toolset:             "agent",
			permissions:         []rbac.Permission{rbac.AgentDelete},
			action:              audit.ActionAgentDelete,
			descriptionKeywords: []string{"delete", "agent"},
			descriptionMinLen:   20,
			requiredParams:      []string{"project_name", "agent_name"},
			testArgs:            map[string]any{"project_name": testProjectName, "agent_name": testAgentName},
			expectedMethod:      "DeleteAgent",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProjectName || args[2] != testAgentName {
					t.Errorf("got %v, want [%q %q %q]", args, testOrgName, testProjectName, testAgentName)
				}
			},
		},
	}
}
