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
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/agentcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const agentRoutesBase = "/ai-hubs/partners/agents/triage"

// agentRoutes mounts the agent routes over the fixture's service.
func (f *agentFixture) agentRoutes() *http.ServeMux {
	mux := http.NewServeMux()
	RegisterAgentRoutes(muxRouter{mux}, NewAgentController(f.service()))
	return mux
}

func serveAgent(t *testing.T, mux *http.ServeMux, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func agentRequest(method, path, body string) *http.Request {
	return httptest.NewRequest(method, path, strings.NewReader(body))
}

// Every agent route names the agent's project in the query; without it the call is refused
// before the service is asked.
func TestAgentRoutesNeedTheProject(t *testing.T) {
	f := newAgentFixture(t)
	mux := f.agentRoutes()
	for _, route := range []string{
		"GET " + agentRoutesBase + "/draft", "PUT " + agentRoutesBase + "/draft",
		"GET " + agentRoutesBase + "/draft/definition", "PUT " + agentRoutesBase + "/draft/definition",
		"GET " + agentRoutesBase + "/draft/thumbnail", "PUT " + agentRoutesBase + "/draft/thumbnail",
		"DELETE " + agentRoutesBase + "/draft/thumbnail",
		"GET " + agentRoutesBase + "/draft/landing-page", "PUT " + agentRoutesBase + "/draft/landing-page",
		"DELETE " + agentRoutesBase + "/draft/landing-page",
		"GET " + agentRoutesBase + "/publication", "GET " + agentRoutesBase + "/publication/definition",
		"GET " + agentRoutesBase + "/publication/thumbnail", "GET " + agentRoutesBase + "/publication/landing-page",
		"POST " + agentRoutesBase + "/change-status",
		"GET /agents/triage/publications",
	} {
		t.Run(route, func(t *testing.T) {
			method, path, _ := strings.Cut(route, " ")
			w := serveAgent(t, mux, agentRequest(method, path, `{"displayName":"D","version":"v1"}`))
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "project")
		})
	}
	t.Run("a blank project", func(t *testing.T) {
		w := serveAgent(t, mux, agentRequest(http.MethodGet, agentRoutesBase+"/draft?project=%20", ""))
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		w = serveAgent(t, mux, agentRequest(http.MethodGet, "/agents/triage/publications?project=%20%09", ""))
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	})
	assert.Empty(t, f.agents.asked, "the catalog is not asked")
}

// A project with spaces around it is refused, not trimmed: the audit record and event take the
// project as sent. The name itself works.
func TestAgentRoutesRefuseAProjectWithSpacesAroundIt(t *testing.T) {
	f := newAgentFixture(t)
	f.onlyDraft(f.agentDraft(nil))
	mux := f.agentRoutes()
	for _, q := range []string{"%20finance%20", "finance%20", "%09finance"} {
		w := serveAgent(t, mux, agentRequest(http.MethodGet, agentRoutesBase+"/draft?project="+q, ""))
		assert.Equal(t, http.StatusBadRequest, w.Code, q)
		assert.Contains(t, w.Body.String(), "spaces around it", q)
		w = serveAgent(t, mux, agentRequest(http.MethodPost, agentRoutesBase+"/change-status?action=PUBLISH&project="+q, ""))
		assert.Equal(t, http.StatusBadRequest, w.Code, q)
	}
	assert.Empty(t, f.agents.asked, "the catalog is not asked")
	w := serveAgent(t, mux, agentRequest(http.MethodGet, agentRoutesBase+"/draft?project=finance", ""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, [2]string{"finance", "triage"}, f.agents.asked[0])
}

// Every agent route answers the catalog being off as the core answers a module that is off,
// naming the AI Gateway.
func TestAgentRoutesReportTheCatalogOff(t *testing.T) {
	f := newAgentFixture(t)
	f.noAgents = true
	mux := f.agentRoutes()
	for _, route := range []string{
		"GET " + agentRoutesBase + "/draft", "PUT " + agentRoutesBase + "/draft",
		"GET " + agentRoutesBase + "/draft/definition", "PUT " + agentRoutesBase + "/draft/definition",
		"GET " + agentRoutesBase + "/draft/thumbnail", "DELETE " + agentRoutesBase + "/draft/thumbnail",
		"GET " + agentRoutesBase + "/draft/landing-page", "PUT " + agentRoutesBase + "/draft/landing-page",
		"DELETE " + agentRoutesBase + "/draft/landing-page",
		"GET " + agentRoutesBase + "/publication", "GET " + agentRoutesBase + "/publication/definition",
		"GET " + agentRoutesBase + "/publication/thumbnail", "GET " + agentRoutesBase + "/publication/landing-page",
		"POST " + agentRoutesBase + "/change-status",
		"GET /agents/triage/publications",
	} {
		t.Run(route, func(t *testing.T) {
			method, path, _ := strings.Cut(route, " ")
			body := `{"displayName":"D","version":"v1"}`
			if strings.HasSuffix(path, "/definition") {
				body = triageCard
			}
			query := "?project=finance"
			if strings.HasSuffix(path, "/change-status") {
				query += "&action=PUBLISH"
			}
			w := serveAgent(t, mux, agentRequest(method, path+query, body))
			assert.Equal(t, http.StatusNotImplemented, w.Code, w.Body.String())
			assert.JSONEq(t, `{"code":"module_disabled","module":"ai-gateway","message":"The ai-gateway module is not on in this deployment."}`, w.Body.String())
		})
	}
}

func TestAgentRoutesErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		name   string
		set    func(f *agentFixture)
		status int
		code   string
	}{
		{"unknown agent", func(f *agentFixture) { f.agents.err = agentcatalogv1.ErrNotFound }, http.StatusNotFound, CodeAgentNotFound},
		{"not A2A", func(f *agentFixture) { f.agents.err = agentcatalogv1.ErrNotA2A }, http.StatusBadRequest, httpx.ErrCodeInvalidInput},
		{"agents off on the portal", func(f *agentFixture) {
			f.onlyDraft(f.agentDraft(ptr(triageCard)))
			f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
				return false, &portalclient.Error{Failure: portalclient.FailureRejected, StatusCode: http.StatusNotFound}
			}
		}, http.StatusConflict, CodeAgentsNotEnabled},
		{"no card", func(f *agentFixture) { f.onlyDraft(f.agentDraft(nil)) }, http.StatusBadRequest, CodeDefinitionInvalid},
		{"no draft", func(f *agentFixture) { f.pubs.GetFunc = notFound }, http.StatusNotFound, CodeDraftNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentFixture(t)
			tc.set(f)
			w := serveAgent(t, f.agentRoutes(), agentRequest(http.MethodPost, agentRoutesBase+"/change-status?action=PUBLISH&project=finance", ""))
			assert.Equal(t, tc.status, w.Code, w.Body.String())
			assert.Equal(t, tc.code, decodeBody(t, w)["code"])
		})
	}
	t.Run("a stale revision", func(t *testing.T) {
		f := newAgentFixture(t)
		d := f.agentDraft(ptr(triageCard))
		f.onlyDraft(d)
		r := agentRequest(http.MethodPost, agentRoutesBase+"/change-status?action=PUBLISH&project=finance", "")
		r.Header.Set("If-Match", `"`+d.UpdatedAt.Add(time.Second).Format(time.RFC3339Nano)+`"`)
		w := serveAgent(t, f.agentRoutes(), r)
		assert.Equal(t, http.StatusPreconditionFailed, w.Code)
		assert.Equal(t, CodeListingChanged, decodeBody(t, w)["code"])
	})
	t.Run("a revision header that can't be read", func(t *testing.T) {
		f := newAgentFixture(t)
		r := agentRequest(http.MethodPost, agentRoutesBase+"/change-status?action=PUBLISH&project=finance", "")
		r.Header.Set("If-Match", "yesterday")
		w := serveAgent(t, f.agentRoutes(), r)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
}

// A first publish answers 201 with where the listing now is, project included; later ones 200.
func TestAgentRoutesPublishStatus(t *testing.T) {
	for _, created := range []bool{true, false} {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.pushes(!created)
		f.promotes(created)
		w := serveAgent(t, f.agentRoutes(), agentRequest(http.MethodPost, agentRoutesBase+"/change-status?action=PUBLISH&project=finance", ""))
		body := decodeBody(t, w)
		assert.Equal(t, StatusPublished, body["status"])
		assert.Equal(t, "triage", body["agentName"])
		assert.Equal(t, "finance", body["projectName"])
		assert.Equal(t, "Invoice Triage", body["agentCard"].(map[string]any)["name"])
		assert.Contains(t, body["viewUrl"], "/views/default/agent/triage")
		if created {
			require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
			assert.Equal(t, "/api/v1/ai-hubs/partners/agents/triage/publication?project=finance", w.Header().Get("Location"))
		} else {
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Empty(t, w.Header().Get("Location"))
		}
	}
}

func TestAgentRoutesDraft(t *testing.T) {
	f := newAgentFixture(t)
	d := f.agentDraft(ptr(triageCard))
	read := d.UpdatedAt
	f.onlyDraft(d)
	f.pubs.UpdateDraftFunc = func(_ context.Context, p *Publication, _ time.Time) error {
		p.UpdatedAt = read.Add(time.Second)
		return nil
	}
	mux := f.agentRoutes()
	etag := func(at time.Time) string { return `"` + at.UTC().Format(time.RFC3339Nano) + `"` }

	w := serveAgent(t, mux, agentRequest(http.MethodGet, agentRoutesBase+"/draft?project=finance", ""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, etag(read), w.Header().Get("ETag"))
	body := decodeBody(t, w)
	assert.Equal(t, "partners", body["portalHandle"])
	assert.Equal(t, "Invoice Triage", body["agentCard"].(map[string]any)["name"])
	assert.Len(t, body["agentCard"].(map[string]any)["skills"], 2)
	assert.Equal(t, false, body["hasThumbnail"])

	r := agentRequest(http.MethodPut, agentRoutesBase+"/draft?project=finance",
		`{"displayName":"Triage","version":"v2","cardUrl":"https://agent.example.com/card.json"}`)
	r.Header.Set("If-Match", etag(read))
	w = serveAgent(t, mux, r)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, etag(read.Add(time.Second)), w.Header().Get("ETag"))
	assert.Equal(t, "https://agent.example.com/card.json", decodeBody(t, w)["cardUrl"])

	w = serveAgent(t, mux, agentRequest(http.MethodPut, agentRoutesBase+"/draft/definition?project=finance", triageCard))
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.NotEmpty(t, w.Header().Get("ETag"))

	w = serveAgent(t, mux, agentRequest(http.MethodGet, agentRoutesBase+"/draft/definition?project=finance", ""))
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, triageCard, w.Body.String())

	w = serveAgent(t, mux, agentRequest(http.MethodPut, agentRoutesBase+"/draft/definition?project=finance", `[]`))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, CodeDefinitionInvalid, decodeBody(t, w)["code"])
	w = serveAgent(t, mux, agentRequest(http.MethodPut, agentRoutesBase+"/draft/definition?project=finance",
		strings.Repeat("x", MaxDefinitionBytes+1)))
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)

	w = serveAgent(t, mux, agentRequest(http.MethodPut, agentRoutesBase+"/draft?project=finance", `{`))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	w = serveAgent(t, mux, agentRequest(http.MethodPut, agentRoutesBase+"/draft?project=finance",
		`{"displayName":"T","version":"v1","cardUrl":"javascript:x"}`))
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestAgentRoutesUnpublishAndDeprecate(t *testing.T) {
	f := newAgentFixture(t)
	live := f.liveListing(StatusPublished)
	f.onlyLive(live)
	f.client.UpdateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error { return nil }
	f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return true, nil
	}
	f.pubs.DeprecateFunc = func(context.Context, string, uuid.UUID, string) (*Publication, error) {
		d := *live
		d.Status = ptr(StatusDeprecated)
		return &d, nil
	}
	f.pubs.DemoteFunc = func(context.Context, string, uuid.UUID, string) error { return nil }
	mux := f.agentRoutes()

	w := serveAgent(t, mux, agentRequest(http.MethodGet, agentRoutesBase+"/publication?project=finance", ""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotEmpty(t, w.Header().Get("ETag"))
	assert.Equal(t, "Partners", decodeBody(t, w)["portalName"])

	w = serveAgent(t, mux, agentRequest(http.MethodPost, agentRoutesBase+"/change-status?action=DEPRECATE&project=finance", ""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, StatusDeprecated, decodeBody(t, w)["status"])

	w = serveAgent(t, mux, agentRequest(http.MethodPost, agentRoutesBase+"/change-status?action=UNPUBLISH&project=finance", ""))
	assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())

	f.pubs.GetFunc = notFound
	w = serveAgent(t, mux, agentRequest(http.MethodPost, agentRoutesBase+"/change-status?action=UNPUBLISH&project=finance", ""))
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Equal(t, CodeStateConflict, decodeBody(t, w)["code"])
}

func TestAgentRoutesContent(t *testing.T) {
	f := newAgentFixture(t)
	d := f.agentDraft(nil)
	f.onlyDraft(d)
	f.pubs.PutDraftContentFunc = func(context.Context, string, uuid.UUID, string, *Content, string, *time.Time) (time.Time, error) {
		return d.UpdatedAt.Add(time.Second), nil
	}
	f.pubs.GetContentFunc = func(_ context.Context, _ string, _ uuid.UUID, kind string) (*Content, error) {
		return &Content{ContentType: "text/markdown", Content: []byte("# Triage")}, nil
	}
	mux := f.agentRoutes()
	w := serveAgent(t, mux, agentRequest(http.MethodPut, agentRoutesBase+"/draft/landing-page?project=finance", "# Triage"))
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.NotEmpty(t, w.Header().Get("ETag"))
	w = serveAgent(t, mux, agentRequest(http.MethodGet, agentRoutesBase+"/draft/landing-page?project=finance", ""))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "text/markdown; charset=utf-8", w.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "# Triage", w.Body.String())
	w = serveAgent(t, mux, agentRequest(http.MethodDelete, agentRoutesBase+"/draft/landing-page?project=finance", ""))
	assert.Equal(t, http.StatusNoContent, w.Code)
	w = serveAgent(t, mux, agentRequest(http.MethodPut, agentRoutesBase+"/draft/landing-page?project=finance",
		strings.Repeat("x", MaxLandingPageBytes+1)))
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	w = serveAgent(t, mux, agentRequest(http.MethodPut, agentRoutesBase+"/draft/thumbnail?project=finance", "not a form"))
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// The list says where the agent is listed and what a new listing starts from; the card keeps
// its numbers as written.
func TestAgentRoutesListPublications(t *testing.T) {
	const bigCard = `{"name":"Triage","capabilities":{"maxTokens":9223372036854775807,"ratio":0.1}}`
	f := newAgentFixture(t)
	f.agents.agent.Card = []byte(bigCard)
	live := f.liveListing(StatusPublished)
	f.pubs.ListByItemFunc = func(context.Context, string, uuid.UUID) ([]PublicationWithPortal, error) {
		return []PublicationWithPortal{{Publication: *live, Portal: *f.portal}}, nil
	}
	mux := f.agentRoutes()
	w := serveAgent(t, mux, agentRequest(http.MethodGet, "/agents/triage/publications?project=finance", ""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "9223372036854775807", "large numbers are not rounded")
	body := decodeBody(t, w)
	assert.EqualValues(t, 1, body["count"])
	assert.Equal(t, AgentCardReady, body["cardStatus"])
	assert.Equal(t, false, body["direct"])
	assert.Equal(t, "https://gw.example.com/triage", body["agentUrl"])
	assert.Equal(t, "https://gw.example.com/triage/.well-known/agent-card.json", body["cardUrl"])
	assert.Equal(t, "Triage", body["agentCard"].(map[string]any)["name"])
	item := body["list"].([]any)[0].(map[string]any)
	assert.Equal(t, "partners", item["portalHandle"])
	assert.Contains(t, item["viewUrl"], "/views/default/agent/triage")

	t.Run("an agent not exposed", func(t *testing.T) {
		f.agents.err = agentcatalogv1.ErrNotExposed
		f.agents.agent.Direct, f.agents.agent.URL, f.agents.agent.CardURL = true, "", ""
		w := serveAgent(t, mux, agentRequest(http.MethodGet, "/agents/triage/publications?project=finance", ""))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		body := decodeBody(t, w)
		assert.Equal(t, AgentNotExposed, body["cardStatus"])
		assert.Equal(t, true, body["direct"])
		assert.NotContains(t, body, "agentUrl")
		assert.NotContains(t, body, "cardUrl")
		assert.NotContains(t, body, "agentCard", "a card is offered only when ready")
	})
	t.Run("an agent whose card fetch failed", func(t *testing.T) {
		f.agents.err = agentcatalogv1.ErrCardFailed
		f.agents.agent.Direct, f.agents.agent.URL = true, ""
		f.agents.agent.CardURL = "https://agent.example.com/.well-known/agent-card.json"
		w := serveAgent(t, mux, agentRequest(http.MethodGet, "/agents/triage/publications?project=finance", ""))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		body := decodeBody(t, w)
		assert.Equal(t, "FAILED", body["cardStatus"])
		assert.Equal(t, "https://agent.example.com/.well-known/agent-card.json", body["cardUrl"], "the URL that needs fixing")
		assert.NotContains(t, body, "agentCard")
	})
	t.Run("an unknown agent", func(t *testing.T) {
		f.agents.err = agentcatalogv1.ErrNotFound
		w := serveAgent(t, mux, agentRequest(http.MethodGet, "/agents/triage/publications?project=finance", ""))
		assert.Equal(t, http.StatusNotFound, w.Code)
		assert.Equal(t, CodeAgentNotFound, decodeBody(t, w)["code"])
	})
}

func TestWriteAPIPortalErrorForAgents(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{ErrAgentNotFound, http.StatusNotFound, CodeAgentNotFound},
		{ErrAgentsNotEnabled, http.StatusConflict, CodeAgentsNotEnabled},
		{ErrAgentCatalogUnavailable, http.StatusNotImplemented, "module_disabled"},
	} {
		t.Run(tc.err.Error(), func(t *testing.T) {
			w := httptest.NewRecorder()
			writeAPIPortalError(w, httptest.NewRequest(http.MethodGet, "/", nil), tc.err, "fallback")
			assert.Equal(t, tc.status, w.Code)
			assert.Equal(t, tc.code, decodeBody(t, w)["code"])
		})
	}
}

// Taking an agent down from a portal with agents off answers 409, so the page can say why.
func TestAgentRoutesUnpublishWithAgentsOff(t *testing.T) {
	f := newAgentFixture(t)
	f.onlyLive(f.liveListing(StatusPublished))
	// Agents off: the delete's 404 alone reads as gone, and the portal then says it serves no agents.
	f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	f.client.ServesFunc = func(context.Context, portalclient.Target, portalclient.ListingKind) (bool, error) { return false, nil }
	w := serveAgent(t, f.agentRoutes(), agentRequest(http.MethodPost, agentRoutesBase+"/change-status?action=UNPUBLISH&project=finance", ""))
	assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	assert.Equal(t, CodeAgentsNotEnabled, decodeBody(t, w)["code"])
}
