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

// Plans list newest first across pages, and a search takes its text literally, [ included.
func TestSubscriptionPlanListPagesAndSearches(t *testing.T) {
	ctx := context.Background()
	ou := newOrg(t)
	own := modkit.WithOrgID(ctx, ou)
	api := NewCoreReadAPI(db.GetDB(), nil, nil)
	requests := []modkit.SubscriptionPlanCondition{{
		Type: subscriptionplan.ConditionTypeRequestCount, Params: json.RawMessage(`{"limits":[{"count":10,"timeUnit":"MINUTE"}]}`),
	}}
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i, p := range []struct{ handle, name string }{{"bronze", "Bronze"}, {"silver", "Silver [beta]"}, {"gold", "Gold"}} {
		require.NoError(t, api.ApplySubscriptionPlanSourceChange(own, modkit.SubscriptionPlanSourceChange{
			OrgID: ou, Origin: "developer-portal", Handle: p.handle, DisplayName: p.name, Created: true,
			Conditions: &requests, OccurredAt: at.Add(time.Duration(i) * time.Hour),
		}))
	}
	repo := NewSubscriptionPlanRepo(db.GetDB())
	handles := func(opts models.SubscriptionPlanListOptions) ([]string, int) {
		plans, total, err := repo.List(own, ou, opts)
		require.NoError(t, err)
		out := []string{}
		for _, p := range plans {
			out = append(out, p.Handle)
		}
		return out, total
	}

	first, total := handles(models.SubscriptionPlanListOptions{Limit: 2})
	assert.Equal(t, 3, total)
	assert.Equal(t, []string{"gold", "silver"}, first)
	rest, _ := handles(models.SubscriptionPlanListOptions{Limit: 2, Offset: 2})
	assert.Equal(t, []string{"bronze"}, rest)

	found, total := handles(models.SubscriptionPlanListOptions{Limit: 10, Search: "[BETA]"})
	assert.Equal(t, 1, total)
	assert.Equal(t, []string{"silver"}, found)
	none, _ := handles(models.SubscriptionPlanListOptions{Limit: 10, Search: "[gs]"})
	assert.Empty(t, none, "[gs] is text, not a character class")
}
