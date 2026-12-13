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

package aihub

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
)

// publishingWorld serves the publishing routes over the real service and database, with
// the MCP proxy deepwiki and a portal that keeps what it is sent.
type publishingWorld struct {
	mux     *http.ServeMux
	portal  *Portal
	catalog *stubCatalog
	listed  map[string]portalclient.Listing
	content map[string][]byte
}

func newPublishingWorld(t *testing.T) *publishingWorld {
	t.Helper()
	portals := NewPortalRepository(db.GetDB())
	w := &publishingWorld{
		mux:     http.NewServeMux(),
		portal:  newTestPortal(t, portals, testPortalOU, "routes-"+uuid.NewString()[:8]),
		listed:  map[string]portalclient.Listing{},
		content: map[string][]byte{},
		catalog: &stubCatalog{proxy: &mcpcatalogv1.Proxy{
			ID: uuid.NewString(), Handle: "deepwiki", Name: "DeepWiki", Version: "v1",
			URL:               "https://gw.example.com/deepwiki/mcp",
			Tools:             []map[string]any{{"name": "read_wiki"}, {"name": "ask"}},
			SubscriptionPlans: []string{"gold"},
		}},
	}
	t.Cleanup(func() {
		_, err := portals.Delete(context.Background(), testPortalOU, w.portal.ID, nil)
		assert.NoError(t, err)
	})
	client := &PortalClientMock{
		ExistsFunc: func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, handle string) (bool, error) {
			_, ok := w.listed[handle]
			return ok, nil
		},
		CreateFunc: func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, l portalclient.Listing) error {
			w.listed[l.Handle] = l
			return nil
		},
		UpdateFunc: func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, l portalclient.Listing) error {
			w.listed[l.Handle] = l
			return nil
		},
		DeleteFunc: func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, handle string) error {
			delete(w.listed, handle)
			return nil
		},
		PutContentFunc: func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, handle string, archive []byte) error {
			w.content[handle] = archive
			return nil
		},
		FindPlansFunc: func(context.Context, portalclient.Target, []string) (map[string]portalclient.Plan, error) {
			return map[string]portalclient.Plan{"gold": {Handle: "gold", DisplayName: "Gold"}}, nil
		},
		CreatePlansFunc: func(context.Context, portalclient.Target, []portalclient.Plan) error { return nil },
		UpdatePlansFunc: func(context.Context, portalclient.Target, []portalclient.Plan) error { return nil },
	}
	svc := NewPublishingService(portals, NewPublicationRepository(db.GetDB()),
		func() (mcpcatalogv1.Catalog, bool) { return w.catalog, true }, stubCredentials{}, client, discardLogger())
	svc.(*publishingService).SetPlans(func(context.Context, string, []string) (map[string]ListingPlan, error) {
		return map[string]ListingPlan{"gold": {Handle: "gold", Name: "Gold", Usable: true}}, nil
	})
	RegisterMCPRoutes(muxRouter{w.mux}, NewMCPController(svc))
	return w
}

// call sends body to a route below the proxy's listing on the portal and checks the status.
func (w *publishingWorld) call(t *testing.T, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	return w.send(t, httptest.NewRequest(method, "/api-portals/"+w.portal.Handle+"/mcp-proxies/deepwiki"+path, strings.NewReader(body)), want)
}

func (w *publishingWorld) send(t *testing.T, r *http.Request, want int) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, r)
	require.Equal(t, want, rec.Code, "%s %s: %s", r.Method, r.URL.Path, rec.Body.String())
	return rec
}

func (w *publishingWorld) thumbnail(t *testing.T, part string, data []byte, want int) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	file, err := mw.CreateFormFile(part, "icon.png")
	require.NoError(t, err)
	_, err = file.Write(data)
	require.NoError(t, err)
	require.NoError(t, mw.Close())
	r := httptest.NewRequest(http.MethodPut, "/api-portals/"+w.portal.Handle+"/mcp-proxies/deepwiki/draft/thumbnail", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	w.send(t, r, want)
}

const wholeDraft = `{"displayName":"DeepWiki","version":"v1","description":"Docs","sandboxUrl":"https://sandbox.example.com/mcp",
	"tags":["docs"],"labels":["partners"],"agentVisibility":"HIDDEN","subscriptionPlanIds":["gold"],
	"owners":{"businessOwner":"Ann","businessOwnerEmail":"ann@example.com"}}`

// A listing's life through the API: drafted, given content, published, changed, published
// again, deprecated and taken down.
func TestPublishingRoutesLifecycle(t *testing.T) {
	w := newPublishingWorld(t)
	w.call(t, http.MethodGet, "/draft", "", http.StatusNotFound)
	w.call(t, http.MethodGet, "/publication", "", http.StatusNotFound)
	w.call(t, http.MethodPost, "/publish", "", http.StatusNotFound)
	w.call(t, http.MethodPost, "/unpublish", "", http.StatusConflict)
	w.call(t, http.MethodPost, "/deprecate", "", http.StatusConflict)

	draft := decodeBody(t, w.call(t, http.MethodPut, "/draft", wholeDraft, http.StatusOK))
	assert.Equal(t, "https://gw.example.com/deepwiki/mcp", draft["productionUrl"], "a new draft starts with the gateway URL")
	assert.Equal(t, map[string]any{"tools": 2.0, "resources": 0.0, "prompts": 0.0}, draft["definition"])
	assert.Equal(t, "HIDDEN", draft["agentVisibility"])

	// The definition, and what it was last synced with. Large numbers stay as written.
	const big = `{"tools":[{"name":"ask","inputSchema":{"maximum":9223372036854775807}}],"resources":[],"prompts":[]}`
	w.call(t, http.MethodPut, "/draft/definition", big, http.StatusNoContent)
	assert.Contains(t, w.call(t, http.MethodGet, "/draft/definition", "", http.StatusOK).Body.String(), "9223372036854775807")
	w.call(t, http.MethodPut, "/draft/synced-definition", twoTools, http.StatusNoContent)
	assert.JSONEq(t, twoTools, w.call(t, http.MethodGet, "/draft/synced-definition", "", http.StatusOK).Body.String())

	// Its content.
	w.call(t, http.MethodGet, "/draft/thumbnail", "", http.StatusNotFound)
	w.thumbnail(t, "file", pngBytes, http.StatusNoContent)
	w.call(t, http.MethodPut, "/draft/landing-page", "# DeepWiki", http.StatusNoContent)
	thumb := w.call(t, http.MethodGet, "/draft/thumbnail", "", http.StatusOK)
	assert.Equal(t, "image/png", thumb.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", thumb.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, pngBytes, thumb.Body.Bytes())

	// Published for the first time, then found on the portal and in the API.
	published := w.call(t, http.MethodPost, "/publish", "", http.StatusCreated)
	assert.Equal(t, "/api/v1/api-portals/"+w.portal.Handle+"/mcp-proxies/deepwiki/publication", published.Header().Get("Location"))
	first := decodeBody(t, published)
	assert.Equal(t, StatusPublished, first["status"])
	assert.Equal(t, []string{"partners"}, w.listed["deepwiki"].Labels)
	assert.Equal(t, []string{"gold"}, w.listed["deepwiki"].SubscriptionPlans, "the listing names the plans it offers")
	assert.Contains(t, string(w.listed["deepwiki"].Definition), "9223372036854775807")
	assert.Equal(t, "# DeepWiki", zipEntries(t, w.content["deepwiki"])["content/web/api-content.md"])
	w.call(t, http.MethodGet, "/draft", "", http.StatusNotFound)
	w.call(t, http.MethodGet, "/publication", "", http.StatusOK)
	assert.Contains(t, w.call(t, http.MethodGet, "/publication/definition", "", http.StatusOK).Body.String(), "ask")
	assert.JSONEq(t, twoTools, w.call(t, http.MethodGet, "/publication/synced-definition", "", http.StatusOK).Body.String())
	w.call(t, http.MethodGet, "/publication/thumbnail", "", http.StatusOK)
	page := w.call(t, http.MethodGet, "/publication/landing-page", "", http.StatusOK)
	assert.Equal(t, "text/markdown; charset=utf-8", page.Header().Get("Content-Type"))

	// A second draft without labels: the portal is told to use its default view.
	w.call(t, http.MethodPut, "/draft", `{"displayName":"DeepWiki 2","version":"v2"}`, http.StatusOK)
	w.catalog.proxy.Tools = []map[string]any{{"name": "read_wiki"}, {"name": "ask"}, {"name": "search"}}
	refreshed := decodeBody(t, w.call(t, http.MethodPut, "/draft", `{"displayName":"DeepWiki 2","version":"v2","refreshDefinition":true}`, http.StatusOK))
	assert.Equal(t, 3.0, refreshed["definition"].(map[string]any)["tools"], "a refresh takes the server's current tools")
	w.call(t, http.MethodPut, "/draft/landing-page", "x", http.StatusNoContent)
	w.call(t, http.MethodGet, "/draft/landing-page", "", http.StatusOK)
	w.call(t, http.MethodDelete, "/draft/landing-page", "", http.StatusNoContent)
	w.call(t, http.MethodDelete, "/draft/thumbnail", "", http.StatusNoContent)
	rec := w.send(t, httptest.NewRequest(http.MethodGet, "/mcp-proxies/deepwiki/publications", nil), http.StatusOK)
	list := decodeBody(t, rec)
	assert.EqualValues(t, 1, list["count"])
	assert.Equal(t, "https://gw.example.com/deepwiki/mcp", list["gatewayUrl"])
	second := decodeBody(t, w.call(t, http.MethodPost, "/publish", "", http.StatusOK))
	assert.Equal(t, "DeepWiki 2", second["displayName"])
	assert.Equal(t, []string{defaultView}, w.listed["deepwiki"].Labels)

	deprecated := decodeBody(t, w.call(t, http.MethodPost, "/deprecate", "", http.StatusOK))
	assert.Equal(t, StatusDeprecated, deprecated["status"])
	w.call(t, http.MethodPost, "/deprecate", "", http.StatusConflict)

	w.call(t, http.MethodPost, "/unpublish", "", http.StatusNoContent)
	assert.Empty(t, w.listed)
	w.call(t, http.MethodGet, "/draft", "", http.StatusOK)
}

func TestPublishingRoutesRefuseBadBodies(t *testing.T) {
	w := newPublishingWorld(t)
	w.call(t, http.MethodPut, "/draft", `{`, http.StatusBadRequest)
	w.call(t, http.MethodPut, "/draft", `{"description":"`+strings.Repeat("x", maxDraftRequestBytes)+`"}`, http.StatusRequestEntityTooLarge)
	w.call(t, http.MethodPut, "/draft", `{"displayName":"a\u0000b","version":"v1"}`, http.StatusBadRequest)
	w.call(t, http.MethodPut, "/draft", wholeDraft, http.StatusOK)
	w.call(t, http.MethodPut, "/draft/definition", `[]`, http.StatusBadRequest)
	tooBig := strings.Repeat("x", MaxDefinitionBytes+1)
	w.call(t, http.MethodPut, "/draft/definition", tooBig, http.StatusRequestEntityTooLarge)
	w.call(t, http.MethodPut, "/draft/synced-definition", tooBig, http.StatusRequestEntityTooLarge)
	w.call(t, http.MethodPut, "/draft/landing-page", strings.Repeat("x", MaxLandingPageBytes+1), http.StatusRequestEntityTooLarge)
	w.call(t, http.MethodPut, "/draft/landing-page", "\xff", http.StatusBadRequest)
	w.call(t, http.MethodPut, "/draft/thumbnail", "not a form", http.StatusBadRequest)
	w.thumbnail(t, "other", pngBytes, http.StatusBadRequest)
	w.thumbnail(t, "file", []byte("<svg/>"), http.StatusBadRequest)
	w.thumbnail(t, "file", append(append([]byte{}, pngBytes...), make([]byte, MaxThumbnailBytes)...), http.StatusRequestEntityTooLarge)
	w.thumbnail(t, "file", make([]byte, MaxThumbnailBytes+128<<10), http.StatusRequestEntityTooLarge)
}

// A listing with no definition has none to read, as on Platform API.
func TestPublishingRoutesDefinitionNotSet(t *testing.T) {
	w := newPublishingWorld(t)
	w.catalog.proxy.Tools = nil
	w.call(t, http.MethodPut, "/draft", wholeDraft, http.StatusOK)
	w.call(t, http.MethodGet, "/draft/definition", "", http.StatusNotFound)
	w.call(t, http.MethodPost, "/publish", "", http.StatusBadRequest)
}
