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
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// migratedHub is a scratch SQLite database with the core's baseline and this module's
// migrations: the hook and the repository calls under test are the database boundary.
func migratedHub(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_txlock=immediate&_time_format=sqlite"
	g, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := g.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, migrate.ApplyAll(context.Background(), g, "sqlite", []modkit.Module{Module()}))
	return g
}

// A deleted agent's drafts, live listings and their content go; another agent's listings and
// another organization's stay. The portals are not called.
func TestAgentFinalizeRemovesOnlyItsListings(t *testing.T) {
	g := migratedHub(t)
	ctx := context.Background()
	portals, pubs := NewPortalRepository(g), NewPublicationRepository(g)
	org, otherOrg := uuid.NewString(), uuid.NewString()
	newPortal := func(orgID, handle string) *Portal {
		p := &Portal{OrgID: orgID, Handle: handle, DisplayName: handle, URL: "https://" + handle + ".example.com", Status: PortalStatusActive}
		require.NoError(t, portals.Create(ctx, p, nil))
		return p
	}
	p1, p2, elsewhere := newPortal(org, "one"), newPortal(org, "two"), newPortal(otherOrg, "one")
	agentID, otherAgent := newID(), newID()
	card := `{"name":"Triage"}`
	draft := func(orgID string, portal *Portal, item uuid.UUID, kind string) *Publication {
		p := &Publication{
			OrgID: orgID, PortalID: portal.ID, ItemID: item, Kind: kind,
			DisplayName: "Triage", Version: "v1", Definition: &card,
		}
		require.NoError(t, pubs.CreateDraft(ctx, p, ListingMatch{}))
		return p
	}

	// The agent: a live listing with content on one portal, a draft on another.
	first := draft(org, p1, agentID, KindAgent)
	require.NoError(t, savedOK(pubs.PutDraftContent(ctx, org, first.ID, ContentMarketing,
		&Content{ContentType: "text/markdown", Content: []byte("# Triage")}, "alice", nil)))
	first, err := pubs.Get(ctx, org, agentID, p1.ID, true)
	require.NoError(t, err)
	live, _, err := pubs.Promote(ctx, org, first.ID, first.UpdatedAt, "alice")
	require.NoError(t, err)
	draft(org, p2, agentID, KindAgent)
	// What stays.
	other := draft(org, p1, otherAgent, KindAgent)
	require.NoError(t, savedOK(pubs.PutDraftContent(ctx, org, other.ID, ContentMarketing,
		&Content{ContentType: "text/markdown", Content: []byte("# Other")}, "alice", nil)))
	draft(otherOrg, elsewhere, agentID, KindAgent)

	finalize := captureHubHooks(g).hooks[modkit.ResourceAgent+"/"+string(modkit.Finalize)]
	require.NotNil(t, finalize)
	require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
		return finalize(ctx, modkit.HookRequest{Resource: modkit.ResourceAgent, Action: modkit.ActionDelete, OrgID: org, ID: agentID.String(), Tx: tx})
	}))

	left, err := pubs.ListByItem(ctx, org, agentID)
	require.NoError(t, err)
	assert.Empty(t, left)
	_, err = pubs.GetContent(ctx, org, live.ID, ContentMarketing)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "the content goes with its listing")

	others, err := pubs.ListByItem(ctx, org, otherAgent)
	require.NoError(t, err)
	assert.Len(t, others, 1, "another agent's listing stays")
	c, err := pubs.GetContent(ctx, org, other.ID, ContentMarketing)
	require.NoError(t, err, "with its content")
	assert.Equal(t, "# Other", string(c.Content))
	inOther, err := pubs.ListByItem(ctx, otherOrg, agentID)
	require.NoError(t, err)
	assert.Len(t, inOther, 1, "another organization's listing stays")
}

// The hook runs in the delete's transaction: when the delete rolls back, the listings stay.
func TestAgentFinalizeRollsBackWithTheDelete(t *testing.T) {
	g := migratedHub(t)
	ctx := context.Background()
	portals, pubs := NewPortalRepository(g), NewPublicationRepository(g)
	org := uuid.NewString()
	p := &Portal{OrgID: org, Handle: "one", DisplayName: "one", URL: "https://one.example.com", Status: PortalStatusActive}
	require.NoError(t, portals.Create(ctx, p, nil))
	agentID := newID()
	require.NoError(t, pubs.CreateDraft(ctx, &Publication{
		OrgID: org, PortalID: p.ID, ItemID: agentID, Kind: KindAgent, DisplayName: "T", Version: "v1",
	}, ListingMatch{}))

	finalize := captureHubHooks(g).hooks[modkit.ResourceAgent+"/"+string(modkit.Finalize)]
	failed := errors.New("the delete failed later")
	err := g.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, finalize(ctx, modkit.HookRequest{Resource: modkit.ResourceAgent, OrgID: org, ID: agentID.String(), Tx: tx}))
		return failed
	})
	require.ErrorIs(t, err, failed)
	left, err := pubs.ListByItem(ctx, org, agentID)
	require.NoError(t, err)
	assert.Len(t, left, 1)
}

// The hook keeps the transaction's own context: a hook deadline that has passed doesn't cancel
// the statement, which on PostgreSQL would close the core's transaction.
func TestAgentFinalizeIgnoresTheHookContext(t *testing.T) {
	g := migratedHub(t)
	ctx := context.Background()
	portals, pubs := NewPortalRepository(g), NewPublicationRepository(g)
	org := uuid.NewString()
	p := &Portal{OrgID: org, Handle: "one", DisplayName: "one", URL: "https://one.example.com", Status: PortalStatusActive}
	require.NoError(t, portals.Create(ctx, p, nil))
	agentID := newID()
	require.NoError(t, pubs.CreateDraft(ctx, &Publication{
		OrgID: org, PortalID: p.ID, ItemID: agentID, Kind: KindAgent, DisplayName: "T", Version: "v1",
	}, ListingMatch{}))
	finalize := captureHubHooks(g).hooks[modkit.ResourceAgent+"/"+string(modkit.Finalize)]
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
		return finalize(cancelled, modkit.HookRequest{Resource: modkit.ResourceAgent, OrgID: org, ID: agentID.String(), Tx: tx})
	}))
	left, err := pubs.ListByItem(ctx, org, agentID)
	require.NoError(t, err)
	assert.Empty(t, left)
}

// An agent id that is not a uuid is reported, as for a deleted MCP proxy: no listing could have
// been stored under it, and the core's ids always are.
func TestRemoveAgentListingsRefusesAnUnexpectedID(t *testing.T) {
	g := migratedHub(t)
	assert.Error(t, RemoveAgentListings(g, uuid.NewString(), "not-a-uuid"))
	finalize := captureHubHooks(g).hooks[modkit.ResourceAgent+"/"+string(modkit.Finalize)]
	assert.Error(t, g.Transaction(func(tx *gorm.DB) error {
		return finalize(context.Background(), modkit.HookRequest{Resource: modkit.ResourceAgent, OrgID: uuid.NewString(), ID: "not-a-uuid", Tx: tx})
	}), "the delete is refused rather than leave records behind unseen")
}
