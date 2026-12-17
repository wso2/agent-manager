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
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// savedOK drops the revision a change returns, for tests that look only at its error.
func savedOK(_ time.Time, err error) error { return err }

func at(t time.Time) ListingMatch { return ListingMatch{Revision: &t} }

func TestListingMatchHeaders(t *testing.T) {
	when := time.Date(2026, 12, 14, 9, 30, 0, 123456000, time.UTC)
	for name, tc := range map[string]struct {
		ifMatch, ifNoneMatch string
		want                 ListingMatch
		wantErr              bool
	}{
		"none sent":          {},
		"an ETag":            {ifMatch: `"2026-12-14T09:30:00.123456Z"`, want: at(when)},
		"nothing there":      {ifNoneMatch: "*", want: ListingMatch{None: true}},
		"unquoted":           {ifMatch: "2026-12-14T09:30:00.123456Z", wantErr: true},
		"not a time":         {ifMatch: `"abc"`, wantErr: true},
		"a lone quote":       {ifMatch: `"`, wantErr: true},
		"an ETag to exclude": {ifNoneMatch: `"2026-12-14T09:30:00Z"`, wantErr: true},
		"both":               {ifMatch: `"2026-12-14T09:30:00Z"`, ifNoneMatch: "*", wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPut, "/", nil)
			r.Header.Set("If-Match", tc.ifMatch)
			r.Header.Set("If-None-Match", tc.ifNoneMatch)
			got, err := listingMatch(r)
			if tc.wantErr {
				require.ErrorIs(t, err, httpx.ErrInvalidInput)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
	// What a response sends is what a request takes back.
	w := httptest.NewRecorder()
	writeRevision(w, when)
	r := httptest.NewRequest(http.MethodPut, "/", nil)
	r.Header.Set("If-Match", w.Header().Get("ETag"))
	got, err := listingMatch(r)
	require.NoError(t, err)
	assert.True(t, got.Revision.Equal(when))
}

// Every change of a listing made from an outdated revision is refused, and nothing is written or sent.
func TestOutdatedChangesAreRefused(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	old := now.Add(-time.Minute)
	cases := map[string]struct {
		draft, live *time.Time
		match       ListingMatch
	}{
		"the draft changed":                     {draft: &now, match: at(old)},
		"the draft was published":               {live: &now, match: at(old)},
		"everything went":                       {match: at(old)},
		"a draft was made where there was none": {draft: &now, match: ListingMatch{None: true}},
		"it was published where it wasn't":      {live: &now, match: ListingMatch{None: true}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f, s, ctx := matchFixture(t, tc.draft, tc.live)
			_, err := s.SaveDraft(ctx, testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1", Match: tc.match})
			require.ErrorIs(t, err, ErrListingChanged, "details")
			if tc.match.None {
				return // asked only of the first step of a save
			}
			_, err = s.ReplaceDraftDefinition(ctx, testPortalOU, "partners", "deepwiki", []byte(twoTools), tc.match)
			require.ErrorIs(t, err, ErrListingChanged, "definition")
			_, err = s.ReplaceDraftSyncedDefinition(ctx, testPortalOU, "partners", "deepwiki", []byte(twoTools), tc.match)
			require.ErrorIs(t, err, ErrListingChanged, "synced definition")
			_, err = s.SaveDraftLandingPage(ctx, testPortalOU, "partners", "deepwiki", []byte("# Hi"), tc.match)
			require.ErrorIs(t, err, ErrListingChanged, "landing page")
			_, err = s.DeleteDraftContent(ctx, testPortalOU, "partners", "deepwiki", ContentImage, tc.match)
			require.ErrorIs(t, err, ErrListingChanged, "thumbnail")
			_, _, err = s.Publish(ctx, testPortalOU, "partners", "deepwiki", tc.match)
			require.ErrorIs(t, err, ErrListingChanged, "publish")
			assert.Empty(t, f.client.ExistsCalls())
		})
	}
}

// matchFixture is a service over a draft and a live listing last changed at those times; nil for none. Any write panics.
func matchFixture(t *testing.T, draft, live *time.Time) (*fixture, *publishingService, context.Context) {
	t.Helper()
	f := newFixture(t)
	f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
		when := live
		if isDraft {
			when = draft
		}
		if when == nil {
			return nil, gorm.ErrRecordNotFound
		}
		p := f.draft(twoTools)
		p.IsDraft, p.UpdatedAt = isDraft, *when
		return p, nil
	}
	return f, f.service(), context.Background()
}

// A draft may start from the published listing's revision, and each change returns the one to base the next on.
func TestChangesAtTheCurrentRevision(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	next := now.Add(time.Second)
	f, s, ctx := matchFixture(t, nil, &now)
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication, _ ListingMatch) error { p.UpdatedAt = next; return nil }
	l, err := s.SaveDraft(ctx, testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1", Match: at(now)})
	require.NoError(t, err)
	assert.Equal(t, next, l.Publication.UpdatedAt)

	f, s, ctx = matchFixture(t, &now, nil)
	f.pubs.UpdateDraftFunc = func(_ context.Context, p *Publication, readAt time.Time) error {
		assert.Equal(t, now, readAt)
		p.UpdatedAt = next
		return nil
	}
	saved, err := s.ReplaceDraftDefinition(ctx, testPortalOU, "partners", "deepwiki", []byte(twoTools), at(now))
	require.NoError(t, err)
	assert.Equal(t, next, saved)
	f.pubs.PutDraftContentFunc = func(_ context.Context, _ string, _ uuid.UUID, _ string, _ *Content, _ string, readAt *time.Time) (time.Time, error) {
		assert.Equal(t, now, *readAt)
		return next, nil
	}
	saved, err = s.SaveDraftLandingPage(ctx, testPortalOU, "partners", "deepwiki", []byte("# Hi"), at(now))
	require.NoError(t, err)
	assert.Equal(t, next, saved)
}

// A listing that changes between the check and the write is reported the same way, only to who asked for a revision.
func TestChangeDuringTheWrite(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	f, s, ctx := matchFixture(t, &now, nil)
	f.pubs.UpdateDraftFunc = func(context.Context, *Publication, time.Time) error { return httpx.ErrConflict }
	f.pubs.PutDraftContentFunc = func(context.Context, string, uuid.UUID, string, *Content, string, *time.Time) (time.Time, error) {
		return time.Time{}, httpx.ErrConflict
	}
	in := DraftInput{DisplayName: "D", Version: "v1", Match: at(now)}
	_, err := s.SaveDraft(ctx, testPortalOU, "partners", "deepwiki", in)
	require.ErrorIs(t, err, ErrListingChanged)
	_, err = s.ReplaceDraftDefinition(ctx, testPortalOU, "partners", "deepwiki", []byte(twoTools), at(now))
	require.ErrorIs(t, err, ErrListingChanged)
	_, err = s.SaveDraftLandingPage(ctx, testPortalOU, "partners", "deepwiki", []byte("# Hi"), at(now))
	require.ErrorIs(t, err, ErrListingChanged)
	_, err = s.ReplaceDraftDefinition(ctx, testPortalOU, "partners", "deepwiki", []byte(twoTools), ListingMatch{})
	require.ErrorIs(t, err, httpx.ErrConflict)

	f, s, ctx = matchFixture(t, nil, nil)
	f.pubs.CreateDraftFunc = func(context.Context, *Publication, ListingMatch) error { return httpx.ErrConflict }
	_, err = s.SaveDraft(ctx, testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1", Match: ListingMatch{None: true}})
	require.ErrorIs(t, err, ErrListingChanged)
}

// The routes read the headers, answer 412 with the code, and refuse a header they can't read before any change.
func TestListingMatchOverHTTP(t *testing.T) {
	mux := http.NewServeMux()
	RegisterMCPRoutes(muxRouter{mux}, NewMCPController(failingPublishing{err: ErrListingChanged}))
	const base = "/ai-hubs/partners/mcp-proxies/deepwiki"
	for _, route := range []string{
		"PUT " + base + "/draft", "PUT " + base + "/draft/definition", "PUT " + base + "/draft/synced-definition",
		"PUT " + base + "/draft/landing-page", "DELETE " + base + "/draft/thumbnail",
		"POST " + base + "/change-status?action=PUBLISH", "POST " + base + "/change-status?action=UNPUBLISH",
		"POST " + base + "/change-status?action=DEPRECATE",
	} {
		method, path, _ := strings.Cut(route, " ")
		do := func(ifMatch string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, path, strings.NewReader(`{"displayName":"D","version":"v1"}`))
			r.Header.Set("If-Match", ifMatch)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			return w
		}
		w := do(`"2026-12-14T09:30:00Z"`)
		assert.Equal(t, http.StatusPreconditionFailed, w.Code, route)
		assert.Contains(t, w.Body.String(), CodeListingChanged, route)
		assert.Equal(t, http.StatusBadRequest, do("nonsense").Code, route)
	}
}

// Unpublish and Deprecate act only on the published listing the caller saw; one that is not published stays a
// state conflict, as on Platform API.
func TestUnpublishAndDeprecateTheListingSeen(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	old := now.Add(-time.Minute)
	f, s, ctx := matchFixture(t, nil, &now)
	require.ErrorIs(t, s.Unpublish(ctx, testPortalOU, "partners", "deepwiki", at(old)), ErrListingChanged)
	_, err := s.Deprecate(ctx, testPortalOU, "partners", "deepwiki", at(old))
	require.ErrorIs(t, err, ErrListingChanged)
	assert.Empty(t, f.client.DeleteCalls())
	assert.Empty(t, f.client.UpdateCalls())

	f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return true, nil
	}
	f.pubs.DemoteFunc = func(context.Context, string, uuid.UUID, string) error { return nil }
	require.NoError(t, s.Unpublish(ctx, testPortalOU, "partners", "deepwiki", at(now)))

	_, s, ctx = matchFixture(t, nil, nil)
	require.ErrorIs(t, s.Unpublish(ctx, testPortalOU, "partners", "deepwiki", at(old)), ErrStateConflict)
	_, err = s.Deprecate(ctx, testPortalOU, "partners", "deepwiki", at(old))
	require.ErrorIs(t, err, ErrStateConflict)
}
