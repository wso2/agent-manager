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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// failingPublishing is a PublishingService whose every operation fails with err.
type failingPublishing struct{ err error }

var _ PublishingService = failingPublishing{}

func (f failingPublishing) GetDraft(context.Context, string, string, string) (*Listing, error) {
	return nil, f.err
}

func (f failingPublishing) SaveDraft(context.Context, string, string, string, DraftInput) (*Listing, error) {
	return nil, f.err
}

func (f failingPublishing) GetDraftDefinition(context.Context, string, string, string) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingPublishing) ReplaceDraftDefinition(context.Context, string, string, string, []byte, ListingMatch) (time.Time, error) {
	return time.Time{}, f.err
}

func (f failingPublishing) GetPublication(context.Context, string, string, string) (*Listing, error) {
	return nil, f.err
}

func (f failingPublishing) GetPublicationDefinition(context.Context, string, string, string) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingPublishing) GetDraftSyncedDefinition(context.Context, string, string, string) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingPublishing) ReplaceDraftSyncedDefinition(context.Context, string, string, string, []byte, ListingMatch) (time.Time, error) {
	return time.Time{}, f.err
}

func (f failingPublishing) GetPublicationSyncedDefinition(context.Context, string, string, string) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingPublishing) Publish(context.Context, string, string, string, ListingMatch) (*Listing, bool, error) {
	return nil, false, f.err
}

func (f failingPublishing) Unpublish(context.Context, string, string, string, ListingMatch) error {
	return f.err
}

func (f failingPublishing) Deprecate(context.Context, string, string, string, ListingMatch) (*Listing, error) {
	return nil, f.err
}

func (f failingPublishing) GetDraftContent(context.Context, string, string, string, string) (*Content, error) {
	return nil, f.err
}

func (f failingPublishing) GetPublicationContent(context.Context, string, string, string, string) (*Content, error) {
	return nil, f.err
}

func (f failingPublishing) SaveDraftThumbnail(context.Context, string, string, string, string, []byte, ListingMatch) (time.Time, error) {
	return time.Time{}, f.err
}

func (f failingPublishing) SaveDraftLandingPage(context.Context, string, string, string, []byte, ListingMatch) (time.Time, error) {
	return time.Time{}, f.err
}

func (f failingPublishing) DeleteDraftContent(context.Context, string, string, string, string, ListingMatch) (time.Time, error) {
	return time.Time{}, f.err
}

func (f failingPublishing) ListForProxy(context.Context, string, string) ([]ListingSummary, string, error) {
	return nil, "", f.err
}

func (f failingPublishing) RemoveProxyListings(context.Context, string, string) error { return f.err }

// Every publishing route answers the service's error with its status and code.
func TestPublishingRoutesReportServiceErrors(t *testing.T) {
	mux := http.NewServeMux()
	RegisterMCPRoutes(muxRouter{mux}, NewMCPController(failingPublishing{err: ErrCatalogUnavailable}))
	const base = "/ai-hubs/partners/mcp-proxies/deepwiki"
	for _, route := range []string{
		"GET " + base + "/draft", "PUT " + base + "/draft",
		"GET " + base + "/draft/definition", "PUT " + base + "/draft/definition",
		"GET " + base + "/draft/synced-definition", "PUT " + base + "/draft/synced-definition",
		"GET " + base + "/draft/thumbnail", "DELETE " + base + "/draft/thumbnail",
		"GET " + base + "/draft/landing-page", "PUT " + base + "/draft/landing-page", "DELETE " + base + "/draft/landing-page",
		"GET " + base + "/publication", "GET " + base + "/publication/definition",
		"GET " + base + "/publication/synced-definition",
		"GET " + base + "/publication/thumbnail", "GET " + base + "/publication/landing-page",
		"POST " + base + "/change-status?action=PUBLISH", "POST " + base + "/change-status?action=UNPUBLISH",
		"POST " + base + "/change-status?action=DEPRECATE",
		"GET /mcp-proxies/deepwiki/publications",
	} {
		t.Run(route, func(t *testing.T) {
			method, path, _ := strings.Cut(route, " ")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(`{"displayName":"D","version":"v1"}`)))
			assert.Equal(t, http.StatusNotImplemented, w.Code)
			assert.JSONEq(t, `{"code":"module_disabled","module":"ai-gateway","message":"The ai-gateway module is not on in this deployment."}`, w.Body.String())
		})
	}
}

// recordedEvent is the event scope of a request, as the module host gives it to a route that
// raises a webhook event.
type recordedEvent struct{ data map[string]any }

func (e *recordedEvent) EventEnvironment(string)          {}
func (e *recordedEvent) EventProject(string)              {}
func (e *recordedEvent) EventData(key string, value any)  { e.data[key] = value }
func (e *recordedEvent) EventAlso(string, map[string]any) {}

// change-status needs a known action, refused before the service is asked; a known one is named
// on the route's audit record and webhook event.
func TestChangeStatusAction(t *testing.T) {
	mux := http.NewServeMux()
	// Any call to the service answers 412, so a refused action can't be mistaken for one that ran.
	RegisterMCPRoutes(muxRouter{mux}, NewMCPController(failingPublishing{err: ErrListingChanged}))
	const path = "/ai-hubs/partners/mcp-proxies/deepwiki/change-status"
	send := func(query string) (*httptest.ResponseRecorder, *recordedAudit, *recordedEvent) {
		audit, event := &recordedAudit{details: map[string]any{}}, &recordedEvent{data: map[string]any{}}
		r := httptest.NewRequest(http.MethodPost, path+query, nil)
		r = r.WithContext(modkit.WithEventScope(modkit.WithAuditScope(r.Context(), audit), event))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w, audit, event
	}
	for _, query := range []string{"", "?action=", "?action=publish", "?action=REPUBLISH", "?action=%20PUBLISH"} {
		w, audit, _ := send(query)
		assert.Equal(t, http.StatusBadRequest, w.Code, query)
		assert.Contains(t, w.Body.String(), "PUBLISH, UNPUBLISH or DEPRECATE", query)
		assert.Empty(t, audit.details, query)
	}
	for _, action := range []string{"PUBLISH", "UNPUBLISH", "DEPRECATE"} {
		w, audit, event := send("?action=" + action)
		assert.Equal(t, http.StatusPreconditionFailed, w.Code, action)
		assert.Equal(t, action, audit.details["action"], action)
		assert.Equal(t, action, event.data["action"], action)
	}
}

// An agent's change-status checks the project first, as every agent route does, then the action.
func TestAgentChangeStatusChecksTheProjectThenTheAction(t *testing.T) {
	f := newAgentFixture(t)
	mux := f.agentRoutes()
	w := serveAgent(t, mux, agentRequest(http.MethodPost, agentRoutesBase+"/change-status?action=PUBLISH", ""))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "project")
	w = serveAgent(t, mux, agentRequest(http.MethodPost, agentRoutesBase+"/change-status?project=finance&action=RETIRE", ""))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "PUBLISH, UNPUBLISH or DEPRECATE")
	assert.Empty(t, f.agents.asked, "the catalog is not asked")
}
