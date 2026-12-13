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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

var perMinute = []portalclient.PlanLimit{{LimitType: "REQUEST_COUNT", LimitCount: 100, TimeUnit: "MINUTE", TimeAmount: 1}}

// withPlans gives the fixture's proxy the plans it offers and the service a lookup over plans.
func (f *fixture) withPlans(offered []string, plans ...ListingPlan) *publishingService {
	f.catalog.proxy.SubscriptionPlans = offered
	s := f.service()
	s.SetPlans(func(_ context.Context, orgID string, handles []string) (map[string]ListingPlan, error) {
		out := map[string]ListingPlan{}
		for _, h := range handles {
			for _, p := range plans {
				if p.Handle == h {
					out[h] = p
				}
			}
		}
		return out, nil
	})
	return s
}

func TestSaveDraftStartsWithTheProxysActivePlans(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"gold", "old"},
		ListingPlan{Handle: "gold", Name: "Gold", Usable: true},
		ListingPlan{Handle: "old", Name: "Old", Usable: false})
	f.pubs.GetFunc = notFound
	var saved *Publication
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication) error { saved = p; return nil }
	l, err := s.SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
	require.NoError(t, err)
	assert.Equal(t, []string{"gold"}, saved.SubscriptionPlans)
	assert.Equal(t, []PlanRef{{Handle: "gold", Name: "Gold"}}, l.Plans)
}

func TestSaveDraftPlans(t *testing.T) {
	plans := []ListingPlan{
		{Handle: "gold", Name: "Gold", Usable: true},
		{Handle: "silver", Name: "Silver", Usable: true},
		{Handle: "old", Name: "Old", Usable: false},
		{Handle: "elsewhere", Name: "Elsewhere", Usable: true},
	}
	cases := []struct {
		name      string
		current   []string
		requested *[]string
		want      []string
		wantErr   string
	}{
		{name: "nil keeps the draft's", current: []string{"old"}, want: []string{"old"}},
		{
			name: "a list replaces it, trimmed and without repeats", current: []string{"gold"},
			requested: &[]string{" silver ", "gold", "silver"}, want: []string{"silver", "gold"},
		},
		{name: "empty offers none", current: []string{"gold"}, requested: &[]string{}, want: []string{}},
		{
			name: "a plan already on the draft may stay unusable", current: []string{"old"},
			requested: &[]string{"old", "gold"}, want: []string{"old", "gold"},
		},
		{name: "a plan the proxy doesn't offer", requested: &[]string{"elsewhere"}, wantErr: "doesn't offer"},
		{name: "an unusable plan", requested: &[]string{"old"}, wantErr: "not active"},
		{name: "an unknown plan", requested: &[]string{"nope"}, wantErr: "doesn't offer"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			s := f.withPlans([]string{"gold", "silver", "old"}, plans...)
			d := f.draft(twoTools)
			d.SubscriptionPlans = tc.current
			f.onlyDraft(d)
			var saved *Publication
			f.pubs.UpdateDraftFunc = func(_ context.Context, p *Publication, _ time.Time) error { saved = p; return nil }
			_, err := s.SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki",
				DraftInput{DisplayName: "D", Version: "v1", SubscriptionPlans: tc.requested})
			if tc.wantErr != "" {
				require.ErrorIs(t, err, httpx.ErrInvalidInput)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, saved.SubscriptionPlans)
		})
	}
}

// publishFixture is a draft offering gold and silver, ready to publish to a portal that has no listing yet.
func publishFixture(t *testing.T) (*fixture, *publishingService, *Publication) {
	t.Helper()
	f := newFixture(t)
	s := f.withPlans([]string{"gold", "silver"},
		ListingPlan{Handle: "gold", Name: "Gold", Usable: true, Limits: perMinute},
		ListingPlan{Handle: "silver", Name: "Silver", Usable: true, Limits: []portalclient.PlanLimit{}})
	d := f.draft(twoTools)
	d.SubscriptionPlans = []string{"gold", "silver"}
	f.onlyDraft(d)
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	f.client.CreatePlansFunc = func(context.Context, portalclient.Target, []portalclient.Plan) error { return nil }
	f.client.UpdatePlansFunc = func(context.Context, portalclient.Target, []portalclient.Plan) error { return nil }
	f.pubs.PromoteFunc = func(_ context.Context, _ string, _ uuid.UUID, _ time.Time, _ string) (*Publication, bool, error) {
		live := *d
		live.IsDraft = false
		return &live, true, nil
	}
	return f, s, d
}

func TestPublishCreatesAndUpdatesThePortalsPlansFirst(t *testing.T) {
	f, s, _ := publishFixture(t)
	var calls []string
	f.client.FindPlansFunc = func(_ context.Context, _ portalclient.Target, handles []string) (map[string]portalclient.Plan, error) {
		calls = append(calls, "find")
		assert.Equal(t, []string{"gold", "silver"}, handles)
		// The portal has silver under another name, and no gold.
		return map[string]portalclient.Plan{"silver": {Handle: "silver", DisplayName: "Silver (old)"}}, nil
	}
	f.client.CreatePlansFunc = func(_ context.Context, _ portalclient.Target, plans []portalclient.Plan) error {
		calls = append(calls, "create plans")
		assert.Equal(t, []portalclient.Plan{{Handle: "gold", DisplayName: "Gold", Limits: perMinute}}, plans)
		return nil
	}
	f.client.UpdatePlansFunc = func(_ context.Context, _ portalclient.Target, plans []portalclient.Plan) error {
		calls = append(calls, "update plans")
		assert.Equal(t, []portalclient.Plan{{Handle: "silver", DisplayName: "Silver", Limits: []portalclient.PlanLimit{}}}, plans)
		return nil
	}
	f.client.CreateFunc = func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, l portalclient.Listing) error {
		calls = append(calls, "create listing")
		assert.Equal(t, []string{"gold", "silver"}, l.SubscriptionPlans)
		return nil
	}
	l, _, err := s.Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.Equal(t, []string{"find", "create plans", "update plans", "create listing"}, calls)
	assert.Equal(t, []PlanRef{{Handle: "gold", Name: "Gold"}, {Handle: "silver", Name: "Silver"}}, l.Plans)
}

func TestPublishLeavesThePortalsMatchingPlansAlone(t *testing.T) {
	f, s, _ := publishFixture(t)
	f.client.FindPlansFunc = func(context.Context, portalclient.Target, []string) (map[string]portalclient.Plan, error) {
		// Same plans, limits written another way.
		return map[string]portalclient.Plan{
			"gold":   {Handle: "gold", DisplayName: " Gold ", Limits: []portalclient.PlanLimit{{LimitType: "request_count", LimitCount: 100, TimeUnit: "minute"}}},
			"silver": {Handle: "silver", DisplayName: "Silver"},
		}, nil
	}
	f.client.CreatePlansFunc = func(_ context.Context, _ portalclient.Target, plans []portalclient.Plan) error {
		assert.Empty(t, plans)
		return nil
	}
	f.client.UpdatePlansFunc = func(_ context.Context, _ portalclient.Target, plans []portalclient.Plan) error {
		assert.Empty(t, plans)
		return nil
	}
	f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	_, _, err := s.Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
}

func TestPublishRemovesThePlansItCreatedWhenTheListingFails(t *testing.T) {
	f, s, _ := publishFixture(t)
	f.client.FindPlansFunc = func(context.Context, portalclient.Target, []string) (map[string]portalclient.Plan, error) {
		return map[string]portalclient.Plan{"silver": {Handle: "silver", DisplayName: "Silver"}}, nil
	}
	f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return &portalclient.Error{Failure: portalclient.FailureRejected, StatusCode: 400}
	}
	var deleted []string
	f.client.DeletePlanFunc = func(_ context.Context, _ portalclient.Target, handle string) error {
		deleted = append(deleted, handle)
		return nil
	}
	_, _, err := s.Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.ErrorIs(t, err, ErrPortalRejected)
	assert.Equal(t, []string{"gold"}, deleted, "only the plan this publish created goes; silver was there before")
}

func TestPublishPlanRefusals(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(f *fixture, s *publishingService, d *Publication)
		wantErr error
		message string
	}{
		{
			name: "a paid copy on the portal",
			setup: func(f *fixture, _ *publishingService, _ *Publication) {
				f.client.FindPlansFunc = func(context.Context, portalclient.Target, []string) (map[string]portalclient.Plan, error) {
					return map[string]portalclient.Plan{"gold": {Handle: "gold", DisplayName: "Gold", Paid: true}}, nil
				}
			},
			wantErr: ErrPortalRejected, message: "paid plan",
		},
		{
			name: "a plan the proxy stopped offering",
			setup: func(f *fixture, _ *publishingService, _ *Publication) {
				f.catalog.proxy.SubscriptionPlans = []string{"gold"}
			},
			wantErr: httpx.ErrInvalidInput, message: "doesn't offer (its Plans tab): silver",
		},
		{
			name: "a plan that is gone",
			setup: func(_ *fixture, s *publishingService, _ *Publication) {
				s.SetPlans(func(context.Context, string, []string) (map[string]ListingPlan, error) {
					return map[string]ListingPlan{"gold": {Handle: "gold", Usable: true}}, nil
				})
			},
			wantErr: httpx.ErrInvalidInput, message: "not found, not active, deprecated or expired: silver",
		},
		{
			name: "the portal's plans can't be read",
			setup: func(f *fixture, _ *publishingService, _ *Publication) {
				f.client.FindPlansFunc = func(context.Context, portalclient.Target, []string) (map[string]portalclient.Plan, error) {
					return nil, &portalclient.Error{Failure: portalclient.FailureUnreachable}
				}
			},
			wantErr: ErrPortalUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, s, d := publishFixture(t)
			tc.setup(f, s, d)
			f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
				t.Fatal("the listing must not be pushed")
				return nil
			}
			_, _, err := s.Publish(context.Background(), testPortalOU, "partners", "deepwiki")
			require.ErrorIs(t, err, tc.wantErr)
			assert.Contains(t, err.Error(), tc.message)
		})
	}
}

func TestDeprecateSendsTheListingsPlans(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"gold"}, ListingPlan{Handle: "gold", Name: "Gold", Usable: true})
	live := f.draft(twoTools)
	live.IsDraft, live.Status, live.SubscriptionPlans = false, ptr(StatusPublished), []string{"gold"}
	f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) { return live, nil }
	f.client.UpdateFunc = func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, l portalclient.Listing) error {
		assert.Equal(t, []string{"gold"}, l.SubscriptionPlans, "a deprecated listing keeps offering its plans")
		return nil
	}
	f.pubs.DeprecateFunc = func(context.Context, string, uuid.UUID, string) (*Publication, error) { return live, nil }
	_, err := s.Deprecate(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
}

func TestListingWithoutPlanLookupOffersNone(t *testing.T) {
	f := newFixture(t)
	f.catalog.proxy.SubscriptionPlans = []string{"gold"}
	f.pubs.GetFunc = notFound
	var saved *Publication
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication) error { saved = p; return nil }
	_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
	require.NoError(t, err)
	assert.Empty(t, saved.SubscriptionPlans)
}

func TestRequestLimits(t *testing.T) {
	params, err := json.Marshal(Limits{Limits: []Window{{Count: 100, TimeAmount: 1, TimeUnit: "MINUTE"}, {Count: 5000, TimeAmount: 0, TimeUnit: "DAY"}}})
	require.NoError(t, err)
	tokens, err := json.Marshal(Limits{Limits: []Window{{Count: 9, TimeAmount: 1, TimeUnit: "HOUR"}}})
	require.NoError(t, err)
	got := requestLimits([]Condition{
		{ID: ConditionIDTokens, Type: ConditionTypeTokenCount, Params: tokens},
		{ID: ConditionIDRequests, Type: ConditionTypeRequestCount, Params: params},
	})
	assert.Equal(t, []portalclient.PlanLimit{
		{LimitType: "REQUEST_COUNT", LimitCount: 100, TimeUnit: "MINUTE", TimeAmount: 1},
		{LimitType: "REQUEST_COUNT", LimitCount: 5000, TimeUnit: "DAY", TimeAmount: 1},
	}, got, "only request limits reach the portal")
	assert.Empty(t, requestLimits(nil), "no conditions: unlimited")
}

// saveDraftOnly is a PublishingService that only saves drafts.
type saveDraftOnly struct {
	PublishingService
	got DraftInput
	f   *fixture
}

func (s *saveDraftOnly) SaveDraft(_ context.Context, _, _, _ string, in DraftInput) (*Listing, error) {
	s.got = in
	d := s.f.draft(twoTools)
	return &Listing{Publication: d, Portal: s.f.portal, ProxyHandle: "deepwiki", Plans: []PlanRef{{Handle: "gold", Name: "Gold"}}}, nil
}

func TestSaveDraftRequestPlans(t *testing.T) {
	for _, tc := range []struct {
		body string
		want *[]string
	}{
		{body: `{"displayName":"D","version":"v1"}`, want: nil},
		{body: `{"displayName":"D","version":"v1","subscriptionPlanIds":[]}`, want: &[]string{}},
		{body: `{"displayName":"D","version":"v1","subscriptionPlanIds":["gold"]}`, want: &[]string{"gold"}},
	} {
		svc := &saveDraftOnly{f: newFixture(t)}
		req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		NewMCPController(svc).SaveMCPProxyDraft(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, tc.want, svc.got.SubscriptionPlans, tc.body)
		assert.Contains(t, rec.Body.String(), `"subscriptionPlans":[{"displayName":"Gold","id":"gold"}]`)
	}
}

// A listing can offer any number of plans, filled in or chosen.
func TestListingPlansHaveNoLimit(t *testing.T) {
	f := newFixture(t)
	var offered []string
	var plans []ListingPlan
	for i := range 50 {
		h := fmt.Sprintf("plan-%d", i)
		offered, plans = append(offered, h), append(plans, ListingPlan{Handle: h, Usable: true})
	}
	s := f.withPlans(offered, plans...)
	filledIn, err := s.draftPlans(context.Background(), testPortalOU, offered, nil, nil, true, true)
	require.NoError(t, err)
	assert.Equal(t, offered, filledIn)
	chosen, err := s.draftPlans(context.Background(), testPortalOU, offered, filledIn, offered, false, false)
	require.NoError(t, err)
	assert.Equal(t, offered, chosen)
}

// A failing plan read fails the operation that needs the plans.
func TestPlanLookupFailures(t *testing.T) {
	down := errors.New("db down")
	f := newFixture(t)
	s := f.service()
	s.SetPlans(func(context.Context, string, []string) (map[string]ListingPlan, error) { return nil, down })
	ctx, gold := context.Background(), []string{"gold"}
	_, err := s.draftPlans(ctx, testPortalOU, gold, nil, nil, true, true)
	assert.ErrorIs(t, err, down)
	_, err = s.draftPlans(ctx, testPortalOU, gold, nil, gold, false, true)
	assert.ErrorIs(t, err, down)
	_, err = s.publishPlans(ctx, testPortalOU, gold, gold)
	assert.ErrorIs(t, err, down)
	_, err = s.planRefs(ctx, testPortalOU, gold)
	assert.ErrorIs(t, err, down)
}

// An expired plan can't be added to a listing, as an MCP proxy's plans (it may stay once chosen).
func TestExpiredPlanCantBeAdded(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"gold", "old"}, ListingPlan{Handle: "gold", Usable: true}, ListingPlan{Handle: "old", Usable: true, Expired: true})
	ctx := context.Background()
	filled, err := s.draftPlans(ctx, testPortalOU, []string{"gold", "old"}, nil, nil, true, true)
	require.NoError(t, err)
	assert.Equal(t, []string{"gold"}, filled, "a new draft doesn't start with it")
	_, err = s.draftPlans(ctx, testPortalOU, []string{"gold", "old"}, []string{"gold"}, []string{"gold", "old"}, false, false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), "expired: old")
	kept, err := s.draftPlans(ctx, testPortalOU, []string{"gold", "old"}, []string{"old"}, []string{"old"}, false, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"old"}, kept)
}

// Every plan a listing can't offer is named at once, as on Platform API.
func TestEveryBadPlanIsNamed(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"gold", "off"}, ListingPlan{Handle: "gold", Usable: true}, ListingPlan{Handle: "off"})
	_, err := s.draftPlans(context.Background(), testPortalOU, []string{"gold", "off"}, nil, []string{"off", "gone", "other"}, false, false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), "expired: off")
	assert.Contains(t, err.Error(), "(its Plans tab): gone, other")
}

// An expired plan isn't published either: it may stay on a draft, as on an MCP proxy, but
// the portal would offer a plan that ran out.
func TestExpiredPlanIsNotPublished(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"old"}, ListingPlan{Handle: "old", Usable: true, Expired: true})
	_, err := s.publishPlans(context.Background(), testPortalOU, []string{"old"}, []string{"old"})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), "expired: old")
}

// Plan handles are checked before any read: no plan could have one that is too long or
// holds a NUL, and only plans the proxy offers are read.
func TestPlanHandlesAreCheckedBeforeAnyRead(t *testing.T) {
	f := newFixture(t)
	reads := 0
	s := f.service()
	s.SetPlans(func(_ context.Context, _ string, handles []string) (map[string]ListingPlan, error) {
		reads += len(handles)
		return map[string]ListingPlan{}, nil
	})
	ctx := context.Background()
	for _, bad := range []string{"a\x00", strings.Repeat("x", maxPlanHandle+1), "\xff"} {
		_, err := s.draftPlans(ctx, testPortalOU, []string{"gold"}, nil, []string{bad}, false, false)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, "%q", bad)
	}
	many := make([]string, 0, 1000)
	for i := range 1000 {
		many = append(many, fmt.Sprintf("plan-%d", i))
	}
	_, err := s.draftPlans(ctx, testPortalOU, []string{"gold"}, nil, append(many, "gold"), false, false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Equal(t, 1, reads, "only the offered plan is read")
}
