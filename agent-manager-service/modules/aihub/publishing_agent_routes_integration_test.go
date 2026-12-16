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

//go:build integration

package aihub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/agentcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
)

// agentWorld serves the agent publishing routes over the real service and database, with the
// agent finance/triage and a portal that keeps what it is sent.
type agentWorld struct {
	mux     *http.ServeMux
	portal  *Portal
	catalog *stubAgentCatalog
	listed  map[string]portalclient.AgentListing
	// content is the last content ZIP the portal was sent, by file.
	content map[string]string
}

func newAgentWorld(t *testing.T) *agentWorld {
	t.Helper()
	portals := NewPortalRepository(db.GetDB())
	w := &agentWorld{
		mux:    http.NewServeMux(),
		portal: newTestPortal(t, portals, testPortalOU, "agents-"+uuid.NewString()[:8]),
		listed: map[string]portalclient.AgentListing{},
		catalog: &stubAgentCatalog{agent: &agentcatalogv1.Agent{
			ID: uuid.NewString(), ProjectName: "finance", Name: "triage", DisplayName: "Invoice Triage",
			URL: "https://gw.example.com/triage", CardURL: "https://gw.example.com/triage/.well-known/agent-card.json",
			Card: json.RawMessage(triageCard),
		}},
	}
	pubs := NewPublicationRepository(db.GetDB())
	t.Cleanup(func() {
		assert.NoError(t, RemoveAgentListings(db.GetDB(), testPortalOU, w.catalog.agent.ID))
		_, err := portals.Delete(context.Background(), testPortalOU, w.portal.ID, nil)
		assert.NoError(t, err)
	})
	client := &PortalClientMock{
		ServesFunc: func(context.Context, portalclient.Target, portalclient.ListingKind) (bool, error) { return true, nil },
		ExistsFunc: func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, handle string) (bool, error) {
			_, ok := w.listed[handle]
			return ok, nil
		},
		CreateAgentFunc: func(_ context.Context, _ portalclient.Target, l portalclient.AgentListing) error {
			w.listed[l.Handle] = l
			return nil
		},
		UpdateAgentFunc: func(_ context.Context, _ portalclient.Target, l portalclient.AgentListing) error {
			if l.Card == nil {
				l.Card = w.listed[l.Handle].Card // the portal keeps the card it has
			}
			w.listed[l.Handle] = l
			return nil
		},
		DeleteFunc: func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, handle string) error {
			delete(w.listed, handle)
			return nil
		},
		PutContentFunc: func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, _ string, archive []byte) error {
			w.content = zipEntries(t, archive)
			return nil
		},
	}
	svc := NewAgentPublishingService(portals, pubs,
		func() (agentcatalogv1.Catalog, bool) { return w.catalog, true }, stubCredentials{}, client, discardLogger())
	RegisterAgentRoutes(muxRouter{w.mux}, NewAgentController(svc))
	return w
}

// call sends body to a route below the agent's listing on the portal, with headers, and checks the status.
func (w *agentWorld) call(t *testing.T, method, path, body string, want int, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/api-portals/"+w.portal.Handle+"/agents/triage"+path+"?project=finance", strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, r)
	require.Equal(t, want, rec.Code, "%s %s: %s", method, path, rec.Body.String())
	return rec
}

// An agent listing's life through the API, with revisions: drafted, given its card, published,
// changed, published again, deprecated and taken down; then the agent is deleted.
func TestAgentPublishingRoutesLifecycle(t *testing.T) {
	w := newAgentWorld(t)
	w.call(t, http.MethodGet, "/draft", "", http.StatusNotFound)
	w.call(t, http.MethodPost, "/unpublish", "", http.StatusConflict)

	saved := w.call(t, http.MethodPut, "/draft", `{"displayName":"Invoice Triage","version":"1.2.0","productionUrl":"https://gw.example.com/triage",
		"cardUrl":"https://gw.example.com/triage/.well-known/agent-card.json"}`, http.StatusOK, "If-None-Match", "*")
	draft := decodeBody(t, saved)
	assert.Equal(t, "", draft["agentCard"].(map[string]any)["name"], "a new draft holds no card until it is sent")
	assert.Equal(t, "https://gw.example.com/triage", draft["endpointUrl"])
	etag := saved.Header().Get("ETag")
	require.NotEmpty(t, etag)
	w.call(t, http.MethodPut, "/draft", `{"displayName":"x","version":"1"}`, http.StatusPreconditionFailed, "If-None-Match", "*")
	w.call(t, http.MethodPost, "/publish", "", http.StatusBadRequest)
	w.call(t, http.MethodGet, "/draft/definition", "", http.StatusNotFound)

	// The card, at the draft's revision; a save from the old revision is refused afterwards.
	carded := w.call(t, http.MethodPut, "/draft/definition", triageCard, http.StatusNoContent, "If-Match", etag)
	w.call(t, http.MethodPut, "/draft/definition", triageCard, http.StatusPreconditionFailed, "If-Match", etag)
	etag = carded.Header().Get("ETag")
	assert.JSONEq(t, triageCard, w.call(t, http.MethodGet, "/draft/definition", "", http.StatusOK).Body.String())
	page := w.call(t, http.MethodPut, "/draft/landing-page", "# Triage", http.StatusNoContent, "If-Match", etag)
	assert.NotEqual(t, etag, page.Header().Get("ETag"), "content changes the revision")
	etag = w.call(t, http.MethodGet, "/draft", "", http.StatusOK).Header().Get("ETag")

	published := w.call(t, http.MethodPost, "/publish", "", http.StatusCreated, "If-Match", etag)
	assert.Equal(t, "/api/v1/api-portals/"+w.portal.Handle+"/agents/triage/publication?project=finance", published.Header().Get("Location"))
	assert.Equal(t, StatusPublished, decodeBody(t, published)["status"])
	require.Contains(t, w.listed, "triage")
	assert.Equal(t, map[string]string{"content/web/api-content.md": "# Triage"}, w.content,
		"the content sent is the landing page alone, not the card or its URL")
	assert.JSONEq(t, triageCard, string(w.listed["triage"].Card))
	assert.Equal(t, "https://gw.example.com/triage/.well-known/agent-card.json", w.listed["triage"].CardURL)
	w.call(t, http.MethodGet, "/draft", "", http.StatusNotFound)
	pub := w.call(t, http.MethodGet, "/publication", "", http.StatusOK)
	assert.Equal(t, "Invoice Triage", decodeBody(t, pub)["agentCard"].(map[string]any)["name"])
	assert.JSONEq(t, triageCard, w.call(t, http.MethodGet, "/publication/definition", "", http.StatusOK).Body.String())
	w.call(t, http.MethodGet, "/publication/landing-page", "", http.StatusOK)

	// A second draft starts from the published listing's revision.
	liveTag := pub.Header().Get("ETag")
	w.call(t, http.MethodPut, "/draft", `{"displayName":"Triage 2","version":"1.3.0"}`, http.StatusOK, "If-Match", liveTag)
	w.call(t, http.MethodPost, "/publish", "", http.StatusBadRequest) // the new draft has no card
	w.call(t, http.MethodPut, "/draft/definition", triageCard, http.StatusNoContent)
	w.call(t, http.MethodPost, "/publish", "", http.StatusBadRequest) // nor a production URL
	w.call(t, http.MethodPut, "/draft", `{"displayName":"Triage 2","version":"1.3.0","productionUrl":"https://gw.example.com/triage",
		"cardUrl":"https://gw.example.com/triage/card.json"}`, http.StatusOK)
	w.call(t, http.MethodPut, "/draft/definition", triageCard, http.StatusNoContent)
	again := decodeBody(t, w.call(t, http.MethodPost, "/publish", "", http.StatusOK))
	assert.Equal(t, "Triage 2", again["displayName"])
	assert.Equal(t, []string{defaultView}, w.listed["triage"].Labels)

	list := decodeBody(t, w.sendList(t))
	assert.EqualValues(t, 1, list["count"])
	assert.Equal(t, AgentCardReady, list["cardStatus"])

	assert.Equal(t, StatusDeprecated, decodeBody(t, w.call(t, http.MethodPost, "/deprecate", "", http.StatusOK))["status"])
	assert.JSONEq(t, triageCard, string(w.listed["triage"].Card), "the portal kept the card")
	assert.Equal(t, "https://gw.example.com/triage/card.json", w.listed["triage"].CardURL, "a deprecation still sends the card URL")
	w.call(t, http.MethodPost, "/deprecate", "", http.StatusConflict)
	w.call(t, http.MethodPost, "/unpublish", "", http.StatusNoContent)
	assert.Empty(t, w.listed)
	w.call(t, http.MethodGet, "/draft", "", http.StatusOK)

	// The agent is deleted: its records go, in the delete's transaction.
	require.NoError(t, RemoveAgentListings(db.GetDB(), testPortalOU, w.catalog.agent.ID))
	w.call(t, http.MethodGet, "/draft", "", http.StatusNotFound)
}

func (w *agentWorld) sendList(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/agents/triage/publications?project=finance", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	return rec
}

// multiAgentCatalog describes several agents by project and name.
type multiAgentCatalog map[[2]string]*agentcatalogv1.Agent

func (m multiAgentCatalog) Describe(_ context.Context, orgID, project, name string) (*agentcatalogv1.Agent, error) {
	a, ok := m[[2]string{project, name}]
	if !ok || orgID != testPortalOU {
		return nil, agentcatalogv1.ErrNotFound
	}
	return a, nil
}

// Agent names are unique only in a project: two agents named bot, in two projects, listed on
// one portal get "bot" and "bot-" with a piece of the second one's id.
func TestAgentPublishingRoutesHandlesOfAgentsWithOneName(t *testing.T) {
	portals := NewPortalRepository(db.GetDB())
	pubs := NewPublicationRepository(db.GetDB())
	portal := newTestPortal(t, portals, testPortalOU, "agents-"+uuid.NewString()[:8])
	first, second := uuid.NewString(), uuid.NewString()
	catalog := multiAgentCatalog{
		{"sales", "bot"}:   {ID: first, ProjectName: "sales", Name: "bot", URL: "https://gw.example.com/sales/bot"},
		{"support", "bot"}: {ID: second, ProjectName: "support", Name: "bot", URL: "https://gw.example.com/support/bot"},
	}
	t.Cleanup(func() {
		for _, id := range []string{first, second} {
			assert.NoError(t, RemoveAgentListings(db.GetDB(), testPortalOU, id))
		}
		_, err := portals.Delete(context.Background(), testPortalOU, portal.ID, nil)
		assert.NoError(t, err)
	})
	listed := map[string]portalclient.AgentListing{}
	client := &PortalClientMock{
		ExistsFunc: func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, handle string) (bool, error) {
			_, ok := listed[handle]
			return ok, nil
		},
		CreateAgentFunc: func(_ context.Context, _ portalclient.Target, l portalclient.AgentListing) error {
			listed[l.Handle] = l
			return nil
		},
		PutContentFunc: func(context.Context, portalclient.Target, portalclient.ListingKind, string, []byte) error { return nil },
	}
	svc := NewAgentPublishingService(portals, pubs, func() (agentcatalogv1.Catalog, bool) { return catalog, true },
		stubCredentials{}, client, discardLogger())
	mux := http.NewServeMux()
	RegisterAgentRoutes(muxRouter{mux}, NewAgentController(svc))
	call := func(method, project, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api-portals/"+portal.Handle+"/agents/bot"+path+"?project="+project, strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		require.Equal(t, want, rec.Code, "%s %s %s: %s", method, project, path, rec.Body.String())
		return rec
	}
	for _, project := range []string{"sales", "support"} {
		call(http.MethodPut, project, "/draft", `{"displayName":"Bot","version":"v1","productionUrl":"https://gw.example.com/`+project+`/bot"}`,
			http.StatusOK)
		call(http.MethodPut, project, "/draft/definition", triageCard, http.StatusNoContent)
		call(http.MethodPost, project, "/publish", "", http.StatusCreated)
	}
	id2 := strings.ReplaceAll(second, "-", "")
	suffixed := "bot-" + id2[len(id2)-6:]
	require.Len(t, listed, 2)
	assert.Contains(t, listed, "bot", "the first keeps the bare name")
	assert.Contains(t, listed, suffixed, "the second gets a piece of its id")
	assert.Contains(t, decodeBody(t, call(http.MethodGet, "support", "/publication", "", http.StatusOK))["viewUrl"], "/agent/"+suffixed)

	// A new draft of the second agent, while it is live, keeps its handle.
	call(http.MethodPut, "support", "/draft", `{"displayName":"Bot 2","version":"v2","productionUrl":"https://gw.example.com/support/bot"}`,
		http.StatusOK)
	id, err := uuid.Parse(second)
	require.NoError(t, err)
	d, err := pubs.Get(context.Background(), testPortalOU, id, portal.ID, true)
	require.NoError(t, err)
	assert.Equal(t, suffixed, d.PortalRef)
}

// Two first drafts saved at once can take one handle. When the first is published under it, the
// second is refused at publish, and a re-save gives it a free handle it can then publish under.
func TestAgentPublishingRoutesResaveAfterAHandleClash(t *testing.T) {
	portals := NewPortalRepository(db.GetDB())
	pubs := NewPublicationRepository(db.GetDB())
	portal := newTestPortal(t, portals, testPortalOU, "agents-"+uuid.NewString()[:8])
	first, second := uuid.NewString(), uuid.NewString()
	catalog := multiAgentCatalog{
		{"sales", "bot"}:   {ID: first, ProjectName: "sales", Name: "bot", URL: "https://gw.example.com/sales/bot"},
		{"support", "bot"}: {ID: second, ProjectName: "support", Name: "bot", URL: "https://gw.example.com/support/bot"},
	}
	t.Cleanup(func() {
		for _, id := range []string{first, second} {
			assert.NoError(t, RemoveAgentListings(db.GetDB(), testPortalOU, id))
		}
		_, err := portals.Delete(context.Background(), testPortalOU, portal.ID, nil)
		assert.NoError(t, err)
	})
	listed := map[string]portalclient.AgentListing{}
	client := &PortalClientMock{
		ExistsFunc: func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, handle string) (bool, error) {
			_, ok := listed[handle]
			return ok, nil
		},
		CreateAgentFunc: func(_ context.Context, _ portalclient.Target, l portalclient.AgentListing) error {
			listed[l.Handle] = l
			return nil
		},
		PutContentFunc: func(context.Context, portalclient.Target, portalclient.ListingKind, string, []byte) error { return nil },
	}
	svc := NewAgentPublishingService(portals, pubs, func() (agentcatalogv1.Catalog, bool) { return catalog, true },
		stubCredentials{}, client, discardLogger())
	mux := http.NewServeMux()
	RegisterAgentRoutes(muxRouter{mux}, NewAgentController(svc))
	call := func(method, project, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api-portals/"+portal.Handle+"/agents/bot"+path+"?project="+project, strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		require.Equal(t, want, rec.Code, "%s %s %s: %s", method, project, path, rec.Body.String())
		return rec
	}
	draftBody := func(project string) string {
		return `{"displayName":"Bot","version":"v1","productionUrl":"https://gw.example.com/` + project + `/bot"}`
	}
	// The second agent's first draft took "bot" at the same moment as the first's: stored directly,
	// as the race leaves it.
	secondID := uuid.MustParse(second)
	card := triageCard
	require.NoError(t, pubs.CreateDraft(context.Background(), &Publication{
		OrgID: testPortalOU, PortalID: portal.ID, ItemID: secondID, Kind: KindAgent, PortalRef: "bot",
		DisplayName: "Bot", Version: "v1", Definition: &card, ProductionURL: ptr("https://gw.example.com/support/bot"),
	}, ListingMatch{}))
	call(http.MethodPut, "sales", "/draft", draftBody("sales"), http.StatusOK)
	sales, err := pubs.Get(context.Background(), testPortalOU, uuid.MustParse(first), portal.ID, true)
	require.NoError(t, err)
	// The first agent's draft found "bot" taken by the second's draft; give it "bot" as the race would.
	sales.PortalRef = "bot"
	require.NoError(t, pubs.UpdateDraft(context.Background(), sales, sales.UpdatedAt))
	call(http.MethodPut, "sales", "/draft/definition", triageCard, http.StatusNoContent)
	call(http.MethodPost, "sales", "/publish", "", http.StatusCreated)
	require.Contains(t, listed, "bot")

	refused := call(http.MethodPost, "support", "/publish", "", http.StatusConflict)
	assert.Equal(t, CodeListingHandleTaken, decodeBody(t, refused)["code"])
	assert.Len(t, listed, 1, "the first agent's listing is not overwritten")

	call(http.MethodPut, "support", "/draft", draftBody("support"), http.StatusOK)
	id2 := strings.ReplaceAll(second, "-", "")
	suffixed := "bot-" + id2[len(id2)-6:]
	d, err := pubs.Get(context.Background(), testPortalOU, secondID, portal.ID, true)
	require.NoError(t, err)
	assert.Equal(t, suffixed, d.PortalRef, "the re-save took a free handle")
	call(http.MethodPost, "support", "/publish", "", http.StatusCreated)
	assert.Contains(t, listed, suffixed)
	assert.Equal(t, "https://gw.example.com/sales/bot", listed["bot"].ProductionURL, "the first agent's listing is untouched")
}
