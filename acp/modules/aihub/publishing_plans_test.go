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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
	"github.com/wso2/agent-manager/acp/pkg/subscriptionplan"
)

var perMinute = []portalclient.PlanLimit{{LimitType: "REQUEST_COUNT", LimitCount: 100, TimeUnit: "MINUTE", TimeAmount: 1}}

// plansOf are the plans a listing holds, by handle.
func plansOf(handles ...string) []PublicationPlan {
	out := make([]PublicationPlan, 0, len(handles))
	for _, h := range handles {
		out = append(out, PublicationPlan{SubscriptionPlanID: "id-" + h, PlanHandle: h, DisplayName: h})
	}
	return out
}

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

func TestNewDraftOffersNoPlansUnlessSent(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"gold", "old"},
		ListingPlan{Handle: "gold", Name: "Gold", Usable: true},
		ListingPlan{Handle: "old", Name: "Old", Usable: false})
	f.pubs.GetFunc = notFound
	var saved *Publication
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication, _ ListingMatch) error { saved = p; return nil }
	l, err := s.SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
	require.NoError(t, err)
	assert.Empty(t, saved.PlanHandles())
	assert.Empty(t, l.Plans)
}

// Publishing removes the draft: one made again may keep a plan the live listing offers, since deactivated,
// as on Platform API; it may not add another such plan, and a first draft keeps none.
func TestNewDraftKeepsTheLiveListingsPlans(t *testing.T) {
	cases := []struct {
		name      string
		live      []string
		requested []string
		wantErr   bool
	}{
		{name: "kept from the live listing", live: []string{"gold", "old"}, requested: []string{"old", "gold"}},
		{name: "not one the live listing doesn't offer", live: []string{"gold"}, requested: []string{"old"}, wantErr: true},
		{name: "not on a first draft", requested: []string{"old"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			s := f.withPlans([]string{"gold", "old"},
				ListingPlan{Handle: "gold", Name: "Gold", Usable: true},
				ListingPlan{Handle: "old", Name: "Old", Usable: false})
			f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
				if isDraft || tc.live == nil {
					return nil, gorm.ErrRecordNotFound
				}
				live := f.draft(twoTools)
				live.IsDraft, live.Plans = false, plansOf(tc.live...)
				return live, nil
			}
			var saved *Publication
			f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication, _ ListingMatch) error { saved = p; return nil }
			_, err := s.SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki",
				DraftInput{DisplayName: "D", Version: "v1", SubscriptionPlans: &tc.requested})
			if tc.wantErr {
				require.ErrorIs(t, err, httpx.ErrInvalidInput)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.requested, saved.PlanHandles())
		})
	}
}

// Without a list, a new draft offers no plans, even when the live listing offers some.
func TestNewDraftWithoutPlansIgnoresTheLiveListing(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"gold"}, ListingPlan{Handle: "gold", Name: "Gold", Usable: true})
	f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
		if isDraft {
			return nil, gorm.ErrRecordNotFound
		}
		live := f.draft(twoTools)
		live.IsDraft, live.Plans = false, plansOf("gold")
		return live, nil
	}
	var saved *Publication
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication, _ ListingMatch) error { saved = p; return nil }
	_, err := s.SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
	require.NoError(t, err)
	assert.Empty(t, saved.PlanHandles())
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
		live      []string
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
			name: "once published, a plan already on the draft may stay unusable", current: []string{"old"},
			live: []string{"gold"}, requested: &[]string{"old", "gold"}, want: []string{"old", "gold"},
		},
		{
			name: "before the first publish, a plan on the draft can't stay unusable", current: []string{"old"},
			requested: &[]string{"old", "gold"}, wantErr: "not active",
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
			d.Plans = plansOf(tc.current...)
			f.onlyDraft(d)
			if tc.live != nil {
				f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
					if isDraft {
						return d, nil
					}
					live := f.draft(twoTools)
					live.IsDraft, live.Plans = false, plansOf(tc.live...)
					return live, nil
				}
			}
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
			assert.Equal(t, tc.want, saved.PlanHandles())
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
	d.Plans = plansOf("gold", "silver")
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
	l, _, err := s.Publish(context.Background(), testPortalOU, "partners", "deepwiki", ListingMatch{})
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
	_, _, err := s.Publish(context.Background(), testPortalOU, "partners", "deepwiki", ListingMatch{})
	require.NoError(t, err)
}

// allConditions is a plan with every kind of condition, as in #3097.
func allConditions(t *testing.T) []subscriptionplan.Condition {
	t.Helper()
	out, err := subscriptionplan.NormalizeConditions([]subscriptionplan.Condition{
		{Type: "request-count", Params: json.RawMessage(`{"limits":[{"count":23,"timeAmount":1,"timeUnit":"MINUTE"},{"count":324,"timeAmount":1,"timeUnit":"HOUR"}]}`)},
		{Type: "tool-call-count", Params: json.RawMessage(`{"limits":[{"count":34,"timeAmount":1,"timeUnit":"MINUTE"}]}`)},
		{Type: "token-count", Params: json.RawMessage(`{"limits":[{"count":543,"timeAmount":1,"timeUnit":"MINUTE"}],"tokenType":"total"}`)},
		{ID: "region", Type: "custom", Params: json.RawMessage(`{"key":"val"}`)},
	})
	require.NoError(t, err)
	return out
}

// A publish creates the portal's copy with every condition, not only the request limits (#3097), and updates a
// copy that lists fewer.
func TestPublishSendsEveryCondition(t *testing.T) {
	conditions := allConditions(t)
	f := newFixture(t)
	s := f.withPlans([]string{"test", "tools-only"},
		ListingPlan{Handle: "test", Name: "Test", Usable: true, Limits: requestLimits(conditions), Conditions: conditions},
		ListingPlan{Handle: "tools-only", Name: "Tools only", Usable: true, Limits: []portalclient.PlanLimit{}, Conditions: conditions[1:2]})
	d := f.draft(twoTools)
	d.Plans = plansOf("test", "tools-only")
	f.onlyDraft(d)
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	f.pubs.PromoteFunc = func(_ context.Context, _ string, _ uuid.UUID, _ time.Time, _ string) (*Publication, bool, error) {
		live := *d
		live.IsDraft = false
		return &live, true, nil
	}
	f.client.FindPlansFunc = func(context.Context, portalclient.Target, []string) (map[string]portalclient.Plan, error) {
		// The portal has test as an earlier publish left it: the request limits only.
		return map[string]portalclient.Plan{"test": {
			Handle: "test", DisplayName: "Test", Limits: requestLimits(conditions),
			Conditions: conditions[:1], ConditionsListed: true,
		}}, nil
	}
	var created, updated []portalclient.Plan
	f.client.CreatePlansFunc = func(_ context.Context, _ portalclient.Target, plans []portalclient.Plan) error {
		created = plans
		return nil
	}
	f.client.UpdatePlansFunc = func(_ context.Context, _ portalclient.Target, plans []portalclient.Plan) error {
		updated = plans
		return nil
	}
	f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	_, _, err := s.Publish(context.Background(), testPortalOU, "partners", "deepwiki", ListingMatch{})
	require.NoError(t, err)
	require.Len(t, created, 1)
	assert.Equal(t, "tools-only", created[0].Handle)
	assert.Equal(t, conditions[1:2], created[0].Conditions, "a plan with only a tool-call condition isn't sent as unlimited")
	require.Len(t, updated, 1)
	assert.Equal(t, "test", updated[0].Handle)
	assert.Equal(t, conditions, updated[0].Conditions, "all four conditions reach the portal")
}

func TestSameConditionSet(t *testing.T) {
	c := allConditions(t)
	reversed := []subscriptionplan.Condition{c[3], c[2], c[1], c[0]}
	assert.True(t, sameConditionSet(c, reversed), "the portal's order doesn't matter")
	assert.True(t, sameConditionSet(nil, []subscriptionplan.Condition{}))
	assert.False(t, sameConditionSet(c, c[:1]))
	changed := slices.Clone(c)
	changed[1].Params = json.RawMessage(`{"limits":[{"count":35,"timeAmount":1,"timeUnit":"MINUTE"}]}`)
	assert.False(t, sameConditionSet(c, changed), "a changed limit is an update")
	// Written another way (default onExceed left out): the same.
	plain := []subscriptionplan.Condition{{
		ID: "tool-calls", Type: "tool-call-count",
		Params: json.RawMessage(`{"limits":[{"count":34,"timeAmount":1,"timeUnit":"MINUTE"}]}`),
	}}
	assert.True(t, sameConditionSet(c[1:2], plain))
}

// A portal copy with the same conditions, or a portal that doesn't list conditions, is left alone.
func TestPublishLeavesMatchingConditionsAlone(t *testing.T) {
	conditions := allConditions(t)
	for name, portalCopy := range map[string]portalclient.Plan{
		"same, another order": {
			Handle: "test", DisplayName: "Test", Limits: requestLimits(conditions),
			Conditions: []subscriptionplan.Condition{conditions[3], conditions[0], conditions[2], conditions[1]}, ConditionsListed: true,
		},
		"portal without conditions": {Handle: "test", DisplayName: "Test", Limits: requestLimits(conditions)},
	} {
		f := newFixture(t)
		s := f.withPlans([]string{"test"},
			ListingPlan{Handle: "test", Name: "Test", Usable: true, Limits: requestLimits(conditions), Conditions: conditions})
		f.client.FindPlansFunc = func(context.Context, portalclient.Target, []string) (map[string]portalclient.Plan, error) {
			return map[string]portalclient.Plan{"test": portalCopy}, nil
		}
		f.client.CreatePlansFunc = func(_ context.Context, _ portalclient.Target, plans []portalclient.Plan) error {
			assert.Empty(t, plans, name)
			return nil
		}
		f.client.UpdatePlansFunc = func(_ context.Context, _ portalclient.Target, plans []portalclient.Plan) error {
			assert.Empty(t, plans, name)
			return nil
		}
		plans, err := s.lookupPlans(context.Background(), testPortalOU, []string{"test"})
		require.NoError(t, err)
		_, err = s.syncPlans(context.Background(), testPortalOU, f.portal, portalclient.Target{}, []ListingPlan{plans["test"]})
		require.NoError(t, err, name)
	}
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
	_, _, err := s.Publish(context.Background(), testPortalOU, "partners", "deepwiki", ListingMatch{})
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
			wantErr: httpx.ErrInvalidInput, message: "not found, not active or expired: silver",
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
			_, _, err := s.Publish(context.Background(), testPortalOU, "partners", "deepwiki", ListingMatch{})
			require.ErrorIs(t, err, tc.wantErr)
			assert.Contains(t, err.Error(), tc.message)
		})
	}
}

func TestDeprecateSendsTheListingsPlans(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"gold"}, ListingPlan{Handle: "gold", Name: "Gold", Usable: true})
	live := f.draft(twoTools)
	live.IsDraft, live.Status, live.Plans = false, ptr(StatusPublished), plansOf("gold")
	f.pubs.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID, bool) (*Publication, error) { return live, nil }
	f.client.UpdateFunc = func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, l portalclient.Listing) error {
		assert.Equal(t, []string{"gold"}, l.SubscriptionPlans, "a deprecated listing keeps offering its plans")
		return nil
	}
	f.pubs.DeprecateFunc = func(context.Context, string, uuid.UUID, string) (*Publication, error) { return live, nil }
	_, err := s.Deprecate(context.Background(), testPortalOU, "partners", "deepwiki", ListingMatch{})
	require.NoError(t, err)
}

func TestListingWithoutPlanLookupOffersNone(t *testing.T) {
	f := newFixture(t)
	f.catalog.proxy.SubscriptionPlans = []string{"gold"}
	f.pubs.GetFunc = notFound
	var saved *Publication
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication, _ ListingMatch) error { saved = p; return nil }
	_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
	require.NoError(t, err)
	assert.Empty(t, saved.PlanHandles())
}

func TestRequestLimits(t *testing.T) {
	params, err := json.Marshal(subscriptionplan.Limits{Limits: []subscriptionplan.Window{{Count: 100, TimeAmount: 1, TimeUnit: "MINUTE"}, {Count: 5000, TimeAmount: 0, TimeUnit: "DAY"}}})
	require.NoError(t, err)
	tokens, err := json.Marshal(subscriptionplan.Limits{Limits: []subscriptionplan.Window{{Count: 9, TimeAmount: 1, TimeUnit: "HOUR"}}})
	require.NoError(t, err)
	got := requestLimits([]subscriptionplan.Condition{
		{ID: subscriptionplan.ConditionIDTokens, Type: subscriptionplan.ConditionTypeTokenCount, Params: tokens},
		{ID: subscriptionplan.ConditionIDRequests, Type: subscriptionplan.ConditionTypeRequestCount, Params: params},
	})
	assert.Equal(t, []portalclient.PlanLimit{
		{LimitType: "REQUEST_COUNT", LimitCount: 100, TimeUnit: "MINUTE", TimeAmount: 1},
		{LimitType: "REQUEST_COUNT", LimitCount: 5000, TimeUnit: "DAY", TimeAmount: 1},
	}, got, "the legacy limits carry only the request windows; the conditions carry the rest")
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

// A listing can offer any number of plans.
func TestListingPlansHaveNoLimit(t *testing.T) {
	f := newFixture(t)
	var offered []string
	var plans []ListingPlan
	for i := range 50 {
		h := fmt.Sprintf("plan-%d", i)
		offered, plans = append(offered, h), append(plans, ListingPlan{Handle: h, Usable: true})
	}
	s := f.withPlans(offered, plans...)
	chosen, err := s.draftPlans(context.Background(), testPortalOU, offered, nil, nil, offered, false)
	require.NoError(t, err)
	assert.Equal(t, offered, (&Publication{Plans: chosen}).PlanHandles())
}

// A failing plan read fails the operation that needs the plans.
func TestPlanLookupFailures(t *testing.T) {
	down := errors.New("db down")
	f := newFixture(t)
	s := f.service()
	s.SetPlans(func(context.Context, string, []string) (map[string]ListingPlan, error) { return nil, down })
	ctx, gold := context.Background(), []string{"gold"}
	_, err := s.draftPlans(ctx, testPortalOU, gold, nil, nil, gold, false)
	assert.ErrorIs(t, err, down)
	_, err = s.publishPlans(ctx, testPortalOU, gold, nil, gold)
	assert.ErrorIs(t, err, down)
	_, err = s.planRefs(ctx, testPortalOU, gold)
	assert.ErrorIs(t, err, down)
}

// An expired plan can't be added to a listing, as an MCP proxy's plans (it may stay once chosen).
func TestExpiredPlanCantBeAdded(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"gold", "old"}, ListingPlan{Handle: "gold", Usable: true}, ListingPlan{Handle: "old", Usable: true, Expired: true})
	ctx := context.Background()
	_, err := s.draftPlans(ctx, testPortalOU, []string{"gold", "old"}, plansOf("gold"), []string{"gold"}, []string{"gold", "old"}, false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), "expired: old")
	kept, err := s.draftPlans(ctx, testPortalOU, []string{"gold", "old"}, plansOf("old"), []string{"old"}, []string{"old"}, false)
	require.NoError(t, err)
	assert.Equal(t, []PublicationPlan{{PlanHandle: "old"}}, kept)
}

// Every plan a listing can't offer is named at once, as on Platform API.
func TestEveryBadPlanIsNamed(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"gold", "off"}, ListingPlan{Handle: "gold", Usable: true}, ListingPlan{Handle: "off"})
	_, err := s.draftPlans(context.Background(), testPortalOU, []string{"gold", "off"}, nil, nil, []string{"off", "gone", "other"}, false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), "expired: off")
	assert.Contains(t, err.Error(), "(its Plans tab): gone, other")
}

// An expired plan isn't published either: it may stay on a draft, as on an MCP proxy, but
// the portal would offer a plan that ran out.
func TestExpiredPlanIsNotPublished(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"old"}, ListingPlan{Handle: "old", Usable: true, Expired: true})
	_, err := s.publishPlans(context.Background(), testPortalOU, []string{"old"}, nil, []string{"old"})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), "expired: old")
}

// Publish checks the draft's plans against the live listing it reads.
func TestPublishReadsTheLiveListingsPlans(t *testing.T) {
	for _, tc := range []struct {
		name    string
		plan    ListingPlan
		live    []string
		wantErr error
	}{
		{name: "inactive, offered live", plan: ListingPlan{Handle: "gold", Name: "Gold"}, live: []string{"gold"}},
		{name: "inactive, not offered live", plan: ListingPlan{Handle: "gold", Name: "Gold"}, wantErr: httpx.ErrInvalidInput},
		{
			name: "deprecated, offered live", plan: ListingPlan{Handle: "gold", Name: "Gold", Deprecated: true},
			live: []string{"gold"}, wantErr: errPlanDeprecated,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, d := publishFixture(t)
			s := f.withPlans([]string{"gold"}, tc.plan)
			d.Plans = plansOf("gold")
			f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
				if isDraft {
					return d, nil
				}
				live := f.draft(twoTools)
				live.IsDraft, live.Plans = false, plansOf(tc.live...)
				return live, nil
			}
			f.client.FindPlansFunc = func(context.Context, portalclient.Target, []string) (map[string]portalclient.Plan, error) {
				return map[string]portalclient.Plan{}, nil
			}
			f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
				return nil
			}
			_, _, err := s.Publish(context.Background(), testPortalOU, "partners", "deepwiki", ListingMatch{})
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

// A draft can't keep a plan the proxy stopped offering, or one that is gone, even when the live listing has it.
func TestDraftKeepsOnlyPlansTheProxyOffers(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"old", "gone"}, ListingPlan{Handle: "old", Deprecated: true}, ListingPlan{Handle: "gold", Usable: true})
	ctx, kept := context.Background(), []string{"old", "gone", "gold"}
	got, err := s.draftPlans(ctx, testPortalOU, []string{"old"}, nil, kept, []string{"old"}, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"old"}, (&Publication{Plans: got}).PlanHandles())
	_, err = s.draftPlans(ctx, testPortalOU, []string{"old"}, nil, kept, []string{"gold"}, false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	_, err = s.draftPlans(ctx, testPortalOU, []string{"old", "gone"}, nil, kept, []string{"gone"}, false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// A plan the proxy doesn't offer is refused as that, also when it is deprecated.
func TestPublishNamesANotOfferedPlanFirst(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans(nil, ListingPlan{Handle: "old", Deprecated: true})
	_, err := s.publishPlans(context.Background(), testPortalOU, []string{"gold"}, []string{"old"}, []string{"old"})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), "doesn't offer (its Plans tab): old")
}

// Without the live listing's plans it isn't known which a draft may keep or publish: both fail, nothing is sent.
func TestUnreadableLiveListingStopsSaveAndPublish(t *testing.T) {
	down := errors.New("db down")
	f, s, d := publishFixture(t)
	f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
		if isDraft {
			return d, nil
		}
		return nil, down
	}
	ctx := context.Background()
	_, err := s.SaveDraft(ctx, testPortalOU, "partners", "deepwiki",
		DraftInput{DisplayName: "D", Version: "v1", SubscriptionPlans: &[]string{"gold"}})
	require.ErrorIs(t, err, down)
	_, _, err = s.Publish(ctx, testPortalOU, "partners", "deepwiki", ListingMatch{})
	require.ErrorIs(t, err, down)
	assert.Empty(t, f.client.ExistsCalls())
}

// A deprecated plan can't be added to a draft; beside another problem, both are named.
func TestDeprecatedPlanCantBeAddedToADraft(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"old"}, ListingPlan{Handle: "old", Deprecated: true})
	ctx, offered := context.Background(), []string{"old"}
	_, err := s.draftPlans(ctx, testPortalOU, offered, nil, nil, []string{"old"}, false)
	require.ErrorIs(t, err, errPlanDeprecated)
	assert.Contains(t, err.Error(), "old")
	_, err = s.draftPlans(ctx, testPortalOU, offered, nil, nil, []string{"old", "other"}, false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), "doesn't offer (its Plans tab): other")
	assert.Contains(t, err.Error(), "that are deprecated: old")
}

// Platform API's answer for a deprecated plan: a conflict with its own code.
func TestDeprecatedPlanIsAConflict(t *testing.T) {
	rec := httptest.NewRecorder()
	writeAPIPortalError(rec, httptest.NewRequest(http.MethodPost, "/", nil), planProblems(nil, nil, []string{"old"}), "failed")
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), codePlanDeprecated)
}

// As Platform API: a plan the live listing offers may be published again once inactive or expired, never
// once deprecated; one it doesn't offer may not.
func TestRepublishKeepsTheLiveListingsInactivePlans(t *testing.T) {
	f := newFixture(t)
	s := f.withPlans([]string{"off", "old", "gone"},
		ListingPlan{Handle: "off", Name: "Off"},
		ListingPlan{Handle: "old", Name: "Old", Usable: true, Expired: true},
		ListingPlan{Handle: "gone", Name: "Gone", Deprecated: true})
	ctx := context.Background()
	got, err := s.publishPlans(ctx, testPortalOU, []string{"off", "old", "gone"}, []string{"off", "old"}, []string{"off", "old"})
	require.NoError(t, err)
	assert.Len(t, got, 2)
	_, err = s.publishPlans(ctx, testPortalOU, []string{"off", "old", "gone"}, []string{"gone"}, []string{"gone"})
	require.ErrorIs(t, err, errPlanDeprecated)
	_, err = s.publishPlans(ctx, testPortalOU, []string{"off", "old", "gone"}, nil, []string{"off"})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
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
		_, err := s.draftPlans(ctx, testPortalOU, []string{"gold"}, nil, nil, []string{bad}, false)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, "%q", bad)
	}
	many := make([]string, 0, 1000)
	for i := range 1000 {
		many = append(many, fmt.Sprintf("plan-%d", i))
	}
	_, err := s.draftPlans(ctx, testPortalOU, []string{"gold"}, nil, nil, append(many, "gold"), false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Equal(t, 1, reads, "only the offered plan is read")
}
