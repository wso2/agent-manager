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
	"errors"
	"log/slog"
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
// migrations, as the AI Gateway's hook tests use: the hook is the database boundary.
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

// capturedHubHooks records the hooks the module registers.
type capturedHubHooks struct {
	db    *gorm.DB
	hooks map[string]modkit.HookFunc
}

func captureHubHooks(db *gorm.DB) *capturedHubHooks {
	c := &capturedHubHooks{db: db, hooks: map[string]modkit.HookFunc{}}
	Module().DeleteHooks(c)
	return c
}

func (c *capturedHubHooks) OnDelete(resource string, phase modkit.Phase, h modkit.HookFunc) {
	c.hooks[resource+"/"+string(phase)] = h
}
func (c *capturedHubHooks) DB() *gorm.DB            { return c.db }
func (c *capturedHubHooks) Secrets() modkit.Secrets { return newFakeSecrets() }
func (c *capturedHubHooks) Logger() *slog.Logger    { return discardLogger() }

// The module removes a deleted agent's listing records in the delete's transaction; its only
// other hook guards plans that have subscriptions.
func TestDeleteHooksFinalizeAgents(t *testing.T) {
	hooks := captureHubHooks(nil)
	assert.Len(t, hooks.hooks, 2)
	assert.NotNil(t, hooks.hooks[modkit.ResourceSubscriptionPlan+"/"+string(modkit.Validate)], "the plan lock")
	assert.NotNil(t, hooks.hooks[modkit.ResourceAgent+"/"+string(modkit.Finalize)], "a Finalize hook on agents")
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
			PortalRef: "finance-triage", DisplayName: "Triage", Version: "v1", Definition: &card,
		}
		require.NoError(t, pubs.CreateDraft(ctx, p, ListingMatch{}))
		return p
	}

	// The agent: a live listing with content on one portal, a draft on another.
	first := draft(org, p1, agentID, KindAgent)
	require.NoError(t, savedOK(pubs.PutDraftContent(ctx, org, first.ID, ContentLandingPage,
		&Content{MediaType: "text/markdown", Content: []byte("# Triage")}, "alice", nil)))
	first, err := pubs.Get(ctx, org, agentID, p1.ID, true)
	require.NoError(t, err)
	live, _, err := pubs.Promote(ctx, org, first.ID, first.UpdatedAt, "alice")
	require.NoError(t, err)
	draft(org, p2, agentID, KindAgent)
	// What stays.
	other := draft(org, p1, otherAgent, KindAgent)
	require.NoError(t, savedOK(pubs.PutDraftContent(ctx, org, other.ID, ContentLandingPage,
		&Content{MediaType: "text/markdown", Content: []byte("# Other")}, "alice", nil)))
	draft(otherOrg, elsewhere, agentID, KindAgent)

	finalize := captureHubHooks(g).hooks[modkit.ResourceAgent+"/"+string(modkit.Finalize)]
	require.NotNil(t, finalize)
	require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
		return finalize(ctx, modkit.HookRequest{Resource: modkit.ResourceAgent, Action: modkit.ActionDelete, OrgID: org, ID: agentID.String(), Tx: tx})
	}))

	left, err := pubs.ListByItem(ctx, org, agentID)
	require.NoError(t, err)
	assert.Empty(t, left)
	_, err = pubs.GetContent(ctx, org, live.ID, ContentLandingPage)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "the content goes with its listing")

	others, err := pubs.ListByItem(ctx, org, otherAgent)
	require.NoError(t, err)
	assert.Len(t, others, 1, "another agent's listing stays")
	c, err := pubs.GetContent(ctx, org, other.ID, ContentLandingPage)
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
		OrgID: org, PortalID: p.ID, ItemID: agentID, Kind: KindAgent, PortalRef: "finance-triage", DisplayName: "T", Version: "v1",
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
		OrgID: org, PortalID: p.ID, ItemID: agentID, Kind: KindAgent, PortalRef: "finance-triage", DisplayName: "T", Version: "v1",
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

// RefTakenByOther tells whether another item's draft or live listing of the kind holds a handle
// on the portal, in the organization: what decides whether a new agent handle needs a suffix.
func TestPublicationRepositoryRefTakenByOther(t *testing.T) {
	g := migratedHub(t)
	ctx := context.Background()
	portals, pubs := NewPortalRepository(g), NewPublicationRepository(g)
	org, otherOrg := uuid.NewString(), uuid.NewString()
	newPortal := func(orgID, handle string) *Portal {
		p := &Portal{OrgID: orgID, Handle: handle, DisplayName: handle, URL: "https://" + handle + ".example.com", Status: PortalStatusActive}
		require.NoError(t, portals.Create(ctx, p, nil))
		return p
	}
	portal, otherPortal, elsewhere := newPortal(org, "one"), newPortal(org, "two"), newPortal(otherOrg, "one")
	holder, otherItem := newID(), newID()
	listing := func(orgID string, p *Portal, item uuid.UUID, kind, ref string) *Publication {
		pub := &Publication{OrgID: orgID, PortalID: p.ID, ItemID: item, Kind: kind, PortalRef: ref, DisplayName: ref, Version: "v1"}
		require.NoError(t, pubs.CreateDraft(ctx, pub, ListingMatch{}))
		return pub
	}
	taken := func(orgID string, p *Portal, kind, ref string, item uuid.UUID) bool {
		t.Helper()
		got, err := pubs.RefTakenByOther(ctx, orgID, p.ID, kind, ref, item)
		require.NoError(t, err)
		return got
	}

	held := listing(org, portal, holder, KindAgent, "bot")
	assert.True(t, taken(org, portal, KindAgent, "bot", otherItem), "another item's draft holds it")
	assert.False(t, taken(org, portal, KindAgent, "bot", holder), "the item's own listing doesn't count")
	assert.False(t, taken(org, portal, KindAgent, "bot-2", otherItem), "another handle")
	assert.False(t, taken(org, otherPortal, KindAgent, "bot", otherItem), "another portal")
	assert.False(t, taken(org, portal, KindMCPProxy, "bot", otherItem), "another kind")
	assert.False(t, taken(otherOrg, elsewhere, KindAgent, "bot", otherItem), "another organization")
	assert.False(t, taken(otherOrg, portal, KindAgent, "bot", otherItem), "the portal of another organization")

	// A live listing holds it as much as a draft does.
	_, _, err := pubs.Promote(ctx, org, held.ID, held.UpdatedAt, "alice")
	require.NoError(t, err)
	assert.True(t, taken(org, portal, KindAgent, "bot", otherItem), "another item's live listing holds it")
	// MCP listings hold handles of their own kind only.
	listing(org, otherPortal, otherItem, KindMCPProxy, "weather")
	assert.False(t, taken(org, otherPortal, KindAgent, "weather", holder))
	assert.True(t, taken(org, otherPortal, KindMCPProxy, "weather", holder))
}

// LiveRefTakenByOther counts only live listings: a draft holds no handle on the portal yet.
func TestPublicationRepositoryLiveRefTakenByOther(t *testing.T) {
	g := migratedHub(t)
	ctx := context.Background()
	portals, pubs := NewPortalRepository(g), NewPublicationRepository(g)
	org := uuid.NewString()
	portal := &Portal{OrgID: org, Handle: "one", DisplayName: "one", URL: "https://one.example.com", Status: PortalStatusActive}
	require.NoError(t, portals.Create(ctx, portal, nil))
	holder, other := newID(), newID()
	live := func(ref string, item uuid.UUID) (bool, error) {
		return pubs.LiveRefTakenByOther(ctx, org, portal.ID, KindAgent, ref, item)
	}
	d := &Publication{OrgID: org, PortalID: portal.ID, ItemID: holder, Kind: KindAgent, PortalRef: "bot", DisplayName: "Bot", Version: "v1"}
	require.NoError(t, pubs.CreateDraft(ctx, d, ListingMatch{}))
	got, err := live("bot", other)
	require.NoError(t, err)
	assert.False(t, got, "a draft-only holder doesn't hold it live")

	_, _, err = pubs.Promote(ctx, org, d.ID, d.UpdatedAt, "alice")
	require.NoError(t, err)
	got, err = live("bot", other)
	require.NoError(t, err)
	assert.True(t, got, "a live holder does")
	got, err = live("bot", holder)
	require.NoError(t, err)
	assert.False(t, got, "the item's own live listing doesn't count")
	got, err = pubs.LiveRefTakenByOther(ctx, org, portal.ID, KindMCPProxy, "bot", other)
	require.NoError(t, err)
	assert.False(t, got, "another kind")
}

// UpdateDraft stores the handle with the rest: a re-saved agent draft can take a new one, and an
// MCP draft, saved from its loaded row, keeps its own.
func TestPublicationRepositoryUpdateDraftStoresTheHandle(t *testing.T) {
	g := migratedHub(t)
	ctx := context.Background()
	portals, pubs := NewPortalRepository(g), NewPublicationRepository(g)
	org := uuid.NewString()
	portal := &Portal{OrgID: org, Handle: "one", DisplayName: "one", URL: "https://one.example.com", Status: PortalStatusActive}
	require.NoError(t, portals.Create(ctx, portal, nil))

	agent := newID()
	d := &Publication{OrgID: org, PortalID: portal.ID, ItemID: agent, Kind: KindAgent, PortalRef: "bot", DisplayName: "Bot", Version: "v1"}
	require.NoError(t, pubs.CreateDraft(ctx, d, ListingMatch{}))
	loaded, err := pubs.Get(ctx, org, agent, portal.ID, true)
	require.NoError(t, err)
	readAt := loaded.UpdatedAt
	loaded.PortalRef = "bot-a1b2c3"
	require.NoError(t, pubs.UpdateDraft(ctx, loaded, readAt))
	again, err := pubs.Get(ctx, org, agent, portal.ID, true)
	require.NoError(t, err)
	assert.Equal(t, "bot-a1b2c3", again.PortalRef)

	proxy := newID()
	def := `{"tools":[]}`
	m := &Publication{OrgID: org, PortalID: portal.ID, ItemID: proxy, Kind: KindMCPProxy, PortalRef: "weather", DisplayName: "W", Version: "v1", Definition: &def}
	require.NoError(t, pubs.CreateDraft(ctx, m, ListingMatch{}))
	loaded, err = pubs.Get(ctx, org, proxy, portal.ID, true)
	require.NoError(t, err)
	loaded.DisplayName = "Weather 2"
	require.NoError(t, pubs.UpdateDraft(ctx, loaded, loaded.UpdatedAt))
	again, err = pubs.Get(ctx, org, proxy, portal.ID, true)
	require.NoError(t, err)
	assert.Equal(t, "weather", again.PortalRef, "an MCP draft keeps its handle")
	assert.Equal(t, "Weather 2", again.DisplayName)
}
