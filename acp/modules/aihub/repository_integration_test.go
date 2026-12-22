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
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/db"
	"github.com/wso2/agent-manager/acp/db/dbtest"
	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
)

func newTestPortal(t *testing.T, repo PortalRepository, orgID, handle string) *Portal {
	t.Helper()
	p := &Portal{
		OrgID: orgID, Handle: handle, DisplayName: handle, URL: "https://" + handle + ".example.com",
		Status: PortalStatusActive,
	}
	require.NoError(t, repo.Create(context.Background(), p, nil))
	return p
}

func newTestDraft(t *testing.T, repo PublicationRepository, orgID string, portalID, itemID uuid.UUID, version string) *Publication {
	t.Helper()
	def := `{"tools":[]}`
	p := &Publication{
		OrgID: orgID, PortalID: portalID, ItemID: itemID, Kind: KindMCPProxy,
		DisplayName: "Weather", Version: version,
		Definition: &def,
	}
	require.NoError(t, repo.CreateDraft(context.Background(), p, ListingMatch{}))
	return p
}

func TestPortalRepositoryCreateUpdateDelete(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	repo := NewPortalRepository(db.GetDB())

	p := newTestPortal(t, repo, orgID, "dev-portal")
	dup := &Portal{
		OrgID: orgID, Handle: "dev-portal", DisplayName: "x", URL: "https://x",
		Status: PortalStatusActive,
	}
	assert.ErrorIs(t, repo.Create(ctx, dup, nil), ErrPortalHandleTaken)
	sameURL := &Portal{
		OrgID: orgID, Handle: "dev-portal-again", DisplayName: "x", URL: p.URL,
		Status: PortalStatusActive,
	}
	assert.ErrorIs(t, repo.Create(ctx, sameURL, nil), ErrPortalURLTaken, "one registration per portal per organization")
	other := newTestPortal(t, repo, orgID, "other-portal")
	clash := *other
	clash.URL = p.URL
	assert.ErrorIs(t, repo.Update(ctx, &clash, other.UpdatedAt, nil), ErrPortalURLTaken, "an update can't take another's URL")

	got, err := repo.GetByHandle(ctx, orgID, "dev-portal")
	require.NoError(t, err)
	readAt := got.UpdatedAt

	got.DisplayName = "Developer portal"
	require.NoError(t, repo.Update(ctx, got, readAt, nil))
	// A second writer that read before the first update loses.
	stale := *got
	stale.DisplayName = "stale"
	assert.ErrorIs(t, repo.Update(ctx, &stale, readAt, nil), httpx.ErrConflict)

	require.NoError(t, repo.UpdateStatus(ctx, orgID, p.ID, PortalStatusFailed))
	got, err = repo.GetByHandle(ctx, orgID, "dev-portal")
	require.NoError(t, err)
	assert.Equal(t, "Developer portal", got.DisplayName)
	assert.Equal(t, PortalStatusFailed, got.Status)

	list, total, err := repo.List(ctx, orgID, PortalListQuery{Limit: 20})
	require.NoError(t, err)
	assert.Len(t, list, 2)
	assert.EqualValues(t, 2, total)

	deleted, err := repo.Delete(ctx, orgID, p.ID, nil)
	require.NoError(t, err)
	assert.True(t, deleted)
	deleted, err = repo.Delete(ctx, orgID, p.ID, nil)
	require.NoError(t, err)
	assert.False(t, deleted)
}

func TestPortalRepositoryIsolatesOrganizations(t *testing.T) {
	ctx := context.Background()
	repo := NewPortalRepository(db.GetDB())
	orgA, orgB := dbtest.Org(t, db.GetDB()), dbtest.Org(t, db.GetDB())
	newTestPortal(t, repo, orgA, "shared-handle")
	newTestPortal(t, repo, orgB, "shared-handle") // same handle and URL: another organization may register the same portal

	_, err := repo.GetByHandle(ctx, orgB, "missing")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
	list, total, err := repo.List(ctx, orgA, PortalListQuery{Limit: 20})
	require.NoError(t, err)
	assert.Len(t, list, 1)
	assert.EqualValues(t, 1, total)
	_, err = repo.GetByURL(ctx, orgB, "https://missing.example.com")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

// The list is searched, sorted and paged in SQL, as the API Control Plane's portal list is: the
// search matches the name or handle in any case, with LIKE wildcards taken literally; the default
// order is newest first, ties by handle; the total counts every match, not just the page.
func TestPortalRepositoryListSearchesSortsAndPages(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	repo := NewPortalRepository(db.GetDB())
	names := map[string]string{"alpha": "Partners Hub", "beta": "Internal", "gamma": "50% off_store", "delta": "Partners EU"}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, h := range []string{"alpha", "beta", "gamma", "delta"} {
		p := newTestPortal(t, repo, orgID, h)
		require.NoError(t, db.GetDB().Model(&Portal{}).Where("id = ?", p.ID).
			Updates(map[string]any{"display_name": names[h], "created_at": base.Add(time.Duration(i) * time.Hour)}).Error)
	}
	handles := func(q PortalListQuery) ([]string, int64) {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 20
		}
		list, total, err := repo.List(ctx, orgID, q)
		require.NoError(t, err)
		out := make([]string, 0, len(list))
		for _, p := range list {
			out = append(out, p.Handle)
		}
		return out, total
	}

	got, total := handles(PortalListQuery{})
	assert.Equal(t, []string{"delta", "gamma", "beta", "alpha"}, got, "newest first by default")
	assert.EqualValues(t, 4, total)
	got, _ = handles(PortalListQuery{SortBy: "name", SortOrder: "ASC"})
	assert.Equal(t, []string{"gamma", "beta", "delta", "alpha"}, got)
	got, _ = handles(PortalListQuery{SortBy: "url; DROP TABLE x", SortOrder: "sideways"})
	assert.Equal(t, []string{"delta", "gamma", "beta", "alpha"}, got, "unknown sort values fall back to the default")

	got, total = handles(PortalListQuery{Search: "PARTNERS"})
	assert.Equal(t, []string{"delta", "alpha"}, got)
	assert.EqualValues(t, 2, total)
	got, _ = handles(PortalListQuery{Search: "et"})
	assert.Equal(t, []string{"beta"}, got, "the handle matches")
	got, _ = handles(PortalListQuery{Search: "%"})
	assert.Equal(t, []string{"gamma"}, got, "a % is literal")
	got, _ = handles(PortalListQuery{Search: "o_f"})
	assert.Empty(t, got, "a _ is literal")
	got, _ = handles(PortalListQuery{Search: "example.com"})
	assert.Empty(t, got, "the URL is not searched, as in the API Control Plane")

	got, total = handles(PortalListQuery{Limit: 2, Offset: 1})
	assert.Equal(t, []string{"gamma", "beta"}, got)
	assert.EqualValues(t, 4, total, "the total is every match, not the page")

	byURL, err := repo.GetByURL(ctx, orgID, "https://beta.example.com")
	require.NoError(t, err)
	assert.Equal(t, "beta", byURL.Handle)
}

// A draft is made only over the published listing it is based on, also when that one is published after the
// caller looked: the check is made with the insert, and a refused draft isn't left behind.
func TestCreateDraftChecksThePublishedListing(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	repo := NewPublicationRepository(db.GetDB())
	portal := newTestPortal(t, NewPortalRepository(db.GetDB()), orgID, "match-portal")
	itemID := newID()
	create := func(match ListingMatch) error {
		return repo.CreateDraft(ctx, &Publication{
			OrgID: orgID, PortalID: portal.ID, ItemID: itemID,
			Kind: KindMCPProxy, DisplayName: "W", Version: "v2",
		}, match)
	}
	publish := func() time.Time {
		draft, err := repo.Get(ctx, orgID, itemID, portal.ID, true)
		require.NoError(t, err)
		live, _, err := repo.Promote(ctx, orgID, draft.ID, draft.UpdatedAt, "alice")
		require.NoError(t, err)
		return live.UpdatedAt
	}
	noDraft := func() {
		t.Helper()
		_, err := repo.Get(ctx, orgID, itemID, portal.ID, true)
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	}

	require.NoError(t, create(ListingMatch{None: true}))
	first := publish()
	require.ErrorIs(t, create(ListingMatch{None: true}), ErrListingChanged, "it was published since")
	noDraft()
	require.NoError(t, create(ListingMatch{Revision: &first}))
	second := publish()
	require.ErrorIs(t, create(ListingMatch{Revision: &first}), ErrListingChanged, "it was published again since")
	noDraft()
	require.NoError(t, create(ListingMatch{Revision: &second}))
}

func TestPublicationRepositoryDraftPublishRepublishUnpublish(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portals := NewPortalRepository(db.GetDB())
	repo := NewPublicationRepository(db.GetDB())
	portal := newTestPortal(t, portals, orgID, "pub-portal")
	itemID := newID()

	// Draft, then first publish: the draft becomes the live listing.
	draft := newTestDraft(t, repo, orgID, portal.ID, itemID, "v1")
	assert.ErrorIs(t, repo.CreateDraft(ctx, &Publication{
		OrgID: orgID, PortalID: portal.ID, ItemID: itemID,
		Kind: KindMCPProxy, DisplayName: "W", Version: "v1",
	}, ListingMatch{}),
		httpx.ErrConflict, "one draft per artifact and portal")

	draft.Version = "v1.1"
	readAt := draft.UpdatedAt
	require.NoError(t, repo.UpdateDraft(ctx, draft, readAt))
	assert.ErrorIs(t, repo.UpdateDraft(ctx, draft, readAt), httpx.ErrConflict)

	_, _, err := repo.Promote(ctx, orgID, draft.ID, readAt, "alice")
	assert.ErrorIs(t, err, ErrDraftChanged, "promoting an outdated draft")

	live, created, err := repo.Promote(ctx, orgID, draft.ID, draft.UpdatedAt, "alice")
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, draft.ID, live.ID)
	assert.Equal(t, "v1.1", live.Version)
	require.NotNil(t, live.Status)
	assert.Equal(t, StatusPublished, *live.Status)

	// Republish: a new draft replaces the live listing's contents and goes.
	draft2 := newTestDraft(t, repo, orgID, portal.ID, itemID, "v2")
	live2, created, err := repo.Promote(ctx, orgID, draft2.ID, draft2.UpdatedAt, "bob")
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, live.ID, live2.ID)
	assert.Equal(t, "v2", live2.Version)
	_, err = repo.Get(ctx, orgID, itemID, portal.ID, true)
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound), "the draft is gone after republish")

	listed, err := repo.ListByItem(ctx, orgID, itemID)
	require.NoError(t, err)
	require.Len(t, listed, 1)

	// Unpublish without a draft: the listing turns back into a draft.
	require.NoError(t, repo.Demote(ctx, orgID, live2.ID, "bob"))
	back, err := repo.Get(ctx, orgID, itemID, portal.ID, true)
	require.NoError(t, err)
	assert.Equal(t, "v2", back.Version)
	assert.Nil(t, back.Status)

	// Unpublish with a draft: the draft wins and the live row goes.
	live3, _, err := repo.Promote(ctx, orgID, back.ID, back.UpdatedAt, "bob")
	require.NoError(t, err)
	newTestDraft(t, repo, orgID, portal.ID, itemID, "v3")
	require.NoError(t, repo.Demote(ctx, orgID, live3.ID, "bob"))
	kept, err := repo.Get(ctx, orgID, itemID, portal.ID, true)
	require.NoError(t, err)
	assert.Equal(t, "v3", kept.Version)

	// Deleting the portal takes its drafts with it.
	deleted, err := portals.Delete(ctx, orgID, portal.ID, nil)
	require.NoError(t, err)
	assert.True(t, deleted)
	listed, err = repo.ListByItem(ctx, orgID, itemID)
	require.NoError(t, err)
	assert.Empty(t, listed)
}

// A deleted agent leaves nothing behind: its drafts, live listings and their
// content go; another item's listing on the same portal stays.
func TestPublicationRepositoryDeleteByItem(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portals := NewPortalRepository(db.GetDB())
	repo := NewPublicationRepository(db.GetDB())
	p1 := newTestPortal(t, portals, orgID, "byitem-a")
	p2 := newTestPortal(t, portals, orgID, "byitem-b")
	agentID, otherID := newID(), newID()

	card := `{"name":"Triage"}`
	live := &Publication{
		OrgID: orgID, PortalID: p1.ID, ItemID: agentID, Kind: KindAgent,
		DisplayName: "Triage", Version: "v1",
		Definition: &card,
	}
	require.NoError(t, repo.CreateDraft(ctx, live, ListingMatch{}))
	require.NoError(t, savedOK(repo.PutDraftContent(ctx, orgID, live.ID, ContentMarketing,
		&Content{ContentType: "text/markdown", Content: []byte("# Triage")}, "alice", nil)))
	// Saving content changes the draft: publish what is stored now.
	live, err := repo.Get(ctx, orgID, agentID, p1.ID, true)
	require.NoError(t, err)
	promoted, _, err := repo.Promote(ctx, orgID, live.ID, live.UpdatedAt, "alice")
	require.NoError(t, err)
	newTestDraft(t, repo, orgID, p2.ID, agentID, "v2")
	newTestDraft(t, repo, orgID, p1.ID, otherID, "v1")

	require.NoError(t, repo.DeleteByItem(ctx, orgID, agentID))
	listed, err := repo.ListByItem(ctx, orgID, agentID)
	require.NoError(t, err)
	assert.Empty(t, listed)
	_, err = repo.GetContent(ctx, orgID, promoted.ID, ContentMarketing)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "the content goes with its listing")
	others, err := repo.ListByItem(ctx, orgID, otherID)
	require.NoError(t, err)
	assert.Len(t, others, 1)
}

// The timestamp checks above compare what was read with what is stored, so
// the stored precision must survive the round trip.
func TestPortalRepositoryTimestampRoundTrip(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	repo := NewPortalRepository(db.GetDB())
	p := newTestPortal(t, repo, orgID, "ts-portal")
	got, err := repo.GetByHandle(ctx, orgID, "ts-portal")
	require.NoError(t, err)
	assert.True(t, got.UpdatedAt.Equal(p.UpdatedAt), "stored %s, read %s", p.UpdatedAt.Format(time.RFC3339Nano),
		got.UpdatedAt.Format(time.RFC3339Nano))
}

// A portal and its shared key are written together: when the step that stores
// the key fails, the portal row is rolled back with it.
func TestPortalRepositoryCreateRollsBackWithItsTxStep(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	repo := NewPortalRepository(db.GetDB())
	boom := errors.New("secret store down")
	p := &Portal{
		OrgID: orgID, Handle: "rolled-back", DisplayName: "x", URL: "https://x",
		Status: PortalStatusActive,
	}
	ran := false
	err := repo.Create(ctx, p, func(tx *gorm.DB) error {
		ran = true
		var n int64
		require.NoError(t, tx.Model(&Portal{}).Where("org_id = ? AND handle = ?", orgID, "rolled-back").Count(&n).Error)
		assert.Equal(t, int64(1), n, "the step runs inside the transaction that inserted the row")
		return boom
	})
	require.ErrorIs(t, err, boom)
	assert.True(t, ran)
	_, err = repo.GetByHandle(ctx, orgID, "rolled-back")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "nothing is left behind")
}

func TestPublicationRepositoryDetailsRoundTrip(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portal := newTestPortal(t, NewPortalRepository(db.GetDB()), orgID, "details-portal")
	repo := NewPublicationRepository(db.GetDB())
	itemID := newID()

	draft := newTestDraft(t, repo, orgID, portal.ID, itemID, "v1")
	got, err := repo.Get(ctx, orgID, itemID, portal.ID, true)
	require.NoError(t, err)
	assert.Equal(t, AgentVisibilityVisible, got.AgentVisibility, "an unset visibility is stored as VISIBLE")
	assert.Nil(t, got.Tags)
	assert.Nil(t, got.ProductionURL, "no production URL set: the gateway URL")
	assert.Nil(t, got.SandboxURL)
	assert.Empty(t, got.Plans)

	owner := "dev@example.com"
	draft.AgentVisibility, draft.Tags, draft.Labels, draft.TechnicalOwnerEmail = AgentVisibilityHidden, []string{"a", "b"}, []string{}, &owner
	prod, sandbox := "https://api.example.com/v1", "https://sandbox.example.com/v1"
	draft.ProductionURL, draft.SandboxURL = &prod, &sandbox
	// Sorted by name, whatever the order they are given in.
	silver := PublicationPlan{SubscriptionPlanID: newID().String(), PlanHandle: "a-silver", DisplayName: "Silver"}
	gold := PublicationPlan{SubscriptionPlanID: newID().String(), PlanHandle: "z-gold", DisplayName: "gold"}
	draft.Plans = []PublicationPlan{silver, gold}
	require.NoError(t, repo.UpdateDraft(ctx, draft, draft.UpdatedAt))
	got, err = repo.Get(ctx, orgID, itemID, portal.ID, true)
	require.NoError(t, err)
	assert.Equal(t, AgentVisibilityHidden, got.AgentVisibility)
	assert.Equal(t, []string{"a", "b"}, got.Tags)
	assert.Equal(t, []string{}, got.Labels)
	assert.Equal(t, owner, *got.TechnicalOwnerEmail)
	assert.Equal(t, prod, *got.ProductionURL)
	assert.Equal(t, sandbox, *got.SandboxURL)
	assert.Equal(t, []string{"z-gold", "a-silver"}, got.PlanHandles())
	assert.Equal(t, draft.PlanHandles(), got.PlanHandles(), "a save answers in the order a read does")

	// Publishing carries the details to the live listing.
	live, _, err := repo.Promote(ctx, orgID, draft.ID, got.UpdatedAt, "alice")
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, live.Tags)
	assert.Equal(t, prod, *live.ProductionURL)
	assert.Equal(t, sandbox, *live.SandboxURL)
	assert.Equal(t, []string{"z-gold", "a-silver"}, live.PlanHandles())
	draft2 := newTestDraft(t, repo, orgID, portal.ID, itemID, "v2")
	draft2.Tags = []string{"c"}
	synced := `{"tools":[{"name":"a"},{"name":"b"}],"resources":[],"prompts":[]}`
	draft2.SyncedDefinition = &synced
	require.NoError(t, repo.UpdateDraft(ctx, draft2, draft2.UpdatedAt))
	_, _, err = repo.Promote(ctx, orgID, draft2.ID, draft2.UpdatedAt, "bob")
	require.NoError(t, err)
	got, err = repo.Get(ctx, orgID, itemID, portal.ID, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"c"}, got.Tags)
	assert.Nil(t, got.ProductionURL, "a republish takes the draft's URLs, none here")
	assert.Nil(t, got.SandboxURL)
	assert.Empty(t, got.Plans, "a republish takes the draft's plans: none")
	assert.Equal(t, AgentVisibilityVisible, got.AgentVisibility)
	assert.Equal(t, "bob", valueOrEmpty(got.UpdatedBy))
	require.NotNil(t, got.SyncedDefinition, "a republish takes what the draft was synced with")
	assert.JSONEq(t, synced, *got.SyncedDefinition)
}

func TestPublicationRepositoryContentFollowsTheDraft(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portals := NewPortalRepository(db.GetDB())
	portal := newTestPortal(t, portals, orgID, "content-portal")
	repo := NewPublicationRepository(db.GetDB())
	itemID := newID()

	draft := newTestDraft(t, repo, orgID, portal.ID, itemID, "v1")
	before := draft.UpdatedAt
	time.Sleep(2 * time.Millisecond)
	require.NoError(t, savedOK(repo.PutDraftContent(ctx, orgID, draft.ID, ContentImage,
		&Content{ContentType: "image/png", Content: []byte{0x89, 'P', 'N', 'G', 0, 1}}, "alice", nil)))
	require.NoError(t, savedOK(repo.PutDraftContent(ctx, orgID, draft.ID, ContentMarketing,
		&Content{ContentType: "text/markdown", Content: []byte("# v1")}, "alice", nil)))
	got, err := repo.Get(ctx, orgID, itemID, portal.ID, true)
	require.NoError(t, err)
	assert.True(t, got.UpdatedAt.After(before), "saving content marks the draft as changed")
	_, _, err = repo.Promote(ctx, orgID, draft.ID, before, "alice")
	assert.ErrorIs(t, err, ErrDraftChanged, "a publish that read the draft before the content changed fails")

	kinds, err := repo.ContentTypes(ctx, orgID, draft.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{ContentAPIDefinition, ContentImage, ContentMarketing}, kinds)
	thumb, err := repo.GetContent(ctx, orgID, draft.ID, ContentImage)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x89, 'P', 'N', 'G', 0, 1}, thumb.Content, "binary content round-trips")

	// First publish: the row, and so its content, becomes live.
	live, _, err := repo.Promote(ctx, orgID, draft.ID, got.UpdatedAt, "alice")
	require.NoError(t, err)
	kinds, err = repo.ContentTypes(ctx, orgID, live.ID)
	require.NoError(t, err)
	assert.Len(t, kinds, 3)

	// Republish with only a landing page: the live thumbnail goes, the new page replaces the old one.
	draft2 := newTestDraft(t, repo, orgID, portal.ID, itemID, "v2")
	require.NoError(t, savedOK(repo.PutDraftContent(ctx, orgID, draft2.ID, ContentMarketing,
		&Content{ContentType: "text/markdown", Content: []byte("# v2")}, "bob", nil)))
	d2, err := repo.Get(ctx, orgID, itemID, portal.ID, true)
	require.NoError(t, err)
	_, _, err = repo.Promote(ctx, orgID, d2.ID, d2.UpdatedAt, "bob")
	require.NoError(t, err)
	kinds, err = repo.ContentTypes(ctx, orgID, live.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{ContentAPIDefinition, ContentMarketing}, kinds)
	page, err := repo.GetContent(ctx, orgID, live.ID, ContentMarketing)
	require.NoError(t, err)
	assert.Equal(t, "# v2", string(page.Content))

	// Removing content; a gone draft is reported.
	draft3 := newTestDraft(t, repo, orgID, portal.ID, itemID, "v3")
	require.NoError(t, savedOK(repo.PutDraftContent(ctx, orgID, draft3.ID, ContentImage,
		&Content{ContentType: "image/png", Content: []byte("x")}, "bob", nil)))
	require.NoError(t, savedOK(repo.PutDraftContent(ctx, orgID, draft3.ID, ContentImage, nil, "bob", nil)))
	_, err = repo.GetContent(ctx, orgID, draft3.ID, ContentImage)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.ErrorIs(t, savedOK(repo.PutDraftContent(ctx, orgID, newID(), ContentImage, nil, "bob", nil)), gorm.ErrRecordNotFound)
	// With a revision, only the draft as it was then.
	outdated := draft3.UpdatedAt
	savedAt, err := repo.PutDraftContent(ctx, orgID, draft3.ID, ContentImage, nil, "bob", nil)
	require.NoError(t, err)
	assert.ErrorIs(t, savedOK(repo.PutDraftContent(ctx, orgID, draft3.ID, ContentImage, nil, "bob", &outdated)), httpx.ErrConflict)
	require.NoError(t, savedOK(repo.PutDraftContent(ctx, orgID, draft3.ID, ContentImage, nil, "bob", &savedAt)))

	// Unpublish with a draft removes the live row and its content with it.
	require.NoError(t, repo.Demote(ctx, orgID, live.ID, "bob"))
	_, err = repo.GetContent(ctx, orgID, live.ID, ContentMarketing)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestPublicationRepositoryDeprecate(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portal := newTestPortal(t, NewPortalRepository(db.GetDB()), orgID, "deprecate-portal")
	repo := NewPublicationRepository(db.GetDB())
	itemID := newID()

	draft := newTestDraft(t, repo, orgID, portal.ID, itemID, "v1")
	_, err := repo.Deprecate(ctx, orgID, draft.ID, "alice")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "a draft cannot be deprecated")

	live, _, err := repo.Promote(ctx, orgID, draft.ID, draft.UpdatedAt, "alice")
	require.NoError(t, err)
	dep, err := repo.Deprecate(ctx, orgID, live.ID, "bob")
	require.NoError(t, err)
	assert.Equal(t, StatusDeprecated, *dep.Status)
	assert.Equal(t, "bob", *dep.UpdatedBy)
	_, err = repo.Deprecate(ctx, orgID, live.ID, "bob")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "only a PUBLISHED listing can be deprecated")

	// Publishing again lifts the deprecation.
	draft2 := newTestDraft(t, repo, orgID, portal.ID, itemID, "v2")
	again, _, err := repo.Promote(ctx, orgID, draft2.ID, draft2.UpdatedAt, "carol")
	require.NoError(t, err)
	assert.Equal(t, StatusPublished, *again.Status)

	// The live listing of another organization is out of reach.
	other := dbtest.Org(t, db.GetDB())
	_, err = repo.Deprecate(ctx, other, live.ID, "mallory")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

// As Platform API: a portal can be deleted while something is published to it
// (its listing records go; the portal is not called), and its URL can change
// while listings are live.
func TestPortalRepositoryDeleteAndURLChangeWhileLive(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portals := NewPortalRepository(db.GetDB())
	repo := NewPublicationRepository(db.GetDB())
	p := newTestPortal(t, portals, orgID, "live-portal")
	itemID := newID()
	draft := newTestDraft(t, repo, orgID, p.ID, itemID, "v1")
	_, _, err := repo.Promote(ctx, orgID, draft.ID, draft.UpdatedAt, "alice")
	require.NoError(t, err)
	newTestDraft(t, repo, orgID, p.ID, itemID, "v2")

	moved := *p
	moved.URL = "https://elsewhere.example.com"
	require.NoError(t, portals.Update(ctx, &moved, p.UpdatedAt, nil))

	deleted, err := portals.Delete(ctx, orgID, p.ID, nil)
	require.NoError(t, err)
	assert.True(t, deleted)
	listed, err := repo.ListByItem(ctx, orgID, itemID)
	require.NoError(t, err)
	assert.Empty(t, listed, "the live listing and the draft records went with the portal")
}

// A draft saved for a portal deleted after it was read is "portal not found", not
// a server error.
func TestPublicationRepositoryDraftForADeletedPortal(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portals := NewPortalRepository(db.GetDB())
	repo := NewPublicationRepository(db.GetDB())
	p := newTestPortal(t, portals, orgID, "gone-portal")
	deleted, err := portals.Delete(ctx, orgID, p.ID, nil)
	require.NoError(t, err)
	require.True(t, deleted)
	def := `{"tools":[]}`
	err = repo.CreateDraft(ctx, &Publication{
		OrgID: orgID, PortalID: p.ID, ItemID: newID(), Kind: KindMCPProxy,
		DisplayName: "Weather", Version: "v1",
		Definition: &def,
	}, ListingMatch{})
	assert.ErrorIs(t, err, ErrPortalNotFound)
}

// Every publication method stays inside its organization: another organization, given the
// right ids, reads nothing and changes nothing.
func TestPublicationRepositoryIsolatesOrganizations(t *testing.T) {
	ctx := context.Background()
	orgA, orgB := dbtest.Org(t, db.GetDB()), dbtest.Org(t, db.GetDB())
	portals := NewPortalRepository(db.GetDB())
	repo := NewPublicationRepository(db.GetDB())
	portal := newTestPortal(t, portals, orgA, "iso-portal")
	itemID := newID()
	draft := newTestDraft(t, repo, orgA, portal.ID, itemID, "v1")

	_, err := repo.Get(ctx, orgB, itemID, portal.ID, true)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "get")
	list, err := repo.ListByItem(ctx, orgB, itemID)
	require.NoError(t, err)
	assert.Empty(t, list, "list")
	_, _, err = repo.Promote(ctx, orgB, draft.ID, draft.UpdatedAt, "mallory")
	assert.Error(t, err, "promote")
	err = savedOK(repo.PutDraftContent(ctx, orgB, draft.ID, ContentMarketing, &Content{ContentType: "text/markdown", Content: []byte("x")}, "mallory", nil))
	assert.Error(t, err, "content")
	require.NoError(t, repo.DeleteByItem(ctx, orgB, itemID), "a delete in another organization is a no-op")

	still, err := repo.Get(ctx, orgA, itemID, portal.ID, true)
	require.NoError(t, err, "the draft is untouched")
	assert.True(t, draft.UpdatedAt.Equal(still.UpdatedAt), "not changed")
	_, err = repo.GetContent(ctx, orgA, draft.ID, ContentMarketing)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	live, _, err := repo.Promote(ctx, orgA, draft.ID, draft.UpdatedAt, "alice")
	require.NoError(t, err)
	assert.Error(t, repo.Demote(ctx, orgB, live.ID, "mallory"), "demote")
	_, err = repo.Get(ctx, orgA, itemID, portal.ID, false)
	assert.NoError(t, err, "still published")
}

// DeleteDraft removes one draft and its content, only in its organization, and leaves a
// published listing alone.
func TestPublicationRepositoryDeleteDraft(t *testing.T) {
	ctx := context.Background()
	orgID, other := dbtest.Org(t, db.GetDB()), dbtest.Org(t, db.GetDB())
	portals := NewPortalRepository(db.GetDB())
	repo := NewPublicationRepository(db.GetDB())
	portal := newTestPortal(t, portals, orgID, "del-draft-portal")
	itemID := newID()
	draft := newTestDraft(t, repo, orgID, portal.ID, itemID, "v1")
	require.NoError(t, savedOK(repo.PutDraftContent(ctx, orgID, draft.ID, ContentMarketing, &Content{ContentType: "text/markdown", Content: []byte("x")}, "alice", nil)))

	require.NoError(t, repo.DeleteDraft(ctx, other, draft.ID, draft.UpdatedAt))
	require.NoError(t, repo.DeleteDraft(ctx, orgID, draft.ID, draft.UpdatedAt.Add(-time.Second)))
	_, err := repo.Get(ctx, orgID, itemID, portal.ID, true)
	require.NoError(t, err, "a draft changed since it was read stays")
	draft, err = repo.Get(ctx, orgID, itemID, portal.ID, true)
	require.NoError(t, err)
	_, err = repo.Get(ctx, orgID, itemID, portal.ID, true)
	require.NoError(t, err, "another organization removes nothing")

	require.NoError(t, repo.DeleteDraft(ctx, orgID, draft.ID, draft.UpdatedAt))
	_, err = repo.Get(ctx, orgID, itemID, portal.ID, true)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = repo.GetContent(ctx, orgID, draft.ID, ContentMarketing)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "its content goes with it")
	require.NoError(t, repo.DeleteDraft(ctx, orgID, draft.ID, draft.UpdatedAt), "already gone is not an error")

	again := newTestDraft(t, repo, orgID, portal.ID, itemID, "v2")
	live, _, err := repo.Promote(ctx, orgID, again.ID, again.UpdatedAt, "alice")
	require.NoError(t, err)
	require.NoError(t, repo.DeleteDraft(ctx, orgID, live.ID, live.UpdatedAt))
	_, err = repo.Get(ctx, orgID, itemID, portal.ID, false)
	assert.NoError(t, err, "a published listing is not a draft")
}

func partRows(t *testing.T, orgID string, publicationID uuid.UUID) (contents []Content, plans []PublicationPlan) {
	t.Helper()
	require.NoError(t, db.GetDB().Where("org_id = ? AND publication_id = ?", orgID, publicationID).Order("type").Find(&contents).Error)
	require.NoError(t, db.GetDB().Where("org_id = ? AND publication_id = ?", orgID, publicationID).Find(&plans).Error)
	return contents, plans
}

// A card URL is saved before there is a card, and each part is a row of its own type.
func TestPublicationRepositoryKeepsPartsInTheirTables(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portal := newTestPortal(t, NewPortalRepository(db.GetDB()), orgID, "parts-portal")
	repo := NewPublicationRepository(db.GetDB())
	agentID := newID()
	cardURL := "https://gw.example.com/triage/.well-known/agent-card.json"
	draft := &Publication{
		OrgID: orgID, PortalID: portal.ID, ItemID: agentID, Kind: KindAgent,
		DisplayName: "Triage", Version: "v1", CardURL: &cardURL,
		CreatedBy: ptr("alice"), UpdatedBy: ptr("alice"),
	}
	require.NoError(t, repo.CreateDraft(ctx, draft, ListingMatch{}))
	got, err := repo.Get(ctx, orgID, agentID, portal.ID, true)
	require.NoError(t, err)
	assert.Equal(t, cardURL, valueOrEmpty(got.CardURL))
	assert.Nil(t, got.Definition)

	card := `{"name":"Triagé"}`
	got.Definition, got.UpdatedBy = &card, ptr("bob")
	require.NoError(t, repo.UpdateDraft(ctx, got, got.UpdatedAt))
	contents, _ := partRows(t, orgID, draft.ID)
	require.Len(t, contents, 2)
	assert.Equal(t, []string{ContentAPIDefinition, ContentCardURL}, []string{contents[0].Type, contents[1].Type})
	assert.Equal(t, "application/json", contents[0].ContentType)
	assert.Equal(t, card, string(contents[0].Content))
	assert.Equal(t, "bob", valueOrEmpty(contents[0].CreatedBy))
	assert.Equal(t, "text/plain", contents[1].ContentType)
	assert.Equal(t, "alice", valueOrEmpty(contents[1].UpdatedBy), "what didn't change isn't written again")

	// Replacing one keeps who added it; clearing one removes its row.
	card2 := `{"name":"Triage 2"}`
	got.Definition, got.CardURL, got.UpdatedBy = &card2, nil, ptr("carol")
	require.NoError(t, repo.UpdateDraft(ctx, got, got.UpdatedAt))
	again, _ := partRows(t, orgID, draft.ID)
	require.Len(t, again, 1)
	assert.Equal(t, contents[0].ID, again[0].ID)
	assert.Equal(t, "bob", valueOrEmpty(again[0].CreatedBy))
	assert.Equal(t, "carol", valueOrEmpty(again[0].UpdatedBy))
	assert.True(t, again[0].CreatedAt.Equal(contents[0].CreatedAt))
	assert.True(t, again[0].UpdatedAt.After(contents[0].UpdatedAt))
}

// Saving only the definition, card URL or plans is a change of the draft: what read it before is refused.
func TestPublicationRepositoryPartsChangeTheRevision(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portal := newTestPortal(t, NewPortalRepository(db.GetDB()), orgID, "revision-portal")
	repo := NewPublicationRepository(db.GetDB())
	text := `{"tools":[{"name":"x"}]}`
	for name, change := range map[string]func(*Publication){
		"definition":        func(p *Publication) { p.Definition = &text },
		"synced definition": func(p *Publication) { p.SyncedDefinition = &text },
		"card URL":          func(p *Publication) { p.CardURL = &text },
		"plans": func(p *Publication) {
			p.Plans = []PublicationPlan{{SubscriptionPlanID: newID().String(), PlanHandle: "gold", DisplayName: "Gold"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			draft := newTestDraft(t, repo, orgID, portal.ID, newID(), "v1")
			readAt := draft.UpdatedAt
			time.Sleep(2 * time.Millisecond)
			change(draft)
			require.NoError(t, repo.UpdateDraft(ctx, draft, readAt))
			assert.True(t, draft.UpdatedAt.After(readAt))
			assert.ErrorIs(t, repo.UpdateDraft(ctx, draft, readAt), httpx.ErrConflict)
			_, _, err := repo.Promote(ctx, orgID, draft.ID, readAt, "alice")
			assert.ErrorIs(t, err, ErrDraftChanged)
		})
	}
}

// A republish moves the draft's contents and plans to the live listing, in place of its own, and they
// survive the draft's removal; they go with the listing.
func TestPublicationRepositoryRepublishMovesContentsAndPlans(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portals := NewPortalRepository(db.GetDB())
	portal := newTestPortal(t, portals, orgID, "move-portal")
	repo := NewPublicationRepository(db.GetDB())
	itemID := newID()
	gold := PublicationPlan{SubscriptionPlanID: newID().String(), PlanHandle: "gold", DisplayName: "Gold"}
	silver := PublicationPlan{SubscriptionPlanID: newID().String(), PlanHandle: "silver", DisplayName: "Silver"}
	save := func(version, text string, plans ...PublicationPlan) *Publication {
		d := newTestDraft(t, repo, orgID, portal.ID, itemID, version)
		d.Definition, d.SyncedDefinition, d.CardURL, d.Plans, d.UpdatedBy = &text, &text, &text, plans, ptr("alice")
		require.NoError(t, repo.UpdateDraft(ctx, d, d.UpdatedAt))
		return d
	}
	first := save("v1", "one", gold)
	live, _, err := repo.Promote(ctx, orgID, first.ID, first.UpdatedAt, "alice")
	require.NoError(t, err)

	// Gold is on both, so the live row has to make way for the draft's.
	second := save("v2", "two", silver, gold)
	promoted, created, err := repo.Promote(ctx, orgID, second.ID, second.UpdatedAt, "bob")
	require.NoError(t, err)
	assert.False(t, created)
	got, err := repo.Get(ctx, orgID, itemID, portal.ID, false)
	require.NoError(t, err)
	assert.Equal(t, live.ID, got.ID)
	for _, p := range []*Publication{promoted, got} {
		assert.Equal(t, "two", valueOrEmpty(p.Definition))
		assert.Equal(t, "two", valueOrEmpty(p.SyncedDefinition))
		assert.Equal(t, "two", valueOrEmpty(p.CardURL))
		assert.Equal(t, []string{"gold", "silver"}, p.PlanHandles())
	}
	contents, plans := partRows(t, orgID, second.ID)
	assert.Empty(t, contents, "nothing is left on the draft")
	assert.Empty(t, plans)

	deprecated, err := repo.Deprecate(ctx, orgID, live.ID, "bob")
	require.NoError(t, err)
	assert.Equal(t, "two", valueOrEmpty(deprecated.CardURL), "a deprecation is sent with what the listing holds")

	require.NoError(t, repo.Demote(ctx, orgID, live.ID, "bob"))
	back, err := repo.Get(ctx, orgID, itemID, portal.ID, true)
	require.NoError(t, err)
	assert.Equal(t, "two", valueOrEmpty(back.Definition))
	assert.Equal(t, []string{"gold", "silver"}, back.PlanHandles())

	require.NoError(t, repo.DeleteByItem(ctx, orgID, itemID))
	contents, plans = partRows(t, orgID, live.ID)
	assert.Empty(t, contents)
	assert.Empty(t, plans)
}

// A plan the listing keeps, keeps who added it; a new name is taken in.
func TestPublicationRepositoryPlansKeepTheirOrigin(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portal := newTestPortal(t, NewPortalRepository(db.GetDB()), orgID, "plans-portal")
	repo := NewPublicationRepository(db.GetDB())
	gold := PublicationPlan{SubscriptionPlanID: newID().String(), PlanHandle: "gold", DisplayName: "Gold"}
	draft := newTestDraft(t, repo, orgID, portal.ID, newID(), "v1")
	draft.Plans, draft.UpdatedBy = []PublicationPlan{gold}, ptr("alice")
	require.NoError(t, repo.UpdateDraft(ctx, draft, draft.UpdatedAt))
	gold.DisplayName = "Gold plus"
	silver := PublicationPlan{SubscriptionPlanID: newID().String(), PlanHandle: "silver", DisplayName: "Silver"}
	draft.Plans, draft.UpdatedBy = []PublicationPlan{gold, silver}, ptr("bob")
	require.NoError(t, repo.UpdateDraft(ctx, draft, draft.UpdatedAt))
	got, err := repo.Get(ctx, orgID, draft.ItemID, portal.ID, true)
	require.NoError(t, err)
	require.Len(t, got.Plans, 2)
	assert.Equal(t, "Gold plus", got.Plans[0].DisplayName)
	assert.Equal(t, "alice", valueOrEmpty(got.Plans[0].CreatedBy))
	assert.Equal(t, "bob", valueOrEmpty(got.Plans[1].CreatedBy))
}

// A draft locks each subscription plan it starts to offer, in id order, and the listings that offer a plan, draft
// or published, are counted for the core, so a plan a listing offers isn't deleted.
func TestPublicationRepositoryLocksAddedPlansAndCountsListings(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portal := newTestPortal(t, NewPortalRepository(db.GetDB()), orgID, "lock-portal")
	var locked []string
	refuse := ""
	repo := NewPublicationRepository(db.GetDB(), withPlanLock(func(_ context.Context, _ *gorm.DB, _ string, planID string) error {
		if planID == refuse {
			return errors.New("plan gone")
		}
		locked = append(locked, planID)
		return nil
	}))
	count := countListingsOnPlan(db.GetDB())
	listings := func(p PublicationPlan) int {
		t.Helper()
		n, err := count(ctx, nil, orgID, p.SubscriptionPlanID)
		require.NoError(t, err)
		return n
	}
	gold := PublicationPlan{SubscriptionPlanID: "00000000-0000-0000-0000-00000000000b", PlanHandle: "gold", DisplayName: "Gold"}
	silver := PublicationPlan{SubscriptionPlanID: "00000000-0000-0000-0000-00000000000a", PlanHandle: "silver", DisplayName: "Silver"}
	bronze := PublicationPlan{SubscriptionPlanID: newID().String(), PlanHandle: "bronze", DisplayName: "Bronze"}

	draft := newTestDraft(t, repo, orgID, portal.ID, newID(), "v1")
	draft.Plans = []PublicationPlan{gold, silver}
	require.NoError(t, repo.UpdateDraft(ctx, draft, draft.UpdatedAt))
	assert.Equal(t, []string{silver.SubscriptionPlanID, gold.SubscriptionPlanID}, locked, "the added plans, in id order")
	assert.Equal(t, 1, listings(gold), "a draft offering the plan counts")

	locked = nil
	draft.Plans = []PublicationPlan{gold}
	require.NoError(t, repo.UpdateDraft(ctx, draft, draft.UpdatedAt))
	assert.Empty(t, locked, "a plan the draft offers already isn't locked again")
	assert.Equal(t, 0, listings(silver), "a plan the draft no longer offers isn't counted")

	_, _, err := repo.Promote(ctx, orgID, draft.ID, draft.UpdatedAt, "alice")
	require.NoError(t, err)
	assert.Equal(t, 1, listings(gold), "a published listing offering the plan counts")

	refuse = bronze.SubscriptionPlanID
	next := newTestDraft(t, repo, orgID, portal.ID, newID(), "v1")
	next.Plans = []PublicationPlan{bronze}
	require.Error(t, repo.UpdateDraft(ctx, next, next.UpdatedAt), "a plan that can't be locked (deleted) isn't added")
	assert.Equal(t, 0, listings(bronze))
}

// With the AI Hub off, its plan hook keeps a plan that a draft or a published listing offers from changing its
// name, conditions or expiry (#3095), as it does for a plan with subscriptions; a plan no listing offers is free.
func TestPlanLockHookRefusesAListedPlan(t *testing.T) {
	ctx := context.Background()
	orgID := dbtest.Org(t, db.GetDB())
	portal := newTestPortal(t, NewPortalRepository(db.GetDB()), orgID, "hook-portal")
	repo := NewPublicationRepository(db.GetDB())
	listed := PublicationPlan{SubscriptionPlanID: newID().String(), PlanHandle: "test1234", DisplayName: "test1234"}
	free := newID().String()
	hook := planLockHook(db.GetDB)
	update := func(planID string) error {
		return hook(ctx, modkit.HookRequest{
			Action: modkit.ActionUpdate, OrgID: orgID, ID: planID, Object: map[string]any{"name": "test1234"},
		})
	}

	draft := newTestDraft(t, repo, orgID, portal.ID, newID(), "v1")
	draft.Plans = []PublicationPlan{listed}
	require.NoError(t, repo.UpdateDraft(ctx, draft, draft.UpdatedAt))
	var refused *modkit.Error
	require.ErrorAs(t, update(listed.SubscriptionPlanID), &refused, "a draft offers it")
	assert.Equal(t, http.StatusConflict, refused.Status)
	assert.Contains(t, refused.Message, "is offered on a developer portal")

	_, _, err := repo.Promote(ctx, orgID, draft.ID, draft.UpdatedAt, "alice")
	require.NoError(t, err)
	require.ErrorAs(t, update(listed.SubscriptionPlanID), &refused, "a published listing offers it")

	require.NoError(t, update(free), "no listing offers it")
	require.NoError(t, hook(ctx, modkit.HookRequest{Action: modkit.ActionDelete, OrgID: orgID, ID: listed.SubscriptionPlanID}),
		"deletes are checked by the core")
}
