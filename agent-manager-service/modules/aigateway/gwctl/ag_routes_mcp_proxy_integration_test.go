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
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
)

// TestAGRoutesMCPProxyLifecycle creates, reads, lists, updates and deletes an
// org-level MCP proxy through its routes.
func TestAGRoutesMCPProxyLifecycle(t *testing.T) {
	a, gw := agSetup(t)
	gatewayID := agGatewayIn(t, a, a.defaultEnv().String())
	agCreateServer(t, a, "weather")

	created := expectInto[apiv2.McpProxyDocument](t,
		a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody("weather", gatewayID)), http.StatusCreated)
	assert.Equal(t, "ai-control-plane.choreolabs.com/v1", created.ApiVersion)
	assert.Equal(t, "McpProxy", created.Kind)
	assert.Equal(t, "weather", created.Metadata.Name)
	assert.Equal(t, "MCP weather", created.Spec.DisplayName)
	require.NotNil(t, created.Spec.InCatalog)
	assert.True(t, *created.Spec.InCatalog)
	require.NotNil(t, created.Spec.McpServer)
	assert.Equal(t, "weather", *created.Spec.McpServer, "the proxy names the server it fronts")
	require.NotNil(t, created.Spec.Security, "the default security is applied")
	assert.True(t, *created.Spec.Security.ApiKey.Enabled)
	assert.Nil(t, created.Spec.Upstream, "a server's proxy takes its upstream from the server")

	assert.Equal(t, []string{gw.Name}, created.Spec.Gateways, "the create answers with the placement, by handle")
	require.NotNil(t, created.Status)
	require.Len(t, created.Status.Gateways, 1)

	got := expectInto[apiv2.McpProxyDocument](t, a.do(http.MethodGet, "/mcp-proxies/weather", nil), http.StatusOK)
	assert.Equal(t, []string{gw.Name}, got.Spec.Gateways, "the proxy is placed on the named gateway")
	require.NotNil(t, got.Status)
	require.Len(t, got.Status.Gateways, 1)
	placed := got.Status.Gateways[0]
	assert.Equal(t, gw.UUID.String(), placed.GatewayId)
	assert.Equal(t, gw.Name, placed.GatewayName)
	raw := expect(t, a.do(http.MethodGet, "/mcp-proxies/weather", nil), http.StatusOK)
	assert.NotContains(t, raw["spec"], "endpoints", "a proxy has one endpoint, which is the proxy")
	assert.NotContains(t, raw["spec"], "environments", "the document says nothing about environments")

	list := expect(t, a.do(http.MethodGet, "/mcp-proxies?limit=500&offset=-1", nil), http.StatusOK)
	assert.EqualValues(t, 1, list["count"])
	items := list["list"].([]any)
	require.Len(t, items, 1)
	row := items[0].(map[string]any)
	assert.Equal(t, "weather", row["metadata"].(map[string]any)["name"])
	assert.Equal(t, "MCP weather", row["spec"].(map[string]any)["displayName"])
	assert.Equal(t, "weather", row["spec"].(map[string]any)["mcpServer"])
	assert.NotContains(t, row["spec"], "gateways", "a list row leaves the heavy block out")

	update := agMCPProxyBody("weather", gatewayID)
	update["spec"].(map[string]any)["displayName"] = "Weather v2"
	update["spec"].(map[string]any)["description"] = "renamed"
	updated := expectInto[apiv2.McpProxyDocument](t, a.do(http.MethodPut, "/mcp-proxies/weather", update), http.StatusOK)
	assert.Equal(t, "Weather v2", updated.Spec.DisplayName)
	got = expectInto[apiv2.McpProxyDocument](t, a.do(http.MethodGet, "/mcp-proxies/weather", nil), http.StatusOK)
	assert.Equal(t, "Weather v2", got.Spec.DisplayName)
	assert.Equal(t, "renamed", *got.Spec.Description)

	// A server's proxy goes with its server: deleting it alone is refused, deleting the server takes it.
	rec := a.do(http.MethodDelete, "/mcp-proxies/weather", nil)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	agDeleteServerAndProxy(t, a, "weather")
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

	unplaced := expectInto[apiv2.McpProxyDocument](t,
		a.do(http.MethodPut, "/mcp-proxies/mover", agMCPProxyBody("mover")), http.StatusOK)
	assert.Empty(t, unplaced.Spec.Gateways, "the proxy is kept, placed nowhere")
	require.NotNil(t, unplaced.Status)
	assert.Empty(t, unplaced.Status.Gateways)

	moved := expectInto[apiv2.McpProxyDocument](t,
		a.do(http.MethodPut, "/mcp-proxies/mover", agMCPProxyBody("mover", second)), http.StatusOK)
	assert.Equal(t, []string{second}, moved.Spec.Gateways)
	require.NotNil(t, moved.Status)
	require.Len(t, moved.Status.Gateways, 1)
	assert.Equal(t, secondGateway.UUID.String(), moved.Status.Gateways[0].GatewayId)

	agCreateServer(t, a, "unplaced")
	rec = a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody("unplaced"))
	require.Equal(t, http.StatusCreated, rec.Code, "a proxy may be created on no gateway: %s", rec.Body.String())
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

	tests := []struct {
		name    string
		body    any
		status  int
		message string
		reason  string
	}{
		{"malformed json", "{", http.StatusBadRequest, "Invalid request body", ""},
		{"handle not kebab-case", agMCPProxyBody("Not_Kebab", gatewayID), http.StatusBadRequest, "Bad request", "kebab-case"},
		{
			"no source", withSpec(func(spec map[string]any) { delete(spec, "mcpServer") }), http.StatusBadRequest,
			"invalid document: give exactly one of spec.mcpServer (an MCP server's handle) and spec.upstream (a URL)", "",
		},
		{
			"server and URL", withSpec(func(spec map[string]any) {
				spec["upstream"] = map[string]any{"url": agPublicURL}
			}), http.StatusBadRequest,
			"invalid document: give exactly one of spec.mcpServer (an MCP server's handle) and spec.upstream (a URL)", "",
		},
		{"unknown MCP server", agMCPProxyBody("ghost", gatewayID), http.StatusBadRequest, "Bad request", `MCP server "ghost" not found`},
		{
			"named apart from its server", withSpec(func(spec map[string]any) { spec["mcpServer"] = "taken" }), http.StatusBadRequest,
			"Bad request", `metadata.name must be "taken"`,
		},
		{
			"MCP server by id", withSpec(func(spec map[string]any) { spec["mcpServer"] = "6f1c2f64-3f7e-4a52-9c1d-0b7a8e2d4c99" }),
			http.StatusBadRequest, "Bad request", "handle, not its id",
		},
		{
			"gateway named by UUID", withSpec(func(spec map[string]any) { spec["gateways"] = []any{"6f1c2f64-3f7e-4a52-9c1d-0b7a8e2d4c99"} }),
			http.StatusBadRequest, "Bad request", "not its UUID",
		},
		{
			"unknown gateway", withSpec(func(spec map[string]any) { spec["gateways"] = []any{"no-such-gateway"} }),
			http.StatusBadRequest, "Bad request", "not found",
		},
		{
			"server already fronted", agMCPProxyBody("taken", gatewayID), http.StatusConflict,
			`MCP proxy already exists: MCP server "taken" already has a proxy`, "",
		},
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
	agMoveProxyToProject(t, a, "proj-proxy", projectID)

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
	// A project proxy main left behind was published from an agent; this one's agent is gone unless a test sets it.
	agSetProxySource(t, a, proxyID, "gone-agent")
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
	require.Equal(t, http.StatusConflict, rec.Code, "a server's proxy is not deleted alone: %s", rec.Body.String())
	rec = a.do(http.MethodDelete, "/mcp-servers/bound", nil)
	require.Equal(t, http.StatusConflict, rec.Code, "the server is kept while an agent uses its proxy: %s", rec.Body.String())
	assert.Contains(t, rec.Body.String(), "agent MCP connection(s) use")
	expect(t, a.do(http.MethodGet, "/mcp-proxies/bound", nil), http.StatusOK)

	rec = a.do(http.MethodDelete, agAgentPath("/mcp-configs/"+agUID(t, cfg)), nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	rec = a.do(http.MethodDelete, "/mcp-servers/bound", nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

// TestAGRoutesMCPProxyPolicies pins the policy listing of a gateway that has reported no policies.
func TestAGRoutesMCPProxyPolicies(t *testing.T) {
	a, _ := agSetup(t)

	policies := expect(t, a.do(http.MethodGet, "/mcp-proxies/policies", nil), http.StatusOK)
	assert.EqualValues(t, 0, policies["count"])
}

// A server made before servers had one proxy may have several. Deleting it deletes them all, a batch at a time: a
// batch that leaves some behind fails, so the event is retried and the next one takes the rest.
func TestAGRoutesDeletedServerTakesEveryProxy(t *testing.T) {
	a, _ := agSetup(t)
	agCreateMCPProxy(t, a, "alpha")
	agCreateMCPProxy(t, a, "beta")
	server := expect(t, a.do(http.MethodGet, "/mcp-servers/alpha", nil), http.StatusOK)
	serverID := server["metadata"].(map[string]any)["uid"].(string)
	// beta's proxy fronting alpha too, as a proxy made before the redesign could.
	require.NoError(t, a.db.Exec(`UPDATE mod_ai_gateway_mcp_proxies SET mcp_server_id = ?
		WHERE id = (SELECT id FROM mod_ai_gateway_artifacts WHERE org_id = ? AND handle = 'beta')`, serverID, a.org).Error)

	// The batches are run by hand, with the server left in place: deleting it would raise the event that the test
	// host delivers on its own, and that delivery could take a batch before these calls do.
	defer gwsvc.SetMaxServerProxies(1)()
	svc := aigateway.Current().MCPProxyService
	err := svc.DeleteServerProxies(context.Background(), a.org, serverID)
	require.ErrorContains(t, err, "1 more MCP proxies to delete", "a batch that leaves one fails, to be retried")
	require.NoError(t, svc.DeleteServerProxies(context.Background(), a.org, serverID))
	for _, handle := range []string{"alpha", "beta"} {
		rec := a.do(http.MethodGet, "/mcp-proxies/"+handle, nil)
		assert.Equal(t, http.StatusNotFound, rec.Code, "%s: %s", handle, rec.Body.String())
	}
}
