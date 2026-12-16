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

package shadowaidiscovery

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The four permissions, as their scopes amp:shadow_ai_discovery:finding:<action> name them.
func TestPermissionNames(t *testing.T) {
	mf := Module().Manifest()
	assert.Equal(t, "shadow-ai-discovery", mf.Name)
	var names []string
	for _, p := range mf.Permissions {
		names = append(names, mf.PermissionName(p.Name))
	}
	assert.ElementsMatch(t, []string{
		"shadow_ai_discovery:finding:read",
		"shadow_ai_discovery:finding:create",
		"shadow_ai_discovery:finding:update",
		"shadow_ai_discovery:finding:delete",
	}, names)
}

// Only admins get the permissions: a connection holds an AI platform's credential.
func TestOnlyAdminsAreGranted(t *testing.T) {
	grants := Module().Manifest().RoleGrants
	assert.Len(t, grants, 1)
	assert.ElementsMatch(t, []string{PermFindingRead, PermFindingCreate, PermFindingUpdate, PermFindingDelete},
		grants["Agent Manager Admin"])
}

// The module ships its migrations, rendered from schema/.
func TestModuleFiles(t *testing.T) {
	assert.NotNil(t, Module().Migrations())
}
