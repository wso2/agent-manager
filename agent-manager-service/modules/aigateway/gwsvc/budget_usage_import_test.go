//go:build integration

//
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
//

package gwsvc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// A flush with valid rows beside ones that do not count writes the valid ones, merges two
// gateways reporting one counter into one row, and raises no duplicate-row error.
func TestUsageFlushMixedEntries(t *testing.T) {
	f := newBudgetImportFixture(t)
	gw2, gw3 := f.otherGateway(t), f.otherGateway(t)
	at := budgetImportTime()
	first, second := budgetImportItem(t, "team-a", at, nil), budgetImportItem(t, "team-a", at, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(first), first))
	requireBudgetImported(t, f.runOn(gw2, second), second)

	gdb := db.GetDB()
	usage := gwrepo.NewBudgetUsageRepository(gdb)
	svc := NewBudgetWarningService(f.budgets, usage, gwrepo.NewGatewayRepo(gdb), f.imports, nil, nil, gwconfig.Settings{})
	svc.started.Store(true)
	period := budgetPeriodStart("month", time.Now()).Format(time.DateOnly)
	shared, own := uuid.NewString(), uuid.NewString()
	entry := func(budget, usageID, source, spent string) GatewayUsageEntry {
		return GatewayUsageEntry{Budget: budget, PeriodStart: period, UsageUUID: usageID, Source: source,
			Usage: map[string]string{}, Spent: spent, UnpricedRequests: 1}
	}
	ctx := context.Background()
	svc.HandleUsage(ctx, f.gateway.UUID.String(), usagePayload(t,
		entry("team-a", shared, "redis", "40"), entry("team-a", own, "redis", "5"), entry("gone", shared, "redis", "9")))
	svc.HandleUsage(ctx, gw2.UUID.String(), usagePayload(t, entry("team-a", shared, "redis", "45")))
	svc.HandleUsage(ctx, gw3.UUID.String(), usagePayload(t, entry("team-a", shared, "redis", "900")))
	svc.writePending(ctx)

	rows, err := usage.ForBudget(ctx, f.ouID, id)
	require.NoError(t, err)
	got := map[string]string{}
	for _, r := range rows {
		got[r.BudgetUsageID.String()] = r.Spent
	}
	assert.Equal(t, map[string]string{shared: "45", own: "5"}, got)
	assert.Empty(t, svc.pending, "nothing is held: no write failed")
}
