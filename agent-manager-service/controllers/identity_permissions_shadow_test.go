// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
)

// The role editor's permission catalog offers the Shadow Agent Discovery and
// Agent Registry permissions only while SHADOW_AGENTS_ENABLED is on.
func TestListAMPPermissions_ShadowAgentPermissionsFollowTheSwitch(t *testing.T) {
	catalog := []thundersvc.ThunderPermission{
		{Name: "amp:project:read", ResourceName: "Project", ActionName: "Read"},
		{Name: "amp:shadow-agent:read", ResourceName: "Shadow Agent Discovery", ActionName: "Read"},
		{Name: "amp:shadow-agent:manage", ResourceName: "Shadow Agent Discovery", ActionName: "Manage"},
		{Name: "amp:shadow-agent:publish", ResourceName: "Shadow Agent Discovery", ActionName: "Publish"},
		{Name: "amp:agent-registry:read", ResourceName: "Agent Registry", ActionName: "Read"},
		// An action without a permission string is named "<resource>:<action>".
		{Name: "shadow-agent:read", ResourceName: "Shadow Agent Discovery", ActionName: "Read"},
		{Name: "amp:events:read", ResourceName: "Events", ActionName: "Read"},
	}
	names := func(on bool) []string {
		setShadowAgentsEnabled(t, on)
		client := &clientmocks.IdentityClientMock{
			ListAMPPermissionsFunc: func(context.Context) ([]thundersvc.ThunderPermission, string, error) {
				return append([]thundersvc.ThunderPermission{}, catalog...), "rs-amp", nil
			},
		}
		w := httptest.NewRecorder()
		NewIdentityController(client).ListAMPPermissions(w,
			httptest.NewRequest(http.MethodGet, "/orgs/acme/identities/permissions", nil))
		require.Equal(t, http.StatusOK, w.Code)
		var body struct {
			Permissions      []thundersvc.ThunderPermission `json:"permissions"`
			ResourceServerID string                         `json:"resourceServerId"`
		}
		require.NoError(t, json.NewDecoder(w.Body).Decode(&body))
		assert.Equal(t, "rs-amp", body.ResourceServerID)
		var out []string
		for _, p := range body.Permissions {
			out = append(out, p.Name)
		}
		return out
	}

	assert.Equal(t, []string{"amp:project:read", "amp:events:read"}, names(false))
	all := make([]string, 0, len(catalog))
	for _, p := range catalog {
		all = append(all, p.Name)
	}
	assert.Equal(t, all, names(true))
}
