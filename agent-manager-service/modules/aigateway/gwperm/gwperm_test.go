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

package gwperm

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// TestEnvironmentTierScopes pins the two scopes the environment-tier axis is
// built on, as ThunderID issues them.
func TestEnvironmentTierScopes(t *testing.T) {
	if got, want := Scope(DeployNonProduction), "amp:ai_gateway:deploy:non_production"; got != want {
		t.Errorf("Scope(DeployNonProduction) = %q, want %q", got, want)
	}
	if got, want := Scope(DeployProduction), "amp:ai_gateway:deploy:production"; got != want {
		t.Errorf("Scope(DeployProduction) = %q, want %q", got, want)
	}
}

// TestActions checks the module's 44 permissions: <resource>:<action> in snake_case, unique,
// and every role grant names one of them.
func TestActions(t *testing.T) {
	if len(Actions) != 44 {
		t.Errorf("%d permissions, want 44", len(Actions))
	}
	name := regexp.MustCompile(`^[a-z][a-z0-9_]*:[a-z][a-z0-9_]*$`)
	var names []string
	for _, a := range Actions {
		if !name.MatchString(a.Name) {
			t.Errorf("permission %q is not <resource>:<action>", a.Name)
		}
		if slices.Contains(names, a.Name) {
			t.Errorf("permission %q is declared twice", a.Name)
		}
		if a.DisplayName == "" || a.Description == "" {
			t.Errorf("permission %q needs a display name and a description", a.Name)
		}
		names = append(names, a.Name)
	}
	for role, granted := range RoleGrants {
		if _, ok := rbac.PredefinedRolePermissions[role]; !ok {
			t.Errorf("%q is not a predefined role", role)
		}
		for _, g := range granted {
			if !slices.Contains(names, g) {
				t.Errorf("%s is granted %q, which is not declared", role, g)
			}
		}
	}
}

// TestEveryTierGrantSitsAboveTheFloor: the production grant sits on top of
// the floor rather than replacing it, so a role holding it without the floor
// could act on nothing at all.
func TestEveryTierGrantSitsAboveTheFloor(t *testing.T) {
	for role, granted := range RoleGrants {
		if slices.Contains(granted, "deploy:production") && !slices.Contains(granted, "deploy:non_production") {
			t.Errorf("role %q holds deploy:production without deploy:non_production", role)
		}
	}
}

// TestEveryRoleReadsTheGatewayPartsOfProviders keeps the read every predefined
// role held of providers in the gateway, now that providers are the core's.
func TestEveryRoleReadsTheGatewayPartsOfProviders(t *testing.T) {
	for _, role := range []string{RoleAdmin, RoleDeveloper, RoleAILead, RolePlatformEngineer} {
		if !slices.Contains(RoleGrants[role], "llm_provider_gateway:read") {
			t.Errorf("%s does not hold llm_provider_gateway:read", role)
		}
	}
}

// TestCostPermissions pins the cost permissions to the naming rules: a singular resource,
// create, read, update and delete as the actions, and no "write".
func TestCostPermissions(t *testing.T) {
	for perm, scope := range map[string]string{
		CostRead:     "amp:ai_gateway:cost:read",
		BudgetCreate: "amp:ai_gateway:budget:create",
		BudgetUpdate: "amp:ai_gateway:budget:update",
		BudgetDelete: "amp:ai_gateway:budget:delete",
	} {
		if got := Scope(perm); got != scope {
			t.Errorf("Scope(%q) = %q, want %q", perm, got, scope)
		}
	}
	for _, a := range Actions {
		if strings.HasSuffix(a.Name, ":write") || strings.HasPrefix(a.Name, "costs:") {
			t.Errorf("permission %q breaks the naming rules: singular resource, no write action", a.Name)
		}
	}
}

// TestCostRoleGrants: the Admin, AI Lead and Platform Engineer hold all four cost permissions;
// a Developer only reads.
func TestCostRoleGrants(t *testing.T) {
	for _, role := range []string{RoleAdmin, RoleAILead, RolePlatformEngineer} {
		for _, p := range []string{"cost:read", "budget:create", "budget:update", "budget:delete"} {
			if !slices.Contains(RoleGrants[role], p) {
				t.Errorf("%s is not granted %q", role, p)
			}
		}
	}
	if !slices.Contains(RoleGrants[RoleDeveloper], "cost:read") {
		t.Error("Developer is not granted cost:read")
	}
	for _, p := range []string{"budget:create", "budget:update", "budget:delete"} {
		if slices.Contains(RoleGrants[RoleDeveloper], p) {
			t.Errorf("Developer must not be granted %q", p)
		}
	}
}
