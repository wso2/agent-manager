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
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// stubCatalog is a hand-written mcpcatalogv1.Catalog. Like the AI Gateway's,
// it returns the proxy with ErrNotDeployed when the proxy is not deployed.
type stubCatalog struct {
	proxy *mcpcatalogv1.Proxy
	err   error
}

func (s *stubCatalog) Describe(_ context.Context, orgID, handle string) (*mcpcatalogv1.Proxy, error) {
	if orgID != testPortalOU || handle != "deepwiki" {
		return nil, mcpcatalogv1.ErrNotFound
	}
	return s.proxy, s.err
}

func (s *stubCatalog) id() uuid.UUID { return uuid.MustParse(s.proxy.ID) }

const twoTools = `{"tools":[{"name":"read_wiki"},{"name":"ask"}],"resources":[],"prompts":[]}`

type fixture struct {
	portal  *Portal
	catalog *stubCatalog
	// noCatalog makes the catalog lookup fail, as when the AI Gateway is off.
	noCatalog bool
	portals   *PortalRepositoryMock
	pubs      *PublicationRepositoryMock
	client    *PortalClientMock
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		portal: &Portal{
			ID: uuid.New(), OrgID: testPortalOU, Handle: "partners", DisplayName: "Partners",
			URL: "https://partners.internal:9545", Status: PortalStatusActive,
		},
		catalog: &stubCatalog{proxy: &mcpcatalogv1.Proxy{
			ID: uuid.NewString(), Handle: "deepwiki", Name: "DeepWiki", Version: "v1",
			URL:   "https://gw.example.com/deepwiki/mcp",
			Tools: []map[string]any{{"name": "read_wiki"}, {"name": "ask"}},
		}},
		// No thumbnail or landing page unless a test stores one.
		pubs: &PublicationRepositoryMock{
			ContentKindsFunc: func(context.Context, string, uuid.UUID) ([]string, error) { return []string{}, nil },
			GetContentFunc: func(context.Context, string, uuid.UUID, string) (*Content, error) {
				return nil, gorm.ErrRecordNotFound
			},
		},
		client: &PortalClientMock{
			PutContentFunc: func(context.Context, portalclient.Target, portalclient.ListingKind, string, []byte) error { return nil },
		},
	}
	f.portals = &PortalRepositoryMock{
		GetByHandleFunc: func(_ context.Context, orgID, handle string) (*Portal, error) {
			if orgID != testPortalOU || handle != f.portal.Handle {
				return nil, gorm.ErrRecordNotFound
			}
			return f.portal, nil
		},
	}
	return f
}

func (f *fixture) service() *publishingService {
	lookup := func() (mcpcatalogv1.Catalog, bool) {
		if f.noCatalog {
			return nil, false
		}
		return f.catalog, true
	}
	return NewPublishingService(f.portals, f.pubs, lookup, stubCredentials{}, f.client, discardLogger()).(*publishingService)
}

func (f *fixture) draft(definition string) *Publication {
	return &Publication{
		ID: uuid.New(), OrgID: testPortalOU, PortalID: f.portal.ID, ItemID: f.catalog.id(),
		Kind: KindMCPProxy, IsDraft: true, PortalRef: "deepwiki", DisplayName: "DeepWiki", Version: "v1",
		EndpointURL: f.catalog.proxy.URL, ProductionURL: ptr(f.catalog.proxy.URL), Definition: &definition,
		UpdatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
}

func (f *fixture) onlyDraft(d *Publication) {
	f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
		if isDraft {
			return d, nil
		}
		return nil, gorm.ErrRecordNotFound
	}
}

func notFound(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) {
	return nil, gorm.ErrRecordNotFound
}

func TestSaveDraftCreatesFromProxy(t *testing.T) {
	f := newFixture(t)
	var saved *Publication
	f.pubs.GetFunc = notFound
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication) error {
		saved = p
		return nil
	}
	l, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki",
		DraftInput{DisplayName: " DeepWiki ", Version: "v1"})
	require.NoError(t, err)
	require.NotNil(t, saved)
	assert.True(t, saved.IsDraft)
	assert.Equal(t, "DeepWiki", saved.DisplayName)
	assert.Equal(t, "deepwiki", saved.PortalRef, "the listing handle is the proxy handle")
	assert.Equal(t, "https://gw.example.com/deepwiki/mcp", saved.EndpointURL)
	assert.Equal(t, f.catalog.id(), saved.ItemID)
	assert.JSONEq(t, twoTools, *saved.Definition)
	require.NotNil(t, saved.SyncedDefinition, "a new draft is synced with the proxy")
	assert.JSONEq(t, twoTools, *saved.SyncedDefinition)
	assert.Equal(t, DefinitionCounts{Tools: 2}, l.Counts)
	assert.Empty(t, l.ViewURL, "a draft has no page on the portal")
}

// As on the API Control Plane, a proxy not deployed can be listed: it has no
// gateway URL, so the listing starts without a production URL, and its tools
// are the ones stored when it was added.
func TestSaveDraftOfAProxyNotDeployed(t *testing.T) {
	f := newFixture(t)
	f.catalog.proxy.URL = ""
	f.catalog.err = mcpcatalogv1.ErrNotDeployed
	var saved *Publication
	f.pubs.GetFunc = notFound
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication) error {
		saved = p
		return nil
	}
	_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki",
		DraftInput{DisplayName: "DeepWiki", Version: "v1"})
	require.NoError(t, err)
	require.NotNil(t, saved)
	assert.Empty(t, saved.EndpointURL)
	assert.Nil(t, saved.ProductionURL, "no gateway URL to start the production URL with")
	assert.JSONEq(t, twoTools, *saved.Definition)

	t.Run("with a production URL set", func(t *testing.T) {
		saved = nil
		_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki",
			DraftInput{DisplayName: "DeepWiki", Version: "v1", ProductionURL: "https://mcp.example.com/deepwiki"})
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Equal(t, "https://mcp.example.com/deepwiki", *saved.ProductionURL)
	})
}

func TestSaveDraftKeepsDefinitionUnlessRefreshed(t *testing.T) {
	f := newFixture(t)
	custom := `{"tools":[{"name":"only_this"}],"resources":[],"prompts":[]}`
	existing := f.draft(custom)
	f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) { return existing, nil }
	var stored *Publication
	f.pubs.UpdateDraftFunc = func(_ context.Context, p *Publication, _ time.Time) error {
		stored = p
		return nil
	}
	svc := f.service()
	_, err := svc.SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v2"})
	require.NoError(t, err)
	assert.JSONEq(t, custom, *stored.Definition)

	_, err = svc.SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki",
		DraftInput{DisplayName: "D", Version: "v2", RefreshDefinition: true})
	require.NoError(t, err)
	assert.JSONEq(t, twoTools, *stored.Definition)
	require.NotNil(t, stored.SyncedDefinition, "a refresh syncs the draft with the proxy")
	assert.JSONEq(t, twoTools, *stored.SyncedDefinition)
}

// The synced definition records everything the server offered at the last sync, so the
// console can tell a new tool from one left out on purpose.
func TestDraftSyncedDefinition(t *testing.T) {
	f := newFixture(t)
	listed := `{"tools":[{"name":"ask"}],"resources":[],"prompts":[]}`
	d := f.draft(listed)
	f.onlyDraft(d)
	var stored *Publication
	f.pubs.UpdateDraftFunc = func(_ context.Context, p *Publication, _ time.Time) error {
		stored = p
		return nil
	}
	svc := f.service()
	ctx := context.Background()

	got, err := svc.GetDraftSyncedDefinition(ctx, testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.JSONEq(t, listed, string(got), "not recorded yet: the listing's own definition stands in")

	require.NoError(t, svc.ReplaceDraftSyncedDefinition(ctx, testPortalOU, "partners", "deepwiki",
		[]byte(`{"tools":[{"name":"ask"},{"name":"read_wiki"}],"x":1}`)))
	require.NotNil(t, stored)
	assert.JSONEq(t, `{"tools":[{"name":"ask"},{"name":"read_wiki"}],"resources":[],"prompts":[]}`, *stored.SyncedDefinition)
	assert.JSONEq(t, listed, *stored.Definition, "what is listed is not touched")

	got, err = svc.GetDraftSyncedDefinition(ctx, testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.JSONEq(t, *stored.SyncedDefinition, string(got))

	require.NoError(t, svc.ReplaceDraftSyncedDefinition(ctx, testPortalOU, "partners", "deepwiki", []byte(`{}`)),
		"a server that offers nothing can be synced with")
	assert.JSONEq(t, `{"tools":[],"resources":[],"prompts":[]}`, *stored.SyncedDefinition)

	err = svc.ReplaceDraftSyncedDefinition(ctx, testPortalOU, "partners", "deepwiki", []byte(`{"tools":[{}]}`))
	assert.ErrorIs(t, err, ErrDefinitionInvalid)
}

func TestSaveDraftRefusals(t *testing.T) {
	cases := map[string]struct {
		setup func(f *fixture)
		in    DraftInput
		want  error
	}{
		"missing version": {in: DraftInput{DisplayName: "D"}, want: httpx.ErrInvalidInput},
		"project proxy": {
			setup: func(f *fixture) { f.catalog.proxy, f.catalog.err = nil, mcpcatalogv1.ErrProjectOwned },
			in:    DraftInput{DisplayName: "D", Version: "v1"}, want: httpx.ErrInvalidInput,
		},
		"gateway URL the portal can't keep": {
			setup: func(f *fixture) {
				f.catalog.proxy.URL = "https://gw.example.com/" + strings.Repeat("a", maxListingURL)
				f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) {
					return nil, gorm.ErrRecordNotFound
				}
			},
			in: DraftInput{DisplayName: "D", Version: "v1"}, want: httpx.ErrInvalidInput,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if tc.setup != nil {
				tc.setup(f)
			}
			_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", tc.in)
			assert.ErrorIs(t, err, tc.want)
		})
	}
	t.Run("unknown portal", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.service().SaveDraft(context.Background(), testPortalOU, "nope", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
		assert.ErrorIs(t, err, ErrPortalNotFound)
	})
}

func TestPublishFirstTime(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(twoTools)
	f.onlyDraft(draft)
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	f.client.CreateFunc = func(_ context.Context, target portalclient.Target, kind portalclient.ListingKind, l portalclient.Listing) error {
		assert.Equal(t, portalclient.MCPServer, kind)
		assert.Equal(t, "deepwiki", l.Handle)
		assert.JSONEq(t, twoTools, string(l.Definition))
		assert.Equal(t, "SharedKey test", target.Authorization)
		return nil
	}
	f.pubs.PromoteFunc = func(_ context.Context, _ string, id uuid.UUID, readAt time.Time, _ string) (*Publication, bool, error) {
		assert.Equal(t, draft.ID, id)
		assert.Equal(t, draft.UpdatedAt, readAt)
		live := *draft
		live.IsDraft = false
		return &live, true, nil
	}
	l, created, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, "https://partners.internal:9545/api-portal/default/views/default/mcp/deepwiki", l.ViewURL)
}

// As Platform API: a listing already on the portal under this handle, but not
// recorded here (a first publish whose reply was lost, say), is updated.
func TestPublishUpdatesAnExistingListingNotRecordedHere(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(twoTools)
	f.onlyDraft(draft)
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return true, nil
	}
	f.client.UpdateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
		live := *draft
		live.IsDraft = false
		return &live, true, nil
	}
	// CreateFunc nil: never called for a listing that exists.
	_, created, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.True(t, created)
	assert.Len(t, f.client.UpdateCalls(), 1)
}

func TestRepublishUpdates(t *testing.T) {
	f := newFixture(t)
	draft, live := f.draft(twoTools), f.draft(twoTools)
	live.IsDraft = false
	f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
		if isDraft {
			return draft, nil
		}
		return live, nil
	}
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return true, nil
	}
	f.client.UpdateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
		return live, false, nil
	}
	_, created, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.False(t, created)
	assert.Len(t, f.client.UpdateCalls(), 1)
}

func TestPublishPortalFailures(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"subscriptions", &portalclient.Error{Failure: portalclient.FailureRejected, StatusCode: 409, Code: "ERR_SUB_EXIST"}, ErrPortalRejected},
		{"bad key", &portalclient.Error{Failure: portalclient.FailureUnauthorized, StatusCode: 401}, ErrPortalUnavailable},
		{"down", &portalclient.Error{Failure: portalclient.FailureUnreachable}, ErrPortalUnavailable},
		{"server error", &portalclient.Error{Failure: portalclient.FailureUnexpectedStatus, StatusCode: 502}, ErrPortalUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.onlyDraft(f.draft(twoTools))
			f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
				return false, nil
			}
			f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
				return tc.err
			}
			// DeleteFunc nil: a failed create is not taken down; a listing it may have
			// made anyway is updated by the next publish.
			_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
			assert.ErrorIs(t, err, tc.want)
			assert.NotContains(t, err.Error(), "ERR_SUB_EXIST", "the portal's codes are translated, not echoed")
		})
	}
}

func TestPublishDraftChangedDuringPush(t *testing.T) {
	f := newFixture(t)
	f.onlyDraft(f.draft(twoTools))
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
		return nil, false, ErrDraftChanged
	}
	// DeleteFunc nil: the listing stays; the next publish updates it.
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, ErrDraftChanged)
}

func TestUnpublishWorksForAnUndeployedProxy(t *testing.T) {
	f := newFixture(t)
	f.catalog.err = mcpcatalogv1.ErrNotDeployed
	live := f.draft(twoTools)
	live.IsDraft = false
	f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) { return live, nil }
	f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) error { return nil }
	f.pubs.DemoteFunc = func(context.Context, string, uuid.UUID, string) error { return nil }
	require.NoError(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", "deepwiki"))
	assert.Len(t, f.pubs.DemoteCalls(), 1)
}

func TestUnpublishPortalRefuses(t *testing.T) {
	f := newFixture(t)
	live := f.draft(twoTools)
	live.IsDraft = false
	f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) { return live, nil }
	f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) error {
		return &portalclient.Error{Failure: portalclient.FailureRejected, StatusCode: 409, Code: "ERR_SUB_EXIST"}
	}
	// DemoteFunc nil: the live listing stays recorded.
	err := f.service().Unpublish(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, ErrPortalRejected)
}

// As Platform API: a published proxy can be deleted; its drafts and listing
// records go, and the portal is not called.
func TestRemoveProxyListings(t *testing.T) {
	proxy := uuid.New()
	t.Run("removes every record, without calling the portal", func(t *testing.T) {
		f := newFixture(t)
		f.pubs.DeleteByItemFunc = func(context.Context, string, uuid.UUID) error { return nil }
		// Client funcs nil: the portal is not called.
		require.NoError(t, f.service().RemoveProxyListings(context.Background(), testPortalOU, proxy.String()))
		require.Len(t, f.pubs.DeleteByItemCalls(), 1)
		assert.Equal(t, proxy, f.pubs.DeleteByItemCalls()[0].ItemID)
	})
	t.Run("a failure is returned, so the event is delivered again", func(t *testing.T) {
		f := newFixture(t)
		down := errors.New("db down")
		f.pubs.DeleteByItemFunc = func(context.Context, string, uuid.UUID) error { return down }
		assert.ErrorIs(t, f.service().RemoveProxyListings(context.Background(), testPortalOU, proxy.String()), down)
	})
	t.Run("an id it cannot have stored removes nothing", func(t *testing.T) {
		f := newFixture(t)
		// DeleteByItemFunc nil: the repository is not asked.
		assert.Error(t, f.service().RemoveProxyListings(context.Background(), testPortalOU, "not-a-uuid"))
	})
}

// As Platform API, a portal's status stops neither a draft nor a publish.
func TestPortalNotActiveStopsNothing(t *testing.T) {
	f := newFixture(t)
	f.portal.Status = PortalStatusPending
	portal, proxy, err := f.service().load(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.Equal(t, PortalStatusPending, portal.Status)
	assert.Equal(t, "deepwiki", proxy.Handle)
}

// Limits count characters, as the columns do: a name in a script of several bytes a
// character gets its whole length.
func TestSaveDraftCountsCharacters(t *testing.T) {
	f := newFixture(t)
	f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) {
		return nil, gorm.ErrRecordNotFound
	}
	f.pubs.CreateDraftFunc = func(context.Context, *Publication) error { return nil }
	f.pubs.ContentKindsFunc = func(context.Context, string, uuid.UUID) ([]string, error) { return nil, nil }
	in := DraftInput{
		DisplayName: strings.Repeat("අ", maxListingName), Version: strings.Repeat("අ", maxListingVersion),
		Description: strings.Repeat("අ", maxListingDesc),
	}
	_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", in)
	require.NoError(t, err)
	in.Description += "අ"
	_, err = f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", in)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// All the portal calls of one unpublish share a deadline; recording it does not.
func TestPortalCallsShareADeadline(t *testing.T) {
	f := newFixture(t)
	live := f.draft(twoTools)
	live.IsDraft = false
	f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) { return live, nil }
	f.client.DeleteFunc = func(ctx context.Context, _ portalclient.Target, _ portalclient.ListingKind, _ string) error {
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.LessOrEqual(t, time.Until(deadline), portalOperationTimeout)
		return nil
	}
	f.pubs.DemoteFunc = func(ctx context.Context, _ string, _ uuid.UUID, _ string) error {
		_, ok := ctx.Deadline()
		assert.False(t, ok, "the record of what happened is not cut short")
		return nil
	}
	require.NoError(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", "deepwiki"))
}

// As Platform API: unpublishing or deprecating what is not published is a conflict.
func TestNotPublishedIsAStateConflict(t *testing.T) {
	f := newFixture(t)
	f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) {
		return nil, gorm.ErrRecordNotFound
	}
	assert.ErrorIs(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", "deepwiki"), ErrStateConflict)
	_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, ErrStateConflict)
}

func TestPublishingNeedsTheCatalog(t *testing.T) {
	f := newFixture(t)
	f.noCatalog = true
	_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki",
		DraftInput{DisplayName: "D", Version: "v1"})
	assert.ErrorIs(t, err, ErrCatalogUnavailable)
}

func TestListForProxy(t *testing.T) {
	f := newFixture(t)
	other := Portal{ID: uuid.New(), Handle: "main", DisplayName: "Main", URL: "https://main.internal"}
	draftOnMain := f.draft(twoTools)
	draftOnMain.PortalID = other.ID
	live := f.draft(twoTools)
	live.IsDraft = false
	pending := f.draft(twoTools)
	f.pubs.ListByItemFunc = func(context.Context, string, uuid.UUID) ([]PublicationWithPortal, error) {
		return []PublicationWithPortal{
			{Publication: *live, Portal: *f.portal},
			{Publication: *draftOnMain, Portal: other},
			{Publication: *pending, Portal: *f.portal},
		}, nil
	}
	list, gatewayURL, err := f.service().ListForProxy(context.Background(), testPortalOU, "deepwiki")
	require.NoError(t, err)
	assert.Equal(t, f.catalog.proxy.URL, gatewayURL, "offered as the production URL before a draft is saved")
	require.Len(t, list, 2)
	assert.NotNil(t, list[0].Live)
	assert.NotNil(t, list[0].Draft, "a published listing with unpublished changes")
	assert.Contains(t, list[0].ViewURL, "/views/default/mcp/deepwiki")
	assert.Nil(t, list[1].Live)
}

func TestViewURLUsesPublicURL(t *testing.T) {
	public := "https://portal.example.com/api-portal/acme/"
	p := &Portal{URL: "https://api-portal:9544", PublicURL: &public}
	assert.Equal(t, "https://portal.example.com/api-portal/acme/views/default/mcp/deep%2Fwiki", mcpListingViewURL(p, "deep/wiki"))
}

func TestViewURLWithoutPublicURLUsesTheDefaultOrganization(t *testing.T) {
	p := &Portal{URL: "https://api-portal:9544/"}
	assert.Equal(t, "https://api-portal:9544/api-portal/default/views/default/mcp/deepwiki", mcpListingViewURL(p, "deepwiki"))
}

func TestNormalizeMCPDefinition(t *testing.T) {
	got, _, err := NormalizeMCPDefinition([]byte(`{"tools":null,"prompts":[{"name":"p"}],"x":1}`))
	require.NoError(t, err)
	assert.JSONEq(t, `{"tools":[],"resources":[],"prompts":[{"name":"p"}]}`, got)
	for name, in := range map[string]string{
		"not json": `{`, "array": `[{"name":"a"}]`, "empty": `{"tools":[]}`, "tools not a list": `{"tools":{"name":"a"}}`,
		"entry not object": `{"tools":["a"]}`, "no name": `{"tools":[{"x":1}]}`, "blank name": `{"resources":[{"name":" "}]}`, "null": `null`,
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := NormalizeMCPDefinition([]byte(in))
			assert.ErrorIs(t, err, ErrDefinitionInvalid)
		})
	}
	big, err := json.Marshal(map[string]any{"tools": []map[string]string{{"name": strings.Repeat("x", MaxDefinitionBytes)}}})
	require.NoError(t, err)
	_, _, err = NormalizeMCPDefinition(big)
	assert.ErrorIs(t, err, ErrDefinitionTooLarge)
}

func TestPortalErrorNamesARefusedKey(t *testing.T) {
	f := newFixture(t)
	err := f.service().portalError(context.Background(), testPortalOU, f.portal, "publish the listing",
		&portalclient.Error{Failure: portalclient.FailureUnauthorized, StatusCode: 401})
	require.ErrorIs(t, err, ErrPortalUnavailable)
	assert.Contains(t, err.Error(), "portal access key")
}
