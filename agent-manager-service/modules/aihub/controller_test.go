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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func TestWriteAPIPortalError(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{ErrPortalNotFound, http.StatusNotFound, CodePortalNotFound},
		{fmt.Errorf("%w: x", ErrDraftNotFound), http.StatusNotFound, CodeDraftNotFound},
		{ErrMCPProxyNotFound, http.StatusNotFound, CodeMCPProxyNotFound},
		{ErrNotPublished, http.StatusNotFound, CodeNotPublished},
		{fmt.Errorf("%w: x", ErrStateConflict), http.StatusConflict, CodeStateConflict},
		{ErrContentNotFound, http.StatusNotFound, CodeContentNotFound},
		{errThumbnailTooLarge, http.StatusRequestEntityTooLarge, CodeContentTooLarge},
		{fmt.Errorf("%w: x", ErrContentInvalid), http.StatusBadRequest, CodeContentInvalid},
		{ErrPortalURLTaken, http.StatusConflict, CodePortalURLTaken},
		{&hiddenCause{msg: "unavailable", errs: []error{ErrPortalUnavailable}}, http.StatusServiceUnavailable, CodePortalUnavailable},
		{ErrPortalHandleTaken, http.StatusConflict, CodePortalHandleTaken},
		{fmt.Errorf("%w: remove subscriptions", ErrPortalRejected), http.StatusConflict, CodePortalRejected},
		{ErrDraftChanged, http.StatusConflict, CodeDraftChanged},
		{ErrListingChanged, http.StatusPreconditionFailed, CodeListingChanged},
		{ErrDefinitionTooLarge, http.StatusRequestEntityTooLarge, CodeDefinitionTooLarge},
		{fmt.Errorf("%w: no name", ErrDefinitionInvalid), http.StatusBadRequest, CodeDefinitionInvalid},
		{fmt.Errorf("%w: bad handle", httpx.ErrInvalidInput), http.StatusBadRequest, httpx.ErrCodeInvalidInput},
		{fmt.Errorf("%w: refused key", ErrPortalUnavailable), http.StatusServiceUnavailable, CodePortalUnavailable},
		{fmt.Errorf("%w: changed", httpx.ErrConflict), http.StatusConflict, httpx.ErrCodeConflict},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			w := httptest.NewRecorder()
			writeAPIPortalError(w, httptest.NewRequest(http.MethodGet, "/", nil), tc.err, "fallback")
			assert.Equal(t, tc.status, w.Code)
			var body struct{ Code string }
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tc.code, body.Code)
		})
	}

	t.Run("an unexpected error is not leaked", func(t *testing.T) {
		w := httptest.NewRecorder()
		writeAPIPortalError(w, httptest.NewRequest(http.MethodGet, "/", nil), errors.New("pq: relation does not exist"), "Failed to list API portals")
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.NotContains(t, w.Body.String(), "pq:")
		assert.Contains(t, w.Body.String(), "Failed to list API portals")
	})
}

// muxRouter mounts the module's routes on a plain ServeMux, with the caller's
// organization on every request as the module host puts it there.
type muxRouter struct{ mux *http.ServeMux }

func (m muxRouter) HandleFuncWithValidationAndAuthz(pattern, _ string, h http.HandlerFunc) {
	m.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		h(w, r.WithContext(modkit.WithOrgID(r.Context(), testPortalOU)))
	})
}

// portalAPI serves the portal routes over an in-memory registry: the stored
// portals by handle, the key store, and a portal client whose connection check answers check.
type portalAPI struct {
	mux     *http.ServeMux
	stored  map[string]*Portal
	secrets *fakeSecrets
	check   error
	listed  PortalListQuery // what the last listing asked the repository for
}

func newPortalAPI(t *testing.T) *portalAPI {
	t.Helper()
	a := &portalAPI{mux: http.NewServeMux(), stored: map[string]*Portal{}, secrets: newFakeSecrets()}
	repo := &PortalRepositoryMock{
		// Search and sort are SQL (repository_integration_test.go); this pages by handle.
		ListFunc: func(_ context.Context, _ string, q PortalListQuery) ([]Portal, int64, error) {
			a.listed = q
			all := make([]Portal, 0, len(a.stored))
			for _, h := range []string{"alpha", "beta", "partners"} {
				if p, ok := a.stored[h]; ok {
					all = append(all, *p)
				}
			}
			start := min(q.Offset, len(all))
			return all[start:min(start+q.Limit, len(all))], int64(len(all)), nil
		},
		GetByURLFunc: func(_ context.Context, _, url string) (*Portal, error) {
			for _, p := range a.stored {
				if p.URL == url {
					cp := *p
					return &cp, nil
				}
			}
			return nil, gorm.ErrRecordNotFound
		},
		GetByHandleFunc: func(_ context.Context, _, handle string) (*Portal, error) {
			p, ok := a.stored[handle]
			if !ok {
				return nil, gorm.ErrRecordNotFound
			}
			cp := *p
			return &cp, nil
		},
		CreateFunc: func(_ context.Context, p *Portal, also TxStep) error {
			p.CreatedAt, p.UpdatedAt = time.Now().UTC(), time.Now().UTC()
			a.stored[p.Handle] = p
			return also.run(nil)
		},
		UpdateFunc: func(_ context.Context, p *Portal, _ time.Time, also TxStep) error {
			a.stored[p.Handle] = p
			return also.run(nil)
		},
		DeleteFunc: func(_ context.Context, _ string, id uuid.UUID, also TxStep) (bool, error) {
			for h, p := range a.stored {
				if p.ID == id {
					delete(a.stored, h)
					return true, also.run(nil)
				}
			}
			return false, nil
		},
	}
	registry := newTestRegistry(repo, a.secrets)
	client := &PortalClientMock{
		CheckConnectionFunc: func(context.Context, portalclient.Target) error { return a.check },
	}
	RegisterRoutes(muxRouter{a.mux}, NewController(registry, NewConnectionService(repo, registry, client, discardLogger())))
	return a
}

func (a *portalAPI) call(t *testing.T, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if s, ok := body.(string); ok {
		buf.WriteString(s)
	} else if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	w := httptest.NewRecorder()
	a.mux.ServeHTTP(w, httptest.NewRequest(method, path, &buf))
	return w
}

func routePortalDoc(handle, name string, key string) map[string]any {
	spec := map[string]any{"displayName": name, "url": "https://" + handle + ".example.com"}
	if key != "" {
		spec["sharedKey"] = key
	}
	return map[string]any{
		"apiVersion": GroupVersion, "kind": KindAPIPortal,
		"metadata": map[string]any{"name": handle}, "spec": spec,
	}
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
	return out
}

func TestPortalRoutesCreateGetUpdateDelete(t *testing.T) {
	a := newPortalAPI(t)

	w := a.call(t, http.MethodPost, "/api-portals", routePortalDoc("partners", "Partners", testPortalKey))
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	created := decodeBody(t, w)
	assert.Equal(t, "partners", created["metadata"].(map[string]any)["name"])
	assert.NotContains(t, w.Body.String(), testPortalKey, "the key is never returned")
	assert.Equal(t, 1, a.secrets.len(), "the key is stored")

	w = a.call(t, http.MethodGet, "/api-portals/partners", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "Partners", decodeBody(t, w)["spec"].(map[string]any)["displayName"])

	w = a.call(t, http.MethodPut, "/api-portals/partners", routePortalDoc("partners", "Partners EU", ""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "Partners EU", decodeBody(t, w)["spec"].(map[string]any)["displayName"])

	w = a.call(t, http.MethodDelete, "/api-portals/partners", nil)
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Zero(t, a.secrets.len(), "the key goes with the portal")

	w = a.call(t, http.MethodGet, "/api-portals/partners", nil)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, CodePortalNotFound, decodeBody(t, w)["code"])
}

func TestPortalRoutesRefuseBadRequests(t *testing.T) {
	a := newPortalAPI(t)
	doc, err := json.Marshal(routePortalDoc("partners", "Partners", testPortalKey))
	require.NoError(t, err)
	cases := []struct {
		name, method, path string
		body               any
	}{
		{"not JSON", http.MethodPost, "/api-portals", "{"},
		{"a second JSON value after the document", http.MethodPost, "/api-portals", string(doc) + " {}"},
		{"wrong kind", http.MethodPost, "/api-portals", map[string]any{
			"apiVersion": GroupVersion, "kind": "McpProxy", "metadata": map[string]any{"name": "x"},
		}},
		{"reserved handle", http.MethodPost, "/api-portals", routePortalDoc("create", "Create", testPortalKey)},
		{"update of another handle", http.MethodPut, "/api-portals/partners", routePortalDoc("other", "Other", "")},
		{"update not JSON", http.MethodPut, "/api-portals/partners", "{"},
		{"offset past 32 bits", http.MethodGet, "/api-portals?offset=2147483648", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := a.call(t, tc.method, tc.path, tc.body)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		})
	}
	assert.Empty(t, a.stored, "nothing was registered")
}

func TestPortalRoutesListPages(t *testing.T) {
	a := newPortalAPI(t)
	for _, h := range []string{"alpha", "beta"} {
		require.Equal(t, http.StatusCreated, a.call(t, http.MethodPost, "/api-portals", routePortalDoc(h, h, testPortalKey)).Code)
	}

	w := a.call(t, http.MethodGet, "/api-portals?limit=1&offset=1", nil)
	require.Equal(t, http.StatusOK, w.Code)
	page := decodeBody(t, w)
	assert.EqualValues(t, 1, page["count"])
	assert.Equal(t, "beta", page["list"].([]any)[0].(map[string]any)["metadata"].(map[string]any)["name"])
	assert.EqualValues(t, 2, page["pagination"].(map[string]any)["total"])

	// Out-of-range values fall back to the defaults, as on the AI Gateway's lists.
	w = a.call(t, http.MethodGet, "/api-portals?limit=0&offset=-1", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.EqualValues(t, 2, decodeBody(t, w)["count"])
}

// The search, sort and page are handed to the repository as asked; bad values fall back to defaults there.
func TestPortalRoutesListPassesSearchAndSort(t *testing.T) {
	a := newPortalAPI(t)
	w := a.call(t, http.MethodGet, "/api-portals?query=Partners&sortBy=name&sortOrder=asc&limit=5&offset=2", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, PortalListQuery{Search: "Partners", SortBy: "name", SortOrder: "asc", Limit: 5, Offset: 2}, a.listed)
}

func TestPortalRoutesCheckConnection(t *testing.T) {
	a := newPortalAPI(t)
	require.Equal(t, http.StatusCreated,
		a.call(t, http.MethodPost, "/api-portals", routePortalDoc("partners", "Partners", testPortalKey)).Code)

	w := a.call(t, http.MethodPost, "/api-portals/partners/check-connection", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, true, decodeBody(t, w)["ok"])

	a.check = &portalclient.Error{Failure: portalclient.FailureUnexpectedStatus, StatusCode: http.StatusNotFound}
	w = a.call(t, http.MethodPost, "/api-portals/partners/check-connection", nil)
	require.Equal(t, http.StatusOK, w.Code)
	check := decodeBody(t, w)
	assert.Equal(t, false, check["ok"])
	assert.Equal(t, "unexpected_status", check["failure"])

	w = a.call(t, http.MethodPost, "/api-portals/nope/check-connection", nil)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// A search no portal name could match is refused rather than sent to the database.
func TestListAPIPortalsRefusesUnstorableSearch(t *testing.T) {
	mux := http.NewServeMux()
	RegisterRoutes(muxRouter{mux}, NewController(nil, nil))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api-portals?query=%00", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code)
}
