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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// A plan nothing uses is deleted, here or from its source; a deletion from the source that is out of date, or of
// an older plan with the same handle, leaves the plan; a plan that is gone counts as deleted.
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

	t.Run("an unused plan is deleted through the plan API", func(t *testing.T) {
		ou, own := withGold(t)
		plans := api.(*coreReadAPI).plans()
		deleted, err := plans.Delete(own, ou, "portal-gold", "admin")
		require.NoError(t, err)
		assert.Equal(t, "portal-gold", deleted.Handle, "the deleted plan is returned")
		_, err = api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.ErrorIs(t, err, modkit.ErrNotFound)
		_, err = plans.Delete(own, ou, "portal-gold", "admin")
		require.ErrorIs(t, err, subscriptionplan.ErrNotFound)
	})

	t.Run("a deletion at the source deletes the plan; a repeat succeeds", func(t *testing.T) {
		ou, own := withGold(t)
		require.NoError(t, api.DeleteSubscriptionPlanFromSource(own, ou, "portal-gold", at.Add(time.Hour)))
		_, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.ErrorIs(t, err, modkit.ErrNotFound)
		require.NoError(t, api.DeleteSubscriptionPlanFromSource(own, ou, "portal-gold", at.Add(time.Hour)), "a plan that is gone stays gone")
	})

	t.Run("a deletion older than the plan, or than its last change at the source, leaves it", func(t *testing.T) {
		ou, own := withGold(t)
		require.NoError(t, api.DeleteSubscriptionPlanFromSource(own, ou, "portal-gold", at.Add(-time.Hour)))
		_, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err, "a deletion of an older plan with the same handle leaves this one")
		require.NoError(t, api.ApplySubscriptionPlanSourceChange(own, modkit.SubscriptionPlanSourceChange{
			OrgID: ou, Origin: "developer-portal", Handle: "portal-gold", DisplayName: "Gold 2",
			Conditions: &requests, OccurredAt: at.Add(2 * time.Hour),
		}))
		require.NoError(t, api.DeleteSubscriptionPlanFromSource(own, ou, "portal-gold", at.Add(time.Hour)))
		p, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err, "an out-of-date deletion leaves the plan")
		assert.Equal(t, "Gold 2", p.DisplayName)
	})

	t.Run("a deprecation at the source deprecates; the plan can then be deleted", func(t *testing.T) {
		ou, own := withGold(t)
		require.NoError(t, api.DeprecateSubscriptionPlanFromSource(own, ou, "portal-gold", at.Add(time.Hour)))
		p, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err)
		require.NotNil(t, p.DeprecatedAt)
		require.NoError(t, api.DeleteSubscriptionPlanFromSource(own, ou, "portal-gold", at.Add(2*time.Hour)))
		_, err = api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.ErrorIs(t, err, modkit.ErrNotFound)
	})

	t.Run("another organization can't delete it", func(t *testing.T) {
		ou, _ := withGold(t)
		require.ErrorIs(t, api.DeleteSubscriptionPlanFromSource(modkit.WithOrgID(ctx, newOrg(t)), ou, "portal-gold", at.Add(time.Hour)),
			modkit.ErrNotFound)
	})
}
