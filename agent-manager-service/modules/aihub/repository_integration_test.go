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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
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
