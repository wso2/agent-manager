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

package portalclient

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func entries(t *testing.T, archive []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	require.NoError(t, err)
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestBuildContentArchive(t *testing.T) {
	archive, err := BuildContentArchive(&Thumbnail{MediaType: "image/jpeg", Content: []byte("jpg")}, []byte("# Hi"))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"content/web/api-icon.jpg":   "jpg",
		"content/web/api-content.md": "# Hi",
	}, entries(t, archive))

	// A blank landing page is left out, as the portal would show it as an empty page.
	archive, err = BuildContentArchive(nil, []byte("  \n"))
	require.NoError(t, err)
	assert.Empty(t, entries(t, archive))

	_, err = BuildContentArchive(&Thumbnail{MediaType: "image/svg+xml", Content: []byte("<svg/>")}, nil)
	assert.ErrorIs(t, err, ErrUnsupportedThumbnail)
}

func TestPutContentReplacesTheListingsAssets(t *testing.T) {
	archive, err := BuildContentArchive(nil, []byte("# Hi"))
	require.NoError(t, err)
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPut, r.Method)
		assert.Equal(t, "/api-portal/api/v0.9/mcp-servers/deepwiki/assets", r.URL.Path)
		assert.Equal(t, testAuth, r.Header.Get("Authorization"))
		require.NoError(t, r.ParseMultipartForm(1<<20))
		f, header, err := r.FormFile("content")
		require.NoError(t, err)
		assert.Equal(t, "content.zip", header.Filename)
		got, _ := io.ReadAll(f)
		assert.Equal(t, archive, got)
		w.WriteHeader(http.StatusOK)
	})
	require.NoError(t, c.PutContent(context.Background(), target(srv), MCPServer, "deepwiki", archive))
}

func TestPutContentRefused(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	})
	err := c.PutContent(context.Background(), target(srv), MCPServer, "deepwiki", []byte("zip"))
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureRejected, portalErr.Failure)
}

func TestUpdateSendsDetailsAndStatus(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPut, r.Method)
		require.NoError(t, r.ParseMultipartForm(1<<20))
		meta, _, err := r.FormFile("metadata")
		require.NoError(t, err)
		raw, _ := io.ReadAll(meta)
		var envelope struct{ Spec map[string]any }
		require.NoError(t, yaml.Unmarshal(raw, &envelope))
		spec := envelope.Spec
		assert.Equal(t, "DEPRECATED", spec["status"])
		assert.Equal(t, "HIDDEN", spec["agentVisibility"])
		assert.Equal(t, []any{"docs"}, spec["tags"])
		_, hasLabels := spec["labels"]
		assert.False(t, hasLabels, "no labels means the key is absent, so the portal uses its default view")
		assert.Equal(t, map[string]any{"businessOwner": "Ann", "technicalOwnerEmail": "dev@example.com"}, spec["businessInformation"])
		_, _, err = r.FormFile("definition")
		assert.ErrorIs(t, err, http.ErrMissingFile, "no definition is sent when the listing has none")
		w.WriteHeader(http.StatusOK)
	})
	err := c.Update(context.Background(), target(srv), MCPServer, Listing{
		Handle: "deepwiki", DisplayName: "DeepWiki", Version: "v1", ProductionURL: "https://gw/mcp",
		Status: "DEPRECATED", AgentVisibility: "HIDDEN", Tags: []string{"docs"},
		Owners: Owners{BusinessOwner: "Ann", TechnicalOwnerEmail: "dev@example.com"},
	})
	require.NoError(t, err)
}

func TestLabelsAreSentWhenSet(t *testing.T) {
	body, _, err := buildMultipart(MCPServer, Listing{Handle: "x", Labels: []string{"partners"}})
	require.NoError(t, err)
	assert.Contains(t, string(body), "labels:\n        - partners")
}
