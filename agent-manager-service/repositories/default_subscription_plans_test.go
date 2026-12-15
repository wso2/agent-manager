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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// A new organization starts with the seven default plans; an organization that exists already gets none, and the
// setting turns them off.
func TestDefaultSubscriptionPlans(t *testing.T) {
	ctx := context.Background()
	plans := NewSubscriptionPlanRepo(db.GetDB())
	fresh := func(t *testing.T) string {
		t.Helper()
		ou := uuid.Must(uuid.NewV7()).String()
		t.Cleanup(func() { deleteOrg(t, ou) })
		return ou
	}

	t.Run("a new organization gets them", func(t *testing.T) {
		ou := fresh(t)
		_, err := EnsureOrg(ctx, db.GetDB(), ou)
		require.NoError(t, err)
		all, err := plans.ListAll(ctx, ou)
		require.NoError(t, err)
		handles := map[string]*models.SubscriptionPlan{}
		for _, p := range all {
			handles[p.Handle] = p
		}
		require.Len(t, handles, 7)
		gold := handles["tool-calls-gold"]
		require.NotNil(t, gold)
		assert.Equal(t, subscriptionplan.StatusActive, gold.Status)
		assert.Equal(t, subscriptionplan.OriginControlPlane, gold.Origin)
		require.Len(t, gold.Conditions, 1)
		assert.Equal(t, subscriptionplan.ConditionTypeToolCallCount, gold.Conditions[0].Type)
		assert.JSONEq(t, `{"limits":[{"count":500,"timeAmount":1,"timeUnit":"MINUTE"}],"onExceed":"reject"}`,
			string(gold.Conditions[0].Params))
		tokens := handles["tokens-bronze"]
		require.NotNil(t, tokens)
		assert.JSONEq(t, `{"limits":[{"count":10000,"timeAmount":1,"timeUnit":"MINUTE"}],"onExceed":"reject","tokenType":"total"}`,
			string(tokens.Conditions[0].Params))
		require.NotNil(t, handles["tool-calls-and-tokens-unlimited"])
		assert.Empty(t, handles["tool-calls-and-tokens-unlimited"].Conditions)

		_, err = EnsureOrg(ctx, db.GetDB(), ou)
		require.NoError(t, err)
		again, err := plans.ListAll(ctx, ou)
		require.NoError(t, err)
		assert.Len(t, again, 7, "an organization that exists gets none again")
	})

	t.Run("not with the setting off", func(t *testing.T) {
		cfg := config.GetConfig()
		cfg.DefaultSubscriptionPlansEnabled = false
		t.Cleanup(func() { cfg.DefaultSubscriptionPlansEnabled = true })
		ou := fresh(t)
		_, err := EnsureOrg(ctx, db.GetDB(), ou)
		require.NoError(t, err)
		all, err := plans.ListAll(ctx, ou)
		require.NoError(t, err)
		assert.Empty(t, all)
	})
}
