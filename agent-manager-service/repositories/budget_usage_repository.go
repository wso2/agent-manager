// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/big"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// BudgetUsageChange is a limit's spend a write changed, in one period: the row written, with the
// limit's spend after the write in Spent and UnpricedRequests (summed over its sources), and the
// spend it held until then ("0" when there was none). A limit with one source is that row.
type BudgetUsageChange struct {
	Before string
	After  models.BudgetUsage
}

// BudgetUsageChangeHook runs inside the transaction of a usage write, once per changed row, with
// that transaction as tx. An error rolls back the whole write, so what the hook writes (a warning's
// deliveries) commits with the spend that caused it.
type BudgetUsageChangeHook func(ctx context.Context, tx *gorm.DB, change BudgetUsageChange) error

// BudgetUsageRepository keeps each budget limit's reported spend per period.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/budget_usage_repository_mock.go . BudgetUsageRepository:BudgetUsageRepositoryMock
type BudgetUsageRepository interface {
	// Record merges gateways' reported totals into their rows, all in one transaction. Each
	// period and source has its own row. A report of a period earlier than the limit's latest is
	// ignored, a report of a new period or source inserts its row, and the same period and source
	// keeps the higher spent and the higher unpriced count: every gateway sharing a counter reports
	// its total, and one may lag. The budgets written are locked until the transaction ends, so
	// writes of one limit follow each other. onChange, when not nil, runs in the transaction for
	// each limit that changed, with the sum over its sources. A limit's spend rises from one value
	// to a higher one in one write, so a threshold is crossed by exactly one write. A row without
	// an organization is refused; one of a budget that is not its organization's is left out. A row
	// for a period that starts more than usageClockTolerance after the current time is not stored;
	// the other rows of the call are.
	Record(ctx context.Context, rows []models.BudgetUsage, onChange BudgetUsageChangeHook) error
	// ForBudgets returns each limit's latest period of the organization's budgets with those IDs,
	// one row per limit with its spend and unpriced count summed over its sources.
	ForBudgets(ctx context.Context, ouID string, budgetIDs []uuid.UUID) ([]models.BudgetUsage, error)
	// DeletePeriodsBefore deletes the rows the organization's budget has of periods that started
	// before before, and returns how many went. It deletes nothing when before is more than
	// usageClockTolerance after the current time.
	DeletePeriodsBefore(ctx context.Context, ouID string, budgetID uuid.UUID, before time.Time) (int64, error)
}

type budgetUsageRepository struct {
	db *gorm.DB
}

// NewBudgetUsageRepository creates a BudgetUsageRepository.
func NewBudgetUsageRepository(db *gorm.DB) BudgetUsageRepository {
	return &budgetUsageRepository{db: db}
}

// errNoOrganization refuses a caller that has no tenant: missing identity is an error.
var errNoOrganization = errors.New("organization is required")

// usageClockTolerance is how far ahead of this server's clock a period may start and still be
// stored, or be the cut-off of a cleanup, to allow for a gateway whose clock runs ahead.
const usageClockTolerance = 10 * time.Minute

func (r *budgetUsageRepository) DeletePeriodsBefore(ctx context.Context, ouID string, budgetID uuid.UUID, before time.Time) (int64, error) {
	if ouID == "" {
		return 0, errNoOrganization
	}
	if before.After(time.Now().UTC().Add(usageClockTolerance)) {
		return 0, nil
	}
	var deleted int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Under the budget's lock, as a write of its usage is, so that no row a write has read and is
		// adding up goes in between.
		var locked []uuid.UUID
		if err := tx.Table("budgets").Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).
			Select("id").Where("id = ? AND ou_id = ?", budgetID, ouID).Scan(&locked).Error; err != nil {
			return fmt.Errorf("failed to lock a budget for cleanup: %w", err)
		}
		res := tx.Where("ou_id = ? AND budget_id = ? AND period_start < ?", ouID, budgetID, before.UTC()).
			Delete(&models.BudgetUsage{})
		deleted = res.RowsAffected
		return res.Error
	})
	if err != nil {
		return 0, fmt.Errorf("failed to delete old budget usage: %w", err)
	}
	return deleted, nil
}

func (r *budgetUsageRepository) Record(ctx context.Context, rows []models.BudgetUsage, onChange BudgetUsageChangeHook) error {
	if len(rows) == 0 {
		return nil
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	limit := now.Add(usageClockTolerance)
	batch := make([]models.BudgetUsage, 0, len(rows))
	var skipped *models.BudgetUsage
	for _, u := range rows {
		if u.OUID == "" {
			return errNoOrganization
		}
		u.PeriodStart = u.PeriodStart.UTC()
		if u.PeriodStart.After(limit) {
			if skipped == nil {
				skipped = &u
			}
			continue
		}
		u.UpdatedAt = now
		batch = append(batch, u)
	}
	if skipped != nil {
		slog.Warn("Skipped budget usage for a period that has not started",
			"budgetID", skipped.BudgetID, "periodStart", skipped.PeriodStart.Format(time.DateOnly))
	}
	if len(batch) == 0 {
		return nil
	}
	// Rows are written in key order, so two batches never wait on each other's rows.
	sort.Slice(batch, func(i, j int) bool {
		a, b := batch[i], batch[j]
		if a.BudgetID != b.BudgetID {
			return a.BudgetID.String() < b.BudgetID.String()
		}
		if a.BudgetUsageID != b.BudgetUsageID {
			return a.BudgetUsageID.String() < b.BudgetUsageID.String()
		}
		if !a.PeriodStart.Equal(b.PeriodStart) {
			return a.PeriodStart.Before(b.PeriodStart)
		}
		return a.Source < b.Source
	})
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		held, err := lockBudgets(tx, batch)
		if err != nil {
			return err
		}
		changed, err := writeUsageBatch(tx, held)
		if err != nil {
			return err
		}
		if onChange == nil {
			return nil
		}
		for _, c := range changed {
			if err := onChange(ctx, tx, c); err != nil {
				return fmt.Errorf("failed to handle a budget usage change: %w", err)
			}
		}
		return nil
	})
}

// newRowSpent is the total a row that did not exist is taken to have held.
const newRowSpent = "0"

// mergeAttempts bounds the re-reads of a row other writers keep changing.
const mergeAttempts = 5

type usageRowKey struct {
	budget, usage uuid.UUID
	period        int64
	source        string
}

func usageRowKeyOf(u models.BudgetUsage) usageRowKey {
	return usageRowKey{u.BudgetID, u.BudgetUsageID, u.PeriodStart.UTC().UnixMicro(), u.Source}
}

// groupKey is one limit in one period, whatever the source: what a spend is the sum of.
type groupKey struct {
	budget, usage uuid.UUID
	period        int64
}

func groupKeyOf(u models.BudgetUsage) groupKey {
	return groupKey{u.BudgetID, u.BudgetUsageID, u.PeriodStart.UTC().UnixMicro()}
}

// spendSums tracks each limit's spend in each period as the sum of what its sources reported,
// as the rows stand in the transaction.
type spendSums map[groupKey]map[string]models.BudgetUsage

func newSpendSums(stored map[usageRowKey]models.BudgetUsage) spendSums {
	s := spendSums{}
	for _, row := range stored {
		s.record(row)
	}
	return s
}

func (s spendSums) record(row models.BudgetUsage) {
	g := groupKeyOf(row)
	if s[g] == nil {
		s[g] = map[string]models.BudgetUsage{}
	}
	s[g][row.Source] = row
}

// set puts a row's totals in and returns the limit's spend before, and the row with the limit's
// spend after, in Spent and UnpricedRequests.
func (s spendSums) set(row models.BudgetUsage) (string, models.BudgetUsage) {
	g := groupKeyOf(row)
	before := sumOf(s[g])
	s.record(row)
	after := row
	after.Spent, after.UnpricedRequests = sumOf(s[g]), unpricedOf(s[g])
	return before, after
}

// sumOf is the spend of rows that are sources of one limit and period: the total of one source
// as it was reported, the exact sum of several.
func sumOf(rows map[string]models.BudgetUsage) string {
	switch len(rows) {
	case 0:
		return newRowSpent
	case 1:
		for _, r := range rows {
			return r.Spent
		}
	}
	total := new(big.Rat)
	for _, r := range rows {
		if v, ok := new(big.Rat).SetString(r.Spent); ok {
			total.Add(total, v)
		}
	}
	return utils.CanonicalDecimal(total)
}

// unpricedOf adds up the counts of a limit's sources; a sum that does not fit is the largest count
// instead of a negative one.
func unpricedOf(rows map[string]models.BudgetUsage) int64 {
	var n int64
	for _, r := range rows {
		if r.UnpricedRequests > math.MaxInt64-n {
			return math.MaxInt64
		}
		n += r.UnpricedRequests
	}
	return n
}

// lockBudgets holds the budgets a batch writes until the transaction ends, in key order, so that
// writes of one limit follow each other and each sees what the last one wrote: a threshold is
// crossed by exactly one of them. It blocks no read, and not the inserts of other rows. It returns
// the rows to write: one of a budget that is gone, or is not in the row's organization, is left out.
func lockBudgets(tx *gorm.DB, batch []models.BudgetUsage) ([]models.BudgetUsage, error) {
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for _, u := range batch {
		if !seen[u.BudgetID] {
			seen[u.BudgetID] = true
			ids = append(ids, u.BudgetID)
		}
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	var locked []struct {
		ID   uuid.UUID
		OUID string `gorm:"column:ou_id"`
	}
	err := tx.Table("budgets").Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).
		Select("id", "ou_id").Where("id IN ?", ids).Order("id").Scan(&locked).Error
	if err != nil {
		return nil, fmt.Errorf("failed to lock budgets for usage: %w", err)
	}
	owner := make(map[uuid.UUID]string, len(locked))
	for _, b := range locked {
		owner[b.ID] = b.OUID
	}
	return slices.DeleteFunc(slices.Clone(batch), func(u models.BudgetUsage) bool { return owner[u.BudgetID] != u.OUID }), nil
}

// writeUsageBatch writes a batch of reported totals with one read and, per row that is new or
// higher, one write: new rows by an insert that skips an existing key, higher ones by an update conditional on the
// value just read, with no row lock. A row another writer changed in between is read again and
// merged; a row another writer inserted first is merged into. It returns every row a write
// changed, as stored, with the total it replaced.
func writeUsageBatch(tx *gorm.DB, batch []models.BudgetUsage) ([]BudgetUsageChange, error) {
	stored, latest, err := storedUsage(tx, batch)
	if err != nil {
		return nil, err
	}
	sums := newSpendSums(stored)
	var inserts []models.BudgetUsage
	type update struct{ current, merged, report models.BudgetUsage }
	var updates []update
	for _, u := range batch {
		if u.PeriodStart.Before(latest[limitKeyOf(u)]) {
			continue // a lagging gateway reporting a period that is over
		}
		current, ok := stored[usageRowKeyOf(u)]
		if !ok {
			inserts = append(inserts, u)
			continue
		}
		if merged, changed := mergeUsage(current, u); changed {
			updates = append(updates, update{current, merged, u})
		}
	}
	var changed []BudgetUsageChange
	// New rows go one by one: a multi-row insert that skips the rows another writer inserted first
	// cannot say which rows it wrote, and the warnings need exactly those.
	for _, u := range inserts {
		row := u
		inserted, err := insertIfAbsent(tx, &row)
		if err != nil {
			return nil, fmt.Errorf("failed to insert budget usage: %w", err)
		}
		if inserted {
			before, after := sums.set(u)
			changed = append(changed, BudgetUsageChange{Before: before, After: after})
			continue
		}
		// Another writer inserted it first: merge into that row.
		current, merged, ok, err := mergeUsageRetrying(tx, u)
		if err != nil {
			return nil, err
		}
		if ok {
			sums.set(current)
			before, after := sums.set(merged)
			changed = append(changed, BudgetUsageChange{Before: before, After: after})
		}
	}
	for _, up := range updates {
		ok, err := updateUsageIf(tx, up.current, up.merged)
		if err != nil {
			return nil, err
		}
		if ok {
			before, after := sums.set(up.merged)
			changed = append(changed, BudgetUsageChange{Before: before, After: after})
			continue
		}
		// The report, not the merged row: that row holds labels read before the other write.
		current, merged, ok, err := mergeUsageRetrying(tx, up.report)
		if err != nil {
			return nil, err
		}
		if ok {
			sums.set(current)
			before, after := sums.set(merged)
			changed = append(changed, BudgetUsageChange{Before: before, After: after})
		}
	}
	return changed, nil
}

// limitKey identifies one limit of a budget across periods.
type limitKey struct{ budget, usage uuid.UUID }

func limitKeyOf(u models.BudgetUsage) limitKey { return limitKey{u.BudgetID, u.BudgetUsageID} }

// storedUsage reads the stored rows of the batch's limits, and only those: by row, and the latest
// period of each limit, counting the batch's own. Retention keeps few periods per limit.
func storedUsage(tx *gorm.DB, batch []models.BudgetUsage) (map[usageRowKey]models.BudgetUsage, map[limitKey]time.Time, error) {
	usageSet, budgetSet := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	latest := map[limitKey]time.Time{}
	for _, u := range batch {
		usageSet[u.BudgetUsageID] = true
		budgetSet[u.BudgetID] = true
		if k := limitKeyOf(u); u.PeriodStart.After(latest[k]) {
			latest[k] = u.PeriodStart
		}
	}
	usages := make([]uuid.UUID, 0, len(usageSet))
	for id := range usageSet {
		usages = append(usages, id)
	}
	budgets := make([]uuid.UUID, 0, len(budgetSet))
	for id := range budgetSet {
		budgets = append(budgets, id)
	}
	out := make(map[usageRowKey]models.BudgetUsage, len(batch))
	for chunk := range slices.Chunk(usages, maxInList) {
		var rows []models.BudgetUsage
		// budget_id leads the primary key, so the lookup uses it.
		if err := tx.Where("budget_id IN ? AND budget_usage_id IN ?", budgets, chunk).Find(&rows).Error; err != nil {
			return nil, nil, fmt.Errorf("failed to read budget usage: %w", err)
		}
		for _, row := range rows {
			out[usageRowKeyOf(row)] = row
			if k := limitKeyOf(row); row.PeriodStart.After(latest[k]) {
				latest[k] = row.PeriodStart
			}
		}
	}
	return out, latest, nil
}

// updateUsageIf raises a row to merged only if it still holds current; false when another writer
// changed it in between.
func updateUsageIf(tx *gorm.DB, current, merged models.BudgetUsage) (bool, error) {
	res := tx.Model(&models.BudgetUsage{}).
		Where("budget_id = ? AND budget_usage_id = ? AND period_start = ? AND source = ? AND spent = ? AND unpriced_requests = ?",
			current.BudgetID, current.BudgetUsageID, current.PeriodStart, current.Source, current.Spent, current.UnpricedRequests).
		Select("budget_usage", "spent", "unpriced_requests", "updated_at").Updates(&merged)
	if res.Error != nil {
		return false, fmt.Errorf("failed to update budget usage: %w", res.Error)
	}
	return res.RowsAffected == 1, nil
}

// mergeUsageRetrying reads a row another writer just changed and merges the report into it, a few
// times; false when the stored row is already as high. It returns the row as it was read and the
// row as stored after the write.
func mergeUsageRetrying(tx *gorm.DB, report models.BudgetUsage) (models.BudgetUsage, models.BudgetUsage, bool, error) {
	for range mergeAttempts {
		var current models.BudgetUsage
		err := tx.Where("budget_id = ? AND budget_usage_id = ? AND period_start = ? AND source = ?",
			report.BudgetID, report.BudgetUsageID, report.PeriodStart, report.Source).Take(&current).Error
		if err != nil {
			return report, report, false, fmt.Errorf("failed to read budget usage: %w", err)
		}
		merged, changed := mergeUsage(current, report)
		if !changed {
			return current, current, false, nil
		}
		ok, err := updateUsageIf(tx, current, merged)
		if err != nil || ok {
			return current, merged, ok, err
		}
	}
	return report, report, false, fmt.Errorf("budget usage %s/%s kept changing while it was written", report.BudgetID, report.BudgetUsageID)
}

// mergeUsage returns the row a report of the same limit and period turns the stored one into, and
// whether it differs: each of spent and the unpriced count keeps its higher value.
func mergeUsage(current, report models.BudgetUsage) (models.BudgetUsage, bool) {
	merged, changed := current, false
	if utils.DecimalGreater(report.Spent, current.Spent) {
		merged.Spent, changed = report.Spent, true
	}
	if report.UnpricedRequests > current.UnpricedRequests {
		merged.UnpricedRequests, changed = report.UnpricedRequests, true
	}
	if changed {
		merged.UpdatedAt = report.UpdatedAt
		if len(report.Usage) > 0 {
			merged.Usage = report.Usage
		}
	}
	return merged, changed
}

func (r *budgetUsageRepository) ForBudgets(ctx context.Context, ouID string, budgetIDs []uuid.UUID) ([]models.BudgetUsage, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	rows := []models.BudgetUsage{}
	for chunk := range slices.Chunk(budgetIDs, maxInList) {
		var page []models.BudgetUsage
		if err := r.db.WithContext(ctx).Where("ou_id = ? AND budget_id IN ?", ouID, chunk).Find(&page).Error; err != nil {
			return nil, fmt.Errorf("failed to read budget usage: %w", err)
		}
		rows = append(rows, page...)
	}
	return latestPeriods(rows), nil
}

// latestPeriods keeps each limit's latest period, in the order the limits came, as one row with
// the spend and the unpriced count of its sources added up.
func latestPeriods(rows []models.BudgetUsage) []models.BudgetUsage {
	latest := map[limitKey]time.Time{}
	order := []limitKey{}
	for _, row := range rows {
		k := limitKeyOf(row)
		at, seen := latest[k]
		if !seen {
			order = append(order, k)
		}
		if !seen || row.PeriodStart.After(at) {
			latest[k] = row.PeriodStart
		}
	}
	sources := map[limitKey]map[string]models.BudgetUsage{}
	for _, row := range rows {
		k := limitKeyOf(row)
		if !row.PeriodStart.Equal(latest[k]) {
			continue
		}
		if sources[k] == nil {
			sources[k] = map[string]models.BudgetUsage{}
		}
		sources[k][row.Source] = row
	}
	out := make([]models.BudgetUsage, 0, len(order))
	for _, k := range order {
		rows := sources[k]
		sum := models.BudgetUsage{}
		for _, row := range rows {
			if row.UpdatedAt.After(sum.UpdatedAt) || sum.BudgetID == uuid.Nil {
				sum = row
			}
		}
		sum.Source = ""
		sum.Spent, sum.UnpricedRequests = sumOf(rows), unpricedOf(rows)
		out = append(out, sum)
	}
	return out
}
