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
