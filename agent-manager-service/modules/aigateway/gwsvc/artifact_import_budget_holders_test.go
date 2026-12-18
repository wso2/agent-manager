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

package gwsvc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

func withOtherBudgetFilter(spec map[string]any) {
	spec["filters"] = []any{map[string]any{"type": "llmProvider", "id": "anthropic"}}
}

func TestBudgetImportRefusedHolderStopsHolding(t *testing.T) {
	f := newBudgetImportFixture(t)
	gw2 := f.otherGateway(t)
	at := budgetImportTime()
	first, second := budgetImportItem(t, "team-a", at, nil), budgetImportItem(t, "team-a", at, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(first), first))
	requireBudgetImported(t, f.runOn(gw2, second), second)

	refused2 := budgetImportItem(t, "team-a", at.Add(time.Minute), withOtherBudgetFilter)
	msg := requireBudgetFailed(t, f.runOn(gw2, refused2), refused2)

	assert.True(t, strings.HasPrefix(msg, "spec.filters: "), msg)
	assert.NotContains(t, msg, "delete it", "another gateway still holds the budget")
	copies := f.copies(t, id)
	assert.NotNil(t, copies[gw2.UUID].RemovedAt, "the refused gateway's copy stops counting")
	assert.Equal(t, at.UnixMicro(), copies[gw2.UUID].Revision, "a refusal doesn't advance the copy's revision")
	assert.Nil(t, copies[f.gateway.UUID].RemovedAt)

	refused1 := budgetImportItem(t, "team-a", at.Add(time.Minute), withOtherBudgetFilter)
	msg = requireBudgetFailed(t, f.run(refused1), refused1)

	assert.Equal(t, `spec.filters: differs from budget "team-a" in Agent Control Plane; `+
		"delete it in Agent Control Plane to import this one", msg)
	assert.NotContains(t, msg, "anthropic")
	assert.NotNil(t, f.copies(t, id)[f.gateway.UUID].RemovedAt)
	assert.Equal(t, "openai", *f.budget(t, "team-a").Configuration.Filters[0].ID, "the stored budget stays")

	again := budgetImportItem(t, "team-a", at.Add(2*time.Minute), nil)
	requireBudgetImported(t, f.run(again), again)
	assert.Nil(t, f.copies(t, id)[f.gateway.UUID].RemovedAt, "a newer good push holds the budget again")
}

func TestBudgetImportRefusedUpdateStopsHolding(t *testing.T) {
	f := newBudgetImportFixture(t)
	at := budgetImportTime()
	first := budgetImportItem(t, "team-a", at, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(first), first))

	stale := budgetImportItem(t, "team-a", at.Add(-time.Minute), func(spec map[string]any) {
		spec["exemptions"] = []any{map[string]any{"type": "environment", "id": "dev"}}
	})
	requireBudgetFailed(t, f.run(stale), stale)
	assert.Nil(t, f.copies(t, id)[f.gateway.UUID].RemovedAt, "a refused push older than the copy is stale")

	update := budgetImportItem(t, "team-a", at.Add(time.Minute), func(spec map[string]any) {
		spec["exemptions"] = []any{map[string]any{"type": "environment", "id": "dev"}}
	})
	msg := requireBudgetFailed(t, f.run(update), update)

	assert.True(t, strings.HasPrefix(msg, "spec.exemptions[0].type: "), msg)
	assert.NotNil(t, f.copies(t, id)[f.gateway.UUID].RemovedAt, "the copy Agent Control Plane can't keep stops counting")
	assert.Len(t, f.budget(t, "team-a").Configuration.Exemptions, 1, "the stored budget stays")
}

func TestBudgetImportNewestLiveCopyRestoresFields(t *testing.T) {
	f := newBudgetImportFixture(t)
	gw2 := f.otherGateway(t)
	t1 := budgetImportTime()
	t2 := t1.Add(time.Minute)
	gw1Item := budgetImportItem(t, "team-a", t1, nil)
	requireBudgetImported(t, f.run(gw1Item), gw1Item)
	gw2Item := budgetImportItem(t, "team-a", t2, withBudgetAmount("400"))
	requireBudgetImported(t, f.runOn(gw2, gw2Item), gw2Item)
	require.Equal(t, "400", f.budget(t, "team-a").Configuration.Limit.Amount)
	removal := gw2Item
	removal.Status = ImportStatusUndeployed
	requireBudgetImported(t, f.runOn(gw2, removal), removal)

	requireBudgetImported(t, f.run(gw1Item), gw1Item)

	restored := f.budget(t, "team-a")
	assert.Equal(t, "500", restored.Configuration.Limit.Amount, "the only enforcing copy's fields come back")
	require.NotNil(t, restored.Configuration.Limit.BlockAt)
	assert.Equal(t, int32(90), *restored.Configuration.Limit.BlockAt)

	requireBudgetImported(t, f.run(gw1Item), gw1Item)
	stale := budgetImportItem(t, "team-a", t1.Add(-time.Minute), withBudgetAmount("450"))
	requireBudgetImported(t, f.run(stale), stale)
	after := f.budget(t, "team-a")
	assert.Equal(t, "500", after.Configuration.Limit.Amount, "a push older than the copy changes nothing")
	assert.True(t, restored.UpdatedAt.Equal(after.UpdatedAt), "a second reconnect writes nothing")
}

func TestBudgetImportInvalidPushForConsoleNameRecordsRefusal(t *testing.T) {
	ctx := context.Background()
	f := newBudgetImportFixture(t)
	console := &gwmodels.Budget{OrgID: f.ouID, Configuration: gwmodels.BudgetConfig{
		DisplayName: "Team A", Status: budgetStatusActive,
		Limit:   gwmodels.BudgetLimit{Amount: "1000", Period: "month", Action: budgetActionAllow},
		Filters: []gwmodels.BudgetFilter{}, Exemptions: []gwmodels.BudgetExemption{},
	}}
	require.NoError(t, f.budgets.CreateForControlPlane(ctx, console, "team-a"))
	before := f.budget(t, "team-a")
	it := budgetImportItem(t, "team-a", budgetImportTime(), func(spec map[string]any) {
		spec["filters"] = []any{map[string]any{"type": "environment", "id": "dev"}}
	})

	msg := requireBudgetFailed(t, f.run(it), it)

	assert.True(t, strings.HasPrefix(msg, "spec.filters[0].type: "), msg)
	assert.Equal(t, before, f.budget(t, "team-a"), "the console budget is untouched")
	refused, err := f.imports.RefusedBudgetGateways(ctx, f.ouID, []string{"team-a"})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{f.gateway.UUID}, refused["team-a"], "the gateway's reports stop counting toward it")
}
