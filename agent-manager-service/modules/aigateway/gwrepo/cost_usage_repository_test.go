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
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

var november = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

// total is source redis-1's total of one combination in one month.
func total(ou string, month time.Time, key uuid.UUID, cost string, missing, unavailable int64) gwmodels.CostUsage {
	return gwmodels.CostUsage{
		OUID: ou, Month: month, CostKey: key, Source: "redis-1",
		Dimensions: map[string]string{"llmProvider": "openai", "model": "gpt-4o"},
		Cost:       cost, MissingPriceRequests: missing, UsageUnavailableRequests: unavailable,
	}
}

func fromSource(source string, u gwmodels.CostUsage) gwmodels.CostUsage {
	u.Source = source
	return u
}

func record(t *testing.T, repo CostUsageRepository, ou string, rows ...gwmodels.CostUsage) {
	t.Helper()
	require.NoError(t, repo.Record(context.Background(), ou, rows))
}

func ofSource(key uuid.UUID, source string) string { return key.String() + "/" + source }

// costRows returns the organization's rows by cost key and source.
func costRows(t *testing.T, repo CostUsageRepository, ou string) map[string]gwmodels.CostUsage {
	t.Helper()
	rows, err := repo.Since(context.Background(), ou, time.Time{})
	require.NoError(t, err)
	out := map[string]gwmodels.CostUsage{}
	for _, r := range rows {
		out[ofSource(r.CostKey, r.Source)] = r
	}
	require.Len(t, out, len(rows))
	return out
}

func rowOf(t *testing.T, repo CostUsageRepository, ou string, key uuid.UUID) gwmodels.CostUsage {
	t.Helper()
	got, ok := costRows(t, repo, ou)[ofSource(key, "redis-1")]
	require.True(t, ok, "no row for %s", key)
	return got
}

func TestCostUsageRepository_RecordKeepsTheHigherTotalOfEachSource(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	key, other := uuid.New(), uuid.New()
	october := november.AddDate(0, -1, 0)

	record(t, repo, ou, total(ou, november, key, "12.50", 3, 1), total(ou, october, other, "0.000001", 0, 0))
	first := rowOf(t, repo, ou, key)
	assert.Equal(t, "12.5", first.Cost, "stored without trailing zeros")

	record(t, repo, ou, total(ou, november, key, "12.50", 3, 1)) // repeated
	record(t, repo, ou, total(ou, november, key, "4.25", 1, 0))  // late
	assert.Equal(t, first, rowOf(t, repo, ou, key), "not even written")

	record(t, repo, ou, total(ou, november, key, "100", 2, 4)) // "100" is higher than "12.5" as a number, not as text
	record(t, repo, ou, total(ou, november, key, "99", 5, 0))  // lower cost, higher count: each keeps its own maximum
	record(t, repo, ou, fromSource("redis-2", total(ou, november, key, "0.25", 1, 0)))

	got := costRows(t, repo, ou)
	require.Len(t, got, 3, "one row per combination and source")
	assert.Equal(t, "100", got[ofSource(key, "redis-1")].Cost)
	assert.EqualValues(t, 5, got[ofSource(key, "redis-1")].MissingPriceRequests)
	assert.EqualValues(t, 4, got[ofSource(key, "redis-1")].UsageUnavailableRequests)
	assert.Equal(t, "0.25", got[ofSource(key, "redis-2")].Cost)
	assert.Equal(t, "0.000001", got[ofSource(other, "redis-1")].Cost)
	assert.Equal(t, october, got[ofSource(other, "redis-1")].Month.UTC())
}

func TestCostUsageRepository_RowsOfOneSourceInABatchKeepTheHighest(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	key := uuid.New()

	record(t, repo, ou,
		total(ou, november, key, "0.2", 2, 0), total(ou, november, key, "0.30", 1, 0), total(ou, november, key, "0.1", 0, 1))

	got := rowOf(t, repo, ou, key)
	assert.Equal(t, "0.3", got.Cost)
	assert.EqualValues(t, 2, got.MissingPriceRequests)
	assert.EqualValues(t, 1, got.UsageUnavailableRequests)
}

// A batch larger than one read slice and one insert is written whole, the rows that are new
// and the rows that rose alike.
func TestCostUsageRepository_ABatchLargerThanOneStatement(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	const n = 2*costBatchSize + 50
	keys := make([]uuid.UUID, n)
	first := make([]gwmodels.CostUsage, n)
	for i := range keys {
		keys[i] = uuid.New()
		first[i] = total(ou, november, keys[i], "10", 0, 0)
	}
	record(t, repo, ou, first...)

	next := make([]gwmodels.CostUsage, 0, n+1)
	for i, k := range keys {
		cost := "5" // lower: changes nothing
		if i%2 == 0 {
			cost = "20"
		}
		next = append(next, total(ou, november, k, cost, 0, 0))
	}
	added := uuid.New()
	record(t, repo, ou, append(next, total(ou, november, added, "1", 0, 0))...)

	got := costRows(t, repo, ou)
	require.Len(t, got, n+1)
	for i, k := range keys {
		want := "10"
		if i%2 == 0 {
			want = "20"
		}
		require.Equal(t, want, got[ofSource(k, "redis-1")].Cost, "row %d", i)
	}
	assert.Equal(t, "1", got[ofSource(added, "redis-1")].Cost)
}

// A missing organization is an error, not a bucket of its own.
func TestCostUsageRepository_AMissingOrganizationIsRefused(t *testing.T) {
	ctx := context.Background()
	repo := NewCostUsageRepository(db.GetDB())
	row := total("", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), uuid.New(), "1.00", 0, 0)

	assert.ErrorIs(t, repo.Record(ctx, "", nil), errNoOrganization)
	assert.ErrorIs(t, repo.Record(ctx, "", []gwmodels.CostUsage{row}), errNoOrganization)
	_, err := repo.Since(ctx, "", time.Time{})
	assert.ErrorIs(t, err, errNoOrganization)
	_, err = repo.DeleteBefore(ctx, "", time.Now())
	assert.ErrorIs(t, err, errNoOrganization)
}

func TestCostUsageRepository_TwoOrganizationsNeverMix(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	acme, globex := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	key := uuid.New()
	record(t, repo, acme, total(acme, november, key, "85", 0, 0))
	record(t, repo, globex, total(globex, november, key, "10", 0, 0))
	assert.Equal(t, "85", rowOf(t, repo, acme, key).Cost)
	assert.Equal(t, "10", rowOf(t, repo, globex, key).Cost)

	// The batch's own organization wins over the rows' fields.
	record(t, repo, acme, total(globex, november, key, "90", 0, 0))
	assert.Equal(t, "90", rowOf(t, repo, acme, key).Cost)
	assert.Equal(t, "10", rowOf(t, repo, globex, key).Cost)
}

// failCostWrites makes the database refuse a row write while on is set.
func failCostWrites(t *testing.T, gdb *gorm.DB, after int32) *atomic.Bool {
	t.Helper()
	var on atomic.Bool
	var seen atomic.Int32
	name := "test:fail-cost-usage-" + uuid.NewString()
	hook := func(tx *gorm.DB) {
		if on.Load() && tx.Statement.Table == "mod_ai_gateway_cost_usage" && seen.Add(1) > after {
			_ = tx.AddError(errors.New("injected database error"))
		}
	}
	require.NoError(t, gdb.Callback().Update().Before("gorm:update").Register(name+"-u", hook))
	require.NoError(t, gdb.Callback().Create().Before("gorm:create").Register(name+"-c", hook))
	t.Cleanup(func() {
		_ = gdb.Callback().Update().Remove(name + "-u")
		_ = gdb.Callback().Create().Remove(name + "-c")
	})
	return &on
}

func TestCostUsageRepository_AFailedRecordChangesNothing(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	k1, k2 := uuid.New(), uuid.New()
	record(t, repo, ou, total(ou, november, k1, "1", 0, 0), total(ou, november, k2, "1", 0, 0))

	for _, after := range []int32{0, 1, 2} { // fail the first row write, or a later one after others were applied
		on := failCostWrites(t, gdb, after)
		on.Store(true)
		added := uuid.New()
		err := repo.Record(context.Background(), ou, []gwmodels.CostUsage{
			total(ou, november, k1, "10", 1, 0), total(ou, november, k2, "10", 1, 0), total(ou, november, added, "10", 1, 0),
		})
		require.Error(t, err)
		on.Store(false)
		got := costRows(t, repo, ou)
		assert.Len(t, got, 2, "no row added, whichever write failed (after=%d)", after)
		assert.Equal(t, "1", got[ofSource(k1, "redis-1")].Cost)
		assert.Equal(t, "1", got[ofSource(k2, "redis-1")].Cost)
	}

	record(t, repo, ou, total(ou, november, k1, "10", 1, 0), total(ou, november, k2, "10", 1, 0))
	assert.Equal(t, "10", rowOf(t, repo, ou, k1).Cost)
	assert.EqualValues(t, 1, rowOf(t, repo, ou, k1).MissingPriceRequests)
}

// afterCostRead runs do once, in the writing transaction, right after the stored rows are read:
// as another writer that committed in between would.
func afterCostRead(t *testing.T, gdb *gorm.DB, do func(tx *gorm.DB) error) {
	t.Helper()
	var ran atomic.Bool
	name := "test:after-cost-read-" + uuid.NewString()
	require.NoError(t, gdb.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "mod_ai_gateway_cost_usage" && ran.CompareAndSwap(false, true) {
			_ = tx.AddError(do(tx.Session(&gorm.Session{NewDB: true})))
		}
	}))
	t.Cleanup(func() { _ = gdb.Callback().Query().Remove(name) })
}

// A row another writer inserted or raised between the read and the write still ends at the
// higher total.
func TestCostUsageRepository_ARowAnotherWriterChangedInBetweenKeepsTheHigher(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	inserted, raised, passed, fresh := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	record(t, repo, ou, total(ou, november, raised, "1", 0, 0), total(ou, november, passed, "1", 0, 0))

	afterCostRead(t, gdb, func(tx *gorm.DB) error {
		theirs := total(ou, november, inserted, "7", 4, 0)
		theirs.UpdatedAt = november
		if err := tx.Create(&theirs).Error; err != nil {
			return err
		}
		for key, cost := range map[uuid.UUID]string{raised: "3", passed: "50"} {
			if err := tx.Model(&gwmodels.CostUsage{}).Where("org_id = ? AND cost_key = ?", ou, key).
				Update("cost", cost).Error; err != nil {
				return err
			}
		}
		return nil
	})
	record(t, repo, ou,
		total(ou, november, inserted, "9", 1, 0), total(ou, november, raised, "20", 0, 0),
		total(ou, november, passed, "20", 0, 0), total(ou, november, fresh, "2", 0, 0))

	assert.Equal(t, "9", rowOf(t, repo, ou, inserted).Cost)
	assert.EqualValues(t, 4, rowOf(t, repo, ou, inserted).MissingPriceRequests)
	assert.Equal(t, "20", rowOf(t, repo, ou, raised).Cost)
	assert.Equal(t, "50", rowOf(t, repo, ou, passed).Cost, "a total already passed is not lowered")
	assert.Equal(t, "2", rowOf(t, repo, ou, fresh).Cost)
}

// Writers racing on the same rows, in any order, end at the highest total.
func TestCostUsageRepository_ConcurrentWritersEndAtTheHighestTotal(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	keys := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	const writers, batches = 6, 25

	var wg sync.WaitGroup
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range batches {
				n := b
				if w%2 == 1 {
					n = batches - 1 - b // half of them report late totals first
				}
				rows := make([]gwmodels.CostUsage, len(keys))
				for i, k := range keys {
					rows[len(keys)-1-i] = total(ou, november, k, strconv.Itoa(n+1), int64(n), 0)
				}
				assert.NoError(t, repo.Record(context.Background(), ou, rows))
			}
		}()
	}
	wg.Wait()

	for _, k := range keys {
		got := rowOf(t, repo, ou, k)
		assert.Equal(t, strconv.Itoa(batches), got.Cost)
		assert.EqualValues(t, batches-1, got.MissingPriceRequests)
	}
}

func TestCostUsageRepository_DimensionsAreKeptAsFirstReported(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	key := uuid.New()
	first := map[string]string{"llmProvider": "openai", "project": "api-platform", "agent": "support-agent"}
	r := total(ou, november, key, "1", 2, 0)
	r.Dimensions = first
	record(t, repo, ou, r)
	r2 := total(ou, november, key, "3", 2, 0)
	r2.Dimensions = map[string]string{"llmProvider": "anthropic", "model": "x"}
	record(t, repo, ou, r2)
	got := rowOf(t, repo, ou, key)
	assert.Equal(t, first, got.Dimensions)
	assert.Equal(t, "3", got.Cost)

	var raw string
	require.NoError(t, gdb.Raw("SELECT dimensions FROM mod_ai_gateway_cost_usage WHERE org_id = ? AND cost_key = ?", ou, key).Scan(&raw).Error)
	assert.JSONEq(t, `{"llmProvider":"openai","project":"api-platform","agent":"support-agent"}`, raw)
}

func TestCostUsageRepository_SinceAndDeleteBeforeAreScopedToTheOrganization(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	repo := NewCostUsageRepository(gdb)
	acme, globex := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	october := november.AddDate(0, -1, 0)
	gpt, claude := uuid.New(), uuid.New()
	record(t, repo, globex, total(globex, november, claude, "4", 0, 0), total(globex, october, claude, "5", 0, 0))
	// Out of key order, across months, in one batch.
	record(t, repo, acme,
		total(acme, november, gpt, "2", 0, 0), total(acme, october, claude, "3", 0, 0), total(acme, november, claude, "1", 0, 0))
	record(t, repo, acme)

	got, err := repo.Since(ctx, acme, october)
	require.NoError(t, err)
	assert.Len(t, got, 3, "the organization's own rows only")
	deleted, err := repo.DeleteBefore(ctx, acme, november)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
	other, err := repo.Since(ctx, globex, october)
	require.NoError(t, err)
	assert.Len(t, other, 2, "the other organization's older row stays")
}
