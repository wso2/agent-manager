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

	"github.com/wso2/agent-manager/acp/db"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
)

// One flush holds every kind of entry: those that count, and those dropped (a removed copy, a
// non-holder, a refused gateway, an unknown budget). Only the counted ones are written.
func TestUsageFlushMixedEntries(t *testing.T) {
	ctx := context.Background()
	f := newBudgetImportFixture(t)
	gw2, removed, outsider := f.otherGateway(t), f.otherGateway(t), f.otherGateway(t)
	refused, clear := f.otherGateway(t), f.otherGateway(t)
	at := budgetImportTime()
	var id uuid.UUID
	for i, gw := range []*gwmodels.Gateway{f.gateway, gw2, removed} {
		it := budgetImportItem(t, "team-a", at, nil)
		got := uuid.MustParse(requireBudgetImported(t, f.runOn(gw, it), it))
		if i == 0 {
			id = got
		}
	}
	ok, err := f.imports.RemoveBudgetCopy(ctx, nil, f.ouID, id, removed.UUID, at.UnixMicro(), time.Now().UTC())
	require.NoError(t, err)
	require.True(t, ok)
	console := &gwmodels.Budget{OrgID: f.ouID, Configuration: gwmodels.BudgetConfig{
		DisplayName: "Console B", Status: budgetStatusActive,
		Limit:   gwmodels.BudgetLimit{Amount: "1000", Period: "month", Action: budgetActionAllow},
		Filters: []gwmodels.BudgetFilter{}, Exemptions: []gwmodels.BudgetExemption{},
	}}
	require.NoError(t, f.budgets.CreateForControlPlane(ctx, console, "console-b"))
	require.NoError(t, f.imports.RefuseBudget(ctx, nil, f.ouID, refused.UUID, "console-b"))

	gdb := db.GetDB()
	usage := gwrepo.NewBudgetUsageRepository(gdb)
	svc := NewBudgetWarningService(f.budgets, usage, gwrepo.NewGatewayRepo(gdb), f.imports, nil, nil, gwconfig.Settings{})
	svc.started.Store(true)
	period := budgetPeriodStart("month", time.Now()).Format(time.DateOnly)
	shared, own, consoleUsage := uuid.NewString(), uuid.NewString(), uuid.NewString()
	entry := func(budget, usageID, spent string) GatewayUsageEntry {
		return GatewayUsageEntry{
			Budget: budget, PeriodStart: period, UsageUUID: usageID, Source: "redis",
			Usage: map[string]string{}, Spent: spent, UnpricedRequests: 1,
		}
	}
	report := func(gw *gwmodels.Gateway, entries ...GatewayUsageEntry) {
		svc.HandleUsage(ctx, gw.UUID.String(), usagePayload(t, entries...))
	}
	report(f.gateway, entry("team-a", shared, "40"), entry("team-a", own, "5"), entry("gone", shared, "9"))
	report(gw2, entry("team-a", shared, "45"))
	report(removed, entry("team-a", shared, "700"))
	report(outsider, entry("team-a", shared, "800"))
	report(refused, entry("console-b", consoleUsage, "900"))
	report(clear, entry("console-b", consoleUsage, "11"))
	svc.writePending(ctx)

	got := map[string]string{}
	for _, b := range []uuid.UUID{id, console.ID} {
		rows, err := usage.ForBudget(ctx, f.ouID, b)
		require.NoError(t, err)
		for _, r := range rows {
			got[r.BudgetUsageID.String()] = r.Spent
		}
	}
	assert.Equal(t, map[string]string{shared: "45", own: "5", consoleUsage: "11"}, got)
	assert.Empty(t, svc.pending, "nothing is held: no lookup or write failed")
}

// Reports a gateway sent before deleting its refused budget may still wait in a replica's buffer: they stay dropped,
// and its reports count once the grace is over.
func TestUsageOfDeletedRefusedBudgetStaysDropped(t *testing.T) {
	ctx := context.Background()
	f := newBudgetImportFixture(t)
	console := &gwmodels.Budget{OrgID: f.ouID, Configuration: gwmodels.BudgetConfig{
		DisplayName: "Team A", Status: budgetStatusActive,
		Limit:   gwmodels.BudgetLimit{Amount: "1000", Period: "month", Action: budgetActionAllow},
		Filters: []gwmodels.BudgetFilter{}, Exemptions: []gwmodels.BudgetExemption{},
	}}
	require.NoError(t, f.budgets.CreateForControlPlane(ctx, console, "team-a"))
	it := budgetImportItem(t, "team-a", budgetImportTime(), nil)
	requireBudgetFailed(t, f.run(it), it)

	gdb := db.GetDB()
	usage := gwrepo.NewBudgetUsageRepository(gdb)
	svc := NewBudgetWarningService(f.budgets, usage, gwrepo.NewGatewayRepo(gdb), f.imports, nil, nil, gwconfig.Settings{})
	svc.started.Store(true)
	period := budgetPeriodStart("month", time.Now()).Format(time.DateOnly)
	usageID := uuid.NewString()
	report := func(spent string) {
		svc.HandleUsage(ctx, f.gateway.UUID.String(), usagePayload(t, GatewayUsageEntry{
			Budget: "team-a", PeriodStart: period, UsageUUID: usageID, Source: "redis",
			Usage: map[string]string{}, Spent: spent,
		}))
	}
	written := func() []gwmodels.BudgetUsage {
		rows, err := usage.ForBudget(ctx, f.ouID, console.ID)
		require.NoError(t, err)
		return rows
	}

	report("900")
	undeploy := it
	undeploy.Status = ImportStatusUndeployed
	assert.Empty(t, requireBudgetImported(t, f.run(undeploy), undeploy))
	svc.writePending(ctx)
	assert.Empty(t, written(), "the report sent before the delete is dropped")

	require.NoError(t, gdb.Model(&gwmodels.RefusedBudget{}).Where("gateway_id = ?", f.gateway.UUID).
		Update("cleared_at", time.Now().UTC().Add(-2*svc.refusalGrace())).Error)
	report("25")
	svc.writePending(ctx)
	rows := written()
	require.Len(t, rows, 1)
	assert.Equal(t, "25", rows[0].Spent)
}
