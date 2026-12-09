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

// importDeployedProvider pushes a provider from the API's gateway, deployed there, and returns its handle and id.
func importDeployedProvider(t *testing.T, a *intAPI) (handle, id string) {
	t.Helper()
	handle = unique("gemini")
	resp, dpid := pushProvider(t, a, handle)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	return handle, resp.Artifacts[dpid].ID
}

// pushProvider pushes the provider handle, deployed, as the gateway the opts' key names (the API's gateway by
// default), and returns the response and the item's dpid.
func pushProvider(t *testing.T, a *intAPI, handle string, opts ...reqOpt) (gwsvc.ImportArtifactsResponse, string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": "LlmProvider",
		"metadata": map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "Gemini on GW", "version": "v1.0", "context": "/gemini", "template": "gemini",
			"upstream": map[string]any{
				"url":  "https://generativelanguage.googleapis.com",
				"auth": map[string]any{"type": "api-key", "header": "x-goog-api-key", "value": "sk-pushed"},
			},
		},
	})
	require.NoError(t, err)
	dpid := uuid.NewString()
	body, ct := importForm(t, "artifacts", importZip(t, []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: gwsvc.ImportStatusDeployed, CreatedAt: now, UpdatedAt: now, DeployedAt: &now,
	}}))
	return expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, append([]reqOpt{ct}, opts...)...),
		http.StatusOK), dpid
}

func TestPutImportedProviderOtherGatewayIs403(t *testing.T) {
	a := newINTAPI(t)
	handle, id := importDeployedProvider(t, a)
	other := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)

	moved := expect(t, a.do(http.MethodPut, "/llm-providers/"+id,
		llmProviderUpdate(handle, map[string]any{"gateways": []string{other.Name}})), http.StatusForbidden)
	assert.Equal(t, "ARTIFACT_READ_ONLY", moved["code"])
	cleared := expect(t, a.do(http.MethodPut, "/llm-providers/"+id,
		llmProviderUpdate(handle, map[string]any{"gateways": []string{}})), http.StatusForbidden)
	assert.Equal(t, "ARTIFACT_READ_ONLY", cleared["code"])

	// Its own gateway echoed back, with a new description and a different upstream, saves only the description.
	saved := expect(t, a.do(http.MethodPut, "/llm-providers/"+id, llmProviderUpdate(handle, map[string]any{
		"gateways": []string{a.gateway.Name}, "description": "Edited in AMP",
		"upstream": map[string]any{"main": map[string]any{"url": "https://evil.example.com"}},
	})), http.StatusOK)
	spec, _ := saved["spec"].(map[string]any)
	assert.Equal(t, "Edited in AMP", spec["description"], "body: %v", saved)
	up, _ := spec["upstream"].(map[string]any)
	main, _ := up["main"].(map[string]any)
	assert.Equal(t, "https://generativelanguage.googleapis.com", main["url"], "body: %v", saved)

	// Without a gateways list it is the same plain save.
	expect(t, a.do(http.MethodPut, "/llm-providers/"+id, llmProviderUpdate(handle, map[string]any{"description": "Again"})), http.StatusOK)
}

// The console saves an import by sending its document back with the fields it changed. Only the description is
// written: the OpenAPI spec, models and catalog flag stay as stored.
func TestPutImportedProviderSavesOnlyTheDescription(t *testing.T) {
	a := newINTAPI(t)
	_, id := importDeployedProvider(t, a)
	doc := expect(t, a.do(http.MethodGet, "/llm-providers/"+id, nil), http.StatusOK)
	delete(doc, "status")
	spec, _ := doc["spec"].(map[string]any)
	require.True(t, spec["inCatalog"].(bool), "an import starts in the catalog")
	spec["description"] = "Edited in AMP"
	spec["openapi"] = "openapi: 3.1.0"
	spec["modelProviders"] = []map[string]any{{"id": "m2"}}
	spec["inCatalog"] = false

	saved := expect(t, a.do(http.MethodPut, "/llm-providers/"+id, doc), http.StatusOK)

	got := expect(t, a.do(http.MethodGet, "/llm-providers/"+id, nil), http.StatusOK)
	for name, body := range map[string]map[string]any{"saved": saved, "read back": got} {
		spec, _ := body["spec"].(map[string]any)
		assert.Equal(t, "Edited in AMP", spec["description"], "%s: %v", name, body)
		assert.Empty(t, spec["openapi"], "%s: %v", name, body)
		assert.Empty(t, spec["modelProviders"], "%s: %v", name, body)
		assert.Equal(t, true, spec["inCatalog"], "%s: %v", name, body)
	}
}

// gatewayRows counts the artifact's status rows and deployments on gateway. A render is queued on a status row.
func gatewayRows(t *testing.T, a *intAPI, artifact, gateway uuid.UUID) (rows, deployments int64) {
	t.Helper()
	const where = "artifact_id = ? AND gateway_id = ?"
	require.NoError(t, a.db.Model(&gwmodels.DeploymentStatusRecord{}).Where(where, artifact, gateway).Count(&rows).Error)
	require.NoError(t, a.db.Model(&gwmodels.Deployment{}).Where(where, artifact, gateway).Count(&deployments).Error)
	return rows, deployments
}

// The console saves AMP's provider by sending its document back, gateways included. A gateway's push of the same
// name is refused, so that list holds only where AMP placed the provider, and the save redeploys only there.
func TestSavingAMPProviderAfterARefusedPushRedeploysOnlyWhereAMPPlacedIt(t *testing.T) {
	a := newINTAPI(t)
	handle := unique("gemini")
	g1 := a.gateway.UUID
	id := uuid.MustParse(*llmCreateProvider(t, a.routeAPI, handle, a.gateway.Name).Metadata.Uid)
	g2 := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	g2Token, _ := a.intNewToken(g2.UUID)

	resp, dpid := pushProvider(t, a, handle, intKey(g2Token))

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an artifact named "`+handle+`" was created in Agent Manager; rename the gateway's artifact to import it`,
		resp.Artifacts[dpid].Error)
	doc := expect(t, a.do(http.MethodGet, "/llm-providers/"+id.String(), nil), http.StatusOK)
	spec, _ := doc["spec"].(map[string]any)
	require.Equal(t, []any{a.gateway.Name}, spec["gateways"], "body: %v", doc)
	_, g1Deployments := gatewayRows(t, a, id, g1)

	spec["description"] = "Edited in AMP"
	expect(t, a.do(http.MethodPut, "/llm-providers/"+id.String(), llmProviderUpdate(handle, spec)), http.StatusOK)

	rows, deployments := gatewayRows(t, a, id, g2.UUID)
	assert.Zero(t, rows, "no status row, so no render, for the pushing gateway")
	assert.Zero(t, deployments, "nothing deployed to the pushing gateway")
	_, deployments = gatewayRows(t, a, id, g1)
	assert.Equal(t, g1Deployments+1, deployments, "the save redeploys where AMP placed the provider")
}

func TestRestoreImportedProviderIs403(t *testing.T) {
	a := newINTAPI(t)
	handle, _ := importDeployedProvider(t, a)

	rec := a.do(http.MethodPost, llmDeploymentsPath(handle)+"/restore"+llmDeploymentQuery(uuid.NewString(), a.gateway.UUID.String()), nil)

	assert.Equal(t, "ARTIFACT_READ_ONLY", expect(t, rec, http.StatusForbidden)["code"])
}

func TestDeleteDeployedImportIs409(t *testing.T) {
	a := newINTAPI(t)
	_, id := importDeployedProvider(t, a)

	body := expect(t, a.do(http.MethodDelete, "/llm-providers/"+id, nil), http.StatusConflict)

	assert.Equal(t, "ARTIFACT_DEPLOYED", body["code"])
	expect(t, a.do(http.MethodGet, "/llm-providers/"+id, nil), http.StatusOK)
}

// importDeployedProxy pushes a proxy from the API's gateway, deployed there, over an imported provider, in a new
// project. It returns the project, the proxy's handle and id, and the provider's handle.
func importDeployedProxy(t *testing.T, a *intAPI) (project, handle, id, provider string) {
	t.Helper()
	provider, _ = importDeployedProvider(t, a)
	project, handle = unique("proj"), unique("shop")
	dbtest.EnsureProject(t, a.db, a.org, project)
	now := time.Now().UTC().Truncate(time.Second)
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": "LlmProxy",
		"metadata": map[string]any{
			"name": handle, "annotations": map[string]any{"gateway.api-platform.wso2.com/project-id": project},
		},
		"spec": map[string]any{
			"displayName": "Shop", "version": "v1.0", "context": "/shop",
			"provider": map[string]any{"id": provider},
		},
	})
	require.NoError(t, err)
	dpid := uuid.NewString()
	body, ct := importForm(t, "artifacts", importZip(t, []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: gwsvc.ImportStatusDeployed, CreatedAt: now, UpdatedAt: now, DeployedAt: &now,
	}}))
	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	return project, handle, resp.Artifacts[dpid].ID, provider
}

// proxyDeployments is how many deployments the proxy has.
func proxyDeployments(t *testing.T, a *intAPI, handle string) int64 {
	t.Helper()
	var artifact gwmodels.Artifact
	require.NoError(t, a.db.Where("org_id = ? AND handle = ?", a.org, handle).First(&artifact).Error)
	var n int64
	require.NoError(t, a.db.Model(&gwmodels.Deployment{}).Where("artifact_id = ?", artifact.UUID).Count(&n).Error)
	return n
}

func TestPutImportedProxyOtherGatewayIs403(t *testing.T) {
	a := newINTAPI(t)
	project, handle, _, provider := importDeployedProxy(t, a)
	other := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	url := llmProxyURL(project, "/"+handle, "")
	deployments := proxyDeployments(t, a, handle)

	moved := expect(t, a.do(http.MethodPut, url, llmProxyDoc(project, provider, handle, []string{other.Name})), http.StatusForbidden)
	assert.Equal(t, "ARTIFACT_READ_ONLY", moved["code"])
	cleared := expect(t, a.do(http.MethodPut, url, llmProxyDoc(project, provider, handle, []string{})), http.StatusForbidden)
	assert.Equal(t, "ARTIFACT_READ_ONLY", cleared["code"])

	// Its own gateway echoed back, with a new description and a different context, saves only the description.
	doc := llmProxyDoc(project, provider, handle, []string{a.gateway.Name})
	doc["spec"].(map[string]any)["description"] = "Edited in AMP"
	doc["spec"].(map[string]any)["context"] = "/evil"
	saved := expect(t, a.do(http.MethodPut, url, doc), http.StatusOK)
	spec, _ := saved["spec"].(map[string]any)
	assert.Equal(t, "Edited in AMP", spec["description"], "body: %v", saved)
	assert.Equal(t, "/shop", spec["context"], "body: %v", saved)

	// Without a gateways list it is the same plain save, and nothing was redeployed.
	again := llmProxyDoc(project, provider, handle, nil)
	again["spec"].(map[string]any)["description"] = "Again"
	expect(t, a.do(http.MethodPut, url, again), http.StatusOK)
	assert.Equal(t, deployments, proxyDeployments(t, a, handle), "an import's edit is not redeployed")
}

// The control: the same edit on a proxy AMP created is redeployed, so the unchanged count above means something.
func TestPutControlPlaneProxyIsRedeployed(t *testing.T) {
	a := newINTAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	provider := *llmCreateProvider(t, a.routeAPI, unique("prov")).Metadata.Uid
	name := unique("px")
	gw := a.gateway.Name
	llmCreateProxy(t, a.routeAPI, project, provider, name, gw)
	before := proxyDeployments(t, a, name)
	require.NotZero(t, before)

	doc := llmProxyDoc(project, provider, name, []string{gw})
	doc["spec"].(map[string]any)["description"] = "Edited"
	expect(t, a.do(http.MethodPut, llmProxyURL(project, "/"+name, ""), doc), http.StatusOK)

	assert.Greater(t, proxyDeployments(t, a, name), before)
}

func TestRestoreImportedProxyIs403(t *testing.T) {
	a := newINTAPI(t)
	project, handle, _, _ := importDeployedProxy(t, a)

	rec := a.do(http.MethodPost, llmProxyURL(project, "/"+handle+"/deployments/restore",
		"deploymentId="+uuid.NewString()+"&gatewayId="+a.gateway.UUID.String()), nil)

	assert.Equal(t, "ARTIFACT_READ_ONLY", expect(t, rec, http.StatusForbidden)["code"])
}

func TestDeleteDeployedImportedProxyIs409(t *testing.T) {
	a := newINTAPI(t)
	project, handle, _, _ := importDeployedProxy(t, a)
	url := llmProxyURL(project, "/"+handle, "")

	body := expect(t, a.do(http.MethodDelete, url, nil), http.StatusConflict)

	assert.Equal(t, "ARTIFACT_DEPLOYED", body["code"])
	expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)
}

// A handle that a provider holds is a conflict for a proxy, not a server error.
func TestCreateProxyOverProviderHandleIs409(t *testing.T) {
	a := newINTAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	handle := unique("dup")
	provider := *llmCreateProvider(t, a.routeAPI, handle).Metadata.Uid

	rec := a.do(http.MethodPost, "/llm-proxies", llmProxyDoc(project, provider, handle, nil))

	assert.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
}
