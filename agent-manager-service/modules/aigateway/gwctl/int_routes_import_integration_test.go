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
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

const importPath = "/artifacts/import-gateway-artifacts"

// importZip is an archive whose artifacts.json holds items.
func importZip(t *testing.T, items any) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("artifacts.json")
	require.NoError(t, err)
	require.NoError(t, json.NewEncoder(w).Encode(items))
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// importForm is a multipart body with the file field name holding content, and its content type.
func importForm(t *testing.T, name string, content []byte) (string, reqOpt) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if name != "" {
		fw, err := mw.CreateFormFile(name, "artifacts.zip")
		require.NoError(t, err)
		_, err = fw.Write(content)
		require.NoError(t, err)
	}
	require.NoError(t, mw.Close())
	return buf.String(), withHeader("Content-Type", mw.FormDataContentType())
}

func TestImportRouteUnsupportedKind(t *testing.T) {
	a := newINTAPI(t)
	now := time.Now().UTC().Truncate(time.Second)
	cfg, err := json.Marshal(map[string]any{"kind": "RestApi", "metadata": map[string]any{"name": unique("api")}})
	require.NoError(t, err)
	dpid := uuid.NewString()
	items := []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: gwsvc.ImportStatusDeployed, CreatedAt: now, UpdatedAt: now, DeployedAt: &now,
	}}
	body, ct := importForm(t, "artifacts", importZip(t, items))

	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)

	require.Equal(t, 1, resp.Total)
	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `kind "RestApi" is not supported by Agent Control Plane`, resp.Artifacts[dpid].Error)
	assert.Equal(t, gwsvc.ImportOrigin, resp.Artifacts[dpid].Origin)
}

func TestImportRouteNeedsKey(t *testing.T) {
	a := newINTAPI(t)
	body, ct := importForm(t, "artifacts", importZip(t, []any{}))
	assert.Equal(t, http.StatusUnauthorized, a.call(http.MethodPost, importPath, body, ct, intNoKey).Code)
	assert.Equal(t, http.StatusUnauthorized, a.call(http.MethodPost, importPath, body, ct, intKey("not-a-key")).Code)
}

func TestImportRouteBadArchive(t *testing.T) {
	a := newINTAPI(t)

	notZip, ct := importForm(t, "artifacts", []byte("plain text"))
	assert.Equal(t, http.StatusBadRequest, a.call(http.MethodPost, importPath, notZip, ct).Code, "a non-zip file")

	noField, ct := importForm(t, "", nil)
	assert.Equal(t, http.StatusBadRequest, a.call(http.MethodPost, importPath, noField, ct).Code, "no artifacts field")

	assert.Equal(t, http.StatusBadRequest, a.call(http.MethodPost, importPath, "not multipart").Code, "not a form")
}

func TestImportRouteTooLarge(t *testing.T) {
	a := newINTAPI(t)
	body, ct := importForm(t, "artifacts", []byte(strings.Repeat("x", 34<<20)))
	assert.Equal(t, http.StatusRequestEntityTooLarge, a.call(http.MethodPost, importPath, body, ct).Code)
}

func TestImportRouteTemplateIsManaged(t *testing.T) {
	a := newINTAPI(t)
	handle := unique("tpl")
	now := time.Now().UTC().Truncate(time.Second)
	cfg, err := json.Marshal(map[string]any{
		"kind": "LlmProviderTemplate", "metadata": map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "Gateway template",
			"metadata":    map[string]any{"endpointUrl": "https://llm.example.com"},
			"totalTokens": map[string]any{"location": "payload", "identifier": "$.usage.total"},
		},
	})
	require.NoError(t, err)
	dpid := uuid.NewString()
	items := []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: gwsvc.ImportStatusDeployed, CreatedAt: now, UpdatedAt: now,
	}}
	body, ct := importForm(t, "artifacts", importZip(t, items))

	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	core := "/api/v1/llm-provider-templates/" + handle
	doc := expect(t, a.raw(http.MethodGet, core, nil), http.StatusOK)
	status, _ := doc["status"].(map[string]any)
	managed, _ := status["managed"].(map[string]any)
	require.NotNil(t, managed, "document: %v", doc)
	assert.Equal(t, "ai-gateway", managed["manager"])
	assert.Equal(t, a.gateway.Name, managed["sourceLabel"])

	spec, _ := doc["spec"].(map[string]any)
	spec["displayName"] = "Renamed"
	locked := expect(t, a.raw(http.MethodPut, core, doc), http.StatusConflict)
	assert.Equal(t, "MANAGED_FIELD_LOCKED", locked["code"])
}

func TestImportRouteBuiltinTemplateAccepted(t *testing.T) {
	a := newINTAPI(t)
	now := time.Now().UTC().Truncate(time.Second)
	cfg, err := json.Marshal(map[string]any{
		"kind": "LlmProviderTemplate", "metadata": map[string]any{"name": "openai"},
		"spec": map[string]any{"displayName": "OpenAI"},
	})
	require.NoError(t, err)
	dpid := uuid.NewString()
	items := []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: gwsvc.ImportStatusDeployed, CreatedAt: now, UpdatedAt: now,
	}}
	body, ct := importForm(t, "artifacts", importZip(t, items))

	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Empty(t, resp.Artifacts[dpid].ID, "the core reports no id for a built-in clash")
}

// pushProvider pushes one deployed LlmProvider named handle, deployed at at, and returns its dpid and result.
func pushProvider(t *testing.T, a *intAPI, handle string, at time.Time) (string, gwsvc.ImportArtifactResult) {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": "LlmProvider",
		"metadata": map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "OpenAI on GW", "version": "v1.0", "context": "/openai", "template": "openai",
			"upstream": map[string]any{
				"url":  "https://api.openai.com/v1",
				"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "sk-pushed"},
			},
		},
	})
	require.NoError(t, err)
	dpid := uuid.NewString()
	items := []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: gwsvc.ImportStatusDeployed, CreatedAt: at, UpdatedAt: at, DeployedAt: &at,
	}}
	body, ct := importForm(t, "artifacts", importZip(t, items))
	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)
	require.Equal(t, 1, resp.Total)
	return dpid, resp.Artifacts[dpid]
}

func TestImportRouteImportsProvider(t *testing.T) {
	a := newINTAPI(t)
	handle := unique("openai")

	_, res := pushProvider(t, a, handle, time.Now().UTC().Add(-time.Hour).Truncate(time.Second))

	require.NotEmpty(t, res.ID, "%+v", res)
	require.Empty(t, res.Error)
	doc := expect(t, a.raw(http.MethodGet, "/api/v1/llm-providers/"+handle, nil), http.StatusOK)
	meta, _ := doc["metadata"].(map[string]any)
	assert.Equal(t, res.ID, meta["uid"], "the gateway records the core provider's id")
	status, _ := doc["status"].(map[string]any)
	managed, _ := status["managed"].(map[string]any)
	require.NotNil(t, managed, "document: %v", doc)
	assert.Equal(t, "ai-gateway", managed["manager"])
	assert.Equal(t, a.gateway.Name, managed["sourceLabel"])

	list := expectInto[intDeploymentsResponse](t, a.call(http.MethodGet, "/deployments", nil), http.StatusOK)
	for _, d := range list.Deployments {
		assert.NotEqual(t, res.ID, d.ArtifactID, "an import is never sent back to the gateway")
	}
}

func TestImportRouteReleasedProviderSaysReleased(t *testing.T) {
	a := newINTAPI(t)
	handle := unique("openai")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	_, res := pushProvider(t, a, handle, at)
	require.NotEmpty(t, res.ID, "%+v", res)
	expect(t, a.raw(http.MethodPost, "/api/v1/llm-providers/"+handle+"/release", nil), http.StatusOK)

	dpid, again := pushProvider(t, a, handle, at.Add(time.Minute))

	assert.Equal(t, gwsvc.ImportStatusFailed, again.Status, "dpid %s", dpid)
	assert.Equal(t, "released in Agent Control Plane; no longer imported", again.Error)
	var placements int64
	require.NoError(t, a.db.Raw(`SELECT COUNT(*) FROM mod_ai_gateway_artifact_deployments WHERE artifact_id = ? AND name = 'gateway-import'`,
		res.ID).Scan(&placements).Error)
	assert.Zero(t, placements, "no import placement is left")
}

// pushMCP pushes one deployed Mcp named handle, deployed at at, and returns its result.
func pushMCP(t *testing.T, a *intAPI, handle string, at time.Time) gwsvc.ImportArtifactResult {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": "Mcp",
		"metadata": map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "DeepWiki", "version": "v1.0", "context": "/deepwiki",
			"upstream": map[string]any{
				"url":  "https://1.1.1.1/mcp",
				"auth": map[string]any{"type": "api-key", "header": "X-Key", "value": "sk-pushed"},
			},
		},
	})
	require.NoError(t, err)
	dpid := uuid.NewString()
	items := []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: gwsvc.ImportStatusDeployed, CreatedAt: at, UpdatedAt: at, DeployedAt: &at,
	}}
	body, ct := importForm(t, "artifacts", importZip(t, items))
	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)
	require.Equal(t, 1, resp.Total)
	return resp.Artifacts[dpid]
}

func TestImportRouteOrgMCP(t *testing.T) {
	a := newINTAPI(t)
	handle := unique("deepwiki")

	res := pushMCP(t, a, handle, time.Now().UTC().Add(-time.Hour).Truncate(time.Second))

	require.NotEmpty(t, res.ID, "%+v", res)
	require.Empty(t, res.Error)
	doc := expect(t, a.raw(http.MethodGet, "/api/v1/mcp-servers/"+handle, nil), http.StatusOK)
	meta, _ := doc["metadata"].(map[string]any)
	assert.Equal(t, res.ID, meta["uid"], "the gateway records the core server's id")
	status, _ := doc["status"].(map[string]any)
	managed, _ := status["managed"].(map[string]any)
	require.NotNil(t, managed, "document: %v", doc)
	assert.Equal(t, "ai-gateway", managed["manager"])
	assert.Equal(t, a.gateway.Name, managed["sourceLabel"])

	proxy := expect(t, a.do(http.MethodGet, "/mcp-proxies/"+handle, nil), http.StatusOK)
	spec, _ := proxy["spec"].(map[string]any)
	assert.Equal(t, handle, spec["mcpServer"], "the proxy fronts the imported server")

	list := expectInto[intDeploymentsResponse](t, a.call(http.MethodGet, "/deployments", nil), http.StatusOK)
	for _, d := range list.Deployments {
		assert.NotEqual(t, res.ID, d.ArtifactID, "an import is never sent back to the gateway")
	}
}
