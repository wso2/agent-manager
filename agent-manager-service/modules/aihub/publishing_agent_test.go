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
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/agentcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const triageCard = `{"name":"Invoice Triage","version":"1.2.0","description":"Flags invoice problems.",
"supportedInterfaces":[{"url":"https://gw.example.com/triage","protocolBinding":"JSONRPC"}],
"skills":[{"id":"flag","name":"Flag problems","description":"Finds wrong totals."},{"id":"route","name":"Route"}]}`

// stubAgentCatalog is a hand-written agentcatalogv1.Catalog. Like the AI Gateway's, it returns
// what it knows of the agent with ErrNotExposed or ErrCardNotReady.
type stubAgentCatalog struct {
	agent *agentcatalogv1.Agent
	err   error
	// asked records the project and name of every Describe.
	asked [][2]string
}

func (s *stubAgentCatalog) Describe(_ context.Context, orgID, project, name string) (*agentcatalogv1.Agent, error) {
	s.asked = append(s.asked, [2]string{project, name})
	if orgID != testPortalOU || project != "finance" || name != "triage" {
		return nil, agentcatalogv1.ErrNotFound
	}
	return s.agent, s.err
}

var triage = AgentRef{Project: "finance", Name: "triage"}

type agentFixture struct {
	*fixture
	agents *stubAgentCatalog
	// noAgents makes the catalog lookup fail, as when the AI Gateway is off.
	noAgents bool
}

func newAgentFixture(t *testing.T) *agentFixture {
	t.Helper()
	base := newFixture(t)
	// No other agent's listing holds a handle unless a test says so.
	base.pubs.RefTakenByOtherFunc = func(context.Context, string, uuid.UUID, string, string, uuid.UUID) (bool, error) {
		return false, nil
	}
	base.pubs.LiveRefTakenByOtherFunc = func(context.Context, string, uuid.UUID, string, string, uuid.UUID) (bool, error) {
		return false, nil
	}
	return &agentFixture{
		fixture: base,
		agents: &stubAgentCatalog{agent: &agentcatalogv1.Agent{
			ID: uuid.NewString(), ProjectName: "finance", Name: "triage", DisplayName: "Invoice Triage",
			URL: "https://gw.example.com/triage", CardURL: "https://gw.example.com/triage/.well-known/agent-card.json",
			Card: json.RawMessage(triageCard), CardHash: "h1",
		}},
	}
}

func (f *agentFixture) service() AgentPublishingService {
	lookup := func() (agentcatalogv1.Catalog, bool) {
		if f.noAgents {
			return nil, false
		}
		return f.agents, true
	}
	return NewAgentPublishingService(f.portals, f.pubs, lookup, stubCredentials{}, f.client, discardLogger())
}

func (f *agentFixture) itemID() uuid.UUID { return uuid.MustParse(f.agents.agent.ID) }

// agentDraft is a draft of the agent on the fixture's portal; card nil holds none.
func (f *agentFixture) agentDraft(card *string) *Publication {
	return &Publication{
		ID: uuid.New(), OrgID: testPortalOU, PortalID: f.portal.ID, ItemID: f.itemID(),
		Kind: KindAgent, IsDraft: true, PortalRef: "triage", DisplayName: "Invoice Triage", Version: "1.2.0",
		EndpointURL: "https://gw.example.com/triage", ProductionURL: ptr("https://gw.example.com/triage"), Definition: card,
		UpdatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
}

func (f *agentFixture) liveListing(status string) *Publication {
	live := f.agentDraft(ptr(triageCard))
	live.IsDraft, live.Status = false, ptr(status)
	return live
}

// onlyLive serves live as the published listing, with no draft.
func (f *agentFixture) onlyLive(live *Publication) {
	f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
		if isDraft {
			return nil, gorm.ErrRecordNotFound
		}
		return live, nil
	}
}

// pushes makes the portal take every agent push, and reports whether the listing exists.
func (f *agentFixture) pushes(exists bool) {
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return exists, nil
	}
	f.client.CreateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error { return nil }
	f.client.UpdateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error { return nil }
}

func (f *agentFixture) promotes(created bool) {
	f.pubs.PromoteFunc = func(_ context.Context, _ string, _ uuid.UUID, _ time.Time, _ string) (*Publication, bool, error) {
		live := f.liveListing(StatusPublished)
		return live, created, nil
	}
}

func (f *agentFixture) savesNew() **Publication {
	var saved *Publication
	f.pubs.GetFunc = notFound
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication, _ ListingMatch) error {
		saved = p
		return nil
	}
	return &saved
}

func saveTriage(f *agentFixture, in DraftInput) (*AgentListing, error) {
	return f.service().SaveDraft(context.Background(), testPortalOU, "partners", triage, in)
}

// A new draft holds only what the caller sent: the page sends the Agent Card afterwards.
func TestAgentSaveDraftCreatesWhatWasSent(t *testing.T) {
	f := newAgentFixture(t)
	saved := f.savesNew()
	l, err := saveTriage(f, DraftInput{
		DisplayName: " Invoice Triage ", Version: "1.2.0", Tags: []string{"finance"},
		CardURL: " https://gw.example.com/triage/.well-known/agent-card.json ", ProductionURL: "https://agent.example.com/a2a",
	})
	require.NoError(t, err)
	require.NotNil(t, *saved)
	p := *saved
	assert.Equal(t, KindAgent, p.Kind)
	assert.True(t, p.IsDraft)
	assert.Equal(t, f.itemID(), p.ItemID)
	assert.Equal(t, f.portal.ID, p.PortalID)
	assert.Equal(t, "triage", p.PortalRef, "the handle is the agent name")
	assert.Equal(t, "Invoice Triage", p.DisplayName)
	assert.Equal(t, "https://gw.example.com/triage", p.EndpointURL, "where the agent is reached, from the catalog")
	assert.Nil(t, p.Definition, "the server does not fill the Agent Card")
	assert.Equal(t, "https://gw.example.com/triage/.well-known/agent-card.json", valueOrEmpty(p.CardURL))
	assert.Equal(t, "https://agent.example.com/a2a", valueOrEmpty(p.ProductionURL))
	assert.Nil(t, p.SandboxURL)
	assert.Equal(t, []string{"finance"}, p.Tags)
	assert.Equal(t, triage, l.Agent)
	assert.Equal(t, AgentCardInfo{Skills: []AgentCardSkill{}}, l.Card, "no card yet")
	assert.Empty(t, l.ViewURL, "a draft has no page on the portal")
	assert.False(t, l.Partial)
}

func TestAgentSaveDraftWithoutURLsStoresNone(t *testing.T) {
	f := newAgentFixture(t)
	saved := f.savesNew()
	_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
	require.NoError(t, err)
	assert.Nil(t, (*saved).CardURL)
	assert.Nil(t, (*saved).ProductionURL)
}

// Every operation works whatever the agent's exposure state, as on the API Control Plane.
func TestAgentSaveDraftWhateverItsState(t *testing.T) {
	for name, err := range map[string]error{
		"not exposed":    agentcatalogv1.ErrNotExposed,
		"card not ready": agentcatalogv1.ErrCardNotReady,
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentFixture(t)
			f.agents.err = err
			if errors.Is(err, agentcatalogv1.ErrNotExposed) {
				f.agents.agent.URL, f.agents.agent.CardURL, f.agents.agent.Card = "", "", nil
			}
			saved := f.savesNew()
			_, serr := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
			require.NoError(t, serr)
			require.NotNil(t, *saved)
			assert.Equal(t, f.agents.agent.URL, (*saved).EndpointURL)
		})
	}
}

// An agent URL too long for the column is refused, before anything is stored.
func TestAgentSaveDraftRefusesAnEndpointTooLong(t *testing.T) {
	f := newAgentFixture(t)
	f.agents.agent.URL = "https://gw.example.com/" + strings.Repeat("x", maxGatewayURL)
	f.savesNew()
	_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Empty(t, f.pubs.CreateDraftCalls())
}

func TestAgentSaveDraftRefusals(t *testing.T) {
	cases := map[string]struct {
		in   DraftInput
		want error
	}{
		"missing name":            {in: DraftInput{Version: "v1"}, want: httpx.ErrInvalidInput},
		"missing version":         {in: DraftInput{DisplayName: "T"}, want: httpx.ErrInvalidInput},
		"name too long":           {in: DraftInput{DisplayName: strings.Repeat("x", maxListingName+1), Version: "v1"}, want: httpx.ErrInvalidInput},
		"NUL in the name":         {in: DraftInput{DisplayName: "a\x00b", Version: "v1"}, want: httpx.ErrInvalidInput},
		"card URL not http":       {in: DraftInput{DisplayName: "T", Version: "v1", CardURL: "javascript:alert(1)"}, want: httpx.ErrInvalidInput},
		"card URL relative":       {in: DraftInput{DisplayName: "T", Version: "v1", CardURL: "/.well-known/agent-card.json"}, want: httpx.ErrInvalidInput},
		"production URL not http": {in: DraftInput{DisplayName: "T", Version: "v1", ProductionURL: "ws://agent.example.com"}, want: httpx.ErrInvalidInput},
		"bad visibility":          {in: DraftInput{DisplayName: "T", Version: "v1", AgentVisibility: "SECRET"}, want: httpx.ErrInvalidInput},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newAgentFixture(t)
			// Publication funcs nil: nothing is read or stored.
			_, err := saveTriage(f, tc.in)
			assert.ErrorIs(t, err, tc.want)
		})
	}
	t.Run("unknown portal", func(t *testing.T) {
		f := newAgentFixture(t)
		_, err := f.service().SaveDraft(context.Background(), testPortalOU, "nope", triage, DraftInput{DisplayName: "T", Version: "v1"})
		assert.ErrorIs(t, err, ErrPortalNotFound)
	})
	t.Run("unknown agent", func(t *testing.T) {
		f := newAgentFixture(t)
		_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", AgentRef{Project: "finance", Name: "other"},
			DraftInput{DisplayName: "T", Version: "v1"})
		assert.ErrorIs(t, err, ErrAgentNotFound)
	})
}

// Saving an existing draft changes what was sent and keeps its Agent Card and handle.
func TestAgentSaveDraftUpdatesExisting(t *testing.T) {
	f := newAgentFixture(t)
	existing := f.agentDraft(ptr(triageCard))
	existing.PortalRef = "kept-handle"
	readAt := existing.UpdatedAt
	f.onlyDraft(existing)
	var stored *Publication
	var storedReadAt time.Time
	f.pubs.UpdateDraftFunc = func(_ context.Context, p *Publication, at time.Time) error {
		stored, storedReadAt = p, at
		return nil
	}
	l, err := saveTriage(f, DraftInput{DisplayName: "Triage 2", Version: "v2", Description: "new", CardURL: "https://a.example.com/card.json"})
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.True(t, readAt.Equal(storedReadAt), "saved only as it was read")
	assert.Equal(t, "Triage 2", stored.DisplayName)
	assert.Equal(t, "new", valueOrEmpty(stored.Description))
	assert.Equal(t, "https://a.example.com/card.json", valueOrEmpty(stored.CardURL))
	assert.JSONEq(t, triageCard, *stored.Definition, "the card is not touched")
	assert.Equal(t, "kept-handle", stored.PortalRef)
	assert.Equal(t, "Invoice Triage", l.Card.Name)
	require.Len(t, l.Card.Skills, 2)
	assert.Equal(t, AgentCardSkill{ID: "flag", Name: "Flag problems", Description: "Finds wrong totals."}, l.Card.Skills[0])
	assert.Empty(t, f.pubs.CreateDraftCalls())
}

func TestAgentSaveDraftConflicts(t *testing.T) {
	down := errors.New("db down")
	for _, tc := range []struct {
		name         string
		stored, want error
	}{
		{"removed", gorm.ErrRecordNotFound, httpx.ErrConflict},
		{"changed", httpx.ErrConflict, httpx.ErrConflict},
		{"database down", down, down},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentFixture(t)
			f.onlyDraft(f.agentDraft(nil))
			f.pubs.UpdateDraftFunc = func(context.Context, *Publication, time.Time) error { return tc.stored }
			_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
			assert.ErrorIs(t, err, tc.want)
		})
	}
	t.Run("a second new draft", func(t *testing.T) {
		f := newAgentFixture(t)
		f.pubs.GetFunc = notFound
		f.pubs.CreateDraftFunc = func(context.Context, *Publication, ListingMatch) error {
			return httpx.ErrConflict
		}
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		assert.ErrorIs(t, err, httpx.ErrConflict)
	})
}

// Revisions work as for MCP proxies: If-Match names the draft or, without one, the published
// listing; If-None-Match asks that there is neither.
func TestAgentSaveDraftRevisions(t *testing.T) {
	t.Run("If-Match stale on a draft", func(t *testing.T) {
		f := newAgentFixture(t)
		d := f.agentDraft(nil)
		f.onlyDraft(d)
		// UpdateDraftFunc nil: nothing is saved.
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1", Match: at(d.UpdatedAt.Add(-time.Second))})
		assert.ErrorIs(t, err, ErrListingChanged)
	})
	t.Run("If-Match current on a draft", func(t *testing.T) {
		f := newAgentFixture(t)
		d := f.agentDraft(nil)
		f.onlyDraft(d)
		f.pubs.UpdateDraftFunc = func(context.Context, *Publication, time.Time) error { return nil }
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1", Match: at(d.UpdatedAt)})
		require.NoError(t, err)
	})
	t.Run("a draft changed during the save, with If-Match", func(t *testing.T) {
		f := newAgentFixture(t)
		d := f.agentDraft(nil)
		f.onlyDraft(d)
		f.pubs.UpdateDraftFunc = func(context.Context, *Publication, time.Time) error { return httpx.ErrConflict }
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1", Match: at(d.UpdatedAt)})
		assert.ErrorIs(t, err, ErrListingChanged)
	})
	t.Run("If-None-Match with a draft", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(nil))
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1", Match: ListingMatch{None: true}})
		assert.ErrorIs(t, err, ErrListingChanged)
	})
	t.Run("If-None-Match with only a published listing", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1", Match: ListingMatch{None: true}})
		assert.ErrorIs(t, err, ErrListingChanged)
	})
	t.Run("If-Match on the published listing starts a draft from it", func(t *testing.T) {
		f := newAgentFixture(t)
		live := f.liveListing(StatusPublished)
		f.onlyLive(live)
		var match ListingMatch
		f.pubs.CreateDraftFunc = func(_ context.Context, _ *Publication, m ListingMatch) error {
			match = m
			return nil
		}
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1", Match: at(live.UpdatedAt)})
		require.NoError(t, err)
		require.NotNil(t, match.Revision, "the repository checks the published listing again as it inserts")
		assert.True(t, live.UpdatedAt.Equal(*match.Revision))
	})
	t.Run("the published listing changed as the draft was inserted", func(t *testing.T) {
		f := newAgentFixture(t)
		live := f.liveListing(StatusPublished)
		f.onlyLive(live)
		f.pubs.CreateDraftFunc = func(context.Context, *Publication, ListingMatch) error { return ErrListingChanged }
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1", Match: at(live.UpdatedAt)})
		assert.ErrorIs(t, err, ErrListingChanged)
	})
	t.Run("If-Match with nothing stored", func(t *testing.T) {
		f := newAgentFixture(t)
		f.pubs.GetFunc = notFound
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1", Match: at(time.Now())})
		assert.ErrorIs(t, err, ErrListingChanged)
	})
}

// An agent deleted (or replaced by one with its name) while its new draft is saved leaves no
// record behind and is answered as gone.
func TestAgentDeletedDuringNewDraftSave(t *testing.T) {
	for name, change := range map[string]func(f *agentFixture){
		"deleted": func(f *agentFixture) { f.agents.err = agentcatalogv1.ErrNotFound },
		"replaced": func(f *agentFixture) {
			again := *f.agents.agent
			again.ID = uuid.NewString()
			f.agents.agent = &again
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentFixture(t)
			id := f.itemID()
			f.pubs.GetFunc = notFound
			f.pubs.CreateDraftFunc = func(context.Context, *Publication, ListingMatch) error {
				change(f)
				return nil
			}
			f.pubs.DeleteByItemFunc = func(context.Context, string, uuid.UUID) error { return nil }
			_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
			require.ErrorIs(t, err, ErrAgentNotFound)
			require.Len(t, f.pubs.DeleteByItemCalls(), 1)
			assert.Equal(t, id, f.pubs.DeleteByItemCalls()[0].ItemID, "the old agent's records go")
		})
	}
	t.Run("and the cleanup fails", func(t *testing.T) {
		f := newAgentFixture(t)
		f.pubs.GetFunc = notFound
		f.pubs.CreateDraftFunc = func(context.Context, *Publication, ListingMatch) error {
			f.agents.err = agentcatalogv1.ErrNotFound
			return nil
		}
		down := errors.New("db down")
		f.pubs.DeleteByItemFunc = func(context.Context, string, uuid.UUID) error { return down }
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		assert.ErrorIs(t, err, down)
	})
	t.Run("the agent can't be read again: only this draft is removed", func(t *testing.T) {
		f := newAgentFixture(t)
		f.pubs.GetFunc = notFound
		down := errors.New("gateway down")
		inserted, insertedAt := uuid.New(), time.Now().UTC().Truncate(time.Microsecond)
		f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication, _ ListingMatch) error {
			p.ID, p.UpdatedAt = inserted, insertedAt
			f.agents.err = down
			return nil
		}
		f.pubs.DeleteDraftFunc = func(context.Context, string, uuid.UUID, time.Time) error { return nil }
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		require.ErrorIs(t, err, down)
		require.Len(t, f.pubs.DeleteDraftCalls(), 1)
		assert.Equal(t, inserted, f.pubs.DeleteDraftCalls()[0].DraftID)
		assert.True(t, insertedAt.Equal(f.pubs.DeleteDraftCalls()[0].ReadAt))
		assert.Empty(t, f.pubs.DeleteByItemCalls(), "the agent's other listings stay")
	})
}

func TestAgentReplaceDraftCard(t *testing.T) {
	f := newAgentFixture(t)
	d := f.agentDraft(nil)
	f.onlyDraft(d)
	var stored *Publication
	f.pubs.UpdateDraftFunc = func(_ context.Context, p *Publication, _ time.Time) error {
		stored = p
		p.UpdatedAt = p.UpdatedAt.Add(time.Second)
		return nil
	}
	savedAt, err := f.service().ReplaceDraftCard(context.Background(), testPortalOU, "partners", triage,
		[]byte("  "+triageCard+"\n"), ListingMatch{})
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, triageCard, *stored.Definition, "kept as sent, trimmed")
	assert.True(t, savedAt.Equal(stored.UpdatedAt), "the new revision")

	card, err := f.service().GetDraftCard(context.Background(), testPortalOU, "partners", triage)
	require.NoError(t, err)
	assert.JSONEq(t, triageCard, string(card))
}

func TestAgentReplaceDraftCardRefusals(t *testing.T) {
	big := `{"x":"` + strings.Repeat("a", MaxDefinitionBytes) + `"}`
	for name, tc := range map[string]struct {
		card string
		want error
	}{
		"not JSON":      {`{`, ErrDefinitionInvalid},
		"an array":      {`[{"name":"a"}]`, ErrDefinitionInvalid},
		"a string":      {`"card"`, ErrDefinitionInvalid},
		"null":          {`null`, ErrDefinitionInvalid},
		"empty":         {``, ErrDefinitionInvalid},
		"trailing data": {`{"name":"a"} {}`, ErrDefinitionInvalid},
		"trailing junk": {`{"name":"a"}x`, ErrDefinitionInvalid},
		"invalid UTF-8": {"{\"name\":\"\xff\"}", ErrDefinitionInvalid},
		"over 1 MiB":    {big, ErrDefinitionTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentFixture(t)
			// Funcs nil: nothing is read or stored.
			_, err := f.service().ReplaceDraftCard(context.Background(), testPortalOU, "partners", triage, []byte(tc.card), ListingMatch{})
			assert.ErrorIs(t, err, tc.want)
		})
	}
	t.Run("no draft", func(t *testing.T) {
		f := newAgentFixture(t)
		f.pubs.GetFunc = notFound
		_, err := f.service().ReplaceDraftCard(context.Background(), testPortalOU, "partners", triage, []byte(triageCard), ListingMatch{})
		assert.ErrorIs(t, err, ErrDraftNotFound)
	})
	t.Run("no draft, with If-Match", func(t *testing.T) {
		f := newAgentFixture(t)
		f.pubs.GetFunc = notFound
		_, err := f.service().ReplaceDraftCard(context.Background(), testPortalOU, "partners", triage, []byte(triageCard), at(time.Now()))
		assert.ErrorIs(t, err, ErrListingChanged)
	})
	t.Run("stale If-Match", func(t *testing.T) {
		f := newAgentFixture(t)
		d := f.agentDraft(nil)
		f.onlyDraft(d)
		_, err := f.service().ReplaceDraftCard(context.Background(), testPortalOU, "partners", triage, []byte(triageCard),
			at(d.UpdatedAt.Add(time.Second)))
		assert.ErrorIs(t, err, ErrListingChanged)
	})
}

// A listing with no card has none to read.
func TestAgentCardNotSet(t *testing.T) {
	f := newAgentFixture(t)
	f.onlyDraft(f.agentDraft(nil))
	_, err := f.service().GetDraftCard(context.Background(), testPortalOU, "partners", triage)
	assert.ErrorIs(t, err, ErrContentNotFound)
	_, err = f.service().GetPublicationCard(context.Background(), testPortalOU, "partners", triage)
	assert.ErrorIs(t, err, ErrNotPublished)
}

func TestAgentPublishNeedsACard(t *testing.T) {
	f := newAgentFixture(t)
	f.onlyDraft(f.agentDraft(nil))
	// Client funcs nil: the portal is not called.
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
	assert.ErrorIs(t, err, ErrDefinitionInvalid)

	f.onlyDraft(f.agentDraft(ptr(`[]`)))
	_, _, err = f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
	assert.ErrorIs(t, err, ErrDefinitionInvalid, "a stored card is checked again")
}

// An agent whose card fetch failed can still be listed: the draft's own card is what is published,
// and the drafts and listing of the agent work as for any other.
func TestAgentPublishWhenItsCardFailed(t *testing.T) {
	f := newAgentFixture(t)
	f.agents.err = agentcatalogv1.ErrCardFailed
	f.agents.agent.Card = nil
	f.onlyDraft(f.agentDraft(ptr(triageCard)))
	f.pushes(false)
	f.promotes(true)
	_, created, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
	require.NoError(t, err)
	assert.True(t, created)
	require.Len(t, f.client.CreateAgentCalls(), 1)
	assert.JSONEq(t, triageCard, string(f.client.CreateAgentCalls()[0].L.Card))

	saved := f.savesNew()
	_, err = saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
	require.NoError(t, err, "a draft can be saved too")
	assert.NotNil(t, *saved)
}

// Two first drafts saved at once can take one handle: the second to publish is refused rather
// than update the other agent's listing.
func TestAgentPublishRefusesAHandleAnotherLiveListingHolds(t *testing.T) {
	t.Run("taken", func(t *testing.T) {
		f := newAgentFixture(t)
		d := f.agentDraft(ptr(triageCard))
		f.onlyDraft(d)
		f.pubs.LiveRefTakenByOtherFunc = func(_ context.Context, orgID string, portalID uuid.UUID, kind, ref string, item uuid.UUID) (bool, error) {
			assert.Equal(t, testPortalOU, orgID)
			assert.Equal(t, f.portal.ID, portalID)
			assert.Equal(t, KindAgent, kind)
			assert.Equal(t, d.PortalRef, ref)
			assert.Equal(t, f.itemID(), item)
			return true, nil
		}
		// Client funcs nil: the portal is not called.
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrListingHandleTaken)
		assert.Empty(t, f.pubs.PromoteCalls())
	})
	t.Run("the check fails", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		down := errors.New("db down")
		f.pubs.LiveRefTakenByOtherFunc = func(context.Context, string, uuid.UUID, string, string, uuid.UUID) (bool, error) { return false, down }
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		require.ErrorIs(t, err, down)
		assert.NotErrorIs(t, err, ErrListingHandleTaken)
	})
	t.Run("checked after the card and production URL", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(nil))
		f.pubs.LiveRefTakenByOtherFunc = nil // never called
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrDefinitionInvalid)
	})
}

// The portal lists an A2A agent only with the endpoint developers call.
func TestAgentPublishNeedsAProductionURL(t *testing.T) {
	f := newAgentFixture(t)
	d := f.agentDraft(ptr(triageCard))
	d.ProductionURL = nil
	f.onlyDraft(d)
	// Client funcs nil: the portal is not called.
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Empty(t, f.pubs.PromoteCalls())
}

// What the portal refuses in an agent listing is refused on save, with a reason.
func TestAgentSaveDraftRefusesWhatThePortalRefuses(t *testing.T) {
	for name, in := range map[string]DraftInput{
		"production URL with a user":    {ProductionURL: "https://bob@agent.example.com/a2a"},
		"sandbox URL with a password":   {SandboxURL: "https://bob:secret@agent.example.com/a2a"},
		"card URL with a user":          {CardURL: "https://bob@agent.example.com/card.json"},
		"business email without a dot":  {Owners: Owners{BusinessOwner: "Ann", BusinessOwnerEmail: "ann@localhost"}},
		"technical email without a dot": {Owners: Owners{TechnicalOwner: "Ted", TechnicalOwnerEmail: "ted@corp"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentFixture(t)
			in.DisplayName, in.Version = "T", "v1"
			// Publication funcs nil: nothing is read or stored.
			_, err := saveTriage(f, in)
			assert.ErrorIs(t, err, httpx.ErrInvalidInput)
			assert.Empty(t, f.agents.asked, "refused before the agent is read")
		})
	}
	t.Run("what it takes", func(t *testing.T) {
		f := newAgentFixture(t)
		saved := f.savesNew()
		in := DraftInput{DisplayName: "T", Version: "v1", ProductionURL: "https://agent.example.com/a2a"}
		in.Owners = Owners{BusinessOwner: "Ann", BusinessOwnerEmail: "ann@example.com"}
		_, err := saveTriage(f, in)
		require.NoError(t, err)
		assert.Equal(t, "ann@example.com", valueOrEmpty((*saved).BusinessOwnerEmail))
	})
}

func TestAgentPublishFirstTime(t *testing.T) {
	f := newAgentFixture(t)
	d := f.agentDraft(ptr(triageCard))
	d.CardURL = ptr("https://gw.example.com/triage/.well-known/agent-card.json")
	f.onlyDraft(d)
	f.client.ExistsFunc = func(_ context.Context, _ portalclient.Target, kind portalclient.ListingKind, handle string) (bool, error) {
		assert.Equal(t, portalclient.Agent, kind)
		assert.Equal(t, "triage", handle)
		return false, nil
	}
	var sent portalclient.AgentListing
	f.client.CreateAgentFunc = func(_ context.Context, target portalclient.Target, l portalclient.AgentListing) error {
		assert.Equal(t, "SharedKey test", target.Authorization)
		sent = l
		return nil
	}
	var pushedKind portalclient.ListingKind
	f.client.PutContentFunc = func(_ context.Context, _ portalclient.Target, kind portalclient.ListingKind, handle string, archive []byte) error {
		pushedKind = kind
		assert.Equal(t, "triage", handle)
		assert.NotEmpty(t, archive, "an empty archive still clears what an earlier publish sent")
		return nil
	}
	f.pubs.PromoteFunc = func(_ context.Context, _ string, id uuid.UUID, readAt time.Time, _ string) (*Publication, bool, error) {
		assert.Equal(t, d.ID, id)
		assert.True(t, d.UpdatedAt.Equal(readAt))
		live := *d
		live.IsDraft, live.Status = false, ptr(StatusPublished)
		return &live, true, nil
	}
	l, created, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, "triage", sent.Handle)
	assert.Equal(t, "triage", sent.ReferenceID)
	assert.Equal(t, StatusPublished, sent.Status)
	assert.Equal(t, "https://gw.example.com/triage/.well-known/agent-card.json", sent.CardURL)
	assert.JSONEq(t, triageCard, string(sent.Card))
	assert.Nil(t, sent.Labels, "a new listing gets the portal's default label without being told")
	assert.Equal(t, portalclient.Agent, pushedKind)
	assert.Empty(t, f.client.UpdateAgentCalls())
	assert.Empty(t, f.client.CreateCalls(), "never the MCP server call")
	assert.Equal(t, "https://partners.internal:9545/api-portal/default/views/default/agent/triage", l.ViewURL)
	assert.Equal(t, "Invoice Triage", l.Card.Name)
}

// As Platform API: a listing already on the portal under this handle is updated, and its labels
// are cleared to the default view when the draft has none.
func TestAgentPublishUpdatesAnExistingListing(t *testing.T) {
	for _, created := range []bool{true, false} {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.pushes(true)
		var sent portalclient.AgentListing
		f.client.UpdateAgentFunc = func(_ context.Context, _ portalclient.Target, l portalclient.AgentListing) error {
			sent = l
			return nil
		}
		f.promotes(created)
		_, got, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		require.NoError(t, err)
		assert.Equal(t, created, got, "first from here is what the records say, not the portal")
		assert.Equal(t, []string{defaultView}, sent.Labels)
		assert.JSONEq(t, triageCard, string(sent.Card))
		assert.Empty(t, f.client.CreateAgentCalls())
	}
	t.Run("labels set are sent", func(t *testing.T) {
		f := newAgentFixture(t)
		d := f.agentDraft(ptr(triageCard))
		d.Labels = []string{"partners"}
		f.onlyDraft(d)
		f.pushes(true)
		f.promotes(false)
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		require.NoError(t, err)
		require.Len(t, f.client.UpdateAgentCalls(), 1)
		assert.Equal(t, []string{"partners"}, f.client.UpdateAgentCalls()[0].L.Labels)
	})
}

// A portal whose /agents API is off answers 404 to the check or the push: that is reported as
// agents not enabled, not as a missing listing. A 404 on the content is the listing going.
func TestAgentPublishOnAPortalWithoutAgents(t *testing.T) {
	notFoundErr := &portalclient.Error{Failure: portalclient.FailureRejected, StatusCode: http.StatusNotFound}
	t.Run("check", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
			return false, notFoundErr
		}
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrAgentsNotEnabled)
	})
	t.Run("create", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.pushes(false)
		f.client.CreateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error { return notFoundErr }
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrAgentsNotEnabled)
		assert.Empty(t, f.pubs.PromoteCalls())
	})
	t.Run("update", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.pushes(true)
		f.client.UpdateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error { return notFoundErr }
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrAgentsNotEnabled)
	})
	t.Run("content", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.pushes(false)
		f.client.PutContentFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string, []byte) error {
			return notFoundErr
		}
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		require.ErrorIs(t, err, ErrPortalRejected, "the listing went between the push and its content")
		assert.Contains(t, err.Error(), "the portal answered 404")
		assert.NotErrorIs(t, err, ErrAgentsNotEnabled)
		assert.Empty(t, f.pubs.PromoteCalls())
	})
	t.Run("a 403 on create is the key's role, not a refused key", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.pushes(false)
		f.client.CreateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error {
			return &portalclient.Error{Failure: portalclient.FailureUnauthorized, StatusCode: http.StatusForbidden}
		}
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		require.ErrorIs(t, err, ErrPortalRejected)
		assert.Contains(t, err.Error(), "agent scopes")
		assert.NotErrorIs(t, err, ErrPortalUnavailable)
		assert.Empty(t, f.pubs.PromoteCalls())
	})
	t.Run("other refusals are not", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.pushes(false)
		f.client.CreateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error {
			return &portalclient.Error{Failure: portalclient.FailureRejected, StatusCode: 409, Code: "ERR_SUB_EXIST"}
		}
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrPortalRejected)
		assert.NotContains(t, err.Error(), "ERR_SUB_EXIST")
	})
}

func TestAgentPublishRevisions(t *testing.T) {
	t.Run("stale", func(t *testing.T) {
		f := newAgentFixture(t)
		d := f.agentDraft(ptr(triageCard))
		f.onlyDraft(d)
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, at(d.UpdatedAt.Add(time.Second)))
		assert.ErrorIs(t, err, ErrListingChanged)
	})
	t.Run("no draft", func(t *testing.T) {
		f := newAgentFixture(t)
		f.pubs.GetFunc = notFound
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrDraftNotFound)
	})
	t.Run("current", func(t *testing.T) {
		f := newAgentFixture(t)
		d := f.agentDraft(ptr(triageCard))
		f.onlyDraft(d)
		f.pushes(false)
		f.promotes(true)
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, at(d.UpdatedAt))
		require.NoError(t, err)
	})
}

func TestAgentPublishRecording(t *testing.T) {
	t.Run("draft changed during the push", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.pushes(false)
		f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
			return nil, false, ErrDraftChanged
		}
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrDraftChanged)
	})
	t.Run("agent deleted during the push", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.pushes(false)
		f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
			f.agents.err = agentcatalogv1.ErrNotFound
			return nil, false, ErrDraftNotFound
		}
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrAgentNotFound)
	})
	t.Run("database down", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(ptr(triageCard)))
		f.pushes(false)
		down := errors.New("db down")
		f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
			return nil, false, down
		}
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, down)
	})
}

// A portal changed between its read and its key's is not called: the new key never goes to
// the old URL.
func TestAgentPortalChangedBeforeTheCallIsNotCalled(t *testing.T) {
	f := newAgentFixture(t)
	f.onlyDraft(f.agentDraft(ptr(triageCard)))
	reads := 0
	f.portals.GetByHandleFunc = func(context.Context, string, string) (*Portal, error) {
		reads++
		p := *f.portal
		if reads > 1 {
			p.URL, p.UpdatedAt = "https://moved.example.com", p.UpdatedAt.Add(time.Second)
		}
		return &p, nil
	}
	// Client funcs nil: the portal is not called.
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
	assert.ErrorIs(t, err, httpx.ErrConflict)

	f.onlyLive(f.liveListing(StatusPublished))
	reads = 0
	assert.ErrorIs(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{}), httpx.ErrConflict)
	reads = 0
	_, err = f.service().Deprecate(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
	assert.ErrorIs(t, err, httpx.ErrConflict)
}

func TestAgentUnpublish(t *testing.T) {
	f := newAgentFixture(t)
	f.agents.err = agentcatalogv1.ErrNotExposed
	live := f.liveListing(StatusPublished)
	f.onlyLive(live)
	f.client.DeleteFunc = func(_ context.Context, _ portalclient.Target, kind portalclient.ListingKind, handle string) error {
		assert.Equal(t, portalclient.Agent, kind)
		assert.Equal(t, "triage", handle)
		return nil
	}
	f.pubs.DemoteFunc = func(_ context.Context, _ string, id uuid.UUID, _ string) error {
		assert.Equal(t, live.ID, id)
		return nil
	}
	require.NoError(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{}),
		"works for an agent no longer exposed")
	assert.Len(t, f.pubs.DemoteCalls(), 1)
}

func TestAgentUnpublishRefusals(t *testing.T) {
	t.Run("not published", func(t *testing.T) {
		f := newAgentFixture(t)
		f.pubs.GetFunc = notFound
		assert.ErrorIs(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{}), ErrStateConflict)
	})
	t.Run("stale If-Match", func(t *testing.T) {
		f := newAgentFixture(t)
		live := f.liveListing(StatusPublished)
		f.onlyLive(live)
		err := f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, at(live.UpdatedAt.Add(time.Second)))
		assert.ErrorIs(t, err, ErrListingChanged)
	})
	t.Run("the portal refuses", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) error {
			return &portalclient.Error{Failure: portalclient.FailureRejected, StatusCode: 409, Code: "ERR_SUB_EXIST"}
		}
		// DemoteFunc nil: the live listing stays recorded.
		assert.ErrorIs(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{}), ErrPortalRejected)
	})
	t.Run("unpublished by another request", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) error { return nil }
		f.pubs.DemoteFunc = func(context.Context, string, uuid.UUID, string) error { return gorm.ErrRecordNotFound }
		assert.ErrorIs(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{}), ErrStateConflict)
	})
	t.Run("agent deleted meanwhile", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) error { return nil }
		f.pubs.DemoteFunc = func(context.Context, string, uuid.UUID, string) error {
			f.agents.err = agentcatalogv1.ErrNotFound
			return gorm.ErrRecordNotFound
		}
		assert.ErrorIs(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{}), ErrAgentNotFound)
	})
}

func TestAgentDeprecate(t *testing.T) {
	f := newAgentFixture(t)
	live := f.liveListing(StatusPublished)
	f.onlyLive(live)
	var sent portalclient.AgentListing
	f.client.UpdateAgentFunc = func(_ context.Context, _ portalclient.Target, l portalclient.AgentListing) error {
		sent = l
		return nil
	}
	f.pubs.DeprecateFunc = func(_ context.Context, _ string, id uuid.UUID, _ string) (*Publication, error) {
		assert.Equal(t, live.ID, id)
		d := *live
		d.Status = ptr(StatusDeprecated)
		return &d, nil
	}
	l, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", triage, at(live.UpdatedAt))
	require.NoError(t, err)
	assert.Equal(t, StatusDeprecated, sent.Status)
	assert.Nil(t, sent.Card, "the portal keeps the card it has")
	assert.Equal(t, "triage", sent.Handle)
	assert.Equal(t, StatusDeprecated, valueOrEmpty(l.Publication.Status))
	assert.NotEmpty(t, l.ViewURL)
}

func TestAgentDeprecateRefusals(t *testing.T) {
	t.Run("not published", func(t *testing.T) {
		f := newAgentFixture(t)
		f.pubs.GetFunc = notFound
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrStateConflict)
	})
	t.Run("already deprecated", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusDeprecated))
		// Client funcs nil: the portal is not called.
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrStateConflict)
	})
	t.Run("stale If-Match", func(t *testing.T) {
		f := newAgentFixture(t)
		live := f.liveListing(StatusPublished)
		f.onlyLive(live)
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", triage, at(live.UpdatedAt.Add(-time.Second)))
		assert.ErrorIs(t, err, ErrListingChanged)
	})
	t.Run("changed during the request", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		f.client.UpdateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error { return nil }
		f.pubs.DeprecateFunc = func(context.Context, string, uuid.UUID, string) (*Publication, error) {
			return nil, gorm.ErrRecordNotFound
		}
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrStateConflict)
	})
	t.Run("agent deleted meanwhile", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		f.client.UpdateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error { return nil }
		f.pubs.DeprecateFunc = func(context.Context, string, uuid.UUID, string) (*Publication, error) {
			f.agents.err = agentcatalogv1.ErrNotFound
			return nil, gorm.ErrRecordNotFound
		}
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrAgentNotFound)
	})
	// A 404 from the update is the listing gone, or agents switched off: the portal is asked which.
	notFoundErr := &portalclient.Error{Failure: portalclient.FailureRejected, StatusCode: http.StatusNotFound}
	deprecate404 := func(t *testing.T, serves bool, servesErr error) (*agentFixture, error) {
		t.Helper()
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		f.client.UpdateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error { return notFoundErr }
		f.client.ServesFunc = func(_ context.Context, _ portalclient.Target, kind portalclient.ListingKind) (bool, error) {
			assert.Equal(t, portalclient.Agent, kind)
			return serves, servesErr
		}
		// DeprecateFunc nil: nothing is recorded.
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		return f, err
	}
	t.Run("a 404 on deprecate, with agents on, is the listing gone", func(t *testing.T) {
		f, err := deprecate404(t, true, nil)
		require.ErrorIs(t, err, ErrPortalRejected)
		assert.Contains(t, err.Error(), "the portal answered 404")
		assert.NotErrorIs(t, err, ErrAgentsNotEnabled)
		assert.Len(t, f.client.ServesCalls(), 1)
	})
	t.Run("a 404 on deprecate, with agents off", func(t *testing.T) {
		_, err := deprecate404(t, false, nil)
		assert.ErrorIs(t, err, ErrAgentsNotEnabled)
	})
	t.Run("a 404 on deprecate, when the portal can't say", func(t *testing.T) {
		_, err := deprecate404(t, false, &portalclient.Error{Failure: portalclient.FailureUnreachable})
		require.ErrorIs(t, err, ErrPortalRejected, "the update's own answer is reported")
		assert.NotErrorIs(t, err, ErrAgentsNotEnabled)
	})
	t.Run("other deprecate failures don't ask", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		f.client.UpdateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error {
			return &portalclient.Error{Failure: portalclient.FailureUnexpectedStatus, StatusCode: http.StatusBadGateway}
		}
		f.client.ServesFunc = nil // never called
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrPortalUnavailable)
	})
	t.Run("a 403 on deprecate is the key's role", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		f.client.UpdateAgentFunc = func(context.Context, portalclient.Target, portalclient.AgentListing) error {
			return &portalclient.Error{Failure: portalclient.FailureUnauthorized, StatusCode: http.StatusForbidden}
		}
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		require.ErrorIs(t, err, ErrPortalRejected)
		assert.Contains(t, err.Error(), "agent scopes")
	})
}

// Unpublish asks first whether the portal serves agents: one with agents off answers 404 to the
// delete too, which the client takes as done, and the record would be dropped while the listing stays.
func TestAgentUnpublishOnAPortalWithoutAgents(t *testing.T) {
	setup := func(t *testing.T, serves bool, servesErr error) *agentFixture {
		t.Helper()
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		f.client.ServesFunc = func(_ context.Context, _ portalclient.Target, kind portalclient.ListingKind) (bool, error) {
			assert.Equal(t, portalclient.Agent, kind)
			return serves, servesErr
		}
		// DeleteFunc and DemoteFunc nil: neither the listing nor the record is touched.
		return f
	}
	t.Run("agents off", func(t *testing.T) {
		f := setup(t, false, nil)
		err := f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrAgentsNotEnabled)
		assert.Empty(t, f.pubs.DemoteCalls(), "the record is not demoted")
	})
	t.Run("the key lacks the agent scopes", func(t *testing.T) {
		f := setup(t, false, &portalclient.Error{Failure: portalclient.FailureUnauthorized, StatusCode: http.StatusForbidden})
		err := f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		require.ErrorIs(t, err, ErrPortalRejected)
		assert.Contains(t, err.Error(), "agent scopes")
		assert.Empty(t, f.pubs.DemoteCalls())
	})
	t.Run("the portal can't be reached", func(t *testing.T) {
		f := setup(t, false, &portalclient.Error{Failure: portalclient.FailureUnreachable})
		err := f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		assert.ErrorIs(t, err, ErrPortalUnavailable)
		assert.Empty(t, f.pubs.DemoteCalls())
	})
	t.Run("agents on: removed and recorded", func(t *testing.T) {
		f := setup(t, true, nil)
		f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) error { return nil }
		f.pubs.DemoteFunc = func(context.Context, string, uuid.UUID, string) error { return nil }
		require.NoError(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{}))
		assert.Len(t, f.client.ServesCalls(), 2, "asked before the delete and again after it")
		assert.Len(t, f.client.DeleteCalls(), 1)
		assert.Len(t, f.pubs.DemoteCalls(), 1)
	})
	// Agents switched off between the check and the delete: the delete's 404 read as done, but the
	// listing is still there, so it is not recorded as removed.
	afterDelete := func(t *testing.T, second func() (bool, error)) (*agentFixture, error) {
		t.Helper()
		f := newAgentFixture(t)
		f.onlyLive(f.liveListing(StatusPublished))
		calls := 0
		f.client.ServesFunc = func(context.Context, portalclient.Target, portalclient.ListingKind) (bool, error) {
			calls++
			if calls == 1 {
				return true, nil
			}
			return second()
		}
		f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) error { return nil }
		// DemoteFunc nil: the record is not touched.
		err := f.service().Unpublish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		return f, err
	}
	t.Run("agents switched off during the delete", func(t *testing.T) {
		f, err := afterDelete(t, func() (bool, error) { return false, nil })
		assert.ErrorIs(t, err, ErrAgentsNotEnabled)
		assert.Len(t, f.client.DeleteCalls(), 1)
		assert.Len(t, f.client.ServesCalls(), 2)
		assert.Empty(t, f.pubs.DemoteCalls(), "not demoted")
	})
	t.Run("the check after the delete fails", func(t *testing.T) {
		f, err := afterDelete(t, func() (bool, error) {
			return false, &portalclient.Error{Failure: portalclient.FailureUnauthorized, StatusCode: http.StatusForbidden}
		})
		require.ErrorIs(t, err, ErrPortalRejected)
		assert.Contains(t, err.Error(), "agent scopes")
		assert.Empty(t, f.pubs.DemoteCalls())
	})
}

func TestAgentDraftContent(t *testing.T) {
	f := newAgentFixture(t)
	d := f.agentDraft(nil)
	f.onlyDraft(d)
	f.pubs.PutDraftContentFunc = func(_ context.Context, _ string, id uuid.UUID, kind string, c *Content, _ string, _ *time.Time) (time.Time, error) {
		assert.Equal(t, d.ID, id)
		assert.Equal(t, ContentLandingPage, kind)
		if c != nil {
			assert.Equal(t, "# Triage", string(c.Content))
		}
		return d.UpdatedAt.Add(time.Second), nil
	}
	savedAt, err := f.service().SaveDraftLandingPage(context.Background(), testPortalOU, "partners", triage, []byte("# Triage"), ListingMatch{})
	require.NoError(t, err)
	assert.True(t, d.UpdatedAt.Add(time.Second).Equal(savedAt))
	_, err = f.service().DeleteDraftContent(context.Background(), testPortalOU, "partners", triage, ContentLandingPage, ListingMatch{})
	require.NoError(t, err)
	assert.Len(t, f.pubs.PutDraftContentCalls(), 2)

	_, err = f.service().SaveDraftLandingPage(context.Background(), testPortalOU, "partners", triage, []byte("\xff"), ListingMatch{})
	assert.ErrorIs(t, err, ErrContentInvalid)
	_, err = f.service().SaveDraftThumbnail(context.Background(), testPortalOU, "partners", triage, "x.svg", []byte("<svg/>"), ListingMatch{})
	assert.ErrorIs(t, err, ErrContentInvalid)
	_, err = f.service().GetDraftContent(context.Background(), testPortalOU, "partners", triage, ContentThumbnail)
	assert.ErrorIs(t, err, ErrContentNotFound)
}

// The listing of an agent says where it is listed, and what a new listing starts from.
func TestAgentListForAgent(t *testing.T) {
	f := newAgentFixture(t)
	other := Portal{ID: uuid.New(), Handle: "main", DisplayName: "Main", URL: "https://main.internal"}
	draftOnMain := f.agentDraft(nil)
	draftOnMain.PortalID = other.ID
	live := f.liveListing(StatusPublished)
	f.pubs.ListByItemFunc = func(_ context.Context, _ string, id uuid.UUID) ([]PublicationWithPortal, error) {
		assert.Equal(t, f.itemID(), id)
		return []PublicationWithPortal{{Publication: *live, Portal: *f.portal}, {Publication: *draftOnMain, Portal: other}}, nil
	}
	list, source, err := f.service().ListForAgent(context.Background(), testPortalOU, triage)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.NotNil(t, list[0].Live)
	assert.Contains(t, list[0].ViewURL, "/views/default/agent/triage")
	assert.Nil(t, list[1].Live)
	assert.NotNil(t, list[1].Draft)
	assert.Equal(t, AgentCardReady, source.Status)
	assert.False(t, source.Direct)
	assert.Equal(t, "https://gw.example.com/triage", source.URL)
	assert.Equal(t, "https://gw.example.com/triage/.well-known/agent-card.json", source.CardURL)
	assert.JSONEq(t, triageCard, string(source.Card))
}

func TestAgentListForAgentCardStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status string
	}{
		{"ready", nil, AgentCardReady},
		{"not ready", agentcatalogv1.ErrCardNotReady, AgentCardNotReady},
		{"failed", agentcatalogv1.ErrCardFailed, AgentCardFailed},
		{"not exposed", agentcatalogv1.ErrNotExposed, AgentNotExposed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentFixture(t)
			f.agents.err = tc.err
			f.agents.agent.Direct = true
			f.pubs.ListByItemFunc = func(context.Context, string, uuid.UUID) ([]PublicationWithPortal, error) {
				return []PublicationWithPortal{}, nil
			}
			list, source, err := f.service().ListForAgent(context.Background(), testPortalOU, triage)
			require.NoError(t, err)
			assert.Empty(t, list)
			assert.Equal(t, tc.status, source.Status)
			assert.True(t, source.Direct)
			if tc.status == AgentCardReady {
				assert.NotEmpty(t, source.Card)
			} else {
				assert.Nil(t, source.Card, "a card is offered only when ready")
			}
		})
	}
}

// What the catalog says of an agent decides every operation's answer.
func TestAgentCatalogErrors(t *testing.T) {
	down := errors.New("gateway down")
	for _, tc := range []struct {
		name string
		set  func(f *agentFixture)
		want error
	}{
		{"catalog off", func(f *agentFixture) { f.noAgents = true }, ErrAgentCatalogUnavailable},
		{"not found", func(f *agentFixture) { f.agents.err = agentcatalogv1.ErrNotFound }, ErrAgentNotFound},
		{"not A2A", func(f *agentFixture) { f.agents.err = agentcatalogv1.ErrNotA2A }, httpx.ErrInvalidInput},
		{"no agent returned", func(f *agentFixture) { f.agents.agent = nil }, ErrAgentNotFound},
		{"unexpected", func(f *agentFixture) { f.agents.err = down }, down},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentFixture(t)
			tc.set(f)
			_, _, err := f.service().ListForAgent(context.Background(), testPortalOU, triage)
			assert.ErrorIs(t, err, tc.want)
			_, err = f.service().GetDraft(context.Background(), testPortalOU, "partners", triage)
			assert.ErrorIs(t, err, tc.want)
			_, err = saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
			assert.ErrorIs(t, err, tc.want)
			if !errors.Is(tc.want, ErrAgentNotFound) {
				assert.NotErrorIs(t, err, ErrAgentNotFound, "a real error is not masked as not found")
			}
		})
	}
	t.Run("an id that is not a uuid", func(t *testing.T) {
		f := newAgentFixture(t)
		f.agents.agent.ID = "agent-1"
		_, err := f.service().GetDraft(context.Background(), testPortalOU, "partners", triage)
		assert.Error(t, err)
		assert.NotErrorIs(t, err, ErrAgentNotFound)
	})
	t.Run("a nil lookup", func(t *testing.T) {
		f := newAgentFixture(t)
		svc := NewAgentPublishingService(f.portals, f.pubs, nil, stubCredentials{}, f.client, discardLogger())
		_, _, err := svc.ListForAgent(context.Background(), testPortalOU, triage)
		assert.ErrorIs(t, err, ErrAgentCatalogUnavailable)
	})
}

// An unknown agent is reported before an unknown portal, in Platform API's order; the project
// and name are trimmed as the catalog is asked.
func TestAgentResolution(t *testing.T) {
	f := newAgentFixture(t)
	f.agents.err = agentcatalogv1.ErrNotFound
	_, err := f.service().GetDraft(context.Background(), testPortalOU, "nope", triage)
	assert.ErrorIs(t, err, ErrAgentNotFound)

	f = newAgentFixture(t)
	f.onlyDraft(f.agentDraft(nil))
	_, err = f.service().GetDraft(context.Background(), testPortalOU, "partners", AgentRef{Project: " finance ", Name: " triage "})
	require.NoError(t, err)
	assert.Equal(t, [2]string{"finance", "triage"}, f.agents.asked[0])
}

// A project, name or portal no record could have is refused before any read.
func TestAgentUnstorableNamesAreRefused(t *testing.T) {
	f := newAgentFixture(t)
	for _, ref := range []AgentRef{{Project: "fin\x00ance", Name: "triage"}, {Project: "finance", Name: "tri\x00age"}, {Project: "finance", Name: "tri\xffage"}} {
		_, err := f.service().GetDraft(context.Background(), testPortalOU, "partners", ref)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, "%q", ref)
		_, _, err = f.service().ListForAgent(context.Background(), testPortalOU, ref)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, "%q", ref)
	}
	_, err := f.service().GetDraft(context.Background(), testPortalOU, "part\x00ners", triage)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Empty(t, f.agents.asked, "the catalog is not asked")
}

// A failing database is an unexpected error of every operation, not a missing listing.
func TestAgentPublishingReportsDatabaseFailures(t *testing.T) {
	down := errors.New("db down")
	ctx, org := context.Background(), testPortalOU
	calls := map[string]func(s AgentPublishingService) error{
		"get draft": func(s AgentPublishingService) error { _, err := s.GetDraft(ctx, org, "partners", triage); return err },
		"save draft": func(s AgentPublishingService) error {
			_, err := s.SaveDraft(ctx, org, "partners", triage, DraftInput{DisplayName: "D", Version: "v1"})
			return err
		},
		"get card": func(s AgentPublishingService) error {
			_, err := s.GetDraftCard(ctx, org, "partners", triage)
			return err
		},
		"replace card": func(s AgentPublishingService) error {
			return savedOK(s.ReplaceDraftCard(ctx, org, "partners", triage, []byte(triageCard), ListingMatch{}))
		},
		"get publication": func(s AgentPublishingService) error {
			_, err := s.GetPublication(ctx, org, "partners", triage)
			return err
		},
		"publish": func(s AgentPublishingService) error {
			_, _, err := s.Publish(ctx, org, "partners", triage, ListingMatch{})
			return err
		},
		"unpublish": func(s AgentPublishingService) error { return s.Unpublish(ctx, org, "partners", triage, ListingMatch{}) },
		"deprecate": func(s AgentPublishingService) error {
			_, err := s.Deprecate(ctx, org, "partners", triage, ListingMatch{})
			return err
		},
		"get content": func(s AgentPublishingService) error {
			_, err := s.GetDraftContent(ctx, org, "partners", triage, ContentThumbnail)
			return err
		},
		"delete content": func(s AgentPublishingService) error {
			return savedOK(s.DeleteDraftContent(ctx, org, "partners", triage, ContentThumbnail, ListingMatch{}))
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			f := newAgentFixture(t)
			f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) { return nil, down }
			assert.ErrorIs(t, call(f.service()), down)
			f.portals.GetByHandleFunc = func(context.Context, string, string) (*Portal, error) { return nil, down }
			assert.ErrorIs(t, call(f.service()), down)
		})
	}
	t.Run("list", func(t *testing.T) {
		f := newAgentFixture(t)
		f.pubs.ListByItemFunc = func(context.Context, string, uuid.UUID) ([]PublicationWithPortal, error) { return nil, down }
		_, _, err := f.service().ListForAgent(ctx, org, triage)
		assert.ErrorIs(t, err, down)
	})
}

// A change that succeeded is reported as such even when its content can't be read afterwards.
func TestAgentSavedDraftIsReportedWhenItsContentCantBeRead(t *testing.T) {
	f := newAgentFixture(t)
	f.onlyDraft(f.agentDraft(ptr(triageCard)))
	f.pubs.UpdateDraftFunc = func(context.Context, *Publication, time.Time) error { return nil }
	f.pubs.ContentKindsFunc = func(context.Context, string, uuid.UUID) ([]string, error) { return nil, errors.New("db down") }
	l, err := saveTriage(f, DraftInput{DisplayName: "D", Version: "v1"})
	require.NoError(t, err)
	assert.True(t, l.Partial)
	assert.Equal(t, "Invoice Triage", l.Card.Name, "the card is kept")
	resp := toAgentDraftResponse(l)
	assert.Nil(t, resp.HasThumbnail, "unknown, not false")
	assert.Nil(t, resp.HasLandingPage)

	_, err = f.service().GetDraft(context.Background(), testPortalOU, "partners", triage)
	assert.Error(t, err, "a read that can't read the content fails")
}

func TestAgentViewFlags(t *testing.T) {
	f := newAgentFixture(t)
	f.onlyDraft(f.agentDraft(nil))
	f.pubs.ContentKindsFunc = func(context.Context, string, uuid.UUID) ([]string, error) {
		return []string{ContentThumbnail, ContentLandingPage}, nil
	}
	l, err := f.service().GetDraft(context.Background(), testPortalOU, "partners", triage)
	require.NoError(t, err)
	assert.True(t, l.HasThumbnail)
	assert.True(t, l.HasLandingPage)
	assert.False(t, l.Partial)
}

// Every change to an agent listing names the agent and the portal on its audit record.
func TestAgentDraftChangesNameWhatTheyChanged(t *testing.T) {
	rec := &recordedAudit{details: map[string]any{}}
	ctx := modkit.WithAuditScope(context.Background(), rec)
	f := newAgentFixture(t)
	f.savesNew()
	_, err := f.service().SaveDraft(ctx, testPortalOU, "partners", triage, DraftInput{DisplayName: "D", Version: "v1"})
	require.NoError(t, err)
	assert.Equal(t, []string{KindAgent, f.agents.agent.ID, "triage"}, rec.resource)
	assert.Equal(t, map[string]any{"portal": "partners"}, rec.details)
}

func TestAgentHandle(t *testing.T) {
	for _, tc := range []struct{ name, suffix, want string }{
		{"triage", "", "triage"},
		{" Invoice_Triage ", "", "invoice-triage"},
		{"a--b", "", "a--b"},
		{".triage.", "", "triage"},
		{"agent v2!", "", "agent-v2"},
		{"ünï", "", "n"},
		{"bot", "3f9c2a", "bot-3f9c2a"},
		{"bot.", "3f9c2a", "bot-3f9c2a"},
	} {
		got, err := agentHandle(tc.name, tc.suffix)
		require.NoError(t, err, "%q %q", tc.name, tc.suffix)
		assert.Equal(t, tc.want, got, "%q %q", tc.name, tc.suffix)
	}
	for _, name := range []string{"", " ", "---", "__"} {
		_, err := agentHandle(name, "")
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, "%q", name)
		_, err = agentHandle(name, "3f9c2a")
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, "%q with a suffix", name)
	}
	got, err := agentHandle(strings.Repeat("n", maxAgentHandle), "")
	require.NoError(t, err, "255 characters fit")
	assert.Len(t, got, maxAgentHandle)
	_, err = agentHandle(strings.Repeat("n", maxAgentHandle+1), "")
	assert.ErrorIs(t, err, httpx.ErrInvalidInput, "256 don't")

	got, err = agentHandle(strings.Repeat("n", maxAgentHandle), "3f9c2a")
	require.NoError(t, err, "a long name is trimmed to fit its suffix")
	assert.Len(t, got, maxAgentHandle)
	assert.True(t, strings.HasSuffix(got, "-3f9c2a"))
	got, err = agentHandle(strings.Repeat("n", maxAgentHandle-8)+".-"+strings.Repeat("n", 10), "3f9c2a")
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("n", maxAgentHandle-8)+"-3f9c2a", got, "no dot or hyphen is left before the suffix's hyphen")
}

// A new draft's handle is the agent's name; when another agent's listing on the portal holds it,
// a piece of this agent's ID is added.
func TestNewAgentHandle(t *testing.T) {
	t.Run("the name only", func(t *testing.T) {
		f := newAgentFixture(t)
		saved := f.savesNew()
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		require.NoError(t, err)
		assert.Equal(t, "triage", (*saved).PortalRef)
		calls := f.pubs.RefTakenByOtherCalls()
		require.Len(t, calls, 1)
		assert.Equal(t, testPortalOU, calls[0].OrgID)
		assert.Equal(t, f.portal.ID, calls[0].PortalID)
		assert.Equal(t, KindAgent, calls[0].Kind)
		assert.Equal(t, "triage", calls[0].Ref)
		assert.Equal(t, f.itemID(), calls[0].ItemID, "this agent's own listings don't count")
	})
	// Agent ids are time-ordered (UUIDv7): the suffix comes from their random end.
	takenUntil := func(free func(ref string) bool) func(context.Context, string, uuid.UUID, string, string, uuid.UUID) (bool, error) {
		return func(_ context.Context, _ string, _ uuid.UUID, _, ref string, _ uuid.UUID) (bool, error) {
			return !free(ref), nil
		}
	}
	const clashID = "01937a2b-0000-7000-8000-a1b2c3d4e5f6"
	t.Run("a clash adds the last 6 hex of the agent's id", func(t *testing.T) {
		f := newAgentFixture(t)
		f.agents.agent.ID = clashID
		saved := f.savesNew()
		f.pubs.RefTakenByOtherFunc = takenUntil(func(ref string) bool { return ref != "triage" })
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		require.NoError(t, err)
		assert.Equal(t, "triage-d4e5f6", (*saved).PortalRef)
		assert.Len(t, f.pubs.RefTakenByOtherCalls(), 2)
	})
	t.Run("more of the id while that is taken too", func(t *testing.T) {
		f := newAgentFixture(t)
		f.agents.agent.ID = clashID
		saved := f.savesNew()
		f.pubs.RefTakenByOtherFunc = takenUntil(func(ref string) bool { return len(ref) > len("triage-d4e5f6") })
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		require.NoError(t, err)
		assert.Equal(t, "triage-a1b2c3d4e5f6", (*saved).PortalRef, "12 hex")

		f = newAgentFixture(t)
		f.agents.agent.ID = clashID
		saved = f.savesNew()
		f.pubs.RefTakenByOtherFunc = takenUntil(func(ref string) bool { return len(ref) > len("triage-a1b2c3d4e5f6") })
		_, err = saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		require.NoError(t, err)
		assert.Equal(t, "triage-01937a2b000070008000a1b2c3d4e5f6", (*saved).PortalRef, "then the whole id")
	})
	t.Run("every candidate taken", func(t *testing.T) {
		f := newAgentFixture(t)
		f.savesNew()
		f.pubs.RefTakenByOtherFunc = takenUntil(func(string) bool { return false })
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		assert.ErrorIs(t, err, ErrListingHandleTaken)
		assert.Len(t, f.pubs.RefTakenByOtherCalls(), 4)
		assert.Empty(t, f.pubs.CreateDraftCalls())
	})
	t.Run("a live listing keeps its handle", func(t *testing.T) {
		f := newAgentFixture(t)
		live := f.liveListing(StatusPublished)
		live.PortalRef = "finance-triage" // made under an older rule, or with a suffix
		f.onlyLive(live)
		var saved *Publication
		f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication, _ ListingMatch) error {
			saved = p
			return nil
		}
		f.pubs.RefTakenByOtherFunc = nil // never called
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		require.NoError(t, err)
		assert.Equal(t, "finance-triage", saved.PortalRef)
	})
	t.Run("the published listing can't be read", func(t *testing.T) {
		f := newAgentFixture(t)
		down := errors.New("db down")
		f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
			if isDraft {
				return nil, gorm.ErrRecordNotFound
			}
			return nil, down
		}
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		assert.ErrorIs(t, err, down)
		assert.Empty(t, f.pubs.CreateDraftCalls())
	})
	t.Run("the check fails", func(t *testing.T) {
		f := newAgentFixture(t)
		f.savesNew()
		down := errors.New("db down")
		f.pubs.RefTakenByOtherFunc = func(context.Context, string, uuid.UUID, string, string, uuid.UUID) (bool, error) { return false, down }
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		require.ErrorIs(t, err, down)
		assert.Contains(t, err.Error(), "portal handle")
		assert.Empty(t, f.pubs.CreateDraftCalls())
	})
	t.Run("a re-saved draft whose handle another agent published under takes a free one", func(t *testing.T) {
		f := newAgentFixture(t)
		f.agents.agent.ID = clashID
		d := f.agentDraft(ptr(triageCard))
		d.PortalRef = "triage"
		f.onlyDraft(d)
		f.pubs.LiveRefTakenByOtherFunc = func(_ context.Context, _ string, _ uuid.UUID, _, ref string, item uuid.UUID) (bool, error) {
			assert.Equal(t, f.itemID(), item)
			return ref == "triage", nil
		}
		f.pubs.RefTakenByOtherFunc = takenUntil(func(ref string) bool { return ref != "triage" })
		var stored string
		f.pubs.UpdateDraftFunc = func(_ context.Context, p *Publication, _ time.Time) error {
			stored = p.PortalRef
			return nil
		}
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1", ProductionURL: "https://gw.example.com/triage"})
		require.NoError(t, err)
		assert.Equal(t, "triage-d4e5f6", stored)
		assert.Empty(t, f.pubs.CreateDraftCalls())

		// It can be published now.
		f.pushes(false)
		f.promotes(true)
		_, _, err = f.service().Publish(context.Background(), testPortalOU, "partners", triage, ListingMatch{})
		require.NoError(t, err)
		require.Len(t, f.client.CreateAgentCalls(), 1)
		assert.Equal(t, "triage-d4e5f6", f.client.CreateAgentCalls()[0].L.Handle)
	})
	t.Run("the live check fails on a re-save", func(t *testing.T) {
		f := newAgentFixture(t)
		f.onlyDraft(f.agentDraft(nil))
		down := errors.New("db down")
		f.pubs.LiveRefTakenByOtherFunc = func(context.Context, string, uuid.UUID, string, string, uuid.UUID) (bool, error) { return false, down }
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		require.ErrorIs(t, err, down)
		assert.Empty(t, f.pubs.UpdateDraftCalls())
	})
	t.Run("an existing draft whose handle no one else published under keeps it", func(t *testing.T) {
		f := newAgentFixture(t)
		d := f.agentDraft(nil)
		d.PortalRef = "kept"
		f.onlyDraft(d)
		f.pubs.UpdateDraftFunc = func(context.Context, *Publication, time.Time) error { return nil }
		f.pubs.RefTakenByOtherFunc = nil // never called
		_, err := saveTriage(f, DraftInput{DisplayName: "T", Version: "v1"})
		require.NoError(t, err)
		assert.Equal(t, "kept", d.PortalRef)
	})
}

func TestNormalizeAgentCard(t *testing.T) {
	got, err := normalizeAgentCard([]byte("\n {\"name\":\"a\",\"n\":9223372036854775807} \n"))
	require.NoError(t, err)
	assert.Equal(t, `{"name":"a","n":9223372036854775807}`, got, "kept as sent")
	got, err = normalizeAgentCard([]byte("\xef\xbb\xbf{\"name\":\"a\"}"))
	require.NoError(t, err, "a byte order mark is skipped, as the portal does")
	assert.Equal(t, `{"name":"a"}`, got)
	got, err = normalizeAgentCard([]byte(`{}`))
	require.NoError(t, err)
	assert.Equal(t, `{}`, got)
	exact := `{"x":"` + strings.Repeat("a", MaxDefinitionBytes-8) + `"}`
	require.Len(t, exact, MaxDefinitionBytes)
	_, err = normalizeAgentCard([]byte(exact))
	assert.NoError(t, err, "exactly the limit is taken")
	_, err = normalizeAgentCard([]byte(exact + " "))
	assert.ErrorIs(t, err, ErrDefinitionTooLarge)
}

func TestParseAgentCard(t *testing.T) {
	assert.Equal(t, AgentCardInfo{Skills: []AgentCardSkill{}}, parseAgentCard(nil))
	assert.Equal(t, AgentCardInfo{Skills: []AgentCardSkill{}}, parseAgentCard(ptr(`not json`)))
	assert.Equal(t, AgentCardInfo{Skills: []AgentCardSkill{}}, parseAgentCard(ptr(`{"name":1}`)), "a card of the wrong shape offers nothing")
	got := parseAgentCard(ptr(triageCard))
	assert.Equal(t, "Invoice Triage", got.Name)
	assert.Equal(t, "1.2.0", got.Version)
	assert.Equal(t, "Flags invoice problems.", got.Description)
	assert.Equal(t, []AgentCardSkill{
		{ID: "flag", Name: "Flag problems", Description: "Finds wrong totals."},
		{ID: "route", Name: "Route"},
	}, got.Skills)
}

func TestAgentListingViewURL(t *testing.T) {
	public := "https://portal.example.com/api-portal/acme/"
	assert.Equal(t, "https://portal.example.com/api-portal/acme/views/default/agent/fin%2Ftriage",
		agentListingViewURL(&Portal{URL: "https://api-portal:9544", PublicURL: &public}, "fin/triage"))
}
