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
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// Returns the test specs for tools registered by registerEnvironmentTools.
// New tools added to environments.go must have a spec here — registration_test.go fails the build otherwise.
func environmentToolSpecs() []toolTestSpec {
	return []toolTestSpec{
		{
			name:                "list_environments",
			toolset:             "environment",
			permissions:         []rbac.Permission{rbac.EnvironmentRead},
			action:              audit.ActionEnvironmentRead,
			descriptionKeywords: []string{"list", "environment"},
			descriptionMinLen:   20,
			requiredParams:      nil,
			optionalParams:      []string{"limit", "offset"},
			testArgs:            map[string]any{},
			expectedMethod:      "ListEnvironments",
			validateCall: func(t *testing.T, args []interface{}) {
				if got, want := args[0], testOrgName; got != want {
					t.Errorf("ouID: got %v, want %q", got, want)
				}
			},
		},
	}
}
