//go:build integration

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

package tests

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// catalogPath is a catalog API path; the organization comes from the caller's token.
func catalogPath(suffix string) string {
	return "/api/v1/catalog-items" + suffix
}

func catalogItemNames(list apiv1.CatalogItemListResponse) []string {
	names := []string{}
	for _, it := range list.List {
		names = append(names, it.Name)
	}
	return names
}

// The catalog over the real database: every project's agents, newest first,
// with paging, the project and label filters, the agent entry, the
// catalog_item:read permission and the organization boundary.
func TestCoreCatalogAPI(t *testing.T) {
	w := newCoreWorld(t)
	mustCall(t, w.admin, http.StatusAccepted, http.MethodPost, projectsPath(""), projectDocument("apps", "Apps", nil))
	mustCall(t, w.admin, http.StatusAccepted, http.MethodPost, projectsPath(""), projectDocument("tools", "Tools", nil))
	agents := agentsPath("")
	// Created one after another, so the newest-first order is support, linter, billing.
	for _, a := range []struct{ project, name string }{{"apps", "billing"}, {"tools", "linter"}, {"apps", "support"}} {
		mustCall(t, w.admin, http.StatusAccepted, http.MethodPost, agents,
			agentDocument(a.project, externalA2A(a.name, "Agent "+a.name, map[string]string{"team": a.project})))
		time.Sleep(10 * time.Millisecond)
	}

	t.Run("lists every project's agents newest first", func(t *testing.T) {
		list := decodeAs[apiv1.CatalogItemListResponse](t, mustCall(t, w.admin, http.StatusOK, http.MethodGet, catalogPath(""), nil))
		assert.Equal(t, []string{"support", "linter", "billing"}, catalogItemNames(list))
		assert.Equal(t, int32(3), list.Count)
		assert.Equal(t, int32(3), list.Pagination.GetTotal())

		first := list.List[0]
		assert.Equal(t, "agent", first.Kind)
		assert.Equal(t, "Agent support", first.DisplayName)
		assert.Equal(t, "about support", first.GetDescription())
		assert.Equal(t, apiv1.CatalogProjectRef{Name: "apps", DisplayName: "Apps"}, first.Project)
		assert.Equal(t, map[string]string{"team": "apps"}, first.GetLabels())
		require.NotNil(t, first.CreatedBy)
		assert.Equal(t, "core-tester", first.CreatedBy.Id, "the subject that created the agent")
		assert.False(t, first.CreatedAt.IsZero())
		assert.False(t, first.UpdatedAt.Before(first.CreatedAt))
	})

	t.Run("pages and filters", func(t *testing.T) {
		page := decodeAs[apiv1.CatalogItemListResponse](t, mustCall(t, w.admin, http.StatusOK, http.MethodGet, catalogPath("?limit=1&offset=1"), nil))
		assert.Equal(t, []string{"linter"}, catalogItemNames(page))
		assert.Equal(t, int32(3), page.Pagination.GetTotal())

		apps := decodeAs[apiv1.CatalogItemListResponse](t, mustCall(t, w.admin, http.StatusOK, http.MethodGet, catalogPath("?project=apps"), nil))
		assert.Equal(t, []string{"support", "billing"}, catalogItemNames(apps))

		tools := decodeAs[apiv1.CatalogItemListResponse](t, mustCall(t, w.admin, http.StatusOK, http.MethodGet, catalogPath("?label=team:tools"), nil))
		assert.Equal(t, []string{"linter"}, catalogItemNames(tools))

		for _, q := range []string{"limit=0", "limit=501", "offset=-1", "label=team"} {
			status, _ := call(t, w.admin, http.MethodGet, catalogPath("?"+q), nil)
			assert.Equal(t, http.StatusBadRequest, status, q)
		}
		status, body := call(t, w.admin, http.MethodGet, catalogPath("?project=nowhere"), nil)
		require.Equal(t, http.StatusNotFound, status, string(body))
		assert.Equal(t, utils.ErrCodeProjectNotFound, errorOf(t, body).Code)
	})

	t.Run("gets an agent's entry", func(t *testing.T) {
		got := decodeAs[apiv1.CatalogAgent](t, mustCall(t, w.admin, http.StatusOK, http.MethodGet, catalogPath("/agents/support?project=apps"), nil))
		assert.Equal(t, "agent", got.Kind)
		assert.Equal(t, "support", got.Name)
		assert.Equal(t, apiv1.CatalogProjectRef{Name: "apps", DisplayName: "Apps"}, got.Project)
		assert.False(t, got.Identity.IsSet() && got.Identity.Get() != nil, "the agent has no trusted identity")

		for _, tc := range []struct{ path, code string }{
			{"/agents/support?project=tools", utils.ErrCodeAgentNotFound},
			{"/agents/support?project=nowhere", utils.ErrCodeProjectNotFound},
		} {
			status, body := call(t, w.admin, http.MethodGet, catalogPath(tc.path), nil)
			require.Equal(t, http.StatusNotFound, status, string(body))
			assert.Equal(t, tc.code, errorOf(t, body).Code)
		}
		status, _ := call(t, w.admin, http.MethodGet, catalogPath("/agents/support"), nil)
		assert.Equal(t, http.StatusBadRequest, status, "the project is required")
	})

	t.Run("needs catalog_item:read", func(t *testing.T) {
		// The reader holds agent:read, which lists agents but does not open the catalog.
		for _, path := range []string{catalogPath(""), catalogPath("/agents/support?project=apps")} {
			status, _ := call(t, w.reader, http.MethodGet, path, nil)
			assert.Equal(t, http.StatusForbidden, status, path)
		}
	})

	t.Run("stays inside the organization", func(t *testing.T) {
		list := decodeAs[apiv1.CatalogItemListResponse](t, mustCall(t, w.stranger, http.StatusOK, http.MethodGet, catalogPath(""), nil))
		assert.Empty(t, list.List)
		status, _ := call(t, w.stranger, http.MethodGet, catalogPath("/agents/support?project=apps"), nil)
		assert.Equal(t, http.StatusNotFound, status)
	})
}
