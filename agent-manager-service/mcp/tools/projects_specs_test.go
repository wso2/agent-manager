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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// returns the test specs for tools registered by registerProjectTools.
// New tools added to projects.go must have a spechere — registration_test.go fails the build otherwise.
func projectToolSpecs() []toolTestSpec {
	return []toolTestSpec{
		{
			name:                "list_projects",
			toolset:             "project",
			permissions:         []rbac.Permission{rbac.ProjectRead},
			action:              audit.ActionProjectRead,
			descriptionKeywords: []string{"list", "project"},
			descriptionMinLen:   20,
			requiredParams:      nil,
			optionalParams:      []string{"limit", "offset"},
			testArgs:            map[string]any{},
			expectedMethod:      "ListProjects",
			validateCall: func(t *testing.T, args []interface{}) {
				if got, want := args[0], testOrgName; got != want {
					t.Errorf("ouID: got %v, want %q", got, want)
				}
			},
		},
		{
			name:                "create_project",
			toolset:             "project",
			permissions:         []rbac.Permission{rbac.ProjectCreate},
			action:              audit.ActionProjectCreate,
			descriptionKeywords: []string{"create", "project"},
			descriptionMinLen:   20,
			requiredParams:      []string{"project_name", "display_name"},
			optionalParams:      []string{"description"},
			testArgs: map[string]any{
				"project_name": testProjectName,
				"display_name": testDisplayName,
			},
			expectedMethod: "CreateProject",
			validateCall: func(t *testing.T, args []interface{}) {
				if got, want := args[0], testOrgName; got != want {
					t.Errorf("ouID: got %v, want %q", got, want)
				}
				req, ok := args[1].(apiv2.CreateProjectRequest)
				if !ok {
					t.Fatalf("args[1] is not apiv2.CreateProjectRequest: %T", args[1])
				}
				if got, want := req.DisplayName, testDisplayName; got != want {
					t.Errorf("CreateProjectRequest.DisplayName: got %q, want %q", got, want)
				}
				if got, want := req.Name, testProjectName; got != want {
					t.Errorf("CreateProjectRequest.Name: got %q, want %q", got, want)
				}
			},
		},
		{
			name:                "get_project",
			toolset:             "project",
			permissions:         []rbac.Permission{rbac.ProjectRead},
			action:              audit.ActionProjectRead,
			descriptionKeywords: []string{"project"},
			descriptionMinLen:   20,
			requiredParams:      []string{"project_name"},
			testArgs:            map[string]any{"project_name": testProjectName},
			expectedMethod:      "GetProject",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProjectName {
					t.Errorf("got %v, want [%q %q]", args, testOrgName, testProjectName)
				}
			},
		},
		{
			name:                "update_project",
			toolset:             "project",
			permissions:         []rbac.Permission{rbac.ProjectUpdate},
			action:              audit.Action("project:update"),
			descriptionKeywords: []string{"project", "display name", "description"},
			descriptionMinLen:   20,
			requiredParams:      []string{"project_name"},
			optionalParams:      []string{"display_name", "description"},
			testArgs:            map[string]any{"project_name": testProjectName, "description": "  new description  "},
			expectedMethod:      "UpdateProject",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProjectName {
					t.Errorf("got %v, want [%q %q ...]", args, testOrgName, testProjectName)
				}
				req, ok := args[2].(apiv2.UpdateProjectRequest)
				if !ok {
					t.Fatalf("args[2] is %T", args[2])
				}
				// The display name was left out, so the stored one is kept.
				if req.DisplayName != "Stored Project" {
					t.Errorf("DisplayName: got %q, want the stored one", req.DisplayName)
				}
				if req.Description == nil || *req.Description != "new description" {
					t.Errorf("Description: got %v, want %q", req.Description, "new description")
				}
			},
		},
		{
			name:                "delete_project",
			toolset:             "project",
			permissions:         []rbac.Permission{rbac.ProjectDelete},
			action:              audit.ActionProjectDelete,
			descriptionKeywords: []string{"delete", "project"},
			descriptionMinLen:   20,
			requiredParams:      []string{"project_name"},
			testArgs:            map[string]any{"project_name": testProjectName},
			expectedMethod:      "DeleteProject",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProjectName {
					t.Errorf("got %v, want [%q %q]", args, testOrgName, testProjectName)
				}
			},
		},
	}
}
