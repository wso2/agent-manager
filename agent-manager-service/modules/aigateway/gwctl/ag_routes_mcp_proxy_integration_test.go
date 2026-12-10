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

package gwctl_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// TestAGRoutesMCPProxyLifecycle creates, reads, lists, updates and deletes an
// org-level MCP proxy through its routes.
func TestAGRoutesMCPProxyLifecycle(t *testing.T) {
	a, gw := agSetup(t)
	gatewayID := agGatewayIn(t, a, a.defaultEnv().String())
	agCreateServer(t, a, "weather")

	created := expectInto[apiv1.McpProxyDocument](t,
		a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody("weather", gatewayID)), http.StatusCreated)
	assert.Equal(t, "ai-control-plane.choreolabs.com/v1", created.ApiVersion)
	assert.Equal(t, "McpProxy", created.Kind)
	assert.Equal(t, "weather", created.Metadata.Name)
	assert.Equal(t, "MCP weather", created.Spec.DisplayName)
	require.NotNil(t, created.Spec.InCatalog)
	assert.True(t, *created.Spec.InCatalog)
	require.Len(t, created.Spec.Endpoints, 1)
	require.NotNil(t, created.Spec.McpServer)
	assert.Equal(t, "weather", *created.Spec.McpServer, "the proxy names the server it fronts")
	require.NotNil(t, created.Spec.Endpoints[0].Security, "the default security is applied")
	assert.True(t, *created.Spec.Endpoints[0].Security.ApiKey.Enabled)

	assert.Equal(t, []string{gw.Name}, created.Spec.Endpoints[0].Gateways, "the create answers with the placement, by handle")
	require.NotNil(t, created.Status)
	require.Len(t, created.Status.Gateways, 1)

	got := expectInto[apiv1.McpProxyDocument](t, a.do(http.MethodGet, "/mcp-proxies/weather", nil), http.StatusOK)
	assert.Equal(t, []string{gw.Name}, got.Spec.Endpoints[0].Gateways, "the endpoint is placed on the named gateway")
	require.NotNil(t, got.Status)
	require.Len(t, got.Status.Gateways, 1)
	placed := got.Status.Gateways[0]
	assert.Equal(t, gw.UUID.String(), placed.GatewayId)
	assert.Equal(t, gw.Name, placed.GatewayName)
	require.NotNil(t, placed.Endpoint)
	assert.Equal(t, "primary", *placed.Endpoint)
	raw := expect(t, a.do(http.MethodGet, "/mcp-proxies/weather", nil), http.StatusOK)
	assert.NotContains(t, raw["spec"].(map[string]any)["endpoints"].([]any)[0], "environments",
		"the document says nothing about environments")

	list := expect(t, a.do(http.MethodGet, "/mcp-proxies?limit=500&offset=-1", nil), http.StatusOK)
	assert.EqualValues(t, 1, list["count"])
	items := list["list"].([]any)
	require.Len(t, items, 1)
	row := items[0].(map[string]any)
	assert.Equal(t, "weather", row["metadata"].(map[string]any)["name"])
	assert.Equal(t, "MCP weather", row["spec"].(map[string]any)["displayName"])
	assert.Equal(t, "weather", row["spec"].(map[string]any)["mcpServer"])
	assert.NotContains(t, row["spec"], "endpoints", "a list row leaves the heavy block out")

	update := agMCPProxyBody("weather", gatewayID)
	update["spec"].(map[string]any)["displayName"] = "Weather v2"
	update["spec"].(map[string]any)["description"] = "renamed"
	updated := expectInto[apiv1.McpProxyDocument](t, a.do(http.MethodPut, "/mcp-proxies/weather", update), http.StatusOK)
	assert.Equal(t, "Weather v2", updated.Spec.DisplayName)
	got = expectInto[apiv1.McpProxyDocument](t, a.do(http.MethodGet, "/mcp-proxies/weather", nil), http.StatusOK)
	assert.Equal(t, "Weather v2", got.Spec.DisplayName)
	assert.Equal(t, "renamed", *got.Spec.Description)

	rec := a.do(http.MethodDelete, "/mcp-proxies/weather", nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	rec = a.do(http.MethodGet, "/mcp-proxies/weather", nil)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	assert.Equal(t, "MCP proxy not found", errorMessage(t, rec))
}

// An endpoint's placement is fixed once deployed, so it moves to another gateway of the same
// environment in two updates: an empty list undeploys it and keeps it, then the new gateway places it.
func TestAGRoutesMCPProxyMovesAnEndpointBetweenGateways(t *testing.T) {
	a, _ := agSetup(t)
	first := agGatewayIn(t, a, a.defaultEnv().String())
	secondGateway := gwtest.GatewayIn(t, a.db, a.org, gwmodels.GatewayRoleEgress, a.defaultEnv())
	second := secondGateway.Name
	agCreateServer(t, a, "mover")
	expect(t, a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody("mover", first)), http.StatusCreated)

	rec := a.do(http.MethodPut, "/mcp-proxies/mover", agMCPProxyBody("mover", second))
	require.Equal(t, http.StatusBadRequest, rec.Code, "a deployed endpoint does not jump gateways: %s", rec.Body.String())

	unplaced := expectInto[apiv1.McpProxyDocument](t,
		a.do(http.MethodPut, "/mcp-proxies/mover", agMCPProxyBody("mover")), http.StatusOK)
	require.Len(t, unplaced.Spec.Endpoints, 1, "the endpoint is kept")
	assert.Empty(t, unplaced.Spec.Endpoints[0].Gateways, "the endpoint is placed nowhere")
	require.NotNil(t, unplaced.Status)
	assert.Empty(t, unplaced.Status.Gateways)

	moved := expectInto[apiv1.McpProxyDocument](t,
		a.do(http.MethodPut, "/mcp-proxies/mover", agMCPProxyBody("mover", second)), http.StatusOK)
	assert.Equal(t, []string{second}, moved.Spec.Endpoints[0].Gateways)
	require.NotNil(t, moved.Status)
	require.Len(t, moved.Status.Gateways, 1)
	assert.Equal(t, secondGateway.UUID.String(), moved.Status.Gateways[0].GatewayId)

	agCreateServer(t, a, "unplaced")
	rec = a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody("unplaced"))
	require.Equal(t, http.StatusBadRequest, rec.Code, "a create places every endpoint: %s", rec.Body.String())
}

// TestAGRoutesMCPProxyCreateRejectsBadRequests pins the 400s and 409s a create
// answers, each with the reason the caller sees.
func TestAGRoutesMCPProxyCreateRejectsBadRequests(t *testing.T) {
	a, _ := agSetup(t)
	gatewayID := agGatewayIn(t, a, a.defaultEnv().String())
	agCreateMCPProxy(t, a, "taken")
	agCreateServer(t, a, "fresh")
	withSpec := func(mutate func(spec map[string]any)) map[string]any {
		body := agMCPProxyBody("fresh", gatewayID)
		mutate(body["spec"].(map[string]any))
		return body
	}

	withEndpoint := func(mutate func(ep map[string]any)) map[string]any {
		body := agMCPProxyBody("fresh", gatewayID)
		mutate(body["spec"].(map[string]any)["endpoints"].([]any)[0].(map[string]any))
		return body
	}
	tests := []struct {
		name    string
		body    any
		status  int
		message string
		reason  string
	}{
		{"malformed json", "{", http.StatusBadRequest, "Invalid request body", ""},
		{"handle not kebab-case", agMCPProxyBody("Not_Kebab", gatewayID), http.StatusBadRequest, "Bad request", "kebab-case"},
		{"no endpoints", map[string]any{
			"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "McpProxy",
			"metadata": map[string]any{"name": "fresh"},
			"spec":     map[string]any{"displayName": "n", "version": "v1"},
		}, http.StatusBadRequest, "Bad request", "at least one endpoint"},
		{"no MCP server", withSpec(func(spec map[string]any) { delete(spec, "mcpServer") }), http.StatusBadRequest, "Bad request", "spec.mcpServer is required"},
		{"unknown MCP server", withSpec(func(spec map[string]any) { spec["mcpServer"] = "ghost" }), http.StatusBadRequest, "Bad request", `MCP server "ghost" not found`},
		{"no gateways", withEndpoint(func(ep map[string]any) { delete(ep, "gateways") }), http.StatusBadRequest, "Bad request", "at least one gateway"},
		{
			"gateway named by UUID", withEndpoint(func(ep map[string]any) { ep["gateways"] = []any{"6f1c2f64-3f7e-4a52-9c1d-0b7a8e2d4c99"} }),
			http.StatusBadRequest, "Bad request", "not its UUID",
		},
		{
			"unknown gateway", withEndpoint(func(ep map[string]any) { ep["gateways"] = []any{"no-such-gateway"} }),
			http.StatusBadRequest, "Bad request", "not found",
		},
		{"already exists", agMCPProxyBody("taken", gatewayID), http.StatusConflict, `MCP proxy "taken" already exists`, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := a.do(http.MethodPost, "/mcp-proxies", tc.body)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			assert.Equal(t, tc.message, errorMessage(t, rec))
			if tc.reason != "" {
				assert.Contains(t, agReason(t, rec), tc.reason)
			}
		})
	}

	// An environment is no longer a placement a caller can name.
	rec := a.do(http.MethodPost, "/mcp-proxies", withEndpoint(func(ep map[string]any) {
		ep["environments"] = []any{map[string]any{"environmentUuid": a.defaultEnv().String()}}
	}))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "spec.endpoints[].gateways")

	list := expect(t, a.do(http.MethodGet, "/mcp-proxies", nil), http.StatusOK)
	assert.EqualValues(t, 1, list["count"], "no rejected create left a proxy")
}

// TestAGRoutesMCPProxyMissingAndForbidden pins the 404s for an unknown proxy and
// the 403 for a token without the route's scope.
func TestAGRoutesMCPProxyMissingAndForbidden(t *testing.T) {
	a, _ := agSetup(t)
	gatewayID := agGatewayIn(t, a, a.defaultEnv().String())

	agCreateServer(t, a, "ghost")
	rec := a.do(http.MethodPut, "/mcp-proxies/ghost", agMCPProxyBody("ghost", gatewayID))
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	assert.Equal(t, "MCP proxy not found", errorMessage(t, rec))
	rec = a.do(http.MethodDelete, "/mcp-proxies/ghost", nil)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	rec = a.do(http.MethodPut, "/mcp-proxies/ghost", "{")
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, "Invalid request body", errorMessage(t, rec))
	rec = a.do(http.MethodGet, "/mcp-proxies?project=no-such-project", nil)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	assert.Equal(t, "Project not found", errorMessage(t, rec))

	readOnly := withScopes(scope(gwperm.MCPProxyRead))
	for _, r := range []struct{ method, path string }{
		{http.MethodPost, "/mcp-proxies"},
		{http.MethodPut, "/mcp-proxies/ghost"},
		{http.MethodDelete, "/mcp-proxies/ghost"},
	} {
		rec := a.do(r.method, r.path, agMCPProxyBody("ghost", gatewayID), readOnly)
		assert.Equal(t, http.StatusForbidden, rec.Code, "%s %s: %s", r.method, r.path, rec.Body.String())
	}
	rec = a.do(http.MethodGet, "/mcp-proxies", nil, withScopes(scope(gwperm.MCPProxyCreate)))
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}

// TestAGRoutesMCPProxyProjectFilterAndOwnership pins that ?project= adds the
// project's proxies to the listing, and that the org routes refuse to change a
// project-owned proxy, though they delete it (TestAGRoutesMCPProxyDeleteProjectProxy).
func TestAGRoutesMCPProxyProjectFilterAndOwnership(t *testing.T) {
	a, _ := agSetup(t)
	gatewayID := agGatewayIn(t, a, a.defaultEnv().String())
	agCreateMCPProxy(t, a, "org-proxy")
	agCreateMCPProxy(t, a, "proj-proxy")
	var projectID string
	require.NoError(t, a.db.Raw(`SELECT id FROM projects WHERE org_id = ? AND name = ?`, a.org, agProject).Scan(&projectID).Error)
	require.NoError(t, a.db.Exec(`UPDATE mod_ai_gateway_mcp_proxies SET project_id = ?
		WHERE id = (SELECT id FROM mod_ai_gateway_artifacts WHERE handle = ? AND org_id = ?)`,
		projectID, "proj-proxy", a.org).Error)

	orgOnly := expect(t, a.do(http.MethodGet, "/mcp-proxies", nil), http.StatusOK)
	assert.EqualValues(t, 1, orgOnly["count"], "the org listing leaves out project proxies")
	withProject := expect(t, a.do(http.MethodGet, "/mcp-proxies?project="+agProject, nil), http.StatusOK)
	assert.EqualValues(t, 2, withProject["count"])

	rec := a.do(http.MethodPut, "/mcp-proxies/proj-proxy", agMCPProxyBody("proj-proxy", gatewayID))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, "MCP proxy belongs to a project", errorMessage(t, rec))
	rec = a.do(http.MethodPost, "/mcp-proxies/proj-proxy/scopes", agScopeDoc("read", nil))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, "MCP proxy belongs to a project", errorMessage(t, rec))
}

// agMoveProxyToProject makes the proxy handle a project proxy of the project with id projectID.
func agMoveProxyToProject(t *testing.T, a *routeAPI, handle, projectID string) string {
	t.Helper()
	var proxyID string
	require.NoError(t, a.db.Raw(`SELECT id FROM mod_ai_gateway_artifacts WHERE handle = ? AND org_id = ? AND kind = 'McpProxy'`,
		handle, a.org).Scan(&proxyID).Error)
	require.NotEmpty(t, proxyID)
	require.NoError(t, a.db.Exec(`UPDATE mod_ai_gateway_mcp_proxies SET project_id = ? WHERE id = ?`, projectID, proxyID).Error)
	return proxyID
}

// agSetProxySource records the agent the proxy was published from.
func agSetProxySource(t *testing.T, a *routeAPI, proxyID, agentName string) {
	t.Helper()
	var raw string
	require.NoError(t, a.db.Raw(`SELECT configuration FROM mod_ai_gateway_mcp_proxies WHERE id = ?`, proxyID).Scan(&raw).Error)
	config := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(raw), &config))
	config["source"] = map[string]any{"componentName": agentName, "endpointName": "mcp"}
	updated, err := json.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, a.db.Exec(`UPDATE mod_ai_gateway_mcp_proxies SET configuration = ? WHERE id = ?`, string(updated), proxyID).Error)
}

// agArtifactsOfProxy is the proxy's artifact and the per-environment artifacts it deployed.
func agArtifactsOfProxy(t *testing.T, a *routeAPI, proxyID string) []string {
	t.Helper()
	ids := []string{proxyID}
	var deployed []string
	require.NoError(t, a.db.Raw(`SELECT artifact_id FROM mod_ai_gateway_mcp_proxy_endpoint_environments WHERE mcp_proxy_id = ?`,
		proxyID).Scan(&deployed).Error)
	return append(ids, deployed...)
}

// agRowsOfProxy counts the rows a deleted proxy must not leave behind, given its artifacts.
func agRowsOfProxy(t *testing.T, a *routeAPI, artifacts []string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for table, column := range map[string]string{
		"mod_ai_gateway_artifacts":                       "id",
		"mod_ai_gateway_mcp_proxies":                     "id",
		"mod_ai_gateway_mcp_proxy_endpoints":             "mcp_proxy_id",
		"mod_ai_gateway_mcp_proxy_endpoint_environments": "mcp_proxy_id",
		"mod_ai_gateway_mcp_proxy_scopes":                "mcp_proxy_id",
		"mod_ai_gateway_api_keys":                        "artifact_id",
		"mod_ai_gateway_artifact_deployments":            "artifact_id",
	} {
		var n int64
		require.NoError(t, a.db.Table(table).Where(column+" IN ?", artifacts).Count(&n).Error)
		out[table] = n
	}
	return out
}

// TestAGRoutesMCPProxyDeleteProjectProxy pins that a project proxy is deleted
// through the org route, with everything it holds, so its project can then be
// deleted; and that a proxy whose project row is gone is deleted the same way.
func TestAGRoutesMCPProxyDeleteProjectProxy(t *testing.T) {
	t.Run("project exists", func(t *testing.T) {
		a := newRouteAPIWithRealCore(t)
		gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleBoth)
		project := unique("pp")
		projectID := dbtest.EnsureProject(t, a.db, a.org, project)
		agCreateMCPProxy(t, a, "proj-proxy")
		expect(t, a.do(http.MethodPost, "/mcp-proxies/proj-proxy/scopes", agScopeDoc("read", nil)), http.StatusCreated)
		proxyID := agMoveProxyToProject(t, a, "proj-proxy", projectID.String())
		require.NoError(t, gwrepo.NewAPIKeyRepo(a.db).Upsert(&gwmodels.StoredAPIKey{
			Name: "key-0001", ArtifactUUID: uuid.MustParse(proxyID), OUID: a.org, APIKeyHash: "hash-key-0001",
			MaskedAPIKey: "****0001", Status: "active", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}))
		artifacts := agArtifactsOfProxy(t, a, proxyID)
		before := agRowsOfProxy(t, a, artifacts)
		for _, table := range []string{
			"mod_ai_gateway_mcp_proxy_endpoint_environments", "mod_ai_gateway_mcp_proxy_scopes",
			"mod_ai_gateway_api_keys", "mod_ai_gateway_artifact_deployments",
		} {
			require.Positive(t, before[table], "the proxy holds rows in %s before the delete", table)
		}

		rec := a.raw(http.MethodDelete, "/api/v1/projects/"+project, nil)
		require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
		assert.Contains(t, errorMessage(t, rec), "1 MCP proxy(ies); delete them first")

		rec = a.do(http.MethodDelete, "/mcp-proxies/proj-proxy", nil)
		require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
		for table, n := range agRowsOfProxy(t, a, artifacts) {
			assert.Zero(t, n, "%s keeps no row of the deleted proxy", table)
		}
		expect(t, a.do(http.MethodGet, "/mcp-proxies/proj-proxy", nil), http.StatusNotFound)

		rec = a.raw(http.MethodDelete, "/api/v1/projects/"+project, nil)
		require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	})

	t.Run("project row gone", func(t *testing.T) {
		a, _ := agSetup(t)
		agCreateMCPProxy(t, a, "orphan")
		proxyID := agMoveProxyToProject(t, a, "orphan", uuid.NewString())
		artifacts := agArtifactsOfProxy(t, a, proxyID)
		rec := a.do(http.MethodGet, "/mcp-proxies/orphan", nil)
		require.Equal(t, http.StatusInternalServerError, rec.Code, "only a delete loads a proxy without its project: %s", rec.Body.String())

		rec = a.do(http.MethodDelete, "/mcp-proxies/orphan", nil)
		require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
		for table, n := range agRowsOfProxy(t, a, artifacts) {
			assert.Zero(t, n, "%s keeps no row of the deleted proxy", table)
		}
	})

	t.Run("its agent exists", func(t *testing.T) {
		a, _ := agSetup(t)
		agCreateMCPProxy(t, a, "published")
		var projectID string
		require.NoError(t, a.db.Raw(`SELECT id FROM projects WHERE org_id = ? AND name = ?`, a.org, agProject).Scan(&projectID).Error)
		proxyID := agMoveProxyToProject(t, a, "published", projectID)
		agSetProxySource(t, a, proxyID, agAgent)

		rec := a.do(http.MethodDelete, "/mcp-proxies/published", nil)
		require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
		assert.Contains(t, errorMessage(t, rec), "Delete the agent first")

		agSetProxySource(t, a, proxyID, "deleted-agent")
		rec = a.do(http.MethodDelete, "/mcp-proxies/published", nil)
		require.Equal(t, http.StatusNoContent, rec.Code, "with its agent gone the proxy is deleted: %s", rec.Body.String())
	})

	t.Run("still used by an agent", func(t *testing.T) {
		a, _ := agSetup(t)
		agCreateMCPProxy(t, a, "bound-proj")
		expect(t, a.do(http.MethodPost, agAgentPath("/mcp-configs"), agMCPConfigBody("tools", "bound-proj")), http.StatusCreated)
		var projectID string
		require.NoError(t, a.db.Raw(`SELECT id FROM projects WHERE org_id = ? AND name = ?`, a.org, agProject).Scan(&projectID).Error)
		agMoveProxyToProject(t, a, "bound-proj", projectID)

		rec := a.do(http.MethodDelete, "/mcp-proxies/bound-proj", nil)
		require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
		assert.Contains(t, errorMessage(t, rec), "associated MCP proxy mappings")
	})
}

// TestAGRoutesMCPProxyDeleteRefusedWhileBound pins that a proxy an agent's MCP
// configuration uses cannot be deleted until the configuration is.
func TestAGRoutesMCPProxyDeleteRefusedWhileBound(t *testing.T) {
	a, _ := agSetup(t)
	agCreateMCPProxy(t, a, "bound")
	cfg := expect(t, a.do(http.MethodPost, agAgentPath("/mcp-configs"), agMCPConfigBody("tools", "bound")), http.StatusCreated)

	rec := a.do(http.MethodDelete, "/mcp-proxies/bound", nil)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "associated MCP proxy mappings")
	expect(t, a.do(http.MethodGet, "/mcp-proxies/bound", nil), http.StatusOK)

	rec = a.do(http.MethodDelete, agAgentPath("/mcp-configs/"+agUID(t, cfg)), nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	rec = a.do(http.MethodDelete, "/mcp-proxies/bound", nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

// TestAGRoutesMCPProxyPolicies pins the policy listing of a gateway that has reported no policies.
func TestAGRoutesMCPProxyPolicies(t *testing.T) {
	a, _ := agSetup(t)

	policies := expect(t, a.do(http.MethodGet, "/mcp-proxies/policies", nil), http.StatusOK)
	assert.EqualValues(t, 0, policies["count"])
}
