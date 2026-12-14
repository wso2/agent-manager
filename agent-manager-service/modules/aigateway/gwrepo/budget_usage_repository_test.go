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
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// crossing warns for each threshold amount a write took the total from below to or past, as
// the warning service does.
func crossing(thresholds ...string) WarnFunc {
	return func(before string, after gwmodels.BudgetUsage) []notifyv1.Notification {
		was, _ := new(big.Rat).SetString(before)
		now, _ := new(big.Rat).SetString(after.Spent)
		var out []notifyv1.Notification
		for _, threshold := range thresholds {
			at, _ := new(big.Rat).SetString(threshold)
			if was.Cmp(at) < 0 && now.Cmp(at) >= 0 {
				out = append(out, notifyv1.Notification{
					ID:      fmt.Sprintf("%s:%s:%s", after.BudgetUsageID, after.PeriodStart.Format(time.DateOnly), threshold),
					Subject: "per-agent",
				})
			}
		}
		return out
	}
}

// published collects the warnings a usage write raised.
type published struct {
	mu      sync.Mutex
	ids     []string
	noTx    bool
	failing error
}

func (p *published) publish(_ context.Context, tx *gorm.DB, n notifyv1.Notification) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if tx == nil {
		p.noTx = true
	}
	if p.failing != nil {
		return p.failing
	}
	p.ids = append(p.ids, n.ID)
	return nil
}

func (p *published) thresholds() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, len(p.ids))
	for i, id := range p.ids {
		out[i] = id[strings.LastIndex(id, ":")+1:]
	}
	return out
}

func usageReporter(budgetID uuid.UUID, ou string, usage uuid.UUID) func(time.Time, string, int64) gwmodels.BudgetUsage {
	return func(period time.Time, spent string, unpriced int64) gwmodels.BudgetUsage {
		return gwmodels.BudgetUsage{
			BudgetID: budgetID, BudgetUsageID: usage, OUID: ou, Usage: map[string]string{"agent": "support-agent"},
			PeriodStart: period, Spent: spent, UnpricedRequests: unpriced,
		}
	}
}

func TestBudgetUsageRepository_RecordMergesAndRaisesACrossingOnce(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "per-agent")
	repo := NewBudgetUsageRepository(gdb)

	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	usage := uuid.New()
	report := usageReporter(budgetID, ou, usage)
	var seen []string // "before>after" of each write warn was asked about
	warn80 := crossing("80.00")
	warn := func(before string, after gwmodels.BudgetUsage) []notifyv1.Notification {
		seen = append(seen, before+">"+after.Spent)
		return warn80(before, after)
	}
	got := &published{}

	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november, "80.14", 3)}, warn, got.publish))
	assert.Equal(t, []string{"80.00"}, got.thresholds(), "the write that crossed 80 raises it")
	assert.False(t, got.noTx, "published in the usage write's transaction")
	assert.Equal(t, []string{"0>80.14"}, seen, "a new row held 0 before")

	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november, "90", 2)}, warn, got.publish))
	assert.Equal(t, []string{"80.00"}, got.thresholds(), "a later write above the threshold raises nothing")
	assert.Equal(t, []string{"0>80.14", "80.14>90"}, seen, "the total it replaced is what warn is given")
	rows, err := repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "90", rows[0].Spent, "the higher total is kept")
	assert.Equal(t, int64(3), rows[0].UnpricedRequests, "and the higher unpriced count")
	assert.Equal(t, map[string]string{"agent": "support-agent"}, rows[0].Usage)

	seen = nil
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november, "85", 3)}, warn, got.publish))
	assert.Empty(t, seen, "a lower total changes nothing, so nothing is checked")
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november, "90", 5)}, warn, got.publish))
	assert.Equal(t, []string{"90>90"}, seen, "a write that only raises the unpriced count has no crossing to find")
	assert.Equal(t, []string{"80.00"}, got.thresholds())

	// A warning that cannot be queued does not undo the spend: Record returns it, for the caller to
	// send again.
	december := november.AddDate(0, 1, 0)
	got.failing = errors.New("outbox down")
	err = repo.Record(ctx, []gwmodels.BudgetUsage{report(december, "99", 0)}, warn, got.publish)
	var unsent *WarningsNotSentError
	require.ErrorAs(t, err, &unsent)
	require.Len(t, unsent.Warnings, 1)
	rows, _ = repo.ForBudget(ctx, ou, budgetID)
	assert.Equal(t, "99", rows[0].Spent, "the spend of the write is kept")
	got.failing = nil
	require.NoError(t, got.publish(ctx, nil, unsent.Warnings[0]))
	assert.Equal(t, []string{"80.00", "80.00"}, got.thresholds(), "a new period warns again")

	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november.AddDate(0, -1, 0), "500", 9)}, nil, nil))
	rows, _ = repo.ForBudget(ctx, ou, budgetID)
	require.Len(t, rows, 1, "reads show each usage once")
	assert.Equal(t, "99", rows[0].Spent, "reads show the latest period")
	assert.True(t, rows[0].PeriodStart.Equal(december))
	var periods int64
	require.NoError(t, gdb.Model(&gwmodels.BudgetUsage{}).Where("budget_id = ?", budgetID).Count(&periods).Error)
	assert.Equal(t, int64(3), periods, "October, November and December each keep their own row")

	// Deleting the budget deletes its usage.
	require.NoError(t, newBudgetRepo(gdb).Delete(ctx, ou, "per-agent"))
	var left int64
	require.NoError(t, gdb.Model(&gwmodels.BudgetUsage{}).Where("budget_id = ?", budgetID).Count(&left).Error)
	assert.Zero(t, left)
}

func TestBudgetUsageRepository_AThresholdIsCrossedByOneWrite(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	t.Run("exactly reaching a threshold crosses it", func(t *testing.T) {
		budgetID := createBudget(t, gdb, ou, "exact")
		repo, report, got := NewBudgetUsageRepository(gdb), usageReporter(budgetID, ou, uuid.New()), &published{}
		require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november, "79.99", 0)}, crossing("80.00"), got.publish))
		assert.Empty(t, got.thresholds())
		require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november, "80.00", 0)}, crossing("80.00"), got.publish))
		assert.Equal(t, []string{"80.00"}, got.thresholds())
	})

	t.Run("one write over several thresholds raises each once", func(t *testing.T) {
		budgetID := createBudget(t, gdb, ou, "several")
		repo, report, got := NewBudgetUsageRepository(gdb), usageReporter(budgetID, ou, uuid.New()), &published{}
		warn := crossing("50.00", "80.00", "100.00")
		require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november, "120", 0)}, warn, got.publish))
		assert.ElementsMatch(t, []string{"50.00", "80.00", "100.00"}, got.thresholds())
		require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november, "130", 0)}, warn, got.publish))
		assert.Len(t, got.thresholds(), 3)
	})

	t.Run("two totals of one usage in a batch cross it once", func(t *testing.T) {
		budgetID := createBudget(t, gdb, ou, "one-batch")
		repo, report, got := NewBudgetUsageRepository(gdb), usageReporter(budgetID, ou, uuid.New()), &published{}
		require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november, "70", 0), report(november, "85", 0)},
			crossing("80.00"), got.publish))
		assert.Equal(t, []string{"80.00"}, got.thresholds())
	})
}

// Replicas write the same usage at once, each with the totals its gateways report: every
// threshold is crossed by exactly one of the writes, never twice and never missed.
func TestBudgetUsageRepository_ConcurrentWritersCrossEachThresholdOnce(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "replicas")
	repo := NewBudgetUsageRepository(gdb)
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	usages := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	warn := crossing("25.00", "50.00", "75.00", "100.00")
	got := &published{}

	var wg sync.WaitGroup
	for replica := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each replica reports every total from 0 to 120 in its own steps, lagging or ahead of the others.
			for spent := replica; spent <= 120; spent += replica + 1 {
				for _, id := range usages {
					row := usageReporter(budgetID, ou, id)(november, strconv.Itoa(spent), 0)
					assert.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{row}, warn, got.publish))
				}
			}
		}()
	}
	wg.Wait()

	counts := map[string]int{}
	for _, id := range got.ids {
		counts[id]++
	}
	assert.Len(t, counts, len(usages)*4, "each usage crossed each of the four thresholds")
	for id, n := range counts {
		assert.Equal(t, 1, n, "%s was raised once", id)
	}
	rows, err := repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	for _, row := range rows {
		assert.Equal(t, "120", row.Spent)
	}
}

// The budgets list reads the usage of a page of budgets in one query, within the organization.
func TestBudgetUsageRepository_ForBudgets(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou, other := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	a := createBudget(t, gdb, ou, "team-a")
	b := createBudget(t, gdb, ou, "team-b")
	elsewhere := createBudget(t, gdb, other, "team-a")
	repo := NewBudgetUsageRepository(gdb)
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, row := range []struct {
		budget uuid.UUID
		org    string
	}{{a, ou}, {a, ou}, {b, ou}, {elsewhere, other}} {
		err := repo.Record(ctx, []gwmodels.BudgetUsage{{
			BudgetID: row.budget, BudgetUsageID: uuid.New(), OUID: row.org, Usage: map[string]string{},
			PeriodStart: november, Spent: "1", UpdatedAt: november,
		}}, nil, nil)
		require.NoError(t, err)
	}
	rows, err := repo.ForBudgets(ctx, ou, []uuid.UUID{a, b, elsewhere})
	require.NoError(t, err)
	assert.Len(t, rows, 3, "another organization's usage is never read")
	none, err := repo.ForBudgets(ctx, ou, nil)
	require.NoError(t, err)
	assert.Empty(t, none)
}

func TestBudgetUsageRepository_ABatchKeepsTheHighestUnderConcurrentWriters(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "batch-writers")
	repo := NewBudgetUsageRepository(gdb)
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	// 300 usages: more than one multi-row insert, some already stored.
	usages := make([]uuid.UUID, 300)
	for i := range usages {
		usages[i] = uuid.New()
	}
	batch := func(spent string) []gwmodels.BudgetUsage {
		rows := make([]gwmodels.BudgetUsage, len(usages))
		for i, id := range usages {
			rows[i] = gwmodels.BudgetUsage{
				BudgetID: budgetID, BudgetUsageID: id, OUID: ou, Usage: map[string]string{},
				PeriodStart: november, Spent: spent,
			}
		}
		return rows
	}
	err := repo.Record(ctx, batch("1.00")[:50], nil, nil)
	require.NoError(t, err)

	// Several replicas write the same usages at once with different totals.
	var wg sync.WaitGroup
	for _, spent := range []string{"2.00", "9.50", "4.25", "9.49", "7.00"} {
		wg.Add(1)
		go func(spent string) {
			defer wg.Done()
			err := repo.Record(ctx, batch(spent), nil, nil)
			assert.NoError(t, err)
		}(spent)
	}
	wg.Wait()

	rows, err := repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	require.Len(t, rows, len(usages), "one row per usage and period, never a duplicate")
	for _, row := range rows {
		assert.Equal(t, "9.50", row.Spent, "every row keeps the highest total any writer reported")
	}

	// A lower total later changes nothing.
	err = repo.Record(ctx, batch("3.00"), nil, nil)
	require.NoError(t, err)
	rows, err = repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	assert.Equal(t, "9.50", rows[0].Spent)
}

func TestBudgetUsageRepository_ABatchLargerThanOneReadSliceMergesEveryRow(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgets := []uuid.UUID{
		createBudget(t, gdb, ou, "slice-a"), createBudget(t, gdb, ou, "slice-b"), createBudget(t, gdb, ou, "slice-c"),
	}
	periods := []time.Time{time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	repo := NewBudgetUsageRepository(gdb)

	// More rows than two read slices hold, spread over budgets and periods.
	ids := make([]uuid.UUID, usageBatchSize*2+50)
	for i := range ids {
		ids[i] = uuid.New()
	}
	batch := func(spent string) []gwmodels.BudgetUsage {
		rows := make([]gwmodels.BudgetUsage, len(ids))
		for i, id := range ids {
			rows[i] = gwmodels.BudgetUsage{
				BudgetID: budgets[i%len(budgets)], BudgetUsageID: id, OUID: ou, Usage: map[string]string{},
				PeriodStart: periods[i%len(periods)], Spent: spent,
			}
		}
		return rows
	}
	require.NoError(t, repo.Record(ctx, batch("1.00"), nil, nil))

	var before []string
	warn := func(b string, _ gwmodels.BudgetUsage) []notifyv1.Notification {
		before = append(before, b)
		return nil
	}
	require.NoError(t, repo.Record(ctx, batch("2.50"), warn, func(context.Context, *gorm.DB, notifyv1.Notification) error { return nil }))
	require.Len(t, before, len(ids), "every row is raised once")
	for _, b := range before {
		assert.Equal(t, "1.00", b, "every row's stored total was read, whichever slice it was in")
	}

	stored := 0
	for _, budget := range budgets {
		rows, err := repo.ForBudget(ctx, ou, budget)
		require.NoError(t, err)
		for _, row := range rows {
			assert.Equal(t, "2.50", row.Spent)
		}
		stored += len(rows)
	}
	assert.Equal(t, len(ids), stored, "one row per usage, never a duplicate")
}

func TestBudgetUsageRepository_DeletePeriodsBeforeKeepsTheCurrentPeriod(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "per-agent-daily")
	otherID := createBudget(t, gdb, ou, "org-daily")
	repo := NewBudgetUsageRepository(gdb)

	usage := uuid.New()
	nov22 := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	nov23 := nov22.AddDate(0, 0, 1)
	nov24 := nov23.AddDate(0, 0, 1)
	row := func(budget uuid.UUID, period time.Time) gwmodels.BudgetUsage {
		return gwmodels.BudgetUsage{
			BudgetID: budget, BudgetUsageID: usage, OUID: ou,
			Usage: map[string]string{"agent": "support-agent"}, PeriodStart: period, Spent: "9.00",
		}
	}
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{
		row(budgetID, nov22), row(budgetID, nov23), row(budgetID, nov24), row(otherID, nov22),
	}, nil, nil))

	deleted, err := repo.DeletePeriodsBefore(ctx, ou, budgetID, nov24)
	require.NoError(t, err)
	assert.EqualValues(t, 2, deleted, "the two past periods go")

	rows, err := repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.True(t, rows[0].PeriodStart.Equal(nov24), "the current period is kept")

	other, err := repo.ForBudget(ctx, ou, otherID)
	require.NoError(t, err)
	assert.Len(t, other, 1, "other budgets keep their periods")

	deleted, err = repo.DeletePeriodsBefore(ctx, ou, budgetID, nov24)
	require.NoError(t, err)
	assert.Zero(t, deleted, "nothing left to delete")
}

// Counters that count the same usage report apart (a store that lost its data, gateways that do
// not share one): each source keeps its highest total, and the usage's spend is their sum, which
// is what a warning is checked against.
func TestBudgetUsageRepository_SourcesAddUp(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "per-agent")
	repo := NewBudgetUsageRepository(gdb)
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	report := usageReporter(budgetID, ou, uuid.New())
	from := func(source, spent string, unpriced int64) gwmodels.BudgetUsage {
		row := report(november, spent, unpriced)
		row.Source = source
		return row
	}
	var seen []string
	warn := func(before string, after gwmodels.BudgetUsage) []notifyv1.Notification {
		seen = append(seen, before+">"+after.Spent)
		return nil
	}
	record := func(row gwmodels.BudgetUsage) {
		t.Helper()
		require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{row}, warn, (&published{}).publish))
	}

	record(from("a", "10.00", 2))
	record(from("b", "4.00", 1))
	record(from(gwmodels.BudgetUsageNoSource, "1.00", 0)) // a gateway that reports no source
	record(from("a", "7.00", 1))                          // a lagging report of a source: nothing changes
	record(from("b", "6.50", 1))

	rows, err := repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	require.Len(t, rows, 1, "one usage, whatever its sources")
	assert.Equal(t, "17.5", rows[0].Spent)
	assert.Equal(t, int64(3), rows[0].UnpricedRequests)
	assert.Equal(t, []string{"0>10.00", "10.00>14", "14>15", "15>17.5"}, seen,
		"a write is given the usage's spend before it and the row with the spend after it")

	// A later period starts over for every source, and an earlier one is ignored from any source.
	december := november.AddDate(0, 1, 0)
	late := from("a", "1.00", 0)
	late.PeriodStart = december
	record(late)
	rows, err = repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "1.00", rows[0].Spent, "the new period holds only what it was reported")
	assert.True(t, rows[0].PeriodStart.Equal(december))
}

// Replicas write different sources of one usage at the same moment: the spend ends as their sum,
// and exactly one write is given a spend that crosses the threshold.
func TestBudgetUsageRepository_ConcurrentSourcesCrossAThresholdOnce(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "replicas")
	repo := NewBudgetUsageRepository(gdb)
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	report := usageReporter(budgetID, ou, uuid.New())
	got := &published{}

	var wg sync.WaitGroup
	for i, spent := range []string{"30.00", "25.00", "20.00", "15.00", "9.50", "0.25"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			row := report(november, spent, 0)
			row.Source = string(rune('a' + i))
			assert.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{row}, crossing("80.00"), got.publish))
		}()
	}
	wg.Wait()

	assert.Equal(t, []string{"80.00"}, got.thresholds(), "80 is crossed by exactly one write")
	rows, err := repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "99.75", rows[0].Spent)
}

// A report naming another organization than the budget's changes nothing.
func TestBudgetUsageRepository_AReportOfAnotherOrganizationChangesNothing(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou, other := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "one-org")
	repo := NewBudgetUsageRepository(gdb)
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	usage := uuid.New()

	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{usageReporter(budgetID, ou, usage)(november, "50", 0)}, nil, nil))
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{usageReporter(budgetID, other, usage)(november, "90", 0)}, nil, nil))

	rows, err := repo.ForBudgets(ctx, ou, []uuid.UUID{budgetID})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "50", rows[0].Spent)
}

// Cleanup takes the budget's lock as a write of its usage does, so it never removes rows a write
// has read and is about to add up. SQLite lets one writer in at a time anyway.
func TestBudgetUsageRepository_CleanupWaitsForAWriteOfItsBudget(t *testing.T) {
	gdb := db.GetDB()
	if gdb.Dialector.Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "cleanup")
	repo := NewBudgetUsageRepository(gdb)
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{usageReporter(budgetID, ou, uuid.New())(november, "5", 0)}, nil, nil))

	holder := gdb.Begin()
	require.NoError(t, holder.Error)
	defer holder.Rollback()
	_, err := dbx.LockRows(holder, budgetRow{}.TableName(), "updated_at", "id = ?", budgetID)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() {
		_, err := repo.DeletePeriodsBefore(ctx, ou, budgetID, november.AddDate(0, 1, 0))
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("cleanup did not wait for the budget (err %v)", err)
	case <-time.After(700 * time.Millisecond):
	}
	require.NoError(t, holder.Rollback().Error)
	require.NoError(t, <-done)
}

// A budget's usage is read and cleaned up only within its organization.
func TestBudgetUsageRepository_ReadsAndCleanupKeepToTheBudgetsOrganization(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou, other := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "scoped")
	repo := NewBudgetUsageRepository(gdb)
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{usageReporter(budgetID, ou, uuid.New())(november, "5", 0)}, nil, nil))

	elsewhere, err := repo.ForBudget(ctx, other, budgetID)
	require.NoError(t, err)
	assert.Empty(t, elsewhere)
	deleted, err := repo.DeletePeriodsBefore(ctx, other, budgetID, november.AddDate(0, 1, 0))
	require.NoError(t, err)
	assert.Zero(t, deleted)

	mine, err := repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	assert.Len(t, mine, 1)
}

// A late report of a budget deleted meanwhile is left out and the rest of its batch is written. On
// a database whose rejection is not read as bad data, it would keep the whole batch failing.
func TestBudgetUsageRepository_ADeletedBudgetsReportDoesNotHoldBackTheOthers(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	kept := createBudget(t, gdb, ou, "kept")
	repo := NewBudgetUsageRepository(gdb)
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{
		usageReporter(uuid.New(), ou, uuid.New())(november, "3", 0),
		usageReporter(kept, ou, uuid.New())(november, "5", 0),
	}, nil, nil))

	rows, err := repo.ForBudget(ctx, ou, kept)
	require.NoError(t, err)
	assert.Len(t, rows, 1)
}

// A missing organization is an error, not a filter that matches nothing.
func TestBudgetUsageRepository_AMissingOrganizationIsRefused(t *testing.T) {
	repo := NewBudgetUsageRepository(db.GetDB())
	_, err := repo.ForBudget(context.Background(), "", uuid.New())
	assert.Error(t, err)
	_, err = repo.DeletePeriodsBefore(context.Background(), "", uuid.New(), time.Now())
	assert.Error(t, err)
	assert.Error(t, repo.Record(context.Background(), []gwmodels.BudgetUsage{{
		BudgetID: uuid.New(), BudgetUsageID: uuid.New(), PeriodStart: time.Now(), Spent: "1",
	}}, nil, nil))
}

// A gateway that restarted without Redis counts from nothing under a new source: what it counts
// is added to what was spent before, and not hidden behind it.
func TestBudgetUsageRepository_SpendAfterARestartIsAdded(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "restarted")
	repo := NewBudgetUsageRepository(gdb)
	report := usageReporter(budgetID, ou, uuid.New())
	record := func(source, spent string) {
		t.Helper()
		row := report(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), spent, 0)
		row.Source = source
		require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{row}, nil, nil))
	}

	record("before-the-restart", "10.00")
	record("after-the-restart", "3.00")

	rows, err := repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "13", rows[0].Spent)
}

// seedUsageBudget stores a budget for the test's organization and returns its id.
func seedUsageBudget(t *testing.T, org string) uuid.UUID {
	t.Helper()
	repo := NewBudgetRepository(db.GetDB(), nil)
	name := "usage-" + uuid.New().String()[:8]
	budget := &gwmodels.Budget{
		OrgID: org,
		Configuration: gwmodels.BudgetConfig{
			DisplayName: name,
			Status:      "enabled",
			Limit:       gwmodels.BudgetLimit{Amount: "100", Period: "monthly", Action: "block"},
		},
	}
	require.NoError(t, repo.CreateForControlPlane(context.Background(), budget, name))
	t.Cleanup(func() { _ = repo.Delete(context.Background(), org, name) })
	return budget.ID
}

func usageRow(org string, budget uuid.UUID, period time.Time) gwmodels.BudgetUsage {
	return gwmodels.BudgetUsage{
		BudgetID: budget, BudgetUsageID: uuid.New(), OUID: org,
		Usage:       map[string]string{"llmProvider": "openai-prod"},
		PeriodStart: period, Source: gwmodels.BudgetUsageNoSource, Spent: "1.5",
	}
}

func TestBudgetUsageRecordSkipsAPeriodThatHasNotStarted(t *testing.T) {
	ctx := context.Background()
	org := testOrg(t)
	budget := seedUsageBudget(t, org)
	repo := NewBudgetUsageRepository(db.GetDB())
	now := time.Now().UTC()

	started := usageRow(org, budget, now.AddDate(0, -1, 0))
	nearlyStarted := usageRow(org, budget, now.Add(usageClockTolerance/2))
	notStarted := usageRow(org, budget, now.Add(2*usageClockTolerance))
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{started, notStarted, nearlyStarted}, nil, nil))

	stored, err := repo.ForBudget(ctx, org, budget)
	require.NoError(t, err)
	var ids []uuid.UUID
	for _, u := range stored {
		ids = append(ids, u.BudgetUsageID)
	}
	assert.ElementsMatch(t, []uuid.UUID{started.BudgetUsageID, nearlyStarted.BudgetUsageID}, ids,
		"the usage of a period that has not started is not stored, the others are")
}

func TestBudgetUsageDeletePeriodsBeforeIgnoresACutOffAhead(t *testing.T) {
	ctx := context.Background()
	org := testOrg(t)
	budget := seedUsageBudget(t, org)
	repo := NewBudgetUsageRepository(db.GetDB())
	now := time.Now().UTC()

	usage := usageRow(org, budget, now.AddDate(0, -2, 0))
	later := usage
	later.PeriodStart = now.AddDate(0, -1, 0)
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{usage, later}, nil, nil))
	stored := func() int64 {
		var n int64
		require.NoError(t, db.GetDB().Model(&gwmodels.BudgetUsage{}).Where("budget_id = ?", budget).Count(&n).Error)
		return n
	}
	require.EqualValues(t, 2, stored())

	deleted, err := repo.DeletePeriodsBefore(ctx, org, budget, now.AddDate(1, 0, 0))
	require.NoError(t, err)
	assert.Zero(t, deleted, "a cut-off far ahead deletes nothing")
	assert.EqualValues(t, 2, stored())

	deleted, err = repo.DeletePeriodsBefore(ctx, org, budget, now.Add(usageClockTolerance/2))
	require.NoError(t, err)
	assert.EqualValues(t, 2, deleted, "a cut-off within the tolerance deletes the periods before it")
	assert.Zero(t, stored())
}

// A warning that cannot be queued does not undo the spend, and the other warnings of the write
// are queued in the spend's transaction.
func TestBudgetUsageRecordKeepsTheSpendWhenAWarningCannotBeQueued(t *testing.T) {
	ctx := context.Background()
	org := testOrg(t)
	budget := seedUsageBudget(t, org)
	repo := NewBudgetUsageRepository(db.GetDB())
	row := usageRow(org, budget, time.Now().UTC().AddDate(0, 0, -1))
	warn := func(string, gwmodels.BudgetUsage) []notifyv1.Notification {
		return []notifyv1.Notification{{ID: "broken"}, {ID: "fine"}}
	}
	var queued []string
	publish := func(_ context.Context, tx *gorm.DB, n notifyv1.Notification) error {
		require.NotNil(t, tx, "a warning is queued in the transaction of the spend")
		if n.ID == "broken" {
			// A statement the database refuses: on PostgreSQL it aborts the transaction it runs in.
			return tx.Exec("INSERT INTO no_such_table (x) VALUES (1)").Error
		}
		queued = append(queued, n.ID)
		return nil
	}

	err := repo.Record(ctx, []gwmodels.BudgetUsage{row}, warn, publish)

	var unsent *WarningsNotSentError
	require.ErrorAs(t, err, &unsent)
	require.Len(t, unsent.Warnings, 1)
	assert.Equal(t, "broken", unsent.Warnings[0].ID)
	assert.Equal(t, []string{"fine"}, queued)
	stored, err := repo.ForBudget(ctx, org, budget)
	require.NoError(t, err)
	require.Len(t, stored, 1)
	assert.Equal(t, "1.5", stored[0].Spent, "the spend is stored")
}

// A report raised again after another writer changed its row keeps that writer's labels when
// it carries none of its own.
func TestBudgetUsageRepository_ARetriedReportKeepsLabelsItDoesNotCarry(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "per-agent")
	repo := NewBudgetUsageRepository(gdb)
	report := usageReporter(budgetID, ou, uuid.New())
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(november, "1", 0)}, nil, nil))

	// Another writer changes the row between the read and the write of the next report.
	written := false
	const hook = "test:another_writer"
	require.NoError(t, gdb.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
		if written || tx.Statement.Table != (gwmodels.BudgetUsage{}).TableName() {
			return
		}
		written = true
		_ = tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Exec(
			"UPDATE "+gwmodels.BudgetUsage{}.TableName()+" SET spent = ?, budget_usage = ? WHERE budget_id = ?",
			"5", `{"agent":"renamed"}`, budgetID).Error)
	}))
	defer func() { require.NoError(t, gdb.Callback().Update().Remove(hook)) }()

	higher := report(november, "10", 0)
	higher.Usage = nil
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{higher}, nil, nil))
	require.True(t, written, "the other write happened")

	rows, err := repo.ForBudget(ctx, ou, budgetID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "10", rows[0].Spent)
	assert.Equal(t, map[string]string{"agent": "renamed"}, rows[0].Usage)
}

// A cleanup that does not commit has deleted nothing.
func TestBudgetUsageRepository_ACleanupThatFailsCountsNothing(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ou := dbtest.Org(t, gdb)
	budgetID := createBudget(t, gdb, ou, "daily")
	repo := NewBudgetUsageRepository(gdb)
	report := usageReporter(budgetID, ou, uuid.New())
	nov22 := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{report(nov22, "1", 0)}, nil, nil))

	const hook = "test:fail_after_delete"
	failure := errors.New("the transaction failed")
	require.NoError(t, gdb.Callback().Delete().After("gorm:delete").Register(hook, func(tx *gorm.DB) { _ = tx.AddError(failure) }))
	defer func() { require.NoError(t, gdb.Callback().Delete().Remove(hook)) }()

	deleted, err := repo.DeletePeriodsBefore(ctx, ou, budgetID, nov22.AddDate(0, 0, 1))
	require.ErrorIs(t, err, failure)
	assert.Zero(t, deleted)
}

// A read that fails says what was being read.
func TestBudgetUsageRepository_AFailedReadNamesWhatItRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rows, err := NewBudgetUsageRepository(db.GetDB()).ForBudget(ctx, "ou-1", uuid.New())
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "usage")
	assert.Empty(t, rows)
}
