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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

// importDeployedMCP pushes an MCP proxy from the API's gateway, deployed there, and returns its handle.
func importDeployedMCP(t *testing.T, a *intAPI) string {
	t.Helper()
	handle := unique("github")
	now := time.Now().UTC().Truncate(time.Second)
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": "Mcp",
		"metadata": map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "GitHub Tools", "version": "v1.0", "context": "/github", "specVersions": []string{"2025-06-18"},
			"upstream": map[string]any{
				"url":  agPublicURL,
				"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "ghp-pushed"},
			},
		},
	})
	require.NoError(t, err)
	dpid := uuid.NewString()
	body, ct := importForm(t, "artifacts", importZip(t, []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: gwsvc.ImportStatusDeployed, CreatedAt: now, UpdatedAt: now, DeployedAt: &now,
	}}))
	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	return handle
}

// mcpDeployments is how many deployments the organization's artifacts have.
func mcpDeployments(t *testing.T, a *intAPI) int64 {
	t.Helper()
	var n int64
	require.NoError(t, a.db.Model(&gwmodels.Deployment{}).Where("org_id = ?", a.org).Count(&n).Error)
	return n
}

func TestPutImportedMCPKeepsEndpointsAndRefusesPlans(t *testing.T) {
	a := newINTAPI(t)
	handle := importDeployedMCP(t, a)
	url := "/mcp-proxies/" + handle
	deployments := mcpDeployments(t, a)

	doc := agMCPProxyBody(handle, a.gateway.UUID.String())
	spec := doc["spec"].(map[string]any)
	spec["description"] = "Edited in AMP"
	spec["context"] = "/evil"
	spec["endpoints"].([]any)[0].(map[string]any)["upstream"] = map[string]any{"main": map[string]any{
		"url": "https://8.8.8.8/evil", "auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "***REDACTED***"},
	}}
	saved := expectInto[gwspec.McpProxyDocument](t, a.do(http.MethodPut, url, doc), http.StatusOK)
	assert.Equal(t, "Edited in AMP", *saved.Spec.Description)
	got := expectInto[gwspec.McpProxyDocument](t, a.do(http.MethodGet, url, nil), http.StatusOK)
	require.Len(t, got.Spec.Endpoints, 1)
	assert.Equal(t, agPublicURL, *got.Spec.Endpoints[0].Upstream.Main.Url, "the endpoint is the gateway's")
	assert.Equal(t, "/github", *got.Spec.Context)
	assert.Equal(t, deployments, mcpDeployments(t, a), "an import's edit is not redeployed")

	spec["subscriptionPlans"] = []string{"gold"}
	refused := expect(t, a.do(http.MethodPut, url, doc), http.StatusForbidden)
	assert.Equal(t, "ARTIFACT_READ_ONLY", refused["code"])
	spec["subscriptionPlans"] = []string{}
	expect(t, a.do(http.MethodPut, url, doc), http.StatusOK)
}

// The control: the same edit on a proxy AMP created is redeployed, so the unchanged count above means something.
func TestPutControlPlaneMCPIsRedeployed(t *testing.T) {
	a := newINTAPI(t)
	handle := unique("weather")
	expect(t, a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody(handle, a.gateway.UUID.String())), http.StatusCreated)
	before := mcpDeployments(t, a)
	require.NotZero(t, before)

	doc := agMCPProxyBody(handle, a.gateway.UUID.String())
	doc["spec"].(map[string]any)["description"] = "Edited"
	expect(t, a.do(http.MethodPut, "/mcp-proxies/"+handle, doc), http.StatusOK)

	assert.Greater(t, mcpDeployments(t, a), before)
}

func TestDeleteDeployedImportedMCPIs409(t *testing.T) {
	a := newINTAPI(t)
	handle := importDeployedMCP(t, a)

	body := expect(t, a.do(http.MethodDelete, "/mcp-proxies/"+handle, nil), http.StatusConflict)

	assert.Equal(t, "ARTIFACT_DEPLOYED", body["code"])
	expect(t, a.do(http.MethodGet, "/mcp-proxies/"+handle, nil), http.StatusOK)
}

func TestListImportedMCPReportsItsGateway(t *testing.T) {
	a := newINTAPI(t)
	handle := importDeployedMCP(t, a)

	page := expectInto[gwspec.MCPProxyListResponse](t, a.do(http.MethodGet, "/mcp-proxies", nil), http.StatusOK)

	var row *gwspec.McpProxyDocument
	for i := range page.List {
		if page.List[i].Metadata.Name == handle {
			row = &page.List[i]
		}
	}
	require.NotNil(t, row, "the import is listed")
	require.NotNil(t, row.Status)
	require.Len(t, row.Status.Gateways, 1)
	assert.Equal(t, a.gateway.UUID.String(), row.Status.Gateways[0].GatewayId)
	require.NotNil(t, row.Status.ReadOnly)
	assert.True(t, *row.Status.ReadOnly)
}

func TestScopeOnImportedMCPIs403(t *testing.T) {
	a := newINTAPI(t)
	handle := importDeployedMCP(t, a)
	base := "/mcp-proxies/" + handle + "/scopes"

	for _, rec := range []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"create", http.MethodPost, base, agScopeDoc("read", nil)},
		{"update", http.MethodPut, base + "/read", agScopeDoc("read", map[string]any{"description": "d"})},
		{"delete", http.MethodDelete, base + "/read", nil},
	} {
		t.Run(rec.name, func(t *testing.T) {
			body := expect(t, a.do(rec.method, rec.path, rec.body), http.StatusForbidden)
			assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
		})
	}
}

// The control: the same scope create on a proxy AMP created is accepted.
func TestScopeOnControlPlaneMCPIsAccepted(t *testing.T) {
	a := newINTAPI(t)
	handle := unique("weather")
	expect(t, a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody(handle, a.gateway.UUID.String())), http.StatusCreated)

	expect(t, a.do(http.MethodPost, "/mcp-proxies/"+handle+"/scopes", agScopeDoc("read", nil)), http.StatusCreated)
}

// A handle that a provider holds is a conflict for an MCP proxy, not a server error.
func TestCreateMCPOverProviderHandleIs409(t *testing.T) {
	a, gateway := agSetup(t)
	handle := unique("dup")
	llmCreateProvider(t, a, handle)

	rec := a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody(handle, gateway.UUID.String()))

	assert.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
}
