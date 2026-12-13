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

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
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

// As Platform API, a portal's status doesn't stop resolving it, which every draft and
// publish operation starts with.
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
	f.pubs.ContentKindsFunc = func(context.Context, string, uuid.UUID) ([]string, error) { return []string{}, nil }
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
		assert.NoError(t, ctx.Err(), "the record of what happened is not cut short")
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

// A caller who disconnects once the portal has answered doesn't leave the portal and the
// records apart: what the portal did is still recorded.
func TestPortalCallsAreRecordedAfterTheCallerHasGone(t *testing.T) {
	ctx, hangUp := context.WithCancel(context.Background())
	defer hangUp()
	f := newFixture(t)
	draft := f.draft(twoTools)
	f.onlyDraft(draft)
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	f.client.PutContentFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string, []byte) error {
		hangUp()
		return nil
	}
	f.pubs.PromoteFunc = func(ctx context.Context, _ string, _ uuid.UUID, _ time.Time, _ string) (*Publication, bool, error) {
		live := *draft
		live.IsDraft = false
		return &live, true, ctx.Err()
	}
	_, created, err := f.service().Publish(ctx, testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.True(t, created)
}

// A proxy deleted while its draft is saved, or while it is published, leaves no record
// behind and is answered as gone.
func TestProxyDeletedMeanwhile(t *testing.T) {
	t.Run("during a new draft's save", func(t *testing.T) {
		f := newFixture(t)
		f.pubs.GetFunc = notFound
		f.pubs.CreateDraftFunc = func(context.Context, *Publication) error {
			f.catalog.err = mcpcatalogv1.ErrNotFound
			return nil
		}
		f.pubs.DeleteByItemFunc = func(context.Context, string, uuid.UUID) error { return nil }
		_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
		require.ErrorIs(t, err, ErrMCPProxyNotFound)
		assert.Len(t, f.pubs.DeleteByItemCalls(), 1)
	})
	t.Run("and its cleanup fails", func(t *testing.T) {
		f := newFixture(t)
		f.pubs.GetFunc = notFound
		f.pubs.CreateDraftFunc = func(context.Context, *Publication) error {
			f.catalog.err = mcpcatalogv1.ErrNotFound
			return nil
		}
		down := errors.New("db down")
		f.pubs.DeleteByItemFunc = func(context.Context, string, uuid.UUID) error { return down }
		_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
		assert.ErrorIs(t, err, down)
	})
	t.Run("during a publish", func(t *testing.T) {
		f := newFixture(t)
		f.onlyDraft(f.draft(twoTools))
		f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
			return true, nil
		}
		f.client.UpdateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
			return nil
		}
		f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
			f.catalog.err = mcpcatalogv1.ErrNotFound
			return nil, false, ErrDraftChanged
		}
		_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
		assert.ErrorIs(t, err, ErrMCPProxyNotFound)
	})
}

// The portal keeps a listing's labels when none are sent, so clearing them names its default view.
func TestClearedLabels(t *testing.T) {
	assert.Nil(t, clearedLabels(nil, false), "a new listing gets the portal's default label without being told")
	assert.Equal(t, []string{defaultView}, clearedLabels(nil, true), "an existing one is told, so its old labels go")
	assert.Equal(t, []string{"partners"}, clearedLabels([]string{"partners"}, true))
}

// A first publish that reached the portal but was never recorded still clears the labels
// on the retry: the portal's own answer decides, not the records.
func TestClearingLabelsAfterAnUnrecordedPublish(t *testing.T) {
	f := newFixture(t)
	f.onlyDraft(f.draft(twoTools))
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return true, nil
	}
	var sent portalclient.Listing
	f.client.UpdateFunc = func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, l portalclient.Listing) error {
		sent = l
		return nil
	}
	f.client.PutContentFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string, []byte) error { return nil }
	f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
		return &Publication{}, true, nil
	}
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.Equal(t, []string{defaultView}, sent.Labels)
}

func TestDefinitionFromProxy(t *testing.T) {
	got, err := definitionFromProxy(&mcpcatalogv1.Proxy{Tools: []map[string]any{{"name": "ask"}, {"title": "no name"}, {"name": " "}}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"tools":[{"name":"ask"}],"resources":[],"prompts":[]}`, *got, "an unnamed tool doesn't hide the others")

	got, err = definitionFromProxy(&mcpcatalogv1.Proxy{})
	require.NoError(t, err)
	assert.Nil(t, got)

	tooBig := []map[string]any{{"name": strings.Repeat("x", MaxDefinitionBytes)}}
	_, err = definitionFromProxy(&mcpcatalogv1.Proxy{Tools: tooBig})
	assert.ErrorIs(t, err, ErrDefinitionTooLarge)

	t.Run("a draft still saves, and a refresh says why", func(t *testing.T) {
		f := newFixture(t)
		f.catalog.proxy.Tools = tooBig
		f.pubs.GetFunc = notFound
		f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication) error {
			assert.Nil(t, p.Definition)
			return nil
		}
		_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
		require.NoError(t, err)
		f.onlyDraft(f.draft(twoTools))
		_, err = f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki",
			DraftInput{DisplayName: "D", Version: "v1", RefreshDefinition: true})
		assert.ErrorIs(t, err, ErrDefinitionTooLarge)
	})
}

// The three publishing actions record which portal they acted on.
func TestPublishingAuditNamesThePortal(t *testing.T) {
	rec := &recordedAudit{details: map[string]any{}}
	auditListing(modkit.WithAuditScope(context.Background(), rec), KindMCPProxy, uuid.New(), "deepwiki", &Portal{Handle: "partners"})
	assert.Equal(t, map[string]any{"portal": "partners"}, rec.details)
	declared := 0
	for _, a := range Module().Manifest().AuditActions {
		if a.Name == ActionPublish || a.Name == ActionUnpublish || a.Name == ActionDeprecate {
			assert.Equal(t, map[string]string{"portal": "name"}, a.Details, a.Name)
			assert.Equal(t, "notice", a.Severity, a.Name)
			declared++
		}
	}
	assert.Equal(t, 3, declared)
}

// A failing database is an unexpected error of every operation, not a missing listing.
func TestPublishingReportsDatabaseFailures(t *testing.T) {
	down := errors.New("db down")
	ctx, org := context.Background(), testPortalOU
	calls := map[string]func(s *publishingService) error{
		"get draft": func(s *publishingService) error { _, err := s.GetDraft(ctx, org, "partners", "deepwiki"); return err },
		"save draft": func(s *publishingService) error {
			_, err := s.SaveDraft(ctx, org, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
			return err
		},
		"replace definition": func(s *publishingService) error {
			return s.ReplaceDraftDefinition(ctx, org, "partners", "deepwiki", []byte(twoTools))
		},
		"replace synced definition": func(s *publishingService) error {
			return s.ReplaceDraftSyncedDefinition(ctx, org, "partners", "deepwiki", []byte(twoTools))
		},
		"get publication": func(s *publishingService) error {
			_, err := s.GetPublication(ctx, org, "partners", "deepwiki")
			return err
		},
		"publish":   func(s *publishingService) error { _, _, err := s.Publish(ctx, org, "partners", "deepwiki"); return err },
		"unpublish": func(s *publishingService) error { return s.Unpublish(ctx, org, "partners", "deepwiki") },
		"deprecate": func(s *publishingService) error { _, err := s.Deprecate(ctx, org, "partners", "deepwiki"); return err },
		"get content": func(s *publishingService) error {
			_, err := s.GetDraftContent(ctx, org, "partners", "deepwiki", ContentThumbnail)
			return err
		},
		"delete content": func(s *publishingService) error {
			return s.DeleteDraftContent(ctx, org, "partners", "deepwiki", ContentThumbnail)
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) { return nil, down }
			assert.ErrorIs(t, call(f.service()), down)
			f.portals.GetByHandleFunc = func(context.Context, string, string) (*Portal, error) { return nil, down }
			assert.ErrorIs(t, call(f.service()), down)
		})
	}
}

// A draft changed or removed by another request while it is saved.
func TestDraftSaveConflicts(t *testing.T) {
	ctx, org := context.Background(), testPortalOU
	save := func(s *publishingService) error {
		_, err := s.SaveDraft(ctx, org, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
		return err
	}
	replace := func(s *publishingService) error {
		return s.ReplaceDraftDefinition(ctx, org, "partners", "deepwiki", []byte(twoTools))
	}
	replaceSynced := func(s *publishingService) error {
		return s.ReplaceDraftSyncedDefinition(ctx, org, "partners", "deepwiki", []byte(twoTools))
	}
	down := errors.New("db down")
	for _, tc := range []struct {
		name         string
		call         func(*publishingService) error
		stored, want error
	}{
		{"save, removed", save, gorm.ErrRecordNotFound, httpx.ErrConflict},
		{"save, changed", save, httpx.ErrConflict, httpx.ErrConflict},
		{"save, database down", save, down, down},
		{"definition, removed", replace, gorm.ErrRecordNotFound, ErrDraftNotFound},
		{"definition, changed", replace, httpx.ErrConflict, httpx.ErrConflict},
		{"definition, database down", replace, down, down},
		{"synced definition, removed", replaceSynced, gorm.ErrRecordNotFound, ErrDraftNotFound},
		{"synced definition, changed", replaceSynced, httpx.ErrConflict, httpx.ErrConflict},
		{"synced definition, database down", replaceSynced, down, down},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.onlyDraft(f.draft(twoTools))
			f.pubs.UpdateDraftFunc = func(context.Context, *Publication, time.Time) error { return tc.stored }
			assert.ErrorIs(t, tc.call(f.service()), tc.want)
		})
	}
}

// A draft removed while it is published is not found, as on Platform API.
func TestDraftRemovedDuringPublish(t *testing.T) {
	f := newFixture(t)
	f.onlyDraft(f.draft(twoTools))
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return true, nil
	}
	f.client.UpdateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
		return nil, false, ErrDraftNotFound
	}
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, ErrDraftNotFound)
}

// An unknown proxy is reported before an unknown portal, in Platform API's order.
func TestUnknownProxyBeforeUnknownPortal(t *testing.T) {
	f := newFixture(t)
	f.catalog.err = mcpcatalogv1.ErrNotFound
	f.portals.GetByHandleFunc = func(context.Context, string, string) (*Portal, error) { return nil, gorm.ErrRecordNotFound }
	_, err := f.service().GetDraft(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, ErrMCPProxyNotFound)
}

// A handle no proxy or portal could have is refused before any read.
func TestUnstorableHandlesAreRefused(t *testing.T) {
	f := newFixture(t)
	_, err := f.service().GetDraft(context.Background(), testPortalOU, "partners", "deep\x00wiki")
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	_, err = f.service().GetDraft(context.Background(), testPortalOU, "part\x00ners", "deepwiki")
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// Unpublishing a proxy that is deleted meanwhile says the proxy is gone.
func TestUnpublishWhileTheProxyIsDeleted(t *testing.T) {
	f := newFixture(t)
	live := f.draft(twoTools)
	live.IsDraft = false
	f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
		if isDraft {
			return nil, gorm.ErrRecordNotFound
		}
		return live, nil
	}
	f.client.DeleteFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) error { return nil }
	f.pubs.DemoteFunc = func(context.Context, string, uuid.UUID, string) error {
		f.catalog.err = mcpcatalogv1.ErrNotFound
		return gorm.ErrRecordNotFound
	}
	err := f.service().Unpublish(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, ErrMCPProxyNotFound)
}

// Every change to a listing names the MCP proxy and the portal on its audit record, a
// draft save as much as a publish.
func TestDraftChangesNameWhatTheyChanged(t *testing.T) {
	rec := &recordedAudit{details: map[string]any{}}
	ctx := modkit.WithAuditScope(context.Background(), rec)
	f := newFixture(t)
	f.pubs.GetFunc = notFound
	f.pubs.CreateDraftFunc = func(context.Context, *Publication) error { return nil }
	_, err := f.service().SaveDraft(ctx, testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
	require.NoError(t, err)
	assert.Equal(t, KindMCPProxy, rec.resource[0])
	assert.Equal(t, "deepwiki", rec.resource[2])
	assert.Equal(t, map[string]any{"portal": "partners"}, rec.details)
	for _, a := range Module().Manifest().AuditActions {
		switch a.Name {
		case ActionSaveDraft, ActionReplaceDefinition, ActionSaveThumbnail, ActionDeleteThumbnail, ActionSaveLandingPage, ActionDeleteLandingPage:
			assert.Equal(t, map[string]string{"portal": "name"}, a.Details, a.Name)
		}
	}
}

// A portal changed between its read and its key's is not called: the new key never goes to
// the old URL.
func TestPortalChangedBeforeTheCallIsNotCalled(t *testing.T) {
	f := newFixture(t)
	f.onlyDraft(f.draft(twoTools))
	reads := 0
	f.portals.GetByHandleFunc = func(context.Context, string, string) (*Portal, error) {
		reads++
		p := *f.portal
		if reads > 1 {
			p.URL, p.UpdatedAt = "https://moved.example.com", p.UpdatedAt.Add(time.Second)
		}
		return &p, nil
	}
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		t.Fatal("the portal must not be called")
		return false, nil
	}
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, httpx.ErrConflict)

	live := f.draft(twoTools)
	live.IsDraft, live.Status = false, ptr(StatusPublished)
	f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
		if isDraft {
			return nil, gorm.ErrRecordNotFound
		}
		return live, nil
	}
	reads = 0
	assert.ErrorIs(t, f.service().Unpublish(context.Background(), testPortalOU, "partners", "deepwiki"), httpx.ErrConflict)
	reads = 0
	_, err = f.service().Deprecate(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, httpx.ErrConflict)
}

// A portal deleted while the call is prepared is not found.
func TestPortalDeletedBeforeTheCall(t *testing.T) {
	f := newFixture(t)
	f.onlyDraft(f.draft(twoTools))
	reads := 0
	f.portals.GetByHandleFunc = func(context.Context, string, string) (*Portal, error) {
		reads++
		if reads > 1 {
			return nil, gorm.ErrRecordNotFound
		}
		p := *f.portal
		return &p, nil
	}
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, ErrPortalNotFound)
}

func TestListForProxyRefusesUnstorableHandles(t *testing.T) {
	f := newFixture(t)
	for _, bad := range []string{"deep\x00wiki", "deep\xffwiki"} {
		_, _, err := f.service().ListForProxy(context.Background(), testPortalOU, bad)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, "%q", bad)
	}
}

// A new draft whose MCP proxy can't be read again right after the save is removed, and the
// save fails: if the proxy was deleted meanwhile, nothing else would remove the draft.
func TestNewDraftRemovedWhenItsProxyCantBeChecked(t *testing.T) {
	f := newFixture(t)
	f.pubs.GetFunc = notFound
	down := errors.New("db down")
	inserted := uuid.New()
	insertedAt := time.Now().UTC().Truncate(time.Microsecond)
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication) error {
		p.ID, p.UpdatedAt = inserted, insertedAt
		f.catalog.err = down
		return nil
	}
	var removedOrg string
	var removed uuid.UUID
	var removedAt time.Time
	f.pubs.DeleteDraftFunc = func(_ context.Context, orgID string, id uuid.UUID, readAt time.Time) error {
		removedOrg, removed, removedAt = orgID, id, readAt
		return nil
	}
	_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
	require.ErrorIs(t, err, down)
	assert.Equal(t, testPortalOU, removedOrg)
	assert.Equal(t, inserted, removed, "only this draft is removed")
	assert.True(t, insertedAt.Equal(removedAt), "and only as this request saved it")
	assert.Empty(t, f.pubs.DeleteByItemCalls(), "the proxy's other listings stay")

	f.pubs.DeleteDraftFunc = func(context.Context, string, uuid.UUID, time.Time) error { return errors.New("still down") }
	f.catalog.err = nil
	f.pubs.CreateDraftFunc = func(context.Context, *Publication) error { f.catalog.err = down; return nil }
	_, err = f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
	assert.ErrorIs(t, err, down)
}

// A change that succeeded is reported as such even when its plan names or content can't be
// read afterwards: what is known is kept, the rest is marked unknown.
func TestSavedDraftIsReportedWhenItsDetailsCantBeRead(t *testing.T) {
	f := newFixture(t)
	f.pubs.GetFunc = notFound
	f.pubs.CreateDraftFunc = func(context.Context, *Publication) error { return nil }
	f.pubs.ContentKindsFunc = func(context.Context, string, uuid.UUID) ([]string, error) { return nil, errors.New("db down") }
	l, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
	require.NoError(t, err)
	assert.True(t, l.Partial)
	assert.Equal(t, 2, l.Counts.Tools, "the definition's counts are kept")
	resp := toDraftResponse(l)
	assert.Nil(t, resp.HasThumbnail, "unknown, not false")
	assert.Nil(t, resp.HasLandingPage)
}

// A definition is read from the listing's own record, without the reads a full view makes.
func TestDefinitionReadsDontNeedTheListingsDetails(t *testing.T) {
	f := newFixture(t)
	f.onlyDraft(f.draft(twoTools))
	f.pubs.ContentKindsFunc = func(context.Context, string, uuid.UUID) ([]string, error) {
		t.Fatal("a definition read doesn't read the content")
		return nil, nil
	}
	def, err := f.service().GetDraftDefinition(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.JSONEq(t, twoTools, string(def))
	_, err = f.service().GetDraftSyncedDefinition(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
}
