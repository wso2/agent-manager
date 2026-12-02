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
		OrgHandle: "acme", Status: PortalStatusActive,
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
		OrgID: orgID, Handle: "dev-portal", DisplayName: "x", URL: "https://x", OrgHandle: "acme",
		Status: PortalStatusActive,
	}
	assert.ErrorIs(t, repo.Create(ctx, dup, nil), ErrPortalHandleTaken)
	sameURL := &Portal{
		OrgID: orgID, Handle: "dev-portal-again", DisplayName: "x", URL: p.URL, OrgHandle: "acme",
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

	list, err := repo.List(ctx, orgID)
	require.NoError(t, err)
	assert.Len(t, list, 2)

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
	list, err := repo.List(ctx, orgA)
	require.NoError(t, err)
	assert.Len(t, list, 1)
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
		OrgID: orgID, Handle: "rolled-back", DisplayName: "x", URL: "https://x", OrgHandle: "acme",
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
