//go:build integration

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

package tests

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// Every key manager, OAuth2 key, settings and organization API key route refuses a caller without its
// permission, and lets through a caller with only that permission. AnyOf routes take any one of
// theirs. Requests carry no body and name absent resources, so an allowed call stops at 400 or 404
// without changing anything. This is the API-level counterpart of the e2e scope matrix, and covers
// every route the feature adds.
func TestKeyManagerRoutesRequireTheirPermission(t *testing.T) {
	ouID, handle := kmFreshOrg()
	const absent = "authz-absent"
	routes := []struct {
		method, path string
		anyOf        []rbac.Permission
	}{
		{http.MethodGet, "/key-managers", []rbac.Permission{rbac.KeyManagerRead}},
		{http.MethodPost, "/key-managers", []rbac.Permission{rbac.KeyManagerCreate}},
		{http.MethodGet, "/key-managers/" + absent, []rbac.Permission{rbac.KeyManagerRead}},
		{http.MethodPut, "/key-managers/" + absent, []rbac.Permission{rbac.KeyManagerUpdate}},
		{http.MethodDelete, "/key-managers/" + absent, []rbac.Permission{rbac.KeyManagerDelete}},
		{http.MethodPost, "/key-managers/discover", []rbac.Permission{rbac.KeyManagerCreate, rbac.KeyManagerUpdate}},
		{http.MethodGet, "/settings", []rbac.Permission{rbac.OrgView}},
		{http.MethodGet, "/oauth2-keys", []rbac.Permission{rbac.OAuth2KeyRead}},
		{http.MethodPost, "/oauth2-keys", []rbac.Permission{rbac.OAuth2KeyCreate}},
		{http.MethodGet, "/oauth2-keys/" + absent, []rbac.Permission{rbac.OAuth2KeyRead}},
		{http.MethodPut, "/oauth2-keys/" + absent, []rbac.Permission{rbac.OAuth2KeyUpdate}},
		{http.MethodDelete, "/oauth2-keys/" + absent, []rbac.Permission{rbac.OAuth2KeyDelete}},
		{http.MethodPost, "/oauth2-keys/" + absent + "/token", []rbac.Permission{rbac.OAuth2KeyTokenManage}},
		{http.MethodGet, "/llm-provider-api-keys", []rbac.Permission{rbac.LLMProviderAPIKeyManage}},
	}
	for _, route := range routes {
		path := kmOrgPath(handle, "%s", route.path)
		name := fmt.Sprintf("%s %s", route.method, route.path)

		// Every admin permission but the route's own.
		without := slices.DeleteFunc(slices.Clone(kmAdminScopes()), func(p rbac.Permission) bool {
			return slices.Contains(route.anyOf, p)
		})
		status, body := kmCall(t, kmApp(t, kmSignedIn(ouID, handle, without)), route.method, path, nil)
		assert.Equal(t, http.StatusForbidden, status, "%s without %v: %s", name, route.anyOf, body)

		for _, p := range route.anyOf {
			status, body := kmCall(t, kmApp(t, kmSignedIn(ouID, handle, []rbac.Permission{p})), route.method, path, nil)
			assert.NotContains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, status,
				"%s with only %s: %s", name, p, strings.TrimSpace(string(body)))
		}
	}
}

// Deleting an OAuth2 key but keeping its client needs the delete permission and key manager
// administration as well: the client stays live with nothing here able to revoke it.
func TestKeepingAnOAuth2KeysClientNeedsKeyManagerAdministration(t *testing.T) {
	ouID, handle := kmFreshOrg()
	path := kmOrgPath(handle, "/oauth2-keys/authz-absent?keepClient=true")
	allBut := slices.DeleteFunc(slices.Clone(kmAdminScopes()), func(p rbac.Permission) bool { return p == rbac.KeyManagerUpdate })
	for name, perms := range map[string][]rbac.Permission{
		"the delete permission alone":        {rbac.OAuth2KeyDelete},
		"every admin permission but its own": allBut,
		"key manager administration alone":   {rbac.KeyManagerUpdate},
		"the Developer role":                 rbac.PredefinedRolePermissions[rbac.RoleDeveloper],
		"the AI Lead role":                   rbac.PredefinedRolePermissions[rbac.RoleAILead],
	} {
		status, body := kmCall(t, kmApp(t, kmSignedIn(ouID, handle, perms)), http.MethodDelete, path, nil)
		assert.Equal(t, http.StatusForbidden, status, "%s: %s", name, body)
	}
	for name, perms := range map[string][]rbac.Permission{
		"both permissions":           {rbac.OAuth2KeyDelete, rbac.KeyManagerUpdate},
		"the Platform Engineer role": rbac.PredefinedRolePermissions[rbac.RolePlatformEngineer],
		"the Admin role":             kmAdminScopes(),
	} {
		status, body := kmCall(t, kmApp(t, kmSignedIn(ouID, handle, perms)), http.MethodDelete, path, nil)
		assert.Equal(t, http.StatusNotFound, status, "%s: %s", name, body)
	}
}
