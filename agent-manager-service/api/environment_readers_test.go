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

package api

import (
	"slices"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// The environment routes take environment:read alone. The AI Gateway's pages
// list environments, so every predefined role that can open them (it holds a
// gateway, LLM provider or LLM proxy read permission) must hold
// environment:read too.
func TestGatewayReadersReadEnvironments(t *testing.T) {
	reg := manifestRegistry(t)
	prev := rbac.Current()
	rbac.SetCurrent(reg)
	t.Cleanup(func() { rbac.SetCurrent(prev) })
	readers := []rbac.Permission{gwperm.LLMProviderGatewayRead, gwperm.LLMProxyRead, gwperm.Read}
	for role := range rbac.PredefinedRolePermissions {
		held := rbac.RoleGrants(role)
		if !slices.ContainsFunc(readers, func(p rbac.Permission) bool { return slices.Contains(held, p) }) {
			continue
		}
		if !slices.Contains(held, rbac.EnvironmentRead) {
			t.Errorf("%s can open the gateway's pages but cannot list environments: give it %s", role, rbac.EnvironmentRead)
		}
	}
}
