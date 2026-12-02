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
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/aihubspec"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func strPtr(s string) *string { return &s }

func samplePortal() *Portal {
	created := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	return &Portal{
		ID:          uuid.MustParse("6f1c2a4e-0000-4000-8000-000000000001"),
		OrgID:       "org-1",
		Handle:      "partners",
		DisplayName: "Partners Portal",
		Description: strPtr("For partners"),
		URL:         "https://partners.internal",
		PublicURL:   strPtr("https://partners.example.com"),
		OrgHandle:   "default",
		Status:      PortalStatusActive,
		CreatedBy:   strPtr("admin"),
		CreatedAt:   created,
		UpdatedAt:   created.Add(time.Hour),
	}
}

func portalDoc(name string, spec aihubspec.ApiPortalSpec) aihubspec.ApiPortalDocument {
	return aihubspec.ApiPortalDocument{
		ApiVersion: GroupVersion, Kind: KindAPIPortal,
		Metadata: aihubspec.DocumentMetadata{Name: name}, Spec: spec,
	}
}

func TestAPIPortalDocument(t *testing.T) {
	doc := toAPIPortalDocument(samplePortal())

	assert.Equal(t, GroupVersion, doc.ApiVersion)
	assert.Equal(t, KindAPIPortal, doc.Kind)
	assert.Equal(t, "partners", doc.Metadata.Name, "metadata.name is the handle")
	assert.Equal(t, "6f1c2a4e-0000-4000-8000-000000000001", *doc.Metadata.Uid)
	assert.Equal(t, "admin", *doc.Metadata.CreatedBy)
	assert.Equal(t, "Partners Portal", *doc.Spec.DisplayName)
	assert.Equal(t, "https://partners.internal", *doc.Spec.Url)
	assert.Equal(t, "https://partners.example.com", *doc.Spec.PublicUrl)
	assert.Equal(t, "default", *doc.Spec.OrgHandle)
	assert.Equal(t, PortalStatusActive, doc.Status.State)

	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "sharedKey", "the shared key is never returned")
}

func TestAPIPortalList(t *testing.T) {
	var portals []Portal
	for i := range 5 {
		p := samplePortal()
		p.Handle = fmt.Sprintf("p%d", i)
		portals = append(portals, *p)
	}

	page := toAPIPortalList(portals, 2, 1)
	assert.Equal(t, int32(2), page.Count)
	require.Len(t, page.List, 2)
	assert.Equal(t, "p1", page.List[0].Metadata.Name)
	assert.Equal(t, "p2", page.List[1].Metadata.Name)
	assert.Equal(t, int32(2), *page.Pagination.Limit)
	assert.Equal(t, int32(1), *page.Pagination.Offset)
	assert.Equal(t, int32(5), *page.Pagination.Total)

	past := toAPIPortalList(portals, 20, 9)
	assert.Equal(t, int32(0), past.Count)
	assert.NotNil(t, past.List, "an empty page is [], not null")

	empty, err := json.Marshal(toAPIPortalList(nil, 20, 0))
	require.NoError(t, err)
	assert.Contains(t, string(empty), `"list":[]`)
}

func TestPortalInputFromDocument(t *testing.T) {
	spec := aihubspec.ApiPortalSpec{
		DisplayName: strPtr("Partners"), Url: strPtr("https://p.example.com"),
		SharedKey: strPtr(strings.Repeat("a", 64)), OrgHandle: strPtr("acme"),
	}

	in, err := portalInputFromDocument(portalDoc("partners", spec))
	require.NoError(t, err)
	assert.Equal(t, PortalInput{
		Name: "Partners", Handle: "partners", URL: "https://p.example.com",
		SharedKey: strings.Repeat("a", 64), OrgHandle: "acme",
	}, in)

	bad := map[string]aihubspec.ApiPortalDocument{
		"wrong apiVersion": func() aihubspec.ApiPortalDocument {
			d := portalDoc("partners", spec)
			d.ApiVersion = "v1"
			return d
		}(),
		"wrong kind": func() aihubspec.ApiPortalDocument {
			d := portalDoc("partners", spec)
			d.Kind = "McpProxy"
			return d
		}(),
		"no metadata.name":    portalDoc(" ", spec),
		"no spec.displayName": portalDoc("partners", aihubspec.ApiPortalSpec{Url: spec.Url}),
		"no spec.url":         portalDoc("partners", aihubspec.ApiPortalSpec{DisplayName: spec.DisplayName}),
	}
	for name, doc := range bad {
		t.Run(name, func(t *testing.T) {
			_, err := portalInputFromDocument(doc)
			assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		})
	}
}

func TestPortalUpdateFromDocument(t *testing.T) {
	t.Run("fields left out stay unset, so they keep their stored values", func(t *testing.T) {
		up, err := portalUpdateFromDocument(portalDoc("partners", aihubspec.ApiPortalSpec{PublicUrl: strPtr("")}), "partners")
		require.NoError(t, err)
		assert.Nil(t, up.Name)
		assert.Nil(t, up.URL)
		assert.Nil(t, up.SharedKey)
		require.NotNil(t, up.PublicURL, "an empty publicUrl is sent, and clears it")
		assert.Empty(t, *up.PublicURL)
	})

	t.Run("metadata.name must be the portal in the path", func(t *testing.T) {
		_, err := portalUpdateFromDocument(portalDoc("other", aihubspec.ApiPortalSpec{}), "partners")
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.Contains(t, err.Error(), "does not match")
	})
}

// The handlers refuse a bad body before they reach a service, so a controller
// without services is enough here.
func TestAPIPortalRoutesRefuseBadDocuments(t *testing.T) {
	c := NewController(nil, nil)
	cases := []struct {
		name    string
		handler http.HandlerFunc
		method  string
		body    string
		message string
	}{
		{"create: not JSON", c.CreateAPIPortal, http.MethodPost, "{", "Invalid request body"},
		{
			"create: flat body", c.CreateAPIPortal, http.MethodPost,
			`{"name":"Partners","handle":"partners","url":"https://p.example.com"}`, "apiVersion must be",
		},
		{
			"update: another portal's name", c.UpdateAPIPortal, http.MethodPut,
			`{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"ApiPortal","metadata":{"name":"other"},"spec":{}}`,
			"does not match",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "/api-portals/partners", strings.NewReader(tc.body))
			r.SetPathValue(PathParamPortalHandle, "partners")
			w := httptest.NewRecorder()
			tc.handler(w, r)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Contains(t, w.Body.String(), tc.message)
		})
	}
}
