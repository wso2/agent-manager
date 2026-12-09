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

func TestImportRouteImportsProvider(t *testing.T) {
	a := newINTAPI(t)
	now := time.Now().UTC().Truncate(time.Second)
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": "LlmProvider",
		"metadata": map[string]any{"name": unique("gemini")},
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
	items := []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: gwsvc.ImportStatusDeployed, CreatedAt: now, UpdatedAt: now, DeployedAt: &now,
	}}
	body, ct := importForm(t, "artifacts", importZip(t, items))

	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)

	require.Equal(t, 1, resp.Total)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	id := resp.Artifacts[dpid].ID
	require.NotEmpty(t, id, "%+v", resp.Artifacts[dpid])
	got := expect(t, a.do(http.MethodGet, "/llm-providers/"+id, nil), http.StatusOK)
	status, _ := got["status"].(map[string]any)
	assert.Equal(t, true, status["readOnly"], "body: %v", got)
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
