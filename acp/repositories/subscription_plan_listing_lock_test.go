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

	"github.com/wso2/agent-manager/acp/db"
	"github.com/wso2/agent-manager/acp/models"
	"github.com/wso2/agent-manager/acp/pkg/subscriptionplan"
)

// A plan a developer portal listing offers, as a draft or published, keeps its name, conditions and expiry, as a
// subscribed plan does; its description and status can still change (#3095). An MCP proxy offering it alone
// doesn't lock it.
func TestSubscriptionPlanListedIsLocked(t *testing.T) {
	ctx := context.Background()
	zero, one := 0, 1
	requests := []subscriptionplan.Condition{{
		Type: subscriptionplan.ConditionTypeRequestCount, Params: json.RawMessage(`{"limits":[{"count":5,"timeAmount":1,"timeUnit":"MINUTE"}]}`),
	}}
	withPlan := func(t *testing.T) string {
		t.Helper()
		ou := newOrg(t)
		_, err := NewSubscriptionPlanRepo(db.GetDB()).Create(ctx, ou, "alice",
			&models.SubscriptionPlan{Handle: "test1234", Name: "test1234", Conditions: requests})
		require.NoError(t, err)
		return ou
	}
	str := func(s string) *string { return &s }
	expiry := time.Now().Add(48 * time.Hour).UTC()
	locked := map[string]*models.SubscriptionPlanUpdate{
		"name":       {Name: str("Renamed")},
		"conditions": {Conditions: &[]subscriptionplan.Condition{}},
		"expiry":     {ExpiryTime: &expiry},
	}

	t.Run("listed: name, conditions and expiry are refused", func(t *testing.T) {
		ou := withPlan(t)
		plans := countingPlans(&zero, &one, &zero)
		for name, u := range locked {
			_, err := plans.Update(ctx, ou, "test1234", "admin", u)
			var inUse *subscriptionplan.InUseError
			require.ErrorAs(t, err, &inUse, name)
			assert.Equal(t, "The plan test1234 is offered on a developer portal, in a draft or a published listing. "+
				"To change its name, conditions or expiry, create a new plan.", err.Error(), name)
		}
		p, err := plans.Get(ctx, ou, "test1234")
		require.NoError(t, err)
		assert.Equal(t, "test1234", p.Name, "unchanged")
		assert.Len(t, p.Conditions, 1, "unchanged")
		use, err := plans.Usage(ctx, p)
		require.NoError(t, err)
		assert.Equal(t, 1, use.Listings)
		assert.True(t, use.InUse(), "inUse tells the console to lock the form")
	})

	t.Run("listed: description and status still change", func(t *testing.T) {
		ou := withPlan(t)
		plans := countingPlans(&zero, &one, &zero)
		inactive := subscriptionplan.StatusInactive
		p, err := plans.Update(ctx, ou, "test1234", "admin", &models.SubscriptionPlanUpdate{
			Description: str("still editable"), Status: &inactive,
		})
		require.NoError(t, err)
		assert.Equal(t, "still editable", p.Description)
		assert.Equal(t, inactive, p.Status)
		// Sent back as read, with the name and conditions it has: nothing locked changes.
		same := "test1234"
		_, err = plans.Update(ctx, ou, "test1234", "admin", &models.SubscriptionPlanUpdate{Name: &same, Conditions: &requests})
		require.NoError(t, err)
	})

	t.Run("subscriptions still lock it, with their own reason", func(t *testing.T) {
		ou := withPlan(t)
		_, err := countingPlans(&one, &one, &zero).Update(ctx, ou, "test1234", "admin", locked["name"])
		require.EqualError(t, err, subscriptionplan.EditInUse("test1234").Error())
	})

	t.Run("offered only by an MCP proxy, or by nothing, it can change", func(t *testing.T) {
		ou := withPlan(t)
		plans := countingPlans(&zero, &zero, &one)
		for name, u := range locked {
			_, err := plans.Update(ctx, ou, "test1234", "admin", u)
			require.NoError(t, err, name)
		}
		p, err := plans.Get(ctx, ou, "test1234")
		require.NoError(t, err)
		use, err := plans.Usage(ctx, p)
		require.NoError(t, err)
		assert.False(t, use.InUse())
	})

	t.Run("a change from the portal that made the plan isn't refused", func(t *testing.T) {
		ou := withPlan(t)
		_, err := countingPlans(&zero, &one, &zero).Update(ctx, ou, "test1234", "portal",
			&models.SubscriptionPlanUpdate{Name: str("Renamed at source"), FromSource: true})
		require.NoError(t, err)
	})
}
