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
	"math/rand"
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

func incr(ou string, month time.Time, key uuid.UUID, cost string, missing, unavailable int64) gwmodels.CostUsage {
	return gwmodels.CostUsage{
		OUID: ou, Month: month, CostKey: key, Dimensions: map[string]string{"llmProvider": "openai", "model": "gpt-4o"},
		Cost: cost, MissingPriceRequests: missing, UsageUnavailableRequests: unavailable,
	}
}

func apply(t *testing.T, repo CostUsageRepository, ou, source string, seq int64, rows ...gwmodels.CostUsage) bool {
	t.Helper()
	applied, err := repo.ApplyBatch(context.Background(), ou, source, seq, rows)
	require.NoError(t, err)
	return applied
}

func rowOf(t *testing.T, repo CostUsageRepository, ou string, key uuid.UUID) gwmodels.CostUsage {
	t.Helper()
	rows, err := repo.Since(context.Background(), ou, time.Time{})
	require.NoError(t, err)
	for _, r := range rows {
		if r.CostKey == key {
			return r
		}
	}
	t.Fatalf("no row for %s", key)
	return gwmodels.CostUsage{}
}

func cursorOf(t *testing.T, ou, source string) (gwmodels.CostReportCursor, bool) {
	t.Helper()
	var cs []gwmodels.CostReportCursor
	require.NoError(t, db.GetDB().Where("org_id = ? AND source = ?", ou, source).Find(&cs).Error)
	if len(cs) == 0 {
		return gwmodels.CostReportCursor{}, false
	}
	return cs[0], true
}

func TestCostUsageRepository_ABatchIsAppliedOnce(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	key, src := uuid.New(), uuid.NewString()

	assert.True(t, apply(t, repo, ou, src, 1, incr(ou, november, key, "80.14", 3, 1)))
	assert.False(t, apply(t, repo, ou, src, 1, incr(ou, november, key, "80.14", 3, 1)), "the same seq again is a duplicate")
	got := rowOf(t, repo, ou, key)
	assert.Equal(t, "80.14", got.Cost)
	assert.EqualValues(t, 3, got.MissingPriceRequests)
	assert.EqualValues(t, 1, got.UsageUnavailableRequests)
	assert.Equal(t, map[string]string{"llmProvider": "openai", "model": "gpt-4o"}, got.Dimensions)

	assert.True(t, apply(t, repo, ou, src, 2, incr(ou, november, key, "0.000001", 1, 0)))
	got = rowOf(t, repo, ou, key)
	assert.Equal(t, "80.140001", got.Cost, "increments add exactly")
	assert.EqualValues(t, 4, got.MissingPriceRequests)

	cur, ok := cursorOf(t, ou, src)
	require.True(t, ok)
	assert.EqualValues(t, 2, cur.LastSeq)
}

func TestCostUsageRepository_GapsAreAcceptedAndStaleSeqsAreDuplicates(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	key, src := uuid.New(), uuid.NewString()

	assert.True(t, apply(t, repo, ou, src, 1, incr(ou, november, key, "1", 0, 0)))
	assert.True(t, apply(t, repo, ou, src, 7, incr(ou, november, key, "2", 0, 0)), "after control plane data loss seq may jump")
	assert.False(t, apply(t, repo, ou, src, 3, incr(ou, november, key, "100", 0, 0)), "a lower seq than last_seq was applied before")
	assert.False(t, apply(t, repo, ou, src, 7, incr(ou, november, key, "100", 0, 0)))
	assert.Equal(t, "3", rowOf(t, repo, ou, key).Cost)
	cur, _ := cursorOf(t, ou, src)
	assert.EqualValues(t, 7, cur.LastSeq)

	// A fresh source starts above zero at any seq.
	assert.True(t, apply(t, repo, ou, uuid.NewString(), 41, incr(ou, november, key, "1", 0, 0)))
	assert.Equal(t, "4", rowOf(t, repo, ou, key).Cost)
}

func TestCostUsageRepository_SourcesOfOneKeyAddUpInOneRow(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	key := uuid.New()
	apply(t, repo, ou, "a", 1, incr(ou, november, key, "10.50", 1, 2))
	apply(t, repo, ou, "b", 1, incr(ou, november, key, "4.25", 3, 0))
	apply(t, repo, ou, "c", 1, incr(ou, november, key, "0.25", 0, 0), incr(ou, november, key, "1", 0, 0))
	got := rowOf(t, repo, ou, key)
	assert.Equal(t, "16", got.Cost, "rows of one key in one batch are summed too")
	assert.EqualValues(t, 4, got.MissingPriceRequests)
	assert.EqualValues(t, 2, got.UsageUnavailableRequests)
	rows, err := repo.Since(context.Background(), ou, time.Time{})
	require.NoError(t, err)
	assert.Len(t, rows, 1, "no row per source")
}

func TestCostUsageRepository_ManyIncrementsOfAMillionthAddUpExactly(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	key, src := uuid.New(), uuid.NewString()
	const batches, perBatch = 200, 500
	rows := make([]gwmodels.CostUsage, perBatch)
	for i := range rows {
		rows[i] = incr(ou, november, key, "0.000001", 0, 0)
	}
	for seq := int64(1); seq <= batches; seq++ {
		require.True(t, apply(t, repo, ou, src, seq, rows...))
	}
	got := rowOf(t, repo, ou, key)
	assert.Equal(t, "0.1", got.Cost, "100,000 x 0.000001, exactly")
	r, ok := new(big.Rat).SetString(got.Cost)
	require.True(t, ok)
	assert.Zero(t, r.Cmp(big.NewRat(1, 10)))
}

func TestCostUsageRepository_RestartKeepsTheCursor(t *testing.T) {
	gdb := db.GetDB()
	ou := dbtest.Org(t, gdb)
	key, src := uuid.New(), uuid.NewString()
	apply(t, NewCostUsageRepository(gdb), ou, src, 1, incr(ou, november, key, "5", 0, 0))
	restarted := NewCostUsageRepository(gdb)
	assert.False(t, apply(t, restarted, ou, src, 1, incr(ou, november, key, "5", 0, 0)), "a new instance still knows seq 1")
	assert.True(t, apply(t, restarted, ou, src, 2, incr(ou, november, key, "5", 0, 0)))
	assert.Equal(t, "10", rowOf(t, restarted, ou, key).Cost)
}

func TestCostUsageRepository_TheSameSourceInTwoOrganizationsNeverMixes(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	acme, globex := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	key, src := uuid.New(), uuid.NewString()
	assert.True(t, apply(t, repo, acme, src, 1, incr(acme, november, key, "85", 0, 0)))
	assert.True(t, apply(t, repo, globex, src, 1, incr(globex, november, key, "10", 0, 0)), "globex's seq 1 is not a duplicate of acme's")
	assert.False(t, apply(t, repo, globex, src, 1, incr(globex, november, key, "10", 0, 0)))
	assert.Equal(t, "85", rowOf(t, repo, acme, key).Cost)
	assert.Equal(t, "10", rowOf(t, repo, globex, key).Cost)

	// The batch's own organization wins over the rows' fields.
	assert.True(t, apply(t, repo, acme, src, 2, incr(globex, november, key, "1", 0, 0)))
	assert.Equal(t, "86", rowOf(t, repo, acme, key).Cost)
	assert.Equal(t, "10", rowOf(t, repo, globex, key).Cost)
}

// failCostWrites makes the database refuse a row write while on is set: the cursor is
// already advanced in the transaction by then.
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

func TestCostUsageRepository_AFailedTransactionChangesNothingAndTheRetryAppliesOnce(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	k1, k2, src := uuid.New(), uuid.New(), uuid.NewString()
	apply(t, repo, ou, src, 1, incr(ou, november, k1, "1", 0, 0), incr(ou, november, k2, "1", 0, 0))

	for _, after := range []int32{0, 1, 2, 3} { // fail the first lock, the first row update, or the second row after one was applied
		on := failCostWrites(t, gdb, after)
		on.Store(true)
		_, err := repo.ApplyBatch(context.Background(), ou, src, 2, []gwmodels.CostUsage{
			incr(ou, november, k1, "10", 1, 0), incr(ou, november, k2, "10", 1, 0), incr(ou, november, uuid.New(), "10", 1, 0),
		})
		require.Error(t, err)
		on.Store(false)
		assert.Equal(t, "1", rowOf(t, repo, ou, k1).Cost, "no row changed, whichever write failed (after=%d)", after)
		assert.Equal(t, "1", rowOf(t, repo, ou, k2).Cost)
		cur, _ := cursorOf(t, ou, src)
		assert.EqualValues(t, 1, cur.LastSeq, "the cursor did not move")
	}

	retry := []gwmodels.CostUsage{incr(ou, november, k1, "10", 1, 0), incr(ou, november, k2, "10", 1, 0)}
	assert.True(t, apply(t, repo, ou, src, 2, retry...), "the retry applies")
	assert.False(t, apply(t, repo, ou, src, 2, retry...), "and only once")
	assert.Equal(t, "11", rowOf(t, repo, ou, k1).Cost)
	assert.EqualValues(t, 1, rowOf(t, repo, ou, k1).MissingPriceRequests)

	// A first batch of a new source that fails leaves no cursor behind either.
	fresh := uuid.NewString()
	on := failCostWrites(t, gdb, 0)
	on.Store(true)
	_, err := repo.ApplyBatch(context.Background(), ou, fresh, 1, []gwmodels.CostUsage{incr(ou, november, k1, "5", 0, 0)})
	require.Error(t, err)
	on.Store(false)
	_, ok := cursorOf(t, ou, fresh)
	assert.False(t, ok)
	assert.True(t, apply(t, repo, ou, fresh, 1, incr(ou, november, k1, "5", 0, 0)))
}

func TestCostUsageRepository_ConcurrentDeliveriesOfOneBatchApplyOnce(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	key, src := uuid.New(), uuid.NewString()
	for seq := int64(1); seq <= 5; seq++ {
		var wg sync.WaitGroup
		var appliedCount, errs atomic.Int32
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				applied, err := repo.ApplyBatch(context.Background(), ou, src, seq, []gwmodels.CostUsage{incr(ou, november, key, "1.5", 1, 1)})
				switch {
				case err != nil:
					errs.Add(1)
					t.Logf("error: %v", err)
				case applied:
					appliedCount.Add(1)
				}
			}()
		}
		wg.Wait()
		require.Zero(t, errs.Load())
		require.EqualValues(t, 1, appliedCount.Load(), "seq %d applied once", seq)
	}
	got := rowOf(t, repo, ou, key)
	assert.Equal(t, "7.5", got.Cost)
	assert.EqualValues(t, 5, got.MissingPriceRequests)
}

// N senders, each with one batch in flight, resend randomly (as a lost ack makes them)
// and sometimes a delayed copy of an earlier batch arrives; the total is exactly what each
// batch added once. Senders share some cost keys, so rows are written by several
// transactions at once.
func TestCostUsageRepository_StressConcurrentSendersWithResendsEndWithTheExactTotal(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	const senders, batches = 8, 25
	keys := []uuid.UUID{uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	expected := make([]*big.Rat, len(keys))
	for i := range expected {
		expected[i] = new(big.Rat)
	}
	var expMu sync.Mutex
	var wg sync.WaitGroup
	errCh := make(chan error, senders)
	for s := range senders {
		wg.Add(1)
		go func(s int) {
			defer wg.Done()
			rnd := rand.New(rand.NewSource(int64(s) + 1))
			src := fmt.Sprintf("sender-%d-%s", s, uuid.NewString())
			var history [][]gwmodels.CostUsage
			for seq := int64(1); seq <= batches; seq++ {
				rows := make([]gwmodels.CostUsage, 0, 3)
				local := make([]*big.Rat, len(keys))
				for range 1 + rnd.Intn(3) {
					k := rnd.Intn(len(keys))
					c := fmt.Sprintf("0.%06d", 1+rnd.Intn(999999))
					rows = append(rows, incr(ou, november, keys[k], c, 1, 0))
					if local[k] == nil {
						local[k] = new(big.Rat)
					}
					r, _ := new(big.Rat).SetString(c)
					local[k].Add(local[k], r)
				}
				history = append(history, rows)
				expMu.Lock()
				for k, v := range local {
					if v != nil {
						expected[k].Add(expected[k], v)
					}
				}
				expMu.Unlock()
				for deliveries := 1 + rnd.Intn(3); deliveries > 0; deliveries-- {
					if _, err := repo.ApplyBatch(context.Background(), ou, src, seq, rows); err != nil {
						errCh <- err
						return
					}
					if rnd.Intn(4) == 0 && len(history) > 1 { // a delayed copy of an earlier batch
						old := rnd.Intn(len(history) - 1)
						if applied, err := repo.ApplyBatch(context.Background(), ou, src, int64(old+1), history[old]); err != nil || applied {
							errCh <- fmt.Errorf("stale batch %d: applied=%v err=%v", old+1, applied, err)
							return
						}
					}
				}
			}
		}(s)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(t, err)
	}
	for i, k := range keys {
		got, ok := new(big.Rat).SetString(rowOf(t, repo, ou, k).Cost)
		require.True(t, ok)
		assert.Zerof(t, got.Cmp(expected[i]), "key %d: got %s want %s", i, got.FloatString(12), expected[i].FloatString(12))
	}
}

func TestCostUsageRepository_RetentionDeletesOldMonthsAndIdleCursors(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	repo := NewCostUsageRepository(gdb)
	ou, other := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	key := uuid.New()
	apply(t, repo, ou, "old", 1, incr(ou, november.AddDate(0, -4, 0), key, "999", 0, 0))
	apply(t, repo, ou, "active", 1, incr(ou, november, key, "1", 0, 0))
	apply(t, repo, other, "old", 1, incr(other, november, key, "1", 0, 0))
	old := time.Now().UTC().Add(-61 * 24 * time.Hour)
	require.NoError(t, gdb.Model(&gwmodels.CostReportCursor{}).Where("org_id IN ? AND source = ?", []string{ou, other}, "old").
		Update("updated_at", old).Error)

	deleted, err := repo.DeleteBefore(ctx, ou, november.AddDate(0, -2, 0))
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
	cursors, err := repo.DeleteCursorsBefore(ctx, ou, time.Now().UTC().Add(-60*24*time.Hour))
	require.NoError(t, err)
	assert.EqualValues(t, 1, cursors, "only the idle cursor of this organization")

	_, ok := cursorOf(t, ou, "old")
	assert.False(t, ok)
	_, ok = cursorOf(t, ou, "active")
	assert.True(t, ok)
	_, ok = cursorOf(t, other, "old")
	assert.True(t, ok, "another organization keeps its cursor")
	rows, err := repo.Since(ctx, ou, time.Time{})
	require.NoError(t, err)
	assert.Len(t, rows, 1)
	other2, err := repo.Since(ctx, other, time.Time{})
	require.NoError(t, err)
	assert.Len(t, other2, 1)
}

func TestCostUsageRepository_DimensionsAreKeptAsFirstReported(t *testing.T) {
	gdb := db.GetDB()
	repo := NewCostUsageRepository(gdb)
	ou := dbtest.Org(t, gdb)
	key := uuid.New()
	first := map[string]string{"llmProvider": "openai", "project": "api-platform", "agent": "support-agent"}
	r := incr(ou, november, key, "1", 2, 0)
	r.Dimensions = first
	apply(t, repo, ou, "a", 1, r)
	r2 := incr(ou, november, key, "2", 1, 0)
	r2.Dimensions = map[string]string{"llmProvider": "anthropic", "model": "x"}
	apply(t, repo, ou, "a", 2, r2)
	got := rowOf(t, repo, ou, key)
	assert.Equal(t, first, got.Dimensions)
	assert.Equal(t, "3", got.Cost)
	assert.EqualValues(t, 3, got.MissingPriceRequests)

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
	apply(t, repo, globex, "s", 1, incr(globex, november, claude, "4", 0, 0))
	// Out of key order, across months, in one batch.
	apply(t, repo, acme, "s", 1,
		incr(acme, november, gpt, "2", 0, 0), incr(acme, october, claude, "3", 0, 0), incr(acme, november, claude, "1", 0, 0))
	apply(t, repo, acme, "s", 2)

	got, err := repo.Since(ctx, acme, october)
	require.NoError(t, err)
	assert.Len(t, got, 3, "the organization's own rows only")
	deleted, err := repo.DeleteBefore(ctx, acme, november)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
	other, err := repo.Since(ctx, globex, october)
	require.NoError(t, err)
	assert.Len(t, other, 1)
}
