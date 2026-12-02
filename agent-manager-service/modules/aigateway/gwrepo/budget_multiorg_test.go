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

package gwrepo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// Two organizations that use the same names must never see or change each other's rows.

func TestMultiOrg_SameBudgetNameInTwoOrgs(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	a, b := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)

	idA := createBudget(t, gdb, a, "team-cap")
	idB := createBudget(t, gdb, b, "team-cap")
	require.NotEqual(t, idA, idB)

	// Get is per org.
	gotA, err := repo.Get(ctx, a, "team-cap")
	require.NoError(t, err)
	gotB, err := repo.Get(ctx, b, "team-cap")
	require.NoError(t, err)
	assert.Equal(t, idA, gotA.ID)
	assert.Equal(t, idB, gotB.ID)
	assert.Equal(t, a, gotA.OrgID)

	// A name that exists only in B is not found in A.
	idOnlyB := createBudget(t, gdb, b, "only-b")
	_, err = repo.Get(ctx, a, "only-b")
	assert.ErrorIs(t, err, gwerr.ErrBudgetNotFound)

	// List and TakenNames show only the org's own.
	listA, err := repo.List(ctx, a)
	require.NoError(t, err)
	require.Len(t, listA, 1)
	assert.Equal(t, idA, listA[0].ID)
	listB, err := repo.List(ctx, b)
	require.NoError(t, err)
	assert.Len(t, listB, 2)
	taken, err := repo.TakenNames(ctx, a, []string{"team-cap", "only-b"})
	require.NoError(t, err)
	assert.Equal(t, []string{"team-cap"}, taken)

	// Update by A's copy never reaches B's.
	updated := *gotA
	updated.Configuration.Limit.Amount = "1"
	require.NoError(t, repo.Update(ctx, &updated))
	again, err := repo.Get(ctx, b, "team-cap")
	require.NoError(t, err)
	assert.Equal(t, "1000", again.Configuration.Limit.Amount, "B's limit is untouched")

	// Update that names B's budget id but A's org is refused (the id is not A's).
	forged := *gotB
	forged.OrgID = a
	forged.Configuration.Limit.Amount = "2"
	assert.ErrorIs(t, repo.Update(ctx, &forged), gwerr.ErrBudgetNotFound)
	again, _ = repo.Get(ctx, b, "team-cap")
	assert.Equal(t, "1000", again.Configuration.Limit.Amount)
	// ...and one with B's org but A's id.
	forged = *gotA
	forged.OrgID = b
	forged.Configuration.Limit.Amount = "3"
	assert.ErrorIs(t, repo.Update(ctx, &forged), gwerr.ErrBudgetNotFound)

	// Delete in A leaves B's; deleting B's name from A is not found.
	assert.ErrorIs(t, repo.Delete(ctx, a, "only-b"), gwerr.ErrBudgetNotFound)
	require.NoError(t, repo.Delete(ctx, a, "team-cap"))
	_, err = repo.Get(ctx, b, "team-cap")
	require.NoError(t, err)
	_, err = repo.Get(ctx, b, "only-b")
	require.NoError(t, err)
	_ = idOnlyB

	// CreateMany for A naming a name B holds still works for A, and is all-or-none within A.
	cfg := budgetConfig("many", "5")
	x := gwmodels.Budget{OrgID: a, Origin: gwmodels.BudgetOriginControlPlane, Configuration: cfg}
	y := gwmodels.Budget{OrgID: a, Origin: gwmodels.BudgetOriginControlPlane, Configuration: cfg}
	require.NoError(t, repo.CreateManyForControlPlane(ctx, []*gwmodels.Budget{&x, &y}, []string{"only-b", "team-cap"}, nil))
}

func TestMultiOrg_GatewayBudgetsStayInTheGatewaysOrg(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	a, b := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	gwA := gwtest.Gateway(t, gdb, a, gwmodels.GatewayRoleBoth)
	gwB := gwtest.Gateway(t, gdb, b, gwmodels.GatewayRoleBoth)
	repo := newBudgetRepo(gdb)

	push := func(org string, gw *gwmodels.Gateway, name, amount string) bool {
		bd := gatewayBudget(org, gw.UUID, name, amount)
		ok, err := repo.SaveForGateway(ctx, &bd, name)
		require.NoError(t, err)
		return ok
	}
	// The same name, pushed by a gateway in each org, is two budgets.
	assert.True(t, push(a, gwA, "shared-name", "10"))
	assert.True(t, push(b, gwB, "shared-name", "20"))
	assert.True(t, push(b, gwB, "only-b", "30"))
	ga, _ := repo.Get(ctx, a, "shared-name")
	gb, _ := repo.Get(ctx, b, "shared-name")
	assert.Equal(t, "10", ga.Configuration.Limit.Amount)
	assert.Equal(t, "20", gb.Configuration.Limit.Amount)

	// Re-pushing from A updates only A's.
	assert.True(t, push(a, gwA, "shared-name", "11"))
	gb, _ = repo.Get(ctx, b, "shared-name")
	assert.Equal(t, "20", gb.Configuration.Limit.Amount)

	// A control-plane budget in A holds the name against A's gateway only.
	createBudget(t, gdb, a, "cp-name")
	assert.False(t, push(a, gwA, "cp-name", "1"), "A's own control-plane budget refuses the gateway")
	assert.True(t, push(b, gwB, "cp-name", "1"), "B has no such budget")

	// Deletions: a delete or complete push scoped to A's gateway, even with B's org id or
	// B's gateway id mixed in, never removes the other org's rows.
	require.NoError(t, repo.DeleteForGateway(ctx, a, gwB.UUID, []string{"shared-name", "only-b"}))
	require.NoError(t, repo.DeleteForGateway(ctx, b, gwA.UUID, []string{"shared-name", "only-b"}))
	require.NoError(t, repo.DeleteForGatewayExcept(ctx, a, gwB.UUID, nil))
	require.NoError(t, repo.DeleteForGatewayExcept(ctx, b, gwA.UUID, nil))
	assert.Len(t, budgetsByName(t, repo, b), 3, "B keeps shared-name, only-b, cp-name")
	assert.Len(t, budgetsByName(t, repo, a), 2)

	// A complete push from A that lists nothing removes only A's gateway budgets.
	require.NoError(t, repo.DeleteForGatewayExcept(ctx, a, gwA.UUID, nil))
	assert.Len(t, budgetsByName(t, repo, b), 3)
	left := budgetsByName(t, repo, a)
	assert.Len(t, left, 1)
	assert.Contains(t, left, "cp-name")

	// A gateway of B cannot own a budget row of A: the composite foreign key refuses it.
	forged := gatewayBudget(a, gwB.UUID, "forged", "1")
	_, err := repo.SaveForGateway(ctx, &forged, "forged")
	assert.Error(t, err, "a budget of org A owned by org B's gateway is refused by the database")

	// Deleting a gateway removes only its org's budgets with it.
	require.NoError(t, gdb.Exec("DELETE FROM mod_ai_gateway_gateways WHERE id = ?", gwB.UUID).Error)
	assert.Empty(t, budgetsByName(t, repo, b), "every budget of B was pushed by B's gateway, so all went with it")
	assert.Len(t, budgetsByName(t, repo, a), 1, "A's budgets are untouched")
}

func TestMultiOrg_ProviderAndChannelUseAreCheckedPerOrg(t *testing.T) {
	gdb := db.GetDB()
	a, b := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)
	provider := "openai"
	channel := "finance-email"
	mk := func(org, name string, withProvider bool) {
		cfg := budgetConfig(name, "10")
		if withProvider {
			cfg.Filters = []gwmodels.BudgetFilter{{Type: "llmProvider", ID: &provider}}
		}
		cfg.Warnings = &gwmodels.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{channel}}
		bd := gwmodels.Budget{OrgID: org, Origin: gwmodels.BudgetOriginControlPlane, Configuration: cfg}
		require.NoError(t, repo.CreateForControlPlane(context.Background(), &bd, name))
	}
	mk(b, "b-budget", true)

	// B's budgets use provider "openai" and channel "finance-email"; A's deletion is not blocked.
	names, err := BudgetsUsing(gdb, a, func(c gwmodels.BudgetConfig) bool { return len(c.Filters) > 0 })
	require.NoError(t, err)
	assert.Empty(t, names)
	names, err = ChannelBudgets(gdb, a, channel)
	require.NoError(t, err)
	assert.Empty(t, names)

	// ...while B's own is blocked, and A's own budget with the same names shows only A's.
	mk(a, "a-budget", true)
	names, _ = ChannelBudgets(gdb, b, channel)
	assert.Equal(t, []string{"b-budget"}, names)
	names, _ = ChannelBudgets(gdb, a, channel)
	assert.Equal(t, []string{"a-budget"}, names)
	pr := NewLLMProviderRepo(gdb, nil)
	used, err := pr.BudgetsUsing(context.Background(), a, provider)
	require.NoError(t, err)
	assert.Equal(t, []string{"a-budget"}, used)
}

func TestMultiOrg_BudgetUsageStaysWithItsBudget(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	a, b := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	idA := createBudget(t, gdb, a, "same")
	idB := createBudget(t, gdb, b, "same")
	repo := NewBudgetUsageRepository(gdb)
	period := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	usageID := uuid.New() // the same usage id reported in both orgs

	rep := func(budget uuid.UUID, org, spent string) gwmodels.BudgetUsage {
		return gwmodels.BudgetUsage{
			BudgetID: budget, BudgetUsageID: usageID, OUID: org, Usage: map[string]string{"agent": "x"},
			PeriodStart: period, Spent: spent,
		}
	}
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{rep(idA, a, "10"), rep(idB, b, "99")}, nil, nil))
	rowsA, _ := repo.ForBudgets(ctx, a, []uuid.UUID{idA, idB})
	require.Len(t, rowsA, 1, "asking A for B's id too returns only A's usage")
	assert.Equal(t, "10", rowsA[0].Spent)
	rowsB, _ := repo.ForBudgets(ctx, b, []uuid.UUID{idA})
	assert.Empty(t, rowsB, "B asking for A's budget id gets nothing")

	// A lower report for A does not lower B, a higher one does not raise it.
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{rep(idA, a, "500")}, nil, nil))
	rowsB, _ = repo.ForBudgets(ctx, b, []uuid.UUID{idB})
	require.Len(t, rowsB, 1)
	assert.Equal(t, "99", rowsB[0].Spent)

	// A row claiming org B for A's budget is refused by the foreign key (org_id, budget_id).
	forged := rep(idA, b, "1")
	forged.BudgetUsageID = uuid.New()
	err := repo.Record(ctx, []gwmodels.BudgetUsage{forged}, nil, nil)
	assert.Error(t, err, "usage of org A's budget filed under org B must not be stored")

	// Deleting A's budget removes only A's usage.
	require.NoError(t, newBudgetRepo(gdb).Delete(ctx, a, "same"))
	rowsB, _ = repo.ForBudgets(ctx, b, []uuid.UUID{idB})
	assert.Len(t, rowsB, 1)
	// Dropping past periods is by budget id.
	n, err := repo.DeletePeriodsBefore(ctx, idB, period.AddDate(0, 1, 0))
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
}
