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

package gwctl_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

const importPath = "/artifacts/import-gateway-artifacts"

// importArchive is the zip a gateway pushes: artifacts.json holding items.
func importArchive(t *testing.T, items any) []byte {
	t.Helper()
	raw, err := json.Marshal(items)
	require.NoError(t, err)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("artifacts.json")
	require.NoError(t, err)
	_, err = w.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// gatewayArtifactItem is a deployed artifact of kind, named handle, with spec and, when given, annotations, as a
// gateway pushes it.
func gatewayArtifactItem(kind, handle string, spec, annotations map[string]any) map[string]any {
	now := time.Now().UTC().Format(time.RFC3339)
	meta := map[string]any{"name": handle}
	if annotations != nil {
		meta["annotations"] = annotations
	}
	return map[string]any{
		"dpid": uuid.NewString(),
		"configuration": map[string]any{
			"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kind, "metadata": meta, "spec": spec,
		},
		"status": "deployed", "createdAt": now, "updatedAt": now, "deployedAt": now,
	}
}

// importProviderItem is a deployed provider of the gemini template, as a gateway pushes it.
func importProviderItem(handle string) map[string]any {
	return gatewayArtifactItem("LlmProvider", handle, map[string]any{
		"displayName": "Gemini on GW", "version": "v1.0", "context": "/" + handle, "template": "gemini",
		"upstream": map[string]any{
			"url":  "https://generativelanguage.googleapis.com",
			"auth": map[string]any{"type": "api-key", "header": "x-goog-api-key", "value": "sk-secret"},
		},
	}, nil)
}

// importArtifact pushes item from the test's gateway and returns the id the gateway records for it.
func (a *intAPI) importArtifact(item map[string]any) string {
	a.t.Helper()
	dpid, _ := item["dpid"].(string)
	resp := expectInto[struct {
		Artifacts map[string]struct{ ID, Error string }
	}](a.t, intMultipart(a.t, a, importArchive(a.t, []any{item})), http.StatusOK)
	require.Empty(a.t, resp.Artifacts[dpid].Error)
	return resp.Artifacts[dpid].ID
}

// gatewayStatus is the status row of the artifact id on the test's gateway.
func (a *intAPI) gatewayStatus(id string) *gwmodels.DeploymentStatusRecord {
	a.t.Helper()
	row, err := gwrepo.NewDeploymentRepo(a.db).GetStatusRecord(context.Background(), gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: a.org, ArtifactUUID: uuid.MustParse(id)}, GatewayUUID: a.gateway.UUID,
	})
	require.NoError(a.t, err)
	require.NotNil(a.t, row)
	return row
}

// roundTrip reads path, lets edit change the document, and puts all of it back, as the console's edit pages do.
func (a *routeAPI) roundTrip(path string, edit func(doc map[string]any)) *httptest.ResponseRecorder {
	a.t.Helper()
	doc := expect(a.t, a.do(http.MethodGet, path, nil), http.StatusOK)
	edit(doc)
	return a.do(http.MethodPut, path, doc)
}

// intMultipart posts the multipart form a gateway sends, with archive as the artifacts file and a total field.
// A nil archive sends the form without the file.
func intMultipart(t *testing.T, a *intAPI, archive []byte, opts ...reqOpt) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	require.NoError(t, mw.WriteField("total", "1"))
	if archive != nil {
		part, err := mw.CreateFormFile("artifacts", "artifacts.zip")
		require.NoError(t, err)
		_, err = part.Write(archive)
		require.NoError(t, err)
	}
	require.NoError(t, mw.Close())
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/internal/v1"+importPath, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("api-key", a.token)
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	a.internal.ServeHTTP(rec, req)
	return rec
}

func TestINTImportNeedsKey(t *testing.T) {
	a := newINTAPI(t)
	archive := importArchive(t, []any{importProviderItem(unique("p"))})

	rec := intMultipart(t, a, archive, intNoKey)
	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	rec = intMultipart(t, a, archive, intKey("not-a-token"))
	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
}

func TestINTImportProvider(t *testing.T) {
	a := newINTAPI(t)
	item := importProviderItem("gemini-on-gw")
	dpid, _ := item["dpid"].(string)

	resp := expectInto[struct {
		Total, Success, Failed int
		Artifacts              map[string]struct{ ID, Status, Error string }
	}](t, intMultipart(t, a, importArchive(t, []any{item})), http.StatusOK)

	require.Equal(t, 1, resp.Total)
	require.Equal(t, 1, resp.Success, "response: %+v", resp)
	require.Zero(t, resp.Failed)
	res := resp.Artifacts[dpid]
	require.Empty(t, res.Error)
	_, err := uuid.Parse(res.ID)
	require.NoError(t, err, "artifact id %q", res.ID)

	got := expect(t, a.do(http.MethodGet, "/llm-providers/"+res.ID, nil), http.StatusOK)
	meta, _ := got["metadata"].(map[string]any)
	require.Equal(t, "gemini-on-gw", meta["name"], "provider: %v", got)
	require.Equal(t, res.ID, meta["uid"])
}

func TestINTImportMissingFile(t *testing.T) {
	a := newINTAPI(t)

	rec := intMultipart(t, a, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "The artifacts file is required")
}

func TestINTImportBadZip(t *testing.T) {
	a := newINTAPI(t)

	rec := intMultipart(t, a, []byte("this is not a zip"))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "Invalid artifacts archive")
}

// A body that isn't a multipart form is a 400 and one over the size limit a 413, so the gateway doesn't take either
// for a failure worth retrying.
func TestINTImportUnreadableBody(t *testing.T) {
	a := newINTAPI(t)
	archive := importArchive(t, []any{importProviderItem(unique("p"))})

	rec := intMultipart(t, a, archive, withHeader("Content-Type", "application/json"))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "Invalid multipart form")

	rec = intMultipart(t, a, bytes.Repeat([]byte{0}, 34<<20))
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "Artifacts body is too large")
}

// importSink keeps the audit events it is given.
type importSink struct {
	mu     sync.Mutex
	events []audit.Event
}

func (s *importSink) Name() string { return "import-test" }

func (s *importSink) Write(_ context.Context, events []audit.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, events...)
	return nil
}

func (s *importSink) find(action audit.Action) (audit.Event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.events {
		if e.Action == action {
			return e, true
		}
	}
	return audit.Event{}, false
}

func TestINTImportIsAudited(t *testing.T) {
	sink := &importSink{}
	a := newINTAPIAudited(t, sink)
	archive := importArchive(t, []any{importProviderItem(unique("p"))})

	require.Equal(t, http.StatusOK, intMultipart(t, a, archive).Code)

	var event audit.Event
	require.Eventually(t, func() bool {
		var ok bool
		event, ok = sink.find("ai-gateway:artifacts.import")
		return ok
	}, 5*time.Second, 20*time.Millisecond)
	require.EqualValues(t, 1, event.Details["artifactCount"])
	require.EqualValues(t, 0, event.Details["failedCount"])
	require.NotContains(t, event.Details, "configuration")
}

// A proxy a gateway created holds its project while the gateway runs it. Once the gateway removed it, deleting the
// proxy forgets it, and the project can be deleted.
func TestINTForgottenProxyReleasesItsProject(t *testing.T) {
	a := newINTAPI(t)
	project := unique("proj")
	dbtest.EnsureProject(t, a.db, a.org, project)
	a.importArtifact(importProviderItem("p1"))
	proxy := gatewayArtifactItem("LlmProxy", "x1", map[string]any{
		"displayName": "Proxy x1", "version": "v1.0", "context": "/x1", "provider": map[string]any{"id": "p1"},
	}, map[string]any{"gateway.api-platform.wso2.com/project-id": project})
	a.importArtifact(proxy)
	core := a.realCore()
	projectPath, proxyPath := "/api/v1/projects/"+project, llmProxiesPath(project)+"/x1"

	rec := core.raw(http.MethodDelete, projectPath, nil)
	require.Equal(t, http.StatusConflict, rec.Code, "the proxy holds the project: %s", rec.Body.String())
	rec = a.do(http.MethodDelete, proxyPath, nil)
	require.Equal(t, http.StatusConflict, rec.Code, "the gateway still runs the proxy: %s", rec.Body.String())

	proxy["status"] = "undeployed"
	a.importArtifact(proxy)
	rec = a.do(http.MethodDelete, proxyPath, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	rec = core.raw(http.MethodDelete, projectPath, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	var left int64
	require.NoError(t, a.db.Raw(`SELECT COUNT(*) FROM projects WHERE org_id = ? AND name = ?`, a.org, project).Scan(&left).Error)
	require.Zero(t, left, "the project is deleted")
}

// realCore serves a's organization with the core's platform repository on the test database, whose project delete
// runs the gateway's finalize hook.
func (a *intAPI) realCore() *routeAPI {
	a.t.Helper()
	h := apitestutils.MakeAppClientWithDeps(a.t, wiring.TestClients{
		PlatformRepository: repositories.NewPlatformRepo(a.db),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
	}, tokenFor(a.org))
	return &routeAPI{t: a.t, h: h, db: a.db, org: a.org, handle: a.handle}
}
