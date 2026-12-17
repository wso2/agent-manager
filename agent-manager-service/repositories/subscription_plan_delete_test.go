//go:build integration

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

package repositories

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/subplanv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// countingPlans is the plan service with stand-in counts of the subscriptions on a plan and the MCP proxies that
// offer it; a nil count is a module that is off.
func countingPlans(subs, offers *int) *planService {
	s := &planService{db: db.GetDB(), log: slog.Default(), now: time.Now}
	s.subscriptions = func() (subplanv1.SubscriptionCounter, bool) {
		if subs == nil {
			return nil, false
		}
		return func(context.Context, *gorm.DB, string, string) (int, error) { return *subs, nil }, true
	}
	s.offersInTx = func() (subplanv1.OfferCounterInTx, bool) {
		if offers == nil {
			return nil, false
		}
		return func(context.Context, *gorm.DB, string, string) (int, error) { return *offers, nil }, true
	}
	return s
}

// A plan is deleted only when it is known that nothing uses it; a deletion from the source of a plan in use, or one
// that can't be checked, deprecates it instead; out-of-date and older-plan deletions leave it.
func TestSubscriptionPlanDelete(t *testing.T) {
	ctx := context.Background()
	api := NewCoreReadAPI(db.GetDB(), nil, nil)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	requests := []modkit.SubscriptionPlanCondition{{
		Type: subscriptionplan.ConditionTypeRequestCount, Params: json.RawMessage(`{"limits":[{"count":10,"timeUnit":"MINUTE"}]}`),
	}}
	withGold := func(t *testing.T) (string, context.Context) {
		ou := newOrg(t)
		own := modkit.WithOrgID(ctx, ou)
		require.NoError(t, api.ApplySubscriptionPlanSourceChange(own, modkit.SubscriptionPlanSourceChange{
			OrgID: ou, Origin: "developer-portal", Handle: "portal-gold", DisplayName: "Gold", Created: true,
			Conditions: &requests, OccurredAt: at,
		}))
		return ou, own
	}
	zero, one := 0, 1
	gone := func(t *testing.T, own context.Context, ou string) {
		t.Helper()
		_, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.ErrorIs(t, err, modkit.ErrNotFound)
	}
	deprecated := func(t *testing.T, own context.Context, ou string) {
		t.Helper()
		p, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err)
		assert.NotNil(t, p.DeprecatedAt)
	}

	t.Run("an unused plan is deleted, and the deleted plan is returned", func(t *testing.T) {
		ou, own := withGold(t)
		plans := countingPlans(&zero, &zero)
		deleted, err := plans.Delete(own, ou, "portal-gold", "admin")
		require.NoError(t, err)
		assert.Equal(t, "portal-gold", deleted.Handle)
		gone(t, own, ou)
		_, err = plans.Delete(own, ou, "portal-gold", "admin")
		require.ErrorIs(t, err, subscriptionplan.ErrNotFound)
	})

	t.Run("a plan with subscriptions, or offered by an MCP proxy, is refused", func(t *testing.T) {
		ou, own := withGold(t)
		var inUse *subscriptionplan.InUseError
		_, err := countingPlans(&one, &zero).Delete(own, ou, "portal-gold", "admin")
		require.ErrorAs(t, err, &inUse)
		_, err = countingPlans(&zero, &one).Delete(own, ou, "portal-gold", "admin")
		require.ErrorAs(t, err, &inUse)
		_, err = api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err, "the plan is kept")
	})

	t.Run("a plan can't be deleted while a count is unavailable (its module off)", func(t *testing.T) {
		ou, own := withGold(t)
		var inUse *subscriptionplan.InUseError
		_, err := countingPlans(nil, &zero).Delete(own, ou, "portal-gold", "admin")
		require.ErrorAs(t, err, &inUse)
		_, err = countingPlans(&zero, nil).Delete(own, ou, "portal-gold", "admin")
		require.ErrorAs(t, err, &inUse)
	})

	t.Run("a deletion at the source deletes an unused plan; a repeat succeeds", func(t *testing.T) {
		ou, own := withGold(t)
		plans := countingPlans(&zero, &zero)
		require.NoError(t, plans.DeleteFromSource(own, ou, "portal-gold", at.Add(time.Hour)))
		gone(t, own, ou)
		require.NoError(t, plans.DeleteFromSource(own, ou, "portal-gold", at.Add(time.Hour)), "a plan that is gone stays gone")
	})

	t.Run("a late delivery doesn't make a plan the source deleted again; a newer plan with the handle does", func(t *testing.T) {
		ou, own := withGold(t)
		plans := countingPlans(&zero, &zero)
		require.NoError(t, plans.DeleteFromSource(own, ou, "portal-gold", at.Add(time.Hour)))
		for _, late := range []modkit.SubscriptionPlanSourceChange{
			{Created: true, OccurredAt: at},                // the creation, delivered again
			{OccurredAt: at.Add(30 * time.Minute)},         // an update made before the deletion
			{Created: true, OccurredAt: at.Add(time.Hour)}, // as old as the deletion
		} {
			late.OrgID, late.Origin, late.Handle, late.DisplayName, late.Conditions = ou, "developer-portal", "portal-gold", "Gold", &requests
			require.NoError(t, api.ApplySubscriptionPlanSourceChange(own, late))
			gone(t, own, ou)
		}
		require.NoError(t, api.ApplySubscriptionPlanSourceChange(own, modkit.SubscriptionPlanSourceChange{
			OrgID: ou, Origin: "developer-portal", Handle: "portal-gold", DisplayName: "Gold Again", Created: true,
			Conditions: &requests, OccurredAt: at.Add(2 * time.Hour),
		}))
		p, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err, "a plan made at the source after the deletion is copied in")
		assert.Equal(t, "Gold Again", p.DisplayName)
		assert.Nil(t, p.DeprecatedAt)

		// A plan deleted through the API leaves no such record: the portal still has it.
		ou, own = withGold(t)
		_, err = plans.Delete(own, ou, "portal-gold", "admin")
		require.NoError(t, err)
		require.NoError(t, api.ApplySubscriptionPlanSourceChange(own, modkit.SubscriptionPlanSourceChange{
			OrgID: ou, Origin: "developer-portal", Handle: "portal-gold", DisplayName: "Gold", Conditions: &requests,
			OccurredAt: at.Add(time.Minute),
		}))
		_, err = api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err)
	})

	t.Run("a deletion at the source of a plan in use, or that can't be checked, deprecates it", func(t *testing.T) {
		ou, own := withGold(t)
		require.NoError(t, countingPlans(&zero, &one).DeleteFromSource(own, ou, "portal-gold", at.Add(time.Hour)))
		deprecated(t, own, ou)
		ou, own = withGold(t)
		require.NoError(t, countingPlans(nil, &zero).DeleteFromSource(own, ou, "portal-gold", at.Add(time.Hour)))
		deprecated(t, own, ou)
	})

	t.Run("the deprecation for a deletion leaves a plan made again with the handle", func(t *testing.T) {
		ou, own := withGold(t)
		plans := countingPlans(&zero, &zero)
		_, err := plans.deprecatePlan(own, ou, "portal-gold", uuid.NewString(), "", nil)
		require.ErrorIs(t, err, subscriptionplan.ErrNotFound)
		p, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err)
		assert.Nil(t, p.DeprecatedAt)
	})

	t.Run("a deletion older than the plan, or than its last change at the source, leaves it", func(t *testing.T) {
		ou, own := withGold(t)
		plans := countingPlans(&zero, &zero)
		require.NoError(t, plans.DeleteFromSource(own, ou, "portal-gold", at.Add(-time.Hour)))
		_, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err, "a deletion of an older plan with the same handle leaves this one")
		require.NoError(t, api.ApplySubscriptionPlanSourceChange(own, modkit.SubscriptionPlanSourceChange{
			OrgID: ou, Origin: "developer-portal", Handle: "portal-gold", DisplayName: "Gold 2",
			Conditions: &requests, OccurredAt: at.Add(2 * time.Hour),
		}))
		require.NoError(t, plans.DeleteFromSource(own, ou, "portal-gold", at.Add(time.Hour)))
		p, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err, "an out-of-date deletion leaves the plan")
		assert.Equal(t, "Gold 2", p.DisplayName)
		assert.Nil(t, p.DeprecatedAt)
	})

	t.Run("a locked plan is read by id or handle; another organization can't lock it", func(t *testing.T) {
		ou, own := withGold(t)
		p, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err)
		elsewhere := modkit.WithOrgID(ctx, newOrg(t))
		require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
			byID, err := api.LockSubscriptionPlanByID(own, tx, ou, p.ID)
			require.NoError(t, err)
			assert.Equal(t, "portal-gold", byID.Handle)
			byHandle, err := api.LockSubscriptionPlan(own, tx, ou, "portal-gold")
			require.NoError(t, err)
			assert.Equal(t, p.ID, byHandle.ID)
			_, err = api.LockSubscriptionPlan(own, tx, ou, "missing")
			assert.ErrorIs(t, err, modkit.ErrNotFound)
			_, err = api.LockSubscriptionPlan(own, tx, ou, p.ID)
			assert.ErrorIs(t, err, modkit.ErrNotFound, "by handle, an id is not a handle")
			_, err = api.LockSubscriptionPlanByID(own, tx, ou, uuid.NewString())
			assert.ErrorIs(t, err, modkit.ErrNotFound, "by id, only the plan with that id")
			_, err = api.LockSubscriptionPlan(elsewhere, tx, ou, "portal-gold")
			assert.ErrorIs(t, err, modkit.ErrNotFound)
			return nil
		}))
	})
}
