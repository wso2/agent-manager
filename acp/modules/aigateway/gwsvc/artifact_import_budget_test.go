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
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/acp/db"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
)

type budgetImportFixture struct {
	*templateFixture
	budgets gwrepo.BudgetRepository
}

func newBudgetImportFixture(t *testing.T) *budgetImportFixture {
	t.Helper()
	return &budgetImportFixture{templateFixture: newTemplateFixture(t), budgets: gwrepo.NewBudgetRepository(db.GetDB(), nil)}
}

// budgetImportItem is a deployed push of the gateway's budget name, as of at.
func budgetImportItem(t *testing.T, name string, at time.Time, edit func(spec map[string]any)) ImportArtifactRequest {
	t.Helper()
	return ImportArtifactRequest{
		DPID: uuid.NewString(), Configuration: pushedBudgetConfig(t, name, nil, edit), Status: ImportStatusDeployed,
		CreatedAt: at, UpdatedAt: at,
	}
}

func withBudgetAmount(amount string) func(spec map[string]any) {
	return func(spec map[string]any) { spec["limit"].(map[string]any)["amount"] = amount }
}

// requireBudgetImported asserts the item imported and returns the id it reported.
func requireBudgetImported(t *testing.T, resp ImportArtifactsResponse, it ImportArtifactRequest) string {
	t.Helper()
	res, ok := resp.Artifacts[it.DPID]
	require.True(t, ok, "%+v", resp)
	require.Empty(t, res.Error, "%+v", res)
	require.Equal(t, it.Status, res.Status)
	return res.ID
}

// requireBudgetFailed asserts the item failed and returns its error text.
func requireBudgetFailed(t *testing.T, resp ImportArtifactsResponse, it ImportArtifactRequest) string {
	t.Helper()
	res, ok := resp.Artifacts[it.DPID]
	require.True(t, ok, "%+v", resp)
	require.Equal(t, ImportStatusFailed, res.Status, "%+v", res)
	assert.Empty(t, res.ID)
	return res.Error
}

func (f *budgetImportFixture) budget(t *testing.T, name string) *gwmodels.Budget {
	t.Helper()
	b, err := f.budgets.Get(context.Background(), f.ouID, name)
	require.NoError(t, err)
	return b
}

// copies are the budget's copies by gateway.
func (f *budgetImportFixture) copies(t *testing.T, id uuid.UUID) map[uuid.UUID]gwmodels.ImportedBudgetCopy {
	t.Helper()
	byBudget, err := f.imports.BudgetCopies(context.Background(), nil, f.ouID, []uuid.UUID{id})
	require.NoError(t, err)
	out := map[uuid.UUID]gwmodels.ImportedBudgetCopy{}
	for _, c := range byBudget[id] {
		out[c.GatewayID] = c
	}
	return out
}

func (f *budgetImportFixture) count(t *testing.T) int {
	t.Helper()
	all, err := f.budgets.List(context.Background(), f.ouID)
	require.NoError(t, err)
	return len(all)
}

func budgetImportTime() time.Time { return time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond) }

func TestBudgetImportCreates(t *testing.T) {
	f := newBudgetImportFixture(t)
	at := budgetImportTime()
	it := budgetImportItem(t, "team-a", at, nil)
	it.Configuration = pushedBudgetConfig(t, "team-a", []string{"finance"}, nil)

	id := requireBudgetImported(t, f.run(it), it)

	b := f.budget(t, "team-a")
	assert.Equal(t, b.ID.String(), id, "the item's id is the budget's")
	assert.Equal(t, gwmodels.BudgetOriginGateway, b.Origin)
	assert.Equal(t, "team-a", b.Key)
	assert.Equal(t, importedBudgetCreator, b.CreatedBy)
	cfg := b.Configuration
	assert.Equal(t, "team-a", cfg.DisplayName)
	assert.Nil(t, cfg.Description)
	assert.Nil(t, cfg.Warnings)
	assert.Equal(t, budgetStatusActive, cfg.Status)
	assert.Equal(t, "500", cfg.Limit.Amount)
	assert.Equal(t, "month", cfg.Limit.Period)
	assert.Equal(t, budgetActionBlock, cfg.Limit.Action)
	require.NotNil(t, cfg.Limit.BlockAt)
	assert.Equal(t, int32(90), *cfg.Limit.BlockAt)
	require.Len(t, cfg.Filters, 1)
	require.NotNil(t, cfg.Filters[0].ID)
	assert.Equal(t, "openai", *cfg.Filters[0].ID)
	require.Len(t, cfg.Exemptions, 1)
	assert.Equal(t, []string{"finance"}, cfg.Labels)

	copies := f.copies(t, b.ID)
	require.Len(t, copies, 1)
	c := copies[f.gateway.UUID]
	assert.Equal(t, it.DPID, c.DPID)
	assert.Equal(t, at.UnixMicro(), c.Revision)
	assert.Equal(t, f.ouID, c.OrgID)
	assert.Nil(t, c.RemovedAt)
}

func TestBudgetImportSecondGatewayJoins(t *testing.T) {
	f := newBudgetImportFixture(t)
	gw2 := f.otherGateway(t)
	at := budgetImportTime()
	first, second := budgetImportItem(t, "team-a", at, nil), budgetImportItem(t, "team-a", at.Add(time.Minute), nil)

	id1 := requireBudgetImported(t, f.run(first), first)
	id2 := requireBudgetImported(t, f.runOn(gw2, second), second)

	assert.Equal(t, id1, id2, "one budget for every gateway's copy of the name")
	assert.Equal(t, 1, f.count(t))
	copies := f.copies(t, uuid.MustParse(id1))
	require.Len(t, copies, 2)
	assert.Equal(t, at.UnixMicro(), copies[f.gateway.UUID].Revision)
	assert.Equal(t, at.Add(time.Minute).UnixMicro(), copies[gw2.UUID].Revision)
	assert.Equal(t, second.DPID, copies[gw2.UUID].DPID)
}

func TestBudgetImportConcurrentFirstPushes(t *testing.T) {
	f := newBudgetImportFixture(t)
	gw2 := f.otherGateway(t)
	at := budgetImportTime()
	const rounds = 5
	for round := range rounds {
		name := fmt.Sprintf("race-%d", round)
		gateways := []*gwmodels.Gateway{f.gateway, gw2}
		items := []ImportArtifactRequest{
			budgetImportItem(t, name, at, nil), budgetImportItem(t, name, at.Add(time.Second), nil),
		}
		results := make([]ImportArtifactsResponse, len(items))
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range items {
			wg.Go(func() {
				<-start
				results[i] = f.runOn(gateways[i], items[i])
			})
		}
		close(start)
		wg.Wait()

		id1 := requireBudgetImported(t, results[0], items[0])
		id2 := requireBudgetImported(t, results[1], items[1])
		assert.Equal(t, id1, id2, name)
		assert.Len(t, f.copies(t, uuid.MustParse(id1)), 2, name)
	}
	assert.Equal(t, rounds, f.count(t))
}

// The insert that loses the race for a new name waits for the winner, then joins its budget.
func TestBudgetImportLosingInsertJoins(t *testing.T) {
	gdb := db.GetDB()
	if gdb.Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	ctx := context.Background()
	f := newBudgetImportFixture(t)
	gw2 := f.otherGateway(t)
	at := budgetImportTime()
	winner, err := decodeImportedBudget(pushedBudgetConfig(t, "team-a", nil, nil))
	require.NoError(t, err)

	holder := gdb.Begin()
	require.NoError(t, holder.Error)
	defer holder.Rollback()
	created := &gwmodels.Budget{OrgID: f.ouID, Name: winner.Name, Key: winner.Key, Configuration: winner.Config}
	require.NoError(t, f.budgets.CreateFromGateway(ctx, holder, created))
	require.NoError(t, f.imports.PutBudgetCopy(ctx, holder, gwmodels.ImportedBudgetCopy{
		BudgetID: created.ID, GatewayID: f.gateway.UUID, OrgID: f.ouID, DPID: "dp-1", Revision: at.UnixMicro(),
	}))
	var holderPID int
	require.NoError(t, holder.Raw("SELECT pg_backend_pid()").Scan(&holderPID).Error)

	it := budgetImportItem(t, "team-a", at.Add(time.Minute), nil)
	done := make(chan ImportArtifactsResponse, 1)
	go func() { done <- f.runOn(gw2, it) }()
	require.Eventually(t, func() bool {
		var waiting int
		err := gdb.Raw("SELECT COUNT(*) FROM pg_stat_activity WHERE ? = ANY(pg_blocking_pids(pid))", holderPID).
			Scan(&waiting).Error
		return err == nil && waiting > 0
	}, 10*time.Second, 20*time.Millisecond, "the second insert waits for the first")
	require.NoError(t, holder.Commit().Error)

	var resp ImportArtifactsResponse
	select {
	case resp = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the losing import did not finish")
	}
	assert.Equal(t, created.ID.String(), requireBudgetImported(t, resp, it))
	assert.Len(t, f.copies(t, created.ID), 2)
}

func TestBudgetImportDifferentFiltersRefused(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		edit        func(spec map[string]any)
	}{
		{"filters", "spec.filters", func(spec map[string]any) {
			spec["filters"] = []any{map[string]any{"type": "llmProvider", "id": "anthropic"}}
		}},
		{"key", "spec.budgetKey", func(spec map[string]any) { spec["budgetKey"] = "other-key" }},
		{"period", "spec.limit.period", func(spec map[string]any) { spec["limit"].(map[string]any)["period"] = "week" }},
		{"split", "spec.limit.splitBy", func(spec map[string]any) {
			spec["limit"].(map[string]any)["splitBy"] = map[string]any{"type": "project"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBudgetImportFixture(t)
			gw2 := f.otherGateway(t)
			at := budgetImportTime()
			first := budgetImportItem(t, "team-a", at, nil)
			id := requireBudgetImported(t, f.run(first), first)
			other := budgetImportItem(t, "team-a", at.Add(time.Minute), tc.edit)

			msg := requireBudgetFailed(t, f.runOn(gw2, other), other)

			assert.True(t, strings.HasPrefix(msg, tc.field+": "), msg)
			assert.Contains(t, msg, "ACP")
			assert.NotContains(t, msg, "anthropic")
			assert.Len(t, f.copies(t, uuid.MustParse(id)), 1, "the refused copy is not recorded")
			stored := f.budget(t, "team-a")
			assert.Equal(t, "team-a", stored.Key)
			assert.Equal(t, "month", stored.Configuration.Limit.Period)
			assert.Nil(t, stored.Configuration.Limit.SplitBy)
			assert.Equal(t, "openai", *stored.Configuration.Filters[0].ID)
		})
	}
}

func TestBudgetImportLatestWins(t *testing.T) {
	f := newBudgetImportFixture(t)
	gw2 := f.otherGateway(t)
	t1 := budgetImportTime()
	t2 := t1.Add(2 * time.Minute)
	first := budgetImportItem(t, "team-a", t1, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(first), first))

	newer := budgetImportItem(t, "team-a", t2, nil)
	newer.Configuration = pushedBudgetConfig(t, "team-a", []string{"shared"}, func(spec map[string]any) {
		spec["status"] = budgetStatusInactive
		spec["limit"] = map[string]any{"amount": "400", "period": "month", "action": "allow"}
		spec["exemptions"] = []any{}
	})
	requireBudgetImported(t, f.runOn(gw2, newer), newer)
	cfg := f.budget(t, "team-a").Configuration
	assert.Equal(t, "400", cfg.Limit.Amount, "the newer copy's amount replaces the older one's")
	assert.Equal(t, budgetStatusInactive, cfg.Status)
	assert.Equal(t, budgetActionAllow, cfg.Limit.Action)
	assert.Nil(t, cfg.Limit.BlockAt)
	assert.Empty(t, cfg.Exemptions)
	assert.Equal(t, []string{"shared"}, cfg.Labels)

	again := budgetImportItem(t, "team-a", t1, nil)
	assert.Equal(t, id.String(), requireBudgetImported(t, f.run(again), again))
	older := budgetImportItem(t, "team-a", t1.Add(time.Minute), withBudgetAmount("450"))
	assert.Equal(t, id.String(), requireBudgetImported(t, f.run(older), older))
	assert.Equal(t, "400", f.budget(t, "team-a").Configuration.Limit.Amount, "an older copy keeps the newer amount")
	assert.Equal(t, t1.Add(time.Minute).UnixMicro(), f.copies(t, id)[f.gateway.UUID].Revision,
		"the older copy is still recorded")

	newest := budgetImportItem(t, "team-a", t2.Add(time.Minute), withBudgetAmount("300"))
	requireBudgetImported(t, f.run(newest), newest)
	cfg = f.budget(t, "team-a").Configuration
	assert.Equal(t, "300", cfg.Limit.Amount)
	assert.Equal(t, budgetStatusActive, cfg.Status)
	assert.Equal(t, budgetActionBlock, cfg.Limit.Action)
	assert.Len(t, cfg.Exemptions, 1)
	assert.Empty(t, cfg.Labels, "the newest copy has no labels")
}

func TestBudgetImportEqualRevisionKeepsStored(t *testing.T) {
	f := newBudgetImportFixture(t)
	gw2 := f.otherGateway(t)
	at := budgetImportTime()
	first := budgetImportItem(t, "team-a", at, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(first), first))
	twin := budgetImportItem(t, "team-a", at, withBudgetAmount("400"))

	assert.Equal(t, id.String(), requireBudgetImported(t, f.runOn(gw2, twin), twin))

	stored := f.budget(t, "team-a")
	assert.Equal(t, "500", stored.Configuration.Limit.Amount, "an equal revision does not replace the stored fields")
	assert.Equal(t, at.UnixMicro(), f.copies(t, id)[gw2.UUID].Revision)
	// Both gateways reconnect: nothing flips and nothing is written.
	for range 2 {
		requireBudgetImported(t, f.run(first), first)
		requireBudgetImported(t, f.runOn(gw2, twin), twin)
	}
	after := f.budget(t, "team-a")
	assert.Equal(t, "500", after.Configuration.Limit.Amount)
	assert.True(t, stored.UpdatedAt.Equal(after.UpdatedAt), "a reconnect writes nothing")
}

func TestBudgetImportKeepsAgentControlPlaneFields(t *testing.T) {
	f := newBudgetImportFixture(t)
	at := budgetImportTime()
	first := budgetImportItem(t, "team-a", at, nil)
	requireBudgetImported(t, f.run(first), first)
	b := f.budget(t, "team-a")
	description := "Kept by ACP"
	warnings := &gwmodels.BudgetWarnings{Thresholds: []int32{50, 80}, Channels: []string{"ops-mail"}}
	b.Configuration.DisplayName, b.Configuration.Description, b.Configuration.Warnings = "Team A", &description, warnings
	require.NoError(t, f.budgets.Update(context.Background(), b))

	newer := budgetImportItem(t, "team-a", at.Add(time.Minute), withBudgetAmount("300"))
	requireBudgetImported(t, f.run(newer), newer)

	cfg := f.budget(t, "team-a").Configuration
	assert.Equal(t, "300", cfg.Limit.Amount)
	assert.Equal(t, "Team A", cfg.DisplayName)
	require.NotNil(t, cfg.Description)
	assert.Equal(t, description, *cfg.Description)
	assert.Equal(t, warnings, cfg.Warnings)
}

func TestBudgetImportUndeployedKeepsBudget(t *testing.T) {
	f := newBudgetImportFixture(t)
	at := budgetImportTime()
	it := budgetImportItem(t, "team-a", at, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(it), it))
	gdb := db.GetDB()
	require.NoError(t, gdb.Create(&gwmodels.BudgetUsage{
		BudgetID: id, BudgetUsageID: uuid.New(), OUID: f.ouID, Usage: map[string]string{},
		PeriodStart: budgetPeriodStart("month", time.Now().UTC()), Source: gwmodels.BudgetUsageNoSource,
		Spent: "12.50", UpdatedAt: time.Now().UTC(),
	}).Error)
	undeploy := it
	undeploy.Status = ImportStatusUndeployed

	assert.Equal(t, id.String(), requireBudgetImported(t, f.run(undeploy), undeploy))

	c := f.copies(t, id)[f.gateway.UUID]
	assert.NotNil(t, c.RemovedAt, "the copy is marked removed")
	b := f.budget(t, "team-a")
	assert.Equal(t, id, b.ID, "the budget stays")
	assert.Equal(t, "500", b.Configuration.Limit.Amount)
	usage, err := gwrepo.NewBudgetUsageRepository(gdb).ForBudget(context.Background(), f.ouID, id)
	require.NoError(t, err)
	assert.Len(t, usage, 1, "its usage stays")

	recreated := budgetImportItem(t, "team-a", at.Add(time.Minute), nil)
	requireBudgetImported(t, f.run(recreated), recreated)
	c = f.copies(t, id)[f.gateway.UUID]
	assert.Nil(t, c.RemovedAt, "a newer push revives the copy")
	assert.Equal(t, at.Add(time.Minute).UnixMicro(), c.Revision)
}

// A removal or push older than the copy it reaches is stale: the copy keeps what the gateway last said.
func TestBudgetImportOrdersRemovalsByRevision(t *testing.T) {
	f := newBudgetImportFixture(t)
	t1 := budgetImportTime()
	t2 := t1.Add(time.Minute)
	current := budgetImportItem(t, "team-a", t2, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(current), current))

	stale := budgetImportItem(t, "team-a", t1, nil)
	stale.Status = ImportStatusUndeployed
	assert.Equal(t, id.String(), requireBudgetImported(t, f.run(stale), stale))
	assert.Nil(t, f.copies(t, id)[f.gateway.UUID].RemovedAt, "a removal older than the copy is stale")

	removal := current
	removal.Status = ImportStatusUndeployed
	requireBudgetImported(t, f.run(removal), removal)
	removedAt := f.copies(t, id)[f.gateway.UUID].RemovedAt
	require.NotNil(t, removedAt)

	requireBudgetImported(t, f.run(removal), removal)
	again := f.copies(t, id)[f.gateway.UUID].RemovedAt
	require.NotNil(t, again)
	assert.True(t, removedAt.Equal(*again), "a repeated removal keeps the first time")

	requireBudgetImported(t, f.run(current), current)
	assert.NotNil(t, f.copies(t, id)[f.gateway.UUID].RemovedAt, "the removed version pushed again stays removed")

	recreated := budgetImportItem(t, "team-a", t2.Add(time.Minute), nil)
	requireBudgetImported(t, f.run(recreated), recreated)
	require.Nil(t, f.copies(t, id)[f.gateway.UUID].RemovedAt)
	untimed := recreated
	untimed.Status, untimed.CreatedAt, untimed.UpdatedAt = ImportStatusUndeployed, time.Time{}, time.Time{}
	requireBudgetImported(t, f.run(untimed), untimed)
	assert.NotNil(t, f.copies(t, id)[f.gateway.UUID].RemovedAt, "a removal without a time is not stale")
}

// A delete push has the revision of the update before it, so that update arriving late is stale.
func TestBudgetImportLateUpdateAfterRemovalStaysRemoved(t *testing.T) {
	f := newImportedGuardFixture(t)
	t1 := budgetImportTime()
	t2 := t1.Add(time.Minute)
	first := budgetImportItem(t, "team-a", t1, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(first), first))
	update := budgetImportItem(t, "team-a", t2, withBudgetAmount("400"))
	removal := update
	removal.Status = ImportStatusUndeployed
	requireBudgetImported(t, f.run(removal), removal)
	removedAt := f.copies(t, id)[f.gateway.UUID].RemovedAt
	require.NotNil(t, removedAt)

	requireBudgetImported(t, f.run(update), update)

	c := f.copies(t, id)[f.gateway.UUID]
	assert.NotNil(t, c.RemovedAt, "the late update doesn't bring the copy back")
	assert.Equal(t, t2.UnixMicro(), c.Revision, "the removal records its revision")
	assert.Equal(t, "500", f.budget(t, "team-a").Configuration.Limit.Amount)

	again := budgetImportItem(t, "team-a", t2.Add(time.Minute), nil)
	again.Status = ImportStatusUndeployed
	requireBudgetImported(t, f.run(again), again)
	c = f.copies(t, id)[f.gateway.UUID]
	require.NotNil(t, c.RemovedAt)
	assert.True(t, removedAt.Equal(*c.RemovedAt), "a repeated removal keeps the first time")
	assert.Equal(t, t2.Add(time.Minute).UnixMicro(), c.Revision, "and records the newer revision")

	require.NoError(t, f.svc.Delete(context.Background(), f.ouID, "team-a"), "no gateway holds the budget")
	assert.Equal(t, 0, f.count(t))
}

// A gateway's removal of a budget it has no copy of is recorded, so its create arriving late stays removed.
func TestBudgetImportCreateAfterItsDeleteLeavesTombstone(t *testing.T) {
	f := newBudgetImportFixture(t)
	gw2 := f.otherGateway(t)
	at := budgetImportTime()
	held := budgetImportItem(t, "team-a", at, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(held), held))
	create := budgetImportItem(t, "team-a", at.Add(time.Minute), nil)
	removal := create
	removal.Status = ImportStatusUndeployed

	assert.Equal(t, id.String(), requireBudgetImported(t, f.runOn(gw2, removal), removal))
	requireBudgetImported(t, f.runOn(gw2, create), create)

	copies := f.copies(t, id)
	c, ok := copies[gw2.UUID]
	require.True(t, ok, "the removal is recorded")
	assert.NotNil(t, c.RemovedAt, "the late create doesn't make a live copy")
	assert.Equal(t, at.Add(time.Minute).UnixMicro(), c.Revision)
	assert.Nil(t, copies[f.gateway.UUID].RemovedAt, "the other gateway still holds the budget")
}

func TestBudgetImportRecreateAfterRemovalRevives(t *testing.T) {
	f := newBudgetImportFixture(t)
	gw2 := f.otherGateway(t)
	t1 := budgetImportTime()
	t2, t3 := t1.Add(time.Minute), t1.Add(2*time.Minute)
	first := budgetImportItem(t, "team-a", t1, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(first), first))
	for _, gw := range []*gwmodels.Gateway{f.gateway, gw2} {
		removal := budgetImportItem(t, "team-a", t2, nil)
		removal.Status = ImportStatusUndeployed
		requireBudgetImported(t, f.runOn(gw, removal), removal)
	}
	for gw, c := range f.copies(t, id) {
		require.NotNil(t, c.RemovedAt, "gateway %s", gw)
	}

	for _, gw := range []*gwmodels.Gateway{f.gateway, gw2} {
		recreated := budgetImportItem(t, "team-a", t3, withBudgetAmount("400"))
		requireBudgetImported(t, f.runOn(gw, recreated), recreated)
	}

	copies := f.copies(t, id)
	require.Len(t, copies, 2)
	for gw, c := range copies {
		assert.Nil(t, c.RemovedAt, "a newer push revives gateway %s's copy", gw)
		assert.Equal(t, t3.UnixMicro(), c.Revision)
	}
	assert.Equal(t, "400", f.budget(t, "team-a").Configuration.Limit.Amount)
}

func TestBudgetImportConsoleNameRefused(t *testing.T) {
	ctx := context.Background()
	f := newBudgetImportFixture(t)
	console := &gwmodels.Budget{OrgID: f.ouID, Configuration: gwmodels.BudgetConfig{
		DisplayName: "Team A", Status: budgetStatusActive,
		Limit:   gwmodels.BudgetLimit{Amount: "1000", Period: "month", Action: budgetActionAllow},
		Filters: []gwmodels.BudgetFilter{}, Exemptions: []gwmodels.BudgetExemption{},
	}}
	require.NoError(t, f.budgets.CreateForControlPlane(ctx, console, "team-a"))
	before := f.budget(t, "team-a")
	it := budgetImportItem(t, "team-a", budgetImportTime(), nil)

	msg := requireBudgetFailed(t, f.run(it), it)

	assert.Equal(t, fmt.Sprintf(msgBudgetConsoleName, "team-a"), msg)
	assert.True(t, strings.HasPrefix(msg, `a budget named "team-a" was created in ACP`), msg)
	refused, err := f.imports.RefusedBudgetGateways(ctx, f.ouID, []string{"team-a"}, time.Now())
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{f.gateway.UUID}, refused["team-a"], "the refusal is recorded")
	assert.Equal(t, before, f.budget(t, "team-a"), "the console budget is untouched")
	assert.Empty(t, f.copies(t, before.ID))

	undeploy := it
	undeploy.Status = ImportStatusUndeployed
	assert.Empty(t, requireBudgetImported(t, f.run(undeploy), undeploy))
	refused, err = f.imports.RefusedBudgetGateways(ctx, f.ouID, []string{"team-a"}, time.Now().Add(time.Second))
	require.NoError(t, err)
	assert.Empty(t, refused, "deleting the gateway's budget clears its refusal")
	refused, err = f.imports.RefusedBudgetGateways(ctx, f.ouID, []string{"team-a"}, time.Now().Add(-time.Minute))
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{f.gateway.UUID}, refused["team-a"], "it still holds for reports sent before")
}

func TestBudgetImportKeyTakenRefused(t *testing.T) {
	ctx := context.Background()
	f := newBudgetImportFixture(t)
	console := &gwmodels.Budget{OrgID: f.ouID, Key: "shared-key", Configuration: gwmodels.BudgetConfig{
		DisplayName: "Team A", Status: budgetStatusActive,
		Limit:   gwmodels.BudgetLimit{Amount: "1000", Period: "month", Action: budgetActionAllow},
		Filters: []gwmodels.BudgetFilter{}, Exemptions: []gwmodels.BudgetExemption{},
	}}
	require.NoError(t, f.budgets.CreateForControlPlane(ctx, console, "team-a"))
	it := budgetImportItem(t, "team-b", budgetImportTime(), func(spec map[string]any) { spec["budgetKey"] = "shared-key" })

	msg := requireBudgetFailed(t, f.run(it), it)

	assert.True(t, strings.HasPrefix(msg, "spec.budgetKey: "), msg)
	assert.Contains(t, msg, "ACP")
	assert.NotContains(t, msg, "shared-key")
	assert.Equal(t, 1, f.count(t))
}

func TestBudgetImportBatchWithOtherKinds(t *testing.T) {
	f := newBudgetImportFixture(t)
	gw2 := f.otherGateway(t)
	t1 := budgetImportTime()
	t2 := t1.Add(time.Minute)
	shared := budgetImportItem(t, "shared", t2, withBudgetAmount("400"))
	sharedID := uuid.MustParse(requireBudgetImported(t, f.runOn(gw2, shared), shared))

	// A reconnect: many budgets, an older copy of the shared one, and a provider last in the list.
	var items []ImportArtifactRequest
	for i := range 12 {
		items = append(items, budgetImportItem(t, fmt.Sprintf("batch-%02d", i), t1, nil))
	}
	olderShared := budgetImportItem(t, "shared", t1, withBudgetAmount("500"))
	provider := f.providerItem(t, "/openai", t1)
	items = append(items, olderShared, provider)

	resp := f.run(items...)

	require.Equal(t, len(items), resp.Success, "%+v", resp)
	assert.NotEmpty(t, requireBudgetImported(t, resp, provider))
	for i := range 12 {
		b := f.budget(t, fmt.Sprintf("batch-%02d", i))
		assert.Equal(t, b.ID.String(), requireBudgetImported(t, resp, items[i]))
		assert.Equal(t, gwmodels.BudgetOriginGateway, b.Origin)
		assert.Len(t, f.copies(t, b.ID), 1)
	}
	assert.Equal(t, sharedID.String(), requireBudgetImported(t, resp, olderShared))
	assert.Equal(t, "400", f.budget(t, "shared").Configuration.Limit.Amount, "the older copy keeps the newer fields")
	copies := f.copies(t, sharedID)
	require.Len(t, copies, 2)
	assert.Equal(t, t1.UnixMicro(), copies[f.gateway.UUID].Revision, "the older copy is recorded")
}
