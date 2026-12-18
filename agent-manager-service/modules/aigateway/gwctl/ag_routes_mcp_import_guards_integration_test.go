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
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// importedOrgMCP is an MCP server a gateway created and runs, with the organization proxy that fronts it.
func importedOrgMCP(t *testing.T) (*intAPI, string) {
	t.Helper()
	a := newINTAPI(t)
	handle := unique("deepwiki")
	res := pushMCP(t, a, handle, time.Now().UTC().Add(-time.Hour).Truncate(time.Second))
	require.NotEmpty(t, res.ID, "%+v", res)
	require.Empty(t, res.Error)
	return a, handle
}

// pushMCPIn pushes the Mcp named handle in status; project names a project for a project-level MCP proxy.
func pushMCPIn(t *testing.T, a *intAPI, handle, status string, at time.Time, project ...string) gwsvc.ImportArtifactResult {
	t.Helper()
	meta := map[string]any{"name": handle}
	if len(project) > 0 {
		meta["annotations"] = map[string]any{"gateway.api-platform.wso2.com/project-id": project[0]}
	}
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": "Mcp", "metadata": meta,
		"spec": map[string]any{
			"displayName": "DeepWiki", "version": "v1.0", "context": "/" + handle,
			"upstream": map[string]any{
				"url":  "https://1.1.1.1/mcp",
				"auth": map[string]any{"type": "api-key", "header": "X-Key", "value": "sk-pushed"},
			},
		},
	})
	require.NoError(t, err)
	dpid := uuid.NewString()
	body, ct := importForm(t, "artifacts", importZip(t, []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: status, CreatedAt: at, UpdatedAt: at, DeployedAt: &at,
	}}))
	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)
	require.Equal(t, 1, resp.Total)
	return resp.Artifacts[dpid]
}

// pushProjectMCP pushes a deployed Mcp that a project owns and returns its result.
func pushProjectMCP(t *testing.T, a *intAPI, project, handle string) gwsvc.ImportArtifactResult {
	t.Helper()
	res := pushMCPIn(t, a, handle, gwsvc.ImportStatusDeployed, time.Now().UTC().Add(-time.Hour).Truncate(time.Second), project)
	require.Empty(t, res.Error, "%+v", res)
	return res
}

// gatewayRows counts the status rows and the deployments of any kind the gateway holds.
func gatewayRows(t *testing.T, a *intAPI) (status, deployments int64) {
	t.Helper()
	require.NoError(t, a.db.Model(&gwmodels.DeploymentStatusRecord{}).
		Where("org_id = ? AND gateway_id = ?", a.org, a.gateway.UUID).Count(&status).Error)
	require.NoError(t, a.db.Model(&gwmodels.Deployment{}).
		Where("org_id = ? AND gateway_id = ?", a.org, a.gateway.UUID).Count(&deployments).Error)
	return status, deployments
}

func TestImportedMCPProxyScopesAre403(t *testing.T) {
	a, handle := importedOrgMCP(t)
	base := "/mcp-proxies/" + handle + "/scopes"

	for _, c := range []struct {
		name, method, path string
		body               any
	}{
		{"create", http.MethodPost, base, agScopeDoc("read", nil)},
		{"update", http.MethodPut, base + "/read", agScopeDoc("read", map[string]any{"description": "d"})},
		{"delete", http.MethodDelete, base + "/read", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := expect(t, a.do(c.method, c.path, c.body), http.StatusForbidden)
			assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
			assert.Equal(t, readOnlyMessage, body["reason"])
		})
	}
	scopes := expect(t, a.do(http.MethodGet, base, nil), http.StatusOK)
	assert.Empty(t, scopes["list"], "a refused scope change changes nothing")
}

// A gateway owns an imported proxy's issuers as it owns its scopes: an org-level import refuses issuer writes too.
func TestImportedMCPProxyIssuersAre403(t *testing.T) {
	a, handle := importedOrgMCP(t)
	base := "/mcp-proxies/" + handle + "/issuers"

	for _, c := range []struct {
		name, method, path string
		body               any
	}{
		{"create", http.MethodPost, base, agIssuerDoc("x", map[string]any{"issuer": issuerOne})},
		{"update", http.MethodPut, base + "/x", agIssuerDoc("x", map[string]any{"issuer": issuerOne})},
		{"delete", http.MethodDelete, base + "/x", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := expect(t, a.do(c.method, c.path, c.body), http.StatusForbidden)
			assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
		})
	}
	issuers := expect(t, a.do(http.MethodGet, base, nil), http.StatusOK)
	assert.Empty(t, issuers["list"], "a refused issuer change changes nothing")
}

func TestImportedMCPProxyDocumentReportsManaged(t *testing.T) {
	a, handle := importedOrgMCP(t)
	project, projectHandle := unique("proj"), unique("tools")
	dbtest.EnsureProject(t, a.db, a.org, project)
	pushProjectMCP(t, a, project, projectHandle)
	own := unique("own")
	agCreateMCPProxy(t, a.routeAPI, own)

	// A project proxy refuses every edit, its description's included.
	editable := map[string][]any{handle: {"description"}, projectHandle: {}}
	for _, h := range []string{handle, projectHandle} {
		doc := expect(t, a.do(http.MethodGet, "/mcp-proxies/"+h, nil), http.StatusOK)
		managed, _ := doc["status"].(map[string]any)["managed"].(map[string]any)
		require.NotNil(t, managed, "document: %v", doc)
		assert.Equal(t, "ai-gateway", managed["manager"])
		assert.Equal(t, "AI Gateway", managed["managerDisplayName"])
		assert.Equal(t, true, managed["managerActive"])
		assert.Equal(t, a.gateway.Name, managed["sourceLabel"])
		assert.Equal(t, editable[h], managed["editableFields"], h)
	}

	list := expect(t, a.do(http.MethodGet, "/mcp-proxies?project="+project, nil), http.StatusOK)
	managedOf := map[string]any{}
	for _, row := range list["list"].([]any) {
		r := row.(map[string]any)
		status, _ := r["status"].(map[string]any)
		managedOf[r["metadata"].(map[string]any)["name"].(string)] = status["managed"]
	}
	assert.NotNil(t, managedOf[handle])
	assert.NotNil(t, managedOf[projectHandle])
	assert.Nil(t, managedOf[own], "a proxy created here is not managed")
	assert.Contains(t, managedOf, own)
}

func TestImportedMCPProxyListRowCarriesGateways(t *testing.T) {
	a, handle := importedOrgMCP(t)

	list := expect(t, a.do(http.MethodGet, "/mcp-proxies", nil), http.StatusOK)

	var found bool
	for _, row := range list["list"].([]any) {
		r := row.(map[string]any)
		if r["metadata"].(map[string]any)["name"] != handle {
			continue
		}
		found = true
		status, _ := r["status"].(map[string]any)
		gateways, _ := status["gateways"].([]any)
		require.Len(t, gateways, 1, "row: %v", r)
		assert.Equal(t, a.gateway.Name, gateways[0].(map[string]any)["gatewayName"])
	}
	require.True(t, found)
}

// A project proxy a gateway created fronts the URL it was pushed with; the org route reports that upstream and its
// gateways, as it does for any URL proxy.
func TestImportedProjectMCPProxyOrgGetKeepsUpstream(t *testing.T) {
	a := newINTAPI(t)
	project, handle := unique("proj"), unique("tools")
	dbtest.EnsureProject(t, a.db, a.org, project)
	pushProjectMCP(t, a, project, handle)
	own := unique("own")
	agCreateMCPProxy(t, a.routeAPI, own)

	doc := expect(t, a.do(http.MethodGet, "/mcp-proxies/"+handle, nil), http.StatusOK)

	spec := doc["spec"].(map[string]any)
	upstream, _ := spec["upstream"].(map[string]any)
	require.NotNil(t, upstream, "document: %v", doc)
	assert.Equal(t, "https://1.1.1.1/mcp", upstream["url"])
	assert.Equal(t, []any{a.gateway.Name}, spec["gateways"])
}

func TestImportedMCPProxyDescriptionOnly(t *testing.T) {
	a, handle := importedOrgMCP(t)
	url := "/mcp-proxies/" + handle

	// The document as read, with a new description, is accepted and saves only the description.
	edit := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)
	edit["spec"].(map[string]any)["description"] = "Edited in Agent Control Plane"
	saved := expect(t, a.do(http.MethodPut, url, edit), http.StatusOK)
	assert.Equal(t, "Edited in Agent Control Plane", saved["spec"].(map[string]any)["description"])
	after := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)
	assert.Equal(t, "Edited in Agent Control Plane", after["spec"].(map[string]any)["description"])

	changed := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)
	changed["spec"].(map[string]any)["subscriptionPlans"] = []string{"gold"}
	body := expect(t, a.do(http.MethodPut, url, changed), http.StatusForbidden)
	assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
	assert.Equal(t, readOnlyMessage, body["reason"])
	assert.Equal(t, after, expect(t, a.do(http.MethodGet, url, nil), http.StatusOK), "a refused save changes nothing")
}

func TestImportedMCPProxyLockedFieldsAreRefused(t *testing.T) {
	a, handle := importedOrgMCP(t)
	url := "/mcp-proxies/" + handle
	before := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)

	for _, field := range []struct {
		key   string
		value any
	}{{"context", "/hijacked"}, {"version", "v9.9"}, {"displayName", "Hijacked"}, {"mcpServer", "another-server"}} {
		t.Run(field.key, func(t *testing.T) {
			edit := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)
			spec := edit["spec"].(map[string]any)
			spec["description"] = "Edited in Agent Control Plane"
			spec[field.key] = field.value

			body := expect(t, a.do(http.MethodPut, url, edit), http.StatusForbidden)

			assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
			assert.Equal(t, readOnlyMessage, body["reason"])
			assert.Equal(t, before, expect(t, a.do(http.MethodGet, url, nil), http.StatusOK), "a refused save changes nothing")
		})
	}
}

func TestImportedMCPProxyDeleteWhilePlacedIs409(t *testing.T) {
	a, handle := importedOrgMCP(t)
	url := "/mcp-proxies/" + handle
	before := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)

	body := expect(t, a.do(http.MethodDelete, url, nil), http.StatusConflict)

	assert.Equal(t, "ARTIFACT_DEPLOYED", body["code"])
	assert.Equal(t, deployedMessage, body["reason"])
	assert.Equal(t, before, expect(t, a.do(http.MethodGet, url, nil), http.StatusOK), "a refused delete changes nothing")
}

// A gateway that stopped running the proxy frees it, and deleting it tells that gateway nothing.
func TestImportedMCPProxyDeleteAfterRemovalSendsNoEvent(t *testing.T) {
	a, handle := importedOrgMCP(t)
	pushMCPIn(t, a, handle, "undeployed", time.Now().UTC().Truncate(time.Second))
	var before int64
	require.NoError(t, a.db.Table("mod_ai_gateway_gateway_events").Where("org_id = ?", a.org).Count(&before).Error)

	rec := a.do(http.MethodDelete, "/mcp-proxies/"+handle, nil)

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	var after int64
	require.NoError(t, a.db.Table("mod_ai_gateway_gateway_events").Where("org_id = ?", a.org).Count(&after).Error)
	assert.Equal(t, before, after, "the importing gateway gets no delete event")
}

// Once the core server is detached the proxy is the organization's. The first guarded call learns of the detach and
// drops the import's placement, so the edit that follows cannot send the proxy back to the gateway that created it.
func TestOrgMCPProxyUnlockedAfterServerDetach(t *testing.T) {
	a, handle := importedOrgMCP(t)
	status, deployments := gatewayRows(t, a)
	require.NotZero(t, status, "the gateway holds the import")
	require.NotZero(t, deployments)
	expect(t, a.raw(http.MethodPost, "/api/v2/mcp-servers/"+handle+"/detach", nil), http.StatusOK)

	doc := expect(t, a.do(http.MethodGet, "/mcp-proxies/"+handle, nil), http.StatusOK)
	st, _ := doc["status"].(map[string]any)
	assert.Nil(t, st["managed"], "a detached server's proxy is no longer managed")

	body := agMCPProxyBody(handle, []string{}...)
	body["spec"].(map[string]any)["description"] = "now ours"
	rec := a.do(http.MethodPut, "/mcp-proxies/"+handle, body)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	status, deployments = gatewayRows(t, a)
	assert.Zero(t, status, "no placement of the proxy is left on the importing gateway")
	assert.Zero(t, deployments, "nothing is deployed for the proxy on the importing gateway")
	var marks int64
	require.NoError(t, a.db.Table("mod_ai_gateway_imported_artifacts").Where("org_id = ?", a.org).Count(&marks).Error)
	assert.Zero(t, marks, "the import's marks are gone")
}

// eventsTo counts the events queued for the gateways.
func eventsTo(t *testing.T, a *intAPI, gateways ...*gwmodels.Gateway) map[string]int64 {
	t.Helper()
	counts := map[string]int64{}
	for _, g := range gateways {
		var n int64
		require.NoError(t, a.db.Table("mod_ai_gateway_gateway_events").
			Where("org_id = ? AND gateway_id = ?", a.org, g.UUID.String()).Count(&n).Error)
		counts[g.Name] = n
	}
	return counts
}

// A gateway that imported a proxy owns its copy: deleting the proxy tells neither it nor any other active gateway.
func TestImportedMCPProxyDeleteSendsNoEventToAnyGateway(t *testing.T) {
	a, handle := importedOrgMCP(t)
	other := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleBoth)
	pushMCPIn(t, a, handle, "undeployed", time.Now().UTC().Truncate(time.Second))
	before := eventsTo(t, a, a.gateway, other)

	rec := a.do(http.MethodDelete, "/mcp-proxies/"+handle, nil)

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, before, eventsTo(t, a, a.gateway, other), "no gateway is told to delete the imported proxy")
}

// After the server is detached the proxy is the organization's and goes with its server, but the gateway that created
// it still owns its own copy, so deleting the server and its proxy tells it nothing.
func TestOrgMCPProxyDeleteAfterDetachSendsNoEvent(t *testing.T) {
	for _, guardedEditFirst := range []bool{true, false} {
		name := "delete first"
		if guardedEditFirst {
			name = "guarded edit first"
		}
		t.Run(name, func(t *testing.T) {
			a, handle := importedOrgMCP(t)
			other := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleBoth)
			expect(t, a.raw(http.MethodPost, "/api/v2/mcp-servers/"+handle+"/detach", nil), http.StatusOK)
			if guardedEditFirst {
				body := agMCPProxyBody(handle, []string{}...)
				body["spec"].(map[string]any)["description"] = "now ours"
				expect(t, a.do(http.MethodPut, "/mcp-proxies/"+handle, body), http.StatusOK)
			}
			before := eventsTo(t, a, a.gateway, other)

			agDeleteServerAndProxy(t, a.routeAPI, handle)

			expect(t, a.do(http.MethodGet, "/mcp-proxies/"+handle, nil), http.StatusNotFound)
			assert.Equal(t, before, eventsTo(t, a, a.gateway, other), "no gateway is told to delete the former import")
		})
	}
}

// The control: a proxy created here, deleted with its server, is deleted on every active gateway, so the assertions
// above are not vacuous.
func TestMCPProxyCreatedHereDeleteTellsActiveGateways(t *testing.T) {
	a := newINTAPI(t)
	own := unique("own")
	agCreateMCPProxy(t, a.routeAPI, own)
	other := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleBoth)
	before := eventsTo(t, a, a.gateway, other)

	agDeleteServerAndProxy(t, a.routeAPI, own)

	expect(t, a.do(http.MethodGet, "/mcp-proxies/"+own, nil), http.StatusNotFound)
	after := eventsTo(t, a, a.gateway, other)
	assert.Greater(t, after[a.gateway.Name], before[a.gateway.Name])
	assert.Greater(t, after[other.Name], before[other.Name])
}
