// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

// Regression tests for AM-CWE862 (the permission-mutation endpoints skipped
// the predefined-role guard that UpdateRole/DeleteRole enforce): a caller
// holding only the RoleUpdate scope could silently rewrite a predefined,
// high-privilege role's permission set, because AddRolePermissions/
// RemoveRolePermissions checked role ownership but never checked whether the
// role was predefined.
//
// A predefined role's permission set is a fixed system definition — nobody,
// admin included, edits it through the API; a different bundle means a new
// custom role. So AddRolePermissions/RemoveRolePermissions now reject a
// predefined role unconditionally, exactly like UpdateRole/DeleteRole already
// did, with no bypass.
//
// Assigning a *user* to a role (including a predefined one) is a separate,
// intentional capability of RoleUpdate — deciding who holds a role is role
// membership data, not the role's definition — so AddRoleAssignees/
// RemoveRoleAssignees are deliberately unrestricted for predefined roles and
// are pinned here to stay that way. Only the hidden roles
// (thundersvc.IsHiddenRole) are refused.
package controllers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/orgctx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// roleRequest builds a request carrying the org context, roleID path value,
// and a no-op audit recorder every identityController role-mutation handler
// needs (the write handlers refuse to proceed if no recorder is installed).
func roleRequest(method, url, body string) *http.Request {
	req := httptest.NewRequest(method, url, strings.NewReader(body))
	req.SetPathValue("roleID", "role-under-test")
	ctx := middleware.WithResolvedOrg(req.Context(), orgctx.ResolvedOrg{OUID: "ou-1", OuHandle: "acme"})
	ctx = audit.WithRecorder(ctx, audit.NewNoopRecorder())
	return req.WithContext(ctx)
}

// testGroupID is the group every groupRequest targets; groupClient's mocks refuse any other.
const testGroupID = "group-under-test"

// groupRequest builds a group members/add request for testGroupID, with the same org context and audit
// recorder as roleRequest.
func groupRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/orgs/acme/identities/groups/"+testGroupID+"/members/add",
		strings.NewReader(body))
	req.SetPathValue(utils.PathParamGroupID, testGroupID)
	ctx := middleware.WithResolvedOrg(req.Context(), orgctx.ResolvedOrg{OUID: "ou-1", OuHandle: "acme"})
	ctx = audit.WithRecorder(ctx, audit.NewNoopRecorder())
	return req.WithContext(ctx)
}

func withScopes(req *http.Request, scopes string) *http.Request {
	return req.WithContext(jwtassertion.ContextWithScopes(req.Context(), scopes))
}

func identityClientReturning(role *thundersvc.ThunderRole) *clientmocks.IdentityClientMock {
	return &clientmocks.IdentityClientMock{
		GetRoleFunc: func(_ context.Context, _ string) (*thundersvc.ThunderRole, error) {
			return role, nil
		},
	}
}

func predefinedRole() *thundersvc.ThunderRole {
	return &thundersvc.ThunderRole{ID: "role-under-test", OuID: "ou-1", Name: "Agent Manager Admin"}
}

func customRole() *thundersvc.ThunderRole {
	return &thundersvc.ThunderRole{ID: "role-under-test", OuID: "ou-1", Name: "custom-delegated-role"}
}

func TestAddRolePermissions_PredefinedRoleRejected(t *testing.T) {
	client := identityClientReturning(predefinedRole())
	// AddRolePermissionsFunc is left nil: reaching Thunder would panic, proving
	// the guard returned before any mutation was attempted.
	ctrl := NewIdentityController(client)

	req := roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/permissions/add",
		`{"resourceServerId":"amp-resource-server","permissions":["amp:org:view"]}`)
	w := httptest.NewRecorder()

	ctrl.AddRolePermissions(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestAddRolePermissions_CustomRoleAllowed(t *testing.T) {
	called := false
	client := identityClientReturning(customRole())
	client.AddRolePermissionsFunc = func(_ context.Context, roleID string, req thundersvc.RolePermissionRequest) error {
		called = true
		assert.Equal(t, "role-under-test", roleID)
		return nil
	}
	ctrl := NewIdentityController(client)

	req := withScopes(roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/permissions/add",
		`{"resourceServerId":"amp-resource-server","permissions":["amp:org:view"]}`), "amp:role:update amp:org:view")
	w := httptest.NewRecorder()

	ctrl.AddRolePermissions(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, called, "a genuinely custom role must still be reachable")
}

func TestAddRolePermissions_UnheldScopeRejected(t *testing.T) {
	// AddRolePermissionsFunc is nil: reaching Thunder would panic.
	ctrl := NewIdentityController(identityClientReturning(customRole()))

	req := withScopes(roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/permissions/add",
		`{"resourceServerId":"amp-resource-server","permissions":["amp:org:view","amp:role:delete"]}`), "amp:role:update amp:org:view")
	w := httptest.NewRecorder()

	ctrl.AddRolePermissions(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "amp:role:delete")
}

func TestRemoveRolePermissions_PredefinedRoleRejected(t *testing.T) {
	client := identityClientReturning(predefinedRole())
	ctrl := NewIdentityController(client)

	req := roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/permissions/remove",
		`{"resourceServerId":"amp-resource-server","permissions":["amp:org:view"]}`)
	w := httptest.NewRecorder()

	ctrl.RemoveRolePermissions(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRemoveRolePermissions_CustomRoleAllowed(t *testing.T) {
	called := false
	client := identityClientReturning(customRole())
	client.RemoveRolePermissionsFunc = func(_ context.Context, roleID string, req thundersvc.RolePermissionRequest) error {
		called = true
		return nil
	}
	ctrl := NewIdentityController(client)

	req := roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/permissions/remove",
		`{"resourceServerId":"amp-resource-server","permissions":["amp:org:view"]}`)
	w := httptest.NewRecorder()

	ctrl.RemoveRolePermissions(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, called)
}

// TestAddRoleAssignees_PredefinedRoleAllowed pins the deliberate distinction
// from the permission-mutation endpoints above: adding a user as an assignee
// of a predefined role is role-membership data, which RoleUpdate is meant to
// cover, so it must NOT be blocked the way editing the role's permissions is.
func TestAddRoleAssignees_PredefinedRoleAllowed(t *testing.T) {
	called := false
	client := identityClientReturning(predefinedRole())
	client.AddRoleAssigneesFunc = func(_ context.Context, roleID string, req thundersvc.RoleAssignmentsRequest) error {
		called = true
		return nil
	}
	ctrl := NewIdentityController(client)

	req := roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/assignees/add",
		`{"userIds":["some-user"]}`)
	w := httptest.NewRecorder()

	ctrl.AddRoleAssignees(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, called, "assigning a user to a predefined role is role-membership data, not a definition change")
}

func TestAddRoleAssignees_CustomRoleAllowed(t *testing.T) {
	called := false
	client := identityClientReturning(customRole())
	client.AddRoleAssigneesFunc = func(_ context.Context, roleID string, req thundersvc.RoleAssignmentsRequest) error {
		called = true
		return nil
	}
	ctrl := NewIdentityController(client)

	req := roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/assignees/add",
		`{"userIds":["some-user"]}`)
	w := httptest.NewRecorder()

	ctrl.AddRoleAssignees(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, called, "assigning to a genuinely custom role must still work")
}

func TestRemoveRoleAssignees_PredefinedRoleAllowed(t *testing.T) {
	called := false
	client := identityClientReturning(predefinedRole())
	client.RemoveRoleAssigneesFunc = func(_ context.Context, roleID string, req thundersvc.RoleAssignmentsRequest) error {
		called = true
		return nil
	}
	ctrl := NewIdentityController(client)

	req := roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/assignees/remove",
		`{"userIds":["some-user"]}`)
	w := httptest.NewRecorder()

	ctrl.RemoveRoleAssignees(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, called, "removing a user from a predefined role is role-membership data, not a definition change")
}

func TestRemoveRoleAssignees_CustomRoleAllowed(t *testing.T) {
	called := false
	client := identityClientReturning(customRole())
	client.RemoveRoleAssigneesFunc = func(_ context.Context, roleID string, req thundersvc.RoleAssignmentsRequest) error {
		called = true
		return nil
	}
	ctrl := NewIdentityController(client)

	req := roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/assignees/remove",
		`{"userIds":["some-user"]}`)
	w := httptest.NewRecorder()

	ctrl.RemoveRoleAssignees(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, called)
}

func roleWithPermissions(scopes ...string) *thundersvc.ThunderRole {
	role := customRole()
	role.Permissions = []thundersvc.RolePermissionRequest{{ResourceServerID: "amp-resource-server", Permissions: scopes}}
	return role
}

func TestAddRoleAssignees_RoleWithUnheldScopeRejected(t *testing.T) {
	// AddRoleAssigneesFunc is nil: reaching Thunder would panic.
	ctrl := NewIdentityController(identityClientReturning(roleWithPermissions("amp:org:view", "amp:org:modify-settings")))

	req := withScopes(roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/assignees/add",
		`{"userIds":["some-user"]}`), "amp:role:update amp:org:view")
	w := httptest.NewRecorder()

	ctrl.AddRoleAssignees(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "amp:org:modify-settings")
}

func TestAddRoleAssignees_RoleWithHeldScopesAllowed(t *testing.T) {
	called := false
	client := identityClientReturning(roleWithPermissions("amp:org:view"))
	client.AddRoleAssigneesFunc = func(_ context.Context, _ string, _ thundersvc.RoleAssignmentsRequest) error {
		called = true
		return nil
	}
	ctrl := NewIdentityController(client)

	req := withScopes(roleRequest(http.MethodPost, "/orgs/acme/identities/roles/role-under-test/assignees/add",
		`{"userIds":["some-user"]}`), "amp:role:update amp:org:view")
	w := httptest.NewRecorder()

	ctrl.AddRoleAssignees(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, called)
}

// groupClient serves testGroupID holding roles, and fails t if a call names another group. The group's role
// list carries only each role's ID, and GetRole serves the full role, so a check that reads permissions from the
// list alone would see none.
func groupClient(t *testing.T, roles ...thundersvc.ThunderRole) *clientmocks.IdentityClientMock {
	t.Helper()
	byID := make(map[string]thundersvc.ThunderRole, len(roles))
	summaries := make([]thundersvc.ThunderRole, 0, len(roles))
	for i, role := range roles {
		role.ID = fmt.Sprintf("group-role-%d", i)
		byID[role.ID] = role
		summaries = append(summaries, thundersvc.ThunderRole{ID: role.ID, OuID: role.OuID, Name: role.Name})
	}
	return &clientmocks.IdentityClientMock{
		GetGroupFunc: func(_ context.Context, groupID string) (*thundersvc.ThunderGroup, error) {
			assert.Equal(t, testGroupID, groupID, "GetGroup")
			return &thundersvc.ThunderGroup{ID: testGroupID, OuID: "ou-1", Name: "custom-group"}, nil
		},
		GetGroupRolesFunc: func(_ context.Context, groupID string) ([]thundersvc.ThunderRole, error) {
			assert.Equal(t, testGroupID, groupID, "GetGroupRoles")
			return summaries, nil
		},
		GetRoleFunc: func(_ context.Context, roleID string) (*thundersvc.ThunderRole, error) {
			role, ok := byID[roleID]
			if !ok {
				return nil, errors.New("role not found")
			}
			return &role, nil
		},
	}
}

func TestAddGroupMembers_GroupWithUnheldScopeRejected(t *testing.T) {
	// AddGroupMembersFunc is nil: reaching Thunder would panic.
	ctrl := NewIdentityController(groupClient(t, *roleWithPermissions("amp:org:view"), *roleWithPermissions("amp:role:delete")))

	req := withScopes(groupRequest(`{"userIds":["some-user"]}`), "amp:group:update amp:org:view")
	w := httptest.NewRecorder()

	ctrl.AddGroupMembers(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "amp:role:delete")
}

func TestAddGroupMembers_GroupWithHeldScopesAllowed(t *testing.T) {
	called := false
	client := groupClient(t, *roleWithPermissions("amp:org:view"))
	client.AddGroupMembersFunc = func(_ context.Context, groupID string, _ []string) error {
		assert.Equal(t, testGroupID, groupID, "AddGroupMembers")
		called = true
		return nil
	}
	ctrl := NewIdentityController(client)

	req := withScopes(groupRequest(`{"userIds":["some-user"]}`), "amp:group:update amp:org:view")
	w := httptest.NewRecorder()

	ctrl.AddGroupMembers(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, called)
}

func TestAddGroupMembers_RoleLookupFailureRefuses(t *testing.T) {
	client := groupClient(t)
	client.GetGroupRolesFunc = func(_ context.Context, groupID string) ([]thundersvc.ThunderRole, error) {
		assert.Equal(t, testGroupID, groupID, "GetGroupRoles")
		return nil, errors.New("thunder unavailable")
	}
	// AddGroupMembersFunc is nil: reaching Thunder would panic.
	ctrl := NewIdentityController(client)

	req := withScopes(groupRequest(`{"userIds":["some-user"]}`), "amp:group:update")
	w := httptest.NewRecorder()

	ctrl.AddGroupMembers(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestAddGroupMembers_RoleReadFailureRefuses(t *testing.T) {
	client := groupClient(t, *roleWithPermissions("amp:org:view"))
	client.GetRoleFunc = func(_ context.Context, _ string) (*thundersvc.ThunderRole, error) {
		return nil, errors.New("thunder unavailable")
	}
	// AddGroupMembersFunc is nil: reaching Thunder would panic.
	ctrl := NewIdentityController(client)

	req := withScopes(groupRequest(`{"userIds":["some-user"]}`), "amp:group:update amp:org:view")
	w := httptest.NewRecorder()

	ctrl.AddGroupMembers(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// TestShadowScanRole_ReadOnlyInOrgRoles: the shadow scan role is read-only
// through the org role API, as the native Administrator role is: a read by ID
// marks it read-only, and edits, deletion, permission changes and taking its
// name are refused. Every mutating func is nil, so a write reaching Thunder panics.
func TestShadowScanRole_ReadOnlyInOrgRoles(t *testing.T) {
	scanRole := func() *thundersvc.ThunderRole {
		return &thundersvc.ThunderRole{ID: "role-under-test", OuID: "ou-1", Name: thundersvc.ShadowScanRoleName}
	}
	const url = "/orgs/acme/identities/roles/role-under-test"

	t.Run("get marks it read-only", func(t *testing.T) {
		w := httptest.NewRecorder()
		NewIdentityController(identityClientReturning(scanRole())).GetRole(w, roleRequest(http.MethodGet, url, ""))
		require.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `"isReadOnly":true`)
	})

	refused := map[string]func(IdentityController, http.ResponseWriter, *http.Request){
		"update":             IdentityController.UpdateRole,
		"delete":             IdentityController.DeleteRole,
		"add permissions":    IdentityController.AddRolePermissions,
		"remove permissions": IdentityController.RemoveRolePermissions,
	}
	for name, handler := range refused {
		t.Run(name+" is refused", func(t *testing.T) {
			w := httptest.NewRecorder()
			req := withScopes(roleRequest(http.MethodPost, url,
				`{"name":"renamed","resourceServerId":"amp-resource-server","permissions":["amp:org:view"]}`),
				"amp:role:update amp:org:view")
			handler(NewIdentityController(identityClientReturning(scanRole())), w, req)
			assert.Equal(t, http.StatusBadRequest, w.Code)
		})
	}

	t.Run("create under its name is refused", func(t *testing.T) {
		w := httptest.NewRecorder()
		NewIdentityController(&clientmocks.IdentityClientMock{}).CreateRole(w,
			roleRequest(http.MethodPost, "/orgs/acme/identities/roles", `{"name":"`+thundersvc.ShadowScanRoleName+`"}`))
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
	t.Run("rename into its name is refused", func(t *testing.T) {
		w := httptest.NewRecorder()
		NewIdentityController(identityClientReturning(customRole())).UpdateRole(w,
			roleRequest(http.MethodPut, url, `{"name":"`+thundersvc.ShadowScanRoleName+`"}`))
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
}

// TestRoleAssignees_HiddenRolesRefused: assignees of a hidden role cannot be
// added or removed, so the shadow scan role cannot be taken from its app or
// handed to users, and the same holds for the older hidden roles. A visible
// predefined role stays assignable.
func TestRoleAssignees_HiddenRolesRefused(t *testing.T) {
	handlers := map[string]func(IdentityController, http.ResponseWriter, *http.Request){
		"add":    IdentityController.AddRoleAssignees,
		"remove": IdentityController.RemoveRoleAssignees,
	}
	roles := map[string]int{
		thundersvc.ShadowScanRoleName:          http.StatusBadRequest,
		thundersvc.NativeAdministratorRoleName: http.StatusBadRequest,
		"Agent Manager Admin":                  http.StatusOK,
	}
	for op, handler := range handlers {
		for roleName, want := range roles {
			t.Run(op+" "+roleName, func(t *testing.T) {
				called := false
				client := identityClientReturning(&thundersvc.ThunderRole{ID: "role-under-test", OuID: "ou-1", Name: roleName})
				client.AddRoleAssigneesFunc = func(_ context.Context, _ string, _ thundersvc.RoleAssignmentsRequest) error {
					called = true
					return nil
				}
				client.RemoveRoleAssigneesFunc = client.AddRoleAssigneesFunc
				w := httptest.NewRecorder()
				handler(NewIdentityController(client), w, roleRequest(http.MethodPost,
					"/orgs/acme/identities/roles/role-under-test/assignees/"+op, `{"userIds":["some-user"]}`))

				assert.Equal(t, want, w.Code)
				assert.Equal(t, want == http.StatusOK, called, "Thunder assignee call")
			})
		}
	}
}
