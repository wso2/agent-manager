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
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// The search matches the name or handle case-insensitively, with the database lowering the stored values and the
// search alike, and takes LIKE wildcards literally.
func TestSearchLowersAndEscapesWildcards(t *testing.T) {
	clause, args := searchClause(" GOLD_1% ")
	assert.Contains(t, clause, "LOWER(display_name) LIKE LOWER(?)")
	assert.Contains(t, clause, "LOWER(handle) LIKE LOWER(?)")
	assert.Equal(t, []any{"%GOLD\\_1\\%%", "%GOLD\\_1\\%%"}, args)
	clause, args = searchClause("  ")
	assert.Empty(t, clause)
	assert.Nil(t, args)
}

// A plan in use keeps its expiry: setting another one or clearing it is a change, sending the same one back is not.
func TestChangesExpiry(t *testing.T) {
	at := time.Date(2027, 1, 31, 23, 59, 59, 0, time.UTC)
	same := at.Add(400 * time.Millisecond)
	later := at.Add(24 * time.Hour)

	assert.False(t, changesExpiry(&at, &models.SubscriptionPlanUpdate{}), "left out")
	assert.False(t, changesExpiry(&at, &models.SubscriptionPlanUpdate{ExpiryTime: &same}), "the same second")
	assert.True(t, changesExpiry(&at, &models.SubscriptionPlanUpdate{ExpiryTime: &later}))
	assert.True(t, changesExpiry(&at, &models.SubscriptionPlanUpdate{ClearExpiryTime: true}))
	assert.True(t, changesExpiry(nil, &models.SubscriptionPlanUpdate{ExpiryTime: &at}), "set where there was none")
	assert.False(t, changesExpiry(nil, &models.SubscriptionPlanUpdate{ClearExpiryTime: true}), "cleared where there was none")
}

// The older "limits" field changes only the request-count condition; an empty one removes it.
func TestUpdatedConditions_FromTheOlderLimitsField(t *testing.T) {
	existing := &models.SubscriptionPlan{Conditions: []subscriptionplan.Condition{
		{ID: subscriptionplan.ConditionIDToolCalls, Type: subscriptionplan.ConditionTypeToolCallCount, Params: []byte(`{"limits":[{"count":3,"timeAmount":1,"timeUnit":"MINUTE"}],"onExceed":"reject"}`)},
	}}
	limit := subscriptionplan.Condition{
		ID: subscriptionplan.ConditionIDRequests, Type: subscriptionplan.ConditionTypeRequestCount,
		Params: []byte(`{"limits":[{"count":10,"timeAmount":1,"timeUnit":"MINUTE"}]}`),
	}
	got, err := updatedConditions(existing, &models.SubscriptionPlanUpdate{RequestLimit: &limit})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, subscriptionplan.ConditionTypeRequestCount, got[0].Type)

	existing.Conditions = got
	got, err = updatedConditions(existing, &models.SubscriptionPlanUpdate{ClearLimit: true})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, subscriptionplan.ConditionTypeToolCallCount, got[0].Type)

	got, err = updatedConditions(existing, &models.SubscriptionPlanUpdate{})
	require.NoError(t, err)
	assert.Equal(t, existing.Conditions, got, "nothing sent keeps them")
}

func TestPlanEditInUseSaysWhy(t *testing.T) {
	err := subscriptionplan.EditInUse("Gold")
	assert.Equal(t, "The plan Gold has subscriptions. To change its name, conditions or expiry, create a new plan.", err.Error())
}

func TestWebhookConditions(t *testing.T) {
	allow := subscriptionplan.Condition{
		ID: subscriptionplan.ConditionIDRequests, Type: subscriptionplan.ConditionTypeRequestCount,
		Params: json.RawMessage(`{"limits":[{"count":5,"timeAmount":1,"timeUnit":"MINUTE"}],"onExceed":"allow"}`),
	}
	custom := subscriptionplan.Condition{ID: "region", Type: subscriptionplan.ConditionTypeCustom, Params: json.RawMessage(`{"a":1}`)}
	current, err := subscriptionplan.NormalizeConditions([]subscriptionplan.Condition{allow, custom})
	require.NoError(t, err)

	t.Run("conditions in the event replace all", func(t *testing.T) {
		got, err := sourceConditions(current, &[]subscriptionplan.Condition{custom}, nil)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "region", got[0].ID)
	})
	t.Run("limits from an older sender replace only the request-count condition, keeping onExceed", func(t *testing.T) {
		got, err := sourceConditions(current, nil, []subscriptionplan.Window{{Count: 50, TimeAmount: 1, TimeUnit: "HOUR"}})
		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.JSONEq(t, `{"limits":[{"count":50,"timeAmount":1,"timeUnit":"HOUR"}],"onExceed":"allow"}`, string(got[0].Params))
		assert.Equal(t, "region", got[1].ID)
	})
	t.Run("no limits remove the request-count condition", func(t *testing.T) {
		got, err := sourceConditions(current, nil, nil)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "region", got[0].ID)
	})
}
