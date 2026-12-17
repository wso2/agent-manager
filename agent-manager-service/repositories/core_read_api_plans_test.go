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
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// A module copies a developer portal's plans into the core and reads them back through the core read API, with
// the plan rules of the core's own plans API, and only in its own organization.
func TestCoreReadAPISubscriptionPlans(t *testing.T) {
	ctx := context.Background()
	api := NewCoreReadAPI(db.GetDB(), nil, nil)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	requests := []modkit.SubscriptionPlanCondition{{
		Type: subscriptionplan.ConditionTypeRequestCount, Params: json.RawMessage(`{"limits":[{"count":10,"timeUnit":"MINUTE"}]}`),
	}}
	change := func(ou, handle, name string, created bool, when time.Time) modkit.SubscriptionPlanSourceChange {
		return modkit.SubscriptionPlanSourceChange{
			OrgID: ou, Origin: "developer-portal", Handle: handle, DisplayName: name, Created: created,
			Conditions: &requests, OccurredAt: when,
		}
	}
	// Each subtest has its own organization, and one with a plan copied in starts by copying it, so a subtest
	// run on its own (-run) passes as it does with the others.
	withGold := func(t *testing.T) (string, context.Context) {
		ou := newOrg(t)
		own := modkit.WithOrgID(ctx, ou)
		require.NoError(t, api.ApplySubscriptionPlanSourceChange(own, change(ou, "portal-gold", "Gold", true, at)))
		return ou, own
	}

	t.Run("a plan copied in is read back, dated at its source", func(t *testing.T) {
		ou, own := withGold(t)
		p, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err)
		assert.Equal(t, "Gold", p.DisplayName)
		assert.Equal(t, "developer-portal", p.Origin)
		assert.Equal(t, subscriptionplan.StatusActive, p.Status)
		assert.True(t, p.CreatedAt.Equal(at), "dated when it was made at its source")
		require.Len(t, p.Conditions, 1)
		assert.Equal(t, subscriptionplan.ConditionIDRequests, p.Conditions[0].ID, "conditions are normalized")
		byID, err := api.GetSubscriptionPlanByID(own, ou, p.ID)
		require.NoError(t, err)
		assert.Equal(t, p.Handle, byID.Handle)
		all, err := api.ListSubscriptionPlans(own, ou)
		require.NoError(t, err)
		require.Len(t, all, 1)
	})

	t.Run("an older change changes nothing; a newer one does", func(t *testing.T) {
		ou, own := withGold(t)
		require.NoError(t, api.ApplySubscriptionPlanSourceChange(own, change(ou, "portal-gold", "Old", false, at.Add(-time.Hour))))
		p, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err)
		assert.Equal(t, "Gold", p.DisplayName)
		require.NoError(t, api.ApplySubscriptionPlanSourceChange(own, change(ou, "portal-gold", "Gold 2", false, at.Add(time.Hour))))
		p, err = api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err)
		assert.Equal(t, "Gold 2", p.DisplayName)
	})

	t.Run("invalid conditions are refused with a validation error", func(t *testing.T) {
		ou := newOrg(t)
		bad := []modkit.SubscriptionPlanCondition{{Type: "unknown", Params: json.RawMessage(`{}`)}}
		c := change(ou, "portal-bad", "Bad", true, at)
		c.Conditions = &bad
		var v *subscriptionplan.ValidationError
		require.ErrorAs(t, api.ApplySubscriptionPlanSourceChange(modkit.WithOrgID(ctx, ou), c), &v)
	})

	t.Run("a plan made here can't be created at the source", func(t *testing.T) {
		ou := newOrg(t)
		_, err := NewSubscriptionPlanRepo(db.GetDB()).Create(ctx, ou, "alice", &models.SubscriptionPlan{
			Handle: "made-here", Name: "Made here",
		})
		require.NoError(t, err)
		err = api.ApplySubscriptionPlanSourceChange(modkit.WithOrgID(ctx, ou), change(ou, "made-here", "From portal", true, at))
		require.ErrorIs(t, err, modkit.ErrSubscriptionPlanOriginConflict)
	})

	t.Run("a deletion at the source deprecates; a later creation with its handle is refused", func(t *testing.T) {
		ou, own := withGold(t)
		require.NoError(t, api.DeprecateSubscriptionPlanFromSource(own, ou, "developer-portal", "portal-gold", at.Add(2*time.Hour)))
		p, err := api.GetSubscriptionPlan(own, ou, "portal-gold")
		require.NoError(t, err)
		require.NotNil(t, p.DeprecatedAt)
		require.NoError(t, api.DeprecateSubscriptionPlanFromSource(own, ou, "developer-portal", "portal-gold", at.Add(3*time.Hour)), "a repeat succeeds")
		require.NoError(t, api.DeprecateSubscriptionPlanFromSource(own, ou, "developer-portal", "missing", at), "a plan that is gone stays gone")
		err = api.ApplySubscriptionPlanSourceChange(own, change(ou, "portal-gold", "Gold again", true, at.Add(4*time.Hour)))
		require.ErrorIs(t, err, modkit.ErrSubscriptionPlanDeprecated)
	})

	t.Run("only the context's organization", func(t *testing.T) {
		ou, own := withGold(t)
		other := newOrg(t)
		foreign := modkit.WithOrgID(ctx, other)
		_, err := api.GetSubscriptionPlan(foreign, ou, "portal-gold")
		require.ErrorIs(t, err, modkit.ErrNotFound)
		_, err = api.ListSubscriptionPlans(foreign, ou)
		require.ErrorIs(t, err, modkit.ErrNotFound)
		require.ErrorIs(t, api.ApplySubscriptionPlanSourceChange(foreign, change(ou, "x", "X", true, at)), modkit.ErrNotFound)
		require.ErrorIs(t, api.DeprecateSubscriptionPlanFromSource(foreign, ou, "developer-portal", "portal-gold", at), modkit.ErrNotFound)
		_, err = api.GetSubscriptionPlan(own, other, "portal-gold")
		require.ErrorIs(t, err, modkit.ErrNotFound, "another org's plans are not found")
		_, err = api.GetSubscriptionPlanByID(own, ou, "not-a-uuid")
		require.ErrorIs(t, err, modkit.ErrNotFound)
	})
}
